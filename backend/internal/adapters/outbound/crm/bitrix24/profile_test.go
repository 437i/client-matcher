package bitrix24

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	b24 "github.com/bitrix24/b24gosdk"
	"github.com/bitrix24/b24gosdk/b24test"
)

func TestSyntheticSearchProfile(t *testing.T) {
	const population = 25121
	rows := make([]map[string]any, 0, population)
	for i := 1; i <= population; i++ {
		rows = append(rows, map[string]any{"id": i, titleField: "Смирнов Борис", lastField: "Смирнов", firstField: "Борис", patronymicField: "Олегович"})
	}
	for i := range 575 {
		rows[i][nameFields[i%len(nameFields)]] = "Иванов"
	}
	for i := 575; i < 625; i++ {
		rows[i][nameFields[i%len(nameFields)]] = "Иванова"
	}
	for i, name := range []string{"Малинов", "Голубева", "Корнеев", "Березина"} {
		rows[population-1-i][titleField] = name
	}
	// The target is beyond the first 20 pages of cards sharing the first name.
	for i := 625; i < 1725; i++ {
		rows[i][firstField] = "Александр"
	}
	rows[population-5] = map[string]any{"id": population - 4, titleField: "", lastField: "Александр", firstField: "Зайцев", patronymicField: ""}
	rows[population-6] = map[string]any{"id": population - 5, titleField: "", lastField: "Белова", firstField: "Анна-Мария", patronymicField: ""}
	rows[population-7] = map[string]any{"id": population - 6, titleField: "Орлова Ирина", lastField: "Орлова", firstField: "Ирина", patronymicField: ""}
	rows[population-8] = maps.Clone(weakRow)
	rows[population-8]["id"] = population - 7
	rows[population-8][patronymicField] = ""
	rows[population-9] = maps.Clone(targetRow)
	rows[population-9]["id"] = population - 8
	rows[population-9][patronymicField] = ""
	normalized := make(map[string][]string, len(nameFields))
	for _, field := range nameFields {
		values := make([]string, len(rows))
		for i, row := range rows {
			values[i] = strings.ToLower(row[field].(string))
		}
		normalized[field] = values
	}
	var calls, matched, selectiveMatched atomic.Int32
	var serverTime atomic.Int64
	var matchesByTerm sync.Map
	portal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		defer func() { serverTime.Add(int64(time.Since(started))) }()
		calls.Add(1)
		var req struct {
			Start  int
			Filter map[string]map[string]json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		// Each OR group contributes a union. The top-level filter intersects the groups.
		if len(req.Filter) == 0 {
			http.Error(w, "empty filter", 400)
			return
		}
		var ids map[int]struct{}
		for _, group := range req.Filter {
			if string(group["logic"]) != `"OR"` {
				http.Error(w, "invalid group", 400)
				return
			}
			groupIDs := make(map[int]struct{})
			for key, raw := range group {
				if key == "logic" {
					continue
				}
				var leaf map[string]string
				if err := json.Unmarshal(raw, &leaf); err != nil || len(leaf) != 1 {
					http.Error(w, "invalid filter", 400)
					return
				}
				for field, word := range leaf {
					term := predicate{strings.TrimPrefix(field, "%"), word}
					// The fixture is immutable. Reuse matches across pages and samples.
					cached, ok := matchesByTerm.Load(term)
					if !ok {
						var matches []int
						for i, value := range normalized[term.field] {
							if strings.Contains(value, term.value) {
								matches = append(matches, i)
							}
						}
						cached, _ = matchesByTerm.LoadOrStore(term, matches)
					}
					for _, i := range cached.([]int) {
						groupIDs[i] = struct{}{}
					}
				}
			}
			if ids == nil {
				ids = groupIDs
			} else {
				maps.DeleteFunc(ids, func(id int, _ struct{}) bool {
					_, matches := groupIDs[id]
					return !matches
				})
			}
		}
		matches := make([]map[string]any, 0, len(ids))
		for _, i := range slices.Sorted(maps.Keys(ids)) {
			matches = append(matches, rows[i])
		}
		matched.Store(int32(len(matches)))
		if len(req.Filter) == 2 {
			selectiveMatched.Store(int32(len(matches)))
		}
		end := min(req.Start+b24.DefaultPageSize, len(matches))
		var next *int
		if end < len(matches) {
			next = &end
		}
		_, _ = w.Write(listPage(next, matches[req.Start:end]...))
	}))
	defer portal.Close()
	repo := NewWithClient(b24.NewClient(portal.URL+"/rest/1/synthetic/", b24.WithRetry(b24.RetryConfig{MaxAttempts: 1})))
	// This profile checks pagination and ranking under instrumentation. Deadline
	// behavior is covered by the cancellation tests with controlled responses.
	repo.policy.searchTimeout = time.Minute
	repo.policy.callTimeout = 15 * time.Second
	defaultBudget := repo.policy.maxPages
	records := make(map[string]client.CRMClient)
	remaining := defaultBudget
	if err := repo.collect(t.Context(), records, &remaining, predicates(client.TokenizeSourceQuery("Иванов"))); err != nil {
		t.Fatal(err)
	}
	if len(records) != 625 || calls.Load() != 13 || remaining != 7 {
		t.Fatalf("collected %d unique records in %d calls, %d pages remaining", len(records), calls.Load(), remaining)
	}
	var exactIDs []string
	for i := range 625 {
		id := fmt.Sprint(i + 1)
		if records[id].ID != id {
			t.Fatalf("missing record %s", id)
		}
		if rows[i][titleField] == "Иванов" {
			exactIDs = append(exactIDs, id)
		}
	}
	slices.Sort(exactIDs)
	wantTop := exactIDs[:50]

	profile := func(query string, want error, width, pageCalls int, wantTop []string) {
		t.Helper()
		var samples []time.Duration
		calls.Store(0)
		serverTime.Store(0)
		for range 20 {
			start := time.Now()
			got, err := repo.Search(t.Context(), query, ports.CRMSearchOptions{Limit: 50})
			samples = append(samples, time.Since(start))
			if !errors.Is(err, want) || errors.Is(err, ports.ErrCRMSearchIncomplete) != (want == errPages) || len(got) != len(wantTop) {
				t.Fatalf("profile %q: %d records, %v", query, len(got), err)
			}
			for i, record := range got {
				if record.ID != wantTop[i] {
					t.Fatalf("profile %q: rank %d has ID %s, want %s", query, i, record.ID, wantTop[i])
				}
			}
		}
		if matched.Load() != int32(width) || calls.Load() != int32(pageCalls*len(samples)) {
			t.Fatalf("width=%d calls=%d", matched.Load(), calls.Load())
		}
		slices.Sort(samples)
		t.Logf("%s: OR width=%d, pages/attempts=%d, p50=%v p95=%v, mean fake server=%v", query, width, pageCalls, samples[9], samples[18], time.Duration(serverTime.Load())/time.Duration(len(samples)))
	}
	repo.policy.maxPages = 12
	partialIDs := make([]string, 0, len(exactIDs))
	for _, id := range exactIDs {
		if len(id) < 3 || id <= "600" {
			partialIDs = append(partialIDs, id)
		}
	}
	profile("Иванов", errPages, 625, 12, partialIDs[:50])
	repo.policy.maxPages = defaultBudget
	profile("Иванов", nil, 625, 13, wantTop)
	for _, tc := range []struct {
		query string
		id    int
		width int32
	}{
		{"Александр Зайцев", population - 4, 1},
		{"Зайцев Александр", population - 4, 1},
		{"Белова Мария", population - 5, 1},
		{"Белова Анна-Мария", population - 5, 1},
	} {
		calls.Store(0)
		got, err := repo.Search(t.Context(), tc.query, ports.CRMSearchOptions{Limit: 50})
		if err != nil || len(got) != 1 || got[0].ID != fmt.Sprint(tc.id) || calls.Load() != 1 || matched.Load() != tc.width {
			t.Fatalf("%q: got %v, err %v, %d pages, %d portal matches", tc.query, got, err, calls.Load(), matched.Load())
		}
	}
	calls.Store(0)
	selectiveMatched.Store(0)
	got, err := repo.Search(t.Context(), weakQuery, ports.CRMSearchOptions{Limit: 50})
	if err != nil || calls.Load() != 2 || selectiveMatched.Load() != 1 || matched.Load() != 2 || len(got) != 2 ||
		got[0].ID != fmt.Sprint(population-7) || got[1].ID != fmt.Sprint(population-8) {
		t.Fatalf("weak profile: %v, %v, %d calls, %d selective matches, %d final matches", got, err, calls.Load(), selectiveMatched.Load(), matched.Load())
	}
	// Both name parts are present, but the three-word query has an extra patronymic.
	got, err = repo.Search(t.Context(), "Орлова Ирина Сергеевна", ports.CRMSearchOptions{Limit: 50})
	if err != nil || len(got) != 1 || got[0].ID != fmt.Sprint(population-6) {
		t.Fatalf("wide filter: %v, %v", got, err)
	}
	queries := []struct{ value, id string }{{"Малиновв", fmt.Sprint(population)}, {"Галубева", fmt.Sprint(population - 1)}, {"Карнеев", fmt.Sprint(population - 2)}, {"Берзеина", fmt.Sprint(population - 3)}}
	for _, expand := range []bool{false, true} {
		repo.policy.expandTypos = expand
		calls.Store(0)
		var samples []time.Duration
		recovered := 0
		for range 20 {
			for _, query := range queries {
				start := time.Now()
				found, err := repo.Search(t.Context(), query.value, ports.CRMSearchOptions{Limit: 50})
				samples = append(samples, time.Since(start))
				if err != nil {
					t.Fatal(err)
				}
				if slices.ContainsFunc(found, func(r client.CRMClient) bool { return r.ID == query.id }) {
					recovered++
				}
			}
		}
		slices.Sort(samples)
		wantCalls, wantRecovered := 80, 0
		if expand {
			wantCalls, wantRecovered = 160, 60
		}
		if calls.Load() != int32(wantCalls) || recovered != wantRecovered {
			t.Fatalf("expand=%t: %d calls, %d recovered", expand, calls.Load(), recovered)
		}
		t.Logf("typo expansion=%t: recovered=%d/%d, pages/attempts=%d, p50=%v p95=%v", expand, recovered, len(samples), calls.Load(), samples[39], samples[75])
	}
}

func TestExpansionSharedBudget(t *testing.T) {
	row := map[string]any{"id": 1, "title": "Малинов"}
	for _, tc := range []struct {
		name          string
		replies       [][]byte
		budget, calls int
		want          error
	}{
		{"deduplicate across filters", [][]byte{listPage(nil, map[string]any{"id": 1, "title": "Другой"}), listPage(nil, row, map[string]any{"id": 2, "title": "Малинов"})}, 2, 2, nil},
		{"exhaustion", [][]byte{listPage(nil), listPage(b24test.Ptr(50), row)}, 2, 2, errPages},
		{"no budget to expand", [][]byte{listPage(nil)}, 1, 1, nil},
		{"error", [][]byte{listPage(nil), b24test.ErrorBody("ACCESS_DENIED", "private")}, 2, 2, ports.ErrCRMSourceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := b24test.NewPortal(t).On(itemList, tc.replies...)
			repo := fakeRepo(p)
			repo.policy.expandTypos = true
			repo.policy.maxPages = tc.budget
			got, err := repo.Search(t.Context(), "Малиновв", ports.CRMSearchOptions{Limit: 50})
			if !errors.Is(err, tc.want) || len(p.Calls()) != tc.calls || errors.Is(err, ports.ErrCRMSearchIncomplete) != (tc.want != nil) || errors.Is(err, ports.ErrCRMSearchReadFailed) != (tc.name == "error") {
				t.Fatalf("expansion: %v, %v, %d calls", got, err, len(p.Calls()))
			}
			switch tc.name {
			case "deduplicate across filters":
				if len(got) != 1 || got[0].ID != "2" {
					t.Fatalf("got %v", got)
				}
			case "exhaustion":
				if len(got) != 1 || got[0].ID != "1" {
					t.Fatalf("got %v", got)
				}
			case "no budget to expand", "error":
				if got == nil || len(got) != 0 {
					t.Fatalf("got %v", got)
				}
			default:
				if got != nil {
					t.Fatalf("got %v", got)
				}
			}
		})
	}
}

func TestSelectiveReserveDefaultSharedPageBudget(t *testing.T) {
	for _, tc := range []struct {
		name string
		next *int
		want error
	}{
		{"last page on shared budget", nil, nil},
		{"continuation on shared budget", b24test.Ptr(b24.DefaultPageSize), errPages},
	} {
		t.Run(tc.name, func(t *testing.T) {
			replies := make([][]byte, 20)
			replies[0] = listPage(b24test.Ptr(b24.DefaultPageSize), map[string]any{"id": 2, "title": "Другой"})
			replies[1] = listPage(nil)
			for i := 2; i < 19; i++ {
				replies[i] = listPage(b24test.Ptr((i - 1) * b24.DefaultPageSize))
			}
			var next *int
			if tc.next != nil {
				next = b24test.Ptr(18 * b24.DefaultPageSize)
			}
			replies[19] = listPage(next, map[string]any{"id": 1, "title": "Иван Малинов"}, map[string]any{"id": 2, "title": "Иван Малинов"})
			p := b24test.NewPortal(t).On(itemList, replies...)
			repo := fakeRepo(p)
			repo.policy.expandTypos = true
			got, err := repo.Search(t.Context(), "Иван Малиновв", ports.CRMSearchOptions{Limit: 50})
			calls := p.CallsTo(itemList)
			if !errors.Is(err, tc.want) || errors.Is(err, ports.ErrCRMSearchIncomplete) != (tc.want == errPages) || len(got) != 1 || got[0].ID != "1" || len(calls) != 20 {
				t.Fatalf("reserve: %v, %v, %d calls", got, err, len(calls))
			}
			if calls[1].Params["start"] != float64(b24.DefaultPageSize) || calls[2].Params["start"] != nil || calls[19].Params["start"] != float64(17*b24.DefaultPageSize) {
				t.Fatal("expected two selective pages followed by 18 reserve pages")
			}
			ivan := wantGivenNameLeaves("иван", "ванечка", "ваня")
			wantWide := wantSearchFilter(append(ivan, wantNameLeaves("малиновв")...))
			for _, call := range calls[2:] {
				if !reflect.DeepEqual(call.Params["filter"], wantWide) {
					t.Fatalf("unexpected reserve filter: %v", call.Params["filter"])
				}
			}
		})
	}
}

func BenchmarkSyntheticLocalRanking(b *testing.B) {
	rows := make([]json.RawMessage, 625)
	for i := range rows {
		rows[i] = json.RawMessage(fmt.Sprintf(`{"id":%d,"title":"Иванов Иван Петрович","ufCrm7_1656048422":"2006-04-16T03:00:00+04:00"}`, i+1))
	}
	query := client.TokenizeSearchQuery("Иванов")
	b.ResetTimer()
	for range b.N {
		records := make(map[string]client.CRMClient, len(rows))
		for _, raw := range rows {
			record, err := decodeItem(raw)
			if err != nil {
				b.Fatal(err)
			}
			records[record.ID] = record
		}
		ranked, err := rank(b.Context(), query, records, nil)
		if err != nil || len(ranked) != len(rows) {
			b.Fatalf("ranking: %d %v", len(ranked), err)
		}
	}
}
