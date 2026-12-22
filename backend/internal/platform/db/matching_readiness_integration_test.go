package db

import (
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMatchingReadiness(t *testing.T) {
	dsn := os.Getenv("CLIENT_MATCHER_MATCHING_READINESS_TEST_DSN")
	if dsn == "" {
		t.Skip("set CLIENT_MATCHER_MATCHING_READINESS_TEST_DSN to a disposable empty synthetic database")
	}
	ctx := t.Context()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	var empty bool
	must(admin.QueryRow(ctx, "SELECT to_regnamespace('apps') IS NULL AND NOT EXISTS(SELECT 1 FROM pg_roles WHERE rolname='matching_test_runtime')").Scan(&empty))
	if !empty {
		t.Fatal("requires unused synthetic database and role")
	}
	exec := func(q string) { t.Helper(); _, err := admin.Exec(ctx, q); must(err) }
	exec("CREATE SCHEMA apps; CREATE ROLE matching_test_runtime LOGIN; GRANT USAGE,CREATE ON SCHEMA apps TO matching_test_runtime")
	cfg, err := pgxpool.ParseConfig(dsn)
	must(err)
	cfg.ConnConfig.RuntimeParams["search_path"] = "apps"
	owner, err := pgxpool.NewWithConfig(ctx, cfg)
	must(err)
	defer owner.Close()
	must(MigrateOD(ctx, owner))
	exec("GRANT SELECT ON apps.goose_db_version TO matching_test_runtime; GRANT SELECT,INSERT,DELETE ON apps.client_links TO matching_test_runtime; GRANT SELECT,INSERT,UPDATE ON apps.site_discovery,apps.matching_cases TO matching_test_runtime; GRANT SELECT,INSERT ON apps.site_discovery_baseline_ids,apps.matching_events TO matching_test_runtime")
	cfg = cfg.Copy()
	cfg.ConnConfig.User = "matching_test_runtime"
	runtime, err := pgxpool.NewWithConfig(ctx, cfg)
	must(err)
	defer runtime.Close()
	must(MigrateOD(ctx, runtime))
	for _, tc := range []struct{ table, priv string }{{"client_links", "DELETE"}, {"site_discovery", "UPDATE"}, {"site_discovery_baseline_ids", "INSERT"}, {"matching_cases", "UPDATE"}, {"matching_events", "INSERT"}} {
		t.Run(tc.table, func(t *testing.T) {
			exec("REVOKE " + tc.priv + " ON apps." + tc.table + " FROM matching_test_runtime")
			if err := MigrateOD(ctx, runtime); !errors.Is(err, ErrODLinkStorageNotReady) {
				t.Fatalf("missing %s: %v", tc.priv, err)
			}
			exec("GRANT " + tc.priv + " ON apps." + tc.table + " TO matching_test_runtime")
		})
	}
	exec("ALTER TABLE apps.matching_cases RENAME COLUMN revision TO hidden_revision")
	if err := MigrateOD(ctx, runtime); !errors.Is(err, ErrODLinkStorageNotReady) {
		t.Fatalf("missing column: %v", err)
	}
}
