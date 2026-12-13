package bitrix24

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	b24 "github.com/bitrix24/b24gosdk"
	"github.com/bitrix24/b24gosdk/b24test"
)

func fakeRepo(p *b24test.Portal) *Repo {
	return NewWithClient(p.Client(b24.WithRetry(b24.RetryConfig{MaxAttempts: 1})))
}

func TestDecodeItem(t *testing.T) {
	for _, id := range []string{"42", `"42"`, `"0042"`} {
		row := fmt.Sprintf(`{"id":%s,"title":" Иванов Иван ","ufCrm7_1657182997586":"Петров","ufCrm7_1656048402":"Иван","ufCrm7_1656048409":"Петрович","clinic":"ignored"}`, id)
		got, err := decodeItem(json.RawMessage(row))
		if err != nil || got.ID != "42" || got.SourceFullName != " Иванов Иван " || got.LastName != "Петров" || got.FirstName != "Иван" || got.Patronymic != "Петрович" || got.Clinic != "" {
			t.Fatalf("mapped card: %+v, %v", got, err)
		}
	}
	for _, raw := range []string{`{}`, `{"id":null}`, `{"id":0}`, `{"id":-1}`, `{"id":9223372036854775808}`, `{"id":"wrong"}`, `{"id":""}`} {
		if _, err := decodeItem(json.RawMessage(raw)); !errors.Is(err, client.ErrInvalidSourceData) {
			t.Fatalf("bad ID: %s: %v", raw, err)
		}
	}
	for _, tc := range []struct{ raw, want string }{
		{`"2006-04-16"`, "2006-04-16"}, {`"2006-04-16T03:00:00+04:00"`, "2006-04-16"}, {`"2006-04-16T23:00:00-04:00"`, "2006-04-16"},
		{"null", ""}, {`""`, ""}, {"42", "invalid"}, {`"2023-02-29"`, "invalid"}, {`"2006-04-16T03:00:00+04:00junk"`, "invalid"},
		{`"2006-04-16T03:00:00+24:00"`, "invalid"}, {`"2006-04-16T03:00:00-04:60"`, "invalid"},
	} {
		got, err := decodeItem(json.RawMessage(fmt.Sprintf(`{"id":42,"%s":%s}`, birthdayField, tc.raw)))
		if tc.want == "invalid" {
			if !errors.Is(err, client.ErrInvalidSourceData) {
				t.Fatalf("invalid birthday accepted: %s", tc.raw)
			}
			continue
		}
		date := ""
		if got.Birthday != nil {
			date = got.Birthday.String()
		}
		if err != nil || date != tc.want || got.SourceFullName != "" {
			t.Fatalf("birthday %s: %v, %v", tc.raw, date, err)
		}
	}
}

func cardReply(id any, title string) []byte {
	return b24test.Result(map[string]any{"item": map[string]any{"id": id, "title": title}})
}

func TestGetFreshAndCanonical(t *testing.T) {
	p := b24test.NewPortal(t).On(itemGet, cardReply(42, "Первое"), cardReply("0042", "Второе"), cardReply(43, "Другая"), b24test.Result(map[string]any{}))
	r := fakeRepo(p)
	for _, bad := range []string{"", "0", "-1", "00123", "+123", " 42", "42 ", "abc", "9223372036854775808"} {
		if _, err := r.GetByID(t.Context(), bad); !errors.Is(err, client.ErrInvalidCRMID) {
			t.Fatalf("ID %q: %v", bad, err)
		}
	}
	if len(p.Calls()) != 0 {
		t.Fatal("invalid IDs caused I/O")
	}
	for _, title := range []string{"Первое", "Второе"} {
		got, err := r.GetByID(t.Context(), "42")
		if err != nil || got.SourceFullName != title {
			t.Fatalf("fresh get: %+v, %v", got, err)
		}
	}
	for _, want := range []error{client.ErrInvalidSourceData, ports.ErrCRMSourceInvalidResponse} {
		if _, err := r.GetByID(t.Context(), "42"); !errors.Is(err, want) {
			t.Fatalf("invalid get response: %v", err)
		}
	}
	for _, call := range p.CallsTo(itemGet) {
		if !reflect.DeepEqual(call.Params, map[string]any{"id": float64(42), "entityTypeId": float64(135)}) {
			t.Fatalf("get payload: %#v", call.Params)
		}
	}
	if len(p.Calls()) != 4 {
		t.Fatalf("get count: %d", len(p.Calls()))
	}
}

func TestGetByIDDecodeErrorContext(t *testing.T) {
	for _, tc := range []struct {
		name string
		want error
	}{
		{"active", ports.ErrCRMSourceInvalidResponse},
		{"canceled", context.Canceled},
		{"deadline", context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.want == context.DeadlineExceeded {
					deadline, stop := context.WithTimeout(ctx, time.Second)
					defer stop()
					ctx = deadline
				}
				// The SDK closes the body after decoding the REST envelope.
				transport := cancelAfterRead{
					base: roundTripFunc(func(*http.Request) (*http.Response, error) {
						return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"result":[]}`))}, nil
					}),
					cancel: func() {
						switch tc.want {
						case context.Canceled:
							cancel()
						case context.DeadlineExceeded:
							<-ctx.Done()
						}
					},
				}
				repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: transport})
				if err != nil {
					t.Fatal(err)
				}
				got, err := repo.GetByID(ctx, "42")
				if got != (client.CRMClient{}) || !errors.Is(err, tc.want) {
					t.Fatalf("GetByID: %+v, %v; want %v", got, err, tc.want)
				}
			})
		})
	}
}

func TestGetByIDWireClassification(t *testing.T) {
	const webhook = "https://example.invalid/rest/1/synthetic-token/"
	const marker = "PRIVATE_SYNTHETIC_RESPONSE"

	t.Run("success uses one exact get", func(t *testing.T) {
		var calls int
		transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			body, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatal(err)
			}
			var params map[string]any
			if err := json.Unmarshal(body, &params); err != nil {
				t.Fatal(err)
			}
			if req.Method != http.MethodPost || !strings.HasSuffix(req.URL.Path, "/crm.item.get.json") || params["id"] != float64(42) || params["entityTypeId"] != float64(135) {
				t.Fatalf("unexpected request: %s %s %#v", req.Method, req.URL.Path, params)
			}
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(cardReply(42, "Иванов Иван")))}, nil
		})
		repo, err := newWebhookRepo(webhook, &http.Client{Transport: transport})
		if err != nil {
			t.Fatal(err)
		}
		got, err := repo.GetByID(t.Context(), "42")
		if err != nil || got.ID != "42" || got.SourceFullName != "Иванов Иван" || calls != 1 {
			t.Fatalf("GetByID = %+v, %v, calls=%d", got, err, calls)
		}
	})

	transportCause := errors.New("synthetic transport failure")
	for _, tc := range []struct {
		name, body, code string
		status           int
		transportErr     error
		want, forbidden  error
		cause            error
		apiStatus        int
	}{
		{name: "ambiguous REST NOT_FOUND", body: string(b24test.ErrorBody("NOT_FOUND", marker)), status: 200, code: "NOT_FOUND", want: ports.ErrCRMSourceUnavailable, forbidden: ports.ErrCRMSourceInvalidResponse, apiStatus: 200},
		{name: "HTTP 404", body: marker, status: 404, want: ports.ErrCRMSourceUnavailable, forbidden: ports.ErrCRMSourceInvalidResponse, apiStatus: 404},
		{name: "access denied", body: string(b24test.ErrorBody("ACCESS_DENIED", marker)), status: 200, code: "ACCESS_DENIED", want: ports.ErrCRMSourceUnavailable, forbidden: ports.ErrCRMSourceInvalidResponse, apiStatus: 200},
		{name: "HTTP 5xx", body: marker, status: 503, want: ports.ErrCRMSourceUnavailable, forbidden: ports.ErrCRMSourceInvalidResponse, apiStatus: 503},
		{name: "transport", transportErr: transportCause, want: ports.ErrCRMSourceUnavailable, forbidden: ports.ErrCRMSourceInvalidResponse, cause: transportCause},
		{name: "malformed JSON", body: "{", status: 200, want: ports.ErrCRMSourceInvalidResponse, forbidden: ports.ErrCRMSourceUnavailable},
		{name: "invalid response structure", body: `{"result":{"item":[]}}`, status: 200, want: ports.ErrCRMSourceInvalidResponse, forbidden: ports.ErrCRMSourceUnavailable},
		{name: "missing result", body: `{}`, status: 200, want: ports.ErrCRMSourceInvalidResponse},
		{name: "invalid result type", body: `{"result":[]}`, status: 200, want: ports.ErrCRMSourceInvalidResponse},
		{name: "missing item", body: `{"result":{}}`, status: 200, want: ports.ErrCRMSourceInvalidResponse},
		{name: "null item", body: `{"result":{"item":null}}`, status: 200, want: ports.ErrCRMSourceInvalidResponse},
		{name: "invalid card fields", body: string(cardReply("wrong", "Иванов")), status: 200, want: client.ErrInvalidSourceData, forbidden: ports.ErrCRMSourceInvalidResponse},
		{name: "invalid birthday", body: fmt.Sprintf(`{"result":{"item":{"id":42,"%s":"invalid"}}}`, birthdayField), status: 200, want: client.ErrInvalidSourceData},
		{name: "wrong returned ID", body: string(cardReply(43, "Иванов")), status: 200, want: client.ErrInvalidSourceData},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls.Add(1)
				if req.Method != http.MethodPost || !strings.HasSuffix(req.URL.Path, "/crm.item.get.json") {
					t.Fatalf("unexpected Bitrix operation: %s %s", req.Method, req.URL.Path)
				}
				if tc.transportErr != nil {
					return nil, tc.transportErr
				}
				body := tc.body
				if tc.code != "" {
					body = string(b24test.ErrorBody(tc.code, marker))
				}
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			repo, err := newWebhookRepo(webhook, &http.Client{Transport: transport})
			if err != nil {
				t.Fatal(err)
			}
			got, err := repo.GetByID(t.Context(), "42")
			if got != (client.CRMClient{}) || err == nil || calls.Load() != 1 {
				t.Fatalf("GetByID = %+v, %v, calls=%d", got, err, calls.Load())
			}
			if !errors.Is(err, tc.want) || errors.Is(err, tc.forbidden) || errors.Is(err, client.ErrCRMNotFound) {
				t.Fatalf("error categories: %v (want %v, excluding %v and not-found)", err, tc.want, tc.forbidden)
			}
			for _, category := range []error{ports.ErrCRMSourceUnavailable, ports.ErrCRMSourceInvalidResponse, ports.ErrCRMSearchFailed, client.ErrInvalidSourceData} {
				if category != tc.want && errors.Is(err, category) {
					t.Fatalf("unexpected alternative category %v: %v", category, err)
				}
			}
			if tc.cause != nil && !errors.Is(err, tc.cause) {
				t.Fatalf("lost transport cause: %v", err)
			}
			if tc.apiStatus != 0 {
				var api *b24.APIError
				if !errors.As(err, &api) || api.HTTPStatus != tc.apiStatus || api.Code != tc.code || !strings.Contains(api.RawBody, marker) {
					t.Fatalf("lost SDK API cause/status: %v", err)
				}
			}
			if tc.name == "malformed JSON" {
				var syntax *json.SyntaxError
				if !errors.As(err, &syntax) {
					t.Fatalf("lost JSON syntax cause: %v", err)
				}
			}
			if tc.name == "invalid result type" {
				var shape *json.UnmarshalTypeError
				if !errors.As(err, &shape) {
					t.Fatalf("lost JSON structure cause: %v", err)
				}
			}
			for _, secret := range []string{webhook, "synthetic-token", marker} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("unsafe error text contains %q", secret)
				}
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func listPage(next *int, rows ...map[string]any) []byte {
	return b24test.WrappedListResult("items", rows, next, nil)
}

func TestSearchRawPaginationMetadata(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    string
		invalid bool
	}{
		{"absent next", `{"result":{"items":[]}}`, false},
		{"null next", `{"result":{"items":[]},"next":null,"total":0}`, false},
		{"numeric string next", `{"result":{"items":[]},"next":"50"}`, true},
		{"object next", `{"result":{"items":[]},"next":{}}`, true},
		{"array next", `{"result":{"items":[]},"next":[]}`, true},
		{"integral decimal next", `{"result":{"items":[]},"next":50.0}`, true},
		{"exponent next", `{"result":{"items":[]},"next":5e1}`, true},
		{"null total", `{"result":{"items":[]},"total":null}`, false},
		{"zero total", `{"result":{"items":[]},"total":0}`, false},
		{"numeric string total", `{"result":{"items":[]},"total":"0"}`, true},
		{"fractional total", `{"result":{"items":[]},"total":0.5}`, true},
		{"negative total", `{"result":{"items":[]},"total":-1}`, true},
		{"boolean total", `{"result":{"items":[]},"total":false}`, true},
		{"object total", `{"result":{"items":[]},"total":{}}`, true},
		{"array total", `{"result":{"items":[]},"total":[]}`, true},
		{"overflow total", `{"result":{"items":[]},"total":9223372036854775808}`, true},
		{"fractional next", `{"result":{"items":[]},"next":1.5}`, true},
		{"negative next", `{"result":{"items":[]},"next":-1}`, true},
		{"zero next", `{"result":{"items":[]},"next":0}`, true},
		{"overflow next", `{"result":{"items":[]},"next":9223372036854775808}`, true},
		{"wrong next type", `{"result":{"items":[]},"next":true}`, true},
		{"bad JSON", `{"result":`, true},
		{"missing items", `{"result":{},"next":null}`, true},
		{"wrong items", `{"result":{"items":{}},"next":null}`, true},
		{"next beyond total", `{"result":{"items":[]},"next":100,"total":100}`, true},
		{"missing continuation before total", `{"result":{"items":[]},"total":100}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
				calls.Add(1)
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: transport})
			if err != nil {
				t.Fatal(err)
			}
			got, err := repo.Search(t.Context(), "Иванов", 50)
			if tc.invalid {
				if got != nil || !errors.Is(err, ports.ErrCRMSourceInvalidResponse) || !errors.Is(err, errInvalidPagination) || errors.Is(err, ports.ErrCRMSourceUnavailable) || calls.Load() != 1 {
					t.Fatalf("Search = %#v, %v, %d calls", got, err, calls.Load())
				}
				return
			}
			if err != nil || len(got) != 0 {
				t.Fatalf("Search = %#v, %v", got, err)
			}
		})
	}
}

func TestSearchWirePaginationCompletesAllPages(t *testing.T) {
	var calls atomic.Int32
	transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
		switch calls.Add(1) {
		case 1:
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"result":{"items":[{"id":1,"title":"Иванов Иван","ufCrm7_1656048402":"Иван"}]},"next":50,"total":100}`))}, nil
		case 2:
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(listPage(nil, map[string]any{"id": 2, "title": "Иванов Иван", firstField: "Иван"}))))}, nil
		default:
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(listPage(nil))))}, nil
		}
	})
	repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.Search(t.Context(), "Иванов Иван", 50)
	if err != nil || len(got) < 2 || calls.Load() < 2 {
		t.Fatalf("Search = %#v, %v, %d calls", got, err, calls.Load())
	}
}

func TestSearchPaginationPreservesIntegerPrecision(t *testing.T) {
	if strconv.IntSize < 64 {
		t.Skip("large SDK int cursor requires 64-bit architecture")
	}
	const cursor = "9007199254740993"
	var calls int
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		body := `{"result":{"items":[{"id":1,"title":"Иванов"}]},"next":` + cursor + `,"total":9007199254740994}`
		if calls > 1 {
			var params map[string]json.RawMessage
			if err := json.NewDecoder(req.Body).Decode(&params); err != nil || string(params["start"]) != cursor {
				t.Fatalf("SDK cursor lost precision: %s, %v", params["start"], err)
			}
			body = `{"result":{"items":[{"id":2,"title":"Иванов"}]},"total":9007199254740994}`
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.Search(t.Context(), "Иванов", 50)
	if err != nil || len(got) != 2 || calls != 2 {
		t.Fatalf("Search = %#v, %v, calls=%d", got, err, calls)
	}
}

func TestSearchLatePaginationFailureReturnsNil(t *testing.T) {
	var calls atomic.Int32
	transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(listPage(b24test.Ptr(50), map[string]any{"id": 1, "title": "Иванов Иван", firstField: "Иван"}))))}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"result":{"items":[]},"next":"bad"}`))}, nil
	})
	repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.Search(t.Context(), "Иванов Иван", 50)
	if got != nil || !errors.Is(err, ports.ErrCRMSourceInvalidResponse) || !errors.Is(err, errInvalidPagination) || errors.Is(err, ports.ErrCRMSourceUnavailable) || calls.Load() != 2 {
		t.Fatalf("Search = %#v, %v, %d calls", got, err, calls.Load())
	}
}

func TestSearchFinalPageTotal(t *testing.T) {
	for _, tc := range []struct {
		name, items, total string
		invalid            bool
	}{
		{"exact total", `[{"id":2,"title":"Иванов"}]`, "51", false},
		{"total decreased", `[{"id":2,"title":"Иванов"}]`, "50", false},
		{"missing continuation", `[{"id":2,"title":"Иванов"}]`, "52", true},
		{"empty exact", `[]`, "50", false},
		{"empty decreased", `[]`, "49", false},
		{"empty contradictory", `[]`, "51", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				calls++
				body := string(listPage(b24test.Ptr(50), map[string]any{"id": 1, "title": "Иванов"}))
				if calls > 1 {
					var params struct {
						Start int `json:"start"`
					}
					if err := json.NewDecoder(req.Body).Decode(&params); err != nil || params.Start != 50 {
						t.Fatalf("second page offset = %d, %v", params.Start, err)
					}
					body = fmt.Sprintf(`{"result":{"items":%s},"total":%s}`, tc.items, tc.total)
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: transport})
			if err != nil {
				t.Fatal(err)
			}
			got, err := repo.Search(t.Context(), "Иванов", 50)
			if calls != 2 {
				t.Fatalf("calls = %d", calls)
			}
			if tc.invalid {
				if got != nil || !errors.Is(err, ports.ErrCRMSourceInvalidResponse) || errors.Is(err, ports.ErrCRMSourceUnavailable) {
					t.Fatalf("Search = %#v, %v", got, err)
				}
			} else {
				wantRows := 2
				if tc.items == `[]` {
					wantRows = 1
				}
				if err != nil || len(got) != wantRows {
					t.Fatalf("Search = %#v, %v", got, err)
				}
			}
		})
	}
}

func TestSearchSecondPageFailures(t *testing.T) {
	for _, mode := range []string{"HTTP 5xx", "transport", "SDK timeout", "incoming deadline", "search budget"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				cause := errors.New("synthetic transport failure")
				var calls int
				transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
					calls++
					if calls == 1 {
						return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(string(listPage(b24test.Ptr(50), map[string]any{"id": 1, "title": "Иванов"}))))}, nil
					}
					switch mode {
					case "HTTP 5xx":
						return &http.Response{StatusCode: http.StatusBadGateway, Body: io.NopCloser(strings.NewReader("synthetic upstream failure"))}, nil
					case "transport":
						return nil, cause
					default:
						<-req.Context().Done()
						return nil, req.Context().Err()
					}
				})
				repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: transport})
				if err != nil {
					t.Fatal(err)
				}
				repo.policy.callTimeout, repo.policy.searchTimeout = time.Second, 2*time.Second
				requestTimeout := 4 * time.Second
				want := ports.ErrCRMSourceUnavailable
				switch mode {
				case "incoming deadline":
					requestTimeout = 500 * time.Millisecond
					want = context.DeadlineExceeded
				case "search budget":
					repo.policy.searchTimeout = 500 * time.Millisecond
					want = ports.ErrCRMSearchFailed
				}
				ctx, cancel := context.WithTimeout(t.Context(), requestTimeout)
				defer cancel()
				got, err := repo.Search(ctx, "Иванов", 50)
				if got != nil || !errors.Is(err, want) || calls != 2 {
					t.Fatalf("Search = %#v, %v, calls=%d", got, err, calls)
				}
				if mode != "incoming deadline" && ctx.Err() != nil {
					t.Fatalf("incoming context ended: %v", ctx.Err())
				}
				if mode == "transport" && !errors.Is(err, cause) {
					t.Fatal("lost transport cause")
				}
				if mode == "HTTP 5xx" {
					var api *b24.APIError
					if !errors.As(err, &api) || api.HTTPStatus != http.StatusBadGateway {
						t.Fatal("lost HTTP status")
					}
				}
				if mode == "SDK timeout" || mode == "incoming deadline" || mode == "search budget" {
					if !errors.Is(err, context.DeadlineExceeded) {
						t.Fatal("lost timeout cause")
					}
				}
				for _, category := range []error{ports.ErrCRMSearchFailed, ports.ErrCRMSourceUnavailable, ports.ErrCRMSourceInvalidResponse} {
					if category != want && errors.Is(err, category) {
						t.Fatalf("unexpected category %v", category)
					}
				}
			})
		})
	}
}

type cancelAwareBody struct {
	ctx     context.Context
	started chan struct{}
	once    sync.Once
	closed  atomic.Bool
}

func (b *cancelAwareBody) Read([]byte) (int, error) {
	b.once.Do(func() { close(b.started) })
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

func (b *cancelAwareBody) Close() error {
	b.closed.Store(true)
	return nil
}

func TestPaginationBodyClosedOnCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	body := &cancelAwareBody{ctx: ctx, started: make(chan struct{})}
	go func() {
		<-body.started
		cancel()
	}()
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
	})
	repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	got, err := repo.Search(ctx, "Иванов", 50)
	if got != nil || !errors.Is(err, context.Canceled) || !body.closed.Load() {
		t.Fatalf("Search = %#v, %v, body closed=%t", got, err, body.closed.Load())
	}
}

func TestSDKMalformedJSON(t *testing.T) {
	transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{"))}, nil
	})
	repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.GetByID(t.Context(), "42")
	var syntax *json.SyntaxError
	if !errors.Is(err, ports.ErrCRMSourceInvalidResponse) || !errors.As(err, &syntax) {
		t.Fatalf("GetByID: %v (want invalid response with JSON syntax cause)", err)
	}
}

func TestSDKSearchErrors(t *testing.T) {
	const marker = "PRIVATE_SYNTHETIC_RESPONSE"
	for _, tc := range []struct {
		name, body, code string
		status           int
		want, cause      error
	}{
		{"quota", "", "OVERLOAD_LIMIT", 503, ports.ErrCRMSourceUnavailable, nil},
		{"authentication", "", "INVALID_CREDENTIALS", 200, ports.ErrCRMSourceUnavailable, nil},
		{"not found", marker, "", 404, ports.ErrCRMSourceUnavailable, nil},
		{"ambiguous REST not found", "", "NOT_FOUND", 200, ports.ErrCRMSourceUnavailable, nil},
		{"operation failed", "", "INVALID_FILTER", 400, ports.ErrCRMSearchFailed, nil},
		{"invalid JSON", "{", "", 200, ports.ErrCRMSourceInvalidResponse, nil},
		{"invalid envelope", `[]`, "", 200, ports.ErrCRMSourceInvalidResponse, nil},
		{"missing result", `{"error":42}`, "", 200, ports.ErrCRMSourceInvalidResponse, b24.ErrNoRows},
		{"invalid list", `{"result":{"items":{}}}`, "", 200, ports.ErrCRMSourceInvalidResponse, b24.ErrNoRows},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := tc.body
			if tc.code != "" {
				body = string(b24test.ErrorBody(tc.code, marker))
			}
			transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: transport})
			if err != nil {
				t.Fatal(err)
			}
			got, err := repo.Search(t.Context(), "Иванов", 50)
			if got != nil || !errors.Is(err, tc.want) || errors.Is(err, client.ErrCRMNotFound) {
				t.Fatalf("Search: %v, %v (want %v)", got, err, tc.want)
			}
			if tc.cause != nil && !errors.Is(err, tc.cause) {
				t.Fatalf("missing SDK cause: %v", err)
			}
			if tc.code != "" || tc.status == 404 {
				var api *b24.APIError
				if !errors.As(err, &api) || api.Code != tc.code || api.HTTPStatus != tc.status || !strings.Contains(api.RawBody, marker) {
					t.Fatalf("missing SDK API error: %v", err)
				}
			}
			if !strings.Contains(err.Error(), itemList) || strings.Contains(err.Error(), marker) || strings.Contains(err.Error(), "synthetic") {
				t.Fatalf("unsafe or missing operation context: %v", err)
			}
		})
	}
}

func TestSDKTransportError(t *testing.T) {
	const webhook = "https://example.invalid/rest/1/token-marker/"
	cause := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New(webhook + " credential-marker")}
	transport := roundTripFunc(func(*http.Request) (*http.Response, error) { return nil, cause })
	repo, err := newWebhookRepo(webhook, &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.GetByID(t.Context(), "42")
	var network *net.OpError
	if !errors.Is(err, ports.ErrCRMSourceUnavailable) || !errors.Is(err, cause) || !errors.As(err, &network) || network != cause {
		t.Fatalf("missing transport cause: %v", err)
	}
	for _, marker := range []string{webhook, "token-marker", "credential-marker"} {
		if strings.Contains(fmt.Sprintf("%+v", err), marker) {
			t.Fatalf("unsafe error text: %v", err)
		}
	}
}

func TestSDKSearchDeadlines(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		request, search, call time.Duration
		want                  error
	}{
		{"incoming deadline", time.Second, 2 * time.Second, 3 * time.Second, context.DeadlineExceeded},
		{"search time budget", 3 * time.Second, time.Second, 2 * time.Second, ports.ErrCRMSearchFailed},
		{"SDK call timeout", 3 * time.Second, 2 * time.Second, time.Second, ports.ErrCRMSourceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
					<-req.Context().Done()
					return nil, req.Context().Err()
				})
				repo, err := newWebhookRepo("https://example.invalid/rest/1/synthetic/", &http.Client{Transport: transport})
				if err != nil {
					t.Fatal(err)
				}
				repo.policy.searchTimeout, repo.policy.callTimeout = tc.search, tc.call
				ctx, cancel := context.WithTimeout(t.Context(), tc.request)
				defer cancel()
				got, err := repo.Search(ctx, "Иванов", 50)
				if got != nil || !errors.Is(err, tc.want) || !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("Search: %v, %v (want %v with deadline cause)", got, err, tc.want)
				}
				for _, category := range []error{ports.ErrCRMSearchFailed, ports.ErrCRMSourceUnavailable, ports.ErrCRMSourceInvalidResponse} {
					if category != tc.want && errors.Is(err, category) {
						t.Fatalf("unexpected category %v: %v", category, err)
					}
				}
			})
		})
	}
}

func TestSearchWireAndRanking(t *testing.T) {
	p := b24test.NewPortal(t).On(itemList,
		listPage(b24test.Ptr(50), map[string]any{"id": 1, "title": "Семёнов Сашенька", firstField: "Сашенька"}, map[string]any{"id": 2, "title": "Другой", firstField: "Саша"}),
		listPage(nil, map[string]any{"id": "001", "title": "Переопределение"}, map[string]any{"id": 9, "title": "Саша Семёнов"}, map[string]any{"id": 10, "title": "Саша Семёнов"}, map[string]any{"id": 3, "title": "Семёнов Александр", firstField: "Александр"}))
	r := fakeRepo(p)
	for _, query := range []string{"", " — "} {
		if got, err := r.Search(t.Context(), query, 3); err != nil || len(got) != 0 {
			t.Fatal(err)
		}
	}
	if _, err := r.Search(t.Context(), "Семёнов", 0); err != nil || len(p.Calls()) != 0 {
		t.Fatal("empty search made network calls")
	}
	got, err := r.Search(t.Context(), "Семёнов Саша", 3)
	if err != nil || len(got) != 3 || got[0].ID != "10" || got[1].ID != "9" || got[2].ID != "3" {
		t.Fatalf("ranked results: %+v; %v", got, err)
	}
	calls := p.CallsTo(itemList)
	if len(p.Calls()) != 2 || len(calls) != 2 || calls[1].Params["start"] != float64(50) {
		t.Fatalf("paging: %#v", calls)
	}
	params := calls[0].Params
	if len(params) != 4 || params["entityTypeId"] != float64(135) || !reflect.DeepEqual(params["order"], map[string]any{"id": "ASC"}) || !reflect.DeepEqual(params["select"], []any{"id", titleField, lastField, firstField, patronymicField, birthdayField}) {
		t.Fatalf("list params: %#v", params)
	}
	filter := params["filter"].(map[string]any)
	group := filter["0"].(map[string]any)
	if len(filter) != 1 || group["logic"] != "OR" {
		t.Fatalf("filter: %#v", filter)
	}
	expected := map[predicate]bool{}
	for _, field := range nameFields {
		for _, word := range []string{"семенов", "семёнов", "саша"} {
			expected[predicate{"%" + field, word}] = true
		}
	}
	for _, field := range []string{titleField, firstField} {
		for _, word := range []string{"александр", "александра"} {
			expected[predicate{"%" + field, word}] = true
		}
	}
	for key, v := range group {
		if key == "logic" {
			continue
		}
		cond := v.(map[string]any)
		if len(cond) != 1 {
			t.Fatal(cond)
		}
		for field, value := range cond {
			pair := predicate{field, value.(string)}
			if !expected[pair] {
				t.Fatalf("unexpected predicate: %+v", pair)
			}
			delete(expected, pair)
		}
	}
	if len(expected) != 0 {
		t.Fatalf("missing predicates: %+v", expected)
	}
}

func TestSearchCursorAndBudget(t *testing.T) {
	row := map[string]any{"id": 1, "title": "Иванов"}
	for _, tc := range []struct {
		name          string
		replies       [][]byte
		budget, calls int
		want          error
	}{
		{"last page on budget", [][]byte{listPage(nil, row)}, 1, 1, nil},
		{"budget", [][]byte{listPage(b24test.Ptr(50), row)}, 1, 1, ports.ErrCRMSearchIncomplete},
		{"empty page", [][]byte{listPage(b24test.Ptr(50)), listPage(nil, row)}, 2, 2, nil},
		{"zero", [][]byte{listPage(b24test.Ptr(0), row)}, 3, 1, ports.ErrCRMSourceInvalidResponse},
		{"negative", [][]byte{listPage(b24test.Ptr(-1), row)}, 3, 1, ports.ErrCRMSourceInvalidResponse},
		{"regression", [][]byte{listPage(b24test.Ptr(50), row), listPage(b24test.Ptr(25), row)}, 3, 2, ports.ErrCRMSourceInvalidResponse},
		{"repeat", [][]byte{listPage(b24test.Ptr(50), row), listPage(b24test.Ptr(50), row)}, 3, 2, ports.ErrCRMSourceInvalidResponse},
		{"late API error", [][]byte{listPage(b24test.Ptr(50), row), b24test.ErrorBody("ACCESS_DENIED", "private")}, 3, 2, ports.ErrCRMSourceUnavailable},
		{"late invalid row", [][]byte{listPage(b24test.Ptr(50), row), listPage(nil, map[string]any{"id": 1, birthdayField: "invalid"})}, 3, 2, client.ErrInvalidSourceData},
		{"null raw next", [][]byte{[]byte(`{"result":{"items":[{"id":1,"title":"Иванов"}]},"next":null}`)}, 1, 1, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := b24test.NewPortal(t).On(itemList, tc.replies...)
			r := fakeRepo(p)
			r.policy.maxPages = tc.budget
			got, err := r.Search(t.Context(), "Иванов", 50)
			if !errors.Is(err, tc.want) || len(p.Calls()) != tc.calls || tc.want != nil && tc.want != ports.ErrCRMSearchIncomplete && got != nil || tc.want == nil && len(got) != 1 {
				t.Fatalf("got %+v, %v, %d calls", got, err, len(p.Calls()))
			}
			if tc.want == ports.ErrCRMSearchIncomplete && (!errors.Is(err, ports.ErrCRMSearchFailed) || !errors.Is(err, errPages) || len(got) != 1 || got[0].ID != "1") {
				t.Fatalf("page budget result: %v %v", got, err)
			}
		})
	}
	p := b24test.NewPortal(t)
	r := fakeRepo(p)
	r.policy.maxConditions = 3
	if got, err := r.Search(t.Context(), "Иванов", 50); got != nil || !errors.Is(err, errConditions) || !errors.Is(err, ports.ErrCRMSearchFailed) || len(p.Calls()) != 0 {
		t.Fatalf("condition budget: %v %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := rank(ctx, nil, map[string]client.CRMClient{"1": {ID: "1"}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("rank cancellation: %v", err)
	}
	expired, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	if got, err := rank(expired, nil, nil); got != nil || !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errPages) {
		t.Fatalf("ranking deadline: %v, %v", got, err)
	}
}

func TestSearchDefaultPageBudget(t *testing.T) {
	for _, tc := range []struct {
		name string
		next *int
		want error
	}{
		{"last page on budget", nil, nil},
		{"continuation on budget", b24test.Ptr(20 * b24.DefaultPageSize), errPages},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replies := make([][]byte, 20)
			for i := range replies {
				next := b24test.Ptr((i + 1) * b24.DefaultPageSize)
				if i == len(replies)-1 {
					next = tc.next
				}
				replies[i] = listPage(next, map[string]any{"id": i + 1, "title": "Иванов"})
			}
			p := b24test.NewPortal(t).On(itemList, replies...)
			got, err := fakeRepo(p).Search(t.Context(), "Иванов", 50)
			if !errors.Is(err, tc.want) || errors.Is(err, ports.ErrCRMSearchIncomplete) != (tc.want == errPages) || len(got) != 20 || len(p.Calls()) != 20 {
				t.Fatalf("got %d records, %v, %d calls", len(got), err, len(p.Calls()))
			}
		})
	}
}

func TestSearchEmptyPartial(t *testing.T) {
	p := b24test.NewPortal(t).On(itemList, listPage(b24test.Ptr(50), map[string]any{"id": 1, "title": "Другой"}))
	repo := fakeRepo(p)
	repo.policy.maxPages = 1
	got, err := repo.Search(t.Context(), "Иванов", 50)
	if !errors.Is(err, ports.ErrCRMSearchIncomplete) || got == nil || len(got) != 0 || len(p.Calls()) != 1 {
		t.Fatalf("got %#v, %v, %d calls", got, err, len(p.Calls()))
	}
}

func TestHTTPSAndSafeErrors(t *testing.T) {
	marker := "PRIVATE_SYNTHETIC_RESPONSE"
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"success", 200, string(cardReply(42, "Иванов")), nil},
		{"quota", 503, string(b24test.ErrorBody("QUERY_LIMIT_EXCEEDED", marker)), ports.ErrCRMSourceUnavailable},
		{"operation time", 429, string(b24test.ErrorBody("OPERATION_TIME_LIMIT", marker)), ports.ErrCRMSourceUnavailable},
		{"denied", 403, string(b24test.ErrorBody("ACCESS_DENIED", marker)), ports.ErrCRMSourceUnavailable},
		{"not found", 404, marker, ports.ErrCRMSourceUnavailable},
		{"ambiguous", 200, string(b24test.ErrorBody("NOT_FOUND", marker)), ports.ErrCRMSourceUnavailable},
		{"invalid JSON", 200, marker, ports.ErrCRMSourceInvalidResponse},
		{"empty error", 200, `{"error":""}`, ports.ErrCRMSourceInvalidResponse},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()
			webhook := server.URL + "/rest/1/synthetic/"
			repo, err := newWebhookRepo(webhook, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			_, err = repo.GetByID(t.Context(), "42")
			if !errors.Is(err, tc.want) || calls.Load() != 1 {
				t.Fatalf("GET: %v, calls %d", err, calls.Load())
			}
			if err != nil && (strings.Contains(err.Error(), marker) || strings.Contains(err.Error(), webhook) || strings.Contains(err.Error(), "synthetic") || errors.Is(err, client.ErrCRMNotFound)) {
				t.Fatal("unsafe or ambiguous classification")
			}
		})
	}
	var forwarded atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { forwarded.Add(1) }))
	defer target.Close()
	redirect := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", target.URL)
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer redirect.Close()
	repo, err := newWebhookRepo(redirect.URL+"/rest/1/synthetic/", redirect.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetByID(t.Context(), "42"); !errors.Is(err, ports.ErrCRMSourceUnavailable) || forwarded.Load() != 0 {
		t.Fatalf("redirect: %v", err)
	}
}

func TestInFlightAndBetweenPageCancellation(t *testing.T) {
	for _, mode := range []string{"cancel", "deadline", "between"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			started := make(chan struct{})
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if mode == "between" {
					_, _ = w.Write(listPage(b24test.Ptr(50), map[string]any{"id": 42, "title": "Иванов"}))
					return
				}
				close(started)
				select {
				case <-r.Context().Done():
				case <-time.After(time.Second):
				}
			}))
			defer server.Close()
			hc := server.Client()
			var want error = context.Canceled
			switch mode {
			case "deadline":
				hc.Timeout = 40 * time.Millisecond
				want = ports.ErrCRMSourceUnavailable
			case "cancel":
				go func() { <-started; cancel() }()
			case "between":
				hc.Transport = cancelAfterRead{base: http.DefaultTransport, cancel: cancel}
			}
			r := NewWithClient(b24.NewClient(server.URL+"/rest/1/synthetic/", b24.WithHTTPClient(hc), b24.WithRetry(b24.RetryConfig{MaxAttempts: 1})))
			got, err := r.Search(ctx, "Иванов", 50)
			if !errors.Is(err, want) || got != nil || calls.Load() != 1 {
				t.Fatalf("cancellation: %v, %v, %d", got, err, calls.Load())
			}
		})
	}
}

type cancelAfterRead struct {
	base   http.RoundTripper
	cancel context.CancelFunc
}

func (tr cancelAfterRead) RoundTrip(req *http.Request) (*http.Response, error) {
	res, err := tr.base.RoundTrip(req)
	if err == nil {
		res.Body = cancelOnClose{res.Body, tr.cancel}
	}
	return res, err
}

type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c cancelOnClose) Close() error { err := c.ReadCloser.Close(); c.cancel(); return err }

func TestLoopbackProxy(t *testing.T) {
	requests := make(chan string, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests <- r.Method + " " + r.URL.Path
		switch r.URL.Path {
		case "/crm.item.get.json":
			_, _ = w.Write(cardReply(42, "Иванов"))
		case "/crm.item.list.json":
			_, _ = io.WriteString(w, "{\"result\":{\"items\":[]}}")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	repo, err := New(server.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetByID(t.Context(), "42"); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Search(t.Context(), "Иванов", 5); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 2 || <-requests != "POST /crm.item.get.json" || <-requests != "POST /crm.item.list.json" {
		t.Fatal("unexpected proxy calls")
	}
}

func TestLoopbackProxyRedirect(t *testing.T) {
	var forwarded atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/crm.item.get.json" {
			forwarded.Add(1)
			return
		}
		w.Header().Set("Location", "/synthetic-token")
		w.WriteHeader(http.StatusTemporaryRedirect)
		_, _ = io.WriteString(w, "synthetic-body")
	}))
	defer server.Close()
	repo, err := New(server.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	_, err = repo.GetByID(t.Context(), "42")
	if !errors.Is(err, ports.ErrCRMSourceUnavailable) || forwarded.Load() != 0 || strings.Contains(err.Error(), "synthetic") || strings.Contains(err.Error(), server.URL) {
		t.Fatalf("unexpected redirect result: %v", err)
	}
}

func TestWebhookRedirectDiagnostics(t *testing.T) {
	var logs strings.Builder
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })
	for _, tls := range []bool{false, true} {
		var followed atomic.Int32
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/redirect-marker" {
				followed.Add(1)
				return
			}
			w.Header().Set("Location", "/redirect-marker")
			w.WriteHeader(http.StatusTemporaryRedirect)
			_, _ = io.WriteString(w, "response-marker")
		}))
		path := "/"
		if tls {
			server.StartTLS()
			path = "/rest/1/token-marker/"
		} else {
			server.Start()
		}
		t.Cleanup(server.Close)
		endpoint := server.URL + path
		repo, err := newWebhookRepo(endpoint, server.Client())
		if err != nil {
			t.Fatal(err)
		}
		_, err = repo.GetByID(t.Context(), "42")
		if !errors.Is(err, ports.ErrCRMSourceUnavailable) || followed.Load() != 0 {
			t.Fatalf("unexpected redirect result: %v", err)
		}
		for _, marker := range []string{endpoint, "token-marker", "response-marker", "redirect-marker"} {
			if strings.Contains(err.Error(), marker) || strings.Contains(logs.String(), marker) {
				t.Fatal("redirect exposed details in diagnostics")
			}
		}
	}
}
