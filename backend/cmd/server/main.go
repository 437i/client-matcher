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
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/joho/godotenv"

	web "github.com/437i/client-matcher/backend/internal/adapters/inbound/http"
	"github.com/437i/client-matcher/backend/internal/adapters/inbound/http/handlers"
	tokenOutbound "github.com/437i/client-matcher/backend/internal/adapters/outbound"
	"github.com/437i/client-matcher/backend/internal/adapters/outbound/crm/bitrix24"
	crmCSV "github.com/437i/client-matcher/backend/internal/adapters/outbound/crm/csv"
	linkPG "github.com/437i/client-matcher/backend/internal/adapters/outbound/link/postgres"
	siteCSV "github.com/437i/client-matcher/backend/internal/adapters/outbound/site/csv"
	sitePG "github.com/437i/client-matcher/backend/internal/adapters/outbound/site/postgres"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/application/services"
	"github.com/437i/client-matcher/backend/internal/platform/config"
	"github.com/437i/client-matcher/backend/internal/platform/db"
)

const shutdownTimeout = 10 * time.Second

const discoverySourceKey = "site"

type serviceWorker struct {
	cancel context.CancelFunc
	done   chan struct{}
}

func startServiceWorker(name string, run func(context.Context)) *serviceWorker {
	ctx, cancel := context.WithCancel(context.Background())
	worker := &serviceWorker{cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(worker.done)
		defer func() {
			if recover() != nil {
				slog.Error(name+" stopped", "category", "panic")
			}
		}()
		run(ctx)
	}()
	return worker
}

func startDiscoveryWorker(svc *services.DiscoveryService) *serviceWorker {
	return startServiceWorker("discovery worker", svc.Run)
}

func startCaseWorker(svc *services.CaseService) *serviceWorker {
	return startServiceWorker("case worker", svc.Run)
}

func (w *serviceWorker) stop() { w.cancel() }

func (w *serviceWorker) wait(ctx context.Context) error {
	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func strictProfileFrom(profile *ports.StrictVerificationProfile) ports.StrictVerificationProfile {
	if profile == nil {
		return ports.StrictVerificationProfile{}
	}
	return *profile
}

func newCaseService(cfg config.DiscoveryConfig, strictProfile ports.StrictVerificationProfile, crmRepo ports.CRMReader, siteRepo ports.SiteReader, repo ports.CaseRepo, safety ports.CaseSafetyRepo, autoLinker ports.CaseAutoLinkRepo, verifier ports.CRMStrictVerifier) (*services.CaseService, error) {
	return services.NewCaseService(
		services.NewClientSearchService(crmRepo, siteRepo),
		repo,
		ports.SystemClock{},
		slog.Default(),
		services.CaseOptions{
			Owner:              discoveryOwner(),
			Lease:              cfg.Lease,
			Timeout:            cfg.CaseProcessingTimeout,
			MaxAttempts:        cfg.MaxAttempts,
			BackoffBase:        cfg.BackoffBase,
			BackoffMax:         cfg.BackoffMax,
			VerificationMaxAge: cfg.VerificationMaxAge,
			IdleWait:           0,
			Verifier:           verifier,
			Safety:             safety,
			SourceKey:          discoverySourceKey,
			AutoLinkEnabled:    cfg.AutoLinkEnabled,
			AutoLinker:         autoLinker,
			StrictProfile:      strictProfile,
		},
	)
}

func newDiscoveryService(ctx context.Context, cfg config.DiscoveryConfig, reader ports.SiteDiscoveryReader, repo ports.DiscoveryRepo) (*services.DiscoveryService, error) {
	svc, err := services.NewDiscoveryService(reader, repo, ports.SystemClock{}, slog.Default(), services.DiscoveryOptions{
		SourceKey:              discoverySourceKey,
		Owner:                  discoveryOwner(),
		BatchSize:              cfg.BatchSize,
		MaxBaselineIDs:         cfg.MaxBaselineIDs,
		MaxPagesPerPass:        services.DiscoveryMaxPagesPerPass,
		Interval:               cfg.Interval,
		Overlap:                cfg.Overlap,
		ReconciliationInterval: cfg.ReconciliationInterval,
		Lease:                  cfg.Lease,
		Timeout:                cfg.Timeout,
	})
	if err != nil {
		return nil, err
	}
	if _, err := repo.ReadDiscovery(ctx, discoverySourceKey); err != nil && !errors.Is(err, ports.ErrDiscoveryStateMissing) {
		return nil, fmt.Errorf("discovery state unavailable: %w", err)
	}
	return svc, nil
}

func discoveryOwner() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "unknown"
	}
	return fmt.Sprintf("%s:%d:%d", host, os.Getpid(), time.Now().UnixNano())
}

func main() {
	if err := runWith(loadServerConfig, runtimeDeps{}); err != nil {
		reportServerFailure(err, os.Exit)
	}
}

func reportServerFailure(err error, exit func(int)) {
	if !errors.Is(err, errCoordinatorReported) {
		slog.Error("server stopped with error", "error", err)
	}
	exit(1)
}

func loadServerConfig() (config.Config, error) {
	transport := os.Getenv("DB_TRANSPORT")
	if transport != config.TransportProduction {
		_ = godotenv.Load()
		if os.Getenv("DB_TRANSPORT") == config.TransportProduction {
			return config.Config{}, errors.New("DB_TRANSPORT=production-direct must be set in the process environment")
		}
	}
	return config.Load()
}

func runWith(load func() (config.Config, error), deps runtimeDeps) error {
	cfg, err := load()
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if cfg.DBTransport == config.TransportProduction {
		return runProduction(cfg, deps)
	}
	ctx, stop := signalContext()
	defer stop()
	return runConfigured(ctx, cfg)
}

func runConfigured(ctx context.Context, cfg config.Config) error {
	crmRepo, err := openCRM(cfg)
	if err != nil {
		return err
	}
	var siteRepo ports.SiteReader
	var sitePool, pool *pgxpool.Pool
	if cfg.DBTransport == config.TransportProduction {
		production, err := openProduction(ctx, cfg)
		if err != nil {
			return err
		}
		defer production.close()
		siteRepo = sitePG.NewSiteRepo(production.site)
		sitePool = production.site
		pool = production.od
	} else {
		siteRepo, sitePool, err = openSite(ctx, cfg)
		if err != nil {
			return err
		}
		if sitePool != nil {
			defer sitePool.Close()
		}
		pool, err = db.NewPool(ctx, cfg.DB)
		if err != nil {
			return err
		}
		defer pool.Close()
	}

	if cfg.Discovery.Enabled {
		if sitePool == nil {
			return errors.New("discovery requires PostgreSQL site source")
		}
		linkRepo := linkPG.NewPGLinkRepo(pool)
		discoveryService, err := newDiscoveryService(ctx, cfg.Discovery, sitePG.NewSiteDiscoveryRepo(sitePool), linkRepo)
		if err != nil {
			return err
		}
		verifier, _ := crmRepo.(ports.CRMStrictVerifier)
		caseService, err := newCaseService(cfg.Discovery, strictProfileFrom(cfg.StrictProfile), crmRepo, siteRepo, linkRepo, linkRepo, linkRepo, verifier)
		if err != nil {
			return err
		}
		discoveryWorker := startDiscoveryWorker(discoveryService)
		caseWorker := startCaseWorker(caseService)
		defer func() {
			discoveryWorker.stop()
			caseWorker.stop()
			waitCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
			defer cancel()
			if err := discoveryWorker.wait(waitCtx); err != nil {
				slog.Warn("discovery worker did not stop in time")
			}
			if err := caseWorker.wait(waitCtx); err != nil {
				slog.Warn("case worker did not stop in time")
			}
		}()
	}

	router, err := newServerRouter(crmRepo, siteRepo, pool, cfg.CorrectionEnabled, strictProfileFrom(cfg.StrictProfile))
	if err != nil {
		return err
	}

	requestCtx, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()

	srv := newHTTPServer(cfg.Server.Addr, router, requestCtx)

	if err := ctx.Err(); err != nil {
		return err
	}
	serveErr := make(chan error, 1)
	go func() {
		slog.Info("http server listening", "addr", cfg.Server.Addr)
		serveErr <- srv.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		// ListenAndServe вернул ошибку до shutdown (например, порт занят)
		return fmt.Errorf("listen and serve: %w", err)
	case <-ctx.Done():
		slog.Info("shutting down")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		cancelRequests()
		return errors.Join(fmt.Errorf("shutdown: %w", err), srv.Close())
	}
	return nil
}

func newServerRouter(crmRepo ports.CRMReader, siteRepo ports.SiteReader, pool *pgxpool.Pool, correctionEnabled bool, strictProfile ports.StrictVerificationProfile) (http.Handler, error) {
	linkRepo := linkPG.NewPGLinkRepo(pool)
	searchService := services.NewClientSearchService(crmRepo, siteRepo)
	tokenKey, err := tokenOutbound.GenerateTokenKey()
	if err != nil {
		return nil, fmt.Errorf("generate assessment token key: %w", err)
	}
	tokenCodec := tokenOutbound.NewHMACToken(tokenKey, ports.SystemClock{})
	linkService := services.NewClientLinkService(crmRepo, siteRepo, linkRepo, tokenCodec, ports.SystemClock{})
	verifier, _ := crmRepo.(ports.CRMStrictVerifier)
	caseQueryService, err := services.NewCaseQueryService(linkRepo, searchService, ports.SystemClock{}, slog.Default(), services.CaseQueryOptions{
		Verifier:      verifier,
		Safety:        linkRepo,
		SourceKey:     discoverySourceKey,
		StrictProfile: strictProfile,
	})
	if err != nil {
		return nil, fmt.Errorf("create case query service: %w", err)
	}
	return web.NewRouter(
		handlers.NewClientHandler(searchService),
		handlers.NewLinkHandler(linkService, correctionEnabled),
		handlers.NewAssessmentHandler(linkService, correctionEnabled),
		handlers.NewCaseHandler(caseQueryService),
		handlers.NewHealthHandler(pool.Ping),
	)
}

func newHTTPServer(addr string, handler http.Handler, requestCtx context.Context) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		BaseContext:       func(net.Listener) context.Context { return requestCtx },
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

func openCRM(cfg config.Config) (ports.CRMReader, error) {
	switch cfg.CRMSource {
	case "", config.CRMCSV:
		return crmCSV.NewCSVCRMRepo(cfg.CSV.CRMPath)
	case config.CRMBitrix24:
		return bitrix24.NewWithOptions(cfg.Bitrix24WebhookURL, bitrix24.Options{
			VerificationMaxPages:        cfg.Discovery.VerificationMaxPages,
			VerificationTimeout:         cfg.Discovery.VerificationTimeout,
			VerificationPredicateLimit:  cfg.Discovery.VerificationPredicateLimit,
			VerificationMaxHTTPAttempts: cfg.Discovery.VerificationMaxHTTPAttempts,
			VerificationPagePause:       cfg.Discovery.VerificationPagePause,
			VerificationPagePauseSet:    true,
			VerificationCooldownBase:    cfg.Discovery.VerificationCooldownBase,
			VerificationCooldownMax:     cfg.Discovery.VerificationCooldownMax,
		})
	default:
		return nil, errors.New("invalid CRM source")
	}
}

func openSite(ctx context.Context, cfg config.Config) (ports.SiteReader, *pgxpool.Pool, error) {
	switch cfg.SiteSource {
	case config.SiteCSV:
		repo, err := siteCSV.NewCSVSiteRepo(cfg.CSV.SitePath)
		if err != nil {
			return nil, nil, err
		}
		return repo, nil, nil
	case config.SitePostgres:
		pool, err := db.NewPool(ctx, cfg.SiteDB)
		if err != nil {
			return nil, nil, fmt.Errorf("initialize PostgreSQL site source: %w", err)
		}
		return sitePG.NewSiteRepo(pool), pool, nil
	default:
		return nil, nil, errors.New("invalid site source")
	}
}

func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}
