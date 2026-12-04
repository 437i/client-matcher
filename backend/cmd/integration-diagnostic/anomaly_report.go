//go:build integrationdiagnostic

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/437i/client-matcher/backend/internal/adapters/outbound/crm/bitrix24"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	b24 "github.com/bitrix24/b24gosdk"
)

type anomalyCard struct {
	names       [4]string
	badNames    [4]bool
	date        client.Date
	badDate     bool
	fingerprint [sha256.Size]byte
}

type anomalyHit struct {
	field, variant int
	fingerprint    [sha256.Size]byte
}

func readAnomalyCard(raw json.RawMessage) (b24.ID, anomalyCard) {
	var item map[string]json.RawMessage
	var id b24.ID
	var card anomalyCard
	if json.Unmarshal(raw, &item) != nil || json.Unmarshal(item["id"], &id) != nil || id <= 0 {
		return 0, card
	}
	var values [5]json.RawMessage
	for i := range values {
		values[i] = item[crmFields[i+1].key]
	}
	for i := range card.names {
		value := values[i]
		card.badNames[i] = value != nil && json.Unmarshal(value, &card.names[i]) != nil
	}
	if date := values[4]; date != nil {
		// Isolate the date from the name fields before using the existing decoder.
		probe := append([]byte(`{"id":1,"`+crmFields[5].key+`":`), date...)
		record, err := bitrix24.DiagnosticDecodeItem(append(probe, '}'))
		card.badDate = err != nil
		if record.Birthday != nil {
			card.date = *record.Birthday
		}
	}
	// Compare only the requested fields and retain a fixed-size snapshot of each hit.
	encoded, _ := json.Marshal(values)
	card.fingerprint = sha256.Sum256(encoded)
	return id, card
}

func (c anomalyCard) matches(field int, query string) bool {
	return !c.badNames[field-1] && strings.Contains(client.NormalizeName(c.names[field-1]), client.NormalizeName(query))
}

type anomalyStats struct {
	Found         int            `json:"found_unique"`
	Received      int            `json:"received"`
	Usable        int            `json:"usable_names"`
	Consistent    int            `json:"consistent_names"`
	MissingFields [4]int         `json:"missing_name_fields"`
	Alternative   int            `json:"alternative_names"`
	Conflict      int            `json:"conflicting_names"`
	Ambiguous     int            `json:"ambiguous_names"`
	Dates         map[string]int `json:"dates"`
	Cards         string         `json:"card_status"`
	Analysis      string         `json:"analysis_status"`
	Reasons       []string       `json:"reasons,omitempty"`
}

type anomalyFieldReport struct {
	Field      string   `json:"field"`
	Found      int      `json:"found_unique"`
	Pagination string   `json:"pagination_status"`
	Semantics  string   `json:"search_status"`
	Reasons    []string `json:"reasons,omitempty"`
}

type anomalyVariantReport struct {
	ID       int                  `json:"id"`
	Category string               `json:"category"`
	Status   string               `json:"status"`
	Fields   []anomalyFieldReport `json:"fields"`
	anomalyStats
}

type anomalyRowReport struct {
	Number   int                    `json:"row"`
	Category string                 `json:"category"`
	Status   string                 `json:"status"`
	Variants []anomalyVariantReport `json:"variants"`
	anomalyStats
}

func combineStatus(a, b string) string {
	if a == incomplete || b == incomplete {
		return incomplete
	}
	if a == unknown || b == unknown {
		return unknown
	}
	return complete
}

func addReason(reasons *[]string, reason string) {
	if reason != "" && !slices.Contains(*reasons, reason) {
		*reasons = append(*reasons, reason)
	}
}

func (s *anomalyStats) classifyName(card anomalyCard) {
	var values [4]string
	malformed := false
	for i, value := range card.names {
		values[i] = client.NormalizeName(value)
		if values[i] == "" && !card.badNames[i] {
			s.MissingFields[i]++
		}
		malformed = malformed || card.badNames[i]
	}
	title := strings.Fields(values[0])
	standard := len(title) == 2 || len(title) == 3
	if standard || (values[1] != "" && values[2] != "") {
		s.Usable++
	}
	if malformed {
		s.Analysis = incomplete
		addReason(&s.Reasons, "INVALID_NAME_FIELD")
	}
	if !standard {
		s.Ambiguous++
		return
	}
	conflict, alternative, compared := false, false, 0
	for i, word := range title {
		uf := values[i+1]
		if uf == "" {
			continue
		}
		compared++
		if word == uf {
			continue
		}
		if i == 1 && client.GivenNameAliases(word, uf) {
			alternative = true
		} else {
			conflict = true
		}
	}
	if conflict {
		s.Conflict++
	}
	if alternative {
		s.Alternative++
	}
	if !conflict && !alternative && !malformed && compared >= 2 {
		s.Consistent++
	} else if !conflict && !alternative {
		s.Ambiguous++
	}
}

type anomalyGet struct {
	card   anomalyCard
	reason string
}

func (p anomalyPortal) get(ctx context.Context, id b24.ID) anomalyGet {
	result, status := p.call(ctx, "crm.item.get", b24.Params{"entityTypeId": entityType, "id": id.Int64()})
	if status != "PASS" {
		return anomalyGet{reason: status}
	}
	raw, _ := b24.Unwrap(result.Result, "item")
	gotID, card := readAnomalyCard(raw)
	if gotID != id {
		return anomalyGet{reason: "INVALID_CARD"}
	}
	return anomalyGet{card: card}
}

func summarizeAnomaly(ids map[b24.ID][]anomalyHit, cache map[b24.ID]anomalyGet, siteDate client.Date) anomalyStats {
	s := anomalyStats{Found: len(ids), Cards: complete, Analysis: complete, Dates: map[string]int{
		"match": 0, "different": 0, "missing": 0, "invalid_or_unread": 0, "site_unavailable": 0,
	}}
	for _, id := range sortedAnomalyIDs(ids) {
		got := cache[id]
		if got.reason != "" {
			s.Cards, s.Analysis = incomplete, incomplete
			s.Dates["invalid_or_unread"]++
			addReason(&s.Reasons, got.reason)
			continue
		}
		s.Received++
		card := got.card
		s.classifyName(card)
		switch {
		case card.badDate:
			s.Dates["invalid_or_unread"]++
			s.Analysis = incomplete
			addReason(&s.Reasons, "INVALID_DATE")
		case card.date == (client.Date{}):
			s.Dates["missing"]++
		case siteDate == (client.Date{}):
			s.Dates["site_unavailable"]++
		case siteDate == card.date:
			s.Dates["match"]++
		default:
			s.Dates["different"]++
		}
		for _, previous := range ids[id] {
			if card.fingerprint != previous.fingerprint {
				s.Analysis = combineStatus(s.Analysis, unknown)
				addReason(&s.Reasons, "CARD_CHANGED")
				break
			}
		}
	}
	return s
}

func sortedAnomalyIDs(ids map[b24.ID][]anomalyHit) []b24.ID {
	keys := make([]b24.ID, 0, len(ids))
	for id := range ids {
		keys = append(keys, id)
	}
	slices.Sort(keys)
	return keys
}

func executeAnomalies(ctx context.Context, path string, b anomalyBudget, transport http.RoundTripper) (report, int) {
	r := report{Scope: anomalyScope, Overall: "BLOCKED"}
	if !b.valid() {
		r.Error = "INVALID_BUDGET"
		return r, 2
	}
	if os.Getenv("WEBHOOK_URL") != bitrixLoopbackURL {
		r.Error, r.Parameter = "INVALID_CONFIGURATION", "WEBHOOK_URL"
		return r, 2
	}
	data, err := readPrivateInput(path)
	if err != nil {
		r.Error = "INVALID_INPUT"
		return r, 2
	}
	input, err := decodeAnomalyInput(data)
	if err != nil {
		r.Error = "INVALID_INPUT"
		return r, 2
	}
	if !input.IngressConfirmed {
		r.Error = "INGRESS_LOGGING_NOT_CONFIRMED"
		return r, 2
	}
	ctx, cancel := context.WithTimeout(ctx, b.deadline)
	defer cancel()
	sdk, observer, closeTransport := newBitrixClient(bitrixLoopbackURL, transport)
	defer closeTransport()
	observer.budget = &anomalyLimiter{anomalyBudget: b}
	p := anomalyPortal{sdk: sdk, observer: observer, limit: observer.budget}
	r.Rows, r.Overall = p.run(ctx, input)
	if r.Overall != complete {
		return r, 1
	}
	return r, 0
}

func (p anomalyPortal) run(ctx context.Context, input anomalyInput) ([]anomalyRowReport, string) {
	rows := make([]anomalyRowReport, 0, len(input.Rows))
	cache := make(map[b24.ID]anomalyGet)
	overall := complete
	for _, row := range input.Rows {
		report := anomalyRowReport{Number: row.Number, Category: row.Category, Status: complete}
		rowIDs := make(map[b24.ID][]anomalyHit)
		variantIDs := make([]map[b24.ID][]anomalyHit, 0, len(row.Variants))
		for _, variant := range row.Variants {
			v := anomalyVariantReport{ID: variant.ID, Category: variant.Category, Status: complete}
			ids := make(map[b24.ID][]anomalyHit)
			for _, scan := range scanAnomalyVariant(ctx, p, variant) {
				f := anomalyFieldReport{Field: crmFields[scan.field].name, Found: len(scan.items), Pagination: scan.status, Semantics: complete}
				addReason(&f.Reasons, scan.reason)
				if scan.semanticUnknown || scan.status == incomplete {
					f.Semantics = unknown
					if scan.semanticUnknown {
						addReason(&f.Reasons, "SEARCH_SEMANTICS_UNCONFIRMED")
					}
				}
				for id, cards := range scan.items {
					ids[id] = append(ids[id], cards...)
				}
				v.Status = combineStatus(v.Status, combineStatus(f.Pagination, f.Semantics))
				v.Fields = append(v.Fields, f)
			}
			for id, cards := range ids {
				rowIDs[id] = append(rowIDs[id], cards...)
			}
			variantIDs = append(variantIDs, ids)
			report.Variants = append(report.Variants, v)
		}
		for _, id := range sortedAnomalyIDs(rowIDs) {
			if _, ok := cache[id]; !ok {
				cache[id] = p.get(ctx, id)
			}
		}
		var date client.Date
		if row.Date != nil {
			date, _ = client.ParseDate(*row.Date)
		}
		for i := range report.Variants {
			v := &report.Variants[i]
			v.anomalyStats = summarizeAnomaly(variantIDs[i], cache, date)
			v.Status = combineStatus(v.Status, combineStatus(v.Cards, v.Analysis))
			report.Status = combineStatus(report.Status, v.Status)
		}
		report.anomalyStats = summarizeAnomaly(rowIDs, cache, date)
		overall = combineStatus(overall, report.Status)
		rows = append(rows, report)
	}
	return rows, overall
}
