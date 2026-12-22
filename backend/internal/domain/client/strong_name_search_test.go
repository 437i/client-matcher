package client

import "testing"

func TestStrongMatchNameTokens(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		record      CRMClient
		score       int
		strong      bool
	}{
		{"exact and exact", "Семёнов Иван", CRMClient{SourceFullName: "Семенов Иван"}, 2000, true},
		{"hyphen separates exact word", "Белова Мария", CRMClient{SourceFullName: "Белова Анна-Мария"}, 2000, true},
		{"exact and alias", "Петров Миша", CRMClient{SourceFullName: "Петров Михаил"}, 1820, true},
		{"only one alias role", "Миша Ваня", CRMClient{SourceFullName: "Иван Михаил"}, 0, false},
		{"exact and homoglyph", "Петрoв Миша", CRMClient{SourceFullName: "Петров Миша"}, 1950, true},
		{"exact and prefix", "Петров Мих", CRMClient{SourceFullName: "Петров Михаил"}, 1700, false},
		{"exact and alias prefix", "Миша Петров", CRMClient{SourceFullName: "Петров Михаилов"}, 1620, false},
		{"exact and substring", "Петров Мария", CRMClient{SourceFullName: "Петров Аннамария"}, 1500, false},
		{"alias and fuzzy", "Миша Петров", CRMClient{SourceFullName: "Петроов Михаил"}, 1120, false},
		{"substring and fuzzy", "Петров Мария", CRMClient{SourceFullName: "Петроов Аннамария"}, 800, false},
		{"alias in surname", "Миша Иван", CRMClient{SourceFullName: "Михаил Иван"}, 0, false},
		{"alias in patronymic", "Миша Иван", CRMClient{SourceFullName: "Петров Иван Михаил"}, 0, false},
		{"single word cannot serve twice", "Миша Михаил", CRMClient{SourceFullName: "Михаил"}, 0, false},
		{"two edges compete for one word", "Миша Михаил", CRMClient{SourceFullName: "Петров Михаил"}, 0, false},
		{"alternative assignment", "Миша Михаил", CRMClient{SourceFullName: "Миша Михаил"}, 2000, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query, candidate := TokenizeSearchQuery(tc.query), TokenizeCRMName(tc.record)
			if got := MatchNameTokens(query, candidate); got != tc.score {
				t.Errorf("score = %d, want %d", got, tc.score)
			}
			if got := StrongMatchNameTokens(query, candidate); got != tc.strong {
				t.Errorf("strong = %t, want %t", got, tc.strong)
			}
		})
	}
}

func TestStrongTokenMatch(t *testing.T) {
	kinds := []SearchFormKind{SearchFormPrimary, SearchFormAlias, SearchFormHomoglyph}
	for _, queryKind := range kinds {
		for _, candidateKind := range kinds {
			for _, given := range []bool{false, true} {
				query := SearchToken{Forms: []SearchForm{{Value: "михаил", Kind: queryKind}}}
				candidate := SearchToken{Forms: []SearchForm{{Value: "михаил", Kind: candidateKind}}, IsGivenName: given}
				want := queryKind != SearchFormAlias || (given && candidateKind != SearchFormAlias)
				if got := StrongMatchNameTokens([]SearchToken{query}, []SearchToken{candidate}); got != want || (got && matchToken(query, candidate) <= 0) {
					t.Errorf("query kind %v, candidate kind %v, given name %t: strong = %t, want %t, score = %d", queryKind, candidateKind, given, got, want, matchToken(query, candidate))
				}
			}
		}
	}
}

func TestStrongMatchNameTokensBounds(t *testing.T) {
	tokens := make([]SearchToken, 64)
	for i := range tokens {
		tokens[i] = SearchToken{Forms: []SearchForm{{Value: "иван"}}}
	}
	for _, tc := range []struct {
		query, candidate int
		want             bool
	}{
		{0, 0, false}, {0, 1, false}, {1, 0, false}, {2, 1, false}, {63, 63, true}, {64, 63, false}, {63, 64, false}, {64, 64, false},
	} {
		if got := StrongMatchNameTokens(tokens[:tc.query], tokens[:tc.candidate]); got != tc.want {
			t.Errorf("lengths %d, %d: strong = %t, want %t", tc.query, tc.candidate, got, tc.want)
		}
	}
}
