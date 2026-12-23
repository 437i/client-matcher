package postgres

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/migrations"
)

func TestManualSaveLinkPostgresIntegration(t *testing.T) {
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

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := pool.Exec(ctx, query, args...)
		must(err)
	}
	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		must(pool.QueryRow(ctx, query, args...).Scan(&n))
		return n
	}
	snapshot := func() [3]string {
		t.Helper()
		var state [3]string
		must(pool.QueryRow(ctx, `SELECT
			COALESCE((SELECT jsonb_agg(to_jsonb(l) ORDER BY site_id)::text FROM client_links l),'[]'),
			COALESCE((SELECT jsonb_agg(to_jsonb(c) ORDER BY site_id)::text FROM matching_cases c),'[]'),
			COALESCE((SELECT jsonb_agg(to_jsonb(e) ORDER BY id)::text FROM matching_events e),'[]')`).Scan(&state[0], &state[1], &state[2]))
		return state
	}

	repo := NewPGLinkRepo(pool)

	// Manual save while a worker holds an active lease.
	exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (10,'pending',5)")
	claimed, lease, err := repo.ClaimCase(ctx, "worker", time.Minute)
	must(err)
	if claimed.SiteID != 10 || lease.Owner != "worker" || lease.Revision != claimed.Revision {
		t.Fatalf("claim=%+v lease=%+v", claimed, lease)
	}
	confirmation := &link.Confirmation{Reason: "Проверено", At: time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC), Codes: []string{"name:mismatch"}}
	manual := ports.LinkWrite{Decision: link.Decision{CRMID: "crm-10", SiteID: 10, RuleVersion: 6, Confirmation: confirmation}}
	saved, err := repo.SaveLink(ctx, manual)
	must(err)
	if saved.ID == uuid.Nil || saved.CRMID != "crm-10" || saved.SiteID != 10 {
		t.Fatalf("saved=%+v", saved)
	}
	var origin string
	var ruleVersion *int
	var manuallyConfirmed bool
	var reason string
	var codes []string
	var confirmedAt time.Time
	var assessmentVersion int
	must(pool.QueryRow(ctx, "SELECT decision_origin,decision_rule_version,manually_confirmed,confirmation_reason,confirmation_codes,confirmed_at,assessment_rule_version FROM client_links WHERE id=$1", saved.ID).Scan(&origin, &ruleVersion, &manuallyConfirmed, &reason, &codes, &confirmedAt, &assessmentVersion))
	if origin != "manual" || ruleVersion != nil || !manuallyConfirmed || reason != "Проверено" || !slices.Equal(codes, []string{"name:mismatch"}) || !confirmedAt.Equal(confirmation.At) || assessmentVersion != 6 {
		t.Fatalf("audit origin=%q rule=%v confirmed=%v reason=%q codes=%v at=%v version=%d", origin, ruleVersion, manuallyConfirmed, reason, codes, confirmedAt, assessmentVersion)
	}
	var eventType, actorType, crmID string
	var eventSiteID int64
	var eventLinkID uuid.UUID
	var eventRuleVersion int
	var snapshotID string
	must(pool.QueryRow(ctx, "SELECT event_type,actor_type,site_id,link_id,crm_id,rule_version,snapshot->>'id' FROM matching_events WHERE site_id=10 ORDER BY id DESC LIMIT 1").Scan(&eventType, &actorType, &eventSiteID, &eventLinkID, &crmID, &eventRuleVersion, &snapshotID))
	if eventType != "manual_linked" || actorType != "manual" || eventSiteID != 10 || eventLinkID != saved.ID || crmID != "crm-10" || eventRuleVersion != 6 || snapshotID != saved.ID.String() {
		t.Fatalf("event=%q/%q site=%d link=%v crm=%q version=%d snapshot=%q", eventType, actorType, eventSiteID, eventLinkID, crmID, eventRuleVersion, snapshotID)
	}
	detail, err := repo.GetCase(ctx, 10)
	must(err)
	if detail.State != "linked" || !detail.ManualOnly || detail.ReasonCode != nil || detail.LinkedLinkID == nil || *detail.LinkedLinkID != saved.ID || detail.LinkedCRMID == nil || *detail.LinkedCRMID != "crm-10" || detail.Revision != lease.Revision+1 || detail.NextAttemptAt != nil {
		t.Fatalf("case after manual save: %+v", detail)
	}
	count("SELECT count(*) FROM matching_cases WHERE site_id=10 AND lease_owner IS NULL AND lease_until IS NULL")
	before := snapshot()
	if err := repo.FinishCase(ctx, 10, lease, ports.CaseResult{State: "needs_review"}); !errors.Is(err, ports.ErrLeaseLost) {
		t.Fatalf("stale finish: %v", err)
	}
	if snapshot() != before {
		t.Fatal("stale finish changed state")
	}
	detail, err = repo.GetCase(ctx, 10)
	must(err)
	if detail.State != "linked" || !detail.ManualOnly {
		t.Fatalf("case after stale finish: %+v", detail)
	}

	// Repeated manual save of the same pair is idempotent and leaves case/events intact.
	before = snapshot()
	duplicate, err := repo.SaveLink(ctx, manual)
	must(err)
	if duplicate.ID != saved.ID || snapshot() != before {
		t.Fatalf("duplicate manual save: id=%v before=%v after=%v", duplicate.ID, before, snapshot())
	}

	// Occupied CRM and SITE IDs roll back without touching foreign rows.
	exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (30,'pending',1)")
	before = snapshot()
	if _, err := repo.SaveLink(ctx, ports.LinkWrite{Decision: link.Decision{CRMID: "crm-10", SiteID: 30, RuleVersion: 6}}); !errors.Is(err, link.ErrCRMAlreadyLinked) {
		t.Fatalf("CRM conflict: %v", err)
	}
	if snapshot() != before {
		t.Fatal("CRM conflict changed state")
	}
	if _, err := repo.SaveLink(ctx, ports.LinkWrite{Decision: link.Decision{CRMID: "free-crm", SiteID: 10, RuleVersion: 6}}); !errors.Is(err, link.ErrSiteAlreadyLinked) {
		t.Fatalf("SITE conflict: %v", err)
	}
	if snapshot() != before {
		t.Fatal("SITE conflict changed state")
	}

	// Historical SITE without a case stores the link and event but does not create a case.
	historical, err := repo.SaveLink(ctx, ports.LinkWrite{Decision: link.Decision{CRMID: "crm-40", SiteID: 40, RuleVersion: 6}})
	must(err)
	if count("SELECT count(*) FROM matching_cases WHERE site_id=40") != 0 {
		t.Fatal("historical save created a case")
	}
	if count("SELECT count(*) FROM matching_events WHERE site_id=40 AND event_type='manual_linked' AND actor_type='manual' AND link_id=$1 AND crm_id='crm-40'", historical.ID) != 1 {
		t.Fatal("historical save missing manual_linked event")
	}
	if historical.CRMID != "crm-40" || historical.SiteID != 40 {
		t.Fatalf("historical=%+v", historical)
	}

	// Event insert failure rolls back both the link and the case update.
	exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (50,'pending',3)")
	exec("ALTER TABLE matching_events ADD CONSTRAINT synthetic_manual_event_failure CHECK (site_id IS DISTINCT FROM 50)")
	before = snapshot()
	if _, err := repo.SaveLink(ctx, ports.LinkWrite{Decision: link.Decision{CRMID: "crm-50", SiteID: 50, RuleVersion: 6}}); err == nil {
		t.Fatal("expected event failure")
	}
	if snapshot() != before {
		t.Fatal("event failure left partial changes")
	}
	if count("SELECT count(*) FROM matching_cases WHERE site_id=50 AND state='pending' AND revision=3") != 1 || count("SELECT count(*) FROM client_links WHERE site_id=50") != 0 {
		t.Fatal("event failure changed link or case")
	}
	exec("ALTER TABLE matching_events DROP CONSTRAINT synthetic_manual_event_failure")

	// Revoked pair: automatic path still refuses, explicit manual restore is allowed.
	exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (60,'pending',1)")
	first, err := repo.SaveLink(ctx, ports.LinkWrite{Decision: link.Decision{CRMID: "crm-60", SiteID: 60, RuleVersion: 6}})
	must(err)
	must(repo.RevokeLink(ctx, first.ID, "staff", "synthetic"))
	revoked, err := repo.WasPairRevoked(ctx, 60, "crm-60")
	must(err)
	if !revoked {
		t.Fatal("revoked pair not recorded")
	}
	exec("INSERT INTO site_discovery(source_key,initialized_at,auto_write_paused) VALUES ('site',clock_timestamp(),false)")
	exec("UPDATE matching_cases SET state='pending',reason_code=NULL,manual_only=false,lease_owner='auto',lease_until=clock_timestamp()+interval '1 minute',generation=7,revision=9 WHERE site_id=60")
	before = snapshot()
	autoWrite := ports.LinkWrite{
		Decision:       link.Decision{CRMID: "crm-60", SiteID: 60, RuleVersion: 6},
		AutomaticLease: &ports.Lease{Owner: "auto", Generation: 7, Revision: 9},
		SourceKey:      "site",
	}
	if _, err := repo.SaveLink(ctx, autoWrite); !errors.Is(err, ports.ErrRevokedPair) {
		t.Fatalf("automatic revoked pair: %v", err)
	}
	if snapshot() != before {
		t.Fatal("automatic revoked pair changed state")
	}
	restored, err := repo.SaveLink(ctx, ports.LinkWrite{Decision: link.Decision{CRMID: "crm-60", SiteID: 60, RuleVersion: 6}})
	must(err)
	if restored.ID == first.ID {
		t.Fatal("manual restore reused revoked link UUID")
	}
	if count("SELECT count(*) FROM matching_events WHERE site_id=60 AND event_type='manual_linked' AND actor_type='manual' AND link_id=$1", restored.ID) != 1 {
		t.Fatal("manual restore missing manual_linked event")
	}
	detail, err = repo.GetCase(ctx, 60)
	must(err)
	if detail.State != "linked" || !detail.ManualOnly || detail.LinkedLinkID == nil || *detail.LinkedLinkID != restored.ID || detail.Revision != 10 {
		t.Fatalf("case after manual restore: %+v", detail)
	}
	count("SELECT count(*) FROM matching_cases WHERE site_id=60 AND lease_owner IS NULL AND lease_until IS NULL")
	revoked, err = repo.WasPairRevoked(ctx, 60, "crm-60")
	must(err)
	if !revoked {
		t.Fatal("manual restore cleared revoked history")
	}
}
