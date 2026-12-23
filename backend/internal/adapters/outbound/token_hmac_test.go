package outbound

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	crmcsv "github.com/437i/client-matcher/backend/internal/adapters/outbound/crm/csv"
	"github.com/437i/client-matcher/backend/internal/adapters/outbound/site/shared"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/application/services"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
	"github.com/google/uuid"
)

type testClock struct{ now time.Time }

func (c *testClock) Now() time.Time { return c.now }

func TestAssessmentToken(t *testing.T) {
	ctx := context.Background()
	clock := &testClock{time.Unix(1000, 0).UTC()}
	key := [32]byte{1}
	codec := NewHMACToken(key, clock)
	other := NewHMACToken([32]byte{2}, clock)
	crm := client.CRMClient{ID: "crm", SourceFullName: "Синтетическое Имя", Birthday: &client.Date{Year: 2001, Month: 2, Day: 3}}
	site := client.SiteClient{ID: 9007199254740993}
	fp := codec.Fingerprint(crm, site)
	if codec.signingKey == codec.fingerprintKey || fp == other.Fingerprint(crm, site) || fp != digest(codec.fingerprintKey, sourceBytes(crm, site)) {
		t.Fatal("key separation")
	}
	changed := crm
	changed.Birthday = nil
	if fp == codec.Fingerprint(changed, site) {
		t.Fatal("nil date must differ")
	}
	left, right := crm, crm
	left.SourceFullName, left.ID = "аб", "в"
	right.SourceFullName, right.ID = "а", "бв"
	if bytes.Equal(sourceBytes(left, site), sourceBytes(right, site)) {
		t.Fatal("ambiguous encoding")
	}
	claims := ports.TokenClaims{CRMID: crm.ID, SiteID: site.ID, Fingerprint: fp, IssuedAt: clock.now, ExpiresAt: clock.now.Add(5 * time.Minute), TokenVersion: ports.TokenVersion, RuleVersion: 2}
	token, err := codec.Issue(ctx, claims)
	if err != nil {
		t.Fatal(err)
	}
	raw, sig, _ := strings.Cut(token, ".")
	payload, err := encoding.DecodeString(raw)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(payload, []byte(crm.SourceFullName)) || bytes.Contains(payload, []byte(crm.Birthday.String())) {
		t.Fatal("source fields in claims")
	}
	got, err := codec.Verify(ctx, token, crm.ID, site.ID)
	if err != nil || got.SiteID != site.ID || got.Fingerprint != fp || got.RuleVersion != 2 {
		t.Fatalf("verify: %v", err)
	}
	for _, tc := range []struct {
		name, token, crm string
		site             int64
		codec            *HMACToken
	}{
		{"signature", raw + ".A" + sig, crm.ID, site.ID, codec},
		{"wrong crm", token, "wrong", site.ID, codec}, {"wrong site", token, crm.ID, site.ID + 1, codec},
		{"other key", token, crm.ID, site.ID, other}, {"size", strings.Repeat("a", 4097), crm.ID, site.ID, codec},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := tc.codec.Verify(ctx, tc.token, tc.crm, tc.site); !errors.Is(err, ports.ErrInvalidAssessmentToken) {
				t.Fatalf("verify: %v", err)
			}
		})
	}

	legacy := bytes.Replace(payload, []byte(`"site_id":9007199254740993`), []byte(`"site_id":"9007199254740993"`), 1)
	legacy = bytes.Replace(legacy, []byte(`"token_version":2`), []byte(`"token_version":1`), 1)
	legacySignature := digest(codec.signingKey, legacy)
	if _, err := codec.Verify(ctx, encoding.EncodeToString(legacy)+"."+encoding.EncodeToString(legacySignature[:]), crm.ID, site.ID); !errors.Is(err, ports.ErrInvalidAssessmentToken) {
		t.Fatalf("legacy token: %v", err)
	}
	claims.TokenVersion++
	unknown, err := codec.Issue(ctx, claims)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = codec.Verify(ctx, unknown, crm.ID, site.ID); !errors.Is(err, ports.ErrInvalidAssessmentToken) {
		t.Fatalf("version: %v", err)
	}
	clock.now = clock.now.Add(5*time.Minute - time.Nanosecond)
	if _, err = codec.Verify(ctx, token, crm.ID, site.ID); err != nil {
		t.Fatal(err)
	}
	clock.now = clock.now.Add(time.Nanosecond)
	if _, err = codec.Verify(ctx, token, crm.ID, site.ID); !errors.Is(err, ports.ErrAssessmentExpired) {
		t.Fatalf("expiry: %v", err)
	}
}

func TestAssessmentTokenFingerprintIncludesRawSiteFullName(t *testing.T) {
	codec := NewHMACToken([32]byte{1}, &testClock{})
	crm := client.CRMClient{ID: "crm"}
	site := client.SiteClient{ID: 1, FullName: "Иван Иванов", ShortName: "Иван", LastName: "Иванов"}
	snapshot := sourceBytes(crm, site)
	fingerprint := codec.Fingerprint(crm, site)

	for _, tc := range []struct {
		name     string
		fullName string
	}{
		{name: "whitespace only", fullName: " Иван  Иванов "},
		{name: "different name", fullName: "Пётр Иванов"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := site
			changed.FullName = tc.fullName
			if bytes.Equal(snapshot, sourceBytes(crm, changed)) {
				t.Error("changing only SITE FullName must change source bytes")
			}
			if fingerprint == codec.Fingerprint(crm, changed) {
				t.Error("changing only SITE FullName must change fingerprint")
			}
		})
	}
}

func TestPreviousCSVSnapshotTokenIsStale(t *testing.T) {
	clock := &testClock{time.Unix(1000, 0).UTC()}
	codec := NewHMACToken([32]byte{1}, clock)
	crm, err := crmcsv.NewCSVCRMRepo("crm/csv/testdata/stage0/crm.csv")
	if err != nil {
		t.Fatal(err)
	}
	candidates, err := crm.Search(t.Context(), "Иван", ports.CRMSearchOptions{Limit: 1})
	if err != nil || len(candidates) != 1 {
		t.Fatalf("CSV candidate: %v", err)
	}
	record, err := crm.GetByID(t.Context(), candidates[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	site := client.SiteClient{ID: 1, Birthday: record.Birthday}
	links := &snapshotLinks{}
	svc := services.NewClientLinkService(crm, snapshotSite{site}, links, codec, clock)
	old, err := codec.Issue(t.Context(), ports.TokenClaims{CRMID: record.ID, SiteID: 1, Fingerprint: codec.Fingerprint(record, site), IssuedAt: clock.now, ExpiresAt: clock.now.Add(ports.TokenTTL), TokenVersion: ports.TokenVersion, RuleVersion: 5})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateLink(t.Context(), record.ID, 1, &old, false, ""); !errors.Is(err, services.ErrAssessmentStale) || links.created != 0 {
		t.Fatalf("old token: %v, writes %d", err, links.created)
	}
	fresh, err := svc.Assess(t.Context(), record.ID, 1, nil)
	if err != nil || fresh.Token == nil {
		t.Fatalf("fresh assessment: %v", err)
	}
	reason := ""
	if fresh.ConfirmationRequired {
		reason = "Проверено"
	}
	if _, err := svc.CreateLink(t.Context(), record.ID, 1, fresh.Token, fresh.ConfirmationRequired, reason); err != nil || links.created != 1 {
		t.Fatalf("fresh token: %v, writes %d", err, links.created)
	}
	changed := record
	changed.SourceFullName = " Иван Иванов "
	changedFormatting := changed
	changedFormatting.SourceFullName = "Иван Иванов"
	if codec.Fingerprint(changed, site) == codec.Fingerprint(changedFormatting, site) {
		t.Fatal("raw title formatting must affect the fingerprint")
	}
}

type snapshotSite struct{ record client.SiteClient }

func (s snapshotSite) GetByID(context.Context, int64) (client.SiteClient, error) {
	return s.record, nil
}

type snapshotLinks struct{ created int }

func (*snapshotLinks) LookupBySourceIDs(context.Context, string, int64) (bool, bool, error) {
	return false, false, nil
}
func (*snapshotLinks) Create(context.Context, link.Decision) (link.ClientLink, error) {
	panic("unexpected legacy create")
}
func (s *snapshotLinks) SaveLink(_ context.Context, w ports.LinkWrite) (link.ClientLink, error) {
	s.created++
	return link.ClientLink{CRMID: w.Decision.CRMID, SiteID: w.Decision.SiteID}, nil
}
func (*snapshotLinks) WasPairRevoked(context.Context, int64, string) (bool, error) {
	return false, nil
}
func (*snapshotLinks) List(context.Context) ([]link.ClientLink, error) { return nil, nil }

// published is present in the SITE row but outside the adapter's read projection.
type publishedSiteRow struct {
	id        int64
	title     string
	birthday  *client.Date
	published bool
}

func (r *publishedSiteRow) GetByID(context.Context, int64) (client.SiteClient, error) {
	unstructured, first, last := shared.ParseTitle(r.title)
	return client.SiteClient{ID: r.id, FullName: r.title, UnstructuredName: unstructured, ShortName: first, LastName: last, Birthday: r.birthday}, nil
}

func TestAssessmentTokenIgnoresSitePublished(t *testing.T) {
	crm, err := crmcsv.NewCSVCRMRepo("crm/csv/testdata/stage0/crm.csv")
	if err != nil {
		t.Fatal(err)
	}
	records, err := crm.Search(t.Context(), "Иван", ports.CRMSearchOptions{Limit: 1})
	if err != nil || len(records) != 1 {
		t.Fatalf("synthetic CRM fixture: %v", err)
	}
	record, err := crm.GetByID(t.Context(), records[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Fields(record.SourceFullName)
	if len(parts) < 2 {
		t.Fatalf("invalid fixture title: %q", record.SourceFullName)
	}
	site := &publishedSiteRow{id: 1, title: parts[1] + " " + parts[0], birthday: record.Birthday, published: true}
	clock := &testClock{now: time.Unix(1000, 0).UTC()}
	codec := NewHMACToken([32]byte{1}, clock)
	links := &snapshotLinks{}
	svc := services.NewClientLinkService(crm, site, links, codec, clock)
	a, err := svc.Assess(t.Context(), record.ID, site.id, nil)
	if err != nil || a.Token == nil || a.Status != matcher.StatusReady {
		t.Fatalf("assessment status=%s err=%v", a.Status, err)
	}
	claims, err := codec.Verify(t.Context(), *a.Token, record.ID, site.id)
	if err != nil {
		t.Fatal(err)
	}
	site.published = !site.published
	fresh, err := site.GetByID(t.Context(), site.id)
	if err != nil || codec.Fingerprint(record, fresh) != claims.Fingerprint {
		t.Fatalf("SITE published changed the fingerprint: %v", err)
	}
	if _, err := svc.CreateLink(t.Context(), record.ID, site.id, a.Token, false, ""); err != nil || links.created != 1 {
		t.Fatalf("save after changing SITE published: %v, writes=%d", err, links.created)
	}
}

func (*snapshotLinks) RevokeLink(context.Context, uuid.UUID, string, string) error {
	panic("unexpected revoke")
}
func (*snapshotLinks) ReplaceLink(context.Context, uuid.UUID, ports.LinkWrite, string) (link.ClientLink, error) {
	panic("unexpected replace")
}

func (*snapshotLinks) LinkByID(context.Context, uuid.UUID) (link.ClientLink, error) {
	panic("unexpected link lookup")
}
func (*snapshotLinks) LookupExcluding(context.Context, uuid.UUID, string, int64) (bool, bool, error) {
	panic("unexpected excluding lookup")
}
