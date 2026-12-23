package services

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
)

func (f *caseVerifierFake) requestList() []ports.CRMStrictVerificationRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ports.CRMStrictVerificationRequest(nil), f.requests...)
}

func finalizeTestSite(day int) client.SiteClient {
	return client.SiteClient{
		FullName: "Иван Петров",
		Birthday: &client.Date{Year: 2015, Month: 3, Day: day},
	}
}

func finalizeTestCandidates() []client.CRMClient {
	return []client.CRMClient{{ID: "crm-1", SourceFullName: "Петров Иван"}}
}

func newFinalizeTestService(t *testing.T, site *caseSiteFake, verifier *caseVerifierFake, safety ports.CaseSafetyRepo, writer ports.CaseAutoLinkRepo, repo *caseRepoFake, clock *discoveryClock, opts CaseOptions) *CaseService {
	t.Helper()
	opts.Verifier = verifier
	opts.Safety = safety
	opts.AutoLinkEnabled = true
	if writer != nil {
		opts.AutoLinker = writer
	}
	return newTestCaseService(t, site, &caseCRMFake{clients: finalizeTestCandidates()}, repo, clock, caseTestLogger(), opts)
}

func TestCaseServiceAutoLinkFinalVerificationUsesFreshSite(t *testing.T) {
	initialSite := finalizeTestSite(4)
	freshSite := finalizeTestSite(5)
	var siteCalls int
	site := &caseSiteFake{getFn: func(context.Context, int64) (client.SiteClient, error) {
		siteCalls++
		if siteCalls == 1 {
			return initialSite, nil
		}
		return freshSite, nil
	}}
	verifier := &caseVerifierFake{result: admittedStrictResult("crm-1")}
	safety := &caseSafetyFake{}
	writer := &caseAutoLinkFake{}
	repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, Revision: 1}}}
	clock := &discoveryClock{now: caseBaseTime}
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	svc, err := NewCaseService(
		NewClientSearchService(&caseCRMFake{clients: finalizeTestCandidates()}, site),
		repo,
		clock,
		logger,
		CaseOptions{
			Owner:           "worker",
			Lease:           2 * time.Minute,
			Timeout:         30 * time.Second,
			MaxAttempts:     3,
			BackoffBase:     5 * time.Minute,
			BackoffMax:      20 * time.Minute,
			Verifier:        verifier,
			Safety:          safety,
			SourceKey:       "site",
			AutoLinkEnabled: true,
			AutoLinker:      writer,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	processed, err := svc.ProcessNext(context.Background())
	if err != nil || !processed {
		t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	if siteCalls != 2 {
		t.Fatalf("site reads = %d, want 2", siteCalls)
	}
	if verifier.callCount() != 2 {
		t.Fatalf("verifier calls = %d, want 2", verifier.callCount())
	}
	requests := verifier.requestList()
	if requests[0].Site != initialSite || requests[1].Site != freshSite {
		t.Fatalf("verification sites = %+v / %+v, want %+v / %+v", requests[0].Site, requests[1].Site, initialSite, freshSite)
	}
	if writer.callCount() != 1 {
		t.Fatalf("writer calls = %d, want 1", writer.callCount())
	}
	call := writer.lastCall(t)
	if call.Decision.CRMID != "crm-1" || call.Decision.SiteID != 7 ||
		call.Decision.RuleVersion != matcher.StrictRuleVersion ||
		call.AutomaticLease == nil || *call.AutomaticLease != (ports.Lease{Owner: "worker", Generation: 1, Revision: 1}) ||
		call.SourceKey != "site" {
		t.Fatalf("link write = %+v", call)
	}
	if repo.finishCount() != 0 {
		t.Fatalf("finish calls = %d, want 0", repo.finishCount())
	}
	if !strings.Contains(logs.String(), "state=linked") {
		t.Fatalf("logs do not contain linked state: %s", logs.String())
	}
}

func TestCaseServiceAutoLinkFinalVerificationRejectsDuplicate(t *testing.T) {
	var verifyCalls int
	verifier := &caseVerifierFake{fn: func(context.Context, ports.CRMStrictVerificationRequest) (ports.CRMStrictVerificationResult, error) {
		verifyCalls++
		if verifyCalls == 1 {
			return admittedStrictResult("crm-1"), nil
		}
		return ports.CRMStrictVerificationResult{
			Coverage:        ports.StrictCoverageComplete,
			UniqueRecords:   7,
			Summary:         matcher.StrictSummary{EligibleCount: 2, Reason: matcher.ReasonMultipleEligibleCandidates},
			EligibleIDs:     []string{"crm-1", "crm-2"},
			RuleVersion:     matcher.StrictRuleVersion,
			PagesRead:       2,
			RecordsExamined: 6,
		}, nil
	}}
	writer := &caseAutoLinkFake{}
	repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, Revision: 1}}}
	svc := newFinalizeTestService(t, &caseSiteFake{record: finalizeTestSite(4)}, verifier, &caseSafetyFake{}, writer, repo, &discoveryClock{now: caseBaseTime}, caseTestOptions())
	processed, err := svc.ProcessNext(context.Background())
	if err != nil || !processed {
		t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	if verifier.callCount() != 2 {
		t.Fatalf("verifier calls = %d, want 2", verifier.callCount())
	}
	if writer.callCount() != 0 {
		t.Fatalf("writer calls = %d, want 0", writer.callCount())
	}
	if repo.finishCount() != 1 {
		t.Fatalf("finish calls = %d, want 1", repo.finishCount())
	}
	result := repo.lastFinish(t).result
	if result.State != "needs_review" || stringValue(result.ReasonCode) != "multiple_eligible_candidates" {
		t.Fatalf("state/reason = %q/%q, want needs_review/multiple_eligible_candidates", result.State, stringValue(result.ReasonCode))
	}
	if result.ShadowAutoLink != nil {
		t.Fatalf("unexpected shadow descriptor: %+v", result.ShadowAutoLink)
	}
}

func TestCaseServiceAutoLinkFinalVerificationIncompleteOrErrorRetries(t *testing.T) {
	cases := []struct {
		name         string
		attemptCount int
		result       ports.CRMStrictVerificationResult
		verifyErr    error
		wantState    string
		wantReason   string
		wantBackoff  time.Duration
	}{
		{
			name:         "incomplete increments attempt",
			attemptCount: 1,
			result: ports.CRMStrictVerificationResult{
				Coverage:      ports.StrictCoverageIncomplete,
				Reason:        ports.StrictReasonReadFailed,
				UniqueRecords: 4,
				Summary:       matcher.StrictSummary{EligibleCount: 1},
			},
			wantState:   "retry_wait",
			wantReason:  "verification_read_failed",
			wantBackoff: 10 * time.Minute,
		},
		{
			name:        "verifier error",
			verifyErr:   errors.New("synthetic final verification failure"),
			wantState:   "retry_wait",
			wantReason:  "verification_failed",
			wantBackoff: 5 * time.Minute,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var verifyCalls int
			verifier := &caseVerifierFake{fn: func(context.Context, ports.CRMStrictVerificationRequest) (ports.CRMStrictVerificationResult, error) {
				verifyCalls++
				if verifyCalls == 1 {
					return admittedStrictResult("crm-1"), nil
				}
				return tc.result, tc.verifyErr
			}}
			writer := &caseAutoLinkFake{}
			repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, AttemptCount: tc.attemptCount, Revision: 1}}}
			svc := newFinalizeTestService(t, &caseSiteFake{record: finalizeTestSite(4)}, verifier, &caseSafetyFake{}, writer, repo, &discoveryClock{now: caseBaseTime}, caseTestOptions())
			processed, err := svc.ProcessNext(context.Background())
			if err != nil || !processed {
				t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
			}
			if writer.callCount() != 0 {
				t.Fatalf("writer calls = %d, want 0", writer.callCount())
			}
			if repo.finishCount() != 1 {
				t.Fatalf("finish calls = %d, want 1", repo.finishCount())
			}
			result := repo.lastFinish(t).result
			if result.State != tc.wantState || stringValue(result.ReasonCode) != tc.wantReason {
				t.Fatalf("state/reason = %q/%q, want %q/%q", result.State, stringValue(result.ReasonCode), tc.wantState, tc.wantReason)
			}
			if result.NextAttemptAt == nil || !result.NextAttemptAt.Equal(caseBaseTime.Add(tc.wantBackoff)) {
				t.Fatalf("next attempt = %v, want %v", result.NextAttemptAt, caseBaseTime.Add(tc.wantBackoff))
			}
			if result.ShadowAutoLink != nil {
				t.Fatalf("unexpected shadow descriptor: %+v", result.ShadowAutoLink)
			}
		})
	}
}

func TestCaseServiceAutoLinkFinalVerificationInconsistentCRMID(t *testing.T) {
	var verifyCalls int
	verifier := &caseVerifierFake{fn: func(context.Context, ports.CRMStrictVerificationRequest) (ports.CRMStrictVerificationResult, error) {
		verifyCalls++
		if verifyCalls == 1 {
			return admittedStrictResult("crm-1"), nil
		}
		return admittedStrictResult("crm-2"), nil
	}}
	writer := &caseAutoLinkFake{}
	repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, Revision: 1}}}
	svc := newFinalizeTestService(t, &caseSiteFake{record: finalizeTestSite(4)}, verifier, &caseSafetyFake{}, writer, repo, &discoveryClock{now: caseBaseTime}, caseTestOptions())
	processed, err := svc.ProcessNext(context.Background())
	if err != nil || !processed {
		t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	if writer.callCount() != 0 {
		t.Fatalf("writer calls = %d, want 0", writer.callCount())
	}
	if repo.finishCount() != 1 {
		t.Fatalf("finish calls = %d, want 1", repo.finishCount())
	}
	result := repo.lastFinish(t).result
	if result.State != "needs_review" || stringValue(result.ReasonCode) != "verification_inconsistent" {
		t.Fatalf("state/reason = %q/%q, want needs_review/verification_inconsistent", result.State, stringValue(result.ReasonCode))
	}
	if result.ShadowAutoLink != nil {
		t.Fatalf("unexpected shadow descriptor: %+v", result.ShadowAutoLink)
	}
}

func TestCaseServiceAutoLinkStaleVerification(t *testing.T) {
	cases := []struct {
		name         string
		attemptCount int
		maxAttempts  int
		advance      time.Duration
		maxAge       time.Duration
		wantState    string
		wantNext     *time.Duration
		wantLinks    int
	}{
		{
			name:         "retry when stale",
			attemptCount: 0,
			maxAttempts:  3,
			advance:      31 * time.Second,
			maxAge:       30 * time.Second,
			wantState:    "retry_wait",
			wantNext:     durationPtr(5 * time.Minute),
			wantLinks:    0,
		},
		{
			name:         "search failed after max attempts",
			attemptCount: 2,
			maxAttempts:  3,
			advance:      31 * time.Second,
			maxAge:       30 * time.Second,
			wantState:    "search_failed",
			wantNext:     nil,
			wantLinks:    0,
		},
		{
			name:         "result exactly at max age is accepted",
			attemptCount: 0,
			maxAttempts:  3,
			advance:      30 * time.Second,
			maxAge:       30 * time.Second,
			wantState:    "",
			wantNext:     nil,
			wantLinks:    1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := &discoveryClock{now: caseBaseTime}
			verifyCalls := 0
			verifier := &caseVerifierFake{fn: func(context.Context, ports.CRMStrictVerificationRequest) (ports.CRMStrictVerificationResult, error) {
				verifyCalls++
				if verifyCalls == 2 {
					clock.Advance(tc.advance)
				}
				return admittedStrictResult("crm-1"), nil
			}}
			writer := &caseAutoLinkFake{}
			repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, AttemptCount: tc.attemptCount, Revision: 1}}}
			opts := caseTestOptions()
			opts.MaxAttempts = tc.maxAttempts
			opts.VerificationMaxAge = tc.maxAge
			opts.Verifier = verifier
			opts.Safety = &caseSafetyFake{}
			opts.AutoLinkEnabled = true
			opts.AutoLinker = writer
			var logs bytes.Buffer
			logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
				if a.Key == slog.TimeKey {
					return slog.Attr{}
				}
				return a
			}}))
			svc, err := NewCaseService(
				NewClientSearchService(&caseCRMFake{clients: finalizeTestCandidates()}, &caseSiteFake{record: finalizeTestSite(4)}),
				repo,
				clock,
				logger,
				opts,
			)
			if err != nil {
				t.Fatal(err)
			}
			processed, err := svc.ProcessNext(context.Background())
			if err != nil || !processed {
				t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
			}
			if writer.callCount() != tc.wantLinks {
				t.Fatalf("writer calls = %d, want %d", writer.callCount(), tc.wantLinks)
			}
			if tc.wantState == "" {
				if repo.finishCount() != 0 {
					t.Fatalf("finish calls = %d, want 0", repo.finishCount())
				}
				return
			}
			if repo.finishCount() != 1 {
				t.Fatalf("finish calls = %d, want 1", repo.finishCount())
			}
			result := repo.lastFinish(t).result
			if result.State != tc.wantState || stringValue(result.ReasonCode) != "verification_stale" {
				t.Fatalf("state/reason = %q/%q, want %q/verification_stale", result.State, stringValue(result.ReasonCode), tc.wantState)
			}
			if result.ShadowAutoLink != nil {
				t.Fatalf("unexpected shadow descriptor: %+v", result.ShadowAutoLink)
			}
			checkNow := caseBaseTime.Add(tc.advance)
			if tc.wantNext == nil {
				if result.NextAttemptAt != nil {
					t.Fatalf("next attempt = %v, want nil", result.NextAttemptAt)
				}
			} else if result.NextAttemptAt == nil || !result.NextAttemptAt.Equal(checkNow.Add(*tc.wantNext)) {
				t.Fatalf("next attempt = %v, want %v", result.NextAttemptAt, checkNow.Add(*tc.wantNext))
			}
			output := logs.String()
			for _, field := range []string{"state=" + tc.wantState, "reason=verification_stale", "category=technical"} {
				if !strings.Contains(output, field) {
					t.Fatalf("log missing %q: %s", field, output)
				}
			}
		})
	}
}

func durationPtr(value time.Duration) *time.Duration {
	return &value
}

func TestCaseServiceAutoLinkStaleClockDuringSiteReread(t *testing.T) {
	clock := &discoveryClock{now: caseBaseTime}
	var siteCalls int
	site := &caseSiteFake{getFn: func(context.Context, int64) (client.SiteClient, error) {
		siteCalls++
		if siteCalls == 1 {
			return finalizeTestSite(4), nil
		}
		clock.Advance(31 * time.Second)
		return finalizeTestSite(5), nil
	}}
	verifier := &caseVerifierFake{result: admittedStrictResult("crm-1")}
	writer := &caseAutoLinkFake{}
	repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, Revision: 1}}}
	opts := caseTestOptions()
	opts.VerificationMaxAge = 30 * time.Second
	opts.Verifier = verifier
	opts.Safety = &caseSafetyFake{}
	opts.AutoLinkEnabled = true
	opts.AutoLinker = writer
	svc, err := NewCaseService(
		NewClientSearchService(&caseCRMFake{clients: finalizeTestCandidates()}, site),
		repo,
		clock,
		caseTestLogger(),
		opts,
	)
	if err != nil {
		t.Fatal(err)
	}
	processed, err := svc.ProcessNext(context.Background())
	if err != nil || !processed {
		t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	if siteCalls != 2 {
		t.Fatalf("site reads = %d, want 2", siteCalls)
	}
	if verifier.callCount() != 2 {
		t.Fatalf("verifier calls = %d, want 2", verifier.callCount())
	}
	if writer.callCount() != 0 {
		t.Fatalf("writer calls = %d, want 0", writer.callCount())
	}
	if repo.finishCount() != 1 {
		t.Fatalf("finish calls = %d, want 1", repo.finishCount())
	}
	result := repo.lastFinish(t).result
	if result.State != "retry_wait" || stringValue(result.ReasonCode) != "verification_stale" {
		t.Fatalf("state/reason = %q/%q, want retry_wait/verification_stale", result.State, stringValue(result.ReasonCode))
	}
	wantNext := caseBaseTime.Add(31*time.Second + 5*time.Minute)
	if result.NextAttemptAt == nil || !result.NextAttemptAt.Equal(wantNext) {
		t.Fatalf("next attempt = %v, want %v", result.NextAttemptAt, wantNext)
	}
	if result.ShadowAutoLink != nil {
		t.Fatalf("unexpected shadow descriptor: %+v", result.ShadowAutoLink)
	}
}

func TestCaseServiceAutoLinkFinalSiteReadErrors(t *testing.T) {
	cases := []struct {
		name             string
		secondReadErr    error
		wantState        string
		wantReason       string
		wantSearchStatus string
		wantNextAttempt  bool
	}{
		{
			name:             "site not found",
			secondReadErr:    client.ErrSiteNotFound,
			wantState:        "insufficient_data",
			wantReason:       "site_not_found",
			wantSearchStatus: "not_performed",
		},
		{
			name:             "site invalid data",
			secondReadErr:    client.ErrInvalidSourceData,
			wantState:        "insufficient_data",
			wantReason:       "site_invalid_data",
			wantSearchStatus: "not_performed",
		},
		{
			name:             "site source unavailable",
			secondReadErr:    ports.ErrSiteSourceUnavailable,
			wantState:        "retry_wait",
			wantReason:       "site_unavailable",
			wantSearchStatus: "failed",
			wantNextAttempt:  true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var siteCalls int
			site := &caseSiteFake{getFn: func(context.Context, int64) (client.SiteClient, error) {
				siteCalls++
				if siteCalls == 1 {
					return finalizeTestSite(4), nil
				}
				return client.SiteClient{}, tc.secondReadErr
			}}
			verifier := &caseVerifierFake{result: admittedStrictResult("crm-1")}
			writer := &caseAutoLinkFake{}
			repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, Revision: 1}}}
			svc := newFinalizeTestService(t, site, verifier, &caseSafetyFake{}, writer, repo, &discoveryClock{now: caseBaseTime}, caseTestOptions())
			processed, err := svc.ProcessNext(context.Background())
			if err != nil || !processed {
				t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
			}
			if siteCalls != 2 {
				t.Fatalf("site reads = %d, want 2", siteCalls)
			}
			if verifier.callCount() != 1 {
				t.Fatalf("verifier calls = %d, want 1", verifier.callCount())
			}
			if writer.callCount() != 0 {
				t.Fatalf("writer calls = %d, want 0", writer.callCount())
			}
			if repo.finishCount() != 1 {
				t.Fatalf("finish calls = %d, want 1", repo.finishCount())
			}
			result := repo.lastFinish(t).result
			if result.State != tc.wantState || stringValue(result.ReasonCode) != tc.wantReason {
				t.Fatalf("state/reason = %q/%q, want %q/%q", result.State, stringValue(result.ReasonCode), tc.wantState, tc.wantReason)
			}
			if stringValue(result.SearchStatus) != tc.wantSearchStatus {
				t.Fatalf("search status = %q, want %q", stringValue(result.SearchStatus), tc.wantSearchStatus)
			}
			if tc.wantNextAttempt {
				if result.NextAttemptAt == nil || !result.NextAttemptAt.Equal(caseBaseTime.Add(5*time.Minute)) {
					t.Fatalf("next attempt = %v, want %v", result.NextAttemptAt, caseBaseTime.Add(5*time.Minute))
				}
			} else if result.NextAttemptAt != nil {
				t.Fatalf("next attempt = %v, want nil", result.NextAttemptAt)
			}
			if result.ShadowAutoLink != nil {
				t.Fatalf("unexpected shadow descriptor: %+v", result.ShadowAutoLink)
			}
		})
	}
}

func TestCaseServiceAutoLinkFinalNilVerifierFinishesUnsupported(t *testing.T) {
	svc := newTestCaseService(t, &caseSiteFake{record: finalizeTestSite(4)}, &caseCRMFake{clients: finalizeTestCandidates()}, &caseRepoFake{}, &discoveryClock{now: caseBaseTime}, caseTestLogger(), caseTestOptions())
	outcome := svc.finalizeAutoLink(
		context.Background(),
		context.Background(),
		ports.MatchingCase{SiteID: 7, Revision: 1},
		ports.Lease{Owner: "worker", Generation: 1, Revision: 1},
		ports.CaseResult{State: caseStateNeedsReview, VerificationStatus: caseStringPtr(string(ports.StrictCoverageComplete)), VerificationCheckedCount: 5, EligibleCount: 1},
		"crm-1",
	)
	if !outcome.finish || outcome.err != nil || outcome.linked {
		t.Fatalf("outcome = %+v, want finish without link", outcome)
	}
	if outcome.result.State != "needs_review" || stringValue(outcome.result.ReasonCode) != "verification_unsupported" ||
		outcome.result.ShadowAutoLink != nil {
		t.Fatalf("result = %+v", outcome.result)
	}
}

func TestCaseServiceVerificationMaxAgeValidation(t *testing.T) {
	clock := &discoveryClock{now: caseBaseTime}
	search := NewClientSearchService(&caseCRMFake{}, &caseSiteFake{})
	repo := &caseRepoFake{}
	opts := caseTestOptions()
	opts.VerificationMaxAge = -time.Second
	if _, err := NewCaseService(search, repo, clock, nil, opts); err == nil {
		t.Fatal("negative verification max age accepted")
	}
	opts.VerificationMaxAge = 0
	svc, err := NewCaseService(search, repo, clock, nil, opts)
	if err != nil {
		t.Fatalf("zero verification max age: %v", err)
	}
	if svc.opts.VerificationMaxAge != 60*time.Second {
		t.Fatalf("default verification max age = %s, want 60s", svc.opts.VerificationMaxAge)
	}
}
