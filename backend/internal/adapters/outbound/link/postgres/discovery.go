package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/437i/client-matcher/backend/internal/application/ports"
)

var _ ports.DiscoveryRepo = (*PGLinkRepo)(nil)

func requireAffected(tag pgconn.CommandTag, err error) error {
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ports.ErrLeaseLost
	}
	return nil
}
func (r *PGLinkRepo) AcquireDiscovery(ctx context.Context, key, owner string, duration time.Duration) (ports.Lease, error) {
	var l ports.Lease
	err := r.pool.QueryRow(ctx,
		"INSERT INTO site_discovery(source_key,lease_owner,lease_until,generation) VALUES ($1,$2,clock_timestamp()+$3::interval,1) ON CONFLICT(source_key) DO UPDATE SET lease_owner=EXCLUDED.lease_owner,lease_until=clock_timestamp()+$3::interval,generation=site_discovery.generation+1 WHERE site_discovery.lease_until IS NULL OR site_discovery.lease_until<=clock_timestamp() RETURNING lease_owner,generation", key, owner, pgtype.Interval{Microseconds: duration.Microseconds(), Valid: true}).Scan(&l.Owner, &l.Generation)
	if err == pgx.ErrNoRows {
		err = ports.ErrLeaseLost
	}
	return l, err
}
func (r *PGLinkRepo) ReadDiscovery(ctx context.Context, key string) (ports.DiscoveryState, error) {
	var s ports.DiscoveryState
	err := r.pool.QueryRow(ctx, "SELECT source_key,initial_boundary_at,initial_max_id,initial_max_created_at,cursor_created_at,cursor_id,reconcile_cursor_id,reconcile_upper_id,initialized_at,last_success_at,last_reconciled_at,auto_write_paused,last_error_category FROM site_discovery WHERE source_key=$1", key).Scan(&s.SourceKey, &s.InitialBoundaryAt, &s.InitialMaxID, &s.InitialMaxCreatedAt, &s.CursorCreatedAt, &s.CursorID, &s.ReconcileCursorID, &s.ReconcileUpperID, &s.InitializedAt, &s.LastSuccessAt, &s.LastReconciledAt, &s.AutoWritePaused, &s.LastErrorCategory)
	if errors.Is(err, pgx.ErrNoRows) {
		return ports.DiscoveryState{}, ports.ErrDiscoveryStateMissing
	}
	return s, err
}
func (r *PGLinkRepo) InitializeDiscovery(ctx context.Context, key string, l ports.Lease, b ports.Baseline) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if err := requireAffected(tx.Exec(ctx, "UPDATE site_discovery SET initial_boundary_at=$4,initial_max_id=$5,initial_max_created_at=$6,cursor_created_at=$6,cursor_id=$7,initialized_at=clock_timestamp() WHERE source_key=$1 AND lease_owner=$2 AND generation=$3 AND lease_until>clock_timestamp() AND initialized_at IS NULL", key, l.Owner, l.Generation, b.BoundaryAt, b.MaxID, b.MaxCreatedAt, b.CursorID)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO site_discovery_baseline_ids(source_key,site_id) SELECT $1,unnest($2::bigint[]) ON CONFLICT DO NOTHING", key, b.IDs)
		return err
	})
}
func (r *PGLinkRepo) AcceptPage(ctx context.Context, key string, l ports.Lease, sites []ports.DiscoveredSite, p ports.DiscoveryProgress) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var valid bool
		if err := tx.QueryRow(ctx, "SELECT COALESCE(initialized_at IS NOT NULL AND lease_owner=$2 AND generation=$3 AND lease_until>clock_timestamp(),false) FROM site_discovery WHERE source_key=$1 FOR UPDATE", key, l.Owner, l.Generation).Scan(&valid); err != nil {
			return err
		}
		if !valid {
			return ports.ErrLeaseLost
		}
		for _, s := range sites {
			if err := lockSite(ctx, tx, s.SiteID); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "WITH inserted AS (INSERT INTO matching_cases(site_id,source_created_at,state) SELECT $2,$3,'pending' WHERE NOT EXISTS(SELECT 1 FROM site_discovery_baseline_ids WHERE source_key=$1 AND site_id=$2) AND NOT EXISTS(SELECT 1 FROM client_links WHERE site_id=$2) ON CONFLICT(site_id) DO NOTHING RETURNING site_id) INSERT INTO matching_events(event_type,actor_type,site_id) SELECT 'discovered','system',site_id FROM inserted", key, s.SiteID, s.CreatedAt)
			if err != nil {
				return err
			}
		}
		return requireAffected(tx.Exec(ctx, "UPDATE site_discovery SET cursor_created_at=CASE WHEN cursor_created_at IS NULL OR (cursor_created_at,cursor_id)<($4,$5) THEN COALESCE($4,cursor_created_at) ELSE cursor_created_at END,cursor_id=CASE WHEN cursor_created_at IS NULL OR (cursor_created_at,cursor_id)<($4,$5) THEN COALESCE($5,cursor_id) ELSE cursor_id END,reconcile_cursor_id=$6,reconcile_upper_id=$7,last_reconciled_at=COALESCE($8,last_reconciled_at),last_success_at=clock_timestamp(),last_error_category=NULL WHERE source_key=$1 AND lease_owner=$2 AND generation=$3 AND lease_until>clock_timestamp()", key, l.Owner, l.Generation, p.CursorCreatedAt, p.CursorID, p.ReconcileCursorID, p.ReconcileUpperID, p.LastReconciledAt))
	})
}
func (r *PGLinkRepo) SetAutoWritePaused(ctx context.Context, key string, paused bool) error {
	_, err := r.pool.Exec(ctx, "WITH changed AS (INSERT INTO site_discovery(source_key,auto_write_paused) VALUES ($1,$2) ON CONFLICT(source_key) DO UPDATE SET auto_write_paused=$2 WHERE site_discovery.auto_write_paused IS DISTINCT FROM $2 RETURNING auto_write_paused) INSERT INTO matching_events(event_type,actor_type) SELECT CASE WHEN auto_write_paused THEN 'auto_paused' ELSE 'auto_resumed' END,'system' FROM changed", key, paused)
	return err
}
func (r *PGLinkRepo) ReleaseDiscovery(ctx context.Context, key string, l ports.Lease) error {
	return requireAffected(r.pool.Exec(ctx, "UPDATE site_discovery SET lease_owner=NULL,lease_until=NULL WHERE source_key=$1 AND lease_owner=$2 AND generation=$3 AND lease_until>clock_timestamp()", key, l.Owner, l.Generation))
}

func (r *PGLinkRepo) RecordDiscoveryError(ctx context.Context, key string, l ports.Lease, category string) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if err := requireAffected(tx.Exec(ctx, "UPDATE site_discovery SET last_error_category=$4 WHERE source_key=$1 AND lease_owner=$2 AND generation=$3 AND lease_until>clock_timestamp()", key, l.Owner, l.Generation, category)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO matching_events(event_type,actor_type,reason_code) VALUES ('source_error','system',$1)", category)
		return err
	})
}
