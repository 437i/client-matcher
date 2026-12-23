package services

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
)

type caseAutoLinkFake struct {
	mu    sync.Mutex
	calls []ports.LinkWrite
	err   error
}

func (f *caseAutoLinkFake) SaveLink(_ context.Context, w ports.LinkWrite) (link.ClientLink, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if w.AutomaticLease != nil {
		lease := *w.AutomaticLease
		w.AutomaticLease = &lease
	}
	f.calls = append(f.calls, w)
	return link.ClientLink{}, f.err
}

func (f *caseAutoLinkFake) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *caseAutoLinkFake) lastCall(t *testing.T) ports.LinkWrite {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		t.Fatal("auto linker was not called")
	}
	return f.calls[len(f.calls)-1]
}

func newAutoLinkTestService(t *testing.T, opts CaseOptions, safety ports.CaseSafetyRepo, writer ports.CaseAutoLinkRepo) (*CaseService, *caseRepoFake) {
	t.Helper()
	repo := &caseRepoFake{queue: []ports.MatchingCase{{SiteID: 7, Revision: 1}}}
	site := &caseSiteFake{record: client.SiteClient{
		FullName: "Иван Петров",
		Birthday: &client.Date{Year: 2015, Month: 3, Day: 4},
	}}
	crm := &caseCRMFake{clients: []client.CRMClient{{ID: "101", SourceFullName: "Петров Иван"}}}
	verifier := &caseVerifierFake{result: admittedStrictResult("101")}
	opts.Verifier = verifier
	opts.Safety = safety
	if writer != nil {
		opts.AutoLinker = writer
	}
	return newTestCaseService(t, site, crm, repo, &discoveryClock{now: caseBaseTime}, caseTestLogger(), opts), repo
}

func assertAdmittedBaseFields(t *testing.T, result ports.CaseResult) {
	t.Helper()
	if stringValue(result.SearchStatus) != "completed" {
		t.Fatalf("search status = %q, want completed", stringValue(result.SearchStatus))
	}
	if result.SearchCompletedAt == nil || !result.SearchCompletedAt.Equal(caseBaseTime) {
		t.Fatalf("search completed at = %v, want %v", result.SearchCompletedAt, caseBaseTime)
	}
	if len(result.CandidateIDs) != 1 || result.CandidateIDs[0] != "101" || result.CandidateCount != 1 {
		t.Fatalf("candidates = %#v/%d, want [101]/1", result.CandidateIDs, result.CandidateCount)
	}
	if result.VerificationStatus == nil || *result.VerificationStatus != "complete" ||
		result.VerificationCheckedCount != 5 || result.EligibleCount != 1 {
		t.Fatalf("verification fields = %+v", result)
	}
	if result.ShadowAutoLink != nil {
		t.Fatalf("unexpected shadow descriptor: %+v", result.ShadowAutoLink)
	}
}

func TestCaseServiceAutoLinkFlagDisabledKeepsShadow(t *testing.T) {
	writer := &caseAutoLinkFake{}
	opts := caseTestOptions()
	opts.AutoLinkEnabled = false
	svc, repo := newAutoLinkTestService(t, opts, &caseSafetyFake{}, writer)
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
	if result.State != "needs_review" || stringValue(result.ReasonCode) != "would_auto_link" {
		t.Fatalf("state/reason = %q/%q, want needs_review/would_auto_link", result.State, stringValue(result.ReasonCode))
	}
	if result.ShadowAutoLink == nil || result.ShadowAutoLink.CRMID != "101" ||
		result.ShadowAutoLink.RuleVersion != matcher.StrictRuleVersion {
		t.Fatalf("shadow = %+v", result.ShadowAutoLink)
	}
}

func TestCaseServiceAutoLinkEnabledWritesLink(t *testing.T) {
	writer := &caseAutoLinkFake{}
	safety := &caseSafetyFake{}
	opts := caseTestOptions()
	opts.AutoLinkEnabled = true
	svc, repo := newAutoLinkTestService(t, opts, safety, writer)
	processed, err := svc.ProcessNext(context.Background())
	if err != nil || !processed {
		t.Fatalf("ProcessNext = (%t, %v), want (true, nil)", processed, err)
	}
	if repo.finishCount() != 0 {
		t.Fatalf("finish calls = %d, want 0", repo.finishCount())
	}
	if writer.callCount() != 1 {
		t.Fatalf("writer calls = %d, want 1", writer.callCount())
	}
	call := writer.lastCall(t)
	if call.Decision.CRMID != "101" || call.Decision.SiteID != 7 ||
		call.Decision.RuleVersion != matcher.StrictRuleVersion || call.Decision.Confirmation != nil {
		t.Fatalf("decision = %+v", call.Decision)
	}
	if call.ActorRef != "" || call.SourceKey != "site" {
		t.Fatalf("actor/source = %q/%q", call.ActorRef, call.SourceKey)
	}
	if call.AutomaticLease == nil || *call.AutomaticLease != (ports.Lease{Owner: "worker", Generation: 1, Revision: 1}) {
		t.Fatalf("automatic lease = %+v", call.AutomaticLease)
	}
	lookup, revoked, paused, sourceKey := safety.snapshot()
	if lookup != 1 || revoked != 1 || paused != 1 || sourceKey != "site" {
		t.Fatalf("safety calls = %d/%d/%d sourceKey=%q", lookup, revoked, paused, sourceKey)
	}
}

func TestCaseServiceAutoLinkEnabledPaused(t *testing.T) {
	writer := &caseAutoLinkFake{}
	safety := &caseSafetyFake{paused: true}
	opts := caseTestOptions()
	opts.AutoLinkEnabled = true
	svc, repo := newAutoLinkTestService(t, opts, safety, writer)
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
	if result.State != "needs_review" || stringValue(result.ReasonCode) != "auto_write_paused" {
		t.Fatalf("state/reason = %q/%q, want needs_review/auto_write_paused", result.State, stringValue(result.ReasonCode))
	}
	assertAdmittedBaseFields(t, result)
}

func TestCaseServiceAutoLinkManualRetryNotAdmitted(t *testing.T) {
	site := client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2015, Month: 3, Day: 4}}
	base := strictVerificationBase(&SiteCandidateSearchResult{
		SiteClient:   site,
		SearchStatus: SiteCandidateSearchCompleted,
		Candidates:   []client.CRMClient{{ID: "101", SourceFullName: "Петров Иван"}},
	}, caseBaseTime)
	for _, tc := range []struct {
		name            string
		autoLinkEnabled bool
		paused          bool
	}{
		{"flag disabled", false, false},
		{"flag enabled unpaused", true, false},
		{"flag enabled paused", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, autoLinkCRM := classifyStrictVerification(context.Background(), base, admittedStrictResult("101"), nil, strictVerificationClassifyOptions{
				manual:          true,
				now:             caseBaseTime,
				siteID:          7,
				safety:          &caseSafetyFake{paused: tc.paused},
				autoLinkEnabled: tc.autoLinkEnabled,
			})
			if autoLinkCRM != "" {
				t.Fatalf("manual retry requested auto link for %q", autoLinkCRM)
			}
			if result.State != "needs_review" || stringValue(result.ReasonCode) != "manual_only" {
				t.Fatalf("state/reason = %q/%q, want needs_review/manual_only", result.State, stringValue(result.ReasonCode))
			}
			if result.ShadowAutoLink != nil {
				t.Fatalf("unexpected shadow descriptor: %+v", result.ShadowAutoLink)
			}
		})
	}
}

func TestCaseServiceAutoLinkWriterErrors(t *testing.T) {
	storageErr := errors.New("synthetic writer storage failure")
	cases := []struct {
		name       string
		writerErr  error
		wantFinish int
		wantReason string
		wantErr    error
	}{
		{
			name:       "automatic blocked",
			writerErr:  ports.ErrAutomaticBlocked,
			wantFinish: 1,
			wantReason: "auto_write_paused",
		},
		{
			name:       "revoked pair",
			writerErr:  ports.ErrRevokedPair,
			wantFinish: 1,
			wantReason: "pair_revoked",
		},
		{
			name:       "site occupied",
			writerErr:  link.ErrSiteAlreadyLinked,
			wantFinish: 1,
			wantReason: "site_id_occupied",
		},
		{
			name:       "crm occupied",
			writerErr:  link.ErrCRMAlreadyLinked,
			wantFinish: 1,
			wantReason: "crm_id_occupied",
		},
		{
			name:       "lease lost",
			writerErr:  ports.ErrLeaseLost,
			wantFinish: 0,
		},
		{
			name:       "storage failure",
			writerErr:  storageErr,
			wantFinish: 0,
			wantErr:    storageErr,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writer := &caseAutoLinkFake{err: tc.writerErr}
			opts := caseTestOptions()
			opts.AutoLinkEnabled = true
			svc, repo := newAutoLinkTestService(t, opts, &caseSafetyFake{}, writer)
			processed, err := svc.ProcessNext(context.Background())
			if !processed {
				t.Fatalf("ProcessNext = (%t, %v), want processed", processed, err)
			}
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
			} else if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if writer.callCount() != 1 {
				t.Fatalf("writer calls = %d, want 1", writer.callCount())
			}
			if repo.finishCount() != tc.wantFinish {
				t.Fatalf("finish calls = %d, want %d", repo.finishCount(), tc.wantFinish)
			}
			if tc.wantFinish == 0 {
				return
			}
			result := repo.lastFinish(t).result
			if result.State != "needs_review" || stringValue(result.ReasonCode) != tc.wantReason {
				t.Fatalf("state/reason = %q/%q, want needs_review/%s", result.State, stringValue(result.ReasonCode), tc.wantReason)
			}
			assertAdmittedBaseFields(t, result)
		})
	}
}

func TestCaseServiceAutoLinkConstructorValidation(t *testing.T) {
	clock := &discoveryClock{now: caseBaseTime}
	search := NewClientSearchService(&caseCRMFake{}, &caseSiteFake{})
	repo := &caseRepoFake{}
	opts := caseTestOptions()
	opts.AutoLinkEnabled = true
	if _, err := NewCaseService(search, repo, clock, nil, opts); err == nil {
		t.Fatal("expected error for enabled auto link without linker")
	}
	opts.AutoLinker = &caseAutoLinkFake{}
	if _, err := NewCaseService(search, repo, clock, nil, opts); err != nil {
		t.Fatalf("enabled auto link with linker: %v", err)
	}
}
