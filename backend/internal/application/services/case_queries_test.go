package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
)

type queryCaseRepoFake struct {
	cases           map[int64]ports.MatchingCase
	activeLinks     map[int64]link.ClientLink
	leaseActive     map[int64]bool
	listRows        []ports.MatchingCase
	listErr         error
	getErr          error
	activeLinkErr   error
	markErr         error
	applyErr        error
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

var _ ports.CaseRepo = (*queryCaseRepoFake)(nil)

func (r *queryCaseRepoFake) nowValue() time.Time {
	if r.now.IsZero() {
		return caseBaseTime
	}
	return r.now
}

func queryRetryable(state string) bool {
	switch state {
	case "needs_review", "no_candidates", "insufficient_data", "search_failed":
		return true
	default:
		return false
	}
}

func (r *queryCaseRepoFake) GetCase(_ context.Context, id int64) (ports.MatchingCase, error) {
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

func (r *queryCaseRepoFake) ClaimCase(context.Context, string, time.Duration) (ports.MatchingCase, ports.Lease, error) {
	return ports.MatchingCase{}, ports.Lease{}, ports.ErrCaseNotFound
}

func (r *queryCaseRepoFake) FinishCase(context.Context, int64, ports.Lease, ports.CaseResult) error {
	return ports.ErrLeaseLost
}

func (r *queryCaseRepoFake) ListCases(_ context.Context, f ports.CaseFilter) ([]ports.MatchingCase, error) {
	r.listCalls++
	r.lastFilter = f
	if r.listErr != nil {
		return nil, r.listErr
	}
	filtered := make([]ports.MatchingCase, 0, len(r.listRows))
	for _, c := range r.listRows {
		if len(f.States) > 0 {
			ok := false
			for _, state := range f.States {
				if c.State == state {
					ok = true
					break
				}
			}
			if !ok {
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

func (r *queryCaseRepoFake) MarkCaseOpened(_ context.Context, id int64) (ports.MatchingCase, error) {
	r.markCalls++
	r.lastMarkSiteID = id
	if r.markErr != nil {
		return ports.MatchingCase{}, r.markErr
	}
	c, ok := r.cases[id]
	if !ok {
		return ports.MatchingCase{}, ports.ErrCaseNotFound
	}
	if c.FirstOpenedAt == nil {
		now := r.nowValue()
		c.FirstOpenedAt = &now
	}
	r.cases[id] = c
	return c, nil
}

func (r *queryCaseRepoFake) ActiveLinkBySite(_ context.Context, id int64) (link.ClientLink, error) {
	r.activeLinkCalls++
	if r.activeLinkErr != nil {
		return link.ClientLink{}, r.activeLinkErr
	}
	if saved, ok := r.activeLinks[id]; ok {
		return saved, nil
	}
	return link.ClientLink{}, link.ErrNotFound
}

func (r *queryCaseRepoFake) ApplyManualRetry(_ context.Context, id, expectedRevision int64, result ports.CaseResult) (ports.MatchingCase, error) {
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
	if !queryRetryable(c.State) || !queryRetryable(result.State) {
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
	c.UpdatedAt = r.nowValue()
	r.cases[id] = c
	return c, nil
}

type querySiteFake struct {
	records  map[int64]client.SiteClient
	err      error
	getCalls []int64
	getFn    func(context.Context, int64) (client.SiteClient, error)
}

func (s *querySiteFake) GetByID(ctx context.Context, id int64) (client.SiteClient, error) {
	s.getCalls = append(s.getCalls, id)
	if s.getFn != nil {
		return s.getFn(ctx, id)
	}
	if s.err != nil {
		return client.SiteClient{}, s.err
	}
	record, ok := s.records[id]
	if !ok {
		return client.SiteClient{}, client.ErrSiteNotFound
	}
	return record, nil
}

type querySiteBatchFake struct {
	*querySiteFake
	batchErr   error
	batchCalls int
	batchIDs   []int64
	batchFn    func(context.Context, []int64) (map[int64]client.SiteClient, error)
}

func (s *querySiteBatchFake) GetByIDs(ctx context.Context, ids []int64) (map[int64]client.SiteClient, error) {
	s.batchCalls++
	s.batchIDs = append([]int64{}, ids...)
	if s.batchFn != nil {
		return s.batchFn(ctx, ids)
	}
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

type queryCRMFake struct {
	records     map[string]client.CRMClient
	results     []client.CRMClient
	searchErr   error
	getErr      error
	searchCalls int
	getCalls    []string
	searchFn    func(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error)
	getFn       func(context.Context, string) (client.CRMClient, error)
}

func (s *queryCRMFake) Search(ctx context.Context, query string, opts ports.CRMSearchOptions) ([]client.CRMClient, error) {
	s.searchCalls++
	if s.searchFn != nil {
		return s.searchFn(ctx, query, opts)
	}
	return s.results, s.searchErr
}

func (s *queryCRMFake) GetByID(ctx context.Context, id string) (client.CRMClient, error) {
	s.getCalls = append(s.getCalls, id)
	if s.getFn != nil {
		return s.getFn(ctx, id)
	}
	if s.getErr != nil {
		return client.CRMClient{}, s.getErr
	}
	record, ok := s.records[id]
	if !ok {
		return client.CRMClient{}, client.ErrCRMNotFound
	}
	return record, nil
}

type queryCRMBatchFake struct {
	*queryCRMFake
	batchErr   error
	batchCalls int
	batchIDs   []string
	batchFn    func(context.Context, []string) (map[string]client.CRMClient, error)
}

func (s *queryCRMBatchFake) GetByIDs(ctx context.Context, ids []string) (map[string]client.CRMClient, error) {
	s.batchCalls++
	s.batchIDs = append([]string{}, ids...)
	if s.batchFn != nil {
		return s.batchFn(ctx, ids)
	}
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

func newQueryTestService(t *testing.T, repo ports.CaseRepo, crm ports.CRMReader, site ports.SiteReader, clock ports.Clock, opts CaseQueryOptions) *CaseQueryService {
	t.Helper()
	svc, err := NewCaseQueryService(repo, NewClientSearchService(crm, site), clock, slog.New(slog.NewTextHandler(io.Discard, nil)), opts)
	if err != nil {
		t.Fatalf("NewCaseQueryService: %v", err)
	}
	return svc
}

func TestCaseQueryServiceValidation(t *testing.T) {
	repo := &queryCaseRepoFake{}
	search := NewClientSearchService(&queryCRMFake{}, &querySiteFake{})
	clock := &discoveryClock{now: caseBaseTime}
	if _, err := NewCaseQueryService(nil, search, clock, nil, CaseQueryOptions{}); err == nil {
		t.Fatal("expected nil repo error")
	}
	if _, err := NewCaseQueryService(repo, nil, clock, nil, CaseQueryOptions{}); err == nil {
		t.Fatal("expected nil search error")
	}
	if _, err := NewCaseQueryService(repo, search, nil, nil, CaseQueryOptions{}); err == nil {
		t.Fatal("expected nil clock error")
	}
	if _, err := NewCaseQueryService(repo, search, clock, nil, CaseQueryOptions{RetryTimeout: -time.Second}); err == nil {
		t.Fatal("expected negative retry timeout error")
	}
	svc, err := NewCaseQueryService(repo, search, clock, nil, CaseQueryOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if svc.retryTimeout != 20*time.Second || svc.logger == nil {
		t.Fatalf("defaults retryTimeout=%s logger=%v", svc.retryTimeout, svc.logger)
	}
}

func TestCaseQueryServiceList(t *testing.T) {
	clock := &discoveryClock{now: caseBaseTime}
	t.Run("open default states and order", func(t *testing.T) {
		repo := &queryCaseRepoFake{listRows: []ports.MatchingCase{
			{SiteID: 1, State: "pending", UpdatedAt: caseBaseTime},
			{SiteID: 3, State: "needs_review", UpdatedAt: caseBaseTime.Add(time.Minute)},
			{SiteID: 2, State: "linked", UpdatedAt: caseBaseTime.Add(2 * time.Minute)},
		}}
		crm := &queryCRMFake{}
		site := &querySiteFake{}
		svc := newQueryTestService(t, repo, crm, site, clock, CaseQueryOptions{})
		result, err := svc.ListCases(context.Background(), CaseListQuery{Scope: "open"})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(repo.lastFilter.States, []string{"pending", "retry_wait", "needs_review", "no_candidates", "insufficient_data", "search_failed"}) {
			t.Fatalf("open states = %v", repo.lastFilter.States)
		}
		if repo.lastFilter.Limit != 51 || repo.lastFilter.BeforeUpdatedAt != nil {
			t.Fatalf("filter = %+v", repo.lastFilter)
		}
		if len(result.Items) != 2 || result.Items[0].SiteID != 3 || result.Items[1].SiteID != 1 || result.NextCursor != nil {
			t.Fatalf("result = %+v", result)
		}
		if crm.searchCalls != 0 || len(crm.getCalls) != 0 || len(site.getCalls) != 0 {
			t.Fatal("list read sources")
		}
	})

	t.Run("closed scope", func(t *testing.T) {
		repo := &queryCaseRepoFake{listRows: []ports.MatchingCase{
			{SiteID: 2, State: "linked", UpdatedAt: caseBaseTime},
			{SiteID: 1, State: "pending", UpdatedAt: caseBaseTime},
		}}
		svc := newQueryTestService(t, repo, &queryCRMFake{}, &querySiteFake{}, clock, CaseQueryOptions{})
		result, err := svc.ListCases(context.Background(), CaseListQuery{Scope: "closed"})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(repo.lastFilter.States, []string{"linked"}) || len(result.Items) != 1 || result.Items[0].SiteID != 2 {
			t.Fatalf("filter=%v result=%+v", repo.lastFilter.States, result)
		}
	})

	t.Run("state intersection", func(t *testing.T) {
		repo := &queryCaseRepoFake{listRows: []ports.MatchingCase{
			{SiteID: 1, State: "pending", UpdatedAt: caseBaseTime},
			{SiteID: 2, State: "needs_review", UpdatedAt: caseBaseTime},
		}}
		svc := newQueryTestService(t, repo, &queryCRMFake{}, &querySiteFake{}, clock, CaseQueryOptions{})
		result, err := svc.ListCases(context.Background(), CaseListQuery{Scope: "open", States: "pending, needs_review, linked"})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(repo.lastFilter.States, []string{"pending", "needs_review"}) || len(result.Items) != 2 {
			t.Fatalf("filter=%v result=%+v", repo.lastFilter.States, result)
		}
	})

	t.Run("empty intersection skips repository", func(t *testing.T) {
		repo := &queryCaseRepoFake{}
		svc := newQueryTestService(t, repo, &queryCRMFake{}, &querySiteFake{}, clock, CaseQueryOptions{})
		result, err := svc.ListCases(context.Background(), CaseListQuery{Scope: "open", States: "linked"})
		if err != nil {
			t.Fatal(err)
		}
		if result.Items == nil || len(result.Items) != 0 || result.NextCursor != nil || repo.listCalls != 0 {
			t.Fatalf("result=%+v listCalls=%d", result, repo.listCalls)
		}
	})

	t.Run("invalid queries", func(t *testing.T) {
		for _, query := range []CaseListQuery{
			{Scope: ""}, {Scope: "all"}, {Scope: "OPEN"},
			{Scope: "open", States: "unknown"}, {Scope: "open", States: "pending,"},
			{Scope: "open", Limit: "0"}, {Scope: "open", Limit: "101"}, {Scope: "open", Limit: "abc"},
			{Scope: "open", Cursor: "not-base64"}, {Scope: "open", Cursor: "aW52YWxpZA"},
		} {
			t.Run(fmt.Sprintf("%+v", query), func(t *testing.T) {
				repo := &queryCaseRepoFake{}
				svc := newQueryTestService(t, repo, &queryCRMFake{}, &querySiteFake{}, clock, CaseQueryOptions{})
				if _, err := svc.ListCases(context.Background(), query); !errors.Is(err, ErrInvalidCaseQuery) {
					t.Fatalf("error = %v, want ErrInvalidCaseQuery", err)
				}
				if repo.listCalls != 0 {
					t.Fatal("invalid query called repository")
				}
			})
		}
	})

	t.Run("pagination cursor roundtrip and honest next_cursor", func(t *testing.T) {
		rows := []ports.MatchingCase{
			{SiteID: 3, State: "needs_review", UpdatedAt: caseBaseTime.Add(2 * time.Minute)},
			{SiteID: 2, State: "needs_review", UpdatedAt: caseBaseTime.Add(time.Minute)},
			{SiteID: 1, State: "needs_review", UpdatedAt: caseBaseTime},
		}
		for _, tc := range []struct {
			name      string
			limit     string
			wantItems int
			wantNext  bool
		}{
			{"limit 2 with more", "2", 2, true},
			{"limit 3 exact", "3", 3, false},
			{"limit 100 bound", "100", 3, false},
			{"limit 1", "1", 1, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				repo := &queryCaseRepoFake{listRows: rows}
				svc := newQueryTestService(t, repo, &queryCRMFake{}, &querySiteFake{}, clock, CaseQueryOptions{})
				result, err := svc.ListCases(context.Background(), CaseListQuery{Scope: "open", Limit: tc.limit})
				if err != nil {
					t.Fatal(err)
				}
				if len(result.Items) != tc.wantItems || (result.NextCursor != nil) != tc.wantNext {
					t.Fatalf("result items=%d next=%v", len(result.Items), result.NextCursor)
				}
				if result.NextCursor != nil {
					last := result.Items[len(result.Items)-1]
					updated, siteID, err := decodeCaseCursor(*result.NextCursor)
					if err != nil || !updated.Equal(last.UpdatedAt) || siteID != last.SiteID {
						t.Fatalf("cursor = %q decoded=(%v,%d) err=%v", *result.NextCursor, updated, siteID, err)
					}
				}
			})
		}
		repo := &queryCaseRepoFake{listRows: rows}
		svc := newQueryTestService(t, repo, &queryCRMFake{}, &querySiteFake{}, clock, CaseQueryOptions{})
		first, err := svc.ListCases(context.Background(), CaseListQuery{Scope: "open", Limit: "2"})
		if err != nil || first.NextCursor == nil {
			t.Fatalf("first = %+v err=%v", first, err)
		}
		second, err := svc.ListCases(context.Background(), CaseListQuery{Scope: "open", Limit: "2", Cursor: *first.NextCursor})
		if err != nil {
			t.Fatal(err)
		}
		if len(second.Items) != 1 || second.Items[0].SiteID != 1 || second.NextCursor != nil {
			t.Fatalf("second = %+v", second)
		}
		if repo.lastFilter.BeforeUpdatedAt == nil || !repo.lastFilter.BeforeUpdatedAt.Equal(caseBaseTime.Add(time.Minute)) || repo.lastFilter.BeforeSiteID != 2 || repo.lastFilter.Limit != 3 {
			t.Fatalf("second filter = %+v", repo.lastFilter)
		}
	})

	t.Run("tie break by site_id desc", func(t *testing.T) {
		repo := &queryCaseRepoFake{listRows: []ports.MatchingCase{
			{SiteID: 1, State: "needs_review", UpdatedAt: caseBaseTime},
			{SiteID: 2, State: "needs_review", UpdatedAt: caseBaseTime},
		}}
		svc := newQueryTestService(t, repo, &queryCRMFake{}, &querySiteFake{}, clock, CaseQueryOptions{})
		result, err := svc.ListCases(context.Background(), CaseListQuery{Scope: "open"})
		if err != nil || len(result.Items) != 2 || result.Items[0].SiteID != 2 || result.Items[1].SiteID != 1 {
			t.Fatalf("order = %+v err=%v", result, err)
		}
	})
}

func TestCaseQueryServiceDetail(t *testing.T) {
	clock := &discoveryClock{now: caseBaseTime}
	linkID := uuidMust(t)
	baseCase := ports.MatchingCase{
		SiteID:         42,
		State:          "needs_review",
		ReasonCode:     caseStringPtr("candidates_require_review"),
		ManualOnly:     true,
		SearchStatus:   caseStringPtr("completed"),
		CandidateIDs:   []string{"101", "102", "999"},
		CandidateCount: 3,
		AttemptCount:   1,
		DiscoveredAt:   caseBaseTime.Add(-3 * time.Hour),
		UpdatedAt:      caseBaseTime.Add(-time.Hour),
		Revision:       7,
	}
	activeLink := link.ClientLink{ID: linkID, CRMID: "104", SiteID: 42, CreatedAt: caseBaseTime.Add(-2 * time.Hour)}

	t.Run("success batch active link and order", func(t *testing.T) {
		repo := &queryCaseRepoFake{
			now:         caseBaseTime,
			cases:       map[int64]ports.MatchingCase{42: baseCase},
			activeLinks: map[int64]link.ClientLink{42: activeLink},
		}
		crm := &queryCRMBatchFake{queryCRMFake: &queryCRMFake{records: map[string]client.CRMClient{
			"101": {ID: "101", SourceFullName: "Иванов Иван", Birthday: &client.Date{Year: 1990, Month: 1, Day: 2}},
			"102": {ID: "102", SourceFullName: "Петров Пётр"},
			"104": {ID: "104", SourceFullName: "Сидоров Сидор"},
		}}}
		site := &querySiteBatchFake{querySiteFake: &querySiteFake{records: map[int64]client.SiteClient{
			42: {ID: 42, FullName: "Иван Иванов", Birthday: &client.Date{Year: 1990, Month: 1, Day: 2}},
		}}}
		svc := newQueryTestService(t, repo, crm, site, clock, CaseQueryOptions{})
		result, err := svc.GetCaseDetail(context.Background(), 42)
		if err != nil {
			t.Fatal(err)
		}
		if result.Case.FirstOpenedAt == nil || !result.Case.FirstOpenedAt.Equal(caseBaseTime) || result.Case.Revision != 7 ||
			result.Case.UpdatedAt != baseCase.UpdatedAt || !result.Case.ManualOnly {
			t.Fatalf("case = %+v", result.Case)
		}
		if result.Site == nil || result.Site.ID != 42 {
			t.Fatalf("site = %+v", result.Site)
		}
		if len(result.Candidates) != 3 || result.Candidates[0].CRMID != "101" ||
			result.Candidates[1].CRMID != "102" || result.Candidates[2].CRMID != "999" {
			t.Fatalf("candidates = %+v", result.Candidates)
		}
		if result.Candidates[0].CRM == nil || result.Candidates[1].CRM == nil || result.Candidates[2].CRM != nil {
			t.Fatalf("candidate cards = %+v", result.Candidates)
		}
		if result.ActiveLink == nil || result.ActiveLink.Link.ID != linkID || result.ActiveLink.CRM == nil || result.ActiveLink.CRM.ID != "104" {
			t.Fatalf("active link = %+v", result.ActiveLink)
		}
		if crm.batchCalls != 1 || len(crm.getCalls) != 0 || crm.searchCalls != 0 {
			t.Fatalf("crm batch=%d get=%v search=%d", crm.batchCalls, crm.getCalls, crm.searchCalls)
		}
		wantIDs := []string{"101", "102", "999", "104"}
		if !reflect.DeepEqual(crm.batchIDs, wantIDs) {
			t.Fatalf("CRM batch ids = %v, want %v", crm.batchIDs, wantIDs)
		}
		if site.batchCalls != 1 || len(site.getCalls) != 0 || !reflect.DeepEqual(site.batchIDs, []int64{42}) {
			t.Fatalf("site batch=%d get=%v ids=%v", site.batchCalls, site.getCalls, site.batchIDs)
		}
		if repo.markCalls != 1 || repo.lastMarkSiteID != 42 || repo.applyCalls != 0 {
			t.Fatalf("repo mark=%d apply=%d", repo.markCalls, repo.applyCalls)
		}
	})

	t.Run("deduplicates active CRM from candidate union", func(t *testing.T) {
		c := baseCase
		c.CandidateIDs = []string{"101", "104"}
		c.CandidateCount = 2
		repo := &queryCaseRepoFake{now: caseBaseTime, cases: map[int64]ports.MatchingCase{42: c}, activeLinks: map[int64]link.ClientLink{42: activeLink}}
		crm := &queryCRMBatchFake{queryCRMFake: &queryCRMFake{records: map[string]client.CRMClient{
			"101": {ID: "101", SourceFullName: "Иванов Иван"},
			"104": {ID: "104", SourceFullName: "Сидоров Сидор"},
		}}}
		svc := newQueryTestService(t, repo, crm, &querySiteBatchFake{querySiteFake: &querySiteFake{records: map[int64]client.SiteClient{42: {ID: 42, FullName: "Иван Иванов"}}}}, clock, CaseQueryOptions{})
		if _, err := svc.GetCaseDetail(context.Background(), 42); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(crm.batchIDs, []string{"101", "104"}) {
			t.Fatalf("batch ids = %v", crm.batchIDs)
		}
	})

	t.Run("fallback site missing and cards missing", func(t *testing.T) {
		repo := &queryCaseRepoFake{now: caseBaseTime, cases: map[int64]ports.MatchingCase{43: {
			SiteID: 43, State: "no_candidates", CandidateIDs: []string{"101", "999"},
			CandidateCount: 2, DiscoveredAt: caseBaseTime, UpdatedAt: caseBaseTime, Revision: 1,
		}}}
		crm := &queryCRMFake{records: map[string]client.CRMClient{"101": {ID: "101", SourceFullName: "Иванов Иван"}}}
		site := &querySiteFake{}
		svc := newQueryTestService(t, repo, crm, site, clock, CaseQueryOptions{})
		result, err := svc.GetCaseDetail(context.Background(), 43)
		if err != nil {
			t.Fatal(err)
		}
		if result.Site != nil || result.ActiveLink != nil {
			t.Fatalf("site=%v active=%v, want both nil", result.Site, result.ActiveLink)
		}
		if len(result.Candidates) != 2 || result.Candidates[0].CRM == nil || result.Candidates[1].CRM != nil {
			t.Fatalf("candidates = %+v", result.Candidates)
		}
		if !reflect.DeepEqual(crm.getCalls, []string{"101", "999"}) || crm.searchCalls != 0 {
			t.Fatalf("crm calls = %v search=%d", crm.getCalls, crm.searchCalls)
		}
		if !reflect.DeepEqual(site.getCalls, []int64{43}) {
			t.Fatalf("site calls = %v", site.getCalls)
		}
	})

	t.Run("case not found does not read sources or mark", func(t *testing.T) {
		repo := &queryCaseRepoFake{now: caseBaseTime}
		crm := &queryCRMFake{}
		site := &querySiteFake{}
		svc := newQueryTestService(t, repo, crm, site, clock, CaseQueryOptions{})
		if _, err := svc.GetCaseDetail(context.Background(), 999); !errors.Is(err, ports.ErrCaseNotFound) {
			t.Fatalf("error = %v", err)
		}
		if len(crm.getCalls) != 0 || len(site.getCalls) != 0 || repo.markCalls != 0 {
			t.Fatal("sources or mark called for missing case")
		}
	})

	t.Run("mark disappeared returns case_not_found", func(t *testing.T) {
		repo := &queryCaseRepoFake{
			now:     caseBaseTime,
			cases:   map[int64]ports.MatchingCase{42: baseCase},
			markErr: ports.ErrCaseNotFound,
		}
		svc := newQueryTestService(t, repo, &queryCRMBatchFake{queryCRMFake: &queryCRMFake{}}, &querySiteBatchFake{querySiteFake: &querySiteFake{records: map[int64]client.SiteClient{42: {ID: 42}}}}, clock, CaseQueryOptions{})
		if _, err := svc.GetCaseDetail(context.Background(), 42); !errors.Is(err, ports.ErrCaseNotFound) {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("first_opened_at idempotent and does not touch other fields", func(t *testing.T) {
		repo := &queryCaseRepoFake{now: caseBaseTime, cases: map[int64]ports.MatchingCase{42: baseCase}}
		svc := newQueryTestService(t, repo, &queryCRMBatchFake{queryCRMFake: &queryCRMFake{}}, &querySiteBatchFake{querySiteFake: &querySiteFake{records: map[int64]client.SiteClient{42: {ID: 42}}}}, clock, CaseQueryOptions{})
		first, err := svc.GetCaseDetail(context.Background(), 42)
		if err != nil {
			t.Fatal(err)
		}
		firstOpened := *first.Case.FirstOpenedAt
		second, err := svc.GetCaseDetail(context.Background(), 42)
		if err != nil {
			t.Fatal(err)
		}
		if !second.Case.FirstOpenedAt.Equal(firstOpened) || repo.markCalls != 2 {
			t.Fatalf("opened = %v markCalls=%d", second.Case.FirstOpenedAt, repo.markCalls)
		}
		if second.Case.Revision != baseCase.Revision || !second.Case.UpdatedAt.Equal(baseCase.UpdatedAt) || second.Case.ManualOnly != baseCase.ManualOnly {
			t.Fatalf("mark changed case: %+v", second.Case)
		}
		if repo.applyCalls != 0 {
			t.Fatal("detail called ApplyManualRetry")
		}
	})

	t.Run("source errors are errors not empty data and skip mark", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			siteErr error
			crmErr  error
			batch   bool
			want    error
		}{
			{"site unavailable", ports.ErrSiteSourceUnavailable, nil, false, ports.ErrSiteSourceUnavailable},
			{"site invalid", client.ErrInvalidSourceData, nil, false, client.ErrInvalidSourceData},
			{"site timeout", context.DeadlineExceeded, nil, false, context.DeadlineExceeded},
			{"crm unavailable", nil, ports.ErrCRMSourceUnavailable, false, ports.ErrCRMSourceUnavailable},
			{"crm invalid response", nil, ports.ErrCRMSourceInvalidResponse, false, ports.ErrCRMSourceInvalidResponse},
			{"crm timeout", nil, context.DeadlineExceeded, false, context.DeadlineExceeded},
			{"crm batch unavailable", nil, ports.ErrCRMSourceUnavailable, true, ports.ErrCRMSourceUnavailable},
		} {
			t.Run(tc.name, func(t *testing.T) {
				repo := &queryCaseRepoFake{now: caseBaseTime, cases: map[int64]ports.MatchingCase{42: baseCase}}
				site := &querySiteFake{records: map[int64]client.SiteClient{42: {ID: 42, FullName: "Иван Иванов"}}, err: tc.siteErr}
				var crm ports.CRMReader
				if tc.batch {
					crm = &queryCRMBatchFake{queryCRMFake: &queryCRMFake{records: map[string]client.CRMClient{"101": {ID: "101"}}}, batchErr: tc.crmErr}
				} else {
					crm = &queryCRMFake{records: map[string]client.CRMClient{"101": {ID: "101"}}, getErr: tc.crmErr}
				}
				svc := newQueryTestService(t, repo, crm, site, clock, CaseQueryOptions{})
				result, err := svc.GetCaseDetail(context.Background(), 42)
				if !errors.Is(err, tc.want) {
					t.Fatalf("error = %v, want %v", err, tc.want)
				}
				if result.Candidates != nil || result.Site != nil || result.ActiveLink != nil {
					t.Fatalf("source error returned data: %+v", result)
				}
				if repo.markCalls != 0 {
					t.Fatalf("MarkCaseOpened called after source error: %d", repo.markCalls)
				}
			})
		}
		t.Run("batch invalid card", func(t *testing.T) {
			repo := &queryCaseRepoFake{now: caseBaseTime, cases: map[int64]ports.MatchingCase{42: baseCase}}
			crm := &queryCRMBatchFake{queryCRMFake: &queryCRMFake{records: map[string]client.CRMClient{
				"101": {ID: "101", Birthday: &client.Date{Year: 2020, Month: 2, Day: 30}},
			}}}
			svc := newQueryTestService(t, repo, crm, &querySiteBatchFake{querySiteFake: &querySiteFake{records: map[int64]client.SiteClient{42: {ID: 42}}}}, clock, CaseQueryOptions{})
			if _, err := svc.GetCaseDetail(context.Background(), 42); !errors.Is(err, client.ErrInvalidSourceData) {
				t.Fatalf("error = %v", err)
			}
			if repo.markCalls != 0 {
				t.Fatal("mark called after invalid card")
			}
		})
	})

	t.Run("late site fill is picked up", func(t *testing.T) {
		repo := &queryCaseRepoFake{now: caseBaseTime, cases: map[int64]ports.MatchingCase{45: {
			SiteID: 45, State: "insufficient_data", DiscoveredAt: caseBaseTime, UpdatedAt: caseBaseTime, Revision: 1,
		}}}
		site := &querySiteFake{records: map[int64]client.SiteClient{45: {ID: 45, FullName: "Иван Иванов"}}}
		svc := newQueryTestService(t, repo, &queryCRMFake{}, site, clock, CaseQueryOptions{})
		first, err := svc.GetCaseDetail(context.Background(), 45)
		if err != nil || first.Site == nil || first.Site.Birthday != nil {
			t.Fatalf("first = %+v err=%v", first, err)
		}
		site.records[45] = client.SiteClient{ID: 45, FullName: "Иван Иванов", Birthday: &client.Date{Year: 1990, Month: 1, Day: 2}}
		second, err := svc.GetCaseDetail(context.Background(), 45)
		if err != nil || second.Site == nil || second.Site.Birthday == nil || second.Site.Birthday.Year != 1990 {
			t.Fatalf("second = %+v err=%v", second, err)
		}
	})
}

func uuidMust(t *testing.T) uuid.UUID {
	t.Helper()
	return uuid.MustParse("12345678-1234-1234-1234-123456789abc")
}

func TestCaseQueryServiceRetryClassification(t *testing.T) {
	clock := &discoveryClock{now: caseBaseTime}
	birthday := &client.Date{Year: 2015, Month: 3, Day: 4}
	validSite := client.SiteClient{FullName: "Иван Петров", Birthday: birthday}
	manyCandidates := make([]client.CRMClient, 55)
	for i := range manyCandidates {
		manyCandidates[i] = client.CRMClient{ID: fmt.Sprintf("crm-%03d", i+1), SourceFullName: "Петров Иван"}
	}
	cases := []struct {
		name             string
		site             client.SiteClient
		siteErr          error
		crmResults       []client.CRMClient
		crmErr           error
		crmSearchFn      func(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error)
		retryTimeout     time.Duration
		wantState        string
		wantReason       string
		wantSearchStatus string
		wantCompletedAt  bool
		wantCandidates   []string
		wantPreserve     bool
		wantResultNilIDs bool
		wantVerifyResult string
		wantVerifyStatus string
		wantChecked      int
		wantEligible     int
	}{
		{
			name: "completed without candidates", site: validSite,
			wantState: "no_candidates", wantSearchStatus: "completed", wantCompletedAt: true,
			wantCandidates: []string{},
		},
		{
			name: "completed with candidates", site: validSite,
			crmResults: []client.CRMClient{
				{ID: "crm-2", SourceFullName: "Петров Иван"},
				{ID: "crm-1", SourceFullName: "Петров Иван"},
			},
			wantState: "needs_review", wantReason: "verification_unsupported", wantSearchStatus: "completed",
			wantCompletedAt: true, wantCandidates: []string{"crm-2", "crm-1"},
			wantVerifyResult: "unknown", wantVerifyStatus: "unknown", wantChecked: 0, wantEligible: 0,
		},
		{
			name: "candidate snapshot limited", site: validSite, crmResults: manyCandidates,
			wantState: "needs_review", wantReason: "verification_unsupported", wantSearchStatus: "completed",
			wantCompletedAt: true, wantCandidates: func() []string {
				ids := make([]string, 50)
				for i := range ids {
					ids[i] = fmt.Sprintf("crm-%03d", i+1)
				}
				return ids
			}(),
			wantVerifyResult: "unknown", wantVerifyStatus: "unknown", wantChecked: 0, wantEligible: 0,
		},
		{
			name: "site not found", siteErr: client.ErrSiteNotFound,
			wantState: "insufficient_data", wantReason: "site_not_found", wantSearchStatus: "not_performed", wantPreserve: true,
		},
		{
			name: "site invalid data", siteErr: client.ErrInvalidSourceData,
			wantState: "insufficient_data", wantReason: "site_invalid_data", wantSearchStatus: "not_performed", wantPreserve: true,
		},
		{
			name: "site name missing", site: client.SiteClient{FullName: "   "},
			wantState: "insufficient_data", wantReason: "site_name_missing", wantSearchStatus: "not_performed", wantPreserve: true,
		},
		{
			name: "site name too short", site: client.SiteClient{FullName: "А"},
			wantState: "insufficient_data", wantReason: "site_name_too_short", wantSearchStatus: "not_performed", wantPreserve: true,
		},
		{
			name: "unstructured name completed", site: client.SiteClient{
				FullName: "Иван Петров", UnstructuredName: "Иван Петров extra", Birthday: birthday,
			},
			crmResults: []client.CRMClient{
				{ID: "crm-a", SourceFullName: "Петров Иван"},
				{ID: "crm-b", SourceFullName: "Петров Иван"},
			},
			wantState: "insufficient_data", wantReason: "site_name_unstructured", wantSearchStatus: "completed",
			wantCompletedAt: true, wantCandidates: []string{"crm-a", "crm-b"},
		},
		{
			name: "birthday missing completed", site: client.SiteClient{FullName: "Иван Петров"},
			crmResults: []client.CRMClient{{ID: "crm-a", SourceFullName: "Петров Иван"}},
			wantState:  "insufficient_data", wantReason: "site_birthday_missing", wantSearchStatus: "completed",
			wantCompletedAt: true, wantCandidates: []string{"crm-a"},
		},
		{
			name: "partial read failed", site: validSite,
			crmResults: []client.CRMClient{{ID: "stale", SourceFullName: "Петров Иван"}},
			crmErr:     errors.Join(ports.ErrCRMSearchIncomplete, ports.ErrCRMSearchReadFailed),
			wantState:  "search_failed", wantReason: "search_read_failed", wantSearchStatus: "partial", wantPreserve: true, wantResultNilIDs: true,
		},
		{
			name: "partial page budget", site: validSite,
			crmResults: []client.CRMClient{{ID: "stale", SourceFullName: "Петров Иван"}},
			crmErr:     ports.ErrCRMSearchIncomplete,
			wantState:  "search_failed", wantReason: "search_page_budget_exceeded", wantSearchStatus: "partial", wantPreserve: true, wantResultNilIDs: true,
		},
		{
			name: "site unavailable", site: validSite, siteErr: ports.ErrSiteSourceUnavailable,
			wantState: "search_failed", wantReason: "site_unavailable", wantSearchStatus: "failed", wantPreserve: true, wantResultNilIDs: true,
		},
		{
			name: "site technical error", site: validSite, siteErr: errors.New("synthetic site failure"),
			wantState: "search_failed", wantReason: "source_error", wantSearchStatus: "failed", wantPreserve: true, wantResultNilIDs: true,
		},
		{
			name: "crm unavailable", site: validSite, crmErr: ports.ErrCRMSourceUnavailable,
			wantState: "search_failed", wantReason: "search_unavailable", wantSearchStatus: "failed", wantPreserve: true, wantResultNilIDs: true,
		},
		{
			name: "crm invalid response", site: validSite, crmErr: ports.ErrCRMSourceInvalidResponse,
			wantState: "search_failed", wantReason: "search_invalid_response", wantSearchStatus: "failed", wantPreserve: true, wantResultNilIDs: true,
		},
		{
			name: "crm search failed", site: validSite, crmErr: ports.ErrCRMSearchFailed,
			wantState: "search_failed", wantReason: "search_failed", wantSearchStatus: "failed", wantPreserve: true, wantResultNilIDs: true,
		},
		{
			name: "crm technical error", site: validSite, crmErr: errors.New("synthetic crm failure"),
			wantState: "search_failed", wantReason: "source_error", wantSearchStatus: "failed", wantPreserve: true, wantResultNilIDs: true,
		},
		{
			name: "internal timeout", site: validSite, retryTimeout: 2 * time.Millisecond,
			crmSearchFn: func(ctx context.Context, _ string, _ ports.CRMSearchOptions) ([]client.CRMClient, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			},
			wantState: "search_failed", wantReason: "timeout", wantSearchStatus: "failed", wantPreserve: true, wantResultNilIDs: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			previousCompleted := caseBaseTime.Add(-time.Hour)
			initial := ports.MatchingCase{
				SiteID:                   7,
				State:                    "needs_review",
				ManualOnly:               false,
				SearchCompletedAt:        &previousCompleted,
				CandidateIDs:             []string{"old"},
				CandidateCount:           1,
				VerificationStatus:       caseStringPtr("complete"),
				VerificationCheckedCount: 4,
				EligibleCount:            2,
				NextAttemptAt:            caseTimePtr(caseBaseTime.Add(time.Minute)),
				AttemptCount:             1,
				Revision:                 2,
				DiscoveredAt:             caseBaseTime.Add(-2 * time.Hour),
				UpdatedAt:                caseBaseTime.Add(-time.Hour),
			}
			repo := &queryCaseRepoFake{now: caseBaseTime, cases: map[int64]ports.MatchingCase{7: initial}}
			site := &querySiteFake{records: map[int64]client.SiteClient{7: tc.site}, err: tc.siteErr}
			crm := &queryCRMFake{results: tc.crmResults, searchErr: tc.crmErr, searchFn: tc.crmSearchFn}
			opts := CaseQueryOptions{RetryTimeout: tc.retryTimeout}
			svc := newQueryTestService(t, repo, crm, site, clock, opts)

			updated, err := svc.RetrySearch(context.Background(), 7, 2)
			if err != nil {
				t.Fatalf("RetrySearch: %v", err)
			}
			if repo.applyCalls != 1 || repo.lastApplySiteID != 7 || repo.lastApplyRev != 2 {
				t.Fatalf("apply call = site %d rev %d calls %d", repo.lastApplySiteID, repo.lastApplyRev, repo.applyCalls)
			}
			if repo.markCalls != 0 {
				t.Fatal("retry marked case opened")
			}
			result := repo.lastApplyResult
			if result.NextAttemptAt != nil {
				t.Fatalf("unexpected next attempt: %+v", result)
			}
			if tc.wantVerifyResult == "" {
				if result.VerificationStatus != nil || result.VerificationCheckedCount != 0 || result.EligibleCount != 0 {
					t.Fatalf("unexpected technical fields: %+v", result)
				}
			} else if result.VerificationStatus == nil || *result.VerificationStatus != tc.wantVerifyResult ||
				result.VerificationCheckedCount != tc.wantChecked || result.EligibleCount != tc.wantEligible {
				t.Fatalf("result verification fields = %+v", result)
			}
			if result.ShadowAutoLink != nil {
				t.Fatalf("manual retry must not produce shadow descriptor: %+v", result.ShadowAutoLink)
			}
			if result.State == "retry_wait" || result.State == "linked" {
				t.Fatalf("manual retry produced forbidden state %q", result.State)
			}
			if updated.State != tc.wantState || stringValue(updated.ReasonCode) != wantReasonValue(tc.wantReason) ||
				stringValue(updated.SearchStatus) != tc.wantSearchStatus {
				t.Fatalf("state/reason/status = %q/%q/%q, want %q/%q/%q",
					updated.State, stringValue(updated.ReasonCode), stringValue(updated.SearchStatus),
					tc.wantState, tc.wantReason, tc.wantSearchStatus)
			}
			if tc.wantCompletedAt {
				if updated.SearchCompletedAt == nil || !updated.SearchCompletedAt.Equal(caseBaseTime) {
					t.Fatalf("completed_at = %v, want %v", updated.SearchCompletedAt, caseBaseTime)
				}
			} else if updated.SearchCompletedAt == nil || !updated.SearchCompletedAt.Equal(previousCompleted) {
				t.Fatalf("completed_at must be preserved: %v", updated.SearchCompletedAt)
			}
			if tc.wantResultNilIDs && result.CandidateIDs != nil {
				t.Fatalf("technical result CandidateIDs = %#v, want nil", result.CandidateIDs)
			}
			if tc.wantPreserve {
				if !reflect.DeepEqual(updated.CandidateIDs, []string{"old"}) || updated.CandidateCount != 1 {
					t.Fatalf("previous candidates not preserved: %#v/%d", updated.CandidateIDs, updated.CandidateCount)
				}
			} else if !reflect.DeepEqual(updated.CandidateIDs, tc.wantCandidates) {
				t.Fatalf("candidates = %#v, want %#v", updated.CandidateIDs, tc.wantCandidates)
			}
			if updated.CandidateCount != len(updated.CandidateIDs) && !tc.wantPreserve {
				t.Fatalf("candidate count = %d, ids = %d", updated.CandidateCount, len(updated.CandidateIDs))
			}
			if !updated.ManualOnly || updated.NextAttemptAt != nil || updated.Revision != 3 || updated.AttemptCount != 2 {
				t.Fatalf("updated case = %+v", updated)
			}
			wantStatus, wantChecked, wantEligible := "complete", 4, 2
			if tc.wantVerifyStatus != "" {
				wantStatus, wantChecked, wantEligible = tc.wantVerifyStatus, tc.wantChecked, tc.wantEligible
			}
			if updated.VerificationStatus == nil || *updated.VerificationStatus != wantStatus ||
				updated.VerificationCheckedCount != wantChecked || updated.EligibleCount != wantEligible {
				t.Fatalf("verification fields = %+v, want %s/%d/%d", updated, wantStatus, wantChecked, wantEligible)
			}
		})
	}
}

func TestCaseQueryServiceRetryRejectsAndContext(t *testing.T) {
	clock := &discoveryClock{now: caseBaseTime}
	baseCase := func() ports.MatchingCase {
		return ports.MatchingCase{
			SiteID: 7, State: "needs_review", CandidateIDs: []string{"old"}, CandidateCount: 1,
			AttemptCount: 1, Revision: 2, DiscoveredAt: caseBaseTime.Add(-time.Hour), UpdatedAt: caseBaseTime,
		}
	}
	baseSite := func() *querySiteFake {
		return &querySiteFake{records: map[int64]client.SiteClient{
			7: {ID: 7, FullName: "Иван Петров", Birthday: &client.Date{Year: 2015, Month: 3, Day: 4}},
		}}
	}
	baseCRM := func() *queryCRMFake {
		return &queryCRMFake{results: []client.CRMClient{{ID: "101", SourceFullName: "Петров Иван"}}}
	}

	t.Run("missing case", func(t *testing.T) {
		repo := &queryCaseRepoFake{now: caseBaseTime}
		crm, site := baseCRM(), baseSite()
		svc := newQueryTestService(t, repo, crm, site, clock, CaseQueryOptions{})
		if _, err := svc.RetrySearch(context.Background(), 7, 2); !errors.Is(err, ports.ErrCaseNotFound) {
			t.Fatalf("error = %v", err)
		}
		if repo.applyCalls != 0 || crm.searchCalls != 0 || len(site.getCalls) != 0 {
			t.Fatal("missing case called sources or apply")
		}
	})

	t.Run("revision mismatch", func(t *testing.T) {
		repo := &queryCaseRepoFake{now: caseBaseTime, cases: map[int64]ports.MatchingCase{7: baseCase()}}
		crm, site := baseCRM(), baseSite()
		svc := newQueryTestService(t, repo, crm, site, clock, CaseQueryOptions{})
		if _, err := svc.RetrySearch(context.Background(), 7, 1); !errors.Is(err, ports.ErrRevisionConflict) {
			t.Fatalf("error = %v", err)
		}
		if repo.applyCalls != 0 || crm.searchCalls != 0 {
			t.Fatalf("revision mismatch called apply=%d search=%d", repo.applyCalls, crm.searchCalls)
		}
		if got := repo.cases[7]; got.Revision != 2 || got.State != "needs_review" || got.ManualOnly {
			t.Fatalf("case changed: %+v", got)
		}
	})

	t.Run("stale revision wins over invalid state and lease", func(t *testing.T) {
		c := baseCase()
		c.State = "linked"
		repo := &queryCaseRepoFake{now: caseBaseTime, cases: map[int64]ports.MatchingCase{7: c}, leaseActive: map[int64]bool{7: true}}
		svc := newQueryTestService(t, repo, baseCRM(), baseSite(), clock, CaseQueryOptions{})
		if _, err := svc.RetrySearch(context.Background(), 7, 1); !errors.Is(err, ports.ErrRevisionConflict) {
			t.Fatalf("error = %v", err)
		}
	})

	t.Run("active lease", func(t *testing.T) {
		repo := &queryCaseRepoFake{now: caseBaseTime, cases: map[int64]ports.MatchingCase{7: baseCase()}, leaseActive: map[int64]bool{7: true}}
		crm, site := baseCRM(), baseSite()
		svc := newQueryTestService(t, repo, crm, site, clock, CaseQueryOptions{})
		if _, err := svc.RetrySearch(context.Background(), 7, 2); !errors.Is(err, ports.ErrRevisionConflict) {
			t.Fatalf("error = %v", err)
		}
		if repo.applyCalls != 1 || crm.searchCalls != 1 {
			t.Fatalf("apply=%d search=%d", repo.applyCalls, crm.searchCalls)
		}
		if got := repo.cases[7]; got.State != "needs_review" || got.Revision != 2 || got.ManualOnly {
			t.Fatalf("lease conflict changed case: %+v", got)
		}
	})

	t.Run("not retryable states", func(t *testing.T) {
		for _, state := range []string{"pending", "retry_wait", "linked"} {
			t.Run(state, func(t *testing.T) {
				c := baseCase()
				c.State = state
				repo := &queryCaseRepoFake{now: caseBaseTime, cases: map[int64]ports.MatchingCase{7: c}}
				svc := newQueryTestService(t, repo, baseCRM(), baseSite(), clock, CaseQueryOptions{})
				if _, err := svc.RetrySearch(context.Background(), 7, 2); !errors.Is(err, ports.ErrCaseNotRetryable) {
					t.Fatalf("error = %v", err)
				}
				if got := repo.cases[7]; got.State != state || got.Revision != 2 || got.ManualOnly {
					t.Fatalf("state changed: %+v", got)
				}
			})
		}
	})

	t.Run("active link", func(t *testing.T) {
		repo := &queryCaseRepoFake{
			now:         caseBaseTime,
			cases:       map[int64]ports.MatchingCase{7: baseCase()},
			activeLinks: map[int64]link.ClientLink{7: {ID: uuidMust(t), CRMID: "101", SiteID: 7, CreatedAt: caseBaseTime}},
		}
		svc := newQueryTestService(t, repo, baseCRM(), baseSite(), clock, CaseQueryOptions{})
		if _, err := svc.RetrySearch(context.Background(), 7, 2); !errors.Is(err, ports.ErrCaseNotRetryable) {
			t.Fatalf("error = %v", err)
		}
		if got := repo.cases[7]; got.State != "needs_review" || got.Revision != 2 || got.ManualOnly {
			t.Fatalf("active link changed case: %+v", got)
		}
	})

	t.Run("incoming context canceled before call", func(t *testing.T) {
		repo := &queryCaseRepoFake{now: caseBaseTime, cases: map[int64]ports.MatchingCase{7: baseCase()}}
		svc := newQueryTestService(t, repo, baseCRM(), baseSite(), clock, CaseQueryOptions{})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := svc.RetrySearch(ctx, 7, 2); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v", err)
		}
		if repo.getCalls != 0 || repo.applyCalls != 0 {
			t.Fatal("canceled request touched repository")
		}
	})

	t.Run("incoming context canceled during search does not apply", func(t *testing.T) {
		repo := &queryCaseRepoFake{now: caseBaseTime, cases: map[int64]ports.MatchingCase{7: baseCase()}}
		ctx, cancel := context.WithCancel(context.Background())
		crm := baseCRM()
		crm.searchFn = func(context.Context, string, ports.CRMSearchOptions) ([]client.CRMClient, error) {
			cancel()
			return []client.CRMClient{{ID: "101", SourceFullName: "Петров Иван"}}, nil
		}
		svc := newQueryTestService(t, repo, crm, baseSite(), clock, CaseQueryOptions{})
		if _, err := svc.RetrySearch(ctx, 7, 2); !errors.Is(err, context.Canceled) {
			t.Fatalf("error = %v", err)
		}
		if repo.applyCalls != 0 {
			t.Fatal("canceled search result was applied")
		}
		if got := repo.cases[7]; got.State != "needs_review" || got.Revision != 2 || got.ManualOnly {
			t.Fatalf("case changed: %+v", got)
		}
	})

	t.Run("retry rereads current site instead of snapshot", func(t *testing.T) {
		repo := &queryCaseRepoFake{now: caseBaseTime, cases: map[int64]ports.MatchingCase{7: baseCase()}}
		site := &querySiteFake{records: map[int64]client.SiteClient{7: {ID: 7, FullName: "А"}}}
		crm := &queryCRMFake{results: []client.CRMClient{{ID: "101", SourceFullName: "Петров Иван"}}}
		svc := newQueryTestService(t, repo, crm, site, clock, CaseQueryOptions{})
		first, err := svc.RetrySearch(context.Background(), 7, 2)
		if err != nil || first.State != "insufficient_data" || stringValue(first.ReasonCode) != "site_name_too_short" || first.Revision != 3 {
			t.Fatalf("first = %+v err=%v", first, err)
		}
		if crm.searchCalls != 0 {
			t.Fatal("too short name called CRM search")
		}
		site.records[7] = client.SiteClient{ID: 7, FullName: "Иван Петров", Birthday: &client.Date{Year: 2015, Month: 3, Day: 4}}
		second, err := svc.RetrySearch(context.Background(), 7, 3)
		if err != nil || second.State != "needs_review" || stringValue(second.ReasonCode) != "verification_unsupported" ||
			len(second.CandidateIDs) != 1 || second.CandidateIDs[0] != "101" || second.Revision != 4 ||
			second.VerificationStatus == nil || *second.VerificationStatus != "unknown" {
			t.Fatalf("second = %+v err=%v", second, err)
		}
		if crm.searchCalls != 1 {
			t.Fatalf("CRM search calls = %d, want 1", crm.searchCalls)
		}
	})
}

func TestCaseQueryServiceManualRetryWithoutProfileSkipsVerifier(t *testing.T) {
	clock := &discoveryClock{now: caseBaseTime}
	initial := ports.MatchingCase{
		SiteID: 7, State: "needs_review", CandidateIDs: []string{"old"}, CandidateCount: 1,
		AttemptCount: 1, Revision: 2, DiscoveredAt: caseBaseTime.Add(-time.Hour), UpdatedAt: caseBaseTime,
	}
	repo := &queryCaseRepoFake{now: caseBaseTime, cases: map[int64]ports.MatchingCase{7: initial}}
	site := &querySiteFake{records: map[int64]client.SiteClient{
		7: {ID: 7, FullName: "Иван Петров", Birthday: &client.Date{Year: 2015, Month: 3, Day: 4}},
	}}
	crm := &queryCRMFake{results: []client.CRMClient{{ID: "101", SourceFullName: "Петров Иван"}}}
	verifier := &caseVerifierFake{result: admittedStrictResult("101")}
	svc := newQueryTestService(t, repo, crm, site, clock, CaseQueryOptions{Verifier: verifier, Safety: &caseSafetyFake{}})

	updated, err := svc.RetrySearch(context.Background(), 7, 2)
	if err != nil {
		t.Fatalf("RetrySearch: %v", err)
	}
	if verifier.callCount() != 0 {
		t.Fatalf("verifier calls = %d, want 0 without profile", verifier.callCount())
	}
	if updated.State != "needs_review" || stringValue(updated.ReasonCode) != "verification_unsupported" {
		t.Fatalf("state/reason = %q/%q, want needs_review/verification_unsupported", updated.State, stringValue(updated.ReasonCode))
	}
	if updated.VerificationStatus == nil || *updated.VerificationStatus != "unknown" ||
		!reflect.DeepEqual(updated.CandidateIDs, []string{"101"}) || updated.CandidateCount != 1 {
		t.Fatalf("updated case = %+v", updated)
	}
	if updated.NextAttemptAt != nil {
		t.Fatalf("manual retry scheduled retry: %v", updated.NextAttemptAt)
	}
}

func TestCaseQueryServiceRetryStrictVerification(t *testing.T) {
	clock := &discoveryClock{now: caseBaseTime}
	birthday := &client.Date{Year: 2015, Month: 3, Day: 4}
	validSite := client.SiteClient{ID: 7, FullName: "Иван Петров", Birthday: birthday}
	cases := []struct {
		name             string
		result           ports.CRMStrictVerificationResult
		err              error
		wantState        string
		wantReason       string
		wantVerifyStatus string
		wantChecked      int
		wantEligible     int
	}{
		{
			name:      "admitted candidate stays manual only",
			result:    admittedStrictResult("101"),
			wantState: "needs_review", wantReason: "manual_only",
			wantVerifyStatus: "complete", wantChecked: 5, wantEligible: 1,
		},
		{
			name: "duplicate candidate",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageComplete, UniqueRecords: 2,
				Summary:     matcher.StrictSummary{EligibleCount: 2, Reason: matcher.ReasonMultipleEligibleCandidates},
				EligibleIDs: []string{"101", "102"},
			},
			wantState: "needs_review", wantReason: "multiple_eligible_candidates",
			wantVerifyStatus: "complete", wantChecked: 2, wantEligible: 2,
		},
		{
			name: "durable incomplete verification stays needs review without retry",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonPageBudgetExhausted,
				UniqueRecords: 4, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			wantState: "needs_review", wantReason: "verification_page_budget_exhausted",
			wantVerifyStatus: "incomplete", wantChecked: 4, wantEligible: 1,
		},
		{
			name: "temporary incomplete verification is search failed in manual retry",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonReadFailed,
				UniqueRecords: 4, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			wantState: "search_failed", wantReason: "verification_read_failed",
			wantVerifyStatus: "incomplete", wantChecked: 4, wantEligible: 1,
		},
		{
			name:      "verifier error is search failed",
			err:       errors.New("synthetic verifier failure"),
			wantState: "search_failed", wantReason: "verification_failed",
			wantVerifyStatus: "incomplete",
		},
		{
			name: "temporary timeout is search failed in manual retry",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonTimeout,
				UniqueRecords: 1, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			wantState: "search_failed", wantReason: "verification_timeout",
			wantVerifyStatus: "incomplete", wantChecked: 1, wantEligible: 1,
		},
		{
			name: "durable access denied stays needs review in manual retry",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonAccessDenied,
			},
			wantState: "needs_review", wantReason: "verification_access_denied",
			wantVerifyStatus: "incomplete",
		},
		{
			name: "durable field not visible stays needs review in manual retry",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonFieldNotVisible,
			},
			wantState: "needs_review", wantReason: "verification_field_not_visible",
			wantVerifyStatus: "incomplete",
		},
		{
			name: "durable access denied with verifier error stays needs review in manual retry",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonAccessDenied,
				Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			err:       errors.New("synthetic access denied failure"),
			wantState: "needs_review", wantReason: "verification_access_denied",
			wantVerifyStatus: "incomplete", wantEligible: 1,
		},
		{
			name: "unknown timeout without error is search failed in manual retry",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageUnknown, Reason: ports.StrictReasonTimeout,
				UniqueRecords: 1, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			wantState: "search_failed", wantReason: "verification_timeout",
			wantVerifyStatus: "unknown", wantChecked: 1, wantEligible: 1,
		},
		{
			name: "verifier error with timeout reason keeps timeout reason in manual retry",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageIncomplete, Reason: ports.StrictReasonTimeout,
				UniqueRecords: 1, Summary: matcher.StrictSummary{EligibleCount: 1},
			},
			err:       context.DeadlineExceeded,
			wantState: "search_failed", wantReason: "verification_timeout",
			wantVerifyStatus: "incomplete", wantChecked: 1, wantEligible: 1,
		},
		{
			name: "unknown coverage stays needs review",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageUnknown, Reason: ports.StrictReasonUnsupported,
			},
			wantState: "needs_review", wantReason: "verification_unsupported",
			wantVerifyStatus: "unknown",
		},
		{
			name: "unknown site birthday missing",
			result: ports.CRMStrictVerificationResult{
				Coverage: ports.StrictCoverageUnknown, Reason: ports.StrictReasonSiteBirthdayMissing,
			},
			wantState: "insufficient_data", wantReason: "site_birthday_missing",
			wantVerifyStatus: "unknown",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			initial := ports.MatchingCase{
				SiteID: 7, State: "needs_review", CandidateIDs: []string{"old"}, CandidateCount: 1,
				VerificationStatus: caseStringPtr("complete"), VerificationCheckedCount: 4, EligibleCount: 2,
				AttemptCount: 1, Revision: 2, DiscoveredAt: caseBaseTime.Add(-time.Hour), UpdatedAt: caseBaseTime,
			}
			repo := &queryCaseRepoFake{now: caseBaseTime, cases: map[int64]ports.MatchingCase{7: initial}}
			site := &querySiteFake{records: map[int64]client.SiteClient{7: validSite}}
			crm := &queryCRMFake{results: []client.CRMClient{{ID: "101", SourceFullName: "Петров Иван"}}}
			verifier := &caseVerifierFake{result: tc.result, err: tc.err}
			safety := &caseSafetyFake{paused: true}
			svc := newQueryTestService(t, repo, crm, site, clock, CaseQueryOptions{
				Verifier:      verifier,
				Safety:        safety,
				StrictProfile: caseTestStrictProfile(),
			})

			updated, err := svc.RetrySearch(context.Background(), 7, 2)
			if err != nil {
				t.Fatalf("RetrySearch: %v", err)
			}
			if verifier.callCount() != 1 {
				t.Fatalf("verifier calls = %d, want 1", verifier.callCount())
			}
			req := verifier.lastRequest(t)
			if req.Mode != ports.StrictVerificationDayAndTitle || req.Stage != ports.StrictStageInitial ||
				req.TitlePlan.Surname != "петров" || !req.TitlePlan.Proven || req.TitlePredicates != nil ||
				!req.TitleSupersetProven || req.Purpose != "worker" {
				t.Fatalf("manual retry request = %+v", req)
			}
			lookup, revoked, paused, _ := safety.snapshot()
			if lookup != 0 || revoked != 0 || paused != 0 {
				t.Fatalf("manual retry must not call safety: %d/%d/%d", lookup, revoked, paused)
			}
			result := repo.lastApplyResult
			if result.State != "search_failed" && result.State != "needs_review" && result.State != "insufficient_data" {
				t.Fatalf("unexpected result state %q", result.State)
			}
			if result.State != tc.wantState || stringValue(result.ReasonCode) != tc.wantReason {
				t.Fatalf("state/reason = %q/%q, want %q/%q", result.State, stringValue(result.ReasonCode), tc.wantState, tc.wantReason)
			}
			if result.NextAttemptAt != nil {
				t.Fatalf("manual retry must not schedule retry: %v", result.NextAttemptAt)
			}
			if result.ShadowAutoLink != nil {
				t.Fatalf("manual retry must not write shadow event: %+v", result.ShadowAutoLink)
			}
			if !reflect.DeepEqual(result.CandidateIDs, []string{"101"}) || result.CandidateCount != 1 {
				t.Fatalf("candidates = %#v/%d", result.CandidateIDs, result.CandidateCount)
			}
			if result.SearchCompletedAt == nil || !result.SearchCompletedAt.Equal(caseBaseTime) {
				t.Fatalf("search completed at = %v, want %v", result.SearchCompletedAt, caseBaseTime)
			}
			if result.VerificationStatus == nil || *result.VerificationStatus != tc.wantVerifyStatus ||
				result.VerificationCheckedCount != tc.wantChecked || result.EligibleCount != tc.wantEligible {
				t.Fatalf("verification fields = %+v, want %s/%d/%d", result, tc.wantVerifyStatus, tc.wantChecked, tc.wantEligible)
			}
			if updated.State != tc.wantState || !updated.ManualOnly ||
				stringValue(updated.ReasonCode) != tc.wantReason ||
				!reflect.DeepEqual(updated.CandidateIDs, []string{"101"}) || updated.CandidateCount != 1 ||
				updated.VerificationStatus == nil || *updated.VerificationStatus != tc.wantVerifyStatus ||
				updated.VerificationCheckedCount != tc.wantChecked || updated.EligibleCount != tc.wantEligible {
				t.Fatalf("updated case = %+v", updated)
			}
		})
	}
}
