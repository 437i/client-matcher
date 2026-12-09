package postgres

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/application/services"
	"github.com/437i/client-matcher/backend/internal/domain/client"
)

type queryRowFunc func(context.Context, string, ...any) pgx.Row

func (f queryRowFunc) QueryRow(ctx context.Context, query string, args ...any) pgx.Row {
	return f(ctx, query, args...)
}

type scanFunc func(...any) error

func (f scanFunc) Scan(dest ...any) error { return f(dest...) }

func TestGetByIDReadsSite(t *testing.T) {
	const id int64 = 9007199254740993
	for _, title := range []pgtype.Text{{String: "  Иван   Сидоров  ", Valid: true}, {}, {Valid: true}, {String: " 	 ", Valid: true}} {
		repo := SiteRepo{pool: queryRowFunc(func(_ context.Context, _ string, args ...any) pgx.Row {
			if len(args) != 1 || args[0] != id {
				t.Fatalf("query args = %v, want %d", args, id)
			}
			return scanFunc(func(dest ...any) error {
				*dest[0].(*int64) = id
				*dest[1].(*pgtype.Text) = title
				*dest[2].(*pgtype.Date) = pgtype.Date{Time: time.Date(2020, 1, 2, 0, 0, 0, 0, time.UTC), Valid: true}
				return nil
			})
		})}
		got, err := repo.GetByID(context.Background(), id)
		if err != nil || got.ID != id || got.FullName != title.String || got.Birthday == nil || got.Birthday.String() != "2020-01-02" {
			t.Fatalf("GetByID with title %+v = %+v, %v", title, got, err)
		}
	}
}

func TestGetByIDClassifiesReadErrors(t *testing.T) {
	dialErr := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	queryErr := &pgconn.PgError{Code: "42501", Message: "permission denied"}
	dateErr := &pgconn.PgError{Code: "22008", Message: "datetime field overflow"}
	for _, tt := range []struct {
		name     string
		cause    error
		birthday pgtype.Date
		want     error
	}{
		{name: "missing", cause: pgx.ErrNoRows, want: client.ErrSiteNotFound},
		{name: "connection", cause: dialErr, want: ports.ErrSiteSourceUnavailable},
		{name: "query", cause: queryErr, want: ports.ErrSiteSourceUnavailable},
		{name: "date SQLSTATE", cause: dateErr, want: client.ErrInvalidSourceData},
		{name: "infinite date", birthday: pgtype.Date{Valid: true, InfinityModifier: pgtype.Infinity}, want: client.ErrInvalidSourceData},
		{name: "date outside range", birthday: pgtype.Date{Valid: true, Time: time.Date(12000, 1, 1, 0, 0, 0, 0, time.UTC)}, want: client.ErrInvalidSourceData},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := SiteRepo{pool: queryRowFunc(func(context.Context, string, ...any) pgx.Row {
				return scanFunc(func(dest ...any) error {
					if tt.cause != nil {
						return fmt.Errorf("query row: %w", tt.cause)
					}
					*dest[2].(*pgtype.Date) = tt.birthday
					return nil
				})
			})}
			got, err := repo.GetByID(context.Background(), 1)
			if got != (client.SiteClient{}) {
				t.Errorf("GetByID returned a partial record: %+v", got)
			}
			for _, category := range []error{client.ErrSiteNotFound, client.ErrInvalidSourceData, ports.ErrSiteSourceUnavailable} {
				if errors.Is(err, category) != (category == tt.want) {
					t.Errorf("errors.Is(%v, %v), want %t", err, category, category == tt.want)
				}
			}
			if tt.cause != nil && !errors.Is(err, tt.cause) {
				t.Errorf("%v lost its cause %v", err, tt.cause)
			}
			if want, ok := tt.cause.(*pgconn.PgError); ok {
				var got *pgconn.PgError
				if !errors.As(err, &got) || got != want {
					t.Errorf("original PostgreSQL error not found in %v", err)
				}
			}
		})
	}
}

func TestGetByIDPrioritizesRequestContext(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, stop := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer stop()
	for _, ctx := range []context.Context{canceled, expired} {
		repo := SiteRepo{pool: queryRowFunc(func(context.Context, string, ...any) pgx.Row {
			t.Fatal("query attempted after request ended")
			return nil
		})}
		if _, err := repo.GetByID(ctx, 1); !errors.Is(err, ctx.Err()) {
			t.Errorf("GetByID returned %v, want %v", err, ctx.Err())
		}
	}

	t.Run("canceled during read", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		cause := &pgconn.PgError{Code: "57014", Message: "query canceled"}
		repo := SiteRepo{pool: queryRowFunc(func(queryCtx context.Context, _ string, _ ...any) pgx.Row {
			return scanFunc(func(...any) error {
				cancel()
				if queryCtx.Err() != context.Canceled {
					t.Fatal("query did not receive the request context")
				}
				return cause
			})
		})}
		_, err := repo.GetByID(ctx, 1)
		if !errors.Is(err, context.Canceled) || !errors.Is(err, cause) || errors.Is(err, ports.ErrSiteSourceUnavailable) {
			t.Fatalf("GetByID lost request cancellation or query cause: %v", err)
		}
	})
}

type crmReaderStub struct{ ports.CRMReader }

func (crmReaderStub) GetByID(_ context.Context, id string) (client.CRMClient, error) {
	return client.CRMClient{ID: id}, nil
}

func TestSiteReadErrorSurvivesApplicationWrapping(t *testing.T) {
	cause := &pgconn.PgError{Code: "42501", Message: "permission denied"}
	repo := &SiteRepo{pool: queryRowFunc(func(context.Context, string, ...any) pgx.Row {
		return scanFunc(func(...any) error { return cause })
	})}
	service := services.NewClientLinkService(crmReaderStub{}, repo, nil, nil, nil)
	_, err := service.CreateLink(context.Background(), "1", 1, nil, false, "")
	var pgErr *pgconn.PgError
	if !errors.Is(err, ports.ErrSiteSourceUnavailable) || !errors.As(err, &pgErr) || pgErr != cause {
		t.Fatalf("CreateLink lost SITE availability classification or query cause: %v", err)
	}
}
