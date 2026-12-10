package db

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	linkPG "github.com/437i/client-matcher/backend/internal/adapters/outbound/link/postgres"
	sitePG "github.com/437i/client-matcher/backend/internal/adapters/outbound/site/postgres"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/internal/platform/config"
	"github.com/437i/client-matcher/backend/migrations"
)

func TestProductionPostgres(t *testing.T) {
	if os.Getenv("CLIENT_MATCHER_DIRECT_INTEGRATION") != "1" {
		t.Skip("requires disposable SITE 10.23 and OD 16.15 on loopback ports 55410 and 55416")
	}
	clearPGEnvironment(t)
	ctx, cancel := context.WithTimeout(t.Context(), 55*time.Second)
	defer cancel()
	siteAdmin := testAdmin(t, ctx, 55410, 100023)
	odAdmin := testAdmin(t, ctx, 55416, 160015)
	exec := func(p *pgxpool.Pool, q string) {
		t.Helper()
		if _, err := p.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec(siteAdmin, "CREATE ROLE stage3_reader LOGIN PASSWORD 'synthetic'; CREATE TABLE public.children(id bigint PRIMARY KEY,title text,birthday timestamp, private_note text); INSERT INTO public.children VALUES (9007199254740993,'Иван Петров','2020-01-01 22:30',NULL),(2,'Анна Петрова',NULL,NULL); REVOKE CREATE ON SCHEMA public FROM PUBLIC; GRANT SELECT(id,title,birthday) ON public.children TO stage3_reader")
	exec(odAdmin, "CREATE ROLE stage3_od LOGIN PASSWORD 'synthetic'; CREATE TABLE public.client_links(marker text); INSERT INTO public.client_links VALUES ('untouched'); CREATE TABLE public.goose_db_version(marker text); INSERT INTO public.goose_db_version VALUES ('untouched')")
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := siteAdmin.Exec(cleanup, "DROP TABLE public.children; DROP ROLE stage3_reader; GRANT CREATE ON SCHEMA public TO PUBLIC"); err != nil {
			t.Error(err)
		}
		if _, err := odAdmin.Exec(cleanup, "DROP SCHEMA IF EXISTS apps CASCADE; DROP TABLE public.client_links,public.goose_db_version; DROP ROLE stage3_od"); err != nil {
			t.Error(err)
		}
	})
	open := func(port, user string, apps bool) *pgxpool.Pool {
		t.Helper()
		owner := &ConnectionOwner{}
		conf := testDBConfig(user)
		conf.Port = port
		switch port {
		case "56410":
			conf.Name = "site"
		case "56420":
			conf.Name = "od"
		}
		phase, done := context.WithCancel(ctx)
		defer done()
		owner.SetPhase(phase)
		pool, err := NewProductionPool(phase, conf, owner, apps)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { owner.Close(); pool.Close() })
		owner.SetPhase(nil)
		return pool
	}
	site := open("55410", "stage3_reader", false)
	od := open("55416", "stage3_od", true)
	requireValue[int](t, ctx, site, "SELECT current_setting('server_version_num')::int", 100023)

	checkSite := func(t *testing.T, pool *pgxpool.Pool) {
		siteRepo := sitePG.NewSiteRepo(pool)
		t.Helper()
		dated, err := siteRepo.GetByID(ctx, 9007199254740993)
		if err != nil || dated.ID != 9007199254740993 || dated.ShortName != "Иван" || dated.LastName != "Петров" || dated.Birthday == nil || dated.Birthday.String() != "2020-01-02" {
			t.Fatalf("dated SITE record: %+v: %v", dated, err)
		}
		undated, err := siteRepo.GetByID(ctx, 2)
		if err != nil || undated.ID != 2 || undated.ShortName != "Анна" || undated.LastName != "Петрова" || undated.Birthday != nil {
			t.Fatalf("NULL SITE record: %+v: %v", undated, err)
		}
		if _, err := siteRepo.GetByID(ctx, 999); !errors.Is(err, client.ErrSiteNotFound) {
			t.Fatalf("unknown SITE id: %v", err)
		}
		for _, query := range []string{"CREATE TABLE public.unexpected(id int)", "SELECT private_note FROM public.children", "UPDATE public.children SET title='changed'"} {
			if _, err := pool.Exec(ctx, query); err == nil {
				t.Fatalf("SITE accepted %s", query)
			}
		}
	}
	checkSite(t, site)

	t.Log("SITE PostgreSQL 10.23 (100023) over direct TCP: ID, title, date at midnight boundary and NULL verified with SiteReader")

	for _, setup := range []string{"", "CREATE SCHEMA apps; GRANT CREATE ON SCHEMA apps TO stage3_od", "REVOKE CREATE ON SCHEMA apps FROM stage3_od; GRANT USAGE ON SCHEMA apps TO stage3_od"} {
		if setup != "" {
			exec(odAdmin, setup)
		}
		if err := MigrateOD(ctx, od); err == nil {
			t.Fatal("accepted invalid schema permissions")
		}
	}
	exec(odAdmin, "GRANT CREATE ON SCHEMA apps TO stage3_od; GRANT SELECT, INSERT ON public.client_links, public.goose_db_version TO stage3_od")
	requireValue[int](t, ctx, od, "SELECT current_setting('server_version_num')::int", 160015)
	requireValue[string](t, ctx, od, "SHOW search_path", "apps")
	directConfig := testDBConfig("postgres")
	directConfig.Host = "127.0.0.1"
	directConfig.Port = "55416"
	directPool, err := NewPool(ctx, directConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer directPool.Close()
	requireValue[string](t, ctx, directPool, "SHOW search_path", "\"$user\", public")
	otherOD := open("55416", "stage3_od", true)
	concurrent := make(chan error, 1)
	go func() { concurrent <- MigrateOD(ctx, otherOD) }()
	err = MigrateOD(ctx, od)
	if otherErr := <-concurrent; err != nil || otherErr != nil {
		t.Fatalf("concurrent Up: %v / %v", err, otherErr)
	}
	if err := MigrateOD(ctx, od); err != nil {
		t.Fatal(err)
	}
	requireValue[int](t, ctx, od, "SELECT count(*) FROM apps.goose_db_version WHERE is_applied AND version_id>0", 4)
	requireValue[string](t, ctx, od, "SELECT pg_typeof((NULL::apps.client_links).site_id)::text", "bigint")
	requireValue[string](t, ctx, odAdmin, "SELECT marker FROM public.client_links", "untouched")
	requireValue[string](t, ctx, odAdmin, "SELECT marker FROM public.goose_db_version", "untouched")
	requireValue[bool](t, ctx, siteAdmin, "SELECT to_regclass('public.client_links') IS NULL AND to_regclass('public.goose_db_version') IS NULL", true)
	repo := linkPG.NewPGLinkRepo(od)
	decision := link.Decision{CRMID: "synthetic", SiteID: 9007199254740993, RuleVersion: 1, Confirmation: &link.Confirmation{Reason: "synthetic", Codes: []string{"name:mismatch"}, At: time.Now()}}
	if _, err := repo.Create(ctx, decision); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Create(ctx, link.Decision{CRMID: "duplicate", SiteID: decision.SiteID}); err == nil {
		t.Fatal("SITE ID uniqueness missing")
	}
	requireValue[bool](t, ctx, odAdmin, "SELECT manually_confirmed AND confirmation_reason='synthetic' AND confirmation_codes=ARRAY['name:mismatch'] FROM apps.client_links", true)
	checkOD := func(t *testing.T) {
		t.Helper()
		rows, err := repo.List(ctx)
		if err != nil || len(rows) != 1 {
			t.Fatalf("list links: %d: %v", len(rows), err)
		}
		crm, site, err := repo.LookupBySourceIDs(ctx, decision.CRMID, decision.SiteID)
		if err != nil || !crm || !site {
			t.Fatalf("lookup: %v %v %v", crm, site, err)
		}
	}
	checkOD(t)
	checkConnections := func(t *testing.T, pool *pgxpool.Pool) {
		a := acquire(t, ctx, pool)
		defer a.Release()
		b := acquire(t, ctx, pool)
		defer b.Release()
		for _, conn := range []*pgxpool.Conn{a, b} {
			requireValue[string](t, ctx, conn, "SHOW search_path", "apps")
			requireValue[string](t, ctx, conn, "SELECT current_schema()::text", "apps")
			requireValue[string](t, ctx, conn, "SELECT current_user::text", "stage3_od")
		}
	}
	checkConnections(t, od)
	od.Reset()
	checkConnections(t, od)
	checkOD(t)
	if os.Getenv("CLIENT_MATCHER_DIRECT_PGBOUNCER") == "1" {
		transaction := open("56410", "stage3_reader", false)
		requireValue[int](t, ctx, transaction, "SELECT current_setting('server_version_num')::int", 100023)
		checkSite(t, transaction)
		session := open("56420", "stage3_od", true)
		checkConnections(t, session)
		requireValue[int](t, ctx, session, "SELECT count(*) FROM client_links", 1)
		session.Reset()
		checkConnections(t, session)
	}
	exec(odAdmin, "CREATE ROLE direct_no_journal LOGIN PASSWORD 'synthetic'; GRANT USAGE, CREATE ON SCHEMA apps TO direct_no_journal")
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := odAdmin.Exec(cleanup, "REVOKE USAGE, CREATE ON SCHEMA apps FROM direct_no_journal; DROP ROLE direct_no_journal"); err != nil {
			t.Error(err)
		}
	})
	limited := open("55416", "direct_no_journal", true)
	var pgErr *pgconn.PgError
	if err := MigrateOD(ctx, limited); !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("expected original insufficient privilege error, got %v", err)
	}
	t.Run("pending_migration_waits_for_lock", func(t *testing.T) {
		exec(odAdmin, "DROP SCHEMA apps CASCADE; CREATE SCHEMA apps AUTHORIZATION stage3_od")
		od.Reset()
		sqlDB := stdlib.OpenDBFromPool(od)
		defer sqlDB.Close()
		provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.Files, goose.WithTableName("apps.goose_db_version"), goose.WithLogger(goose.NopLogger()))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := provider.UpTo(ctx, 20261121180000); err != nil {
			t.Fatal(err)
		}
		const count = "SELECT count(*) FROM apps.goose_db_version WHERE version_id > 0 AND is_applied"
		held := acquire(t, ctx, odAdmin)
		defer held.Release()
		requireValue[bool](t, ctx, held, "SELECT pg_try_advisory_lock(4097083626)", true)
		defer func() { _, _ = held.Exec(ctx, "SELECT pg_advisory_unlock_all()") }()
		if err := migrateOD(ctx, od, 200*time.Millisecond); !errors.Is(err, ErrMigrationLockWait) || ctx.Err() != nil {
			t.Fatalf("expected lock wait timeout with live phase: %v", err)
		}
		requireValue[int](t, ctx, od, count, 2)
		const siteIDType = "SELECT format_type(atttypid, atttypmod) FROM pg_attribute WHERE attrelid = 'apps.client_links'::regclass AND attname = 'site_id' AND NOT attisdropped"
		requireValue[string](t, ctx, odAdmin, siteIDType, "text")
		requireValue[bool](t, ctx, held, "SELECT pg_advisory_unlock(4097083626)", true)
		if err := MigrateOD(ctx, od); err != nil {
			t.Fatal(err)
		}
		requireValue[int](t, ctx, od, count, 4)
		requireValue[string](t, ctx, odAdmin, siteIDType, "bigint")
	})
}

func testDBConfig(user string) config.DBConfig {
	return config.DBConfig{Host: "127.0.0.1", Port: "5432", User: user, Password: "synthetic", Name: "postgres", SSLMode: "disable"}
}
func testAdmin(t *testing.T, ctx context.Context, port, version int) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(ctx, fmt.Sprintf("postgres://postgres:synthetic@127.0.0.1:%d/postgres?sslmode=disable", port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	requireValue[int](t, ctx, pool, "SELECT current_setting('server_version_num')::int", version)
	return pool
}
func requireValue[T comparable](t *testing.T, ctx context.Context, p interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, query string, want T) {
	t.Helper()
	var got T
	if err := p.QueryRow(ctx, query).Scan(&got); err != nil || got != want {
		t.Fatalf("%s: got %v, want %v: %v", query, got, want, err)
	}
}
func acquire(t *testing.T, ctx context.Context, p *pgxpool.Pool) *pgxpool.Conn {
	t.Helper()
	c, err := p.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
func eventually(t *testing.T, ctx context.Context, ready func() bool) {
	t.Helper()
	limit, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	for !ready() {
		select {
		case <-limit.Done():
			t.Fatal("condition did not become true")
		case <-time.After(20 * time.Millisecond):
		}
	}
}
