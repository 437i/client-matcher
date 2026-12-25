package services

import (
	"reflect"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
)

func planTestSite() client.SiteClient {
	return client.SiteClient{
		FullName: "Иван Петров",
		Birthday: &client.Date{Year: 2015, Month: 3, Day: 4},
	}
}

func TestStrictProfileApplicability(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*ports.StrictVerificationProfile)
		now    time.Time
		want   bool
	}{
		{name: "valid", now: caseBaseTime, want: true},
		{name: "rule version mismatch", mutate: func(p *ports.StrictVerificationProfile) { p.RuleVersion = matcher.StrictRuleVersion + 1 }, now: caseBaseTime},
		{name: "predicate version mismatch", mutate: func(p *ports.StrictVerificationProfile) { p.PredicateVersion = ports.StrictPredicateVersion + 1 }, now: caseBaseTime},
		{name: "empty classes", mutate: func(p *ports.StrictVerificationProfile) { p.CharacterClasses = nil }, now: caseBaseTime},
		{name: "invalid class", mutate: func(p *ports.StrictVerificationProfile) { p.CharacterClasses = []ports.StrictCharacterClass{"latin"} }, now: caseBaseTime},
		{name: "nil filter semantics", mutate: func(p *ports.StrictVerificationProfile) { p.FilterSemantics = nil }, now: caseBaseTime},
		{name: "substring not proven", mutate: func(p *ports.StrictVerificationProfile) { p.FilterSemantics.Substring = false }, now: caseBaseTime},
		{name: "or logic not proven", mutate: func(p *ports.StrictVerificationProfile) { p.FilterSemantics.OrLogic = false }, now: caseBaseTime},
		{name: "zero entity type", mutate: func(p *ports.StrictVerificationProfile) { p.EntityTypeID = 0 }, now: caseBaseTime},
		{name: "empty id field", mutate: func(p *ports.StrictVerificationProfile) { p.Fields.ID = "" }, now: caseBaseTime},
		{name: "empty title field", mutate: func(p *ports.StrictVerificationProfile) { p.Fields.Title = "" }, now: caseBaseTime},
		{name: "empty birthday field", mutate: func(p *ports.StrictVerificationProfile) { p.Fields.Birthday = "" }, now: caseBaseTime},
		{name: "unknown visibility", mutate: func(p *ports.StrictVerificationProfile) { p.Visibility = "unknown" }, now: caseBaseTime},
		{name: "verified all visibility accepted", mutate: func(p *ports.StrictVerificationProfile) { p.Visibility = ports.StrictVisibilityVerifiedAll }, now: caseBaseTime, want: true},
		{name: "zero verified at", mutate: func(p *ports.StrictVerificationProfile) { p.VerifiedAt = time.Time{} }, now: caseBaseTime},
		{name: "zero valid until", mutate: func(p *ports.StrictVerificationProfile) { p.ValidUntil = time.Time{} }, now: caseBaseTime},
		{name: "valid until not after verified", mutate: func(p *ports.StrictVerificationProfile) { p.ValidUntil = p.VerifiedAt }, now: caseBaseTime},
		{name: "empty review condition", mutate: func(p *ports.StrictVerificationProfile) { p.ReviewCondition = "  " }, now: caseBaseTime},
		{name: "expired profile", now: caseBaseTime.Add(25 * time.Hour)},
		{name: "exactly at valid until", now: caseBaseTime.Add(24 * time.Hour), want: true},
		{name: "before verified at", now: caseBaseTime.Add(-2 * time.Hour)},
		{name: "exactly at verified at", now: caseBaseTime.Add(-time.Hour), want: true},
		{name: "zero profile", mutate: func(p *ports.StrictVerificationProfile) { *p = ports.StrictVerificationProfile{} }, now: caseBaseTime},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			profile := caseTestStrictProfile()
			if tc.mutate != nil {
				tc.mutate(&profile)
			}
			if got := strictProfileApplicable(profile, tc.now); got != tc.want {
				t.Fatalf("strictProfileApplicable() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBuildStrictVerificationPlan(t *testing.T) {
	cases := []struct {
		name         string
		mutateSite   func(*client.SiteClient)
		mutateProf   func(*ports.StrictVerificationProfile)
		now          time.Time
		wantPlan     bool
		wantCoverage ports.StrictVerificationCoverage
		wantReason   ports.StrictVerificationReason
	}{
		{name: "valid plan", now: caseBaseTime, wantPlan: true},
		{
			name:       "site birthday missing",
			mutateSite: func(s *client.SiteClient) { s.Birthday = nil },
			now:        caseBaseTime, wantCoverage: ports.StrictCoverageUnknown, wantReason: ports.StrictReasonSiteBirthdayMissing,
		},
		{
			name:       "site birthday invalid",
			mutateSite: func(s *client.SiteClient) { s.Birthday = &client.Date{Year: 2015, Month: 2, Day: 30} },
			now:        caseBaseTime, wantCoverage: ports.StrictCoverageUnknown, wantReason: ports.StrictReasonSiteBirthdayInvalid,
		},
		{
			name:       "site name nonstandard",
			mutateSite: func(s *client.SiteClient) { s.FullName = "Иван Петров Сергеевич" },
			now:        caseBaseTime, wantCoverage: ports.StrictCoverageUnknown, wantReason: ports.StrictReasonSiteNameUnusable,
		},
		{
			name:       "site name mixed script",
			mutateSite: func(s *client.SiteClient) { s.FullName = "Иван Petrov" },
			now:        caseBaseTime, wantCoverage: ports.StrictCoverageUnknown, wantReason: ports.StrictReasonSiteNameUnusable,
		},
		{
			name:       "missing profile",
			mutateProf: func(p *ports.StrictVerificationProfile) { *p = ports.StrictVerificationProfile{} },
			now:        caseBaseTime, wantCoverage: ports.StrictCoverageUnknown, wantReason: ports.StrictReasonUnsupported,
		},
		{
			name:         "expired profile",
			now:          caseBaseTime.Add(25 * time.Hour),
			wantCoverage: ports.StrictCoverageUnknown, wantReason: ports.StrictReasonUnsupported,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			site := planTestSite()
			if tc.mutateSite != nil {
				tc.mutateSite(&site)
			}
			profile := caseTestStrictProfile()
			if tc.mutateProf != nil {
				tc.mutateProf(&profile)
			}
			outcome := buildStrictVerificationPlan(profile, site, ports.StrictStageInitial, tc.now, "worker")
			if tc.wantPlan {
				if outcome.Plan == nil {
					t.Fatalf("plan not built: unknown=%+v", outcome.Unknown)
				}
				if outcome.Plan.Surname != "петров" || outcome.Plan.Birthday != (client.Date{Year: 2015, Month: 3, Day: 4}) {
					t.Fatalf("plan = %+v", outcome.Plan)
				}
				req := outcome.Plan.Request
				if req.Mode != ports.StrictVerificationDayAndTitle || req.Stage != ports.StrictStageInitial ||
					req.Purpose != "worker" || !req.TitleSupersetProven ||
					req.TitlePredicates != nil ||
					req.TitlePlan.Surname != "петров" || !req.TitlePlan.Proven || req.TitlePlan.Predicates != nil {
					t.Fatalf("request = %+v", req)
				}
				if !reflect.DeepEqual(req.Profile, profile) {
					t.Fatalf("profile not passed: %+v", req.Profile)
				}
				return
			}
			if outcome.Plan != nil {
				t.Fatalf("unexpected plan: %+v", outcome.Plan)
			}
			if outcome.Unknown.Coverage != tc.wantCoverage || outcome.Unknown.Reason != tc.wantReason {
				t.Fatalf("unknown = %s/%s, want %s/%s", outcome.Unknown.Coverage, outcome.Unknown.Reason, tc.wantCoverage, tc.wantReason)
			}
			if outcome.Unknown.Mode != "" || outcome.Unknown.Stage != "" {
				t.Fatalf("unknown must not claim executed mode/stage: %+v", outcome.Unknown)
			}
		})
	}
}

func TestBuildStrictVerificationPlanSiteReasonInSummary(t *testing.T) {
	site := planTestSite()
	site.Birthday = nil
	outcome := buildStrictVerificationPlan(caseTestStrictProfile(), site, ports.StrictStageInitial, caseBaseTime, "worker")
	if outcome.Unknown.Summary.Reason != matcher.ReasonSiteBirthdayMissing {
		t.Fatalf("summary reason = %q, want %q", outcome.Unknown.Summary.Reason, matcher.ReasonSiteBirthdayMissing)
	}
}

func TestStrictProfileCoversSurname(t *testing.T) {
	cases := []struct {
		name              string
		fullName          string
		classes           []ports.StrictCharacterClass
		unicodeNormalized bool
		wantPlan          bool
		wantReason        ports.StrictVerificationReason
	}{
		{
			name:              "profile only with hyphen for петров",
			fullName:          "Иван Петров",
			classes:           []ports.StrictCharacterClass{ports.StrictCharacterClassHyphen},
			unicodeNormalized: true,
			wantReason:        ports.StrictReasonTitleFilterUnverified,
		},
		{
			name:              "profile without hyphen for hyphenated surname",
			fullName:          "Иван Петров-Сидоров",
			classes:           []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic, ports.StrictCharacterClassYo, ports.StrictCharacterClassUnicodeNFC},
			unicodeNormalized: true,
			wantReason:        ports.StrictReasonTitleFilterUnverified,
		},
		{
			name:              "profile without yo for surname with е",
			fullName:          "Иван Петров",
			classes:           []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic, ports.StrictCharacterClassHyphen, ports.StrictCharacterClassUnicodeNFC},
			unicodeNormalized: true,
			wantReason:        ports.StrictReasonTitleFilterUnverified,
		},
		{
			name:              "profile without cyrillic",
			fullName:          "Иван Иванов",
			classes:           []ports.StrictCharacterClass{ports.StrictCharacterClassYo, ports.StrictCharacterClassHyphen, ports.StrictCharacterClassUnicodeNFC},
			unicodeNormalized: true,
			wantReason:        ports.StrictReasonTitleFilterUnverified,
		},
		{
			name:              "surname without е and hyphen with confirmed unicode normalization",
			fullName:          "Иван Иванов",
			classes:           []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic, ports.StrictCharacterClassUnicodeNFC},
			unicodeNormalized: true,
			wantPlan:          true,
		},
		{
			name:              "surname without е and hyphen without unicode normalization and without unicode_nfc class",
			fullName:          "Иван Иванов",
			classes:           []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic},
			unicodeNormalized: false,
			wantReason:        ports.StrictReasonTitleFilterUnverified,
		},
		{
			name:              "surname without е and hyphen without unicode normalization but with unicode_nfc class",
			fullName:          "Иван Иванов",
			classes:           []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic, ports.StrictCharacterClassUnicodeNFC},
			unicodeNormalized: false,
			wantPlan:          true,
		},
		{
			name:              "hyphenated surname with confirmed hyphen class",
			fullName:          "Иван Орлов-Смирнов",
			classes:           []ports.StrictCharacterClass{ports.StrictCharacterClassCyrillic, ports.StrictCharacterClassHyphen, ports.StrictCharacterClassUnicodeNFC},
			unicodeNormalized: true,
			wantPlan:          true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			site := client.SiteClient{
				FullName: tc.fullName,
				Birthday: &client.Date{Year: 2015, Month: 3, Day: 4},
			}
			profile := caseTestStrictProfile()
			profile.CharacterClasses = tc.classes
			semantics := *profile.FilterSemantics
			semantics.UnicodeNormalized = tc.unicodeNormalized
			profile.FilterSemantics = &semantics
			outcome := buildStrictVerificationPlan(profile, site, ports.StrictStageInitial, caseBaseTime, "worker")
			if tc.wantPlan {
				if outcome.Plan == nil {
					t.Fatalf("plan not built: unknown=%+v", outcome.Unknown)
				}
				if !outcome.Plan.Request.TitleSupersetProven || !outcome.Plan.Request.TitlePlan.Proven {
					t.Fatalf("plan not proven: %+v", outcome.Plan.Request)
				}
				return
			}
			if outcome.Plan != nil {
				t.Fatalf("unexpected plan: %+v", outcome.Plan)
			}
			if outcome.Unknown.Coverage != ports.StrictCoverageUnknown || outcome.Unknown.Reason != tc.wantReason {
				t.Fatalf("unknown = %s/%s, want unknown/%s", outcome.Unknown.Coverage, outcome.Unknown.Reason, tc.wantReason)
			}
			if outcome.Unknown.Reason == ports.StrictReasonTitleFilterUnverified && outcome.Unknown.Summary.Admitted {
				t.Fatalf("unknown must not mark superset proven: %+v", outcome.Unknown)
			}
		})
	}
}

func TestStrictVerificationReasonDurable(t *testing.T) {
	durable := []ports.StrictVerificationReason{
		ports.StrictReasonPageBudgetExhausted,
		ports.StrictReasonTitleFilterUnverified,
		ports.StrictReasonDateFilterUnverified,
		ports.StrictReasonUnsupported,
		ports.StrictReasonAccessDenied,
		ports.StrictReasonEntityNotFound,
		ports.StrictReasonFieldNotVisible,
	}
	for _, reason := range durable {
		if !strictVerificationReasonDurable(reason) {
			t.Errorf("reason %q must be durable", reason)
		}
	}
	temporary := []ports.StrictVerificationReason{
		ports.StrictReasonNone,
		ports.StrictReasonReadFailed,
		ports.StrictReasonTimeout,
		ports.StrictReasonQuota,
		ports.StrictReasonPaginationIntegrity,
		ports.StrictVerificationReason("unexpected"),
	}
	for _, reason := range temporary {
		if strictVerificationReasonDurable(reason) {
			t.Errorf("reason %q must be temporary", reason)
		}
	}
}
