package matcher

import (
	"testing"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

func strictTestDate(day int) *client.Date {
	return &client.Date{Year: 2000, Month: 1, Day: day}
}

func TestClassifyCandidate(t *testing.T) {
	tests := []struct {
		name string
		site client.SiteClient
		crm  client.CRMClient
		want StrictClassification
	}{
		{
			name: "standard two tokens",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictEligible},
		},
		{
			name: "standard with patronymic",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван Иванович", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictEligible},
		},
		{
			name: "foreign patronymic ignored",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван Сидорович", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictEligible},
		},
		{
			name: "normalized case and spaces",
			site: client.SiteClient{FullName: "  ИВАН   ПЕТРОВ  ", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "  петров   иван ", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictEligible},
		},
		{
			name: "yo normalization",
			site: client.SiteClient{FullName: "Пётр Королёв", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Королев Петр", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictEligible},
		},
		{
			name: "nfc normalization",
			site: client.SiteClient{FullName: "Иван Короле\u0308в", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Королёв Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictEligible},
		},
		{
			name: "identical hyphen surname",
			site: client.SiteClient{FullName: "Анна Петрова-Водкина", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петрова-Водкина Анна", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictEligible},
		},
		{
			name: "unique alias vanya",
			site: client.SiteClient{FullName: "Ваня Иванов", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иванов Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictEligible},
		},
		{
			name: "unique alias petya with yo",
			site: client.SiteClient{FullName: "Петя Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Пётр", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictEligible},
		},
		{
			name: "reverse unique alias",
			site: client.SiteClient{FullName: "Иван Иванов", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иванов Ваня", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictEligible},
		},
		{
			name: "unique alias equal itself eligible",
			site: client.SiteClient{FullName: "Ваня Иванов", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иванов Ваня", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictEligible},
		},
		{
			name: "sofya equal itself eligible",
			site: client.SiteClient{FullName: "Софья Смирнова", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Смирнова Софья", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictEligible},
		},
		{
			name: "identical hyphen given",
			site: client.SiteClient{FullName: "Анна-Мария Иванова", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иванова Анна-Мария", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictEligible},
		},
		{
			name: "ignores UF fields",
			site: client.SiteClient{FullName: "Иван Петров", ShortName: "Сидор", LastName: "Сидоров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", LastName: "Иванов", FirstName: "Пётр", Patronymic: "Петрович", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictEligible},
		},
		{
			name: "site name missing",
			site: client.SiteClient{FullName: "   ", ShortName: "Иван", LastName: "Петров"},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonSiteNameMissing},
		},
		{
			name: "site one token",
			site: client.SiteClient{FullName: "Иван", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonSiteNameNonstandard},
		},
		{
			name: "site three tokens",
			site: client.SiteClient{FullName: "Иван Петров Сидорович", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonSiteNameNonstandard},
		},
		{
			name: "site invalid punctuation",
			site: client.SiteClient{FullName: "Иван Петров!", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonSiteNameNonstandard},
		},
		{
			name: "site trailing hyphen",
			site: client.SiteClient{FullName: "Иван Петров-", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonSiteNameNonstandard},
		},
		{
			name: "site duplicate components",
			site: client.SiteClient{FullName: "Иван Иван", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonSiteNameNonstandard},
		},
		{
			name: "site mixed script",
			site: client.SiteClient{FullName: "Иван П\u0065тров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonSiteMixedScript},
		},
		{
			name: "site all latin",
			site: client.SiteClient{FullName: "Ivan Petrov", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonSiteMixedScript},
		},
		{
			name: "site latin before punctuation",
			site: client.SiteClient{FullName: "Ив\u0061н Петров!", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonSiteMixedScript},
		},
		{
			name: "site digit",
			site: client.SiteClient{FullName: "Иван Петров1", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonSiteNameNonstandard},
		},
		{
			name: "site birthday missing",
			site: client.SiteClient{FullName: "Иван Петров"},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonSiteBirthdayMissing},
		},
		{
			name: "site birthday invalid",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2000, Month: 2, Day: 30}},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonSiteBirthdayInvalid},
		},
		{
			name: "site name reason before date",
			site: client.SiteClient{},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonSiteNameMissing},
		},
		{
			name: "crm title missing ignores UF",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "   ", LastName: "Петров", FirstName: "Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonCRMTitleMissing},
		},
		{
			name: "crm mixed script",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Ив\u0061н", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonCRMTitleMixedScript},
		},
		{
			name: "crm all latin",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Petrov Ivan", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonCRMTitleMixedScript},
		},
		{
			name: "crm homoglyph surname",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "П\u0065тров Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonCRMTitleMixedScript},
		},
		{
			name: "crm unstructured different date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров, Иван", Birthday: strictTestDate(16)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonCRMTitleUnstructured},
		},
		{
			name: "crm unstructured missing date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров, Иван"},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonCRMTitleUnstructured},
		},
		{
			name: "crm unstructured unrelated same date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Сидоров, Пётр", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonCRMTitleUnstructured},
		},
		{
			name: "crm unstructured punctuation breaks given",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Ив@ан", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonCRMTitleUnstructured},
		},
		{
			name: "crm multiple different date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван и Сидоров", Birthday: strictTestDate(16)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonCRMMultiplePeople},
		},
		{
			name: "crm four tokens unrelated",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Сидоров Пётр Иванович Петрович", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonCRMMultiplePeople},
		},
		{
			name: "crm another valid date same name",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: strictTestDate(16)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonCRMBirthdayMismatch},
		},
		{
			name: "crm birthday missing strict name",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван"},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonCRMBirthdayMissing},
		},
		{
			name: "crm birthday invalid strict name",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван", Birthday: &client.Date{Year: 2000, Month: 2, Day: 30}},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonCRMBirthdayInvalid},
		},
		{
			name: "crm birthday missing unique alias",
			site: client.SiteClient{FullName: "Ваня Иванов", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иванов Иван"},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonCRMBirthdayMissing},
		},
		{
			name: "crm birthday missing ambiguous short not competing",
			site: client.SiteClient{FullName: "Саша Александров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Александров Александр"},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonGivenNameAmbiguousShort},
		},
		{
			name: "crm birthday missing surname mismatch",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Сидоров Иван"},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonSurnameMismatch},
		},
		{
			name: "crm birthday missing given mismatch",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Пётр"},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonGivenNameMismatch},
		},
		{
			name: "hyphen to space site hyphen unstructured",
			site: client.SiteClient{FullName: "Иван Петров-Водкин", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Водкин Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonHyphenationMismatch},
		},
		{
			name: "hyphen crm extra part",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров-Водкин Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonHyphenationMismatch},
		},
		{
			name: "sasha equals sasha same date",
			site: client.SiteClient{FullName: "Саша Иванов", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иванов Саша", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonGivenNameAmbiguousShort},
		},
		{
			name: "zhenya equals zhenya same date",
			site: client.SiteClient{FullName: "Женя Евгеньев", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Евгеньев Женя", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonGivenNameAmbiguousShort},
		},
		{
			name: "alik equals alik same date",
			site: client.SiteClient{FullName: "Алик Аликов", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Аликов Алик", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonGivenNameAmbiguousShort},
		},
		{
			name: "hyphen given site hyphen vs crm split",
			site: client.SiteClient{FullName: "Анна-Мария Иванова", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иванова Анна Мария", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonHyphenationMismatch},
		},
		{
			name: "hyphen given crm hyphenated vs site simple",
			site: client.SiteClient{FullName: "Анна Иванова", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иванова Анна-Мария", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonHyphenationMismatch},
		},
		{
			name: "hyphen given site hyphen different date",
			site: client.SiteClient{FullName: "Анна-Мария Иванова", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иванова Анна Мария", Birthday: strictTestDate(16)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonCRMTitleUnstructured},
		},
		{
			name: "hyphen given site hyphen missing date",
			site: client.SiteClient{FullName: "Анна-Мария Иванова", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иванова Анна Мария"},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonCRMTitleUnstructured},
		},
		{
			name: "hyphen given crm hyphenated different date",
			site: client.SiteClient{FullName: "Анна Иванова", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иванова Анна-Мария", Birthday: strictTestDate(16)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonCRMBirthdayMismatch},
		},
		{
			name: "hyphen given crm hyphenated missing date",
			site: client.SiteClient{FullName: "Анна Иванова", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иванова Анна-Мария"},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonGivenNameMismatch},
		},
		{
			name: "shared alias sasha alexander",
			site: client.SiteClient{FullName: "Саша Александров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Александров Александр", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonGivenNameAmbiguousShort},
		},
		{
			name: "shared alias zhenya evgeny",
			site: client.SiteClient{FullName: "Женя Евгеньев", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Евгеньев Евгений", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonGivenNameAmbiguousShort},
		},
		{
			name: "shared alias site alexander crm sasha",
			site: client.SiteClient{FullName: "Александр Александров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Александров Саша", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonGivenNameAmbiguousShort},
		},
		{
			name: "transitive alexander alexandra",
			site: client.SiteClient{FullName: "Александр Александров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Александров Александра", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonGivenNameTransitiveOnly},
		},
		{
			name: "roles swapped crm ivan petrov",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иван Петров", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonRolesSwappedOrNonstandardOrder},
		},
		{
			name: "roles swapped with patronymic",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Иван Петров Иванович", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonRolesSwappedOrNonstandardOrder},
		},
		{
			name: "four words same date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван Петрович Иванович", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonCRMMultiplePeople},
		},
		{
			name: "and conjunction same date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван and Сидоров", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonCRMMultiplePeople},
		},
		{
			name: "punctuation same date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров, Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonTitleCompetingParse},
		},
		{
			name: "third token not patronymic same date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Иван Сидор", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictCompetingAmbiguous, Reason: ReasonTitleCompetingParse},
		},
		{
			name: "unrelated same date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Сидоров Пётр", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonSurnameMismatch},
		},
		{
			name: "typo given same date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петров Ивна", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonGivenNameMismatch},
		},
		{
			name: "typo surname same date",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)},
			crm:  client.CRMClient{SourceFullName: "Петроф Иван", Birthday: strictTestDate(15)},
			want: StrictClassification{Class: StrictNotEligible, Reason: ReasonSurnameMismatch},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ClassifyCandidate(tt.site, tt.crm)
			if got != tt.want {
				t.Fatalf("ClassifyCandidate() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestSummarizeCandidates(t *testing.T) {
	site := client.SiteClient{FullName: "Иван Петров", Birthday: strictTestDate(15)}
	eligible := client.CRMClient{ID: "crm-1", SourceFullName: "Петров Иван", Birthday: strictTestDate(15)}
	duplicate := client.CRMClient{ID: "crm-2", SourceFullName: "Петров Иван", Birthday: strictTestDate(15)}
	unrelated := client.CRMClient{ID: "crm-3", SourceFullName: "Сидоров Пётр", Birthday: strictTestDate(15)}
	otherDate := client.CRMClient{ID: "crm-4", SourceFullName: "Петров Иван", Birthday: strictTestDate(16)}
	competitorMultiple := client.CRMClient{ID: "crm-5", SourceFullName: "Петров Иван и", Birthday: strictTestDate(15)}
	competitorNoDate := client.CRMClient{ID: "crm-6", SourceFullName: "Петров Иван"}
	competitorParse := client.CRMClient{ID: "crm-7", SourceFullName: "Петров, Иван", Birthday: strictTestDate(15)}

	tests := []struct {
		name  string
		site  client.SiteClient
		cards []client.CRMClient
		want  StrictSummary
	}{
		{
			name: "empty list",
			site: site,
			want: StrictSummary{Reason: ReasonNoEligibleCandidate},
		},
		{
			name:  "one eligible",
			site:  site,
			cards: []client.CRMClient{eligible},
			want:  StrictSummary{EligibleCount: 1, Admitted: true},
		},
		{
			name:  "one eligible plus unrelated",
			site:  site,
			cards: []client.CRMClient{eligible, unrelated},
			want:  StrictSummary{EligibleCount: 1, Admitted: true},
		},
		{
			name:  "one eligible plus other date",
			site:  site,
			cards: []client.CRMClient{eligible, otherDate},
			want:  StrictSummary{EligibleCount: 1, Admitted: true},
		},
		{
			name:  "two duplicates",
			site:  site,
			cards: []client.CRMClient{eligible, duplicate},
			want:  StrictSummary{EligibleCount: 2, Reason: ReasonMultipleEligibleCandidates},
		},
		{
			name:  "one eligible plus multiple competitor",
			site:  site,
			cards: []client.CRMClient{eligible, competitorMultiple},
			want:  StrictSummary{EligibleCount: 1, CompetingCount: 1, Reason: ReasonCRMMultiplePeople},
		},
		{
			name:  "one eligible plus missing birthday competitor",
			site:  site,
			cards: []client.CRMClient{eligible, competitorNoDate},
			want:  StrictSummary{EligibleCount: 1, CompetingCount: 1, Reason: ReasonCRMBirthdayMissing},
		},
		{
			name:  "only competitor",
			site:  site,
			cards: []client.CRMClient{competitorNoDate},
			want:  StrictSummary{CompetingCount: 1, Reason: ReasonCRMBirthdayMissing},
		},
		{
			name:  "two eligible and competitor",
			site:  site,
			cards: []client.CRMClient{eligible, duplicate, competitorNoDate},
			want:  StrictSummary{EligibleCount: 2, CompetingCount: 1, Reason: ReasonMultipleEligibleCandidates},
		},
		{
			name:  "competing reasons deterministic first",
			site:  site,
			cards: []client.CRMClient{eligible, competitorParse, competitorNoDate},
			want:  StrictSummary{EligibleCount: 1, CompetingCount: 2, Reason: ReasonCRMBirthdayMissing},
		},
		{
			name:  "competing reasons deterministic reversed",
			site:  site,
			cards: []client.CRMClient{competitorNoDate, eligible, competitorParse},
			want:  StrictSummary{EligibleCount: 1, CompetingCount: 2, Reason: ReasonCRMBirthdayMissing},
		},
		{
			name: "site name missing with nil cards",
			site: client.SiteClient{},
			want: StrictSummary{Reason: ReasonSiteNameMissing},
		},
		{
			name:  "site birthday missing",
			site:  client.SiteClient{FullName: "Иван Петров"},
			cards: []client.CRMClient{eligible},
			want:  StrictSummary{Reason: ReasonSiteBirthdayMissing},
		},
		{
			name: "site birthday invalid",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: &client.Date{Year: 2000, Month: 2, Day: 30}},
			want: StrictSummary{Reason: ReasonSiteBirthdayInvalid},
		},
		{
			name: "site nonstandard name",
			site: client.SiteClient{FullName: "Иван", Birthday: strictTestDate(15)},
			want: StrictSummary{Reason: ReasonSiteNameNonstandard},
		},
		{
			name: "site mixed script",
			site: client.SiteClient{FullName: "Ив\u0061н Петров", Birthday: strictTestDate(15)},
			want: StrictSummary{Reason: ReasonSiteMixedScript},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SummarizeCandidates(tt.site, tt.cards)
			if got != tt.want {
				t.Fatalf("SummarizeCandidates() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestStrictClassificationIndependentOfAssessment(t *testing.T) {
	site := client.SiteClient{
		FullName:  "Иван Петров",
		ShortName: "Иван",
		LastName:  "Петров",
		Birthday:  strictTestDate(15),
	}
	ready := client.CRMClient{ID: "ready", SourceFullName: "Петров Иван", Birthday: strictTestDate(15)}
	if got := Assess(ready, site); got.Status != StatusReady {
		t.Fatalf("Assess() status = %s, want %s", got.Status, StatusReady)
	}
	if got := ClassifyCandidate(site, ready); got.Class != StrictEligible || got.Reason != "" {
		t.Fatalf("ClassifyCandidate() = %+v, want eligible", got)
	}

	duplicate := client.CRMClient{ID: "duplicate", SourceFullName: "Петров Иван", Birthday: strictTestDate(15)}
	got := SummarizeCandidates(site, []client.CRMClient{ready, duplicate})
	want := StrictSummary{EligibleCount: 2, Reason: ReasonMultipleEligibleCandidates}
	if got != want {
		t.Fatalf("duplicates summary = %+v, want %+v", got, want)
	}

	competitor := client.CRMClient{ID: "competitor", SourceFullName: "Петров Иван"}
	got = SummarizeCandidates(site, []client.CRMClient{ready, competitor})
	want = StrictSummary{EligibleCount: 1, CompetingCount: 1, Reason: ReasonCRMBirthdayMissing}
	if got != want {
		t.Fatalf("competitor summary = %+v, want %+v", got, want)
	}
}
