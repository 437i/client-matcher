package postgres

import (
	"context"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/application/services"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
	"github.com/437i/client-matcher/backend/migrations"
)

// autoLinkTestStrictProfile — действующий профиль day_and_title для интеграционных
// тестов, которые используют ports.SystemClock{} (реальное время).
func autoLinkTestStrictProfile() ports.StrictVerificationProfile {
	now := time.Now().UTC()
	return ports.StrictVerificationProfile{
		RuleVersion:      matcher.StrictRuleVersion,
		PredicateVersion: ports.StrictPredicateVersion,
		CharacterClasses: []ports.StrictCharacterClass{
			ports.StrictCharacterClassCyrillic,
			ports.StrictCharacterClassYo,
			ports.StrictCharacterClassHyphen,
			ports.StrictCharacterClassUnicodeNFC,
		},
		FilterSemantics: &ports.StrictTitleFilterSemantics{
			Substring:         true,
			OrLogic:           true,
			CaseInsensitive:   true,
			UnicodeNormalized: true,
			YoEquivalent:      true,
			HyphenLiteral:     true,
		},
		EntityTypeID: 135,
		Fields: ports.StrictVerificationFields{
			ID:       "id",
			Title:    "title",
			Birthday: "ufCrm7_1656048422",
		},
		Visibility:      ports.StrictVisibilityOwnerAssumptionAll,
		VerifiedAt:      now.Add(-time.Minute),
		ValidUntil:      now.Add(24 * time.Hour),
		ReviewCondition: "reconfirm on platform, entity, fields, rights or predicate changes",
	}
}

type autoLinkE2ESiteReader struct {
	record client.SiteClient
}

func (r autoLinkE2ESiteReader) GetByID(ctx context.Context, _ int64) (client.SiteClient, error) {
	if err := ctx.Err(); err != nil {
		return client.SiteClient{}, err
	}
	return r.record, nil
}

type autoLinkE2ECRMReader struct {
	clients []client.CRMClient
}

func (r autoLinkE2ECRMReader) Search(ctx context.Context, _ string, _ ports.CRMSearchOptions) ([]client.CRMClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return r.clients, nil
}

func (r autoLinkE2ECRMReader) GetByID(ctx context.Context, _ string) (client.CRMClient, error) {
	if err := ctx.Err(); err != nil {
		return client.CRMClient{}, err
	}
	return client.CRMClient{}, client.ErrCRMNotFound
}

type autoLinkE2EVerifier struct {
	result ports.CRMStrictVerificationResult
}

func (v autoLinkE2EVerifier) VerifyStrict(ctx context.Context, _ ports.CRMStrictVerificationRequest) (ports.CRMStrictVerificationResult, error) {
	if err := ctx.Err(); err != nil {
		return ports.CRMStrictVerificationResult{}, err
	}
	return v.result, nil
}

func autoLinkE2EService(t *testing.T, repo *PGLinkRepo, crmID string, autoLinkEnabled bool) *services.CaseService {
	t.Helper()
	site := autoLinkE2ESiteReader{record: client.SiteClient{
		FullName: "Иван Петров",
		Birthday: &client.Date{Year: 2015, Month: 3, Day: 4},
	}}
	crm := autoLinkE2ECRMReader{clients: []client.CRMClient{{ID: crmID, SourceFullName: "Петров Иван"}}}
	verifier := autoLinkE2EVerifier{result: ports.CRMStrictVerificationResult{
		Coverage:        ports.StrictCoverageComplete,
		Summary:         matcher.StrictSummary{EligibleCount: 1, Admitted: true},
		EligibleIDs:     []string{crmID},
		UniqueCRMID:     crmID,
		RuleVersion:     matcher.StrictRuleVersion,
		PagesRead:       2,
		RecordsExamined: 6,
		UniqueRecords:   5,
		HTTPAttempts:    2,
	}}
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

func TestAutoLinkEndToEndPostgresIntegration(t *testing.T) {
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
	repo := NewPGLinkRepo(pool)
	exec("INSERT INTO site_discovery(source_key,initialized_at,auto_write_paused) VALUES ('site',clock_timestamp(),false)")

	// AutoLinkEnabled=true: ProcessNext writes the link through the real repository.
	exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (101,'pending',7)")
	svc := autoLinkE2EService(t, repo, "101", true)
	processed, err := svc.ProcessNext(ctx)
	if err != nil || !processed {
		t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=101"); n != 1 {
		t.Fatalf("active links for site 101 = %d, want 1", n)
	}
	var origin string
	var decisionRuleVersion, assessmentRuleVersion *int
	var manuallyConfirmed bool
	var confirmationReason *string
	var confirmationCodes []string
	var confirmedAt *time.Time
	if err := pool.QueryRow(ctx, "SELECT decision_origin,decision_rule_version,manually_confirmed,confirmation_reason,confirmation_codes,confirmed_at,assessment_rule_version FROM client_links WHERE site_id=101").
		Scan(&origin, &decisionRuleVersion, &manuallyConfirmed, &confirmationReason, &confirmationCodes, &confirmedAt, &assessmentRuleVersion); err != nil {
		t.Fatal(err)
	}
	if origin != "automatic" || decisionRuleVersion == nil || *decisionRuleVersion != matcher.StrictRuleVersion ||
		manuallyConfirmed || confirmationReason != nil || len(confirmationCodes) != 0 || confirmedAt != nil || assessmentRuleVersion != nil {
		t.Fatalf("automatic link audit origin=%q rule=%v confirmed=%v reason=%v codes=%v at=%v assessment=%v",
			origin, decisionRuleVersion, manuallyConfirmed, confirmationReason, confirmationCodes, confirmedAt, assessmentRuleVersion)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=101 AND event_type='auto_linked'"); n != 1 {
		t.Fatalf("auto_linked events = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=101 AND event_type='would_auto_link'"); n != 0 {
		t.Fatalf("would_auto_link events = %d, want 0", n)
	}
	var linkID string
	var eventActor string
	var eventCRMID *string
	var eventRuleVersion *int
	if err := pool.QueryRow(ctx, "SELECT link_id::text,actor_type,crm_id,rule_version FROM matching_events WHERE site_id=101 AND event_type='auto_linked'").
		Scan(&linkID, &eventActor, &eventCRMID, &eventRuleVersion); err != nil {
		t.Fatal(err)
	}
	if eventActor != "automatic" || eventCRMID == nil || *eventCRMID != "101" ||
		eventRuleVersion == nil || *eventRuleVersion != matcher.StrictRuleVersion {
		t.Fatalf("auto_linked event actor=%q crm=%v rule=%v", eventActor, eventCRMID, eventRuleVersion)
	}
	detail, err := repo.GetCase(ctx, 101)
	if err != nil {
		t.Fatal(err)
	}
	if detail.State != "linked" || detail.ReasonCode != nil || detail.ManualOnly ||
		detail.LinkedLinkID == nil || detail.LinkedLinkID.String() != linkID ||
		detail.LinkedCRMID == nil || *detail.LinkedCRMID != "101" ||
		detail.Revision <= 7 ||
		count("SELECT count(*) FROM matching_cases WHERE site_id=101 AND lease_owner IS NULL AND lease_until IS NULL") != 1 {
		t.Fatalf("case after auto link = %+v", detail)
	}

	// A second ProcessNext must not find the case again or create more links/events.
	processed, err = svc.ProcessNext(ctx)
	if err != nil || processed {
		t.Fatalf("second ProcessNext = (%t, %v), want (false, nil)", processed, err)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=101"); n != 1 {
		t.Fatalf("active links after second ProcessNext = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=101 AND event_type='auto_linked'"); n != 1 {
		t.Fatalf("auto_linked events after second ProcessNext = %d, want 1", n)
	}

	// AutoLinkEnabled=false: the same path writes a shadow event and no link.
	exec("INSERT INTO matching_cases(site_id,state,revision) VALUES (102,'pending',3)")
	shadowSvc := autoLinkE2EService(t, repo, "202", false)
	processed, err = shadowSvc.ProcessNext(ctx)
	if err != nil || !processed {
		t.Fatalf("shadow ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	if n := count("SELECT count(*) FROM client_links WHERE site_id=102"); n != 0 {
		t.Fatalf("shadow ProcessNext created %d links", n)
	}
	detail, err = repo.GetCase(ctx, 102)
	if err != nil {
		t.Fatal(err)
	}
	if detail.State != "needs_review" || !detail.ManualOnly || detail.ReasonCode == nil || *detail.ReasonCode != "would_auto_link" {
		t.Fatalf("shadow case = %+v", detail)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=102 AND event_type='would_auto_link' AND actor_type='automatic' AND crm_id='202' AND rule_version=$1", matcher.StrictRuleVersion); n != 1 {
		t.Fatalf("would_auto_link events = %d, want 1", n)
	}
	if n := count("SELECT count(*) FROM matching_events WHERE site_id=102 AND event_type='auto_linked'"); n != 0 {
		t.Fatalf("shadow ProcessNext wrote %d auto_linked events", n)
	}
	processed, err = shadowSvc.ProcessNext(ctx)
	if err != nil || processed {
		t.Fatalf("second shadow ProcessNext = (%t, %v), want (false, nil)", processed, err)
	}
}
