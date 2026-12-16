package csv

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/437i/client-matcher/backend/internal/adapters/outbound/csvutil"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
)

var ErrDuplicateID = errors.New("duplicate id")

var crmHeader = []string{"id", "title", "birthday", "clinic"}

type record struct {
	client          client.CRMClient
	representations [][]client.SearchToken
	key             string // стабильный ключ сортировки при равной релевантности
}

// CSVCRMRepo — реализация ports.CRMReader поверх CSV-файла. После создания
// данные только читаются, поэтому мьютекс не нужен.
type CSVCRMRepo struct {
	records []record
	byID    map[string]client.CRMClient
}

var _ ports.CRMReader = (*CSVCRMRepo)(nil)
var _ ports.CRMReaderBatch = (*CSVCRMRepo)(nil)

func NewCSVCRMRepo(path string) (*CSVCRMRepo, error) {
	rows, err := csvutil.ReadFile(path, crmHeader)
	if err != nil {
		return nil, fmt.Errorf("load crm csv: %w", err)
	}

	repo := &CSVCRMRepo{byID: make(map[string]client.CRMClient, len(rows))}
	for _, row := range rows {
		cl, err := parseRow(row.Fields)
		if err != nil {
			slog.Warn("crm csv: skip invalid row", "file", path, "line", row.Line)
			continue
		}
		// Дубликат ID — неоднозначность, а не «плохая строка»: падаем сразу.
		if _, dup := repo.byID[cl.ID]; dup {
			return nil, fmt.Errorf("load crm csv: line %d: client %s: %w", row.Line, cl.ID, ErrDuplicateID)
		}
		repo.byID[cl.ID] = cl

		repo.records = append(repo.records, record{
			client:          cl,
			representations: client.CRMNameSearchRepresentations(cl),
			key:             client.NormalizeName(cl.FullName()) + "\x00" + cl.ID,
		})
	}

	slices.SortFunc(repo.records, func(a, b record) int { return strings.Compare(a.key, b.key) })

	return repo, nil
}

func parseRow(f []string) (client.CRMClient, error) {
	if f[0] == "" {
		return client.CRMClient{}, errors.New("empty id")
	}
	birthday, err := client.ParseOptionalDate(f[2])
	if err != nil {
		return client.CRMClient{}, err
	}
	parts := strings.Fields(f[1])
	cl := client.CRMClient{ID: f[0], Birthday: birthday, Clinic: f[3]}
	if len(parts) < 2 {
		cl.UnstructuredName = f[1]
	} else {
		cl.LastName, cl.FirstName, cl.Patronymic = parts[0], parts[1], strings.Join(parts[2:], " ")
	}
	return cl, nil
}

// Search ищет по любым словам ФИО, независимо от их порядка. Сначала идут
// точные совпадения, затем варианты имён, префиксы, подстроки и единичные
// опечатки. Результаты остаются кандидатами: этот поиск не подтверждает личность.
func (r *CSVCRMRepo) Search(ctx context.Context, query string, options ports.CRMSearchOptions) ([]client.CRMClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	result := make([]client.CRMClient, 0)
	queryTokens := client.TokenizeSearchQuery(query)
	if len(queryTokens) == 0 || options.Limit <= 0 {
		return result, nil
	}

	type rankedRecord struct {
		record        record
		score         int
		birthdayMatch bool
	}
	ranked := make([]rankedRecord, 0)
	for _, rec := range r.records {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		score := client.MatchCRMNameTokens(queryTokens, rec.representations)
		if score > 0 {
			ranked = append(ranked, rankedRecord{record: rec, score: score, birthdayMatch: client.SameBirthday(options.Birthday, rec.client.Birthday)})
		}
	}

	slices.SortFunc(ranked, func(a, b rankedRecord) int {
		if order := cmp.Compare(b.score, a.score); order != 0 {
			return order
		}
		if a.birthdayMatch != b.birthdayMatch {
			if a.birthdayMatch {
				return -1
			}
			return 1
		}
		return strings.Compare(a.record.key, b.record.key)
	})

	if len(ranked) > options.Limit {
		ranked = ranked[:options.Limit]
	}
	for _, item := range ranked {
		cl := item.record.client
		cl.Birthday = client.CloneDate(cl.Birthday)
		result = append(result, cl)
	}

	return result, nil
}

func (r *CSVCRMRepo) GetByID(ctx context.Context, id string) (client.CRMClient, error) {
	if err := ctx.Err(); err != nil {
		return client.CRMClient{}, err
	}

	cl, ok := r.byID[id]
	if !ok {
		return client.CRMClient{}, client.ErrCRMNotFound
	}

	cl.Birthday = client.CloneDate(cl.Birthday)
	return cl, nil
}

func (r *CSVCRMRepo) GetByIDs(ctx context.Context, ids []string) (map[string]client.CRMClient, error) {
	records := make(map[string]client.CRMClient, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if cl, ok := r.byID[id]; ok {
			cl.Birthday = client.CloneDate(cl.Birthday)
			records[id] = cl
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return records, nil
}
