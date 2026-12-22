package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/437i/client-matcher/backend/migrations"
)

var ErrODLinkStorageNotReady = errors.New("OD link storage is not ready")

func MigrateOD(ctx context.Context, pool *pgxpool.Pool) error {
	return migrateOD(ctx, pool, migrationLockTimeout)
}

func migrateOD(ctx context.Context, pool *pgxpool.Pool, lockBudget time.Duration) error {
	var valid bool
	err := pool.QueryRow(ctx, "SELECT COALESCE(current_schema() = 'apps' AND has_schema_privilege(current_schema(), 'USAGE') AND has_schema_privilege(current_schema(), 'CREATE'), false)").Scan(&valid)
	if err != nil || !valid {
		return errors.New("OD requires the apps schema with USAGE and CREATE privileges")
	}
	sqlDB := stdlib.OpenDBFromPool(pool)
	defer sqlDB.Close()
	locker, err := lock.NewPostgresSessionLocker(lock.WithUnlockTimeout(1, 1))
	if err != nil {
		return errors.New("initialize OD migration lock failed")
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.Files,
		goose.WithTableName("apps.goose_db_version"), goose.WithSessionLocker(&migrationLocker{locker: locker, up: ctx, lockBudget: lockBudget, unlockBudget: migrationUnlockTimeout}), goose.WithLogger(goose.NopLogger()))
	if err != nil {
		return errors.New("initialize OD migrations failed")
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply OD migrations: %w", err)
	}
	// Check exact columns as well as table-level operations on the new storage.
	required := []struct{ table, columns, privileges string }{
		{"client_links", "id crm_id site_id created_at manually_confirmed confirmation_reason confirmation_codes confirmed_at assessment_rule_version decision_origin decision_rule_version", "SELECT"},
		{"client_links", "crm_id site_id manually_confirmed confirmation_reason confirmation_codes confirmed_at assessment_rule_version decision_origin decision_rule_version", "INSERT"},
		{"site_discovery", "source_key initial_boundary_at initial_max_id initial_max_created_at cursor_created_at cursor_id reconcile_cursor_id reconcile_upper_id initialized_at last_success_at last_reconciled_at lease_owner lease_until generation auto_write_paused last_error_category", "SELECT INSERT UPDATE"},
		{"site_discovery_baseline_ids", "source_key site_id", "SELECT INSERT"},
		{"matching_cases", "site_id source_created_at discovered_at state reason_code manual_only search_status search_completed_at candidate_ids candidate_count verification_status verification_checked_count eligible_count attempt_count next_attempt_at lease_owner lease_until generation revision linked_link_id linked_crm_id first_opened_at updated_at", "SELECT INSERT UPDATE"},
		{"matching_events", "id occurred_at event_type actor_type actor_ref site_id link_id crm_id previous_link_id previous_crm_id rule_version reason_code comment snapshot", "SELECT INSERT"},
	}
	for _, req := range required {
		err = pool.QueryRow(ctx, "SELECT COALESCE(bool_and(COALESCE(has_column_privilege(to_regclass($1),col,priv),false)),false) FROM unnest(string_to_array($2,' ')) col CROSS JOIN unnest(string_to_array($3,' ')) priv", "apps."+req.table, req.columns, req.privileges).Scan(&valid)
		if err != nil || !valid {
			return ErrODLinkStorageNotReady
		}
	}
	err = pool.QueryRow(ctx, "SELECT COALESCE(has_table_privilege(to_regclass('apps.client_links'),'DELETE'),false)").Scan(&valid)
	if err != nil || !valid {
		return ErrODLinkStorageNotReady
	}
	return nil
}
