package services

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
)

type diagnosticSiteFake struct {
	records []client.SiteClient
	err     error
	calls   int
}

func (f *diagnosticSiteFake) GetByID(context.Context, int64) (client.SiteClient, error) {
	if f.calls >= len(f.records) {
		return client.SiteClient{}, errors.New("unexpected site read")
	}
	record := f.records[f.calls]
	f.calls++
	return record, f.err
}

func diagnosticSite(day int) client.SiteClient {
	return client.SiteClient{
		FullName: "Иван Петров",
		Birthday: &client.Date{Year: 2015, Month: 3, Day: day},
	}
}

func TestStrictVerificationDiagnosticDoublePass(t *testing.T) {
	clock := &discoveryClock{now: caseBaseTime}
	initialSite := diagnosticSite(4)
	freshSite := diagnosticSite(4)
	freshSite.FullName = "Иван Сидоров"
	site := &diagnosticSiteFake{records: []client.SiteClient{initialSite, freshSite}}
	verifier := &caseVerifierFake{fn: func(_ context.Context, req ports.CRMStrictVerificationRequest) (ports.CRMStrictVerificationResult, error) {
		result := ports.CRMStrictVerificationResult{
			Coverage:        ports.StrictCoverageComplete,
			Mode:            req.Mode,
			Stage:           req.Stage,
			RuleVersion:     matcher.StrictRuleVersion,
			PredicatesCount: 1,
			PagesRead:       2,
			RecordsExamined: 3,
			UniqueRecords:   2,
			DuplicateRows:   1,
			HTTPAttempts:    2,
			HTTPFailures:    0,
			BranchAPages:    1,
			BranchARecords:  1,
			BranchBPages:    1,
			BranchBRecords:  2,
			Summary:         matcher.StrictSummary{Reason: matcher.ReasonNoEligibleCandidate},
		}
		if req.Stage == ports.StrictStageFinal {
			result.PagesRead = 3
			result.HTTPAttempts = 3
		}
		return result, nil
	}}
	svc, err := NewStrictVerificationDiagnosticService(site, verifier, StrictVerificationDiagnosticOptions{
		Clock:         clock,
		StrictProfile: caseTestStrictProfile(),
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.Run(context.Background(), 42)
	if err != nil {
		t.Fatal(err)
	}
	if site.calls != 2 {
		t.Fatalf("site reads = %d, want 2", site.calls)
	}
	if verifier.callCount() != 2 {
		t.Fatalf("verify calls = %d, want 2", verifier.callCount())
	}
	requests := verifier.requestList()
	if requests[0].Stage != ports.StrictStageInitial || requests[1].Stage != ports.StrictStageFinal {
		t.Fatalf("stages = %q/%q", requests[0].Stage, requests[1].Stage)
	}
	for i, req := range requests {
		if req.Purpose != "diagnostic" || req.Mode != ports.StrictVerificationDayAndTitle {
			t.Fatalf("request[%d] = %+v", i, req)
		}
	}
	if requests[0].Site != initialSite || requests[1].Site != freshSite {
		t.Fatalf("request sites = %+v / %+v", requests[0].Site, requests[1].Site)
	}
	if requests[0].TitlePlan.Surname != "петров" || requests[1].TitlePlan.Surname != "сидоров" {
		t.Fatalf("plans rebuilt incorrectly: %+v / %+v", requests[0].TitlePlan, requests[1].TitlePlan)
	}
	if !got.PlanChanged {
		t.Fatal("plan change not detected")
	}
	if len(got.Stages) != 2 {
		t.Fatalf("stages = %+v", got.Stages)
	}
	initial, final := got.Stages[0], got.Stages[1]
	if initial.Stage != "initial" || initial.Mode != "day_and_title" || initial.Coverage != "complete" ||
		initial.PredicatesCount != 1 || initial.BranchAPages != 1 || initial.BranchBRecords != 2 ||
		initial.RuleVersion != matcher.StrictRuleVersion || initial.PredicateVersion != ports.StrictPredicateVersion {
		t.Fatalf("initial stage = %+v", initial)
	}
	if final.Stage != "final" || final.PagesRead != 3 || final.HTTPAttempts != 3 {
		t.Fatalf("final stage = %+v", final)
	}
	payload, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"Петров", "петров", "Сидоров", "сидоров", "Иван", "2015-03-04", "42"} {
		if strings.Contains(string(payload), forbidden) {
			t.Fatalf("diagnostic result leaks %q: %s", forbidden, payload)
		}
	}
}

func TestStrictVerificationDiagnosticSamePlanUnchanged(t *testing.T) {
	clock := &discoveryClock{now: caseBaseTime}
	siteRecord := diagnosticSite(4)
	site := &diagnosticSiteFake{records: []client.SiteClient{siteRecord, siteRecord}}
	verifier := &caseVerifierFake{result: ports.CRMStrictVerificationResult{
		Coverage: ports.StrictCoverageUnknown,
		Reason:   ports.StrictReasonUnsupported,
	}}
	svc, err := NewStrictVerificationDiagnosticService(site, verifier, StrictVerificationDiagnosticOptions{
		Clock:         clock,
		StrictProfile: caseTestStrictProfile(),
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.Run(context.Background(), 7)
	if err != nil {
		t.Fatal(err)
	}
	if got.PlanChanged {
		t.Fatal("expected unchanged plan")
	}
	if site.calls != 2 || verifier.callCount() != 2 || len(got.Stages) != 2 {
		t.Fatalf("calls site=%d verify=%d stages=%d", site.calls, verifier.callCount(), len(got.Stages))
	}
}

func TestStrictVerificationDiagnosticPreflightUnknownDoesNotCallVerifier(t *testing.T) {
	clock := &discoveryClock{now: caseBaseTime}
	siteRecord := diagnosticSite(4)
	site := &diagnosticSiteFake{records: []client.SiteClient{siteRecord, siteRecord}}
	verifier := &caseVerifierFake{result: admittedStrictResult("crm-1")}
	svc, err := NewStrictVerificationDiagnosticService(site, verifier, StrictVerificationDiagnosticOptions{
		Clock: clock,
		// Нулевой профиль неприменим: адаптер не вызывается, но проверяются обе стадии.
		StrictProfile: ports.StrictVerificationProfile{},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.Run(context.Background(), 9)
	if err != nil {
		t.Fatal(err)
	}
	if verifier.callCount() != 0 {
		t.Fatalf("verifier calls = %d, want 0", verifier.callCount())
	}
	if site.calls != 2 || len(got.Stages) != 2 {
		t.Fatalf("site calls=%d stages=%d", site.calls, len(got.Stages))
	}
	for _, stage := range got.Stages {
		if stage.Coverage != "unknown" || stage.Reason != "unsupported" || stage.Stage == "" {
			t.Fatalf("stage = %+v", stage)
		}
	}
}

func TestStrictVerificationDiagnosticValidation(t *testing.T) {
	if _, err := NewStrictVerificationDiagnosticService(nil, &caseVerifierFake{}, StrictVerificationDiagnosticOptions{}); err == nil {
		t.Fatal("nil site reader accepted")
	}
	if _, err := NewStrictVerificationDiagnosticService(&diagnosticSiteFake{}, nil, StrictVerificationDiagnosticOptions{}); err == nil {
		t.Fatal("nil verifier accepted")
	}
	site := &diagnosticSiteFake{}
	verifier := &caseVerifierFake{}
	svc, err := NewStrictVerificationDiagnosticService(site, verifier, StrictVerificationDiagnosticOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{0, -1} {
		if _, err := svc.Run(context.Background(), id); !errors.Is(err, ErrInvalidStrictDiagnosticSiteID) {
			t.Fatalf("site id %d: %v", id, err)
		}
	}
	if site.calls != 0 || verifier.callCount() != 0 {
		t.Fatalf("invalid id caused reads: site=%d verify=%d", site.calls, verifier.callCount())
	}
}
