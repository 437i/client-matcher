package bitrix24

import (
	"reflect"
	"strconv"
	"testing"

	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/bitrix24/b24gosdk/b24test"
)

func TestExpandedAliasPredicates(t *testing.T) {
	for _, query := range []string{"Слава", "Алик", "Даня", "Саша"} {
		t.Run(query, func(t *testing.T) {
			tokens := client.TokenizeSourceQuery(query)
			conditions := predicates(tokens)
			repo := fakeRepo(b24test.NewPortal(t))
			if len(conditions) > repo.policy.maxConditions {
				t.Fatalf("%d predicates exceed %d", len(conditions), repo.policy.maxConditions)
			}
			seen := map[predicate]bool{}
			for _, p := range conditions {
				if seen[p] {
					t.Fatalf("duplicate predicate %+v", p)
				}
				seen[p] = true
				if p.value != tokens[0].Forms[0].Value && p.field != titleField && p.field != firstField {
					t.Fatalf("alias in field %s", p.field)
				}
			}
			for _, form := range tokens[0].Forms {
				for _, field := range []string{titleField, firstField} {
					if !seen[predicate{field, form.Value}] {
						t.Fatalf("missing %s/%s", field, form.Value)
					}
				}
			}
			t.Logf("%d predicates", len(conditions))
		})
	}
}

func TestExpandedAliasSelectiveFallback(t *testing.T) {
	for _, limit := range []int{50, 200} {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			p := b24test.NewPortal(t).On(itemList,
				listPage(nil, map[string]any{"id": 1, "title": "Петров Борис", firstField: "Михаил"}),
				listPage(nil, map[string]any{"id": 2, "title": "Петроов Михаил"}))
			got, err := fakeRepo(p).Search(t.Context(), "Миша Петров", limit)
			calls := p.CallsTo(itemList)
			if err != nil || len(got) != 1 || got[0].ID != "2" || len(calls) != 2 {
				t.Fatalf("fallback = %v, %v, calls %d", got, err, len(calls))
			}
			given := wantGivenNameLeaves("миша", "михаил")
			surname := wantNameLeaves("петров")
			if !reflect.DeepEqual(calls[0].Params["filter"], wantSearchFilter(given, surname)) ||
				!reflect.DeepEqual(calls[1].Params["filter"], wantSearchFilter(append(given, surname...))) {
				t.Fatal("expected a selective filter followed by a wide filter")
			}
		})
	}
}
