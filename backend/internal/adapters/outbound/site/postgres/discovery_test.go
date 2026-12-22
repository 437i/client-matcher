package postgres

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/jackc/pgx/v5"
)

func TestDiscoveryValidatesBeforeIO(t *testing.T) {
	// A nil pool makes any unexpected access fail the test.
	repo := &SiteDiscoveryRepo{}
	for _, limit := range []int{-1, 0, ports.MaxDiscoveryPageSize + 1} {
		page, err := repo.ReadCreatedPage(t.Context(), nil, time.Time{}, limit)
		if page != nil || !errors.Is(err, ports.ErrInvalidDiscoveryQuery) {
			t.Fatalf("created limit %d: %v, %v", limit, page, err)
		}
		page, err = repo.ReadIDPage(t.Context(), -2, -1, limit)
		if page != nil || !errors.Is(err, ports.ErrInvalidDiscoveryQuery) {
			t.Fatalf("ID limit %d: %v, %v", limit, page, err)
		}
	}
	page, err := repo.ReadIDPage(t.Context(), -1, -2, 1)
	if page != nil || !errors.Is(err, ports.ErrInvalidDiscoveryQuery) {
		t.Fatalf("inverted ID bounds: %v, %v", page, err)
	}
	snapshot, err := repo.ReadBaselineSnapshot(t.Context(), -1)
	if !isZeroSnapshot(snapshot) || !errors.Is(err, ports.ErrInvalidDiscoveryQuery) {
		t.Fatalf("negative baseline limit: %+v, %v", snapshot, err)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, stop := context.WithDeadline(t.Context(), time.Time{})
	defer stop()
	for _, ctx := range []context.Context{canceled, expired} {
		page, err := repo.ReadCreatedPage(ctx, nil, time.Time{}, 0)
		if page != nil || !errors.Is(err, ctx.Err()) {
			t.Fatalf("created context priority: %v, %v", page, err)
		}
		page, err = repo.ReadIDPage(ctx, -1, -2, 0)
		if page != nil || !errors.Is(err, ctx.Err()) {
			t.Fatalf("ID context priority: %v, %v", page, err)
		}
		snapshot, err = repo.ReadBaselineSnapshot(ctx, -1)
		if !isZeroSnapshot(snapshot) || !errors.Is(err, ctx.Err()) {
			t.Fatalf("baseline context priority: %+v, %v", snapshot, err)
		}
	}
}

func isZeroSnapshot(snapshot ports.SiteBaselineSnapshot) bool {
	return snapshot.RowCount == 0 && snapshot.MaxID == nil && snapshot.MaxCreatedAt == nil && snapshot.IDs == nil && !snapshot.IDsComplete
}

type discoveryQueryPool struct {
	siteDiscoveryPool
	rows pgx.Rows
}

func (p discoveryQueryPool) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return p.rows, nil
}

type discoveryErrorRows struct {
	pgx.Rows
	scanned bool
	closed  bool
	err     error
	cancel  context.CancelFunc
}

func (r *discoveryErrorRows) Close()     { r.closed = true }
func (r *discoveryErrorRows) Err() error { return r.err }
func (r *discoveryErrorRows) Next() bool { return !r.scanned }
func (r *discoveryErrorRows) Scan(dest ...any) error {
	*dest[0].(*int64) = 1
	r.scanned = true
	if r.cancel != nil {
		r.cancel()
	}
	return nil
}

func TestDiscoveryDiscardsPartialPage(t *testing.T) {
	cause := errors.New("rows interrupted")
	for _, tc := range []struct {
		name   string
		cancel bool
		want   error
	}{
		{"rows error", false, ports.ErrSiteSourceUnavailable},
		{"context takes priority", true, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			rows := &discoveryErrorRows{err: cause}
			if tc.cancel {
				rows.cancel = cancel
			}
			repo := &SiteDiscoveryRepo{pool: discoveryQueryPool{rows: rows}}
			page, err := repo.ReadIDPage(ctx, 0, 1, 1)
			if page != nil || !errors.Is(err, tc.want) || !rows.scanned || !rows.closed {
				t.Fatalf("interrupted page: %v, %v, scanned=%t, closed=%t", page, err, rows.scanned, rows.closed)
			}
			if !tc.cancel && !errors.Is(err, cause) || tc.cancel && errors.Is(err, ports.ErrSiteSourceUnavailable) {
				t.Fatalf("unexpected error classification: %v", err)
			}
		})
	}
}
