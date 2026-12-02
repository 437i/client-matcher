package db

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/pressly/goose/v3/lock"
)

const (
	migrationLockTimeout   = 30 * time.Second
	migrationUnlockTimeout = 2 * time.Second
)

var (
	ErrMigrationLockWait = errors.New("migration lock wait timeout")
	ErrMigrationUnlock   = errors.New("migration unlock failure")
)

type migrationLocker struct {
	locker                   lock.SessionLocker
	up                       context.Context
	lockBudget, unlockBudget time.Duration
}

func (l *migrationLocker) SessionLock(ctx context.Context, conn *sql.Conn) error {
	wait, cancel := context.WithTimeoutCause(ctx, l.lockBudget, ErrMigrationLockWait)
	defer cancel()
	err := l.locker.SessionLock(wait, conn)
	if err == nil {
		return nil
	}
	if phaseErr := ctx.Err(); phaseErr != nil {
		return errors.Join(phaseErr, err)
	}
	if errors.Is(context.Cause(wait), ErrMigrationLockWait) {
		return errors.Join(ErrMigrationLockWait, err)
	}
	return err
}

func (l *migrationLocker) SessionUnlock(_ context.Context, conn *sql.Conn) error {
	// Goose detaches its cleanup context. The production abort owns the socket
	// when Up is canceled, so a detached retry must not outlive Up.
	ctx, cancel := context.WithTimeout(l.up, l.unlockBudget)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := l.locker.SessionUnlock(ctx, conn); err != nil {
		if upErr := l.up.Err(); upErr != nil {
			return errors.Join(upErr, err)
		}
		return errors.Join(ErrMigrationUnlock, err)
	}
	return nil
}
