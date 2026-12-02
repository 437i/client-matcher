package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/437i/client-matcher/backend/internal/adapters/inbound/http/handlers"
	"github.com/437i/client-matcher/backend/internal/platform/config"
)

func TestShutdownAdmission(t *testing.T) {
	var ginCalls, dbCalls int
	router := gin.New()
	router.Use(func(c *gin.Context) {
		ginCalls++
		c.Next()
	})
	health := handlers.NewHealthHandler(func(context.Context) error {
		dbCalls++
		return nil
	})
	router.GET("/healthz", health.Health)
	router.GET("/api/v1/links", health.Health)

	var gate admissionGate
	handler := gate.wrap(router)
	request := func(path string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		return response
	}
	if got := request("/api/v1/links").Code; got != http.StatusOK {
		t.Fatalf("admitted request status = %d, want 200", got)
	}
	gate.close()
	for _, tc := range []struct {
		path string
		want map[string]string
	}{
		{"/api/v1/links", map[string]string{"code": "unavailable", "message": "Сервис завершается"}},
		{"/healthz", map[string]string{"status": "shutting_down"}},
	} {
		t.Run(tc.path, func(t *testing.T) {
			response := request(tc.path)
			if response.Code != http.StatusServiceUnavailable || response.Header().Get("Content-Type") != "application/json; charset=utf-8" {
				t.Fatalf("response = %d %v, want JSON 503", response.Code, response.Header())
			}
			var body map[string]string
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || !reflect.DeepEqual(body, tc.want) {
				t.Fatalf("response body = %s, decode error = %v, want %v", response.Body, err, tc.want)
			}
		})
	}
	if ginCalls != 1 || dbCalls != 1 {
		t.Fatalf("calls to Gin / DB = %d / %d, want 1 / 1", ginCalls, dbCalls)
	}
}

func TestShutdownHandlerCompletion(t *testing.T) {
	for _, outcome := range []string{"return", "panic"} {
		t.Run(outcome, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var gate admissionGate
				entered, release := make(chan struct{}), make(chan struct{})
				handlerDone := make(chan any, 1)
				handler := gate.wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
					close(entered)
					<-release
					if outcome == "panic" {
						panic(outcome)
					}
				}))
				go func() {
					defer func() { handlerDone <- recover() }()
					handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
				}()
				<-entered
				waited := startShutdownStage(shutdownHandlers, func() error {
					gate.wait()
					return nil
				})
				synctest.Wait()
				select {
				case <-waited:
					t.Error("wait completed while the handler was active")
				default:
				}
				// Probe admission while Wait is active without calling the blocked handler.
				response := httptest.NewRecorder()
				gate.wrap(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
					t.Error("handler was admitted after Wait began")
				})).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
				if response.Code != http.StatusServiceUnavailable {
					t.Errorf("late request status = %d, want 503", response.Code)
				}
				close(release)
				panicValue := <-handlerDone
				if (outcome == "panic" && panicValue != outcome) || (outcome == "return" && panicValue != nil) {
					t.Errorf("handler panic = %v for %s", panicValue, outcome)
				}
				result := <-waited
				if result.stage != shutdownHandlers || !result.succeededBy(time.Now()) {
					t.Fatalf("handler completion = %+v", result)
				}
			})
		})
	}
}

func TestShutdownBudget(t *testing.T) {
	tSignal := time.Now()
	t0 := tSignal.Add(250 * time.Millisecond)
	budget := newShutdownBudget(t0)
	for _, tc := range []struct {
		name string
		got  time.Time
		want time.Time
	}{
		{"delivery", shutdownDeliveryDeadline(tSignal), t0},
		{"HTTP drain", budget.httpDeadline, t0.Add(10 * time.Second)},
		{"runtime", budget.runtimeDeadline, t0.Add(15 * time.Second)},
	} {
		if !tc.got.Equal(tc.want) {
			t.Errorf("%s deadline = %s, want %s", tc.name, tc.got, tc.want)
		}
	}
	for _, tc := range []struct {
		name                         string
		cleanupStart                 time.Duration
		wantSpec, wantWait, wantExit time.Duration
	}{
		{"early_cleanup", time.Second, 6 * time.Second, 5500 * time.Millisecond, 5750 * time.Millisecond},
		{"cleanup_at_drain_deadline", 10 * time.Second, 15 * time.Second, 14500 * time.Millisecond, 14750 * time.Millisecond},
		{"delayed_cleanup", 11 * time.Second, 15 * time.Second, 14500 * time.Millisecond, 14750 * time.Millisecond},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tCleanup := t0.Add(tc.cleanupStart)
			spec := budget.cleanupDeadline(tCleanup)
			wait := budget.waitDeadline(tCleanup)
			exit := budget.exitDeadline(tCleanup)
			if spec.Sub(t0) != tc.wantSpec || wait.Sub(t0) != tc.wantWait || exit.Sub(t0) != tc.wantExit {
				t.Errorf("deadlines from t0 (spec, wait, exit) = (%s, %s, %s), want (%s, %s, %s)",
					spec.Sub(t0), wait.Sub(t0), exit.Sub(t0), tc.wantSpec, tc.wantWait, tc.wantExit)
			}
			if !wait.Before(exit) || !exit.Before(spec) || spec.After(budget.runtimeDeadline) {
				t.Error("want wait < exit < spec <= runtime deadline")
			}
			if got := shutdownRemaining(wait, exit); got != 0 {
				t.Errorf("expired wait remaining at exit = %s, want 0s", got)
			}
		})
	}
	if got := shutdownRemaining(budget.runtimeDeadline, t0.Add(14*time.Second)); got != time.Second {
		t.Errorf("runtime remaining = %s, want 1s", got)
	}
	if got := shutdownRemaining(budget.runtimeDeadline, t0.Add(16*time.Second)); got != 0 {
		t.Errorf("expired runtime remaining = %s, want 0s", got)
	}

	t.Run("forced_drain_fixture", func(t *testing.T) {
		// These are process-test bounds. The runtime budget above stays at 15s.
		externalDeadline := tSignal.Add(13 * time.Second)
		tCleanup := budget.httpDeadline
		confirmationDeadline := tCleanup.Add(2500 * time.Millisecond)
		if got := shutdownRemaining(confirmationDeadline, tCleanup); got != 2500*time.Millisecond {
			t.Errorf("fixture cleanup confirmation budget = %s, want 2.5s", got)
		}
		if got := shutdownRemaining(externalDeadline, tCleanup); got != 2750*time.Millisecond {
			t.Errorf("external time left at cleanup = %s, want 2.75s", got)
		}
		if got := shutdownRemaining(externalDeadline, confirmationDeadline); got != 250*time.Millisecond {
			t.Errorf("external time left at confirmation deadline = %s, want 250ms", got)
		}
	})
}

func TestShutdownStageCompletion(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		deadline := time.Now().Add(time.Second)
		stageErr := errors.New("synthetic shutdown error")
		results := []<-chan shutdownStageResult{
			startShutdownStage(shutdownHTTP, func() error { return nil }),
			startShutdownStage(shutdownHTTPClose, func() error { return stageErr }),
			startShutdownStage(shutdownSITEAbort, func() error { return nil }),
			startShutdownStage(shutdownODAbort, func() error { return nil }),
			startShutdownStage(shutdownODPoolClose, func() error { return nil }),
		}
		releasePool := make(chan struct{})
		poolDone := startShutdownStage(shutdownSITEPoolClose, func() error {
			<-releasePool
			return nil
		})
		synctest.Wait()
		select {
		case <-poolDone:
			t.Error("SITE pool completion published before Close returned")
		default:
		}
		<-time.After(2 * time.Second)
		close(releasePool)
		late := <-poolDone
		if late.stage != shutdownSITEPoolClose || !late.completedAt.After(deadline) || late.succeededBy(deadline) {
			t.Errorf("late completion = %+v, deadline = %v", late, deadline)
		}
		// Even when the collector wakes late, a result carries its own completion time.
		stages := []shutdownStage{shutdownHTTP, shutdownHTTPClose, shutdownSITEAbort, shutdownODAbort, shutdownODPoolClose}
		for i, result := range results {
			got := <-result
			if got.stage != stages[i] || got.succeededBy(deadline) != (stages[i] != shutdownHTTPClose) {
				t.Errorf("completion for %s = %+v", stages[i], got)
			}
			if _, open := <-result; open {
				t.Errorf("stage %s published more than one result", got.stage)
			}
		}
		if (shutdownStageResult{}).succeededBy(deadline) {
			t.Error("missing result passed")
		}
	})
}

func TestShutdownDiagnostics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		diagnostics := newShutdownDiagnostics()
		writing, release, consumerDone := make(chan struct{}), make(chan struct{}), make(chan struct{})
		go func() {
			defer close(consumerDone)
			<-diagnostics
			close(writing)
			<-release
		}()
		defer func() {
			close(release)
			<-consumerDone
		}()
		if !diagnostics.publish("first") {
			t.Fatal("empty queue rejected first event")
		}
		<-writing
		for range cap(diagnostics) {
			if !diagnostics.publish("queued") {
				t.Fatal("queue rejected event before reaching capacity")
			}
		}
		returned := make(chan bool, 1)
		go func() { returned <- diagnostics.publish("overflow") }()
		synctest.Wait()
		select {
		case accepted := <-returned:
			if accepted {
				t.Error("full queue accepted overflow event")
			}
		default:
			// Release a regressed publisher as well, so teardown still joins it.
			<-diagnostics
			<-returned
			t.Error("publisher blocked behind the diagnostic consumer")
		}
	})
}

func TestShutdownListenerDependency(t *testing.T) {
	var _ listenFunc = net.Listen
}

func TestShutdownSignalOrdering(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newProductionRuntime()
		startup, cancel := context.WithCancel(context.Background())
		defer cancel()
		signals := make(chan os.Signal)
		seen := make(chan time.Time, 2)
		release := make(chan struct{})
		defer close(release)
		stop := r.watchSignals(runtimeDeps{signals: signals, afterT0: func(t0 time.Time) {
			seen <- t0
			<-release
		}}, func() {
			select {
			case <-r.stopping:
			default:
				t.Error("startup canceled before stop was recorded")
			}
			if r.t0.IsZero() || !r.gate.closed {
				t.Error("startup canceled before t0 or gate closure")
			}
			cancel()
		})
		defer stop()
		signals <- syscall.SIGTERM
		<-startup.Done()
		t0 := <-seen
		<-time.After(time.Second)
		signals <- os.Interrupt
		synctest.Wait()
		if r.t0 != t0 || len(seen) != 0 {
			t.Error("second signal changed shutdown or invoked hook again")
		}
	})
}

type shutdownListener struct {
	connections chan net.Conn
	accepting   chan struct{}
	closed      chan struct{}
	beforeClose func()
}

func (l *shutdownListener) Accept() (net.Conn, error) {
	select {
	case <-l.accepting:
	default:
		close(l.accepting)
	}
	select {
	case conn := <-l.connections:
		return conn, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *shutdownListener) Close() error {
	l.beforeClose()
	close(l.closed)
	return nil
}

func (l *shutdownListener) Addr() net.Addr { return &net.TCPAddr{} }

func TestShutdownRuntimeHTTP(t *testing.T) {
	for _, mode := range []string{"graceful", "handler_timeout", "stuck_listener"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newProductionRuntime()
				odClosed, siteClosed := make(chan struct{}), make(chan struct{})
				r.site = runtimePool{func() {}, func() { close(siteClosed) }}
				r.od = runtimePool{func() {}, func() { close(odClosed) }}
				draining, releaseListener := make(chan struct{}), make(chan struct{})
				l := &shutdownListener{make(chan net.Conn), make(chan struct{}), make(chan struct{}), func() {
					if r.gate.admit() {
						r.gate.wg.Done()
						t.Error("admission open when Shutdown closed listener")
					}
					close(draining)
					if mode == "stuck_listener" {
						<-releaseListener
					}
				}}
				defer func() {
					if !shutdownChannelClosed(releaseListener) {
						close(releaseListener)
					}
				}()
				entered, releaseHandler := make(chan context.Context, 1), make(chan struct{})
				signals := make(chan os.Signal)
				stop := r.watchSignals(runtimeDeps{signals: signals}, func() { t.Error("runtime canceled startup") })
				defer stop()
				result := make(chan error, 1)
				go func() {
					_, err := r.serveHTTP("", func(string, string) (net.Listener, error) { return l, nil }, func() (http.Handler, error) {
						return http.HandlerFunc(func(_ http.ResponseWriter, req *http.Request) {
							entered <- req.Context()
							<-releaseHandler
						}), nil
					})
					result <- err
				}()
				<-l.accepting
				serverConn, clientConn := net.Pipe()
				defer clientConn.Close()
				l.connections <- serverConn
				if _, err := io.WriteString(clientConn, "GET / HTTP/1.1\r\nHost: test\r\nConnection: close\r\n\r\n"); err != nil {
					t.Fatal(err)
				}
				reqCtx := <-entered
				baseCtx := r.server.BaseContext(l)
				readDone := make(chan string, 1)
				go func() {
					data, _ := io.ReadAll(clientConn)
					readDone <- string(data)
				}()
				signals <- syscall.SIGTERM
				<-draining
				if baseCtx.Err() != nil || reqCtx.Err() != nil {
					t.Error("request canceled during drain")
				}
				if mode == "graceful" {
					close(releaseHandler)
				} else {
					<-baseCtx.Done()
					if elapsed := time.Since(r.t0); elapsed != 10*time.Second {
						t.Errorf("request cancellation at %s, want 10s", elapsed)
					}
					<-siteClosed
					<-odClosed
					if mode == "handler_timeout" {
						if response := <-readDone; response != "" {
							t.Errorf("forced Close returned HTTP response %q", response)
						}
						close(releaseHandler)
					} else {
						if shutdownChannelClosed(l.closed) {
							t.Error("listener returned before DB cleanup")
						}
						close(releaseListener)
						close(releaseHandler)
					}
				}
				err := <-result
				switch mode {
				case "graceful":
					if err != nil || baseCtx.Err() == nil || time.Since(r.t0) >= time.Second {
						t.Errorf("early drain result %v, elapsed %s", err, time.Since(r.t0))
					}
					if response := <-readDone; !strings.Contains(response, "200 OK") {
						t.Errorf("graceful response %q", response)
					}
				case "handler_timeout":
					if !errors.Is(err, errCoordinatorReported) || !errors.Is(err, context.DeadlineExceeded) {
						t.Errorf("forced drain result %v", err)
					}
					close(r.diagnostics)
					found := false
					for event := range r.diagnostics {
						if event == "coordinator error phase=shutdown category=deadline_exceeded" {
							found = true
						}
					}
					if !found {
						t.Error("missing HTTP shutdown deadline diagnostic")
					}
				case "stuck_listener":
					if !errors.Is(err, errCoordinatorReported) {
						t.Errorf("stuck listener result %v", err)
					}
				}
			})
		})
	}
}

func TestShutdownParallelPools(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newProductionRuntime()
		siteAbort, odAbort := make(chan struct{}), make(chan struct{})
		siteClose, odClose := make(chan struct{}), make(chan struct{})
		releaseSITE, releaseOD, releaseClose := make(chan struct{}), make(chan struct{}), make(chan struct{})
		r.site = runtimePool{func() { close(siteAbort); <-releaseSITE }, func() { close(siteClose); <-releaseClose }}
		r.od = runtimePool{func() { close(odAbort); <-releaseOD }, func() { close(odClose) }}
		result := make(chan error, 1)
		go func() { _, err := r.shutdown(nil, nil); result <- err }()
		<-siteAbort
		<-odAbort
		synctest.Wait()
		if shutdownChannelClosed(siteClose) || shutdownChannelClosed(odClose) {
			t.Error("pool closed before owner returned")
		}
		close(releaseSITE)
		<-siteClose
		close(releaseOD)
		<-odClose
		err := <-result
		if !errors.Is(err, errCoordinatorReported) || !strings.Contains(err.Error(), string(shutdownSITEPoolClose)) {
			t.Errorf("pending SITE close result = %v", err)
		}
		close(releaseClose)
		synctest.Wait()
		close(r.diagnostics)
		var events []string
		for event := range r.diagnostics {
			events = append(events, event)
		}
		if !strings.Contains(strings.Join(events, "\n"), "database pool closed: OD") || strings.Contains(strings.Join(events, "\n"), "database pool closed: SITE") {
			t.Errorf("pool completion markers = %v", events)
		}
	})
}

func shutdownChannelClosed(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func TestShutdownRejectsLateQueuedResult(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newProductionRuntime()
		results := make(chan shutdownStageResult, 1)
		cutoff := time.Now().Add(time.Second)
		<-time.After(2 * time.Second)
		results <- shutdownStageResult{stage: shutdownSITEPoolClose, completedAt: time.Now()}
		confirmed, err := r.collectShutdown(results, []shutdownStage{shutdownSITEPoolClose}, cutoff)
		if confirmed || err == nil {
			t.Fatalf("late result confirmed: %t, err %v", confirmed, err)
		}
	})
}

func TestShutdownBindHandoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newProductionRuntime()
		site, od := 0, 0
		r.site = runtimePool{func() { site++ }, func() { site++ }}
		r.od = runtimePool{func() { od++ }, func() { od++ }}
		startup, cancel := context.WithCancel(context.Background())
		defer cancel()
		signals := make(chan os.Signal)
		defer r.watchSignals(runtimeDeps{signals: signals}, cancel)()
		l := &shutdownListener{make(chan net.Conn), make(chan struct{}), make(chan struct{}), func() {}}
		_, err := r.serveHTTP("", func(string, string) (net.Listener, error) {
			signals <- syscall.SIGTERM
			<-startup.Done()
			return l, nil
		}, func() (http.Handler, error) { return http.NewServeMux(), nil })
		if !errors.Is(err, errCoordinatorReported) || !errors.Is(err, context.Canceled) || site != 2 || od != 2 || !shutdownChannelClosed(l.closed) || shutdownChannelClosed(l.accepting) {
			t.Errorf("handoff err=%v SITE=%d OD=%d listener closed=%t", err, site, od, shutdownChannelClosed(l.closed))
		}
	})
}

func TestShutdownFailureReporting(t *testing.T) {
	previous := slog.Default()
	defer slog.SetDefault(previous)
	var output bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&output, nil)))
	loadErr := errors.New("config fixture")
	err := runWith(func() (config.Config, error) { return config.Config{}, loadErr }, runtimeDeps{})
	code := 0
	reportServerFailure(err, func(status int) { code = status })
	if !errors.Is(err, loadErr) || code != 1 || !strings.Contains(output.String(), "server stopped with error") {
		t.Fatalf("config failure err=%v code=%d log=%q", err, code, output.String())
	}
	output.Reset()
	code = 0
	err = runWith(func() (config.Config, error) {
		return config.Config{DBTransport: config.TransportProduction, CRMSource: "invalid"}, nil
	}, runtimeDeps{signals: make(chan os.Signal)})
	if err == nil || errors.Is(err, errCoordinatorReported) {
		t.Fatalf("pre-coordinator production failure = %v", err)
	}
	reportServerFailure(err, func(status int) { code = status })
	if code != 1 || !strings.Contains(output.String(), "invalid CRM source") {
		t.Errorf("pre-coordinator production failure code=%d log=%q", code, output.String())
	}
	output.Reset()
	code = 0
	reportServerFailure(fmt.Errorf("wrapped: %w", errCoordinatorReported), func(status int) { code = status })
	if code != 1 || output.Len() != 0 {
		t.Errorf("coordinator failure code=%d log=%q", code, output.String())
	}
}

type shutdownFailingListener struct {
	net.Listener
	err error
}

func (l shutdownFailingListener) Accept() (net.Conn, error) { return nil, l.err }

func TestShutdownCoordinatorDiagnostics(t *testing.T) {
	const secret = "synthetic-password-for-diagnostic-test"
	unknown := errors.New(secret)
	for _, tc := range []struct {
		phase, category string
		cause           error
	}{
		{"prepare_http", "failed", unknown},
		{"bind_http", "address_in_use", fmt.Errorf("%s: %w", secret, syscall.EADDRINUSE)},
		{"serve", "failed", unknown},
	} {
		t.Run(tc.phase, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				previous := slog.Default()
				defer slog.SetDefault(previous)
				var output bytes.Buffer
				slog.SetDefault(slog.New(slog.NewTextHandler(&output, nil)))
				r := newProductionRuntime()
				r.site = runtimePool{abort: func() {}, close: func() {}}
				r.od = r.site
				listener := &shutdownListener{closed: make(chan struct{}), beforeClose: func() {}}
				err := r.run("", func(string, string) (net.Listener, error) {
					if tc.phase == "bind_http" {
						return nil, tc.cause
					}
					return shutdownFailingListener{Listener: listener, err: tc.cause}, nil
				}, func() (http.Handler, error) {
					if tc.phase == "prepare_http" {
						return nil, tc.cause
					}
					return http.NewServeMux(), nil
				})
				if !errors.Is(err, errCoordinatorReported) || !errors.Is(err, tc.cause) {
					t.Fatalf("unexpected coordinator error: %v", err)
				}
				want := "coordinator error phase=" + tc.phase + " category=" + tc.category
				logs := output.String()
				if !strings.Contains(logs, want) || strings.Contains(logs, secret) {
					t.Errorf("want safe diagnostic %q, got %q", want, logs)
				}
				code := 0
				reportServerFailure(err, func(status int) { code = status })
				if code != 1 || output.String() != logs {
					t.Errorf("coordinator error exit code = %d, log changed = %t", code, output.String() != logs)
				}
			})
		})
	}
}

func TestShutdownCoordinatorFullDiagnosticsQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newProductionRuntime()
		siteClosed, odClosed := false, false
		r.site = runtimePool{abort: func() {}, close: func() { siteClosed = true }}
		r.od = runtimePool{abort: func() {}, close: func() { odClosed = true }}
		for range cap(r.diagnostics) {
			r.diagnostics.publish("queued")
		}
		bindErr := syscall.EADDRINUSE
		_, err := r.serveHTTP("", func(string, string) (net.Listener, error) {
			return nil, bindErr
		}, func() (http.Handler, error) {
			return http.NewServeMux(), nil
		})
		if !errors.Is(err, errCoordinatorReported) || !errors.Is(err, bindErr) || !siteClosed || !odClosed {
			t.Errorf("error = %v, SITE closed = %t, OD closed = %t", err, siteClosed, odClosed)
		}
		if elapsed := time.Since(r.t0); elapsed != 0 {
			t.Errorf("full diagnostics queue delayed cleanup by %s", elapsed)
		}
	})
}

type shutdownBlockedWriter struct {
	entered chan struct{}
	release chan struct{}
}

func (w shutdownBlockedWriter) Write(p []byte) (int, error) {
	if !shutdownChannelClosed(w.entered) {
		close(w.entered)
	}
	<-w.release
	return len(p), nil
}

func TestShutdownBlockedWriter(t *testing.T) {
	for _, holdPool := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			previous := slog.Default()
			writer := shutdownBlockedWriter{make(chan struct{}), make(chan struct{})}
			slog.SetDefault(slog.New(slog.NewTextHandler(writer, nil)))
			defer slog.SetDefault(previous)
			defer close(writer.release)
			r := newProductionRuntime()
			releasePool := make(chan struct{})
			r.site = runtimePool{abort: func() {}, close: func() {
				if holdPool {
					<-releasePool
				}
			}}
			r.od = runtimePool{abort: func() {}, close: func() {}}
			bindErr := errors.New("synthetic bind failure")
			result := make(chan error, 1)
			go func() {
				result <- r.run("", func(string, string) (net.Listener, error) { return nil, bindErr }, func() (http.Handler, error) {
					return http.NewServeMux(), nil
				})
			}()
			<-writer.entered
			err := <-result
			close(releasePool)
			if !errors.Is(err, errCoordinatorReported) || !errors.Is(err, bindErr) {
				t.Errorf("coordinator result %v", err)
			}
			want := shutdownDeliverySlack
			if holdPool {
				want = 4500 * time.Millisecond
			}
			if elapsed := time.Since(r.t0); elapsed != want {
				t.Errorf("return elapsed %s, want %s", elapsed, want)
			}
		})
	}
}
