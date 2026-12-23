package bitrix24

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
	b24 "github.com/bitrix24/b24gosdk"
	"github.com/bitrix24/b24gosdk/b24test"
)

func verificationSite(day int) client.SiteClient {
	return client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2000, Month: 1, Day: day}}
}

func verificationCard(id any, title string, birthday any) map[string]any {
	return map[string]any{"id": id, "title": title, birthdayField: birthday}
}

func verificationDayFullRequest(site client.SiteClient) ports.CRMStrictVerificationRequest {
	return ports.CRMStrictVerificationRequest{Site: site, Mode: ports.StrictVerificationDayAndFull, Purpose: "worker"}
}

func verificationWireRepo(t *testing.T, webhook string, transport http.RoundTripper) *Repo {
	t.Helper()
	repo, err := newWebhookRepo(webhook, &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	return repo
}

func verificationRawRepo(transport http.RoundTripper) *Repo {
	return NewWithClient(b24.NewClient("https://example.invalid/rest/1/synthetic/",
		b24.WithHTTPClient(&http.Client{Transport: transport}),
		b24.WithRetry(b24.RetryConfig{MaxAttempts: 1})))
}

func captureVerificationLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return &logs
}

func TestNewWithOptionsVerificationPolicy(t *testing.T) {
	const webhook = "https://example.invalid/rest/1/synthetic/"
	for _, repo := range []*Repo{func() *Repo {
		r, err := New(webhook)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}()} {
		if repo.policy.verificationMaxPages != 20 || repo.policy.verificationTimeout != 15*time.Second {
			t.Fatalf("New defaults = %+v", repo.policy)
		}
	}
	defaults, err := NewWithOptions(webhook, Options{})
	if err != nil || defaults.policy.verificationMaxPages != 20 || defaults.policy.verificationTimeout != 15*time.Second {
		t.Fatalf("NewWithOptions defaults = %+v, %v", defaults, err)
	}
	custom, err := NewWithOptions(webhook, Options{VerificationMaxPages: 7, VerificationTimeout: 3 * time.Second})
	if err != nil || custom.policy.verificationMaxPages != 7 || custom.policy.verificationTimeout != 3*time.Second {
		t.Fatalf("NewWithOptions custom = %+v, %v", custom, err)
	}
	fallback, err := NewWithOptions(webhook, Options{VerificationMaxPages: -1, VerificationTimeout: -time.Second})
	if err != nil || fallback.policy.verificationMaxPages != 20 || fallback.policy.verificationTimeout != 15*time.Second {
		t.Fatalf("NewWithOptions fallback = %+v, %v", fallback, err)
	}
}

func TestVerifyStrictCrossBranchDuplicateDeduplicatedBeyondTop50(t *testing.T) {
	site := verificationSite(15)
	eligible := verificationCard(60, "Петров Иван", "2000-01-15")
	branchA := listPage(nil, eligible)
	page1 := make([]map[string]any, 0, 50)
	for i := 1; i <= 50; i++ {
		page1 = append(page1, verificationCard(i, "Сидоров Пётр", "2000-01-15"))
	}
	page2 := make([]map[string]any, 0, 10)
	for i := 51; i < 60; i++ {
		page2 = append(page2, verificationCard(i, "Сидоров Пётр", "2000-01-15"))
	}
	page2 = append(page2, eligible)
	p := b24test.NewPortal(t).On(itemList,
		branchA,
		listPage(b24test.Ptr(50), page1...),
		listPage(nil, page2...),
	)
	repo := fakeRepo(p)
	got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(site))
	if err != nil {
		t.Fatal(err)
	}
	if got.Coverage != ports.StrictCoverageComplete || got.Reason != ports.StrictReasonNone {
		t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
	}
	if !reflect.DeepEqual(got.EligibleIDs, []string{"60"}) || got.Summary.EligibleCount != 1 || got.UniqueCRMID != "60" {
		t.Fatalf("eligible result = %+v", got)
	}
	if got.Summary.Admitted != true || got.Summary.CompetingCount != 0 {
		t.Fatalf("summary = %+v", got.Summary)
	}
	if got.PagesRead != 3 || got.RecordsExamined != 61 || got.UniqueRecords != 60 || got.DuplicateRows != 1 {
		t.Fatalf("counters = %+v", got)
	}
	if got.RuleVersion != 1 {
		t.Fatalf("rule version = %d", got.RuleVersion)
	}
	if calls := p.CallsTo(itemList); len(calls) != 3 {
		t.Fatalf("calls = %d, want 3", len(calls))
	}
}

func TestVerifyStrictTwoEligibleCandidatesBeyondTop50(t *testing.T) {
	site := verificationSite(15)
	eligibleEarly := verificationCard(5, "Петров Иван", "2000-01-15")
	eligibleLate := verificationCard(60, "Петров Иван", "2000-01-15")
	branchA := listPage(nil, eligibleEarly)
	page1 := make([]map[string]any, 0, 50)
	for i := 1; i <= 50; i++ {
		id := i
		if id >= 5 {
			id++
		}
		page1 = append(page1, verificationCard(id, "Сидоров Пётр", "2000-01-15"))
	}
	page2 := make([]map[string]any, 0, 9)
	for i := 52; i <= 59; i++ {
		page2 = append(page2, verificationCard(i, "Сидоров Пётр", "2000-01-15"))
	}
	page2 = append(page2, eligibleLate)
	p := b24test.NewPortal(t).On(itemList,
		branchA,
		listPage(b24test.Ptr(50), page1...),
		listPage(nil, page2...),
	)
	got, err := fakeRepo(p).VerifyStrict(t.Context(), verificationDayFullRequest(site))
	if err != nil {
		t.Fatal(err)
	}
	if got.Coverage != ports.StrictCoverageComplete || got.Reason != ports.StrictReasonNone {
		t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
	}
	if !reflect.DeepEqual(got.EligibleIDs, []string{"5", "60"}) || got.Summary.EligibleCount != 2 || got.UniqueCRMID != "" {
		t.Fatalf("eligible result = %+v", got)
	}
	if got.Summary.Admitted || got.Summary.CompetingCount != 0 || got.Summary.Reason != matcher.ReasonMultipleEligibleCandidates {
		t.Fatalf("summary = %+v", got.Summary)
	}
	if got.PagesRead != 3 || got.RecordsExamined != 60 || got.UniqueRecords != 60 || got.DuplicateRows != 0 {
		t.Fatalf("counters = %+v", got)
	}
	if calls := p.CallsTo(itemList); len(calls) != 3 {
		t.Fatalf("calls = %d, want 3", len(calls))
	}
}

func TestVerifyStrictTwoEligibleCandidatesOnLastAllowedPage(t *testing.T) {
	site := verificationSite(15)
	rows := make([]map[string]any, 0, 50)
	for i := 1; i <= 50; i++ {
		rows = append(rows, verificationCard(i, "Сидоров Пётр", "2000-01-15"))
	}
	rows[48] = verificationCard(49, "Петров Иван", "2000-01-15")
	rows[49] = verificationCard(50, "Петров Иван", "2000-01-15")
	p := b24test.NewPortal(t).On(itemList,
		listPage(nil),
		listPage(nil, rows...),
	)
	repo := fakeRepo(p)
	repo.policy.verificationMaxPages = 2
	got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(site))
	if err != nil {
		t.Fatal(err)
	}
	if got.Coverage != ports.StrictCoverageComplete || got.Reason != ports.StrictReasonNone {
		t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
	}
	if !reflect.DeepEqual(got.EligibleIDs, []string{"49", "50"}) || got.Summary.EligibleCount != 2 || got.UniqueCRMID != "" {
		t.Fatalf("eligible result = %+v", got)
	}
	if got.Summary.Admitted || got.Summary.CompetingCount != 0 || got.Summary.Reason != matcher.ReasonMultipleEligibleCandidates {
		t.Fatalf("summary = %+v", got.Summary)
	}
	if got.PagesRead != 2 || got.RecordsExamined != 50 || got.UniqueRecords != 50 || got.DuplicateRows != 0 {
		t.Fatalf("counters = %+v", got)
	}
	if calls := p.CallsTo(itemList); len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
}

func TestVerifyStrictDayAndFullMissingAndInvalidDates(t *testing.T) {
	site := verificationSite(15)
	eligible := verificationCard(10, "Петров Иван", "2000-01-15")
	p := b24test.NewPortal(t).On(itemList,
		listPage(nil, eligible),
		listPage(nil,
			eligible,
			verificationCard(11, "Петров Иван", nil),
			verificationCard(12, "Петров Иван", ""),
			verificationCard(13, "Петров Иван", "2023-02-29"),
			verificationCard(14, "Петров Иван", "garbage"),
			verificationCard(15, "Петров Иван", 42),
			verificationCard(16, "Петров Иван", "2000-01-16"),
		),
	)
	got, err := fakeRepo(p).VerifyStrict(t.Context(), verificationDayFullRequest(site))
	if err != nil {
		t.Fatal(err)
	}
	if got.Coverage != ports.StrictCoverageComplete || got.Reason != ports.StrictReasonNone {
		t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
	}
	wantSummary := struct {
		eligible, competing int
		admitted            bool
		reason              string
	}{1, 5, false, "crm_birthday_invalid"}
	if got.Summary.EligibleCount != wantSummary.eligible || got.Summary.CompetingCount != wantSummary.competing ||
		got.Summary.Admitted != wantSummary.admitted || string(got.Summary.Reason) != wantSummary.reason {
		t.Fatalf("summary = %+v", got.Summary)
	}
	if !reflect.DeepEqual(got.EligibleIDs, []string{"10"}) || got.UniqueCRMID != "10" {
		t.Fatalf("eligible = %+v", got)
	}
	if got.PagesRead != 2 || got.RecordsExamined != 8 || got.UniqueRecords != 7 || got.DuplicateRows != 1 {
		t.Fatalf("counters = %+v", got)
	}
}

func TestVerifyStrictPaginationIntegrity(t *testing.T) {
	site := verificationSite(15)

	t.Run("repeated page cursor", func(t *testing.T) {
		page := listPage(b24test.Ptr(50), verificationCard(1, "Петров Иван", "2000-01-15"))
		p := b24test.NewPortal(t).On(itemList, page, page)
		got, err := fakeRepo(p).VerifyStrict(t.Context(), verificationDayFullRequest(site))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonPaginationIntegrity {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
		if got.PagesRead != 1 || len(p.CallsTo(itemList)) != 2 || got.UniqueCRMID != "" {
			t.Fatalf("result = %+v, calls = %d", got, len(p.CallsTo(itemList)))
		}
	})

	t.Run("repeated ID across pages", func(t *testing.T) {
		p := b24test.NewPortal(t).On(itemList,
			listPage(b24test.Ptr(50), verificationCard(5, "Петров Иван", "2000-01-15")),
			listPage(nil, verificationCard(5, "Петров Иван", "2000-01-15")),
		)
		got, err := fakeRepo(p).VerifyStrict(t.Context(), verificationDayFullRequest(site))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonPaginationIntegrity {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
		if got.PagesRead != 1 || got.UniqueRecords != 1 || got.UniqueCRMID != "" {
			t.Fatalf("result = %+v", got)
		}
	})

	t.Run("decreasing ID within page", func(t *testing.T) {
		p := b24test.NewPortal(t).On(itemList, listPage(nil,
			verificationCard(5, "Петров Иван", "2000-01-15"),
			verificationCard(3, "Петров Иван", "2000-01-15"),
		))
		got, err := fakeRepo(p).VerifyStrict(t.Context(), verificationDayFullRequest(site))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonPaginationIntegrity {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
		if got.PagesRead != 0 || got.UniqueRecords != 0 {
			t.Fatalf("result = %+v", got)
		}
	})

	t.Run("conflicting values for same ID across branches", func(t *testing.T) {
		p := b24test.NewPortal(t).On(itemList,
			listPage(nil, verificationCard(10, "Петров Иван", "2000-01-15")),
			listPage(nil, verificationCard(10, "Петров Иван", "2000-01-16")),
		)
		got, err := fakeRepo(p).VerifyStrict(t.Context(), verificationDayFullRequest(site))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonPaginationIntegrity {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
		if got.PagesRead != 2 || got.RecordsExamined != 2 || got.UniqueRecords != 1 || got.DuplicateRows != 0 || got.UniqueCRMID != "" {
			t.Fatalf("result = %+v", got)
		}
	})

	t.Run("identical ID across branches is deduplicated", func(t *testing.T) {
		p := b24test.NewPortal(t).On(itemList,
			listPage(nil, verificationCard(10, "Петров Иван", "2000-01-15")),
			listPage(nil,
				verificationCard(10, "Петров Иван", "2000-01-15"),
				verificationCard(11, "Сидоров Пётр", "2000-01-15"),
			),
		)
		got, err := fakeRepo(p).VerifyStrict(t.Context(), verificationDayFullRequest(site))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageComplete || got.Reason != ports.StrictReasonNone {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
		if got.PagesRead != 2 || got.RecordsExamined != 3 || got.UniqueRecords != 2 || got.DuplicateRows != 1 {
			t.Fatalf("counters = %+v", got)
		}
		if !reflect.DeepEqual(got.EligibleIDs, []string{"10"}) || got.UniqueCRMID != "10" {
			t.Fatalf("eligible = %+v", got)
		}
	})

	t.Run("invalid pagination envelope", func(t *testing.T) {
		repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/",
			roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Body != nil {
					req.Body.Close()
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"result":{"items":[]},"next":"bad"}`))}, nil
			}))
		captureVerificationLogs(t)
		got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(site))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonPaginationIntegrity {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
	})
}

func TestVerifyStrictBudget(t *testing.T) {
	site := verificationSite(15)

	t.Run("exact page budget across both branches completes", func(t *testing.T) {
		p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(nil))
		repo := fakeRepo(p)
		repo.policy.verificationMaxPages = 2
		got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(site))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageComplete || got.Reason != ports.StrictReasonNone || got.PagesRead != 2 {
			t.Fatalf("result = %+v", got)
		}
		if calls := len(p.CallsTo(itemList)); calls != 2 {
			t.Fatalf("calls = %d", calls)
		}
	})

	t.Run("continuation on limit page is incomplete", func(t *testing.T) {
		p := b24test.NewPortal(t).On(itemList,
			listPage(b24test.Ptr(50), verificationCard(1, "Петров Иван", "2000-01-15")),
			listPage(nil),
		)
		repo := fakeRepo(p)
		repo.policy.verificationMaxPages = 1
		got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(site))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonPageBudgetExhausted {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
		if got.PagesRead != 1 || len(p.CallsTo(itemList)) != 1 {
			t.Fatalf("pages=%d calls=%d", got.PagesRead, len(p.CallsTo(itemList)))
		}
	})

	t.Run("branch A exhausting budget prevents branch B", func(t *testing.T) {
		p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(nil))
		repo := fakeRepo(p)
		repo.policy.verificationMaxPages = 1
		got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(site))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonPageBudgetExhausted {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
		if got.PagesRead != 1 || len(p.CallsTo(itemList)) != 1 {
			t.Fatalf("pages=%d calls=%d", got.PagesRead, len(p.CallsTo(itemList)))
		}
	})

	t.Run("branch B continuation on last allowed page is incomplete", func(t *testing.T) {
		p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(b24test.Ptr(50)))
		repo := fakeRepo(p)
		repo.policy.verificationMaxPages = 2
		got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(site))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonPageBudgetExhausted {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
		if got.PagesRead != 2 || len(p.CallsTo(itemList)) != 2 {
			t.Fatalf("pages=%d calls=%d", got.PagesRead, len(p.CallsTo(itemList)))
		}
	})
}

func TestVerifyStrictUnknownPreflightWithoutIO(t *testing.T) {
	site := verificationSite(15)
	missingBirthday := client.SiteClient{FullName: "Иван Петров"}
	invalidBirthday := client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2000, Month: 2, Day: 30}}
	unusableName := client.SiteClient{FullName: "Иван", Birthday: &client.Date{Year: 2000, Month: 1, Day: 15}}
	maxBirthday := client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 9999, Month: 12, Day: 31}}

	for _, tc := range []struct {
		name       string
		req        ports.CRMStrictVerificationRequest
		wantReason ports.StrictVerificationReason
	}{
		{"empty mode", ports.CRMStrictVerificationRequest{Site: site}, ports.StrictReasonDateFilterUnverified},
		{"unknown mode", ports.CRMStrictVerificationRequest{Site: site, Mode: "unexpected"}, ports.StrictReasonUnsupported},
		{"title without proof", ports.CRMStrictVerificationRequest{Site: site, Mode: ports.StrictVerificationDayAndTitle, TitlePredicates: []string{"Петров"}}, ports.StrictReasonTitleFilterUnverified},
		{"title with blank predicates", ports.CRMStrictVerificationRequest{Site: site, Mode: ports.StrictVerificationDayAndTitle, TitleSupersetProven: true, TitlePredicates: []string{" ", ""}}, ports.StrictReasonTitleFilterUnverified},
		{"site birthday missing", ports.CRMStrictVerificationRequest{Site: missingBirthday, Mode: ports.StrictVerificationDayAndFull}, ports.StrictReasonSiteBirthdayMissing},
		{"site birthday invalid", ports.CRMStrictVerificationRequest{Site: invalidBirthday, Mode: ports.StrictVerificationDayAndFull}, ports.StrictReasonSiteBirthdayInvalid},
		{"site name unusable", ports.CRMStrictVerificationRequest{Site: unusableName, Mode: ports.StrictVerificationDayAndFull}, ports.StrictReasonSiteNameUnusable},
		{"site birthday out of range", ports.CRMStrictVerificationRequest{Site: maxBirthday, Mode: ports.StrictVerificationDayAndFull}, ports.StrictReasonSiteBirthdayInvalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			captureVerificationLogs(t)
			p := b24test.NewPortal(t)
			got, err := fakeRepo(p).VerifyStrict(t.Context(), tc.req)
			if err != nil {
				t.Fatal(err)
			}
			if got.Coverage != ports.StrictCoverageUnknown || got.Reason != tc.wantReason {
				t.Fatalf("coverage/reason = %s/%s, want unknown/%s", got.Coverage, got.Reason, tc.wantReason)
			}
			if got.UniqueCRMID != "" || got.PagesRead != 0 || got.RecordsExamined != 0 {
				t.Fatalf("result = %+v", got)
			}
			if len(p.Calls()) != 0 {
				t.Fatalf("preflight caused %d portal calls", len(p.Calls()))
			}
		})
	}

	t.Run("too many title predicates", func(t *testing.T) {
		captureVerificationLogs(t)
		p := b24test.NewPortal(t)
		repo := fakeRepo(p)
		repo.policy.maxConditions = 1
		got, err := repo.VerifyStrict(t.Context(), ports.CRMStrictVerificationRequest{
			Site:                site,
			Mode:                ports.StrictVerificationDayAndTitle,
			TitlePredicates:     []string{"Петров", "Иванов"},
			TitleSupersetProven: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageUnknown || got.Reason != ports.StrictReasonUnsupported {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
		if len(p.Calls()) != 0 {
			t.Fatalf("preflight caused %d portal calls", len(p.Calls()))
		}
	})
}

func TestVerifyStrictMissingFieldNotVisible(t *testing.T) {
	site := verificationSite(15)
	for _, omit := range []string{"id", "title", birthdayField} {
		t.Run("omit "+omit, func(t *testing.T) {
			captureVerificationLogs(t)
			full := verificationCard(1, "Петров Иван", "2000-01-15")
			row := make(map[string]any, len(full))
			for key, value := range full {
				if key == omit {
					continue
				}
				row[key] = value
			}
			p := b24test.NewPortal(t).On(itemList, listPage(nil, row))
			got, err := fakeRepo(p).VerifyStrict(t.Context(), verificationDayFullRequest(site))
			if err != nil {
				t.Fatal(err)
			}
			if got.Coverage != ports.StrictCoverageUnknown || got.Reason != ports.StrictReasonFieldNotVisible {
				t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
			}
			if got.UniqueCRMID != "" {
				t.Fatalf("unique crm id = %q", got.UniqueCRMID)
			}
			if len(p.CallsTo(itemList)) != 1 {
				t.Fatalf("calls = %d", len(p.CallsTo(itemList)))
			}
		})
	}
}

func TestVerifyStrictDateFilterAndParams(t *testing.T) {
	t.Run("leap day boundaries and exact parameters", func(t *testing.T) {
		captureVerificationLogs(t)
		site := client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2024, Month: 2, Day: 29}}
		p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(nil))
		got, err := fakeRepo(p).VerifyStrict(t.Context(), verificationDayFullRequest(site))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageComplete {
			t.Fatalf("coverage = %s", got.Coverage)
		}
		calls := p.CallsTo(itemList)
		if len(calls) != 2 {
			t.Fatalf("calls = %d", len(calls))
		}
		wantFilter := map[string]any{
			">=" + birthdayField: "2024-02-29",
			"<" + birthdayField:  "2024-03-01",
		}
		if !reflect.DeepEqual(calls[0].Params["filter"], wantFilter) {
			t.Fatalf("day filter = %#v", calls[0].Params["filter"])
		}
		if _, hasFilter := calls[1].Params["filter"]; hasFilter {
			t.Fatalf("day_and_full branch B must not filter: %#v", calls[1].Params)
		}
		for _, call := range calls {
			if !reflect.DeepEqual(call.Params["select"], []any{"id", titleField, birthdayField}) {
				t.Fatalf("select = %#v", call.Params["select"])
			}
			if !reflect.DeepEqual(call.Params["order"], map[string]any{"id": "ASC"}) {
				t.Fatalf("order = %#v", call.Params["order"])
			}
			if !reflect.DeepEqual(call.Params["entityTypeId"], float64(entityTypeID)) {
				t.Fatalf("entityTypeId = %#v", call.Params["entityTypeId"])
			}
			for _, forbidden := range []string{"%title", testLastUF, testFirstUF, testPatronymicUF, "1656048402", "1657182997586", "1656048409"} {
				if strings.Contains(string(call.Body), forbidden) {
					t.Fatalf("request leaks forbidden field %q", forbidden)
				}
			}
		}
	})

	t.Run("year boundary 31 december", func(t *testing.T) {
		captureVerificationLogs(t)
		site := client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2000, Month: 12, Day: 31}}
		p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(nil))
		if _, err := fakeRepo(p).VerifyStrict(t.Context(), verificationDayFullRequest(site)); err != nil {
			t.Fatal(err)
		}
		calls := p.CallsTo(itemList)
		wantFilter := map[string]any{
			">=" + birthdayField: "2000-12-31",
			"<" + birthdayField:  "2001-01-01",
		}
		if len(calls) != 2 || !reflect.DeepEqual(calls[0].Params["filter"], wantFilter) {
			t.Fatalf("calls/filter = %d, %#v", len(calls), calls[0].Params["filter"])
		}
	})

	t.Run("day_and_title OR predicates", func(t *testing.T) {
		captureVerificationLogs(t)
		site := client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2024, Month: 2, Day: 29}}
		p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(nil))
		req := ports.CRMStrictVerificationRequest{
			Site:                site,
			Mode:                ports.StrictVerificationDayAndTitle,
			TitlePredicates:     []string{"  Петров  ", "Петров", "", "Иванов"},
			TitleSupersetProven: true,
			Purpose:             "diagnostic",
		}
		got, err := fakeRepo(p).VerifyStrict(t.Context(), req)
		if err != nil || got.Coverage != ports.StrictCoverageComplete {
			t.Fatalf("result = %+v, %v", got, err)
		}
		calls := p.CallsTo(itemList)
		if len(calls) != 2 {
			t.Fatalf("calls = %d", len(calls))
		}
		if !reflect.DeepEqual(calls[0].Params["filter"], map[string]any{
			">=" + birthdayField: "2024-02-29",
			"<" + birthdayField:  "2024-03-01",
		}) {
			t.Fatalf("day filter = %#v", calls[0].Params["filter"])
		}
		wantTitleFilter := map[string]any{
			"0": map[string]any{
				"logic": "OR",
				"0":     map[string]any{"%title": "Петров"},
				"1":     map[string]any{"%title": "Иванов"},
			},
		}
		if !reflect.DeepEqual(calls[1].Params["filter"], wantTitleFilter) {
			t.Fatalf("title filter = %#v", calls[1].Params["filter"])
		}
		for _, call := range calls {
			if !reflect.DeepEqual(call.Params["select"], []any{"id", titleField, birthdayField}) {
				t.Fatalf("select = %#v", call.Params["select"])
			}
		}
	})

	t.Run("calendar date comparison keeps RFC3339 calendar part", func(t *testing.T) {
		captureVerificationLogs(t)
		site := verificationSite(15)
		shared := verificationCard(1, "Петров Иван", "2000-01-15T23:00:00-04:00")
		p := b24test.NewPortal(t).On(itemList,
			listPage(nil, shared),
			listPage(nil, shared, verificationCard(2, "Петров Иван", "2000-01-16T01:00:00+04:00")),
		)
		got, err := fakeRepo(p).VerifyStrict(t.Context(), verificationDayFullRequest(site))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageComplete {
			t.Fatalf("coverage = %s, reason = %s", got.Coverage, got.Reason)
		}
		if !reflect.DeepEqual(got.EligibleIDs, []string{"1"}) || got.UniqueCRMID != "1" {
			t.Fatalf("eligible = %+v", got)
		}
		if got.Summary.EligibleCount != 1 || got.Summary.CompetingCount != 0 {
			t.Fatalf("summary = %+v", got.Summary)
		}
	})
}

func TestVerifyStrictRightsAndErrors(t *testing.T) {
	site := verificationSite(15)
	type testCase struct {
		name         string
		status       int
		body         string
		transportErr error
		rawSDK       bool
		wantCoverage ports.StrictVerificationCoverage
		wantReason   ports.StrictVerificationReason
		wantCategory string
	}
	cases := []testCase{
		{"401 unauthorized", 401, string(b24test.ErrorBody("NO_AUTH_FOUND", "private-body-marker")), nil, false, ports.StrictCoverageUnknown, ports.StrictReasonAccessDenied, "auth"},
		{"403 access denied", 403, string(b24test.ErrorBody("ACCESS_DENIED", "private-body-marker")), nil, false, ports.StrictCoverageUnknown, ports.StrictReasonAccessDenied, "auth"},
		{"403 insufficient scope", 403, string(b24test.ErrorBody("INSUFFICIENT_SCOPE", "private-body-marker")), nil, false, ports.StrictCoverageUnknown, ports.StrictReasonAccessDenied, "auth"},
		{"402 payment required", 402, string(b24test.ErrorBody("PAYMENT_REQUIRED", "private-body-marker")), nil, false, ports.StrictCoverageUnknown, ports.StrictReasonAccessDenied, "auth"},
		{"404 not found", 404, "private-body-marker", nil, false, ports.StrictCoverageUnknown, ports.StrictReasonEntityNotFound, "not_found"},
		{"REST NOT_FOUND", 200, string(b24test.ErrorBody("NOT_FOUND", "private-body-marker")), nil, false, ports.StrictCoverageUnknown, ports.StrictReasonEntityNotFound, "not_found"},
		{"429 operation time", 429, string(b24test.ErrorBody("OPERATION_TIME_LIMIT", "private-body-marker")), nil, false, ports.StrictCoverageIncomplete, ports.StrictReasonQuota, "quota"},
		{"503 query limit", 503, string(b24test.ErrorBody("QUERY_LIMIT_EXCEEDED", "private-body-marker")), nil, false, ports.StrictCoverageIncomplete, ports.StrictReasonQuota, "quota"},
		{"500 server failure", 503, "{}", nil, false, ports.StrictCoverageIncomplete, ports.StrictReasonReadFailed, "server"},
		{"transport failure", 0, "", errors.New("synthetic transport failure"), false, ports.StrictCoverageIncomplete, ports.StrictReasonReadFailed, "transport"},
		{"broken JSON", 200, "{", nil, true, ports.StrictCoverageIncomplete, ports.StrictReasonReadFailed, "invalid_response"},
		{"invalid pagination envelope", 200, `{"result":{"items":[]},"next":"bad"}`, nil, false, ports.StrictCoverageIncomplete, ports.StrictReasonPaginationIntegrity, "invalid_response"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureVerificationLogs(t)
			transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Body != nil {
					req.Body.Close()
				}
				if tc.transportErr != nil {
					return nil, tc.transportErr
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			var repo *Repo
			if tc.rawSDK {
				repo = verificationRawRepo(transport)
			} else {
				repo = verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
			}
			got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(site))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got.Coverage != tc.wantCoverage || got.Reason != tc.wantReason {
				t.Fatalf("coverage/reason = %s/%s, want %s/%s", got.Coverage, got.Reason, tc.wantCoverage, tc.wantReason)
			}
			if got.UniqueCRMID != "" {
				t.Fatalf("unique crm id must stay empty: %q", got.UniqueCRMID)
			}
			events := searchLogRecords(t, logs.Bytes(), "INFO")
			if len(events) != 1 {
				t.Fatalf("events = %d", len(events))
			}
			if events[0]["msg"] != "bitrix24: strict verification measurement" || events[0]["error_category"] != tc.wantCategory {
				t.Fatalf("event = %v", events[0])
			}
		})
	}
}

func TestVerifyStrictInternalTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
		defer slog.SetDefault(previous)

		site := verificationSite(15)
		timeout := 2 * time.Second
		started := time.Now()
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Body != nil {
				req.Body.Close()
			}
			<-req.Context().Done()
			return nil, req.Context().Err()
		})
		repo := NewWithClient(b24.NewClient("https://example.invalid/rest/1/synthetic/",
			b24.WithHTTPClient(&http.Client{Transport: transport}),
			b24.WithRetry(b24.RetryConfig{MaxAttempts: 1})))
		repo.policy.verificationTimeout = timeout
		repo.policy.callTimeout = 10 * time.Second

		got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(site))
		if err != nil {
			t.Fatalf("internal timeout must not return error: %v", err)
		}
		if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonTimeout {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
		if elapsed := time.Since(started); elapsed != timeout {
			t.Fatalf("elapsed = %v, want %v", elapsed, timeout)
		}
		events := searchLogRecords(t, logs.Bytes(), "INFO")
		if len(events) != 1 || events[0]["error_category"] != "timeout" {
			t.Fatalf("events = %v", events)
		}
	})
}

func TestVerifyStrictIncomingCancellation(t *testing.T) {
	site := verificationSite(15)
	logs := captureVerificationLogs(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		cancel()
		<-req.Context().Done()
		return nil, req.Context().Err()
	})
	repo := verificationRawRepo(transport)
	got, err := repo.VerifyStrict(ctx, verificationDayFullRequest(site))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want context.Canceled", err)
	}
	if got.Coverage != ports.StrictCoverageUnknown {
		t.Fatalf("coverage = %s", got.Coverage)
	}
	events := searchLogRecords(t, logs.Bytes(), "INFO")
	if len(events) != 1 || events[0]["error_category"] != "canceled" {
		t.Fatalf("events = %v", events)
	}
}

func TestVerifyStrictIncomingDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		previous := slog.Default()
		slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
		defer slog.SetDefault(previous)

		site := verificationSite(15)
		incomingTimeout := time.Second
		ctx, cancel := context.WithTimeout(t.Context(), incomingTimeout)
		defer cancel()
		started := time.Now()
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Body != nil {
				req.Body.Close()
			}
			<-req.Context().Done()
			return nil, req.Context().Err()
		})
		repo := verificationRawRepo(transport)
		repo.policy.verificationTimeout = 5 * time.Second
		repo.policy.callTimeout = 10 * time.Second

		got, err := repo.VerifyStrict(ctx, verificationDayFullRequest(site))
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v, want context.DeadlineExceeded", err)
		}
		if got.Coverage != ports.StrictCoverageUnknown {
			t.Fatalf("coverage = %s", got.Coverage)
		}
		if elapsed := time.Since(started); elapsed != incomingTimeout {
			t.Fatalf("elapsed = %v, want %v", elapsed, incomingTimeout)
		}
		events := searchLogRecords(t, logs.Bytes(), "INFO")
		if len(events) != 1 || events[0]["error_category"] != "timeout" {
			t.Fatalf("events = %v", events)
		}
	})
}

func TestVerifyStrictTelemetryShape(t *testing.T) {
	logs := captureVerificationLogs(t)
	const webhook = "https://example.invalid/rest/1/synthetic-webhook-marker/"
	row := verificationCard(912345678, "Петров Иван", "2000-01-15")
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil, row)))}, nil
	})
	repo := verificationWireRepo(t, webhook, transport)
	got, err := repo.VerifyStrict(t.Context(), ports.CRMStrictVerificationRequest{
		Site:    verificationSite(15),
		Mode:    ports.StrictVerificationDayAndFull,
		Purpose: "worker",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Coverage != ports.StrictCoverageComplete || got.UniqueCRMID != "912345678" {
		t.Fatalf("result = %+v", got)
	}
	events := searchLogRecords(t, logs.Bytes(), "INFO")
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
	record := events[0]
	keys := strings.Fields("time level msg purpose coverage reason classification_reason pages_read records_examined unique_records duplicate_rows eligible_count competing_ambiguous_count duration_ms http_attempts http_failures error_category")
	if len(record) != len(keys) {
		t.Fatalf("record shape = %v", record)
	}
	for _, key := range keys {
		if _, ok := record[key]; !ok {
			t.Fatalf("missing field %s in %v", key, record)
		}
	}
	want := map[string]any{
		"msg":                       "bitrix24: strict verification measurement",
		"purpose":                   "worker",
		"coverage":                  "complete",
		"reason":                    "",
		"classification_reason":     "",
		"pages_read":                float64(2),
		"records_examined":          float64(2),
		"unique_records":            float64(1),
		"duplicate_rows":            float64(1),
		"eligible_count":            float64(1),
		"competing_ambiguous_count": float64(0),
		"http_attempts":             float64(2),
		"http_failures":             float64(0),
		"error_category":            "none",
	}
	for key, value := range want {
		if record[key] != value {
			t.Errorf("%s = %v, want %v", key, record[key], value)
		}
	}
	for _, secret := range []string{
		"Петров", "Иван", "2000-01-15", "912345678", "synthetic-webhook-marker", "example.invalid",
		"filter", "select", "order", "items", birthdayField, "crm.item.list",
	} {
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("telemetry leaks %q", secret)
		}
	}
}

func TestVerifyStrictPreflightTelemetry(t *testing.T) {
	site := verificationSite(15)
	for _, tc := range []struct{ purpose, want string }{
		{"worker", "worker"},
		{"diagnostic", "diagnostic"},
		{"private-purpose-marker", "unknown"},
	} {
		t.Run(tc.purpose, func(t *testing.T) {
			logs := captureVerificationLogs(t)
			p := b24test.NewPortal(t)
			got, err := fakeRepo(p).VerifyStrict(t.Context(), ports.CRMStrictVerificationRequest{
				Site:    site,
				Mode:    ports.StrictVerificationUnverified,
				Purpose: tc.purpose,
			})
			if err != nil {
				t.Fatal(err)
			}
			if got.Coverage != ports.StrictCoverageUnknown || got.Reason != ports.StrictReasonDateFilterUnverified {
				t.Fatalf("result = %+v", got)
			}
			if len(p.Calls()) != 0 {
				t.Fatalf("preflight caused %d calls", len(p.Calls()))
			}
			events := searchLogRecords(t, logs.Bytes(), "INFO")
			if len(events) != 1 {
				t.Fatalf("events = %d", len(events))
			}
			record := events[0]
			if len(record) != 17 {
				t.Fatalf("record shape = %v", record)
			}
			for key, want := range map[string]any{
				"msg": "bitrix24: strict verification measurement", "purpose": tc.want,
				"coverage": "unknown", "reason": "date_filter_unverified", "classification_reason": "",
				"pages_read": float64(0), "records_examined": float64(0), "unique_records": float64(0),
				"duplicate_rows": float64(0), "eligible_count": float64(0), "competing_ambiguous_count": float64(0),
				"http_attempts": float64(0), "http_failures": float64(0), "error_category": "none",
			} {
				if record[key] != want {
					t.Errorf("%s = %v, want %v", key, record[key], want)
				}
			}
		})
	}
}

func TestVerifyStrictEmptySelectionBothBranches(t *testing.T) {
	site := verificationSite(15)
	p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(nil))
	got, err := fakeRepo(p).VerifyStrict(t.Context(), verificationDayFullRequest(site))
	if err != nil {
		t.Fatal(err)
	}
	if got.Coverage != ports.StrictCoverageComplete || got.Reason != ports.StrictReasonNone {
		t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
	}
	if got.Summary.EligibleCount != 0 || got.Summary.Reason != matcher.ReasonNoEligibleCandidate || got.Summary.Admitted {
		t.Fatalf("summary = %+v", got.Summary)
	}
	if len(got.EligibleIDs) != 0 || got.UniqueCRMID != "" {
		t.Fatalf("eligible = %v, unique = %q", got.EligibleIDs, got.UniqueCRMID)
	}
	if got.PagesRead != 2 {
		t.Fatalf("pages = %d", got.PagesRead)
	}
}

func TestVerifyStrictInvalidCardID(t *testing.T) {
	site := verificationSite(15)
	for _, tc := range []struct {
		name string
		id   any
	}{
		{"non-numeric", "abc"},
		{"zero", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureVerificationLogs(t)
			row := verificationCard(tc.id, "Петров Иван", "2000-01-15")
			p := b24test.NewPortal(t).On(itemList, listPage(nil, row))
			got, err := fakeRepo(p).VerifyStrict(t.Context(), verificationDayFullRequest(site))
			if err != nil {
				t.Fatal(err)
			}
			if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonReadFailed {
				t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
			}
			if got.UniqueCRMID != "" {
				t.Fatalf("unique = %q", got.UniqueCRMID)
			}
			events := searchLogRecords(t, logs.Bytes(), "INFO")
			if len(events) != 1 || events[0]["error_category"] != "invalid_response" {
				t.Fatalf("events = %v", events)
			}
		})
	}
}

func TestVerifyStrictBranchBFailsAfterBranchAEligible(t *testing.T) {
	site := verificationSite(15)
	captureVerificationLogs(t)
	calls := 0
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		calls++
		if calls == 1 {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil, verificationCard(10, "Петров Иван", "2000-01-15"))))}, nil
		}
		return &http.Response{StatusCode: http.StatusInternalServerError, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})
	repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
	got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(site))
	if err != nil {
		t.Fatal(err)
	}
	if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonReadFailed {
		t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
	}
	if got.UniqueCRMID != "" {
		t.Fatalf("unique = %q", got.UniqueCRMID)
	}
	if got.Summary.EligibleCount != 1 || !reflect.DeepEqual(got.EligibleIDs, []string{"10"}) {
		t.Fatalf("partial classification = %+v, %v", got.Summary, got.EligibleIDs)
	}
}

func TestVerifyStrictNonStringInvalidBirthdayCompeting(t *testing.T) {
	site := verificationSite(15)
	row := verificationCard(20, "Петров Иван", false)
	p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(nil, row))
	got, err := fakeRepo(p).VerifyStrict(t.Context(), verificationDayFullRequest(site))
	if err != nil {
		t.Fatal(err)
	}
	if got.Coverage != ports.StrictCoverageComplete || got.Reason != ports.StrictReasonNone {
		t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
	}
	if got.Summary.EligibleCount != 0 || got.Summary.CompetingCount != 1 || got.Summary.Admitted ||
		got.Summary.Reason != matcher.ReasonCRMBirthdayInvalid {
		t.Fatalf("summary = %+v", got.Summary)
	}
	if len(got.EligibleIDs) != 0 || got.UniqueCRMID != "" {
		t.Fatalf("eligible = %+v", got)
	}
}

func TestVerifyStrictTitlePredicateLimitUsesNormalizedList(t *testing.T) {
	site := verificationSite(15)
	captureVerificationLogs(t)
	p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(nil))
	repo := fakeRepo(p)
	repo.policy.maxConditions = 1
	got, err := repo.VerifyStrict(t.Context(), ports.CRMStrictVerificationRequest{
		Site:                site,
		Mode:                ports.StrictVerificationDayAndTitle,
		TitlePredicates:     []string{" ", "Петров", "Петров"},
		TitleSupersetProven: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Coverage != ports.StrictCoverageComplete || got.Reason != ports.StrictReasonNone {
		t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
	}
	calls := p.CallsTo(itemList)
	if len(calls) != 2 {
		t.Fatalf("calls = %d, want 2", len(calls))
	}
	wantFilter := map[string]any{
		"0": map[string]any{
			"logic": "OR",
			"0":     map[string]any{"%title": "Петров"},
		},
	}
	if !reflect.DeepEqual(calls[1].Params["filter"], wantFilter) {
		t.Fatalf("title filter = %#v", calls[1].Params["filter"])
	}
}
