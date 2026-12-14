package client

import (
	"maps"
	"slices"
	"testing"
)

func TestLoadAliasData(t *testing.T) {
	const core = `{" МИХАИЛ ":["Миша","Мишенька"],"СОФЬЯ":["Соня"]}`
	const variants = `[[" София ","СОФЬЯ"],["София","Софья"]]`
	loaded, groups, err := loadAliasData(core, variants)
	if err != nil {
		t.Fatal(err)
	}
	aliases := buildSearchAliases(loaded, groups)
	want := map[string][]string{
		"михаил": {"миша", "мишенька"}, "миша": {"михаил"}, "мишенька": {"михаил"},
		"софья": {"соня", "софия"}, "софия": {"софья"}, "соня": {"софья"},
	}
	for word, forms := range want {
		if !slices.Equal(aliases[word], forms) {
			t.Errorf("%s: got %v, want %v", word, aliases[word], forms)
		}
	}
	if !maps.EqualFunc(aliases, buildSearchAliases(loaded, groups), slices.Equal[[]string]) {
		t.Fatal("alias forms are not deterministic")
	}
	for _, tc := range []struct{ name, core, variants string }{
		{"broken core", `{"Михаил":`, variants},
		{"broken variants", core, `[[`},
		{"wrong core shape", `[]`, variants},
		{"wrong variants shape", core, `{}`},
		{"empty core", `{}`, variants},
		{"empty variants", core, `[]`},
		{"empty alias list", `{"Михаил":null}`, variants},
		{"empty official name", `{" ":["Миша"]}`, variants},
		{"empty alias", `{"Михаил":[null]}`, variants},
		{"multiple words", `{"Михаил":["Миша-Петя"]}`, variants},
		{"self-reference", `{"Пётр":["ПЕТР"]}`, variants},
		{"duplicate key", `{"Михаил":["Миша"],"Михаил":["Мишенька"]}`, variants},
		{"duplicate normalized key", `{"Пётр":["Петя"],"ПЕТР":["Петенька"]}`, variants},
		{"duplicate alias", `{"Михаил":["Миша"," МИША "]}`, variants},
		{"single variant", core, `[["Софья"]]`},
		{"duplicate variant", core, `[["Софья"," СОФЬЯ "]]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if core, variants, err := loadAliasData(tc.core, tc.variants); err == nil || core != nil || variants != nil {
				t.Fatalf("got %v, %v, %v, want an error and no data", core, variants, err)
			}
		})
	}
}

func TestSearchRejectsIndirectAliases(t *testing.T) {
	for _, pair := range [][2]string{
		{"Олег", "Александр"}, {"Вадим", "Дмитрий"}, {"Тимофей", "Тимур"},
		{"Вероника", "Никита"}, {"Владислав", "Ярослав"}, {"Ксения", "Оксана"},
	} {
		query := TokenizeSearchQuery(pair[0])
		candidate := TokenizeCRMName(CRMClient{FirstName: pair[1]})
		if score := MatchNameTokens(query, candidate); score != 0 {
			t.Errorf("%s → %s: got %d, want 0", pair[0], pair[1], score)
		}
	}
}

func TestMatchTokenRejectsTwoAliasForms(t *testing.T) {
	for _, candidate := range []string{"слав", "слава", "вславе"} {
		q := SearchToken{Forms: []SearchForm{{Value: "слав", Kind: SearchFormAlias}}}
		c := SearchToken{Forms: []SearchForm{{Value: candidate, Kind: SearchFormAlias}}, IsGivenName: true}
		if got := matchToken(q, c); got != 0 {
			t.Errorf("alias pair слав/%s scored %d", candidate, got)
		}
	}
}

func TestSearchAliasesAreSeparateFromAssessment(t *testing.T) {
	if GivenNameAliases("миша", "михаил") || GivenNameAliases("михаил", "миша") {
		t.Fatal("assessment dictionary includes a search-only alias")
	}
	for _, crm := range []CRMClient{
		{LastName: "Петров", FirstName: "Михаил"},
		{SourceFullName: "Петров Михаил"},
	} {
		if got := MatchNameTokens(TokenizeSearchQuery("Миша Петров"), TokenizeCRMName(crm)); got != 1820 {
			t.Errorf("%s: got %d, want 1820", crm.FullName(), got)
		}
	}
	for _, crm := range []CRMClient{
		{LastName: "Михаил", FirstName: "Иван"},
		{LastName: "Петров", FirstName: "Иван", Patronymic: "Михаил"},
		{SourceFullName: "Михаил Иван"},
		{SourceFullName: "Петров Иван Михаил", Patronymic: "Михаил"},
	} {
		candidate := TokenizeCRMName(crm)
		got := MatchNameTokens(TokenizeSearchQuery("Миша Иван"), candidate)
		literal := MatchNameTokens(TokenizeName("Миша Иван"), candidate)
		if got != literal {
			t.Errorf("%s: got %d, literal score %d", crm.FullName(), got, literal)
		}
	}
}
