package postgres

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/migrations"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func TestMatchingStorage(t *testing.T) {
	dsn := os.Getenv("CLIENT_MATCHER_MATCHING_TEST_DSN")
	if dsn == "" {
		t.Skip("set CLIENT_MATCHER_MATCHING_TEST_DSN to disposable empty synthetic PostgreSQL")
	}
	ctx := t.Context()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var empty bool
	if err := pool.QueryRow(ctx, "SELECT to_regclass('client_links') IS NULL AND to_regclass('goose_db_version') IS NULL").Scan(&empty); err != nil || !empty {
		t.Fatalf("requires empty database: %v", err)
	}
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	exec := func(q string) { t.Helper(); _, err := pool.Exec(ctx, q); must(err) }
	count := func(q string, want int) {
		t.Helper()
		var n int
		must(pool.QueryRow(ctx, q).Scan(&n))
		if n != want {
			t.Fatalf("count=%d want %d: %s", n, want, q)
		}
	}
	_, err = provider.UpTo(ctx, 20261218120000)
	must(err)
	exec("INSERT INTO client_links(crm_id,site_id,manually_confirmed,confirmation_reason,confirmation_codes,confirmed_at,assessment_rule_version) VALUES ('a',1,true,'',ARRAY['name:crm_title_uf_conflict'],now(),5)")
	_, err = provider.Up(ctx)
	must(err)
	count("SELECT count(*) FROM client_links WHERE decision_origin='manual' AND decision_rule_version IS NULL AND manually_confirmed AND assessment_rule_version=5", 1)
	_, err = provider.Down(ctx)
	must(err)
	count("SELECT count(*) FROM client_links WHERE crm_id='a' AND manually_confirmed", 1)
	_, err = provider.Up(ctx)
	must(err)
	r := NewPGLinkRepo(pool)
	l, err := r.AcquireDiscovery(ctx, "site", "first", time.Minute)
	must(err)
	must(r.InitializeDiscovery(ctx, "site", l, ports.Baseline{BoundaryAt: time.Now(), IDs: []int64{1}}))
	now := time.Date(2026, 12, 22, 0, 0, 0, 123456000, time.UTC)
	id := int64(2)
	p := ports.DiscoveryProgress{CursorCreatedAt: &now, CursorID: &id}
	sites := []ports.DiscoveredSite{{SiteID: 1}, {SiteID: 2, CreatedAt: &now}}
	exec("ALTER TABLE site_discovery ADD CONSTRAINT synthetic_cursor_failure CHECK (cursor_id IS NULL)")
	if err := r.AcceptPage(ctx, "site", l, sites, p); err == nil {
		t.Fatal("expected failed cursor update")
	}
	count("SELECT count(*) FROM matching_cases", 0)
	exec("ALTER TABLE site_discovery DROP CONSTRAINT synthetic_cursor_failure")
	must(r.AcceptPage(ctx, "site", l, sites, p))
	must(r.AcceptPage(ctx, "site", l, sites, p))
	count("SELECT count(*) FROM matching_cases", 1)
	count("SELECT count(*) FROM matching_events WHERE event_type='discovered'", 1)
	exec("UPDATE site_discovery SET lease_until=clock_timestamp()-interval '1 second'")
	newer, err := r.AcquireDiscovery(ctx, "site", "second", time.Minute)
	must(err)
	if newer.Generation <= l.Generation {
		t.Fatal("lease generation did not advance")
	}
	if err := r.AcceptPage(ctx, "site", l, nil, p); !errors.Is(err, ports.ErrLeaseLost) {
		t.Fatalf("old lease: %v", err)
	}
	c, old, err := r.ClaimCase(ctx, "first", time.Minute)
	must(err)
	if c.SiteID != 2 {
		t.Fatal(c.SiteID)
	}
	exec("UPDATE matching_cases SET lease_until=clock_timestamp()-interval '1 second'")
	c, lease, err := r.ClaimCase(ctx, "second", time.Minute)
	must(err)
	if err := r.FinishCase(ctx, c.SiteID, old, ports.CaseResult{State: "needs_review"}); !errors.Is(err, ports.ErrLeaseLost) {
		t.Fatalf("old case lease: %v", err)
	}
	manual := ports.LinkWrite{Decision: link.Decision{SiteID: 2, CRMID: "manual", RuleVersion: 6}}
	auto := ports.LinkWrite{Decision: link.Decision{SiteID: 2, CRMID: "auto", RuleVersion: 6}, AutomaticLease: &lease, SourceKey: "site"}
	exec("ALTER TABLE matching_events ADD CONSTRAINT synthetic_event_failure CHECK (event_type NOT IN ('manual_linked','auto_linked'))")
	if _, err := r.SaveLink(ctx, manual); err == nil {
		t.Fatal("expected failed event")
	}
	count("SELECT count(*) FROM client_links WHERE site_id=2", 0)
	exec("ALTER TABLE matching_events DROP CONSTRAINT synthetic_event_failure")
	results := make(chan error, 2)
	start := make(chan struct{})
	for _, w := range []ports.LinkWrite{manual, auto} {
		go func(w ports.LinkWrite) { <-start; _, err := r.SaveLink(context.Background(), w); results <- err }(w)
	}
	close(start)
	a, b := <-results, <-results
	if (a == nil) == (b == nil) {
		t.Fatalf("race: %v %v", a, b)
	}
	count("SELECT count(*) FROM client_links WHERE site_id=2", 1)
	count("SELECT count(*) FROM matching_events WHERE event_type IN ('manual_linked','auto_linked')", 1)
	detail, err := r.GetCase(ctx, 2)
	must(err)
	if detail.State != "linked" || detail.LinkedLinkID == nil {
		t.Fatalf("case not linked: %+v", detail)
	}
	list, err := r.ListCases(ctx, ports.CaseFilter{States: []string{"linked"}})
	must(err)
	if len(list) != 1 {
		t.Fatal(list)
	}
	crm := *detail.LinkedCRMID
	must(r.RevokeLink(ctx, *detail.LinkedLinkID, "staff", "synthetic"))
	revoked, err := r.WasPairRevoked(ctx, 2, crm)
	must(err)
	if !revoked {
		t.Fatal("missing history")
	}
	occupied, site, err := r.LookupBySourceIDs(ctx, crm, 2)
	must(err)
	if occupied || site {
		t.Fatal("occupied after revoke")
	}
	restored, err := r.SaveLink(ctx, ports.LinkWrite{Decision: link.Decision{SiteID: 2, CRMID: crm, RuleVersion: 6}})
	must(err)
	duplicate, err := r.SaveLink(ctx, ports.LinkWrite{Decision: link.Decision{SiteID: 2, CRMID: crm, RuleVersion: 6}})
	must(err)
	if restored.ID != duplicate.ID {
		t.Fatal("duplicate link")
	}
	if _, err := r.ReplaceLink(ctx, restored.ID, ports.LinkWrite{Decision: link.Decision{SiteID: 2, CRMID: "a", RuleVersion: 6}}, "synthetic"); !errors.Is(err, link.ErrCRMAlreadyLinked) {
		t.Fatalf("replace conflict: %v", err)
	}
	detail, err = r.GetCase(ctx, 2)
	must(err)
	if detail.LinkedLinkID == nil || *detail.LinkedLinkID != restored.ID {
		t.Fatal("failed replacement altered case")
	}
	replacement, err := r.ReplaceLink(ctx, restored.ID, ports.LinkWrite{Decision: link.Decision{SiteID: 2, CRMID: "b", RuleVersion: 6}}, "synthetic")
	must(err)
	if replacement.ID == restored.ID {
		t.Fatal("replacement reused UUID")
	}
	// A historical link can coexist with a case that has not yet been reconciled.
	exec("INSERT INTO matching_cases(site_id,state,linked_link_id,linked_crm_id) SELECT site_id,'linked',id,crm_id FROM client_links WHERE site_id=1")
	exec("UPDATE matching_cases SET state='needs_review',linked_link_id=NULL,linked_crm_id=NULL WHERE site_id=2")
	links, err := r.List(ctx)
	must(err)
	if len(links) != 2 || links[0].SiteID != 1 || links[0].CRMID != "a" || links[1].ID != replacement.ID || links[1].CRMID != "b" {
		t.Fatalf("unexpected replacement fixture: %+v", links)
	}
	snapshot := func() [3]string {
		t.Helper()
		var state [3]string
		must(pool.QueryRow(ctx, `SELECT
			(SELECT jsonb_agg(to_jsonb(l) ORDER BY site_id)::text FROM client_links l),
			(SELECT jsonb_agg(to_jsonb(c) ORDER BY site_id)::text FROM matching_cases c),
			(SELECT jsonb_agg(to_jsonb(e) ORDER BY id)::text FROM matching_events e)`).Scan(&state[0], &state[1], &state[2]))
		return state
	}
	before := snapshot()
	writeB := ports.LinkWrite{Decision: link.Decision{SiteID: 2, CRMID: "b", RuleVersion: 6}}
	if _, err := r.ReplaceLink(ctx, links[0].ID, writeB, "synthetic occupied pair"); !errors.Is(err, link.ErrSiteAlreadyLinked) && !errors.Is(err, link.ErrCRMAlreadyLinked) {
		t.Fatalf("replace with existing pair: expected conflict, got %v", err)
	}
	if snapshot() != before {
		t.Fatal("failed replacement changed links, cases or events")
	}
	duplicate, err = r.SaveLink(ctx, writeB)
	must(err)
	if duplicate.ID != replacement.ID || snapshot() != before {
		t.Fatal("idempotent save changed links, cases or events")
	}
	newLink, err := r.ReplaceLink(ctx, links[0].ID, ports.LinkWrite{Decision: link.Decision{SiteID: 1, CRMID: "free", RuleVersion: 6}}, "synthetic free pair")
	must(err)
	if newLink.ID == links[0].ID {
		t.Fatal("replacement reused UUID")
	}
	count("SELECT count(*) FROM client_links WHERE (site_id=1 AND crm_id='free') OR (site_id=2 AND crm_id='b')", 2)
	if _, err := pool.Exec(ctx, "DELETE FROM matching_events"); err == nil {
		t.Fatal("history mutable")
	}
	if _, err := r.SaveLink(ctx, ports.LinkWrite{Decision: link.Decision{SiteID: 99, CRMID: "historical", RuleVersion: 6}}); err != nil {
		t.Fatal(err)
	}
	count("SELECT count(*) FROM matching_cases WHERE site_id=99", 0)
	if _, err := provider.Down(ctx); err == nil {
		t.Fatal("unsafe Down succeeded")
	}
	count("SELECT count(*) FROM matching_events WHERE event_type='link_revoked'", 1)
}
