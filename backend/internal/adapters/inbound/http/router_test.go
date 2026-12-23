package http_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	web "github.com/437i/client-matcher/backend/internal/adapters/inbound/http"
	"github.com/437i/client-matcher/backend/internal/adapters/inbound/http/handlers"
	tokenOutbound "github.com/437i/client-matcher/backend/internal/adapters/outbound"
	crmCSV "github.com/437i/client-matcher/backend/internal/adapters/outbound/crm/csv"
	siteCSV "github.com/437i/client-matcher/backend/internal/adapters/outbound/site/csv"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/application/services"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
)

const crmData = `id,title,birthday,clinic
1352,Иванов Иван Бек кызы,1982-04-15,Наименование Организации
1353,Иванова Мария,1990-01-02,"ООО ""Рога, и копыта"""
1354,Королёв Пётр Сергеевич,2001-09-09,НИИ им. Денисова
`

const siteData = `id,title,birthday
3586,Иван Иванов,1982-04-15
3587,Маша Иванова,1990-01-02
3588,Пётр Королев,2001-09-09
3589,Ваня Петров,1982-04-15
3590,Ваня Иванов,1983-01-01
0,Иван Иванов,1982-04-15
-9223372036854775808,Иван Иванов,1982-04-15
9223372036854775807,Иван Иванов,1982-04-15
`

// memLinkRepo — in-memory реализация ports.MatchingLinkRepo (вместо PostgreSQL).
type memLinkRepo struct {
	mu                sync.Mutex
	links             []link.ClientLink
	writes            []ports.LinkWrite
	createErr         error
	listErr           error
	legacyCreateCalls int
}

var _ ports.MatchingLinkRepo = (*memLinkRepo)(nil)

func (m *memLinkRepo) Create(_ context.Context, data link.Decision) (link.ClientLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.legacyCreateCalls++
	if m.createErr != nil {
		return link.ClientLink{}, m.createErr
	}
	result := link.ClientLink{ID: uuid.New(), CRMID: data.CRMID, SiteID: data.SiteID, CreatedAt: time.Now().UTC()}
	m.links = append(m.links, result)
	return result, nil
}

func (m *memLinkRepo) SaveLink(_ context.Context, write ports.LinkWrite) (link.ClientLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.createErr != nil {
		return link.ClientLink{}, m.createErr
	}
	d := write.Decision
	for _, existing := range m.links {
		if existing.CRMID == d.CRMID && existing.SiteID == d.SiteID {
			return existing, nil
		}
	}
	for _, existing := range m.links {
		if existing.CRMID == d.CRMID {
			return link.ClientLink{}, link.ErrCRMAlreadyLinked
		}
		if existing.SiteID == d.SiteID {
			return link.ClientLink{}, link.ErrSiteAlreadyLinked
		}
	}
	m.writes = append(m.writes, write)
	result := link.ClientLink{ID: uuid.New(), CRMID: d.CRMID, SiteID: d.SiteID, CreatedAt: time.Now().UTC()}
	m.links = append(m.links, result)
	return result, nil
}

func (*memLinkRepo) WasPairRevoked(context.Context, int64, string) (bool, error) {
	return false, nil
}

func (m *memLinkRepo) List(context.Context) ([]link.ClientLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.listErr != nil {
		return nil, m.listErr
	}
	return append([]link.ClientLink{}, m.links...), nil
}

func (m *memLinkRepo) GetByID(context.Context, uuid.UUID) (link.ClientLink, error) {
	return link.ClientLink{}, link.ErrNotFound
}
func (m *memLinkRepo) GetByCRMID(context.Context, string) (link.ClientLink, error) {
	return link.ClientLink{}, link.ErrNotFound
}
func (m *memLinkRepo) GetBySiteID(context.Context, string) (link.ClientLink, error) {
	return link.ClientLink{}, link.ErrNotFound
}
func (m *memLinkRepo) Delete(context.Context, uuid.UUID) error { return link.ErrNotFound }

func newTestServer(t *testing.T, linkRepo *memLinkRepo) *gin.Engine {
	t.Helper()
	return newTestServerWithSiteCSV(t, linkRepo, siteData)
}

func newTestServerWithSiteCSV(t *testing.T, linkRepo *memLinkRepo, siteCSVData string) *gin.Engine {
	t.Helper()
	return newTestServerWithMatchingRepo(t, linkRepo, siteCSVData)
}

func newTestServerWithMatchingRepo(t *testing.T, linkRepo ports.MatchingLinkRepo, siteCSVData string) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)

	dir := t.TempDir()
	crmPath, sitePath := filepath.Join(dir, "crm.csv"), filepath.Join(dir, "site.csv")
	if err := os.WriteFile(crmPath, []byte(crmData), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(sitePath, []byte(siteCSVData), 0o600); err != nil {
		t.Fatal(err)
	}

	crmRepo, err := crmCSV.NewCSVCRMRepo(crmPath)
	if err != nil {
		t.Fatal(err)
	}
	siteRepo, err := siteCSV.NewCSVSiteRepo(sitePath)
	if err != nil {
		t.Fatal(err)
	}

	clock := ports.SystemClock{}
	svc := services.NewClientLinkService(crmRepo, siteRepo, linkRepo, tokenOutbound.NewHMACToken([32]byte{1}, clock), clock)
	router, err := web.NewRouter(
		handlers.NewClientHandler(services.NewClientSearchService(crmRepo, siteRepo)),
		handlers.NewLinkHandler(svc, true),
		handlers.NewAssessmentHandler(svc, true),
		defaultCaseHandler(t),
		handlers.NewHealthHandler(func(context.Context) error { return nil }),
	)
	if err != nil {
		t.Fatal(err)
	}
	return router
}

func do(t *testing.T, h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, target, nil)
	} else {
		req = httptest.NewRequest(method, target, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func errCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var resp handlers.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode error response %q: %v", rec.Body.String(), err)
	}
	return resp.Code
}

func TestSearch(t *testing.T) {
	srv := newTestServer(t, &memLinkRepo{})

	rec := do(t, srv, http.MethodGet, "/api/v1/crm-clients?q=%D0%B8%D0%B2%D0%B0%D0%BD%D0%BE%D0%B2%20%D0%B8%D0%B2%D0%B0%D0%BD", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var list []handlers.CRMClientResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "1352" || list[0].FullName != "Иванов Иван Бек кызы" || list[0].Birthday == nil || *list[0].Birthday != "1982-04-15" {
		t.Errorf("unexpected result: %+v", list)
	}
	var cards []json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &cards); err != nil {
		t.Fatal(err)
	}
	assertJSONKeys(t, cards[0], []string{"id", "full_name", "birthday", "bitrix_url"})

	// пустой результат — [] а не null
	rec = do(t, srv, http.MethodGet, "/api/v1/crm-clients?q=zzz", "")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != "[]" {
		t.Errorf("want 200 [], got %d %q", rec.Code, rec.Body)
	}

	if rec = do(t, srv, http.MethodGet, "/api/v1/crm-clients", ""); rec.Code != http.StatusBadRequest || errCode(t, rec) != "invalid_query" {
		t.Errorf("missing q: got %d %s", rec.Code, rec.Body)
	}
	if rec = do(t, srv, http.MethodGet, "/api/v1/crm-clients?q=%20%20", ""); rec.Code != http.StatusBadRequest || errCode(t, rec) != "query_empty" {
		t.Errorf("blank q: got %d %s", rec.Code, rec.Body)
	}
}

func TestAccessLogDoesNotContainSearchQuery(t *testing.T) {
	previousWriter := gin.DefaultWriter
	var logs bytes.Buffer
	gin.DefaultWriter = &logs
	t.Cleanup(func() { gin.DefaultWriter = previousWriter })

	srv := newTestServer(t, &memLinkRepo{})
	marker := "ПерсональныеФИОДляПроверки"
	rec := do(t, srv, http.MethodGet, "/api/v1/crm-clients?q="+marker, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if strings.Contains(logs.String(), marker) {
		t.Fatalf("access log contains the search query: %s", logs.String())
	}
	if !strings.Contains(logs.String(), "/api/v1/crm-clients") {
		t.Fatalf("access log does not contain the route: %s", logs.String())
	}
}

func TestGetSiteClient(t *testing.T) {
	srv := newTestServer(t, &memLinkRepo{})

	rec := do(t, srv, http.MethodGet, "/api/v1/site-clients/3586", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var cl handlers.SiteClientResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &cl)
	if cl.ID != "3586" || cl.FullName != "Иван Иванов" || cl.Birthday == nil || *cl.Birthday != "1982-04-15" {
		t.Errorf("unexpected: %+v", cl)
	}
	assertJSONKeys(t, rec.Body.Bytes(), []string{"id", "full_name", "birthday"})

	if rec = do(t, srv, http.MethodGet, "/api/v1/site-clients/9999", ""); rec.Code != http.StatusNotFound || errCode(t, rec) != "site_client_not_found" {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
}

func TestSearchSiteCandidatesHTTP(t *testing.T) {
	crm := &siteCandidateCRM{results: []client.CRMClient{
		{
			ID: "1352", SourceFullName: "Иванов Иван Бек кызы", Birthday: &client.Date{Year: 1982, Month: 4, Day: 15},
			Clinic: "Тестовая клиника", FirstName: "Иван", LastName: "Иванов", Patronymic: "Петрович",
		},
		{ID: "26176", SourceFullName: "Иванов Иван"},
	}}
	site := &siteCandidateSite{record: client.SiteClient{
		ID: 3590, FullName: "Ваня Иванов", ShortName: "Ваня", LastName: "Иванов",
		Birthday: &client.Date{Year: 1983, Month: 1, Day: 1},
	}}
	srv := newSiteCandidateTestServer(t, crm, site)
	rec := do(t, srv, http.MethodGet, "/api/v1/site-clients/3590/candidates", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	var response map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	assertKeys(t, response, []string{"site_client", "candidates", "search_status"})
	var status string
	_ = json.Unmarshal(response["search_status"], &status)
	if status != "completed" {
		t.Fatalf("search_status = %q", status)
	}
	var siteCard map[string]json.RawMessage
	_ = json.Unmarshal(response["site_client"], &siteCard)
	assertKeys(t, siteCard, []string{"id", "full_name", "birthday"})
	var siteID, siteName, siteBirthday string
	_ = json.Unmarshal(siteCard["id"], &siteID)
	_ = json.Unmarshal(siteCard["full_name"], &siteName)
	_ = json.Unmarshal(siteCard["birthday"], &siteBirthday)
	if siteID != "3590" || siteName != "Ваня Иванов" || siteBirthday != "1983-01-01" {
		t.Fatalf("unexpected SITE card: %s", response["site_client"])
	}
	var candidates []map[string]json.RawMessage
	if err := json.Unmarshal(response["candidates"], &candidates); err != nil || len(candidates) == 0 {
		t.Fatalf("candidates: %s (%v)", response["candidates"], err)
	}
	if len(candidates) != 2 {
		t.Fatalf("got %d candidates, want 2", len(candidates))
	}
	for i, candidate := range candidates {
		assertKeys(t, candidate, []string{"id", "full_name", "birthday", "bitrix_url"})
		var id, fullName, bitrixURL string
		_ = json.Unmarshal(candidate["id"], &id)
		_ = json.Unmarshal(candidate["full_name"], &fullName)
		_ = json.Unmarshal(candidate["bitrix_url"], &bitrixURL)
		wantID := []string{"26176", "1352"}[i]
		wantName := []string{"Иванов Иван", "Иванов Иван Бек кызы"}[i]
		wantBirthday := []string{"null", `"1982-04-15"`}[i]
		if bitrixURL != "https://bitrix.podari-zhizn.ru/page/children_database/deti/type/135/details/"+wantID+"/" || id != wantID || fullName != wantName || string(candidate["birthday"]) != wantBirthday {
			t.Fatalf("unexpected CRM card: %s", candidate)
		}
	}
	if _, exists := response["search_reason"]; exists {
		t.Fatal("completed response contains search_reason")
	}
	for _, tc := range []struct {
		id              string
		siteID          int64
		fullName        string
		crmErr          error
		crmResults      []client.CRMClient
		wantStatus      string
		wantReason      string
		wantCalled      bool
		wantCandidateID string
	}{
		{id: "3591", siteID: 3591, fullName: "Найденная запись", wantStatus: "completed", wantCalled: true},
		{id: "3592", siteID: 3592, wantStatus: "not_performed", wantReason: "no_searchable_name"},
		{id: "3593", siteID: 3593, fullName: "И", wantStatus: "not_performed", wantReason: "query_too_short"},
		{id: "3594", siteID: 3594, fullName: "Иванов Иван", crmErr: errors.Join(ports.ErrCRMSearchFailed, ports.ErrCRMSearchIncomplete), crmResults: []client.CRMClient{{ID: "500", SourceFullName: "Иванов Иван"}}, wantStatus: "partial", wantReason: "page_budget_exceeded", wantCalled: true, wantCandidateID: "500"},
		{id: "3595", siteID: 3595, fullName: "Иванов Иван", crmErr: ports.ErrCRMSearchIncomplete, wantStatus: "partial", wantReason: "page_budget_exceeded", wantCalled: true},
	} {
		crm.ctx = nil
		crm.results = tc.crmResults
		crm.searchErr = tc.crmErr
		site.record = client.SiteClient{ID: tc.siteID, FullName: tc.fullName}
		rec = do(t, srv, http.MethodGet, "/api/v1/site-clients/"+tc.id+"/candidates", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status %d: %s", tc.id, rec.Code, rec.Body)
		}
		response = nil
		if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
			t.Fatal(err)
		}
		wantKeys := []string{"site_client", "candidates", "search_status"}
		if tc.wantReason != "" {
			wantKeys = append(wantKeys, "search_reason")
		}
		assertKeys(t, response, wantKeys)
		_ = json.Unmarshal(response["search_status"], &status)
		if status != tc.wantStatus {
			t.Errorf("%s search_status = %q", tc.id, status)
		}
		var reason string
		if raw, ok := response["search_reason"]; ok {
			_ = json.Unmarshal(raw, &reason)
		}
		if reason != tc.wantReason {
			t.Errorf("%s search_reason = %q", tc.id, reason)
		}
		if tc.wantCandidateID == "" {
			if string(response["candidates"]) != "[]" {
				t.Errorf("%s candidates = %s, want []", tc.id, response["candidates"])
			}
		} else {
			var candidates []map[string]json.RawMessage
			if err := json.Unmarshal(response["candidates"], &candidates); err != nil || len(candidates) != 1 {
				t.Fatalf("%s candidates = %s (%v), want 1", tc.id, response["candidates"], err)
			}
			assertKeys(t, candidates[0], []string{"id", "full_name", "birthday", "bitrix_url"})
			var candidateID string
			if err := json.Unmarshal(candidates[0]["id"], &candidateID); err != nil {
				t.Fatalf("%s candidate id: %v", tc.id, err)
			}
			if candidateID != tc.wantCandidateID {
				t.Errorf("%s candidate id = %q, want %q", tc.id, candidateID, tc.wantCandidateID)
			}
		}
		var card map[string]json.RawMessage
		if err := json.Unmarshal(response["site_client"], &card); err != nil {
			t.Fatal(err)
		}
		assertKeys(t, card, []string{"id", "full_name", "birthday"})
		if string(card["birthday"]) != "null" {
			t.Errorf("%s: birthday = %s, want null", tc.id, card["birthday"])
		}
		if called := crm.ctx != nil; called != tc.wantCalled {
			t.Fatalf("%s: CRM called = %t, want %t", tc.id, called, tc.wantCalled)
		}
	}
}

type siteCandidateCRM struct {
	searchErr error
	results   []client.CRMClient
	ctx       context.Context
}

func (s *siteCandidateCRM) Search(ctx context.Context, _ string, _ ports.CRMSearchOptions) ([]client.CRMClient, error) {
	s.ctx = ctx
	return s.results, s.searchErr
}

func (s *siteCandidateCRM) GetByID(context.Context, string) (client.CRMClient, error) {
	return client.CRMClient{}, client.ErrCRMNotFound
}

type siteCandidateSite struct {
	getErr error
	record client.SiteClient
	ctx    context.Context
	id     int64
}

func (s *siteCandidateSite) GetByID(ctx context.Context, id int64) (client.SiteClient, error) {
	s.ctx, s.id = ctx, id
	return s.record, s.getErr
}

type contextMarkerKey struct{}

func newSiteCandidateTestServer(t *testing.T, crm ports.CRMReader, site ports.SiteReader) *gin.Engine {
	t.Helper()
	clock := ports.SystemClock{}
	linkService := services.NewClientLinkService(crm, site, &memLinkRepo{}, tokenOutbound.NewHMACToken([32]byte{1}, clock), clock)
	router, err := web.NewRouter(
		handlers.NewClientHandler(services.NewClientSearchService(crm, site)),
		handlers.NewLinkHandler(linkService, true),
		handlers.NewAssessmentHandler(linkService, true),
		defaultCaseHandler(t),
		handlers.NewHealthHandler(func(context.Context) error { return nil }),
	)
	if err != nil {
		t.Fatal(err)
	}
	return router
}

func TestSearchSiteCandidatesContextAndErrorMapping(t *testing.T) {
	marker := &struct{}{}
	crm := &siteCandidateCRM{results: []client.CRMClient{{ID: "1352", SourceFullName: "Имя Фамилия"}}}
	site := &siteCandidateSite{record: client.SiteClient{ID: 73, FullName: "Имя Фамилия"}}
	srv := newSiteCandidateTestServer(t, crm, site)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/site-clients/73/candidates", nil)
	req = req.WithContext(context.WithValue(req.Context(), contextMarkerKey{}, marker))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || site.id != 73 || site.ctx != req.Context() || crm.ctx != req.Context() || crm.ctx.Value(contextMarkerKey{}) != marker {
		t.Fatalf("request context/id not propagated: status=%d site_id=%d", rec.Code, site.id)
	}

	for _, tc := range []struct {
		name       string
		siteErr    error
		crmErr     error
		path       string
		wantStatus int
		wantCode   string
	}{
		{name: "site not found", siteErr: client.ErrSiteNotFound, path: "73", wantStatus: 404, wantCode: "site_client_not_found"},
		{name: "site unavailable", siteErr: ports.ErrSiteSourceUnavailable, path: "73", wantStatus: 503, wantCode: "site_source_unavailable"},
		{name: "crm unavailable", crmErr: ports.ErrCRMSourceUnavailable, path: "73", wantStatus: 503, wantCode: "crm_source_unavailable"},
		{name: "crm invalid response", crmErr: ports.ErrCRMSourceInvalidResponse, path: "73", wantStatus: 502, wantCode: "crm_source_invalid_response"},
		{name: "crm search failed", crmErr: ports.ErrCRMSearchFailed, path: "73", wantStatus: 502, wantCode: "crm_search_failed"},
		{name: "invalid source data", siteErr: client.ErrInvalidSourceData, path: "73", wantStatus: 502, wantCode: "invalid_source_client_data"},
		{name: "invalid CRM card data", crmErr: client.ErrInvalidSourceData, path: "73", wantStatus: 502, wantCode: "invalid_source_client_data"},
		{name: "invalid id", path: "abc", wantStatus: 400, wantCode: "invalid_id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := func(t *testing.T, siteErr, crmErr error) {
				t.Helper()
				var logs bytes.Buffer
				previous := slog.Default()
				slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
				t.Cleanup(func() { slog.SetDefault(previous) })

				crm := &siteCandidateCRM{
					searchErr: crmErr,
					results:   []client.CRMClient{{ID: "1352", SourceFullName: "Иванов Иван"}},
				}
				site := &siteCandidateSite{getErr: siteErr, record: client.SiteClient{ID: 73, FullName: "Иван Иванов"}}
				srv := newSiteCandidateTestServer(t, crm, site)
				rec := do(t, srv, http.MethodGet, "/api/v1/site-clients/"+tc.path+"/candidates", "")
				if rec.Code != tc.wantStatus || errCode(t, rec) != tc.wantCode {
					t.Fatalf("got %d %s, want %d %s", rec.Code, rec.Body, tc.wantStatus, tc.wantCode)
				}
				assertJSONKeys(t, rec.Body.Bytes(), []string{"code", "message"})
				if got := rec.Header().Get("Content-Type"); got != "application/json; charset=utf-8" {
					t.Errorf("Content-Type = %q", got)
				}
				for _, marker := range []string{"PRIVATE_SYNTHETIC_SQL", "PRIVATE_SYNTHETIC_SDK"} {
					if strings.Contains(rec.Body.String(), marker) || strings.Contains(logs.String(), marker) {
						t.Error("source details leaked to HTTP response or logs")
					}
				}
				if tc.wantStatus >= 500 && !strings.Contains(logs.String(), "code="+tc.wantCode) {
					t.Error("expected the public error code in the log")
				}
			}
			t.Run("direct", func(t *testing.T) { check(t, tc.siteErr, tc.crmErr) })
			if tc.siteErr != nil {
				t.Run("wrapped", func(t *testing.T) {
					check(t, fmt.Errorf("PRIVATE_SYNTHETIC_SQL: %w", tc.siteErr), nil)
				})
			}
			if tc.crmErr != nil {
				t.Run("wrapped", func(t *testing.T) {
					check(t, nil, fmt.Errorf("PRIVATE_SYNTHETIC_SDK: %w", tc.crmErr))
				})
			}
		})
	}
}

func TestMinimalClientDTOErrorsAndNullBirthday(t *testing.T) {
	crm := &siteCandidateCRM{results: []client.CRMClient{{ID: "26176", SourceFullName: "Имя Фамилия"}}}
	site := &siteCandidateSite{record: client.SiteClient{ID: 73, FullName: "Имя Фамилия"}}
	srv := newSiteCandidateTestServer(t, crm, site)
	for _, path := range []string{"/api/v1/crm-clients?q=Имя", "/api/v1/site-clients/73"} {
		rec := do(t, srv, http.MethodGet, path, "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"birthday":null`) {
			t.Fatalf("nullable birthday: %d %s", rec.Code, rec.Body)
		}
		if strings.Contains(path, "crm-clients") {
			var cards []json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &cards); err != nil || len(cards) != 1 {
				t.Fatalf("CRM cards: %s (%v)", rec.Body, err)
			}
			assertJSONKeys(t, cards[0], []string{"id", "full_name", "birthday", "bitrix_url"})
		} else {
			assertJSONKeys(t, rec.Body.Bytes(), []string{"id", "full_name", "birthday"})
		}
	}
	for _, invalidID := range []string{"", "0", "01", "-1", "https://example.invalid/1", "9223372036854775808"} {
		for _, path := range []string{"/api/v1/crm-clients?q=Имя", "/api/v1/site-clients/73/candidates"} {
			crm.results = []client.CRMClient{{ID: "26176"}, {ID: invalidID}}
			rec := do(t, srv, http.MethodGet, path, "")
			if rec.Code != http.StatusBadGateway || errCode(t, rec) != "invalid_source_client_data" {
				t.Fatalf("invalid CRM ID %q: %d %s", invalidID, rec.Code, rec.Body)
			}
			assertJSONKeys(t, rec.Body.Bytes(), []string{"code", "message"})
		}
	}
}

func assertJSONKeys(t *testing.T, body []byte, want []string) {
	t.Helper()
	var got map[string]json.RawMessage
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	assertKeys(t, got, want)
}

func assertKeys(t *testing.T, got map[string]json.RawMessage, want []string) {
	t.Helper()
	wantSet := make(map[string]bool, len(want))
	for _, key := range want {
		wantSet[key] = true
	}
	if len(got) != len(wantSet) {
		t.Fatalf("JSON keys = %v, want %v", keys(got), want)
	}
	for key := range wantSet {
		if _, ok := got[key]; !ok {
			t.Errorf("missing JSON key %q", key)
		}
	}
	for key := range got {
		if !wantSet[key] {
			t.Errorf("unexpected JSON key %q", key)
		}
	}
}

func keys(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for key := range m {
		out = append(out, key)
	}
	return out
}

func TestCreateLinkErrors(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		createErr  error
		wantStatus int
		wantCode   string
	}{
		{"crm not found", `{"crm_id":"0","site_id":"3586"}`, nil, 404, "crm_client_not_found"},
		{"site not found", `{"crm_id":"1352","site_id":"9999"}`, nil, 404, "site_client_not_found"},
		{"last name mismatch", `{"crm_id":"1352","site_id":"3589"}`, nil, 422, "confirmation_required"},
		{"birthday mismatch", `{"crm_id":"1352","site_id":"3590"}`, nil, 422, "confirmation_required"},
		{"crm already linked", `{"crm_id":"1352","site_id":"3586"}`, link.ErrCRMAlreadyLinked, 409, "crm_already_linked"},
		{"site already linked", `{"crm_id":"1352","site_id":"3586"}`, link.ErrSiteAlreadyLinked, 409, "site_already_linked"},
		{"internal error is not leaked", `{"crm_id":"1352","site_id":"3586"}`, errors.New("pq: password=secret"), 500, "internal_error"},
		{"missing field", `{"crm_id":"1352"}`, nil, 400, "invalid_body"},
		{"blank id", `{"crm_id":"  ","site_id":"3586"}`, nil, 400, "invalid_id"},
		{"broken json", `{`, nil, 400, "invalid_body"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := newTestServer(t, &memLinkRepo{createErr: tc.createErr})
			body := tc.body
			switch tc.wantStatus {
			case http.StatusNotFound:
				var pair handlers.CreateRequest
				if err := json.Unmarshal([]byte(body), &pair); err != nil {
					t.Fatal(err)
				}
				siteID, err := strconv.ParseInt(pair.SiteID, 10, 64)
				if err != nil {
					t.Fatal(err)
				}
				body = withAssessmentToken(t, body, tokenForFailedSourceRead(t, ports.SystemClock{}, pair.CRMID, siteID))
			case http.StatusUnprocessableEntity, http.StatusConflict, http.StatusInternalServerError:
				body = withAssessmentToken(t, body, requireAssessmentToken(t, srv, body))
				if tc.createErr != nil {
					body = strings.TrimSuffix(body, "}") + `,"confirmed":true}`
				}
			}
			rec := do(t, srv, http.MethodPost, linksPath, body)
			if rec.Code != tc.wantStatus || errCode(t, rec) != tc.wantCode {
				t.Errorf("got %d %s, want %d %s", rec.Code, rec.Body, tc.wantStatus, tc.wantCode)
			}
			if strings.Contains(rec.Body.String(), "secret") {
				t.Error("internal error details leaked to the client")
			}
		})
	}
}

const exportCSVHeader = "\ufeffsite_id,site_full_name,site_birthday,crm_id,crm_full_name,crm_birthday\n"

func TestCreateListAndExport(t *testing.T) {
	srv := newTestServer(t, &memLinkRepo{})

	// ё/е: «Королёв» в CRM и «Королев» на сайте — это один человек; ID с пробелами обрезаются
	for _, body := range []string{
		`{"crm_id":"1352","site_id":"3586"}`,
		`{"crm_id":" 1354 ","site_id":" 3588 "}`,
	} {
		req := withAssessmentToken(t, body, requireAssessmentToken(t, srv, body))
		if strings.Contains(body, "1352") {
			req = strings.TrimSuffix(req, "}") + `,"confirmed":true}`
		}
		rec := do(t, srv, http.MethodPost, linksPath, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("create %s: %d %s", body, rec.Code, rec.Body)
		}
	}

	rec := do(t, srv, http.MethodGet, "/api/v1/links", "")
	var links []handlers.LinkResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &links); err != nil || len(links) != 2 {
		t.Fatalf("list: %v %s", err, rec.Body)
	}
	if links[1].CRMID != "1354" || links[1].SiteID != "3588" {
		t.Errorf("IDs must be trimmed: %+v", links[1])
	}

	rec = do(t, srv, http.MethodGet, "/api/v1/links/export.csv", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("export status %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/csv; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, `attachment; filename="client_links_`) {
		t.Errorf("Content-Disposition = %q", cd)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	want := exportCSVHeader + "3586,Иван Иванов,1982-04-15,1352,Иванов Иван Бек кызы,1982-04-15\n" +
		"3588,Пётр Королев,2001-09-09,1354,Королёв Пётр Сергеевич,2001-09-09\n"
	if rec.Body.String() != want {
		t.Errorf("export body = %q, want %q", rec.Body.String(), want)
	}
}

func TestExportEmpty(t *testing.T) {
	rec := do(t, newTestServer(t, &memLinkRepo{}), http.MethodGet, "/api/v1/links/export.csv", "")
	if rec.Code != http.StatusOK || rec.Body.String() != exportCSVHeader {
		t.Errorf("got %d %q", rec.Code, rec.Body)
	}
}

func TestExportKeepsLinksWithMissingCards(t *testing.T) {
	repo := &memLinkRepo{links: []link.ClientLink{
		{CRMID: "9999", SiteID: 3586},
		{CRMID: "1354", SiteID: 9999},
	}}
	rec := do(t, newTestServer(t, repo), http.MethodGet, "/api/v1/links/export.csv", "")
	want := exportCSVHeader + "3586,Иван Иванов,1982-04-15,9999,,\n" +
		"9999,,,1354,Королёв Пётр Сергеевич,2001-09-09\n"
	if rec.Code != http.StatusOK || rec.Body.String() != want {
		t.Errorf("got %d %q, want 200 %q", rec.Code, rec.Body, want)
	}
}

func TestExportErrorIsJSON(t *testing.T) {
	repo := &memLinkRepo{listErr: errors.New("pq: password=secret")}
	rec := do(t, newTestServer(t, repo), http.MethodGet, "/api/v1/links/export.csv", "")

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d, want 500", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	if code := errCode(t, rec); code != "internal_error" {
		t.Errorf("code = %q, want internal_error", code)
	}
	if strings.Contains(rec.Body.String(), "secret") {
		t.Error("internal error details leaked to the client")
	}
}

func TestHealth(t *testing.T) {
	rec := do(t, newTestServer(t, &memLinkRepo{}), http.MethodGet, "/healthz", "")
	if rec.Code != http.StatusOK {
		t.Errorf("got %d", rec.Code)
	}
}

func (m *memLinkRepo) LookupBySourceIDs(_ context.Context, crmID string, siteID int64) (bool, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var crm, site bool
	for _, record := range m.links {
		crm = crm || record.CRMID == crmID
		site = site || record.SiteID == siteID
	}
	return crm, site, nil
}

func TestSiteIDHTTP(t *testing.T) {
	for _, tc := range []struct{ input, canonical string }{
		{" -0 ", "0"}, {"-9223372036854775808", "-9223372036854775808"},
		{" +09223372036854775807 ", "9223372036854775807"},
	} {
		t.Run(tc.canonical, func(t *testing.T) {
			srv := newTestServer(t, &memLinkRepo{})
			rec := do(t, srv, http.MethodGet, "/api/v1/site-clients/"+url.PathEscape(tc.input), "")
			var card handlers.SiteClientResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &card); err != nil || rec.Code != 200 || card.ID != tc.canonical {
				t.Fatalf("card: %d %s", rec.Code, rec.Body)
			}
			pair, err := json.Marshal(handlers.AssessmentRequest{CRMID: "1352", SiteID: tc.input})
			if err != nil {
				t.Fatal(err)
			}
			rec = do(t, srv, http.MethodPost, assessmentPath, string(pair))
			var assessment handlers.AssessmentResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &assessment); err != nil || rec.Code != 200 || assessment.Status != "requires_confirmation" || assessment.Token == nil {
				t.Fatalf("assessment: %d %s", rec.Code, rec.Body)
			}
			req, err := json.Marshal(handlers.CreateRequest{CRMID: "1352", SiteID: tc.canonical, AssessmentToken: assessment.Token, Confirmed: new(true)})
			if err != nil {
				t.Fatal(err)
			}
			rec = do(t, srv, http.MethodPost, linksPath, string(req))
			var saved handlers.LinkResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil || rec.Code != 201 || saved.SiteID != tc.canonical {
				t.Fatalf("create: %d %s", rec.Code, rec.Body)
			}
			rec = do(t, srv, http.MethodGet, linksPath, "")
			var list []handlers.LinkResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || rec.Code != 200 || len(list) != 1 || list[0].SiteID != tc.canonical {
				t.Fatalf("list: %d %s", rec.Code, rec.Body)
			}
			rec = do(t, srv, http.MethodGet, linksPath+"/export.csv", "")
			want := exportCSVHeader + tc.canonical + ",Иван Иванов,1982-04-15,1352,Иванов Иван Бек кызы,1982-04-15\n"
			if rec.Code != 200 || rec.Body.String() != want {
				t.Fatalf("export: %d %s", rec.Code, rec.Body)
			}
		})
	}
}

func TestInvalidSiteIDHTTP(t *testing.T) {
	// Missing dependencies make an unintended call to a source fail the test.
	srv := newParityServerWithClock(t, nil, nil, nil, nil, &assessmentClock{})
	check := func(method, path, body, code string) {
		t.Helper()
		rec := do(t, srv, method, path, body)
		if rec.Code != 400 || errCode(t, rec) != code {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
	}
	for _, raw := range []string{" ", "1.0", "1e2", "0x1", "1_2", "9223372036854775808", "-9223372036854775809"} {
		check(http.MethodGet, "/api/v1/site-clients/"+url.PathEscape(raw), "", "invalid_id")
		check(http.MethodGet, "/api/v1/site-clients/"+url.PathEscape(raw)+"/candidates", "", "invalid_id")
		pair, err := json.Marshal(handlers.AssessmentRequest{CRMID: "1352", SiteID: raw})
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{assessmentPath, linksPath} {
			check(http.MethodPost, path, string(pair), "invalid_id")
		}
	}
	for _, path := range []string{assessmentPath, linksPath} {
		for _, body := range []string{"{\"crm_id\":\"1352\"}", "{\"crm_id\":\"1352\",\"site_id\":1}", "{\"crm_id\":\"1352\",\"site_id\":null}"} {
			check(http.MethodPost, path, body, "invalid_body")
		}
	}
}

const manualSearchPath = "/api/v1/crm-clients/search"

func TestManualSearchName(t *testing.T) {
	srv := newTestServer(t, &memLinkRepo{})
	for _, tc := range []struct {
		query string
		ids   []string
	}{
		{"Иван", []string{"1352", "1353"}},
		{"Иванов Иван", []string{"1352"}},
		{"Королёв Пётр", []string{"1354"}},
		{"Несуществующий", nil},
	} {
		t.Run(tc.query, func(t *testing.T) {
			body, _ := json.Marshal(map[string]string{"mode": "name", "query": tc.query})
			rec := do(t, srv, http.MethodPost, manualSearchPath, string(body))
			if rec.Code != 200 {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
			}
			cards := assertManualSearchSuccess(t, rec, "completed", len(tc.ids))
			for i, raw := range cards {
				assertJSONKeys(t, raw, []string{"id", "full_name", "birthday", "bitrix_url"})
				var card handlers.CRMClientResponse
				if err := json.Unmarshal(raw, &card); err != nil {
					t.Fatal(err)
				}
				if card.ID != tc.ids[i] || card.FullName == "" || card.BitrixURL != "https://bitrix.podari-zhizn.ru/page/children_database/deti/type/135/details/"+card.ID+"/" {
					t.Fatalf("card=%+v", card)
				}
			}
			if rec.Header().Get("Content-Type") != "application/json; charset=utf-8" {
				t.Fatal("wrong Content-Type")
			}
		})
	}
}

type manualSearchCRM struct {
	results               []client.CRMClient
	record                client.CRMClient
	err                   error
	searchCalls, getCalls int
	ctx                   context.Context
	query, id             string
	limit                 int
	after                 func()
}

func (s *manualSearchCRM) Search(ctx context.Context, query string, options ports.CRMSearchOptions) ([]client.CRMClient, error) {
	s.searchCalls++
	s.ctx, s.query, s.limit = ctx, query, options.Limit
	if s.after != nil {
		s.after()
	}
	return s.results, s.err
}
func (s *manualSearchCRM) GetByID(ctx context.Context, id string) (client.CRMClient, error) {
	s.getCalls++
	s.ctx, s.id = ctx, id
	if s.after != nil {
		s.after()
	}
	return s.record, s.err
}

func TestManualSearchIDAndContext(t *testing.T) {
	for _, mode := range []string{"name", "id"} {
		t.Run(mode, func(t *testing.T) {
			crm := &manualSearchCRM{record: client.CRMClient{ID: "1352", SourceFullName: "Иванов Иван"}}
			crm.results = []client.CRMClient{crm.record}
			srv := newSiteCandidateTestServer(t, crm, &siteCandidateSite{})
			body := `{"mode":"id","id":"1352"}`
			if mode == "name" {
				body = `{"mode":"name","query":"  Иванов Иван  "}`
			}
			req := httptest.NewRequest(http.MethodPost, manualSearchPath, strings.NewReader(body))
			req = req.WithContext(context.WithValue(req.Context(), contextMarkerKey{}, "marker"))
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code != 200 || crm.ctx != req.Context() {
				t.Fatalf("status=%d context lost", rec.Code)
			}
			if mode == "id" && (crm.getCalls != 1 || crm.searchCalls != 0 || crm.id != "1352") {
				t.Fatal("wrong ID dispatch")
			}
			if mode == "name" && (crm.getCalls != 0 || crm.searchCalls != 1 || crm.query != "Иванов Иван" || crm.limit != 50) {
				t.Fatal("wrong name dispatch")
			}
			cards := assertManualSearchSuccess(t, rec, "completed", 1)
			assertJSONKeys(t, cards[0], []string{"id", "full_name", "birthday", "bitrix_url"})
			var card handlers.CRMClientResponse
			if err := json.Unmarshal(cards[0], &card); err != nil {
				t.Fatal(err)
			}
			if card.ID != "1352" || card.FullName != "Иванов Иван" || card.Birthday != nil || card.BitrixURL != "https://bitrix.podari-zhizn.ru/page/children_database/deti/type/135/details/1352/" {
				t.Fatalf("card=%+v", card)
			}
			if rec.Header().Get("Content-Type") != "application/json; charset=utf-8" {
				t.Fatal("wrong Content-Type")
			}
		})
	}
}

func assertManualSearchSuccess(t *testing.T, rec *httptest.ResponseRecorder, status string, count int) []json.RawMessage {
	t.Helper()
	reason := ""
	if status == "partial" {
		reason = "page_budget_exceeded"
	}
	return assertManualSearchResult(t, rec, status, reason, count)
}

func assertManualSearchResult(t *testing.T, rec *httptest.ResponseRecorder, status, reason string, count int) []json.RawMessage {
	t.Helper()
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("HTTP %d %s (%v)", rec.Code, rec.Body, rec.Header())
	}
	keys := []string{"candidates", "search_status"}
	if reason != "" {
		keys = append(keys, "search_reason")
	}
	assertJSONKeys(t, rec.Body.Bytes(), keys)
	var result struct {
		Candidates   []json.RawMessage `json:"candidates"`
		SearchStatus string            `json:"search_status"`
		SearchReason string            `json:"search_reason"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || result.Candidates == nil || len(result.Candidates) != count || result.SearchStatus != status || result.SearchReason != reason {
		t.Fatalf("expected %s with %d candidates, got %s (%v)", status, count, rec.Body, err)
	}
	return result.Candidates
}

func assertManualSearchError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if rec.Code != status || errCode(t, rec) != code {
		t.Fatalf("got %d %s, want %d %s", rec.Code, rec.Body, status, code)
	}
	assertJSONKeys(t, rec.Body.Bytes(), []string{"code", "message"})
	if rec.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatal("wrong Content-Type")
	}
}

func TestManualSearchErrors(t *testing.T) {
	for _, mode := range []string{"name", "id"} {
		for _, tc := range []struct {
			name   string
			err    error
			status int
			code   string
		}{
			{"not found", client.ErrCRMNotFound, 404, "crm_client_not_found"},
			{"unavailable", ports.ErrCRMSourceUnavailable, 503, "crm_source_unavailable"},
			{"invalid response", ports.ErrCRMSourceInvalidResponse, 502, "crm_source_invalid_response"},
			{"search failed", ports.ErrCRMSearchFailed, 502, "crm_search_failed"},
			{"internal timeout", errors.Join(ports.ErrCRMSourceUnavailable, context.DeadlineExceeded), 503, "crm_source_unavailable"},
			{"DTO mapping", nil, 502, "invalid_source_client_data"},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				crm := &manualSearchCRM{err: tc.err, record: client.CRMClient{ID: "01"}, results: []client.CRMClient{{ID: "1352"}, {ID: "01"}}}
				body := `{"mode":"id","id":"1352"}`
				if mode == "name" {
					body = `{"mode":"name","query":"Иван"}`
				}
				srv := newSiteCandidateTestServer(t, crm, &siteCandidateSite{})
				rec := do(t, srv, http.MethodPost, manualSearchPath, body)
				assertManualSearchError(t, rec, tc.status, tc.code)
			})
		}
	}
}

func TestManualSearchValidationDoesNotReadSources(t *testing.T) {
	for _, tc := range []struct {
		body   string
		status int
		code   string
	}{
		{`{}`, 400, "invalid_body"},
		{`{"mode":"name","query":"Иван","id":null}`, 400, "invalid_body"},
		{`{"mode":"id","id":"01"}`, 400, "invalid_body"},
		{`{"mode":"name","query":"   "}`, 400, "invalid_body"},
		{`{"mode":"name","query":"И"}`, 400, "query_too_short"},
		{`{"mode":"name","query":" А "}`, 400, "query_too_short"},
		{`{"mode":"id","id":1}`, 400, "invalid_body"},
		{`{"mode":"id","id":"1"} {}`, 400, "invalid_body"},
		{strings.Repeat(" ", 16*1024+1), 413, "request_too_large"},
	} {
		crm := &manualSearchCRM{}
		site := &siteCandidateSite{}
		rec := do(t, newSiteCandidateTestServer(t, crm, site), http.MethodPost, manualSearchPath, tc.body)
		assertManualSearchError(t, rec, tc.status, tc.code)
		if crm.searchCalls != 0 || crm.getCalls != 0 || site.ctx != nil {
			t.Fatal("invalid body reached source")
		}
	}
}

func TestManualSearchNameBoundariesAndExhaustion(t *testing.T) {
	for _, query := range []string{"Ив", "А Б"} {
		crm := &manualSearchCRM{results: []client.CRMClient{{ID: "1"}}}
		srv := newSiteCandidateTestServer(t, crm, &siteCandidateSite{})
		body := fmt.Sprintf(`{"mode":"name","query":%q}`, query)
		if rec := do(t, srv, http.MethodPost, manualSearchPath, body); rec.Code != 200 || crm.searchCalls != 1 || crm.query != query {
			t.Fatalf("query %q: %d %s, calls=%d", query, rec.Code, rec.Body, crm.searchCalls)
		}
		crm.err = ports.ErrCRMSearchIncomplete
		cards := assertManualSearchSuccess(t, do(t, srv, http.MethodPost, manualSearchPath, body), "partial", 1)
		assertJSONKeys(t, cards[0], []string{"id", "full_name", "birthday", "bitrix_url"})
		var card handlers.CRMClientResponse
		if err := json.Unmarshal(cards[0], &card); err != nil || card.ID != "1" {
			t.Fatalf("unexpected partial card %s (%v)", cards[0], err)
		}
		assertManualSearchError(t, do(t, srv, http.MethodGet, "/api/v1/crm-clients?q="+url.QueryEscape(query), ""), 502, "crm_search_failed")
		crm.results = nil
		assertManualSearchSuccess(t, do(t, srv, http.MethodPost, manualSearchPath, body), "partial", 0)
		crm.err = nil
		if rec := do(t, srv, http.MethodGet, "/api/v1/crm-clients?q=%D0%98", ""); rec.Code != 200 || crm.query != "И" {
			t.Fatalf("legacy GET: %d %s, query=%q", rec.Code, rec.Body, crm.query)
		}
	}
}

func TestManualSearchIncomingContext(t *testing.T) {
	for _, mode := range []string{"name", "id"} {
		for _, deadline := range []bool{false, true} {
			for _, incomplete := range []bool{false, true} {
				if incomplete && mode == "id" {
					continue
				}
				t.Run(fmt.Sprintf("%s/deadline=%t/incomplete=%t", mode, deadline, incomplete), func(t *testing.T) {
					ctx, cancel := context.WithCancel(context.Background())
					defer cancel()
					status, code := 499, "request_canceled"
					if deadline {
						ctx, cancel = context.WithDeadline(context.Background(), time.Unix(1, 0))
						defer cancel()
						status, code = 504, "timeout"
					}
					crm := &manualSearchCRM{record: client.CRMClient{ID: "1"}, results: []client.CRMClient{{ID: "1"}}, after: cancel}
					if incomplete {
						crm.err = errors.Join(ports.ErrCRMSearchFailed, ports.ErrCRMSearchIncomplete)
					}
					body := `{"mode":"id","id":"1"}`
					if mode == "name" {
						body = `{"mode":"name","query":"Иван"}`
					}
					req := httptest.NewRequest(http.MethodPost, manualSearchPath, strings.NewReader(body)).WithContext(ctx)
					rec := httptest.NewRecorder()
					newSiteCandidateTestServer(t, crm, &siteCandidateSite{}).ServeHTTP(rec, req)
					assertManualSearchError(t, rec, status, code)
					if crm.ctx != ctx {
						t.Fatal("context lost")
					}
				})
			}
		}
	}
}

func (*memLinkRepo) RevokeLink(context.Context, uuid.UUID, string, string) error {
	panic("unexpected revoke")
}
func (*memLinkRepo) ReplaceLink(context.Context, uuid.UUID, ports.LinkWrite, string) (link.ClientLink, error) {
	panic("unexpected replace")
}

func (*memLinkRepo) LinkByID(context.Context, uuid.UUID) (link.ClientLink, error) {
	panic("unexpected link lookup")
}
func (*memLinkRepo) LookupExcluding(context.Context, uuid.UUID, string, int64) (bool, bool, error) {
	panic("unexpected excluding lookup")
}
