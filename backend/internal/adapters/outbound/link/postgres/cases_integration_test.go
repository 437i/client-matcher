package postgres

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/migrations"
)

func TestCaseRepositoryPostgresIntegration(t *testing.T) {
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

	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	repo := NewPGLinkRepo(pool)

	if _, _, err := repo.ClaimCase(ctx, "worker", time.Minute); !errors.Is(err, ports.ErrCaseNotFound) {
		t.Fatalf("empty claim: %v", err)
	}
	if _, err := repo.GetCase(ctx, 999); !errors.Is(err, ports.ErrCaseNotFound) {
		t.Fatalf("missing case: %v", err)
	}

	exec(`INSERT INTO matching_cases(site_id,state,manual_only,search_completed_at,candidate_ids,candidate_count,verification_status,verification_checked_count,eligible_count,attempt_count,revision) VALUES
		(1,'pending',false,'2026-12-01 00:00:00+00',ARRAY['old-crm'],1,'complete',4,2,0,0),
		(2,'pending',true,NULL,'{}',0,NULL,0,0,0,0),
		(3,'linked',false,NULL,'{}',0,NULL,0,0,0,0)`)

	claimed, lease1, err := repo.ClaimCase(ctx, "worker", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if claimed.SiteID != 1 || lease1.Owner != "worker" || lease1.Revision != claimed.Revision {
		t.Fatalf("first claim = %+v / %+v", claimed, lease1)
	}
	if _, _, err := repo.ClaimCase(ctx, "worker", time.Minute); !errors.Is(err, ports.ErrCaseNotFound) {
		t.Fatalf("manual_only/linked/leased claim: %v", err)
	}

	retryReason, failedStatus := "timeout", "failed"
	if err := repo.FinishCase(ctx, 1, lease1, ports.CaseResult{
		State:        "retry_wait",
		ReasonCode:   &retryReason,
		SearchStatus: &failedStatus,
	}); err != nil {
		t.Fatal(err)
	}
	detail, err := repo.GetCase(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if detail.State != "retry_wait" || detail.ReasonCode == nil || *detail.ReasonCode != retryReason ||
		detail.ManualOnly || detail.AttemptCount != 1 || detail.Revision != 2 ||
		detail.SearchCompletedAt == nil || !detail.SearchCompletedAt.Equal(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)) ||
		!reflect.DeepEqual(detail.CandidateIDs, []string{"old-crm"}) || detail.CandidateCount != 1 ||
		detail.VerificationStatus == nil || *detail.VerificationStatus != "complete" ||
		detail.VerificationCheckedCount != 4 || detail.EligibleCount != 2 {
		t.Fatalf("retry_wait detail = %+v", detail)
	}
	var eventType, actor, reason string
	var eventSiteID int64
	if err := pool.QueryRow(ctx, "SELECT event_type,actor_type,site_id,reason_code FROM matching_events WHERE site_id=1").Scan(&eventType, &actor, &eventSiteID, &reason); err != nil {
		t.Fatal(err)
	}
	if eventType != "source_error" || actor != "automatic" || eventSiteID != 1 || reason != retryReason {
		t.Fatalf("retry event = %q/%q/%d/%q", eventType, actor, eventSiteID, reason)
	}

	claimed, lease, err := repo.ClaimCase(ctx, "worker", time.Minute)
	if err != nil || claimed.SiteID != 1 || lease.Revision != claimed.Revision || claimed.Revision != 3 {
		t.Fatalf("second claim = %+v / %+v err=%v", claimed, lease, err)
	}
	completedAt := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	reviewReason, completedStatus := "candidates_require_review", "completed"
	if err := repo.FinishCase(ctx, 1, lease, ports.CaseResult{
		State:             "needs_review",
		ReasonCode:        &reviewReason,
		SearchStatus:      &completedStatus,
		SearchCompletedAt: &completedAt,
		CandidateIDs:      []string{"crm-b", "crm-a"},
		CandidateCount:    2,
	}); err != nil {
		t.Fatal(err)
	}
	detail, err = repo.GetCase(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if detail.State != "needs_review" || !detail.ManualOnly || detail.AttemptCount != 2 || detail.Revision != 4 ||
		detail.SearchCompletedAt == nil || !detail.SearchCompletedAt.Equal(completedAt) ||
		!reflect.DeepEqual(detail.CandidateIDs, []string{"crm-b", "crm-a"}) || detail.CandidateCount != 2 ||
		detail.VerificationStatus == nil || *detail.VerificationStatus != "complete" ||
		detail.VerificationCheckedCount != 4 || detail.EligibleCount != 2 {
		t.Fatalf("needs_review detail = %+v", detail)
	}
	if err := pool.QueryRow(ctx, "SELECT event_type,reason_code FROM matching_events WHERE site_id=1 ORDER BY id DESC LIMIT 1").Scan(&eventType, &reason); err != nil {
		t.Fatal(err)
	}
	if eventType != "search_completed" || reason != reviewReason {
		t.Fatalf("review event = %q/%q", eventType, reason)
	}

	exec(`INSERT INTO matching_cases(site_id,state,search_completed_at,candidate_ids,candidate_count,verification_status,verification_checked_count,eligible_count) VALUES
		(4,'pending','2026-12-02 00:00:00+00',ARRAY['stale'],2,'complete',3,1),
		(5,'pending','2026-12-03 00:00:00+00',ARRAY['keep'],1,'complete',3,1)`)

	claimed, lease, err = repo.ClaimCase(ctx, "worker", time.Minute)
	if err != nil || claimed.SiteID != 4 {
		t.Fatalf("third claim = %+v err=%v", claimed, err)
	}
	if err := repo.FinishCase(ctx, 4, lease, ports.CaseResult{
		State:             "no_candidates",
		SearchStatus:      &completedStatus,
		SearchCompletedAt: &completedAt,
		CandidateIDs:      []string{},
		CandidateCount:    0,
	}); err != nil {
		t.Fatal(err)
	}
	detail, err = repo.GetCase(ctx, 4)
	if err != nil {
		t.Fatal(err)
	}
	if detail.State != "no_candidates" || detail.ReasonCode != nil || !detail.ManualOnly ||
		len(detail.CandidateIDs) != 0 || detail.CandidateCount != 0 ||
		detail.VerificationStatus == nil || *detail.VerificationStatus != "complete" ||
		detail.VerificationCheckedCount != 3 || detail.EligibleCount != 1 {
		t.Fatalf("no_candidates detail = %+v", detail)
	}

	claimed, lease5, err := repo.ClaimCase(ctx, "worker", time.Minute)
	if err != nil || claimed.SiteID != 5 {
		t.Fatalf("fourth claim = %+v err=%v", claimed, err)
	}
	searchFailedReason := "search_failed"
	if err := repo.FinishCase(ctx, 5, lease5, ports.CaseResult{
		State:        "search_failed",
		ReasonCode:   &searchFailedReason,
		SearchStatus: &failedStatus,
	}); err != nil {
		t.Fatal(err)
	}
	detail, err = repo.GetCase(ctx, 5)
	if err != nil {
		t.Fatal(err)
	}
	if detail.State != "search_failed" || !detail.ManualOnly || detail.AttemptCount != 1 ||
		detail.SearchCompletedAt == nil || !detail.SearchCompletedAt.Equal(time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)) ||
		!reflect.DeepEqual(detail.CandidateIDs, []string{"keep"}) || detail.CandidateCount != 1 ||
		detail.VerificationStatus == nil || *detail.VerificationStatus != "complete" ||
		detail.VerificationCheckedCount != 3 || detail.EligibleCount != 1 {
		t.Fatalf("search_failed detail = %+v", detail)
	}
	if err := pool.QueryRow(ctx, "SELECT event_type FROM matching_events WHERE site_id=5").Scan(&eventType); err != nil {
		t.Fatal(err)
	}
	if eventType != "source_error" {
		t.Fatalf("search_failed event = %q", eventType)
	}

	exec("INSERT INTO matching_cases(site_id,state) VALUES (6,'pending')")
	claimed, lease6, err := repo.ClaimCase(ctx, "worker", time.Minute)
	if err != nil || claimed.SiteID != 6 {
		t.Fatalf("fifth claim = %+v err=%v", claimed, err)
	}
	if err := repo.FinishCase(ctx, 6, lease6, ports.CaseResult{State: "linked"}); !errors.Is(err, ports.ErrLeaseLost) {
		t.Fatalf("linked state finish: %v", err)
	}
	detail, err = repo.GetCase(ctx, 6)
	if err != nil || detail.State != "pending" || detail.ManualOnly || detail.AttemptCount != 0 {
		t.Fatalf("case changed after rejected finish: %+v err=%v", detail, err)
	}
	revision6 := detail.Revision
	for _, tc := range []struct {
		name  string
		lease ports.Lease
	}{
		{"wrong owner", ports.Lease{Owner: lease6.Owner + "-other", Generation: lease6.Generation, Revision: lease6.Revision}},
		{"stale generation", ports.Lease{Owner: lease6.Owner, Generation: lease6.Generation - 1, Revision: lease6.Revision}},
		{"stale revision", ports.Lease{Owner: lease6.Owner, Generation: lease6.Generation, Revision: lease6.Revision - 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := repo.FinishCase(ctx, 6, tc.lease, ports.CaseResult{State: "retry_wait"}); !errors.Is(err, ports.ErrLeaseLost) {
				t.Fatalf("stale lease finish: %v", err)
			}
		})
	}
	detail, err = repo.GetCase(ctx, 6)
	if err != nil || detail.State != "pending" || detail.ManualOnly || detail.AttemptCount != 0 || detail.Revision != revision6 {
		t.Fatalf("case changed after rejected stale lease finishes: %+v err=%v", detail, err)
	}
	if err := repo.FinishCase(ctx, 1, lease1, ports.CaseResult{State: "needs_review"}); !errors.Is(err, ports.ErrLeaseLost) {
		t.Fatalf("finished case stale lease finish: %v", err)
	}
	detail, err = repo.GetCase(ctx, 1)
	if err != nil || detail.State != "needs_review" || detail.Revision != 4 {
		t.Fatalf("finished case changed after stale lease finish: %+v err=%v", detail, err)
	}
	if _, _, err := repo.ClaimCase(ctx, "worker", time.Minute); !errors.Is(err, ports.ErrCaseNotFound) {
		t.Fatalf("remaining claim: %v", err)
	}
}
