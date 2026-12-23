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
	"github.com/437i/client-matcher/backend/internal/domain/link"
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

func TestCaseQueryRepositoryPostgresIntegration(t *testing.T) {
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
	eventCount := func(siteID int64) int {
		t.Helper()
		var count int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM matching_events WHERE site_id=$1", siteID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	caseSnapshot := func(siteID int64) string {
		t.Helper()
		var value string
		if err := pool.QueryRow(ctx, "SELECT COALESCE((SELECT to_jsonb(c)::text FROM matching_cases c WHERE site_id=$1),'')", siteID).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	repo := NewPGLinkRepo(pool)

	if _, err := repo.MarkCaseOpened(ctx, 999); !errors.Is(err, ports.ErrCaseNotFound) {
		t.Fatalf("mark missing case: %v", err)
	}
	if _, err := repo.ActiveLinkBySite(ctx, 999); !errors.Is(err, link.ErrNotFound) {
		t.Fatalf("active link missing: %v", err)
	}
	if _, err := repo.ApplyManualRetry(ctx, 999, 0, ports.CaseResult{State: "needs_review"}); !errors.Is(err, ports.ErrCaseNotFound) {
		t.Fatalf("retry missing case: %v", err)
	}

	exec(`INSERT INTO matching_cases(site_id,state,manual_only,search_completed_at,candidate_ids,candidate_count,verification_status,verification_checked_count,eligible_count,attempt_count,next_attempt_at,revision,updated_at) VALUES
		(10,'needs_review',false,'2026-12-01 00:00:00+00',ARRAY['old'],1,'complete',4,2,1,'2026-12-30 00:00:00+00',5,'2026-12-10 10:00:00+00'),
		(12,'linked',false,NULL,'{}',0,NULL,0,0,0,NULL,1,'2026-12-10 10:00:00+00'),
		(14,'needs_review',false,NULL,'{}',0,NULL,0,0,0,NULL,1,'2026-12-10 10:00:00+00'),
		(15,'needs_review',false,NULL,'{}',0,NULL,0,0,0,NULL,1,'2026-12-10 10:00:00+00'),
		(17,'needs_review',false,'2026-12-02 00:00:00+00',ARRAY['keep'],1,'complete',3,1,1,NULL,1,'2026-12-10 10:00:00+00'),
		(18,'needs_review',false,NULL,ARRAY['x'],1,NULL,0,0,1,NULL,1,'2026-12-10 10:00:00+00'),
		(19,'needs_review',false,'2026-12-01 00:00:00+00',ARRAY['old'],1,'complete',4,2,1,'2026-12-30 00:00:00+00',2,'2026-12-10 10:00:00+00'),
		(21,'pending',false,NULL,'{}',0,NULL,0,0,0,NULL,1,'2026-12-10 10:00:00+00'),
		(22,'pending',false,NULL,'{}',0,NULL,0,0,0,NULL,1,'2026-12-10 10:00:00+00')`)
	exec("UPDATE matching_cases SET lease_owner='worker',lease_until=clock_timestamp()+interval '1 minute' WHERE site_id IN (14,21)")
	exec("UPDATE matching_cases SET lease_owner='worker',lease_until=NULL WHERE site_id=15")
	exec("UPDATE matching_cases SET lease_owner='worker',lease_until=clock_timestamp()-interval '1 second' WHERE site_id=17")
	exec("INSERT INTO client_links(crm_id,site_id) VALUES ('linked-crm',13)")
	exec("INSERT INTO matching_cases(site_id,state,revision,updated_at) VALUES (13,'needs_review',1,'2026-12-10 10:00:00+00')")

	// MarkCaseOpened: COALESCE, no revision/updated_at/manual_only changes, no events.
	beforeOpen, err := repo.GetCase(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := repo.MarkCaseOpened(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if opened.FirstOpenedAt == nil || opened.Revision != beforeOpen.Revision ||
		!opened.UpdatedAt.Equal(beforeOpen.UpdatedAt) || opened.ManualOnly != beforeOpen.ManualOnly {
		t.Fatalf("opened case = %+v, before = %+v", opened, beforeOpen)
	}
	if n := eventCount(10); n != 0 {
		t.Fatalf("mark opened wrote %d events", n)
	}
	firstOpened := *opened.FirstOpenedAt
	openedAgain, err := repo.MarkCaseOpened(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if openedAgain.FirstOpenedAt == nil || !openedAgain.FirstOpenedAt.Equal(firstOpened) {
		t.Fatalf("first_opened_at not idempotent: %v vs %v", openedAgain.FirstOpenedAt, firstOpened)
	}

	// ActiveLinkBySite.
	savedLink, err := repo.ActiveLinkBySite(ctx, 13)
	if err != nil || savedLink.CRMID != "linked-crm" || savedLink.SiteID != 13 || savedLink.ID.String() == "" {
		t.Fatalf("active link = %+v err=%v", savedLink, err)
	}

	// ApplyManualRetry success: completed search_completed event, revision/attempt, manual_only, candidates.
	completedAt := time.Date(2026, 12, 22, 13, 0, 0, 0, time.UTC)
	reviewReason, completedStatus := "candidates_require_review", "completed"
	updated, err := repo.ApplyManualRetry(ctx, 19, 2, ports.CaseResult{
		State:             "needs_review",
		ReasonCode:        &reviewReason,
		SearchStatus:      &completedStatus,
		SearchCompletedAt: &completedAt,
		CandidateIDs:      []string{"c1", "c2"},
		CandidateCount:    2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.State != "needs_review" || !updated.ManualOnly || updated.Revision != 3 || updated.AttemptCount != 2 ||
		updated.NextAttemptAt != nil || updated.SearchCompletedAt == nil || !updated.SearchCompletedAt.Equal(completedAt) ||
		!reflect.DeepEqual(updated.CandidateIDs, []string{"c1", "c2"}) || updated.CandidateCount != 2 ||
		updated.VerificationStatus == nil || *updated.VerificationStatus != "complete" ||
		updated.VerificationCheckedCount != 4 || updated.EligibleCount != 2 ||
		updated.LinkedLinkID != nil || updated.LinkedCRMID != nil {
		t.Fatalf("updated retry case = %+v", updated)
	}
	var eventType, actor string
	var reason *string
	if err := pool.QueryRow(ctx, "SELECT event_type,actor_type,reason_code FROM matching_events WHERE site_id=19 ORDER BY id LIMIT 1").Scan(&eventType, &actor, &reason); err != nil {
		t.Fatal(err)
	}
	if eventType != "retry_requested" || actor != "manual" || reason != nil {
		t.Fatalf("first event = %q/%q/%v", eventType, actor, reason)
	}
	if err := pool.QueryRow(ctx, "SELECT event_type,actor_type,reason_code FROM matching_events WHERE site_id=19 ORDER BY id DESC LIMIT 1").Scan(&eventType, &actor, &reason); err != nil {
		t.Fatal(err)
	}
	if eventType != "search_completed" || actor != "manual" || reason == nil || *reason != reviewReason {
		t.Fatalf("second event = %q/%q/%v", eventType, actor, reason)
	}
	if n := eventCount(19); n != 2 {
		t.Fatalf("success events = %d, want 2", n)
	}

	// Technical failure on expired lease: search_failed, source_error, previous candidates/search_completed_at preserved, lease cleared.
	timeoutReason, failedStatus := "timeout", "failed"
	technical, err := repo.ApplyManualRetry(ctx, 17, 1, ports.CaseResult{
		State:        "search_failed",
		ReasonCode:   &timeoutReason,
		SearchStatus: &failedStatus,
		CandidateIDs: nil,
	})
	if err != nil {
		t.Fatal(err)
	}
	if technical.State != "search_failed" || !technical.ManualOnly || technical.Revision != 2 || technical.AttemptCount != 2 ||
		technical.NextAttemptAt != nil || technical.SearchCompletedAt == nil ||
		!technical.SearchCompletedAt.Equal(time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)) ||
		!reflect.DeepEqual(technical.CandidateIDs, []string{"keep"}) || technical.CandidateCount != 1 ||
		technical.VerificationStatus == nil || *technical.VerificationStatus != "complete" ||
		technical.VerificationCheckedCount != 3 || technical.EligibleCount != 1 {
		t.Fatalf("technical retry case = %+v", technical)
	}
	var leaseOwner *string
	var leaseUntil *time.Time
	if err := pool.QueryRow(ctx, "SELECT lease_owner,lease_until FROM matching_cases WHERE site_id=17").Scan(&leaseOwner, &leaseUntil); err != nil {
		t.Fatal(err)
	}
	if leaseOwner != nil || leaseUntil != nil {
		t.Fatalf("lease not cleared: %v %v", leaseOwner, leaseUntil)
	}
	if err := pool.QueryRow(ctx, "SELECT event_type,actor_type,reason_code FROM matching_events WHERE site_id=17 ORDER BY id DESC LIMIT 1").Scan(&eventType, &actor, &reason); err != nil {
		t.Fatal(err)
	}
	if eventType != "source_error" || actor != "manual" || reason == nil || *reason != timeoutReason {
		t.Fatalf("technical event = %q/%q/%v", eventType, actor, reason)
	}
	if n := eventCount(17); n != 2 {
		t.Fatalf("technical events = %d, want 2", n)
	}

	// Conflicts and not retryable states: no events and no case changes.
	for _, tc := range []struct {
		name        string
		siteID      int64
		revision    int64
		resultState string
		want        error
	}{
		{"stale revision", 18, 0, "needs_review", ports.ErrRevisionConflict},
		{"active lease future", 14, 1, "needs_review", ports.ErrRevisionConflict},
		{"active lease without until", 15, 1, "needs_review", ports.ErrRevisionConflict},
		{"active lease before state", 21, 1, "needs_review", ports.ErrRevisionConflict},
		{"linked state", 12, 1, "needs_review", ports.ErrCaseNotRetryable},
		{"stale revision before linked state", 12, 0, "needs_review", ports.ErrRevisionConflict},
		{"pending state", 22, 1, "needs_review", ports.ErrCaseNotRetryable},
		{"active link", 13, 1, "needs_review", ports.ErrCaseNotRetryable},
		{"invalid result state", 18, 1, "retry_wait", ports.ErrCaseNotRetryable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := caseSnapshot(tc.siteID)
			eventsBefore := eventCount(tc.siteID)
			_, err := repo.ApplyManualRetry(ctx, tc.siteID, tc.revision, ports.CaseResult{State: tc.resultState})
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if after := caseSnapshot(tc.siteID); after != before {
				t.Fatalf("rejected retry changed case:\nbefore %s\nafter  %s", before, after)
			}
			if got := eventCount(tc.siteID); got != eventsBefore {
				t.Fatalf("rejected retry added events: %d -> %d", eventsBefore, got)
			}
		})
	}

	// MarkCaseOpened disappearing case (delete after initial read).
	if _, err := repo.MarkCaseOpened(ctx, 13); err != nil {
		t.Fatal(err)
	}
	exec("DELETE FROM matching_cases WHERE site_id=22")
	if _, err := repo.MarkCaseOpened(ctx, 22); !errors.Is(err, ports.ErrCaseNotFound) {
		t.Fatalf("mark disappeared case: %v", err)
	}
}
