package services

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
)

type exportLinksRepo struct {
	ports.MatchingLinkRepo
	links []link.ClientLink
}

func (r exportLinksRepo) List(context.Context) ([]link.ClientLink, error) { return r.links, nil }

type exportCRMReader struct {
	ports.CRMReader
	read func(context.Context, []string) (map[string]client.CRMClient, error)
}

func (r exportCRMReader) GetByIDs(ctx context.Context, ids []string) (map[string]client.CRMClient, error) {
	return r.read(ctx, ids)
}

type exportSiteReader struct {
	ports.SiteReader
	read func(context.Context, []int64) (map[int64]client.SiteClient, error)
}

func (r exportSiteReader) GetByIDs(ctx context.Context, ids []int64) (map[int64]client.SiteClient, error) {
	return r.read(ctx, ids)
}

func TestExportLinksBatchPreservesOrderAndMissingCards(t *testing.T) {
	links := exportLinksRepo{links: []link.ClientLink{
		{CRMID: "42", SiteID: 9}, {CRMID: "0042", SiteID: 3}, {CRMID: "42", SiteID: 3},
	}}
	crmCalls, siteCalls := 0, 0
	crm := exportCRMReader{read: func(_ context.Context, ids []string) (map[string]client.CRMClient, error) {
		crmCalls++
		if !slices.Equal(ids, []string{"42", "0042"}) {
			t.Fatalf("CRM IDs = %v", ids)
		}
		return map[string]client.CRMClient{"42": {ID: "42", Birthday: &client.Date{Year: 2000, Month: 2, Day: 29}}}, nil
	}}
	site := exportSiteReader{read: func(_ context.Context, ids []int64) (map[int64]client.SiteClient, error) {
		siteCalls++
		if !slices.Equal(ids, []int64{9, 3}) {
			t.Fatalf("SITE IDs = %v", ids)
		}
		return map[int64]client.SiteClient{3: {ID: 3, FullName: "Синтетическая запись"}}, nil
	}}
	svc := NewClientLinkService(crm, site, links, nil, nil)
	rows, err := svc.ExportLinks(t.Context())
	if err != nil || len(rows) != len(links.links) || crmCalls != 1 || siteCalls != 1 {
		t.Fatalf("rows = %v, err = %v, calls = %d/%d", rows, err, crmCalls, siteCalls)
	}
	for i, row := range rows {
		if row.CRMID != links.links[i].CRMID || row.SiteID != links.links[i].SiteID {
			t.Fatalf("row %d differs from link order: %+v", i, row)
		}
		if (row.CRM != nil) != (i != 1) || (row.Site != nil) != (i != 0) {
			t.Fatalf("unexpected cards at row %d: %+v", i, row)
		}
	}
}

func TestExportLinksEmptySkipsSources(t *testing.T) {
	svc := NewClientLinkService(exportCRMReader{}, exportSiteReader{}, exportLinksRepo{}, nil, nil)
	rows, err := svc.ExportLinks(t.Context())
	if err != nil || rows == nil || len(rows) != 0 {
		t.Fatalf("rows = %v, err = %v", rows, err)
	}
}

func TestExportLinksBatchErrors(t *testing.T) {
	invalid := &client.Date{Year: 2001, Month: 2, Day: 29}
	for _, tc := range []struct {
		name string
		crm  bool
		want error
	}{
		{"CRM date", true, client.ErrInvalidSourceData},
		{"SITE date", false, client.ErrInvalidSourceData},
		{"CRM source", true, ports.ErrCRMSourceUnavailable},
		{"SITE source", false, ports.ErrSiteSourceUnavailable},
		{"CRM cancellation", true, context.Canceled},
		{"SITE cancellation", false, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			crm := exportCRMReader{read: func(context.Context, []string) (map[string]client.CRMClient, error) {
				if !tc.crm {
					return nil, nil
				}
				switch tc.want {
				case client.ErrInvalidSourceData:
					return map[string]client.CRMClient{"42": {ID: "42", Birthday: invalid}}, nil
				case context.Canceled:
					cancel()
				}
				return nil, ports.ErrCRMSourceUnavailable
			}}
			site := exportSiteReader{read: func(context.Context, []int64) (map[int64]client.SiteClient, error) {
				if tc.crm {
					t.Fatal("SITE read after CRM failure")
				}
				switch tc.want {
				case client.ErrInvalidSourceData:
					return map[int64]client.SiteClient{9: {ID: 9, Birthday: invalid}}, nil
				case context.Canceled:
					cancel()
				}
				return nil, ports.ErrSiteSourceUnavailable
			}}
			svc := NewClientLinkService(crm, site, exportLinksRepo{links: []link.ClientLink{{CRMID: "42", SiteID: 9}}}, nil, nil)
			rows, err := svc.ExportLinks(ctx)
			if rows != nil || !errors.Is(err, tc.want) || (tc.want == context.Canceled && err != ctx.Err()) {
				t.Fatalf("rows = %v, err = %v, want %v", rows, err, tc.want)
			}
		})
	}
}

func TestExportLinksFallbackClassifiesInvalidCRMID(t *testing.T) {
	crm := manualGetCRM{get: func(context.Context, string) (client.CRMClient, error) {
		return client.CRMClient{}, client.ErrInvalidCRMID
	}}
	svc := NewClientLinkService(crm, nil, exportLinksRepo{links: []link.ClientLink{{CRMID: "0042", SiteID: 9}}}, nil, nil)
	rows, err := svc.ExportLinks(t.Context())
	if rows != nil || !errors.Is(err, ErrInvalidID) {
		t.Fatalf("rows = %v, err = %v, want ErrInvalidID", rows, err)
	}
}
