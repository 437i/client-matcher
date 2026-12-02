package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

type gooseStub struct {
	opened     int
	events     []gooseEvent
	mode       string
	firstFalse chan time.Time
}
type gooseEvent struct {
	query        string
	at, deadline time.Time
	session      int
}
type gooseConnector struct{ stub *gooseStub }
type gooseConn struct {
	stub    *gooseStub
	session int
}
type gooseBoolRow struct {
	value     bool
	delivered bool
	onClose   func()
}

func (c gooseConnector) Driver() driver.Driver                            { return c }
func (c gooseConnector) Connect(ctx context.Context) (driver.Conn, error) { return c.Open("") }
func (c gooseConnector) Open(string) (driver.Conn, error) {
	c.stub.opened++
	return &gooseConn{c.stub, c.stub.opened}, nil
}
func (c *gooseConn) Close() error { return nil }
func (c *gooseConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("unexpected Prepare")
}
func (c *gooseConn) Begin() (driver.Tx, error) { return nil, errors.New("unexpected Begin") }
func (c *gooseConn) record(ctx context.Context, query string) {
	deadline, _ := ctx.Deadline()
	c.stub.events = append(c.stub.events, gooseEvent{query, time.Now(), deadline, c.session})
}
func (c *gooseConn) ExecContext(ctx context.Context, q string, _ []driver.NamedValue) (driver.Result, error) {
	if strings.TrimSpace(q) != "SELECT 1;" {
		return nil, fmt.Errorf("unexpected Exec: %q", q)
	}
	c.record(ctx, "migration")
	return driver.RowsAffected(0), nil
}
func (c *gooseConn) QueryContext(ctx context.Context, q string, args []driver.NamedValue) (driver.Rows, error) {
	if len(args) != 1 || args[0].Value != int64(4097083626) {
		return nil, errors.New("unexpected advisory key")
	}
	switch q {
	case "SELECT pg_try_advisory_lock($1)":
		c.record(ctx, "lock")
		return &gooseBoolRow{value: c.stub.mode != "held"}, nil
	case "SELECT pg_advisory_unlock($1)":
		c.record(ctx, "unlock")
		if len(c.stub.events) == 3 {
			return &gooseBoolRow{onClose: func() { c.stub.firstFalse <- time.Now() }}, nil
		}
		if c.stub.mode == "blocked" {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return &gooseBoolRow{}, nil
	default:
		return nil, fmt.Errorf("unexpected Query: %q", q)
	}
}
func (*gooseBoolRow) Columns() []string { return []string{"result"} }
func (r *gooseBoolRow) Close() error {
	if r.onClose != nil {
		r.onClose()
		r.onClose = nil
	}
	return nil
}
func (r *gooseBoolRow) Next(dest []driver.Value) error {
	if r.delivered {
		return io.EOF
	}
	r.delivered = true
	dest[0] = r.value
	return nil
}

func gooseStubUp(ctx context.Context, s *gooseStub, lockBudget time.Duration) error {
	database := sql.OpenDB(gooseConnector{s})
	defer database.Close()
	base, err := lock.NewPostgresSessionLocker(lock.WithUnlockTimeout(1, 1))
	if err != nil {
		return err
	}
	provider, err := goose.NewProvider(goose.DialectPostgres, database, fstest.MapFS{
		"00001_test.sql": {Data: []byte(`-- +goose NO TRANSACTION
-- +goose Up
SELECT 1;
`)},
	}, goose.WithDisableVersioning(true), goose.WithLogger(goose.NopLogger()), goose.WithSessionLocker(&migrationLocker{base, ctx, lockBudget, migrationUnlockTimeout}))
	if err != nil {
		return err
	}
	_, err = provider.Up(ctx)
	return err
}

func TestGooseUnlockRetry(t *testing.T) {
	for _, mode := range []string{"false", "blocked", "canceled", "signal"} {
		t.Run(mode, func(t *testing.T) {
			const sigChild = "CLIENT_MATCHER_GOOSE_SIGNAL_CHILD"
			if mode == "signal" && os.Getenv(sigChild) == "" {
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGooseUnlockRetry$/^signal$")
				cmd.Env = append(os.Environ(), sigChild+"=1")
				if output, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("signal subprocess: %v: %s", err, output)
				}
				return
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if mode == "signal" {
				var stop context.CancelFunc
				ctx, stop = signal.NotifyContext(ctx, syscall.SIGTERM)
				defer stop()
			}
			stub := &gooseStub{mode: mode, firstFalse: make(chan time.Time, 1)}
			finished := make(chan error, 1)
			go func() { finished <- gooseStubUp(ctx, stub, migrationLockTimeout) }()
			var first time.Time
			select {
			case first = <-stub.firstFalse:
			case err := <-finished:
				t.Fatalf("Up returned before first unlock: %v", err)
			case <-time.After(4 * time.Second):
				t.Fatal("first unlock did not execute")
			}
			interrupted := mode == "canceled" || mode == "signal"
			if interrupted {
				time.Sleep(100 * time.Millisecond)
				select {
				case err := <-finished:
					t.Fatalf("Up returned before cancellation: %v", err)
				default:
				}
				if mode == "signal" {
					if err := syscall.Kill(os.Getpid(), syscall.SIGTERM); err != nil {
						t.Fatal(err)
					}
				} else {
					cancel()
				}
			}
			var err error
			select {
			case err = <-finished:
			case <-time.After(2400 * time.Millisecond):
				t.Fatal("Up exceeded unlock budget")
			}
			expected := []string{"lock", "migration", "unlock", "unlock"}
			want := ErrMigrationUnlock
			if interrupted {
				expected = expected[:3]
				want = context.Canceled
			}
			if !errors.Is(err, want) || stub.opened != 1 || len(stub.events) != len(expected) {
				t.Fatalf("Up=%v, sessions=%d, events=%v", err, stub.opened, stub.events)
			}
			for i, event := range stub.events {
				if event.query != expected[i] || event.session != 1 {
					t.Fatalf("unexpected event %+v", event)
				}
			}
			firstAttempt := stub.events[2]
			if budget := firstAttempt.deadline.Sub(firstAttempt.at); budget < 1900*time.Millisecond || budget > 2*time.Second {
				t.Fatalf("unexpected unlock budget %v", budget)
			}
			if interrupted {
				if time.Since(first) >= time.Second || errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("cancellation did not interrupt retry: %v", err)
				}
				return
			}
			retry := stub.events[3]
			if retry.at.Sub(first) < time.Second || !retry.deadline.Equal(firstAttempt.deadline) {
				t.Fatalf("unexpected retry timing: %v", stub.events)
			}
			if mode == "blocked" && (!errors.Is(err, context.DeadlineExceeded) || time.Now().Before(firstAttempt.deadline)) {
				t.Fatalf("blocked retry: %v", err)
			}
		})
	}
}

func TestGooseLockDeadline(t *testing.T) {
	if migrationLockTimeout != 30*time.Second || migrationUnlockTimeout != 2*time.Second {
		t.Fatal("unexpected production lock budgets")
	}
	for _, tc := range []struct {
		name        string
		phase, lock time.Duration
		want        error
	}{
		{"phase before acquisition", -time.Second, 100 * time.Millisecond, context.DeadlineExceeded},
		{"phase during acquisition", 50 * time.Millisecond, 200 * time.Millisecond, context.DeadlineExceeded},
		{"equal budgets", 50 * time.Millisecond, 50 * time.Millisecond, context.DeadlineExceeded},
		{"lock budget", time.Second, 50 * time.Millisecond, ErrMigrationLockWait},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), tc.phase)
			defer cancel()
			stub := &gooseStub{mode: "held"}
			err := gooseStubUp(ctx, stub, tc.lock)
			if !errors.Is(err, tc.want) || errors.Is(err, ErrMigrationLockWait) != (tc.want == ErrMigrationLockWait) {
				t.Fatalf("wrong deadline category: %v", err)
			}
			if tc.phase < 0 && len(stub.events) != 0 {
				t.Fatalf("SQL started after phase deadline: %v", stub.events)
			}
			if tc.phase > 0 && (len(stub.events) != 1 || stub.events[0].query != "lock") {
				t.Fatalf("unexpected migration operations: %v", stub.events)
			}
		})
	}
}
