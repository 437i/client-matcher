//go:build unix

package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/adapters/inbound/http/handlers"
	sitePG "github.com/437i/client-matcher/backend/internal/adapters/outbound/site/postgres"
	"github.com/437i/client-matcher/backend/internal/platform/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	shutdownDeliveryChildEnv = "CLIENT_MATCHER_SHUTDOWN_DELIVERY_CHILD"
	shutdownDeliveryReady    = "READY\n"
	shutdownDeliveryACK      = 0x01
)

func TestProductionShutdownDelivery(t *testing.T) {
	if os.Getenv(shutdownDeliveryChildEnv) == "1" {
		runShutdownDeliveryChild(t)
		return
	}

	deadline := time.Now().Add(10 * time.Second)
	if testDeadline, ok := t.Deadline(); ok {
		deadline = minDeadline(deadline, testDeadline)
	}
	workDeadline := deadline.Add(-2 * time.Second)
	ctx, cancel := context.WithDeadline(t.Context(), workDeadline)
	defer cancel()
	ackRead, ackWrite := shutdownDeliveryPipe(t)
	readyRead, readyWrite := shutdownDeliveryPipe(t)
	logPath := filepath.Join(t.TempDir(), "delivery.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()

	cmd := exec.Command(os.Args[0], "-test.run=^TestProductionShutdownDelivery$", "-test.timeout=10s")
	// The race runtime's exit sleep would consume the reap budget without testing the watcher.
	cmd.Env = []string{shutdownDeliveryChildEnv + "=1", "GORACE=atexit_sleep_ms=0"}
	cmd.ExtraFiles = []*os.File{ackWrite, readyWrite}
	cmd.Stdout, cmd.Stderr = logFile, logFile
	if err := cmd.Start(); err != nil {
		t.Fatalf("start Delivery child: %v", err)
	}
	child := &productionTestChild{cmd: cmd, done: make(chan struct{})}
	var waitErr error
	var waitedAt time.Time
	go func() {
		waitErr = cmd.Wait()
		waitedAt = time.Now()
		close(child.done)
	}()
	var readers sync.WaitGroup
	defer func() {
		ackRead.Close()
		readyRead.Close()
		cleanup, stop := context.WithDeadline(context.Background(), deadline)
		defer stop()
		stopProductionTestChild(cleanup, t, child)
		readers.Wait()
		if t.Failed() {
			output, err := os.ReadFile(logPath)
			if err != nil {
				t.Errorf("read Delivery child stdout/stderr: %v", err)
			}
			t.Logf("Delivery child stdout/stderr:\n%s", output)
		}
	}()
	if err := ackWrite.Close(); err != nil {
		t.Fatalf("close parent ACK writer: %v", err)
	}
	if err := readyWrite.Close(); err != nil {
		t.Fatalf("close parent READY writer: %v", err)
	}

	ready := make(chan error, 1)
	readers.Go(func() {
		var line [len(shutdownDeliveryReady)]byte
		if _, err := io.ReadFull(readyRead, line[:]); err != nil {
			ready <- err
			return
		}
		if string(line[:]) != shutdownDeliveryReady {
			ready <- fmt.Errorf("unexpected READY line %q", line)
			return
		}
		ready <- nil
	})

	type ackResult struct {
		at  time.Time
		err error
	}
	ack := make(chan ackResult, 1)
	ackReaderStarted := make(chan struct{})
	readers.Go(func() {
		var data [1]byte
		close(ackReaderStarted)
		_, err := io.ReadFull(ackRead, data[:])
		at := time.Now()
		if err == nil && data[0] != shutdownDeliveryACK {
			err = fmt.Errorf("unexpected ACK byte %#x", data[0])
		}
		if err == nil {
			n, readErr := io.ReadFull(ackRead, data[:])
			if n != 0 || readErr != io.EOF {
				err = fmt.Errorf("expected EOF after ACK, got %d extra bytes: %v", n, readErr)
			}
		}
		ack <- ackResult{at: at, err: err}
	})

	select {
	case err := <-ready:
		if err != nil {
			t.Fatalf("read Delivery READY: %v", err)
		}
	case <-child.done:
		t.Fatalf("Delivery child exited before READY: %v", waitErr)
	case <-ctx.Done():
		t.Fatalf("wait for Delivery READY: %v", ctx.Err())
	}
	select {
	case <-ackReaderStarted:
	case <-ctx.Done():
		t.Fatalf("start Delivery ACK reader: %v", ctx.Err())
	}
	select {
	case <-child.done:
		t.Fatalf("Delivery child exited before SIGTERM: %v", waitErr)
	default:
	}
	tSend := time.Now()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("send SIGTERM to Delivery child: %v", err)
	}
	var latency time.Duration
	select {
	case result := <-ack:
		if result.err != nil {
			t.Fatalf("read Delivery ACK: %v", result.err)
		}
		latency = result.at.Sub(tSend)
		if latency < 0 {
			t.Fatalf("Delivery ACK arrived before SIGTERM: %s", latency)
		}
	case <-ctx.Done():
		t.Fatalf("wait for Delivery ACK and EOF: %v", ctx.Err())
	}
	select {
	case <-child.done:
		if waitErr != nil || waitedAt.After(workDeadline) {
			t.Fatalf("Delivery child exit after SIGTERM took %s: %v", waitedAt.Sub(tSend), waitErr)
		}
	case <-ctx.Done():
		t.Fatalf("wait for Delivery child exit: %v", ctx.Err())
	}
	t.Logf("SIGTERM ACK latency=%s, child reaped pid=%d after %s", latency, cmd.Process.Pid, waitedAt.Sub(tSend))
	if shutdownDeliveryTimingEnabled() && latency > shutdownDeliverySlack {
		t.Fatalf("SIGTERM ACK took %s, want <= %s", latency, shutdownDeliverySlack)
	}
}

func shutdownDeliveryPipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		read.Close()
		write.Close()
	})
	return read, write
}

func shutdownDeliveryTimingEnabled() bool {
	if os.Getenv("CLIENT_MATCHER_SHUTDOWN_DELIVERY_TIMING") != "1" {
		return false
	}
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range info.Settings {
			if setting.Key == "-race" && setting.Value == "true" {
				return false
			}
		}
	}
	return true
}

func runShutdownDeliveryChild(t *testing.T) {
	t.Helper()
	const ackFD = 3
	if err := syscall.SetNonblock(ackFD, true); err != nil {
		t.Fatalf("set Delivery ACK FD nonblocking: %v", err)
	}
	defer syscall.Close(ackFD)
	ready := os.NewFile(4, "delivery-ready")
	defer ready.Close()
	r := newProductionRuntime()
	callbackDone := make(chan struct{})
	var written int
	var writeErr error
	stop := r.watchSignals(runtimeDeps{afterT0: func(time.Time) {
		defer close(callbackDone)
		// A raw write keeps a full or broken pipe from parking the callback.
		written, writeErr = syscall.Write(ackFD, []byte{shutdownDeliveryACK})
	}}, func() {})
	defer stop()
	if _, err := ready.WriteString(shutdownDeliveryReady); err != nil {
		t.Fatalf("write Delivery READY: %v", err)
	}
	<-callbackDone
	if written != 1 || writeErr != nil {
		t.Fatalf("write Delivery ACK: wrote %d bytes: %v", written, writeErr)
	}
}

const shutdownIOChildEnv = "CLIENT_MATCHER_SHUTDOWN_IO_CHILD"

const shutdownForcedChildEnv = "CLIENT_MATCHER_SHUTDOWN_FORCED_CHILD"

func TestProductionShutdownIO(t *testing.T) {
	if path := os.Getenv(shutdownForcedChildEnv); path != "" {
		runShutdownForcedChild(t, path)
		return
	}
	if path := os.Getenv(shutdownIOChildEnv); path != "" {
		runShutdownIOChild(t, path)
		return
	}
	if os.Getenv("CLIENT_MATCHER_DIRECT_INTEGRATION") != "1" {
		t.Skip("requires disposable SITE 10.23 and OD 16.15 on loopback ports 55410 and 55416")
	}
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "PG") {
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Run("runWith", func(t *testing.T) {
		t.Run("graceful", func(t *testing.T) { testShutdownIO(t, false) })
		t.Run("forced", func(t *testing.T) { testShutdownIO(t, true) })
	})
	t.Run("forced_cleanup", func(t *testing.T) { testShutdownIOProcess(t, true, shutdownForcedChildEnv) })
	t.Run("pool_independence", func(t *testing.T) {
		for _, held := range []string{"SITE", "OD"} {
			t.Run("held_"+held, func(t *testing.T) { testShutdownPoolIndependence(t, held) })
		}
	})
}

func runShutdownIOChild(t *testing.T, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg config.Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	const ackFD = 3
	if err := syscall.SetNonblock(ackFD, true); err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(ackFD)
	events := os.NewFile(4, "shutdown-io-events")
	defer events.Close()
	ack := make(chan error, 1)
	deps := runtimeDeps{
		listen: func(_, addr string) (net.Listener, error) {
			listener, err := net.Listen("tcp4", addr)
			if err != nil {
				return nil, err
			}
			if _, err := fmt.Fprintf(events, "READY %s\n", listener.Addr()); err != nil {
				listener.Close()
				return nil, err
			}
			return listener, nil
		},
		afterT0: func(time.Time) {
			n, err := syscall.Write(ackFD, []byte{shutdownDeliveryACK})
			if n != 1 && err == nil {
				err = io.ErrShortWrite
			}
			ack <- err
		},
	}
	err = runWith(func() (config.Config, error) { return cfg, nil }, deps)
	forced := shutdownIOForcedError(err)
	if err != nil && !forced {
		t.Fatalf("runWith: %v", err)
	}
	select {
	case err := <-ack:
		if err != nil {
			t.Fatalf("write SIGTERM ACK: %v", err)
		}
	case <-t.Context().Done():
		t.Fatal("missing SIGTERM ACK callback")
	}
	if forced {
		if _, err := fmt.Fprintln(events, "FORCED_DRAIN"); err != nil {
			t.Fatal(err)
		}
		t.Errorf("expected coordinator result: %v", err)
	}
}

func shutdownIOForcedError(err error) bool {
	if !errors.Is(err, errCoordinatorReported) {
		return false
	}
	var drainMarker bool
	var allowed func(error) bool
	allowed = func(err error) bool {
		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			for _, part := range joined.Unwrap() {
				if !allowed(part) {
					return false
				}
			}
			return true
		}
		if err == errCoordinatorReported {
			return true
		}
		if errors.Unwrap(err) == nil && err.Error() == "HTTP drain failed or exceeded deadline" {
			drainMarker = true
			return true
		}
		return errors.Is(err, context.DeadlineExceeded) && err.Error() == "http_shutdown: context deadline exceeded"
	}
	return allowed(err) && drainMarker
}

type shutdownIOFixture struct {
	admin  *pgx.Conn
	config config.DBConfig
}

type shutdownIORequestResult struct {
	status int
	err    error
	body   []byte
	at     time.Time
}

func validateForcedShutdownRequest(result shutdownIORequestResult, tAck time.Time) error {
	if result.at.Before(tAck.Add(shutdownTimeout)) {
		return fmt.Errorf("forced request completed before full drain: elapsed from ACK=%s", result.at.Sub(tAck))
	}
	if result.status == 0 {
		if result.err == nil {
			return errors.New("transport ended without an HTTP status or error")
		}
		if errors.Is(result.err, context.Canceled) || errors.Is(result.err, context.DeadlineExceeded) {
			return fmt.Errorf("forced request ended due to client context: %w", result.err)
		}
		return nil
	}
	if result.status != 499 || result.err != nil {
		return fmt.Errorf("unexpected forced request result: status=%d error=%v", result.status, result.err)
	}
	var body handlers.ErrorResponse
	if err := json.Unmarshal(result.body, &body); err != nil {
		return fmt.Errorf("decode HTTP 499 response: %w", err)
	}
	if body.Code != "request_canceled" {
		return fmt.Errorf("HTTP 499 error code=%q, want %q", body.Code, "request_canceled")
	}
	return nil
}

func TestValidateForcedShutdownRequest(t *testing.T) {
	tAck := time.Now()
	fullDrain := tAck.Add(shutdownTimeout)
	tests := []struct {
		name   string
		result shutdownIORequestResult
		wantOK bool
	}{
		{name: "transport error after full drain", result: shutdownIORequestResult{err: syscall.ECONNRESET, at: fullDrain}, wantOK: true},
		{name: "HTTP 499 request canceled after full drain", result: shutdownIORequestResult{status: 499, body: []byte(`{"code":"request_canceled","message":"Запрос отменён"}`), at: fullDrain}, wantOK: true},
		{name: "HTTP 499 wrong error code", result: shutdownIORequestResult{status: 499, body: []byte(`{"code":"other","message":"Запрос отменён"}`), at: fullDrain}},
		{name: "HTTP 504", result: shutdownIORequestResult{status: http.StatusGatewayTimeout, body: []byte(`{"code":"timeout","message":"Превышено время ожидания"}`), at: fullDrain}},
		{name: "other HTTP status", result: shutdownIORequestResult{status: http.StatusServiceUnavailable, body: []byte(`{"code":"unavailable","message":"Сервис завершается"}`), at: fullDrain}},
		{name: "HTTP 499 before full drain", result: shutdownIORequestResult{status: 499, body: []byte(`{"code":"request_canceled"}`), at: fullDrain.Add(-time.Nanosecond)}},
		{name: "client context canceled", result: shutdownIORequestResult{err: context.Canceled, at: fullDrain}},
		{name: "client context deadline exceeded", result: shutdownIORequestResult{err: context.DeadlineExceeded, at: fullDrain}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateForcedShutdownRequest(test.result, tAck)
			if (err == nil) != test.wantOK {
				t.Fatalf("validateForcedShutdownRequest() error=%v, wantOK=%t", err, test.wantOK)
			}
		})
	}
}

func newShutdownIOFixture(t *testing.T, ctx context.Context, deadline time.Time, port string, version int) shutdownIOFixture {
	t.Helper()
	return newShutdownIOFixtureWithCleanupGuard(t, ctx, deadline, port, version, func() bool { return true })
}

func newShutdownIOFixtureWithCleanupGuard(t *testing.T, ctx context.Context, deadline time.Time, port string, version int, canDrop func() bool) shutdownIOFixture {
	t.Helper()
	var random [8]byte
	if _, err := rand.Read(random[:]); err != nil {
		t.Fatal(err)
	}
	name := "cm_shutdown_" + hex.EncodeToString(random[:])
	role := name + "_role"
	databaseSQL, roleSQL := pgx.Identifier{name}.Sanitize(), pgx.Identifier{role}.Sanitize()
	dsn := "postgres://postgres:synthetic@127.0.0.1:" + port
	admin, err := pgx.Connect(ctx, dsn+"/postgres?sslmode=disable")
	if err != nil {
		t.Fatalf("connect to synthetic PostgreSQL on %s: %v", port, err)
	}
	t.Cleanup(func() { _ = admin.PgConn().Conn().Close() })
	var actual int
	if err := admin.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&actual); err != nil || actual != version {
		t.Fatalf("fixture port %s version=%d, want %d: %v", port, actual, version, err)
	}
	if _, err := admin.Exec(ctx, "CREATE ROLE "+roleSQL+" LOGIN PASSWORD 'synthetic'"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !canDrop() {
			t.Errorf("leaving fixture role %s because the child was not reaped", role)
			return
		}
		cleanup, cancel := context.WithDeadline(context.Background(), deadline)
		defer cancel()
		var remaining bool
		err := admin.QueryRow(cleanup, "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE usename=$1)", role).Scan(&remaining)
		if err != nil || remaining {
			t.Errorf("cannot confirm absence of sessions before dropping %s: remaining=%t, %v", role, remaining, err)
			return
		}
		if _, err := admin.Exec(cleanup, "DROP ROLE IF EXISTS "+roleSQL); err != nil {
			t.Error(err)
		}
	})
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+databaseSQL+" TEMPLATE template0"); err != nil {
		t.Fatal(err)
	}
	fixture := shutdownIOFixture{admin: admin, config: config.DBConfig{
		Host: "127.0.0.1", Port: port, Name: name, User: role, Password: "synthetic", SSLMode: "disable",
	}}
	t.Cleanup(func() {
		if !canDrop() {
			t.Errorf("leaving fixture database %s because the child was not reaped", name)
			return
		}
		cleanup, cancel := context.WithDeadline(context.Background(), deadline)
		defer cancel()
		if t.Failed() {
			_, err := admin.Exec(cleanup, "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname=$1 AND usename=$2", name, role)
			if err != nil {
				t.Errorf("terminate remaining fixture sessions: %v", err)
			}
		}
		if err := fixture.waitSessions(cleanup); err != nil {
			t.Errorf("before dropping fixture database %s: %v", name, err)
			return
		}
		if _, err := admin.Exec(cleanup, "DROP DATABASE IF EXISTS "+databaseSQL); err != nil {
			t.Error(err)
		}
	})
	setup, err := pgx.Connect(ctx, dsn+"/"+name+"?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = setup.PgConn().Conn().Close() })
	defer setup.PgConn().Conn().Close()
	if version == 160015 {
		_, err = setup.Exec(ctx, "CREATE SCHEMA apps AUTHORIZATION "+roleSQL)
	} else {
		_, err = setup.Exec(ctx, "CREATE TABLE public.children(id bigint PRIMARY KEY, title text, birthday timestamp); "+
			"INSERT INTO public.children VALUES (1, 'Синтетический Клиент', '2020-01-01'); "+
			"GRANT USAGE ON SCHEMA public TO "+roleSQL+"; GRANT SELECT(id,title,birthday) ON public.children TO "+roleSQL)
	}
	if err != nil {
		t.Fatal(err)
	}
	return fixture
}

func (f shutdownIOFixture) waitSessions(ctx context.Context) error {
	return pollShutdownIO(ctx, func() (bool, error) {
		var remaining bool
		err := f.admin.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE datname=$1 AND usename=$2)", f.config.Name, f.config.User).Scan(&remaining)
		return !remaining, err
	})
}

func pollShutdownIO(ctx context.Context, check func() (bool, error)) error {
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		ready, err := check()
		if ready || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	return ctx.Err()
}

func testShutdownIO(t *testing.T, forced bool) {
	testShutdownIOProcess(t, forced, shutdownIOChildEnv)
}

func testShutdownIOProcess(t *testing.T, forced bool, childEnv string) {
	instrumented := childEnv == shutdownForcedChildEnv
	deadline := time.Now().Add(90 * time.Second)
	if testDeadline, ok := t.Deadline(); ok {
		deadline = minDeadline(deadline, testDeadline)
	}
	workDeadline := deadline.Add(-10 * time.Second)
	ctx, cancel := context.WithDeadline(t.Context(), workDeadline)
	defer cancel()
	site := newShutdownIOFixture(t, ctx, deadline, "55410", 100023)
	od := newShutdownIOFixture(t, ctx, deadline, "55416", 160015)
	if forced && !instrumented {
		// A backend waiting on the table lock must detect the closed client socket.
		role := pgx.Identifier{od.config.User}.Sanitize()
		if _, err := od.admin.Exec(ctx, "ALTER ROLE "+role+" SET client_connection_check_interval = '100ms'"); err != nil {
			t.Fatalf("enable disconnect detection for the OD fixture role: %v", err)
		}
	}

	dir := t.TempDir()
	crmPath := filepath.Join(dir, "crm.csv")
	if err := os.WriteFile(crmPath, []byte("id,title,birthday,clinic\n1,Синтетический Клиент,2020-01-01,\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{
		DBTransport: config.TransportProduction, CRMSource: config.CRMCSV, SiteSource: config.SitePostgres,
		SiteDB: site.config, DB: od.config, CSV: config.CSVConfig{CRMPath: crmPath},
		Server: config.ServerConfig{Addr: "127.0.0.1:0"},
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "fixture.json")
	if err := os.WriteFile(configPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(dir, "child.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	ackRead, ackWrite := shutdownDeliveryPipe(t)
	eventRead, eventWrite := shutdownDeliveryPipe(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestProductionShutdownIO$", "-test.timeout=90s")
	cmd.Env = []string{childEnv + "=" + configPath, "GIN_MODE=release", "GORACE=atexit_sleep_ms=0"}
	cmd.ExtraFiles = []*os.File{ackWrite, eventWrite}
	cmd.Stdout, cmd.Stderr = logFile, logFile
	startup, cancelStartup := context.WithDeadline(ctx, minDeadline(workDeadline, time.Now().Add(60*time.Second)))
	defer cancelStartup()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	child := &productionTestChild{cmd: cmd, done: make(chan struct{})}
	var waitErr error
	var waitedAt time.Time
	go func() {
		waitErr = cmd.Wait()
		waitedAt = time.Now()
		close(child.done)
	}()
	var readers sync.WaitGroup
	var events []string
	var receipts []time.Time
	var tSend, tAck time.Time
	defer func() {
		cancel()
		_ = ackRead.Close()
		_ = eventRead.Close()
		cleanup, stop := context.WithDeadline(context.Background(), deadline)
		defer stop()
		reaped := stopProductionTestChild(cleanup, t, child)
		readers.Wait()
		if t.Failed() {
			output, err := os.ReadFile(logPath)
			if reaped {
				t.Logf("child exit=%v, Wait=%v", waitErr, waitedAt)
			}
			if instrumented {
				t.Logf("t_send=%v ACK=%v event receipts=%v", tSend, tAck, receipts)
			}
			t.Logf("child pid=%d reaped=%t, FD 4=%q, read log=%v\nstdout/stderr:\n%s", cmd.Process.Pid, reaped, events, err, output)
		}
	}()
	if err := errors.Join(ackWrite.Close(), eventWrite.Close()); err != nil {
		t.Fatal(err)
	}
	ready := make(chan string, 1)
	eventsDone := make(chan error, 1)
	readers.Go(func() {
		scanner := bufio.NewScanner(eventRead)
		limit := 2
		if instrumented {
			limit = shutdownForcedEventCount
		}
		for scanner.Scan() {
			at := time.Now()
			if len(events) == limit {
				eventsDone <- errors.New("unexpected additional FD 4 event")
				return
			}
			events = append(events, scanner.Text())
			receipts = append(receipts, at)
			if len(events) == 1 {
				ready <- events[0]
			}
		}
		eventsDone <- scanner.Err()
	})
	ackStarted, ack := make(chan struct{}), make(chan error, 1)
	ackEOF := make(chan error, 1)
	readers.Go(func() {
		close(ackStarted)
		var value [1]byte
		_, err := io.ReadFull(ackRead, value[:])
		tAck = time.Now()
		if err == nil && value[0] != shutdownDeliveryACK {
			err = fmt.Errorf("unexpected ACK byte %#x", value[0])
		}
		ack <- err
		if instrumented && err == nil {
			_, err := io.ReadFull(ackRead, value[:])
			if err != io.EOF {
				ackEOF <- fmt.Errorf("expected EOF after one ACK: %v", err)
				return
			}
			ackEOF <- nil
		}
	})

	var address string
	select {
	case line := <-ready:
		value, ok := strings.CutPrefix(line, "READY ")
		host, _, err := net.SplitHostPort(value)
		if !ok || err != nil || host != "127.0.0.1" {
			t.Fatalf("invalid FD 4 listener announcement %q", line)
		}
		address = value
	case <-child.done:
		t.Fatalf("child exited before announcing listener: %v", waitErr)
	case <-startup.Done():
		t.Fatal(startup.Err())
	}
	transport := &http.Transport{DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport}
	get := func(ctx context.Context, path string, cancellationBody *[]byte) (int, error) {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+path, nil)
		if err != nil {
			return 0, err
		}
		response, err := client.Do(request)
		if err != nil {
			return 0, err
		}
		defer response.Body.Close()
		if cancellationBody != nil && response.StatusCode == 499 {
			*cancellationBody, err = io.ReadAll(response.Body)
			return response.StatusCode, err
		}
		if instrumented && path == "/healthz" && response.StatusCode == http.StatusOK {
			var body map[string]string
			err := json.NewDecoder(response.Body).Decode(&body)
			if err == nil && (len(body) != 1 || body["status"] != "ok") {
				err = fmt.Errorf("unexpected health response: %v", body)
			}
			return response.StatusCode, err
		}
		_, err = io.Copy(io.Discard, response.Body)
		return response.StatusCode, err
	}
	if err := pollShutdownIO(startup, func() (bool, error) {
		select {
		case <-child.done:
			return false, fmt.Errorf("child exited before HTTP readiness: %v", waitErr)
		default:
		}
		probe, stop := context.WithTimeout(startup, time.Second)
		defer stop()
		status, err := get(probe, "/healthz", nil)
		return status == http.StatusOK && err == nil, nil
	}); err != nil {
		t.Fatalf("HTTP readiness: %v", err)
	}
	cancelStartup()

	lockConn, err := pgx.Connect(ctx, "postgres://postgres:synthetic@127.0.0.1:55416/"+od.config.Name+"?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer lockConn.PgConn().Conn().Close()
	tx, err := lockConn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, stop := context.WithDeadline(context.Background(), deadline)
		defer stop()
		if err := tx.Rollback(cleanup); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
			t.Errorf("release DB lock: %v", err)
		}
	}()
	if _, err := tx.Exec(ctx, "LOCK TABLE apps.client_links IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	request := make(chan shutdownIORequestResult, 1)
	readers.Go(func() {
		var result shutdownIORequestResult
		var cancellationBody *[]byte
		if forced && !instrumented {
			cancellationBody = &result.body
		}
		result.status, result.err = get(ctx, "/api/v1/links", cancellationBody)
		result.at = time.Now()
		request <- result
	})
	blocked := func(checkCtx context.Context) (bool, error) {
		var waiting bool
		err := od.admin.QueryRow(checkCtx,
			"SELECT EXISTS (SELECT FROM pg_stat_activity WHERE datname=$1 AND usename=$2 AND wait_event_type='Lock' AND query LIKE 'SELECT % FROM client_links%' AND $3::integer = ANY(pg_blocking_pids(pid)))",
			od.config.Name, od.config.User, lockConn.PgConn().PID()).Scan(&waiting)
		return waiting, err
	}
	if err := pollShutdownIO(ctx, func() (bool, error) {
		select {
		case result := <-request:
			return false, fmt.Errorf("links request returned before acquiring DB wait: %+v", result)
		case <-child.done:
			return false, fmt.Errorf("child exited before DB wait: %v", waitErr)
		default:
			return blocked(ctx)
		}
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ackStarted:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if !time.Now().Add(shutdownTimeout + 3*time.Second).Before(workDeadline) {
		t.Fatal("insufficient time for shutdown assertions")
	}
	tSend = time.Now()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	shutdownDeadline := tSend.Add(shutdownTimeout + 3*time.Second)
	shutdown, cancelShutdown := context.WithDeadline(ctx, shutdownDeadline)
	defer cancelShutdown()
	select {
	case err := <-ack:
		if err != nil {
			t.Fatalf("read SIGTERM ACK: %v", err)
		}
	case <-child.done:
		t.Fatalf("child exited before ACK: %v", waitErr)
	case <-shutdown.Done():
		t.Fatalf("wait for SIGTERM ACK: %v", shutdown.Err())
	}
	if err := pollShutdownIO(shutdown, func() (bool, error) {
		probe, stop := context.WithTimeout(shutdown, 500*time.Millisecond)
		defer stop()
		status, err := get(probe, "/healthz", nil)
		if err == nil && status != http.StatusOK && status != http.StatusServiceUnavailable {
			return false, fmt.Errorf("unexpected HTTP status after SIGTERM: %d", status)
		}
		return errors.Is(err, syscall.ECONNREFUSED), nil
	}); err != nil {
		t.Fatalf("fresh HTTP request never observed closed listener: %v", err)
	}
	if forced {
		// Observe SQL near the end of the drain while the parent still owns the lock.
		nearDrain := time.NewTimer(time.Until(tSend.Add(shutdownTimeout - 500*time.Millisecond)))
		defer nearDrain.Stop()
		select {
		case result := <-request:
			t.Fatalf("links request returned before full drain: %+v", result)
		case <-nearDrain.C:
		case <-shutdown.Done():
			t.Fatal(shutdown.Err())
		}
		if waiting, err := blocked(shutdown); err != nil || !waiting {
			t.Fatalf("links request no longer waiting for DB lock near drain deadline: waiting=%t, %v", waiting, err)
		}
	} else {
		if err := tx.Rollback(shutdown); err != nil {
			t.Fatal(err)
		}
	}

	select {
	case result := <-request:
		if forced && !instrumented {
			if err := validateForcedShutdownRequest(result, tAck); err != nil {
				t.Fatalf("expected forced interruption after full drain: %v", err)
			}
			t.Logf("forced request ended: status=%d elapsed from ACK=%s", result.status, result.at.Sub(tAck))
		} else if forced {
			if result.status != 0 || result.err == nil || errors.Is(result.err, context.DeadlineExceeded) ||
				errors.Is(result.err, context.Canceled) || result.at.Before(tSend.Add(shutdownTimeout)) {
				t.Fatalf("expected forced interruption after full drain: status=%d elapsed=%s error=%v", result.status, result.at.Sub(tSend), result.err)
			}
		} else if result.status != http.StatusOK || result.err != nil {
			t.Fatalf("graceful links response: status=%d error=%v", result.status, result.err)
		}
	case <-shutdown.Done():
		t.Fatalf("wait for original links request: %v", shutdown.Err())
	}
	select {
	case <-child.done:
		if waitedAt.After(shutdownDeadline) {
			t.Fatalf("child Wait returned after deadline: %s", waitedAt.Sub(tSend))
		}
	case <-shutdown.Done():
		t.Fatalf("wait for child: %v", shutdown.Err())
	}
	select {
	case err := <-eventsDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-shutdown.Done():
		t.Fatalf("drain FD 4 events: %v", shutdown.Err())
	}
	if forced {
		var exit *exec.ExitError
		if instrumented {
			if waitErr != nil {
				t.Fatalf("instrumented child failed: %v", waitErr)
			}
			select {
			case err := <-ackEOF:
				if err != nil {
					t.Fatal(err)
				}
			case <-shutdown.Done():
				t.Fatalf("wait for ACK EOF: %v", shutdown.Err())
			}
			checkShutdownForcedEvents(t, events, receipts, tSend, tAck)
		} else if !errors.As(waitErr, &exit) || exit.ExitCode() != 1 || len(events) != 2 || events[1] != "FORCED_DRAIN" {
			t.Fatalf("expected forced coordinator error and exit code 1: %v, events=%q", waitErr, events)
		}
		if !instrumented {
			t.Logf("forced child cmd.Wait()-tSend=%s", waitedAt.Sub(tSend))
			if err := od.waitSessions(ctx); err != nil {
				t.Fatalf("wait for OD fixture sessions while holding the table lock: %v", err)
			}
			t.Log("OD fixture sessions drained before lock rollback")
		}
		if err := tx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
	} else if waitErr != nil || len(events) != 1 {
		t.Fatalf("expected graceful coordinator return and exit code 0: %v, events=%q", waitErr, events)
	}
	for _, fixture := range []shutdownIOFixture{site, od} {
		if err := fixture.waitSessions(ctx); err != nil {
			t.Fatalf("wait for sessions on port %s: %v", fixture.config.Port, err)
		}
	}
	t.Logf("child pid=%d reaped, cmd.Wait()-t_send=%s, SITE/OD sessions drained", cmd.Process.Pid, waitedAt.Sub(tSend))
}

const shutdownForcedEventCount = 11

func runShutdownForcedChild(t *testing.T, path string) {
	t.Helper()
	origin := time.Now()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cfg config.Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	const ackFD, eventFD = 3, 4
	if err := syscall.SetNonblock(ackFD, true); err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(ackFD)
	if err := syscall.SetNonblock(eventFD, true); err != nil {
		t.Fatal(err)
	}
	pipe := os.NewFile(eventFD, "forced-cleanup-events")
	defer pipe.Close()
	if err := pipe.SetWriteDeadline(origin.Add(90 * time.Second)); err != nil {
		t.Fatal(err)
	}

	queue := make(chan string, 16)
	var overflow atomic.Bool
	publish := func(line string) {
		select {
		case queue <- line:
		default:
			overflow.Store(true)
		}
	}
	timed := func(name string, at time.Time) string {
		return name + " " + strconv.FormatInt(at.Sub(origin).Nanoseconds(), 10)
	}
	wrap := func(name string, closeResource func()) func() {
		return func() {
			publish(timed(name+"_STARTED", time.Now()))
			closeResource()
			publish(timed(name+"_COMPLETED", time.Now()))
		}
	}

	startup, cancelStartup := context.WithCancel(t.Context())
	defer cancelStartup()
	runtime := newProductionRuntime()
	ack := make(chan error, 1)
	deps := runtimeDeps{
		afterT0: func(t0 time.Time) {
			publish(timed("T0", t0))
			n, err := syscall.Write(ackFD, []byte{shutdownDeliveryACK})
			if n != 1 && err == nil {
				err = io.ErrShortWrite
			}
			ack <- err
		},
		listen: func(_, addr string) (net.Listener, error) {
			listener, err := net.Listen("tcp4", addr)
			if err == nil {
				publish("READY " + listener.Addr().String())
			}
			return listener, err
		},
	}
	stop := runtime.watchSignals(deps, cancelStartup)
	defer stop()
	crm, err := openCRM(cfg)
	if err != nil {
		t.Fatal(err)
	}
	pools, err := openProduction(startup, cfg)
	if err != nil {
		t.Fatal(err)
	}
	// Hand off immediately after a successful open, as in runProduction.
	runtime.site = runtimePool{abort: wrap("SITE_OWNER_ABORT", pools.siteOwner.Close), close: wrap("SITE_POOL_CLOSE", pools.site.Close)}
	runtime.od = runtimePool{abort: wrap("OD_OWNER_ABORT", pools.odOwner.Close), close: wrap("OD_POOL_CLOSE", pools.od.Close)}

	var written []string
	writerDone := make(chan error, 1)
	stopWriter := make(chan struct{})
	go func() {
		for {
			select {
			case <-stopWriter:
				writerDone <- nil
				return
			case line, ok := <-queue:
				if !ok {
					writerDone <- nil
					return
				}
				if _, err := fmt.Fprintln(pipe, line); err != nil {
					writerDone <- err
					return
				}
				written = append(written, line)
			}
		}
	}()
	joined := false
	defer func() {
		if !joined {
			close(stopWriter)
			_ = pipe.Close()
			if err := <-writerDone; err != nil {
				t.Logf("FD 4 writer: %v", err)
			}
		}
	}()
	deadline, result := runtime.serveHTTP(cfg.Server.Addr, deps.listen, func() (http.Handler, error) {
		return newServerRouter(crm, sitePG.NewSiteRepo(pools.site), pools.od, cfg.CorrectionEnabled, strictProfileFrom(cfg.StrictProfile))
	})
	returned := time.Now()
	if deadline.IsZero() || !shutdownIOForcedError(result) || !errors.Is(result, context.DeadlineExceeded) {
		t.Fatalf("expected confirmed forced shutdown, deadline=%v error=%v", deadline, result)
	}
	ackDeadline, cancelACK := context.WithDeadline(t.Context(), deadline)
	defer cancelACK()
	select {
	case err := <-ack:
		if err != nil {
			t.Fatalf("write SIGTERM ACK: %v", err)
		}
		if !time.Now().Before(deadline) {
			t.Fatalf("SIGTERM ACK observed after D_exit %v", deadline)
		}
	case <-ackDeadline.Done():
		t.Fatalf("wait for SIGTERM ACK until D_exit %v: %v", deadline, ackDeadline.Err())
	}
	cancelACK()
	// A confirmed shutdown joined both pool chains. The ACK joined afterT0.
	close(queue)
	if err := pipe.SetWriteDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	err = <-writerDone
	joined = true
	if err != nil || overflow.Load() {
		t.Fatalf("FD 4 writer error=%v overflow=%t", err, overflow.Load())
	}
	stages, err := validateShutdownForcedStages(written)
	if err != nil {
		t.Fatal(err)
	}
	if err := stages.validateReturn(returned.Sub(origin)); err != nil {
		t.Fatal(err)
	}
	// Send the confirmation only after the writer has flushed and joined.
	if _, err := fmt.Fprintln(pipe, timed("COORDINATOR_CONFIRMED", returned)); err != nil {
		t.Fatalf("write coordinator confirmation: %v", err)
	}
}

func parseShutdownForcedTime(line, name string) (time.Duration, error) {
	event, value, _ := strings.Cut(line, " ")
	ns, err := strconv.ParseInt(value, 10, 64)
	if event != name || err != nil || ns < 0 || value != strconv.FormatInt(ns, 10) {
		return 0, fmt.Errorf("expected %s <elapsed_ns>, got %q", name, line)
	}
	return time.Duration(ns), nil
}

type shutdownForcedStages struct {
	t0Index int
	t0      time.Duration
	last    time.Duration
}

func (s shutdownForcedStages) validateReturn(returned time.Duration) error {
	if returned <= s.last {
		return fmt.Errorf("coordinator return %s must follow last cleanup event %s", returned, s.last)
	}
	return nil
}

func validateShutdownForcedStages(lines []string) (shutdownForcedStages, error) {
	var result shutdownForcedStages
	if len(lines) != shutdownForcedEventCount-1 || !strings.HasPrefix(lines[0], "READY ") {
		return result, fmt.Errorf("expected READY, T0 and eight cleanup events, got %q", lines)
	}
	for i, line := range lines[1:] {
		name, _, _ := strings.Cut(line, " ")
		if name != "T0" {
			continue
		}
		if result.t0Index != 0 {
			return result, errors.New("duplicate T0")
		}
		t0, err := parseShutdownForcedTime(line, "T0")
		if err != nil {
			return result, err
		}
		result.t0Index, result.t0 = i+1, t0
	}
	if result.t0Index == 0 {
		return result, errors.New("missing T0")
	}
	stages := [...]string{"OWNER_ABORT_STARTED", "OWNER_ABORT_COMPLETED", "POOL_CLOSE_STARTED", "POOL_CLOSE_COMPLETED"}
	for _, pool := range []string{"SITE", "OD"} {
		next, previous := 0, result.t0
		prefix := pool + "_"
		for _, line := range lines[1:] {
			if !strings.HasPrefix(line, prefix) {
				continue
			}
			if next == len(stages) {
				return result, fmt.Errorf("extra %s cleanup event %q", pool, line)
			}
			at, err := parseShutdownForcedTime(line, prefix+stages[next])
			if err != nil {
				return result, err
			}
			if at < previous || at-result.t0 < shutdownTimeout {
				return result, fmt.Errorf("%s precedes drain deadline or previous stage: %q", pool, line)
			}
			next++
			previous = at
		}
		if next != len(stages) {
			return result, fmt.Errorf("%s cleanup missing %s", pool, stages[next])
		}
		result.last = max(result.last, previous)
	}
	return result, nil
}

func checkShutdownForcedEvents(t *testing.T, events []string, receipts []time.Time, tSend, tAck time.Time) {
	t.Helper()
	if tAck.Before(tSend) || len(events) != shutdownForcedEventCount {
		t.Fatalf("invalid ACK or event count: ACK=%s events=%q", tAck.Sub(tSend), events)
	}
	stages, err := validateShutdownForcedStages(events[:len(events)-1])
	if err != nil {
		t.Fatal(err)
	}
	returned, err := parseShutdownForcedTime(events[len(events)-1], "COORDINATOR_CONFIRMED")
	if err != nil {
		t.Fatal(err)
	}
	if err := stages.validateReturn(returned); err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(events)-1; i++ {
		if i == stages.t0Index {
			continue
		}
		line, received := events[i], receipts[i].Sub(tSend)
		if received < shutdownTimeout || received > shutdownTimeout+2500*time.Millisecond {
			t.Fatalf("cleanup event %q received outside [10s, 12.5s]: %s", line, received)
		}
		name, _, _ := strings.Cut(line, " ")
		at, err := parseShutdownForcedTime(line, name)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s child t0+%s, parent t_send+%s", name, at-stages.t0, received)
	}
	confirmed := receipts[len(receipts)-1].Sub(tSend)
	if confirmed > shutdownTimeout+2750*time.Millisecond {
		t.Fatalf("coordinator confirmation received after 12.75s: %s", confirmed)
	}
	t.Logf("ACK t_send+%s, coordinator returned t0+%s, confirmation received t_send+%s", tAck.Sub(tSend), returned-stages.t0, confirmed)
}

func TestValidateShutdownForcedStages(t *testing.T) {
	const ready = "READY 127.0.0.1:54321"
	const t0Line = "T0 1000000"
	drainEnd := time.Millisecond + shutdownTimeout
	events := []string{
		"SITE_OWNER_ABORT_STARTED", "OD_OWNER_ABORT_STARTED",
		"SITE_OWNER_ABORT_COMPLETED", "SITE_POOL_CLOSE_STARTED",
		"OD_OWNER_ABORT_COMPLETED", "OD_POOL_CLOSE_STARTED",
		"OD_POOL_CLOSE_COMPLETED", "SITE_POOL_CLOSE_COMPLETED",
	}
	last := drainEnd + time.Duration(len(events)-1)
	for i, name := range events {
		events[i] = fmt.Sprintf("%s %d", name, drainEnd+time.Duration(i))
	}
	for _, tc := range []struct {
		name     string
		t0After  int
		mutate   func([]string)
		wantErr  string
		returned time.Duration
	}{
		{name: "T0 first", returned: last + 1},
		{name: "T0 after some stages", t0After: 3, returned: last + 1},
		{name: "T0 after all stages", t0After: 8, returned: last + 1},
		{name: "duplicate T0", mutate: func(lines []string) { lines[2] = t0Line }, wantErr: "duplicate T0"},
		{name: "missing T0", mutate: func(lines []string) { lines[1] = "UNKNOWN 0" }, wantErr: "missing T0"},
		{name: "missing stage", mutate: func(lines []string) { lines[9] = "UNKNOWN 0" }, wantErr: "SITE cleanup missing POOL_CLOSE_COMPLETED"},
		{name: "duplicate stage", mutate: func(lines []string) { lines[9] = lines[2] }, wantErr: "expected SITE_POOL_CLOSE_COMPLETED"},
		{name: "pool order", mutate: func(lines []string) { lines[2], lines[4] = lines[4], lines[2] }, wantErr: "expected SITE_OWNER_ABORT_STARTED"},
		{name: "stage before drain", mutate: func(lines []string) {
			lines[2] = fmt.Sprintf("SITE_OWNER_ABORT_STARTED %d", drainEnd-1)
		}, wantErr: "precedes drain deadline"},
		{name: "negative stage timestamp", mutate: func(lines []string) { lines[2] = "SITE_OWNER_ABORT_STARTED -1" }, wantErr: "expected SITE_OWNER_ABORT_STARTED"},
		{name: "early coordinator return", returned: last - 1, wantErr: "must follow last cleanup event"},
		{name: "coordinator at last stage", returned: last, wantErr: "must follow last cleanup event"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := []string{ready}
			lines = append(lines, events[:tc.t0After]...)
			lines = append(lines, t0Line)
			lines = append(lines, events[tc.t0After:]...)
			if tc.mutate != nil {
				tc.mutate(lines)
			}
			stages, err := validateShutdownForcedStages(lines)
			if err == nil {
				err = stages.validateReturn(tc.returned)
			}
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("got %v, want error containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if stages.t0Index != tc.t0After+1 || stages.t0 != time.Millisecond || stages.last != last {
				t.Fatalf("unexpected stage summary: %+v", stages)
			}
		})
	}
}

func testShutdownPoolIndependence(t *testing.T, held string) {
	t.Helper()
	deadline := time.Now().Add(90 * time.Second)
	if testDeadline, ok := t.Deadline(); ok {
		deadline = minDeadline(deadline, testDeadline)
	}
	work, cancelWork := context.WithDeadline(t.Context(), deadline.Add(-10*time.Second))
	defer cancelWork()
	site := newShutdownIOFixture(t, work, deadline, "55410", 100023)
	od := newShutdownIOFixture(t, work, deadline, "55416", 160015)
	pools, err := openProduction(work, config.Config{SiteDB: site.config, DB: od.config})
	if err != nil {
		t.Fatal(err)
	}

	var checkout *pgxpool.Conn
	var releasedAt time.Time
	release := func() {
		if checkout != nil {
			releasedAt = time.Now()
			checkout.Release()
			checkout = nil
		}
	}
	var done chan struct{}
	t.Cleanup(func() {
		release()
		if done == nil {
			pools.close()
			return
		}
		cleanup, cancel := context.WithDeadline(context.Background(), deadline)
		defer cancel()
		select {
		case <-done:
		case <-cleanup.Done():
			t.Errorf("held %s: waiting for coordinator after Release: %v", held, cleanup.Err())
		}
	})

	heldPool, other := pools.site, "OD"
	if held == "OD" {
		heldPool, other = pools.od, "SITE"
	}
	checkout, err = heldPool.Acquire(work)
	if err != nil {
		t.Fatalf("acquire %s checkout: %v", held, err)
	}
	if err := work.Err(); err != nil {
		t.Fatal(err)
	}

	const (
		ownerStarted = iota
		ownerCompleted
		poolStarted
		poolCompleted
	)
	stageNames := [...]string{"OWNER_ABORT_STARTED", "OWNER_ABORT_COMPLETED", "POOL_CLOSE_STARTED", "POOL_CLOSE_COMPLETED"}
	type event struct {
		pool  string
		stage int
		at    time.Time
	}
	events := make(chan event, 8)
	var overflow atomic.Bool
	publish := func(pool string, stage int) {
		select {
		case events <- event{pool: pool, stage: stage, at: time.Now()}:
		default:
			overflow.Store(true)
		}
	}
	wrap := func(pool string, stage int, closeResource func()) func() {
		return func() {
			publish(pool, stage)
			closeResource()
			publish(pool, stage+1)
		}
	}
	runtime := newProductionRuntime()
	runtime.site = runtimePool{abort: wrap("SITE", ownerStarted, pools.siteOwner.Close), close: wrap("SITE", poolStarted, pools.site.Close)}
	runtime.od = runtimePool{abort: wrap("OD", ownerStarted, pools.odOwner.Close), close: wrap("OD", poolStarted, pools.od.Close)}
	t0, _, _ := runtime.beginStop()
	// With no HTTP drain, t0 is a lower bound on the coordinator's cleanup start.
	wait, cancelWait := context.WithDeadline(work, newShutdownBudget(t0).waitDeadline(t0))
	defer cancelWait()
	type shutdownResult struct {
		deadline time.Time
		returned time.Time
		err      error
	}
	result := make(chan shutdownResult, 1)
	done = make(chan struct{})
	go func() {
		defer close(done)
		deadline, err := runtime.shutdown(nil, nil)
		result <- shutdownResult{deadline: deadline, returned: time.Now(), err: err}
	}()
	defer func() {
		release()
		t.Logf("held %s: Release at %s after t0", held, releasedAt.Sub(t0))
	}()

	progress := map[string]int{"SITE": 0, "OD": 0}
	var lastEvent time.Time
	record := func(e event) {
		t.Logf("held %s: %s_%s at %s after t0", held, e.pool, stageNames[e.stage], e.at.Sub(t0))
		if progress[e.pool] != e.stage {
			t.Fatalf("%s: stage %s out of order (next index %d)", e.pool, stageNames[e.stage], progress[e.pool])
		}
		if e.pool == held && e.stage == poolCompleted && (releasedAt.IsZero() || e.at.Before(releasedAt)) {
			t.Fatalf("held %s pool closed before Release", held)
		}
		progress[e.pool]++
		if e.at.After(lastEvent) {
			lastEvent = e.at
		}
	}
	for progress[held] <= poolStarted || progress[other] <= poolCompleted {
		select {
		case e := <-events:
			record(e)
		case r := <-result:
			t.Fatalf("coordinator returned with %s checkout held: %+v", held, r)
		case <-wait.Done():
			t.Fatalf("waiting for held %s Close start and %s completion: %v", held, other, wait.Err())
		}
	}

	// Both prerequisites are observable before checking that Close still blocks.
	observation := time.NewTimer(50 * time.Millisecond)
	defer observation.Stop()
	select {
	case e := <-events:
		t.Fatalf("unexpected event before Release: %+v", e)
	case r := <-result:
		t.Fatalf("coordinator returned before Release: %+v", r)
	case <-wait.Done():
		t.Fatalf("observe held %s pool: %v", held, wait.Err())
	case <-observation.C:
	}
	release()

	var returned shutdownResult
	select {
	case returned = <-result:
	case <-wait.Done():
		t.Fatalf("wait for coordinator after releasing %s: %v", held, wait.Err())
	}
	for len(events) > 0 {
		record(<-events)
	}
	if overflow.Load() || progress[held] != len(stageNames) || progress[other] != len(stageNames) {
		t.Fatalf("incomplete cleanup: stages=%v overflow=%t", progress, overflow.Load())
	}
	if returned.err != nil || returned.deadline.IsZero() || returned.returned.Before(lastEvent) {
		t.Fatalf("coordinator returned without confirmed cleanup: %+v, last stage at %v", returned, lastEvent)
	}
	t.Logf("held %s: coordinator confirmed at %s after t0, D_exit=%s after t0", held, returned.returned.Sub(t0), returned.deadline.Sub(t0))
	for _, fixture := range []shutdownIOFixture{site, od} {
		if err := fixture.waitSessions(work); err != nil {
			t.Fatalf("held %s: wait for sessions on port %s: %v", held, fixture.config.Port, err)
		}
		t.Logf("held %s: no fixture sessions on port %s", held, fixture.config.Port)
	}
}

func TestProductionShutdownBinary(t *testing.T) {
	if os.Getenv("CLIENT_MATCHER_DIRECT_INTEGRATION") != "1" {
		t.Skip("requires disposable SITE 10.23 and OD 16.15 on loopback ports 55410 and 55416")
	}
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "PG") {
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	moduleDir, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	binary := filepath.Join(dir, "production-server")
	buildDeadline := time.Now().Add(2 * time.Minute)
	if testDeadline, ok := t.Deadline(); ok {
		buildDeadline = minDeadline(buildDeadline, testDeadline)
	}
	buildCtx, cancelBuild := context.WithDeadline(t.Context(), buildDeadline)
	defer cancelBuild()
	build := exec.CommandContext(buildCtx, "go", "build", "-race=false", "-o", binary, "./cmd/server")
	build.Dir = moduleDir
	builtAt := time.Now()
	buildLog, err := os.Create(filepath.Join(dir, "build.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer buildLog.Close()
	build.Stdout, build.Stderr = buildLog, buildLog
	err = build.Run()
	if err != nil || buildCtx.Err() != nil {
		output, readErr := os.ReadFile(buildLog.Name())
		t.Fatalf("go build in %s: %v (context: %v, read log: %v)\n%s", moduleDir, err, buildCtx.Err(), readErr, output)
	}
	cancelBuild()
	t.Logf("go build -race=false -o %s ./cmd/server in %s: exit=0 elapsed=%s", binary, moduleDir, time.Since(builtAt))

	deadline := time.Now().Add(90 * time.Second)
	if testDeadline, ok := t.Deadline(); ok {
		deadline = minDeadline(deadline, testDeadline)
	}
	workDeadline := deadline.Add(-10 * time.Second)
	work, cancelWork := context.WithDeadline(t.Context(), workDeadline)
	defer cancelWork()
	const addr = "127.0.0.1:8080"

	var crmRequests atomic.Int64
	portal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		crmRequests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(portal.Close)
	canDrop := true
	site := newShutdownIOFixtureWithCleanupGuard(t, work, deadline, "55410", 100023, func() bool { return canDrop })
	od := newShutdownIOFixtureWithCleanupGuard(t, work, deadline, "55416", 160015, func() bool { return canDrop })

	logPath := filepath.Join(dir, "production.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logFile.Close() })
	cmd := exec.Command(binary)
	cmd.Dir = dir
	cmd.Env = []string{
		"DB_TRANSPORT=production-direct", "CRM_SOURCE=bitrix24", "SITE_SOURCE=postgres",
		"WEBHOOK_URL=" + portal.URL + "/", "GIN_MODE=release",
	}
	for _, db := range []struct {
		prefix string
		cfg    config.DBConfig
	}{{"SITE_", site.config}, {"OD_", od.config}} {
		cmd.Env = append(cmd.Env,
			db.prefix+"HOST="+db.cfg.Host, db.prefix+"PORT="+db.cfg.Port,
			db.prefix+"NAME="+db.cfg.Name, db.prefix+"USER="+db.cfg.User,
			db.prefix+"PASSWORD="+db.cfg.Password,
		)
	}
	cmd.Stdout, cmd.Stderr = logFile, logFile
	startup, cancelStartup := context.WithDeadline(work, time.Now().Add(60*time.Second))
	defer cancelStartup()
	listener, err := net.Listen("tcp4", addr)
	if err != nil {
		t.Fatalf("production address %s must be available: %v", addr, err)
	}
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start production binary: %v", err)
	}
	canDrop = false
	child := &productionTestChild{cmd: cmd, done: make(chan struct{})}
	var waitErr error
	var tSend, waitedAt time.Time
	signalSent := false
	lastReadiness := "no HTTP probe completed"
	t.Cleanup(func() {
		cancelWork()
		if !canDrop {
			if !signalSent {
				select {
				case <-child.done:
				default:
					if err := cmd.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
						t.Errorf("cleanup SIGTERM for pid %d: %v", cmd.Process.Pid, err)
					}
				}
			}
			grace, stop := context.WithDeadline(context.Background(), deadline.Add(-2*time.Second))
			select {
			case <-child.done:
				canDrop = true
			case <-grace.Done():
			}
			stop()
			if !canDrop {
				select {
				case <-child.done:
					canDrop = true
				default:
					t.Errorf("production pid %d exceeded cleanup grace period, killing", cmd.Process.Pid)
					cleanup, cancel := context.WithDeadline(context.Background(), deadline)
					canDrop = stopProductionTestChild(cleanup, t, child)
					cancel()
				}
			}
		}
		if t.Failed() {
			if canDrop {
				t.Logf("pid=%d exit=%d Wait error=%v t_send=%s waitedAt=%s elapsed=%s", cmd.Process.Pid,
					cmd.ProcessState.ExitCode(), waitErr, tSend, waitedAt, waitedAt.Sub(tSend))
			}
			output, err := os.ReadFile(logPath)
			t.Logf("last readiness=%s, log read error=%v\nstdout/stderr:\n%s", lastReadiness, err, output)
		}
	})
	go func() {
		waitErr = cmd.Wait()
		waitedAt = time.Now()
		close(child.done)
	}()

	transport := &http.Transport{DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	err = pollShutdownIO(startup, func() (bool, error) {
		select {
		case <-child.done:
			return false, fmt.Errorf("production binary exited before readiness: %v", waitErr)
		default:
		}
		// Tie the probe to this child after its own bind succeeds.
		output, err := os.ReadFile(logPath)
		if err != nil || !strings.Contains(string(output), "http server listening") {
			return false, err
		}
		probe, cancel := context.WithTimeout(startup, time.Second)
		defer cancel()
		request, err := http.NewRequestWithContext(probe, http.MethodGet, "http://"+addr+"/healthz", nil)
		if err != nil {
			return false, err
		}
		response, err := client.Do(request)
		if err != nil {
			lastReadiness = err.Error()
			return false, nil
		}
		defer response.Body.Close()
		body, err := io.ReadAll(io.LimitReader(response.Body, 1024))
		lastReadiness = fmt.Sprintf("HTTP %d body=%q read error=%v", response.StatusCode, body, err)
		var health map[string]string
		return err == nil && response.StatusCode == http.StatusOK && json.Unmarshal(body, &health) == nil &&
			len(health) == 1 && health["status"] == "ok", nil
	})
	if err != nil || startup.Err() != nil {
		t.Fatalf("production HTTP readiness at %s: %v (context: %v), last result %s", addr, err, startup.Err(), lastReadiness)
	}
	cancelStartup()
	t.Logf("production pid=%d readiness confirmed: %s", cmd.Process.Pid, lastReadiness)

	if !time.Now().Add(shutdownRuntimeTimeout).Before(workDeadline) {
		t.Fatal("insufficient time remaining for the full production shutdown budget")
	}
	select {
	case <-child.done:
		t.Fatalf("production binary exited before SIGTERM: %v", waitErr)
	default:
	}
	tSend = time.Now()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("send SIGTERM: %v", err)
	}
	signalSent = true
	shutdown, cancelShutdown := context.WithDeadline(work, tSend.Add(shutdownRuntimeTimeout))
	defer cancelShutdown()
	select {
	case <-child.done:
		canDrop = true
	case <-shutdown.Done():
		t.Fatalf("production binary did not exit within %s of SIGTERM: %v", shutdownRuntimeTimeout, shutdown.Err())
	}
	elapsed := waitedAt.Sub(tSend)
	if waitErr != nil || elapsed > shutdownRuntimeTimeout {
		t.Fatalf("production shutdown: exit=%v elapsed=%s limit=%s", waitErr, elapsed, shutdownRuntimeTimeout)
	}
	t.Logf("production pid=%d reaped exit=%d t_send=%s waitedAt=%s cmd.Wait()-t_send=%s", cmd.Process.Pid,
		cmd.ProcessState.ExitCode(), tSend.Format(time.RFC3339Nano), waitedAt.Format(time.RFC3339Nano), elapsed)
	for _, fixture := range []shutdownIOFixture{site, od} {
		if err := fixture.waitSessions(work); err != nil {
			t.Errorf("production fixture sessions on port %s: %v", fixture.config.Port, err)
		} else {
			t.Logf("no production fixture sessions on port %s", fixture.config.Port)
		}
	}
	if requests := crmRequests.Load(); requests != 0 {
		t.Errorf("production startup/readiness/shutdown made %d unexpected CRM requests", requests)
	} else {
		t.Log("no CRM requests during production startup, readiness or shutdown")
	}
}
