package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/437i/client-matcher/backend/internal/platform/config"
	"github.com/437i/client-matcher/backend/internal/platform/db"
)

const (
	openPoolsTimeout = 30 * time.Second
	migrationTimeout = 120 * time.Second
	finalPingTimeout = 5 * time.Second
)

type productionDBs struct {
	site, od           *pgxpool.Pool
	siteOwner, odOwner db.ConnectionOwner
}

func (p *productionDBs) abort() {
	p.siteOwner.Close()
	p.odOwner.Close()
}

func (p *productionDBs) close() {
	p.abort()
	if p.site != nil {
		p.site.Close()
	}
	if p.od != nil {
		p.od.Close()
	}
}

type startupError struct {
	phase, category string
	cause           error
}

func (e *startupError) Error() string { return e.phase + ": " + e.category }
func (e *startupError) Unwrap() error { return e.cause }

func (p *productionDBs) phase(parent context.Context, label string, budget time.Duration, work func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	p.siteOwner.SetPhase(ctx)
	p.odOwner.SetPhase(ctx)
	aborted := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { p.abort(); close(aborted) })
	err := work(ctx)
	if !stop() {
		<-aborted
	}
	phaseErr := ctx.Err()
	if err == nil && phaseErr == nil {
		p.siteOwner.SetPhase(nil)
		p.odOwner.SetPhase(nil)
		return nil
	}
	category := "failed"
	name, forbidden := db.ForbiddenPGEnvName(err)
	switch {
	case errors.Is(phaseErr, context.DeadlineExceeded):
		category = "phase deadline"
	case errors.Is(phaseErr, context.Canceled):
		category = "canceled"
	case errors.Is(err, db.ErrMigrationLockWait):
		category = "lock wait timeout"
	case errors.Is(err, db.ErrMigrationUnlock):
		category = "unlock failure"
	case errors.Is(err, db.ErrODLinkStorageNotReady):
		category = "storage not ready"
	case errors.Is(err, context.Canceled):
		category = "canceled"
	case forbidden && label == "open pools":
		category = name + " must be unset"
	}
	return &startupError{phase: label, category: category, cause: errors.Join(phaseErr, err)}
}

func openProduction(ctx context.Context, cfg config.Config) (_ *productionDBs, err error) {
	p := &productionDBs{}
	defer func() {
		if err != nil {
			p.close()
		}
	}()
	if err = p.phase(ctx, "open pools", openPoolsTimeout, func(ctx context.Context) error {
		var err error
		p.site, err = db.NewProductionPool(ctx, cfg.SiteDB, &p.siteOwner, false)
		if err != nil {
			return err
		}
		if err = p.site.Ping(ctx); err != nil {
			return fmt.Errorf("SITE ping: %w", err)
		}
		p.od, err = db.NewProductionPool(ctx, cfg.DB, &p.odOwner, true)
		if err != nil {
			return err
		}
		return p.od.Ping(ctx)
	}); err != nil {
		return nil, err
	}
	if err = p.phase(ctx, "OD migration", migrationTimeout, func(ctx context.Context) error { return db.MigrateOD(ctx, p.od) }); err != nil {
		return nil, err
	}
	if err = p.phase(ctx, "final ping", finalPingTimeout, p.ping); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *productionDBs) ping(ctx context.Context) error {
	if err := p.site.Ping(ctx); err != nil {
		return errors.New("SITE PostgreSQL did not respond to ping")
	}
	if err := p.od.Ping(ctx); err != nil {
		return errors.New("OD PostgreSQL did not respond to ping")
	}
	return nil
}
