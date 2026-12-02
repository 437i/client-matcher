package db

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pressly/goose/v3/lock"
)

const (
	tryGooseLock = "SELECT pg_try_advisory_lock($1::bigint)"
	unlockGoose  = "SELECT pg_advisory_unlock($1::bigint)"
)

type advisoryLockSession struct {
	database        string
	datID           uint32
	pid             int32
	backendStart    time.Time
	postmasterStart time.Time
}

func openAdvisoryLockProbe(t *testing.T, ctx context.Context, source *pgx.Conn, admin *pgxpool.Pool) (*pgx.Conn, advisoryLockSession) {
	t.Helper()
	const identityQuery = "SELECT current_database(), d.oid, a.pid, a.backend_start, pg_postmaster_start_time() " +
		"FROM pg_catalog.pg_stat_activity a JOIN pg_catalog.pg_database d ON d.oid = a.datid " +
		"WHERE a.pid = pg_backend_pid() AND d.datname = current_database()"
	readIdentity := func(conn *pgx.Conn) advisoryLockSession {
		var id advisoryLockSession
		if err := conn.QueryRow(ctx, identityQuery).Scan(&id.database, &id.datID, &id.pid, &id.backendStart, &id.postmasterStart); err != nil {
			t.Fatalf("read PostgreSQL session identity: %v", err)
		}
		return id
	}
	session := readIdentity(source)
	cfg := admin.Config().ConnConfig
	cfg.Database = session.database
	probe, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect direct advisory-lock probe: %v", err)
	}
	// A dedicated physical connection releases any probe lock on disconnect,
	// even if the test exits before pg_advisory_unlock can run.
	t.Cleanup(func() { _ = probe.PgConn().Conn().Close() })
	direct := readIdentity(probe)
	if direct.database != session.database || direct.datID != session.datID || !direct.postmasterStart.Equal(session.postmasterStart) || direct.pid == session.pid {
		t.Fatalf("direct probe and source have incompatible PostgreSQL identities: probe=%+v source=%+v", direct, session)
	}
	var sameServer bool
	err = probe.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_catalog.pg_stat_activity WHERE pid=$1 AND backend_start=$2 AND datid=$3 AND datname=$4)",
		session.pid, session.backendStart, session.datID, session.database).Scan(&sameServer)
	if err != nil || !sameServer {
		t.Fatalf("direct probe cannot see the source PostgreSQL session: %v", err)
	}
	return probe, session
}

func (s advisoryLockSession) holdsGooseLock(ctx context.Context, probe *pgx.Conn, state string) (bool, error) {
	// PostgreSQL splits the bigint key into high and low 32-bit words and sets objsubid to 1.
	const query = "SELECT EXISTS (SELECT FROM pg_catalog.pg_locks l JOIN pg_catalog.pg_stat_activity a USING (pid) " +
		"WHERE l.locktype='advisory' AND l.granted AND l.database=$1 AND l.pid=$2 AND a.backend_start=$3 " +
		"AND l.classid::bigint=(($4::bigint >> 32) & 4294967295) AND l.objid::bigint=($4::bigint & 4294967295) " +
		"AND l.objsubid=1 AND ($5::text='' OR a.state=$5))"
	var held bool
	err := probe.QueryRow(ctx, query, s.datID, s.pid, s.backendStart, lock.DefaultLockID, state).Scan(&held)
	return held, err
}

func requireGooseLockResult(t *testing.T, ctx context.Context, conn *pgx.Conn, query string, want bool) {
	t.Helper()
	var got bool
	if err := conn.QueryRow(ctx, query, lock.DefaultLockID).Scan(&got); err != nil || got != want {
		t.Fatalf("%s: got %t, want %t: %v", query, got, want, err)
	}
}

func requireGooseLockReleased(t *testing.T, ctx context.Context, probe *pgx.Conn, session advisoryLockSession) {
	t.Helper()
	eventually(t, ctx, func() bool {
		held, err := session.holdsGooseLock(ctx, probe, "")
		return err == nil && !held
	})
	requireGooseLockResult(t, ctx, probe, tryGooseLock, true)
	requireGooseLockResult(t, ctx, probe, unlockGoose, true)
}

func TestPgBouncerSessionReset(t *testing.T) {
	if os.Getenv("CLIENT_MATCHER_DIRECT_RESET_INTEGRATION") != "1" {
		t.Skip("requires disposable OD and PgBouncer with isolated session pools on loopback")
	}
	clearPGEnvironment(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	admin := testAdmin(t, ctx, 55416, 160015)
	for _, tc := range []struct {
		name          string
		port          int
		clean, reused bool
	}{
		{"reset_clean", 56416, true, true}, {"reset_empty", 56417, false, true}, {"reset_partial", 56418, false, true}, {"reset_error", 56419, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			open := func() *pgx.Conn {
				t.Helper()
				conn, err := pgx.Connect(ctx, fmt.Sprintf("postgres://reset_probe:synthetic@127.0.0.1:%d/%s?sslmode=disable&default_query_exec_mode=exec", tc.port, tc.name))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = conn.PgConn().Conn().Close() })
				return conn
			}
			baseline := open()
			var path string
			if err := baseline.QueryRow(ctx, "SHOW search_path").Scan(&path); err != nil {
				t.Fatal(err)
			}
			probe, session := openAdvisoryLockProbe(t, ctx, baseline, admin)
			const identity = "SELECT pid, backend_start FROM pg_stat_activity WHERE pid=pg_backend_pid()"
			t.Cleanup(func() {
				cleanup, stop := context.WithTimeout(context.Background(), 3*time.Second)
				defer stop()
				if _, err := admin.Exec(cleanup, "SELECT pg_terminate_backend($1)", session.pid); err != nil {
					t.Error(err)
				}
			})
			if _, err := baseline.Exec(ctx, "SET search_path TO pg_catalog; CREATE TEMP TABLE apply_reset_marker(id int)"); err != nil {
				t.Fatal(err)
			}
			requireGooseLockResult(t, ctx, baseline, tryGooseLock, true)
			if held, err := session.holdsGooseLock(ctx, probe, ""); err != nil || !held {
				t.Fatalf("expected granted lock: %v", err)
			}
			requireGooseLockResult(t, ctx, probe, tryGooseLock, false)
			if err := baseline.PgConn().Conn().Close(); err != nil {
				t.Fatal(err)
			}
			next := open()
			var nextPID int32
			var nextStart time.Time
			if err := next.QueryRow(ctx, identity).Scan(&nextPID, &nextStart); err != nil {
				t.Fatal(err)
			}
			if reused := session.pid == nextPID && session.backendStart.Equal(nextStart); reused != tc.reused {
				t.Fatalf("session reused=%t, want %t", reused, tc.reused)
			}
			if tc.clean {
				requireGooseLockReleased(t, ctx, probe, session)
			}
			requireValue[bool](t, ctx, next, "SELECT to_regclass('pg_temp.apply_reset_marker') IS NULL", tc.clean)
			if tc.clean {
				requireValue[string](t, ctx, next, "SHOW search_path", path)
			} else {
				requireValue[string](t, ctx, next, "SHOW search_path", "pg_catalog")
				requireGooseLockResult(t, ctx, next, unlockGoose, true)
				requireGooseLockReleased(t, ctx, probe, session)
			}
			if err := next.Close(ctx); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestODLockAfterTCPAbort(t *testing.T) {
	if os.Getenv("CLIENT_MATCHER_DIRECT_RESET_INTEGRATION") != "1" {
		t.Skip("requires disposable OD and PgBouncer session pool on loopback")
	}
	clearPGEnvironment(t)
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	admin := testAdmin(t, ctx, 55416, 160015)
	for _, tc := range []struct {
		name, port, database string
		busy                 bool
	}{
		{"direct_idle", "55416", "postgres", false}, {"direct_busy", "55416", "postgres", true},
		{"session_busy", "56416", "reset_clean", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testDBConfig("reset_probe")
			cfg.Port, cfg.Name = tc.port, tc.database
			conn, err := pgx.Connect(ctx, connString(cfg))
			if err != nil {
				t.Fatal(err)
			}
			socket := conn.PgConn().Conn()
			t.Cleanup(func() { _ = socket.Close() })
			probe, session := openAdvisoryLockProbe(t, ctx, conn, admin)
			requireGooseLockResult(t, ctx, conn, tryGooseLock, true)
			if held, err := session.holdsGooseLock(ctx, probe, ""); err != nil || !held {
				t.Fatalf("expected granted lock: %v", err)
			}
			requireGooseLockResult(t, ctx, probe, tryGooseLock, false)
			if tc.busy {
				// Send SQL without pgx's automatic cancellation on I/O errors.
				wire := conn.PgConn().Frontend()
				wire.Send(&pgproto3.Query{String: "SELECT pg_sleep(2)"})
				if err := wire.Flush(); err != nil {
					t.Fatal(err)
				}
			}
			observe := func(state string) bool {
				found, err := session.holdsGooseLock(ctx, probe, state)
				return err == nil && found
			}
			state := "idle"
			if tc.busy {
				state = "active"
			}
			eventually(t, ctx, func() bool { return observe(state) })
			started := time.Now()
			if err := socket.Close(); err != nil {
				t.Fatal(err)
			}
			if tc.name == "direct_busy" && !observe("active") {
				t.Fatal("direct server released lock before the busy interval was observed")
			}
			eventually(t, ctx, func() bool {
				var exists bool
				return probe.QueryRow(ctx, "SELECT EXISTS(SELECT FROM pg_stat_activity WHERE pid=$1 AND backend_start=$2)", session.pid, session.backendStart).Scan(&exists) == nil && !exists
			})
			t.Logf("PostgreSQL session exited after %s", time.Since(started))
			requireGooseLockReleased(t, ctx, probe, session)
		})
	}
}
