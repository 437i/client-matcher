package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/437i/client-matcher/backend/internal/adapters/outbound/site/shared"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
)

type siteQueryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

type SiteRepo struct{ pool siteQueryer }

var _ ports.SiteReader = (*SiteRepo)(nil)

func NewSiteRepo(pool *pgxpool.Pool) *SiteRepo { return &SiteRepo{pool: pool} }

func (r *SiteRepo) GetByID(ctx context.Context, id int64) (client.SiteClient, error) {
	if err := ctx.Err(); err != nil {
		return client.SiteClient{}, err
	}
	const query = "SELECT id, title, ((birthday AT TIME ZONE 'UTC') AT TIME ZONE 'Europe/Moscow')::date AS birthday FROM public.children WHERE id = $1"
	var (
		siteID   int64
		title    pgtype.Text
		birthday pgtype.Date
	)
	err := r.pool.QueryRow(ctx, query, id).Scan(&siteID, &title, &birthday)
	if contextErr := ctx.Err(); contextErr != nil {
		if err != nil {
			return client.SiteClient{}, fmt.Errorf("read site client: %w: %w", contextErr, err)
		}
		return client.SiteClient{}, fmt.Errorf("read site client: %w", contextErr)
	}
	if err != nil {
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return client.SiteClient{}, fmt.Errorf("read site client: %w: %w", client.ErrSiteNotFound, err)
		case isInvalidDateError(err):
			return client.SiteClient{}, fmt.Errorf("read site client birthday: %w: %w", client.ErrInvalidSourceData, err)
		default:
			return client.SiteClient{}, fmt.Errorf("read site client: %w: %w", ports.ErrSiteSourceUnavailable, err)
		}
	}
	if !birthday.Valid {
		return buildSite(siteID, title, nil), nil
	}
	if birthday.InfinityModifier != pgtype.Finite {
		return client.SiteClient{}, fmt.Errorf("read site client birthday: %w: infinite date", client.ErrInvalidSourceData)
	}
	d := client.Date{Year: birthday.Time.Year(), Month: int(birthday.Time.Month()), Day: birthday.Time.Day()}
	if !d.IsValid() {
		return client.SiteClient{}, fmt.Errorf("read site client birthday: %w: date outside supported range", client.ErrInvalidSourceData)
	}
	return buildSite(siteID, title, &d), nil
}

func buildSite(id int64, title pgtype.Text, birthday *client.Date) client.SiteClient {
	result := client.SiteClient{ID: id, Birthday: client.CloneDate(birthday)}
	if title.Valid {
		result.FullName = title.String
	}
	result.UnstructuredName, result.ShortName, result.LastName = shared.ParseTitle(result.FullName)
	return result
}

func isInvalidDateError(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "22008"
}
