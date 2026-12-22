package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
)

// DiscoveryMaxPagesPerPass ограничивает число страниц одной фазы прохода,
// чтобы массовая вставка не делала проход бесконечным.
const DiscoveryMaxPagesPerPass = 20

const (
	discoveryCategoryUnavailable = "unavailable"
	discoveryCategoryInvalidData = "invalid_data"
	discoveryCategoryTimeout     = "timeout"
	discoveryCategoryStorage     = "storage_error"
)

type DiscoveryOptions struct {
	SourceKey              string
	Owner                  string
	BatchSize              int
	MaxBaselineIDs         int
	MaxPagesPerPass        int // 0 → DiscoveryMaxPagesPerPass
	Interval               time.Duration
	Overlap                time.Duration
	ReconciliationInterval time.Duration
	Lease                  time.Duration
	Timeout                time.Duration
}

type DiscoveryService struct {
	reader ports.SiteDiscoveryReader
	repo   ports.DiscoveryRepo
	clock  ports.Clock
	logger *slog.Logger
	opts   DiscoveryOptions
}

func NewDiscoveryService(reader ports.SiteDiscoveryReader, repo ports.DiscoveryRepo, clock ports.Clock, logger *slog.Logger, opts DiscoveryOptions) (*DiscoveryService, error) {
	if reader == nil {
		return nil, fmt.Errorf("discovery reader is required")
	}
	if repo == nil {
		return nil, fmt.Errorf("discovery repository is required")
	}
	if clock == nil {
		return nil, fmt.Errorf("discovery clock is required")
	}
	if strings.TrimSpace(opts.SourceKey) == "" {
		return nil, fmt.Errorf("discovery source key is required")
	}
	if strings.TrimSpace(opts.Owner) == "" {
		return nil, fmt.Errorf("discovery owner is required")
	}
	if opts.BatchSize < 1 || opts.BatchSize > ports.MaxDiscoveryPageSize {
		return nil, fmt.Errorf("discovery batch size must be between 1 and %d", ports.MaxDiscoveryPageSize)
	}
	if opts.MaxBaselineIDs <= 0 {
		return nil, fmt.Errorf("discovery max baseline IDs must be positive")
	}
	if opts.MaxPagesPerPass < 0 {
		return nil, fmt.Errorf("discovery max pages per pass must not be negative")
	}
	if opts.MaxPagesPerPass == 0 {
		opts.MaxPagesPerPass = DiscoveryMaxPagesPerPass
	}
	if opts.Interval <= 0 {
		return nil, fmt.Errorf("discovery interval must be positive")
	}
	if opts.Overlap <= 0 {
		return nil, fmt.Errorf("discovery overlap must be positive")
	}
	if opts.ReconciliationInterval <= 0 {
		return nil, fmt.Errorf("discovery reconciliation interval must be positive")
	}
	if opts.Lease <= 0 {
		return nil, fmt.Errorf("discovery lease must be positive")
	}
	if opts.Timeout <= 0 {
		return nil, fmt.Errorf("discovery timeout must be positive")
	}
	if opts.Lease <= opts.Timeout {
		return nil, fmt.Errorf("discovery lease must exceed timeout")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &DiscoveryService{
		reader: reader,
		repo:   repo,
		clock:  clock,
		logger: logger,
		opts:   opts,
	}, nil
}

// Run блокируется до отмены ctx. Ошибки проходов логирует фиксированными полями и продолжает цикл.
func (s *DiscoveryService) Run(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		passCtx, cancel := context.WithTimeout(ctx, s.opts.Timeout)
		err := s.RunPass(passCtx)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.logger.Warn("discovery pass failed", "category", discoveryErrorCategory(err))
		}
		if ctx.Err() != nil {
			return
		}
		timer := time.NewTimer(s.opts.Interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

// RunPass выполняет один проход: lease → baseline (если нужно) → основная страница → перекрытие → сверка → release.
func (s *DiscoveryService) RunPass(ctx context.Context) error {
	lease, err := s.repo.AcquireDiscovery(ctx, s.opts.SourceKey, s.opts.Owner, s.opts.Lease)
	if err != nil {
		if errors.Is(err, ports.ErrLeaseLost) {
			return nil
		}
		return err
	}
	defer s.releaseLease(ctx, lease)

	state, err := s.repo.ReadDiscovery(ctx, s.opts.SourceKey)
	if err != nil && !errors.Is(err, ports.ErrDiscoveryStateMissing) {
		return err
	}
	if errors.Is(err, ports.ErrDiscoveryStateMissing) {
		state = ports.DiscoveryState{}
	}

	if state.InitializedAt == nil {
		snapshot, err := s.reader.ReadBaselineSnapshot(ctx, s.opts.MaxBaselineIDs)
		if err != nil {
			return s.recordSourceError(ctx, lease, err)
		}
		if !snapshot.IDsComplete {
			s.logger.Warn("discovery baseline exceeds limit", "row_count", snapshot.RowCount)
			return nil
		}
		// CursorID = MaxID допустим: при IDsComplete все строки с created_at <= MaxCreatedAt
		// уже входят в baseline-множество, поэтому начало чтения после MaxID не теряет данные.
		baseline := ports.Baseline{
			BoundaryAt:   s.clock.Now(),
			MaxID:        snapshot.MaxID,
			MaxCreatedAt: snapshot.MaxCreatedAt,
			IDs:          snapshot.IDs,
			CursorID:     snapshot.MaxID,
		}
		if err := s.repo.InitializeDiscovery(ctx, s.opts.SourceKey, lease, baseline); err != nil {
			if errors.Is(err, ports.ErrLeaseLost) {
				return nil
			}
			return err
		}
		initializedAt := baseline.BoundaryAt
		state.InitializedAt = &initializedAt
		state.CursorCreatedAt = cloneTime(snapshot.MaxCreatedAt)
		state.CursorID = cloneInt64(snapshot.MaxID)
	}

	passNow := s.clock.Now()

	if stop, err := s.runMainPages(ctx, lease, &state, passNow); err != nil {
		return err
	} else if stop {
		return nil
	}
	if stop, err := s.runOverlapPages(ctx, lease, &state, passNow); err != nil {
		return err
	} else if stop {
		return nil
	}
	return s.reconcile(ctx, lease, &state, passNow)
}

func (s *DiscoveryService) runMainPages(ctx context.Context, lease ports.Lease, state *ports.DiscoveryState, passNow time.Time) (bool, error) {
	for page := 0; page < s.opts.MaxPagesPerPass; page++ {
		var after *ports.SiteCreatedCursor
		if state.CursorCreatedAt != nil && state.CursorID != nil {
			after = &ports.SiteCreatedCursor{CreatedAt: *state.CursorCreatedAt, ID: *state.CursorID}
		}
		rows, err := s.reader.ReadCreatedPage(ctx, after, passNow, s.opts.BatchSize)
		if err != nil {
			return true, s.recordSourceError(ctx, lease, err)
		}
		if len(rows) == 0 {
			return false, nil
		}
		lastCreatedAt, lastID, ok := pageTail(rows)
		if !ok {
			return true, s.recordSourceError(ctx, lease, fmt.Errorf("discovery created page row has no created_at: %w", ports.ErrInvalidDiscoveryQuery))
		}
		progress := ports.DiscoveryProgress{
			CursorCreatedAt:   &lastCreatedAt,
			CursorID:          &lastID,
			ReconcileCursorID: cloneInt64(state.ReconcileCursorID),
			ReconcileUpperID:  cloneInt64(state.ReconcileUpperID),
			LastReconciledAt:  nil,
		}
		if err := s.repo.AcceptPage(ctx, s.opts.SourceKey, lease, rows, progress); err != nil {
			if errors.Is(err, ports.ErrLeaseLost) {
				return true, nil
			}
			return true, err
		}
		state.CursorCreatedAt = &lastCreatedAt
		state.CursorID = &lastID
		if len(rows) < s.opts.BatchSize {
			return false, nil
		}
	}
	return false, nil
}

func (s *DiscoveryService) runOverlapPages(ctx context.Context, lease ports.Lease, state *ports.DiscoveryState, passNow time.Time) (bool, error) {
	if s.opts.Overlap <= 0 {
		return false, nil
	}
	after := &ports.SiteCreatedCursor{
		CreatedAt: passNow.Add(-s.opts.Overlap),
		ID:        math.MinInt64,
	}
	for page := 0; page < s.opts.MaxPagesPerPass; page++ {
		rows, err := s.reader.ReadCreatedPage(ctx, after, passNow, s.opts.BatchSize)
		if err != nil {
			return true, s.recordSourceError(ctx, lease, err)
		}
		if len(rows) == 0 {
			return false, nil
		}
		lastCreatedAt, lastID, ok := pageTail(rows)
		if !ok {
			return true, s.recordSourceError(ctx, lease, fmt.Errorf("discovery overlap page row has no created_at: %w", ports.ErrInvalidDiscoveryQuery))
		}
		// Перекрытие не откатывает монотонный курсор: в прогресс передаётся текущее значение.
		progress := ports.DiscoveryProgress{
			CursorCreatedAt:   cloneTime(state.CursorCreatedAt),
			CursorID:          cloneInt64(state.CursorID),
			ReconcileCursorID: cloneInt64(state.ReconcileCursorID),
			ReconcileUpperID:  cloneInt64(state.ReconcileUpperID),
			LastReconciledAt:  nil,
		}
		if err := s.repo.AcceptPage(ctx, s.opts.SourceKey, lease, rows, progress); err != nil {
			if errors.Is(err, ports.ErrLeaseLost) {
				return true, nil
			}
			return true, err
		}
		after = &ports.SiteCreatedCursor{CreatedAt: lastCreatedAt, ID: lastID}
		if len(rows) < s.opts.BatchSize {
			return false, nil
		}
	}
	// Полноту при исчерпании лимита гарантирует сверка по ID; перекрытие — только ускорение.
	s.logger.Warn("discovery overlap truncated", "pages", s.opts.MaxPagesPerPass)
	return false, nil
}

func (s *DiscoveryService) reconcile(ctx context.Context, lease ports.Lease, state *ports.DiscoveryState, passNow time.Time) error {
	needReconcile := state.ReconcileUpperID != nil ||
		state.LastReconciledAt == nil ||
		passNow.Sub(*state.LastReconciledAt) >= s.opts.ReconciliationInterval
	if !needReconcile {
		return nil
	}

	var upper int64
	var afterID int64
	if state.ReconcileUpperID == nil {
		// Нужны только агрегаты (MaxID): множество ID не читается. При maxStoredIDs=0
		// IDsComplete ложен, но MaxID заполнен для непустого SITE.
		snapshot, err := s.reader.ReadBaselineSnapshot(ctx, 0)
		if err != nil {
			return s.recordSourceError(ctx, lease, err)
		}
		if snapshot.MaxID == nil {
			return nil
		}
		upper = *snapshot.MaxID
	} else {
		upper = *state.ReconcileUpperID
	}
	if state.ReconcileCursorID != nil {
		afterID = *state.ReconcileCursorID
	}

	completed := false
	for page := 0; page < s.opts.MaxPagesPerPass; page++ {
		rows, err := s.reader.ReadIDPage(ctx, afterID, upper, s.opts.BatchSize)
		if err != nil {
			return s.recordSourceError(ctx, lease, err)
		}
		if len(rows) == 0 {
			completed = true
			break
		}
		lastID := rows[len(rows)-1].SiteID
		progress := ports.DiscoveryProgress{
			CursorCreatedAt:   cloneTime(state.CursorCreatedAt),
			CursorID:          cloneInt64(state.CursorID),
			ReconcileCursorID: &lastID,
			ReconcileUpperID:  &upper,
			LastReconciledAt:  nil,
		}
		if err := s.repo.AcceptPage(ctx, s.opts.SourceKey, lease, rows, progress); err != nil {
			if errors.Is(err, ports.ErrLeaseLost) {
				return nil
			}
			return err
		}
		afterID = lastID
		state.ReconcileCursorID = &lastID
		state.ReconcileUpperID = &upper
		if len(rows) < s.opts.BatchSize {
			completed = true
			break
		}
	}
	if !completed {
		return nil
	}

	reconciledAt := passNow
	progress := ports.DiscoveryProgress{
		CursorCreatedAt:   cloneTime(state.CursorCreatedAt),
		CursorID:          cloneInt64(state.CursorID),
		ReconcileCursorID: nil,
		ReconcileUpperID:  nil,
		LastReconciledAt:  &reconciledAt,
	}
	if err := s.repo.AcceptPage(ctx, s.opts.SourceKey, lease, nil, progress); err != nil {
		if errors.Is(err, ports.ErrLeaseLost) {
			return nil
		}
		return err
	}
	state.ReconcileCursorID = nil
	state.ReconcileUpperID = nil
	state.LastReconciledAt = &reconciledAt
	return nil
}

func (s *DiscoveryService) recordSourceError(ctx context.Context, lease ports.Lease, sourceErr error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil
	}
	category := discoveryErrorCategory(sourceErr)
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.repo.RecordDiscoveryError(recordCtx, s.opts.SourceKey, lease, category); err != nil {
		if errors.Is(err, ports.ErrLeaseLost) {
			return nil
		}
		return err
	}
	return nil
}

func (s *DiscoveryService) releaseLease(ctx context.Context, lease ports.Lease) {
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := s.repo.ReleaseDiscovery(releaseCtx, s.opts.SourceKey, lease); err != nil && !errors.Is(err, ports.ErrLeaseLost) {
		s.logger.Debug("discovery lease release failed", "category", discoveryErrorCategory(err))
	}
}

func discoveryErrorCategory(err error) string {
	switch {
	case errors.Is(err, ports.ErrSiteSourceUnavailable):
		return discoveryCategoryUnavailable
	case errors.Is(err, ports.ErrInvalidDiscoveryQuery):
		return discoveryCategoryInvalidData
	case errors.Is(err, context.DeadlineExceeded):
		return discoveryCategoryTimeout
	default:
		return discoveryCategoryStorage
	}
}

func pageTail(rows []ports.DiscoveredSite) (time.Time, int64, bool) {
	last := rows[len(rows)-1]
	if last.CreatedAt == nil {
		return time.Time{}, 0, false
	}
	return *last.CreatedAt, last.SiteID, true
}

func cloneTime(value *time.Time) *time.Time {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

func cloneInt64(value *int64) *int64 {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}
