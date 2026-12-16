package csv

import (
	"os"
	"path/filepath"
	"testing"

	crmCSV "github.com/437i/client-matcher/backend/internal/adapters/outbound/crm/csv"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/application/services"
)

func TestSearchSiteCandidatesWithCSV(t *testing.T) {
	const title = "  Иван   Иванов  "
	const crmID = "1352"
	siteRepo, err := NewCSVSiteRepo(writeCSV(t, "id,title,birthday\n1,"+title+",2010-01-01\n2,   ,\n3,,\n"))
	if err != nil {
		t.Fatal(err)
	}
	crmPath := filepath.Join(t.TempDir(), "crm.csv")
	if err := os.WriteFile(crmPath, []byte("id,title,birthday,clinic\n"+crmID+",Иванов Иван,2010-01-01,\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	crmRepo, err := crmCSV.NewCSVCRMRepo(crmPath)
	if err != nil {
		t.Fatal(err)
	}
	search := services.NewClientSearchService(crmRepo, siteRepo)

	t.Run("searchable_title", func(t *testing.T) {
		direct, err := crmRepo.Search(t.Context(), title, ports.CRMSearchOptions{Limit: 1})
		if err != nil || len(direct) != 1 || direct[0].ID != crmID {
			t.Fatalf("direct CRM search with raw title: candidates = %+v, err = %v", direct, err)
		}
		result, err := search.SearchSiteCandidates(t.Context(), 1)
		if err != nil {
			t.Fatal(err)
		}
		if result.SearchStatus != services.SiteCandidateSearchCompleted || result.SearchReason != "" {
			t.Errorf("search_status = %q, search_reason = %q, want completed with no reason", result.SearchStatus, result.SearchReason)
		}
		if result.SiteClient.FullName != title {
			t.Errorf("FullName = %q, want %q", result.SiteClient.FullName, title)
		}
		if len(result.Candidates) != 1 || result.Candidates[0].ID != crmID {
			t.Errorf("candidates = %+v, want one candidate with ID %s", result.Candidates, crmID)
		}
	})

	for _, tc := range []struct {
		name string
		id   int64
	}{
		{"spaces_only", 2},
		{"empty_title", 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := search.SearchSiteCandidates(t.Context(), tc.id)
			if err != nil {
				t.Fatal(err)
			}
			if result.SearchStatus != services.SiteCandidateSearchNotPerformed || result.SearchReason != services.SiteCandidateSearchNoName || len(result.Candidates) != 0 {
				t.Errorf("search_status = %q, search_reason = %q, candidates = %+v, want not_performed/no_searchable_name and no candidates", result.SearchStatus, result.SearchReason, result.Candidates)
			}
		})
	}
}
