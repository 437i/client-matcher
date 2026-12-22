package http_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/adapters/inbound/http/handlers"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
)

func TestGetListReturnsCRMDetails(t *testing.T) {
	for _, tc := range []struct {
		title        string
		birthday     *client.Date
		wantBirthday string
	}{
		{"  Иванов Иван  ", &client.Date{Year: 2000, Month: 2, Day: 29}, `"2000-02-29"`},
		{"", nil, "null"},
		{"   ", nil, "null"},
		{"Иванов Иван", &client.Date{Year: 2000, Month: 2, Day: 30}, "null"},
	} {
		t.Run(tc.title+tc.wantBirthday, func(t *testing.T) {
			crm := &stubCRM{found: client.CRMClient{ID: "42", SourceFullName: tc.title, UnstructuredName: "Запасное имя", LastName: "Иванов", FirstName: "Иван", Patronymic: "Иванович", Birthday: tc.birthday}}
			links := &stubLink{links: []link.ClientLink{{CRMID: "42", SiteID: 9}}}
			rec := do(t, newParityServer(t, crm, &stubSite{found: validSite}, links, nil), http.MethodGet, linksPath, "")
			if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status=%d headers=%v body=%s", rec.Code, rec.Header(), rec.Body)
			}
			var got []map[string]json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got) != 1 {
				t.Fatalf("response=%s err=%v", rec.Body, err)
			}
			assertKeys(t, got[0], []string{"id", "crm_id", "site_id", "created_at", "crm_title", "crm_birthday"})
			var title string
			if err := json.Unmarshal(got[0]["crm_title"], &title); err != nil || title != tc.title || string(got[0]["crm_birthday"]) != tc.wantBirthday {
				t.Fatalf("details=%s err=%v", rec.Body, err)
			}
		})
	}
}

func TestGetListMissingCardAndNonCanonicalIDKeepRows(t *testing.T) {
	for _, missingErr := range []error{client.ErrCRMNotFound, client.ErrInvalidCRMID} {
		crm := &stubCRM{getErr: missingErr}
		links := &stubLink{links: []link.ClientLink{{CRMID: "0042", SiteID: 1}, {CRMID: "99", SiteID: 2}}}
		rec := do(t, newParityServer(t, crm, &stubSite{found: validSite}, links, nil), http.MethodGet, linksPath, "")
		var got []handlers.LinkResponse
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || len(got) != 2 {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
		}
		for index, item := range got {
			if item.CRMID != links.links[index].CRMID || item.CRMTitle != "" || item.CRMBirthday != nil {
				t.Fatalf("missing CRM data was populated: %+v", item)
			}
		}
	}
}

func TestGetListEmptyDoesNotReadCRM(t *testing.T) {
	crm := &stubCRM{getErr: errors.New("CRM must not be read")}
	rec := do(t, newParityServer(t, crm, &stubSite{found: validSite}, &stubLink{}, nil), http.MethodGet, linksPath, "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" || crm.getCalls != 0 {
		t.Fatalf("status=%d CRM reads=%d body=%s", rec.Code, crm.getCalls, rec.Body)
	}
}

func TestGetListSourceErrorsUseRealHandler(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{client.ErrInvalidSourceData, http.StatusBadGateway, "invalid_source_client_data"},
		{ports.ErrCRMSourceInvalidResponse, http.StatusBadGateway, "crm_source_invalid_response"},
		{ports.ErrCRMSourceUnavailable, http.StatusServiceUnavailable, "crm_source_unavailable"},
		{errors.New("synthetic private diagnostics"), http.StatusInternalServerError, "internal_error"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			crm := &stubCRM{getErr: tc.err}
			links := &stubLink{links: []link.ClientLink{{CRMID: "42", SiteID: 1}}}
			rec := do(t, newParityServer(t, crm, &stubSite{found: validSite}, links, nil), http.MethodGet, linksPath, "")
			if rec.Code != tc.status || errCode(t, rec) != tc.code || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status=%d headers=%v body=%s", rec.Code, rec.Header(), rec.Body)
			}
			assertJSONKeys(t, rec.Body.Bytes(), []string{"code", "message"})
			if strings.Contains(rec.Body.String(), "synthetic") || strings.Contains(rec.Body.String(), "42") {
				t.Fatal("source details leaked")
			}
		})
	}
}

func TestGetListRequestContextErrorsUseRealHandler(t *testing.T) {
	for _, tc := range []struct {
		name     string
		deadline bool
		status   int
		code     string
	}{
		{"canceled", false, 499, "request_canceled"},
		{"deadline", true, http.StatusGatewayTimeout, "timeout"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			if tc.deadline {
				cancel()
				ctx, cancel = context.WithDeadline(t.Context(), time.Unix(1, 0))
			}
			cancel()
			req := httptest.NewRequest(http.MethodGet, linksPath, nil).WithContext(ctx)
			rec := httptest.NewRecorder()
			newParityServer(t, &stubCRM{found: validCRM}, &stubSite{found: validSite}, &stubLink{links: []link.ClientLink{{CRMID: "42", SiteID: 1}}}, nil).ServeHTTP(rec, req)
			if rec.Code != tc.status || errCode(t, rec) != tc.code {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
			}
		})
	}
}

func TestCreateLinkReturnsAlreadyReadCRMDetails(t *testing.T) {
	for _, title := range []string{"Иванов Иван", "", "   "} {
		t.Run(title, func(t *testing.T) {
			crm := &stubCRM{found: validCRM}
			crm.found.SourceFullName = title
			srv := newParityServer(t, crm, &stubSite{found: validSite}, &stubLink{}, nil)
			token := requireAssessmentToken(t, srv, pairJSON)
			crm.getCalls = 0
			pair := pairJSON
			if strings.TrimSpace(title) == "" {
				pair = strings.TrimSuffix(pair, "}") + `,"confirmed":true}`
			}
			rec := do(t, srv, http.MethodPost, linksPath, withAssessmentToken(t, pair, token))
			if rec.Code != http.StatusCreated || crm.getCalls != 1 {
				t.Fatalf("status=%d CRM reads=%d body=%s", rec.Code, crm.getCalls, rec.Body)
			}
			assertJSONKeys(t, rec.Body.Bytes(), []string{"id", "crm_id", "site_id", "created_at", "crm_title", "crm_birthday"})
			var got handlers.LinkResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.CRMTitle != title || got.CRMBirthday == nil || *got.CRMBirthday != validCRM.Birthday.String() {
				t.Fatalf("details=%+v", got)
			}
		})
	}
}
