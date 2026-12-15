package http_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/437i/client-matcher/backend/internal/adapters/inbound/http/handlers"
	"github.com/437i/client-matcher/backend/internal/domain/link"
)

const siteCSVWithSpaces = "id,title,birthday\n1,  Иван   Иванов  ,1982-04-15\n2,   ,\n"

func TestCSVSiteCandidatesHTTP(t *testing.T) {
	srv := newTestServerWithSiteCSV(t, &memLinkRepo{}, siteCSVWithSpaces)
	for _, tc := range []struct {
		name, id, fullName, status, reason, crmID string
	}{
		{name: "searchable_title", id: "1", fullName: "Иван   Иванов", status: "completed", crmID: "1352"},
		{name: "spaces_only", id: "2", status: "not_performed", reason: "no_searchable_name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, srv, http.MethodGet, "/api/v1/site-clients/"+tc.id+"/candidates", "")
			if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json; charset=utf-8" {
				t.Fatalf("got HTTP %d, Content-Type %q, body %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
			}
			keys := []string{"site_client", "candidates", "search_status"}
			if tc.reason != "" {
				keys = append(keys, "search_reason")
			}
			// Check the response values even when the search reason differs.
			var got handlers.SiteCandidateSearchResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.SearchStatus != tc.status || got.SearchReason != tc.reason {
				t.Errorf("search_status = %q, search_reason = %q, want %q/%q", got.SearchStatus, got.SearchReason, tc.status, tc.reason)
			}
			if got.SiteClient.ID != tc.id || got.SiteClient.FullName != tc.fullName {
				t.Errorf("site_client ID = %q, full_name = %q, want %q/%q", got.SiteClient.ID, got.SiteClient.FullName, tc.id, tc.fullName)
			}
			if tc.crmID == "" {
				if got.Candidates == nil || len(got.Candidates) != 0 {
					t.Errorf("candidates = %#v, want empty array", got.Candidates)
				}
			} else if len(got.Candidates) != 1 || got.Candidates[0].ID != tc.crmID {
				t.Errorf("candidates = %+v, want one candidate with ID %s", got.Candidates, tc.crmID)
			}
			assertJSONKeys(t, rec.Body.Bytes(), keys)
		})
	}
}

func TestCSVSiteFullNameExport(t *testing.T) {
	linkRepo := &memLinkRepo{}
	if _, err := linkRepo.Create(t.Context(), link.Decision{SiteID: 1, CRMID: "1352"}); err != nil {
		t.Fatal(err)
	}
	srv := newTestServerWithSiteCSV(t, linkRepo, siteCSVWithSpaces)
	rec := do(t, srv, http.MethodGet, "/api/v1/links/export.csv", "")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/csv; charset=utf-8" {
		t.Fatalf("got HTTP %d, Content-Type %q, body %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
	want := exportCSVHeader + "1,Иван   Иванов,1982-04-15,1352,Иванов Иван Бек кызы,1982-04-15\n"
	if rec.Body.String() != want {
		t.Errorf("export body = %q, want %q", rec.Body.String(), want)
	}
}
