package http_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	web "github.com/437i/client-matcher/backend/internal/adapters/inbound/http"
	"github.com/437i/client-matcher/backend/internal/adapters/inbound/http/handlers"
	tokenOutbound "github.com/437i/client-matcher/backend/internal/adapters/outbound"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/application/services"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/openapi"
)

var caseTime = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

type stubCaseRepo struct {
	cases         map[int64]ports.MatchingCase
	activeLinks   map[int64]link.ClientLink
	leaseActive   map[int64]bool
	listRows      []ports.MatchingCase
	listErr       error
	getErr        error
	activeLinkErr error
	markOpenedErr error
	applyErr      error

	listCalls       int
	getCalls        int
	activeLinkCalls int
	markCalls       int
	applyCalls      int
	lastFilter      ports.CaseFilter
	lastMarkSiteID  int64
	lastApplySiteID int64
	lastApplyRev    int64
	lastApplyResult ports.CaseResult
	now             time.Time
}

func (r *stubCaseRepo) currentTime() time.Time {
	if r.now.IsZero() {
		return caseTime
	}
	return r.now
}

func stubRetryableState(state string) bool {
	switch state {
	case "needs_review", "no_candidates", "insufficient_data", "search_failed":
		return true
	default:
		return false
	}
}

func (r *stubCaseRepo) GetCase(_ context.Context, id int64) (ports.MatchingCase, error) {
	r.getCalls++
	if r.getErr != nil {
		return ports.MatchingCase{}, r.getErr
	}
	c, ok := r.cases[id]
	if !ok {
		return ports.MatchingCase{}, ports.ErrCaseNotFound
	}
	return c, nil
}

func (r *stubCaseRepo) ClaimCase(context.Context, string, time.Duration) (ports.MatchingCase, ports.Lease, error) {
	return ports.MatchingCase{}, ports.Lease{}, ports.ErrCaseNotFound
}

func (r *stubCaseRepo) FinishCase(context.Context, int64, ports.Lease, ports.CaseResult) error {
	return ports.ErrLeaseLost
}

func (r *stubCaseRepo) ListCases(_ context.Context, f ports.CaseFilter) ([]ports.MatchingCase, error) {
	r.listCalls++
	r.lastFilter = f
	if r.listErr != nil {
		return nil, r.listErr
	}
	filtered := make([]ports.MatchingCase, 0, len(r.listRows))
	for _, c := range r.listRows {
		if len(f.States) > 0 {
			allowed := false
			for _, state := range f.States {
				if c.State == state {
					allowed = true
					break
				}
			}
			if !allowed {
				continue
			}
		}
		if f.BeforeUpdatedAt != nil {
			if c.UpdatedAt.After(*f.BeforeUpdatedAt) {
				continue
			}
			if c.UpdatedAt.Equal(*f.BeforeUpdatedAt) && c.SiteID >= f.BeforeSiteID {
				continue
			}
		}
		filtered = append(filtered, c)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if !filtered[i].UpdatedAt.Equal(filtered[j].UpdatedAt) {
			return filtered[i].UpdatedAt.After(filtered[j].UpdatedAt)
		}
		return filtered[i].SiteID > filtered[j].SiteID
	})
	if f.Limit > 0 && len(filtered) > f.Limit {
		filtered = filtered[:f.Limit]
	}
	return filtered, nil
}

func (r *stubCaseRepo) MarkCaseOpened(_ context.Context, id int64) (ports.MatchingCase, error) {
	r.markCalls++
	r.lastMarkSiteID = id
	if r.markOpenedErr != nil {
		return ports.MatchingCase{}, r.markOpenedErr
	}
	c, ok := r.cases[id]
	if !ok {
		return ports.MatchingCase{}, ports.ErrCaseNotFound
	}
	if c.FirstOpenedAt == nil {
		now := r.currentTime()
		c.FirstOpenedAt = &now
	}
	r.cases[id] = c
	return c, nil
}

func (r *stubCaseRepo) ActiveLinkBySite(_ context.Context, id int64) (link.ClientLink, error) {
	r.activeLinkCalls++
	if r.activeLinkErr != nil {
		return link.ClientLink{}, r.activeLinkErr
	}
	if saved, ok := r.activeLinks[id]; ok {
		return saved, nil
	}
	return link.ClientLink{}, link.ErrNotFound
}

func (r *stubCaseRepo) ApplyManualRetry(_ context.Context, id, expectedRevision int64, result ports.CaseResult) (ports.MatchingCase, error) {
	r.applyCalls++
	r.lastApplySiteID = id
	r.lastApplyRev = expectedRevision
	r.lastApplyResult = result
	if r.applyErr != nil {
		return ports.MatchingCase{}, r.applyErr
	}
	c, ok := r.cases[id]
	if !ok {
		return ports.MatchingCase{}, ports.ErrCaseNotFound
	}
	if c.Revision != expectedRevision || r.leaseActive[id] {
		return ports.MatchingCase{}, ports.ErrRevisionConflict
	}
	if !stubRetryableState(c.State) || !stubRetryableState(result.State) {
		return ports.MatchingCase{}, ports.ErrCaseNotRetryable
	}
	if _, hasLink := r.activeLinks[id]; hasLink {
		return ports.MatchingCase{}, ports.ErrCaseNotRetryable
	}
	c.State = result.State
	c.ReasonCode = result.ReasonCode
	c.ManualOnly = true
	c.SearchStatus = result.SearchStatus
	if result.SearchCompletedAt != nil {
		c.SearchCompletedAt = result.SearchCompletedAt
	}
	if result.CandidateIDs != nil {
		c.CandidateIDs = append([]string{}, result.CandidateIDs...)
		c.CandidateCount = result.CandidateCount
	}
	if result.VerificationStatus != nil {
		c.VerificationStatus = result.VerificationStatus
		c.VerificationCheckedCount = result.VerificationCheckedCount
		c.EligibleCount = result.EligibleCount
	}
	c.NextAttemptAt = nil
	c.AttemptCount++
	c.Revision++
	c.UpdatedAt = r.currentTime()
	r.cases[id] = c
	return c, nil
}

type httpCRMStub struct {
	records     map[string]client.CRMClient
	results     []client.CRMClient
	searchErr   error
	getErr      error
	searchCalls int
	getCalls    []string
	searchFn    func(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error)
	afterSearch func()
}

func (s *httpCRMStub) Search(ctx context.Context, query string, opts ports.CRMSearchOptions) ([]client.CRMClient, error) {
	s.searchCalls++
	if s.searchFn != nil {
		res, err := s.searchFn(ctx, query, opts)
		if s.afterSearch != nil {
			s.afterSearch()
		}
		return res, err
	}
	if s.afterSearch != nil {
		s.afterSearch()
	}
	return s.results, s.searchErr
}

func (s *httpCRMStub) GetByID(_ context.Context, id string) (client.CRMClient, error) {
	s.getCalls = append(s.getCalls, id)
	if s.getErr != nil {
		return client.CRMClient{}, s.getErr
	}
	record, ok := s.records[id]
	if !ok {
		return client.CRMClient{}, client.ErrCRMNotFound
	}
	return record, nil
}

type httpCRMBatchStub struct {
	*httpCRMStub
	batchErr   error
	batchCalls int
	batchIDs   []string
}

func (s *httpCRMBatchStub) GetByIDs(_ context.Context, ids []string) (map[string]client.CRMClient, error) {
	s.batchCalls++
	s.batchIDs = append([]string{}, ids...)
	if s.batchErr != nil {
		return nil, s.batchErr
	}
	records := make(map[string]client.CRMClient, len(ids))
	for _, id := range ids {
		if record, ok := s.records[id]; ok {
			records[id] = record
		}
	}
	return records, nil
}

type httpSiteStub struct {
	records  map[int64]client.SiteClient
	err      error
	getCalls []int64
}

func (s *httpSiteStub) GetByID(_ context.Context, id int64) (client.SiteClient, error) {
	s.getCalls = append(s.getCalls, id)
	if s.err != nil {
		return client.SiteClient{}, s.err
	}
	record, ok := s.records[id]
	if !ok {
		return client.SiteClient{}, client.ErrSiteNotFound
	}
	return record, nil
}

type httpSiteBatchStub struct {
	*httpSiteStub
	batchErr   error
	batchCalls int
	batchIDs   []int64
}

func (s *httpSiteBatchStub) GetByIDs(_ context.Context, ids []int64) (map[int64]client.SiteClient, error) {
	s.batchCalls++
	s.batchIDs = append([]int64{}, ids...)
	if s.batchErr != nil {
		return nil, s.batchErr
	}
	records := make(map[int64]client.SiteClient, len(ids))
	for _, id := range ids {
		if record, ok := s.records[id]; ok {
			records[id] = record
		}
	}
	return records, nil
}

func newCaseHandlerForTest(t *testing.T, cases ports.CaseRepo, crm ports.CRMReader, site ports.SiteReader, clock ports.Clock) *handlers.CaseHandler {
	t.Helper()
	if cases == nil {
		cases = &stubCaseRepo{}
	}
	if crm == nil {
		crm = &httpCRMStub{}
	}
	if site == nil {
		site = &httpSiteStub{}
	}
	if clock == nil {
		clock = ports.SystemClock{}
	}
	svc, err := services.NewCaseQueryService(cases, services.NewClientSearchService(crm, site), clock, nil, services.CaseQueryOptions{})
	if err != nil {
		t.Fatalf("new case query service: %v", err)
	}
	return handlers.NewCaseHandler(svc)
}

func defaultCaseHandler(t *testing.T) *handlers.CaseHandler {
	t.Helper()
	return newCaseHandlerForTest(t, nil, nil, nil, nil)
}

func newCaseServer(t *testing.T, cases ports.CaseRepo, crm ports.CRMReader, site ports.SiteReader, clock ports.Clock, links *stubLink) *gin.Engine {
	t.Helper()
	if links == nil {
		links = &stubLink{}
	}
	if clock == nil {
		clock = ports.SystemClock{}
	}
	search := services.NewClientSearchService(crm, site)
	caseSvc, err := services.NewCaseQueryService(cases, search, clock, nil, services.CaseQueryOptions{})
	if err != nil {
		t.Fatalf("new case query service: %v", err)
	}
	linkSvc := services.NewClientLinkService(crm, site, links, tokenOutbound.NewHMACToken([32]byte{1}, clock), clock)
	srv, err := web.NewRouter(
		handlers.NewClientHandler(search),
		handlers.NewLinkHandler(linkSvc, true),
		handlers.NewAssessmentHandler(linkSvc, true),
		handlers.NewCaseHandler(caseSvc),
		handlers.NewHealthHandler(func(context.Context) error { return nil }),
	)
	if err != nil {
		t.Fatalf("build router: %v", err)
	}
	return srv
}

func caseResponseKeys() []string {
	return []string{
		"site_id", "state", "reason_code", "manual_only", "search_status", "search_completed_at",
		"candidate_count", "attempt_count", "retry_at", "discovered_at", "source_created_at",
		"first_opened_at", "updated_at", "revision", "linked_link_id", "linked_crm_id", "allowed_actions",
	}
}

func fixedCase(siteID int64, state string, updatedAt time.Time) ports.MatchingCase {
	return ports.MatchingCase{
		SiteID:         siteID,
		State:          state,
		DiscoveredAt:   updatedAt.Add(-time.Hour),
		UpdatedAt:      updatedAt,
		Revision:       3,
		CandidateIDs:   []string{"101"},
		CandidateCount: 1,
		AttemptCount:   1,
	}
}

func TestMatchingCasesListHTTP(t *testing.T) {
	repo := &stubCaseRepo{
		now: caseTime,
		listRows: []ports.MatchingCase{
			fixedCase(2, "needs_review", caseTime.Add(time.Minute)),
			fixedCase(1, "no_candidates", caseTime),
			fixedCase(3, "linked", caseTime.Add(-time.Minute)),
			fixedCase(4, "pending", caseTime.Add(-time.Minute)),
		},
	}
	crm := &httpCRMStub{searchErr: errors.New("CRM must not be read")}
	site := &httpSiteStub{err: errors.New("SITE must not be read")}
	srv := newCaseServer(t, repo, crm, site, nil, nil)

	rec := do(t, srv, http.MethodGet, "/api/v1/matching-cases?scope=open", "")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status=%d headers=%v body=%s", rec.Code, rec.Header(), rec.Body)
	}
	assertJSONKeys(t, rec.Body.Bytes(), []string{"items", "next_cursor"})
	var list struct {
		Items      []map[string]json.RawMessage `json:"items"`
		NextCursor *string                      `json:"next_cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if list.NextCursor != nil || len(list.Items) != 3 {
		t.Fatalf("list = %s", rec.Body)
	}
	wantOrder := []string{"2", "1", "4"}
	for i, item := range list.Items {
		assertKeys(t, item, caseResponseKeys())
		var siteID, state string
		_ = json.Unmarshal(item["site_id"], &siteID)
		_ = json.Unmarshal(item["state"], &state)
		if siteID != wantOrder[i] {
			t.Fatalf("order[%d] = %s, want %s (%s)", i, siteID, wantOrder[i], rec.Body)
		}
		if state == "linked" || siteID == "3" {
			t.Fatalf("linked case leaked into open scope: %s", item)
		}
	}
	if string(list.Items[0]["allowed_actions"]) != `["retry_search"]` {
		t.Fatalf("needs_review allowed_actions = %s", list.Items[0]["allowed_actions"])
	}
	if string(list.Items[1]["allowed_actions"]) != `["retry_search"]` {
		t.Fatalf("no_candidates allowed_actions = %s", list.Items[1]["allowed_actions"])
	}
	if string(list.Items[2]["allowed_actions"]) != `[]` {
		t.Fatalf("pending allowed_actions = %s", list.Items[2]["allowed_actions"])
	}
	for _, forbidden := range []string{"lease_owner", "lease_until", "generation"} {
		if strings.Contains(rec.Body.String(), forbidden) {
			t.Fatalf("response contains forbidden %q: %s", forbidden, rec.Body)
		}
	}
	if crm.searchCalls != 0 || len(crm.getCalls) != 0 || len(site.getCalls) != 0 {
		t.Fatal("list must not read sources")
	}

	rec = do(t, srv, http.MethodGet, "/api/v1/matching-cases?scope=closed", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("closed status=%d body=%s", rec.Code, rec.Body)
	}
	var closed struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &closed); err != nil || len(closed.Items) != 1 || string(closed.Items[0]["allowed_actions"]) != `[]` {
		t.Fatalf("closed list = %s", rec.Body)
	}
	if _, ok := closed.Items[0]["linked_link_id"]; !ok {
		t.Fatal("linked_link_id missing")
	}

	rec = do(t, srv, http.MethodGet, "/api/v1/matching-cases?scope=open&state=needs_review,linked", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("state filter status=%d body=%s", rec.Code, rec.Body)
	}
	var filtered struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &filtered); err != nil || len(filtered.Items) != 1 {
		t.Fatalf("filtered list = %s", rec.Body)
	}
	if string(filtered.Items[0]["site_id"]) != `"2"` {
		t.Fatalf("unexpected filtered item %s", filtered.Items[0])
	}

	callsBefore := repo.listCalls
	rec = do(t, srv, http.MethodGet, "/api/v1/matching-cases?scope=open&state=linked", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("empty intersection status=%d body=%s", rec.Code, rec.Body)
	}
	var empty struct {
		Items      []json.RawMessage `json:"items"`
		NextCursor *string           `json:"next_cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &empty); err != nil || empty.Items == nil || len(empty.Items) != 0 || empty.NextCursor != nil {
		t.Fatalf("empty intersection = %s (%v)", rec.Body, err)
	}
	if repo.listCalls != callsBefore {
		t.Fatal("empty intersection called repository")
	}
}

func TestMatchingCasesListPaginationHTTP(t *testing.T) {
	repo := &stubCaseRepo{
		now: caseTime,
		listRows: []ports.MatchingCase{
			fixedCase(3, "needs_review", caseTime.Add(2*time.Minute)),
			fixedCase(2, "needs_review", caseTime.Add(time.Minute)),
			fixedCase(1, "no_candidates", caseTime),
		},
	}
	srv := newCaseServer(t, repo, &httpCRMStub{}, &httpSiteStub{}, nil, nil)

	rec := do(t, srv, http.MethodGet, "/api/v1/matching-cases?scope=open&limit=2", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
	}
	var first struct {
		Items      []map[string]json.RawMessage `json:"items"`
		NextCursor *string                      `json:"next_cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil || len(first.Items) != 2 || first.NextCursor == nil {
		t.Fatalf("first page = %s (%v)", rec.Body, err)
	}
	if repo.lastFilter.Limit != 3 {
		t.Fatalf("limit+1 = %d, want 3", repo.lastFilter.Limit)
	}
	rec = do(t, srv, http.MethodGet, "/api/v1/matching-cases?scope=open&limit=2&cursor="+*first.NextCursor, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("second status=%d body=%s", rec.Code, rec.Body)
	}
	var second struct {
		Items      []map[string]json.RawMessage `json:"items"`
		NextCursor *string                      `json:"next_cursor"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil || len(second.Items) != 1 || second.NextCursor != nil {
		t.Fatalf("second page = %s (%v)", rec.Body, err)
	}
	if string(second.Items[0]["site_id"]) != `"1"` {
		t.Fatalf("second page item = %s", second.Items[0])
	}
	if repo.lastFilter.BeforeUpdatedAt == nil || !repo.lastFilter.BeforeUpdatedAt.Equal(caseTime.Add(time.Minute)) || repo.lastFilter.BeforeSiteID != 2 {
		t.Fatalf("cursor filter = %+v", repo.lastFilter)
	}
}

func TestMatchingCasesListInvalidQueryHTTP(t *testing.T) {
	for _, query := range []string{
		"", "?scope=all", "?scope=OPEN", "?scope=open&state=unknown",
		"?scope=open&state=needs_review,", "?scope=open&state=", "?scope=open&limit=0",
		"?scope=open&limit=101", "?scope=open&limit=abc", "?scope=open&limit=",
		"?scope=open&cursor=not-base64", "?scope=open&cursor=",
	} {
		t.Run(query, func(t *testing.T) {
			repo := &stubCaseRepo{}
			rec := do(t, newCaseServer(t, repo, &httpCRMStub{}, &httpSiteStub{}, nil, nil), http.MethodGet, "/api/v1/matching-cases"+query, "")
			if rec.Code != http.StatusBadRequest || errCode(t, rec) != "invalid_query" {
				t.Fatalf("got %d %s", rec.Code, rec.Body)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
			}
			assertJSONKeys(t, rec.Body.Bytes(), []string{"code", "message"})
			if repo.listCalls != 0 {
				t.Fatal("invalid query reached repository")
			}
		})
	}
}

func TestMatchingCasesDetailHTTP(t *testing.T) {
	linkID := uuid.New()
	activeCreated := caseTime.Add(-2 * time.Hour)
	repo := &stubCaseRepo{
		now: caseTime,
		cases: map[int64]ports.MatchingCase{
			42: {
				SiteID:         42,
				State:          "needs_review",
				ReasonCode:     strPtr("candidates_require_review"),
				ManualOnly:     true,
				SearchStatus:   strPtr("completed"),
				CandidateIDs:   []string{"101", "102", "999"},
				CandidateCount: 3,
				AttemptCount:   1,
				DiscoveredAt:   caseTime.Add(-3 * time.Hour),
				UpdatedAt:      caseTime.Add(-time.Hour),
				Revision:       7,
				LinkedLinkID:   &linkID,
				LinkedCRMID:    strPtr("104"),
			},
		},
		activeLinks: map[int64]link.ClientLink{
			42: {ID: linkID, CRMID: "104", SiteID: 42, CreatedAt: activeCreated},
		},
	}
	crm := &httpCRMBatchStub{httpCRMStub: &httpCRMStub{records: map[string]client.CRMClient{
		"101": {ID: "101", SourceFullName: "Иванов Иван", Birthday: &client.Date{Year: 1990, Month: 1, Day: 2}},
		"102": {ID: "102", SourceFullName: "Петров Пётр"},
		"104": {ID: "104", SourceFullName: "Сидоров Сидор", Birthday: &client.Date{Year: 1988, Month: 3, Day: 4}},
	}}}
	site := &httpSiteBatchStub{httpSiteStub: &httpSiteStub{records: map[int64]client.SiteClient{
		42: {ID: 42, FullName: "Иван Иванов", Birthday: &client.Date{Year: 1990, Month: 1, Day: 2}},
	}}}
	links := &stubLink{}
	srv := newCaseServer(t, repo, crm, site, nil, links)

	rec := do(t, srv, http.MethodGet, "/api/v1/matching-cases/42", "")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status=%d headers=%v body=%s", rec.Code, rec.Header(), rec.Body)
	}
	assertJSONKeys(t, rec.Body.Bytes(), append(caseResponseKeys(), "site", "candidates", "active_link"))
	var detail struct {
		SiteID         string                     `json:"site_id"`
		Revision       int64                      `json:"revision"`
		ManualOnly     bool                       `json:"manual_only"`
		FirstOpenedAt  *string                    `json:"first_opened_at"`
		UpdatedAt      string                     `json:"updated_at"`
		AllowedActions []string                   `json:"allowed_actions"`
		Site           map[string]json.RawMessage `json:"site"`
		Candidates     []struct {
			CRMID string                     `json:"crm_id"`
			CRM   map[string]json.RawMessage `json:"crm"`
		} `json:"candidates"`
		ActiveLink *map[string]json.RawMessage `json:"active_link"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.SiteID != "42" || detail.Revision != 7 || detail.FirstOpenedAt == nil || detail.UpdatedAt != caseTime.Add(-time.Hour).Format(time.RFC3339Nano) {
		t.Fatalf("detail = %s", rec.Body)
	}
	if len(detail.AllowedActions) != 0 {
		t.Fatalf("allowed_actions with active link = %v", detail.AllowedActions)
	}
	assertKeys(t, detail.Site, []string{"id", "full_name", "birthday"})
	if len(detail.Candidates) != 3 || detail.Candidates[0].CRMID != "101" || detail.Candidates[1].CRMID != "102" || detail.Candidates[2].CRMID != "999" {
		t.Fatalf("candidate order = %s", rec.Body)
	}
	if detail.Candidates[0].CRM == nil || detail.Candidates[1].CRM == nil {
		t.Fatal("existing CRM cards missing")
	}
	if detail.Candidates[2].CRM != nil {
		t.Fatal("missing CRM card must be null")
	}
	if detail.ActiveLink == nil || string((*detail.ActiveLink)["crm_id"]) != `"104"` {
		t.Fatalf("active_link = %s", rec.Body)
	}
	if repo.markCalls != 1 || repo.lastMarkSiteID != 42 || repo.applyCalls != 0 {
		t.Fatalf("repo calls mark=%d apply=%d", repo.markCalls, repo.applyCalls)
	}
	if crm.searchCalls != 0 || len(links.decisions) != 0 {
		t.Fatalf("detail performed search or save: search=%d decisions=%d", crm.searchCalls, len(links.decisions))
	}
	if crm.batchCalls != 1 || len(crm.getCalls) != 0 || site.batchCalls != 1 || len(site.getCalls) != 0 {
		t.Fatalf("batch usage crm=%d/%d site=%d/%d", crm.batchCalls, len(crm.getCalls), site.batchCalls, len(site.getCalls))
	}
	wantIDs := []string{"101", "102", "999", "104"}
	if len(crm.batchIDs) != len(wantIDs) {
		t.Fatalf("batch ids = %v, want %v", crm.batchIDs, wantIDs)
	}
	for i := range wantIDs {
		if crm.batchIDs[i] != wantIDs[i] {
			t.Fatalf("batch ids = %v, want %v", crm.batchIDs, wantIDs)
		}
	}

	// Second open is idempotent: first_opened_at stays and other fields do not change.
	firstOpened := *detail.FirstOpenedAt
	rec = do(t, srv, http.MethodGet, "/api/v1/matching-cases/42", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("second open status=%d body=%s", rec.Code, rec.Body)
	}
	var second struct {
		FirstOpenedAt string `json:"first_opened_at"`
		Revision      int64  `json:"revision"`
		UpdatedAt     string `json:"updated_at"`
		ManualOnly    bool   `json:"manual_only"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &second); err != nil {
		t.Fatal(err)
	}
	if second.FirstOpenedAt != firstOpened || second.Revision != 7 || second.UpdatedAt != detail.UpdatedAt || !second.ManualOnly {
		t.Fatalf("second open changed case: %s", rec.Body)
	}
}

func TestMatchingCasesDetailFallbackAndMissingSiteHTTP(t *testing.T) {
	repo := &stubCaseRepo{
		now: caseTime,
		cases: map[int64]ports.MatchingCase{
			43: {
				SiteID:         43,
				State:          "no_candidates",
				CandidateIDs:   []string{"101", "999"},
				CandidateCount: 2,
				DiscoveredAt:   caseTime.Add(-time.Hour),
				UpdatedAt:      caseTime.Add(-time.Hour),
				Revision:       1,
			},
		},
	}
	crm := &httpCRMStub{records: map[string]client.CRMClient{
		"101": {ID: "101", SourceFullName: "Иванов Иван"},
	}}
	site := &httpSiteStub{}
	srv := newCaseServer(t, repo, crm, site, nil, nil)

	rec := do(t, srv, http.MethodGet, "/api/v1/matching-cases/43", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	var detail map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if string(detail["site"]) != "null" {
		t.Fatalf("missing site must be null: %s", detail["site"])
	}
	if string(detail["active_link"]) != "null" {
		t.Fatalf("missing active link must be null: %s", detail["active_link"])
	}
	if string(detail["allowed_actions"]) != `["retry_search"]` {
		t.Fatalf("allowed_actions = %s", detail["allowed_actions"])
	}
	var candidates []struct {
		CRMID string          `json:"crm_id"`
		CRM   json.RawMessage `json:"crm"`
	}
	if err := json.Unmarshal(detail["candidates"], &candidates); err != nil || len(candidates) != 2 {
		t.Fatalf("candidates = %s (%v)", detail["candidates"], err)
	}
	if candidates[0].CRMID != "101" || string(candidates[0].CRM) == "null" || candidates[1].CRMID != "999" || string(candidates[1].CRM) != "null" {
		t.Fatalf("candidates = %s", detail["candidates"])
	}
	if crm.searchCalls != 0 || len(site.getCalls) != 1 || site.getCalls[0] != 43 {
		t.Fatalf("fallback calls site=%v search=%d", site.getCalls, crm.searchCalls)
	}
	if len(crm.getCalls) != 2 || crm.getCalls[0] != "101" || crm.getCalls[1] != "999" {
		t.Fatalf("fallback CRM ids = %v", crm.getCalls)
	}
}

func TestMatchingCasesDetailErrorsHTTP(t *testing.T) {
	baseCase := ports.MatchingCase{
		SiteID:         44,
		State:          "needs_review",
		CandidateIDs:   []string{"101"},
		CandidateCount: 1,
		DiscoveredAt:   caseTime.Add(-time.Hour),
		UpdatedAt:      caseTime.Add(-time.Hour),
		Revision:       2,
	}
	for _, tc := range []struct {
		name       string
		path       string
		httpErr    error
		getErr     error
		siteErr    error
		crmErr     error
		wantStatus int
		wantCode   string
	}{
		{name: "missing case", path: "/api/v1/matching-cases/44", wantStatus: 404, wantCode: "case_not_found"},
		{name: "historical without case", path: "/api/v1/matching-cases/999", wantStatus: 404, wantCode: "case_not_found"},
		{name: "invalid site id", path: "/api/v1/matching-cases/abc", wantStatus: 400, wantCode: "invalid_id"},
		{name: "site unavailable", path: "/api/v1/matching-cases/44", siteErr: ports.ErrSiteSourceUnavailable, wantStatus: 503, wantCode: "site_source_unavailable"},
		{name: "crm unavailable", path: "/api/v1/matching-cases/44", crmErr: ports.ErrCRMSourceUnavailable, wantStatus: 503, wantCode: "crm_source_unavailable"},
		{name: "site invalid data", path: "/api/v1/matching-cases/44", siteErr: client.ErrInvalidSourceData, wantStatus: 502, wantCode: "invalid_source_client_data"},
		{name: "crm invalid response", path: "/api/v1/matching-cases/44", crmErr: ports.ErrCRMSourceInvalidResponse, wantStatus: 502, wantCode: "crm_source_invalid_response"},
		{name: "crm invalid card", path: "/api/v1/matching-cases/44", crmErr: client.ErrInvalidSourceData, wantStatus: 502, wantCode: "invalid_source_client_data"},
		{name: "site timeout", path: "/api/v1/matching-cases/44", siteErr: context.DeadlineExceeded, wantStatus: 504, wantCode: "timeout"},
		{name: "storage failure", path: "/api/v1/matching-cases/44", getErr: errors.New("PRIVATE_SYNTHETIC_SQL"), wantStatus: 500, wantCode: "internal_error"},
		{name: "canceled", path: "/api/v1/matching-cases/44", getErr: context.Canceled, wantStatus: 499, wantCode: "request_canceled"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &stubCaseRepo{now: caseTime, getErr: tc.getErr}
			if tc.name != "missing case" && tc.path == "/api/v1/matching-cases/44" {
				repo.cases = map[int64]ports.MatchingCase{44: baseCase}
			}
			crm := &httpCRMStub{records: map[string]client.CRMClient{"101": {ID: "101", SourceFullName: "Иванов Иван"}}, getErr: tc.crmErr}
			site := &httpSiteStub{records: map[int64]client.SiteClient{44: {ID: 44, FullName: "Иван Иванов"}}, err: tc.siteErr}
			rec := do(t, newCaseServer(t, repo, crm, site, nil, nil), http.MethodGet, tc.path, "")
			if rec.Code != tc.wantStatus || errCode(t, rec) != tc.wantCode {
				t.Fatalf("got %d %s, want %d %s", rec.Code, rec.Body, tc.wantStatus, tc.wantCode)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
			}
			assertJSONKeys(t, rec.Body.Bytes(), []string{"code", "message"})
			if strings.Contains(rec.Body.String(), "PRIVATE_SYNTHETIC_SQL") {
				t.Fatal("raw storage error leaked")
			}
			if tc.wantStatus >= 500 && tc.name != "missing case" && repo.markCalls != 0 {
				t.Fatalf("MarkCaseOpened called after source error: %d", repo.markCalls)
			}
		})
	}
}

func TestMatchingCasesDetailCanceledRequestHTTP(t *testing.T) {
	repo := &stubCaseRepo{now: caseTime, cases: map[int64]ports.MatchingCase{44: {
		SiteID: 44, State: "needs_review", DiscoveredAt: caseTime, UpdatedAt: caseTime,
	}}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/matching-cases/44", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	newCaseServer(t, repo, &httpCRMStub{}, &httpSiteStub{}, nil, nil).ServeHTTP(rec, req)
	if rec.Code != 499 || errCode(t, rec) != "request_canceled" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status=%d headers=%v body=%s", rec.Code, rec.Header(), rec.Body)
	}
	if repo.markCalls != 0 {
		t.Fatal("canceled detail marked case opened")
	}
}

func TestMatchingCasesDetailRequestDeadlineHTTP(t *testing.T) {
	repo := &stubCaseRepo{now: caseTime, cases: map[int64]ports.MatchingCase{44: {
		SiteID: 44, State: "needs_review", DiscoveredAt: caseTime, UpdatedAt: caseTime,
	}}}
	ctx, cancel := context.WithDeadline(context.Background(), time.Unix(1, 0))
	defer cancel()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/matching-cases/44", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	newCaseServer(t, repo, &httpCRMStub{}, &httpSiteStub{}, nil, nil).ServeHTTP(rec, req)
	if rec.Code != http.StatusGatewayTimeout || errCode(t, rec) != "timeout" || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status=%d headers=%v body=%s", rec.Code, rec.Header(), rec.Body)
	}
}

func TestMatchingCasesDetailLateSiteFillHTTP(t *testing.T) {
	repo := &stubCaseRepo{now: caseTime, cases: map[int64]ports.MatchingCase{
		45: {SiteID: 45, State: "insufficient_data", DiscoveredAt: caseTime, UpdatedAt: caseTime, Revision: 1},
	}}
	site := &httpSiteStub{records: map[int64]client.SiteClient{
		45: {ID: 45, FullName: "Иван Иванов"},
	}}
	srv := newCaseServer(t, repo, &httpCRMStub{}, site, nil, nil)
	rec := do(t, srv, http.MethodGet, "/api/v1/matching-cases/45", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"birthday":null`) {
		t.Fatalf("first detail = %d %s", rec.Code, rec.Body)
	}
	site.records[45] = client.SiteClient{ID: 45, FullName: "Иван Иванов", Birthday: &client.Date{Year: 1990, Month: 1, Day: 2}}
	rec = do(t, srv, http.MethodGet, "/api/v1/matching-cases/45", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"birthday":"1990-01-02"`) {
		t.Fatalf("second detail = %d %s", rec.Code, rec.Body)
	}
}

func readyRetryRepo() (*stubCaseRepo, *httpSiteStub, *httpCRMStub) {
	repo := &stubCaseRepo{
		now: caseTime,
		cases: map[int64]ports.MatchingCase{
			50: {
				SiteID:                   50,
				State:                    "needs_review",
				ReasonCode:               strPtr("candidates_require_review"),
				ManualOnly:               false,
				SearchStatus:             strPtr("partial"),
				SearchCompletedAt:        timePtr(caseTime.Add(-2 * time.Hour)),
				CandidateIDs:             []string{"old"},
				CandidateCount:           1,
				VerificationStatus:       strPtr("complete"),
				VerificationCheckedCount: 4,
				EligibleCount:            2,
				AttemptCount:             1,
				NextAttemptAt:            timePtr(caseTime.Add(time.Minute)),
				DiscoveredAt:             caseTime.Add(-3 * time.Hour),
				UpdatedAt:                caseTime.Add(-time.Hour),
				Revision:                 4,
			},
		},
	}
	site := &httpSiteStub{records: map[int64]client.SiteClient{
		50: {ID: 50, FullName: "Иван Петров", Birthday: &client.Date{Year: 2015, Month: 3, Day: 4}},
	}}
	crm := &httpCRMStub{results: []client.CRMClient{{ID: "101", SourceFullName: "Петров Иван"}}}
	return repo, site, crm
}

func TestMatchingCasesRetryHTTP(t *testing.T) {
	repo, site, crm := readyRetryRepo()
	links := &stubLink{}
	srv := newCaseServer(t, repo, crm, site, nil, links)

	rec := do(t, srv, http.MethodPost, "/api/v1/matching-cases/50/retry-search", `{"expected_revision":4,"extra":{"ignored":true}}`)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status=%d headers=%v body=%s", rec.Code, rec.Header(), rec.Body)
	}
	assertJSONKeys(t, rec.Body.Bytes(), caseResponseKeys())
	var response map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if string(response["state"]) != `"needs_review"` || string(response["reason_code"]) != `"candidates_require_review"` ||
		string(response["manual_only"]) != "true" || string(response["revision"]) != "5" ||
		string(response["attempt_count"]) != "2" || string(response["retry_at"]) != "null" ||
		string(response["candidate_count"]) != "1" || string(response["allowed_actions"]) != `["retry_search"]` ||
		string(response["linked_link_id"]) != "null" || string(response["linked_crm_id"]) != "null" ||
		string(response["search_status"]) != `"completed"` || string(response["search_completed_at"]) == "null" {
		t.Fatalf("retry response = %s", rec.Body)
	}
	if len(links.decisions) != 0 {
		t.Fatal("retry created a link")
	}
	if repo.applyCalls != 1 || repo.lastApplyRev != 4 || repo.lastApplySiteID != 50 {
		t.Fatalf("ApplyManualRetry calls=%d rev=%d site=%d", repo.applyCalls, repo.lastApplyRev, repo.lastApplySiteID)
	}
	if crm.searchCalls != 1 || len(site.getCalls) != 1 || site.getCalls[0] != 50 {
		t.Fatalf("retry sources search=%d site=%v", crm.searchCalls, site.getCalls)
	}
	updated := repo.cases[50]
	if !updated.ManualOnly || updated.Revision != 5 || updated.AttemptCount != 2 || updated.NextAttemptAt != nil {
		t.Fatalf("updated case = %+v", updated)
	}
	if updated.VerificationStatus == nil || *updated.VerificationStatus != "complete" || updated.VerificationCheckedCount != 4 || updated.EligibleCount != 2 {
		t.Fatalf("verification fields were overwritten: %+v", updated)
	}
	for _, forbidden := range []string{"lease_owner", "lease_until", "generation"} {
		if strings.Contains(rec.Body.String(), forbidden) {
			t.Fatalf("response contains forbidden %q", forbidden)
		}
	}
}

func TestMatchingCasesRetryOutcomesHTTP(t *testing.T) {
	t.Run("completed without candidates", func(t *testing.T) {
		repo, site, crm := readyRetryRepo()
		crm.results = nil
		rec := do(t, newCaseServer(t, repo, crm, site, nil, nil), http.MethodPost, "/api/v1/matching-cases/50/retry-search", `{"expected_revision":4}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
		}
		var response map[string]json.RawMessage
		_ = json.Unmarshal(rec.Body.Bytes(), &response)
		if string(response["state"]) != `"no_candidates"` || string(response["reason_code"]) != "null" ||
			string(response["candidate_count"]) != "0" || string(response["allowed_actions"]) != `["retry_search"]` ||
			string(response["search_completed_at"]) == "null" {
			t.Fatalf("response = %s", rec.Body)
		}
	})
	t.Run("source failure keeps previous candidates and never retry_wait", func(t *testing.T) {
		repo, site, crm := readyRetryRepo()
		crm.searchErr = ports.ErrCRMSourceUnavailable
		rec := do(t, newCaseServer(t, repo, crm, site, nil, nil), http.MethodPost, "/api/v1/matching-cases/50/retry-search", `{"expected_revision":4}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
		}
		var response map[string]json.RawMessage
		_ = json.Unmarshal(rec.Body.Bytes(), &response)
		if string(response["state"]) != `"search_failed"` || string(response["reason_code"]) != `"search_unavailable"` ||
			string(response["search_status"]) != `"failed"` || string(response["retry_at"]) != "null" ||
			string(response["candidate_count"]) != "1" || string(response["manual_only"]) != "true" ||
			string(response["allowed_actions"]) != `["retry_search"]` {
			t.Fatalf("response = %s", rec.Body)
		}
		if got := repo.cases[50]; len(got.CandidateIDs) != 1 || got.CandidateIDs[0] != "old" || got.CandidateCount != 1 {
			t.Fatalf("previous candidates lost: %+v", got)
		}
		if repo.lastApplyResult.CandidateIDs != nil {
			t.Fatalf("technical result must carry nil candidates: %#v", repo.lastApplyResult.CandidateIDs)
		}
		if got := repo.cases[50]; got.VerificationStatus == nil || *got.VerificationStatus != "complete" || got.VerificationCheckedCount != 4 || got.EligibleCount != 2 {
			t.Fatalf("verification fields overwritten: %+v", got)
		}
	})
	t.Run("partial failure", func(t *testing.T) {
		repo, site, crm := readyRetryRepo()
		crm.searchErr = ports.ErrCRMSearchIncomplete
		rec := do(t, newCaseServer(t, repo, crm, site, nil, nil), http.MethodPost, "/api/v1/matching-cases/50/retry-search", `{"expected_revision":4}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
		}
		var response map[string]json.RawMessage
		_ = json.Unmarshal(rec.Body.Bytes(), &response)
		if string(response["state"]) != `"search_failed"` || string(response["reason_code"]) != `"search_page_budget_exceeded"` ||
			string(response["search_status"]) != `"partial"` || string(response["retry_at"]) != "null" {
			t.Fatalf("response = %s", rec.Body)
		}
	})
}

func TestMatchingCasesRetryConflictsAndMissingHTTP(t *testing.T) {
	t.Run("revision conflict", func(t *testing.T) {
		repo, site, crm := readyRetryRepo()
		rec := do(t, newCaseServer(t, repo, crm, site, nil, nil), http.MethodPost, "/api/v1/matching-cases/50/retry-search", `{"expected_revision":3}`)
		if rec.Code != http.StatusConflict || errCode(t, rec) != "revision_conflict" {
			t.Fatalf("got %d %s", rec.Code, rec.Body)
		}
		if rec.Header().Get("Cache-Control") != "no-store" || repo.applyCalls != 0 || crm.searchCalls != 0 || repo.cases[50].Revision != 4 {
			t.Fatalf("conflict changed case/called sources: headers=%v apply=%d search=%d", rec.Header(), repo.applyCalls, crm.searchCalls)
		}
	})
	t.Run("active lease", func(t *testing.T) {
		repo, site, crm := readyRetryRepo()
		repo.leaseActive = map[int64]bool{50: true}
		rec := do(t, newCaseServer(t, repo, crm, site, nil, nil), http.MethodPost, "/api/v1/matching-cases/50/retry-search", `{"expected_revision":4}`)
		if rec.Code != http.StatusConflict || errCode(t, rec) != "revision_conflict" {
			t.Fatalf("got %d %s", rec.Code, rec.Body)
		}
		if got := repo.cases[50]; got.State != "needs_review" || got.Revision != 4 || got.ManualOnly {
			t.Fatalf("lease conflict changed case: %+v", got)
		}
	})
	t.Run("not retryable state", func(t *testing.T) {
		repo, site, crm := readyRetryRepo()
		linked := repo.cases[50]
		linked.State = "linked"
		repo.cases[50] = linked
		rec := do(t, newCaseServer(t, repo, crm, site, nil, nil), http.MethodPost, "/api/v1/matching-cases/50/retry-search", `{"expected_revision":4}`)
		if rec.Code != http.StatusConflict || errCode(t, rec) != "case_not_retryable" {
			t.Fatalf("got %d %s", rec.Code, rec.Body)
		}
		if got := repo.cases[50]; got.State != "linked" || got.Revision != 4 || got.ManualOnly {
			t.Fatalf("not retryable changed case: %+v", got)
		}
	})
	t.Run("active link blocks retry", func(t *testing.T) {
		repo, site, crm := readyRetryRepo()
		repo.activeLinks = map[int64]link.ClientLink{50: {ID: uuid.New(), CRMID: "101", SiteID: 50, CreatedAt: caseTime}}
		rec := do(t, newCaseServer(t, repo, crm, site, nil, nil), http.MethodPost, "/api/v1/matching-cases/50/retry-search", `{"expected_revision":4}`)
		if rec.Code != http.StatusConflict || errCode(t, rec) != "case_not_retryable" {
			t.Fatalf("got %d %s", rec.Code, rec.Body)
		}
		if got := repo.cases[50]; got.State != "needs_review" || got.Revision != 4 || got.ManualOnly {
			t.Fatalf("active link retry changed case: %+v", got)
		}
	})
	t.Run("case not found", func(t *testing.T) {
		repo := &stubCaseRepo{now: caseTime}
		rec := do(t, newCaseServer(t, repo, &httpCRMStub{}, &httpSiteStub{}, nil, nil), http.MethodPost, "/api/v1/matching-cases/999/retry-search", `{"expected_revision":0}`)
		if rec.Code != http.StatusNotFound || errCode(t, rec) != "case_not_found" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("got %d %s headers=%v", rec.Code, rec.Body, rec.Header())
		}
		if repo.applyCalls != 0 {
			t.Fatal("missing case reached ApplyManualRetry")
		}
	})
	t.Run("invalid path id", func(t *testing.T) {
		repo := &stubCaseRepo{now: caseTime}
		rec := do(t, newCaseServer(t, repo, &httpCRMStub{}, &httpSiteStub{}, nil, nil), http.MethodPost, "/api/v1/matching-cases/abc/retry-search", `{"expected_revision":0}`)
		if rec.Code != http.StatusBadRequest || errCode(t, rec) != "invalid_id" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("got %d %s", rec.Code, rec.Body)
		}
		if repo.getCalls != 0 {
			t.Fatal("invalid path id reached repository")
		}
	})
	t.Run("incoming context canceled during search", func(t *testing.T) {
		repo, site, crm := readyRetryRepo()
		ctx, cancel := context.WithCancel(context.Background())
		crm.afterSearch = cancel
		req := httptest.NewRequest(http.MethodPost, "/api/v1/matching-cases/50/retry-search", strings.NewReader(`{"expected_revision":4}`)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		newCaseServer(t, repo, crm, site, nil, nil).ServeHTTP(rec, req)
		if rec.Code != 499 || errCode(t, rec) != "request_canceled" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("got %d %s headers=%v", rec.Code, rec.Body, rec.Header())
		}
		if repo.applyCalls != 0 || repo.cases[50].Revision != 4 || repo.cases[50].ManualOnly {
			t.Fatalf("canceled retry applied result: apply=%d case=%+v", repo.applyCalls, repo.cases[50])
		}
	})
	t.Run("storage error", func(t *testing.T) {
		repo, site, crm := readyRetryRepo()
		repo.getErr = errors.New("PRIVATE_SYNTHETIC_SQL")
		rec := do(t, newCaseServer(t, repo, crm, site, nil, nil), http.MethodPost, "/api/v1/matching-cases/50/retry-search", `{"expected_revision":4}`)
		if rec.Code != http.StatusInternalServerError || errCode(t, rec) != "internal_error" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("got %d %s", rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "PRIVATE_SYNTHETIC_SQL") {
			t.Fatal("raw error leaked")
		}
	})
	t.Run("timeout", func(t *testing.T) {
		repo, site, crm := readyRetryRepo()
		repo.getErr = context.DeadlineExceeded
		rec := do(t, newCaseServer(t, repo, crm, site, nil, nil), http.MethodPost, "/api/v1/matching-cases/50/retry-search", `{"expected_revision":4}`)
		if rec.Code != http.StatusGatewayTimeout || errCode(t, rec) != "timeout" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("got %d %s", rec.Code, rec.Body)
		}
	})
}

func TestMatchingCasesRetryBodyValidationHTTP(t *testing.T) {
	repo, site, crm := readyRetryRepo()
	srv := newCaseServer(t, repo, crm, site, nil, nil)
	valid := `{"expected_revision":4}`
	for _, tc := range []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"empty", "", 400, "invalid_body"},
		{"whitespace", " \t\n", 400, "invalid_body"},
		{"null body", "null", 400, "invalid_body"},
		{"array", "[]", 400, "invalid_body"},
		{"missing field", "{}", 400, "invalid_body"},
		{"null field", `{"expected_revision":null}`, 400, "invalid_body"},
		{"string field", `{"expected_revision":"4"}`, 400, "invalid_body"},
		{"fraction", `{"expected_revision":4.0}`, 400, "invalid_body"},
		{"negative", `{"expected_revision":-1}`, 400, "invalid_body"},
		{"broken json", `{`, 400, "invalid_body"},
		{"two objects", `{"expected_revision":4}{}`, 400, "invalid_body"},
		{"padded valid", valid + strings.Repeat(" ", 16*1024-len(valid)), 200, ""},
		{"over limit", valid + strings.Repeat(" ", 16*1024-len(valid)+1), 413, "request_too_large"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := do(t, srv, http.MethodPost, "/api/v1/matching-cases/50/retry-search", tc.body)
			if rec.Code != tc.status {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
			}
			if tc.code != "" {
				if errCode(t, rec) != tc.code {
					t.Fatalf("code=%s want %s", errCode(t, rec), tc.code)
				}
				assertJSONKeys(t, rec.Body.Bytes(), []string{"code", "message"})
			}
		})
	}
}

func TestMatchingCasesRetryDoesNotAllowNullAllowedActions(t *testing.T) {
	repo := &stubCaseRepo{
		now: caseTime,
		cases: map[int64]ports.MatchingCase{
			60: {SiteID: 60, State: "insufficient_data", DiscoveredAt: caseTime, UpdatedAt: caseTime, Revision: 1},
		},
	}
	srv := newCaseServer(t, repo, &httpCRMStub{}, &httpSiteStub{records: map[int64]client.SiteClient{60: {ID: 60}}}, nil, nil)
	rec := do(t, srv, http.MethodPost, "/api/v1/matching-cases/60/retry-search", `{"expected_revision":1}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body)
	}
	var response map[string]json.RawMessage
	_ = json.Unmarshal(rec.Body.Bytes(), &response)
	if string(response["allowed_actions"]) != `["retry_search"]` {
		t.Fatalf("allowed_actions = %s", response["allowed_actions"])
	}
}

func strPtr(value string) *string        { return &value }
func timePtr(value time.Time) *time.Time { return &value }

func TestMatchingCasesOpenAPIParity(t *testing.T) {
	doc := loadOpenAPIDoc(t)
	casesPath := "/api/v1/matching-cases"
	detailPath := "/api/v1/matching-cases/{site_id}"
	retryPath := "/api/v1/matching-cases/{site_id}/retry-search"

	makeSuccessServer := func(t *testing.T, state string) *gin.Engine {
		repo := &stubCaseRepo{
			now: caseTime,
			cases: map[int64]ports.MatchingCase{
				70: {
					SiteID: 70, State: state, ReasonCode: strPtr("candidates_require_review"), ManualOnly: true,
					SearchStatus: strPtr("completed"), CandidateIDs: []string{"101"}, CandidateCount: 1,
					AttemptCount: 1, DiscoveredAt: caseTime.Add(-time.Hour), UpdatedAt: caseTime.Add(-time.Hour), Revision: 4,
					SearchCompletedAt: timePtr(caseTime.Add(-time.Minute)),
				},
			},
			listRows: []ports.MatchingCase{{
				SiteID: 70, State: state, ReasonCode: strPtr("candidates_require_review"), ManualOnly: true,
				SearchStatus: strPtr("completed"), CandidateIDs: []string{"101"}, CandidateCount: 1,
				AttemptCount: 1, DiscoveredAt: caseTime.Add(-time.Hour), UpdatedAt: caseTime.Add(-time.Hour), Revision: 4,
			}},
		}
		crm := &httpCRMStub{records: map[string]client.CRMClient{
			"101": {ID: "101", SourceFullName: "Иванов Иван", Birthday: &client.Date{Year: 1990, Month: 1, Day: 2}},
		}, results: []client.CRMClient{{ID: "101", SourceFullName: "Иванов Иван"}}}
		site := &httpSiteStub{records: map[int64]client.SiteClient{
			70: {ID: 70, FullName: "Иван Иванов", Birthday: &client.Date{Year: 1990, Month: 1, Day: 2}},
		}}
		return newCaseServer(t, repo, crm, site, nil, nil)
	}
	errorServer := func(t *testing.T, listErr, getErr error, siteErr error, state string) *gin.Engine {
		repo := &stubCaseRepo{now: caseTime, listErr: listErr, getErr: getErr}
		if state != "" {
			repo.cases = map[int64]ports.MatchingCase{70: {
				SiteID: 70, State: state, DiscoveredAt: caseTime, UpdatedAt: caseTime, Revision: 4,
			}}
		}
		site := &httpSiteStub{records: map[int64]client.SiteClient{70: {ID: 70, FullName: "Иван Иванов"}}, err: siteErr}
		crm := &httpCRMStub{records: map[string]client.CRMClient{"101": {ID: "101", SourceFullName: "Иванов Иван"}}, results: []client.CRMClient{{ID: "101", SourceFullName: "Иванов Иван"}}}
		return newCaseServer(t, repo, crm, site, nil, nil)
	}

	type scenario struct {
		name, specKey, method, path, body string
		want                              int
		wantCode                          string
		run                               func(t *testing.T) *httptest.ResponseRecorder
	}
	scenarios := []scenario{
		{name: "list 200", specKey: "GET " + casesPath, method: http.MethodGet, path: casesPath + "?scope=open", want: 200, run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, makeSuccessServer(t, "needs_review"), http.MethodGet, casesPath+"?scope=open", "")
		}},
		{name: "list 400", specKey: "GET " + casesPath, method: http.MethodGet, path: casesPath + "?scope=bad", want: 400, wantCode: "invalid_query", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, makeSuccessServer(t, "needs_review"), http.MethodGet, casesPath+"?scope=bad", "")
		}},
		{name: "list 499", specKey: "GET " + casesPath, method: http.MethodGet, path: casesPath + "?scope=open", want: 499, wantCode: "request_canceled", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, errorServer(t, context.Canceled, nil, nil, ""), http.MethodGet, casesPath+"?scope=open", "")
		}},
		{name: "list 500", specKey: "GET " + casesPath, method: http.MethodGet, path: casesPath + "?scope=open", want: 500, wantCode: "internal_error", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, errorServer(t, errors.New("synthetic storage"), nil, nil, ""), http.MethodGet, casesPath+"?scope=open", "")
		}},
		{name: "list 504", specKey: "GET " + casesPath, method: http.MethodGet, path: casesPath + "?scope=open", want: 504, wantCode: "timeout", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, errorServer(t, context.DeadlineExceeded, nil, nil, ""), http.MethodGet, casesPath+"?scope=open", "")
		}},

		{name: "detail 200", specKey: "GET " + detailPath, method: http.MethodGet, path: "/api/v1/matching-cases/70", want: 200, run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, makeSuccessServer(t, "needs_review"), http.MethodGet, "/api/v1/matching-cases/70", "")
		}},
		{name: "detail 400", specKey: "GET " + detailPath, method: http.MethodGet, path: "/api/v1/matching-cases/abc", want: 400, wantCode: "invalid_id", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, makeSuccessServer(t, "needs_review"), http.MethodGet, "/api/v1/matching-cases/abc", "")
		}},
		{name: "detail 404", specKey: "GET " + detailPath, method: http.MethodGet, path: "/api/v1/matching-cases/70", want: 404, wantCode: "case_not_found", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, errorServer(t, nil, nil, nil, ""), http.MethodGet, "/api/v1/matching-cases/70", "")
		}},
		{name: "detail 499", specKey: "GET " + detailPath, method: http.MethodGet, path: "/api/v1/matching-cases/70", want: 499, wantCode: "request_canceled", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, errorServer(t, nil, context.Canceled, nil, "needs_review"), http.MethodGet, "/api/v1/matching-cases/70", "")
		}},
		{name: "detail 500", specKey: "GET " + detailPath, method: http.MethodGet, path: "/api/v1/matching-cases/70", want: 500, wantCode: "internal_error", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, errorServer(t, nil, errors.New("synthetic storage"), nil, "needs_review"), http.MethodGet, "/api/v1/matching-cases/70", "")
		}},
		{name: "detail 502", specKey: "GET " + detailPath, method: http.MethodGet, path: "/api/v1/matching-cases/70", want: 502, wantCode: "invalid_source_client_data", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, errorServer(t, nil, nil, client.ErrInvalidSourceData, "needs_review"), http.MethodGet, "/api/v1/matching-cases/70", "")
		}},
		{name: "detail 503", specKey: "GET " + detailPath, method: http.MethodGet, path: "/api/v1/matching-cases/70", want: 503, wantCode: "site_source_unavailable", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, errorServer(t, nil, nil, ports.ErrSiteSourceUnavailable, "needs_review"), http.MethodGet, "/api/v1/matching-cases/70", "")
		}},
		{name: "detail 504", specKey: "GET " + detailPath, method: http.MethodGet, path: "/api/v1/matching-cases/70", want: 504, wantCode: "timeout", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, errorServer(t, nil, nil, context.DeadlineExceeded, "needs_review"), http.MethodGet, "/api/v1/matching-cases/70", "")
		}},

		{name: "retry 200", specKey: "POST " + retryPath, method: http.MethodPost, path: "/api/v1/matching-cases/70/retry-search", body: `{"expected_revision":4}`, want: 200, run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, makeSuccessServer(t, "needs_review"), http.MethodPost, "/api/v1/matching-cases/70/retry-search", `{"expected_revision":4}`)
		}},
		{name: "retry 400", specKey: "POST " + retryPath, method: http.MethodPost, path: "/api/v1/matching-cases/70/retry-search", body: `{}`, want: 400, wantCode: "invalid_body", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, makeSuccessServer(t, "needs_review"), http.MethodPost, "/api/v1/matching-cases/70/retry-search", `{}`)
		}},
		{name: "retry 404", specKey: "POST " + retryPath, method: http.MethodPost, path: "/api/v1/matching-cases/70/retry-search", body: `{"expected_revision":0}`, want: 404, wantCode: "case_not_found", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, errorServer(t, nil, nil, nil, ""), http.MethodPost, "/api/v1/matching-cases/70/retry-search", `{"expected_revision":0}`)
		}},
		{name: "retry 409 revision", specKey: "POST " + retryPath, method: http.MethodPost, path: "/api/v1/matching-cases/70/retry-search", body: `{"expected_revision":3}`, want: 409, wantCode: "revision_conflict", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, makeSuccessServer(t, "needs_review"), http.MethodPost, "/api/v1/matching-cases/70/retry-search", `{"expected_revision":3}`)
		}},
		{name: "retry 409 not retryable", specKey: "POST " + retryPath, method: http.MethodPost, path: "/api/v1/matching-cases/70/retry-search", body: `{"expected_revision":4}`, want: 409, wantCode: "case_not_retryable", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, makeSuccessServer(t, "linked"), http.MethodPost, "/api/v1/matching-cases/70/retry-search", `{"expected_revision":4}`)
		}},
		{name: "retry 413", specKey: "POST " + retryPath, method: http.MethodPost, path: "/api/v1/matching-cases/70/retry-search", body: strings.Repeat(" ", 16*1024+1), want: 413, wantCode: "request_too_large", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, makeSuccessServer(t, "needs_review"), http.MethodPost, "/api/v1/matching-cases/70/retry-search", strings.Repeat(" ", 16*1024+1))
		}},
		{name: "retry 499", specKey: "POST " + retryPath, method: http.MethodPost, path: "/api/v1/matching-cases/70/retry-search", body: `{"expected_revision":4}`, want: 499, wantCode: "request_canceled", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, errorServer(t, nil, context.Canceled, nil, "needs_review"), http.MethodPost, "/api/v1/matching-cases/70/retry-search", `{"expected_revision":4}`)
		}},
		{name: "retry 500", specKey: "POST " + retryPath, method: http.MethodPost, path: "/api/v1/matching-cases/70/retry-search", body: `{"expected_revision":4}`, want: 500, wantCode: "internal_error", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, errorServer(t, nil, errors.New("synthetic storage"), nil, "needs_review"), http.MethodPost, "/api/v1/matching-cases/70/retry-search", `{"expected_revision":4}`)
		}},
		{name: "retry 504", specKey: "POST " + retryPath, method: http.MethodPost, path: "/api/v1/matching-cases/70/retry-search", body: `{"expected_revision":4}`, want: 504, wantCode: "timeout", run: func(t *testing.T) *httptest.ResponseRecorder {
			return do(t, errorServer(t, nil, context.DeadlineExceeded, nil, "needs_review"), http.MethodPost, "/api/v1/matching-cases/70/retry-search", `{"expected_revision":4}`)
		}},
	}

	observed := map[string]map[string]bool{}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			rec := sc.run(t)
			if rec.Code != sc.want {
				t.Fatalf("status=%d, want %d: %s", rec.Code, sc.want, rec.Body)
			}
			if rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
			}
			if sc.want >= 400 {
				if code := errCode(t, rec); code != sc.wantCode {
					t.Fatalf("code=%q, want %q", code, sc.wantCode)
				}
				assertJSONKeys(t, rec.Body.Bytes(), []string{"code", "message"})
			}
			_, path, _ := strings.Cut(sc.specKey, " ")
			assertJSONMatchesSchema(t, responseSchema(t, doc, path, sc.method, rec.Code, "application/json"), rec.Body.Bytes())
			for _, forbidden := range []string{"lease_owner", "lease_until", "generation", "synthetic"} {
				if strings.Contains(rec.Body.String(), forbidden) {
					t.Fatalf("response contains forbidden %q: %s", forbidden, rec.Body)
				}
			}
			if observed[sc.specKey] == nil {
				observed[sc.specKey] = map[string]bool{}
			}
			observed[sc.specKey][strconv.Itoa(rec.Code)] = true
		})
	}

	documented := documentedStatuses(t)
	for _, key := range []string{"GET " + casesPath, "GET " + detailPath, "POST " + retryPath} {
		if !sameStatuses(observed[key], documented[key]) {
			t.Errorf("operation %s: handler statuses %v, spec %v", key, sortedKeys(observed[key]), sortedKeys(documented[key]))
		}
	}

	// Payload keys and allowed_actions shape.
	rec := do(t, makeSuccessServer(t, "needs_review"), http.MethodGet, casesPath+"?scope=open", "")
	var list struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Items) != 1 {
		t.Fatalf("list response = %s (%v)", rec.Body, err)
	}
	assertKeys(t, list.Items[0], caseResponseKeys())
	if got := string(list.Items[0]["allowed_actions"]); got != `["retry_search"]` {
		t.Fatalf("allowed_actions = %s", got)
	}

	caseSchema := doc.Components.Schemas["handlers.CaseResponse"]
	if caseSchema == nil || caseSchema.Value == nil {
		t.Fatal("handlers.CaseResponse missing from spec")
	}
	for _, forbidden := range []string{"lease_owner", "lease_until", "generation"} {
		if _, ok := caseSchema.Value.Properties[forbidden]; ok {
			t.Errorf("CaseResponse contains forbidden property %q", forbidden)
		}
	}
	if _, ok := caseSchema.Value.Properties["allowed_actions"]; !ok {
		t.Fatal("CaseResponse.allowed_actions missing")
	}
	for _, field := range []string{"reason_code", "search_status", "search_completed_at", "retry_at", "source_created_at", "first_opened_at", "linked_link_id", "linked_crm_id"} {
		prop := caseSchema.Value.Properties[field]
		if prop == nil || prop.Value == nil || !prop.Value.Type.IncludesNull() {
			t.Errorf("CaseResponse.%s must allow null", field)
		}
	}
	if raw := string(openapi.JSON); strings.Contains(raw, `"lease_owner"`) || strings.Contains(raw, `"lease_until"`) || strings.Contains(raw, `"generation"`) {
		t.Fatal("OpenAPI must not contain lease_owner/lease_until/generation")
	}
}
