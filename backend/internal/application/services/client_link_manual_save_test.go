package services

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
)

func TestCreateLinkManualSaveUsesSaveLink(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ready      bool
		confirmed  bool
		reason     string
		wantReason string
	}{
		{name: "ready", ready: true},
		{name: "requires confirmation", confirmed: true, reason: "  Проверено  ", wantReason: "Проверено"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, s := setup()
			if !tc.ready {
				f.site.ShortName = "Ваня"
			}
			assessment, err := s.Assess(t.Context(), "c", f.site.ID, nil)
			if err != nil || assessment.Token == nil {
				t.Fatalf("assessment=%+v err=%v", assessment, err)
			}
			f.calls = nil
			details, err := s.CreateLinkDetails(t.Context(), " c ", f.site.ID, assessment.Token, tc.confirmed, tc.reason)
			if err != nil {
				t.Fatal(err)
			}
			if details.CRM == nil || *details.CRM != f.crm || details.Link.CRMID != "c" || details.Link.SiteID != f.site.ID {
				t.Fatalf("details=%+v", details)
			}
			if !slices.Equal(f.calls, []string{"crm", "site", "lookup", "save"}) || f.legacyCreateCalls != 0 {
				t.Fatalf("calls=%v legacy create calls=%d", f.calls, f.legacyCreateCalls)
			}
			if f.write.AutomaticLease != nil || f.write.SourceKey != "" || f.write.ActorRef != "" || f.write.Decision.CRMID != "c" || f.write.Decision.SiteID != f.site.ID || f.write.Decision.RuleVersion != matcher.RuleVersion {
				t.Fatalf("write=%+v", f.write)
			}
			confirmation := f.write.Decision.Confirmation
			if tc.ready {
				if confirmation != nil {
					t.Fatalf("unexpected confirmation: %+v", confirmation)
				}
				return
			}
			wantCodes := matcher.Assess(f.crm, f.site).ConfirmationCodes()
			if confirmation == nil || confirmation.Reason != tc.wantReason || !confirmation.At.Equal(f.now) || !slices.Equal(confirmation.Codes, wantCodes) {
				t.Fatalf("confirmation=%+v want codes=%v", confirmation, wantCodes)
			}
		})
	}
}

func TestCreateLinkOccupiedBeforeConfirmationDoesNotSave(t *testing.T) {
	for _, tc := range []struct {
		name     string
		crmBusy  bool
		siteBusy bool
		want     error
	}{
		{name: "CRM occupied", crmBusy: true, want: link.ErrCRMAlreadyLinked},
		{name: "SITE occupied", siteBusy: true, want: link.ErrSiteAlreadyLinked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, s := setup()
			f.site.ShortName = "Ваня"
			assessment, err := s.Assess(t.Context(), "c", f.site.ID, nil)
			if err != nil || assessment.Token == nil {
				t.Fatalf("assessment=%+v err=%v", assessment, err)
			}
			f.calls = nil
			f.write = ports.LinkWrite{}
			f.crmBusy, f.siteBusy = tc.crmBusy, tc.siteBusy
			result, err := s.CreateLink(t.Context(), "c", f.site.ID, assessment.Token, false, "")
			if !errors.Is(err, tc.want) {
				t.Fatalf("err=%v want=%v", err, tc.want)
			}
			if result != (link.ClientLink{}) || !slices.Equal(f.calls, []string{"crm", "site", "lookup"}) || f.write != (ports.LinkWrite{}) || f.legacyCreateCalls != 0 {
				t.Fatalf("result=%+v calls=%v write=%+v legacy=%d", result, f.calls, f.write, f.legacyCreateCalls)
			}
		})
	}
}

func TestCreateLinkSaveLinkErrorsPropagated(t *testing.T) {
	for _, want := range []error{link.ErrCRMAlreadyLinked, link.ErrSiteAlreadyLinked, context.Canceled, context.DeadlineExceeded, errors.New("synthetic save failure")} {
		t.Run(want.Error(), func(t *testing.T) {
			f, s := setup()
			assessment, err := s.Assess(t.Context(), "c", f.site.ID, nil)
			if err != nil || assessment.Token == nil {
				t.Fatalf("assessment=%+v err=%v", assessment, err)
			}
			f.calls = nil
			f.saveErr = want
			result, err := s.CreateLink(t.Context(), "c", f.site.ID, assessment.Token, false, "")
			if !errors.Is(err, want) || result != (link.ClientLink{}) {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if !slices.Equal(f.calls, []string{"crm", "site", "lookup", "save"}) || f.legacyCreateCalls != 0 {
				t.Fatalf("calls=%v legacy=%d", f.calls, f.legacyCreateCalls)
			}
		})
	}
}

func TestCreateLinkCanceledContextDoesNotSave(t *testing.T) {
	f, s := setup()
	assessment, err := s.Assess(t.Context(), "c", f.site.ID, nil)
	if err != nil || assessment.Token == nil {
		t.Fatalf("assessment=%+v err=%v", assessment, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	f.lookupCancel = cancel
	f.calls = nil
	f.write = ports.LinkWrite{}
	result, err := s.CreateLinkDetails(ctx, "c", f.site.ID, assessment.Token, false, "")
	if !errors.Is(err, context.Canceled) || result != (LinkDetails{}) {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	if !slices.Equal(f.calls, []string{"crm", "site", "lookup"}) || f.write != (ports.LinkWrite{}) || f.legacyCreateCalls != 0 {
		t.Fatalf("calls=%v write=%+v legacy=%d", f.calls, f.write, f.legacyCreateCalls)
	}
}

func TestCreateLinkHistoricalRecordWithoutCase(t *testing.T) {
	f, s := setup()
	assessment, err := s.Assess(t.Context(), "c", f.site.ID, nil)
	if err != nil || assessment.Token == nil {
		t.Fatalf("assessment=%+v err=%v", assessment, err)
	}
	f.calls = nil
	details, err := s.CreateLinkDetails(t.Context(), "c", f.site.ID, assessment.Token, false, "")
	if err != nil || details.Link.CRMID != "c" || details.Link.SiteID != f.site.ID {
		t.Fatalf("details=%+v err=%v", details, err)
	}
	if f.write.Decision.CRMID != "c" || f.write.Decision.SiteID != f.site.ID || f.legacyCreateCalls != 0 {
		t.Fatalf("write=%+v legacy=%d", f.write, f.legacyCreateCalls)
	}
}
