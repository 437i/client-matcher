package bitrix24

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	b24 "github.com/bitrix24/b24gosdk"
	"github.com/bitrix24/b24gosdk/b24test"
)

func TestSDKSearchTransportContext(t *testing.T) {
	type markerKey struct{}
	ctx := context.WithValue(t.Context(), markerKey{}, "synthetic marker")
	var calls int
	base := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.Context().Value(markerKey{}) != "synthetic marker" || req.Method != http.MethodPost || !isItemListRequest(req.URL) {
			t.Fatal("SDK did not forward the request and its context")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(listPage(nil)))}, nil
	})
	sdk := b24.NewClient("https://example.invalid/rest/1/synthetic/", b24.WithHTTPClient(&http.Client{Transport: base}), b24.WithRetry(b24.RetryConfig{MaxAttempts: 1}))
	if _, err := NewWithClient(sdk).Search(ctx, "синтетический", ports.CRMSearchOptions{Limit: 50}); err != nil || calls != 1 {
		t.Fatalf("calls=%d err=%v", calls, err)
	}
}

func TestSearchMeasurementWire(t *testing.T) {
	const query = "Синтетическиймаркер"
	const webhook = "https://example.invalid/rest/1/synthetic-webhook-marker/"
	for _, tc := range []struct {
		name, outcome, category           string
		status, pages, attempts, failures int
		body                              []byte
		want                              error
	}{
		{"completed", "completed", "none", 200, 1, 1, 0, listPage(nil, map[string]any{"id": 912345678, titleField: query}), nil},
		{"partial", "partial", "none", 200, 1, 1, 0, listPage(b24test.Ptr(50)), errPages},
		{"quota in HTTP 200", "error", "quota", 200, 0, 1, 0, b24test.ErrorBody("QUERY_LIMIT_EXCEEDED", "private-body-marker"), ports.ErrCRMSourceUnavailable},
		{"auth", "error", "auth", 403, 0, 1, 1, b24test.ErrorBody("ACCESS_DENIED", "private-body-marker"), ports.ErrCRMSourceUnavailable},
		{"not found", "error", "not_found", 404, 0, 1, 1, nil, ports.ErrCRMSourceUnavailable},
		{"server", "error", "server", 502, 0, 1, 1, nil, ports.ErrCRMSourceUnavailable},
		{"timeout", "error", "timeout", 408, 0, 1, 1, nil, ports.ErrCRMSourceUnavailable},
		{"invalid response", "error", "invalid_response", 200, 0, 1, 0, []byte("private-body-marker"), ports.ErrCRMSourceInvalidResponse},
		{"invalid row", "error", "invalid_response", 200, 0, 1, 0, listPage(nil, map[string]any{"id": 0}), client.ErrInvalidSourceData},
		{"search failed", "error", "search_failed", 400, 0, 1, 1, b24test.ErrorBody("INVALID_FILTER", "private-body-marker"), ports.ErrCRMSearchFailed},
		{"transport", "error", "transport", 0, 0, 1, 1, nil, ports.ErrCRMSourceUnavailable},
		{"condition budget", "error", "condition_budget", 200, 0, 0, 0, nil, errConditions},
		{"canceled", "error", "canceled", 200, 0, 0, 0, nil, context.Canceled},
		{"skipped", "skipped", "none", 200, 0, 0, 0, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })
			repo, err := newWebhookRepo(webhook, &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				defer req.Body.Close()
				if strings.HasSuffix(req.URL.Path, "/crm.item.get.json") {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{\"result\":{\"item\":{\"id\":123}}}"))}, nil
				}
				if !isItemListRequest(req.URL) {
					t.Fatal("unexpected Bitrix method")
				}
				if tc.status == 0 {
					return nil, errors.New("private-body-marker")
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(bytes.NewReader(tc.body))}, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			repo.policy.maxPages = 1
			if tc.want == errConditions {
				repo.policy.maxConditions = 0
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if _, err := repo.GetByID(ctx, "123"); err != nil {
				t.Fatal(err)
			}
			if tc.want == context.Canceled {
				cancel()
			}
			limit := 50
			if tc.outcome == "skipped" {
				limit = 0
			}
			got, err := repo.Search(ctx, query, ports.CRMSearchOptions{Limit: limit, Origin: "private-origin-marker"})
			if !errors.Is(err, tc.want) || errors.Is(err, ports.ErrCRMSearchIncomplete) != (tc.want == errPages) {
				t.Fatalf("unexpected error: %v", err)
			}
			records := searchLogRecords(t, logs.Bytes(), "INFO")
			if len(records) != 1 {
				t.Fatalf("INFO count=%d", len(records))
			}
			record := records[0]
			keys := strings.Fields("time level msg origin outcome duration_ms window pages_read http_attempts http_failures selective wide fallback reserve_empty reserve_weak strong_found reserve_added_visible reserve_added_visible_strong reserve_added_visible_birthday_match reserve_best_score_before reserve_best_score_after candidates_returned error_category")
			if len(record) != len(keys) {
				t.Fatalf("unexpected shape: %v", record)
			}
			for _, key := range keys {
				if _, ok := record[key]; !ok {
					t.Fatalf("missing %s", key)
				}
			}
			for key, want := range map[string]any{"msg": "bitrix24: search measurement", "origin": "unknown", "outcome": tc.outcome, "error_category": tc.category, "pages_read": float64(tc.pages), "http_attempts": float64(tc.attempts), "http_failures": float64(tc.failures), "candidates_returned": float64(len(got))} {
				if record[key] != want {
					t.Errorf("%s=%v want %v", key, record[key], want)
				}
			}
			for _, secret := range []string{query, "912345678", webhook, "synthetic-webhook-marker", "private-body-marker", "private-origin-marker", "INVALID_FILTER", "QUERY_LIMIT_EXCEEDED", "ACCESS_DENIED", "\"filter\"", "\"select\"", "\"order\""} {
				if strings.Contains(logs.String(), secret) {
					t.Fatalf("log leaks %q", secret)
				}
			}
		})
	}
}

func TestSearchMeasurementReserveAndResult(t *testing.T) {
	birth := client.Date{Year: 2004, Month: 2, Day: 29}
	for _, scenario := range []string{"empty", "weak", "strong", "fallback", "without birthday"} {
		t.Run(scenario, func(t *testing.T) {
			calls := 0
			target := map[string]any{"id": 912345678, titleField: "Петров Миша", birthdayField: birth.String()}
			repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				req.Body.Close()
				calls++
				status := 200
				data := listPage(nil, target)
				if calls%2 == 1 {
					switch scenario {
					case "empty":
						data = listPage(nil)
					case "weak", "without birthday":
						data = listPage(nil, weakRow)
					case "fallback":
						status = 400
						data = b24test.ErrorBody("INVALID_FILTER", "private-body-marker")
					}
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(bytes.NewReader(data))}, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			previous := slog.Default()
			t.Cleanup(func() { slog.SetDefault(previous) })
			options := ports.CRMSearchOptions{Limit: 1, Birthday: &birth, Origin: "site_first"}
			if scenario == "without birthday" {
				options.Birthday = nil
				options.Origin = "manual_name"
			}
			var logs bytes.Buffer
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
			got, err := repo.Search(t.Context(), weakQuery, options)
			if err != nil {
				t.Fatal(err)
			}
			wantCalls := calls
			calls = 0
			slog.SetDefault(slog.New(slog.NewJSONHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelWarn})))
			again, err := repo.Search(t.Context(), weakQuery, options)
			if err != nil || !reflect.DeepEqual(got, again) || calls != wantCalls {
				t.Fatalf("changed ranked result or request count: %v, calls=%d", err, calls)
			}
			events := searchLogRecords(t, logs.Bytes(), "INFO")
			if len(events) != 1 {
				t.Fatalf("events=%d", len(events))
			}
			event := events[0]
			weak := scenario == "weak" || scenario == "without birthday"
			reserve := scenario == "empty" || weak
			added := float64(0)
			if reserve {
				added = 1
			}
			birthdayMatches := added
			if options.Birthday == nil {
				birthdayMatches = 0
			}
			scoreBefore, scoreAfter := float64(0), float64(0)
			if weak {
				scoreBefore = float64(client.MatchCRMNameTokens(client.TokenizeSearchQuery(weakQuery), client.CRMNameSearchRepresentations(client.CRMClient{SourceFullName: "Петров Михаилов", LastName: "Петров", FirstName: "Михаилов"})))
			}
			if reserve {
				scoreAfter = float64(client.MatchCRMNameTokens(client.TokenizeSearchQuery(weakQuery), client.CRMNameSearchRepresentations(got[0])))
			}
			for key, want := range map[string]any{"selective": true, "wide": scenario != "strong", "fallback": scenario == "fallback", "reserve_empty": scenario == "empty", "reserve_weak": weak, "strong_found": true, "reserve_added_visible": added, "reserve_added_visible_strong": added, "reserve_added_visible_birthday_match": birthdayMatches, "reserve_best_score_before": scoreBefore, "reserve_best_score_after": scoreAfter, "origin": options.Origin} {
				if event[key] != want {
					t.Errorf("%s=%v want %v", key, event[key], want)
				}
			}
			for _, marker := range []string{"912345678", birth.String(), "Петров", "Миша", "INVALID_FILTER", "private-body-marker"} {
				if strings.Contains(logs.String(), marker) {
					t.Fatalf("log leaks %q", marker)
				}
			}
		})
	}
}

func TestSearchMeasurementRecorderConcurrentAndGetExcluded(t *testing.T) {
	stats := &searchHTTPStats{}
	ctx := context.WithValue(t.Context(), searchHTTPStatsKey{}, stats)
	tr := searchStatsTransport{base: roundTripFunc(func(*http.Request) (*http.Response, error) { return &http.Response{StatusCode: 503}, nil })}
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			for _, method := range []string{itemList, itemGet} {
				req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/"+method+".json", nil)
				if err != nil {
					t.Error(err)
					return
				}
				_, _ = tr.RoundTrip(req)
			}
		})
	}
	wg.Wait()
	if attempts, failures := stats.snapshot(); attempts != 32 || failures != 32 {
		t.Fatalf("attempts=%d failures=%d", attempts, failures)
	}
}

func TestSearchMeasurementSecondPageFailure(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	calls := 0
	repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		req.Body.Close()
		calls++
		if calls == 1 {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(listPage(b24test.Ptr(50), map[string]any{"id": 1, titleField: "Синтетический"})))}, nil
		}
		return &http.Response{StatusCode: 503, Body: io.NopCloser(strings.NewReader("{}"))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.Search(t.Context(), "Синтетический", ports.CRMSearchOptions{Limit: 50})
	if len(got) != 1 || !errors.Is(err, ports.ErrCRMSourceUnavailable) || !errors.Is(err, ports.ErrCRMSearchIncomplete) {
		t.Fatalf("unexpected search result: %v, %v", got, err)
	}
	events := searchLogRecords(t, logs.Bytes(), "INFO")
	if len(events) != 1 {
		t.Fatalf("expected one event, got %d", len(events))
	}
	event := events[0]
	for key, want := range map[string]any{"outcome": "partial", "error_category": "server", "pages_read": float64(1), "http_attempts": float64(2), "http_failures": float64(1), "candidates_returned": float64(1)} {
		if event[key] != want {
			t.Errorf("%s=%v want %v", key, event[key], want)
		}
	}
}
