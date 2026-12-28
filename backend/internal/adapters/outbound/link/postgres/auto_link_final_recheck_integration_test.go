package postgres

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/application/services"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
	"github.com/437i/client-matcher/backend/migrations"
)

type finalRecheckSiteReader struct {
	mu      sync.Mutex
	records []client.SiteClient
	calls   int
}

func (r *finalRecheckSiteReader) GetByID(ctx context.Context, _ int64) (client.SiteClient, error) {
	if err := ctx.Err(); err != nil {
		return client.SiteClient{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	index := r.calls
	if index >= len(r.records) {
		index = len(r.records) - 1
	}
	r.calls++
	return r.records[index], nil
}

type finalRecheckVerifier struct {
	mu      sync.Mutex
	results []ports.CRMStrictVerificationResult
	calls   int
}

func (v *finalRecheckVerifier) VerifyStrict(ctx context.Context, _ ports.CRMStrictVerificationRequest) (ports.CRMStrictVerificationResult, error) {
	if err := ctx.Err(); err != nil {
		return ports.CRMStrictVerificationResult{}, err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	index := v.calls
	if index >= len(v.results) {
		index = len(v.results) - 1
	}
	v.calls++
	return v.results[index], nil
}

func finalRecheckAdmitted(crmID string) ports.CRMStrictVerificationResult {
	return ports.CRMStrictVerificationResult{
		Coverage:        ports.StrictCoverageComplete,
		Summary:         matcher.StrictSummary{EligibleCount: 1, Admitted: true},
		EligibleIDs:     []string{crmID},
		UniqueCRMID:     crmID,
		RuleVersion:     matcher.StrictRuleVersion,
		PagesRead:       2,
		RecordsExamined: 6,
		UniqueRecords:   5,
		HTTPAttempts:    2,
	}
}

func finalRecheckSiteRecord() client.SiteClient {
	return client.SiteClient{
		FullName: "Иван Петров",
		Birthday: &client.Date{Year: 2015, Month: 3, Day: 4},
	}
}

func finalRecheckCaseService(t *testing.T, repo *PGLinkRepo, site ports.SiteReader, verifier ports.CRMStrictVerifier, autoLinkEnabled bool) *services.CaseService {
	t.Helper()
	crm := autoLinkE2ECRMReader{clients: []client.CRMClient{{ID: "crm-1", SourceFullName: "Петров Иван"}}}
	svc, err := services.NewCaseService(
		services.NewClientSearchService(crm, site),
		repo,
		ports.SystemClock{},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		services.CaseOptions{
			Owner:           "worker",
			Lease:           2 * time.Minute,
			Timeout:         30 * time.Second,
			MaxAttempts:     3,
			BackoffBase:     5 * time.Minute,
			BackoffMax:      20 * time.Minute,
			IdleWait:        time.Second,
			Verifier:        verifier,
			Safety:          repo,
			SourceKey:       "site",
			AutoLinkEnabled: autoLinkEnabled,
			AutoLinker:      repo,
			StrictProfile:   autoLinkTestStrictProfile(),
		},
	)
	if err != nil {
		t.Fatalf("NewCaseService: %v", err)
	}
	return svc
}

func setupFinalRecheckDB(t *testing.T) (*pgxpool.Pool, *PGLinkRepo, func(string, ...any), func(string, ...any) int) {
	t.Helper()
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
	count := func(query string, args ...any) int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	exec("INSERT INTO site_discovery(source_key,initialized_at,auto_write_paused) VALUES ('site',clock_timestamp(),false)")
	return pool, NewPGLinkRepo(pool), exec, count
}

func TestAutoLinkFinalDuplicateRecheckPostgresIntegration(t *testing.T) {
	ctx := t.Context()
	_, repo, exec, count := setupFinalRecheckDB(t)
	exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (401,'pending',1)")
	verifier := &finalRecheckVerifier{results: []ports.CRMStrictVerificationResult{
		finalRecheckAdmitted("crm-1"),
		{
			Coverage:      ports.StrictCoverageComplete,
			UniqueRecords: 4,
			Summary: matcher.StrictSummary{
				EligibleCount: 2,
				Reason:        matcher.ReasonMultipleEligibleCandidates,
			},
			EligibleIDs: []string{"crm-1", "crm-2"},
		},
	}}
	svc := finalRecheckCaseService(t, repo, &finalRecheckSiteReader{records: []client.SiteClient{finalRecheckSiteRecord()}}, verifier, true)
	processed, err := svc.ProcessNext(ctx)
	if err != nil || !processed {
		t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=401"); n != 0 {
		t.Fatalf("links for site 401 = %d, want 0", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=401 AND event_type='auto_linked'"); n != 0 {
		t.Fatalf("auto_linked events for site 401 = %d, want 0", n)
	}
	detail, err := repo.GetCase(ctx, 401)
	if err != nil {
		t.Fatal(err)
	}
	if detail.State != "needs_review" || detail.ReasonCode == nil || *detail.ReasonCode != "multiple_eligible_candidates" ||
		!detail.ManualOnly || detail.AttemptCount != 1 || detail.LinkedLinkID != nil || detail.LinkedCRMID != nil {
		t.Fatalf("case after duplicate recheck = %+v", detail)
	}
}

func TestAutoLinkFinalInconsistentRecheckPostgresIntegration(t *testing.T) {
	ctx := t.Context()
	_, repo, exec, count := setupFinalRecheckDB(t)
	exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (402,'pending',1)")
	verifier := &finalRecheckVerifier{results: []ports.CRMStrictVerificationResult{
		finalRecheckAdmitted("crm-1"),
		finalRecheckAdmitted("crm-2"),
	}}
	svc := finalRecheckCaseService(t, repo, &finalRecheckSiteReader{records: []client.SiteClient{finalRecheckSiteRecord()}}, verifier, true)
	processed, err := svc.ProcessNext(ctx)
	if err != nil || !processed {
		t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=402"); n != 0 {
		t.Fatalf("links for site 402 = %d, want 0", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=402 AND event_type='auto_linked'"); n != 0 {
		t.Fatalf("auto_linked events for site 402 = %d, want 0", n)
	}
	detail, err := repo.GetCase(ctx, 402)
	if err != nil {
		t.Fatal(err)
	}
	if detail.State != "needs_review" || detail.ReasonCode == nil || *detail.ReasonCode != "verification_inconsistent" ||
		!detail.ManualOnly || detail.AttemptCount != 1 || detail.LinkedLinkID != nil || detail.LinkedCRMID != nil {
		t.Fatalf("case after inconsistent recheck = %+v", detail)
	}
}

func TestAutoLinkExpiredLeaseLateOwnerPostgresIntegration(t *testing.T) {
	ctx := t.Context()
	_, repo, exec, count := setupFinalRecheckDB(t)
	exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (403,'pending',0)")
	claimedA, leaseA, err := repo.ClaimCase(ctx, "worker-a", time.Minute)
	if err != nil || claimedA.SiteID != 403 {
		t.Fatalf("claim A = %+v / %+v err=%v", claimedA, leaseA, err)
	}
	exec("UPDATE matching_cases SET lease_until=clock_timestamp()-interval '1 second' WHERE site_id=403")
	claimedB, leaseB, err := repo.ClaimCase(ctx, "worker-b", time.Minute)
	if err != nil || claimedB.SiteID != 403 {
		t.Fatalf("claim B = %+v / %+v err=%v", claimedB, leaseB, err)
	}
	if leaseB.Owner != "worker-b" || leaseB.Generation <= leaseA.Generation {
		t.Fatalf("new lease = %+v, old lease = %+v", leaseB, leaseA)
	}
	_, err = repo.SaveLink(ctx, ports.LinkWrite{
		Decision:       link.Decision{CRMID: "crm-403", SiteID: 403, RuleVersion: matcher.StrictRuleVersion},
		AutomaticLease: &leaseA,
		SourceKey:      "site",
	})
	if !errors.Is(err, ports.ErrLeaseLost) {
		t.Fatalf("late SaveLink = %v, want ErrLeaseLost", err)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=403"); n != 0 {
		t.Fatalf("late SaveLink created %d links", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=403 AND event_type='auto_linked'"); n != 0 {
		t.Fatalf("late SaveLink wrote %d auto_linked events", n)
	}
	detail, err := repo.GetCase(ctx, 403)
	if err != nil || detail.State != "pending" || detail.LinkedLinkID != nil || detail.LinkedCRMID != nil ||
		detail.Revision != claimedB.Revision || detail.AttemptCount != 0 {
		t.Fatalf("case after late SaveLink = %+v err=%v", detail, err)
	}
	lateReason := "verification_stale"
	if err := repo.FinishCase(ctx, 403, leaseA, ports.CaseResult{State: "retry_wait", ReasonCode: &lateReason}); !errors.Is(err, ports.ErrLeaseLost) {
		t.Fatalf("late FinishCase = %v, want ErrLeaseLost", err)
	}
	detailAfterFinish, err := repo.GetCase(ctx, 403)
	if err != nil || detailAfterFinish.State != "pending" || detailAfterFinish.Revision != detail.Revision ||
		detailAfterFinish.AttemptCount != detail.AttemptCount || detailAfterFinish.ReasonCode != nil || detailAfterFinish.ManualOnly {
		t.Fatalf("case after late FinishCase = %+v (before %+v) err=%v", detailAfterFinish, detail, err)
	}
	saved, err := repo.SaveLink(ctx, ports.LinkWrite{
		Decision:       link.Decision{CRMID: "crm-403", SiteID: 403, RuleVersion: matcher.StrictRuleVersion},
		AutomaticLease: &leaseB,
		SourceKey:      "site",
	})
	if err != nil || saved.CRMID != "crm-403" || saved.SiteID != 403 {
		t.Fatalf("SaveLink with new lease = %+v err=%v", saved, err)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=403"); n != 1 {
		t.Fatalf("links after new lease save = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=403 AND event_type='auto_linked'"); n != 1 {
		t.Fatalf("auto_linked events after new lease save = %d, want 1", n)
	}
	detail, err = repo.GetCase(ctx, 403)
	if err != nil || detail.State != "linked" || detail.LinkedCRMID == nil || *detail.LinkedCRMID != "crm-403" {
		t.Fatalf("case after new lease save = %+v err=%v", detail, err)
	}
}

func TestAutoLinkManualAutoSamePairRacePostgresIntegration(t *testing.T) {
	ctx := t.Context()
	_, repo, exec, count := setupFinalRecheckDB(t)
	exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (404,'pending',0)")
	claimed, lease, err := repo.ClaimCase(ctx, "worker-auto", time.Minute)
	if err != nil || claimed.SiteID != 404 {
		t.Fatalf("claim = %+v / %+v err=%v", claimed, lease, err)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	var manualErr, autoErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		_, manualErr = repo.SaveLink(ctx, ports.LinkWrite{
			Decision:  link.Decision{CRMID: "same-404", SiteID: 404, RuleVersion: matcher.StrictRuleVersion},
			SourceKey: "site",
		})
	}()
	go func() {
		defer wg.Done()
		<-start
		_, autoErr = repo.SaveLink(ctx, ports.LinkWrite{
			Decision:       link.Decision{CRMID: "same-404", SiteID: 404, RuleVersion: matcher.StrictRuleVersion},
			AutomaticLease: &lease,
			SourceKey:      "site",
		})
	}()
	close(start)
	wg.Wait()
	if manualErr != nil {
		t.Fatalf("manual SaveLink = %v, want nil or idempotent success", manualErr)
	}
	if autoErr != nil && !errors.Is(autoErr, ports.ErrLeaseLost) {
		t.Fatalf("automatic SaveLink = %v, want nil or ErrLeaseLost", autoErr)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=404"); n != 1 {
		t.Fatalf("links for site 404 = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=404 AND event_type IN ('manual_linked','auto_linked')"); n != 1 {
		t.Fatalf("link events for site 404 = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=404"); n != 1 {
		t.Fatalf("all events for site 404 = %d, want 1", n)
	}
	detail, err := repo.GetCase(ctx, 404)
	if err != nil || detail.State != "linked" || detail.LinkedLinkID == nil ||
		detail.LinkedCRMID == nil || *detail.LinkedCRMID != "same-404" {
		t.Fatalf("case after manual/auto race = %+v err=%v", detail, err)
	}
	var savedCRMID string
	var savedSiteID int64
	if err := repo.pool.QueryRow(ctx, "SELECT crm_id,site_id FROM client_links WHERE site_id=404").Scan(&savedCRMID, &savedSiteID); err != nil {
		t.Fatal(err)
	}
	if savedCRMID != "same-404" || savedSiteID != 404 {
		t.Fatalf("saved link = %q/%d", savedCRMID, savedSiteID)
	}
}

func TestAutoLinkSharedCRMConcurrentPairsPostgresIntegration(t *testing.T) {
	ctx := t.Context()
	_, repo, exec, count := setupFinalRecheckDB(t)
	exec(`INSERT INTO matching_cases(site_id,state,manual_only,revision,lease_owner,lease_until,generation,attempt_count) VALUES
		(405,'pending',false,5,'auto-a',clock_timestamp()+interval '5 minutes',3,1),
		(406,'pending',false,7,'auto-b',clock_timestamp()+interval '5 minutes',4,1)`)
	lease405 := ports.Lease{Owner: "auto-a", Generation: 3, Revision: 5}
	lease406 := ports.Lease{Owner: "auto-b", Generation: 4, Revision: 7}
	start := make(chan struct{})
	var wg sync.WaitGroup
	var err405, err406 error
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		_, err405 = repo.SaveLink(ctx, ports.LinkWrite{
			Decision:       link.Decision{CRMID: "shared-auto", SiteID: 405, RuleVersion: matcher.StrictRuleVersion},
			AutomaticLease: &lease405,
			SourceKey:      "site",
		})
	}()
	go func() {
		defer wg.Done()
		<-start
		_, err406 = repo.SaveLink(ctx, ports.LinkWrite{
			Decision:       link.Decision{CRMID: "shared-auto", SiteID: 406, RuleVersion: matcher.StrictRuleVersion},
			AutomaticLease: &lease406,
			SourceKey:      "site",
		})
	}()
	close(start)
	wg.Wait()
	winner := int64(0)
	loser := int64(0)
	switch {
	case err405 == nil && errors.Is(err406, link.ErrCRMAlreadyLinked):
		winner, loser = 405, 406
	case errors.Is(err405, link.ErrCRMAlreadyLinked) && err406 == nil:
		winner, loser = 406, 405
	default:
		t.Fatalf("SaveLink errors = (%v, %v), want one nil and one ErrCRMAlreadyLinked", err405, err406)
	}
	if n := count("SELECT count(*) FROM client_links WHERE crm_id='shared-auto'"); n != 1 {
		t.Fatalf("links for shared crm = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE event_type='auto_linked'"); n != 1 {
		t.Fatalf("total auto_linked events = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=$1 AND event_type='auto_linked'", winner); n != 1 {
		t.Fatalf("winner auto_linked events = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=$1 AND event_type='auto_linked'", loser); n != 0 {
		t.Fatalf("loser auto_linked events = %d, want 0", n)
	}
	var linkedSiteID int64
	if err := repo.pool.QueryRow(ctx, "SELECT site_id FROM client_links WHERE crm_id='shared-auto'").Scan(&linkedSiteID); err != nil {
		t.Fatal(err)
	}
	if linkedSiteID != winner {
		t.Fatalf("linked site = %d, want winner %d", linkedSiteID, winner)
	}
	winnerDetail, err := repo.GetCase(ctx, winner)
	if err != nil || winnerDetail.State != "linked" || winnerDetail.LinkedCRMID == nil || *winnerDetail.LinkedCRMID != "shared-auto" {
		t.Fatalf("winner case = %+v err=%v", winnerDetail, err)
	}
	loserDetail, err := repo.GetCase(ctx, loser)
	if err != nil || loserDetail.State != "pending" || loserDetail.LinkedLinkID != nil || loserDetail.LinkedCRMID != nil || loserDetail.ManualOnly {
		t.Fatalf("loser case = %+v err=%v", loserDetail, err)
	}
}

func TestAutoLinkRevokedPairPostgresIntegration(t *testing.T) {
	ctx := t.Context()
	_, repo, exec, count := setupFinalRecheckDB(t)
	exec(`INSERT INTO matching_cases(site_id,state,manual_only,revision,lease_owner,lease_until,generation) VALUES
		(407,'pending',false,3,'worker-c',clock_timestamp()+interval '5 minutes',2)`)
	exec("INSERT INTO matching_events(event_type,actor_type,site_id,crm_id) VALUES ('link_revoked','manual',407,'revoked-crm')")
	revokedLease := ports.Lease{Owner: "worker-c", Generation: 2, Revision: 3}
	_, err := repo.SaveLink(ctx, ports.LinkWrite{
		Decision:       link.Decision{CRMID: "revoked-crm", SiteID: 407, RuleVersion: matcher.StrictRuleVersion},
		AutomaticLease: &revokedLease,
		SourceKey:      "site",
	})
	if !errors.Is(err, ports.ErrRevokedPair) {
		t.Fatalf("automatic SaveLink for revoked pair = %v, want ErrRevokedPair", err)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=407"); n != 0 {
		t.Fatalf("revoked pair created %d links", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=407 AND event_type='auto_linked'"); n != 0 {
		t.Fatalf("revoked pair wrote %d auto_linked events", n)
	}
	detail, err := repo.GetCase(ctx, 407)
	if err != nil || detail.State != "pending" || detail.LinkedLinkID != nil || detail.LinkedCRMID != nil {
		t.Fatalf("revoked pair case = %+v err=%v", detail, err)
	}

	// The service precheck also reports pair_revoked without calling SaveLink.
	exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (408,'pending',1)")
	exec("INSERT INTO matching_events(event_type,actor_type,site_id,crm_id) VALUES ('link_revoked','manual',408,'revoked-e2e')")
	verifier := &finalRecheckVerifier{results: []ports.CRMStrictVerificationResult{finalRecheckAdmitted("revoked-e2e")}}
	svc := finalRecheckCaseService(t, repo, &finalRecheckSiteReader{records: []client.SiteClient{finalRecheckSiteRecord()}}, verifier, true)
	processed, err := svc.ProcessNext(ctx)
	if err != nil || !processed {
		t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=408"); n != 0 {
		t.Fatalf("revoked e2e created %d links", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=408 AND event_type='auto_linked'"); n != 0 {
		t.Fatalf("revoked e2e wrote %d auto_linked events", n)
	}
	detail, err = repo.GetCase(ctx, 408)
	if err != nil || detail.State != "needs_review" || detail.ReasonCode == nil || *detail.ReasonCode != "pair_revoked" ||
		!detail.ManualOnly || detail.LinkedLinkID != nil {
		t.Fatalf("revoked e2e case = %+v err=%v", detail, err)
	}
}

func TestAutoLinkOccupancyPostgresIntegration(t *testing.T) {
	ctx := t.Context()
	_, repo, exec, count := setupFinalRecheckDB(t)
	exec("INSERT INTO client_links(crm_id,site_id) VALUES ('occupant-crm',409),('occupied-crm',411)")
	exec(`INSERT INTO matching_cases(site_id,state,manual_only,revision,lease_owner,lease_until,generation) VALUES
		(409,'pending',false,1,'owner-409',clock_timestamp()+interval '5 minutes',1),
		(410,'pending',false,1,'owner-410',clock_timestamp()+interval '5 minutes',1)`)

	siteLease := ports.Lease{Owner: "owner-409", Generation: 1, Revision: 1}
	_, err := repo.SaveLink(ctx, ports.LinkWrite{
		Decision:       link.Decision{CRMID: "new-crm", SiteID: 409, RuleVersion: matcher.StrictRuleVersion},
		AutomaticLease: &siteLease,
		SourceKey:      "site",
	})
	if !errors.Is(err, link.ErrSiteAlreadyLinked) {
		t.Fatalf("site-occupied SaveLink = %v, want ErrSiteAlreadyLinked", err)
	}
	var siteOccupant string
	if err := repo.pool.QueryRow(ctx, "SELECT crm_id FROM client_links WHERE site_id=409").Scan(&siteOccupant); err != nil {
		t.Fatal(err)
	}
	if siteOccupant != "occupant-crm" {
		t.Fatalf("existing site link changed to %q", siteOccupant)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=409 AND event_type='auto_linked'"); n != 0 {
		t.Fatalf("site-occupied write added %d auto_linked events", n)
	}
	detail, err := repo.GetCase(ctx, 409)
	if err != nil || detail.State != "pending" || detail.LinkedLinkID != nil || detail.LinkedCRMID != nil {
		t.Fatalf("site-occupied case = %+v err=%v", detail, err)
	}

	crmLease := ports.Lease{Owner: "owner-410", Generation: 1, Revision: 1}
	_, err = repo.SaveLink(ctx, ports.LinkWrite{
		Decision:       link.Decision{CRMID: "occupied-crm", SiteID: 410, RuleVersion: matcher.StrictRuleVersion},
		AutomaticLease: &crmLease,
		SourceKey:      "site",
	})
	if !errors.Is(err, link.ErrCRMAlreadyLinked) {
		t.Fatalf("crm-occupied SaveLink = %v, want ErrCRMAlreadyLinked", err)
	}
	var occupiedSiteID int64
	if err := repo.pool.QueryRow(ctx, "SELECT site_id FROM client_links WHERE crm_id='occupied-crm'").Scan(&occupiedSiteID); err != nil {
		t.Fatal(err)
	}
	if occupiedSiteID != 411 {
		t.Fatalf("existing crm link changed to site %d", occupiedSiteID)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=410"); n != 0 {
		t.Fatalf("crm-occupied write created %d links", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=410 AND event_type='auto_linked'"); n != 0 {
		t.Fatalf("crm-occupied write added %d auto_linked events", n)
	}
	detail, err = repo.GetCase(ctx, 410)
	if err != nil || detail.State != "pending" || detail.LinkedLinkID != nil || detail.LinkedCRMID != nil {
		t.Fatalf("crm-occupied case = %+v err=%v", detail, err)
	}
	if n := count("SELECT count(*) FROM client_links"); n != 2 {
		t.Fatalf("total links = %d, want 2 unchanged", n)
	}
}

func TestAutoLinkFinalIdempotencyPostgresIntegration(t *testing.T) {
	ctx := t.Context()
	_, repo, exec, count := setupFinalRecheckDB(t)
	exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (412,'pending',1)")
	verifier := &finalRecheckVerifier{results: []ports.CRMStrictVerificationResult{finalRecheckAdmitted("crm-412")}}
	svc := finalRecheckCaseService(t, repo, &finalRecheckSiteReader{records: []client.SiteClient{finalRecheckSiteRecord()}}, verifier, true)
	processed, err := svc.ProcessNext(ctx)
	if err != nil || !processed {
		t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=412"); n != 1 {
		t.Fatalf("links for site 412 = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=412 AND event_type='auto_linked'"); n != 1 {
		t.Fatalf("auto_linked events for site 412 = %d, want 1", n)
	}
	processed, err = svc.ProcessNext(ctx)
	if err != nil || processed {
		t.Fatalf("second ProcessNext = (%t, %v), want (false, nil)", processed, err)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=412"); n != 1 {
		t.Fatalf("links after second ProcessNext = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=412 AND event_type='auto_linked'"); n != 1 {
		t.Fatalf("auto_linked events after second ProcessNext = %d, want 1", n)
	}

	// Existing active link for the same pair: automatic SaveLink succeeds, links the
	// case, writes no second auto_linked event and keeps the original link row/origin.
	exec(`INSERT INTO matching_cases(site_id,state,manual_only,revision,lease_owner,lease_until,generation) VALUES
		(413,'pending',false,2,'owner-413',clock_timestamp()+interval '5 minutes',1)`)
	exec("INSERT INTO client_links(crm_id,site_id) VALUES ('crm-413',413)")
	var existingLinkID string
	if err := repo.pool.QueryRow(ctx, "SELECT id::text FROM client_links WHERE site_id=413").Scan(&existingLinkID); err != nil {
		t.Fatal(err)
	}
	existingLease := ports.Lease{Owner: "owner-413", Generation: 1, Revision: 2}
	saved, err := repo.SaveLink(ctx, ports.LinkWrite{
		Decision:       link.Decision{CRMID: "crm-413", SiteID: 413, RuleVersion: matcher.StrictRuleVersion},
		AutomaticLease: &existingLease,
		SourceKey:      "site",
	})
	if err != nil || saved.ID.String() != existingLinkID || saved.CRMID != "crm-413" || saved.SiteID != 413 {
		t.Fatalf("idempotent SaveLink = %+v err=%v, want existing %s", saved, err, existingLinkID)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=413"); n != 1 {
		t.Fatalf("links for site 413 = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=413 AND event_type='auto_linked'"); n != 0 {
		t.Fatalf("idempotent SaveLink wrote %d auto_linked events", n)
	}
	var origin string
	var decisionRuleVersion *int
	if err := repo.pool.QueryRow(ctx, "SELECT decision_origin,decision_rule_version FROM client_links WHERE id=$1", existingLinkID).
		Scan(&origin, &decisionRuleVersion); err != nil {
		t.Fatal(err)
	}
	if origin != "manual" || decisionRuleVersion != nil {
		t.Fatalf("existing link origin changed: origin=%q rule=%v", origin, decisionRuleVersion)
	}
	detail, err := repo.GetCase(ctx, 413)
	if err != nil || detail.State != "linked" || detail.LinkedLinkID == nil || detail.LinkedLinkID.String() != existingLinkID ||
		detail.LinkedCRMID == nil || *detail.LinkedCRMID != "crm-413" {
		t.Fatalf("case after idempotent SaveLink = %+v err=%v", detail, err)
	}
}

func TestAutoLinkNonCompleteCoveragePostgresIntegration(t *testing.T) {
	t.Run("unknown coverage", func(t *testing.T) {
		ctx := t.Context()
		_, repo, exec, count := setupFinalRecheckDB(t)
		exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (414,'pending',1)")
		verifier := &finalRecheckVerifier{results: []ports.CRMStrictVerificationResult{{
			Coverage:    ports.StrictCoverageUnknown,
			Summary:     matcher.StrictSummary{EligibleCount: 1, Admitted: true},
			EligibleIDs: []string{"crm-414"},
			UniqueCRMID: "crm-414",
		}}}
		svc := finalRecheckCaseService(t, repo, &finalRecheckSiteReader{records: []client.SiteClient{finalRecheckSiteRecord()}}, verifier, true)
		processed, err := svc.ProcessNext(ctx)
		if err != nil || !processed {
			t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
		}
		if n := count("SELECT count(*) FROM client_links WHERE site_id=414"); n != 0 {
			t.Fatalf("links for site 414 = %d, want 0", n)
		}
		if n := count("SELECT count(*) FROM matching_events WHERE site_id=414 AND event_type='auto_linked'"); n != 0 {
			t.Fatalf("auto_linked events for site 414 = %d, want 0", n)
		}
		detail, err := repo.GetCase(ctx, 414)
		if err != nil {
			t.Fatal(err)
		}
		if detail.State != "needs_review" || detail.ReasonCode == nil || *detail.ReasonCode != "verification_unknown" ||
			!detail.ManualOnly || detail.AttemptCount != 1 || detail.LinkedLinkID != nil || detail.LinkedCRMID != nil {
			t.Fatalf("case after unknown coverage = %+v", detail)
		}
	})

	t.Run("incomplete coverage", func(t *testing.T) {
		ctx := t.Context()
		_, repo, exec, count := setupFinalRecheckDB(t)
		exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (415,'pending',1)")
		verifier := &finalRecheckVerifier{results: []ports.CRMStrictVerificationResult{{
			Coverage:    ports.StrictCoverageIncomplete,
			Reason:      ports.StrictReasonPageBudgetExhausted,
			Summary:     matcher.StrictSummary{EligibleCount: 1, Admitted: true},
			EligibleIDs: []string{"crm-415"},
			UniqueCRMID: "crm-415",
		}}}
		svc := finalRecheckCaseService(t, repo, &finalRecheckSiteReader{records: []client.SiteClient{finalRecheckSiteRecord()}}, verifier, true)
		processed, err := svc.ProcessNext(ctx)
		if err != nil || !processed {
			t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
		}
		// Частичные EligibleIDs при incomplete/durable причине не дают положительной записи, дело уходит сотруднику.
		if n := count("SELECT count(*) FROM client_links WHERE site_id=415"); n != 0 {
			t.Fatalf("links for site 415 = %d, want 0", n)
		}
		if n := count("SELECT count(*) FROM matching_events WHERE site_id=415 AND event_type='auto_linked'"); n != 0 {
			t.Fatalf("auto_linked events for site 415 = %d, want 0", n)
		}
		detail, err := repo.GetCase(ctx, 415)
		if err != nil {
			t.Fatal(err)
		}
		if detail.State != "needs_review" || detail.ReasonCode == nil || *detail.ReasonCode != "verification_page_budget_exhausted" ||
			!detail.ManualOnly || detail.AttemptCount != 1 || detail.NextAttemptAt != nil ||
			detail.LinkedLinkID != nil || detail.LinkedCRMID != nil {
			t.Fatalf("case after incomplete coverage = %+v", detail)
		}
	})
}

func TestAutoLinkFinalNonCompleteCoveragePostgresIntegration(t *testing.T) {
	t.Run("final unknown", func(t *testing.T) {
		ctx := t.Context()
		_, repo, exec, count := setupFinalRecheckDB(t)
		exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (420,'pending',1)")
		verifier := &finalRecheckVerifier{results: []ports.CRMStrictVerificationResult{
			finalRecheckAdmitted("crm-420"),
			{
				Coverage:    ports.StrictCoverageUnknown,
				Summary:     matcher.StrictSummary{EligibleCount: 1, Admitted: true},
				EligibleIDs: []string{"crm-420"},
				UniqueCRMID: "crm-420",
			},
		}}
		svc := finalRecheckCaseService(t, repo, &finalRecheckSiteReader{records: []client.SiteClient{finalRecheckSiteRecord()}}, verifier, true)
		processed, err := svc.ProcessNext(ctx)
		if err != nil || !processed {
			t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
		}
		if verifier.calls != 2 {
			t.Fatalf("verifier calls = %d, want 2", verifier.calls)
		}
		if n := count("SELECT count(*) FROM client_links WHERE site_id=420"); n != 0 {
			t.Fatalf("links for site 420 = %d, want 0", n)
		}
		if n := count("SELECT count(*) FROM matching_events WHERE site_id=420 AND event_type='auto_linked'"); n != 0 {
			t.Fatalf("auto_linked events for site 420 = %d, want 0", n)
		}
		detail, err := repo.GetCase(ctx, 420)
		if err != nil {
			t.Fatal(err)
		}
		if detail.State != "needs_review" || detail.ReasonCode == nil || *detail.ReasonCode != "verification_unknown" ||
			!detail.ManualOnly || detail.AttemptCount != 1 || detail.LinkedLinkID != nil || detail.LinkedCRMID != nil {
			t.Fatalf("case after final unknown coverage = %+v", detail)
		}
	})

	t.Run("final incomplete", func(t *testing.T) {
		ctx := t.Context()
		_, repo, exec, count := setupFinalRecheckDB(t)
		exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (421,'pending',1)")
		verifier := &finalRecheckVerifier{results: []ports.CRMStrictVerificationResult{
			finalRecheckAdmitted("crm-421"),
			{
				Coverage:    ports.StrictCoverageIncomplete,
				Reason:      ports.StrictReasonPageBudgetExhausted,
				Summary:     matcher.StrictSummary{EligibleCount: 1, Admitted: true},
				EligibleIDs: []string{"crm-421"},
				UniqueCRMID: "crm-421",
			},
		}}
		svc := finalRecheckCaseService(t, repo, &finalRecheckSiteReader{records: []client.SiteClient{finalRecheckSiteRecord()}}, verifier, true)
		processed, err := svc.ProcessNext(ctx)
		if err != nil || !processed {
			t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
		}
		if verifier.calls != 2 {
			t.Fatalf("verifier calls = %d, want 2", verifier.calls)
		}
		if n := count("SELECT count(*) FROM client_links WHERE site_id=421"); n != 0 {
			t.Fatalf("links for site 421 = %d, want 0", n)
		}
		if n := count("SELECT count(*) FROM matching_events WHERE site_id=421 AND event_type='auto_linked'"); n != 0 {
			t.Fatalf("auto_linked events for site 421 = %d, want 0", n)
		}
		detail, err := repo.GetCase(ctx, 421)
		if err != nil {
			t.Fatal(err)
		}
		if detail.State != "needs_review" || detail.ReasonCode == nil || *detail.ReasonCode != "verification_page_budget_exhausted" ||
			!detail.ManualOnly || detail.AttemptCount != 1 || detail.NextAttemptAt != nil ||
			detail.LinkedLinkID != nil || detail.LinkedCRMID != nil {
			t.Fatalf("case after final incomplete coverage = %+v", detail)
		}
	})
}

func TestAutoLinkSequentialSharedCRMPostgresIntegration(t *testing.T) {
	ctx := t.Context()
	_, repo, exec, count := setupFinalRecheckDB(t)
	exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (416,'pending',1),(417,'pending',1)")
	verifier := &finalRecheckVerifier{results: []ports.CRMStrictVerificationResult{
		finalRecheckAdmitted("shared-seq"),
		finalRecheckAdmitted("shared-seq"),
		finalRecheckAdmitted("shared-seq"),
		finalRecheckAdmitted("shared-seq"),
	}}
	svc := finalRecheckCaseService(t, repo, &finalRecheckSiteReader{records: []client.SiteClient{finalRecheckSiteRecord()}}, verifier, true)

	// Оба дела имеют next_attempt_at=NULL, ClaimCase выбирает меньший site_id — 416.
	processed, err := svc.ProcessNext(ctx)
	if err != nil || !processed {
		t.Fatalf("first ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	detail, err := repo.GetCase(ctx, 416)
	if err != nil || detail.State != "linked" || detail.LinkedCRMID == nil || *detail.LinkedCRMID != "shared-seq" {
		t.Fatalf("case 416 after first ProcessNext = %+v err=%v", detail, err)
	}
	if n := count("SELECT count(*) FROM client_links WHERE crm_id='shared-seq'"); n != 1 {
		t.Fatalf("links for shared crm = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE event_type='auto_linked'"); n != 1 {
		t.Fatalf("auto_linked events = %d, want 1", n)
	}

	processed, err = svc.ProcessNext(ctx)
	if err != nil || !processed {
		t.Fatalf("second ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	detail, err = repo.GetCase(ctx, 417)
	if err != nil {
		t.Fatal(err)
	}
	if detail.State != "needs_review" || detail.ReasonCode == nil || *detail.ReasonCode != "crm_id_occupied" ||
		!detail.ManualOnly || detail.LinkedLinkID != nil || detail.LinkedCRMID != nil {
		t.Fatalf("case 417 after second ProcessNext = %+v", detail)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=417"); n != 0 {
		t.Fatalf("links for site 417 = %d, want 0", n)
	}
	if n := count("SELECT count(*) FROM client_links WHERE crm_id='shared-seq'"); n != 1 {
		t.Fatalf("links for shared crm after second ProcessNext = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE event_type='auto_linked'"); n != 1 {
		t.Fatalf("auto_linked events after second ProcessNext = %d, want 1", n)
	}
}

func TestCaseReleaseCooldownPostgresIntegration(t *testing.T) {
	ctx := t.Context()
	_, repo, exec, count := setupFinalRecheckDB(t)
	exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (418,'pending',0)")
	claimed, lease, err := repo.ClaimCase(ctx, "worker-a", time.Minute)
	if err != nil || claimed.SiteID != 418 {
		t.Fatalf("claim A = %+v / %+v err=%v", claimed, lease, err)
	}
	before, err := repo.GetCase(ctx, 418)
	if err != nil {
		t.Fatal(err)
	}
	next := time.Now().UTC().Add(10 * time.Minute)
	if err := repo.ReleaseCase(ctx, 418, lease, &next); err != nil {
		t.Fatalf("ReleaseCase = %v, want nil", err)
	}
	after, err := repo.GetCase(ctx, 418)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != "pending" || after.AttemptCount != before.AttemptCount || after.Revision != before.Revision+1 ||
		after.NextAttemptAt == nil || !after.NextAttemptAt.After(time.Now()) ||
		after.NextAttemptAt.Sub(next).Abs() > time.Second {
		t.Fatalf("case after release = %+v (before %+v, next %v)", after, before, next)
	}
	if n := count("SELECT count(*) FROM matching_cases WHERE site_id=418 AND lease_owner IS NULL AND lease_until IS NULL"); n != 1 {
		t.Fatalf("released case rows = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=418"); n != 0 {
		t.Fatalf("events after release = %d, want 0", n)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=418"); n != 0 {
		t.Fatalf("links after release = %d, want 0", n)
	}
	if _, _, err := repo.ClaimCase(ctx, "worker-b", time.Minute); !errors.Is(err, ports.ErrCaseNotFound) {
		t.Fatalf("claim during cooldown = %v, want ErrCaseNotFound", err)
	}
	exec("UPDATE matching_cases SET next_attempt_at=clock_timestamp()-interval '1 second' WHERE site_id=418")
	reclaimed, reLease, err := repo.ClaimCase(ctx, "worker-b", time.Minute)
	if err != nil || reclaimed.SiteID != 418 {
		t.Fatalf("claim B = %+v / %+v err=%v", reclaimed, reLease, err)
	}
	if reLease.Owner != "worker-b" || reLease.Generation <= lease.Generation {
		t.Fatalf("new lease = %+v, old lease = %+v", reLease, lease)
	}
	if reclaimed.Revision <= after.Revision || reclaimed.AttemptCount != 0 {
		t.Fatalf("reclaimed case = %+v, after release = %+v", reclaimed, after)
	}
	beforeStaleRelease, err := repo.GetCase(ctx, 418)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.ReleaseCase(ctx, 418, lease, &next); !errors.Is(err, ports.ErrLeaseLost) {
		t.Fatalf("stale ReleaseCase = %v, want ErrLeaseLost", err)
	}
	afterStaleRelease, err := repo.GetCase(ctx, 418)
	if err != nil {
		t.Fatal(err)
	}
	if afterStaleRelease.State != beforeStaleRelease.State || afterStaleRelease.AttemptCount != beforeStaleRelease.AttemptCount ||
		afterStaleRelease.Revision != beforeStaleRelease.Revision {
		t.Fatalf("case after stale ReleaseCase = %+v (before %+v)", afterStaleRelease, beforeStaleRelease)
	}
}

// Диагностический сервис по конструкции не получает репозиторий дел/связей;
// тест подтверждает отсутствие побочных записей в реальной схеме.
func TestStrictVerificationDiagnosticNoWritesPostgresIntegration(t *testing.T) {
	ctx := t.Context()
	_, repo, exec, count := setupFinalRecheckDB(t)
	exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (419,'pending',1)")
	site := &finalRecheckSiteReader{records: []client.SiteClient{finalRecheckSiteRecord()}}
	verifier := &finalRecheckVerifier{results: []ports.CRMStrictVerificationResult{
		finalRecheckAdmitted("crm-419"),
		finalRecheckAdmitted("crm-419"),
	}}
	svc, err := services.NewStrictVerificationDiagnosticService(site, verifier, services.StrictVerificationDiagnosticOptions{
		StrictProfile: autoLinkTestStrictProfile(),
	})
	if err != nil {
		t.Fatalf("NewStrictVerificationDiagnosticService: %v", err)
	}
	result, err := svc.Run(ctx, 419)
	if err != nil {
		t.Fatalf("Run = %v", err)
	}
	if verifier.calls != 2 {
		t.Fatalf("verifier calls = %d, want 2", verifier.calls)
	}
	if len(result.Stages) != 2 || result.Stages[0].Stage != "initial" || result.Stages[1].Stage != "final" {
		t.Fatalf("stages = %+v, want initial and final", result.Stages)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=419"); n != 0 {
		t.Fatalf("diagnostic created %d links", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=419"); n != 0 {
		t.Fatalf("diagnostic wrote %d events", n)
	}
	detail, err := repo.GetCase(ctx, 419)
	if err != nil {
		t.Fatal(err)
	}
	if detail.State != "pending" || detail.Revision != 1 || detail.AttemptCount != 0 ||
		detail.LinkedLinkID != nil || detail.LinkedCRMID != nil {
		t.Fatalf("case after diagnostic = %+v", detail)
	}
}
