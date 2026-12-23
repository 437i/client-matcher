package services

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/adapters/outbound"
	"github.com/437i/client-matcher/backend/internal/adapters/outbound/site/shared"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
	"github.com/google/uuid"
)

type wrappedSourceCause struct{ label string }

func (e *wrappedSourceCause) Error() string { return e.label }

type fixture struct {
	links                      []link.ClientLink
	crm                        client.CRMClient
	site                       client.SiteClient
	crmErr, siteErr, lookupErr error
	crmBusy, siteBusy          bool
	lookupCancel               context.CancelFunc
	calls                      []string
	decision                   link.Decision
	write                      ports.LinkWrite
	saveErr                    error
	legacyCreateCalls          int
	now                        time.Time
}

func (f *fixture) Now() time.Time { return f.now }
func (f *fixture) Search(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error) {
	panic("unexpected search")
}
func (f *fixture) GetByID(context.Context, string) (client.CRMClient, error) {
	f.calls = append(f.calls, "crm")
	return f.crm, f.crmErr
}

type fixtureSite struct{ f *fixture }

func (s fixtureSite) GetByID(context.Context, int64) (client.SiteClient, error) {
	s.f.calls = append(s.f.calls, "site")
	return s.f.site, s.f.siteErr
}
func (f *fixture) LookupBySourceIDs(context.Context, string, int64) (bool, bool, error) {
	f.calls = append(f.calls, "lookup")
	if f.lookupCancel != nil {
		f.lookupCancel()
	}
	return f.crmBusy, f.siteBusy, f.lookupErr
}
func (f *fixture) Create(_ context.Context, d link.Decision) (link.ClientLink, error) {
	f.legacyCreateCalls++
	f.calls = append(f.calls, "legacy_create")
	return link.ClientLink{CRMID: d.CRMID, SiteID: d.SiteID}, nil
}
func (f *fixture) SaveLink(_ context.Context, w ports.LinkWrite) (link.ClientLink, error) {
	f.calls = append(f.calls, "save")
	f.write = w
	f.decision = w.Decision
	if f.saveErr != nil {
		return link.ClientLink{}, f.saveErr
	}
	return link.ClientLink{CRMID: w.Decision.CRMID, SiteID: w.Decision.SiteID}, nil
}
func (*fixture) WasPairRevoked(context.Context, int64, string) (bool, error) {
	return false, nil
}
func (f *fixture) List(context.Context) ([]link.ClientLink, error) { panic("unexpected list") }
func setup() (*fixture, *ClientLinkService) {
	d := &client.Date{Year: 2001, Month: 2, Day: 3}
	f := &fixture{crm: client.CRMClient{ID: "c", SourceFullName: "Тестов Иван", FirstName: "Иван", LastName: "Тестов", Birthday: d}, site: client.SiteClient{ID: 9007199254740993, ShortName: "Иван", LastName: "Тестов", Birthday: d}, now: time.Unix(1000, 0)}
	return f, NewClientLinkService(f, fixtureSite{f}, f, outbound.NewHMACToken([32]byte{42}, f), f)
}
func TestAssessmentPriorities(t *testing.T) {
	for _, tc := range []struct {
		name           string
		setup          func(*fixture)
		reasons, calls []string
		want           error
	}{
		{"ready", func(*fixture) {}, nil, []string{"crm", "site", "lookup"}, nil},
		{"both missing before lookup", func(f *fixture) {
			f.crmErr = client.ErrCRMNotFound
			f.siteErr = client.ErrSiteNotFound
			f.crmBusy = true
		}, []string{"crm_not_found", "site_not_found"}, []string{"crm", "site"}, nil},
		{"both occupied", func(f *fixture) { f.crmBusy = true; f.siteBusy = true }, []string{"crm_already_linked", "site_already_linked"}, []string{"crm", "site", "lookup"}, nil},
		{"invalid CRM before missing site", func(f *fixture) { f.crmErr = client.ErrInvalidSourceData; f.siteErr = client.ErrSiteNotFound }, nil, []string{"crm"}, client.ErrInvalidSourceData},
		{"site timeout", func(f *fixture) { f.siteErr = context.DeadlineExceeded }, nil, []string{"crm", "site"}, context.DeadlineExceeded},
		{"CRM canceled", func(f *fixture) { f.crmErr = context.Canceled }, nil, []string{"crm"}, context.Canceled},
		{"lookup error", func(f *fixture) { f.lookupErr = context.DeadlineExceeded }, nil, []string{"crm", "site", "lookup"}, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, s := setup()
			tc.setup(f)
			r, err := s.Assess(context.Background(), " c ", 9007199254740993, nil)
			if !errors.Is(err, tc.want) || !slices.Equal(f.calls, tc.calls) || !slices.Equal(r.BlockedReasons, tc.reasons) {
				t.Fatalf("assessment %+v err=%v calls=%v", r, err, f.calls)
			}
			if tc.want != nil || len(tc.reasons) > 0 {
				if r.Token != nil || r.ExpiresAt != nil || len(r.Checks) != 0 || r.ConfirmationRequired {
					t.Fatal("unexpected assessment data")
				}
				if r.CRM != (client.CRMClient{}) || r.Site != (client.SiteClient{}) {
					t.Fatal("unexpected assessment source records")
				}
				if tc.want == nil && r.Status != matcher.StatusBlocked {
					t.Fatal(r.Status)
				}
			} else if r.Status != matcher.StatusReady || r.Token == nil || r.ExpiresAt == nil || !r.ExpiresAt.Equal(f.now.Add(ports.TokenTTL)) {
				t.Fatalf("ready: %+v", r)
			} else if r.CRM != f.crm || r.Site != f.site {
				t.Fatal("assessment did not return the source records")
			}
		})
	}
}

type countingAssessmentToken struct {
	ports.AssessmentToken
	issueCalls int
}

func (c *countingAssessmentToken) Issue(ctx context.Context, claims ports.TokenClaims) (string, error) {
	c.issueCalls++
	return c.AssessmentToken.Issue(ctx, claims)
}

func TestAssessmentContextAfterLookup(t *testing.T) {
	lookupErr := errors.New("synthetic lookup failure")
	for _, tc := range []struct {
		name   string
		cancel bool
		err    error
	}{
		{name: "canceled with lookup error", cancel: true, err: lookupErr},
		{name: "canceled with lookup success", cancel: true},
		{name: "active with lookup error", err: lookupErr},
		{name: "active with lookup success"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, s := setup()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancel {
				f.lookupCancel = cancel
			}
			f.lookupErr = tc.err
			tokens := &countingAssessmentToken{AssessmentToken: s.tokens}
			s.tokens = tokens
			result, err := s.Assess(ctx, "c", f.site.ID, nil)
			if !slices.Equal(f.calls, []string{"crm", "site", "lookup"}) {
				t.Fatalf("assessment did not reach lookup after source reads: %v", f.calls)
			}
			if tc.cancel {
				if err != context.Canceled || !errors.Is(err, context.Canceled) || errors.Is(err, lookupErr) {
					t.Fatalf("want incoming cancellation only, got %v", err)
				}
			} else if ctx.Err() != nil || !errors.Is(err, tc.err) {
				t.Fatalf("active context: error %v, context error %v", err, ctx.Err())
			}
			if tc.cancel || tc.err != nil {
				if tokens.issueCalls != 0 || result.Token != nil || result.ExpiresAt != nil || result.Status != "" || len(result.Checks) != 0 || len(result.BlockedReasons) != 0 || result.ConfirmationRequired {
					t.Fatalf("assessment continued after failure: result=%+v, issue calls=%d", result, tokens.issueCalls)
				}
			} else if tokens.issueCalls != 1 || result.Token == nil || result.Status != matcher.StatusReady || result.ConfirmationRequired || result.ExpiresAt == nil || !result.ExpiresAt.Equal(f.now.Add(ports.TokenTTL)) {
				t.Fatalf("normal assessment changed: result=%+v, issue calls=%d", result, tokens.issueCalls)
			}
		})
	}
}

func TestAssessmentPropagatesTypedSourceErrors(t *testing.T) {
	cause := &wrappedSourceCause{label: "synthetic source cause"}
	for _, tc := range []struct {
		name      string
		set       func(*fixture)
		want      error
		forbidden error
		reason    string
	}{
		{name: "site unavailable", set: func(f *fixture) { f.siteErr = fmt.Errorf("site read: %w: %w", ports.ErrSiteSourceUnavailable, cause) }, want: ports.ErrSiteSourceUnavailable, forbidden: client.ErrSiteNotFound},
		{name: "CRM unavailable", set: func(f *fixture) { f.crmErr = fmt.Errorf("CRM read: %w: %w", ports.ErrCRMSourceUnavailable, cause) }, want: ports.ErrCRMSourceUnavailable, forbidden: client.ErrCRMNotFound},
		{name: "CRM invalid response", set: func(f *fixture) { f.crmErr = fmt.Errorf("CRM read: %w: %w", ports.ErrCRMSourceInvalidResponse, cause) }, want: ports.ErrCRMSourceInvalidResponse, forbidden: ports.ErrCRMSourceUnavailable},
		{name: "invalid source data", set: func(f *fixture) { f.crmErr = fmt.Errorf("CRM read: %w: %w", client.ErrInvalidSourceData, cause) }, want: client.ErrInvalidSourceData, forbidden: client.ErrCRMNotFound},
		{name: "site missing", set: func(f *fixture) { f.siteErr = client.ErrSiteNotFound }, forbidden: ports.ErrSiteSourceUnavailable, reason: "site_not_found"},
		{name: "CRM missing", set: func(f *fixture) { f.crmErr = client.ErrCRMNotFound }, forbidden: ports.ErrCRMSourceUnavailable, reason: "crm_not_found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, s := setup()
			tc.set(f)
			result, err := s.Assess(context.Background(), "c", f.site.ID, nil)
			if !errors.Is(err, tc.want) || errors.Is(err, tc.forbidden) {
				t.Fatalf("error %v: want %v and not %v", err, tc.want, tc.forbidden)
			}
			if tc.reason != "" && !slices.Contains(result.BlockedReasons, tc.reason) {
				t.Fatalf("missing blocked reason %q: %+v", tc.reason, result)
			}
			if tc.want != nil && !errors.Is(err, cause) {
				t.Fatalf("source cause was lost: %v", err)
			}
			var gotCause *wrappedSourceCause
			if tc.want != nil && (!errors.As(err, &gotCause) || gotCause != cause) {
				t.Fatalf("errors.As did not preserve source cause: %#v", gotCause)
			}
		})
	}
}

func TestAssessmentIncomingContextTakesPrecedence(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
	}{
		{"deadline", context.DeadlineExceeded},
		{"cancellation", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			var cancel context.CancelFunc
			if tc.name == "deadline" {
				ctx, cancel = context.WithDeadline(ctx, time.Unix(1, 0))
			} else {
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			defer cancel()
			f, s := setup()
			f.crmErr = ports.ErrCRMSourceUnavailable
			_, err := s.Assess(ctx, "c", f.site.ID, nil)
			if !errors.Is(err, tc.want) || errors.Is(err, ports.ErrCRMSourceUnavailable) {
				t.Fatalf("error %v: want incoming context %v only", err, tc.want)
			}
		})
	}
}

func TestAssessmentInternalCRMTimeoutRemainsSourceUnavailable(t *testing.T) {
	f, s := setup()
	f.crmErr = errors.Join(ports.ErrCRMSourceUnavailable, context.DeadlineExceeded)
	ctx := context.Background()
	_, err := s.Assess(ctx, "c", f.site.ID, nil)
	if !errors.Is(err, ports.ErrCRMSourceUnavailable) || !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil || errors.Is(err, client.ErrCRMNotFound) {
		t.Fatalf("error %v, context error %v", err, ctx.Err())
	}
}
func TestCreateChecksAssessmentRuleVersionBeforeSourceReads(t *testing.T) {
	for _, tc := range []struct {
		name        string
		ruleVersion int
		want        error
		calls       []string
	}{
		{name: "previous", ruleVersion: 5, want: ErrAssessmentStale},
		{name: "current", ruleVersion: 6, calls: []string{"crm", "site", "lookup", "save"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, s := setup()
			ctx := t.Context()
			token, err := s.tokens.Issue(ctx, ports.TokenClaims{
				CRMID:        f.crm.ID,
				SiteID:       f.site.ID,
				Fingerprint:  s.tokens.Fingerprint(f.crm, f.site),
				IssuedAt:     f.now,
				ExpiresAt:    f.now.Add(ports.TokenTTL),
				TokenVersion: ports.TokenVersion,
				RuleVersion:  tc.ruleVersion,
			})
			if err != nil {
				t.Fatal(err)
			}
			result, err := s.CreateLink(ctx, f.crm.ID, f.site.ID, &token, false, "")
			if !errors.Is(err, tc.want) || !slices.Equal(f.calls, tc.calls) {
				t.Fatalf("err=%v calls=%v, want %v %v", err, f.calls, tc.want, tc.calls)
			}
			if tc.want != nil {
				assertNoCreate(t, f, result)
			} else if result.CRMID != f.crm.ID || result.SiteID != f.site.ID || f.decision.RuleVersion != 6 || f.decision.Confirmation != nil {
				t.Fatalf("ready save: result=%+v decision=%+v", result, f.decision)
			}
		})
	}
}

func assertNoCreate(t *testing.T, f *fixture, result link.ClientLink) {
	t.Helper()
	if result != (link.ClientLink{}) || f.decision != (link.Decision{}) || f.write != (ports.LinkWrite{}) || f.legacyCreateCalls != 0 || slices.Contains(f.calls, "save") || slices.Contains(f.calls, "legacy_create") {
		t.Fatalf("rejected save wrote a link or audit: result=%+v decision=%+v write=%+v calls=%v", result, f.decision, f.write, f.calls)
	}
}

func TestCreateRechecksAndAudits(t *testing.T) {
	const text = "Тестов Иван, дата рождения 03.02.2001. "
	limitReason := "  " + text + strings.Repeat("я", 1000-len([]rune(text))) + "  "
	for _, tc := range []struct {
		name             string
		ready            bool
		alter            func(*fixture, *string)
		otherSite        bool
		without, confirm bool
		reason           string
		want             error
		calls            []string
	}{
		{name: "legacy", ready: true, without: true, want: ErrAssessmentTokenRequired, calls: []string{}},
		{name: "manual", confirm: true, reason: "  Проверено  "},
		{name: "unicode limit", confirm: true, reason: limitReason},
		{name: "missing token", without: true, confirm: true, reason: "Проверено", want: ErrAssessmentTokenRequired, calls: []string{}},
		{name: "ready empty token", ready: true, alter: func(_ *fixture, p *string) { *p = "" }, want: ErrAssessmentTokenRequired, calls: []string{}},
		{name: "ready whitespace token", ready: true, alter: func(_ *fixture, p *string) { *p = "   " }, want: ErrAssessmentTokenRequired, calls: []string{}},
		{name: "confirmation empty token", confirm: true, alter: func(_ *fixture, p *string) { *p = "" }, want: ErrAssessmentTokenRequired, calls: []string{}},
		{name: "confirmation whitespace token", confirm: true, alter: func(_ *fixture, p *string) { *p = "   " }, want: ErrAssessmentTokenRequired, calls: []string{}},
		{name: "foreign pair", ready: true, otherSite: true, want: ports.ErrInvalidAssessmentToken, calls: []string{}},
		{name: "bad signature", ready: true, alter: func(_ *fixture, p *string) { *p += "AAA" }, want: ports.ErrInvalidAssessmentToken, calls: []string{}},
		{name: "empty reason", confirm: true},
		{name: "NUL in reason", confirm: true, reason: "до\x00после", want: ErrInvalidConfirmation},
		{name: "CRM became occupied", ready: true, alter: func(f *fixture, _ *string) { f.crmBusy = true }, want: link.ErrCRMAlreadyLinked},
		{name: "not confirmed", want: ErrConfirmationRequired},
		{name: "blank reason", confirm: true, reason: "\u2003"},
		{name: "long reason", confirm: true, reason: strings.Repeat("я", 1001), want: ErrInvalidConfirmation},
		{name: "ready confirmed", ready: true, confirm: true, want: ErrInvalidConfirmation},
		{name: "ready reason", ready: true, reason: "Проверено", want: ErrInvalidConfirmation},
		{name: "invalid before reading", ready: true, alter: func(f *fixture, p *string) { *p = ""; f.crmErr = client.ErrCRMNotFound }, want: ErrAssessmentTokenRequired, calls: []string{}},
		{name: "expired", ready: true, alter: func(f *fixture, _ *string) { f.now = f.now.Add(ports.TokenTTL) }, want: ports.ErrAssessmentExpired, calls: []string{}},
		{name: "missing before stale", alter: func(f *fixture, _ *string) { f.siteErr = client.ErrSiteNotFound }, want: client.ErrSiteNotFound, calls: []string{"crm", "site"}},
		{name: "invalid source", alter: func(f *fixture, _ *string) { f.crmErr = client.ErrInvalidSourceData }, want: client.ErrInvalidSourceData, calls: []string{"crm"}},
		{name: "cosmetic before occupied", alter: func(f *fixture, _ *string) { f.crm.SourceFullName = "ТЕСТОВ Иван"; f.crmBusy = true }, want: ErrAssessmentStale, calls: []string{"crm", "site"}},
		{name: "became ready", alter: func(f *fixture, _ *string) {
			f.site.ShortName = f.crm.FirstName
			f.site.FullName = "Иван Тестов"
		}, want: ErrAssessmentStale, calls: []string{"crm", "site"}},
		{name: "occupied before confirmation", alter: func(f *fixture, _ *string) { f.siteBusy = true }, want: link.ErrSiteAlreadyLinked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, s := setup()
			ctx := context.Background()
			if !tc.ready {
				f.site.ShortName = "Ваня"
			}
			r, err := s.Assess(ctx, "c", 9007199254740993, nil)
			if err != nil || r.Token == nil {
				t.Fatalf("assessment: %v", err)
			}
			wantStatus := matcher.StatusRequiresConfirmation
			if tc.ready {
				wantStatus = matcher.StatusReady
			}
			if r.Status != wantStatus {
				t.Fatalf("assessment status %s, want %s", r.Status, wantStatus)
			}
			tok := r.Token
			if tc.without {
				tok = nil
			}
			if tc.alter != nil {
				tc.alter(f, tok)
			}
			f.calls = nil
			siteID := f.site.ID
			if tc.otherSite {
				siteID++
			}
			result, err := s.CreateLink(ctx, " c ", siteID, tok, tc.confirm, tc.reason)
			calls := tc.calls
			if calls == nil {
				calls = []string{"crm", "site", "lookup"}
				if tc.want == nil {
					calls = append(calls, "save")
				}
			}
			if !errors.Is(err, tc.want) || !slices.Equal(f.calls, calls) {
				t.Fatalf("err=%v calls=%v, want %v %v", err, f.calls, tc.want, calls)
			}
			if tc.want != nil {
				assertNoCreate(t, f, result)
			} else {
				if result.CRMID != f.crm.ID || result.SiteID != f.site.ID || f.decision.RuleVersion != 6 {
					t.Fatalf("save: result=%+v decision=%+v", result, f.decision)
				}
				audit := f.decision.Confirmation
				if tc.ready {
					if audit != nil {
						t.Fatal("unexpected audit")
					}
				} else if audit == nil || audit.Reason != strings.TrimSpace(tc.reason) || !audit.At.Equal(f.now) || !slices.Equal(audit.Codes, []string{"name:alias_match"}) {
					t.Fatalf("audit: %+v", audit)
				}
			}
		})
	}
}

func TestCreateRechecksAssessmentFingerprint(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*fixture)
		stale  bool
	}{
		{"SITE FullName whitespace", func(f *fixture) { f.site.FullName = " Иван  Тестов " }, true},
		{"SITE Birthday", func(f *fixture) { f.site.Birthday = &client.Date{Year: 2001, Month: 2, Day: 4} }, true},
		{"CRM SourceFullName", func(f *fixture) { f.crm.SourceFullName = "Тестов Пётр" }, true},
		{"CRM LastName", func(f *fixture) { f.crm.LastName = "ТЕСТОВ" }, false},
		{"CRM FirstName", func(f *fixture) { f.crm.FirstName = "Пётр" }, false},
		{"CRM Patronymic", func(f *fixture) { f.crm.Patronymic = "Петрович" }, false},
		{"CRM Birthday", func(f *fixture) { f.crm.Birthday = &client.Date{Year: 2001, Month: 2, Day: 4} }, true},
		{"CRM Clinic", func(f *fixture) { f.crm.Clinic = "Тестовая клиника" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, s := setup()
			f.crm.SourceFullName = "Тестов Иван"
			f.site.FullName = "Иван Тестов"
			a, err := s.Assess(t.Context(), f.crm.ID, f.site.ID, nil)
			if err != nil || a.Status != matcher.StatusReady || a.Token == nil {
				t.Fatalf("assessment status=%s err=%v", a.Status, err)
			}
			claims, err := s.tokens.Verify(t.Context(), *a.Token, f.crm.ID, f.site.ID)
			if err != nil || claims.TokenVersion != 2 || claims.RuleVersion != 6 {
				t.Fatalf("token version=%d rule version=%d err=%v", claims.TokenVersion, claims.RuleVersion, err)
			}
			tc.change(f)
			unstructured, first, last := shared.ParseTitle(f.site.FullName)
			if unstructured != f.site.UnstructuredName || first != f.site.ShortName || last != f.site.LastName {
				t.Fatal("fixture changed the parsed SITE title")
			}
			if changed := claims.Fingerprint != s.tokens.Fingerprint(f.crm, f.site); changed != tc.stale {
				t.Fatalf("fingerprint changed=%v, want %v", changed, tc.stale)
			}
			f.calls = nil
			result, err := s.CreateLink(t.Context(), f.crm.ID, f.site.ID, a.Token, false, "")
			if tc.stale {
				if !errors.Is(err, ErrAssessmentStale) || !slices.Equal(f.calls, []string{"crm", "site"}) {
					t.Fatalf("stale save: err=%v calls=%v", err, f.calls)
				}
				assertNoCreate(t, f, result)
			} else if err != nil || result.CRMID != f.crm.ID || result.SiteID != f.site.ID || f.decision.RuleVersion != 6 || f.decision.Confirmation != nil {
				t.Fatalf("fresh save: result=%+v decision=%+v err=%v", result, f.decision, err)
			}
		})
	}
}

func (*fixture) RevokeLink(context.Context, uuid.UUID, string, string) error {
	panic("unexpected revoke")
}
func (*fixture) ReplaceLink(context.Context, uuid.UUID, ports.LinkWrite, string) (link.ClientLink, error) {
	panic("unexpected replace")
}

func (f *fixture) LinkByID(_ context.Context, id uuid.UUID) (link.ClientLink, error) {
	f.calls = append(f.calls, "link")
	for _, row := range f.links {
		if row.ID == id {
			return row, nil
		}
	}
	return link.ClientLink{}, link.ErrNotFound
}
func (f *fixture) LookupExcluding(_ context.Context, id uuid.UUID, crmID string, siteID int64) (bool, bool, error) {
	f.calls = append(f.calls, "excluding")
	var crm, site bool
	for _, row := range f.links {
		if row.ID != id {
			crm = crm || row.CRMID == crmID
			site = site || row.SiteID == siteID
		}
	}
	return crm, site, nil
}

func TestAssessmentReplacement(t *testing.T) {
	old := uuid.New()
	other := uuid.New()
	for _, tc := range []struct {
		name, crm string
		site      int64
		extra     []link.ClientLink
		reasons   []string
		missing   bool
	}{
		{name: "new CRM", crm: "new", site: 500},
		{name: "new SITE", crm: "old", site: 501},
		{name: "same pair", crm: "old", site: 500},
		{name: "both new", crm: "new", site: 501},
		{name: "other CRM", crm: "new", site: 500, extra: []link.ClientLink{{ID: other, CRMID: "new", SiteID: 501}}, reasons: []string{"crm_already_linked"}},
		{name: "other SITE", crm: "old", site: 501, extra: []link.ClientLink{{ID: other, CRMID: "new", SiteID: 501}}, reasons: []string{"site_already_linked"}},
		{name: "both occupied", crm: "new", site: 502, extra: []link.ClientLink{{ID: other, CRMID: "new", SiteID: 502}}, reasons: []string{"crm_already_linked", "site_already_linked"}},
		{name: "missing link", crm: "new", site: 500, missing: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, s := setup()
			f.crm.ID, f.site.ID = tc.crm, tc.site
			f.links = append([]link.ClientLink{{ID: old, CRMID: "old", SiteID: 500}}, tc.extra...)
			id := old
			if tc.missing {
				id = uuid.New()
			}
			tokens := &countingAssessmentToken{AssessmentToken: s.tokens}
			s.tokens = tokens
			result, err := s.Assess(t.Context(), tc.crm, tc.site, &id)
			if tc.missing {
				if !errors.Is(err, link.ErrNotFound) || !slices.Equal(f.calls, []string{"link"}) || tokens.issueCalls != 0 || result.Token != nil {
					t.Fatal("missing link must stop before source reads and token issuance")
				}
				return
			}
			if err != nil || !slices.Equal(f.calls, []string{"link", "crm", "site", "excluding"}) || !slices.Equal(result.BlockedReasons, tc.reasons) {
				t.Fatalf("unexpected assessment: %v, calls %v, reasons %v", err, f.calls, result.BlockedReasons)
			}
			if len(tc.reasons) > 0 {
				if result.Status != matcher.StatusBlocked || result.Token != nil || tokens.issueCalls != 0 {
					t.Fatal("occupied pair was not blocked")
				}
				return
			}
			if result.Status == matcher.StatusBlocked || result.Token == nil || tokens.issueCalls != 1 {
				t.Fatal("replacement did not issue a token")
			}
			claims, err := tokens.Verify(t.Context(), *result.Token, tc.crm, tc.site)
			if err != nil || claims.TokenVersion != ports.TokenVersion || claims.RuleVersion != matcher.RuleVersion || claims.Fingerprint != tokens.Fingerprint(f.crm, f.site) || !claims.ExpiresAt.Equal(f.now.Add(ports.TokenTTL)) {
				t.Fatal("replacement token contract changed")
			}
		})
	}
}

func TestAssessmentReplacementMissingSources(t *testing.T) {
	f, s := setup()
	id := uuid.New()
	f.links = []link.ClientLink{{ID: id, CRMID: "old", SiteID: 500}}
	f.crmErr = client.ErrCRMNotFound
	f.siteErr = client.ErrSiteNotFound
	tokens := &countingAssessmentToken{AssessmentToken: s.tokens}
	s.tokens = tokens
	result, err := s.Assess(t.Context(), "new", 500, &id)
	if err != nil || result.Status != matcher.StatusBlocked || !slices.Equal(result.BlockedReasons, []string{"crm_not_found", "site_not_found"}) || !slices.Equal(f.calls, []string{"link", "crm", "site"}) || result.Token != nil || tokens.issueCalls != 0 {
		t.Fatal("missing sources must block replacement assessment before occupancy lookup")
	}
}
