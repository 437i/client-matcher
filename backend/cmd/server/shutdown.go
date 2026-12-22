package main

import (
	"encoding/json"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/437i/client-matcher/backend/internal/adapters/inbound/http/handlers"
)

type listenFunc func(network, address string) (net.Listener, error)

type admissionGate struct {
	mu     sync.Mutex
	closed bool
	wg     sync.WaitGroup
}

func (g *admissionGate) admit() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return false
	}
	g.wg.Add(1)
	return true
}

func (g *admissionGate) close() {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
}

func (g *admissionGate) wait() {
	// Seal admission before waiting, including when there are no active requests.
	g.close()
	g.wg.Wait()
}

func (g *admissionGate) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if g.admit() {
			defer g.wg.Done()
			next.ServeHTTP(w, r)
			return
		}

		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		if r.URL.Path == "/healthz" {
			_, _ = w.Write([]byte(`{"status":"shutting_down"}`))
			return
		}
		// The response is fixed. A write failure after the header leaves nothing to retry.
		_ = json.NewEncoder(w).Encode(handlers.ErrorResponse{
			Code:    "unavailable",
			Message: "Сервис завершается",
		})
	})
}

const (
	shutdownRuntimeTimeout = 15 * time.Second
	shutdownCleanupTimeout = 5 * time.Second
	shutdownDeliverySlack  = 250 * time.Millisecond
	shutdownExitSlack      = 250 * time.Millisecond
)

type shutdownBudget struct {
	httpDeadline    time.Time
	runtimeDeadline time.Time
}

func newShutdownBudget(t0 time.Time) shutdownBudget {
	return shutdownBudget{
		httpDeadline:    t0.Add(shutdownTimeout),
		runtimeDeadline: t0.Add(shutdownRuntimeTimeout),
	}
}

func (b shutdownBudget) cleanupDeadline(tCleanup time.Time) time.Time {
	return earlierDeadline(tCleanup.Add(shutdownCleanupTimeout), b.runtimeDeadline)
}

func shutdownDeliveryDeadline(tSignal time.Time) time.Time {
	return tSignal.Add(shutdownDeliverySlack)
}

func (b shutdownBudget) waitDeadline(tCleanup time.Time) time.Time {
	return b.cleanupDeadline(tCleanup).Add(-shutdownDeliverySlack - shutdownExitSlack)
}

func (b shutdownBudget) exitDeadline(tCleanup time.Time) time.Time {
	return b.cleanupDeadline(tCleanup).Add(-shutdownDeliverySlack)
}

func earlierDeadline(first, second time.Time) time.Time {
	if first.Before(second) {
		return first
	}
	return second
}

func shutdownRemaining(deadline, now time.Time) time.Duration {
	return max(0, deadline.Sub(now))
}

type shutdownStage string

const (
	shutdownHandlers      shutdownStage = "http_handlers"
	shutdownHTTP          shutdownStage = "http_shutdown"
	shutdownHTTPClose     shutdownStage = "http_close"
	shutdownSITEAbort     shutdownStage = "site_owner_abort"
	shutdownODAbort       shutdownStage = "od_owner_abort"
	shutdownSITEPoolClose shutdownStage = "site_pool_close"
	shutdownODPoolClose   shutdownStage = "od_pool_close"

	shutdownDiscoveryWorker shutdownStage = "discovery_worker"
	shutdownCaseWorker      shutdownStage = "case_worker"
)

type shutdownStageResult struct {
	stage       shutdownStage
	completedAt time.Time
	err         error
}

func startShutdownStage(stage shutdownStage, work func() error) <-chan shutdownStageResult {
	result := make(chan shutdownStageResult, 1)
	go func() {
		result <- runShutdownStage(stage, work)
		close(result)
	}()
	return result
}

func runShutdownStage(stage shutdownStage, work func() error) shutdownStageResult {
	err := work()
	return shutdownStageResult{stage: stage, completedAt: time.Now(), err: err}
}

func (r shutdownStageResult) succeededBy(deadline time.Time) bool {
	return r.err == nil && !r.completedAt.IsZero() && !r.completedAt.After(deadline)
}

// The consumer owns any diagnostic I/O. A full queue drops new events.
type shutdownDiagnostics chan string

func newShutdownDiagnostics() shutdownDiagnostics {
	return make(shutdownDiagnostics, 16)
}

func (d shutdownDiagnostics) publish(event string) bool {
	select {
	case d <- event:
		return true
	default:
		return false
	}
}
