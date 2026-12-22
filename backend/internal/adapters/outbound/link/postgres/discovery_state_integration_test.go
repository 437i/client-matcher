package postgres

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/migrations"
)

func TestDiscoveryStatePostgresIntegration(t *testing.T) {
	dsn := os.Getenv("CLIENT_MATCHER_MATCHING_TEST_DSN")
	if dsn == "" {
		t.Skip("set CLIENT_MATCHER_MATCHING_TEST_DSN to disposable empty synthetic PostgreSQL")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var empty bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('client_links') IS NULL AND to_regclass('goose_db_version') IS NULL").Scan(&empty); err != nil || !empty {
		t.Fatalf("requires empty database: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanupCtx, "DROP TABLE IF EXISTS matching_events, matching_cases, site_discovery_baseline_ids, site_discovery, client_links, goose_db_version CASCADE")
		_, _ = pool.Exec(cleanupCtx, "DROP FUNCTION IF EXISTS reject_matching_event_mutation()")
	})
	sqlDB := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = sqlDB.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}

	repo := NewPGLinkRepo(pool)
	if _, err := repo.ReadDiscovery(ctx, "site"); !errors.Is(err, ports.ErrDiscoveryStateMissing) {
		t.Fatalf("empty discovery state: %v", err)
	}
	lease, err := repo.AcquireDiscovery(ctx, "site", "worker-a", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	boundary := time.Date(2026, 12, 22, 0, 0, 0, 123456000, time.UTC)
	maxID := int64(2)
	if err := repo.InitializeDiscovery(ctx, "site", lease, ports.Baseline{
		BoundaryAt:   boundary,
		MaxID:        &maxID,
		MaxCreatedAt: &boundary,
		IDs:          []int64{1, 2},
		CursorID:     &maxID,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO client_links(crm_id,site_id) VALUES ('linked-site',3)"); err != nil {
		t.Fatal(err)
	}

	cursorAt := boundary.Add(time.Minute)
	cursorID := int64(4)
	reconcileCursor := int64(3)
	reconcileUpper := int64(10)
	sites := []ports.DiscoveredSite{
		{SiteID: 1, CreatedAt: &boundary},
		{SiteID: 2},
		{SiteID: 3, CreatedAt: &boundary},
		{SiteID: 4, CreatedAt: &cursorAt},
	}
	if err := repo.AcceptPage(ctx, "site", lease, sites, ports.DiscoveryProgress{
		CursorCreatedAt:   &cursorAt,
		CursorID:          &cursorID,
		ReconcileCursorID: &reconcileCursor,
		ReconcileUpperID:  &reconcileUpper,
	}); err != nil {
		t.Fatal(err)
	}
	var caseCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM matching_cases").Scan(&caseCount); err != nil || caseCount != 1 {
		t.Fatalf("cases after page = %d, err = %v", caseCount, err)
	}
	var caseSiteID int64
	if err := pool.QueryRow(ctx, "SELECT site_id FROM matching_cases").Scan(&caseSiteID); err != nil || caseSiteID != 4 {
		t.Fatalf("case site_id = %d, err = %v", caseSiteID, err)
	}
	state, err := repo.ReadDiscovery(ctx, "site")
	if err != nil {
		t.Fatal(err)
	}
	if state.ReconcileCursorID == nil || *state.ReconcileCursorID != reconcileCursor ||
		state.ReconcileUpperID == nil || *state.ReconcileUpperID != reconcileUpper {
		t.Fatalf("reconcile progress not preserved: %+v", state.DiscoveryProgress)
	}
	if state.LastReconciledAt != nil {
		t.Fatalf("last reconciled unexpectedly set: %v", state.LastReconciledAt)
	}
	if state.CursorCreatedAt == nil || !state.CursorCreatedAt.Equal(cursorAt) || state.CursorID == nil || *state.CursorID != cursorID {
		t.Fatalf("cursor = %+v, want (%v, %d)", state.DiscoveryProgress, cursorAt, cursorID)
	}

	reconciledAt := boundary.Add(2 * time.Minute)
	if err := repo.AcceptPage(ctx, "site", lease, nil, ports.DiscoveryProgress{
		CursorCreatedAt:  &cursorAt,
		CursorID:         &cursorID,
		LastReconciledAt: &reconciledAt,
	}); err != nil {
		t.Fatal(err)
	}
	state, err = repo.ReadDiscovery(ctx, "site")
	if err != nil {
		t.Fatal(err)
	}
	if state.ReconcileCursorID != nil || state.ReconcileUpperID != nil {
		t.Fatalf("reconcile progress not cleared: %+v", state.DiscoveryProgress)
	}
	if state.LastReconciledAt == nil || !state.LastReconciledAt.Equal(reconciledAt) {
		t.Fatalf("last reconciled = %v, want %v", state.LastReconciledAt, reconciledAt)
	}
	if state.CursorCreatedAt == nil || !state.CursorCreatedAt.Equal(cursorAt) || state.CursorID == nil || *state.CursorID != cursorID {
		t.Fatalf("cursor changed on completion: %+v", state.DiscoveryProgress)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM matching_cases").Scan(&caseCount); err != nil || caseCount != 1 {
		t.Fatalf("cases after completion = %d, err = %v", caseCount, err)
	}
	var discoveredEvents int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM matching_events WHERE event_type='discovered'").Scan(&discoveredEvents); err != nil || discoveredEvents != 1 {
		t.Fatalf("discovered events = %d, err = %v", discoveredEvents, err)
	}
}
