package matcher

import (
	"reflect"
	"testing"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

func verificationTestDate(day int) *client.Date {
	return &client.Date{Year: 2000, Month: 1, Day: day}
}

func TestEvaluateStrictVerification(t *testing.T) {
	site := client.SiteClient{FullName: "Иван Петров", Birthday: verificationTestDate(15)}

	t.Run("eligible IDs sorted numerically without duplicates", func(t *testing.T) {
		cards := []client.CRMClient{
			{ID: "100", SourceFullName: "Петров Иван", Birthday: verificationTestDate(15)},
			{ID: "2", SourceFullName: "Петров Иван", Birthday: verificationTestDate(15)},
			{ID: "10", SourceFullName: "Петров Иван", Birthday: verificationTestDate(15)},
			{ID: "2", SourceFullName: "Петров Иван", Birthday: verificationTestDate(15)},
			{ID: "11", SourceFullName: "Петров Иван", Birthday: verificationTestDate(16)},
			{ID: "12", SourceFullName: "Петров Иван"},
			{ID: "13", SourceFullName: "Сидоров Пётр", Birthday: verificationTestDate(15)},
		}
		got := EvaluateStrictVerification(site, cards)
		wantIDs := []string{"2", "10", "100"}
		if !reflect.DeepEqual(got.EligibleIDs, wantIDs) {
			t.Fatalf("EligibleIDs = %v, want %v", got.EligibleIDs, wantIDs)
		}
		wantSummary := StrictSummary{
			EligibleCount:  4,
			CompetingCount: 1,
			Reason:         ReasonMultipleEligibleCandidates,
		}
		if got.Summary != wantSummary {
			t.Fatalf("Summary = %+v, want %+v", got.Summary, wantSummary)
		}
	})

	t.Run("single eligible admitted", func(t *testing.T) {
		cards := []client.CRMClient{
			{ID: "42", SourceFullName: "Петров Иван", Birthday: verificationTestDate(15)},
			{ID: "43", SourceFullName: "Петров Иван", Birthday: verificationTestDate(16)},
		}
		got := EvaluateStrictVerification(site, cards)
		if !reflect.DeepEqual(got.EligibleIDs, []string{"42"}) {
			t.Fatalf("EligibleIDs = %v", got.EligibleIDs)
		}
		if got.Summary != (StrictSummary{EligibleCount: 1, Admitted: true}) {
			t.Fatalf("Summary = %+v", got.Summary)
		}
	})

	t.Run("no eligible candidates", func(t *testing.T) {
		got := EvaluateStrictVerification(site, nil)
		if len(got.EligibleIDs) != 0 {
			t.Fatalf("EligibleIDs = %v", got.EligibleIDs)
		}
		if got.Summary != (StrictSummary{Reason: ReasonNoEligibleCandidate}) {
			t.Fatalf("Summary = %+v", got.Summary)
		}
	})

	t.Run("unusable site yields no eligible IDs", func(t *testing.T) {
		broken := client.SiteClient{FullName: "Иван Петров"}
		cards := []client.CRMClient{{ID: "42", SourceFullName: "Петров Иван", Birthday: verificationTestDate(15)}}
		got := EvaluateStrictVerification(broken, cards)
		if len(got.EligibleIDs) != 0 || got.Summary != (StrictSummary{Reason: ReasonSiteBirthdayMissing}) {
			t.Fatalf("evaluation = %+v", got)
		}
	})
}

func TestStrictSiteReason(t *testing.T) {
	tests := []struct {
		name string
		site client.SiteClient
		want StrictReason
	}{
		{name: "valid", site: client.SiteClient{FullName: "Иван Петров", Birthday: verificationTestDate(15)}, want: ""},
		{name: "birthday missing", site: client.SiteClient{FullName: "Иван Петров"}, want: ReasonSiteBirthdayMissing},
		{name: "birthday invalid", site: client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2000, Month: 2, Day: 30}}, want: ReasonSiteBirthdayInvalid},
		{name: "name missing", site: client.SiteClient{Birthday: verificationTestDate(15)}, want: ReasonSiteNameMissing},
		{name: "name nonstandard", site: client.SiteClient{FullName: "Иван", Birthday: verificationTestDate(15)}, want: ReasonSiteNameNonstandard},
		{name: "name mixed script", site: client.SiteClient{FullName: "Ив\u0061н Петров", Birthday: verificationTestDate(15)}, want: ReasonSiteMixedScript},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := StrictSiteReason(tt.site); got != tt.want {
				t.Fatalf("StrictSiteReason() = %q, want %q", got, tt.want)
			}
		})
	}
}
