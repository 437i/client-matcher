package services

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
)

type caseReleaseCall struct {
	siteID        int64
	lease         ports.Lease
	nextAttemptAt *time.Time
}

type quotaReleaseRepoFake struct {
	mu         sync.Mutex
	clock      ports.Clock
	state      ports.MatchingCase
	leased     bool
	lease      ports.Lease
	generation int64
	claims     []ports.MatchingCase
	releases   []caseReleaseCall
	finishes   []ports.CaseResult
}

var (
	_ ports.CaseRepo          = (*quotaReleaseRepoFake)(nil)
	_ ports.CaseLeaseReleaser = (*quotaReleaseRepoFake)(nil)
)

func newQuotaReleaseRepoFake(clock ports.Clock) *quotaReleaseRepoFake {
	return &quotaReleaseRepoFake{
		clock: clock,
		state: ports.MatchingCase{SiteID: 7, State: "pending", Revision: 1},
	}
}

func (r *quotaReleaseRepoFake) ClaimCase(ctx context.Context, owner string, _ time.Duration) (ports.MatchingCase, ports.Lease, error) {
	if err := ctx.Err(); err != nil {
		return ports.MatchingCase{}, ports.Lease{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock.Now()
	if r.leased || r.state.ManualOnly || (r.state.State != "pending" && r.state.State != "retry_wait") {
		return ports.MatchingCase{}, ports.Lease{}, ports.ErrCaseNotFound
	}
	if r.state.NextAttemptAt != nil && r.state.NextAttemptAt.After(now) {
		return ports.MatchingCase{}, ports.Lease{}, ports.ErrCaseNotFound
	}
	r.generation++
	r.state.Revision++
	r.leased = true
	r.lease = ports.Lease{Owner: owner, Generation: r.generation, Revision: r.state.Revision}
	claimed := r.state
	r.claims = append(r.claims, claimed)
	return claimed, r.lease, nil
}

func (r *quotaReleaseRepoFake) FinishCase(_ context.Context, siteID int64, lease ports.Lease, result ports.CaseResult) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.leased || r.state.SiteID != siteID || r.lease != lease {
		return ports.ErrLeaseLost
	}
	r.state.State = result.State
	r.state.ReasonCode = result.ReasonCode
	r.state.NextAttemptAt = result.NextAttemptAt
	r.state.AttemptCount++
	r.state.Revision++
	r.leased = false
	r.finishes = append(r.finishes, result)
	return nil
}

func (r *quotaReleaseRepoFake) ReleaseCase(_ context.Context, siteID int64, lease ports.Lease, nextAttemptAt *time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.leased || r.state.SiteID != siteID || r.lease != lease {
		return ports.ErrLeaseLost
	}
	var copied *time.Time
	if nextAttemptAt != nil {
		value := *nextAttemptAt
		copied = &value
	}
	r.state.NextAttemptAt = copied
	r.state.Revision++
	r.leased = false
	r.releases = append(r.releases, caseReleaseCall{siteID: siteID, lease: lease, nextAttemptAt: copied})
	return nil
}

func (r *quotaReleaseRepoFake) GetCase(context.Context, int64) (ports.MatchingCase, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state, nil
}

func (r *quotaReleaseRepoFake) ListCases(context.Context, ports.CaseFilter) ([]ports.MatchingCase, error) {
	return nil, nil
}

func (r *quotaReleaseRepoFake) MarkCaseOpened(context.Context, int64) (ports.MatchingCase, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state, nil
}

func (r *quotaReleaseRepoFake) ActiveLinkBySite(context.Context, int64) (link.ClientLink, error) {
	return link.ClientLink{}, link.ErrNotFound
}

func (r *quotaReleaseRepoFake) ApplyManualRetry(context.Context, int64, int64, ports.CaseResult) (ports.MatchingCase, error) {
	return ports.MatchingCase{}, ports.ErrCaseNotFound
}

func (r *quotaReleaseRepoFake) snapshot() (ports.MatchingCase, []caseReleaseCall, []ports.CaseResult, []ports.MatchingCase) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var state ports.MatchingCase
	state = r.state
	if r.state.NextAttemptAt != nil {
		value := *r.state.NextAttemptAt
		state.NextAttemptAt = &value
	}
	return state, append([]caseReleaseCall(nil), r.releases...), append([]ports.CaseResult(nil), r.finishes...), append([]ports.MatchingCase(nil), r.claims...)
}

func TestCaseServiceInitialQuotaReleasesCaseWithoutStateOrAttemptChange(t *testing.T) {
	clock := &discoveryClock{now: caseBaseTime}
	site := &caseSiteFake{record: finalizeTestSite(4)}
	repo := newQuotaReleaseRepoFake(clock)
	var verifyCalls int
	verifier := &caseVerifierFake{fn: func(context.Context, ports.CRMStrictVerificationRequest) (ports.CRMStrictVerificationResult, error) {
		verifyCalls++
		if verifyCalls == 1 {
			return ports.CRMStrictVerificationResult{
				Coverage:      ports.StrictCoverageIncomplete,
				Reason:        ports.StrictReasonQuota,
				RetryAfter:    90 * time.Second,
				UniqueRecords: 2,
				Summary:       matcher.StrictSummary{EligibleCount: 1},
			}, nil
		}
		return ports.CRMStrictVerificationResult{
			Coverage:      ports.StrictCoverageComplete,
			UniqueRecords: 2,
			Summary:       matcher.StrictSummary{Reason: matcher.ReasonNoEligibleCandidate},
		}, nil
	}}
	opts := caseTestOptions()
	opts.Verifier = verifier
	svc := newTestCaseService(t, site, &caseCRMFake{clients: finalizeTestCandidates()}, repo, clock, caseTestLogger(), opts)

	processed, err := svc.ProcessNext(t.Context())
	if err != nil || !processed {
		t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	state, releases, finishes, claims := repo.snapshot()
	if state.State != "pending" || state.AttemptCount != 0 {
		t.Fatalf("state/attempt changed: %q/%d", state.State, state.AttemptCount)
	}
	wantNext := caseBaseTime.Add(90 * time.Second)
	if state.NextAttemptAt == nil || !state.NextAttemptAt.Equal(wantNext) {
		t.Fatalf("next attempt = %v, want %v", state.NextAttemptAt, wantNext)
	}
	if len(releases) != 1 || len(finishes) != 0 || len(claims) != 1 {
		t.Fatalf("releases/finishes/claims = %d/%d/%d", len(releases), len(finishes), len(claims))
	}
	release := releases[0]
	if release.siteID != 7 || release.lease.Owner != "worker" || release.nextAttemptAt == nil || !release.nextAttemptAt.Equal(wantNext) {
		t.Fatalf("release = %+v", release)
	}
	if verifyCalls != 1 {
		t.Fatalf("verify calls = %d, want 1", verifyCalls)
	}

	// До истечения cooldown дело не захватывается.
	processed, err = svc.ProcessNext(t.Context())
	if err != nil || processed {
		t.Fatalf("ProcessNext during cooldown = (%t, %v), want (false, nil)", processed, err)
	}
	if verifyCalls != 1 {
		t.Fatalf("verify calls during cooldown = %d, want 1", verifyCalls)
	}

	clock.Advance(90 * time.Second)
	processed, err = svc.ProcessNext(t.Context())
	if err != nil || !processed {
		t.Fatalf("ProcessNext after cooldown = (%t, %v), want (true, nil)", processed, err)
	}
	if verifyCalls != 2 {
		t.Fatalf("verify calls after cooldown = %d, want 2", verifyCalls)
	}
	_, _, _, claims = repo.snapshot()
	if len(claims) != 2 {
		t.Fatalf("claims = %d, want 2", len(claims))
	}
	if claims[1].State != "pending" || claims[1].AttemptCount != 0 {
		t.Fatalf("reclaimed case = %+v", claims[1])
	}
}

func TestCaseServiceQuotaWithoutRetryAfterKeepsLegacyRetryPolicy(t *testing.T) {
	clock := &discoveryClock{now: caseBaseTime}
	repo := newQuotaReleaseRepoFake(clock)
	verifier := &caseVerifierFake{result: ports.CRMStrictVerificationResult{
		Coverage:      ports.StrictCoverageIncomplete,
		Reason:        ports.StrictReasonQuota,
		UniqueRecords: 1,
		Summary:       matcher.StrictSummary{EligibleCount: 1},
	}}
	opts := caseTestOptions()
	opts.Verifier = verifier
	svc := newTestCaseService(t, &caseSiteFake{record: finalizeTestSite(4)}, &caseCRMFake{clients: finalizeTestCandidates()}, repo, clock, caseTestLogger(), opts)
	processed, err := svc.ProcessNext(t.Context())
	if err != nil || !processed {
		t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	state, releases, finishes, _ := repo.snapshot()
	if len(releases) != 0 || len(finishes) != 1 {
		t.Fatalf("releases/finishes = %d/%d, want 0/1", len(releases), len(finishes))
	}
	if state.State != caseStateRetryWait || state.AttemptCount != 1 || stringValue(finishes[0].ReasonCode) != "verification_quota" {
		t.Fatalf("state/attempt/reason = %q/%d/%q", state.State, state.AttemptCount, stringValue(finishes[0].ReasonCode))
	}
}

func TestCaseServiceFinalQuotaReleasesCaseWithoutLink(t *testing.T) {
	clock := &discoveryClock{now: caseBaseTime}
	repo := newQuotaReleaseRepoFake(clock)
	var verifyCalls int
	verifier := &caseVerifierFake{fn: func(_ context.Context, req ports.CRMStrictVerificationRequest) (ports.CRMStrictVerificationResult, error) {
		verifyCalls++
		if verifyCalls == 1 {
			if req.Stage != ports.StrictStageInitial {
				t.Errorf("first stage = %q, want initial", req.Stage)
			}
			return admittedStrictResult("crm-1"), nil
		}
		if req.Stage != ports.StrictStageFinal {
			t.Errorf("second stage = %q, want final", req.Stage)
		}
		return ports.CRMStrictVerificationResult{
			Coverage:      ports.StrictCoverageIncomplete,
			Reason:        ports.StrictReasonQuota,
			RetryAfter:    45 * time.Second,
			UniqueRecords: 3,
			Summary:       matcher.StrictSummary{EligibleCount: 1},
		}, nil
	}}
	writer := &caseAutoLinkFake{}
	opts := caseTestOptions()
	opts.Verifier = verifier
	opts.Safety = &caseSafetyFake{}
	opts.AutoLinkEnabled = true
	opts.AutoLinker = writer
	svc := newTestCaseService(t, &caseSiteFake{record: finalizeTestSite(4)}, &caseCRMFake{clients: finalizeTestCandidates()}, repo, clock, caseTestLogger(), opts)

	processed, err := svc.ProcessNext(t.Context())
	if err != nil || !processed {
		t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	if verifyCalls != 2 || writer.callCount() != 0 {
		t.Fatalf("verify=%d writer=%d", verifyCalls, writer.callCount())
	}
	state, releases, finishes, _ := repo.snapshot()
	wantNext := caseBaseTime.Add(45 * time.Second)
	if state.State != "pending" || state.AttemptCount != 0 {
		t.Fatalf("state/attempt = %q/%d", state.State, state.AttemptCount)
	}
	if state.NextAttemptAt == nil || !state.NextAttemptAt.Equal(wantNext) {
		t.Fatalf("next attempt = %v, want %v", state.NextAttemptAt, wantNext)
	}
	if len(releases) != 1 || len(finishes) != 0 {
		t.Fatalf("releases/finishes = %d/%d", len(releases), len(finishes))
	}
}
