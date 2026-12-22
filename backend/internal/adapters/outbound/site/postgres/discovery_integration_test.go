package postgres

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSiteDiscoveryPostgresIntegration(t *testing.T) {
	dsn := os.Getenv("CLIENT_MATCHER_SITE_TEST_DSN")
	if dsn == "" {
		t.Skip("set CLIENT_MATCHER_SITE_TEST_DSN to a disposable synthetic site database")
	}
	if appDSN := os.Getenv("CLIENT_MATCHER_TEST_DSN"); appDSN != "" && appDSN == dsn {
		t.Fatal("site and application integration tests must use separate databases")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal("connect site test database")
	}
	t.Cleanup(admin.Close)
	exec := func(t *testing.T, sql string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	var existing bool
	if err := admin.QueryRow(ctx, "SELECT to_regclass('public.children') IS NOT NULL").Scan(&existing); err != nil || existing {
		t.Fatalf("disposable database must have no public.children: exists=%t, err=%v", existing, err)
	}
	cleanupSQL := func(sql string) {
		t.Cleanup(func() {
			cleanupCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
			defer stop()
			if _, err := admin.Exec(cleanupCtx, sql); err != nil {
				t.Error(err)
			}
		})
	}
	exec(t, "CREATE TABLE public.children (id BIGINT PRIMARY KEY, title VARCHAR, birthday TIMESTAMP, created_at TIMESTAMP(6))")
	cleanupSQL("DROP TABLE public.children")
	exec(t, "CREATE ROLE discovery_site_test_reader NOLOGIN")
	cleanupSQL("DROP OWNED BY discovery_site_test_reader; DROP ROLE discovery_site_test_reader")
	// Column-level grants also catch any accidental read of title or birthday.
	exec(t, "GRANT USAGE ON SCHEMA public TO discovery_site_test_reader; GRANT SELECT (id, created_at) ON public.children TO discovery_site_test_reader")
	openReader := func(t *testing.T, zone string, mode pgx.QueryExecMode, tracer pgx.QueryTracer) *pgxpool.Pool {
		t.Helper()
		cfg, err := pgxpool.ParseConfig(dsn)
		if err != nil {
			t.Fatal("parse site test configuration")
		}
		cfg.ConnConfig.RuntimeParams["timezone"] = zone
		cfg.ConnConfig.DefaultQueryExecMode = mode
		cfg.ConnConfig.Tracer = tracer
		cfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
			_, err := conn.Exec(ctx, "SET ROLE discovery_site_test_reader")
			return err
		}
		pool, err := pgxpool.NewWithConfig(ctx, cfg)
		if err != nil {
			t.Fatal("open restricted site pool")
		}
		t.Cleanup(pool.Close)
		return pool
	}
	repo := NewSiteDiscoveryRepo(openReader(t, "UTC", pgx.QueryExecModeExec, nil))
	first := time.Date(2026, 12, 22, 0, 0, 0, 123456000, time.UTC)
	second := first.Add(time.Microsecond)
	last := time.Date(2026, 12, 22, 0, 0, 59, 999999000, time.UTC)
	const clear = "TRUNCATE public.children"

	t.Run("empty", func(t *testing.T) {
		snapshot, err := repo.ReadBaselineSnapshot(ctx, 0)
		checkDiscoverySnapshot(t, snapshot, err, 0, nil, nil, nil, true)
		page, err := repo.ReadCreatedPage(ctx, nil, last, 1)
		checkDiscoveryIDs(t, page, err, nil)
		page, err = repo.ReadIDPage(ctx, -5, -1, 1)
		checkDiscoveryIDs(t, page, err, nil)
	})

	t.Run("keyset_precision_and_ties", func(t *testing.T) {
		exec(t, "INSERT INTO public.children (id, created_at) VALUES (-7, '2026-12-22 00:00:00.123456'), (3, '2026-12-22 00:00:00.123456'), (8, '2026-12-22 00:00:00.123456'), (1, '2026-12-22 00:00:00.123457'), (2, '2026-12-22 00:00:59.999999'), (9, '2026-12-22 00:01:00'), (10, NULL)")
		wantIDs := []int64{-7, 3, 8, 1, 2}
		wantTimes := []time.Time{first, first, first, second, last}
		for _, zone := range []string{"UTC", "America/Los_Angeles"} {
			for _, mode := range []pgx.QueryExecMode{pgx.QueryExecModeCacheStatement, pgx.QueryExecModeExec} {
				t.Run(zone+"/"+mode.String(), func(t *testing.T) {
					reader := NewSiteDiscoveryRepo(openReader(t, zone, mode, nil))
					for _, limit := range []int{1, 2, 3, ports.MaxDiscoveryPageSize} {
						var after *ports.SiteCreatedCursor
						// Use the same wall-clock upper bound with a non-UTC location.
						upper := time.Date(2026, 12, 22, 0, 0, 59, 999999000, time.FixedZone("test", 3*60*60))
						for offset := 0; offset < len(wantIDs); {
							page, err := reader.ReadCreatedPage(ctx, after, upper, limit)
							end := min(offset+limit, len(wantIDs))
							checkDiscoveryIDs(t, page, err, wantIDs[offset:end])
							for i, record := range page {
								if record.CreatedAt == nil || !record.CreatedAt.Equal(wantTimes[offset+i]) {
									t.Fatalf("limit %d, row %d timestamp = %v, want %v", limit, offset+i, record.CreatedAt, wantTimes[offset+i])
								}
							}
							tail := page[len(page)-1]
							after = &ports.SiteCreatedCursor{CreatedAt: *tail.CreatedAt, ID: tail.SiteID}
							offset = end
						}
						page, err := reader.ReadCreatedPage(ctx, after, upper, limit)
						checkDiscoveryIDs(t, page, err, nil)
					}
				})
			}
		}
	})

	t.Run("baseline_limits", func(t *testing.T) {
		exec(t, clear)
		exec(t, "INSERT INTO public.children (id, created_at) VALUES (40, NULL), (20, '2026-12-22 00:00:59.999999'), (-3, '2026-12-22 00:00:00.123456')")
		var idReads int
		tracer := discoveryQueryTracer{onEnd: func(query string) {
			if strings.HasPrefix(query, "SELECT id FROM public.children") {
				idReads++
			}
		}}
		reader := NewSiteDiscoveryRepo(openReader(t, "UTC", pgx.QueryExecModeExec, tracer))
		maxID := int64(40)
		for _, limit := range []int{0, 2, 3, 4} {
			before := idReads
			snapshot, err := reader.ReadBaselineSnapshot(ctx, limit)
			var ids []int64
			var wantReads int
			if limit >= 3 {
				ids = []int64{-3, 20, 40}
				wantReads = 1
			}
			checkDiscoverySnapshot(t, snapshot, err, 3, &maxID, &last, ids, limit >= 3)
			if idReads-before != wantReads {
				t.Fatalf("baseline limit %d: executed %d ID reads, want %d", limit, idReads-before, wantReads)
			}
		}
		page, err := reader.ReadIDPage(ctx, -4, -3, 1)
		checkDiscoveryIDs(t, page, err, []int64{-3})
		exec(t, "DELETE FROM public.children WHERE created_at IS NOT NULL")
		snapshot, err := repo.ReadBaselineSnapshot(ctx, 1)
		checkDiscoverySnapshot(t, snapshot, err, 1, &maxID, nil, []int64{40}, true)
	})

	t.Run("baseline_transaction_snapshot", func(t *testing.T) {
		exec(t, clear)
		exec(t, "INSERT INTO public.children (id, created_at) VALUES (1, '2026-12-22 00:00:00.123456')")
		var observed []string
		var insertErr error
		tracer := discoveryQueryTracer{onEnd: func(query string) {
			observed = append(observed, query)
			if strings.HasPrefix(query, "SELECT count(*)") {
				_, insertErr = admin.Exec(ctx, "INSERT INTO public.children (id, created_at) VALUES (2, '2026-12-22 00:00:00.123457')")
			}
		}}
		reader := NewSiteDiscoveryRepo(openReader(t, "UTC", pgx.QueryExecModeExec, tracer))
		snapshot, err := reader.ReadBaselineSnapshot(ctx, 1)
		if insertErr != nil {
			t.Fatal(insertErr)
		}
		if !slices.Contains(observed, "begin isolation level repeatable read read only") || !slices.Contains(observed, "SELECT id FROM public.children ORDER BY id") {
			t.Fatalf("baseline transaction queries = %v", observed)
		}
		oldMax, newMax := int64(1), int64(2)
		checkDiscoverySnapshot(t, snapshot, err, 1, &oldMax, &first, []int64{1}, true)
		snapshot, err = repo.ReadBaselineSnapshot(ctx, 2)
		checkDiscoverySnapshot(t, snapshot, err, 2, &newMax, &second, []int64{1, 2}, true)
	})

	t.Run("mass_inserts_bounded_passes", func(t *testing.T) {
		exec(t, clear)
		const insert = "INSERT INTO public.children (id, created_at) SELECT i, timestamp '2026-12-22' + i * interval '1 microsecond' FROM generate_series($1::integer, $2::integer) AS i"
		exec(t, insert, 1, 1201)
		const limit = 200
		zero := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
		var after *ports.SiteCreatedCursor
		var afterID int64
		for _, upperID := range []int64{1200, 2600} {
			upper := zero.Add(time.Duration(upperID) * time.Microsecond)
			for afterID < upperID {
				end := min(afterID+limit, upperID)
				want := make([]int64, end-afterID)
				for i := range want {
					want[i] = afterID + int64(i) + 1
				}
				created, err := repo.ReadCreatedPage(ctx, after, upper, limit)
				checkDiscoveryIDs(t, created, err, want)
				idPage, err := repo.ReadIDPage(ctx, afterID, upperID, limit)
				checkDiscoveryIDs(t, idPage, err, want)
				if afterID == 0 {
					exec(t, insert, 1202, 2601)
				}
				tail := created[len(created)-1]
				afterID = tail.SiteID
				after = &ports.SiteCreatedCursor{CreatedAt: *tail.CreatedAt, ID: tail.SiteID}
			}
			page, err := repo.ReadCreatedPage(ctx, after, upper, limit)
			checkDiscoveryIDs(t, page, err, nil)
			page, err = repo.ReadIDPage(ctx, afterID, upperID, limit)
			checkDiscoveryIDs(t, page, err, nil)
		}
	})

	t.Run("late_visibility_null_and_disappearing_record", func(t *testing.T) {
		exec(t, clear)
		exec(t, "INSERT INTO public.children (id, created_at) VALUES (-2, '2026-12-22 00:00:00.123456'), (20, '2026-12-22 00:00:00.123457')")
		snapshot, err := repo.ReadBaselineSnapshot(ctx, 2)
		maxID := int64(20)
		checkDiscoverySnapshot(t, snapshot, err, 2, &maxID, &second, []int64{-2, 20}, true)
		page, err := repo.ReadCreatedPage(ctx, nil, last, 1)
		checkDiscoveryIDs(t, page, err, []int64{-2})
		exec(t, "INSERT INTO public.children (id, created_at) VALUES (5, '2026-12-21'), (6, NULL), (21, '2026-12-22 00:00:59.999999')")
		exec(t, "DELETE FROM public.children WHERE id IN (-2, 20)")
		after := &ports.SiteCreatedCursor{CreatedAt: *page[0].CreatedAt, ID: page[0].SiteID}
		page, err = repo.ReadCreatedPage(ctx, after, last, 10)
		checkDiscoveryIDs(t, page, err, []int64{21})
		page, err = repo.ReadIDPage(ctx, -10, *snapshot.MaxID, 10)
		checkDiscoveryIDs(t, page, err, []int64{5, 6})
		if page[0].CreatedAt == nil || page[1].CreatedAt != nil {
			t.Fatalf("expected late timestamp and NULL: %v", page)
		}
		if _, err := NewSiteRepo(admin).GetByID(ctx, 20); !errors.Is(err, client.ErrSiteNotFound) {
			t.Fatalf("deleted GetByID record: %v", err)
		}
	})

	t.Run("cancellation_and_source_failure", func(t *testing.T) {
		canceled, stop := context.WithCancel(ctx)
		defer stop()
		tracer := discoveryQueryTracer{onEnd: func(query string) {
			if strings.HasPrefix(query, "SELECT id, created_at") {
				stop()
			}
		}}
		pool := openReader(t, "UTC", pgx.QueryExecModeExec, tracer)
		reader := NewSiteDiscoveryRepo(pool)
		page, err := reader.ReadIDPage(canceled, 0, 100, 10)
		if page != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled as rows finish: %v, %v", page, err)
		}
		page, err = reader.ReadCreatedPage(canceled, nil, last, 10)
		if page != nil || !errors.Is(err, context.Canceled) {
			t.Fatalf("already canceled: %v, %v", page, err)
		}
		pool.Close()
		page, err = reader.ReadIDPage(ctx, 0, 100, 10)
		if page != nil || !errors.Is(err, ports.ErrSiteSourceUnavailable) {
			t.Fatalf("closed pool page: %v, %v", page, err)
		}
		snapshot, err := reader.ReadBaselineSnapshot(ctx, 10)
		if !isZeroSnapshot(snapshot) || !errors.Is(err, ports.ErrSiteSourceUnavailable) {
			t.Fatalf("closed pool baseline: %+v, %v", snapshot, err)
		}
	})

	t.Run("baseline_cancellation_rolls_back", func(t *testing.T) {
		canceled, stop := context.WithCancel(ctx)
		defer stop()
		var rolledBack bool
		tracer := discoveryQueryTracer{onEnd: func(query string) {
			if strings.HasPrefix(query, "SELECT count(*)") {
				stop()
			}
			if query == "rollback" {
				rolledBack = true
			}
		}}
		reader := NewSiteDiscoveryRepo(openReader(t, "UTC", pgx.QueryExecModeExec, tracer))
		snapshot, err := reader.ReadBaselineSnapshot(canceled, 10)
		if !isZeroSnapshot(snapshot) || !errors.Is(err, context.Canceled) || !rolledBack {
			t.Fatalf("canceled baseline: %+v, %v, rollback attempted=%t", snapshot, err, rolledBack)
		}
	})
}

func checkDiscoveryIDs(t *testing.T, page []ports.DiscoveredSite, err error, want []int64) {
	t.Helper()
	ids := make([]int64, len(page))
	for i, record := range page {
		ids[i] = record.SiteID
	}
	if err != nil || !slices.Equal(ids, want) {
		t.Fatalf("page IDs = %v, want %v, err = %v", ids, want, err)
	}
}

func checkDiscoverySnapshot(t *testing.T, snapshot ports.SiteBaselineSnapshot, err error, count int64, maxID *int64, maxTime *time.Time, ids []int64, complete bool) {
	t.Helper()
	if err != nil || snapshot.RowCount != count || snapshot.IDsComplete != complete || !slices.Equal(snapshot.IDs, ids) ||
		(!complete && snapshot.IDs != nil) {
		t.Fatalf("unexpected snapshot: %+v, %v", snapshot, err)
	}
	if (snapshot.MaxID == nil) != (maxID == nil) || maxID != nil && *snapshot.MaxID != *maxID {
		t.Fatalf("snapshot max ID = %v, want %v", snapshot.MaxID, maxID)
	}
	if (snapshot.MaxCreatedAt == nil) != (maxTime == nil) || maxTime != nil && !snapshot.MaxCreatedAt.Equal(*maxTime) {
		t.Fatalf("snapshot max created_at = %v, want %v", snapshot.MaxCreatedAt, maxTime)
	}
}

type discoveryQueryTracer struct {
	onEnd func(query string)
}

type discoveryTraceKey struct{}

func (tr discoveryQueryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, discoveryTraceKey{}, data.SQL)
}

func (tr discoveryQueryTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	tr.onEnd(ctx.Value(discoveryTraceKey{}).(string))
}
