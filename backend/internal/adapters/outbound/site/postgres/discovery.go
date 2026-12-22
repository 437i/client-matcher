package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/437i/client-matcher/backend/internal/application/ports"
)

type siteDiscoveryPool interface {
	siteBatchQueryer
	BeginTx(context.Context, pgx.TxOptions) (pgx.Tx, error)
}

type SiteDiscoveryRepo struct{ pool siteDiscoveryPool }

var _ ports.SiteDiscoveryReader = (*SiteDiscoveryRepo)(nil)

func NewSiteDiscoveryRepo(pool *pgxpool.Pool) *SiteDiscoveryRepo {
	return &SiteDiscoveryRepo{pool: pool}
}

func (r *SiteDiscoveryRepo) ReadBaselineSnapshot(ctx context.Context, maxStoredIDs int) (result ports.SiteBaselineSnapshot, resultErr error) {
	if err := ctx.Err(); err != nil {
		return ports.SiteBaselineSnapshot{}, err
	}
	if maxStoredIDs < 0 {
		return ports.SiteBaselineSnapshot{}, fmt.Errorf("baseline ID limit must be nonnegative: %w", ports.ErrInvalidDiscoveryQuery)
	}
	const aggregateQuery = "SELECT count(*), max(id), max(created_at) FROM public.children"
	const idsQuery = "SELECT id FROM public.children ORDER BY id"
	const operation = "read site baseline"
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return ports.SiteBaselineSnapshot{}, siteDiscoveryReadError(ctx, operation, err)
	}
	defer func() {
		// Cancellation must still let the transaction release its snapshot and connection.
		cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		rollbackErr := tx.Rollback(cleanupCtx)
		if resultErr == nil {
			resultErr = rollbackErr
		}
		if resultErr = siteDiscoveryReadError(ctx, operation, resultErr); resultErr != nil {
			result = ports.SiteBaselineSnapshot{}
		}
	}()
	var snapshot ports.SiteBaselineSnapshot
	if err := tx.QueryRow(ctx, aggregateQuery).Scan(&snapshot.RowCount, &snapshot.MaxID, &snapshot.MaxCreatedAt); err != nil {
		return ports.SiteBaselineSnapshot{}, err
	}
	snapshot.IDsComplete = snapshot.RowCount <= int64(maxStoredIDs)
	if !snapshot.IDsComplete || snapshot.RowCount == 0 {
		return snapshot, nil
	}
	rows, err := tx.Query(ctx, idsQuery)
	if err != nil {
		return ports.SiteBaselineSnapshot{}, err
	}
	snapshot.IDs, err = pgx.CollectRows(rows, pgx.RowTo[int64])
	return snapshot, err
}

const selectDiscoveryKeys = "SELECT id, created_at FROM public.children"

func (r *SiteDiscoveryRepo) ReadCreatedPage(ctx context.Context, after *ports.SiteCreatedCursor, upper time.Time, limit int) ([]ports.DiscoveredSite, error) {
	if err := validateDiscoveryPage(ctx, limit); err != nil {
		return nil, err
	}
	// Тип параметра сохраняет календарное значение timestamp without time zone и в режиме pgx Exec.
	upperTime := pgtype.Timestamp{Time: upper, Valid: true}
	if after == nil {
		const query = selectDiscoveryKeys + " WHERE created_at IS NOT NULL AND created_at <= $1 ORDER BY created_at, id LIMIT $2"
		return r.readPage(ctx, query, upperTime, limit)
	}
	const query = selectDiscoveryKeys + " WHERE created_at IS NOT NULL AND (created_at, id) > ($1, $2) AND created_at <= $3 ORDER BY created_at, id LIMIT $4"
	return r.readPage(ctx, query, pgtype.Timestamp{Time: after.CreatedAt, Valid: true}, after.ID, upperTime, limit)
}

func (r *SiteDiscoveryRepo) ReadIDPage(ctx context.Context, afterID, upperID int64, limit int) ([]ports.DiscoveredSite, error) {
	if err := validateDiscoveryPage(ctx, limit); err != nil {
		return nil, err
	}
	if afterID > upperID {
		return nil, fmt.Errorf("ID lower bound exceeds upper bound: %w", ports.ErrInvalidDiscoveryQuery)
	}
	const query = selectDiscoveryKeys + " WHERE id > $1 AND id <= $2 ORDER BY id LIMIT $3"
	return r.readPage(ctx, query, afterID, upperID, limit)
}

func (r *SiteDiscoveryRepo) readPage(ctx context.Context, query string, args ...any) ([]ports.DiscoveredSite, error) {
	const operation = "read site discovery page"
	rows, err := r.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, siteDiscoveryReadError(ctx, operation, err)
	}
	records, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (record ports.DiscoveredSite, err error) {
		err = row.Scan(&record.SiteID, &record.CreatedAt)
		return record, err
	})
	if err := siteDiscoveryReadError(ctx, operation, err); err != nil {
		return nil, err
	}
	return records, nil
}

func validateDiscoveryPage(ctx context.Context, limit int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if limit < 1 || limit > ports.MaxDiscoveryPageSize {
		return fmt.Errorf("page size outside allowed range: %w", ports.ErrInvalidDiscoveryQuery)
	}
	return nil
}

func siteDiscoveryReadError(ctx context.Context, operation string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if err != nil {
		return fmt.Errorf("%s: %w: %w", operation, ports.ErrSiteSourceUnavailable, err)
	}
	return nil
}
