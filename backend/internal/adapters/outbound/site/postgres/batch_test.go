package postgres

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

func TestGetByIDsFallsBackToQueryRow(t *testing.T) {
	var calls []int64
	repo := &SiteRepo{pool: queryRowFunc(func(_ context.Context, _ string, args ...any) pgx.Row {
		id := args[0].(int64)
		calls = append(calls, id)
		return scanFunc(func(dest ...any) error {
			if id == 9 {
				return pgx.ErrNoRows
			}
			*dest[0].(*int64) = id
			return nil
		})
	})}
	got, err := repo.GetByIDs(t.Context(), nil)
	if err != nil || got == nil || len(got) != 0 || len(calls) != 0 {
		t.Fatalf("empty batch = %v, %v, calls = %v", got, err, calls)
	}
	got, err = repo.GetByIDs(t.Context(), []int64{9, -2})
	if err != nil || len(got) != 1 || got[-2].ID != -2 || !slices.Equal(calls, []int64{9, -2}) {
		t.Fatalf("fallback = %v, %v, calls = %v", got, err, calls)
	}
}

type batchQueryFunc struct {
	siteQueryer
	query func(context.Context, string, ...any) (pgx.Rows, error)
}

func (f batchQueryFunc) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return f.query(ctx, sql, args...)
}

type siteBatchRows struct {
	pgx.Rows
	count    int
	closed   bool
	birthday pgtype.Date
	err      error
}

func (r *siteBatchRows) Close()     { r.closed = true }
func (r *siteBatchRows) Err() error { return r.err }
func (r *siteBatchRows) Next() bool {
	r.count++
	return r.count == 1
}

func (r *siteBatchRows) Scan(dest ...any) error {
	*dest[0].(*int64) = 2
	*dest[1].(*pgtype.Text) = pgtype.Text{String: "Иван Сидоров", Valid: true}
	*dest[2].(*pgtype.Date) = r.birthday
	return nil
}

func TestGetByIDsQueriesSite(t *testing.T) {
	sourceErr := errors.New("rows interrupted")
	for _, tc := range []struct {
		name string
		rows siteBatchRows
		want error
	}{
		{"success", siteBatchRows{birthday: pgtype.Date{Valid: true, Time: time.Date(2000, 2, 29, 0, 0, 0, 0, time.UTC)}}, nil},
		{"late failure", siteBatchRows{err: sourceErr}, ports.ErrSiteSourceUnavailable},
		{"invalid date", siteBatchRows{birthday: pgtype.Date{Valid: true, InfinityModifier: pgtype.Infinity}}, client.ErrInvalidSourceData},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			repo := &SiteRepo{pool: batchQueryFunc{query: func(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
				calls++
				if !strings.HasSuffix(sql, " WHERE id = ANY($1)") || len(args) != 1 || !slices.Equal(args[0].([]int64), []int64{2, 9}) {
					t.Fatalf("unexpected query: %s, %v", sql, args)
				}
				return &tc.rows, nil
			}}}
			got, err := repo.GetByIDs(t.Context(), []int64{2, 9})
			if !errors.Is(err, tc.want) || calls != 1 || !tc.rows.closed {
				t.Fatalf("batch = %v, %v, calls = %d, closed = %t", got, err, calls, tc.rows.closed)
			}
			if tc.want == nil {
				if card := got[2]; len(got) != 1 || card.FullName != "Иван Сидоров" || card.Birthday == nil || card.Birthday.String() != "2000-02-29" {
					t.Fatalf("unexpected records: %+v", got)
				}
			} else if got != nil || (tc.rows.err != nil && !errors.Is(err, tc.rows.err)) {
				t.Fatalf("failure returned records or lost cause: %v, %v", got, err)
			}
		})
	}
}
