package matcher

import (
	"testing"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

func TestStrictSiteSurname(t *testing.T) {
	tests := []struct {
		name       string
		site       client.SiteClient
		want       string
		wantReason StrictReason
		wantOK     bool
	}{
		{
			name:   "standard",
			site:   client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			want:   "петров",
			wantOK: true,
		},
		{
			name:   "extra spaces and case",
			site:   client.SiteClient{FullName: "  ИВАН   ПЕТРОВ  ", Birthday: strictTestDate(15)},
			want:   "петров",
			wantOK: true,
		},
		{
			name:   "yo normalization",
			site:   client.SiteClient{FullName: "Пётр Королёв", Birthday: strictTestDate(15)},
			want:   "королев",
			wantOK: true,
		},
		{
			name:   "nfd normalization",
			site:   client.SiteClient{FullName: "Иван Короле\u0308в", Birthday: strictTestDate(15)},
			want:   "королев",
			wantOK: true,
		},
		{
			name:   "hyphenated surname",
			site:   client.SiteClient{FullName: "Анна Петрова-Водкина", Birthday: strictTestDate(15)},
			want:   "петрова-водкина",
			wantOK: true,
		},
		{
			name:   "hyphenated given",
			site:   client.SiteClient{FullName: "Анна-Мария Иванова", Birthday: strictTestDate(15)},
			want:   "иванова",
			wantOK: true,
		},
		{
			name:   "birthday missing still parses name",
			site:   client.SiteClient{FullName: "Иван Петров"},
			want:   "петров",
			wantOK: true,
		},
		{
			name:   "birthday invalid still parses name",
			site:   client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2000, Month: 2, Day: 30}},
			want:   "петров",
			wantOK: true,
		},
		{
			name:       "name missing",
			site:       client.SiteClient{FullName: "   ", Birthday: strictTestDate(15)},
			wantReason: ReasonSiteNameMissing,
		},
		{
			name:       "one token",
			site:       client.SiteClient{FullName: "Иван", Birthday: strictTestDate(15)},
			wantReason: ReasonSiteNameNonstandard,
		},
		{
			name:       "three tokens",
			site:       client.SiteClient{FullName: "Иван Петров Сидорович", Birthday: strictTestDate(15)},
			wantReason: ReasonSiteNameNonstandard,
		},
		{
			name:       "punctuation",
			site:       client.SiteClient{FullName: "Иван Петров!", Birthday: strictTestDate(15)},
			wantReason: ReasonSiteNameNonstandard,
		},
		{
			name:       "mixed script",
			site:       client.SiteClient{FullName: "Иван П\u0065тров", Birthday: strictTestDate(15)},
			wantReason: ReasonSiteMixedScript,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, reason, ok := StrictSiteSurname(tt.site)
			if got != tt.want || reason != tt.wantReason || ok != tt.wantOK {
				t.Fatalf("StrictSiteSurname() = (%q, %q, %v), want (%q, %q, %v)", got, reason, ok, tt.want, tt.wantReason, tt.wantOK)
			}
			parsed, parseReason, parseOK := parseStrictSite(tt.site)
			if got != parsed.surname || reason != parseReason || ok != parseOK {
				t.Fatalf("StrictSiteSurname() diverges from parseStrictSite(): (%q, %q, %v) vs (%q, %q, %v)",
					got, reason, ok, parsed.surname, parseReason, parseOK)
			}
		})
	}
}

func TestStrictRuleVersionCompatible(t *testing.T) {
	if StrictRuleVersion != 1 {
		t.Fatalf("StrictRuleVersion = %d, want 1", StrictRuleVersion)
	}
	tests := []struct {
		version int
		want    bool
	}{
		{-1, false},
		{0, false},
		{1, true},
		{2, false},
		{99, false},
	}
	for _, tt := range tests {
		if got := StrictRuleVersionCompatible(tt.version); got != tt.want {
			t.Fatalf("StrictRuleVersionCompatible(%d) = %v, want %v", tt.version, got, tt.want)
		}
	}
}

func TestCompetingWithoutValidDateRequiresStrictNameAndSurname(t *testing.T) {
	tests := []struct {
		name string
		site client.SiteClient
		crm  client.CRMClient
		want StrictClassification
	}{
		{
			name: "yo surname and given missing date",
			site: client.SiteClient{FullName: "Пётр Королёв", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Королев Петр"},
			want: competing(ReasonCRMBirthdayMissing),
		},
		{
			name: "yo on crm side missing date",
			site: client.SiteClient{FullName: "Петр Королев", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Королёв Пётр"},
			want: competing(ReasonCRMBirthdayMissing),
		},
		{
			name: "case variants missing date",
			site: client.SiteClient{FullName: "иван петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "ПЕТРОВ ИВАН"},
			want: competing(ReasonCRMBirthdayMissing),
		},
		{
			name: "nfd site missing date",
			site: client.SiteClient{FullName: "Иван Короле\u0308в", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Королёв Иван"},
			want: competing(ReasonCRMBirthdayMissing),
		},
		{
			name: "nfd crm missing date",
			site: client.SiteClient{FullName: "Иван Королёв", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Короле\u0308в Иван"},
			want: competing(ReasonCRMBirthdayMissing),
		},
		{
			name: "hyphenated surname missing date",
			site: client.SiteClient{FullName: "Анна Петрова-Водкина", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петрова-Водкина Анна"},
			want: competing(ReasonCRMBirthdayMissing),
		},
		{
			name: "hyphenated given missing date",
			site: client.SiteClient{FullName: "Анна-Мария Иванова", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иванова Анна-Мария"},
			want: competing(ReasonCRMBirthdayMissing),
		},
		{
			name: "extra whitespace missing date",
			site: client.SiteClient{FullName: "  Анна   Иванова ", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "  Иванова   Анна "},
			want: competing(ReasonCRMBirthdayMissing),
		},
		{
			name: "short to full given missing date",
			site: client.SiteClient{FullName: "Ваня Иванов", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иванов Иван"},
			want: competing(ReasonCRMBirthdayMissing),
		},
		{
			name: "short with yo missing date",
			site: client.SiteClient{FullName: "Петя Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Пётр"},
			want: competing(ReasonCRMBirthdayMissing),
		},
		{
			name: "invalid crm date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: &client.Date{Year: 2000, Month: 2, Day: 30}},
			want: competing(ReasonCRMBirthdayInvalid),
		},
		{
			name: "roles swapped same date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иван Петров", Birthday: strictTestDate(15)},
			want: competing(ReasonRolesSwappedOrNonstandardOrder),
		},
		{
			name: "roles swapped missing date not competing",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иван Петров"},
			want: notEligible(ReasonSurnameMismatch),
		},
		{
			name: "punctuation same date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров, Иван", Birthday: strictTestDate(15)},
			want: competing(ReasonTitleCompetingParse),
		},
		{
			name: "punctuation missing date not competing",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров, Иван"},
			want: notEligible(ReasonCRMTitleUnstructured),
		},
		{
			name: "multiple people same date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван и Сидоров", Birthday: strictTestDate(15)},
			want: competing(ReasonCRMMultiplePeople),
		},
		{
			name: "multiple people and conjunction same date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван and Сидоров", Birthday: strictTestDate(15)},
			want: competing(ReasonCRMMultiplePeople),
		},
		{
			name: "multiple people missing date not competing",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван и Сидоров"},
			want: notEligible(ReasonCRMMultiplePeople),
		},
		{
			name: "hyphenation mismatch same date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров-Водкин Иван", Birthday: strictTestDate(15)},
			want: competing(ReasonHyphenationMismatch),
		},
		{
			name: "ambiguous short same date",
			site: client.SiteClient{FullName: "Саша Александров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Александров Александр", Birthday: strictTestDate(15)},
			want: competing(ReasonGivenNameAmbiguousShort),
		},
		{
			name: "ambiguous short missing date not competing",
			site: client.SiteClient{FullName: "Саша Александров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Александров Александр"},
			want: notEligible(ReasonGivenNameAmbiguousShort),
		},
		{
			name: "transitive same date",
			site: client.SiteClient{FullName: "Александр Александров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Александров Александра", Birthday: strictTestDate(15)},
			want: competing(ReasonGivenNameTransitiveOnly),
		},
		{
			name: "mixed script crm missing date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Ив\u0061н"},
			want: notEligible(ReasonCRMTitleMixedScript),
		},
		{
			name: "mixed script site",
			site: client.SiteClient{FullName: "Ив\u0061н Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван"},
			want: notEligible(ReasonSiteMixedScript),
		},
		{
			name: "site birthday missing",
			site: client.SiteClient{FullName: "Иван Петров"},
			crm:  client.CRMClient{SourceFullName: "Петров Иван"},
			want: notEligible(ReasonSiteBirthdayMissing),
		},
		{
			name: "site birthday invalid",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2000, Month: 2, Day: 30}},
			crm:  client.CRMClient{SourceFullName: "Петров Иван"},
			want: notEligible(ReasonSiteBirthdayInvalid),
		},
		{
			name: "surname mismatch",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Сидоров Иван"},
			want: notEligible(ReasonSurnameMismatch),
		},
	}
	checkedCompetingWithoutDate := 0
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ClassifyCandidate(tt.site, tt.crm)
			if got != tt.want {
				t.Fatalf("ClassifyCandidate() = %+v, want %+v", got, tt.want)
			}
			if got.Class != StrictCompetingAmbiguous {
				return
			}
			if tt.crm.Birthday != nil && tt.crm.Birthday.IsValid() {
				return
			}
			checkedCompetingWithoutDate++
			surname, reason, ok := StrictSiteSurname(tt.site)
			if !ok {
				t.Fatalf("StrictSiteSurname() not ok for competing site: %q", reason)
			}
			siteParsed, siteReason, siteOK := parseStrictSite(tt.site)
			if !siteOK {
				t.Fatalf("parseStrictSite() not ok: %q", siteReason)
			}
			parsed := parseStrictCRM(tt.crm)
			if !parsed.strict {
				t.Fatalf("competing card without valid date is not strictly parsed: %q", parsed.reason)
			}
			if !strictNameMatch(siteParsed, parsed) {
				t.Fatalf("competing card without valid date does not strictly match name")
			}
			if parsed.surname != surname || client.NormalizeName(parsed.surname) != surname {
				t.Fatalf("competing card surname = %q, want normalized site surname %q", parsed.surname, surname)
			}
		})
	}
	if checkedCompetingWithoutDate < 10 {
		t.Fatalf("property checked only %d competing cards without valid date", checkedCompetingWithoutDate)
	}
}
