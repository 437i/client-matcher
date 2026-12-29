package bitrix24

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
	b24 "github.com/bitrix24/b24gosdk"
	"github.com/bitrix24/b24gosdk/b24test"
	"golang.org/x/text/unicode/norm"
)

var verificationFixedNow = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

func verificationSite(day int) client.SiteClient {
	return verificationSiteWithName("Иван Петров", day)
}

func verificationSiteWithName(fullName string, day int) client.SiteClient {
	return client.SiteClient{FullName: fullName, Birthday: &client.Date{Year: 2000, Month: 1, Day: day}}
}

func verificationCard(id any, title string, birthday any) map[string]any {
	return map[string]any{"id": id, "title": title, birthdayField: birthday}
}

func verificationDayFullRequest(site client.SiteClient) ports.CRMStrictVerificationRequest {
	return ports.CRMStrictVerificationRequest{Site: site, Mode: ports.StrictVerificationDayAndFull, Purpose: "worker"}
}

func verificationProfile() ports.StrictVerificationProfile {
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
		EntityTypeID: entityTypeID,
		Fields: ports.StrictVerificationFields{
			ID:       "id",
			Title:    titleField,
			Birthday: birthdayField,
		},
		Visibility:      ports.StrictVisibilityOwnerAssumptionAll,
		VerifiedAt:      verificationFixedNow.Add(-time.Hour),
		ValidUntil:      verificationFixedNow.Add(time.Hour),
		ReviewCondition: "synthetic verification condition",
	}
}

func verificationSurname(site client.SiteClient) string {
	surname, _, _ := matcher.StrictSiteSurname(site)
	return surname
}

func verificationTitleRequest(site client.SiteClient) ports.CRMStrictVerificationRequest {
	return ports.CRMStrictVerificationRequest{
		Site:    site,
		Mode:    ports.StrictVerificationDayAndTitle,
		Stage:   ports.StrictStageInitial,
		Profile: verificationProfile(),
		TitlePlan: ports.StrictTitlePlan{
			Surname: verificationSurname(site),
			Proven:  true,
		},
		Purpose: "worker",
	}
}

func withVerificationNow(repo *Repo) *Repo {
	repo.now = func() time.Time { return verificationFixedNow }
	return repo
}

func verificationTitleRepo(p *b24test.Portal) *Repo {
	return withVerificationNow(fakeRepo(p))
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

func TestNewWithOptionsVerificationPagePause(t *testing.T) {
	const webhook = "https://example.invalid/rest/1/synthetic/"
	cases := []struct {
		name string
		opts Options
		want time.Duration
	}{
		{"default", Options{}, 0},
		{"explicit zero", Options{VerificationPagePauseSet: true, VerificationPagePause: 0}, 0},
		{"positive", Options{VerificationPagePause: 250 * time.Millisecond}, 250 * time.Millisecond},
		{"explicit positive", Options{VerificationPagePauseSet: true, VerificationPagePause: 250 * time.Millisecond}, 250 * time.Millisecond},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo, err := NewWithOptions(webhook, tc.opts)
			if err != nil {
				t.Fatal(err)
			}
			if repo.policy.verificationPagePause != tc.want {
				t.Fatalf("page pause = %v, want %v", repo.policy.verificationPagePause, tc.want)
			}
		})
	}
}

func TestNewWithOptionsVerificationCooldown(t *testing.T) {
	const webhook = "https://example.invalid/rest/1/synthetic/"
	defaults, err := NewWithOptions(webhook, Options{})
	if err != nil || defaults.policy.verificationCooldownBase != 60*time.Second || defaults.policy.verificationCooldownMax != 5*time.Minute {
		t.Fatalf("NewWithOptions cooldown defaults = %+v, %v", defaults.policy, err)
	}
	custom, err := NewWithOptions(webhook, Options{VerificationCooldownBase: 30 * time.Second, VerificationCooldownMax: 2 * time.Minute})
	if err != nil || custom.policy.verificationCooldownBase != 30*time.Second || custom.policy.verificationCooldownMax != 2*time.Minute {
		t.Fatalf("NewWithOptions cooldown custom = %+v, %v", custom.policy, err)
	}
	fallback, err := NewWithOptions(webhook, Options{VerificationCooldownBase: -time.Second, VerificationCooldownMax: -time.Minute})
	if err != nil || fallback.policy.verificationCooldownBase != 60*time.Second || fallback.policy.verificationCooldownMax != 5*time.Minute {
		t.Fatalf("NewWithOptions cooldown fallback = %+v, %v", fallback.policy, err)
	}
}

func TestNewWithClientOptionsVerificationPolicy(t *testing.T) {
	defaults := NewWithClient(nil)
	wantDefaults := policy{
		maxPages:                    20,
		maxConditions:               128,
		searchTimeout:               12 * time.Second,
		callTimeout:                 4 * time.Second,
		verificationMaxPages:        20,
		verificationTimeout:         15 * time.Second,
		verificationPredicateLimit:  16,
		verificationMaxHTTPAttempts: 24,
		verificationPagePause:       0,
		verificationCooldownBase:    60 * time.Second,
		verificationCooldownMax:     5 * time.Minute,
	}
	if defaults.policy != wantDefaults {
		t.Fatalf("NewWithClient defaults = %+v, want %+v", defaults.policy, wantDefaults)
	}
	custom := NewWithClientOptions(nil, Options{
		VerificationMaxPages:        5,
		VerificationTimeout:         7 * time.Second,
		VerificationPredicateLimit:  9,
		VerificationMaxHTTPAttempts: 11,
		VerificationPagePause:       250 * time.Millisecond,
		VerificationPagePauseSet:    true,
		VerificationCooldownBase:    2 * time.Second,
		VerificationCooldownMax:     3 * time.Second,
	})
	wantCustom := wantDefaults
	wantCustom.verificationMaxPages = 5
	wantCustom.verificationTimeout = 7 * time.Second
	wantCustom.verificationPredicateLimit = 9
	wantCustom.verificationMaxHTTPAttempts = 11
	wantCustom.verificationPagePause = 250 * time.Millisecond
	wantCustom.verificationCooldownBase = 2 * time.Second
	wantCustom.verificationCooldownMax = 3 * time.Second
	if custom.policy != wantCustom {
		t.Fatalf("policy = %+v, want %+v", custom.policy, wantCustom)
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

	baseTitle := func() ports.CRMStrictVerificationRequest {
		return verificationTitleRequest(site)
	}
	cases := []struct {
		name       string
		req        func() ports.CRMStrictVerificationRequest
		wantReason ports.StrictVerificationReason
	}{
		{"empty mode", func() ports.CRMStrictVerificationRequest {
			return ports.CRMStrictVerificationRequest{Site: site}
		}, ports.StrictReasonDateFilterUnverified},
		{"unknown mode", func() ports.CRMStrictVerificationRequest {
			return ports.CRMStrictVerificationRequest{Site: site, Mode: "unexpected"}
		}, ports.StrictReasonUnsupported},
		{"legacy predicates without plan", func() ports.CRMStrictVerificationRequest {
			return ports.CRMStrictVerificationRequest{Site: site, Mode: ports.StrictVerificationDayAndTitle, TitlePredicates: []string{"Петров"}, TitleSupersetProven: true}
		}, ports.StrictReasonTitleFilterUnverified},
		{"legacy blank predicates without plan", func() ports.CRMStrictVerificationRequest {
			return ports.CRMStrictVerificationRequest{Site: site, Mode: ports.StrictVerificationDayAndTitle, TitleSupersetProven: true, TitlePredicates: []string{" ", ""}}
		}, ports.StrictReasonTitleFilterUnverified},
		{"plan not proven", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.TitlePlan.Proven = false
			return req
		}, ports.StrictReasonTitleFilterUnverified},
		{"plan surname empty", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.TitlePlan.Surname = ""
			return req
		}, ports.StrictReasonTitleFilterUnverified},
		{"plan surname mismatch", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.TitlePlan.Surname = "иванов"
			return req
		}, ports.StrictReasonTitleFilterUnverified},
		{"profile missing", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.Profile = ports.StrictVerificationProfile{}
			return req
		}, ports.StrictReasonUnsupported},
		{"profile rule version mismatch", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.Profile.RuleVersion = matcher.StrictRuleVersion + 1
			return req
		}, ports.StrictReasonUnsupported},
		{"profile predicate version mismatch", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.Profile.PredicateVersion = ports.StrictPredicateVersion + 1
			return req
		}, ports.StrictReasonUnsupported},
		{"profile classes empty", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.Profile.CharacterClasses = nil
			return req
		}, ports.StrictReasonUnsupported},
		{"profile class invalid", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.Profile.CharacterClasses = []ports.StrictCharacterClass{"latin"}
			return req
		}, ports.StrictReasonUnsupported},
		{"profile semantics nil", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.Profile.FilterSemantics = nil
			return req
		}, ports.StrictReasonUnsupported},
		{"profile substring false", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			sem := *req.Profile.FilterSemantics
			sem.Substring = false
			req.Profile.FilterSemantics = &sem
			return req
		}, ports.StrictReasonUnsupported},
		{"profile or logic false", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			sem := *req.Profile.FilterSemantics
			sem.OrLogic = false
			req.Profile.FilterSemantics = &sem
			return req
		}, ports.StrictReasonUnsupported},
		{"profile entity mismatch", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.Profile.EntityTypeID = 134
			return req
		}, ports.StrictReasonUnsupported},
		{"profile id field mismatch", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.Profile.Fields.ID = "ID"
			return req
		}, ports.StrictReasonUnsupported},
		{"profile title field mismatch", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.Profile.Fields.Title = "name"
			return req
		}, ports.StrictReasonUnsupported},
		{"profile birthday field mismatch", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.Profile.Fields.Birthday = "birthday"
			return req
		}, ports.StrictReasonUnsupported},
		{"profile visibility invalid", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.Profile.Visibility = "unknown"
			return req
		}, ports.StrictReasonUnsupported},
		{"profile expired", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.Profile.ValidUntil = verificationFixedNow.Add(-time.Second)
			return req
		}, ports.StrictReasonUnsupported},
		{"profile not yet verified", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.Profile.VerifiedAt = verificationFixedNow.Add(time.Second)
			req.Profile.ValidUntil = verificationFixedNow.Add(time.Hour)
			return req
		}, ports.StrictReasonUnsupported},
		{"profile review condition empty", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			req.Profile.ReviewCondition = "  "
			return req
		}, ports.StrictReasonUnsupported},
		{"case insensitive unproven", func() ports.CRMStrictVerificationRequest {
			req := baseTitle()
			sem := *req.Profile.FilterSemantics
			sem.CaseInsensitive = false
			req.Profile.FilterSemantics = &sem
			return req
		}, ports.StrictReasonTitleFilterUnverified},
		{"site birthday missing", func() ports.CRMStrictVerificationRequest {
			return ports.CRMStrictVerificationRequest{Site: missingBirthday, Mode: ports.StrictVerificationDayAndFull}
		}, ports.StrictReasonSiteBirthdayMissing},
		{"site birthday invalid", func() ports.CRMStrictVerificationRequest {
			return ports.CRMStrictVerificationRequest{Site: invalidBirthday, Mode: ports.StrictVerificationDayAndFull}
		}, ports.StrictReasonSiteBirthdayInvalid},
		{"site name unusable", func() ports.CRMStrictVerificationRequest {
			return ports.CRMStrictVerificationRequest{Site: unusableName, Mode: ports.StrictVerificationDayAndFull}
		}, ports.StrictReasonSiteNameUnusable},
		{"site birthday out of range", func() ports.CRMStrictVerificationRequest {
			return ports.CRMStrictVerificationRequest{Site: maxBirthday, Mode: ports.StrictVerificationDayAndFull}
		}, ports.StrictReasonSiteBirthdayInvalid},
		{"day_and_title site birthday missing", func() ports.CRMStrictVerificationRequest {
			req := verificationTitleRequest(missingBirthday)
			req.TitlePlan.Surname = "петров"
			return req
		}, ports.StrictReasonSiteBirthdayMissing},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			captureVerificationLogs(t)
			p := b24test.NewPortal(t)
			got, err := verificationTitleRepo(p).VerifyStrict(t.Context(), tc.req())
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

	t.Run("too many title predicates from plan", func(t *testing.T) {
		captureVerificationLogs(t)
		p := b24test.NewPortal(t)
		repo := verificationTitleRepo(p)
		repo.policy.verificationPredicateLimit = 1
		site := verificationSiteWithName("Иван Ее", 15)
		req := verificationTitleRequest(site)
		req.Profile.FilterSemantics = &ports.StrictTitleFilterSemantics{
			Substring: true, OrLogic: true, CaseInsensitive: true, UnicodeNormalized: true,
		}
		got, err := repo.VerifyStrict(t.Context(), req)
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
		logs := captureVerificationLogs(t)
		site := client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2024, Month: 2, Day: 29}}
		p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(nil))
		req := verificationTitleRequest(site)
		req.Stage = ports.StrictStageDiagnostic
		req.Purpose = "diagnostic"
		// Устаревшие поля не должны обходить профиль и план.
		req.TitlePredicates = []string{"  Чужой  "}
		req.TitleSupersetProven = false
		got, err := verificationTitleRepo(p).VerifyStrict(t.Context(), req)
		if err != nil || got.Coverage != ports.StrictCoverageComplete {
			t.Fatalf("result = %+v, %v", got, err)
		}
		if got.Mode != ports.StrictVerificationDayAndTitle || got.Stage != ports.StrictStageDiagnostic {
			t.Fatalf("mode/stage = %s/%s", got.Mode, got.Stage)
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
		if strings.Contains(string(calls[0].Body), "%title") {
			t.Fatalf("branch A must not filter title: %s", calls[0].Body)
		}
		wantTitleFilter := map[string]any{
			"0": map[string]any{
				"logic": "OR",
				"0":     map[string]any{"%title": "петров"},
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
		events := searchLogRecords(t, logs.Bytes(), "INFO")
		if len(events) != 1 || events[0]["mode"] != "day_and_title" || events[0]["stage"] != "diagnostic" || events[0]["predicates_count"] != float64(1) {
			t.Fatalf("telemetry = %v", events)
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
	keys := strings.Fields("time level msg purpose mode stage rule_version predicate_version predicates_count branch_a_pages branch_a_records branch_b_pages branch_b_records coverage reason classification_reason pages_read records_examined unique_records duplicate_rows eligible_count competing_ambiguous_count duration_ms http_attempts http_failures error_category")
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
		"mode":                      "day_and_full",
		"stage":                     "initial",
		"rule_version":              float64(1),
		"predicate_version":         float64(1),
		"predicates_count":          float64(0),
		"branch_a_pages":            float64(1),
		"branch_a_records":          float64(1),
		"branch_b_pages":            float64(1),
		"branch_b_records":          float64(1),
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
		"Петров", "петров", "Иван", "2000-01-15", "912345678", "synthetic-webhook-marker", "example.invalid",
		"filter", "select", "order", "items", "%title", birthdayField, "crm.item.list",
	} {
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("telemetry leaks %q", secret)
		}
	}
}

func TestVerifyStrictPreflightTelemetry(t *testing.T) {
	site := verificationSite(15)
	for _, tc := range []struct{ purpose, want, wantStage string }{
		{"worker", "worker", "initial"},
		{"diagnostic", "diagnostic", "diagnostic"},
		{"private-purpose-marker", "unknown", "initial"},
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
			if len(record) != 26 {
				t.Fatalf("record shape = %v", record)
			}
			for key, want := range map[string]any{
				"msg": "bitrix24: strict verification measurement", "purpose": tc.want,
				"mode": "", "stage": tc.wantStage, "rule_version": float64(1), "predicate_version": float64(1),
				"predicates_count": float64(0), "branch_a_pages": float64(0), "branch_a_records": float64(0),
				"branch_b_pages": float64(0), "branch_b_records": float64(0),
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

func TestVerifyStrictTitlePlanIgnoresLegacyFields(t *testing.T) {
	site := verificationSite(15)
	captureVerificationLogs(t)
	p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(nil))
	repo := verificationTitleRepo(p)
	repo.policy.verificationPredicateLimit = 1
	req := verificationTitleRequest(site)
	req.TitlePredicates = []string{" ", "Чужой", "Чужой"}
	req.TitleSupersetProven = true
	got, err := repo.VerifyStrict(t.Context(), req)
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
			"0":     map[string]any{"%title": "петров"},
		},
	}
	if !reflect.DeepEqual(calls[1].Params["filter"], wantFilter) {
		t.Fatalf("title filter = %#v", calls[1].Params["filter"])
	}
	if got.PredicatesCount != 1 || got.BranchAPages != 1 || got.BranchBPages != 1 || got.BranchARecords != 0 || got.BranchBRecords != 0 {
		t.Fatalf("result counters = %+v", got)
	}
}

func TestBuildStrictTitlePredicatesProof(t *testing.T) {
	profileWith := func(sem ports.StrictTitleFilterSemantics, classes ...ports.StrictCharacterClass) ports.StrictVerificationProfile {
		profile := verificationProfile()
		profile.FilterSemantics = &sem
		if len(classes) > 0 {
			profile.CharacterClasses = classes
		}
		return profile
	}
	baseSem := func() ports.StrictTitleFilterSemantics {
		return ports.StrictTitleFilterSemantics{
			Substring: true, OrLogic: true, CaseInsensitive: true,
			UnicodeNormalized: true, YoEquivalent: true, HyphenLiteral: true,
		}
	}
	cases := []struct {
		name       string
		surname    string
		sem        ports.StrictTitleFilterSemantics
		classes    []ports.StrictCharacterClass
		limit      int
		want       []string
		wantReason ports.StrictVerificationReason
	}{
		{"exact normalized surname", "петров", baseSem(), nil, 16, []string{"петров"}, ""},
		{"case insensitive unproven", "петров", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.CaseInsensitive = false
			return sem
		}(), nil, 16, nil, ports.StrictReasonTitleFilterUnverified},
		{"unicode normalized uses full surname with й", "зайцев", baseSem(), nil, 16, []string{"зайцев"}, ""},
		{"unicode unconfirmed excludes e and yo for семин", "семин", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.UnicodeNormalized = false
			sem.YoEquivalent = false
			return sem
		}(), []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic}, 16, []string{"мин"}, ""},
		{"unicode unconfirmed зайцев has no safe fragment", "зайцев", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.UnicodeNormalized = false
			return sem
		}(), []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic}, 16, nil, ports.StrictReasonTitleFilterUnverified},
		{"unicode nfc class alone is not normalization proof", "зайцев", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.UnicodeNormalized = false
			return sem
		}(), []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic, ports.StrictCharacterClassUnicodeNFC}, 16, nil, ports.StrictReasonTitleFilterUnverified},
		{"unicode nfc class alone still uses safe fragment", "семин", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.UnicodeNormalized = false
			sem.YoEquivalent = false
			return sem
		}(), []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic, ports.StrictCharacterClassUnicodeNFC}, 16, []string{"мин"}, ""},
		{"unicode full stable short surname allowed", "ли", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.UnicodeNormalized = false
			return sem
		}(), []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic}, 16, []string{"ли"}, ""},
		{"unicode full stable long surname allowed", "захаров", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.UnicodeNormalized = false
			return sem
		}(), []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic}, 16, []string{"захаров"}, ""},
		{"unicode fragment too short", "зай", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.UnicodeNormalized = false
			return sem
		}(), []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic}, 16, nil, ports.StrictReasonTitleFilterUnverified},
		{"hyphen literal full surname", "орлов-смирнов", baseSem(), nil, 16, []string{"орлов-смирнов"}, ""},
		{"hyphen non literal uses longest component", "орлов-смирнов", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.HyphenLiteral = false
			return sem
		}(), nil, 16, []string{"смирнов"}, ""},
		{"hyphen non literal tie uses first component", "петров-иванов", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.HyphenLiteral = false
			return sem
		}(), nil, 16, []string{"петров"}, ""},
		{"hyphen non literal component too short", "ли-ли", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.HyphenLiteral = false
			return sem
		}(), nil, 16, nil, ports.StrictReasonTitleFilterUnverified},
		{"hyphen non literal component falls back to safe fragment", "орлов-королев", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.HyphenLiteral = false
			sem.UnicodeNormalized = false
			return sem
		}(), []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic}, 16, []string{"корол"}, ""},
		{"hyphen non literal unsafe longest component rejected", "орлов-зайцев", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.HyphenLiteral = false
			sem.UnicodeNormalized = false
			return sem
		}(), []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic}, 16, nil, ports.StrictReasonTitleFilterUnverified},
		{"yo variants enumerated", "семенов", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.YoEquivalent = false
			return sem
		}(), nil, 16, []string{"семенов", "сёменов", "семёнов", "сёмёнов"}, ""},
		{"yo equivalent single predicate", "семенов", baseSem(), nil, 16, []string{"семенов"}, ""},
		{"structure trailing hyphen unsupported", "петров-", baseSem(), nil, 16, nil, ports.StrictReasonUnsupported},
		{"structure leading hyphen unsupported", "-петров", baseSem(), nil, 16, nil, ports.StrictReasonUnsupported},
		{"structure double hyphen unsupported", "петров--сидоров", baseSem(), nil, 16, nil, ports.StrictReasonUnsupported},
		{"structure space unsupported", "петров сидоров", baseSem(), nil, 16, nil, ports.StrictReasonUnsupported},
		{"structure uppercase unsupported", "Петров", baseSem(), nil, 16, nil, ports.StrictReasonUnsupported},
		{"structure digit unsupported", "петров1", baseSem(), nil, 16, nil, ports.StrictReasonUnsupported},
		{"structure mixed script unsupported", "петровa", baseSem(), nil, 16, nil, ports.StrictReasonUnsupported},
		{"structure empty unsupported", "", baseSem(), nil, 16, nil, ports.StrictReasonUnsupported},
		{"structure percent unsupported", "пет%ров", baseSem(), nil, 16, nil, ports.StrictReasonUnsupported},
		{"limit exceeded unsupported", "еееее", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.YoEquivalent = false
			return sem
		}(), nil, 16, nil, ports.StrictReasonUnsupported},
		{"limit 16 allows 16", "ееее", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.YoEquivalent = false
			return sem
		}(), nil, 16, nil, ""},
		{"technical limit 128 allows 128", "еееееее", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.YoEquivalent = false
			return sem
		}(), nil, 128, nil, ""},
		{"technical limit 128 rejects 256", "ееееееее", func() ports.StrictTitleFilterSemantics {
			sem := baseSem()
			sem.YoEquivalent = false
			return sem
		}(), nil, 200, nil, ports.StrictReasonUnsupported},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			profile := profileWith(tc.sem, tc.classes...)
			got, reason := buildStrictTitlePredicates(tc.surname, profile, tc.limit)
			if reason != tc.wantReason {
				t.Fatalf("reason = %q, want %q (predicates=%v)", reason, tc.wantReason, got)
			}
			if tc.wantReason != "" {
				if len(got) != 0 {
					t.Fatalf("predicates on failure = %v", got)
				}
				return
			}
			if tc.want != nil && !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("predicates = %v, want %v", got, tc.want)
			}
			if tc.want == nil {
				wantLen := 16
				if tc.name == "technical limit 128 allows 128" {
					wantLen = 128
				}
				if len(got) != wantLen {
					t.Fatalf("predicates len = %d, want %d", len(got), wantLen)
				}
			}
			for _, predicate := range got {
				if predicate == "" || strings.Contains(predicate, "%") {
					t.Fatalf("invalid predicate value %q", predicate)
				}
			}
		})
	}
}

func TestUnconfirmedUnicodePredicatesPreservedAcrossNormalization(t *testing.T) {
	profile := verificationProfile()
	profile.FilterSemantics = &ports.StrictTitleFilterSemantics{
		Substring: true, OrLogic: true, CaseInsensitive: true,
		UnicodeNormalized: false, YoEquivalent: false, HyphenLiteral: true,
	}
	profile.CharacterClasses = []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic}
	predicates, reason := buildStrictTitlePredicates("семин", profile, 16)
	if reason != ports.StrictReasonNone || !reflect.DeepEqual(predicates, []string{"мин"}) {
		t.Fatalf("predicates = %v, reason = %s", predicates, reason)
	}
	views := []string{
		norm.NFC.String("семин"),
		norm.NFD.String("семин"),
		norm.NFC.String("сёмин"),
		norm.NFD.String("сёмин"),
	}
	for _, predicate := range predicates {
		if !norm.NFC.IsNormalString(predicate) {
			t.Fatalf("predicate %q is not NFC", predicate)
		}
		if strings.ContainsAny(predicate, "еёй") {
			t.Fatalf("predicate %q contains unstable or e/yo rune", predicate)
		}
		for _, view := range views {
			if !strings.Contains(view, predicate) {
				t.Fatalf("predicate %q not preserved in %q", predicate, view)
			}
		}
	}
}

func titleFilterPredicates(t *testing.T, filter any) []string {
	t.Helper()
	outer, ok := filter.(map[string]any)
	if !ok {
		t.Fatalf("filter = %#v", filter)
	}
	or, ok := outer["0"].(map[string]any)
	if !ok || or["logic"] != "OR" {
		t.Fatalf("or group = %#v", outer)
	}
	values := make([]string, 0, len(or)-1)
	for i := 0; i < len(or)-1; i++ {
		item, ok := or[strconv.Itoa(i)].(map[string]any)
		if !ok {
			t.Fatalf("or item %d = %#v", i, or[strconv.Itoa(i)])
		}
		value, ok := item["%title"].(string)
		if !ok || value == "" || strings.Contains(value, "%") {
			t.Fatalf("or item %d value = %#v", i, item)
		}
		values = append(values, value)
	}
	return values
}

func TestVerifyStrictTitlePredicatesYooVariants(t *testing.T) {
	for _, tc := range []struct {
		name    string
		yoEqual bool
		want    []string
	}{
		{"enumerates e and yo", false, []string{"семенов", "сёменов", "семёнов", "сёмёнов"}},
		{"yo equivalent single", true, []string{"семенов"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			site := verificationSiteWithName("Иван Семенов", 15)
			p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(nil))
			req := verificationTitleRequest(site)
			sem := *req.Profile.FilterSemantics
			sem.YoEquivalent = tc.yoEqual
			req.Profile.FilterSemantics = &sem
			got, err := verificationTitleRepo(p).VerifyStrict(t.Context(), req)
			if err != nil || got.Coverage != ports.StrictCoverageComplete {
				t.Fatalf("result = %+v, %v", got, err)
			}
			calls := p.CallsTo(itemList)
			if len(calls) != 2 {
				t.Fatalf("calls = %d", len(calls))
			}
			if values := titleFilterPredicates(t, calls[1].Params["filter"]); !reflect.DeepEqual(values, tc.want) {
				t.Fatalf("predicates = %v, want %v", values, tc.want)
			}
			if got.PredicatesCount != len(tc.want) || got.BranchBPages != 1 || got.BranchAPages != 1 {
				t.Fatalf("result counters = %+v", got)
			}
		})
	}
}

func TestVerifyStrictTitlePredicatesFragmentFilter(t *testing.T) {
	site := verificationSiteWithName("Иван Семин", 15)
	p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(nil))
	req := verificationTitleRequest(site)
	req.Profile.CharacterClasses = []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic, ports.StrictCharacterClassYo}
	sem := *req.Profile.FilterSemantics
	sem.UnicodeNormalized = false
	sem.YoEquivalent = false
	req.Profile.FilterSemantics = &sem
	got, err := verificationTitleRepo(p).VerifyStrict(t.Context(), req)
	if err != nil || got.Coverage != ports.StrictCoverageComplete {
		t.Fatalf("result = %+v, %v", got, err)
	}
	calls := p.CallsTo(itemList)
	if len(calls) != 2 {
		t.Fatalf("calls = %d", len(calls))
	}
	if values := titleFilterPredicates(t, calls[1].Params["filter"]); !reflect.DeepEqual(values, []string{"мин"}) {
		t.Fatalf("predicates = %v", values)
	}
}

func TestVerifyStrictTitlePredicatesAdapterLimits(t *testing.T) {
	t.Run("default limit 16 allowed without truncation", func(t *testing.T) {
		site := verificationSiteWithName("Иван Ееее", 15)
		p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(nil))
		req := verificationTitleRequest(site)
		sem := *req.Profile.FilterSemantics
		sem.YoEquivalent = false
		req.Profile.FilterSemantics = &sem
		got, err := verificationTitleRepo(p).VerifyStrict(t.Context(), req)
		if err != nil || got.Coverage != ports.StrictCoverageComplete {
			t.Fatalf("result = %+v, %v", got, err)
		}
		calls := p.CallsTo(itemList)
		if values := titleFilterPredicates(t, calls[1].Params["filter"]); len(values) != 16 {
			t.Fatalf("predicates len = %d, want 16: %v", len(values), values)
		}
		if got.PredicatesCount != 16 {
			t.Fatalf("predicates count = %d", got.PredicatesCount)
		}
	})
	t.Run("default limit 16 rejects 32 without IO", func(t *testing.T) {
		site := verificationSiteWithName("Иван Еееее", 15)
		p := b24test.NewPortal(t)
		req := verificationTitleRequest(site)
		sem := *req.Profile.FilterSemantics
		sem.YoEquivalent = false
		req.Profile.FilterSemantics = &sem
		got, err := verificationTitleRepo(p).VerifyStrict(t.Context(), req)
		if err != nil || got.Coverage != ports.StrictCoverageUnknown || got.Reason != ports.StrictReasonUnsupported {
			t.Fatalf("result = %+v, %v", got, err)
		}
		if len(p.Calls()) != 0 {
			t.Fatalf("preflight calls = %d", len(p.Calls()))
		}
	})
	t.Run("configured limit above technical 128 is clamped", func(t *testing.T) {
		site := verificationSiteWithName("Иван Еееееее", 15)
		p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(nil))
		repo := verificationTitleRepo(p)
		repo.policy.verificationPredicateLimit = 200
		req := verificationTitleRequest(site)
		sem := *req.Profile.FilterSemantics
		sem.YoEquivalent = false
		req.Profile.FilterSemantics = &sem
		got, err := repo.VerifyStrict(t.Context(), req)
		if err != nil || got.Coverage != ports.StrictCoverageComplete {
			t.Fatalf("result = %+v, %v", got, err)
		}
		calls := p.CallsTo(itemList)
		if values := titleFilterPredicates(t, calls[1].Params["filter"]); len(values) != 128 {
			t.Fatalf("predicates len = %d, want 128", len(values))
		}
	})
	t.Run("technical 128 rejects 256 without IO", func(t *testing.T) {
		site := verificationSiteWithName("Иван Ееееееее", 15)
		p := b24test.NewPortal(t)
		repo := verificationTitleRepo(p)
		repo.policy.verificationPredicateLimit = 200
		req := verificationTitleRequest(site)
		sem := *req.Profile.FilterSemantics
		sem.YoEquivalent = false
		req.Profile.FilterSemantics = &sem
		got, err := repo.VerifyStrict(t.Context(), req)
		if err != nil || got.Coverage != ports.StrictCoverageUnknown || got.Reason != ports.StrictReasonUnsupported {
			t.Fatalf("result = %+v, %v", got, err)
		}
		if len(p.Calls()) != 0 {
			t.Fatalf("preflight calls = %d", len(p.Calls()))
		}
	})
}

func TestVerifyStrictDayAndTitleModeStage(t *testing.T) {
	site := verificationSite(15)
	for _, tc := range []struct {
		name      string
		stage     ports.StrictVerificationStage
		purpose   string
		wantMode  ports.StrictVerificationMode
		wantStage ports.StrictVerificationStage
	}{
		{"initial worker", ports.StrictStageInitial, "worker", ports.StrictVerificationDayAndTitle, ports.StrictStageInitial},
		{"final worker", ports.StrictStageFinal, "worker", ports.StrictVerificationDayAndTitle, ports.StrictStageFinal},
		{"diagnostic", ports.StrictStageDiagnostic, "diagnostic", ports.StrictVerificationDayAndTitle, ports.StrictStageDiagnostic},
		{"empty stage worker defaults initial", "", "worker", ports.StrictVerificationDayAndTitle, ports.StrictStageInitial},
		{"empty stage diagnostic defaults diagnostic", "", "diagnostic", ports.StrictVerificationDayAndTitle, ports.StrictStageDiagnostic},
		{"invalid stage diagnostic safe", "unexpected", "diagnostic", ports.StrictVerificationDayAndTitle, ports.StrictStageDiagnostic},
	} {
		t.Run(tc.name, func(t *testing.T) {
			captureVerificationLogs(t)
			p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(nil))
			req := verificationTitleRequest(site)
			req.Stage = tc.stage
			req.Purpose = tc.purpose
			got, err := verificationTitleRepo(p).VerifyStrict(t.Context(), req)
			if err != nil || got.Coverage != ports.StrictCoverageComplete {
				t.Fatalf("result = %+v, %v", got, err)
			}
			if got.Mode != tc.wantMode || got.Stage != tc.wantStage {
				t.Fatalf("mode/stage = %s/%s, want %s/%s", got.Mode, got.Stage, tc.wantMode, tc.wantStage)
			}
		})
	}
	t.Run("invalid mode safe value", func(t *testing.T) {
		captureVerificationLogs(t)
		p := b24test.NewPortal(t)
		got, err := fakeRepo(p).VerifyStrict(t.Context(), ports.CRMStrictVerificationRequest{Site: site, Mode: "unexpected", Stage: ports.StrictStageFinal})
		if err != nil || got.Coverage != ports.StrictCoverageUnknown || got.Reason != ports.StrictReasonUnsupported {
			t.Fatalf("result = %+v, %v", got, err)
		}
		if got.Mode != ports.StrictVerificationUnverified || got.Stage != ports.StrictStageFinal {
			t.Fatalf("mode/stage = %s/%s", got.Mode, got.Stage)
		}
	})
}

func TestVerifyStrictDayAndTitleBudgetTwentyPages(t *testing.T) {
	makeReplies := func(lastNext bool) [][]byte {
		replies := make([][]byte, 0, 20)
		replies = append(replies, listPage(nil))
		for i := 1; i <= 19; i++ {
			var next *int
			if i < 19 || lastNext {
				next = b24test.Ptr(i * 50)
			}
			replies = append(replies, listPage(next, verificationCard(i+1, "Сидоров Пётр", "2000-01-16")))
		}
		return replies
	}
	t.Run("exact 20 pages without next completes", func(t *testing.T) {
		captureVerificationLogs(t)
		p := b24test.NewPortal(t).On(itemList, makeReplies(false)...)
		got, err := verificationTitleRepo(p).VerifyStrict(t.Context(), verificationTitleRequest(verificationSite(15)))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageComplete || got.Reason != ports.StrictReasonNone {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
		if got.PagesRead != 20 || got.BranchAPages != 1 || got.BranchBPages != 19 || len(p.CallsTo(itemList)) != 20 {
			t.Fatalf("result = %+v calls=%d", got, len(p.CallsTo(itemList)))
		}
	})
	t.Run("20 pages with next is page budget exhausted", func(t *testing.T) {
		captureVerificationLogs(t)
		p := b24test.NewPortal(t).On(itemList, makeReplies(true)...)
		got, err := verificationTitleRepo(p).VerifyStrict(t.Context(), verificationTitleRequest(verificationSite(15)))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonPageBudgetExhausted {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
		if got.PagesRead != 20 || got.BranchAPages != 1 || got.BranchBPages != 19 || len(p.CallsTo(itemList)) != 20 {
			t.Fatalf("result = %+v calls=%d", got, len(p.CallsTo(itemList)))
		}
	})
	t.Run("branch A exhausts budget before branch B", func(t *testing.T) {
		captureVerificationLogs(t)
		p := b24test.NewPortal(t).On(itemList, listPage(nil))
		repo := verificationTitleRepo(p)
		repo.policy.verificationMaxPages = 1
		got, err := repo.VerifyStrict(t.Context(), verificationTitleRequest(verificationSite(15)))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonPageBudgetExhausted {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
		if got.BranchAPages != 1 || got.BranchBPages != 0 || len(p.CallsTo(itemList)) != 1 {
			t.Fatalf("result = %+v calls=%d", got, len(p.CallsTo(itemList)))
		}
	})
}

func TestVerifyStrictDayAndTitleDedupAndConflict(t *testing.T) {
	site := verificationSite(15)
	t.Run("identical ID across branches is deduplicated", func(t *testing.T) {
		row := verificationCard(10, "Сидоров Пётр", "2000-01-16")
		p := b24test.NewPortal(t).On(itemList, listPage(nil, row), listPage(nil, row))
		got, err := verificationTitleRepo(p).VerifyStrict(t.Context(), verificationTitleRequest(site))
		if err != nil || got.Coverage != ports.StrictCoverageComplete {
			t.Fatalf("result = %+v, %v", got, err)
		}
		if got.BranchARecords != 1 || got.BranchBRecords != 1 || got.DuplicateRows != 1 || got.UniqueRecords != 1 {
			t.Fatalf("result = %+v", got)
		}
	})
	t.Run("conflicting values for same ID across branches", func(t *testing.T) {
		p := b24test.NewPortal(t).On(itemList,
			listPage(nil, verificationCard(10, "Сидоров Пётр", "2000-01-16")),
			listPage(nil, verificationCard(10, "Сидоров Пётр", "2000-01-17")),
		)
		got, err := verificationTitleRepo(p).VerifyStrict(t.Context(), verificationTitleRequest(site))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonPaginationIntegrity {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
		if got.UniqueCRMID != "" || got.BranchAPages != 1 || got.BranchBPages != 1 {
			t.Fatalf("result = %+v", got)
		}
	})
	t.Run("null and invalid birthday in branch B", func(t *testing.T) {
		eligible := verificationCard(1, "Петров Иван", "2000-01-15")
		p := b24test.NewPortal(t).On(itemList,
			listPage(nil, eligible),
			listPage(nil,
				eligible,
				verificationCard(2, "Петров Иван", nil),
				verificationCard(3, "Петров Иван", ""),
				verificationCard(4, "Петров Иван", "2023-02-29"),
				verificationCard(5, "Петров Иван", "garbage"),
				verificationCard(6, "Петров Иван", 42),
			),
		)
		got, err := verificationTitleRepo(p).VerifyStrict(t.Context(), verificationTitleRequest(site))
		if err != nil || got.Coverage != ports.StrictCoverageComplete {
			t.Fatalf("result = %+v, %v", got, err)
		}
		if got.Summary.EligibleCount != 1 || got.Summary.CompetingCount != 5 || got.Summary.Admitted {
			t.Fatalf("summary = %+v", got.Summary)
		}
		if got.UniqueCRMID != "1" || len(got.EligibleIDs) != 1 || got.EligibleIDs[0] != "1" {
			t.Fatalf("eligible = %+v", got)
		}
	})
	t.Run("missing field in branch B is not visible", func(t *testing.T) {
		row := verificationCard(9, "Петров Иван", "2000-01-15")
		delete(row, titleField)
		p := b24test.NewPortal(t).On(itemList, listPage(nil), listPage(nil, row))
		got, err := verificationTitleRepo(p).VerifyStrict(t.Context(), verificationTitleRequest(site))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageUnknown || got.Reason != ports.StrictReasonFieldNotVisible {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
	})
}

func verificationRetryRepo(t *testing.T, webhook string, transport http.RoundTripper, retry b24.RetryConfig) *Repo {
	t.Helper()
	httpClient := &http.Client{
		Transport: paginationIntegrityTransport{base: searchStatsTransport{base: transport}},
		Timeout:   3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return withVerificationNow(NewWithClient(b24.NewClient(webhook, b24.WithHTTPClient(httpClient), b24.WithRetry(retry))))
}

func TestVerifyStrictHTTPAttemptsIncludeSDKRetries(t *testing.T) {
	logs := captureVerificationLogs(t)
	const webhook = "https://example.invalid/rest/1/synthetic-webhook-marker/"
	var calls int
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		calls++
		if calls == 1 {
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(string(b24test.ErrorBody("QUERY_LIMIT_EXCEEDED", "private-body-marker"))))}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil)))}, nil
	})
	repo := verificationRetryRepo(t, webhook, transport, b24.RetryConfig{MaxAttempts: 2, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond})
	got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15)))
	if err != nil {
		t.Fatal(err)
	}
	if got.Coverage != ports.StrictCoverageComplete || calls != 3 || got.PagesRead != 2 {
		t.Fatalf("result = %+v calls=%d", got, calls)
	}
	if got.HTTPAttempts != 3 || got.HTTPFailures != 1 {
		t.Fatalf("http counters = %d/%d, want 3/1", got.HTTPAttempts, got.HTTPFailures)
	}
	events := searchLogRecords(t, logs.Bytes(), "INFO")
	if len(events) != 1 || events[0]["http_attempts"] != float64(3) || events[0]["http_failures"] != float64(1) {
		t.Fatalf("events = %v", events)
	}
	if strings.Contains(logs.String(), "private-body-marker") {
		t.Fatal("telemetry leaks response body")
	}
}

func TestVerifyStrictHTTPAttemptLimitExhaustedIsTemporary(t *testing.T) {
	logs := captureVerificationLogs(t)
	const webhook = "https://example.invalid/rest/1/synthetic-webhook-marker/"
	var calls int
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		calls++
		return &http.Response{StatusCode: http.StatusServiceUnavailable, Body: io.NopCloser(strings.NewReader(string(b24test.ErrorBody("QUERY_LIMIT_EXCEEDED", "private-body-marker"))))}, nil
	})
	repo := verificationRetryRepo(t, webhook, transport, b24.RetryConfig{MaxAttempts: 5, BaseDelay: time.Millisecond, MaxDelay: time.Millisecond})
	repo.policy.verificationMaxHTTPAttempts = 3
	got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15)))
	if err != nil {
		t.Fatal(err)
	}
	if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonReadFailed {
		t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
	}
	if calls != 3 || got.HTTPAttempts != 3 || got.HTTPFailures != 3 {
		t.Fatalf("calls=%d attempts=%d failures=%d", calls, got.HTTPAttempts, got.HTTPFailures)
	}
	if got.UniqueCRMID != "" {
		t.Fatalf("unique = %q", got.UniqueCRMID)
	}
	events := searchLogRecords(t, logs.Bytes(), "INFO")
	if len(events) != 1 || events[0]["reason"] != "read_failed" || events[0]["error_category"] != "other" {
		t.Fatalf("events = %v", events)
	}
	if _, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15))); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyStrictDayAndTitlePageBoundary(t *testing.T) {
	captureVerificationLogs(t)
	site := verificationSite(15)
	page1 := make([]map[string]any, 0, 50)
	for i := 1; i <= 50; i++ {
		page1 = append(page1, verificationCard(i, "Сидоров Пётр", "2000-01-16"))
	}
	page2 := verificationCard(51, "Петров Иван", "2000-01-15")
	p := b24test.NewPortal(t).On(itemList,
		listPage(nil),
		listPage(b24test.Ptr(50), page1...),
		listPage(nil, page2),
	)
	got, err := verificationTitleRepo(p).VerifyStrict(t.Context(), verificationTitleRequest(site))
	if err != nil {
		t.Fatal(err)
	}
	if got.Coverage != ports.StrictCoverageComplete || got.Reason != ports.StrictReasonNone {
		t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
	}
	if got.PagesRead != 3 || got.BranchAPages != 1 || got.BranchBPages != 2 ||
		got.BranchBRecords != 51 || got.UniqueRecords != 51 || got.UniqueCRMID != "51" {
		t.Fatalf("result = %+v", got)
	}
	if !reflect.DeepEqual(got.EligibleIDs, []string{"51"}) {
		t.Fatalf("eligible = %v", got.EligibleIDs)
	}
}

func TestActualSearchMarksInteractiveActivity(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		once.Do(func() { close(started) })
		<-release
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil)))}, nil
	})
	repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
	done := make(chan error, 1)
	go func() {
		_, err := repo.Search(t.Context(), "Петров", ports.CRMSearchOptions{Limit: 50, Origin: "manual_name"})
		done <- err
	}()
	<-started
	deadline := time.After(time.Second)
	for repo.interactiveWaitChannel() == nil {
		select {
		case <-deadline:
			t.Fatal("interactive search did not mark activity")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestVerifyStrictQuotaCooldown(t *testing.T) {
	logs := captureVerificationLogs(t)
	const webhook = "https://example.invalid/rest/1/synthetic-webhook-marker/"
	now := verificationFixedNow
	var calls int
	phase := "quota"
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		calls++
		if phase == "quota" {
			return &http.Response{StatusCode: http.StatusTooManyRequests, Body: io.NopCloser(strings.NewReader(string(b24test.ErrorBody("OPERATION_TIME_LIMIT", "private-body-marker"))))}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil)))}, nil
	})
	repo := verificationWireRepo(t, webhook, transport)
	repo.now = func() time.Time { return now }
	site := verificationSite(15)

	verifyQuota := func(wantRetry time.Duration, wantCalls int) {
		t.Helper()
		got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(site))
		if err != nil {
			t.Fatal(err)
		}
		if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonQuota {
			t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
		}
		if got.RetryAfter != wantRetry {
			t.Fatalf("retry after = %s, want %s", got.RetryAfter, wantRetry)
		}
		if calls != wantCalls {
			t.Fatalf("calls = %d, want %d", calls, wantCalls)
		}
	}

	verifyQuota(60*time.Second, 1)
	// Во время активного cooldown HTTP не выполняется.
	got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(site))
	if err != nil || got.Reason != ports.StrictReasonQuota || got.RetryAfter != 60*time.Second || calls != 1 {
		t.Fatalf("cooldown call = %+v, %v, calls=%d", got, err, calls)
	}
	now = now.Add(60 * time.Second)
	verifyQuota(120*time.Second, 2)
	now = now.Add(120 * time.Second)
	verifyQuota(240*time.Second, 3)
	now = now.Add(240 * time.Second)
	verifyQuota(300*time.Second, 4)
	now = now.Add(300 * time.Second)
	phase = "success"
	got, err = repo.VerifyStrict(t.Context(), verificationDayFullRequest(site))
	if err != nil || got.Coverage != ports.StrictCoverageComplete || calls != 6 {
		t.Fatalf("after cooldown = %+v, %v, calls=%d", got, err, calls)
	}
	phase = "quota"
	verifyQuota(60*time.Second, 7)

	events := searchLogRecords(t, logs.Bytes(), "INFO")
	if len(events) != 7 {
		t.Fatalf("events = %d", len(events))
	}
	if events[0]["reason"] != "quota" || events[0]["error_category"] != "quota" || events[0]["http_attempts"] != float64(1) || events[0]["http_failures"] != float64(1) {
		t.Fatalf("quota event = %v", events[0])
	}
	if events[1]["http_attempts"] != float64(0) {
		t.Fatalf("cooldown event must have zero HTTP attempts: %v", events[1])
	}
	if strings.Contains(logs.String(), "private-body-marker") || strings.Contains(logs.String(), "synthetic-webhook-marker") {
		t.Fatal("telemetry leaks private values")
	}
}

func TestVerifyStrictQuotaHonorsServerRetryAfter(t *testing.T) {
	captureVerificationLogs(t)
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     http.Header{"Retry-After": []string{"120"}},
			Body:       io.NopCloser(strings.NewReader(string(b24test.ErrorBody("OPERATION_TIME_LIMIT", "private-body-marker")))),
		}, nil
	})
	repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
	repo.now = func() time.Time { return verificationFixedNow }
	got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15)))
	if err != nil || got.Reason != ports.StrictReasonQuota || got.RetryAfter != 120*time.Second {
		t.Fatalf("result = %+v, %v", got, err)
	}
}

func TestVerifyStrictQuotaServerRetryAfterNotCapped(t *testing.T) {
	captureVerificationLogs(t)
	now := verificationFixedNow
	var calls int
	phase := "quota"
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		calls++
		if phase == "quota" {
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     http.Header{"Retry-After": []string{"600"}},
				Body:       io.NopCloser(strings.NewReader(string(b24test.ErrorBody("OPERATION_TIME_LIMIT", "private-body-marker")))),
			}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil)))}, nil
	})
	repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
	repo.now = func() time.Time { return now }
	site := verificationSite(15)

	got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(site))
	if err != nil || got.Reason != ports.StrictReasonQuota || got.RetryAfter != 600*time.Second || calls != 1 {
		t.Fatalf("first quota = %+v, %v, calls=%d", got, err, calls)
	}
	now = now.Add(599 * time.Second)
	got, err = repo.VerifyStrict(t.Context(), verificationDayFullRequest(site))
	if err != nil || got.Reason != ports.StrictReasonQuota || got.RetryAfter != time.Second || calls != 1 {
		t.Fatalf("during cooldown = %+v, %v, calls=%d", got, err, calls)
	}
	now = now.Add(time.Second)
	phase = "success"
	got, err = repo.VerifyStrict(t.Context(), verificationDayFullRequest(site))
	if err != nil || got.Coverage != ports.StrictCoverageComplete || calls != 3 {
		t.Fatalf("after 600s cooldown = %+v, %v, calls=%d", got, err, calls)
	}
}

func TestVerifyStrictQuotaServerRetryAfterHTTPDate(t *testing.T) {
	captureVerificationLogs(t)
	now := verificationFixedNow
	header := verificationFixedNow.Add(120 * time.Second).Format(http.TimeFormat)
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		return &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     http.Header{"Retry-After": []string{header}},
			Body:       io.NopCloser(strings.NewReader(string(b24test.ErrorBody("OPERATION_TIME_LIMIT", "private-body-marker")))),
		}, nil
	})
	repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
	repo.now = func() time.Time { return now }
	got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15)))
	if err != nil || got.Reason != ports.StrictReasonQuota || got.RetryAfter != 120*time.Second {
		t.Fatalf("result = %+v, %v", got, err)
	}
	if remaining := repo.cooldownRemaining(); remaining != 120*time.Second {
		t.Fatalf("cooldown remaining = %s, want 120s", remaining)
	}
}

func TestVerifyStrictQuotaInvalidOrPastRetryAfterFallsBackToBase(t *testing.T) {
	cases := []struct {
		name  string
		value string
		now   time.Time
	}{
		{"invalid", "not-a-date", verificationFixedNow},
		{"zero", "0", verificationFixedNow},
		{"negative", "-5", verificationFixedNow},
		{"past date", verificationFixedNow.Add(-time.Minute).Format(http.TimeFormat), verificationFixedNow},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			captureVerificationLogs(t)
			now := tc.now
			transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.Body != nil {
					req.Body.Close()
				}
				return &http.Response{
					StatusCode: http.StatusTooManyRequests,
					Header:     http.Header{"Retry-After": []string{tc.value}},
					Body:       io.NopCloser(strings.NewReader(string(b24test.ErrorBody("OPERATION_TIME_LIMIT", "private-body-marker")))),
				}, nil
			})
			repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
			repo.now = func() time.Time { return now }
			got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15)))
			if err != nil || got.Reason != ports.StrictReasonQuota || got.RetryAfter != 60*time.Second {
				t.Fatalf("result = %+v, %v", got, err)
			}
		})
	}
}

func TestActivateQuotaCooldownDoesNotLowerExistingDeadline(t *testing.T) {
	now := verificationFixedNow
	repo := NewWithClient(b24.NewClient("https://example.invalid/rest/1/synthetic/"))
	repo.now = func() time.Time { return now }
	if got := repo.activateQuotaCooldown(600 * time.Second); got != 600*time.Second {
		t.Fatalf("server cooldown = %s, want 600s", got)
	}
	if got := repo.activateQuotaCooldown(60 * time.Second); got != 600*time.Second {
		t.Fatalf("second cooldown = %s, want remaining 600s", got)
	}
	now = now.Add(100 * time.Second)
	if got := repo.activateQuotaCooldown(60 * time.Second); got != 500*time.Second {
		t.Fatalf("remaining cooldown = %s, want 500s", got)
	}
	if remaining := repo.cooldownRemaining(); remaining != 500*time.Second {
		t.Fatalf("cooldown remaining = %s, want 500s", remaining)
	}
}

func TestVerifyStrictProfileExpiresWhileWaitingForSemaphore(t *testing.T) {
	captureVerificationLogs(t)
	var mu sync.Mutex
	now := verificationFixedNow
	p := b24test.NewPortal(t)
	repo := verificationTitleRepo(p)
	repo.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	repo.policy.verificationTimeout = 2 * time.Second
	repo.verifySem <- struct{}{}
	done := make(chan struct {
		result ports.CRMStrictVerificationResult
		err    error
	}, 1)
	go func() {
		got, err := repo.VerifyStrict(t.Context(), verificationTitleRequest(verificationSite(15)))
		done <- struct {
			result ports.CRMStrictVerificationResult
			err    error
		}{got, err}
	}()
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	now = verificationFixedNow.Add(2 * time.Hour)
	mu.Unlock()
	<-repo.verifySem
	result := <-done
	if result.err != nil {
		t.Fatalf("unexpected error: %v", result.err)
	}
	if result.result.Coverage != ports.StrictCoverageUnknown || result.result.Reason != ports.StrictReasonUnsupported {
		t.Fatalf("result = %+v, want unknown/unsupported", result.result)
	}
	if len(p.Calls()) != 0 || result.result.HTTPAttempts != 0 {
		t.Fatalf("expired profile caused CRM I/O: calls=%d result=%+v", len(p.Calls()), result.result)
	}
}

func TestVerifyStrictProfileExpiresWhileWaitingInteractiveAdmission(t *testing.T) {
	captureVerificationLogs(t)
	var nowMu sync.Mutex
	now := verificationFixedNow
	var callsMu sync.Mutex
	calls := 0
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		callsMu.Lock()
		calls++
		callsMu.Unlock()
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil)))}, nil
	})
	repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
	repo.now = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	repo.policy.verificationTimeout = 2 * time.Second
	endInteractive := repo.beginInteractive()
	done := make(chan struct {
		result ports.CRMStrictVerificationResult
		err    error
	}, 1)
	go func() {
		got, err := repo.VerifyStrict(t.Context(), verificationTitleRequest(verificationSite(15)))
		done <- struct {
			result ports.CRMStrictVerificationResult
			err    error
		}{got, err}
	}()
	time.Sleep(30 * time.Millisecond)
	if active, inFlight, admissions := backgroundPageState(t, repo); active != 1 || inFlight != 0 || admissions != 0 {
		t.Fatalf("state before expiry = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
	}
	nowMu.Lock()
	now = verificationFixedNow.Add(2 * time.Hour)
	nowMu.Unlock()
	endInteractive()
	result := <-done
	if result.err != nil {
		t.Fatalf("unexpected error: %v", result.err)
	}
	if result.result.Coverage != ports.StrictCoverageUnknown || result.result.Reason != ports.StrictReasonUnsupported {
		t.Fatalf("result = %+v, want unknown/unsupported", result.result)
	}
	if result.result.Mode != ports.StrictVerificationDayAndTitle || result.result.Stage != ports.StrictStageInitial {
		t.Fatalf("mode/stage = %s/%s", result.result.Mode, result.result.Stage)
	}
	callsMu.Lock()
	gotCalls := calls
	callsMu.Unlock()
	if gotCalls != 0 || result.result.HTTPAttempts != 0 || result.result.PagesRead != 0 {
		t.Fatalf("expired profile caused page request: calls=%d result=%+v", gotCalls, result.result)
	}
	if active, inFlight, admissions := backgroundPageState(t, repo); active != 0 || inFlight != 0 || admissions != 1 {
		t.Fatalf("state after expiry = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
	}
}

func TestVerifyStrictProfileExpiresBeforeBranchB(t *testing.T) {
	captureVerificationLogs(t)
	var nowMu sync.Mutex
	now := verificationFixedNow
	var callsMu sync.Mutex
	calls := 0
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		callsMu.Lock()
		calls++
		current := calls
		callsMu.Unlock()
		if current == 1 {
			close(firstStarted)
			<-releaseFirst
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil)))}, nil
	})
	repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
	repo.now = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	repo.policy.verificationTimeout = 2 * time.Second
	done := make(chan struct {
		result ports.CRMStrictVerificationResult
		err    error
	}, 1)
	go func() {
		got, err := repo.VerifyStrict(t.Context(), verificationTitleRequest(verificationSite(15)))
		done <- struct {
			result ports.CRMStrictVerificationResult
			err    error
		}{got, err}
	}()
	<-firstStarted
	endInteractive := repo.beginInteractive()
	nowMu.Lock()
	now = verificationFixedNow.Add(2 * time.Hour)
	nowMu.Unlock()
	close(releaseFirst)
	deadline := time.Now().Add(time.Second)
	for {
		_, inFlight, _ := backgroundPageState(t, repo)
		if inFlight == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("branch A page was not released")
		}
		time.Sleep(time.Millisecond)
	}
	endInteractive()
	result := <-done
	if result.err != nil {
		t.Fatalf("unexpected error: %v", result.err)
	}
	if result.result.Coverage != ports.StrictCoverageUnknown || result.result.Reason != ports.StrictReasonUnsupported {
		t.Fatalf("result = %+v, want unknown/unsupported", result.result)
	}
	callsMu.Lock()
	gotCalls := calls
	callsMu.Unlock()
	if gotCalls != 1 || result.result.HTTPAttempts != 1 || result.result.PagesRead != 1 ||
		result.result.BranchAPages != 1 || result.result.BranchBPages != 0 {
		t.Fatalf("branch B request was sent: calls=%d result=%+v", gotCalls, result.result)
	}
	if active, inFlight, _ := backgroundPageState(t, repo); active != 0 || inFlight != 0 {
		t.Fatalf("state after expiry = active:%d inFlight:%d", active, inFlight)
	}
}

func TestVerifyStrictSemaphoreWaitTimeout(t *testing.T) {
	logs := captureVerificationLogs(t)
	p := b24test.NewPortal(t)
	repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("timeout in semaphore wait must not reach HTTP")
		return nil, nil
	}))
	repo.policy.verificationTimeout = 40 * time.Millisecond
	repo.verifySem <- struct{}{}
	started := time.Now()
	got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15)))
	elapsed := time.Since(started)
	<-repo.verifySem
	if err != nil {
		t.Fatalf("internal timeout must not return error: %v", err)
	}
	if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonTimeout {
		t.Fatalf("coverage/reason = %s/%s", got.Coverage, got.Reason)
	}
	if got.HTTPAttempts != 0 || len(p.Calls()) != 0 {
		t.Fatalf("timeout caused I/O: %+v", got)
	}
	if elapsed < 30*time.Millisecond || elapsed > time.Second {
		t.Fatalf("elapsed = %s, want bounded by verification timeout", elapsed)
	}
	events := searchLogRecords(t, logs.Bytes(), "INFO")
	if len(events) != 1 || events[0]["error_category"] != "timeout" || events[0]["reason"] != "timeout" {
		t.Fatalf("events = %v", events)
	}
}

func TestVerifyStrictWaitsForInteractiveSearch(t *testing.T) {
	captureVerificationLogs(t)
	var mu sync.Mutex
	var calls int
	var repo *Repo
	var endInteractive func()
	firstCalled := make(chan struct{})
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		mu.Lock()
		calls++
		current := calls
		mu.Unlock()
		if current == 1 {
			endInteractive = repo.beginInteractive()
			close(firstCalled)
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(b24test.Ptr(50), verificationCard(1, "Сидоров Пётр", "2000-01-16"))))}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil)))}, nil
	})
	repo = verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
	done := make(chan struct {
		result ports.CRMStrictVerificationResult
		err    error
	}, 1)
	go func() {
		got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15)))
		done <- struct {
			result ports.CRMStrictVerificationResult
			err    error
		}{got, err}
	}()
	<-firstCalled
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	callsDuringInteractive := calls
	mu.Unlock()
	if callsDuringInteractive != 1 {
		t.Fatalf("calls during interactive = %d, want 1", callsDuringInteractive)
	}
	endInteractive()
	result := <-done
	if result.err != nil || result.result.Coverage != ports.StrictCoverageComplete {
		t.Fatalf("result = %+v, %v", result.result, result.err)
	}
	mu.Lock()
	totalCalls := calls
	mu.Unlock()
	if totalCalls != 3 || result.result.BranchAPages != 2 || result.result.BranchBPages != 1 {
		t.Fatalf("calls=%d result=%+v", totalCalls, result.result)
	}
}

func TestVerifyStrictInteractiveWaitRespectsCancellation(t *testing.T) {
	captureVerificationLogs(t)
	var calls int
	var repo *Repo
	var endInteractive func()
	firstCalled := make(chan struct{})
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		calls++
		if calls == 1 {
			endInteractive = repo.beginInteractive()
			close(firstCalled)
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(b24test.Ptr(50), verificationCard(1, "Сидоров Пётр", "2000-01-16"))))}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil)))}, nil
	})
	repo = verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := repo.VerifyStrict(ctx, verificationDayFullRequest(verificationSite(15)))
		done <- err
	}()
	<-firstCalled
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("VerifyStrict did not return after cancellation")
	}
	endInteractive()
	if calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
	if active, inFlight, admissions := backgroundPageState(t, repo); active != 0 || inFlight != 0 || admissions != 1 {
		t.Fatalf("state after cancellation = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
	}
}

func TestBackgroundPageAdmissionReleasedOnAllExits(t *testing.T) {
	t.Run("transport error", func(t *testing.T) {
		captureVerificationLogs(t)
		repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Body != nil {
				req.Body.Close()
			}
			return &http.Response{StatusCode: http.StatusInternalServerError, Body: io.NopCloser(strings.NewReader("{}"))}, nil
		}))
		got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15)))
		if err != nil || got.Reason != ports.StrictReasonReadFailed {
			t.Fatalf("result = %+v, %v", got, err)
		}
		if active, inFlight, admissions := backgroundPageState(t, repo); active != 0 || inFlight != 0 || admissions != 1 {
			t.Fatalf("state = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
		}
	})
	t.Run("decode error", func(t *testing.T) {
		captureVerificationLogs(t)
		row := map[string]any{"id": 1}
		repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Body != nil {
				req.Body.Close()
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil, row)))}, nil
		}))
		got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15)))
		if err != nil || got.Reason != ports.StrictReasonFieldNotVisible {
			t.Fatalf("result = %+v, %v", got, err)
		}
		if active, inFlight, admissions := backgroundPageState(t, repo); active != 0 || inFlight != 0 || admissions != 1 {
			t.Fatalf("state = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
		}
	})
	t.Run("cancellation after admission", func(t *testing.T) {
		captureVerificationLogs(t)
		started := make(chan struct{})
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Body != nil {
				req.Body.Close()
			}
			close(started)
			<-req.Context().Done()
			return nil, req.Context().Err()
		})
		repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := repo.VerifyStrict(ctx, verificationDayFullRequest(verificationSite(15)))
			done <- err
		}()
		<-started
		if active, inFlight, admissions := backgroundPageState(t, repo); active != 0 || inFlight != 1 || admissions != 1 {
			t.Fatalf("state during blocked page = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v, want context.Canceled", err)
		}
		if active, inFlight, admissions := backgroundPageState(t, repo); active != 0 || inFlight != 0 || admissions != 1 {
			t.Fatalf("state after cancellation = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
		}
	})
	t.Run("internal timeout after admission", func(t *testing.T) {
		captureVerificationLogs(t)
		started := make(chan struct{})
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Body != nil {
				req.Body.Close()
			}
			close(started)
			<-req.Context().Done()
			return nil, req.Context().Err()
		})
		repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
		repo.policy.verificationTimeout = 40 * time.Millisecond
		got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15)))
		<-started
		if err != nil || got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonTimeout {
			t.Fatalf("result = %+v, %v", got, err)
		}
		if active, inFlight, admissions := backgroundPageState(t, repo); active != 0 || inFlight != 0 || admissions != 1 {
			t.Fatalf("state after timeout = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
		}
	})
	t.Run("successful pages release admission", func(t *testing.T) {
		captureVerificationLogs(t)
		repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if req.Body != nil {
				req.Body.Close()
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil)))}, nil
		}))
		got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15)))
		if err != nil || got.Coverage != ports.StrictCoverageComplete {
			t.Fatalf("result = %+v, %v", got, err)
		}
		if active, inFlight, admissions := backgroundPageState(t, repo); active != 0 || inFlight != 0 || admissions != 2 {
			t.Fatalf("state = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
		}
	})
}

func backgroundPageState(t *testing.T, repo *Repo) (active, inFlight int, admissions uint64) {
	t.Helper()
	repo.interactiveMutex.Lock()
	defer repo.interactiveMutex.Unlock()
	return repo.interactiveActive, repo.backgroundPagesInFlight, repo.backgroundAdmissions
}

func TestBackgroundPageAdmissionIsAtomic(t *testing.T) {
	repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("admission test must not perform HTTP")
		return nil, nil
	}))
	// При активном интерактиве допуск не фиксируется и возвращается ожидание.
	endInteractive := repo.beginInteractive()
	release, wait := repo.admitBackgroundPage()
	if release != nil || wait == nil {
		t.Fatalf("active interactive: release=%v wait=%v, want nil wait", release != nil, wait != nil)
	}
	if active, inFlight, admissions := backgroundPageState(t, repo); active != 1 || inFlight != 0 || admissions != 0 {
		t.Fatalf("state while waiting = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
	}
	waited := make(chan struct{})
	go func() {
		<-wait
		close(waited)
	}()
	endInteractive()
	select {
	case <-waited:
	case <-time.After(time.Second):
		t.Fatal("admission wait channel was not released")
	}

	// После допуска состояние явно показывает начатую страницу.
	release, wait = repo.admitBackgroundPage()
	if release == nil || wait != nil {
		t.Fatalf("inactive interactive: release=%v wait=%v, want admitted", release != nil, wait != nil)
	}
	if active, inFlight, admissions := backgroundPageState(t, repo); active != 0 || inFlight != 1 || admissions != 1 {
		t.Fatalf("state after admission = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
	}

	// Старт интерактива после допуска не прерывает уже начатую страницу.
	endSecond := repo.beginInteractive()
	if active, inFlight, admissions := backgroundPageState(t, repo); active != 1 || inFlight != 1 || admissions != 1 {
		t.Fatalf("state after interactive start = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
	}

	// Следующая страница при активном интерактиве ждёт и не фиксирует допуск.
	nextRelease, nextWait := repo.admitBackgroundPage()
	if nextRelease != nil || nextWait == nil {
		t.Fatalf("next page admission: release=%v wait=%v, want wait", nextRelease != nil, nextWait != nil)
	}
	if active, inFlight, admissions := backgroundPageState(t, repo); active != 1 || inFlight != 1 || admissions != 1 {
		t.Fatalf("state during next page wait = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
	}

	// Освобождение фиксируется и идемпотентно.
	release()
	release()
	if active, inFlight, admissions := backgroundPageState(t, repo); active != 1 || inFlight != 0 || admissions != 1 {
		t.Fatalf("state after release = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
	}
	endSecond()
	releaseNext, waitNext := repo.admitBackgroundPage()
	if releaseNext == nil || waitNext != nil {
		t.Fatalf("after interactive end: release=%v wait=%v, want admitted", releaseNext != nil, waitNext != nil)
	}
	if active, inFlight, admissions := backgroundPageState(t, repo); active != 0 || inFlight != 1 || admissions != 2 {
		t.Fatalf("state after second admission = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
	}
	releaseNext()
	if _, inFlight, _ := backgroundPageState(t, repo); inFlight != 0 {
		t.Fatalf("inFlight after second release = %d", inFlight)
	}
}

func TestVerifyStrictInteractiveActiveBeforeAdmissionWaits(t *testing.T) {
	captureVerificationLogs(t)
	started := make(chan struct{})
	var once sync.Once
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		once.Do(func() { close(started) })
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil)))}, nil
	})
	repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
	endInteractive := repo.beginInteractive()
	done := make(chan struct {
		result ports.CRMStrictVerificationResult
		err    error
	}, 1)
	go func() {
		got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15)))
		done <- struct {
			result ports.CRMStrictVerificationResult
			err    error
		}{got, err}
	}()
	if active, inFlight, admissions := backgroundPageState(t, repo); active != 1 || inFlight != 0 || admissions != 0 {
		t.Fatalf("state before admission = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
	}
	select {
	case <-started:
		t.Fatal("page started while interactive search is active")
	case <-time.After(50 * time.Millisecond):
	}
	endInteractive()
	// После завершения интерактива страница допускается асинхронно; переходное
	// состояние не проверяем, чтобы тест не зависел от планировщика.
	select {
	case result := <-done:
		if result.err != nil || result.result.Coverage != ports.StrictCoverageComplete {
			t.Fatalf("result = %+v, %v", result.result, result.err)
		}
	case <-time.After(time.Second):
		t.Fatal("VerifyStrict did not proceed after interactive search ended")
	}
	select {
	case <-started:
	default:
		t.Fatal("page was not admitted after interactive search ended")
	}
	if active, inFlight, admissions := backgroundPageState(t, repo); active != 0 || inFlight != 0 || admissions != 2 {
		t.Fatalf("state after completion = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
	}
}

func TestVerifyStrictAdmittedPageContinuesWhenInteractiveStarts(t *testing.T) {
	captureVerificationLogs(t)
	firstStarted := make(chan struct{})
	releaseFirst := make(chan struct{})
	secondStarted := make(chan struct{})
	var secondOnce sync.Once
	var mu sync.Mutex
	var calls int
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		mu.Lock()
		calls++
		current := calls
		mu.Unlock()
		if current == 1 {
			close(firstStarted)
			<-releaseFirst
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(b24test.Ptr(50), verificationCard(1, "Сидоров Пётр", "2000-01-16"))))}, nil
		}
		secondOnce.Do(func() { close(secondStarted) })
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil)))}, nil
	})
	repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
	done := make(chan struct {
		result ports.CRMStrictVerificationResult
		err    error
	}, 1)
	go func() {
		got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15)))
		done <- struct {
			result ports.CRMStrictVerificationResult
			err    error
		}{got, err}
	}()
	<-firstStarted
	if active, inFlight, admissions := backgroundPageState(t, repo); active != 0 || inFlight != 1 || admissions != 1 {
		t.Fatalf("state after page admission = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
	}
	endInteractive := repo.beginInteractive()
	if active, inFlight, admissions := backgroundPageState(t, repo); active != 1 || inFlight != 1 || admissions != 1 {
		t.Fatalf("state after interactive start = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
	}
	close(releaseFirst)
	// Текущая страница уже допущена до старта интерактива и не должна блокироваться.
	select {
	case <-done:
		t.Fatal("verification finished before next page admission")
	case <-secondStarted:
		t.Fatal("next page started while interactive search is active")
	case <-time.After(50 * time.Millisecond):
	}
	if active, inFlight, admissions := backgroundPageState(t, repo); active != 1 || inFlight != 0 || admissions != 1 {
		t.Fatalf("state after admitted page completion = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
	}
	endInteractive()
	select {
	case result := <-done:
		if result.err != nil || result.result.Coverage != ports.StrictCoverageComplete {
			t.Fatalf("result = %+v, %v", result.result, result.err)
		}
	case <-time.After(time.Second):
		t.Fatal("VerifyStrict did not proceed after interactive search ended")
	}
	mu.Lock()
	totalCalls := calls
	mu.Unlock()
	if totalCalls != 3 {
		t.Fatalf("calls = %d, want 3", totalCalls)
	}
	if active, inFlight, admissions := backgroundPageState(t, repo); active != 0 || inFlight != 0 || admissions != 3 {
		t.Fatalf("state after completion = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
	}
}

func TestVerifyStrictInteractiveWaitTimeout(t *testing.T) {
	captureVerificationLogs(t)
	repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("interactive wait timeout must not reach HTTP")
		return nil, nil
	}))
	repo.policy.verificationTimeout = 40 * time.Millisecond
	endInteractive := repo.beginInteractive()
	started := time.Now()
	got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15)))
	elapsed := time.Since(started)
	endInteractive()
	if err != nil {
		t.Fatalf("internal timeout must not return error: %v", err)
	}
	if got.Coverage != ports.StrictCoverageIncomplete || got.Reason != ports.StrictReasonTimeout || got.HTTPAttempts != 0 {
		t.Fatalf("result = %+v", got)
	}
	if elapsed < 30*time.Millisecond || elapsed > time.Second {
		t.Fatalf("elapsed = %s, want bounded by verification timeout", elapsed)
	}
	if active, inFlight, admissions := backgroundPageState(t, repo); active != 0 || inFlight != 0 || admissions != 0 {
		t.Fatalf("state = active:%d inFlight:%d admissions:%d", active, inFlight, admissions)
	}
}

func TestVerifyStrictSerializesHeavyPasses(t *testing.T) {
	captureVerificationLogs(t)
	var mu sync.Mutex
	var calls, active, maxActive int
	release := make(chan struct{})
	firstStarted := make(chan struct{})
	startedOnce := false
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		mu.Lock()
		calls++
		active++
		if active > maxActive {
			maxActive = active
		}
		first := !startedOnce
		startedOnce = true
		mu.Unlock()
		if first {
			close(firstStarted)
			<-release
		}
		mu.Lock()
		active--
		mu.Unlock()
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil)))}, nil
	})
	repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
	var wg sync.WaitGroup
	results := make(chan ports.CRMStrictVerificationResult, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15)))
			if err != nil {
				t.Errorf("VerifyStrict error: %v", err)
			}
			results <- got
		}()
	}
	<-firstStarted
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	callsWhileBlocked := calls
	mu.Unlock()
	if callsWhileBlocked != 1 {
		t.Fatalf("parallel HTTP calls = %d, want 1", callsWhileBlocked)
	}
	close(release)
	wg.Wait()
	close(results)
	for got := range results {
		if got.Coverage != ports.StrictCoverageComplete {
			t.Fatalf("result = %+v", got)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if calls != 4 || maxActive != 1 {
		t.Fatalf("calls=%d maxActive=%d, want 4/1", calls, maxActive)
	}
}

func TestVerifyStrictPagePause(t *testing.T) {
	captureVerificationLogs(t)
	var mu sync.Mutex
	var times []time.Time
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		mu.Lock()
		times = append(times, time.Now())
		call := len(times)
		mu.Unlock()
		if call == 1 {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(b24test.Ptr(50), verificationCard(1, "Сидоров Пётр", "2000-01-16"))))}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil)))}, nil
	})
	repo := verificationWireRepo(t, "https://example.invalid/rest/1/synthetic/", transport)
	repo.policy.verificationPagePause = 25 * time.Millisecond
	got, err := repo.VerifyStrict(t.Context(), verificationDayFullRequest(verificationSite(15)))
	if err != nil || got.Coverage != ports.StrictCoverageComplete {
		t.Fatalf("result = %+v, %v", got, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(times) < 2 || times[1].Sub(times[0]) < 25*time.Millisecond {
		t.Fatalf("page pause not respected: %v", times)
	}
}

func TestVerifyStrictTelemetryNoSensitiveValues(t *testing.T) {
	logs := captureVerificationLogs(t)
	const webhook = "https://example.invalid/rest/1/synthetic-webhook-marker/"
	site := verificationSiteWithName("Секретов Уникальнов", 15)
	const crmID = "777888999"
	row := verificationCard(crmID, "Уникальнов Секретов", "2000-01-15")
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Body != nil {
			req.Body.Close()
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(listPage(nil, row)))}, nil
	})
	repo := verificationWireRepo(t, webhook, transport)
	repo.now = func() time.Time { return verificationFixedNow }
	req := verificationTitleRequest(site)
	req.Stage = ports.StrictStageFinal
	got, err := repo.VerifyStrict(t.Context(), req)
	if err != nil || got.Coverage != ports.StrictCoverageComplete || got.UniqueCRMID != crmID {
		t.Fatalf("result = %+v, %v", got, err)
	}
	events := searchLogRecords(t, logs.Bytes(), "INFO")
	if len(events) != 1 {
		t.Fatalf("events = %d", len(events))
	}
	record := events[0]
	want := map[string]any{
		"mode": "day_and_title", "stage": "final", "rule_version": float64(1), "predicate_version": float64(1),
		"predicates_count": float64(1), "branch_a_pages": float64(1), "branch_a_records": float64(1),
		"branch_b_pages": float64(1), "branch_b_records": float64(1),
		"coverage": "complete", "eligible_count": float64(1), "http_attempts": float64(2),
	}
	for key, value := range want {
		if record[key] != value {
			t.Errorf("%s = %v, want %v", key, record[key], value)
		}
	}
	for _, secret := range []string{
		"Секретов", "секретов", "Уникальнов", "уникальнов", "2000-01-15", crmID,
		"synthetic-webhook-marker", "example.invalid", "%title", "filter", "select", "order",
		"items", birthdayField, "crm.item.list",
	} {
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("telemetry leaks %q: %s", secret, logs.String())
		}
	}
}
