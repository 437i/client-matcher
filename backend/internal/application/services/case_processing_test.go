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
)

var caseBaseTime = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

func caseTestOptions() CaseOptions {
	return CaseOptions{
		Owner:       "worker",
		Lease:       2 * time.Minute,
		Timeout:     30 * time.Second,
		MaxAttempts: 3,
		BackoffBase: 5 * time.Minute,
		BackoffMax:  20 * time.Minute,
		IdleWait:    0,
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
			wantState: "needs_review", wantReason: "candidates_require_review",
			wantSearchStatus: "completed", wantCompletedAt: true,
			wantCandidates: []string{"crm-2", "crm-1"}, wantCandidateCount: 2,
		},
		{
			name:       "candidate snapshot limited to fifty",
			site:       validSite,
			crmClients: manyCandidates,
			wantState:  "needs_review", wantReason: "candidates_require_review",
			wantSearchStatus: "completed", wantCompletedAt: true,
			wantCandidates: func() []string {
				ids := make([]string, 50)
				for i := range ids {
					ids[i] = fmt.Sprintf("crm-%03d", i+1)
				}
				return ids
			}(),
			wantCandidateCount: 50,
		},
		{
			name: "empty candidate IDs skipped",
			site: validSite,
			crmClients: []client.CRMClient{
				{ID: "crm-1", SourceFullName: "Петров Иван"},
				{ID: "  ", SourceFullName: "Петров Иван"},
				{ID: "crm-2", SourceFullName: "Петров Иван"},
			},
			wantState: "needs_review", wantReason: "candidates_require_review",
			wantSearchStatus: "completed", wantCompletedAt: true,
			wantCandidates: []string{"crm-1", "crm-2"}, wantCandidateCount: 2,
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
			if result.NextAttemptAt != nil || result.VerificationStatus != nil ||
				result.VerificationCheckedCount != 0 || result.EligibleCount != 0 {
				t.Fatalf("unexpected technical fields: %+v", result)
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
	for _, field := range []string{"state=needs_review", "reason=candidates_require_review", "attempt=1", "category=domain"} {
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
