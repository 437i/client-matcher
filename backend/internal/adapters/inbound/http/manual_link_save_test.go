package http_test

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/link"
)

func TestManualLinkSaveHTTPManualOriginAndAudit(t *testing.T) {
	repo := &memLinkRepo{}
	srv := newTestServer(t, repo)
	const pair = `{"crm_id":"1352","site_id":"3586"}`
	token := requireAssessmentToken(t, srv, pair)
	body := strings.TrimSuffix(withAssessmentToken(t, pair, token), "}") + `,"confirmed":true,"reason":"  Проверено  ","decision_origin":"automatic"}`

	rec := do(t, srv, http.MethodPost, linksPath, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	if len(repo.writes) != 1 || len(repo.links) != 1 || repo.legacyCreateCalls != 0 {
		t.Fatalf("writes=%d links=%d legacy create calls=%d", len(repo.writes), len(repo.links), repo.legacyCreateCalls)
	}
	write := repo.writes[0]
	if write.AutomaticLease != nil || write.SourceKey != "" || write.Decision.CRMID != "1352" || write.Decision.SiteID != 3586 {
		t.Fatalf("write=%+v", write)
	}
	confirmation := write.Decision.Confirmation
	if confirmation == nil || confirmation.Reason != "Проверено" || confirmation.At.IsZero() || len(confirmation.Codes) == 0 {
		t.Fatalf("confirmation=%+v", confirmation)
	}
}

func TestManualLinkSaveRepeatAndOccupiedHTTP(t *testing.T) {
	const pair = `{"crm_id":"1352","site_id":"3586"}`

	t.Run("repeat same pair", func(t *testing.T) {
		repo := &memLinkRepo{}
		srv := newTestServer(t, repo)
		token := requireAssessmentToken(t, srv, pair)
		body := strings.TrimSuffix(withAssessmentToken(t, pair, token), "}") + `,"confirmed":true}`
		if rec := do(t, srv, http.MethodPost, linksPath, body); rec.Code != http.StatusCreated {
			t.Fatalf("first save: %d %s", rec.Code, rec.Body)
		}
		rec := do(t, srv, http.MethodPost, linksPath, body)
		if rec.Code != http.StatusConflict || errCode(t, rec) != "crm_already_linked" {
			t.Fatalf("repeat save: %d %s", rec.Code, rec.Body)
		}
		if len(repo.writes) != 1 || len(repo.links) != 1 || repo.legacyCreateCalls != 0 {
			t.Fatalf("writes=%d links=%d legacy=%d", len(repo.writes), len(repo.links), repo.legacyCreateCalls)
		}
	})

	t.Run("CRM occupied", func(t *testing.T) {
		repo := &memLinkRepo{}
		srv := newTestServer(t, repo)
		token := requireAssessmentToken(t, srv, pair)
		repo.mu.Lock()
		repo.links = []link.ClientLink{{CRMID: "1352", SiteID: 9999}}
		repo.mu.Unlock()
		body := strings.TrimSuffix(withAssessmentToken(t, pair, token), "}") + `,"confirmed":true}`
		rec := do(t, srv, http.MethodPost, linksPath, body)
		if rec.Code != http.StatusConflict || errCode(t, rec) != "crm_already_linked" {
			t.Fatalf("CRM conflict: %d %s", rec.Code, rec.Body)
		}
		if len(repo.writes) != 0 || len(repo.links) != 1 || repo.legacyCreateCalls != 0 {
			t.Fatalf("writes=%d links=%d legacy=%d", len(repo.writes), len(repo.links), repo.legacyCreateCalls)
		}
	})

	t.Run("SITE occupied", func(t *testing.T) {
		const freePair = `{"crm_id":"1354","site_id":"3588"}`
		repo := &memLinkRepo{}
		srv := newTestServer(t, repo)
		token := requireAssessmentToken(t, srv, freePair)
		repo.mu.Lock()
		repo.links = []link.ClientLink{{CRMID: "9999", SiteID: 3588}}
		repo.mu.Unlock()
		body := withAssessmentToken(t, freePair, token)
		rec := do(t, srv, http.MethodPost, linksPath, body)
		if rec.Code != http.StatusConflict || errCode(t, rec) != "site_already_linked" {
			t.Fatalf("SITE conflict: %d %s", rec.Code, rec.Body)
		}
		if len(repo.writes) != 0 || len(repo.links) != 1 || repo.legacyCreateCalls != 0 {
			t.Fatalf("writes=%d links=%d legacy=%d", len(repo.writes), len(repo.links), repo.legacyCreateCalls)
		}
	})
}

func TestManualLinkSaveHistoricalWithoutCaseHTTP(t *testing.T) {
	repo := newLeasedMatchingRepo()
	srv := newTestServerWithMatchingRepo(t, repo, siteData)
	const pair = `{"crm_id":"1354","site_id":"3588"}`
	token := requireAssessmentToken(t, srv, pair)
	rec := do(t, srv, http.MethodPost, linksPath, withAssessmentToken(t, pair, token))
	if rec.Code != http.StatusCreated {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	if len(repo.cases) != 0 || len(repo.links) != 1 || len(repo.writes) != 1 || len(repo.events) != 1 {
		t.Fatalf("cases=%d links=%d writes=%d events=%d", len(repo.cases), len(repo.links), len(repo.writes), len(repo.events))
	}
	if repo.writes[0].AutomaticLease != nil || repo.writes[0].SourceKey != "" {
		t.Fatalf("write=%+v", repo.writes[0])
	}
	if repo.events[0].eventType != "manual_linked" || repo.events[0].actorType != "manual" || repo.events[0].siteID != 3588 || repo.events[0].crmID != "1354" {
		t.Fatalf("event=%+v", repo.events[0])
	}
}

func TestManualLinkSaveRaceWithActiveLeaseHTTP(t *testing.T) {
	repo := newLeasedMatchingRepo()
	caseRecord := ports.MatchingCase{
		SiteID:         3586,
		State:          "pending",
		Revision:       5,
		CandidateIDs:   []string{"1352"},
		CandidateCount: 1,
		AttemptCount:   1,
	}
	oldLease := ports.Lease{Owner: "worker", Generation: 2, Revision: 5}
	repo.cases[3586] = &caseRecord
	repo.leases[3586] = leaseState{lease: oldLease, until: time.Now().Add(time.Minute)}

	srv := newTestServerWithMatchingRepo(t, repo, siteData)
	const pair = `{"crm_id":"1352","site_id":"3586"}`
	token := requireAssessmentToken(t, srv, pair)
	body := strings.TrimSuffix(withAssessmentToken(t, pair, token), "}") + `,"confirmed":true,"reason":"Проверено"}`
	rec := do(t, srv, http.MethodPost, linksPath, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("manual save with active lease: %d %s", rec.Code, rec.Body)
	}
	updated := repo.cases[3586]
	if updated.State != "linked" || !updated.ManualOnly || updated.ReasonCode != nil || updated.LinkedLinkID == nil || updated.LinkedCRMID == nil || *updated.LinkedCRMID != "1352" || updated.Revision != 6 || updated.NextAttemptAt != nil {
		t.Fatalf("case after manual save: %+v", updated)
	}
	if _, stillLeased := repo.leases[3586]; stillLeased {
		t.Fatal("manual save left the worker lease active")
	}
	if len(repo.events) != 1 || repo.events[0].eventType != "manual_linked" || repo.events[0].actorType != "manual" || repo.events[0].siteID != 3586 || repo.events[0].linkID != *updated.LinkedLinkID || repo.events[0].crmID != "1352" {
		t.Fatalf("events=%+v", repo.events)
	}

	before := repo.snapshot()
	err := repo.FinishCase(t.Context(), 3586, oldLease, ports.CaseResult{State: "needs_review"})
	if !errors.Is(err, ports.ErrLeaseLost) {
		t.Fatalf("late FinishCase: %v", err)
	}
	if after := repo.snapshot(); !reflect.DeepEqual(after, before) {
		t.Fatalf("late FinishCase changed state: before=%+v after=%+v", before, after)
	}
}

type leaseState struct {
	lease ports.Lease
	until time.Time
}

type recordedEvent struct {
	eventType string
	actorType string
	siteID    int64
	linkID    uuid.UUID
	crmID     string
}

type leasedMatchingRepo struct {
	ports.MatchingLinkRepo

	mu     sync.Mutex
	links  []link.ClientLink
	writes []ports.LinkWrite
	cases  map[int64]*ports.MatchingCase
	leases map[int64]leaseState
	events []recordedEvent
}

func newLeasedMatchingRepo() *leasedMatchingRepo {
	return &leasedMatchingRepo{
		cases:  map[int64]*ports.MatchingCase{},
		leases: map[int64]leaseState{},
	}
}

func (r *leasedMatchingRepo) LookupBySourceIDs(_ context.Context, crmID string, siteID int64) (bool, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var crm, site bool
	for _, record := range r.links {
		crm = crm || record.CRMID == crmID
		site = site || record.SiteID == siteID
	}
	return crm, site, nil
}

func (r *leasedMatchingRepo) SaveLink(_ context.Context, write ports.LinkWrite) (link.ClientLink, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	d := write.Decision
	for _, existing := range r.links {
		if existing.CRMID == d.CRMID && existing.SiteID == d.SiteID {
			return existing, nil
		}
	}
	for _, existing := range r.links {
		if existing.CRMID == d.CRMID {
			return link.ClientLink{}, link.ErrCRMAlreadyLinked
		}
		if existing.SiteID == d.SiteID {
			return link.ClientLink{}, link.ErrSiteAlreadyLinked
		}
	}
	saved := link.ClientLink{ID: uuid.New(), CRMID: d.CRMID, SiteID: d.SiteID, CreatedAt: time.Now().UTC()}
	r.links = append(r.links, saved)
	r.writes = append(r.writes, write)
	r.events = append(r.events, recordedEvent{eventType: "manual_linked", actorType: "manual", siteID: d.SiteID, linkID: saved.ID, crmID: d.CRMID})
	if c, ok := r.cases[d.SiteID]; ok {
		c.State = "linked"
		c.ReasonCode = nil
		c.ManualOnly = true
		linkID := saved.ID
		crmID := d.CRMID
		c.LinkedLinkID = &linkID
		c.LinkedCRMID = &crmID
		c.NextAttemptAt = nil
		c.Revision++
		delete(r.leases, d.SiteID)
	}
	return saved, nil
}

func (r *leasedMatchingRepo) FinishCase(_ context.Context, siteID int64, lease ports.Lease, result ports.CaseResult) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.cases[siteID]
	if !ok {
		return ports.ErrCaseNotFound
	}
	active, ok := r.leases[siteID]
	if !ok || active.lease != lease || !time.Now().Before(active.until) || c.Revision != lease.Revision || c.State != "pending" && c.State != "retry_wait" || c.ManualOnly || result.State == "linked" {
		return ports.ErrLeaseLost
	}
	c.State = result.State
	c.ReasonCode = result.ReasonCode
	c.ManualOnly = true
	c.Revision++
	delete(r.leases, siteID)
	return nil
}

type leasedRepoSnapshot struct {
	links  []link.ClientLink
	writes []ports.LinkWrite
	cases  map[int64]ports.MatchingCase
	leases map[int64]leaseState
	events []recordedEvent
}

func (r *leasedMatchingRepo) snapshot() leasedRepoSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	snapshot := leasedRepoSnapshot{
		links:  append([]link.ClientLink{}, r.links...),
		writes: append([]ports.LinkWrite{}, r.writes...),
		cases:  make(map[int64]ports.MatchingCase, len(r.cases)),
		leases: make(map[int64]leaseState, len(r.leases)),
		events: append([]recordedEvent{}, r.events...),
	}
	for id, c := range r.cases {
		snapshot.cases[id] = *c
	}
	for id, lease := range r.leases {
		snapshot.leases[id] = lease
	}
	return snapshot
}
