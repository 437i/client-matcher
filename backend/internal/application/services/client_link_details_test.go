package services

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
)

func TestListDetailsOrderAndTitleOnly(t *testing.T) {
	for _, title := range []string{"", "   ", "  Иванов Иван  "} {
		t.Run(title, func(t *testing.T) {
			links := exportLinksRepo{links: []link.ClientLink{{CRMID: "42", SiteID: 1}, {CRMID: "0042", SiteID: 2}, {CRMID: "42", SiteID: 3}, {CRMID: "99", SiteID: 4}}}
			calls := 0
			crm := exportCRMReader{read: func(_ context.Context, ids []string) (map[string]client.CRMClient, error) {
				calls++
				if !slices.Equal(ids, []string{"42", "0042", "99"}) {
					t.Fatalf("IDs=%v", ids)
				}
				return map[string]client.CRMClient{"42": {ID: "42", SourceFullName: title, LastName: "Иванов", FirstName: "Иван", Patronymic: "Иванович", UnstructuredName: "Другое имя"}}, nil
			}}
			rows, err := NewClientLinkService(crm, nil, links, nil, nil).ListLinkDetails(t.Context())
			if err != nil || len(rows) != 4 || calls != 1 {
				t.Fatalf("rows=%v calls=%d err=%v", rows, calls, err)
			}
			for index, row := range rows {
				if row.Link != links.links[index] {
					t.Fatalf("row %d order changed", index)
				}
				if index == 0 || index == 2 {
					if row.CRM == nil || row.CRM.SourceFullName != title {
						t.Fatalf("row %d title changed: %+v", index, row.CRM)
					}
				} else if row.CRM != nil {
					t.Fatalf("missing/noncanonical ID got a card: %+v", row)
				}
			}
		})
	}
}

func TestListDetailsFallbackPolicies(t *testing.T) {
	ids := []string{}
	crm := manualGetCRM{get: func(_ context.Context, id string) (client.CRMClient, error) {
		ids = append(ids, id)
		switch id {
		case "0042":
			return client.CRMClient{}, client.ErrInvalidCRMID
		case "99":
			return client.CRMClient{}, client.ErrCRMNotFound
		default:
			return client.CRMClient{ID: id, SourceFullName: "  ", LastName: "Иванов", UnstructuredName: "Не title", Birthday: &client.Date{Year: 2001, Month: 2, Day: 29}}, nil
		}
	}}
	links := exportLinksRepo{links: []link.ClientLink{{CRMID: "42"}, {CRMID: "0042"}, {CRMID: "42"}, {CRMID: "99"}}}
	rows, err := NewClientLinkService(crm, nil, links, nil, nil).ListLinkDetails(t.Context())
	if err != nil || len(rows) != 4 || !slices.Equal(ids, []string{"42", "0042", "99"}) {
		t.Fatalf("rows=%v IDs=%v err=%v", rows, ids, err)
	}
	for _, index := range []int{0, 2} {
		if rows[index].CRM == nil || rows[index].CRM.Birthday != nil || rows[index].CRM.SourceFullName != "  " {
			t.Fatalf("invalid mock date lost title: %+v", rows[index])
		}
	}
	if rows[1].CRM != nil || rows[3].CRM != nil {
		t.Fatal("missing records populated")
	}
}

func TestListDetailsSourceErrorsAndLateCancellation(t *testing.T) {
	for _, batch := range []bool{false, true} {
		for _, sourceErr := range []error{ports.ErrCRMSourceUnavailable, ports.ErrCRMSourceInvalidResponse, client.ErrInvalidSourceData, errors.New("late source error")} {
			for _, canceled := range []bool{false, true} {
				t.Run(sourceErr.Error(), func(t *testing.T) {
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					calls := 0
					read := func() error {
						calls++
						if calls == 1 && !batch {
							return nil
						}
						if canceled {
							cancel()
						}
						return sourceErr
					}
					var crm ports.CRMReader = manualGetCRM{get: func(_ context.Context, id string) (client.CRMClient, error) {
						return client.CRMClient{ID: id}, read()
					}}
					if batch {
						crm = exportCRMReader{read: func(context.Context, []string) (map[string]client.CRMClient, error) { return nil, read() }}
					}
					links := exportLinksRepo{links: []link.ClientLink{{CRMID: "42"}, {CRMID: "43"}}}
					rows, err := NewClientLinkService(crm, nil, links, nil, nil).ListLinkDetails(ctx)
					want := sourceErr
					if canceled {
						want = ctx.Err()
					}
					if rows != nil || !errors.Is(err, want) || (!canceled && err == sourceErr) || (canceled && err != ctx.Err()) {
						t.Fatalf("rows=%v err=%v want=%v", rows, err, want)
					}
					if batch && calls != 1 {
						t.Fatalf("batch retried: %d", calls)
					}
				})
			}
		}
	}
}

func TestListDetailsDeadlineAndEmptyContext(t *testing.T) {
	ctx, cancel := context.WithDeadline(t.Context(), time.Unix(1, 0))
	defer cancel()
	rows, err := NewClientLinkService(nil, nil, exportLinksRepo{}, nil, nil).ListLinkDetails(ctx)
	if rows != nil || err != context.DeadlineExceeded {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
}

func TestCreateDetailsReadsSourcesAndWritesOnce(t *testing.T) {
	fixture, service := setup()
	fixture.crm.SourceFullName = "Тестов Иван"
	assessment, err := service.Assess(t.Context(), fixture.crm.ID, fixture.site.ID, nil)
	if err != nil || assessment.Token == nil {
		t.Fatalf("assessment=%+v err=%v", assessment, err)
	}
	fixture.calls = nil
	details, err := service.CreateLinkDetails(t.Context(), fixture.crm.ID, fixture.site.ID, assessment.Token, false, "")
	if err != nil || details.CRM == nil || *details.CRM != fixture.crm || details.Link.CRMID != fixture.crm.ID || !slices.Equal(fixture.calls, []string{"crm", "site", "lookup", "create"}) {
		t.Fatalf("details=%+v calls=%v err=%v", details, fixture.calls, err)
	}
}
