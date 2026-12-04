//go:build integrationdiagnostic

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	b24 "github.com/bitrix24/b24gosdk"
)

const (
	complete   = "COMPLETE"
	incomplete = "INCOMPLETE"
	unknown    = "UNKNOWN"
)

type anomalyLimiter struct {
	anomalyBudget
	attempted, got int
	next           time.Time
	stop           string
}

func (l *anomalyLimiter) blocked(get bool) string {
	if l.stop != "" {
		return l.stop
	}
	if l.attempted >= l.attempts {
		l.stop = "HTTP_BUDGET"
		return l.stop
	}
	if get && l.got >= l.gets {
		return "GET_BUDGET"
	}
	return ""
}

func (l *anomalyLimiter) before(ctx context.Context, get bool) string {
	if reason := l.blocked(get); reason != "" {
		return reason
	}
	if ctx.Err() != nil {
		return transportFailure(ctx.Err())
	}
	l.attempted++
	if get {
		l.got++
	}
	l.next = time.Now().Add(l.interval)
	return ""
}

func (l *anomalyLimiter) wait(ctx context.Context) {
	if delay := time.Until(l.next); delay > 0 {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
	}
}

func retryAt(value string, now time.Time) time.Time {
	if seconds, err := strconv.ParseUint(value, 10, 64); err == nil {
		// A delay beyond the maximum run deadline cannot permit a retry.
		return now.Add(time.Duration(min(seconds, 601)) * time.Second)
	}
	if date, err := http.ParseTime(value); err == nil {
		return date
	}
	return now
}

type anomalyPortal struct {
	sdk      *b24.Client
	observer *observer
	limit    *anomalyLimiter
}

func (p anomalyPortal) call(ctx context.Context, method string, params b24.Params) (*b24.CallResult, string) {
	for attempt := 0; ; attempt++ {
		if reason := p.limit.blocked(method == "crm.item.get"); reason != "" {
			return nil, reason
		}
		p.limit.wait(ctx)
		if ctx.Err() != nil {
			return nil, transportFailure(ctx.Err())
		}
		p.observer.reset()
		result, err := p.sdk.Core().Call(ctx, method, params)
		if p.observer.quota && len(p.observer.responses) > 0 {
			p.limit.stop = p.observer.responses[0].code
		}
		if p.limit.stop != "" {
			return nil, p.limit.stop
		}
		status := p.observer.status(err)
		httpStatus := p.observer.httpStatus
		transient := httpStatus == 500 || httpStatus == 502 || httpStatus == 503 || httpStatus == 504
		if transient {
			if next := retryAt(p.observer.retryAfter, time.Now()); next.After(p.limit.next) {
				p.limit.next = next
			}
		}
		if attempt != 0 || status != "HTTP_ERROR" || !transient {
			return result, status
		}
	}
}

type anomalyScan struct {
	field                   int
	offset, received, total int
	totalMissing            bool
	last                    b24.ID
	status, reason          string
	semanticUnknown         bool
	items                   map[b24.ID][]anomalyHit
}

func (s *anomalyScan) page(ctx context.Context, p anomalyPortal, variant anomalyVariant) bool {
	params := listParams(nil)
	params["filter"] = map[string]string{"%" + crmFields[s.field].key: variant.Query}
	if s.offset > 0 {
		params["start"] = s.offset
	}
	result, status := p.call(ctx, listMethod, params)
	if status != "PASS" {
		s.status, s.reason = incomplete, status
		return false
	}
	if len(p.observer.responses) != 1 || len(p.observer.starts) != 1 {
		s.status, s.reason = incomplete, "INVALID_RESPONSE"
		return false
	}
	e := p.observer.responses[0]
	raw, ok := b24.Unwrap(result.Result, "items")
	var rows []json.RawMessage
	if !ok || json.Unmarshal(raw, &rows) != nil {
		s.status, s.reason = incomplete, "INVALID_ITEMS"
		return true
	}
	validRows := true
	for _, row := range rows {
		id, card := readAnomalyCard(row)
		if id <= 0 {
			validRows = false
			continue
		}
		if id <= s.last {
			validRows = false
		}
		s.last = max(s.last, id)
		s.items[id] = append(s.items[id], anomalyHit{field: s.field, variant: variant.ID, fingerprint: card.fingerprint})
		if !card.matches(s.field, variant.Query) {
			s.semanticUnknown = true
		}
	}
	s.received += len(rows)
	if !checkPage(e, p.observer.starts[0], s.offset, s.received, result.Next) {
		s.status, s.reason = incomplete, "INVALID_PAGINATION"
		return true
	}
	if !validRows {
		s.status, s.reason = incomplete, "INVALID_ID_ORDER"
		return true
	}
	if e.Total.unknown() {
		s.totalMissing = true
	}
	if e.Total.Valid {
		if s.total >= 0 && s.total != e.Total.Value {
			s.status, s.reason = incomplete, "INCONSISTENT_TOTAL"
			return true
		}
		s.total = e.Total.Value
	}
	if result.Next != nil {
		if s.total >= 0 && s.total <= s.received {
			s.status, s.reason = incomplete, "INCONSISTENT_TOTAL"
			return true
		}
		s.offset = *result.Next
		return true
	}
	switch {
	case s.total >= 0 && s.total != s.received:
		s.status, s.reason = incomplete, "INCONSISTENT_TOTAL"
	case s.totalMissing:
		s.status, s.reason = unknown, "UNKNOWN_TOTAL"
	default:
		s.status = complete
	}
	return true
}

func scanAnomalyVariant(ctx context.Context, portal anomalyPortal, variant anomalyVariant) [4]anomalyScan {
	var scans [4]anomalyScan
	for i := range scans {
		scans[i] = anomalyScan{field: i + 1, total: -1, items: make(map[b24.ID][]anomalyHit)}
	}
	pages := 0
	for {
		active := false
		for i := range scans {
			s := &scans[i]
			if s.status != "" {
				continue
			}
			if pages == portal.limit.pages {
				s.status, s.reason = incomplete, "PAGE_BUDGET"
				continue
			}
			active = true
			if s.page(ctx, portal, variant) {
				pages++
			}
		}
		if !active {
			return scans
		}
	}
}
