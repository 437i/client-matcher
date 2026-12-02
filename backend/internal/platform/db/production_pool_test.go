package db

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3/lock"
)

func clearPGEnvironment(t *testing.T) {
	t.Helper()
	for _, name := range pgEnvironment {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
}

func TestProductionPoolSettings(t *testing.T) {
	clearPGEnvironment(t)
	site := testDBConfig("role/with@spaces ")
	site.Password = "pw:@/?#% &"
	site.Name = "db/with ?#%"
	od := testDBConfig("od")
	od.Host, od.Port = "::1", "55416"
	for _, tt := range []struct {
		apps       bool
		host, port string
	}{{false, site.Host, site.Port}, {true, od.Host, od.Port}} {
		input := site
		if tt.apps {
			input = od
		}
		pool, err := productionPoolConfig(input, &ConnectionOwner{}, tt.apps)
		if err != nil {
			t.Fatal(err)
		}
		cfg := pool.ConnConfig
		if cfg.Host != tt.host || strconv.Itoa(int(cfg.Port)) != tt.port || cfg.Database != input.Name || cfg.User != input.User || cfg.Password != input.Password || cfg.TLSConfig != nil || len(cfg.Fallbacks) != 0 || cfg.ConnectTimeout != 5*time.Second {
			t.Fatal("unexpected pgx connection settings")
		}
		if tt.apps && (pool.AfterConnect == nil || cfg.RuntimeParams["search_path"] != "") || !tt.apps && (pool.AfterConnect != nil || cfg.DefaultQueryExecMode != pgx.QueryExecModeExec) {
			t.Fatal("unexpected pgx pool settings")
		}
	}
	for _, name := range pgEnvironment {
		t.Run(name, func(t *testing.T) {
			for _, value := range []string{"", "synthetic-marker"} {
				t.Setenv(name, value)
				if _, err := productionPoolConfig(site, &ConnectionOwner{}, false); err == nil || err.Error() != name+" must be unset" {
					t.Fatalf("unexpected error: %v", err)
				}
			}
		})
	}
	t.Setenv("PGAPPNAME", "local-marker")
	local, err := newPoolConfig(site)
	if err != nil || local.ConnConfig.RuntimeParams["application_name"] != "local-marker" {
		t.Fatalf("local config: %v", err)
	}
}

func TestConnectionOwnerLateDial(t *testing.T) {
	var owner ConnectionOwner
	started := make(chan struct{})
	result := make(chan error, 1)
	left, right := net.Pipe()
	defer right.Close()
	go func() {
		_, err := owner.dial(t.Context(), "tcp", "test", func(ctx context.Context, _, _ string) (net.Conn, error) {
			close(started)
			<-ctx.Done()
			return left, nil
		})
		result <- err
	}()
	<-started
	owner.Close()
	owner.Close()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("late dial: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("pending dial remained blocked")
	}
	if _, err := right.Write([]byte{1}); err == nil {
		t.Fatal("late socket remained open")
	}
	if _, err := owner.dial(t.Context(), "tcp", "test", func(context.Context, string, string) (net.Conn, error) { t.Fatal("dial after abort"); return nil, nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("dial after abort: %v", err)
	}
}

func TestProductionPoolAbortHandshake(t *testing.T) {
	clearPGEnvironment(t)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := listener.(*net.TCPListener).SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	cfg := testDBConfig("synthetic")
	cfg.Port = strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	phase, cancel := context.WithCancel(t.Context())
	defer cancel()
	var owner ConnectionOwner
	owner.SetPhase(phase)
	pool, err := NewProductionPool(phase, cfg, &owner, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { owner.Close(); pool.Close() }()
	done := make(chan error, 1)
	go func() { done <- pool.Ping(phase) }()
	conn, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var packet [8]byte
	if _, err := io.ReadFull(conn, packet[:]); err != nil {
		t.Fatal(err)
	}
	cancel()
	owner.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("ping succeeded without PostgreSQL handshake")
		}
	case <-time.After(time.Second):
		t.Fatal("ping did not return after abort")
	}
	if _, err := io.Copy(io.Discard, conn); err != nil {
		t.Fatalf("startup socket did not close: %v", err)
	}
	start := time.Now()
	pool.Close()
	if time.Since(start) > time.Second {
		t.Fatal("pool did not close promptly")
	}
}

func TestProductionPoolAbortAfterConnect(t *testing.T) {
	clearPGEnvironment(t)
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := listener.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	phase, cancel := context.WithCancel(t.Context())
	defer cancel()
	var owner ConnectionOwner
	owner.SetPhase(phase)
	cfg := testDBConfig("synthetic")
	cfg.Port = strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	pool, err := NewProductionPool(phase, cfg, &owner, true)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { owner.Close(); pool.Close() }()
	// No Acquire or Ping is needed. MinConns creates resources independently.
	socket, err := listener.AcceptTCP()
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	if err := socket.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	backend := pgproto3.NewBackend(socket, socket)
	if _, err := backend.ReceiveStartupMessage(); err != nil {
		t.Fatal(err)
	}
	backend.Send(&pgproto3.AuthenticationOk{})
	backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	if err := backend.Flush(); err != nil {
		t.Fatal(err)
	}
	message, err := backend.Receive()
	query, ok := message.(*pgproto3.Query)
	if err != nil || !ok || query.String != "SET SESSION search_path TO apps" {
		t.Fatalf("AfterConnect: %T, %v", message, err)
	}
	start := time.Now()
	cancel()
	owner.Close()
	pool.Close()
	if _, err := io.Copy(io.Discard, socket); err != nil {
		t.Fatalf("AfterConnect socket stayed open: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("AfterConnect abort exceeded one second")
	}
}

func TestProductionPoolAbortCancelRequest(t *testing.T) {
	t.Run("ping", func(t *testing.T) { testPoolAbortCancelRequest(t, false) })
	t.Run("unlock", func(t *testing.T) { testPoolAbortCancelRequest(t, true) })
}

func testPoolAbortCancelRequest(t *testing.T, unlock bool) {
	clearPGEnvironment(t)
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := listener.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var owner ConnectionOwner
	cfg := testDBConfig("synthetic")
	cfg.Port = strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
	settings, err := productionPoolConfig(cfg, &owner, false)
	if err != nil {
		t.Fatal(err)
	}
	settings.MinConns, settings.MaxConns = 0, 1
	settings.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	pool, err := pgxpool.NewWithConfig(t.Context(), settings)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { owner.Close(); pool.Close() }()
	query, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan error, 1)
	var sqlDB *sql.DB
	if unlock {
		sqlDB = stdlib.OpenDBFromPool(pool)
		defer sqlDB.Close()
		base, err := lock.NewPostgresSessionLocker(lock.WithUnlockTimeout(1, 1))
		if err != nil {
			t.Fatal(err)
		}
		locker := migrationLocker{locker: base, up: query, unlockBudget: migrationUnlockTimeout}
		go func() {
			conn, err := sqlDB.Conn(query)
			if err == nil {
				err = errors.Join(locker.SessionUnlock(context.WithoutCancel(query), conn), conn.Close())
			}
			result <- err
		}()
	} else {
		go func() { result <- pool.Ping(query) }()
	}
	accept := func() (*net.TCPConn, *pgproto3.Backend) {
		t.Helper()
		conn, err := listener.AcceptTCP()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
			t.Fatal(err)
		}
		return conn, pgproto3.NewBackend(conn, conn)
	}
	mainSocket, backend := accept()
	if _, err := backend.ReceiveStartupMessage(); err != nil {
		t.Fatal(err)
	}
	backend.Send(&pgproto3.AuthenticationOk{})
	backend.Send(&pgproto3.BackendKeyData{ProcessID: 42, SecretKey: []byte{0, 0, 0, 1}})
	backend.Send(&pgproto3.ParameterStatus{Name: "standard_conforming_strings", Value: "on"})
	backend.Send(&pgproto3.ParameterStatus{Name: "client_encoding", Value: "UTF8"})
	backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	if err := backend.Flush(); err != nil {
		t.Fatal(err)
	}
	if message, err := backend.Receive(); err != nil {
		t.Fatal(err)
	} else if q, ok := message.(*pgproto3.Query); !ok || unlock && !strings.Contains(q.String, "pg_advisory_unlock") {
		t.Fatalf("expected blocked query, received %T", message)
	}
	cancel()
	cancelSocket, cancelBackend := accept()
	message, err := cancelBackend.ReceiveStartupMessage()
	if req, ok := message.(*pgproto3.CancelRequest); err != nil || !ok || req.ProcessID != 42 {
		t.Fatalf("expected CancelRequest for the blocked query: %T, %v", message, err)
	}
	started := time.Now()
	owner.Close()
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("blocked operation: %v", err)
	}
	if sqlDB != nil {
		if err := sqlDB.Close(); err != nil {
			t.Fatal(err)
		}
	}
	pool.Close()
	for _, socket := range []*net.TCPConn{mainSocket, cancelSocket} {
		if _, err := io.Copy(io.Discard, socket); err != nil {
			t.Fatalf("socket remained open: %v", err)
		}
	}
	if time.Since(started) > time.Second {
		t.Fatal("abort and pool close exceeded one second")
	}
}
