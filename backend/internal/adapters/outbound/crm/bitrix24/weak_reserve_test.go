package bitrix24

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	b24 "github.com/bitrix24/b24gosdk"
	"github.com/bitrix24/b24gosdk/b24test"
)

const weakQuery = "Миша Петров"

var weakRow = map[string]any{"id": 1, titleField: "Петров Михаилов", testLastUF: "Петров", testFirstUF: "Михаилов"}
var targetRow = map[string]any{"id": 2, titleField: "Петроов Михаил", testLastUF: "Петроов", testFirstUF: "Михаил"}

type weakSearchRequest struct {
	Start  int
	Filter map[string]map[string]json.RawMessage
}

func weakSearchRepo(t *testing.T, reply func(*http.Request, weakSearchRequest) ([]byte, error)) *Repo {
	t.Helper()
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		defer req.Body.Close()
		var params weakSearchRequest
		if err := json.NewDecoder(req.Body).Decode(&params); err != nil {
			return nil, err
		}
		body, err := reply(req, params)
		if err != nil {
			return nil, err
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(body))}, nil
	})
	return NewWithClient(b24.NewClient("https://example.invalid/rest/1/synthetic/",
		b24.WithHTTPClient(&http.Client{Transport: transport}), b24.WithRetry(b24.RetryConfig{MaxAttempts: 1})))
}

func TestSearchWeakRankReserve(t *testing.T) {
	for _, limit := range []int{50, 200} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			duplicate := map[string]any{"id": 1, titleField: "Петров Миша", testFirstUF: "Миша"}
			var groups []int
			repo := weakSearchRepo(t, func(_ *http.Request, params weakSearchRequest) ([]byte, error) {
				groups = append(groups, len(params.Filter))
				if len(groups) == 1 {
					return listPage(nil, weakRow), nil
				}
				return listPage(nil, duplicate, targetRow), nil
			})
			got, err := repo.Search(t.Context(), weakQuery, ports.CRMSearchOptions{Limit: limit})
			if err != nil || len(got) != 2 {
				t.Fatalf("search = %v, %v, request groups = %v", got, err, groups)
			}
			if !slices.Equal(groups, []int{2, 1}) {
				t.Fatalf("expected selective then wide, got groups %v", groups)
			}
			query := client.TokenizeSearchQuery(weakQuery)
			var scores []int
			for _, record := range got {
				scores = append(scores, client.MatchNameTokens(query, client.TokenizeCRMName(record)))
			}
			if got[0].ID != "1" || got[0].SourceFullName != "Петров Михаилов" || got[1].ID != "2" || !slices.Equal(scores, []int{1620, 1120}) {
				t.Fatalf("ranked records = %v, scores = %v", got, scores)
			}
		})
	}
}

func TestSearchStrongRankCriterion(t *testing.T) {
	row := func(last, first, patronymic string) map[string]any {
		return map[string]any{"id": 1, titleField: strings.TrimSpace(strings.Join([]string{last, first, patronymic}, " "))}
	}
	mixedStrong := row("Миша", "Иван", "")
	mixedStrong["id"] = 2
	for _, tc := range []struct {
		name, query string
		rows        []map[string]any
		wantIDs     []string
		reserve     bool
	}{
		{"exact", weakQuery, []map[string]any{row("Петров", "Миша", "")}, []string{"1"}, false},
		{"alias", weakQuery, []map[string]any{row("Петров", "Михаил", "")}, []string{"1"}, false},
		{"homoglyph", "Петрoв Миша", []map[string]any{row("Петров", "Миша", "")}, []string{"1"}, false},
		{"prefix", "Петров Мих", []map[string]any{row("Петров", "Михаил", "")}, []string{"1"}, true},
		{"alias prefix", weakQuery, []map[string]any{weakRow}, []string{"1"}, true},
		{"substring and fuzzy", "Петров Мария", []map[string]any{row("Петроов", "Аннамария", "")}, []string{"1"}, true},
		{"strong candidate skips reserve", "Миша Ваня", []map[string]any{row("Миша", "Ваняев", ""), mixedStrong}, []string{"2", "1"}, false},
		{"one word for two", "Миша Михаил", []map[string]any{row("", "Михаил", "")}, nil, true},
		{"alias in surname", "Миша Иван", []map[string]any{row("Михаил", "Иван", "")}, nil, true},
		{"alias in patronymic", "Миша Иван", []map[string]any{row("Иван", "Иванов", "Михаил")}, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var groups []int
			repo := weakSearchRepo(t, func(_ *http.Request, params weakSearchRequest) ([]byte, error) {
				groups = append(groups, len(params.Filter))
				if len(groups) == 1 {
					return listPage(nil, tc.rows...), nil
				}
				return listPage(nil), nil
			})
			got, err := repo.Search(t.Context(), tc.query, ports.CRMSearchOptions{Limit: 50})
			var ids []string
			for _, record := range got {
				ids = append(ids, record.ID)
			}
			wantGroups := []int{2}
			if tc.reserve {
				wantGroups = append(wantGroups, 1)
			}
			if err != nil || !slices.Equal(ids, tc.wantIDs) || !slices.Equal(groups, wantGroups) {
				t.Fatalf("search = %v, %v, groups = %v, want IDs %v, groups %v", got, err, groups, tc.wantIDs, wantGroups)
			}
		})
	}
}

func TestSearchWeakRankReserveSharedBudget(t *testing.T) {
	for _, continued := range []bool{false, true} {
		t.Run(fmt.Sprintf("continued=%t", continued), func(t *testing.T) {
			calls := 0
			repo := weakSearchRepo(t, func(_ *http.Request, params weakSearchRequest) ([]byte, error) {
				calls++
				if calls <= 2 {
					if len(params.Filter) != 2 || params.Start != (calls-1)*50 {
						t.Fatalf("selective call %d: %+v", calls, params)
					}
					if calls == 1 {
						return listPage(b24test.Ptr(50), weakRow), nil
					}
					return listPage(nil), nil
				}
				if len(params.Filter) != 1 || params.Start != (calls-3)*50 {
					t.Fatalf("reserve call %d: %+v", calls, params)
				}
				var next *int
				if calls < 20 || continued {
					next = b24test.Ptr(params.Start + 50)
				}
				return listPage(next, targetRow), nil
			})
			got, err := repo.Search(t.Context(), weakQuery, ports.CRMSearchOptions{Limit: 200})
			var want error
			if continued {
				want = ports.ErrCRMSearchIncomplete
			}
			if calls != 20 || !errors.Is(err, want) || (continued && !errors.Is(err, errPages)) || len(got) != 2 || got[0].ID != "1" || got[1].ID != "2" {
				t.Fatalf("search = %v, %v, %d calls, want %v", got, err, calls, want)
			}
		})
	}
}

func TestSearchWeakRankReserveErrors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		want  error
		cause error
	}{
		{"source", ports.ErrCRMSourceUnavailable, nil},
		{"transport", ports.ErrCRMSourceUnavailable, nil},
		{"call timeout", ports.ErrCRMSourceUnavailable, context.DeadlineExceeded},
		{"canceled", context.Canceled, nil},
		{"search deadline", ports.ErrCRMSearchFailed, context.DeadlineExceeded},
	} {
		for _, failPage := range []int{1, 2} {
			for _, limit := range []int{50, 200} {
				t.Run(fmt.Sprintf("%s/page=%d/limit=%d", tc.name, failPage, limit), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						ctx, cancel := context.WithCancel(t.Context())
						defer cancel()
						calls := 0
						repo := weakSearchRepo(t, func(req *http.Request, params weakSearchRequest) ([]byte, error) {
							calls++
							if calls == 1 {
								if len(params.Filter) != 2 {
									t.Fatalf("expected selective filter: %+v", params)
								}
								return listPage(nil, weakRow), nil
							}
							if len(params.Filter) != 1 {
								t.Fatalf("expected wide filter: %+v", params)
							}
							if calls <= failPage {
								return listPage(b24test.Ptr(50), targetRow), nil
							}
							switch tc.name {
							case "source":
								return b24test.ErrorBody("ACCESS_DENIED", "synthetic"), nil
							case "transport":
								return nil, errors.New("synthetic transport failure")
							case "canceled":
								cancel()
							}
							<-req.Context().Done()
							return nil, req.Context().Err()
						})
						if tc.name == "search deadline" {
							repo.policy.callTimeout = 2 * repo.policy.searchTimeout
						}
						started := time.Now()
						got, err := repo.Search(ctx, weakQuery, ports.CRMSearchOptions{Limit: limit})
						partial := tc.name != "canceled"
						if (got != nil) != partial || partial && len(got) != failPage || !errors.Is(err, tc.want) || (tc.cause != nil && !errors.Is(err, tc.cause)) || errors.Is(err, ports.ErrCRMSearchIncomplete) != partial || errors.Is(err, ports.ErrCRMSearchReadFailed) != partial || calls != failPage+1 {
							t.Fatalf("search = %v, %v, %d calls, want %v / %v", got, err, calls, tc.want, tc.cause)
						}
						if tc.name == "call timeout" && time.Since(started) != repo.policy.callTimeout {
							t.Fatalf("call elapsed %v", time.Since(started))
						}
						if tc.name == "search deadline" && time.Since(started) != repo.policy.searchTimeout {
							t.Fatalf("search elapsed %v", time.Since(started))
						}
					})
				})
			}
		}
	}
}

func TestSearchWeakRankAfterFallback(t *testing.T) {
	var groups []int
	repo := weakSearchRepo(t, func(_ *http.Request, params weakSearchRequest) ([]byte, error) {
		groups = append(groups, len(params.Filter))
		if len(groups) == 1 {
			return b24test.ErrorBody("INVALID_FILTER", "synthetic"), nil
		}
		return listPage(nil, weakRow), nil
	})
	got, err := repo.Search(t.Context(), weakQuery, ports.CRMSearchOptions{Limit: 50})
	if err != nil || len(got) != 1 || got[0].ID != "1" || !slices.Equal(groups, []int{2, 1}) {
		t.Fatalf("search = %v, %v, groups = %v", got, err, groups)
	}
}

func TestSearchWeakRankReserveSafeLog(t *testing.T) {
	var logs bytes.Buffer
	previous := slog.Default()
	previousOutput, previousFlags := log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() {
		slog.SetDefault(previous)
		log.SetOutput(previousOutput)
		log.SetFlags(previousFlags)
	})
	calls := 0
	repo := weakSearchRepo(t, func(_ *http.Request, _ weakSearchRequest) ([]byte, error) {
		calls++
		if calls == 1 {
			return listPage(nil, weakRow), nil
		}
		return b24test.ErrorBody("ACCESS_DENIED", "synthetic-response-body"), nil
	})
	if got, err := repo.Search(t.Context(), weakQuery, ports.CRMSearchOptions{Limit: 50}); len(got) != 1 || got[0].ID != "1" || !errors.Is(err, ports.ErrCRMSearchReadFailed) || !errors.Is(err, ports.ErrCRMSourceUnavailable) || calls != 2 {
		t.Fatalf("search = %v, %v, %d calls", got, err, calls)
	}
	record := searchLogRecords(t, logs.Bytes(), "WARN")[0]
	if len(record) != 4 || record["time"] == nil || record["level"] != "WARN" || record["msg"] != "bitrix24: selective search weak rank reserve" || record["category"] != "other" {
		t.Fatalf("unexpected warning: %v", record)
	}
}

func TestSearchIgnoresConflictingUFAndUsesWideReserve(t *testing.T) {
	row := map[string]any{"id": 1, titleField: "Иванов Иван", testLastUF: "Петров", testFirstUF: "Пётр"}
	var groups []int
	repo := weakSearchRepo(t, func(_ *http.Request, params weakSearchRequest) ([]byte, error) {
		groups = append(groups, len(params.Filter))
		if len(params.Filter) == 2 {
			for i, word := range []string{"петров", "пётр"} {
				field := titleField
				found := false
				for _, condition := range params.Filter[strconv.Itoa(i)] {
					var leaf map[string]string
					if json.Unmarshal(condition, &leaf) == nil && leaf["%"+field] == word {
						found = true
					}
				}
				if !found {
					t.Errorf("selective filter missing %s in %s", word, field)
				}
			}
		}
		return listPage(nil, row), nil
	})
	got, err := repo.Search(t.Context(), "Петров Пётр", ports.CRMSearchOptions{Limit: 50})
	if err != nil || len(got) != 0 || !slices.Equal(groups, []int{2, 1}) {
		t.Fatalf("search = %v, %v, filter groups = %v, want no matches, with selective and reserve calls", got, err, groups)
	}
}
