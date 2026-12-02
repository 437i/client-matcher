package db

import (
	"context"
	"errors"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/437i/client-matcher/backend/internal/platform/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrODAppsSchemaMismatch indicates that the current search path or schema does not match apps.
var ErrODAppsSchemaMismatch = errors.New("OD requires the apps schema")

// These are the environment settings recognized by pgx v5.12.0.
var pgEnvironment = strings.Fields(
	"PGHOST PGPORT PGDATABASE PGUSER PGPASSWORD PGPASSFILE PGAPPNAME PGCONNECT_TIMEOUT PGSSLMODE PGSSLKEY PGSSLCERT PGSSLCERTMODE PGSSLSNI PGSSLROOTCERT PGSSLPASSWORD PGSSLNEGOTIATION PGTARGETSESSIONATTRS PGSERVICE PGSERVICEFILE PGTZ PGOPTIONS PGMINPROTOCOLVERSION PGMAXPROTOCOLVERSION PGCHANNELBINDING PGREQUIREAUTH",
)

type forbiddenPGEnvError struct{ name string }

func (e *forbiddenPGEnvError) Error() string { return e.name + " must be unset" }

// ForbiddenPGEnvName returns the verified variable name from a production pool error.
func ForbiddenPGEnvName(err error) (string, bool) {
	var forbidden *forbiddenPGEnvError
	if !errors.As(err, &forbidden) || forbidden == nil || !slices.Contains(pgEnvironment, forbidden.name) {
		return "", false
	}
	return forbidden.name, true
}

// ConnectionOwner owns production sockets, including those created by pool
// maintenance and by pgx to send a CancelRequest.
type ConnectionOwner struct {
	mu      sync.Mutex
	phase   context.Context
	closed  bool
	pending map[*ownedDial]context.CancelFunc
	sockets map[*ownedConn]struct{}
}

type ownedDial struct{ marker byte }

type ownedConn struct {
	net.Conn
	owner *ConnectionOwner
	once  sync.Once
	err   error
}

func (c *ownedConn) Close() error {
	c.once.Do(func() {
		c.err = c.Conn.Close()
		c.owner.mu.Lock()
		delete(c.owner.sockets, c)
		c.owner.mu.Unlock()
	})
	return c.err
}

func (o *ConnectionOwner) SetPhase(ctx context.Context) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.phase = ctx
}

func (o *ConnectionOwner) operationContext(ctx context.Context) (context.Context, func()) {
	child, cancel := context.WithCancel(ctx)
	finish, ok := o.register(cancel)
	if !ok {
		cancel()
	}
	return child, func() { finish(); cancel() }
}

func (o *ConnectionOwner) register(cancel context.CancelFunc) (func(), bool) {
	ticket := &ownedDial{}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.closed || (o.phase != nil && o.phase.Err() != nil) {
		return func() {}, false
	}
	if o.pending == nil {
		o.pending = make(map[*ownedDial]context.CancelFunc)
	}
	o.pending[ticket] = cancel
	return func() {
		o.mu.Lock()
		delete(o.pending, ticket)
		o.mu.Unlock()
	}, true
}

func (o *ConnectionOwner) Close() {
	o.mu.Lock()
	if o.closed {
		o.mu.Unlock()
		return
	}
	o.closed = true
	sockets := o.sockets
	o.sockets = nil
	for _, cancel := range o.pending {
		cancel()
	}
	o.mu.Unlock()
	for conn := range sockets {
		_ = conn.Close()
	}
}

func (o *ConnectionOwner) dial(ctx context.Context, network, address string, dial func(context.Context, string, string) (net.Conn, error)) (net.Conn, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ticket := &ownedDial{}
	o.mu.Lock()
	if o.closed || (o.phase != nil && o.phase.Err() != nil) {
		o.mu.Unlock()
		return nil, context.Canceled
	}
	if o.pending == nil {
		o.pending = make(map[*ownedDial]context.CancelFunc)
	}
	o.pending[ticket] = cancel
	o.mu.Unlock()
	conn, err := dial(ctx, network, address)
	o.mu.Lock()
	delete(o.pending, ticket)
	stopped := o.closed || ctx.Err() != nil || (o.phase != nil && o.phase.Err() != nil)
	if err == nil && !stopped {
		owned := &ownedConn{Conn: conn, owner: o}
		if o.sockets == nil {
			o.sockets = make(map[*ownedConn]struct{})
		}
		o.sockets[owned] = struct{}{}
		o.mu.Unlock()
		return owned, nil
	}
	o.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
	if stopped {
		return nil, context.Canceled
	}
	return nil, err
}

func NewProductionPool(ctx context.Context, cfg config.DBConfig, owner *ConnectionOwner, useApps bool) (*pgxpool.Pool, error) {
	poolConfig, err := productionPoolConfig(cfg, owner, useApps)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolConfig)
	if err != nil {
		return nil, errors.New("create database pool failed")
	}
	return pool, nil
}

func productionPoolConfig(cfg config.DBConfig, owner *ConnectionOwner, useApps bool) (*pgxpool.Config, error) {
	for _, name := range pgEnvironment {
		if _, exists := os.LookupEnv(name); exists {
			return nil, &forbiddenPGEnvError{name: name}
		}
	}
	poolConfig, err := newPoolConfig(cfg)
	if err != nil {
		return nil, err
	}
	poolConfig.ConnConfig.ConnectTimeout = 5 * time.Second
	dial := poolConfig.ConnConfig.DialFunc
	lookup := poolConfig.ConnConfig.LookupFunc
	poolConfig.ConnConfig.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
		return owner.dial(ctx, network, address, dial)
	}
	poolConfig.ConnConfig.LookupFunc = func(ctx context.Context, host string) ([]string, error) {
		ctx, done := owner.operationContext(ctx)
		defer done()
		return lookup(ctx, host)
	}
	if useApps {
		poolConfig.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
			ctx, done := owner.operationContext(ctx)
			defer done()
			return ensureApps(ctx, conn)
		}
	} else {
		poolConfig.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeExec
	}
	return poolConfig, nil
}

func ensureApps(ctx context.Context, conn *pgx.Conn) error {
	if _, err := conn.Exec(ctx, "SET SESSION search_path TO apps"); err != nil {
		return err
	}
	var path string
	var correct bool
	if err := conn.QueryRow(ctx, "SHOW search_path").Scan(&path); err != nil {
		return err
	}
	if err := conn.QueryRow(ctx, "SELECT COALESCE(current_schema() = 'apps', false)").Scan(&correct); err != nil {
		return err
	}
	if path != "apps" || !correct {
		return ErrODAppsSchemaMismatch
	}
	return nil
}
