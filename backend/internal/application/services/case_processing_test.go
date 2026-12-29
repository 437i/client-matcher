package services

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
)

var caseBaseTime = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

func caseTestStrictProfile() ports.StrictVerificationProfile {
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
		VerifiedAt:      caseBaseTime.Add(-time.Hour),
		ValidUntil:      caseBaseTime.Add(24 * time.Hour),
		ReviewCondition: "reconfirm on platform, entity, fields, rights or predicate changes",
	}
}

func caseTestOptions() CaseOptions {
	return CaseOptions{
		Owner:         "worker",
		Lease:         2 * time.Minute,
		Timeout:       30 * time.Second,
		MaxAttempts:   3,
		BackoffBase:   5 * time.Minute,
		BackoffMax:    20 * time.Minute,
		IdleWait:      0,
		StrictProfile: caseTestStrictProfile(),
	}
}

func caseTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

type caseCRMFake struct {
	mu       sync.Mutex
	clients  []client.CRMClient
	err      error
	searchFn func(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error)
	calls    int
}

func (f *caseCRMFake) Search(ctx context.Context, query string, opts ports.CRMSearchOptions) ([]client.CRMClient, error) {
	f.mu.Lock()
	f.calls++
	fn, clients, err := f.searchFn, f.clients, f.err
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, query, opts)
	}
	return clients, err
}

func (*caseCRMFake) GetByID(context.Context, string) (client.CRMClient, error) {
	panic("unexpected GetByID")
}

type caseSiteFake struct {
	record client.SiteClient
	err    error
	getFn  func(context.Context, int64) (client.SiteClient, error)
}

func (f *caseSiteFake) GetByID(ctx context.Context, id int64) (client.SiteClient, error) {
	if f.getFn != nil {
		return f.getFn(ctx, id)
	}
	return f.record, f.err
}

type caseFinishCall struct {
	siteID      int64
	lease       ports.Lease
	result      ports.CaseResult
	hasDeadline bool
	deadline    time.Time
}

type caseRepoFake struct {
	mu         sync.Mutex
	queue      []ports.MatchingCase
	claimErr   error
	finishErr  error
	claimCalls int
	finishes   []caseFinishCall
	claimHook  func(context.Context)
}

var _ ports.CaseRepo = (*caseRepoFake)(nil)

func (r *caseRepoFake) ClaimCase(ctx context.Context, owner string, lease time.Duration) (ports.MatchingCase, ports.Lease, error) {
	if err := ctx.Err(); err != nil {
		return ports.MatchingCase{}, ports.Lease{}, err
	}
	r.mu.Lock()
	r.claimCalls++
	var c ports.MatchingCase
	if len(r.queue) > 0 {
		c = r.queue[0]
		r.queue = r.queue[1:]
	} else if r.claimErr != nil {
		err := r.claimErr
		r.mu.Unlock()
		return ports.MatchingCase{}, ports.Lease{}, err
	} else {
		r.mu.Unlock()
		return ports.MatchingCase{}, ports.Lease{}, ports.ErrCaseNotFound
	}
	hook := r.claimHook
	r.mu.Unlock()
	if hook != nil {
		hook(ctx)
	}
	return c, ports.Lease{Owner: owner, Generation: 1, Revision: c.Revision}, nil
}

func (r *caseRepoFake) FinishCase(ctx context.Context, id int64, l ports.Lease, c ports.CaseResult) error {
	deadline, hasDeadline := ctx.Deadline()
	r.mu.Lock()
	defer r.mu.Unlock()
	if c.CandidateIDs != nil {
		c.CandidateIDs = append([]string{}, c.CandidateIDs...)
	}
	r.finishes = append(r.finishes, caseFinishCall{
		siteID: id, lease: l, result: c, hasDeadline: hasDeadline, deadline: deadline,
	})
	return r.finishErr
}

func (r *caseRepoFake) GetCase(context.Context, int64) (ports.MatchingCase, error) {
	return ports.MatchingCase{}, ports.ErrCaseNotFound
}

func (r *caseRepoFake) ListCases(context.Context, ports.CaseFilter) ([]ports.MatchingCase, error) {
	return nil, nil
}

func (r *caseRepoFake) MarkCaseOpened(context.Context, int64) (ports.MatchingCase, error) {
	return ports.MatchingCase{}, ports.ErrCaseNotFound
}

func (r *caseRepoFake) ActiveLinkBySite(context.Context, int64) (link.ClientLink, error) {
	return link.ClientLink{}, link.ErrNotFound
}

func (r *caseRepoFake) ApplyManualRetry(context.Context, int64, int64, ports.CaseResult) (ports.MatchingCase, error) {
	return ports.MatchingCase{}, ports.ErrCaseNotFound
}

func (r *caseRepoFake) finishCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.finishes)
}

func (r *caseRepoFake) lastFinish(t *testing.T) caseFinishCall {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.finishes) == 0 {
		t.Fatal("no FinishCase calls")
	}
	return r.finishes[len(r.finishes)-1]
}

func (r *caseRepoFake) claimCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.claimCalls
}

func stringValue(value *string) string {
	if value == nil {
		return "<nil>"
	}
	return *value
}

func newTestCaseService(t *testing.T, site ports.SiteReader, crm ports.CRMReader, repo ports.CaseRepo, clock ports.Clock, logger *slog.Logger, opts CaseOptions) *CaseService {
	t.Helper()
	svc, err := NewCaseService(NewClientSearchService(crm, site), repo, clock, logger, opts)
	if err != nil {
		t.Fatalf("NewCaseService: %v", err)
	}
	return svc
}

type caseVerifierFake struct {
	mu       sync.Mutex
	calls    int
	requests []ports.CRMStrictVerificationRequest
	result   ports.CRMStrictVerificationResult
	err      error
	fn       func(context.Context, ports.CRMStrictVerificationRequest) (ports.CRMStrictVerificationResult, error)
}

func (f *caseVerifierFake) VerifyStrict(ctx context.Context, req ports.CRMStrictVerificationRequest) (ports.CRMStrictVerificationResult, error) {
	f.mu.Lock()
	f.calls++
	f.requests = append(f.requests, req)
	fn, result, err := f.fn, f.result, f.err
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return result, err
}

func (f *caseVerifierFake) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *caseVerifierFake) lastRequest(t *testing.T) ports.CRMStrictVerificationRequest {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		t.Fatal("verifier was not called")
	}
	return f.requests[len(f.requests)-1]
}

type caseSafetyFake struct {
	mu            sync.Mutex
	paused        bool
	pausedErr     error
	crmOccupied   bool
	siteOccupied  bool
	lookupErr     error
	revoked       bool
	revokedErr    error
	lookupCalls   int
	revokedCalls  int
	pausedCalls   int
	lastSourceKey string
}

func (f *caseSafetyFake) AutoWritePaused(_ context.Context, sourceKey string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pausedCalls++
	f.lastSourceKey = sourceKey
	return f.paused, f.pausedErr
}

func (f *caseSafetyFake) LookupBySourceIDs(_ context.Context, _ string, _ int64) (bool, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lookupCalls++
	return f.crmOccupied, f.siteOccupied, f.lookupErr
}

func (f *caseSafetyFake) WasPairRevoked(_ context.Context, _ int64, _ string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revokedCalls++
	return f.revoked, f.revokedErr
}

func (f *caseSafetyFake) snapshot() (lookupCalls, revokedCalls, pausedCalls int, lastSourceKey string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lookupCalls, f.revokedCalls, f.pausedCalls, f.lastSourceKey
}

func admittedStrictResult(crmID string) ports.CRMStrictVerificationResult {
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

func TestCaseServiceValidation(t *testing.T) {
	clock := &discoveryClock{now: caseBaseTime}
	search := NewClientSearchService(&caseCRMFake{}, &caseSiteFake{})
	repo := &caseRepoFake{}
	valid := caseTestOptions()
	if _, err := NewCaseService(search, repo, clock, nil, valid); err != nil {
		t.Fatalf("valid options: %v", err)
	}
	defaultIdle := valid
	defaultIdle.IdleWait = 0
	svc, err := NewCaseService(search, repo, clock, nil, defaultIdle)
	if err != nil {
		t.Fatalf("default idle: %v", err)
	}
	if svc.opts.IdleWait != caseIdleWait {
		t.Fatalf("default IdleWait = %s, want %s", svc.opts.IdleWait, caseIdleWait)
	}
	if svc.logger == nil {
		t.Fatal("nil logger was not replaced")
	}
	for _, maxAttempts := range []int{1, 10} {
		attempts := valid
		attempts.MaxAttempts = maxAttempts
		if _, err := NewCaseService(search, repo, clock, nil, attempts); err != nil {
			t.Fatalf("MaxAttempts=%d: %v", maxAttempts, err)
		}
	}
	if _, err := NewCaseService(nil, repo, clock, nil, valid); err == nil {
		t.Fatal("expected nil search error")
	}
	if _, err := NewCaseService(search, nil, clock, nil, valid); err == nil {
		t.Fatal("expected nil repo error")
	}
	if _, err := NewCaseService(search, repo, nil, nil, valid); err == nil {
		t.Fatal("expected nil clock error")
	}
	cases := []struct {
		name   string
		mutate func(*CaseOptions)
	}{
		{"empty owner", func(o *CaseOptions) { o.Owner = "" }},
		{"blank owner", func(o *CaseOptions) { o.Owner = "  " }},
		{"zero lease", func(o *CaseOptions) { o.Lease = 0 }},
		{"negative lease", func(o *CaseOptions) { o.Lease = -time.Second }},
		{"zero timeout", func(o *CaseOptions) { o.Timeout = 0 }},
		{"lease equals timeout", func(o *CaseOptions) { o.Lease = o.Timeout }},
		{"lease below timeout", func(o *CaseOptions) { o.Lease = o.Timeout - time.Second }},
		{"zero attempts", func(o *CaseOptions) { o.MaxAttempts = 0 }},
		{"too many attempts", func(o *CaseOptions) { o.MaxAttempts = 11 }},
		{"zero backoff base", func(o *CaseOptions) { o.BackoffBase = 0 }},
		{"negative backoff base", func(o *CaseOptions) { o.BackoffBase = -time.Second }},
		{"backoff max below base", func(o *CaseOptions) { o.BackoffMax = o.BackoffBase - time.Second }},
		{"zero backoff max", func(o *CaseOptions) { o.BackoffMax = 0 }},
		{"negative idle wait", func(o *CaseOptions) { o.IdleWait = -time.Second }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := valid
			tc.mutate(&opts)
			if _, err := NewCaseService(search, repo, clock, nil, opts); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
}

func TestCaseServiceProcessNextEmptyQueue(t *testing.T) {
	repo := &caseRepoFake{}
	svc := newTestCaseService(t, &caseSiteFake{}, &caseCRMFake{}, repo, &discoveryClock{now: caseBaseTime}, caseTestLogger(), caseTestOptions())
	processed, err := svc.ProcessNext(context.Background())
	if err != nil || processed {
		t.Fatalf("ProcessNext = (%t, %v), want (false, nil)", processed, err)
	}
	if repo.claimCount() != 1 || repo.finishCount() != 0 {
		t.Fatalf("claim/finish calls = %d/%d, want 1/0", repo.claimCount(), repo.finishCount())
	}

	storageErr := errors.New("synthetic claim failure")
	repo = &caseRepoFake{claimErr: storageErr}
	svc = newTestCaseService(t, &caseSiteFake{}, &caseCRMFake{}, repo, &discoveryClock{now: caseBaseTime}, caseTestLogger(), caseTestOptions())
	processed, err = svc.ProcessNext(context.Background())
	if processed || !errors.Is(err, storageErr) {
		t.Fatalf("ProcessNext = (%t, %v), want claim error", processed, err)
	}
	if repo.finishCount() != 0 {
		t.Fatal("FinishCase called after claim error")
	}
}

func TestCaseServiceDomainClassification(t *testing.T) {
	birthday := &client.Date{Year: 2015, Month: 3, Day: 4}
	validSite := client.SiteClient{FullName: "Иван Петров", Birthday: birthday}
	manyCandidates := make([]client.CRMClient, 60)
	for i := range manyCandidates {
		manyCandidates[i] = client.CRMClient{
			ID:             fmt.Sprintf("crm-%03d", i+1),
			SourceFullName: "Петров Иван",
		}
	}
	cases := []struct {
		name               string
		site               client.SiteClient
		siteErr            error
		crmClients         []client.CRMClient
		wantState          string
		wantReason         string
		wantSearchStatus   string
		wantCompletedAt    bool
		wantCandidatesNil  bool
		wantCandidates     []string
		wantCandidateCount int
		wantVerifyStatus   string
		wantChecked        int
		wantEligible       int
	}{
		{
			name: "site not found", siteErr: client.ErrSiteNotFound,
			wantState: "insufficient_data", wantReason: "site_not_found",
			wantSearchStatus: "not_performed", wantCandidatesNil: true,
		},
		{
			name: "site invalid data", siteErr: client.ErrInvalidSourceData,
			wantState: "insufficient_data", wantReason: "site_invalid_data",
			wantSearchStatus: "not_performed", wantCandidatesNil: true,
		},
		{
			name: "site name missing", site: client.SiteClient{FullName: "   "},
			wantState: "insufficient_data", wantReason: "site_name_missing",
			wantSearchStatus: "not_performed", wantCandidatesNil: true,
		},
		{
			name: "site name too short", site: client.SiteClient{FullName: "А"},
			wantState: "insufficient_data", wantReason: "site_name_too_short",
			wantSearchStatus: "not_performed", wantCandidatesNil: true,
		},
		{
			name: "unstructured name with completed search",
			site: client.SiteClient{FullName: "Иван Петров", UnstructuredName: "Иван Петров extra", Birthday: birthday},
			crmClients: []client.CRMClient{
				{ID: "crm-a", SourceFullName: "Петров Иван"},
				{ID: "crm-b", SourceFullName: "Петров Иван"},
			},
			wantState: "insufficient_data", wantReason: "site_name_unstructured",
			wantSearchStatus: "completed", wantCompletedAt: true,
			wantCandidates: []string{"crm-a", "crm-b"}, wantCandidateCount: 2,
		},
		{
			name: "birthday missing with completed search",
			site: client.SiteClient{FullName: "Иван Петров"},
			crmClients: []client.CRMClient{
				{ID: "crm-a", SourceFullName: "Петров Иван"},
			},
			wantState: "insufficient_data", wantReason: "site_birthday_missing",
			wantSearchStatus: "completed", wantCompletedAt: true,
			wantCandidates: []string{"crm-a"}, wantCandidateCount: 1,
		},
		{
			name:      "completed search without candidates",
			site:      validSite,
			wantState: "no_candidates", wantReason: "",
			wantSearchStatus: "completed", wantCompletedAt: true,
			wantCandidates: []string{}, wantCandidateCount: 0,
		},
		{
			name: "completed search with ordered candidates",
			site: validSite,
			crmClients: []client.CRMClient{
				{ID: "crm-2", SourceFullName: "Петров Иван"},
				{ID: "crm-1", SourceFullName: "Петров Иван"},
			},
			wantState: "needs_review", wantReason: "verification_unsupported",
			wantSearchStatus: "completed", wantCompletedAt: true,
			wantCandidates: []string{"crm-2", "crm-1"}, wantCandidateCount: 2,
			wantVerifyStatus: "unknown",
		},
		{
			name:       "candidate snapshot limited to fifty",
			site:       validSite,
			crmClients: manyCandidates,
			wantState:  "needs_review", wantReason: "verification_unsupported",
			wantSearchStatus: "completed", wantCompletedAt: true,
			wantCandidates: func() []string {
				ids := make([]string, 50)
				for i := range ids {
					ids[i] = fmt.Sprintf("crm-%03d", i+1)
				}
				return ids
			}(),
			wantCandidateCount: 50,
			wantVerifyStatus:   "unknown",
		},
		{
			name: "empty candidate IDs skipped",
			site: validSite,
			crmClients: []client.CRMClient{
				{ID: "crm-1", SourceFullName: "Петров Иван"},
				{ID: "  ", SourceFullName: "Петров Иван"},
				{ID: "crm-2", SourceFullName: "Петров Иван"},
			},
			wantState: "needs_review", wantReason: "verification_unsupported",
			wantSearchStatus: "completed", wantCompletedAt: true,
			wantCandidates: []string{"crm-1", "crm-2"}, wantCandidateCount: 2,
			wantVerifyStatus: "unknown",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := &discoveryClock{now: caseBaseTime}
			repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, Revision: 1}}}
			site := &caseSiteFake{record: tc.site, err: tc.siteErr}
			crm := &caseCRMFake{clients: tc.crmClients}
			svc := newTestCaseService(t, site, crm, repo, clock, caseTestLogger(), caseTestOptions())

			processed, err := svc.ProcessNext(context.Background())
			if err != nil || !processed {
				t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
			}
			call := repo.lastFinish(t)
			if call.siteID != 7 || call.lease.Owner != "worker" || call.lease.Revision != 1 {
				t.Fatalf("finish identity = %+v", call)
			}
			result := call.result
			if result.State != tc.wantState || stringValue(result.ReasonCode) != wantReasonValue(tc.wantReason) {
				t.Fatalf("state/reason = %q/%q, want %q/%q", result.State, stringValue(result.ReasonCode), tc.wantState, tc.wantReason)
			}
			if stringValue(result.SearchStatus) != tc.wantSearchStatus {
				t.Fatalf("search status = %q, want %q", stringValue(result.SearchStatus), tc.wantSearchStatus)
			}
			if tc.wantCompletedAt {
				if result.SearchCompletedAt == nil || !result.SearchCompletedAt.Equal(caseBaseTime) {
					t.Fatalf("search completed at = %v, want %v", result.SearchCompletedAt, caseBaseTime)
				}
			} else if result.SearchCompletedAt != nil {
				t.Fatalf("search completed at = %v, want nil", result.SearchCompletedAt)
			}
			if tc.wantCandidatesNil {
				if result.CandidateIDs != nil {
					t.Fatalf("candidate IDs = %#v, want nil", result.CandidateIDs)
				}
			} else {
				if result.CandidateIDs == nil && tc.wantCandidates != nil {
					t.Fatalf("candidate IDs = nil, want non-nil %v", tc.wantCandidates)
				}
				if !reflect.DeepEqual(result.CandidateIDs, tc.wantCandidates) {
					t.Fatalf("candidate IDs = %#v, want %#v", result.CandidateIDs, tc.wantCandidates)
				}
			}
			if result.CandidateCount != tc.wantCandidateCount {
				t.Fatalf("candidate count = %d, want %d", result.CandidateCount, tc.wantCandidateCount)
			}
			if result.NextAttemptAt != nil {
				t.Fatalf("next attempt = %v, want nil", result.NextAttemptAt)
			}
			if tc.wantVerifyStatus == "" {
				if result.VerificationStatus != nil || result.VerificationCheckedCount != 0 || result.EligibleCount != 0 {
					t.Fatalf("unexpected verification fields: %+v", result)
				}
			} else if result.VerificationStatus == nil || *result.VerificationStatus != tc.wantVerifyStatus ||
				result.VerificationCheckedCount != tc.wantChecked || result.EligibleCount != tc.wantEligible {
				t.Fatalf("verification fields = %+v, want %s/%d/%d", result, tc.wantVerifyStatus, tc.wantChecked, tc.wantEligible)
			}
			if result.ShadowAutoLink != nil {
				t.Fatalf("unexpected shadow auto link: %+v", result.ShadowAutoLink)
			}
		})
	}
}

func wantReasonValue(reason string) string {
	if reason == "" {
		return "<nil>"
	}
	return reason
}

func TestCaseServiceClassifyNotPerformedFallback(t *testing.T) {
	birthday := &client.Date{Year: 2015, Month: 3, Day: 4}
	base := SiteCandidateSearchResult{
		SiteClient:   client.SiteClient{FullName: "Иван Петров", Birthday: birthday},
		SearchStatus: SiteCandidateSearchNotPerformed,
		SearchReason: "unexpected",
	}
	result := classifyDomainSearch(&base, caseBaseTime)
	if result.State != "insufficient_data" || stringValue(result.ReasonCode) != "site_data_insufficient" ||
		stringValue(result.SearchStatus) != "not_performed" || result.CandidateIDs != nil ||
		result.SearchCompletedAt != nil || result.NextAttemptAt != nil {
		t.Fatalf("fallback result = %+v", result)
	}

	unstructured := base
	unstructured.SiteClient.UnstructuredName = "extra words"
	result = classifyDomainSearch(&unstructured, caseBaseTime)
	if result.State != "insufficient_data" || stringValue(result.ReasonCode) != "site_name_unstructured" ||
		stringValue(result.SearchStatus) != "not_performed" || result.CandidateIDs != nil || result.SearchCompletedAt != nil {
		t.Fatalf("unstructured not performed result = %+v", result)
	}
}

func TestCaseServiceTechnicalClassificationAndBackoff(t *testing.T) {
	cause := errors.New("synthetic technical failure")
	partialRead := func(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error) {
		return []client.CRMClient{{ID: "stale", SourceFullName: "Петров Иван"}}, ports.ErrCRMSearchReadFailed
	}
	partialBudget := func(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error) {
		return []client.CRMClient{{ID: "stale", SourceFullName: "Петров Иван"}}, ports.ErrCRMSearchIncomplete
	}
	validSite := client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2015, Month: 3, Day: 4}}
	cases := []struct {
		name             string
		siteErr          error
		crmErr           error
		crmSearchFn      func(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error)
		attemptCount     int
		mutateOptions    func(*CaseOptions)
		wantState        string
		wantReason       string
		wantSearchStatus string
		wantBackoff      time.Duration
	}{
		{
			name: "site source unavailable", siteErr: ports.ErrSiteSourceUnavailable,
			wantState: "retry_wait", wantReason: "site_unavailable",
			wantSearchStatus: "failed", wantBackoff: 5 * time.Minute,
		},
		{
			name: "site technical error", siteErr: cause,
			wantState: "retry_wait", wantReason: "source_error",
			wantSearchStatus: "failed", wantBackoff: 5 * time.Minute,
		},
		{
			name: "site timeout", siteErr: context.DeadlineExceeded,
			wantState: "retry_wait", wantReason: "timeout",
			wantSearchStatus: "failed", wantBackoff: 5 * time.Minute,
		},
		{
			name: "crm unavailable", siteErr: nil, crmErr: ports.ErrCRMSourceUnavailable,
			wantState: "retry_wait", wantReason: "search_unavailable",
			wantSearchStatus: "failed", wantBackoff: 5 * time.Minute,
		},
		{
			name: "crm invalid response", crmErr: ports.ErrCRMSourceInvalidResponse,
			wantState: "retry_wait", wantReason: "search_invalid_response",
			wantSearchStatus: "failed", wantBackoff: 5 * time.Minute,
		},
		{
			name: "crm search failed", crmErr: ports.ErrCRMSearchFailed,
			wantState: "retry_wait", wantReason: "search_failed",
			wantSearchStatus: "failed", wantBackoff: 5 * time.Minute,
		},
		{
			name: "crm timeout", crmErr: context.DeadlineExceeded,
			wantState: "retry_wait", wantReason: "timeout",
			wantSearchStatus: "failed", wantBackoff: 5 * time.Minute,
		},
		{
			name: "crm technical error", crmErr: cause,
			wantState: "retry_wait", wantReason: "source_error",
			wantSearchStatus: "failed", wantBackoff: 5 * time.Minute,
		},
		{
			name: "partial read failed", crmSearchFn: partialRead,
			wantState: "retry_wait", wantReason: "search_read_failed",
			wantSearchStatus: "partial", wantBackoff: 5 * time.Minute,
		},
		{
			name: "partial page budget", crmSearchFn: partialBudget,
			wantState: "retry_wait", wantReason: "search_page_budget_exceeded",
			wantSearchStatus: "partial", wantBackoff: 5 * time.Minute,
		},
		{
			name: "second attempt backoff doubles", siteErr: ports.ErrSiteSourceUnavailable,
			attemptCount: 1,
			wantState:    "retry_wait", wantReason: "site_unavailable",
			wantSearchStatus: "failed", wantBackoff: 10 * time.Minute,
		},
		{
			name: "backoff capped by max", siteErr: ports.ErrSiteSourceUnavailable,
			attemptCount:  3,
			mutateOptions: func(o *CaseOptions) { o.MaxAttempts = 10 },
			wantState:     "retry_wait", wantReason: "site_unavailable",
			wantSearchStatus: "failed", wantBackoff: 20 * time.Minute,
		},
		{
			name: "attempts exhausted", siteErr: ports.ErrSiteSourceUnavailable,
			attemptCount: 2,
			wantState:    "search_failed", wantReason: "site_unavailable",
			wantSearchStatus: "failed", wantBackoff: 0,
		},
		{
			name: "single attempt exhausts", siteErr: ports.ErrSiteSourceUnavailable,
			mutateOptions: func(o *CaseOptions) { o.MaxAttempts = 1 },
			wantState:     "search_failed", wantReason: "site_unavailable",
			wantSearchStatus: "failed", wantBackoff: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := &discoveryClock{now: caseBaseTime}
			repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 9, AttemptCount: tc.attemptCount, Revision: 2}}}
			site := &caseSiteFake{record: validSite, err: tc.siteErr}
			crm := &caseCRMFake{err: tc.crmErr, searchFn: tc.crmSearchFn}
			opts := caseTestOptions()
			if tc.mutateOptions != nil {
				tc.mutateOptions(&opts)
			}
			svc := newTestCaseService(t, site, crm, repo, clock, caseTestLogger(), opts)

			processed, err := svc.ProcessNext(context.Background())
			if err != nil || !processed {
				t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
			}
			result := repo.lastFinish(t).result
			if result.State != tc.wantState || stringValue(result.ReasonCode) != tc.wantReason {
				t.Fatalf("state/reason = %q/%q, want %q/%q", result.State, stringValue(result.ReasonCode), tc.wantState, tc.wantReason)
			}
			if stringValue(result.SearchStatus) != tc.wantSearchStatus {
				t.Fatalf("search status = %q, want %q", stringValue(result.SearchStatus), tc.wantSearchStatus)
			}
			if result.SearchCompletedAt != nil {
				t.Fatalf("search completed at = %v, want nil", result.SearchCompletedAt)
			}
			if result.CandidateIDs != nil || result.CandidateCount != 0 {
				t.Fatalf("candidate snapshot = %#v/%d, want nil/0", result.CandidateIDs, result.CandidateCount)
			}
			if result.VerificationStatus != nil || result.VerificationCheckedCount != 0 || result.EligibleCount != 0 {
				t.Fatalf("verification fields = %+v", result)
			}
			if tc.wantBackoff == 0 {
				if result.NextAttemptAt != nil {
					t.Fatalf("next attempt = %v, want nil", result.NextAttemptAt)
				}
			} else if result.NextAttemptAt == nil || !result.NextAttemptAt.Equal(caseBaseTime.Add(tc.wantBackoff)) {
				t.Fatalf("next attempt = %v, want %v", result.NextAttemptAt, caseBaseTime.Add(tc.wantBackoff))
			}
		})
	}
}

func TestCaseServiceBackoffSaturation(t *testing.T) {
	for _, tc := range []struct {
		attempt int
		want    time.Duration
	}{
		{attempt: 1, want: 5 * time.Minute},
		{attempt: 2, want: 10 * time.Minute},
		{attempt: 3, want: 20 * time.Minute},
		{attempt: 4, want: 20 * time.Minute},
		{attempt: 100, want: 20 * time.Minute},
	} {
		if got := caseBackoffDelay(5*time.Minute, 20*time.Minute, tc.attempt); got != tc.want {
			t.Fatalf("attempt %d delay = %s, want %s", tc.attempt, got, tc.want)
		}
	}
	if got := caseBackoffDelay(7*time.Minute, 9*time.Minute, 2); got != 9*time.Minute {
		t.Fatalf("odd max delay = %s, want 9m", got)
	}
}

func TestCaseServiceFinishHandling(t *testing.T) {
	t.Run("lease lost is no-op", func(t *testing.T) {
		clock := &discoveryClock{now: caseBaseTime}
		repo := &caseRepoFake{
			queue:     []ports.MatchingCase{{SiteID: 4, Revision: 1}},
			finishErr: ports.ErrLeaseLost,
		}
		site := &caseSiteFake{record: client.SiteClient{FullName: "   "}}
		svc := newTestCaseService(t, site, &caseCRMFake{}, repo, clock, caseTestLogger(), caseTestOptions())
		processed, err := svc.ProcessNext(context.Background())
		if err != nil || !processed {
			t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
		}
		if repo.finishCount() != 1 {
			t.Fatalf("finish calls = %d, want 1", repo.finishCount())
		}
	})

	t.Run("storage error returned", func(t *testing.T) {
		clock := &discoveryClock{now: caseBaseTime}
		storageErr := errors.New("synthetic storage failure")
		repo := &caseRepoFake{
			queue:     []ports.MatchingCase{{SiteID: 4, Revision: 1}},
			finishErr: storageErr,
		}
		site := &caseSiteFake{record: client.SiteClient{FullName: "   "}}
		svc := newTestCaseService(t, site, &caseCRMFake{}, repo, clock, caseTestLogger(), caseTestOptions())
		processed, err := svc.ProcessNext(context.Background())
		if !processed || !errors.Is(err, storageErr) {
			t.Fatalf("ProcessNext = (%t, %v), want (true, storage error)", processed, err)
		}
	})

	t.Run("finish uses bounded detached context", func(t *testing.T) {
		clock := &discoveryClock{now: caseBaseTime}
		repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 4, Revision: 1}}}
		site := &caseSiteFake{record: client.SiteClient{FullName: "   "}}
		svc := newTestCaseService(t, site, &caseCRMFake{}, repo, clock, caseTestLogger(), caseTestOptions())
		before := time.Now()
		if _, err := svc.ProcessNext(context.Background()); err != nil {
			t.Fatal(err)
		}
		call := repo.lastFinish(t)
		if !call.hasDeadline {
			t.Fatal("FinishCase context has no deadline")
		}
		remaining := call.deadline.Sub(before)
		if remaining <= 4*time.Second || remaining > caseFinishTimeout+time.Second {
			t.Fatalf("FinishCase deadline remaining = %s, want bounded by %s", remaining, caseFinishTimeout)
		}
	})

	t.Run("parent cancellation skips finish", func(t *testing.T) {
		clock := &discoveryClock{now: caseBaseTime}
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 5, Revision: 1}}}
		site := &caseSiteFake{getFn: func(context.Context, int64) (client.SiteClient, error) {
			cancel()
			return client.SiteClient{}, context.Canceled
		}}
		svc := newTestCaseService(t, site, &caseCRMFake{}, repo, clock, caseTestLogger(), caseTestOptions())
		processed, err := svc.ProcessNext(ctx)
		if err != nil || !processed {
			t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
		}
		if repo.finishCount() != 0 {
			t.Fatalf("finish calls = %d, want 0 after parent cancellation", repo.finishCount())
		}
	})

	t.Run("operation timeout becomes retry", func(t *testing.T) {
		clock := &discoveryClock{now: caseBaseTime}
		opts := caseTestOptions()
		opts.Timeout = 10 * time.Millisecond
		opts.Lease = time.Second
		opts.BackoffBase = time.Minute
		opts.BackoffMax = 2 * time.Minute
		repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 6, Revision: 1}}}
		site := &caseSiteFake{getFn: func(ctx context.Context, _ int64) (client.SiteClient, error) {
			<-ctx.Done()
			return client.SiteClient{}, ctx.Err()
		}}
		svc := newTestCaseService(t, site, &caseCRMFake{}, repo, clock, caseTestLogger(), opts)
		processed, err := svc.ProcessNext(context.Background())
		if err != nil || !processed {
			t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
		}
		result := repo.lastFinish(t).result
		if result.State != "retry_wait" || stringValue(result.ReasonCode) != "timeout" ||
			stringValue(result.SearchStatus) != "failed" {
			t.Fatalf("timeout result = %+v", result)
		}
		if result.NextAttemptAt == nil || !result.NextAttemptAt.Equal(caseBaseTime.Add(time.Minute)) {
			t.Fatalf("timeout next attempt = %v, want %v", result.NextAttemptAt, caseBaseTime.Add(time.Minute))
		}
	})
}

func TestCaseServiceLogsContainOnlyFixedFields(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}}))
	clock := &discoveryClock{now: caseBaseTime}
	repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7001, Revision: 1}}}
	site := &caseSiteFake{record: client.SiteClient{
		FullName: "Секретный Иван",
		Birthday: &client.Date{Year: 2015, Month: 3, Day: 4},
	}}
	crm := &caseCRMFake{clients: []client.CRMClient{{ID: "crm-secret-42", SourceFullName: "Секретов Иван"}}}
	svc := newTestCaseService(t, site, crm, repo, clock, logger, caseTestOptions())
	if _, err := svc.ProcessNext(context.Background()); err != nil {
		t.Fatal(err)
	}
	output := logs.String()
	for _, forbidden := range []string{"7001", "crm-secret-42", "Секретный", "Секретов", "2015", "site_id", "error"} {
		if strings.Contains(output, forbidden) {
			t.Fatalf("log contains forbidden %q: %s", forbidden, output)
		}
	}
	for _, field := range []string{"state=needs_review", "reason=verification_unsupported", "attempt=1", "category=domain"} {
		if !strings.Contains(output, field) {
			t.Fatalf("log missing fixed field %q: %s", field, output)
		}
	}
}

func TestCaseServiceRunIdleAndQueue(t *testing.T) {
	t.Run("empty queue waits idle interval without spinning", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			opts := caseTestOptions()
			opts.IdleWait = 50 * time.Millisecond
			repo := &caseRepoFake{}
			svc := newTestCaseService(t, &caseSiteFake{}, &caseCRMFake{}, repo, &discoveryClock{now: caseBaseTime}, caseTestLogger(), opts)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				svc.Run(ctx)
			}()
			time.Sleep(180 * time.Millisecond)
			cancel()
			<-done
			if got := repo.claimCount(); got != 4 {
				t.Fatalf("claim calls over 180ms with 50ms idle = %d, want 4", got)
			}
		})
	})

	t.Run("processes available case then idles", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			opts := caseTestOptions()
			opts.IdleWait = time.Hour
			repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, Revision: 1}}}
			site := &caseSiteFake{record: client.SiteClient{
				FullName: "Иван Петров",
				Birthday: &client.Date{Year: 2015, Month: 3, Day: 4},
			}}
			svc := newTestCaseService(t, site, &caseCRMFake{}, repo, &discoveryClock{now: caseBaseTime}, caseTestLogger(), opts)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				svc.Run(ctx)
			}()
			time.Sleep(10 * time.Millisecond)
			cancel()
			<-done
			if repo.claimCount() != 2 || repo.finishCount() != 1 {
				t.Fatalf("claim/finish calls = %d/%d, want 2/1", repo.claimCount(), repo.finishCount())
			}
			if state := repo.lastFinish(t).result.State; state != "no_candidates" {
				t.Fatalf("finished state = %q, want no_candidates", state)
			}
		})
	})
}

func newVerificationTestService(t *testing.T, verifier ports.CRMStrictVerifier, safety ports.CaseSafetyRepo, crm *caseCRMFake, site *caseSiteFake, repo *caseRepoFake, opts CaseOptions) *CaseService {
	t.Helper()
	opts.Verifier = verifier
	opts.Safety = safety
	return newTestCaseService(t, site, crm, repo, &discoveryClock{now: caseBaseTime}, caseTestLogger(), opts)
}

func TestCaseServiceStrictVerificationClassification(t *testing.T) {
	birthday := &client.Date{Year: 2015, Month: 3, Day: 4}
	site := client.SiteClient{FullName: "Иван Петров", Birthday: birthday}
	candidates := []client.CRMClient{{ID: "101", SourceFullName: "Петров Иван"}}
	cases := []struct {
		name             string
		result           ports.CRMStrictVerificationResult
		err              error
		attemptCount     int
		wantState        string
		wantReason       string
		wantVerifyStatus string
		wantChecked      int
		wantEligible     int
		wantBackoff      time.Duration
		wantShadow       bool
	}{
		{
			name: "ambiguous short form",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageComplete, UniqueRecords: 3,
				Summary: matcher.StrictSummary{EligibleCount: 0, CompetingCount: 1, Reason: matcher.ReasonGivenNameAmbiguousShort},
			},
			wantState: "needs_review", wantReason: "given_name_ambiguous_short",
			wantVerifyStatus: "complete", wantChecked: 3,
		},
		{
			name: "duplicate beyond top fifty",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageComplete, UniqueRecords: 7,
				Summary:     matcher.StrictSummary{EligibleCount: 2, Reason: matcher.ReasonMultipleEligibleCandidates},
				EligibleIDs: []string{"101", "202"},
			},
			wantState: "needs_review", wantReason: "multiple_eligible_candidates",
			wantVerifyStatus: "complete", wantChecked: 7, wantEligible: 2,
		},
		{
			name: "duplicate without date",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageComplete, UniqueRecords: 4,
				Summary:     matcher.StrictSummary{EligibleCount: 1, CompetingCount: 1, Reason: matcher.ReasonCRMBirthdayMissing},
				EligibleIDs: []string{"101"},
			},
			wantState: "needs_review", wantReason: "crm_birthday_missing",
			wantVerifyStatus: "complete", wantChecked: 4, wantEligible: 1,
		},
		{
			name: "one duplicate linked does not reduce duplicates",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageComplete, UniqueRecords: 2,
				Summary:     matcher.StrictSummary{EligibleCount: 2, Reason: matcher.ReasonMultipleEligibleCandidates},
				EligibleIDs: []string{"101", "202"},
			},
			wantState: "needs_review", wantReason: "multiple_eligible_candidates",
			wantVerifyStatus: "complete", wantChecked: 2, wantEligible: 2,
		},
		{
			name: "competing parse",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageComplete, UniqueRecords: 2,
				Summary:     matcher.StrictSummary{EligibleCount: 1, CompetingCount: 1, Reason: matcher.ReasonTitleCompetingParse},
				EligibleIDs: []string{"101"},
			},
			wantState: "needs_review", wantReason: "title_competing_parse",
			wantVerifyStatus: "complete", wantChecked: 2, wantEligible: 1,
		},
		{
			name: "useful card with another date",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageComplete, UniqueRecords: 2,
				Summary: matcher.StrictSummary{EligibleCount: 0, Reason: matcher.ReasonNoEligibleCandidate},
			},
			wantState: "needs_review", wantReason: "no_eligible_candidate",
			wantVerifyStatus: "complete", wantChecked: 2,
		},
		{
			name: "empty summary reason falls back to no eligible",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageComplete, UniqueRecords: 1,
			},
			wantState: "needs_review", wantReason: "no_eligible_candidate",
			wantVerifyStatus: "complete", wantChecked: 1,
		},
		{
			name: "incomplete page budget is durable",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonPageBudgetExhausted,
				UniqueRecords: 4, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			wantState: "needs_review", wantReason: "verification_page_budget_exhausted",
			wantVerifyStatus: "incomplete", wantChecked: 4, wantEligible: 1,
		},
		{
			name: "incomplete attempts exhausted",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonReadFailed,
				UniqueRecords: 4, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			attemptCount: 2,
			wantState:    "search_failed", wantReason: "verification_read_failed",
			wantVerifyStatus: "incomplete", wantChecked: 4, wantEligible: 1,
		},
		{
			name: "incomplete empty reason",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, UniqueRecords: 1,
			},
			wantState: "retry_wait", wantReason: "verification_failed",
			wantVerifyStatus: "incomplete", wantChecked: 1, wantBackoff: 5 * time.Minute,
		},
		{
			name: "incomplete title filter unverified is durable",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonTitleFilterUnverified,
				UniqueRecords: 2, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			wantState: "needs_review", wantReason: "verification_title_filter_unverified",
			wantVerifyStatus: "incomplete", wantChecked: 2, wantEligible: 1,
		},
		{
			name: "incomplete date filter unverified is durable",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonDateFilterUnverified,
				UniqueRecords: 2, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			wantState: "needs_review", wantReason: "verification_date_filter_unverified",
			wantVerifyStatus: "incomplete", wantChecked: 2, wantEligible: 1,
		},
		{
			name: "incomplete unsupported is durable",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonUnsupported,
				UniqueRecords: 2, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			wantState: "needs_review", wantReason: "verification_unsupported",
			wantVerifyStatus: "incomplete", wantChecked: 2, wantEligible: 1,
		},
		{
			name: "incomplete access denied is durable",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonAccessDenied,
				UniqueRecords: 0, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			wantState: "needs_review", wantReason: "verification_access_denied",
			wantVerifyStatus: "incomplete", wantChecked: 0, wantEligible: 1,
		},
		{
			name: "incomplete entity not found is durable",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonEntityNotFound,
				UniqueRecords: 0, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			wantState: "needs_review", wantReason: "verification_entity_not_found",
			wantVerifyStatus: "incomplete", wantChecked: 0, wantEligible: 1,
		},
		{
			name: "incomplete field not visible is durable",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonFieldNotVisible,
				UniqueRecords: 0, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			wantState: "needs_review", wantReason: "verification_field_not_visible",
			wantVerifyStatus: "incomplete", wantChecked: 0, wantEligible: 1,
		},
		{
			name: "incomplete timeout retries with backoff",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonTimeout,
				UniqueRecords: 1, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			wantState: "retry_wait", wantReason: "verification_timeout",
			wantVerifyStatus: "incomplete", wantChecked: 1, wantEligible: 1, wantBackoff: 5 * time.Minute,
		},
		{
			name: "incomplete quota retries with backoff",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonQuota,
				UniqueRecords: 1, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			wantState: "retry_wait", wantReason: "verification_quota",
			wantVerifyStatus: "incomplete", wantChecked: 1, wantEligible: 1, wantBackoff: 5 * time.Minute,
		},
		{
			name: "incomplete pagination integrity retries with backoff",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonPaginationIntegrity,
				UniqueRecords: 1, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			wantState: "retry_wait", wantReason: "verification_pagination_integrity",
			wantVerifyStatus: "incomplete", wantChecked: 1, wantEligible: 1, wantBackoff: 5 * time.Minute,
		},
		{
			name:      "verifier error treated as incomplete",
			err:       errors.New("synthetic verifier failure"),
			wantState: "retry_wait", wantReason: "verification_failed",
			wantVerifyStatus: "incomplete", wantBackoff: 5 * time.Minute,
		},
		{
			name: "verifier error keeps explicit unknown coverage",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageUnknown, UniqueRecords: 1,
			},
			err:       errors.New("synthetic verifier failure"),
			wantState: "retry_wait", wantReason: "verification_failed",
			wantVerifyStatus: "unknown", wantChecked: 1, wantBackoff: 5 * time.Minute,
		},
		{
			name: "durable access denied with verifier error does not retry",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonAccessDenied,
				Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			err:       errors.New("synthetic access denied failure"),
			wantState: "needs_review", wantReason: "verification_access_denied",
			wantVerifyStatus: "incomplete", wantEligible: 1,
		},
		{
			name: "unknown timeout without error retries with backoff",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageUnknown, Reason: ports.StrictReasonTimeout,
				UniqueRecords: 1, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			wantState: "retry_wait", wantReason: "verification_timeout",
			wantVerifyStatus: "unknown", wantChecked: 1, wantEligible: 1, wantBackoff: 5 * time.Minute,
		},
		{
			name: "verifier error with timeout reason keeps timeout reason",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonTimeout,
				UniqueRecords: 1, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			err:       context.DeadlineExceeded,
			wantState: "retry_wait", wantReason: "verification_timeout",
			wantVerifyStatus: "incomplete", wantChecked: 1, wantEligible: 1, wantBackoff: 5 * time.Minute,
		},
		{
			name: "complete coverage with durable reason is not admitted",
			result: func() ports.CRMStrictVerificationResult {
				r := admittedStrictResult("101")
				r.Reason = ports.StrictReasonTitleFilterUnverified
				return r
			}(),
			wantState: "needs_review", wantReason: "verification_title_filter_unverified",
			wantVerifyStatus: "incomplete", wantChecked: 5, wantEligible: 1,
		},
		{
			name:      "complete coverage with verifier error is not admitted",
			result:    admittedStrictResult("101"),
			err:       errors.New("synthetic verifier failure"),
			wantState: "retry_wait", wantReason: "verification_failed",
			wantVerifyStatus: "incomplete", wantChecked: 5, wantEligible: 1, wantBackoff: 5 * time.Minute,
		},
		{
			name: "site reason with verifier error stays insufficient",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonSiteBirthdayMissing,
			},
			err:       errors.New("synthetic verifier failure"),
			wantState: "insufficient_data", wantReason: "site_birthday_missing",
			wantVerifyStatus: "unknown",
		},
		{
			name: "unknown unsupported",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageUnknown, Reason: ports.StrictReasonUnsupported, UniqueRecords: 1,
			},
			wantState: "needs_review", wantReason: "verification_unsupported",
			wantVerifyStatus: "unknown", wantChecked: 1,
		},
		{
			name: "unknown access denied",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageUnknown, Reason: ports.StrictReasonAccessDenied,
			},
			wantState: "needs_review", wantReason: "verification_access_denied",
			wantVerifyStatus: "unknown",
		},
		{
			name: "unknown empty reason",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageUnknown,
			},
			wantState: "needs_review", wantReason: "verification_unknown",
			wantVerifyStatus: "unknown",
		},
		{
			name: "unknown title filter unverified",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageUnknown, Reason: ports.StrictReasonTitleFilterUnverified,
			},
			wantState: "needs_review", wantReason: "verification_title_filter_unverified",
			wantVerifyStatus: "unknown",
		},
		{
			name: "unknown date filter unverified",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageUnknown, Reason: ports.StrictReasonDateFilterUnverified,
			},
			wantState: "needs_review", wantReason: "verification_date_filter_unverified",
			wantVerifyStatus: "unknown",
		},
		{
			name: "unknown field not visible",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageUnknown, Reason: ports.StrictReasonFieldNotVisible,
			},
			wantState: "needs_review", wantReason: "verification_field_not_visible",
			wantVerifyStatus: "unknown",
		},
		{
			name: "unknown site birthday missing",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageUnknown, Reason: ports.StrictReasonSiteBirthdayMissing,
			},
			wantState: "insufficient_data", wantReason: "site_birthday_missing",
			wantVerifyStatus: "unknown",
		},
		{
			name: "unknown site birthday invalid",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageUnknown, Reason: ports.StrictReasonSiteBirthdayInvalid,
			},
			wantState: "insufficient_data", wantReason: "site_data_insufficient",
			wantVerifyStatus: "unknown",
		},
		{
			name: "unknown site name unusable",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageUnknown, Reason: ports.StrictReasonSiteNameUnusable,
			},
			wantState: "insufficient_data", wantReason: "site_data_insufficient",
			wantVerifyStatus: "unknown",
		},
		{
			name: "admitted but inconsistent invariants",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageComplete, UniqueRecords: 3,
				Summary:     matcher.StrictSummary{EligibleCount: 1, Admitted: true},
				EligibleIDs: []string{"101", "202"}, UniqueCRMID: "101",
			},
			wantState: "needs_review", wantReason: "verification_inconsistent",
			wantVerifyStatus: "complete", wantChecked: 3, wantEligible: 1,
		},
		{
			name:      "admitted shadow would auto link",
			result:    admittedStrictResult("101"),
			wantState: "needs_review", wantReason: "would_auto_link",
			wantVerifyStatus: "complete", wantChecked: 5, wantEligible: 1, wantShadow: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, AttemptCount: tc.attemptCount, Revision: 1}}}
			siteFake := &caseSiteFake{record: site}
			crmFake := &caseCRMFake{clients: candidates}
			verifier := &caseVerifierFake{result: tc.result, err: tc.err}
			safety := &caseSafetyFake{}
			svc := newVerificationTestService(t, verifier, safety, crmFake, siteFake, repo, caseTestOptions())

			processed, err := svc.ProcessNext(context.Background())
			if err != nil || !processed {
				t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
			}
			result := repo.lastFinish(t).result
			if result.State != tc.wantState || stringValue(result.ReasonCode) != tc.wantReason {
				t.Fatalf("state/reason = %q/%q, want %q/%q", result.State, stringValue(result.ReasonCode), tc.wantState, tc.wantReason)
			}
			if stringValue(result.SearchStatus) != "completed" {
				t.Fatalf("search status = %q, want completed", stringValue(result.SearchStatus))
			}
			if result.SearchCompletedAt == nil || !result.SearchCompletedAt.Equal(caseBaseTime) {
				t.Fatalf("search completed at = %v, want %v", result.SearchCompletedAt, caseBaseTime)
			}
			if !reflect.DeepEqual(result.CandidateIDs, []string{"101"}) || result.CandidateCount != 1 {
				t.Fatalf("candidates = %#v/%d, want [101]/1", result.CandidateIDs, result.CandidateCount)
			}
			if result.VerificationStatus == nil || *result.VerificationStatus != tc.wantVerifyStatus ||
				result.VerificationCheckedCount != tc.wantChecked || result.EligibleCount != tc.wantEligible {
				t.Fatalf("verification = %v/%d/%d, want %s/%d/%d", result.VerificationStatus,
					result.VerificationCheckedCount, result.EligibleCount, tc.wantVerifyStatus, tc.wantChecked, tc.wantEligible)
			}
			if tc.wantBackoff == 0 {
				if result.NextAttemptAt != nil {
					t.Fatalf("next attempt = %v, want nil", result.NextAttemptAt)
				}
			} else if result.NextAttemptAt == nil || !result.NextAttemptAt.Equal(caseBaseTime.Add(tc.wantBackoff)) {
				t.Fatalf("next attempt = %v, want %v", result.NextAttemptAt, caseBaseTime.Add(tc.wantBackoff))
			}
			if tc.wantShadow != (result.ShadowAutoLink != nil) {
				t.Fatalf("shadow descriptor = %+v, want present=%t", result.ShadowAutoLink, tc.wantShadow)
			}
			if verifier.callCount() != 1 {
				t.Fatalf("verifier calls = %d, want 1", verifier.callCount())
			}
		})
	}
}

func TestCaseServiceStrictVerificationSafetyAndRequest(t *testing.T) {
	site := client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2015, Month: 3, Day: 4}}
	candidates := []client.CRMClient{{ID: "101", SourceFullName: "Петров Иван"}}
	run := func(t *testing.T, safety ports.CaseSafetyRepo, result ports.CRMStrictVerificationResult) caseFinishCall {
		t.Helper()
		repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, Revision: 1}}}
		verifier := &caseVerifierFake{result: result}
		svc := newVerificationTestService(t, verifier, safety, &caseCRMFake{clients: candidates}, &caseSiteFake{record: site}, repo, caseTestOptions())
		processed, err := svc.ProcessNext(context.Background())
		if err != nil || !processed {
			t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
		}
		call := repo.lastFinish(t)
		if call.result.State != "needs_review" {
			t.Fatalf("state = %q, want needs_review", call.result.State)
		}
		if call.result.ShadowAutoLink != nil && stringValue(call.result.ReasonCode) != "would_auto_link" {
			t.Fatalf("unexpected shadow descriptor for reason %q", stringValue(call.result.ReasonCode))
		}
		if call.result.ShadowAutoLink == nil && stringValue(call.result.ReasonCode) == "would_auto_link" {
			t.Fatal("would_auto_link reason without shadow descriptor")
		}
		return call
	}

	t.Run("shadow descriptor request and safe aggregates", func(t *testing.T) {
		safety := &caseSafetyFake{}
		repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, Revision: 1}}}
		verifier := &caseVerifierFake{result: admittedStrictResult("101")}
		svc := newVerificationTestService(t, verifier, safety, &caseCRMFake{clients: candidates}, &caseSiteFake{record: site}, repo, caseTestOptions())
		if _, err := svc.ProcessNext(context.Background()); err != nil {
			t.Fatal(err)
		}
		result := repo.lastFinish(t).result
		if stringValue(result.ReasonCode) != "would_auto_link" || result.ShadowAutoLink == nil {
			t.Fatalf("result = %+v", result)
		}
		shadow := result.ShadowAutoLink
		if shadow.CRMID != "101" || shadow.RuleVersion != matcher.StrictRuleVersion ||
			shadow.Coverage != "complete" || shadow.Reason != "" ||
			shadow.PagesRead != 2 || shadow.RecordsExamined != 6 || shadow.UniqueRecords != 5 ||
			shadow.EligibleCount != 1 || shadow.CompetingCount != 0 || shadow.Mode != "day_and_title" {
			t.Fatalf("shadow descriptor = %+v", shadow)
		}
		req := verifier.lastRequest(t)
		if req.Mode != ports.StrictVerificationDayAndTitle || req.Stage != ports.StrictStageInitial || req.Purpose != "worker" ||
			req.TitlePredicates != nil || !req.TitleSupersetProven ||
			req.TitlePlan.Surname != "петров" || !req.TitlePlan.Proven || req.TitlePlan.Predicates != nil ||
			req.Site.FullName != site.FullName {
			t.Fatalf("verification request = %+v", req)
		}
		lookup, revoked, paused, sourceKey := safety.snapshot()
		if lookup != 1 || revoked != 1 || paused != 1 || sourceKey != "site" {
			t.Fatalf("safety calls = %d/%d/%d sourceKey=%q", lookup, revoked, paused, sourceKey)
		}
	})

	t.Run("site occupied wins over crm occupied", func(t *testing.T) {
		safety := &caseSafetyFake{siteOccupied: true, crmOccupied: true}
		call := run(t, safety, admittedStrictResult("101"))
		if stringValue(call.result.ReasonCode) != "site_id_occupied" || call.result.ShadowAutoLink != nil {
			t.Fatalf("result = %+v", call.result)
		}
		lookup, revoked, paused, _ := safety.snapshot()
		if lookup != 1 || revoked != 0 || paused != 0 {
			t.Fatalf("safety calls = %d/%d/%d", lookup, revoked, paused)
		}
	})

	t.Run("crm occupied", func(t *testing.T) {
		safety := &caseSafetyFake{crmOccupied: true}
		call := run(t, safety, admittedStrictResult("101"))
		if stringValue(call.result.ReasonCode) != "crm_id_occupied" || call.result.ShadowAutoLink != nil {
			t.Fatalf("result = %+v", call.result)
		}
	})

	t.Run("revoked pair", func(t *testing.T) {
		safety := &caseSafetyFake{revoked: true}
		call := run(t, safety, admittedStrictResult("101"))
		if stringValue(call.result.ReasonCode) != "pair_revoked" || call.result.ShadowAutoLink != nil {
			t.Fatalf("result = %+v", call.result)
		}
		lookup, revoked, paused, _ := safety.snapshot()
		if lookup != 1 || revoked != 1 || paused != 0 {
			t.Fatalf("safety calls = %d/%d/%d", lookup, revoked, paused)
		}
	})

	t.Run("paused blocks shadow", func(t *testing.T) {
		safety := &caseSafetyFake{paused: true}
		call := run(t, safety, admittedStrictResult("101"))
		if stringValue(call.result.ReasonCode) != "auto_write_paused" || call.result.ShadowAutoLink != nil {
			t.Fatalf("result = %+v", call.result)
		}
	})

	for _, tc := range []struct {
		name   string
		safety *caseSafetyFake
	}{
		{"missing discovery state fails closed", &caseSafetyFake{pausedErr: ports.ErrDiscoveryStateMissing}},
		{"pause error fails closed", &caseSafetyFake{pausedErr: errors.New("synthetic pause failure")}},
		{"lookup error fails closed", &caseSafetyFake{lookupErr: errors.New("synthetic lookup failure")}},
		{"revoked lookup error fails closed", &caseSafetyFake{revokedErr: errors.New("synthetic revoked failure")}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			call := run(t, tc.safety, admittedStrictResult("101"))
			if stringValue(call.result.ReasonCode) != "auto_write_paused" || call.result.ShadowAutoLink != nil {
				t.Fatalf("result = %+v", call.result)
			}
		})
	}

	t.Run("nil safety fails closed", func(t *testing.T) {
		call := run(t, nil, admittedStrictResult("101"))
		if stringValue(call.result.ReasonCode) != "auto_write_paused" || call.result.ShadowAutoLink != nil {
			t.Fatalf("result = %+v", call.result)
		}
	})
}

func TestCaseServiceStrictVerifierNotCalled(t *testing.T) {
	birthday := &client.Date{Year: 2015, Month: 3, Day: 4}
	validSite := client.SiteClient{FullName: "Иван Петров", Birthday: birthday}
	partial := func(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error) {
		return []client.CRMClient{{ID: "101", SourceFullName: "Петров Иван"}}, ports.ErrCRMSearchIncomplete
	}
	cases := []struct {
		name         string
		site         client.SiteClient
		siteErr      error
		crmClients   []client.CRMClient
		crmSearchFn  func(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error)
		wantState    string
		wantReason   string
		wantCandsNil bool
	}{
		{name: "completed empty search", site: validSite, crmClients: nil, wantState: "no_candidates", wantReason: "", wantCandsNil: false},
		{name: "partial search", site: validSite, crmSearchFn: partial, wantState: "retry_wait", wantReason: "search_page_budget_exceeded", wantCandsNil: true},
		{name: "site birthday missing", site: client.SiteClient{FullName: "Иван Петров"}, crmClients: []client.CRMClient{{ID: "101", SourceFullName: "Петров Иван"}}, wantState: "insufficient_data", wantReason: "site_birthday_missing"},
		{name: "unstructured site", site: client.SiteClient{FullName: "Иван Петров", UnstructuredName: "extra", Birthday: birthday}, crmClients: []client.CRMClient{{ID: "101", SourceFullName: "Петров Иван"}}, wantState: "insufficient_data", wantReason: "site_name_unstructured"},
		{name: "site source error", site: validSite, siteErr: ports.ErrSiteSourceUnavailable, wantState: "retry_wait", wantReason: "site_unavailable", wantCandsNil: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, Revision: 1}}}
			verifier := &caseVerifierFake{result: admittedStrictResult("101")}
			svc := newVerificationTestService(t, verifier, &caseSafetyFake{}, &caseCRMFake{clients: tc.crmClients, searchFn: tc.crmSearchFn},
				&caseSiteFake{record: tc.site, err: tc.siteErr}, repo, caseTestOptions())
			processed, err := svc.ProcessNext(context.Background())
			if err != nil || !processed {
				t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
			}
			if verifier.callCount() != 0 {
				t.Fatalf("verifier calls = %d, want 0", verifier.callCount())
			}
			result := repo.lastFinish(t).result
			if result.State != tc.wantState || stringValue(result.ReasonCode) != wantReasonValue(tc.wantReason) {
				t.Fatalf("state/reason = %q/%q, want %q/%q", result.State, stringValue(result.ReasonCode), tc.wantState, tc.wantReason)
			}
			if result.VerificationStatus != nil || result.VerificationCheckedCount != 0 || result.EligibleCount != 0 {
				t.Fatalf("verification fields changed: %+v", result)
			}
			if result.ShadowAutoLink != nil {
				t.Fatalf("unexpected shadow descriptor: %+v", result.ShadowAutoLink)
			}
			if tc.wantCandsNil && result.CandidateIDs != nil {
				t.Fatalf("candidate IDs = %#v, want nil", result.CandidateIDs)
			}
		})
	}
}

func TestCaseServiceMissingProfileSkipsVerifier(t *testing.T) {
	site := &caseSiteFake{record: client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2015, Month: 3, Day: 4}}}
	crm := &caseCRMFake{clients: []client.CRMClient{{ID: "101", SourceFullName: "Петров Иван"}}}
	repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, Revision: 1}}}
	verifier := &caseVerifierFake{result: admittedStrictResult("101")}
	opts := caseTestOptions()
	opts.StrictProfile = ports.StrictVerificationProfile{}
	opts.Verifier = verifier
	opts.Safety = &caseSafetyFake{}
	svc := newTestCaseService(t, site, crm, repo, &discoveryClock{now: caseBaseTime}, caseTestLogger(), opts)
	processed, err := svc.ProcessNext(context.Background())
	if err != nil || !processed {
		t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	if verifier.callCount() != 0 {
		t.Fatalf("verifier calls = %d, want 0", verifier.callCount())
	}
	result := repo.lastFinish(t).result
	if result.State != "needs_review" || stringValue(result.ReasonCode) != "verification_unsupported" {
		t.Fatalf("state/reason = %q/%q, want needs_review/verification_unsupported", result.State, stringValue(result.ReasonCode))
	}
	if result.VerificationStatus == nil || *result.VerificationStatus != "unknown" ||
		result.VerificationCheckedCount != 0 || result.EligibleCount != 0 {
		t.Fatalf("verification fields = %+v", result)
	}
	if !reflect.DeepEqual(result.CandidateIDs, []string{"101"}) || result.CandidateCount != 1 {
		t.Fatalf("candidates = %#v/%d", result.CandidateIDs, result.CandidateCount)
	}
	if result.ShadowAutoLink != nil || result.NextAttemptAt != nil {
		t.Fatalf("shadow/next = %+v/%v, want nil/nil", result.ShadowAutoLink, result.NextAttemptAt)
	}
}

func TestCaseServiceShadowModeUsesActualResultMode(t *testing.T) {
	site := &caseSiteFake{record: client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2015, Month: 3, Day: 4}}}
	crm := &caseCRMFake{clients: []client.CRMClient{{ID: "101", SourceFullName: "Петров Иван"}}}
	t.Run("empty result mode falls back to requested mode", func(t *testing.T) {
		repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, Revision: 1}}}
		verifier := &caseVerifierFake{result: admittedStrictResult("101")}
		svc := newVerificationTestService(t, verifier, &caseSafetyFake{}, crm, site, repo, caseTestOptions())
		if _, err := svc.ProcessNext(context.Background()); err != nil {
			t.Fatal(err)
		}
		result := repo.lastFinish(t).result
		if result.ShadowAutoLink == nil || result.ShadowAutoLink.Mode != "day_and_title" {
			t.Fatalf("shadow = %+v, want mode %q", result.ShadowAutoLink, "day_and_title")
		}
	})
	t.Run("mismatched result mode blocks positive path", func(t *testing.T) {
		verifyResult := admittedStrictResult("101")
		verifyResult.Mode = ports.StrictVerificationDayAndFull
		repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, Revision: 1}}}
		verifier := &caseVerifierFake{result: verifyResult}
		svc := newVerificationTestService(t, verifier, &caseSafetyFake{}, crm, site, repo, caseTestOptions())
		if _, err := svc.ProcessNext(context.Background()); err != nil {
			t.Fatal(err)
		}
		result := repo.lastFinish(t).result
		if result.State != "needs_review" || stringValue(result.ReasonCode) != "verification_unsupported" {
			t.Fatalf("state/reason = %q/%q, want needs_review/verification_unsupported", result.State, stringValue(result.ReasonCode))
		}
		if result.ShadowAutoLink != nil {
			t.Fatalf("shadow = %+v, want nil", result.ShadowAutoLink)
		}
	})
}

func TestShadowAutoLinkContainsOnlySafeFields(t *testing.T) {
	typ := reflect.TypeOf(ports.ShadowAutoLink{})
	want := map[string]bool{
		"CRMID": true, "RuleVersion": true, "Coverage": true, "Reason": true,
		"PagesRead": true, "RecordsExamined": true, "UniqueRecords": true,
		"EligibleCount": true, "CompetingCount": true, "Mode": true,
	}
	for i := 0; i < typ.NumField(); i++ {
		name := typ.Field(i).Name
		if !want[name] {
			t.Errorf("ShadowAutoLink has unexpected field %q", name)
		}
	}
	if typ.NumField() != len(want) {
		t.Errorf("ShadowAutoLink field count = %d, want %d", typ.NumField(), len(want))
	}
}

func TestCaseServiceNilVerifierKeepsCandidates(t *testing.T) {
	site := &caseSiteFake{record: client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2015, Month: 3, Day: 4}}}
	crm := &caseCRMFake{clients: []client.CRMClient{{ID: "101", SourceFullName: "Петров Иван"}}}
	repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, Revision: 1}}}
	svc := newTestCaseService(t, site, crm, repo, &discoveryClock{now: caseBaseTime}, caseTestLogger(), caseTestOptions())
	processed, err := svc.ProcessNext(context.Background())
	if err != nil || !processed {
		t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	result := repo.lastFinish(t).result
	if result.State != "needs_review" || stringValue(result.ReasonCode) != "verification_unsupported" {
		t.Fatalf("state/reason = %q/%q", result.State, stringValue(result.ReasonCode))
	}
	if result.VerificationStatus == nil || *result.VerificationStatus != "unknown" ||
		result.VerificationCheckedCount != 0 || result.EligibleCount != 0 {
		t.Fatalf("verification fields = %+v", result)
	}
	if !reflect.DeepEqual(result.CandidateIDs, []string{"101"}) || result.CandidateCount != 1 ||
		result.SearchCompletedAt == nil || !result.SearchCompletedAt.Equal(caseBaseTime) {
		t.Fatalf("candidates/completed = %#v/%d/%v", result.CandidateIDs, result.CandidateCount, result.SearchCompletedAt)
	}
	if result.ShadowAutoLink != nil {
		t.Fatalf("unexpected shadow descriptor: %+v", result.ShadowAutoLink)
	}
}
