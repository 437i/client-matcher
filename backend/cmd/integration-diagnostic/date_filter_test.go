//go:build integrationdiagnostic

package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDateFilterInput(t *testing.T) {
	for _, field := range []string{"title", "last_name", "first_name", "patronymic"} {
		raw := []byte(`{"bitrix":{"date_filter_field":"` + field + `","field_fragments":{"` + field + `":"synthetic"},"expected_birthday":"2004-02-29"}}`)
		if _, err := decodeInput(raw); err != nil {
			t.Fatal(err)
		}
	}
	for _, raw := range []string{
		`{"bitrix":{"date_filter_field":"unsupported","expected_birthday":"2004-02-29"}}`,
		`{"bitrix":{"date_filter_field":"title","expected_birthday":"2004-02-29"}}`,
		`{"bitrix":{"date_filter_field":"title","field_fragments":{"title":"synthetic"}}}`,
		`{"bitrix":{"date_filter_field":"title","field_fragments":{"title":"synthetic"},"expected_birthday":"2004-02-30"}}`,
		`{"bitrix":{"date_filter_field":"","unknown":true}}`, "{}" + strings.Repeat(" ", maxInput),
	} {
		if _, err := decodeInput([]byte(raw)); !errors.Is(err, errInput) {
			t.Fatal("accepted invalid input")
		}
	}
}

func TestDateFilterWireAndGates(t *testing.T) {
	const marker = "synthetic-anchor-marker"
	const id = "912345678"
	const birthday = "2004-02-29"
	const row = `{"id":` + id + `,"title":"` + marker + `","ufCrm7_1656048422":"` + birthday + `T00:00:00+03:00"}`
	const empty = `{"result":{"items":[]},"total":0}`
	const found = `{"result":{"items":[` + row + `]},"total":1}`
	field := crmFields[5].key
	filters := []map[string]any{
		{},
		{">=" + field: birthday + "T00:00:00+03:00", "<" + field: "2004-03-01T00:00:00+03:00"},
		{">=" + field: "2004-03-01T00:00:00+03:00", "<" + field: "2004-03-02T00:00:00+03:00"},
		{"=" + field: birthday}, {"=" + field: "2000-02-30"},
	}
	for _, tc := range []struct {
		name                string
		ingress             bool
		fields, anchor, get string
		listCalls           int
		statuses            []string
		failureAt, failure  int
		errorCode           string
		wantOutcome         string
	}{
		{name: "pass", ingress: true, fields: metadataJSON(), anchor: found, get: row, listCalls: 5, statuses: []string{"PASS", "PASS", "OBSERVED_CONTROL_ABSENT", "OBSERVED_CONTROL_ABSENT", "SKIP_EMPTY_DATE_UNSUPPORTED"}},
		{name: "ingress", fields: metadataJSON(), anchor: found, get: row, statuses: []string{"SKIP_INGRESS_LOGGING_NOT_CONFIRMED"}},
		{name: "fields", ingress: true, fields: `{}`, anchor: found, get: row, statuses: []string{"SKIP_FIELDS_FAILED"}},
		{name: "anchor", ingress: true, fields: metadataJSON(), anchor: empty, get: row, listCalls: 1, statuses: []string{"SKIP_ANCHOR_NOT_CONFIRMED"}},
		{name: "birthday", ingress: true, fields: metadataJSON(), anchor: found, get: strings.Replace(row, birthday, "2004-02-28", 1), listCalls: 1, statuses: []string{"SKIP_CONTROL_BIRTHDAY_NOT_CONFIRMED"}},
		{name: "rejected", ingress: true, fields: metadataJSON(), anchor: found, get: row, listCalls: 5, statuses: []string{"FAIL_FILTER_FORM", "PASS", "OBSERVED_CONTROL_ABSENT", "OBSERVED_CONTROL_ABSENT", "SKIP_EMPTY_DATE_UNSUPPORTED"}, failureAt: 2, failure: 400, errorCode: "INVALID_FILTER", wantOutcome: "FAIL"},
		{name: "server", ingress: true, fields: metadataJSON(), anchor: found, get: row, listCalls: 5, statuses: []string{"UNKNOWN", "PASS", "OBSERVED_CONTROL_ABSENT", "OBSERVED_CONTROL_ABSENT", "SKIP_EMPTY_DATE_UNSUPPORTED"}, failureAt: 2, failure: 502, wantOutcome: "FAIL"},
		{name: "forbidden", ingress: true, fields: metadataJSON(), anchor: found, get: row, listCalls: 5, statuses: []string{"UNKNOWN", "PASS", "OBSERVED_CONTROL_ABSENT", "OBSERVED_CONTROL_ABSENT", "SKIP_EMPTY_DATE_UNSUPPORTED"}, failureAt: 2, failure: 403, wantOutcome: "FAIL"},
		{name: "not-found", ingress: true, fields: metadataJSON(), anchor: found, get: row, listCalls: 5, statuses: []string{"UNKNOWN", "PASS", "OBSERVED_CONTROL_ABSENT", "OBSERVED_CONTROL_ABSENT", "SKIP_EMPTY_DATE_UNSUPPORTED"}, failureAt: 2, failure: 404, wantOutcome: "FAIL"},
		{name: "observed-eq", ingress: true, fields: metadataJSON(), anchor: found, get: row, listCalls: 5, statuses: []string{"PASS", "PASS", "OBSERVED_FORM_REJECTED", "OBSERVED_CONTROL_ABSENT", "SKIP_EMPTY_DATE_UNSUPPORTED"}, failureAt: 4, failure: 400, errorCode: "INVALID_ARG_VALUE", wantOutcome: "PASS_WITH_SKIPS"},
		{name: "observed-invalid", ingress: true, fields: metadataJSON(), anchor: found, get: row, listCalls: 5, statuses: []string{"PASS", "PASS", "OBSERVED_CONTROL_ABSENT", "OBSERVED_FORM_REJECTED", "SKIP_EMPTY_DATE_UNSUPPORTED"}, failureAt: 5, failure: 400, errorCode: "INVALID_FILTER", wantOutcome: "PASS_WITH_SKIPS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var input diagnosticInput
			input.Admin.Ingress = tc.ingress
			input.Bitrix.ControlID = id
			input.Bitrix.Fragments.Title = marker
			input.Bitrix.DateFilterField = "title"
			input.Bitrix.Birthday = birthday
			calls := 0
			transport := fakeTransport(func(req *http.Request) (*http.Response, error) {
				switch req.URL.Path {
				case "/crm.item.fields.json":
					return response(200, tc.fields)
				case "/crm.item.get.json":
					return response(200, `{"result":{"item":`+tc.get+`}}`)
				case "/crm.item.list.json":
					var params map[string]json.RawMessage
					if err := json.NewDecoder(req.Body).Decode(&params); err != nil {
						t.Fatal(err)
					}
					var filter map[string]any
					if err := json.Unmarshal(params["filter"], &filter); err != nil {
						t.Fatal(err)
					}
					if calls >= len(filters) || params["start"] != nil {
						t.Fatal("unexpected continuation")
					}
					expected := map[string]any{"0": map[string]any{"logic": "OR", "0": map[string]any{"%title": marker}}}
					for key, value := range filters[calls] {
						expected[key] = value
					}
					if !reflect.DeepEqual(filter, expected) {
						t.Fatalf("unexpected synthetic filter: %v", filter)
					}
					calls++
					switch calls {
					case 1:
						return response(200, tc.anchor)
					default:
						if calls == tc.failureAt {
							code := tc.errorCode
							if code == "" {
								code = "UNCLASSIFIED"
							}
							body := `{"error":"` + code + `","error_description":"private-response-marker"}`
							return response(tc.failure, body)
						}
						if calls == 2 {
							return response(200, found)
						}
						return response(200, empty)
					}
				default:
					t.Fatalf("unexpected fake portal method: %s", req.URL.Path)
					return nil, nil
				}
			})
			report := checkBitrix(t.Context(), testProxy, input, transport)
			if calls != tc.listCalls {
				t.Fatalf("list calls=%d want %d", calls, tc.listCalls)
			}
			for i, check := range dateFilterChecks {
				if got, want := report.Checks[check], tc.statuses[min(i, len(tc.statuses)-1)]; got != want {
					t.Fatalf("%s=%s want %s", check, got, want)
				}
			}
			raw, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range []string{marker, id, birthday, "2000-02-30", "INVALID_FILTER", "private-response-marker"} {
				if strings.Contains(string(raw), secret) {
					t.Fatalf("report leaks synthetic marker %q", secret)
				}
			}
			if tc.wantOutcome != "" {
				status, code := outcome(report)
				wantCode := 0
				if tc.wantOutcome == "FAIL" {
					wantCode = 1
				}
				if status != tc.wantOutcome || code != wantCode {
					t.Fatalf("outcome=(%s,%d), want %s with code %d", status, code, tc.wantOutcome, wantCode)
				}
			}
		})
	}
}

func TestDateFilterObserverRejectsUnexpectedRequests(t *testing.T) {
	o := &observer{transport: fakeTransport(func(*http.Request) (*http.Response, error) { t.Fatal("forwarded unexpected request"); return nil, nil })}
	for _, test := range []struct{ method, path string }{{"POST", "/batch.json"}, {"POST", "/crm.deal.list.json"}, {"POST", "/crm.status.list.json"}, {"GET", "/crm.item.list.json"}} {
		request, err := http.NewRequestWithContext(t.Context(), test.method, "http://127.0.0.1:8081"+test.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := o.RoundTrip(request); !errors.Is(err, errUnexpectedRequest) {
			t.Fatalf("unexpected error: %v", err)
		}
	}
}

func TestDiagnosticSearchProcessOutput(t *testing.T) {
	const child = "CM_TEST_DIAGNOSTIC_SEARCH_OUTPUT"
	if len(os.Args) == 4 && os.Args[2] == child {
		portal := fakeTransport(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/crm.item.fields.json":
				return response(200, metadataJSON())
			case "/crm.item.list.json":
				return response(200, `{"result":{"items":[{"id":98765432,"title":"PrivateQueryMarker"}]},"total":1}`)
			default:
				return nil, errUnexpectedRequest
			}
		})
		os.Exit(runDiagnostic(t.Context(), []string{"--only", "bitrix", "--input", os.Args[3]}, portal, os.Stdout))
	}
	path := filepath.Join(t.TempDir(), "input.json")
	if err := os.WriteFile(path, []byte(`{"bitrix":{"control_item_id":"98765432","adapter_search_query":"PrivateQueryMarker"},"admin_confirmations":{"bitrix_ingress_logging_confirmed":true}}`), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestDiagnosticSearchProcessOutput$", child, path)
	cmd.Env = []string{"CRM_SOURCE=bitrix24", "DB_TRANSPORT=production-direct", "SITE_SOURCE=postgres", "WEBHOOK_URL=" + testProxy,
		"SITE_HOST=127.0.0.1", "SITE_PORT=6432", "SITE_NAME=synthetic", "SITE_USER=synthetic", "SITE_PASSWORD=synthetic",
		"OD_HOST=127.0.0.1", "OD_PORT=15433", "OD_NAME=synthetic", "OD_USER=synthetic", "OD_PASSWORD=synthetic"}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	stdout, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var r report
	if err := json.Unmarshal(stdout, &r); err != nil || r.Bitrix == nil || r.Bitrix.Checks["adapter_search"] != "PASS" {
		t.Fatalf("invalid diagnostic report: %v", err)
	}
	for _, part := range []string{"INFO bitrix24: search measurement", "origin=diagnostic", "http_attempts=1"} {
		if !strings.Contains(stderr.String(), part) {
			t.Fatalf("missing %q from stderr", part)
		}
	}
	if strings.Count(stderr.String(), "bitrix24: search measurement") != 1 {
		t.Fatal("expected a single diagnostic event")
	}
	for _, secret := range []string{"PrivateQueryMarker", "98765432", testProxy} {
		if strings.Contains(stderr.String(), secret) || strings.Contains(string(stdout), secret) {
			t.Fatal("diagnostics disclosed a private marker")
		}
	}
}
