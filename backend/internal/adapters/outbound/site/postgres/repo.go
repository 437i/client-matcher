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

type siteBatchQueryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

type SiteRepo struct{ pool siteQueryer }

var _ ports.SiteReader = (*SiteRepo)(nil)
var _ ports.SiteReaderBatch = (*SiteRepo)(nil)

const selectSite = "SELECT id, title, ((birthday AT TIME ZONE 'UTC') AT TIME ZONE 'Europe/Moscow')::date AS birthday FROM public.children"

func NewSiteRepo(pool *pgxpool.Pool) *SiteRepo { return &SiteRepo{pool: pool} }

func (r *SiteRepo) GetByID(ctx context.Context, id int64) (client.SiteClient, error) {
	if err := ctx.Err(); err != nil {
		return client.SiteClient{}, err
	}
	const query = selectSite + " WHERE id = $1"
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
	return buildSiteFromRow(siteID, title, birthday)
}

func (r *SiteRepo) GetByIDs(ctx context.Context, ids []int64) (map[int64]client.SiteClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	records := make(map[int64]client.SiteClient, len(ids))
	if len(ids) == 0 {
		return records, nil
	}
	pool, ok := r.pool.(siteBatchQueryer)
	if !ok {
		for _, id := range ids {
			record, err := r.GetByID(ctx, id)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return nil, ctxErr
			}
			if errors.Is(err, client.ErrSiteNotFound) {
				continue
			}
			if err != nil {
				return nil, err
			}
			records[id] = record
		}
		return records, nil
	}

	rows, err := pool.Query(ctx, selectSite+" WHERE id = ANY($1)", ids)
	if err != nil {
		return nil, classifySiteBatchError(ctx, err)
	}
	defer rows.Close()
	for rows.Next() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var id int64
		var title pgtype.Text
		var birthday pgtype.Date
		if err := rows.Scan(&id, &title, &birthday); err != nil {
			return nil, classifySiteBatchError(ctx, err)
		}
		record, err := buildSiteFromRow(id, title, birthday)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err != nil {
			return nil, err
		}
		records[id] = record
	}
	if err := rows.Err(); err != nil {
		return nil, classifySiteBatchError(ctx, err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return records, nil
}

func classifySiteBatchError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if isInvalidDateError(err) {
		return fmt.Errorf("read site client birthday: %w: %w", client.ErrInvalidSourceData, err)
	}
	return fmt.Errorf("read site clients: %w: %w", ports.ErrSiteSourceUnavailable, err)
}

func buildSiteFromRow(id int64, title pgtype.Text, birthday pgtype.Date) (client.SiteClient, error) {
	if !birthday.Valid {
		return buildSite(id, title, nil), nil
	}
	if birthday.InfinityModifier != pgtype.Finite {
		return client.SiteClient{}, fmt.Errorf("read site client birthday: %w: infinite date", client.ErrInvalidSourceData)
	}
	d := client.Date{Year: birthday.Time.Year(), Month: int(birthday.Time.Month()), Day: birthday.Time.Day()}
	if !d.IsValid() {
		return client.SiteClient{}, fmt.Errorf("read site client birthday: %w: date outside supported range", client.ErrInvalidSourceData)
	}
	return buildSite(id, title, &d), nil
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
