//go:build integrationdiagnostic

package db

import (
	"context"
	"errors"

	"github.com/437i/client-matcher/backend/internal/platform/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type diagnosticAfterConnectError struct{ cause error }

func (e *diagnosticAfterConnectError) Error() string { return "OD diagnostic AfterConnect failed" }
func (e *diagnosticAfterConnectError) Unwrap() error { return e.cause }

func IsDiagnosticAfterConnectError(err error) bool {
	var target *diagnosticAfterConnectError
	return errors.As(err, &target)
}

func NewDiagnosticPool(ctx context.Context, cfg config.DBConfig, owner *ConnectionOwner, useApps bool) (*pgxpool.Pool, error) {
	poolConfig, err := productionPoolConfig(cfg, owner, useApps)
	if err != nil {
		return nil, err
	}
	poolConfig.MinConns = 0
	poolConfig.MaxConns = 1
	if afterConnect := poolConfig.AfterConnect; afterConnect != nil {
		poolConfig.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
			if err := afterConnect(ctx, conn); err != nil {
				return &diagnosticAfterConnectError{cause: err}
			}
			return nil
		}
	}
	return pgxpool.NewWithConfig(ctx, poolConfig)
}
