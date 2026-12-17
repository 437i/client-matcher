package bitrix24

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"slices"
	"strconv"
	"time"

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

type searchMeasurementKey struct{}

type searchMeasurement struct {
	pages, added, addedStrong, addedBirthday, before, after               int
	skipped, selective, wide, fallback, reserveEmpty, reserveWeak, strong bool
}

func (r *Repo) Search(ctx context.Context, query string, options ports.CRMSearchOptions) (result []client.CRMClient, err error) {
	started := time.Now()
	origin := options.Origin
	switch origin {
	case "site_first", "manual_name", "legacy_get", "diagnostic":
	default:
		origin = "unknown"
	}
	stats := &searchHTTPStats{}
	searchCtx, cancel := context.WithTimeout(ctx, r.policy.searchTimeout)
	defer cancel()
	searchCtx = context.WithValue(searchCtx, searchHTTPStatsKey{}, stats)
	var m searchMeasurement
	searchCtx = context.WithValue(searchCtx, searchMeasurementKey{}, &m)
	defer func() {
		attempts, failures := stats.snapshot()
		outcome := "completed"
		if errors.Is(err, ports.ErrCRMSearchIncomplete) {
			outcome = "partial"
		} else if err != nil {
			outcome = "error"
		}
		if err == nil && m.skipped {
			outcome = "skipped"
		}
		slog.InfoContext(ctx, "bitrix24: search measurement",
			"origin", origin, "outcome", outcome, "duration_ms", time.Since(started).Milliseconds(), "window", options.Limit,
			"pages_read", m.pages, "http_attempts", attempts, "http_failures", failures,
			"selective", m.selective, "wide", m.wide, "fallback", m.fallback, "reserve_empty", m.reserveEmpty, "reserve_weak", m.reserveWeak,
			"strong_found", m.strong, "reserve_added_visible", m.added, "reserve_added_visible_strong", m.addedStrong,
			"reserve_added_visible_birthday_match", m.addedBirthday, "reserve_best_score_before", m.before, "reserve_best_score_after", m.after,
			"candidates_returned", len(result), "error_category", measurementErrorCategory(err))
	}()
	result, err = r.search(searchCtx, ctx, query, options, &m)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if errors.Is(err, ports.ErrCRMSearchIncomplete) {
		return result, err
	}
	if searchErr := searchCtx.Err(); searchErr != nil {
		return nil, bitrixError{itemList, ports.ErrCRMSearchFailed, errors.Join(searchErr, err)}
	}
	return result, err
}

func measurementErrorCategory(err error) string {
	if err == nil || (errors.Is(err, ports.ErrCRMSearchIncomplete) && !errors.Is(err, ports.ErrCRMSearchReadFailed)) {
		return "none"
	}
	var api *b24.APIError
	var network net.Error
	var request *url.Error
	var syntax *json.SyntaxError
	var shape *json.UnmarshalTypeError
	var status int
	var code b24.ErrorCode
	if errors.As(err, &api) {
		status = api.HTTPStatus
		code, _ = b24.CodeOf(api)
	}
	switch {
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout(), status == 408:
		return "timeout"
	case status == 402 || status == 429 || slices.Contains([]b24.ErrorCode{"QUERY_LIMIT_EXCEEDED", "OPERATION_TIME_LIMIT", "OVERLOAD_LIMIT", "PAYMENT_REQUIRED"}, code):
		return "quota"
	case status == 401 || status == 403 || slices.Contains([]b24.ErrorCode{"INVALID_CREDENTIALS", "NO_AUTH_FOUND", "EXPIRED_TOKEN", "INVALID_TOKEN", "INVALID_GRANT", "ACCESS_DENIED", "INSUFFICIENT_SCOPE", b24.CodeV3AccessDenied}, code):
		return "auth"
	case status == 404 || code == "NOT_FOUND" || code == b24.CodeV3EntityNotFound:
		return "not_found"
	case status >= 500:
		return "server"
	case !errors.Is(err, errInvalidPagination) && (errors.Is(err, errSearchTransport) || errors.As(err, &request) || errors.As(err, &network) || errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, ports.ErrCRMSourceInvalidResponse)):
		return "transport"
	case errors.Is(err, ports.ErrCRMSourceInvalidResponse), errors.Is(err, client.ErrInvalidSourceData), errors.As(err, &syntax), errors.As(err, &shape):
		return "invalid_response"
	case errors.Is(err, ports.ErrCRMSearchFailed) && !errors.Is(err, errConditions):
		return "search_failed"
	case errors.Is(err, errConditions):
		return "condition_budget"
	default:
		return "other"
	}
}

func (r *Repo) search(ctx, incoming context.Context, query string, options ports.CRMSearchOptions, m *searchMeasurement) ([]client.CRMClient, error) {
	tokens := client.TokenizeSearchQuery(query)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(tokens) == 0 || options.Limit <= 0 {
		m.skipped = true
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
		m.selective = true
		collectErr = r.collect(ctx, records, &remaining, predicates(sourceTokens[:1]), predicates(sourceTokens[1:]))
		if collectErr != nil && remaining == r.policy.maxPages && ctx.Err() == nil &&
			!errors.Is(collectErr, errPages) && !errors.Is(collectErr, errConditions) {
			m.fallback, m.wide = true, true
			slog.WarnContext(ctx, "bitrix24: selective search fallback", "category", safeCategory(collectErr))
			collectErr = r.collect(ctx, records, &remaining, predicates(sourceTokens))
			wideDone = true
		}
	} else {
		m.wide = true
		collectErr = r.collect(ctx, records, &remaining, predicates(sourceTokens))
	}
	rankCollected := func() ([]rankedRecord, error) {
		if err := incoming.Err(); err != nil {
			return nil, err
		}
		if collectErr == nil {
			return rank(ctx, tokens, records, options.Birthday)
		}
		if !errors.Is(collectErr, errPages) && (m.pages == 0 || errors.Is(collectErr, errConditions) || errors.Is(collectErr, errTokenAlignment)) {
			return nil, collectErr
		}
		return rank(incoming, tokens, records, options.Birthday)
	}
	ranked, err := rankCollected()
	if err != nil {
		return nil, err
	}
	canReserve := selective && !wideDone && collectErr == nil && remaining > 0
	strong := func(entry rankedRecord) bool {
		return client.StrongMatchCRMName(tokens, client.CRMNameSearchRepresentations(entry.record))
	}
	hasStrong := canReserve && slices.ContainsFunc(ranked, strong)
	if canReserve && !hasStrong {
		m.wide = true
		visibleLimit := min(50, options.Limit)
		previous := make(map[string]struct{}, min(visibleLimit, len(ranked)))
		for _, entry := range ranked[:min(visibleLimit, len(ranked))] {
			previous[entry.record.ID] = struct{}{}
		}
		if len(ranked) > 0 {
			m.before = ranked[0].score
		}
		m.after = m.before
		if len(ranked) == 0 {
			m.reserveEmpty = true
			slog.WarnContext(ctx, "bitrix24: selective search empty rank reserve", "category", safeCategory(collectErr))
		} else {
			m.reserveWeak = true
			slog.WarnContext(ctx, "bitrix24: selective search weak rank reserve", "category", safeCategory(collectErr))
		}
		collectErr = r.collect(ctx, records, &remaining, predicates(sourceTokens))
		ranked, err = rankCollected()
		if err != nil {
			return nil, err
		}
		if len(ranked) > 0 {
			m.after = ranked[0].score
		}
		for _, entry := range ranked[:min(visibleLimit, len(ranked))] {
			if _, seen := previous[entry.record.ID]; seen {
				continue
			}
			m.added++
			if strong(entry) {
				m.addedStrong++
			}
			if entry.birthdayMatch {
				m.addedBirthday++
			}
		}
	}
	if collectErr == nil && r.policy.expandTypos && len(ranked) == 0 && remaining > 0 {
		if extra := typoPredicates(tokens); len(extra) > 0 && len(extra) <= r.policy.maxConditions {
			collectErr = r.collect(ctx, records, &remaining, extra)
			ranked, err = rankCollected()
			if err != nil {
				return nil, err
			}
		}
	}
	m.strong = hasStrong || slices.ContainsFunc(ranked, strong)
	count := min(options.Limit, len(ranked), r.policy.maxPages*b24.DefaultPageSize)
	out := make([]client.CRMClient, 0, count)
	for _, entry := range ranked[:count] {
		out = append(out, entry.record)
	}
	if errors.Is(collectErr, errPages) {
		return out, bitrixError{itemList, ports.ErrCRMSearchFailed, errors.Join(ports.ErrCRMSearchIncomplete, errPages)}
	}
	if collectErr != nil {
		return out, bitrixError{itemList, ports.ErrCRMSearchReadFailed, errors.Join(ports.ErrCRMSearchIncomplete, collectErr)}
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
			return bitrixError{itemList, ports.ErrCRMSearchFailed, err}
		}
		if *remaining <= 0 {
			return bitrixError{itemList, ports.ErrCRMSearchFailed, errPages}
		}
		if !pager.Next(ctx) {
			if err := pager.Err(); err != nil {
				if errors.Is(err, b24.ErrCursorStalled) {
					return bitrixError{itemList, ports.ErrCRMSourceInvalidResponse, errors.Join(errCursor, err)}
				}
				if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(err, ctxErr) {
					return bitrixError{itemList, ports.ErrCRMSearchFailed, err}
				}
				return bitrixError{itemList, sdkErrorCategory(itemList, err), err}
			}
			return ports.ErrCRMSearchFailed
		}
		*remaining = *remaining - 1
		rows := pager.Rows()
		page := make([]client.CRMClient, 0, len(rows))
		for _, raw := range rows {
			if err := ctx.Err(); err != nil {
				return bitrixError{itemList, ports.ErrCRMSearchFailed, err}
			}
			record, err := decodeItem(raw)
			if err != nil {
				return fmt.Errorf("bitrix24 %s: %w", itemList, err)
			}
			page = append(page, record)
		}
		for _, record := range page {
			if _, exists := records[record.ID]; !exists {
				records[record.ID] = record
			}
		}
		if m, ok := ctx.Value(searchMeasurementKey{}).(*searchMeasurement); ok {
			m.pages++
		}
		if err := ctx.Err(); err != nil {
			return bitrixError{itemList, ports.ErrCRMSearchFailed, err}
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
