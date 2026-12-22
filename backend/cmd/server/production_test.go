package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/437i/client-matcher/backend/internal/platform/config"
	"github.com/437i/client-matcher/backend/internal/platform/db"
)

func TestProductionProcess(t *testing.T) {
	if path := os.Getenv("CLIENT_MATCHER_DIRECT_PROCESS_CONFIG"); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var cfg config.Config
		if err := json.Unmarshal(raw, &cfg); err != nil {
			t.Fatal(err)
		}
		ctx, stop := signalContext()
		defer stop()
		if err := runConfigured(ctx, cfg); err != nil {
			t.Fatal(err)
		}
		return
	}
	if os.Getenv("CLIENT_MATCHER_DIRECT_INTEGRATION") != "1" {
		t.Skip("requires disposable synthetic PostgreSQL servers")
	}
	parentCtx, cancelParent := context.WithTimeout(t.Context(), 190*time.Second)
	defer cancelParent()
	setupCtx, cancelSetup := context.WithTimeout(parentCtx, 5*time.Second)
	defer cancelSetup()
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "PG") {
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	const odDSN = "postgres://postgres:synthetic@127.0.0.1:55416/postgres?sslmode=disable"
	var od, siteDB *pgx.Conn
	var odFixture, siteFixture, blockedTeardown bool
	var teardownStart, teardownDeadline time.Time
	beginTeardown := func() {
		if teardownDeadline.IsZero() {
			teardownStart = time.Now()
			teardownDeadline = teardownStart.Add(10 * time.Second)
			if deadline, ok := t.Deadline(); ok {
				teardownDeadline = minDeadline(teardownDeadline, deadline)
			}
		}
	}
	defer func() {
		beginTeardown()
		cleanup, cancel := context.WithDeadline(context.Background(), minDeadline(teardownDeadline, time.Now().Add(4*time.Second)))
		defer cancel()
		for _, fixture := range []struct {
			conn            *pgx.Conn
			created         bool
			remaining, drop string
		}{
			{od, odFixture, odSessionsRemain, "DROP SCHEMA apps CASCADE; DROP ROLE process_runtime, process_migrator"},
			{siteDB, siteFixture, siteSessionsRemain, "DROP ROLE process_site"},
		} {
			if fixture.conn == nil {
				continue
			}
			if fixture.created {
				var remaining bool
				if cleanup.Err() != nil {
					t.Errorf("fixture teardown deadline expired before %s: %v", fixture.drop, cleanup.Err())
				} else if blockedTeardown {
					t.Errorf("fixture teardown skipped while test resources may be active: %s", fixture.drop)
				} else {
					observe, stop := context.WithTimeout(cleanup, time.Second)
					err := fixture.conn.QueryRow(observe, fixture.remaining).Scan(&remaining)
					stop()
					if err != nil || remaining {
						t.Errorf("fixture still has sessions or drain could not be confirmed: %s: %v", fixture.drop, err)
					} else if err := cleanup.Err(); err != nil {
						t.Errorf("fixture teardown deadline expired before %s: %v", fixture.drop, err)
					} else if _, err := fixture.conn.Exec(cleanup, fixture.drop); err != nil {
						t.Error(err)
					}
				}
			}
			_ = fixture.conn.PgConn().Conn().Close()
		}
	}()
	var err error
	od, err = pgx.Connect(setupCtx, odDSN)
	if err != nil {
		t.Fatal(err)
	}
	siteDB, err = pgx.Connect(setupCtx, "postgres://postgres:synthetic@127.0.0.1:55410/postgres?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	for conn, want := range map[*pgx.Conn]int{siteDB: 100023, od: 160015} {
		var version int
		if err := conn.QueryRow(setupCtx, "SELECT current_setting('server_version_num')::int").Scan(&version); err != nil || version != want {
			t.Fatalf("PostgreSQL version=%d, want %d: %v", version, want, err)
		}
	}
	if _, err := od.Exec(setupCtx, "CREATE ROLE process_migrator LOGIN PASSWORD 'synthetic'; CREATE ROLE process_runtime LOGIN PASSWORD 'synthetic'; CREATE SCHEMA apps AUTHORIZATION process_migrator; GRANT USAGE, CREATE ON SCHEMA apps TO process_runtime"); err != nil {
		t.Fatal(err)
	}
	odFixture = true
	if _, err := siteDB.Exec(setupCtx, "CREATE ROLE process_site LOGIN PASSWORD 'synthetic'"); err != nil {
		t.Fatal(err)
	}
	siteFixture = true
	crmPath, err := filepath.Abs("../../../testdata/crm.csv")
	if err != nil {
		t.Fatal(err)
	}
	listening, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listening.Addr().String()
	listening.Close()
	siteConfig := config.DBConfig{Host: "127.0.0.1", Port: "55410", User: "process_site", Password: "synthetic", Name: "postgres", SSLMode: "disable"}
	odConfig := siteConfig
	odConfig.Port = "55416"
	odConfig.User = "process_migrator"
	cfg := config.Config{DBTransport: config.TransportProduction, SiteSource: config.SitePostgres, SiteDB: siteConfig, DB: odConfig, Server: config.ServerConfig{Addr: address}, CSV: config.CSVConfig{CRMPath: crmPath}}
	start := func(ctx context.Context, t *testing.T, cfg config.Config, register func(*productionTestChild)) *productionTestChild {
		t.Helper()
		path := filepath.Join(t.TempDir(), "synthetic.json")
		raw, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestProductionProcess$")
		cmd.Env = []string{"GIN_MODE=release", "CLIENT_MATCHER_DIRECT_PROCESS_CONFIG=" + path}
		logPath := filepath.Join(t.TempDir(), "process.log")
		log, err := os.Create(logPath)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { log.Close() })
		cmd.Stdout, cmd.Stderr = log, log
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		child := &productionTestChild{cmd: cmd, result: make(chan error, 1), done: make(chan struct{}), logPath: logPath}
		go func() {
			defer close(child.done)
			child.result <- cmd.Wait()
			close(child.result)
		}()
		if register != nil {
			register(child)
		} else {
			t.Cleanup(func() {
				cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				defer cancel()
				if !stopProductionTestChild(cleanup, t, child) {
					blockedTeardown = true
				}
				if t.Failed() {
					_, _ = log.Seek(0, 0)
					raw, _ := io.ReadAll(log)
					t.Log(string(raw))
				}
			})
		}
		return child
	}
	await := func(ctx context.Context, t *testing.T, result <-chan error, limit time.Duration, success bool) {
		t.Helper()
		wait, cancel := context.WithTimeout(ctx, limit)
		defer cancel()
		select {
		case err, ok := <-result:
			if !ok {
				t.Fatal("process exit result was already consumed")
			}
			if (err == nil) != success {
				t.Fatalf("exit success=%v: %v", success, err)
			}
		case <-wait.Done():
			t.Fatalf("process did not exit: %v", wait.Err())
		}
	}
	waitDrain := func(ctx context.Context, t *testing.T) {
		t.Helper()
		pollStage(ctx, t, func(stage context.Context) bool {
			var siteRemaining, odRemaining bool
			if err := observeProcessRow(stage, siteDB, siteSessionsRemain, nil, &siteRemaining); err != nil {
				return false
			}
			err := observeProcessRow(stage, od, odSessionsRemain, nil, &odRemaining)
			return err == nil && !siteRemaining && !odRemaining
		})
	}
	noHTTP := func(ctx context.Context, t *testing.T) {
		t.Helper()
		dialer := net.Dialer{Timeout: 100 * time.Millisecond}
		if c, err := dialer.DialContext(ctx, "tcp", address); err == nil {
			c.Close()
			t.Fatal("HTTP listened during startup")
		}
	}
	blockMigration := func(ctx context.Context, t *testing.T) pgx.Tx {
		t.Helper()
		tx, err := od.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, "LOCK TABLE apps.goose_db_version IN ACCESS EXCLUSIVE MODE"); err != nil {
			tx.Rollback(ctx)
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = tx.Rollback(ctx) })
		return tx
	}
	waitBlocked := func(ctx context.Context, t *testing.T) {
		t.Helper()
		inspector, err := pgx.Connect(ctx, "postgres://postgres:synthetic@127.0.0.1:55416/postgres?sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		defer inspector.Close(ctx)
		poll(ctx, t, func(query context.Context) bool {
			var waiting bool
			err := inspector.QueryRow(query, "SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE wait_event_type='Lock' AND query LIKE '%goose_db_version%')").Scan(&waiting)
			return err == nil && waiting
		})
	}
	signal := func(t *testing.T, cmd *exec.Cmd) {
		t.Helper()
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
	}
	// Create an empty Goose journal, then block Goose's first read from it.
	if _, err := od.Exec(setupCtx, "SET LOCAL ROLE process_migrator; CREATE TABLE apps.goose_db_version(id bigint GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,version_id bigint NOT NULL,is_applied boolean NOT NULL,tstamp timestamp DEFAULT now()); INSERT INTO apps.goose_db_version(version_id,is_applied) VALUES (0,true)"); err != nil {
		t.Fatal(err)
	}
	if err := setupCtx.Err(); err != nil {
		t.Fatal(err)
	}
	cancelSetup()
	earlyCtx, cancelEarly := context.WithTimeout(parentCtx, 90*time.Second)
	defer cancelEarly()
	execOD := func(t *testing.T, query string) {
		t.Helper()
		if _, err := od.Exec(earlyCtx, query); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("migration_before_HTTP", func(t *testing.T) {
		tx := blockMigration(earlyCtx, t)
		migrationConfig := cfg
		migrationConfig.DB.User = "process_migrator"
		child := start(earlyCtx, t, migrationConfig, nil)
		result := child.result
		cmd := child.cmd
		waitBlocked(earlyCtx, t)
		noHTTP(earlyCtx, t)
		if err := tx.Commit(earlyCtx); err != nil {
			t.Fatal(err)
		}
		poll(earlyCtx, t, func(query context.Context) bool { return responseCode(query, address, "/healthz") == 200 })
		signal(t, cmd)
		await(earlyCtx, t, result, 5*time.Second, true)
		waitDrain(earlyCtx, t)
	})
	if t.Failed() {
		return
	}
	t.Run("OD readiness", func(t *testing.T) {
		execOD(t, "GRANT SELECT(id,version_id,is_applied) ON apps.goose_db_version TO process_runtime;"+
			"INSERT INTO apps.client_links(crm_id,site_id) VALUES ('synthetic-readiness',42);"+
			"CREATE TABLE public.client_links (LIKE apps.client_links INCLUDING ALL);"+
			"INSERT INTO public.client_links(crm_id,site_id) VALUES ('synthetic-public',43)")
		t.Cleanup(func() { execOD(t, "DROP TABLE public.client_links") })
		execOD(t, "GRANT DELETE ON apps.client_links TO process_runtime; GRANT SELECT,INSERT,UPDATE ON apps.site_discovery,apps.matching_cases TO process_runtime; GRANT SELECT,INSERT ON apps.site_discovery_baseline_ids,apps.matching_events TO process_runtime")
		var isolated bool
		err := od.QueryRow(earlyCtx, `SELECT NOT rolsuper AND NOT EXISTS (SELECT FROM pg_auth_members WHERE member = r.oid)
		    AND (SELECT count(*) FROM pg_class
		         WHERE oid IN ('apps.client_links'::regclass, 'apps.goose_db_version'::regclass)
		           AND relowner = 'process_migrator'::regrole) = 2
		    FROM pg_roles r WHERE rolname = 'process_runtime'`).Scan(&isolated)
		if err != nil || !isolated {
			t.Fatalf("runtime isolation or migration ownership: %v, %v", isolated, err)
		}
		reads := []string{"id", "crm_id", "site_id", "created_at", "decision_origin", "decision_rule_version", "manually_confirmed", "confirmation_reason", "confirmation_codes", "confirmed_at", "assessment_rule_version"}
		writes := []string{"crm_id", "site_id", "manually_confirmed", "confirmation_codes", "confirmed_at", "assessment_rule_version", "decision_origin", "decision_rule_version", "confirmation_reason"}
		grant := func(t *testing.T, table, privilege string, columns []string) {
			t.Helper()
			if len(columns) > 0 {
				execOD(t, "GRANT "+privilege+"("+strings.Join(columns, ",")+") ON "+table+" TO process_runtime")
			}
		}
		grant(t, "public.client_links", "SELECT", reads)
		grant(t, "public.client_links", "INSERT", writes)
		snapshot := func(t *testing.T, table string) string {
			t.Helper()
			var rows string
			if err := od.QueryRow(earlyCtx, "SELECT COALESCE(jsonb_agg(to_jsonb(r) ORDER BY id), '[]')::text FROM "+table+" r").Scan(&rows); err != nil {
				t.Fatal(err)
			}
			return rows
		}
		for _, tc := range []struct {
			name          string
			reads, writes []string
			rename, ready bool
		}{
			{name: "missing_INSERT", reads: reads},
			{name: "missing_SELECT", writes: writes},
			{name: "missing_confirmation_reason_INSERT", reads: reads, writes: writes[:len(writes)-1]},
			{name: "missing_apps_table", reads: reads, writes: writes, rename: true},
			{name: "all_column_privileges", reads: reads, writes: writes, ready: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				const table = "apps.client_links"
				grant(t, table, "SELECT", tc.reads)
				grant(t, table, "INSERT", tc.writes)
				t.Cleanup(func() {
					execOD(t, "REVOKE SELECT("+strings.Join(reads, ",")+"), INSERT("+strings.Join(writes, ",")+") ON "+table+" FROM process_runtime")
				})
				assertLinkPrivileges(t, earlyCtx, od, table, tc.reads, tc.writes)
				links := table
				if tc.rename {
					assertLinkPrivileges(t, earlyCtx, od, "public.client_links", reads, writes)
					execOD(t, "ALTER TABLE apps.client_links RENAME TO hidden_client_links")
					links = "apps.hidden_client_links"
					t.Cleanup(func() { execOD(t, "ALTER TABLE apps.hidden_client_links RENAME TO client_links") })
				}
				beforeLinks := snapshot(t, links)
				beforeGoose := snapshot(t, "apps.goose_db_version")
				beforePublic := snapshot(t, "public.client_links")
				runtime := cfg
				runtime.DB.User = "process_runtime"
				startup, stop := context.WithCancel(earlyCtx)
				result := make(chan error, 1)
				go func() {
					result <- runConfigured(startup, runtime)
					close(result)
				}()
				t.Cleanup(func() {
					stop()
					cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
					defer cancel()
					select {
					case <-result:
					case <-cleanup.Done():
						blockedTeardown = true
						t.Error("OD readiness did not stop")
					}
				})
				poll(earlyCtx, t, func(query context.Context) bool {
					select {
					case err := <-result:
						if tc.ready || !errors.Is(err, db.ErrODLinkStorageNotReady) {
							t.Fatalf("unexpected startup result: %v", err)
						}
						return true
					default:
						if !tc.ready {
							noHTTP(query, t)
							return false
						}
						return responseCode(query, address, "/healthz") == 200
					}
				})
				if tc.ready {
					stop()
					await(earlyCtx, t, result, 5*time.Second, true)
				}
				noHTTP(earlyCtx, t)
				waitDrain(earlyCtx, t)
				poll(earlyCtx, t, func(query context.Context) bool {
					var drained bool
					err := od.QueryRow(query, "SELECT NOT EXISTS (SELECT FROM pg_stat_activity WHERE usename = 'process_runtime')").Scan(&drained)
					return err == nil && drained
				})
				if snapshot(t, links) != beforeLinks || snapshot(t, "apps.goose_db_version") != beforeGoose || snapshot(t, "public.client_links") != beforePublic {
					t.Fatal("startup changed link rows or Goose history")
				}
			})
		}
	})
	for _, failure := range []string{"SITE PostgreSQL", "OD PostgreSQL", "OD schema", "HTTP bind"} {
		t.Run(failure, func(t *testing.T) {
			bad := cfg
			switch failure {
			case "SITE PostgreSQL":
				bad.SiteDB.User = "missing_user"
			case "OD PostgreSQL":
				bad.DB.Password = "incorrect"
			case "OD schema":
				if _, err := od.Exec(earlyCtx, "ALTER SCHEMA apps RENAME TO hidden_apps"); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if _, err := od.Exec(earlyCtx, "ALTER SCHEMA hidden_apps RENAME TO apps"); err != nil {
						t.Error(err)
					}
				})
			case "HTTP bind":
				occupied, err := net.Listen("tcp", address)
				if err != nil {
					t.Fatal(err)
				}
				defer occupied.Close()
			}
			child := start(earlyCtx, t, bad, nil)
			result := child.result
			await(earlyCtx, t, result, 6*time.Second, false)
			waitDrain(earlyCtx, t)
		})
	}
	t.Run("SIGTERM during migration", func(t *testing.T) {
		tx := blockMigration(earlyCtx, t)
		child := start(earlyCtx, t, cfg, nil)
		result := child.result
		cmd := child.cmd
		waitBlocked(earlyCtx, t)
		noHTTP(earlyCtx, t)
		signal(t, cmd)
		await(earlyCtx, t, result, 5*time.Second, false)
		if err := tx.Rollback(earlyCtx); err != nil {
			t.Fatal(err)
		}
		waitDrain(earlyCtx, t)
	})
	t.Run("SIGTERM during PostgreSQL handshake", func(t *testing.T) {
		peer, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer peer.Close()
		stalled := cfg
		stalled.DB.Host, stalled.DB.Port, err = net.SplitHostPort(peer.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		child := start(earlyCtx, t, stalled, nil)
		result := child.result
		cmd := child.cmd
		earlyDeadline, _ := earlyCtx.Deadline()
		acceptDeadline := minDeadline(time.Now().Add(5*time.Second), earlyDeadline)
		if err := peer.(*net.TCPListener).SetDeadline(acceptDeadline); err != nil {
			t.Fatal(err)
		}
		peerClosed := make(chan struct{})
		stopClose := context.AfterFunc(earlyCtx, func() {
			peer.Close()
			close(peerClosed)
		})
		c, err := peer.Accept()
		if !stopClose() {
			<-peerClosed
		}
		if err != nil {
			if acceptDeadline.Equal(earlyDeadline) && errors.Is(err, os.ErrDeadlineExceeded) {
				// The socket deadline can fire before the context's timer.
				<-earlyCtx.Done()
			}
			if ctxErr := earlyCtx.Err(); ctxErr != nil {
				t.Fatalf("accept PostgreSQL handshake connection: %v", ctxErr)
			}
			t.Fatal(err)
		}
		defer c.Close()
		signal(t, cmd)
		await(earlyCtx, t, result, 3*time.Second, false)
		waitDrain(earlyCtx, t)
	})
	for _, force := range []bool{false, true} {
		t.Run(fmt.Sprintf("SIGTERM HTTP drain forced=%t", force), func(t *testing.T) {
			child := start(earlyCtx, t, cfg, nil)
			result := child.result
			cmd := child.cmd
			poll(earlyCtx, t, func(query context.Context) bool { return responseCode(query, address, "/healthz") == 200 })
			tx, err := od.Begin(earlyCtx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(earlyCtx)
			if _, err := tx.Exec(earlyCtx, "LOCK TABLE apps.client_links IN ACCESS EXCLUSIVE MODE"); err != nil {
				t.Fatal(err)
			}
			request := make(chan int, 1)
			go func() {
				client := http.Client{Timeout: 15 * time.Second}
				requestURL, _ := http.NewRequestWithContext(earlyCtx, http.MethodGet, "http://"+address+"/api/v1/links", nil)
				res, err := client.Do(requestURL)
				if err != nil {
					request <- 0
					return
				}
				res.Body.Close()
				request <- res.StatusCode
			}()
			inspector, err := pgx.Connect(earlyCtx, "postgres://postgres:synthetic@127.0.0.1:55416/postgres?sslmode=disable")
			if err != nil {
				t.Fatal(err)
			}
			defer inspector.Close(earlyCtx)
			poll(earlyCtx, t, func(query context.Context) bool {
				var waiting bool
				err := inspector.QueryRow(query, "SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE wait_event_type='Lock' AND query LIKE 'SELECT % FROM client_links%')").Scan(&waiting)
				return err == nil && waiting
			})
			started := time.Now()
			signal(t, cmd)
			poll(earlyCtx, t, func(query context.Context) bool { return responseCode(query, address, "/healthz") == 0 })
			if !force {
				if err := tx.Commit(earlyCtx); err != nil {
					t.Fatal(err)
				}
			}
			await(earlyCtx, t, result, shutdownTimeout+3*time.Second, !force)
			if force && time.Since(started) < shutdownTimeout {
				t.Fatal("drain ended before timeout")
			}
			select {
			case code := <-request:
				if (!force && code != 200) || (force && code != 0) {
					t.Fatalf("HTTP result %d", code)
				}
			case <-earlyCtx.Done():
				t.Fatal(earlyCtx.Err())
			}
			if force {
				if err := tx.Rollback(earlyCtx); err != nil {
					t.Fatal(err)
				}
			}
			waitDrain(earlyCtx, t)
		})
	}
	t.Run("runtime_database_loss", func(t *testing.T) {
		const sitePath = "/api/v1/site-clients/9007199254740993"
		// Match the PostgreSQL SITE fixture's ID and Moscow date boundary.
		if _, err := siteDB.Exec(earlyCtx, "CREATE TABLE public.children(id bigint PRIMARY KEY, title text, birthday timestamp);"+
			"INSERT INTO public.children VALUES (9007199254740993,'Иван Петров','2020-01-01 22:30');"+
			"GRANT SELECT(id,title,birthday) ON public.children TO process_site"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if _, err := siteDB.Exec(cleanup, "DROP TABLE public.children"); err != nil {
				t.Error(err)
			}
		})
		for _, source := range []string{"OD", "SITE"} {
			t.Run(source, func(t *testing.T) {
				siteRoute, stopSITE := processDBRoute(earlyCtx, t, siteConfig)
				odRoute, stopOD := processDBRoute(earlyCtx, t, odConfig)
				runtime := cfg
				runtime.SiteDB, runtime.DB = siteRoute, odRoute
				child := start(earlyCtx, t, runtime, nil)
				result := child.result
				cmd := child.cmd
				requireProcessResponse(t, earlyCtx, result, address, "/healthz", http.StatusOK, map[string]string{"status": "ok"})

				card := map[string]string{"id": "9007199254740993", "full_name": "Иван Петров", "birthday": "2020-01-02"}
				requireProcessResponse(t, earlyCtx, result, address, sitePath, http.StatusOK, card)
				if source == "SITE" {
					if _, err := siteDB.Exec(earlyCtx, "UPDATE public.children SET title='Иван Сидоров' WHERE id=9007199254740993"); err != nil {
						t.Fatal(err)
					}
					card["full_name"] = "Иван Сидоров"
					requireProcessResponse(t, earlyCtx, result, address, sitePath, http.StatusOK, card)
				}

				route, disconnect, admin := odRoute, stopOD, od
				if source == "SITE" {
					route, disconnect, admin = siteRoute, stopSITE, siteDB
				}
				if !processDBSession(t, earlyCtx, admin, route.User) {
					t.Fatalf("%s had no live application session before disconnect", source)
				}
				disconnect()
				if conn, err := (&net.Dialer{Timeout: time.Second}).DialContext(earlyCtx, "tcp4", net.JoinHostPort(route.Host, route.Port)); err == nil {
					conn.Close()
					t.Fatalf("%s route accepted a new connection after disconnect", source)
				}
				poll(earlyCtx, t, func(query context.Context) bool { return !processDBSession(t, query, admin, route.User) })

				if source == "OD" {
					requireProcessResponse(t, earlyCtx, result, address, "/healthz", http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
					requireProcessResponse(t, earlyCtx, result, address, sitePath, http.StatusOK, card)
				} else {
					requireProcessResponse(t, earlyCtx, result, address, sitePath, http.StatusServiceUnavailable, map[string]string{"code": "site_source_unavailable", "message": "Внутренняя ошибка сервера"})
					requireProcessResponse(t, earlyCtx, result, address, "/healthz", http.StatusOK, map[string]string{"status": "ok"})
					if !processDBSession(t, earlyCtx, od, odRoute.User) {
						t.Fatal("OD had no live application session after SITE disconnect")
					}
				}
				signal(t, cmd)
				await(earlyCtx, t, result, 5*time.Second, true)
				noHTTP(earlyCtx, t)
				waitDrain(earlyCtx, t)
			})
		}
	})
	if err := earlyCtx.Err(); err != nil {
		t.Errorf("early process scenarios exhausted their context: %v", err)
	}
	cancelEarly()
	if t.Failed() {
		return
	}
	t.Run("tcp_disconnect_lock_recovery", func(t *testing.T) {
		deadline := time.Now().Add(90 * time.Second)
		parentDeadline, _ := parentCtx.Deadline()
		if testDeadline, ok := t.Deadline(); ok {
			parentDeadline = minDeadline(parentDeadline, testDeadline.Add(-10*time.Second))
		}
		if deadline.After(parentDeadline) {
			t.Fatal("TCP recovery requires 90 seconds of working time and a 10-second teardown reserve")
		}
		ctx, cancel := context.WithDeadline(parentCtx, deadline)
		defer cancel()
		var resources recoveryTestResources
		t.Cleanup(func() {
			beginTeardown()
			sessions, stopSessions := context.WithDeadline(context.Background(), minDeadline(teardownDeadline, teardownStart.Add(3*time.Second)))
			defer stopSessions()
			if !resources.closeSessions(sessions, t, od) {
				blockedTeardown = true
			}
			processes, stopProcesses := context.WithDeadline(context.Background(), minDeadline(teardownDeadline, minDeadline(teardownStart.Add(6*time.Second), time.Now().Add(3*time.Second))))
			defer stopProcesses()
			for _, child := range resources.children {
				if !stopProductionTestChild(processes, t, child) {
					blockedTeardown = true
				}
			}
		})
		startRecoveryChild := func(ctx context.Context) *productionTestChild {
			return start(ctx, t, cfg, func(child *productionTestChild) { resources.children = append(resources.children, child) })
		}
		runTCPDisconnectRecovery(ctx, t, od, odDSN, cfg, &resources, startRecoveryChild, waitDrain, noHTTP, await)
	})
}

const (
	siteSessionsRemain = "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE usename = 'process_site')"
	odSessionsRemain   = "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE usename IN ('process_migrator','process_runtime') AND backend_type = 'client backend')"
	recoveryJournal    = "SELECT COALESCE(jsonb_agg(to_jsonb(j) ORDER BY id), '[]')::text FROM apps.goose_db_version j"
	recoveryIdentity   = "SELECT current_database(), datid, pid, backend_start, pg_postmaster_start_time() FROM pg_stat_activity WHERE pid = pg_backend_pid()"
)

type productionTestChild struct {
	cmd     *exec.Cmd
	result  chan error
	done    chan struct{}
	logPath string
}

func minDeadline(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func stopProductionTestChild(ctx context.Context, t *testing.T, child *productionTestChild) bool {
	t.Helper()
	select {
	case <-child.done:
		return true
	default:
	}
	if err := child.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		t.Errorf("kill test process %d: %v", child.cmd.Process.Pid, err)
	}
	select {
	case <-child.done:
		return true
	case <-ctx.Done():
		t.Errorf("test process %d was not reaped: %v", child.cmd.Process.Pid, ctx.Err())
		return false
	}
}

type recoveryBackend struct {
	database            string
	datid               uint32
	pid                 int32
	started, postmaster time.Time
}

func observeProcessRow(stage context.Context, conn *pgx.Conn, sql string, args []any, dest ...any) error {
	query, cancel := context.WithTimeout(stage, time.Second)
	if err := query.Err(); err != nil {
		cancel()
		return err
	}
	err := conn.QueryRow(query, sql, args...).Scan(dest...)
	deadlineErr := query.Err()
	cancel()
	if err != nil {
		return err
	}
	return deadlineErr
}

func readRecoveryBackend(ctx context.Context, t *testing.T, conn *pgx.Conn) recoveryBackend {
	t.Helper()
	var id recoveryBackend
	if err := observeProcessRow(ctx, conn, recoveryIdentity, nil, &id.database, &id.datid, &id.pid, &id.started, &id.postmaster); err != nil {
		t.Fatal(err)
	}
	return id
}

func (id recoveryBackend) requireSameDatabase(t *testing.T, other recoveryBackend) {
	t.Helper()
	if id.database != other.database || id.datid != other.datid || !id.postmaster.Equal(other.postmaster) || id.pid == other.pid {
		t.Fatalf("unexpected PostgreSQL identity: holder=%+v observer=%+v", id, other)
	}
}

func (id recoveryBackend) exists(ctx context.Context, conn *pgx.Conn) (bool, error) {
	var found bool
	err := observeProcessRow(ctx, conn, "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE pid=$1 AND backend_start=$2 AND datid=$3 AND pg_postmaster_start_time()=$4)", []any{id.pid, id.started, id.datid, id.postmaster}, &found)
	return found, err
}

func (id recoveryBackend) terminate(ctx context.Context, conn *pgx.Conn) (bool, error) {
	var sent bool
	err := conn.QueryRow(ctx, "SELECT COALESCE((SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE pid=$1 AND backend_start=$2 AND datid=$3 AND pg_postmaster_start_time()=$4), false)", id.pid, id.started, id.datid, id.postmaster).Scan(&sent)
	return sent, err
}

func (id recoveryBackend) holdsLocks(ctx context.Context, conn *pgx.Conn, auxKey int64) (bool, error) {
	const sql = "SELECT EXISTS (SELECT 1 FROM pg_stat_activity a WHERE a.pid=$1 AND a.backend_start=$2 AND a.datid=$3 AND pg_postmaster_start_time()=$4 " +
		"AND EXISTS (SELECT 1 FROM pg_locks l WHERE l.pid=a.pid AND l.database=a.datid AND l.locktype='advisory' AND l.objsubid=1 AND l.classid::bigint=$5::bigint >> 32 AND l.objid::bigint=($5::bigint & 4294967295) AND l.granted) " +
		"AND EXISTS (SELECT 1 FROM pg_locks l WHERE l.pid=a.pid AND l.database=a.datid AND l.locktype='advisory' AND l.objsubid=1 AND l.classid::bigint=$6::bigint >> 32 AND l.objid::bigint=($6::bigint & 4294967295) AND NOT l.granted))"
	var held bool
	err := observeProcessRow(ctx, conn, sql, []any{id.pid, id.started, id.datid, id.postmaster, lock.DefaultLockID, auxKey}, &held)
	return held, err
}

type recoveryTestResources struct {
	holder, control, probe net.Conn
	backend                recoveryBackend
	children               []*productionTestChild
}

func (r *recoveryTestResources) closeSessions(ctx context.Context, t *testing.T, od *pgx.Conn) bool {
	t.Helper()
	if r.backend.pid != 0 && ctx.Err() == nil {
		query, cancel := context.WithTimeout(ctx, time.Second)
		_, err := r.backend.terminate(query, od)
		cancel()
		if err != nil {
			t.Errorf("terminate holder %d: %v", r.backend.pid, err)
		}
	}
	for _, socket := range []net.Conn{r.holder, r.control, r.probe} {
		if socket != nil {
			_ = socket.Close()
		}
	}
	if r.backend.pid == 0 {
		return true
	}
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		exists, err := r.backend.exists(ctx, od)
		if err == nil && !exists {
			return true
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	t.Errorf("holder backend %d removal was not confirmed: %v", r.backend.pid, ctx.Err())
	return false
}

func requireRecoveryJournalDDL(ctx context.Context, t *testing.T, conn *pgx.Conn) {
	t.Helper()
	const query = `
 WITH journal AS (
   SELECT c.oid, c.relkind, c.relowner, n.oid AS schema_oid, n.nspowner
   FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
   WHERE n.nspname='apps' AND c.relname='goose_db_version'
 ), journal_columns AS (
   SELECT a.attnum, a.attname::text, a.atttypid, a.atttypmod, a.attnotnull, a.attidentity::text,
          a.attgenerated::text, pg_get_expr(d.adbin, d.adrelid) AS default_expr
   FROM journal j JOIN pg_attribute a ON a.attrelid=j.oid
   LEFT JOIN pg_attrdef d ON d.adrelid=a.attrelid AND d.adnum=a.attnum
   WHERE a.attnum>0 AND NOT a.attisdropped
 ), expected AS (
   VALUES
     (1::smallint, 'id', 'integer'::regtype::oid, -1, true, 'd', '', NULL::text),
     (2::smallint, 'version_id', 'bigint'::regtype::oid, -1, true, '', '', NULL),
     (3::smallint, 'is_applied', 'boolean'::regtype::oid, -1, true, '', '', NULL),
     (4::smallint, 'tstamp', 'timestamp without time zone'::regtype::oid, -1, true, '', '', 'now()')
 )
 SELECT pg_get_userbyid(j.nspowner)='process_migrator',
        j.relkind='r' AND pg_get_userbyid(j.relowner)='process_migrator',
        (SELECT count(*) FROM journal_columns)=4
          AND NOT EXISTS (SELECT * FROM expected EXCEPT SELECT * FROM journal_columns),
        EXISTS (SELECT FROM pg_constraint p JOIN journal_columns a ON a.attname='id'
                WHERE p.conrelid=j.oid AND p.contype='p' AND p.conkey=ARRAY[a.attnum] AND p.convalidated
                  AND NOT p.condeferrable),
        EXISTS (SELECT FROM pg_class s JOIN pg_sequence seq ON seq.seqrelid=s.oid
                JOIN pg_depend dep ON dep.objid=s.oid AND dep.classid='pg_class'::regclass AND dep.objsubid=0
                JOIN journal_columns a ON a.attname='id'
                WHERE s.relnamespace=j.schema_oid AND s.relname='goose_db_version_id_seq' AND s.relkind='S'
                  AND s.relowner=j.relowner AND seq.seqtypid='integer'::regtype
                  AND dep.refclassid='pg_class'::regclass AND dep.refobjid=j.oid
                  AND dep.refobjsubid=a.attnum AND dep.deptype='i')
 FROM journal j`
	var schemaOwnerOK, tableOwnerOK, columnsOK, primaryKeyOK, identitySequenceOK bool
	if err := observeProcessRow(ctx, conn, query, nil, &schemaOwnerOK, &tableOwnerOK, &columnsOK, &primaryKeyOK, &identitySequenceOK); err != nil {
		t.Fatalf("read initial Goose journal DDL: %v", err)
	}
	if !schemaOwnerOK || !tableOwnerOK || !columnsOK || !primaryKeyOK || !identitySequenceOK {
		t.Fatalf("unexpected Goose journal DDL: schema owner=%v, table and owner=%v, columns and defaults=%v, primary key=%v, identity sequence=%v",
			schemaOwnerOK, tableOwnerOK, columnsOK, primaryKeyOK, identitySequenceOK)
	}
}

func snapshotRecoverySchema(ctx context.Context, t *testing.T, conn *pgx.Conn) string {
	t.Helper()
	const query = `
 SELECT jsonb_build_object(
   'journal', (SELECT jsonb_agg(to_jsonb(j) ORDER BY id) FROM apps.goose_db_version j),
   'sequence', (
     SELECT jsonb_build_object(
       'last_value', last_value,
       'log_cnt', log_cnt,
       'is_called', is_called
     )
     FROM apps.goose_db_version_id_seq
   ),
   'schema', (SELECT to_jsonb(n) FROM pg_namespace n WHERE nspname='apps'),
   'relations', (SELECT jsonb_agg(to_jsonb(c) ORDER BY c.oid) FROM pg_class c WHERE c.relnamespace='apps'::regnamespace),
   'columns', (SELECT jsonb_agg(to_jsonb(a) ORDER BY attnum) FROM pg_attribute a WHERE attrelid='apps.goose_db_version'::regclass AND attnum>0),
   'defaults', (SELECT jsonb_agg(pg_get_expr(adbin,adrelid) ORDER BY adnum) FROM pg_attrdef WHERE adrelid='apps.goose_db_version'::regclass),
   'constraints', (SELECT jsonb_agg(pg_get_constraintdef(oid) ORDER BY conname) FROM pg_constraint WHERE conrelid='apps.goose_db_version'::regclass),
   'links_absent', to_regclass('apps.client_links') IS NULL
 )::text`
	var snapshot string
	if err := observeProcessRow(ctx, conn, query, nil, &snapshot); err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func runTCPDisconnectRecovery(ctx context.Context, t *testing.T, od *pgx.Conn, odDSN string, cfg config.Config,
	resources *recoveryTestResources, start func(context.Context) *productionTestChild,
	waitDrain, noHTTP func(context.Context, *testing.T), await func(context.Context, *testing.T, <-chan error, time.Duration, bool)) {
	t.Helper()
	waitDrainAndSetup := func() (string, string, int64) {
		setup, cancel := context.WithTimeout(ctx, 7*time.Second)
		defer cancel()
		waitDrain(setup, t)
		if _, err := od.Exec(setup, "DROP SCHEMA apps CASCADE; CREATE SCHEMA apps AUTHORIZATION process_migrator"); err != nil {
			t.Fatal(err)
		}
		connConfig := od.Config()
		connConfig.User, connConfig.Password = cfg.DB.User, cfg.DB.Password
		connConfig.RuntimeParams["search_path"] = "apps"
		func() {
			sqlDB := stdlib.OpenDB(*connConfig)
			defer sqlDB.Close()
			provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.Files, goose.WithTableName("apps.goose_db_version"))
			if err != nil {
				t.Fatal(err)
			}
			hasPendingCtx, cancelHasPending := context.WithTimeout(setup, time.Second)
			pending, err := provider.HasPending(hasPendingCtx)
			cancelHasPending()
			if err != nil || !pending {
				t.Fatalf("expected pending embedded migrations: %v", err)
			}
		}()
		requireRecoveryJournalDDL(setup, t, od)
		var versions []int64
		var applied, linksAbsent bool
		var initial string
		if err := observeProcessRow(setup, od, "SELECT array_agg(version_id ORDER BY id), bool_and(is_applied), to_regclass('apps.client_links') IS NULL FROM apps.goose_db_version", nil, &versions, &applied, &linksAbsent); err != nil || !slices.Equal(versions, []int64{0}) || !applied || !linksAbsent {
			t.Fatalf("unexpected initial migration state: versions=%v applied=%v linksAbsent=%v: %v", versions, applied, linksAbsent, err)
		}
		if err := observeProcessRow(setup, od, recoveryJournal, nil, &initial); err != nil {
			t.Fatal(err)
		}
		snapshot := snapshotRecoverySchema(setup, t, od)
		control, err := pgx.Connect(setup, odDSN)
		if err != nil {
			t.Fatal(err)
		}
		resources.control = control.PgConn().Conn()
		var auxKey int64
		for setup.Err() == nil {
			key, err := rand.Int(rand.Reader, big.NewInt(1<<63-1))
			if err != nil {
				t.Fatal(err)
			}
			auxKey = key.Int64() + 1
			if auxKey == lock.DefaultLockID {
				continue
			}
			var acquired bool
			if err := control.QueryRow(setup, "SELECT pg_try_advisory_lock($1::bigint)", auxKey).Scan(&acquired); err != nil {
				t.Fatal(err)
			}
			if acquired {
				break
			}
		}
		if setup.Err() != nil {
			t.Fatal(setup.Err())
		}
		holder, err := pgx.Connect(setup, odDSN)
		if err != nil {
			t.Fatal(err)
		}
		wire := holder.PgConn().Frontend()
		resources.holder = holder.PgConn().Conn()
		resources.backend = readRecoveryBackend(setup, t, holder)
		resources.backend.requireSameDatabase(t, readRecoveryBackend(setup, t, od))
		resources.backend.requireSameDatabase(t, readRecoveryBackend(setup, t, control))
		if _, err := holder.Exec(setup, "SET client_connection_check_interval=0; SET statement_timeout='90s'"); err != nil {
			t.Fatal(err)
		}
		var acquired bool
		if err := holder.QueryRow(setup, "SELECT pg_try_advisory_lock($1::bigint)", lock.DefaultLockID).Scan(&acquired); err != nil || !acquired {
			t.Fatalf("acquire Goose lock: acquired=%v err=%v", acquired, err)
		}
		deadline, _ := setup.Deadline()
		if err := resources.holder.SetWriteDeadline(deadline); err != nil {
			t.Fatal(err)
		}
		// Simple protocol avoids pgx cancellation and leaves the backend waiting on control.
		wire.Send(&pgproto3.Query{String: fmt.Sprintf("SELECT pg_advisory_lock(%d)", auxKey)})
		if err := wire.Flush(); err != nil {
			t.Fatal(err)
		}
		pollStage(setup, t, func(query context.Context) bool {
			held, err := resources.backend.holdsLocks(query, od, auxKey)
			return err == nil && held
		})
		if err := resources.holder.Close(); err != nil {
			t.Fatal(err)
		}
		resources.holder = nil
		pollStage(setup, t, func(query context.Context) bool {
			held, err := resources.backend.holdsLocks(query, od, auxKey)
			return err == nil && held
		})
		return snapshot, initial, auxKey
	}
	snapshot, initial, auxKey := waitDrainAndSetup()
	func() {
		attempt, cancel := context.WithTimeout(ctx, 40*time.Second)
		defer cancel()
		noHTTP(attempt, t)
		started := time.Now()
		child := start(attempt)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		observed := false
		for {
			select {
			case err := <-child.result:
				var exit *exec.ExitError
				if attempt.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != 1 || time.Since(started) < 30*time.Second || !observed {
					t.Fatalf("expected lock timeout after an observed Goose lock query: exit=%v elapsed=%s observed=%v context=%v", err, time.Since(started), observed, attempt.Err())
				}
				log, err := os.ReadFile(child.logPath)
				if err != nil {
					t.Fatal(err)
				}
				category := false
				for _, line := range strings.Split(string(log), "\n") {
					category = category || strings.HasSuffix(line, ": OD migration: lock wait timeout")
				}
				if !category || strings.Contains(string(log), "http server listening") {
					t.Fatalf("unexpected lock timeout log:\n%s", log)
				}
				noHTTP(attempt, t)
				return
			case <-ticker.C:
				noHTTP(attempt, t)
				if !observed {
					err := observeProcessRow(attempt, od, "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE datid=$1 AND usename='process_migrator' AND backend_type='client backend' AND query LIKE '%pg_try_advisory_lock%')", []any{resources.backend.datid}, &observed)
					if err != nil {
						t.Fatalf("observe child lock query: %v", err)
					}
				}
			case <-attempt.Done():
				t.Fatalf("waiting for second process: %v", attempt.Err())
			}
		}
	}()
	func() {
		check, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		waitDrain(check, t)
		if snapshotRecoverySchema(check, t, od) != snapshot {
			t.Fatal("failed startup changed OD schema or journal")
		}
		held, err := resources.backend.holdsLocks(check, od, auxKey)
		if err != nil || !held {
			t.Fatalf("holder did not preserve both lock records: %v", err)
		}
	}()
	func() {
		release, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if sent, err := resources.backend.terminate(release, od); err != nil || !sent {
			t.Fatalf("guarded terminate failed: sent=%v err=%v", sent, err)
		}
		pollStage(release, t, func(query context.Context) bool {
			exists, err := resources.backend.exists(query, od)
			return err == nil && !exists
		})
		pollStage(release, t, func(query context.Context) bool {
			var absent bool
			err := observeProcessRow(query, od, "SELECT NOT EXISTS (SELECT FROM pg_locks WHERE pid=$1 AND database=$2 AND locktype='advisory' AND objsubid=1 AND classid::bigint=$3::bigint >> 32 AND objid::bigint=($3::bigint & 4294967295) AND granted)", []any{resources.backend.pid, resources.backend.datid, lock.DefaultLockID}, &absent)
			return err == nil && absent
		})
		probe, err := pgx.Connect(release, odDSN)
		if err != nil {
			t.Fatal(err)
		}
		resources.probe = probe.PgConn().Conn()
		resources.backend.requireSameDatabase(t, readRecoveryBackend(release, t, probe))
		for _, sql := range []string{"SELECT pg_try_advisory_lock($1::bigint)", "SELECT pg_advisory_unlock($1::bigint)"} {
			var ok bool
			if err := probe.QueryRow(release, sql, lock.DefaultLockID).Scan(&ok); err != nil || !ok {
				t.Fatalf("Goose lock probe %s: got %v, err=%v", sql, ok, err)
			}
		}
		if err := resources.probe.Close(); err != nil {
			t.Fatal(err)
		}
		resources.probe = nil
		if err := resources.control.Close(); err != nil {
			t.Fatal(err)
		}
		resources.control = nil
		resources.backend = recoveryBackend{}
	}()
	recovery := start(ctx)
	requireProcessResponse(t, ctx, recovery.result, cfg.Server.Addr, "/healthz", http.StatusOK, map[string]string{"status": "ok"})
	func() {
		check, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		var versions []int64
		var applied, schemaOK bool
		var zero string
		query := `SELECT array_agg(version_id ORDER BY id), bool_and(is_applied),
   (SELECT jsonb_agg(to_jsonb(j) ORDER BY id)::text FROM apps.goose_db_version j WHERE version_id=0),
   EXISTS (SELECT FROM pg_attribute WHERE attrelid='apps.client_links'::regclass AND attname='site_id' AND NOT attisdropped AND atttypid='bigint'::regtype AND attnotnull)
   AND EXISTS (SELECT FROM pg_constraint WHERE conrelid='apps.client_links'::regclass AND conname='uq_client_links_site_id' AND contype='u' AND pg_get_constraintdef(oid)='UNIQUE (site_id)')
   AND NOT EXISTS (SELECT FROM pg_constraint WHERE conrelid='apps.client_links'::regclass AND conname='chk_client_links_site_id_not_empty')
   AND (SELECT count(*) FROM pg_constraint WHERE conrelid='apps.client_links'::regclass AND contype='c' AND convalidated AND conname IN ('chk_client_links_confirmation_consistency','chk_client_links_confirmation_codes'))=2
   AND NOT EXISTS (SELECT FROM apps.client_links)
   FROM apps.goose_db_version`
		if err := observeProcessRow(check, od, query, nil, &versions, &applied, &zero, &schemaOK); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(versions, []int64{0, 20261109141005, 20261121180000, 20261122120000, 20261207120000}) || !applied || zero != initial || !schemaOK {
			t.Fatalf("unexpected recovery data: versions=%v applied=%v original zero=%v schema valid=%v", versions, applied, zero == initial, schemaOK)
		}
	}()
	if err := recovery.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	await(ctx, t, recovery.result, 15*time.Second, true)
	drain, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	noHTTP(drain, t)
	waitDrain(drain, t)
}

func processDBRoute(parent context.Context, t *testing.T, cfg config.DBConfig) (config.DBConfig, func()) {
	t.Helper()
	upstream := net.JoinHostPort(cfg.Host, cfg.Port)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		var connections sync.WaitGroup
		defer connections.Wait()
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			connections.Go(func() {
				defer client.Close()
				dialer := net.Dialer{Timeout: time.Second}
				server, err := dialer.DialContext(ctx, "tcp4", upstream)
				if err != nil {
					return
				}
				defer server.Close()
				closePair := func() {
					_ = client.Close()
					_ = server.Close()
				}
				stop := context.AfterFunc(ctx, closePair)
				defer stop()
				copied := make(chan struct{})
				go func() {
					defer close(copied)
					_, _ = io.Copy(server, client)
					closePair()
				}()
				_, _ = io.Copy(client, server)
				closePair()
				<-copied
			})
		}
	}()
	disconnect := func() {
		_ = listener.Close()
		cancel()
		wait, stop := context.WithTimeout(parent, time.Second)
		defer stop()
		select {
		case <-done:
		case <-wait.Done():
			t.Error("TCP proxy did not drain within its deadline")
		}
	}
	t.Cleanup(disconnect)
	cfg.Host, cfg.Port, err = net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return cfg, disconnect
}

func processDBSession(t *testing.T, ctx context.Context, admin *pgx.Conn, user string) bool {
	t.Helper()
	query, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var connected bool
	err := admin.QueryRow(query, "SELECT EXISTS (SELECT FROM pg_stat_activity WHERE usename=$1 AND client_addr IS NOT NULL)", user).Scan(&connected)
	if err != nil {
		t.Fatal(err)
	}
	return connected
}

func requireProcessResponse(t *testing.T, ctx context.Context, result <-chan error, address, path string, wantStatus int, wantBody map[string]string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	client := http.Client{Timeout: 3 * time.Second}
	var last string
	for {
		select {
		case err := <-result:
			t.Fatalf("process exited during GET %s: %v", path, err)
		default:
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)
		if err == nil {
			var body map[string]string
			err = json.NewDecoder(res.Body).Decode(&body)
			res.Body.Close()
			if err == nil && res.StatusCode == wantStatus && maps.Equal(body, wantBody) {
				t.Logf("GET %s: HTTP %d", path, res.StatusCode)
				return
			}
			last = fmt.Sprintf("HTTP %d, JSON %v, decode error %v", res.StatusCode, body, err)
		} else {
			last = err.Error()
		}
		select {
		case <-ctx.Done():
			t.Fatalf("GET %s: got %s, want HTTP %d and JSON %v", path, last, wantStatus, wantBody)
		case err := <-result:
			t.Fatalf("process exited during GET %s: %v", path, err)
		case <-ticker.C:
		}
	}
}

func assertLinkPrivileges(t *testing.T, ctx context.Context, od *pgx.Conn, table string, reads, writes []string) {
	t.Helper()
	var tableSelect, tableInsert bool
	err := od.QueryRow(ctx, "SELECT has_table_privilege('process_runtime',$1,'SELECT'), has_table_privilege('process_runtime',$1,'INSERT')", table).Scan(&tableSelect, &tableInsert)
	if err != nil || tableSelect || tableInsert {
		t.Fatalf("%s table privileges: SELECT=%v INSERT=%v: %v", table, tableSelect, tableInsert, err)
	}
	rows, err := od.Query(ctx, `SELECT attname::text,
	    has_column_privilege('process_runtime', attrelid, attnum, 'SELECT'),
	    has_column_privilege('process_runtime', attrelid, attnum, 'INSERT')
	    FROM pg_attribute WHERE attrelid = $1::text::regclass AND attnum > 0 AND NOT attisdropped
	    ORDER BY attname::text COLLATE "C"`, table)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var gotReads, gotWrites []string
	for rows.Next() {
		var col string
		var read, write bool
		if err := rows.Scan(&col, &read, &write); err != nil {
			t.Fatal(err)
		}
		if read {
			gotReads = append(gotReads, col)
		}
		if write {
			gotWrites = append(gotWrites, col)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(gotReads, slices.Sorted(slices.Values(reads))) || !slices.Equal(gotWrites, slices.Sorted(slices.Values(writes))) {
		t.Fatalf("%s effective SELECT=%v INSERT=%v, want SELECT=%v INSERT=%v", table, gotReads, gotWrites, reads, writes)
	}
}

func poll(ctx context.Context, t *testing.T, ready func(context.Context) bool) {
	t.Helper()
	pollStage(ctx, t, func(stage context.Context) bool {
		query, cancel := context.WithTimeout(stage, time.Second)
		found := ready(query)
		cancel()
		return found
	})
}

func pollStage(ctx context.Context, t *testing.T, ready func(context.Context) bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	ticker := time.NewTicker(15 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if ready(ctx) && ctx.Err() == nil {
			return
		}
		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
	t.Fatalf("condition did not become true: %v", ctx.Err())
}

func responseCode(ctx context.Context, address, path string) int {
	client := http.Client{Timeout: 400 * time.Millisecond}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+path, nil)
	if err != nil {
		return 0
	}
	res, err := client.Do(request)
	if err != nil {
		return 0
	}
	defer res.Body.Close()
	return res.StatusCode
}

func TestProductionEnvironment(t *testing.T) {
	t.Chdir(t.TempDir())
	for key, value := range map[string]string{
		"DB_TRANSPORT": config.TransportProduction, "SITE_SOURCE": config.SitePostgres, "CRM_SOURCE": config.CRMBitrix24,
		"WEBHOOK_URL": "https://example.invalid/rest/1/synthetic/", "PORT": "9876",
		"SITE_HOST": "site.invalid", "SITE_PORT": "1234", "SITE_NAME": "site", "SITE_USER": "site", "SITE_PASSWORD": "synthetic",
		"OD_HOST": "od.invalid", "OD_PORT": "4321", "OD_NAME": "od", "OD_USER": "od", "OD_PASSWORD": "synthetic",
	} {
		t.Setenv(key, value)
	}
	for _, withFile := range []bool{false, true} {
		if withFile {
			if err := os.WriteFile(".env", []byte("SITE_HOST=dotenv.invalid\nOD_PASSWORD=dotenv-marker\n"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		cfg, err := loadServerConfig()
		if err != nil || cfg.Server.Addr != "127.0.0.1:8080" || cfg.SiteDB.Host != "site.invalid" {
			t.Fatalf("production config: %v", err)
		}
	}
	if err := os.Unsetenv("OD_PASSWORD"); err != nil {
		t.Fatal(err)
	}
	if _, err := loadServerConfig(); err == nil || err.Error() != "OD_PASSWORD is required" {
		t.Fatalf("dotenv fallback: %v", err)
	}
}

func TestLocalDotenv(t *testing.T) {
	for _, key := range []string{"DB_TRANSPORT", "PORT", "DB_HOST", "DB_PORT", "DB_NAME", "DB_USER", "DB_PASSWORD", "CRM_PATH", "SITE_PATH"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("SITE_SOURCE", config.SiteCSV)
	t.Setenv("CRM_SOURCE", config.CRMCSV)
	t.Chdir(t.TempDir())
	if err := os.WriteFile(".env", []byte("DB_TRANSPORT=production-direct\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadServerConfig(); err == nil || !strings.Contains(err.Error(), "process environment") {
		t.Fatalf("dotenv profile: %v", err)
	}
	if err := os.Unsetenv("DB_TRANSPORT"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(".env", []byte("PORT=9876\nDB_HOST=synthetic\nDB_PORT=5432\nDB_NAME=synthetic\nDB_USER=synthetic\nDB_PASSWORD=synthetic\nCRM_PATH=synthetic\nSITE_PATH=synthetic\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := loadServerConfig()
	if err != nil || cfg.DBTransport != config.TransportDirect || cfg.Server.Addr != ":9876" || cfg.DB.Host != "synthetic" {
		t.Fatalf("local dotenv: %v", err)
	}
}

func TestProductionForbiddenPGEnvironmentStartup(t *testing.T) {
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(name, "PG") {
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}

	const valueMarker = "synthetic-pgpassword-value"
	const webhookMarker = "synthetic-webhook-token"
	cfg := config.Config{
		DBTransport:        config.TransportProduction,
		CRMSource:          config.CRMBitrix24,
		Bitrix24WebhookURL: "https://example.invalid/rest/1/" + webhookMarker + "/",
		SiteSource:         config.SitePostgres,
		SiteDB: config.DBConfig{
			Host: "site.invalid", Port: "5432", Name: "site",
			User: "synthetic-site-user", Password: "synthetic-site-password",
			SSLMode: "synthetic-invalid-sslmode",
		},
	}
	for _, tc := range []struct {
		name, value, want string
		present           bool
	}{
		{name: "empty", present: true, want: "open pools: PGPASSWORD must be unset"},
		{name: "nonempty", present: true, value: valueMarker, want: "open pools: PGPASSWORD must be unset"},
		{name: "absent", want: "open pools: failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.present {
				t.Setenv("PGPASSWORD", tc.value)
			}
			err := runConfigured(t.Context(), cfg)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("startup error did not match %q", tc.want)
			}
			wantName := ""
			if tc.present {
				wantName = "PGPASSWORD"
			}
			if name, ok := db.ForbiddenPGEnvName(err); name != wantName || ok != tc.present {
				t.Fatal("unexpected forbidden PG environment error classification")
			}

			var output strings.Builder
			slog.New(slog.NewTextHandler(&output, nil)).Error("server stopped with error", "error", err)
			log := output.String()
			if !strings.HasSuffix(log, fmt.Sprintf(" error=%q\n", tc.want)) {
				t.Fatal("unexpected startup log error field")
			}
			for _, marker := range []string{
				valueMarker, webhookMarker, "postgres://", cfg.SiteDB.Host,
				cfg.SiteDB.User, cfg.SiteDB.Password, cfg.SiteDB.SSLMode,
				"invalid database connection configuration",
			} {
				if strings.Contains(log, marker) {
					t.Fatal("startup log exposed internal error details")
				}
			}
		})
	}
	if name, ok := db.ForbiddenPGEnvName(errors.New("PGPASSWORD must be unset")); name != "" || ok {
		t.Fatal("plain text error was classified as a forbidden PG environment error")
	}
}

func TestProductionStartupError(t *testing.T) {
	original := &startupTestCause{errors.New("synthetic SQL DSN credential response-body")}
	p := &productionDBs{}
	err := p.phase(t.Context(), "OD migration", time.Second, func(context.Context) error { return fmt.Errorf("wrapped: %w", original) })
	var got *startupTestCause
	if !errors.Is(err, original) || !errors.As(err, &got) || got != original || err.Error() != "OD migration: failed" {
		t.Fatalf("unexpected startup error: %v", err)
	}
	var output strings.Builder
	slog.New(slog.NewTextHandler(&output, nil)).Error("server stopped with error", "error", err)
	if strings.Contains(output.String(), "synthetic") || !strings.Contains(output.String(), "OD migration: failed") {
		t.Fatal("unsafe startup logging")
	}
}

type startupTestCause struct{ error }

func TestProductionPhaseTransition(t *testing.T) {
	if openPoolsTimeout != 30*time.Second || migrationTimeout != 120*time.Second || finalPingTimeout != 5*time.Second || shutdownTimeout != 10*time.Second {
		t.Fatal("unexpected production budgets")
	}
	var p productionDBs
	var completed context.Context
	if err := p.phase(t.Context(), "open pools", time.Second, func(ctx context.Context) error {
		completed = ctx
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(completed.Err(), context.Canceled) {
		t.Fatal("completed phase context is still live")
	}
	if err := p.phase(t.Context(), "OD migration", 50*time.Millisecond, func(ctx context.Context) error {
		<-ctx.Done()
		return context.Canceled
	}); err == nil || err.Error() != "OD migration: phase deadline" || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("wrong startup error: %v", err)
	}
}
