package services

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
)

var discoveryBaseTime = time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)

func discoveryTestOptions(owner string) DiscoveryOptions {
	return DiscoveryOptions{
		SourceKey:              "site",
		Owner:                  owner,
		BatchSize:              10,
		MaxBaselineIDs:         100,
		MaxPagesPerPass:        DiscoveryMaxPagesPerPass,
		Interval:               time.Minute,
		Overlap:                time.Hour,
		ReconciliationInterval: 24 * time.Hour,
		Lease:                  2 * time.Minute,
		Timeout:                30 * time.Second,
	}
}

func discoveryTestLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func newTestDiscoveryService(t *testing.T, reader ports.SiteDiscoveryReader, repo ports.DiscoveryRepo, clock ports.Clock, logger *slog.Logger, opts DiscoveryOptions) *DiscoveryService {
	t.Helper()
	svc, err := NewDiscoveryService(reader, repo, clock, logger, opts)
	if err != nil {
		t.Fatalf("NewDiscoveryService: %v", err)
	}
	return svc
}

func TestNewDiscoveryServiceValidation(t *testing.T) {
	clock := &discoveryClock{now: discoveryBaseTime}
	reader := newFakeSiteDiscoveryReader()
	repo := newFakeDiscoveryRepo(clock.Now)
	valid := discoveryTestOptions("worker")
	if _, err := NewDiscoveryService(reader, repo, clock, nil, valid); err != nil {
		t.Fatalf("valid options: %v", err)
	}
	defaultPages, err := NewDiscoveryService(reader, repo, clock, nil, valid)
	if err != nil || defaultPages.opts.MaxPagesPerPass != DiscoveryMaxPagesPerPass {
		t.Fatalf("default max pages: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*DiscoveryOptions)
	}{
		{"empty source key", func(o *DiscoveryOptions) { o.SourceKey = " " }},
		{"empty owner", func(o *DiscoveryOptions) { o.Owner = "" }},
		{"batch size zero", func(o *DiscoveryOptions) { o.BatchSize = 0 }},
		{"batch size too large", func(o *DiscoveryOptions) { o.BatchSize = ports.MaxDiscoveryPageSize + 1 }},
		{"baseline limit zero", func(o *DiscoveryOptions) { o.MaxBaselineIDs = 0 }},
		{"negative pages", func(o *DiscoveryOptions) { o.MaxPagesPerPass = -1 }},
		{"zero interval", func(o *DiscoveryOptions) { o.Interval = 0 }},
		{"zero overlap", func(o *DiscoveryOptions) { o.Overlap = 0 }},
		{"zero reconciliation", func(o *DiscoveryOptions) { o.ReconciliationInterval = 0 }},
		{"zero lease", func(o *DiscoveryOptions) { o.Lease = 0 }},
		{"zero timeout", func(o *DiscoveryOptions) { o.Timeout = 0 }},
		{"lease equals timeout", func(o *DiscoveryOptions) { o.Lease = o.Timeout }},
		{"lease below timeout", func(o *DiscoveryOptions) { o.Lease = o.Timeout - time.Second }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := valid
			tc.mutate(&opts)
			if _, err := NewDiscoveryService(reader, repo, clock, nil, opts); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
	if _, err := NewDiscoveryService(nil, repo, clock, nil, valid); err == nil {
		t.Fatal("expected nil reader error")
	}
	if _, err := NewDiscoveryService(reader, nil, clock, nil, valid); err == nil {
		t.Fatal("expected nil repo error")
	}
	if _, err := NewDiscoveryService(reader, repo, nil, nil, valid); err == nil {
		t.Fatal("expected nil clock error")
	}
}

func TestDiscoveryBaselineInitializedOnce(t *testing.T) {
	clock := &discoveryClock{now: discoveryBaseTime}
	reader := newFakeSiteDiscoveryReader()
	row1At := discoveryBaseTime.Add(-2 * time.Hour)
	reader.addRow(1, &row1At)
	repo := newFakeDiscoveryRepo(clock.Now)
	opts := discoveryTestOptions("worker")
	opts.Overlap = time.Hour
	svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), opts)

	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("first pass: %v", err)
	}
	if inits := repo.initCount(); inits != 1 {
		t.Fatalf("initialize calls = %d, want 1", inits)
	}
	baselineCallsAfterFirst := reader.baselineCallCount()
	if baselineCallsAfterFirst == 0 {
		t.Fatal("baseline snapshot was not read")
	}

	row2At := discoveryBaseTime.Add(-time.Minute)
	reader.addRow(2, &row2At)
	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("second pass: %v", err)
	}
	if inits := repo.initCount(); inits != 1 {
		t.Fatalf("initialize calls after second pass = %d, want 1", inits)
	}
	if got := reader.baselineCallCount(); got != baselineCallsAfterFirst {
		t.Fatalf("baseline snapshot calls after second pass = %d, want %d", got, baselineCallsAfterFirst)
	}
	if got := repo.caseIDs(); len(got) != 1 || got[0] != 2 {
		t.Fatalf("cases = %v, want [2]", got)
	}
}

func TestDiscoveryEmptySiteBaseline(t *testing.T) {
	clock := &discoveryClock{now: discoveryBaseTime}
	reader := newFakeSiteDiscoveryReader()
	repo := newFakeDiscoveryRepo(clock.Now)
	svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), discoveryTestOptions("worker"))

	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("RunPass: %v", err)
	}
	inits := repo.initCallsCopy()
	if len(inits) != 1 {
		t.Fatalf("initialize calls = %d, want 1", len(inits))
	}
	if inits[0].MaxID != nil || inits[0].MaxCreatedAt != nil || inits[0].CursorID != nil || inits[0].IDs != nil {
		t.Fatalf("empty baseline = %+v", inits[0])
	}
	state := repo.getState("site")
	if state.InitializedAt == nil || state.CursorCreatedAt != nil || state.CursorID != nil {
		t.Fatalf("empty site state = %+v", state)
	}
	if cases := repo.caseIDs(); len(cases) != 0 {
		t.Fatalf("cases = %v, want none", cases)
	}
}

func TestDiscoveryBaselineIncompleteSkipsInitialization(t *testing.T) {
	clock := &discoveryClock{now: discoveryBaseTime}
	reader := newFakeSiteDiscoveryReader()
	for i := int64(1); i <= 3; i++ {
		at := discoveryBaseTime.Add(-time.Duration(i) * time.Hour)
		reader.addRow(i, &at)
	}
	repo := newFakeDiscoveryRepo(clock.Now)
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	opts := discoveryTestOptions("worker")
	opts.MaxBaselineIDs = 2
	svc := newTestDiscoveryService(t, reader, repo, clock, logger, opts)

	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("RunPass: %v", err)
	}
	if inits := repo.initCount(); inits != 0 {
		t.Fatalf("initialize calls = %d, want 0", inits)
	}
	if cases := repo.caseIDs(); len(cases) != 0 {
		t.Fatalf("cases = %v, want none", cases)
	}
	if got := reader.createdCallCount(); got != 0 {
		t.Fatalf("created page calls = %d, want 0", got)
	}
	if got := reader.idCallCount(); got != 0 {
		t.Fatalf("ID page calls = %d, want 0", got)
	}
	if errors := repo.recordErrorCopy(); len(errors) != 0 {
		t.Fatalf("recorded source errors = %v, want none", errors)
	}
	if state := repo.getState("site"); state.InitializedAt != nil {
		t.Fatalf("state initialized despite incomplete baseline: %+v", state)
	}
	if !bytes.Contains(logs.Bytes(), []byte("discovery baseline exceeds limit")) || !bytes.Contains(logs.Bytes(), []byte("row_count=3")) {
		t.Fatalf("missing fixed baseline log: %s", logs.String())
	}
}

func TestDiscoveryLeaseHeldByOtherInstance(t *testing.T) {
	clock := &discoveryClock{now: discoveryBaseTime}
	reader := newFakeSiteDiscoveryReader()
	repo := newFakeDiscoveryRepo(clock.Now)
	if _, err := repo.AcquireDiscovery(context.Background(), "site", "first", time.Minute); err != nil {
		t.Fatalf("acquire: %v", err)
	}
	svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), discoveryTestOptions("second"))

	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("RunPass: %v", err)
	}
	if got := reader.totalReads(); got != 0 {
		t.Fatalf("SITE reads = %d, want 0", got)
	}
	if state := repo.getState("site"); state.InitializedAt != nil {
		t.Fatalf("state changed under foreign lease: %+v", state)
	}
}

func TestDiscoveryRestartContinuesFromCursor(t *testing.T) {
	clock := &discoveryClock{now: discoveryBaseTime}
	reader := newFakeSiteDiscoveryReader()
	rows := make([]time.Time, 3)
	for i := range rows {
		rows[i] = discoveryBaseTime.Add(-10*time.Minute + time.Duration(i)*time.Minute)
		reader.addRow(int64(i+1), &rows[i])
	}
	repo := newFakeDiscoveryRepo(clock.Now)
	initializedAt := discoveryBaseTime
	repo.setState("site", ports.DiscoveryState{
		SourceKey:     "site",
		InitializedAt: &initializedAt,
		DiscoveryProgress: ports.DiscoveryProgress{
			LastReconciledAt: &initializedAt,
		},
	})
	opts := discoveryTestOptions("worker-1")
	opts.BatchSize = 1
	opts.MaxPagesPerPass = 1
	opts.Overlap = time.Nanosecond

	first := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), opts)
	if err := first.RunPass(context.Background()); err != nil {
		t.Fatalf("first pass: %v", err)
	}
	secondOpts := opts
	secondOpts.Owner = "worker-2"
	second := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), secondOpts)
	if err := second.RunPass(context.Background()); err != nil {
		t.Fatalf("second pass: %v", err)
	}
	if cases := repo.caseIDs(); len(cases) != 2 || cases[0] != 1 || cases[1] != 2 {
		t.Fatalf("cases = %v, want [1 2]", cases)
	}
	found := false
	for _, call := range reader.createdCallsCopy() {
		if call.after != nil && call.after.ID == 1 {
			found = true
			if !call.after.CreatedAt.Equal(rows[0]) {
				t.Fatalf("resumed cursor created_at = %v, want %v", call.after.CreatedAt, rows[0])
			}
		}
	}
	if !found {
		t.Fatal("second pass did not continue from saved cursor")
	}
}

func TestDiscoveryIdleEmptyPage(t *testing.T) {
	clock := &discoveryClock{now: discoveryBaseTime}
	reader := newFakeSiteDiscoveryReader()
	oldAt := discoveryBaseTime.Add(-2 * time.Hour)
	reader.addRow(10, &oldAt)
	empty := []fakeSiteRow{}
	reader.setIDRows(&empty)
	repo := newFakeDiscoveryRepo(clock.Now)
	initializedAt := discoveryBaseTime
	cursorAt := discoveryBaseTime.Add(-10 * time.Minute)
	cursorID := int64(10)
	repo.setState("site", ports.DiscoveryState{
		SourceKey:     "site",
		InitializedAt: &initializedAt,
		DiscoveryProgress: ports.DiscoveryProgress{
			CursorCreatedAt: &cursorAt,
			CursorID:        &cursorID,
		},
	})
	repo.setBaselineIDs("site", 10)
	svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), discoveryTestOptions("worker"))

	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("RunPass: %v", err)
	}
	if calls := repo.acceptCallsCopy(); len(calls) != 1 || len(calls[0].sites) != 0 {
		t.Fatalf("accept calls = %+v, want one empty completion", calls)
	}
	if cases := repo.caseIDs(); len(cases) != 0 {
		t.Fatalf("cases = %v, want none", cases)
	}
}

func TestDiscoverySameTimestampBoundary(t *testing.T) {
	clock := &discoveryClock{now: discoveryBaseTime}
	reader := newFakeSiteDiscoveryReader()
	same := discoveryBaseTime.Add(-10 * time.Minute)
	for i := int64(1); i <= 3; i++ {
		reader.addRow(i, &same)
	}
	repo := newFakeDiscoveryRepo(clock.Now)
	initializedAt := discoveryBaseTime
	repo.setState("site", ports.DiscoveryState{
		SourceKey:     "site",
		InitializedAt: &initializedAt,
		DiscoveryProgress: ports.DiscoveryProgress{
			LastReconciledAt: &initializedAt,
		},
	})
	opts := discoveryTestOptions("worker")
	opts.BatchSize = 2
	opts.Overlap = time.Nanosecond
	svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), opts)

	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("RunPass: %v", err)
	}
	calls := reader.createdCallsCopy()
	if len(calls) < 2 {
		t.Fatalf("created calls = %d, want at least 2", len(calls))
	}
	if calls[1].after == nil || calls[1].after.ID != 2 || !calls[1].after.CreatedAt.Equal(same) {
		t.Fatalf("second page cursor = %+v, want (%v, 2)", calls[1].after, same)
	}
	if cases := repo.caseIDs(); len(cases) != 3 {
		t.Fatalf("cases = %v, want [1 2 3]", cases)
	}
	state := repo.getState("site")
	if state.CursorCreatedAt == nil || !state.CursorCreatedAt.Equal(same) || state.CursorID == nil || *state.CursorID != 3 {
		t.Fatalf("final cursor = %+v, want (%v, 3)", state.DiscoveryProgress, same)
	}
}

func TestDiscoveryLateCommitFoundByOverlap(t *testing.T) {
	clock := &discoveryClock{now: discoveryBaseTime}
	reader := newFakeSiteDiscoveryReader()
	repo := newFakeDiscoveryRepo(clock.Now)
	cursorAt := discoveryBaseTime.Add(-10 * time.Minute)
	cursorID := int64(100)
	initializedAt := discoveryBaseTime
	repo.setState("site", ports.DiscoveryState{
		SourceKey:     "site",
		InitializedAt: &initializedAt,
		DiscoveryProgress: ports.DiscoveryProgress{
			CursorCreatedAt:  &cursorAt,
			CursorID:         &cursorID,
			LastReconciledAt: &initializedAt,
		},
	})
	lateAt := discoveryBaseTime.Add(-30 * time.Minute)
	reader.onBeforeCreated = func(call int, _ *ports.SiteCreatedCursor, _ time.Time) error {
		if call == 2 {
			reader.addRow(101, &lateAt)
		}
		return nil
	}
	opts := discoveryTestOptions("worker")
	opts.Overlap = time.Hour
	svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), opts)

	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("RunPass: %v", err)
	}
	if cases := repo.caseIDs(); len(cases) != 1 || cases[0] != 101 {
		t.Fatalf("cases = %v, want [101]", cases)
	}
	calls := repo.acceptCallsCopy()
	if len(calls) != 1 {
		t.Fatalf("accept calls = %d, want 1", len(calls))
	}
	if calls[0].progress.CursorCreatedAt == nil || !calls[0].progress.CursorCreatedAt.Equal(cursorAt) || calls[0].progress.CursorID == nil || *calls[0].progress.CursorID != cursorID {
		t.Fatalf("overlap progress cursor = %+v, want monotonic (%v, %d)", calls[0].progress, cursorAt, cursorID)
	}
	state := repo.getState("site")
	if state.CursorCreatedAt == nil || !state.CursorCreatedAt.Equal(cursorAt) || state.CursorID == nil || *state.CursorID != cursorID {
		t.Fatalf("cursor regressed: %+v", state.DiscoveryProgress)
	}
}

func TestDiscoveryLateCommitOutsideOverlapFoundByReconciliation(t *testing.T) {
	clock := &discoveryClock{now: discoveryBaseTime}
	reader := newFakeSiteDiscoveryReader()
	lateAt := discoveryBaseTime.Add(-3 * time.Hour)
	reader.addRow(101, &lateAt)
	repo := newFakeDiscoveryRepo(clock.Now)
	cursorAt := discoveryBaseTime.Add(-10 * time.Minute)
	cursorID := int64(100)
	initialMaxID := int64(100)
	initializedAt := discoveryBaseTime
	repo.setState("site", ports.DiscoveryState{
		SourceKey:     "site",
		InitializedAt: &initializedAt,
		InitialMaxID:  &initialMaxID,
		DiscoveryProgress: ports.DiscoveryProgress{
			CursorCreatedAt: &cursorAt,
			CursorID:        &cursorID,
		},
	})
	opts := discoveryTestOptions("worker")
	opts.Overlap = time.Hour
	svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), opts)

	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("RunPass: %v", err)
	}
	if cases := repo.caseIDs(); len(cases) != 1 || cases[0] != 101 {
		t.Fatalf("cases = %v, want [101]", cases)
	}
	idCalls := reader.idCallsCopy()
	if len(idCalls) != 1 || idCalls[0].afterID != 0 || idCalls[0].upperID != 101 {
		t.Fatalf("ID calls = %+v, want one range (0, 101]", idCalls)
	}
	accepts := repo.acceptCallsCopy()
	if len(accepts) < 2 {
		t.Fatalf("accept calls = %d, want page + completion", len(accepts))
	}
	if accepts[0].progress.ReconcileUpperID == nil || *accepts[0].progress.ReconcileUpperID != 101 {
		t.Fatalf("first accept was not reconciliation page: %+v", accepts[0].progress)
	}
}

func TestDiscoveryIDBelowInitialMaxFoundByReconciliation(t *testing.T) {
	clock := &discoveryClock{now: discoveryBaseTime}
	reader := newFakeSiteDiscoveryReader()
	oldAt := discoveryBaseTime.Add(-3 * time.Hour)
	reader.addRow(50, &oldAt)
	reader.addRow(100, &oldAt)
	repo := newFakeDiscoveryRepo(clock.Now)
	repo.setBaselineIDs("site", 100)
	cursorAt := discoveryBaseTime.Add(-10 * time.Minute)
	cursorID := int64(100)
	initialMaxID := int64(100)
	initializedAt := discoveryBaseTime
	repo.setState("site", ports.DiscoveryState{
		SourceKey:     "site",
		InitializedAt: &initializedAt,
		InitialMaxID:  &initialMaxID,
		DiscoveryProgress: ports.DiscoveryProgress{
			CursorCreatedAt: &cursorAt,
			CursorID:        &cursorID,
		},
	})
	opts := discoveryTestOptions("worker")
	opts.Overlap = time.Hour
	svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), opts)

	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("RunPass: %v", err)
	}
	if cases := repo.caseIDs(); len(cases) != 1 || cases[0] != 50 {
		t.Fatalf("cases = %v, want [50]", cases)
	}
	idCalls := reader.idCallsCopy()
	if len(idCalls) != 1 || idCalls[0].afterID != 0 || idCalls[0].upperID != 100 {
		t.Fatalf("ID calls = %+v, want one range (0, 100]", idCalls)
	}
}

func TestDiscoveryAcceptPageFailures(t *testing.T) {
	t.Run("before commit", func(t *testing.T) {
		clock := &discoveryClock{now: discoveryBaseTime}
		reader := newFakeSiteDiscoveryReader()
		rowAt := discoveryBaseTime.Add(-10 * time.Minute)
		reader.addRow(1, &rowAt)
		repo := newFakeDiscoveryRepo(clock.Now)
		initializedAt := discoveryBaseTime
		repo.setState("site", ports.DiscoveryState{
			SourceKey:     "site",
			InitializedAt: &initializedAt,
			DiscoveryProgress: ports.DiscoveryProgress{
				LastReconciledAt: &initializedAt,
			},
		})
		repo.failAcceptBefore = func(call int) error {
			if call == 1 {
				return errors.New("synthetic storage failure")
			}
			return nil
		}
		opts := discoveryTestOptions("worker")
		opts.Overlap = time.Nanosecond
		svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), opts)

		if err := svc.RunPass(context.Background()); err == nil {
			t.Fatal("expected AcceptPage error")
		}
		state := repo.getState("site")
		if state.CursorCreatedAt != nil || state.CursorID != nil {
			t.Fatalf("cursor advanced after failed AcceptPage: %+v", state.DiscoveryProgress)
		}
		if cases := repo.caseIDs(); len(cases) != 0 {
			t.Fatalf("cases = %v, want none", cases)
		}
	})

	t.Run("after cases committed page arrives again", func(t *testing.T) {
		clock := &discoveryClock{now: discoveryBaseTime}
		reader := newFakeSiteDiscoveryReader()
		rowAt := discoveryBaseTime.Add(-10 * time.Minute)
		reader.addRow(1, &rowAt)
		repo := newFakeDiscoveryRepo(clock.Now)
		initializedAt := discoveryBaseTime
		repo.setState("site", ports.DiscoveryState{
			SourceKey:     "site",
			InitializedAt: &initializedAt,
			DiscoveryProgress: ports.DiscoveryProgress{
				LastReconciledAt: &initializedAt,
			},
		})
		repo.failAcceptAfterCases = func(call int) error {
			if call == 1 {
				return errors.New("synthetic lost response after commit")
			}
			return nil
		}
		opts := discoveryTestOptions("worker")
		opts.Overlap = time.Nanosecond
		svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), opts)

		if err := svc.RunPass(context.Background()); err == nil {
			t.Fatal("expected AcceptPage error")
		}
		if cases := repo.caseIDs(); len(cases) != 1 || cases[0] != 1 {
			t.Fatalf("cases after committed failure = %v, want [1]", cases)
		}
		state := repo.getState("site")
		if state.CursorCreatedAt != nil || state.CursorID != nil {
			t.Fatalf("cursor advanced without progress commit: %+v", state.DiscoveryProgress)
		}
		repo.failAcceptAfterCases = nil
		svc2 := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), opts)
		if err := svc2.RunPass(context.Background()); err != nil {
			t.Fatalf("retry pass: %v", err)
		}
		if cases := repo.caseIDs(); len(cases) != 1 || cases[0] != 1 {
			t.Fatalf("cases after retry = %v, want [1]", cases)
		}
		state = repo.getState("site")
		if state.CursorID == nil || *state.CursorID != 1 {
			t.Fatalf("cursor after retry = %+v, want id 1", state.DiscoveryProgress)
		}
	})
}

func TestDiscoveryMassInsertStopsAtPageLimit(t *testing.T) {
	clock := &discoveryClock{now: discoveryBaseTime}
	reader := newFakeSiteDiscoveryReader()
	for i := int64(1); i <= 5; i++ {
		at := discoveryBaseTime.Add(-10*time.Minute + time.Duration(i)*time.Minute)
		reader.addRow(i, &at)
	}
	repo := newFakeDiscoveryRepo(clock.Now)
	initializedAt := discoveryBaseTime
	repo.setState("site", ports.DiscoveryState{
		SourceKey:     "site",
		InitializedAt: &initializedAt,
		DiscoveryProgress: ports.DiscoveryProgress{
			LastReconciledAt: &initializedAt,
		},
	})
	opts := discoveryTestOptions("worker")
	opts.BatchSize = 2
	opts.MaxPagesPerPass = 2
	opts.Overlap = time.Nanosecond
	svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), opts)

	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("first pass: %v", err)
	}
	if cases := repo.caseIDs(); len(cases) != 4 {
		t.Fatalf("cases after first pass = %v, want [1 2 3 4]", cases)
	}
	state := repo.getState("site")
	if state.CursorID == nil || *state.CursorID != 4 {
		t.Fatalf("cursor after first pass = %+v, want id 4", state.DiscoveryProgress)
	}
	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("second pass: %v", err)
	}
	if cases := repo.caseIDs(); len(cases) != 5 {
		t.Fatalf("cases after second pass = %v, want [1 2 3 4 5]", cases)
	}
	found := false
	for _, call := range reader.createdCallsCopy() {
		if call.after != nil && call.after.ID == 4 {
			found = true
		}
	}
	if !found {
		t.Fatal("second pass did not continue from saved cursor")
	}
}

func TestDiscoveryRunStops(t *testing.T) {
	t.Run("canceled before start", func(t *testing.T) {
		clock := &discoveryClock{now: discoveryBaseTime}
		reader := newFakeSiteDiscoveryReader()
		repo := newFakeDiscoveryRepo(clock.Now)
		svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), discoveryTestOptions("worker"))
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		svc.Run(ctx)
		if got := repo.acquireCount(); got != 0 {
			t.Fatalf("acquire calls = %d, want 0", got)
		}
		if got := reader.totalReads(); got != 0 {
			t.Fatalf("SITE reads = %d, want 0", got)
		}
	})

	t.Run("canceled during pass releases lease", func(t *testing.T) {
		clock := &discoveryClock{now: discoveryBaseTime}
		reader := newFakeSiteDiscoveryReader()
		repo := newFakeDiscoveryRepo(clock.Now)
		initializedAt := discoveryBaseTime
		repo.setState("site", ports.DiscoveryState{
			SourceKey:     "site",
			InitializedAt: &initializedAt,
			DiscoveryProgress: ports.DiscoveryProgress{
				LastReconciledAt: &initializedAt,
			},
		})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		reader.onBeforeCreated = func(_ int, _ *ports.SiteCreatedCursor, _ time.Time) error {
			cancel()
			return ctx.Err()
		}
		svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), discoveryTestOptions("worker"))
		done := make(chan struct{})
		go func() {
			defer close(done)
			svc.Run(ctx)
		}()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Fatal("Run did not stop after cancellation")
		}
		if got := repo.releaseSuccessCount(); got != 1 {
			t.Fatalf("successful releases = %d, want 1", got)
		}
		if owner := repo.leaseOwnerOf("site"); owner != "" {
			t.Fatalf("lease still held by %q", owner)
		}
	})
}

func TestDiscoveryReconciliationLifecycle(t *testing.T) {
	clock := &discoveryClock{now: discoveryBaseTime}
	reader := newFakeSiteDiscoveryReader()
	oldAt := discoveryBaseTime.Add(-2 * time.Hour)
	for i := int64(1); i <= 3; i++ {
		reader.addRow(i, &oldAt)
	}
	repo := newFakeDiscoveryRepo(clock.Now)
	repo.setBaselineIDs("site", 1, 2, 3)
	cursorAt := discoveryBaseTime.Add(-10 * time.Minute)
	cursorID := int64(10)
	initializedAt := discoveryBaseTime
	repo.setState("site", ports.DiscoveryState{
		SourceKey:     "site",
		InitializedAt: &initializedAt,
		DiscoveryProgress: ports.DiscoveryProgress{
			CursorCreatedAt: &cursorAt,
			CursorID:        &cursorID,
		},
	})
	opts := discoveryTestOptions("worker")
	opts.BatchSize = 2
	opts.Overlap = time.Hour
	opts.ReconciliationInterval = 24 * time.Hour
	svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), opts)

	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("reconcile pass: %v", err)
	}
	state := repo.getState("site")
	if state.ReconcileCursorID != nil || state.ReconcileUpperID != nil {
		t.Fatalf("reconcile progress not cleared: %+v", state.DiscoveryProgress)
	}
	if state.LastReconciledAt == nil || !state.LastReconciledAt.Equal(discoveryBaseTime) {
		t.Fatalf("last reconciled at = %v, want %v", state.LastReconciledAt, discoveryBaseTime)
	}
	accepts := repo.acceptCallsCopy()
	if len(accepts) != 3 {
		t.Fatalf("accept calls = %d, want 2 pages + completion", len(accepts))
	}
	last := accepts[len(accepts)-1]
	if len(last.sites) != 0 || last.progress.ReconcileCursorID != nil || last.progress.ReconcileUpperID != nil ||
		last.progress.LastReconciledAt == nil || !last.progress.LastReconciledAt.Equal(discoveryBaseTime) {
		t.Fatalf("completion progress = %+v", last.progress)
	}
	if cases := repo.caseIDs(); len(cases) != 0 {
		t.Fatalf("baseline cases = %v, want none", cases)
	}

	baselineBefore := reader.baselineCallCount()
	idBefore := reader.idCallCount()
	clock.Advance(12 * time.Hour)
	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("pass before interval: %v", err)
	}
	if got := reader.baselineCallCount(); got != baselineBefore {
		t.Fatalf("reconciliation started before interval: baseline calls %d, want %d", got, baselineBefore)
	}
	if got := reader.idCallCount(); got != idBefore {
		t.Fatalf("reconciliation started before interval: ID calls %d, want %d", got, idBefore)
	}

	recent := clock.Now()
	upper := int64(10)
	after := int64(2)
	state = repo.getState("site")
	state.LastReconciledAt = &recent
	state.ReconcileUpperID = &upper
	state.ReconcileCursorID = &after
	repo.setState("site", state)
	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("resume reconciliation pass: %v", err)
	}
	idCalls := reader.idCallsCopy()
	if len(idCalls) != idBefore+1 {
		t.Fatalf("ID calls = %d, want %d", len(idCalls), idBefore+1)
	}
	lastIDCall := idCalls[len(idCalls)-1]
	if lastIDCall.afterID != 2 || lastIDCall.upperID != 10 {
		t.Fatalf("resumed ID page = %+v, want (2, 10]", lastIDCall)
	}
	state = repo.getState("site")
	if state.ReconcileCursorID != nil || state.ReconcileUpperID != nil {
		t.Fatalf("resumed reconcile progress not cleared: %+v", state.DiscoveryProgress)
	}
}

func TestDiscoveryMainPagePreservesReconcileProgress(t *testing.T) {
	clock := &discoveryClock{now: discoveryBaseTime}
	reader := newFakeSiteDiscoveryReader()
	newAt := discoveryBaseTime.Add(-time.Minute)
	reader.addRow(11, &newAt)
	repo := newFakeDiscoveryRepo(clock.Now)
	cursorAt := discoveryBaseTime.Add(-10 * time.Minute)
	cursorID := int64(10)
	reconcileCursor := int64(4)
	reconcileUpper := int64(20)
	initializedAt := discoveryBaseTime
	repo.setState("site", ports.DiscoveryState{
		SourceKey:     "site",
		InitializedAt: &initializedAt,
		DiscoveryProgress: ports.DiscoveryProgress{
			CursorCreatedAt:   &cursorAt,
			CursorID:          &cursorID,
			ReconcileCursorID: &reconcileCursor,
			ReconcileUpperID:  &reconcileUpper,
			LastReconciledAt:  &initializedAt,
		},
	})
	opts := discoveryTestOptions("worker")
	opts.Overlap = time.Hour
	svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), opts)

	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("RunPass: %v", err)
	}
	accepts := repo.acceptCallsCopy()
	if len(accepts) == 0 {
		t.Fatal("no accept calls")
	}
	mainProgress := accepts[0].progress
	if mainProgress.ReconcileCursorID == nil || *mainProgress.ReconcileCursorID != 4 ||
		mainProgress.ReconcileUpperID == nil || *mainProgress.ReconcileUpperID != 20 {
		t.Fatalf("main page progress lost reconcile state: %+v", mainProgress)
	}
	if mainProgress.CursorID == nil || *mainProgress.CursorID != 11 {
		t.Fatalf("main page progress cursor = %+v, want id 11", mainProgress)
	}
	if mainProgress.LastReconciledAt != nil {
		t.Fatalf("main page progress unexpectedly set last reconciled: %+v", mainProgress)
	}
}

func TestDiscoverySourceErrorStopsPass(t *testing.T) {
	cases := []struct {
		name     string
		source   error
		category string
	}{
		{"unavailable", ports.ErrSiteSourceUnavailable, "unavailable"},
		{"invalid query", ports.ErrInvalidDiscoveryQuery, "invalid_data"},
		{"timeout", context.DeadlineExceeded, "timeout"},
		{"storage", errors.New("synthetic source failure"), "storage_error"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := &discoveryClock{now: discoveryBaseTime}
			reader := newFakeSiteDiscoveryReader()
			rowAt := discoveryBaseTime.Add(-time.Minute)
			reader.addRow(1, &rowAt)
			reader.onBeforeCreated = func(int, *ports.SiteCreatedCursor, time.Time) error {
				return tc.source
			}
			repo := newFakeDiscoveryRepo(clock.Now)
			initializedAt := discoveryBaseTime
			repo.setState("site", ports.DiscoveryState{
				SourceKey:     "site",
				InitializedAt: &initializedAt,
			})
			svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), discoveryTestOptions("worker"))
			if err := svc.RunPass(context.Background()); err != nil {
				t.Fatalf("RunPass: %v", err)
			}
			if got := repo.recordErrorCopy(); len(got) != 1 || got[0] != tc.category {
				t.Fatalf("recorded categories = %v, want [%s]", got, tc.category)
			}
			if got := reader.idCallCount(); got != 0 {
				t.Fatalf("reconciliation started after source error: ID calls = %d", got)
			}
			if got := repo.releaseSuccessCount(); got != 1 {
				t.Fatalf("lease releases = %d, want 1", got)
			}
		})
	}

	t.Run("deadline exceeded records timeout", func(t *testing.T) {
		clock := &discoveryClock{now: discoveryBaseTime}
		reader := newFakeSiteDiscoveryReader()
		rowAt := discoveryBaseTime.Add(-time.Minute)
		reader.addRow(1, &rowAt)
		ctx := &expiringContext{Context: context.Background()}
		reader.onBeforeCreated = func(int, *ports.SiteCreatedCursor, time.Time) error {
			ctx.err = context.DeadlineExceeded
			return context.DeadlineExceeded
		}
		repo := newFakeDiscoveryRepo(clock.Now)
		initializedAt := discoveryBaseTime
		repo.setState("site", ports.DiscoveryState{
			SourceKey:     "site",
			InitializedAt: &initializedAt,
		})
		svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), discoveryTestOptions("worker"))
		if err := svc.RunPass(ctx); err != nil {
			t.Fatalf("RunPass: %v", err)
		}
		if got := repo.recordErrorCopy(); len(got) != 1 || got[0] != "timeout" {
			t.Fatalf("recorded categories = %v, want [timeout]", got)
		}
		if got := repo.releaseSuccessCount(); got != 1 {
			t.Fatalf("lease releases = %d, want 1", got)
		}
	})

	t.Run("canceled context records no category", func(t *testing.T) {
		clock := &discoveryClock{now: discoveryBaseTime}
		reader := newFakeSiteDiscoveryReader()
		rowAt := discoveryBaseTime.Add(-time.Minute)
		reader.addRow(1, &rowAt)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		reader.onBeforeCreated = func(int, *ports.SiteCreatedCursor, time.Time) error {
			cancel()
			return context.Canceled
		}
		repo := newFakeDiscoveryRepo(clock.Now)
		initializedAt := discoveryBaseTime
		repo.setState("site", ports.DiscoveryState{
			SourceKey:     "site",
			InitializedAt: &initializedAt,
		})
		svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), discoveryTestOptions("worker"))
		if err := svc.RunPass(ctx); err != nil {
			t.Fatalf("RunPass: %v", err)
		}
		if got := repo.recordErrorCopy(); len(got) != 0 {
			t.Fatalf("recorded categories = %v, want none", got)
		}
		if got := repo.releaseSuccessCount(); got != 1 {
			t.Fatalf("lease releases = %d, want 1", got)
		}
	})
}

func TestDiscoveryPageRowWithoutCreatedAtRecordsInvalidData(t *testing.T) {
	clock := &discoveryClock{now: discoveryBaseTime}
	reader := &nilCreatedReader{fakeSiteDiscoveryReader: newFakeSiteDiscoveryReader()}
	repo := newFakeDiscoveryRepo(clock.Now)
	initializedAt := discoveryBaseTime
	repo.setState("site", ports.DiscoveryState{
		SourceKey:     "site",
		InitializedAt: &initializedAt,
	})
	svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), discoveryTestOptions("worker"))
	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("RunPass: %v", err)
	}
	if got := repo.recordErrorCopy(); len(got) != 1 || got[0] != "invalid_data" {
		t.Fatalf("recorded categories = %v, want [invalid_data]", got)
	}
	if got := reader.idCallCount(); got != 0 {
		t.Fatalf("pass continued after invalid row: ID calls = %d", got)
	}
	if got := repo.releaseSuccessCount(); got != 1 {
		t.Fatalf("lease releases = %d, want 1", got)
	}
}

func TestDiscoveryLeaseLostDuringAcceptStopsPass(t *testing.T) {
	clock := &discoveryClock{now: discoveryBaseTime}
	reader := newFakeSiteDiscoveryReader()
	rowAt := discoveryBaseTime.Add(-time.Minute)
	reader.addRow(1, &rowAt)
	reader.onBeforeCreated = func(int, *ports.SiteCreatedCursor, time.Time) error {
		clock.Advance(2 * time.Minute)
		return nil
	}
	repo := newFakeDiscoveryRepo(clock.Now)
	initializedAt := discoveryBaseTime
	repo.setState("site", ports.DiscoveryState{
		SourceKey:     "site",
		InitializedAt: &initializedAt,
	})
	svc := newTestDiscoveryService(t, reader, repo, clock, discoveryTestLogger(), discoveryTestOptions("worker"))
	if err := svc.RunPass(context.Background()); err != nil {
		t.Fatalf("RunPass: %v", err)
	}
	if got := reader.idCallCount(); got != 0 {
		t.Fatalf("pass continued after lost lease: ID calls = %d", got)
	}
	if cases := repo.caseIDs(); len(cases) != 0 {
		t.Fatalf("cases = %v, want none", cases)
	}
}

// --- fakes ---

type expiringContext struct {
	context.Context
	err error
}

func (c *expiringContext) Err() error { return c.err }

type nilCreatedReader struct {
	*fakeSiteDiscoveryReader
}

func (r *nilCreatedReader) ReadCreatedPage(context.Context, *ports.SiteCreatedCursor, time.Time, int) ([]ports.DiscoveredSite, error) {
	return []ports.DiscoveredSite{{SiteID: 1}}, nil
}

type discoveryClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *discoveryClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *discoveryClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

type fakeSiteRow struct {
	id        int64
	createdAt *time.Time
}

type fakeCreatedCall struct {
	after *ports.SiteCreatedCursor
	upper time.Time
	limit int
}

type fakeIDCall struct {
	afterID int64
	upperID int64
	limit   int
}

type fakeSiteDiscoveryReader struct {
	mu            sync.Mutex
	rows          []fakeSiteRow
	idRows        *[]fakeSiteRow
	baselineCalls []int
	createdCalls  []fakeCreatedCall
	idCalls       []fakeIDCall

	onBeforeBaseline func(call, maxStoredIDs int) error
	onBeforeCreated  func(call int, after *ports.SiteCreatedCursor, upper time.Time) error
	onBeforeID       func(call int, afterID, upperID int64) error
}

func newFakeSiteDiscoveryReader() *fakeSiteDiscoveryReader {
	return &fakeSiteDiscoveryReader{}
}

func (r *fakeSiteDiscoveryReader) addRow(id int64, createdAt *time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rows = append(r.rows, fakeSiteRow{id: id, createdAt: cloneTime(createdAt)})
}

func (r *fakeSiteDiscoveryReader) setIDRows(rows *[]fakeSiteRow) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.idRows = rows
}

func (r *fakeSiteDiscoveryReader) ReadBaselineSnapshot(ctx context.Context, maxStoredIDs int) (ports.SiteBaselineSnapshot, error) {
	if err := ctx.Err(); err != nil {
		return ports.SiteBaselineSnapshot{}, err
	}
	if maxStoredIDs < 0 {
		return ports.SiteBaselineSnapshot{}, ports.ErrInvalidDiscoveryQuery
	}
	r.mu.Lock()
	call := len(r.baselineCalls) + 1
	r.baselineCalls = append(r.baselineCalls, maxStoredIDs)
	hook := r.onBeforeBaseline
	r.mu.Unlock()
	if hook != nil {
		if err := hook(call, maxStoredIDs); err != nil {
			return ports.SiteBaselineSnapshot{}, err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	snapshot := ports.SiteBaselineSnapshot{RowCount: int64(len(r.rows))}
	for _, row := range r.rows {
		if snapshot.MaxID == nil || row.id > *snapshot.MaxID {
			id := row.id
			snapshot.MaxID = &id
		}
		if row.createdAt != nil && (snapshot.MaxCreatedAt == nil || row.createdAt.After(*snapshot.MaxCreatedAt)) {
			snapshot.MaxCreatedAt = cloneTime(row.createdAt)
		}
	}
	snapshot.IDsComplete = snapshot.RowCount <= int64(maxStoredIDs)
	if snapshot.IDsComplete && snapshot.RowCount > 0 {
		ids := make([]int64, 0, len(r.rows))
		for _, row := range r.rows {
			ids = append(ids, row.id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		snapshot.IDs = ids
	}
	return snapshot, nil
}

func (r *fakeSiteDiscoveryReader) ReadCreatedPage(ctx context.Context, after *ports.SiteCreatedCursor, upper time.Time, limit int) ([]ports.DiscoveredSite, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit < 1 || limit > ports.MaxDiscoveryPageSize {
		return nil, ports.ErrInvalidDiscoveryQuery
	}
	r.mu.Lock()
	call := len(r.createdCalls) + 1
	r.createdCalls = append(r.createdCalls, fakeCreatedCall{after: cloneCursor(after), upper: upper, limit: limit})
	hook := r.onBeforeCreated
	r.mu.Unlock()
	if hook != nil {
		if err := hook(call, cloneCursor(after), upper); err != nil {
			return nil, err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var page []ports.DiscoveredSite
	for _, row := range r.rows {
		if row.createdAt == nil || row.createdAt.After(upper) {
			continue
		}
		if after != nil {
			if row.createdAt.Before(after.CreatedAt) {
				continue
			}
			if row.createdAt.Equal(after.CreatedAt) && row.id <= after.ID {
				continue
			}
		}
		page = append(page, ports.DiscoveredSite{SiteID: row.id, CreatedAt: cloneTime(row.createdAt)})
	}
	sort.Slice(page, func(i, j int) bool {
		if page[i].CreatedAt.Equal(*page[j].CreatedAt) {
			return page[i].SiteID < page[j].SiteID
		}
		return page[i].CreatedAt.Before(*page[j].CreatedAt)
	})
	if len(page) > limit {
		page = page[:limit]
	}
	return page, nil
}

func (r *fakeSiteDiscoveryReader) ReadIDPage(ctx context.Context, afterID, upperID int64, limit int) ([]ports.DiscoveredSite, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if limit < 1 || limit > ports.MaxDiscoveryPageSize {
		return nil, ports.ErrInvalidDiscoveryQuery
	}
	if afterID > upperID {
		return nil, ports.ErrInvalidDiscoveryQuery
	}
	r.mu.Lock()
	call := len(r.idCalls) + 1
	r.idCalls = append(r.idCalls, fakeIDCall{afterID: afterID, upperID: upperID, limit: limit})
	hook := r.onBeforeID
	r.mu.Unlock()
	if hook != nil {
		if err := hook(call, afterID, upperID); err != nil {
			return nil, err
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	source := r.rows
	if r.idRows != nil {
		source = *r.idRows
	}
	var page []ports.DiscoveredSite
	for _, row := range source {
		if row.id > afterID && row.id <= upperID {
			page = append(page, ports.DiscoveredSite{SiteID: row.id, CreatedAt: cloneTime(row.createdAt)})
		}
	}
	sort.Slice(page, func(i, j int) bool { return page[i].SiteID < page[j].SiteID })
	if len(page) > limit {
		page = page[:limit]
	}
	return page, nil
}

func (r *fakeSiteDiscoveryReader) baselineCallCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.baselineCalls)
}

func (r *fakeSiteDiscoveryReader) createdCallCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.createdCalls)
}

func (r *fakeSiteDiscoveryReader) idCallCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.idCalls)
}

func (r *fakeSiteDiscoveryReader) totalReads() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.baselineCalls) + len(r.createdCalls) + len(r.idCalls)
}

func (r *fakeSiteDiscoveryReader) createdCallsCopy() []fakeCreatedCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := make([]fakeCreatedCall, len(r.createdCalls))
	for i, call := range r.createdCalls {
		result[i] = fakeCreatedCall{after: cloneCursor(call.after), upper: call.upper, limit: call.limit}
	}
	return result
}

func (r *fakeSiteDiscoveryReader) idCallsCopy() []fakeIDCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]fakeIDCall(nil), r.idCalls...)
}

type fakeAcceptCall struct {
	sites    []ports.DiscoveredSite
	progress ports.DiscoveryProgress
}

type fakeDiscoveryRepo struct {
	mu           sync.Mutex
	now          func() time.Time
	states       map[string]ports.DiscoveryState
	leaseOwner   map[string]string
	leaseUntil   map[string]time.Time
	generation   map[string]int64
	baselineIDs  map[string]map[int64]bool
	linked       map[int64]bool
	cases        map[int64]bool
	acquireCalls int
	readCalls    int
	initCalls    []ports.Baseline
	acceptCalls  []fakeAcceptCall
	acceptTries  int
	releaseTries int
	releaseOK    int
	recordErrors []string

	failAcceptBefore     func(call int) error
	failAcceptAfterCases func(call int) error
}

func newFakeDiscoveryRepo(now func() time.Time) *fakeDiscoveryRepo {
	return &fakeDiscoveryRepo{
		now:         now,
		states:      map[string]ports.DiscoveryState{},
		leaseOwner:  map[string]string{},
		leaseUntil:  map[string]time.Time{},
		generation:  map[string]int64{},
		baselineIDs: map[string]map[int64]bool{},
		linked:      map[int64]bool{},
		cases:       map[int64]bool{},
	}
}

func (r *fakeDiscoveryRepo) AcquireDiscovery(ctx context.Context, key, owner string, duration time.Duration) (ports.Lease, error) {
	if err := ctx.Err(); err != nil {
		return ports.Lease{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.acquireCalls++
	if _, ok := r.states[key]; !ok {
		r.states[key] = ports.DiscoveryState{SourceKey: key}
	}
	now := r.now()
	if r.leaseOwner[key] != "" && r.leaseUntil[key].After(now) {
		return ports.Lease{}, ports.ErrLeaseLost
	}
	r.generation[key]++
	r.leaseOwner[key] = owner
	r.leaseUntil[key] = now.Add(duration)
	return ports.Lease{Owner: owner, Generation: r.generation[key]}, nil
}

func (r *fakeDiscoveryRepo) ReadDiscovery(ctx context.Context, key string) (ports.DiscoveryState, error) {
	if err := ctx.Err(); err != nil {
		return ports.DiscoveryState{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.readCalls++
	state, ok := r.states[key]
	if !ok {
		return ports.DiscoveryState{}, ports.ErrDiscoveryStateMissing
	}
	return cloneDiscoveryState(state), nil
}

func (r *fakeDiscoveryRepo) InitializeDiscovery(ctx context.Context, key string, lease ports.Lease, baseline ports.Baseline) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.leaseValidLocked(key, lease) {
		return ports.ErrLeaseLost
	}
	state, ok := r.states[key]
	if !ok || state.InitializedAt != nil {
		return ports.ErrLeaseLost
	}
	r.initCalls = append(r.initCalls, cloneBaseline(baseline))
	initializedAt := r.now()
	state.InitialBoundaryAt = cloneTime(&baseline.BoundaryAt)
	state.InitialMaxID = cloneInt64(baseline.MaxID)
	state.InitialMaxCreatedAt = cloneTime(baseline.MaxCreatedAt)
	state.CursorCreatedAt = cloneTime(baseline.MaxCreatedAt)
	state.CursorID = cloneInt64(baseline.CursorID)
	state.InitializedAt = &initializedAt
	r.states[key] = state
	if r.baselineIDs[key] == nil {
		r.baselineIDs[key] = map[int64]bool{}
	}
	for _, id := range baseline.IDs {
		r.baselineIDs[key][id] = true
	}
	return nil
}

func (r *fakeDiscoveryRepo) AcceptPage(ctx context.Context, key string, lease ports.Lease, sites []ports.DiscoveredSite, progress ports.DiscoveryProgress) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.leaseValidLocked(key, lease) {
		return ports.ErrLeaseLost
	}
	state, ok := r.states[key]
	if !ok || state.InitializedAt == nil {
		return ports.ErrLeaseLost
	}
	r.acceptTries++
	call := r.acceptTries
	if r.failAcceptBefore != nil {
		if err := r.failAcceptBefore(call); err != nil {
			return err
		}
	}
	r.applySitesLocked(key, sites)
	if r.failAcceptAfterCases != nil {
		if err := r.failAcceptAfterCases(call); err != nil {
			return err
		}
	}
	r.applyProgressLocked(&state, progress)
	r.states[key] = state
	r.acceptCalls = append(r.acceptCalls, fakeAcceptCall{sites: cloneSites(sites), progress: cloneProgress(progress)})
	return nil
}

func (r *fakeDiscoveryRepo) SetAutoWritePaused(context.Context, string, bool) error {
	return nil
}

func (r *fakeDiscoveryRepo) ReleaseDiscovery(ctx context.Context, key string, lease ports.Lease) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.releaseTries++
	if !r.leaseValidLocked(key, lease) {
		return ports.ErrLeaseLost
	}
	r.leaseOwner[key] = ""
	r.leaseUntil[key] = time.Time{}
	r.releaseOK++
	return nil
}

func (r *fakeDiscoveryRepo) RecordDiscoveryError(ctx context.Context, key string, lease ports.Lease, category string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.leaseValidLocked(key, lease) {
		return ports.ErrLeaseLost
	}
	state := r.states[key]
	value := category
	state.LastErrorCategory = &value
	r.states[key] = state
	r.recordErrors = append(r.recordErrors, category)
	return nil
}

func (r *fakeDiscoveryRepo) leaseValidLocked(key string, lease ports.Lease) bool {
	return r.leaseOwner[key] == lease.Owner &&
		r.generation[key] == lease.Generation &&
		r.leaseUntil[key].After(r.now())
}

func (r *fakeDiscoveryRepo) applySitesLocked(key string, sites []ports.DiscoveredSite) {
	for _, site := range sites {
		if r.baselineIDs[key][site.SiteID] || r.linked[site.SiteID] || r.cases[site.SiteID] {
			continue
		}
		r.cases[site.SiteID] = true
	}
}

func (r *fakeDiscoveryRepo) applyProgressLocked(state *ports.DiscoveryState, progress ports.DiscoveryProgress) {
	if progress.CursorCreatedAt != nil && progress.CursorID != nil {
		if state.CursorCreatedAt == nil || state.CursorID == nil ||
			progress.CursorCreatedAt.After(*state.CursorCreatedAt) ||
			(progress.CursorCreatedAt.Equal(*state.CursorCreatedAt) && *progress.CursorID > *state.CursorID) {
			state.CursorCreatedAt = cloneTime(progress.CursorCreatedAt)
			state.CursorID = cloneInt64(progress.CursorID)
		}
	}
	state.ReconcileCursorID = cloneInt64(progress.ReconcileCursorID)
	state.ReconcileUpperID = cloneInt64(progress.ReconcileUpperID)
	if progress.LastReconciledAt != nil {
		state.LastReconciledAt = cloneTime(progress.LastReconciledAt)
	}
	successAt := r.now()
	state.LastSuccessAt = &successAt
	state.LastErrorCategory = nil
}

func (r *fakeDiscoveryRepo) setState(key string, state ports.DiscoveryState) {
	r.mu.Lock()
	defer r.mu.Unlock()
	state.SourceKey = key
	r.states[key] = cloneDiscoveryState(state)
}

func (r *fakeDiscoveryRepo) getState(key string) ports.DiscoveryState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneDiscoveryState(r.states[key])
}

func (r *fakeDiscoveryRepo) setBaselineIDs(key string, ids ...int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.baselineIDs[key] == nil {
		r.baselineIDs[key] = map[int64]bool{}
	}
	for _, id := range ids {
		r.baselineIDs[key][id] = true
	}
}

func (r *fakeDiscoveryRepo) caseIDs() []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	ids := make([]int64, 0, len(r.cases))
	for id := range r.cases {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

func (r *fakeDiscoveryRepo) initCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.initCalls)
}

func (r *fakeDiscoveryRepo) initCallsCopy() []ports.Baseline {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := make([]ports.Baseline, len(r.initCalls))
	for i, baseline := range r.initCalls {
		result[i] = cloneBaseline(baseline)
	}
	return result
}

func (r *fakeDiscoveryRepo) acceptCallsCopy() []fakeAcceptCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := make([]fakeAcceptCall, len(r.acceptCalls))
	for i, call := range r.acceptCalls {
		result[i] = fakeAcceptCall{sites: cloneSites(call.sites), progress: cloneProgress(call.progress)}
	}
	return result
}

func (r *fakeDiscoveryRepo) recordErrorCopy() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.recordErrors...)
}

func (r *fakeDiscoveryRepo) acquireCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.acquireCalls
}

func (r *fakeDiscoveryRepo) releaseSuccessCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.releaseOK
}

func (r *fakeDiscoveryRepo) leaseOwnerOf(key string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.leaseOwner[key]
}

func cloneDiscoveryState(state ports.DiscoveryState) ports.DiscoveryState {
	state.InitialBoundaryAt = cloneTime(state.InitialBoundaryAt)
	state.InitialMaxID = cloneInt64(state.InitialMaxID)
	state.InitialMaxCreatedAt = cloneTime(state.InitialMaxCreatedAt)
	state.DiscoveryProgress = cloneProgress(state.DiscoveryProgress)
	state.InitializedAt = cloneTime(state.InitializedAt)
	state.LastSuccessAt = cloneTime(state.LastSuccessAt)
	if state.LastErrorCategory != nil {
		copied := *state.LastErrorCategory
		state.LastErrorCategory = &copied
	}
	return state
}

func cloneProgress(progress ports.DiscoveryProgress) ports.DiscoveryProgress {
	return ports.DiscoveryProgress{
		CursorCreatedAt:   cloneTime(progress.CursorCreatedAt),
		CursorID:          cloneInt64(progress.CursorID),
		ReconcileCursorID: cloneInt64(progress.ReconcileCursorID),
		ReconcileUpperID:  cloneInt64(progress.ReconcileUpperID),
		LastReconciledAt:  cloneTime(progress.LastReconciledAt),
	}
}

func cloneBaseline(baseline ports.Baseline) ports.Baseline {
	baseline.MaxID = cloneInt64(baseline.MaxID)
	baseline.MaxCreatedAt = cloneTime(baseline.MaxCreatedAt)
	if baseline.IDs != nil {
		baseline.IDs = append([]int64(nil), baseline.IDs...)
	}
	baseline.CursorID = cloneInt64(baseline.CursorID)
	return baseline
}

func cloneCursor(cursor *ports.SiteCreatedCursor) *ports.SiteCreatedCursor {
	if cursor == nil {
		return nil
	}
	return &ports.SiteCreatedCursor{CreatedAt: cursor.CreatedAt, ID: cursor.ID}
}

func cloneSites(sites []ports.DiscoveredSite) []ports.DiscoveredSite {
	if sites == nil {
		return nil
	}
	result := make([]ports.DiscoveredSite, len(sites))
	for i, site := range sites {
		result[i] = ports.DiscoveredSite{SiteID: site.SiteID, CreatedAt: cloneTime(site.CreatedAt)}
	}
	return result
}
