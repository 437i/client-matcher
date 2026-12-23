package services

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
	"github.com/google/uuid"
)

type correctionRepo struct {
	*fixture
	calls          int
	id             uuid.UUID
	actor, comment string
	write          ports.LinkWrite
	err            error
	created        link.ClientLink
}

func (r *correctionRepo) RevokeLink(_ context.Context, id uuid.UUID, actor, comment string) error {
	r.calls++
	r.id, r.actor, r.comment = id, actor, comment
	return r.err
}
func (r *correctionRepo) ReplaceLink(_ context.Context, id uuid.UUID, write ports.LinkWrite, comment string) (link.ClientLink, error) {
	r.calls++
	r.id, r.write, r.comment = id, write, comment
	return r.created, r.err
}

func TestRevokeLink(t *testing.T) {
	for _, tc := range []struct {
		name, comment   string
		nilID, canceled bool
		repoErr, want   error
		calls           int
	}{
		{name: "success", comment: "  исправление  ", calls: 1},
		{name: "empty", calls: 1},
		{name: "limit", comment: strings.Repeat("я", 1000), calls: 1},
		{name: "not found", repoErr: link.ErrNotFound, want: link.ErrNotFound, calls: 1},
		{name: "too long", comment: strings.Repeat("я", 1001), want: ErrInvalidComment},
		{name: "NUL", comment: "a\x00b", want: ErrInvalidComment},
		{name: "nil ID", nilID: true, want: ErrInvalidID},
		{name: "canceled", canceled: true, want: context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, s := setup()
			r := &correctionRepo{fixture: f, err: tc.repoErr}
			s.linkRepo = r
			id := uuid.New()
			if tc.nilID {
				id = uuid.Nil
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.canceled {
				cancel()
			}
			err := s.RevokeLink(ctx, id, tc.comment)
			if !errors.Is(err, tc.want) || r.calls != tc.calls {
				t.Fatalf("err=%v calls=%d", err, r.calls)
			}
			if r.calls != 0 && (r.id != id || r.actor != "" || r.comment != strings.TrimSpace(tc.comment)) {
				t.Fatal("unexpected revoke arguments")
			}
		})
	}
}

func TestReplaceLinkDetails(t *testing.T) {
	f, s := setup()
	a, err := s.Assess(t.Context(), f.crm.ID, f.site.ID, nil)
	if err != nil || a.Token == nil {
		t.Fatalf("assessment: %v", err)
	}
	f.calls = nil
	f.crmBusy = true
	f.siteBusy = true
	r := &correctionRepo{fixture: f, created: link.ClientLink{ID: uuid.New(), CRMID: f.crm.ID, SiteID: f.site.ID}}
	s.linkRepo = r
	oldID := uuid.New()
	details, err := s.ReplaceLinkDetails(t.Context(), oldID, "  "+f.crm.ID+"  ", f.site.ID, a.Token, false, "", " note ")
	if err != nil || details.Link != r.created || details.CRM == nil || details.CRM.ID != f.crm.ID {
		t.Fatalf("details=%+v err=%v", details, err)
	}
	if r.calls != 1 || r.id != oldID || r.comment != "note" || r.write.ActorRef != "" || r.write.AutomaticLease != nil || r.write.SourceKey != "" || r.write.Decision != (link.Decision{CRMID: f.crm.ID, SiteID: f.site.ID, RuleVersion: matcher.RuleVersion}) || !slices.Equal(f.calls, []string{"crm", "site"}) {
		t.Fatalf("unexpected write=%+v calls=%v", r.write, f.calls)
	}
}

func TestReplaceLinkValidation(t *testing.T) {
	for _, tc := range []struct {
		name                                                                                        string
		nilID, blankCRM, missingToken, blankToken, staleRule, staleFingerprint, mismatch, confirmed bool
		reason, comment                                                                             string
		repoErr, want                                                                               error
		calls                                                                                       int
	}{
		{name: "nil ID", nilID: true, want: ErrInvalidID},
		{name: "blank CRM", blankCRM: true, want: ErrInvalidID},
		{name: "missing token", missingToken: true, want: ErrAssessmentTokenRequired},
		{name: "blank token", blankToken: true, want: ErrAssessmentTokenRequired},
		{name: "old rule", staleRule: true, want: ErrAssessmentStale},
		{name: "stale fingerprint", staleFingerprint: true, want: ErrAssessmentStale},
		{name: "confirmation required", mismatch: true, want: ErrConfirmationRequired},
		{name: "long reason", mismatch: true, confirmed: true, reason: strings.Repeat("я", 1001), want: ErrInvalidConfirmation},
		{name: "NUL reason", mismatch: true, confirmed: true, reason: "a\x00b", want: ErrInvalidConfirmation},
		{name: "unexpected confirmation", confirmed: true, want: ErrInvalidConfirmation},
		{name: "long comment", comment: strings.Repeat("я", 1001), want: ErrInvalidComment},
		{name: "NUL comment", comment: "a\x00b", want: ErrInvalidComment},
		{name: "CRM conflict", repoErr: link.ErrCRMAlreadyLinked, want: link.ErrCRMAlreadyLinked, calls: 1},
		{name: "SITE conflict", repoErr: link.ErrSiteAlreadyLinked, want: link.ErrSiteAlreadyLinked, calls: 1},
		{name: "stale old ID", repoErr: link.ErrNotFound, want: link.ErrNotFound, calls: 1},
		{name: "confirmed", mismatch: true, confirmed: true, reason: " сверено ", calls: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, s := setup()
			if tc.mismatch {
				f.crm.SourceFullName = "Тестов Пётр"
			}
			rule := matcher.RuleVersion
			if tc.staleRule {
				rule--
			}
			token, err := s.tokens.Issue(t.Context(), ports.TokenClaims{CRMID: f.crm.ID, SiteID: f.site.ID, Fingerprint: s.tokens.Fingerprint(f.crm, f.site), IssuedAt: f.now, ExpiresAt: f.now.Add(ports.TokenTTL), TokenVersion: ports.TokenVersion, RuleVersion: rule})
			if err != nil {
				t.Fatal(err)
			}
			if tc.staleFingerprint {
				f.crm.SourceFullName = "Другой Иван"
			}
			var tokenPtr *string = &token
			if tc.missingToken {
				tokenPtr = nil
			}
			if tc.blankToken {
				token = "  "
			}
			id := uuid.New()
			if tc.nilID {
				id = uuid.Nil
			}
			crmID := f.crm.ID
			if tc.blankCRM {
				crmID = "  "
			}
			r := &correctionRepo{fixture: f, err: tc.repoErr, created: link.ClientLink{ID: uuid.New(), CRMID: f.crm.ID, SiteID: f.site.ID}}
			s.linkRepo = r
			result, err := s.ReplaceLink(t.Context(), id, crmID, f.site.ID, tokenPtr, tc.confirmed, tc.reason, tc.comment)
			if !errors.Is(err, tc.want) || r.calls != tc.calls || slices.Contains(f.calls, "lookup") || slices.Contains(f.calls, "save") || f.legacyCreateCalls != 0 {
				t.Fatalf("err=%v calls=%d source calls=%v", err, r.calls, f.calls)
			}
			if tc.want != nil {
				if result != (link.ClientLink{}) {
					t.Fatal("unexpected result")
				}
				return
			}
			audit := r.write.Decision.Confirmation
			if result != r.created || audit == nil || audit.Reason != strings.TrimSpace(tc.reason) || !audit.At.Equal(f.now) || !slices.Equal(audit.Codes, matcher.Assess(f.crm, f.site).ConfirmationCodes()) {
				t.Fatalf("unexpected confirmation: %+v", audit)
			}
		})
	}
}
