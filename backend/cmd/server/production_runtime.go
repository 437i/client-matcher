package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	linkPG "github.com/437i/client-matcher/backend/internal/adapters/outbound/link/postgres"
	sitePG "github.com/437i/client-matcher/backend/internal/adapters/outbound/site/postgres"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/platform/config"
)

var errCoordinatorReported = errors.New("shutdown diagnostic attempted")

type runtimeDeps struct {
	listen  listenFunc
	afterT0 func(time.Time)
	signals <-chan os.Signal
}

type runtimePool struct {
	abort func()
	close func()
}

type productionRuntime struct {
	mu       sync.Mutex
	t0       time.Time
	serving  bool
	stopping chan struct{}
	gate     admissionGate

	diagnostics shutdownDiagnostics
	listener    net.Listener
	server      *http.Server
	cancel      context.CancelFunc
	serve       <-chan shutdownStageResult
	worker      *serviceWorker
	caseWorker  *serviceWorker
	site, od    runtimePool
}

func newProductionRuntime() *productionRuntime {
	return &productionRuntime{stopping: make(chan struct{}), diagnostics: newShutdownDiagnostics()}
}

func (r *productionRuntime) watchSignals(deps runtimeDeps, cancelStartup context.CancelFunc) func() {
	signals := deps.signals
	unregister := func() {}
	if signals == nil {
		incoming := make(chan os.Signal, 1)
		signal.Notify(incoming, os.Interrupt, syscall.SIGTERM)
		signals = incoming
		unregister = func() { signal.Stop(incoming) }
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case _, ok := <-signals:
				if !ok {
					return
				}
				t0, started, serving := r.beginStop()
				if started {
					if !serving {
						cancelStartup()
					}
					if deps.afterT0 != nil {
						go deps.afterT0(t0)
					}
				}
			case <-stop:
				return
			}
		}
	}()
	return func() {
		close(stop)
		<-done
		unregister()
	}
}

func (r *productionRuntime) beginStop() (t0 time.Time, started, serving bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.t0.IsZero() {
		return r.t0, false, r.serving
	}
	t0 = time.Now()
	r.gate.close()
	r.t0 = t0
	close(r.stopping)
	return t0, true, r.serving
}

func runProduction(cfg config.Config, deps runtimeDeps) error {
	r := newProductionRuntime()
	startup, cancelStartup := context.WithCancel(context.Background())
	defer cancelStartup()
	defer r.watchSignals(deps, cancelStartup)()

	crm, err := openCRM(cfg)
	if err != nil {
		return err
	}
	p, err := openProduction(startup, cfg)
	if err != nil {
		return err
	}

	// This goroutine takes ownership before checking for a concurrent signal.
	// The signal goroutine records stopping but never reads or closes the pools.
	r.site = runtimePool{abort: p.siteOwner.Close, close: p.site.Close}
	r.od = runtimePool{abort: p.odOwner.Close, close: p.od.Close}
	if cfg.Discovery.Enabled {
		linkRepo := linkPG.NewPGLinkRepo(p.od)
		discoveryService, err := newDiscoveryService(startup, cfg.Discovery, sitePG.NewSiteDiscoveryRepo(p.site), linkRepo)
		if err != nil {
			p.close()
			return err
		}
		verifier, _ := crm.(ports.CRMStrictVerifier)
		caseService, err := newCaseService(cfg.Discovery, strictProfileFrom(cfg.StrictProfile), crm, sitePG.NewSiteRepo(p.site), linkRepo, linkRepo, linkRepo, verifier)
		if err != nil {
			p.close()
			return err
		}
		r.worker = startDiscoveryWorker(discoveryService)
		r.caseWorker = startCaseWorker(caseService)
	}
	return r.run(cfg.Server.Addr, deps.listen, func() (http.Handler, error) {
		return newServerRouter(crm, sitePG.NewSiteRepo(p.site), p.od, cfg.CorrectionEnabled, strictProfileFrom(cfg.StrictProfile))
	})
}

func (r *productionRuntime) run(addr string, listen listenFunc, router func() (http.Handler, error)) error {
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for event := range r.diagnostics {
			slog.Info(event)
		}
	}()
	deadline, err := r.serveHTTP(addr, listen, router)
	close(r.diagnostics)
	// Give queued markers a bounded chance to reach the writer on completed cleanup.
	if !deadline.IsZero() {
		delivery := earlierDeadline(deadline.Add(-shutdownExitSlack), shutdownDeliveryDeadline(time.Now()))
		timer := time.NewTimer(time.Until(delivery))
		defer timer.Stop()
		select {
		case <-writerDone:
		case <-timer.C:
		}
	}
	return err
}

func (r *productionRuntime) serveHTTP(addr string, listen listenFunc, router func() (http.Handler, error)) (time.Time, error) {
	if listen == nil {
		listen = net.Listen
	}
	if phase, err := r.startHTTP(addr, listen, router); err != nil {
		r.reportFailure(phase, err)
		return r.shutdown(err, nil)
	}
	select {
	case result := <-r.serve:
		// Serve exited on its own. Shutdown must still drain active connections.
		if errors.Is(result.err, http.ErrServerClosed) {
			// Only a Serve exit observed before Shutdown treats ErrServerClosed as a failure.
			r.reportFailure("serve", result.err)
		}
		return r.shutdown(result.err, &result)
	case <-r.stopping:
		return r.shutdown(nil, nil)
	}
}

func (r *productionRuntime) startHTTP(addr string, listen listenFunc, router func() (http.Handler, error)) (string, error) {
	select {
	case <-r.stopping:
		return "prepare_http", context.Canceled
	default:
	}
	handler, err := router()
	if err != nil {
		return "prepare_http", fmt.Errorf("prepare HTTP: %w", err)
	}
	select {
	case <-r.stopping:
		return "bind_http", context.Canceled
	default:
	}
	listener, err := listen("tcp", addr)
	if err != nil {
		return "bind_http", fmt.Errorf("bind HTTP: %w", err)
	}
	r.listener = listener
	requestCtx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.server = newHTTPServer(addr, r.gate.wrap(handler), requestCtx)

	r.mu.Lock()
	if !r.t0.IsZero() {
		r.mu.Unlock()
		return "bind_http", context.Canceled
	}
	r.serving = true
	r.mu.Unlock()
	r.serve = startShutdownStage(shutdownServe, func() error {
		return r.server.Serve(r.listener)
	})
	r.diagnostics.publish("http server listening")
	return "", nil
}

func (r *productionRuntime) reportFailure(phase string, err error) {
	category := "failed"
	switch {
	case errors.Is(err, context.Canceled):
		category = "canceled"
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded):
		category = "deadline_exceeded"
	case errors.Is(err, syscall.EADDRINUSE):
		category = "address_in_use"
	case errors.Is(err, syscall.EADDRNOTAVAIL):
		category = "address_unavailable"
	case errors.Is(err, os.ErrPermission):
		category = "permission_denied"
	case errors.Is(err, net.ErrClosed), errors.Is(err, http.ErrServerClosed):
		category = "closed"
	}
	r.diagnostics.publish("coordinator error phase=" + phase + " category=" + category)
}

const shutdownServe shutdownStage = "http_serve"

func (r *productionRuntime) shutdown(cause error, served *shutdownStageResult) (time.Time, error) {
	t0, _, _ := r.beginStop()
	budget := newShutdownBudget(t0)
	r.diagnostics.publish("shutdown started")

	var drain <-chan shutdownStageResult
	var drained *shutdownStageResult
	force := false
	if r.serve != nil {
		ctx, cancel := context.WithDeadline(context.Background(), budget.httpDeadline)
		defer cancel()
		drain = startShutdownStage(shutdownHTTP, func() error { return r.server.Shutdown(ctx) })
		select {
		case result := <-drain:
			drained = &result
		case <-ctx.Done():
			select {
			case result := <-drain:
				drained = &result
			default:
			}
		}
		force = drained == nil || !drained.succeededBy(budget.httpDeadline)
		if force {
			if drained == nil || drained.completedAt.After(budget.httpDeadline) {
				r.reportFailure("shutdown", context.DeadlineExceeded)
			}
			cause = errors.Join(cause, errors.New("HTTP drain failed or exceeded deadline"))
		}
	}

	tCleanup := time.Now()
	if r.cancel != nil {
		r.cancel()
	}
	cause = r.stopBackgroundWorkers(cause)
	// Each pool has its own owner -> pool chain. Start both before observing HTTP or handlers.
	results := make(chan shutdownStageResult, 8)
	pending := make([]shutdownStage, 0, cap(results))
	start := func(stage shutdownStage, work func() error) {
		pending = append(pending, stage)
		go func() { results <- runShutdownStage(stage, work) }()
	}
	startPool := func(pool runtimePool, ownerStage, poolStage shutdownStage) {
		pending = append(pending, ownerStage, poolStage)
		go func() {
			results <- runShutdownStage(ownerStage, func() error { pool.abort(); return nil })
			results <- runShutdownStage(poolStage, func() error { pool.close(); return nil })
		}()
	}
	startPool(r.site, shutdownSITEAbort, shutdownSITEPoolClose)
	startPool(r.od, shutdownODAbort, shutdownODPoolClose)
	start(shutdownHandlers, func() error { r.gate.wait(); return nil })
	if r.serve != nil {
		pending = append(pending, shutdownServe, shutdownHTTP)
		if served != nil {
			results <- *served
		} else {
			go func() { results <- <-r.serve }()
		}
		if drained != nil {
			results <- *drained
		} else {
			go func() { results <- <-drain }()
		}
		if force {
			start(shutdownHTTPClose, r.server.Close)
		}
	} else if r.listener != nil {
		// A startup signal won the race with Serve, so net/http never owned the listener.
		start(shutdownHTTPClose, r.listener.Close)
	}

	confirmed, err := r.collectShutdown(results, pending, budget.waitDeadline(tCleanup))
	if !confirmed {
		return time.Time{}, errors.Join(errCoordinatorReported, cause, err)
	}
	cause = errors.Join(cause, err)
	if cause != nil {
		r.diagnostics.publish("shutdown finished (error)")
		return budget.exitDeadline(tCleanup), errors.Join(errCoordinatorReported, cause)
	}
	r.diagnostics.publish("shutdown finished")
	return budget.exitDeadline(tCleanup), nil
}

func (r *productionRuntime) stopBackgroundWorkers(cause error) error {
	if r.worker != nil {
		r.worker.stop()
	}
	if r.caseWorker != nil {
		r.caseWorker.stop()
	}
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	for _, worker := range []struct {
		svc   *serviceWorker
		stage shutdownStage
	}{
		{r.worker, shutdownDiscoveryWorker},
		{r.caseWorker, shutdownCaseWorker},
	} {
		if worker.svc == nil {
			continue
		}
		if err := worker.svc.wait(ctx); err != nil {
			r.reportFailure("shutdown", context.DeadlineExceeded)
			cause = errors.Join(cause, fmt.Errorf("%s: %w", worker.stage, context.DeadlineExceeded))
		}
	}
	return cause
}

func (r *productionRuntime) collectShutdown(results <-chan shutdownStageResult, stages []shutdownStage, deadline time.Time) (bool, error) {
	completed := make(map[shutdownStage]bool, len(stages))
	var failure error
	record := func(result shutdownStageResult) {
		if result.stage == shutdownServe && result.err != nil && !errors.Is(result.err, http.ErrServerClosed) {
			r.reportFailure("serve", result.err)
		}
		if result.completedAt.After(deadline) {
			return
		}
		completed[result.stage] = true
		err := result.err
		switch result.stage {
		case shutdownServe:
			if errors.Is(err, http.ErrServerClosed) {
				err = nil
			}
		case shutdownHTTP:
			if err == nil {
				r.diagnostics.publish("http drain finished")
			} else {
				r.diagnostics.publish("http drain finished (error)")
				r.reportFailure("shutdown", err)
			}
		case shutdownHTTPClose:
			if err != nil {
				r.reportFailure("http_close", err)
			}
		case shutdownSITEPoolClose:
			r.diagnostics.publish("database pool closed: SITE")
		case shutdownODPoolClose:
			r.diagnostics.publish("database pool closed: OD")
		}
		if err != nil {
			failure = errors.Join(failure, fmt.Errorf("%s: %w", result.stage, err))
		}
	}
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for len(completed) < len(stages) {
		select {
		case result := <-results:
			record(result)
		case <-timer.C:
			// Include timely results already queued when the watchdog wakes up.
			for {
				select {
				case result := <-results:
					record(result)
				default:
					var missing []string
					for _, stage := range stages {
						if !completed[stage] {
							missing = append(missing, string(stage))
						}
					}
					if len(missing) > 0 {
						r.reportFailure("shutdown", context.DeadlineExceeded)
						marker := "shutdown deadline exceeded: " + strings.Join(missing, ", ")
						r.diagnostics.publish(marker)
						return false, errors.Join(failure, errors.New(marker))
					}
					return true, failure
				}
			}
		}
	}
	return true, failure
}
