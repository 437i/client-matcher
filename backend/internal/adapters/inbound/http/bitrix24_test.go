package http_test

import (
	"context"
	"net/http/httptest"
	"testing/synctest"
	"time"

	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/437i/client-matcher/backend/internal/adapters/inbound/http/handlers"
	"github.com/437i/client-matcher/backend/internal/adapters/outbound/crm/bitrix24"
	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	b24 "github.com/bitrix24/b24gosdk"
	"github.com/bitrix24/b24gosdk/b24test"
)

type bitrixTestTransport func(*http.Request) (*http.Response, error)

func (f bitrixTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestBitrixWeakReserveSearchResponses(t *testing.T) {
	const query = "Миша Петров"
	weak := map[string]any{"id": 1, "title": "Петров Михаилов", "ufCrm7_1656048402": "Михаилов"}
	target := map[string]any{"id": 2, "title": "Петроов Михаил", "ufCrm7_1656048402": "Михаил"}
	for _, route := range []struct {
		name, method, path, body string
	}{
		{"SITE-first", http.MethodGet, "/api/v1/site-clients/73/candidates", ""},
		{"manual GET", http.MethodGet, "/api/v1/crm-clients?q=" + url.QueryEscape(query), ""},
		{"manual POST", http.MethodPost, manualSearchPath, `{"mode":"name","query":"Миша Петров"}`},
	} {
		for _, outcome := range []string{"complete", "budget", "source error", "late invalid response", "late transport error"} {
			t.Run(route.name+"/"+outcome, func(t *testing.T) {
				calls := 0
				transport := bitrixTestTransport(func(req *http.Request) (*http.Response, error) {
					defer req.Body.Close()
					var params struct{ Filter map[string]json.RawMessage }
					if err := json.NewDecoder(req.Body).Decode(&params); err != nil {
						return nil, err
					}
					calls++
					var body []byte
					switch {
					case calls <= 2:
						if len(params.Filter) != 2 {
							t.Fatal("expected selective filter")
						}
						var next *int
						if calls == 1 {
							next = b24test.Ptr(50)
						}
						body = b24test.WrappedListResult("items", []any{weak}, next, nil)
					default:
						if len(params.Filter) != 1 {
							t.Fatal("expected wide filter")
						}
						var next *int
						if outcome == "budget" || ((outcome == "late invalid response" || outcome == "late transport error") && calls == 3) {
							next = b24test.Ptr((calls - 2) * 50)
						}
						body = b24test.WrappedListResult("items", []any{target}, next, nil)
						if calls == 4 {
							switch outcome {
							case "late invalid response":
								body = []byte("{broken")
							case "late transport error":
								return nil, errors.New("synthetic transport error")
							}
						}
						if outcome == "source error" {
							body = b24test.ErrorBody("ACCESS_DENIED", "synthetic")
						}
					}
					return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))}, nil
				})
				sdk := b24.NewClient("https://example.invalid/rest/1/synthetic/", b24.WithHTTPClient(&http.Client{Transport: transport}), b24.WithRetry(b24.RetryConfig{MaxAttempts: 1}))
				site := &siteCandidateSite{record: client.SiteClient{ID: 73, FullName: query}}
				srv := newSiteCandidateTestServer(t, bitrix24.NewWithClient(sdk), site)
				rec := do(t, srv, route.method, route.path, route.body)
				wantCalls := 3
				if outcome == "budget" {
					wantCalls = 20
				}
				if outcome == "late invalid response" || outcome == "late transport error" {
					wantCalls = 4
				}
				if calls != wantCalls {
					t.Fatalf("got %d calls, want %d. HTTP %d %s", calls, wantCalls, rec.Code, rec.Body)
				}
				status, reason := "completed", ""
				count := 2
				switch outcome {
				case "source error", "late transport error", "late invalid response":
					if route.name == "manual GET" {
						if outcome == "late invalid response" {
							assertManualSearchError(t, rec, http.StatusBadGateway, "crm_source_invalid_response")
						} else {
							assertManualSearchError(t, rec, http.StatusServiceUnavailable, "crm_source_unavailable")
						}
						return
					}
					status, reason = "partial", "read_failed"
					if outcome == "source error" {
						count = 1
					}
				case "budget":
					if route.name == "manual GET" {
						assertManualSearchError(t, rec, http.StatusBadGateway, "crm_search_failed")
						return
					}
					status, reason = "partial", "page_budget_exceeded"
				}
				if rec.Code != http.StatusOK {
					t.Fatalf("HTTP %d %s", rec.Code, rec.Body)
				}
				var cards []handlers.CRMClientResponse
				if route.name == "SITE-first" {
					var result handlers.SiteCandidateSearchResponse
					if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || result.SearchStatus != status || result.SearchReason != reason {
						t.Fatalf("SITE-first response = %s (%v)", rec.Body, err)
					}
					cards = result.Candidates
				} else if route.name == "manual POST" {
					raw := assertManualSearchResult(t, rec, status, reason, count)
					for _, item := range raw {
						var card handlers.CRMClientResponse
						if err := json.Unmarshal(item, &card); err != nil {
							t.Fatal(err)
						}
						cards = append(cards, card)
					}
				} else if err := json.Unmarshal(rec.Body.Bytes(), &cards); err != nil {
					t.Fatalf("manual response = %s (%v)", rec.Body, err)
				}
				if len(cards) != count || cards[0].ID != "1" || count == 2 && cards[1].ID != "2" {
					t.Fatalf("expected both ranked candidates, got %s", rec.Body)
				}
			})
		}
	}
}

func TestBitrixManualSearchConditionBudget(t *testing.T) {
	transport := bitrixTestTransport(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		t.Fatal("condition budget must be enforced before contacting Bitrix")
		return nil, nil
	})
	sdk := b24.NewClient("https://example.invalid/rest/1/synthetic/", b24.WithHTTPClient(&http.Client{Transport: transport}))
	srv := newSiteCandidateTestServer(t, bitrix24.NewWithClient(sdk), &siteCandidateSite{})
	// 33 distinct tokens produce 132 predicates over the four name fields.
	words := make([]string, 33)
	for i := range words {
		words[i] = "Синтетика" + strconv.Itoa(i)
	}
	body, err := json.Marshal(map[string]string{"mode": "name", "query": strings.Join(words, " ")})
	if err != nil {
		t.Fatal(err)
	}
	assertManualSearchError(t, do(t, srv, http.MethodPost, manualSearchPath, string(body)), http.StatusBadGateway, "crm_search_failed")
}

func TestSiteCandidatesBitrixSecondPageFailure(t *testing.T) {
	const private = "PRIVATE_SYNTHETIC_BITRIX_RESPONSE"
	const webhook = "https://example.invalid/rest/1/synthetic-webhook/"
	for _, tc := range []struct {
		name, body, code string
		upstream, legacy int
		empty            bool
	}{
		{"server", private, "crm_source_unavailable", 503, 503, false},
		{"forbidden", string(b24test.ErrorBody("ACCESS_DENIED", private)), "crm_source_unavailable", 403, 503, false},
		{"REST error", string(b24test.ErrorBody("INVALID_FILTER", private)), "crm_search_failed", 400, 502, false},
		{"invalid structure", `{"result":{"items":{}}}`, "crm_source_invalid_response", 200, 502, false},
		{"invalid birthday", string(b24test.WrappedListResult("items", []any{map[string]any{"id": 2, "ufCrm7_1656048422": private}}, nil, nil)), "invalid_source_client_data", 200, 502, false},
		{"empty partial", private, "crm_source_unavailable", 503, 503, true},
	} {
		for _, route := range []struct{ name, method, path, body string }{
			{"site", http.MethodGet, "/api/v1/site-clients/73/candidates", ""},
			{"manual", http.MethodPost, manualSearchPath, `{"mode":"name","query":"Иванов"}`},
			{"legacy", http.MethodGet, "/api/v1/crm-clients?q=Иванов", ""},
		} {
			t.Run(tc.name+"/"+route.name, func(t *testing.T) {
				var logs bytes.Buffer
				previous := slog.Default()
				slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
				t.Cleanup(func() { slog.SetDefault(previous) })
				rows := []any{}
				if !tc.empty {
					rows = append(rows, map[string]any{"id": 1, "title": "Иванов Иван"})
				}
				firstPage := b24test.WrappedListResult("items", rows, b24test.Ptr(50), nil)
				calls := 0
				transport := bitrixTestTransport(func(req *http.Request) (*http.Response, error) {
					defer req.Body.Close()
					calls++
					if !strings.HasSuffix(req.URL.Path, "/crm.item.list.json") || calls > 2 {
						t.Fatalf("unexpected Bitrix request on call %d", calls)
					}
					if calls == 1 {
						return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(firstPage))}, nil
					}
					return &http.Response{StatusCode: tc.upstream, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
				})
				sdk := b24.NewClient(webhook, b24.WithHTTPClient(&http.Client{Transport: transport}), b24.WithRetry(b24.RetryConfig{MaxAttempts: 1}))
				site := &siteCandidateSite{record: client.SiteClient{ID: 73, FullName: "Иванов"}}
				srv := newSiteCandidateTestServer(t, bitrix24.NewWithClient(sdk), site)
				rec := do(t, srv, route.method, route.path, route.body)
				switch route.name {
				case "legacy":
					assertManualSearchError(t, rec, tc.legacy, tc.code)
				case "manual":
					cards := assertManualSearchResult(t, rec, "partial", "read_failed", len(rows))
					if !tc.empty && !bytes.Contains(cards[0], []byte(`"id":"1"`)) {
						t.Fatalf("unexpected card: %s", cards[0])
					}
				case "site":
					var result handlers.SiteCandidateSearchResponse
					if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || rec.Code != 200 || rec.Header().Get("Content-Type") != "application/json; charset=utf-8" || result.SearchStatus != "partial" || result.SearchReason != "read_failed" || result.Candidates == nil || len(result.Candidates) != len(rows) {
						t.Fatalf("SITE-first response = %d %s (%v)", rec.Code, rec.Body, err)
					}
					assertJSONKeys(t, rec.Body.Bytes(), []string{"site_client", "candidates", "search_status", "search_reason"})
					if !tc.empty && result.Candidates[0].ID != "1" {
						t.Fatalf("unexpected card: %s", rec.Body)
					}
				}
				if calls != 2 {
					t.Fatalf("Bitrix calls = %d", calls)
				}
				for _, marker := range []string{private, "synthetic-webhook"} {
					if strings.Contains(rec.Body.String(), marker) || strings.Contains(logs.String(), marker) {
						t.Fatal("source details leaked")
					}
				}
				if strings.Contains(logs.String(), "Иванов") {
					t.Fatal("name leaked to logs")
				}
			})
		}
	}
}

func TestBitrixWorkflow(t *testing.T) {
	const get = "crm.item.get"
	const list = "crm.item.list"
	const readyTitle = "Иванов Иван"
	const extraTitle = "Иванов Иван Лишнее"
	row := func(title string) map[string]any {
		return map[string]any{"id": 1, "title": title, "ufCrm7_1656048402": "Иван", "ufCrm7_1656048422": "1990-01-01T00:00:00+04:00"}
	}
	card := func(title string) []byte { return b24test.Result(map[string]any{"item": row(title)}) }
	portal := b24test.NewPortal(t).On(list, b24test.WrappedListResult("items", []any{row(readyTitle)}, nil, nil))
	crm := bitrix24.NewWithClient(portal.Client(b24.WithRetry(b24.RetryConfig{MaxAttempts: 1})))
	links := &stubLink{}
	srv := newParityServer(t, crm, &stubSite{found: validSite}, links, nil)
	search := do(t, srv, http.MethodGet, "/api/v1/crm-clients?q=Иванов", "")
	var found []handlers.CRMClientResponse
	if search.Code != 200 || json.Unmarshal(search.Body.Bytes(), &found) != nil || len(found) != 1 || found[0].FullName != readyTitle || found[0].ID != "1" || found[0].BitrixURL != "https://bitrix.podari-zhizn.ru/page/children_database/deti/type/135/details/1/" {
		t.Fatalf("search: %d %s", search.Code, search.Body)
	}
	var cards []json.RawMessage
	if err := json.Unmarshal(search.Body.Bytes(), &cards); err != nil {
		t.Fatal(err)
	}
	assertJSONKeys(t, cards[0], []string{"id", "full_name", "birthday", "bitrix_url"})
	assess := func() handlers.AssessmentResponse {
		t.Helper()
		rec := do(t, srv, http.MethodPost, assessmentPath, pairJSON)
		var a handlers.AssessmentResponse
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &a) != nil || a.Token == nil {
			t.Fatalf("assessment: %d %s", rec.Code, rec.Body)
		}
		return a
	}
	create := func(token *string, confirmed bool, want int, code string) {
		t.Helper()
		req := handlers.CreateRequest{CRMID: "1", SiteID: "1", AssessmentToken: token}
		if confirmed {
			req.Confirmed = &confirmed
			req.Reason = "Проверено"
		}
		raw, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		rec := do(t, srv, http.MethodPost, linksPath, string(raw))
		if rec.Code != want || code != "" && errCode(t, rec) != code {
			t.Fatalf("create: %d %s", rec.Code, rec.Body)
		}
	}
	for _, path := range []string{assessmentPath, linksPath} {
		body := strings.Replace(pairJSON, `"1"`, `"001"`, 1)
		if path == linksPath {
			body = withAssessmentToken(t, body, tokenForFailedSourceRead(t, ports.SystemClock{}, "001", 1))
		}
		rec := do(t, srv, http.MethodPost, path, body)
		if rec.Code != 400 || errCode(t, rec) != "invalid_id" {
			t.Fatalf("invalid id: %d %s", rec.Code, rec.Body)
		}
	}
	if len(portal.CallsTo(get)) != 0 || len(links.decisions) != 0 {
		t.Fatal("invalid ID reached a source")
	}
	portal.On(get, card(readyTitle), card(" "+readyTitle), card(extraTitle), card(extraTitle))
	ready := assess()
	if ready.Status != "ready" {
		t.Fatalf("ready: %+v", ready)
	}
	create(ready.Token, false, 409, "assessment_stale")
	if len(links.decisions) != 0 {
		t.Fatal("stale create wrote a link")
	}
	create(nil, false, 400, "assessment_token_required")
	if len(portal.CallsTo(get)) != 2 || len(links.decisions) != 0 {
		t.Fatal("missing token reached CRM or wrote a link")
	}
	extra := assess()
	if extra.Status != "requires_confirmation" || len(extra.Checks) != 4 {
		t.Fatalf("confirmation: %+v", extra)
	}
	last := extra.Checks[0]
	if last.Field != "last_name" || last.Code != "exact" {
		t.Fatalf("compatible check: %+v", last)
	}
	if extra.Checks[2].Field != "full_name" || extra.Checks[2].Code != "mismatch" {
		t.Fatalf("full name remainder check: %+v", extra.Checks[2])
	}
	create(extra.Token, true, 201, "")
	if len(links.decisions) != 1 || links.decisions[0].Confirmation == nil || !slices.Equal(links.decisions[0].Confirmation.Codes, []string{"name:mismatch"}) {
		t.Fatalf("audit: %+v", links.decisions)
	}
	if len(portal.CallsTo(get)) != 4 {
		t.Fatal("each assess and create must read a fresh card")
	}

	var logs bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	sensitive := portal.URL() + " PRIVATE_SYNTHETIC_RESPONSE Иван Иванов 1990-01-01"
	for _, code := range []string{"NOT_FOUND", "ACCESS_DENIED"} {
		portal.OnError(get, code, sensitive)
		create(extra.Token, true, 503, "crm_source_unavailable")
		rec := do(t, srv, http.MethodPost, assessmentPath, pairJSON)
		if rec.Code != 503 || errCode(t, rec) != "crm_source_unavailable" || strings.Contains(rec.Body.String(), "token") {
			t.Fatalf("technical assessment: %d %s", rec.Code, rec.Body)
		}
		for _, raw := range []string{rec.Body.String(), logs.String()} {
			for _, secret := range []string{portal.URL(), "testwebhooksecret", "PRIVATE_SYNTHETIC_RESPONSE", "Иван Иванов", "1990-01-01"} {
				if strings.Contains(raw, secret) {
					t.Fatal("unsafe HTTP error or log")
				}
			}
		}
	}
	if len(portal.CallsTo(get)) != 8 || len(links.decisions) != 1 {
		t.Fatal("failed read must be fresh and must not write a link")
	}
}

func TestBitrixWorkflowAssessmentNameConflicts(t *testing.T) {
	const rawUF = "СинтетическаяФамилияUF"
	for _, tc := range []struct {
		title string
		code  string
	}{
		{"Тестов Иван", "crm_title_uf_conflict"},
		{"Тестов Иван", "crm_title_uf_role_uncertain"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			row := map[string]any{"id": 1, "title": tc.title, "ufCrm7_1657182997586": rawUF}
			if tc.code == "crm_title_uf_conflict" {
				row["ufCrm7_1656048402"] = "Иван"
			}
			portal := b24test.NewPortal(t).On("crm.item.get", b24test.Result(map[string]any{"item": row}))
			crm := bitrix24.NewWithClient(portal.Client(b24.WithRetry(b24.RetryConfig{MaxAttempts: 1})))
			srv := newParityServer(t, crm, &stubSite{found: validSite}, &stubLink{}, nil)
			rec := do(t, srv, http.MethodPost, assessmentPath, pairJSON)
			var body map[string]json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 200 {
				t.Fatalf("assessment: %d %s (%v)", rec.Code, rec.Body, err)
			}
			assertKeys(t, body, []string{
				"status", "checks", "confirmation_required", "blocked_reasons", "token", "expires_at",
				"site_client", "crm_client", "crm_name_conflicts",
			})
			assertAssessmentChecks(t, body["checks"])
			var conflicts []map[string]json.RawMessage
			if err := json.Unmarshal(body["crm_name_conflicts"], &conflicts); err != nil || len(conflicts) != 1 {
				t.Fatalf("CRM conflicts: %s (%v)", body["crm_name_conflicts"], err)
			}
			assertKeys(t, conflicts[0], []string{"field", "code"})
			if string(conflicts[0]["field"]) != `"last_name"` || string(conflicts[0]["code"]) != `"`+tc.code+`"` {
				t.Fatalf("CRM conflict: %s", body["crm_name_conflicts"])
			}
			var a handlers.AssessmentResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &a); err != nil || a.Status != "requires_confirmation" || !a.ConfirmationRequired || a.Token == nil || *a.Token == "" || a.ExpiresAt == nil {
				t.Fatalf("confirmation: %s (%v)", rec.Body, err)
			}
			assertJSONKeys(t, body["crm_client"], []string{"id", "full_name", "birthday", "bitrix_url"})
			assertJSONKeys(t, body["site_client"], []string{"id", "full_name", "birthday"})
			if strings.Contains(rec.Body.String(), rawUF) || strings.Count(rec.Body.String(), "Тестов") != 1 {
				t.Fatalf("CRM source values outside full_name: %s", rec.Body)
			}
			if len(portal.CallsTo("crm.item.get")) != 1 {
				t.Fatal("assessment must read the CRM card once")
			}
		})
	}
}

func TestManualSearchBitrixTechnicalErrors(t *testing.T) {
	for _, mode := range []string{"name first page", "name later page", "id"} {
		for _, tc := range []struct {
			name, body string
			status     int
			code       string
		}{
			{"access denied", string(b24test.ErrorBody("ACCESS_DENIED", "PRIVATE_SYNTHETIC_RESPONSE")), 503, "crm_source_unavailable"},
			{"REST not found", string(b24test.ErrorBody("NOT_FOUND", "PRIVATE_SYNTHETIC_RESPONSE")), 503, "crm_source_unavailable"},
			{"invalid structure", `{"result":{}}`, 502, "crm_source_invalid_response"},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				var logs bytes.Buffer
				previous := slog.Default()
				slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
				t.Cleanup(func() { slog.SetDefault(previous) })
				calls := 0
				transport := bitrixTestTransport(func(req *http.Request) (*http.Response, error) {
					if req.Body != nil {
						defer req.Body.Close()
					}
					suffix := "/crm.item.get.json"
					if mode != "id" {
						suffix = "/crm.item.list.json"
					}
					if !strings.HasSuffix(req.URL.Path, suffix) {
						t.Fatalf("unexpected method: %s", req.URL.Path)
					}
					calls++
					body := tc.body
					if mode == "name later page" && calls == 1 {
						body = string(b24test.WrappedListResult("items", []any{map[string]any{"id": 1, "title": "Иванов Иван"}}, b24test.Ptr(50), nil))
					}
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
				})
				sdk := b24.NewClient("https://example.invalid/rest/1/synthetic-webhook/", b24.WithHTTPClient(&http.Client{Transport: transport}), b24.WithRetry(b24.RetryConfig{MaxAttempts: 1}))
				srv := newSiteCandidateTestServer(t, bitrix24.NewWithClient(sdk), &siteCandidateSite{})
				body := `{"mode":"id","id":"1"}`
				wantCalls := 1
				if mode != "id" {
					body = `{"mode":"name","query":"Иван"}`
				}
				rec := do(t, srv, http.MethodPost, manualSearchPath, body)
				if mode == "name later page" {
					wantCalls = 2
					assertManualSearchResult(t, rec, "partial", "read_failed", 1)
				} else {
					assertManualSearchError(t, rec, tc.status, tc.code)
				}
				if calls != wantCalls {
					t.Fatalf("calls=%d want=%d", calls, wantCalls)
				}
				for _, marker := range []string{"PRIVATE_SYNTHETIC_RESPONSE", "synthetic-webhook", "Иванов Иван", "Иван"} {
					if strings.Contains(logs.String(), marker) || (mode != "name later page" || !strings.Contains(marker, "Иван")) && strings.Contains(rec.Body.String(), marker) {
						t.Fatal("source/request details leaked")
					}
				}
			})
		}
	}
}

func TestBitrixSearchConflictingTitleAndUF(t *testing.T) {
	const title = "Иванов Иван"
	for _, tc := range []struct {
		query, first, conflictCode string
	}{
		{"Петров Иван", "Иван", "crm_title_uf_conflict"},
		{"Петров Пётр", "Пётр", "crm_title_uf_role_uncertain"},
	} {
		t.Run(tc.conflictCode, func(t *testing.T) {
			row := map[string]any{
				"id": 1, "title": title, "ufCrm7_1657182997586": "Петров", "ufCrm7_1656048402": tc.first,
			}
			listCalls := 0
			transport := bitrixTestTransport(func(req *http.Request) (*http.Response, error) {
				defer req.Body.Close()
				var body []byte
				switch {
				case strings.HasSuffix(req.URL.Path, "/crm.item.list.json"):
					listCalls++
					body = b24test.WrappedListResult("items", []any{row}, nil, nil)
				case strings.HasSuffix(req.URL.Path, "/crm.item.get.json"):
					body = b24test.Result(map[string]any{"item": row})
				default:
					t.Fatalf("unexpected Bitrix method %s", req.URL.Path)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))}, nil
			})
			sdk := b24.NewClient("https://example.invalid/rest/1/synthetic/", b24.WithHTTPClient(&http.Client{Transport: transport}), b24.WithRetry(b24.RetryConfig{MaxAttempts: 1}))
			site := &siteCandidateSite{record: client.SiteClient{ID: 73, FullName: tc.query}}
			srv := newSiteCandidateTestServer(t, bitrix24.NewWithClient(sdk), site)
			for _, route := range []struct {
				name, method, path, request string
			}{
				{"SITE-first", http.MethodGet, "/api/v1/site-clients/73/candidates", ""},
				{"manual POST", http.MethodPost, manualSearchPath, fmt.Sprintf("{\"mode\":\"name\",\"query\":%q}", tc.query)},
				{"legacy GET", http.MethodGet, "/api/v1/crm-clients?q=" + url.QueryEscape(tc.query), ""},
			} {
				t.Run(route.name, func(t *testing.T) {
					before := listCalls
					rec := do(t, srv, route.method, route.path, route.request)
					var cards []json.RawMessage
					if rec.Code != http.StatusOK {
						t.Fatalf("search: %d %s", rec.Code, rec.Body)
					}
					if route.name == "legacy GET" {
						if err := json.Unmarshal(rec.Body.Bytes(), &cards); err != nil {
							t.Fatal(err)
						}
					} else if route.name == "manual POST" {
						cards = assertManualSearchSuccess(t, rec, "completed", 1)
					} else {
						var result map[string]json.RawMessage
						if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
							t.Fatal(err)
						}
						assertKeys(t, result, []string{"site_client", "candidates", "search_status"})
						if string(result["search_status"]) != "\"completed\"" {
							t.Fatalf("search status: %s", result["search_status"])
						}
						if err := json.Unmarshal(result["candidates"], &cards); err != nil {
							t.Fatal(err)
						}
					}
					if len(cards) != 1 || listCalls-before != 1 {
						t.Fatalf("cards = %s, Bitrix calls = %d, want one card and one call", cards, listCalls-before)
					}
					assertJSONKeys(t, cards[0], []string{"id", "full_name", "birthday", "bitrix_url"})
					var card handlers.CRMClientResponse
					if err := json.Unmarshal(cards[0], &card); err != nil || card.ID != "1" || card.FullName != title {
						t.Fatalf("candidate: %+v (%v)", card, err)
					}
				})
			}
			rec := do(t, srv, http.MethodPost, assessmentPath, "{\"crm_id\":\"1\",\"site_id\":\"73\"}")
			var result handlers.AssessmentResponse
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil || rec.Code != http.StatusOK || result.Status != "requires_confirmation" || !result.ConfirmationRequired {
				t.Fatalf("assessment: %d %s (%v)", rec.Code, rec.Body, err)
			}
			if !slices.ContainsFunc(result.CRMNameConflicts, func(conflict handlers.AssessmentConflictResponse) bool { return conflict.Code == tc.conflictCode }) {
				t.Fatalf("assessment conflicts: %+v, want %s", result.CRMNameConflicts, tc.conflictCode)
			}
		})
	}
}

func TestBitrixLegacySearchContextAfterPages(t *testing.T) {
	for _, tc := range []struct {
		name, code string
		status     int
	}{
		{"internal deadline", "crm_search_failed", 502},
		{"incoming deadline", "timeout", 504},
		{"incoming cancellation", "request_canceled", 499},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.name == "incoming deadline" {
					var stop context.CancelFunc
					ctx, stop = context.WithTimeout(ctx, 11*time.Second)
					defer stop()
				}
				calls := 0
				transport := bitrixTestTransport(func(req *http.Request) (*http.Response, error) {
					defer req.Body.Close()
					calls++
					if calls <= 3 {
						time.Sleep(3500 * time.Millisecond)
						body := b24test.WrappedListResult("items", []any{map[string]any{"id": calls, "title": "Иванов"}}, b24test.Ptr(calls*50), nil)
						return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(body))}, nil
					}
					if calls != 4 {
						t.Fatalf("unexpected Bitrix call %d", calls)
					}
					if tc.name == "incoming cancellation" {
						cancel()
					}
					<-req.Context().Done()
					return nil, req.Context().Err()
				})
				sdk := b24.NewClient("https://example.invalid/rest/1/synthetic/", b24.WithHTTPClient(&http.Client{Transport: transport}), b24.WithRetry(b24.RetryConfig{MaxAttempts: 1}))
				srv := newSiteCandidateTestServer(t, bitrix24.NewWithClient(sdk), &siteCandidateSite{})
				rec := httptest.NewRecorder()
				srv.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/crm-clients?q=Иванов", nil))
				assertManualSearchError(t, rec, tc.status, tc.code)
				if calls != 4 {
					t.Fatalf("Bitrix calls = %d, want 4", calls)
				}
			})
		})
	}
}
