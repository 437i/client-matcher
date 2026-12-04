//go:build integrationdiagnostic

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	b24 "github.com/bitrix24/b24gosdk"
)

const syntheticInput = `{"version":1,"bitrix_ingress_logging_confirmed":true,"rows":[{"row":1,"category":"multi_word","site_title":"PrivateSiteMarker","site_date":"2001-02-03","variants":[{"id":1,"category":"fragment","query":"SearchMarker"}]}]}`
const emptyPage = `{"result":{"items":[]},"total":0}`
const syntheticCard = `{"id":789123,"title":"TestSurname SearchMarker","ufCrm7_1657182997586":"TestSurname","ufCrm7_1656048402":"SearchMarker","ufCrm7_1656048422":"2001-02-03T23:00:00-09:00"}`

func anomalyArgs(t *testing.T, input string) []string {
	t.Helper()
	for _, key := range []string{"SITE_SOURCE", "SITE_HOST", "SITE_PORT", "SITE_NAME", "SITE_USER", "SITE_PASSWORD", "OD_HOST", "OD_PORT", "OD_NAME", "OD_USER", "OD_PASSWORD", "CRM_SOURCE", "DB_TRANSPORT"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("WEBHOOK_URL", testProxy)
	path := filepath.Join(t.TempDir(), "input.json")
	if err := os.WriteFile(path, []byte(input), 0600); err != nil {
		t.Fatal(err)
	}
	return []string{"--only", anomalyScope, "--input", path, "--min-request-interval", "1ns"}
}

func TestAnomalyInput(t *testing.T) {
	for _, tc := range []struct {
		from, to string
		valid    bool
	}{
		{`"2001-02-03"`, `null`, true},
		{`"2001-02-03"`, `"2001-02-30"`, false},
		{`"version":1`, `"version":2`, false},
		{`"version":1`, `"version":1,"version":1`, false},
		{`"site_title"`, `"unknown_title"`, false},
		{`"query":"SearchMarker"`, `"query":"%SearchMarker"`, false},
		{`"category":"multi_word"`, `"category":"PrivateSiteMarker"`, false},
	} {
		_, err := decodeAnomalyInput([]byte(strings.Replace(syntheticInput, tc.from, tc.to, 1)))
		if (err == nil) != tc.valid {
			t.Fatalf("wrong validation result for %s", tc.from)
		}
	}
	args := anomalyArgs(t, syntheticInput)
	transport := fakeTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid invocation reached HTTP")
		return nil, nil
	})
	for _, flags := range [][]string{{"--max-http-attempts=0"}, {"--max-pages-per-variant=3"}, {"--max-gets=-1"}, {"--deadline=0s"}, {"--min-request-interval=0s"}} {
		r, code := executeWithBitrixTransport(t.Context(), append(slices.Clone(args), flags...), transport)
		if code != 2 || r.Error != "INVALID_BUDGET" {
			t.Fatal("invalid budget accepted")
		}
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(args[3], link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, args[3]} {
		if path != link {
			if err := os.Chmod(path, 0644); err != nil {
				t.Fatal(err)
			}
		}
		unsafeArgs := slices.Clone(args)
		unsafeArgs[3] = path
		if r, code := executeWithBitrixTransport(t.Context(), unsafeArgs, transport); code != 2 || r.Error != "INVALID_INPUT" {
			t.Fatal("unsafe file accepted")
		}
	}
}

func TestAnomalyDedupAndPrivacy(t *testing.T) {
	input := strings.Replace(syntheticInput, `"query":"SearchMarker"}`, `"query":"SearchMarker"},{"id":2,"category":"alternative","query":"SearchMarker"}`, 1)
	row := input[strings.Index(input, `{"row"`) : len(input)-2]
	input = input[:len(input)-2] + "," + strings.Replace(row, `"row":1`, `"row":2`, 1) + "]}"
	calls, gets := 0, 0
	transport := fakeTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		var params struct {
			Entity int `json:"entityTypeId"`
			Filter map[string]string
			Select []string
			Order  map[string]string
			ID     int
		}
		if json.NewDecoder(req.Body).Decode(&params) != nil || params.Entity != 135 || req.Method != http.MethodPost {
			t.Fatal("invalid wire request")
		}
		if req.URL.Path == "/crm.item.get.json" {
			gets++
			if params.ID != 789123 {
				t.Fatal("get ID")
			}
			return response(200, `{"result":{"item":`+syntheticCard+`}}`)
		}
		if req.URL.Path != "/crm.item.list.json" || len(params.Filter) != 1 || len(params.Select) != 6 || params.Order["id"] != "ASC" {
			t.Fatal("invalid list")
		}
		for field, query := range params.Filter {
			if query != "SearchMarker" {
				t.Fatal("query changed")
			}
			if field == "%title" || field == "%"+crmFields[3].key {
				return response(200, `{"result":{"items":[`+syntheticCard+`]},"total":1}`)
			}
		}
		return response(200, emptyPage)
	})
	r, code := executeWithBitrixTransport(t.Context(), anomalyArgs(t, input), transport)
	if code != 0 || r.Overall != complete || len(r.Rows) != 2 || calls != 17 || gets != 1 {
		t.Fatalf("code=%d status=%s rows=%d calls=%d gets=%d", code, r.Overall, len(r.Rows), calls, gets)
	}
	for _, row := range r.Rows {
		if row.Found != 1 || row.Received != 1 || row.Usable != 1 || row.Conflict != 0 || row.MissingFields[3] != 1 || row.Dates["match"] != 1 || len(row.Variants) != 2 {
			t.Fatal("invalid summary")
		}
	}
	assertAnomalyPrivate(t, r)
}

func assertAnomalyPrivate(t *testing.T, r report) {
	t.Helper()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	assertAnomalyOutputPrivate(t, data)
}

func assertAnomalyOutputPrivate(t *testing.T, data []byte) {
	t.Helper()
	for _, marker := range []string{"PrivateSiteMarker", "SearchMarker", "TestSurname", "2001-02-03", "789123", "SecretTokenMarker", "https://", "127.0.0.1"} {
		if strings.Contains(string(data), marker) {
			t.Fatal("private data in output")
		}
	}
}

func TestAnomalyPagination(t *testing.T) {
	const first = `{"result":{"items":[` + syntheticCard + `]},"next":1,"total":2}`
	last := strings.Replace(syntheticCard, "789123", "789124", 1)
	for _, tc := range []struct {
		name, first, second, status, reason string
		found, pages                        int
	}{
		{"empty", emptyPage, "", complete, "", 0, 1},
		{"multiple", first, `{"result":{"items":[` + last + `]},"total":2}`, complete, "", 2, 2},
		{"unknown total", `{"result":{"items":[]}}`, "", unknown, "UNKNOWN_TOTAL", 0, 1},
		{"changing total", first, `{"result":{"items":[` + last + `]},"next":2,"total":3}`, incomplete, "INCONSISTENT_TOTAL", 2, 2},
		{"repeated cursor", first, `{"result":{"items":[` + last + `]},"next":1,"total":2}`, incomplete, "INVALID_PAGINATION", 2, 2},
		{"broken cursor", strings.Replace(first, `"next":1`, `"next":"SecretTokenMarker"`, 1), "", incomplete, "INVALID_PAGINATION", 1, 1},
		{"repeat ID", first, `{"result":{"items":[` + syntheticCard + `]},"total":2}`, incomplete, "INVALID_ID_ORDER", 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pages := 0
			tr := fakeTransport(func(req *http.Request) (*http.Response, error) {
				var params struct {
					Filter map[string]string
					Start  int
				}
				if json.NewDecoder(req.Body).Decode(&params) != nil {
					t.Fatal("bad request")
				}
				if req.URL.Path == "/crm.item.get.json" {
					return response(403, `{"error":"ACCESS_DENIED","error_description":"SecretTokenMarker"}`)
				}
				if params.Filter["%title"] == "" {
					return response(200, emptyPage)
				}
				pages++
				if params.Start == 0 {
					return response(200, tc.first)
				}
				if params.Start != 1 {
					t.Fatal("unexpected offset")
				}
				return response(200, tc.second)
			})
			r, _ := executeWithBitrixTransport(t.Context(), anomalyArgs(t, syntheticInput), tr)
			v := r.Rows[0].Variants[0]
			f := v.Fields[0]
			if pages != tc.pages || f.Pagination != tc.status || f.Found != tc.found || tc.reason != "" && !slices.Contains(f.Reasons, tc.reason) {
				t.Fatalf("pages=%d field=%+v", pages, f)
			}
			if tc.found > 0 && (v.Cards != incomplete || v.Received != 0 || v.Dates["invalid_or_unread"] != tc.found || !slices.Contains(v.Reasons, "ACCESS_DENIED")) {
				t.Fatal("failed get lost")
			}
			assertAnomalyPrivate(t, r)
		})
	}
}

func TestAnomalyStopsAndRetainsPartial(t *testing.T) {
	for _, tc := range []struct {
		reason, body, flag string
		status, calls      int
	}{
		{"HTTP_429", `{"error_description":"SecretTokenMarker"}`, "", 429, 2},
		{"QUERY_LIMIT_EXCEEDED", `{"error":"QUERY_LIMIT_EXCEEDED"}`, "", 200, 2},
		{"OPERATION_TIME_LIMIT", `{"error":"OPERATION_TIME_LIMIT"}`, "", 503, 2},
		{"HTTP_BUDGET", emptyPage, "--max-http-attempts=1", 200, 1},
		{"GET_BUDGET", emptyPage, "--max-gets=1", 200, 5},
		{"PAGE_BUDGET", emptyPage, "--max-pages-per-variant=4", 200, 6},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			calls := 0
			tr := fakeTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.Path == "/crm.item.get.json" {
					var p struct{ ID int }
					if json.NewDecoder(req.Body).Decode(&p) != nil {
						t.Fatal("get body")
					}
					return response(200, `{"result":{"item":`+strings.Replace(syntheticCard, "789123", fmt.Sprint(p.ID), 1)+`}}`)
				}
				if calls == 1 {
					second := strings.Replace(syntheticCard, "789123", "789124", 1)
					suffix := `,"total":2`
					if tc.reason == "PAGE_BUDGET" {
						suffix = `,"next":2,"total":3`
					}
					return response(200, `{"result":{"items":[`+syntheticCard+","+second+`]}`+suffix+"}")
				}
				return response(tc.status, tc.body)
			})
			args := anomalyArgs(t, syntheticInput)
			if tc.flag != "" {
				args = append(args, tc.flag)
			}
			r, code := executeWithBitrixTransport(t.Context(), args, tr)
			if code != 1 || r.Overall != incomplete || calls != tc.calls || r.Rows[0].Found != 2 {
				t.Fatalf("code=%d status=%s calls=%d", code, r.Overall, calls)
			}
			v := r.Rows[0].Variants[0]
			if tc.reason == "PAGE_BUDGET" {
				if !slices.Contains(v.Fields[0].Reasons, tc.reason) || v.Cards != complete || v.Received != 2 {
					t.Fatal("page budget lost observations")
				}
			} else if !slices.Contains(v.Reasons, tc.reason) || v.Cards != incomplete {
				t.Fatal("missing stop reason")
			}
			assertAnomalyPrivate(t, r)
		})
	}
}

func TestAnomalyRetryAndRedirect(t *testing.T) {
	for _, tc := range []struct {
		status               int
		retryAfter, deadline string
		calls                int
		want                 string
	}{
		{503, "0", "1s", 5, complete}, {503, "10", "40ms", 1, incomplete}, {302, "", "1s", 4, incomplete},
	} {
		calls := 0
		tr := fakeTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			if req.URL.Host != "127.0.0.1:8081" {
				t.Fatal("redirect sent")
			}
			if calls > 1 {
				return response(200, emptyPage)
			}
			resp, _ := response(tc.status, "SecretTokenMarker")
			resp.Header.Set("Location", "https://invalid.example/SecretTokenMarker")
			resp.Header.Set("Retry-After", tc.retryAfter)
			return resp, nil
		})
		r, _ := executeWithBitrixTransport(t.Context(), append(anomalyArgs(t, syntheticInput), "--deadline="+tc.deadline), tr)
		if calls != tc.calls || r.Overall != tc.want {
			t.Fatalf("status=%d calls=%d overall=%s", tc.status, calls, r.Overall)
		}
		assertAnomalyPrivate(t, r)
	}
	now := time.Now().Truncate(time.Second).UTC()
	if !retryAt(now.Add(time.Minute).Format(http.TimeFormat), now).Equal(now.Add(time.Minute)) {
		t.Fatal("HTTP-date ignored")
	}
}

func TestAnomalyHTTPBudgetAcrossRows(t *testing.T) {
	start := strings.Index(syntheticInput, `{"row"`)
	row := syntheticInput[start : len(syntheticInput)-2]
	input := syntheticInput[:len(syntheticInput)-2] + "," + strings.Replace(row, `"row":1`, `"row":2`, 1) + "]}"
	calls := 0
	portal := fakeTransport(func(*http.Request) (*http.Response, error) {
		calls++
		return response(200, emptyPage)
	})
	args := append(anomalyArgs(t, input), "--max-http-attempts=5")
	r, code := executeWithBitrixTransport(t.Context(), args, portal)
	if code != 1 || calls != 5 || len(r.Rows) != 2 || r.Rows[0].Status != complete || r.Rows[1].Status != incomplete {
		t.Fatal("HTTP budget did not carry over between rows")
	}
	fields := r.Rows[1].Variants[0].Fields
	if fields[0].Pagination != complete {
		t.Fatal("completed field was lost")
	}
	for _, field := range fields[1:] {
		if field.Pagination != incomplete || !slices.Contains(field.Reasons, "HTTP_BUDGET") {
			t.Fatal("unattempted field was not marked incomplete")
		}
	}
}

func TestAnomalyResponseAndRetryLimits(t *testing.T) {
	for _, tc := range []struct {
		name, flag, reason string
		calls              int
	}{
		{"oversized list", "--max-http-attempts=5", "RESPONSE_TOO_LARGE", 4},
		{"wrong card identity", "--max-http-attempts=5", "INVALID_CARD", 5},
		{"retry consumes budget", "--max-http-attempts=2", "HTTP_BUDGET", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			portal := fakeTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.Path == "/crm.item.get.json" {
					wrong := strings.Replace(syntheticCard, "789123", "789124", 1)
					return response(200, `{"result":{"item":`+wrong+`}}`)
				}
				if calls == 1 {
					switch tc.reason {
					case "RESPONSE_TOO_LARGE":
						return response(200, strings.Repeat("x", maxResponse+1))
					case "HTTP_BUDGET":
						return response(503, "SecretTokenMarker")
					default:
						return response(200, `{"result":{"items":[`+syntheticCard+`]},"total":1}`)
					}
				}
				return response(200, emptyPage)
			})
			r, code := executeWithBitrixTransport(t.Context(), append(anomalyArgs(t, syntheticInput), tc.flag), portal)
			if calls != tc.calls || code != 1 || r.Overall != incomplete {
				t.Fatal("incorrect attempt count or status")
			}
			v := r.Rows[0].Variants[0]
			switch tc.reason {
			case "INVALID_CARD":
				if v.Found != 1 || v.Received != 0 || v.Cards != incomplete || !slices.Contains(v.Reasons, tc.reason) {
					t.Fatal("wrong-ID card counted as received")
				}
			case "HTTP_BUDGET":
				if v.Fields[0].Pagination != complete || !slices.Contains(v.Fields[1].Reasons, tc.reason) {
					t.Fatal("retry did not consume a shared attempt")
				}
			default:
				if v.Fields[0].Pagination != incomplete || !slices.Contains(v.Fields[0].Reasons, tc.reason) {
					t.Fatal("oversized response was accepted")
				}
			}
			assertAnomalyPrivate(t, r)
		})
	}
}

func TestAnomalyCardAnalysis(t *testing.T) {
	for _, tc := range []struct {
		name, list, get, input, dateStatus string
		conflict                           int
		analysis                           string
	}{
		{"missing", syntheticCard, strings.Replace(syntheticCard, `"2001-02-03T23:00:00-09:00"`, `null`, 1), syntheticInput, "missing", 0, unknown},
		{"invalid", syntheticCard, strings.Replace(syntheticCard, `"2001-02-03T23:00:00-09:00"`, `"SecretTokenMarker"`, 1), syntheticInput, "invalid_or_unread", 0, incomplete},
		{"changed", syntheticCard, strings.Replace(syntheticCard, "2001-02-03", "2001-02-04", 1), syntheticInput, "different", 0, unknown},
		{"conflict", syntheticCard, strings.Replace(syntheticCard, `:"TestSurname"`, `:"OtherSurname"`, 1), syntheticInput, "match", 1, unknown},
		{"no SITE date", syntheticCard, syntheticCard, strings.Replace(syntheticInput, `"2001-02-03"`, "null", 1), "site_unavailable", 0, complete},
	} {
		t.Run(tc.name, func(t *testing.T) {
			first := true
			tr := fakeTransport(func(req *http.Request) (*http.Response, error) {
				if first {
					first = false
					return response(200, `{"result":{"items":[`+tc.list+`]},"total":1}`)
				}
				if req.URL.Path == "/crm.item.get.json" {
					return response(200, `{"result":{"item":`+tc.get+`}}`)
				}
				return response(200, emptyPage)
			})
			r, _ := executeWithBitrixTransport(t.Context(), anomalyArgs(t, tc.input), tr)
			row := r.Rows[0]
			if row.Found != 1 || row.Received != 1 || row.Usable != 1 || row.Cards != complete || row.Analysis != tc.analysis || row.Conflict != tc.conflict || row.Dates[tc.dateStatus] != 1 {
				t.Fatal("wrong independent classification")
			}
			assertAnomalyPrivate(t, r)
		})
	}
}

func TestAnomalySearchSemanticsAndNameAlias(t *testing.T) {
	card := strings.Replace(syntheticCard, "TestSurname SearchMarker", "TestSurname Ваня", 1)
	card = strings.Replace(card, "SearchMarker", "Иван", 1)
	calls := 0
	portal := fakeTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Path == "/crm.item.get.json" {
			return response(200, `{"result":{"item":`+card+`}}`)
		}
		if calls == 1 {
			return response(200, `{"result":{"items":[`+card+`]},"total":1}`)
		}
		return response(200, emptyPage)
	})
	r, code := executeWithBitrixTransport(t.Context(), anomalyArgs(t, syntheticInput), portal)
	if code != 1 || r.Overall != unknown || len(r.Rows) != 1 {
		t.Fatal("unexpected overall completeness")
	}
	row := r.Rows[0]
	field := row.Variants[0].Fields[0]
	if field.Pagination != complete || field.Semantics != unknown || !slices.Contains(field.Reasons, "SEARCH_SEMANTICS_UNCONFIRMED") {
		t.Fatal("unexpected field completeness")
	}
	if row.Cards != complete || row.Found != 1 || row.Received != 1 || row.Alternative != 1 || row.Conflict != 0 || row.Dates["match"] != 1 {
		t.Fatal("unexpected candidate classification")
	}
	assertAnomalyPrivate(t, r)
}

func TestAnomalyRejectsOtherMethodsAndSanitizesFailures(t *testing.T) {
	sdk, o, stop := newBitrixClient(testProxy, fakeTransport(func(*http.Request) (*http.Response, error) { t.Fatal("unapproved method sent"); return nil, nil }))
	defer stop()
	_, err := sdk.Core().Call(t.Context(), "crm.item.update", b24.Params{})
	if err == nil || o.status(err) != "UNEXPECTED_REQUEST" {
		t.Fatal("allowlist bypass")
	}
	for _, tr := range []fakeTransport{
		func(*http.Request) (*http.Response, error) {
			return nil, errors.New("https://invalid.example/SecretTokenMarker/SearchMarker")
		},
		func(*http.Request) (*http.Response, error) { panic("SecretTokenMarker SearchMarker") },
	} {
		r, code := executeWithBitrixTransport(context.Background(), anomalyArgs(t, syntheticInput), tr)
		if code != 1 {
			t.Fatal("expected technical failure")
		}
		assertAnomalyPrivate(t, r)
	}
}

func TestAnomalyProcessOutput(t *testing.T) {
	const scenarioEnv = "CM_TEST_ANOMALY_OUTPUT"
	if scenario := os.Getenv(scenarioEnv); scenario != "" {
		args := os.Args[slices.Index(os.Args, "--")+1:]
		portal := fakeTransport(func(*http.Request) (*http.Response, error) {
			switch scenario {
			case "ok":
				return response(200, emptyPage)
			case "panic":
				panic("SecretTokenMarker SearchMarker")
			default:
				return response(429, `{"error_description":"https://invalid.example/SecretTokenMarker/SearchMarker/789123"}`)
			}
		})
		os.Exit(runDiagnostic(t.Context(), args, portal, os.Stdout))
	}
	args := anomalyArgs(t, syntheticInput)
	for _, scenario := range []string{"ok", "quota", "panic", "config"} {
		t.Run(scenario, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), os.Args[0], append([]string{"-test.run=^TestAnomalyProcessOutput$", "--"}, args...)...)
			cmd.Env = append(os.Environ(), scenarioEnv+"="+scenario)
			if scenario == "config" {
				cmd.Env = append(cmd.Env, "WEBHOOK_URL=https://invalid.example/rest/789123/SecretTokenMarker/")
			}
			var stderr strings.Builder
			cmd.Stderr = &stderr
			stdout, err := cmd.Output()
			wantCode := 1
			if scenario == "ok" {
				wantCode = 0
			}
			if scenario == "config" {
				wantCode = 2
			}
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != wantCode || (err == nil) != (wantCode == 0) {
				t.Fatal("unexpected process exit")
			}
			if stderr.Len() != 0 {
				t.Fatal("unexpected stderr")
			}
			var r report
			if json.Unmarshal(stdout, &r) != nil {
				t.Fatal("invalid stdout")
			}
			assertAnomalyOutputPrivate(t, stdout)
		})
	}
}
