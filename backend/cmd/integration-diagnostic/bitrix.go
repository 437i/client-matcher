//go:build integrationdiagnostic

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/437i/client-matcher/backend/internal/adapters/outbound/crm/bitrix24"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	b24 "github.com/bitrix24/b24gosdk"
)

const entityType = 135
const paginationFailure = "FAIL_INCOMPLETE_OR_INVALID_PAGINATION"
const noControl = "SKIP_NO_CONTROL"
const listMethod = "crm.item.list"
const bitrixCallTimeout = 4 * time.Second

var crmFields = [...]struct{ name, key, metadata string }{
	{"id", "id", "integer"},
	{"title", "title", "string"},
	{"last_name", "ufCrm7_1657182997586", "string"},
	{"first_name", "ufCrm7_1656048402", "string"},
	{"patronymic", "ufCrm7_1656048409", "string"},
	{"birthday", "ufCrm7_1656048422", "date"},
}

type fieldShape struct {
	Kind       string `json:"kind"`
	Empty      bool   `json:"empty"`
	Compatible bool   `json:"decoder_compatible"`
	Format     string `json:"format,omitempty"`
	id         b24.ID
}

type recordShape map[string]fieldShape

func shapeOf(raw json.RawMessage) recordShape {
	var item map[string]json.RawMessage
	if json.Unmarshal(raw, &item) != nil || item == nil {
		return nil
	}
	shape := make(recordShape, len(crmFields))
	for _, field := range crmFields {
		value := item[field.key]
		state := fieldShape{Kind: jsonKind(value), Empty: b24.IsEmpty(value)}
		state.Compatible = oneOf(state.Kind, "missing", "null", "string")
		switch field.name {
		case "id":
			var id b24.ID
			state.Compatible = json.Unmarshal(value, &id) == nil && id > 0
			state.id = id
		case "birthday":
			state.Format = birthdayFormat(value, state)
			state.Compatible = state.Format != "unsupported"
		}
		shape[field.name] = state
	}
	return shape
}

func birthdayFormat(raw json.RawMessage, shape fieldShape) string {
	if oneOf(shape.Kind, "missing", "null") || (shape.Kind == "string" && shape.Empty) {
		return "empty"
	}
	if shape.Kind != "string" {
		return "unsupported"
	}
	// Decode with the production date rules, including its timezone offset validation.
	probe, err := json.Marshal(map[string]json.RawMessage{"id": json.RawMessage("1"), crmFields[5].key: raw})
	if err != nil {
		return "unsupported"
	}
	if _, err := bitrix24.DiagnosticDecodeItem(probe); err != nil {
		return "unsupported"
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return "unsupported"
	}
	if len(value) == len(time.DateOnly) {
		return "date_only"
	}
	return "rfc3339"
}

type shapeSummary map[string][]fieldShape

func (s shapeSummary) add(row recordShape) {
	for field, state := range row {
		state.id = 0
		if !containsShape(s[field], state) {
			s[field] = append(s[field], state)
		}
	}
}
func containsShape(states []fieldShape, want fieldShape) bool {
	for _, state := range states {
		if state == want {
			return true
		}
	}
	return false
}

func compatibleShape(shape recordShape) bool {
	if shape == nil {
		return false
	}
	for _, field := range shape {
		if !field.Compatible {
			return false
		}
	}
	return true
}

type metadataState struct {
	JSONKind    string `json:"kind"`
	Type        string `json:"type,omitempty"`
	TypeMatches bool   `json:"type_matches"`
	Multiple    *bool  `json:"is_multiple,omitempty"`
	Required    *bool  `json:"is_required,omitempty"`
}

func checkMetadata(result json.RawMessage) (map[string]metadataState, bool) {
	meta := map[string]metadataState{}
	fields, found := b24.Unwrap(result, "fields")
	valid := found && jsonKind(fields) == "object"
	for _, field := range crmFields {
		raw, _ := b24.Unwrap(fields, field.key)
		state := metadataState{JSONKind: jsonKind(raw)}
		kind, _ := b24.Unwrap(raw, "type")
		var name string
		if json.Unmarshal(kind, &name) == nil {
			state.TypeMatches = name == field.metadata || (field.name == "birthday" && name == "datetime")
			if field.name == "birthday" && state.TypeMatches {
				state.Type = name
			}
		}
		state.Required = metadataBool(raw, "isRequired")
		state.Multiple = metadataBool(raw, "isMultiple")
		valid = valid && state.JSONKind == "object" && state.TypeMatches && state.Required != nil && state.Multiple != nil && !*state.Multiple
		meta[field.name] = state
	}
	return meta, valid
}

func metadataBool(raw json.RawMessage, key string) *bool {
	value, _ := b24.Unwrap(raw, key)
	var bit bool
	if jsonKind(value) != "bool" || json.Unmarshal(value, &bit) != nil {
		return nil
	}
	return &bit
}

type condition struct{ Field, Value string }

func listParams(conditions []condition) b24.Params {
	selected := make([]string, 0, len(crmFields))
	for _, field := range crmFields {
		selected = append(selected, field.key)
	}
	or := map[string]any{"logic": "OR"}
	for i, condition := range conditions {
		or[strconv.Itoa(i)] = map[string]string{"%" + condition.Field: condition.Value}
	}
	return b24.Params{"entityTypeId": entityType, "select": selected, "order": map[string]string{"id": "ASC"}, "filter": map[string]any{"0": or}}
}

type listPage struct {
	IDs       []int64
	Control   recordShape
	ControlID int64
}

func analyzeRows(rows []json.RawMessage, control int64, summary shapeSummary) (listPage, bool) {
	page := listPage{IDs: make([]int64, 0, len(rows))}
	valid := true
	for _, row := range rows {
		shape := shapeOf(row)
		if summary != nil {
			summary.add(shape)
		}
		record, err := bitrix24.DiagnosticDecodeItem(row)
		rawID, _ := b24.Unwrap(row, "id")
		var id b24.ID
		if json.Unmarshal(rawID, &id) == nil && id > 0 {
			page.IDs = append(page.IDs, id.Int64())
			if id.Int64() == control {
				page.Control = shape
				page.ControlID = id.Int64()
			}
		}
		if err != nil || !compatibleShape(shape) || canonicalID(record.ID) != id.Int64() {
			valid = false
		}
	}
	return page, valid
}

func checkPage(e envelope, start numberMeta, offset, received int, sdkNext *int) bool {
	if offset == 0 && start.Kind != "missing" || offset > 0 && (!start.Valid || start.Value != offset) {
		return false
	}
	if (e.ItemsKind != "array" && !(e.ItemsKind == "null" && e.Rows == 0)) || e.Rows > 50 {
		return false
	}
	if !e.Total.unknown() && (!e.Total.Valid || e.Total.Value < received) {
		return false
	}
	if oneOf(e.Next.Kind, "missing", "null") {
		return sdkNext == nil && (!e.Total.Valid || e.Total.Value == received)
	}
	return e.Next.Valid && e.Next.Value > offset && e.Next.Value == offset+e.Rows && e.Rows > 0 &&
		sdkNext != nil && *sdkNext == e.Next.Value && (!e.Total.Valid || e.Total.Value > received)
}

func (o *observer) annotate(g *group, check string) {
	if len(o.responses) > 0 {
		g.Observations[check+"_http"] = o.responses
	}
}

func probeList(ctx context.Context, sdk *b24.Client, o *observer, params b24.Params, control int64, summary shapeSummary) (listPage, string) {
	o.reset()
	result, err := sdk.Core().Call(ctx, listMethod, params, b24.WithIdempotent(), b24.WithTimeout(bitrixCallTimeout))
	if status := o.status(err); status != "PASS" {
		return listPage{}, status
	}
	if len(o.responses) != 1 || len(o.starts) != 1 {
		return listPage{}, "INVALID_RESPONSE"
	}
	e := o.responses[0]
	if !checkPage(e, o.starts[0], 0, e.Rows, result.Next) {
		return listPage{}, paginationFailure
	}
	raw, _ := b24.Unwrap(result.Result, "items")
	var rows []json.RawMessage
	if json.Unmarshal(raw, &rows) != nil {
		return listPage{}, "INVALID_RESPONSE"
	}
	page, valid := analyzeRows(rows, control, summary)
	if !valid {
		return page, "FAIL_LIST_SHAPE"
	}
	return page, "PASS"
}

func runPagination(ctx context.Context, sdk *b24.Client, o *observer, params b24.Params, summary shapeSummary, g *group) string {
	o.reset()
	defer o.annotate(g, "pagination")
	pager, err := sdk.Core().Pages(listMethod, params, b24.WithCallOptions(b24.WithTimeout(bitrixCallTimeout)))
	if err != nil {
		return "INVALID_RESPONSE"
	}
	offset, received := 0, 0
	var lastID int64
	var firstTotal numberMeta
	for index := 0; index < 2; index++ {
		next := pager.Next(ctx)
		if errors.Is(pager.Err(), b24.ErrCursorStalled) || errors.Is(pager.Err(), b24.ErrNoRows) {
			return paginationFailure
		}
		if status := o.status(pager.Err()); status != "PASS" {
			return status
		}
		if !next || len(o.responses) != index+1 || len(o.starts) != index+1 || pager.Page() == nil {
			return paginationFailure
		}
		e := o.responses[index]
		if len(pager.Rows()) != e.Rows {
			return paginationFailure
		}
		received += e.Rows
		if !checkPage(e, o.starts[index], offset, received, pager.Page().Next) {
			return paginationFailure
		}
		if index == 0 {
			firstTotal = e.Total
		} else if firstTotal.Valid && ((e.Total.Valid && firstTotal.Value != e.Total.Value) || (e.Next.Valid && firstTotal.Value <= received)) {
			return paginationFailure
		}
		if e.Total.unknown() {
			g.Observations["pagination_total"] = "UNKNOWN_TOTAL"
		}
		page, valid := analyzeRows(pager.Rows(), 0, summary)
		if !valid {
			return "FAIL_LIST_SHAPE"
		}
		for _, id := range page.IDs {
			if id <= lastID {
				return paginationFailure
			}
			lastID = id
		}
		g.Observations["pagination_pages"] = index + 1
		if pager.Page().Next == nil {
			if firstTotal.Valid && firstTotal.Value != received {
				return paginationFailure
			}
			g.Observations["pagination_end_observed"] = true
			g.Observations["pagination_complete"] = firstTotal.Valid && e.Total.Valid
			if index == 0 {
				return "SKIP_NO_NEXT"
			}
			return "PASS"
		}
		offset = *pager.Page().Next
	}
	g.Observations["pagination_end_observed"] = false
	g.Observations["pagination_complete"] = false
	return "NEXT_VALID"
}

func orConditions(positive string, fragment string) ([]condition, error) {
	conditions := make([]condition, 0, 4)
	for i, field := range crmFields[1:5] {
		value := fragment
		if field.name != positive {
			var random [16]byte
			if _, err := rand.Read(random[:]); err != nil {
				return nil, err
			}
			value = "diag" + strconv.Itoa(i) + hex.EncodeToString(random[:])
		}
		conditions = append(conditions, condition{field.key, value})
	}
	return conditions, nil
}

func checkBitrix(parent context.Context, url string, input diagnosticInput, transport http.RoundTripper) *group {
	ctx, cancel := context.WithTimeout(parent, 90*time.Second)
	defer cancel()
	sdk, o, closeTransport := newBitrixClient(url, transport)
	defer closeTransport()
	g := newGroup()
	var summary = shapeSummary{}
	g.Observations["list_field_shapes"] = summary
	b := input.Bitrix
	control := canonicalID(b.ControlID)
	fragments := [4]string{b.Fragments.Title, b.Fragments.LastName, b.Fragments.FirstName, b.Fragments.Patronymic}
	optional := []string{"substring_title", "substring_last_name", "substring_first_name", "substring_patronymic", "or", "list_shape", "pagination", "get", "date_format", "adapter_search"}
	for _, step := range optional {
		g.Checks[step] = noControl
	}
	g.skipDateFilter(noControl)
	if b.DateFilterField != "" {
		switch {
		case !input.Admin.Ingress && !input.Admin.IngressRiskAccepted:
			g.skipDateFilter("SKIP_INGRESS_LOGGING_NOT_CONFIRMED")
		default:
			g.skipDateFilter("SKIP_FIELDS_FAILED")
		}
	}
	defer func() {
		if o.quota {
			for _, step := range optional {
				if g.Checks[step] == noControl {
					g.Checks[step] = "SKIP_BITRIX_QUOTA"
				}
			}
		}
		if len(summary) > 0 && g.Checks["list_shape"] == noControl {
			g.Checks["list_shape"] = "PASS"
			for _, states := range summary {
				for _, state := range states {
					if !state.Compatible {
						g.Checks["list_shape"] = "FAIL_LIST_SHAPE"
					}
				}
			}
		}
	}()
	fields, err := sdk.Core().Call(ctx, "crm.item.fields", b24.Params{"entityTypeId": entityType, "useOriginalUfNames": "N"}, b24.WithIdempotent(), b24.WithTimeout(bitrixCallTimeout))
	g.Checks["fields"] = o.status(err)
	o.annotate(g, "fields")
	if g.Checks["fields"] == "PASS" {
		metadata, valid := checkMetadata(fields.Result)
		g.Observations["field_metadata"] = metadata
		if !valid {
			g.Checks["fields"] = "FAIL_FIELD_METADATA"
		}
	}
	if o.quota {
		return g
	}
	if !input.Admin.Ingress && !input.Admin.IngressRiskAccepted {
		for _, step := range optional {
			g.Checks[step] = "SKIP_INGRESS_LOGGING_NOT_CONFIRMED"
		}
		return g
	}
	if g.Checks["fields"] != "PASS" {
		for _, step := range optional {
			g.Checks[step] = "SKIP_FIELDS_FAILED"
		}
		return g
	}
	if b.DateFilterField != "" {
		g.skipDateFilter("SKIP_ANCHOR_NOT_CONFIRMED")
	}
	if !input.Admin.Ingress {
		// The observer forwards only requests that pass its request and quota checks.
		next := o.transport
		o.transport = bitrixRiskTransport{next: next, observations: g.Observations}
	}
	var listControl recordShape
	var listControlID int64
	orIndex := -1
	for i, field := range crmFields[1:5] {
		fragment := fragments[i]
		if control == 0 || fragment == "" {
			continue
		}
		if b.ORField == field.name {
			orIndex = i
		}
		key := "substring_" + field.name
		page, status := probeList(ctx, sdk, o, listParams([]condition{{field.key, fragment}}), control, summary)
		g.Checks[key] = controlStatus(status, page.Control, o)
		o.annotate(g, key)
		if page.Control != nil && status == "PASS" {
			listControl = page.Control
			listControlID = page.ControlID
		}
		if o.quota {
			return g
		}
	}
	if orIndex >= 0 {
		conditions, err := orConditions(b.ORField, fragments[orIndex])
		if err != nil {
			g.Checks["or"] = "INTERNAL_ERROR"
			return g
		}
		page, status := probeList(ctx, sdk, o, listParams(conditions), control, summary)
		g.Checks["or"] = controlStatus(status, page.Control, o)
		o.annotate(g, "or")
		if page.Control != nil && status == "PASS" {
			listControl = page.Control
			listControlID = page.ControlID
		}
		if o.quota {
			return g
		}
	}
	if b.Pagination != "" {
		var conditions []condition
		for _, field := range crmFields[1:5] {
			conditions = append(conditions, condition{field.key, b.Pagination})
		}
		g.Checks["pagination"] = runPagination(ctx, sdk, o, listParams(conditions), summary, g)
		if o.quota {
			return g
		}
	}
	if listControl != nil {
		checkGet(ctx, sdk, o, g, b, listControlID, listControl)
		if o.quota {
			return g
		}
	}
	if b.DateFilterField != "" && g.Checks["substring_"+b.DateFilterField] == "PASS" {
		if match, _ := g.Observations["calendar_date_matches"].(bool); match && g.Checks["get"] == "PASS" && g.Checks["date_format"] == "PASS" {
			checkDateFilter(ctx, sdk, o, g, b, control)
			if o.quota {
				return g
			}
		} else {
			g.skipDateFilter("SKIP_CONTROL_BIRTHDAY_NOT_CONFIRMED")
		}
	}
	if b.Search != "" && control != 0 {
		checkAdapterSearch(ctx, sdk, o, g, b)
	}
	return g
}

type bitrixRiskTransport struct {
	next         http.RoundTripper
	observations map[string]any
}

func (t bitrixRiskTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if oneOf(req.URL.Path, "/crm.item.list.json", "/crm.item.get.json") {
		t.observations["ingress_logging_risk_accepted"] = true
	}
	return t.next.RoundTrip(req)
}

func controlStatus(status string, shape recordShape, o *observer) string {
	if status != "PASS" {
		return status
	}
	if shape != nil {
		return "PASS"
	}
	if o.responses[0].Next.Valid {
		return "SKIP_CONTROL_NOT_IN_FIRST_PAGE"
	}
	return "FAIL_CONTROL_NOT_FOUND"
}

func checkGet(ctx context.Context, sdk *b24.Client, o *observer, g *group, b bitrixInput, listID int64, listShape recordShape) {
	o.reset()
	// The matching positive ID was already decoded inside this run.
	id := strconv.FormatInt(listID, 10)
	record, err := bitrix24.NewWithClient(sdk).GetByID(ctx, id)
	g.Checks["get"] = o.status(err)
	o.annotate(g, "get")
	if len(o.responses) != 1 || !o.responses[0].Result || o.responses[0].Error {
		if g.Checks["get"] == "PASS" {
			g.Checks["get"] = "INVALID_RESPONSE"
		}
		return
	}
	shape := o.responses[0].Fields
	if shape == nil {
		if g.Checks["get"] == "PASS" {
			g.Checks["get"] = "INVALID_RESPONSE"
		}
		return
	}
	if g.Checks["get"] != "PASS" && !errors.Is(err, client.ErrInvalidSourceData) {
		return
	}
	typesMatch := map[string]bool{}
	for _, field := range crmFields {
		typesMatch[field.name] = listShape[field.name].Kind == shape[field.name].Kind
	}
	g.Observations["list_get_kind_matches"] = typesMatch
	g.Observations["get_field_shapes"] = shape
	if observedID := shape["id"]; observedID.Compatible {
		matches := observedID.id.Int64() == listID && (err != nil || record.ID == id)
		g.Observations["get_id_matches"] = matches
		if !matches {
			g.Checks["get"] = "FAIL_ID_MISMATCH"
		}
	}
	date := shape["birthday"]
	if date.Format == "unsupported" {
		g.Checks["date_format"] = "FAIL_DATE_FORMAT"
		return
	}
	if g.Checks["get"] == "FAIL_ID_MISMATCH" {
		return
	}
	if err != nil || !compatibleShape(shape) {
		g.Checks["get"] = "INVALID_RESPONSE"
		return
	}
	g.Checks["date_format"] = "PASS"
	if b.Birthday != "" {
		expected, _ := client.ParseDate(b.Birthday)
		match := record.Birthday != nil && *record.Birthday == expected
		g.Observations["calendar_date_matches"] = match
		if !match {
			g.Checks["date_format"] = "FAIL_DATE_MISMATCH"
		}
	}
}

func checkAdapterSearch(ctx context.Context, sdk *b24.Client, o *observer, g *group, b bitrixInput) {
	o.reset()
	records, err := bitrix24.NewDiagnosticRepo(sdk).Search(ctx, b.Search, ports.CRMSearchOptions{Limit: 100, Origin: "diagnostic"})
	defer o.annotate(g, "adapter_search")
	if status := o.status(nil); status != "PASS" {
		g.Checks["adapter_search"] = status
		return
	}
	offset, received := 0, 0
	var firstTotal numberMeta
	for i, e := range o.responses {
		received += e.Rows
		var cursor *int
		if e.Next.Valid {
			cursor = &e.Next.Value
		}
		if i >= len(o.starts) || !checkPage(e, o.starts[i], offset, received, cursor) {
			g.Checks["adapter_search"] = paginationFailure
			return
		}
		if e.Total.unknown() {
			g.Observations["adapter_search_total"] = "UNKNOWN_TOTAL"
		}
		if i == 0 {
			firstTotal = e.Total
		} else if firstTotal.Valid && ((e.Total.Valid && firstTotal.Value != e.Total.Value) || (!e.Next.Valid && firstTotal.Value != received) || (e.Next.Valid && firstTotal.Value <= received)) {
			g.Checks["adapter_search"] = paginationFailure
			return
		}
		offset = e.Next.Value
	}
	switch {
	case bitrix24.DiagnosticPageBudgetExceeded(err):
		g.Checks["adapter_search"] = "SKIP_TOO_BROAD"
	case err != nil:
		g.Checks["adapter_search"] = o.status(err)
	default:
		g.Checks["adapter_search"] = "FAIL_CONTROL_NOT_FOUND"
		for _, record := range records {
			if record.ID == b.ControlID {
				g.Checks["adapter_search"] = "PASS"
				break
			}
		}
	}
}
