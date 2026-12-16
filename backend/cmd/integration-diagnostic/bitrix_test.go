//go:build integrationdiagnostic

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	b24 "github.com/bitrix24/b24gosdk"
)

type fakeTransport func(*http.Request) (*http.Response, error)

func (f fakeTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(code int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
}

const testProxy = "http://127.0.0.1:8081/"

func metadataJSON() string {
	fields := map[string]any{}
	for _, f := range crmFields {
		fields[f.key] = map[string]any{"type": f.metadata, "isMultiple": false, "isRequired": false}
	}
	raw, _ := json.Marshal(map[string]any{"result": map[string]any{"fields": fields}})
	return string(raw)
}

func TestEnvelopeAndPaginationFields(t *testing.T) {
	for _, tc := range []struct {
		suffix, kind string
		valid        bool
		cursor       int
	}{
		{"", "missing", true, 0}, {`,"next":null`, "null", true, 0},
		{`,"next":1`, "number", true, 1}, {`,"next":"1"`, "string", true, 1},
		{`,"next":"bad"`, "string", false, 0}, {`,"next":true`, "bool", false, 0},
		{`,"next":0`, "number", false, 0}, {`,"total":2`, "missing", false, 0},
		{`,"next":null,"total":2`, "null", false, 0}, {`,"total":"1"`, "missing", true, 0},
		{`,"total":"bad"`, "missing", false, 0}, {`,"total":null`, "missing", true, 0},
		{`,"total":{}`, "missing", false, 0}, {`,"total":[]`, "missing", false, 0},
		{`,"total":1.5`, "missing", false, 0}, {`,"total":true`, "missing", false, 0},
		{`,"next":1,"total":2`, "number", true, 1}, {`,"next":1,"total":1`, "number", false, 1},
	} {
		e := inspectEnvelope(200, []byte(`{"result":{"items":[{"id":1}]}`+tc.suffix+"}"))
		var next *int
		if tc.cursor != 0 {
			next = &tc.cursor
		}
		if e.Next.Kind != tc.kind || checkPage(e, numberMeta{Kind: "missing"}, 0, 1, next) != tc.valid {
			t.Errorf("unexpected cursor verdict for %q", tc.suffix)
		}
	}
	for _, text := range []string{"[]", "null", "not-json"} {
		if inspectEnvelope(200, []byte(text)).JSON {
			t.Fatal("invalid envelope accepted")
		}
	}
}

func TestBitrixEmptyPages(t *testing.T) {
	for _, tc := range []struct {
		name, body, itemsKind, totalKind string
		knownTotal                       bool
	}{
		{"null items, zero total", `{"result":{"items":null},"total":0}`, "null", "number", true},
		{"empty array, null total", `{"result":{"items":[]},"total":null}`, "array", "null", false},
		{"null items and total", `{"result":{"items":null},"total":null}`, "null", "null", false},
		{"null items, missing total", `{"result":{"items":null}}`, "null", "missing", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			calls := 0
			transport := fakeTransport(func(*http.Request) (*http.Response, error) {
				calls++
				return response(200, tc.body)
			})
			sdk, o, closeClient := newBitrixClient(testProxy, transport)
			defer closeClient()
			params := listParams([]condition{{"title", "synthetic"}})
			page, err := sdk.Core().Call(ctx, listMethod, params, b24.WithTimeout(bitrixCallTimeout))
			if err != nil || page == nil || len(o.responses) != 1 || len(o.starts) != 1 {
				t.Fatal("SDK did not receive one valid page")
			}
			e := o.responses[0]
			if e.ItemsKind != tc.itemsKind || e.Rows != 0 || e.Total.Kind != tc.totalKind || e.Total.Valid != tc.knownTotal {
				t.Fatalf("unexpected wire observation: %+v", e)
			}
			if !checkPage(e, o.starts[0], 0, e.Rows, page.Next) {
				t.Error("valid empty page rejected")
			}

			calls = 0
			g := newGroup()
			g.Checks["pagination"] = runPagination(ctx, sdk, o, params, shapeSummary{}, g)
			if g.Checks["pagination"] != "SKIP_NO_NEXT" || calls != 1 {
				t.Errorf("pagination = %s after %d requests", g.Checks["pagination"], calls)
			}
			if _, code := outcome(g); code != 0 {
				t.Errorf("empty pagination exit code = %d", code)
			}
			var wantTotal any
			if !tc.knownTotal {
				wantTotal = "UNKNOWN_TOTAL"
			}
			if got := g.Observations["pagination_total"]; got != wantTotal {
				t.Errorf("pagination_total = %v, want %v", got, wantTotal)
			}
			observed, ok := g.Observations["pagination_http"].([]envelope)
			if !ok || len(observed) != 1 || observed[0].ItemsKind != tc.itemsKind || observed[0].Total.Kind != tc.totalKind {
				t.Error("pagination report lost the wire kinds")
			}

			control, status := probeList(ctx, sdk, o, params, 1, shapeSummary{})
			if status != "PASS" || len(control.IDs) != 0 || controlStatus(status, control.Control, o) != "FAIL_CONTROL_NOT_FOUND" {
				t.Errorf("unexpected empty control probe: %s", status)
			}
			checkAdapterSearch(ctx, sdk, o, g, bitrixInput{ControlID: "1", Search: "synthetic"})
			if got := g.Checks["adapter_search"]; got != "FAIL_CONTROL_NOT_FOUND" {
				t.Errorf("adapter_search = %s", got)
			}
			if got := g.Observations["adapter_search_total"]; got != wantTotal {
				t.Errorf("adapter_search_total = %v, want %v", got, wantTotal)
			}
		})
	}
}

func TestBitrixRejectsInvalidPageShapes(t *testing.T) {
	for _, body := range []string{
		`{"result":{}}`,
		`{"result":{"items":{}}}`,
		`{"result":{"items":""}}`,
		`{"result":{"items":0}}`,
		`{"result":{"items":false}}`,
		`{"result":{"items":[]},"total":"bad"}`,
		`{"result":{"items":[]},"total":true}`,
		`{"result":{"items":null},"total":1}`,
	} {
		t.Run(body, func(t *testing.T) {
			transport := fakeTransport(func(*http.Request) (*http.Response, error) { return response(200, body) })
			sdk, o, closeClient := newBitrixClient(testProxy, transport)
			defer closeClient()
			ctx := context.Background()
			params := listParams([]condition{{"title", "synthetic"}})
			g := newGroup()
			if got := runPagination(ctx, sdk, o, params, shapeSummary{}, g); got != paginationFailure {
				t.Errorf("pagination = %s", got)
			}
			checkAdapterSearch(ctx, sdk, o, g, bitrixInput{ControlID: "1", Search: "synthetic"})
			if got := g.Checks["adapter_search"]; got != paginationFailure {
				t.Errorf("adapter_search = %s", got)
			}
		})
	}
}

func TestMetadataAndWireShapes(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"fields": map[string]any{"id": map[string]any{"type": "integer", "isMultiple": "false", "isRequired": false}}})
	states, valid := checkMetadata(raw)
	if valid || states["id"].Multiple != nil {
		t.Fatal("invalid metadata accepted")
	}
	full := metadataJSON()
	result, _ := inspectResult(full)
	if _, valid := checkMetadata(result); !valid {
		t.Fatal("valid metadata rejected")
	}
	shape := shapeOf(json.RawMessage(`{"id":123,"title":null,"ufCrm7_1657182997586":"","ufCrm7_1656048402":false,"ufCrm7_1656048409":[],"ufCrm7_1656048422":{}}`))
	for key, kind := range map[string]string{"title": "null", "last_name": "string", "first_name": "bool", "patronymic": "array", "birthday": "object"} {
		if shape[key].Kind != kind || !shape[key].Empty {
			t.Fatal("empty shapes conflated")
		}
	}
	if compatibleShape(shape) || shapeOf(json.RawMessage(`{"id":2}`))["title"].Kind != "missing" {
		t.Fatal("decoder compatibility or missing field lost")
	}
}

func inspectResult(body string) (json.RawMessage, error) {
	var e struct{ Result json.RawMessage }
	err := json.Unmarshal([]byte(body), &e)
	return e.Result, err
}

func TestPaginationStopsAtTwoPages(t *testing.T) {
	for _, duplicate := range []bool{false, true} {
		calls := 0
		transport := fakeTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if calls > 2 {
				t.Fatal("third page requested")
			}
			var params map[string]any
			if err := json.NewDecoder(r.Body).Decode(&params); err != nil {
				t.Fatal("invalid request")
			}
			if calls == 1 && params["start"] != nil || calls == 2 && params["start"] != float64(1) {
				t.Fatal("wrong start")
			}
			id := calls
			if duplicate {
				id = 1
			}
			return response(200, fmt.Sprintf(`{"result":{"items":[{"id":%d}]},"next":"%d","total":3}`, id, calls))
		})
		sdk, o, close := newBitrixClient(testProxy, transport)
		status := runPagination(context.Background(), sdk, o, listParams([]condition{{"title", "synthetic"}}), shapeSummary{}, newGroup())
		close()
		want := "NEXT_VALID"
		if duplicate {
			want = paginationFailure
		}
		if status != want || calls != 2 {
			t.Fatalf("got %s after %d calls", status, calls)
		}
	}
}

func TestBitrixORGetAndPrivacy(t *testing.T) {
	const syntheticID = "912345678"
	const marker = "private-name-marker"
	var input diagnosticInput
	input.Admin.Ingress = true
	input.Bitrix.ControlID = syntheticID
	input.Bitrix.Fragments.LastName = marker
	input.Bitrix.ORField = "last_name"
	input.Bitrix.Birthday = "2000-01-01"
	listCalls, getCalls := 0, 0
	transport := fakeTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/crm.item.fields.json":
			return response(200, metadataJSON())
		case "/crm.item.list.json":
			listCalls++
			var params struct {
				Filter map[string]map[string]json.RawMessage
			}
			if json.NewDecoder(r.Body).Decode(&params) != nil {
				t.Fatal("invalid list request")
			}
			outer := params.Filter["0"]
			if string(outer["logic"]) != `"OR"` || listCalls == 1 && len(outer) != 2 || listCalls == 2 && len(outer) != 5 {
				t.Fatal("wrong OR group")
			}
			positive := 0
			negatives := map[string]bool{}
			for key, raw := range outer {
				if key == "logic" {
					continue
				}
				var condition map[string]string
				if json.Unmarshal(raw, &condition) != nil || len(condition) != 1 {
					t.Fatal("wrong condition")
				}
				for field, value := range condition {
					if value == marker {
						if field != "%"+crmFields[2].key {
							t.Fatal("wrong positive field")
						}
						positive++
					} else if !strings.HasPrefix(value, "diag") || len(value) != 37 || negatives[value] {
						t.Fatal("wrong synthetic negative")
					}
					negatives[value] = true
				}
			}
			if positive != 1 {
				t.Fatal("missing single positive stimulus")
			}
			return response(200, `{"result":{"items":[{"id":`+syntheticID+`,"title":"`+marker+`"}]},"total":1}`)
		case "/crm.item.get.json":
			getCalls++
			var req struct{ ID int64 }
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.ID != canonicalID(syntheticID) {
				t.Fatal("wrong get ID")
			}
			return response(200, `{"result":{"item":{"id":"`+syntheticID+`","title":"`+marker+`","ufCrm7_1656048422":"2000-01-01T23:59:59-03:00"}}}`)
		default:
			t.Fatal("unexpected REST operation")
			return nil, nil
		}
	})
	g := checkBitrix(context.Background(), testProxy, input, transport)
	if listCalls != 2 || getCalls != 1 || g.Checks["or"] != "PASS" || g.Checks["get"] != "PASS" || g.Observations["calendar_date_matches"] != true {
		t.Fatalf("unexpected checks: %v", g.Checks)
	}
	report, _ := json.Marshal(g)
	for _, value := range []string{marker, syntheticID, testProxy, input.Bitrix.Birthday} {
		if strings.Contains(string(report), value) {
			t.Fatal("sensitive value escaped")
		}
	}
}

type trackedResponseBody struct {
	*strings.Reader
	closed bool
}

func (b *trackedResponseBody) Close() error {
	b.closed = true
	return nil
}

func TestBitrixResponseLimits(t *testing.T) {
	const mib = 1 << 20
	const listJSON = `{"result":{"items":[]}}`
	const getJSON = `{"result":{"item":{"id":1}}}`
	fieldsJSON := metadataJSON()
	for _, tc := range []struct {
		name, endpoint, body string
		size, wantRead       int
		status               string
	}{
		{"fields between limits", "fields", fieldsJSON, 1653479, 1653479, "PASS"},
		{"fields at limit", "fields", fieldsJSON, 2 * mib, 2 * mib, "PASS"},
		{"fields over limit", "fields", fieldsJSON, 2*mib + 16, 2*mib + 1, "RESPONSE_TOO_LARGE"},
		{"list at limit", "list", listJSON, mib, mib, "PASS"},
		{"list over limit", "list", listJSON, mib + 16, mib + 1, "RESPONSE_TOO_LARGE"},
		{"get at limit", "get", getJSON, mib, mib, "PASS"},
		{"get over limit", "get", getJSON, mib + 16, mib + 1, "RESPONSE_TOO_LARGE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := tc.body + strings.Repeat(" ", tc.size-len(tc.body))
			body := &trackedResponseBody{Reader: strings.NewReader(payload)}
			o := &observer{transport: fakeTransport(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
			})}
			req, err := http.NewRequest(http.MethodPost, testProxy+"crm.item."+tc.endpoint+".json", strings.NewReader(`{}`))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := o.RoundTrip(req)
			if status := o.status(err); status != tc.status {
				t.Fatalf("status = %s, want %s", status, tc.status)
			}
			if got := tc.size - body.Len(); got != tc.wantRead || !body.closed {
				t.Fatalf("original body: read %d bytes, closed = %t, want %d bytes and closed", got, body.closed, tc.wantRead)
			}
			if tc.status == "RESPONSE_TOO_LARGE" {
				if !errors.Is(err, errTooLarge) || resp != nil || len(o.responses) != 0 {
					t.Fatal("oversize response was not rejected before envelope inspection")
				}
				return
			}
			if err != nil || resp == nil {
				t.Fatalf("accepted response missing: %v", err)
			}
			defer resp.Body.Close()
			data, err := io.ReadAll(resp.Body)
			if err != nil || string(data) != payload {
				t.Fatal("accepted response body did not preserve the full JSON payload")
			}
		})
	}
}

func TestBitrixIngressPermission(t *testing.T) {
	for _, tc := range []struct {
		name, flags  string
		allowListGet bool
		riskUsed     bool
	}{
		{"omitted", `{}`, false, false},
		{"both false", `{"bitrix_ingress_logging_confirmed":false,"bitrix_ingress_logging_risk_accepted":false}`, false, false},
		{"confirmed", `{"bitrix_ingress_logging_confirmed":true}`, true, false},
		{"risk accepted", `{"bitrix_ingress_logging_risk_accepted":true}`, true, true},
		{"both true", `{"bitrix_ingress_logging_confirmed":true,"bitrix_ingress_logging_risk_accepted":true}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input, err := decodeInput([]byte(`{"bitrix":{"control_item_id":"123","field_fragments":{"title":"sample"}},"admin_confirmations":` + tc.flags + `}`))
			if err != nil {
				t.Fatalf("decode input: %v", err)
			}
			var calls []string
			transport := fakeTransport(func(r *http.Request) (*http.Response, error) {
				calls = append(calls, r.URL.Path)
				switch r.URL.Path {
				case "/crm.item.fields.json":
					return response(200, metadataJSON())
				case "/crm.item.list.json":
					return response(200, `{"result":{"items":[{"id":123,"title":"sample"}]},"total":1}`)
				case "/crm.item.get.json":
					return response(200, `{"result":{"item":{"id":123,"title":"sample"}}}`)
				default:
					t.Fatalf("unexpected REST operation: %s", r.URL.Path)
					return nil, nil
				}
			})
			g := checkBitrix(context.Background(), testProxy, input, transport)
			wantCalls := []string{"/crm.item.fields.json"}
			wantCheck, wantCode := "SKIP_INGRESS_LOGGING_NOT_CONFIRMED", 2
			if tc.allowListGet {
				wantCalls = append(wantCalls, "/crm.item.list.json", "/crm.item.get.json")
				wantCheck, wantCode = "PASS", 0
			}
			if !slices.Equal(calls, wantCalls) || g.Checks["fields"] != "PASS" ||
				g.Checks["substring_title"] != wantCheck || g.Checks["get"] != wantCheck {
				t.Fatalf("calls = %v, checks = %v", calls, g.Checks)
			}
			if value, present := g.Observations["ingress_logging_risk_accepted"]; present != tc.riskUsed || present && value != true {
				t.Fatalf("risk acceptance observation = %v, present = %v", value, present)
			}
			if _, code := outcome(g); code != wantCode {
				t.Errorf("exit code = %d, want %d", code, wantCode)
			}
		})
	}
}

func TestBitrixIngressRiskWithoutListGet(t *testing.T) {
	for _, tc := range []struct {
		name, body, fields, optional string
		statusCode                   int
	}{
		{"no control", metadataJSON(), "PASS", noControl, 200},
		{"fields error", `{"error":"ACCESS_DENIED"}`, "ACCESS_DENIED", "SKIP_FIELDS_FAILED", 403},
		{"oversized fields", strings.Repeat("x", maxFieldsResponse+1), "RESPONSE_TOO_LARGE", "SKIP_FIELDS_FAILED", 200},
		{"fields quota", `{"error":"QUERY_LIMIT_EXCEEDED"}`, "QUERY_LIMIT_EXCEEDED", "SKIP_BITRIX_QUOTA", 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var input diagnosticInput
			input.Admin.IngressRiskAccepted = true
			if tc.optional != noControl {
				input.Bitrix.ControlID = "123"
				input.Bitrix.Fragments.Title = "sample"
			}
			var calls []string
			transport := fakeTransport(func(r *http.Request) (*http.Response, error) {
				calls = append(calls, r.URL.Path)
				return response(tc.statusCode, tc.body)
			})
			g := checkBitrix(context.Background(), testProxy, input, transport)
			if !slices.Equal(calls, []string{"/crm.item.fields.json"}) {
				t.Fatalf("unexpected REST calls: %v", calls)
			}
			if g.Checks["fields"] != tc.fields || len(g.Checks) != 11+len(dateFilterChecks) {
				t.Fatalf("unexpected checks: %v", g.Checks)
			}
			for step, status := range g.Checks {
				if slices.Contains(dateFilterChecks[:], step) {
					if status != noControl {
						t.Errorf("%s = %s, want %s", step, status, noControl)
					}
					continue
				}
				if step != "fields" && status != tc.optional {
					t.Errorf("%s = %s, want %s", step, status, tc.optional)
				}
			}
			if value, present := g.Observations["ingress_logging_risk_accepted"]; present {
				t.Errorf("unexpected risk acceptance observation: %v", value)
			}
		})
	}
}

func TestBitrixIngressRiskWithFailedList(t *testing.T) {
	for _, wantStatus := range []string{"TRANSPORT_ERROR", "ACCESS_DENIED"} {
		t.Run(wantStatus, func(t *testing.T) {
			var input diagnosticInput
			input.Admin.IngressRiskAccepted = true
			input.Bitrix.ControlID = "123"
			input.Bitrix.Fragments.Title = "sample"
			var calls []string
			transport := fakeTransport(func(r *http.Request) (*http.Response, error) {
				calls = append(calls, r.URL.Path)
				if r.URL.Path == "/crm.item.fields.json" {
					return response(200, metadataJSON())
				}
				if wantStatus == "TRANSPORT_ERROR" {
					return nil, errors.New("synthetic transport error")
				}
				return response(403, `{"error":"ACCESS_DENIED"}`)
			})
			g := checkBitrix(context.Background(), testProxy, input, transport)
			if !slices.Equal(calls, []string{"/crm.item.fields.json", "/crm.item.list.json"}) ||
				g.Checks["fields"] != "PASS" || g.Checks["substring_title"] != wantStatus || g.Checks["get"] != noControl {
				t.Fatalf("calls = %v, checks = %v", calls, g.Checks)
			}
			if value := g.Observations["ingress_logging_risk_accepted"]; value != true {
				t.Errorf("risk acceptance observation = %v, want true", value)
			}
		})
	}
}

func TestBitrixIngressAndQuota(t *testing.T) {
	for _, mode := range []string{"ingress", "quota", "empty-error", "oversize"} {
		calls := 0
		var in diagnosticInput
		in.Admin.Ingress = mode != "ingress"
		in.Bitrix.ControlID = "123"
		in.Bitrix.Fragments.Title = "synthetic private marker"
		in.Bitrix.Fragments.LastName = "second"
		transport := fakeTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			switch mode {
			case "oversize":
				return response(200, strings.Repeat("x", (2<<20)+1))
			case "empty-error":
				return response(200, `{"error":"","error_description":"private marker https://invalid/token","result":{}}`)
			case "quota":
				if calls == 2 {
					return response(503, `{"error":"QUERY_LIMIT_EXCEEDED","error_description":"private marker"}`)
				}
			}
			if calls != 1 || r.URL.Path != "/crm.item.fields.json" {
				t.Fatal("unexpected extra call")
			}
			return response(200, metadataJSON())
		})
		g := checkBitrix(context.Background(), testProxy, in, transport)
		raw, _ := json.Marshal(g)
		if strings.Contains(string(raw), "private marker") {
			t.Fatal("raw message escaped")
		}
		switch mode {
		case "ingress":
			if calls != 1 || g.Checks["get"] != "SKIP_INGRESS_LOGGING_NOT_CONFIRMED" {
				t.Fatal("ingress gate failed")
			}
		case "quota":
			if calls != 2 || g.Checks["substring_title"] != "QUERY_LIMIT_EXCEEDED" {
				t.Fatal("quota did not stop checks")
			}
		case "oversize":
			if g.Checks["fields"] != "RESPONSE_TOO_LARGE" {
				t.Fatal("oversized body accepted")
			}
		case "empty-error":
			if g.Checks["fields"] != "BITRIX_API_ERROR" {
				t.Fatal("2xx error accepted")
			}
		}
	}
}

func TestBitrixGetResponse(t *testing.T) {
	for _, tc := range []struct {
		name, body, status string
		idMatches          any
		code               int
	}{
		{"missing result", `{}`, "INVALID_RESPONSE", nil, 1},
		{"missing item", `{"result":{}}`, "INVALID_RESPONSE", nil, 1},
		{"null item", `{"result":{"item":null}}`, "INVALID_RESPONSE", nil, 1},
		{"array item", `{"result":{"item":[]}}`, "INVALID_RESPONSE", nil, 1},
		{"missing ID", `{"result":{"item":{}}}`, "INVALID_RESPONSE", nil, 1},
		{"wrong ID", `{"result":{"item":{"id":987654321}}}`, "FAIL_ID_MISMATCH", false, 1},
		{"matching ID", `{"result":{"item":{"id":"123456789"}}}`, "PASS", true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sdk, observed, closeClient := newBitrixClient(testProxy, fakeTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/crm.item.get.json" {
					t.Fatal("unexpected REST operation")
				}
				return response(http.StatusOK, tc.body)
			}))
			defer closeClient()
			g := newGroup()
			checkGet(context.Background(), sdk, observed, g, bitrixInput{}, 123456789, nil)
			if _, code := outcome(g); g.Checks["get"] != tc.status || code != tc.code {
				t.Fatalf("get=%s code=%d", g.Checks["get"], code)
			}
			if got, present := g.Observations["get_id_matches"]; got != tc.idMatches || present != (tc.idMatches != nil) {
				t.Fatal("wrong ID comparison observation")
			}
			raw, err := json.Marshal(g)
			if err != nil || strings.Contains(string(raw), "123456789") || strings.Contains(string(raw), "987654321") {
				t.Fatal("unsafe report")
			}
		})
	}
}

func TestProductionSearchStopsAtTwoPages(t *testing.T) {
	calls := 0
	transport := fakeTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if calls > 2 {
			t.Fatal("production Search requested a third page")
		}
		return response(200, fmt.Sprintf(`{"result":{"items":[{"id":%d,"title":"synthetic"}]},"next":%d,"total":3}`, calls, calls))
	})
	sdk, o, close := newBitrixClient(testProxy, transport)
	defer close()
	g := newGroup()
	checkAdapterSearch(context.Background(), sdk, o, g, bitrixInput{ControlID: "1", Search: "synthetic"})
	if calls != 2 || g.Checks["adapter_search"] != "SKIP_TOO_BROAD" {
		t.Fatalf("unexpected search budget result: %v", g.Checks)
	}
}

func TestPaginationRejectsMalformedNextBeforeContinuation(t *testing.T) {
	calls := 0
	transport := fakeTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return response(200, `{"result":{"items":[{"id":1}]},"next":"invalid"}`)
	})
	sdk, observed, closeClient := newBitrixClient(testProxy, transport)
	defer closeClient()
	got := runPagination(context.Background(), sdk, observed, listParams([]condition{{"title", "synthetic"}}), shapeSummary{}, newGroup())
	if got != paginationFailure || calls != 1 {
		t.Fatalf("unexpected verdict %s after %d calls", got, calls)
	}
}
