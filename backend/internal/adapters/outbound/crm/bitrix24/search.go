package bitrix24

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	b24 "github.com/bitrix24/b24gosdk"
)

var (
	errConditions     = errors.New("bitrix24 search condition budget exceeded")
	errPages          = errors.New("bitrix24 search page budget exceeded")
	errCursor         = errors.New("bitrix24 search cursor did not advance")
	errTokenAlignment = errors.New("bitrix24 search token alignment invariant violated")
)

var nameFields = [...]string{titleField, lastField, firstField, patronymicField}

type predicate struct{ field, value string }

func predicates(tokens []client.SearchToken) []predicate {
	var conditions []predicate
	seen := make(map[predicate]bool)
	for _, token := range tokens {
		for _, form := range token.Forms {
			for _, field := range nameFields {
				if form.Kind == client.SearchFormAlias && field != firstField && field != titleField {
					continue
				}
				condition := predicate{field, form.Value}
				if !seen[condition] {
					conditions = append(conditions, condition)
					seen[condition] = true
				}
			}
		}
	}
	return conditions
}

func (r *Repo) Search(ctx context.Context, query string, options ports.CRMSearchOptions) ([]client.CRMClient, error) {
	searchCtx, cancel := context.WithTimeout(ctx, r.policy.searchTimeout)
	defer cancel()
	result, err := r.search(searchCtx, query, options)
	if ctxErr := ctx.Err(); ctxErr != nil {
		if errors.Is(err, ports.ErrCRMSearchIncomplete) {
			return nil, ctxErr
		}
		if err != nil {
			return nil, bitrixError{itemList, ctxErr, err}
		}
		return nil, ctxErr
	}
	if searchErr := searchCtx.Err(); searchErr != nil {
		if errors.Is(err, ports.ErrCRMSearchIncomplete) {
			err = nil
		}
		return nil, bitrixError{itemList, ports.ErrCRMSearchFailed, errors.Join(searchErr, err)}
	}
	return result, err
}

func (r *Repo) search(ctx context.Context, query string, options ports.CRMSearchOptions) ([]client.CRMClient, error) {
	tokens := client.TokenizeSearchQuery(query)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(tokens) == 0 || options.Limit <= 0 {
		return []client.CRMClient{}, nil
	}
	sourceTokens := client.TokenizeSourceQuery(query)
	if len(sourceTokens) == 0 {
		return nil, bitrixError{itemList, ports.ErrCRMSearchFailed, errTokenAlignment}
	}
	records := make(map[string]client.CRMClient)
	remaining := r.policy.maxPages
	selective := len(sourceTokens) == 2
	wideDone := false
	var collectErr error
	if selective {
		collectErr = r.collect(ctx, records, &remaining, predicates(sourceTokens[:1]), predicates(sourceTokens[1:]))
		if collectErr != nil && remaining == r.policy.maxPages && ctx.Err() == nil &&
			!errors.Is(collectErr, errPages) && !errors.Is(collectErr, errConditions) {
			slog.WarnContext(ctx, "bitrix24: selective search fallback", "category", safeCategory(collectErr))
			collectErr = r.collect(ctx, records, &remaining, predicates(sourceTokens))
			wideDone = true
		}
	} else {
		collectErr = r.collect(ctx, records, &remaining, predicates(sourceTokens))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if collectErr != nil && !errors.Is(collectErr, errPages) {
		return nil, collectErr
	}
	ranked, err := rank(ctx, tokens, records, options.Birthday)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	canReserve := selective && !wideDone && collectErr == nil && remaining > 0
	hasStrong := canReserve && slices.ContainsFunc(ranked, func(entry rankedRecord) bool {
		return client.StrongMatchCRMName(tokens, client.CRMNameSearchRepresentations(entry.record))
	})
	if canReserve && !hasStrong {
		if len(ranked) == 0 {
			slog.WarnContext(ctx, "bitrix24: selective search empty rank reserve", "category", safeCategory(collectErr))
		} else {
			slog.WarnContext(ctx, "bitrix24: selective search weak rank reserve", "category", safeCategory(collectErr))
		}
		collectErr = r.collect(ctx, records, &remaining, predicates(sourceTokens))
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if collectErr != nil && !errors.Is(collectErr, errPages) {
			return nil, collectErr
		}
		ranked, err = rank(ctx, tokens, records, options.Birthday)
		if err != nil {
			return nil, err
		}
	}
	if collectErr == nil && r.policy.expandTypos && len(ranked) == 0 && remaining > 0 {
		if extra := typoPredicates(tokens); len(extra) > 0 && len(extra) <= r.policy.maxConditions {
			collectErr = r.collect(ctx, records, &remaining, extra)
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if collectErr != nil && !errors.Is(collectErr, errPages) {
				return nil, collectErr
			}
			ranked, err = rank(ctx, tokens, records, options.Birthday)
			if err != nil {
				return nil, err
			}
		}
	}
	count := min(options.Limit, len(ranked), r.policy.maxPages*b24.DefaultPageSize)
	out := make([]client.CRMClient, 0, count)
	for _, entry := range ranked[:count] {
		out = append(out, entry.record)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if collectErr != nil {
		return out, bitrixError{itemList, ports.ErrCRMSearchFailed, errors.Join(ports.ErrCRMSearchIncomplete, errPages)}
	}
	return out, nil
}

func safeCategory(err error) string {
	switch {
	case errors.Is(err, ports.ErrCRMSourceUnavailable):
		return "source_unavailable"
	case errors.Is(err, ports.ErrCRMSourceInvalidResponse):
		return "invalid_response"
	case errors.Is(err, ports.ErrCRMSearchFailed):
		return "search_failed"
	default:
		return "other"
	}
}

func typoPredicates(tokens []client.SearchToken) []predicate {
	var longest []rune
	for _, token := range tokens {
		word := []rune(token.Forms[0].Value)
		if len(word) > len(longest) {
			longest = word
		}
	}
	if len(longest) < 5 {
		return nil
	}
	mid := len(longest) / 2
	return predicates(client.TokenizeName(string(longest[:mid]) + " " + string(longest[mid:])))
}

func (r *Repo) collect(ctx context.Context, records map[string]client.CRMClient, remaining *int, groups ...[]predicate) error {
	leaves := 0
	for _, conditions := range groups {
		leaves += len(conditions)
	}
	if leaves > r.policy.maxConditions {
		return bitrixError{itemList, ports.ErrCRMSearchFailed, errConditions}
	}
	filter := make(map[string]any, len(groups))
	for i, conditions := range groups {
		or := map[string]any{"logic": "OR"}
		for j, condition := range conditions {
			or[strconv.Itoa(j)] = map[string]string{"%" + condition.field: condition.value}
		}
		filter[strconv.Itoa(i)] = or
	}
	params := map[string]any{
		"entityTypeId": entityTypeID,
		"select":       []string{"id", titleField, lastField, firstField, patronymicField, birthdayField},
		"order":        map[string]string{"id": "ASC"},
		"filter":       filter,
	}
	pager, err := r.sdk.Core().Pages(itemList, params, b24.WithCallOptions(b24.WithTimeout(r.policy.callTimeout)))
	if err != nil {
		return bitrixError{itemList, ports.ErrCRMSearchFailed, err}
	}
	offset := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if *remaining <= 0 {
			return bitrixError{itemList, ports.ErrCRMSearchFailed, errPages}
		}
		if !pager.Next(ctx) {
			if err := pager.Err(); err != nil {
				if errors.Is(err, b24.ErrCursorStalled) {
					return bitrixError{itemList, ports.ErrCRMSourceInvalidResponse, errors.Join(errCursor, err)}
				}
				return classifySDKError(ctx, itemList, err)
			}
			return ports.ErrCRMSearchFailed
		}
		*remaining = *remaining - 1
		for _, raw := range pager.Rows() {
			if err := ctx.Err(); err != nil {
				return err
			}
			record, err := decodeItem(raw)
			if err != nil {
				return fmt.Errorf("bitrix24 %s: %w", itemList, err)
			}
			if _, exists := records[record.ID]; !exists {
				records[record.ID] = record
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		next := pager.Page().Next
		if next == nil {
			return nil
		}
		if *next <= offset {
			return bitrixError{itemList, ports.ErrCRMSourceInvalidResponse, errCursor}
		}
		offset = *next
	}
}

type rankedRecord struct {
	record        client.CRMClient
	name          string
	score         int
	birthdayMatch bool
}

func rank(ctx context.Context, query []client.SearchToken, records map[string]client.CRMClient, birthday *client.Date) ([]rankedRecord, error) {
	ranked := make([]rankedRecord, 0, len(records))
	for _, record := range records {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if score := client.MatchCRMNameTokens(query, client.CRMNameSearchRepresentations(record)); score > 0 {
			ranked = append(ranked, rankedRecord{
				record:        record,
				name:          client.NormalizeName(record.FullName()),
				score:         score,
				birthdayMatch: client.SameBirthday(birthday, record.Birthday),
			})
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
		if order := cmp.Compare(a.name, b.name); order != 0 {
			return order
		}
		return cmp.Compare(a.record.ID, b.record.ID)
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return ranked, nil
}
