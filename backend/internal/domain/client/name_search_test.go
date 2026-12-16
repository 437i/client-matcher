package client

import (
	"reflect"
	"strings"
	"testing"
)

func TestTokenizeSourceQueryKeepsTokenAlignment(t *testing.T) {
	for _, input := range []string{"  Саша—СЕМЁНОВ,  ЁЛКИН 42 ", "ёлкин/пётр", "Семeнов Ёлкин", " — "} {
		t.Run(input, func(t *testing.T) {
			want := TokenizeSearchQuery(input)
			words := nameWords(foldNameCase(input))
			if len(want) != len(words) {
				t.Fatalf("%d search tokens for %d source words", len(want), len(words))
			}
			for i, word := range words {
				if want[i].Forms[0].Value != strings.ReplaceAll(word, "ё", "е") {
					t.Fatalf("token %d does not align with source word %q", i, word)
				}
				if strings.ContainsRune(word, 'ё') {
					want[i].Forms = append(want[i].Forms, SearchForm{Value: word, Kind: SearchFormPrimary})
				}
			}
			if got := TokenizeSourceQuery(input); !reflect.DeepEqual(got, want) {
				t.Fatalf("source tokens = %+v, want %+v", got, want)
			}
		})
	}
}

func tokenizedCandidate(value string) []SearchToken {
	// В тестах кандидат представлен в формате CRM: фамилия, имя, отчество.
	parts := strings.Fields(value)
	if len(parts) < 2 {
		return TokenizeName(value)
	}
	return TokenizeCRMName(CRMClient{
		LastName:   parts[0],
		FirstName:  parts[1],
		Patronymic: strings.Join(parts[2:], " "),
	})
}

func TestTokenizeNameNormalizesWordsAndHyphens(t *testing.T) {
	tokens := TokenizeName("  Магомед–Амин   ДЖАБРАИЛОВ ")
	if len(tokens) != 3 {
		t.Fatalf("got %d tokens, want 3", len(tokens))
	}
	if got := tokens[0].Forms[0].Value; got != "магомед" {
		t.Errorf("first token = %q, want магомед", got)
	}
	if got := tokens[1].Forms[0].Value; got != "амин" {
		t.Errorf("second token = %q, want амин", got)
	}
	if got := tokens[2].Forms[0].Value; got != "джабраилов" {
		t.Errorf("third token = %q, want джабраилов", got)
	}
}

func TestMatchNameTokens(t *testing.T) {
	tests := []struct {
		name      string
		query     string
		candidate string
		wantMatch bool
	}{
		{"any name part", "артем", "Семенов Артем Ильич", true},
		{"patronymic", "ильич", "Семенов Артем Ильич", true},
		{"order does not matter", "ильич артем", "Семенов Артем Ильич", true},
		{"hyphenated name split", "амин магомед", "Джабраилов Магомед-Амин Юсупович", true},
		{"yo and ye", "артем", "Семенов Артём Ильич", true},
		{"known diminutive", "даша", "Захарова Дарья Николаевна", true},
		{"known diminutive in reverse", "дарья", "Захарова Даша Николаевна", true},
		{"mixed alphabets", "соколов", "Coколов Даниил Игоревич", true},
		{"substring", "ванов", "Иванов Иван", true},
		{"one typo", "соколоФ", "Соколов Даниил Игоревич", true},
		{"one typo next to mixed script", "соколоФ", "Coколов Даниил Игоревич", true},
		{"short typo is not fuzzy", "иван", "иват", false},
		{"one query word cannot reuse candidate token", "иван иванов", "Иванова Мария", false},
		{"all query words required", "артем иванов", "Семенов Артем Ильич", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			score := MatchNameTokens(TokenizeSearchQuery(tc.query), tokenizedCandidate(tc.candidate))
			got := score > 0
			if got != tc.wantMatch {
				t.Fatalf("MatchNameTokens(%q, %q) score=%d, match=%v; want match=%v", tc.query, tc.candidate, score, got, tc.wantMatch)
			}
		})
	}
}

func TestMatchNameTokensCandidateCoverage(t *testing.T) {
	for _, tc := range []struct {
		name, query, candidate string
		want                   int
	}{
		{"missing patronymic", "Иван Петров Сидорович", "Петров Иван", 1333},
		{"full match", "Иван Петров Сидорович", "Петров Иван Сидорович", 3000},
		{"distinct query words required", "Иван Петров Сидорович", "Петров Петров", 0},
		{"one word candidate", "Иван Петров", "Петров", 0},
		{"query shorter than candidate", "Иван Петров", "Петров Иван Сидорович", 2000},
		{"aliases allowed for given name", "Ваня Сидорович", "Петров Иван", 0},
		{"given name alias with extra word", "Ваня Петров Сидорович", "Петров Иван", 1213},
		{"alias disallowed for surname", "Ваня Петров Сидорович", "Иван Петров", 0},
		{"query over limit", strings.Repeat("Петров ", 64), "Петров", 0},
		{"candidate over limit", "Петров", strings.Repeat("Петров ", 64), 0},
		{"query at limit", strings.Repeat("Петров ", 63), "Петров Петров", 63},
		{"query over limit with two-word candidate", strings.Repeat("Петров ", 64), "Петров Петров", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := MatchNameTokens(TokenizeSearchQuery(tc.query), tokenizedCandidate(tc.candidate)); got != tc.want {
				t.Errorf("score = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestNameSearchFormsDoNotTransliteratePureLatin(t *testing.T) {
	tokens := TokenizeName("sokolov")
	if len(tokens) != 1 {
		t.Fatalf("got %d tokens, want 1", len(tokens))
	}
	if len(tokens[0].Forms) != 1 {
		t.Fatalf("pure Latin token got %d forms, want only primary form", len(tokens[0].Forms))
	}
}

func TestAliasesApplyOnlyToGivenName(t *testing.T) {
	if score := MatchNameTokens(TokenizeSearchQuery("саша"), TokenizeCRMName(CRMClient{LastName: "Иванов", FirstName: "Александр"})); score == 0 {
		t.Fatal("given-name alias should match")
	}
	if score := MatchNameTokens(TokenizeSearchQuery("александр"), TokenizeCRMName(CRMClient{LastName: "Саша", FirstName: "Иван"})); score != 0 {
		t.Fatalf("alias must not be applied to surname, got score %d", score)
	}
	if score := MatchNameTokens(TokenizeSearchQuery("саша"), TokenizeCRMName(CRMClient{LastName: "Саша", FirstName: "Иван"})); score == 0 {
		t.Fatal("an exact surname match must remain searchable")
	}
}

func TestMixedScriptFoldingDoesNotGuessAmbiguousLetters(t *testing.T) {
	if score := MatchNameTokens(TokenizeSearchQuery("соколов"), TokenizeCRMName(CRMClient{LastName: "Coколов", FirstName: "Даниил"})); score == 0 {
		t.Fatal("C/o homoglyphs in mixed-script token should match")
	}
	if score := MatchNameTokens(TokenizeSearchQuery("высо"), TokenizeCRMName(CRMClient{LastName: "bысо", FirstName: "Иван"})); score != 0 {
		t.Fatalf("ambiguous b-to-в folding should not match, got score %d", score)
	}
}

func TestKnownGivenNameAliases(t *testing.T) {
	pairs := [][2]string{
		{"ваня", "иван"},
		{"саша", "александр"},
		{"саша", "александра"},
		{"соня", "софья"},
		{"даша", "дарья"},
		{"настя", "анастасия"},
		{"маша", "мария"},
		{"тима", "тимофей"},
		{"лиза", "елизавета"},
		{"даня", "даниил"},
		{"варя", "варвара"},
		{"лева", "лев"},
		{"петя", "петр"},
		{"миша", "михаил"},
		{"катя", "екатерина"},
		{"женя", "евгений"},
		{"женя", "евгения"},
		{"софья", "софия"},
		{"даниил", "данил"},
		{"наталья", "наталия"},
	}

	for _, pair := range pairs {
		t.Run(pair[0]+"_"+pair[1], func(t *testing.T) {
			query := TokenizeSearchQuery(pair[0])
			candidate := TokenizeCRMName(CRMClient{LastName: "Иванов", FirstName: pair[1]})
			if score := MatchNameTokens(query, candidate); score < 820 {
				t.Fatalf("query %q vs given name %q: score %d, want at least 820", pair[0], pair[1], score)
			}
		})
	}
}

func TestOfficialAlexanderNamesAreNotDirectAliases(t *testing.T) {
	for _, pair := range [][2]string{{"александр", "александра"}, {"александра", "александр"}} {
		t.Run(pair[0], func(t *testing.T) {
			if GivenNameAliases(pair[0], pair[1]) {
				t.Fatal("different official names are direct assessment aliases")
			}
			if containsNameAlias(pair[0], pair[1]) || containsNameAlias(pair[1], pair[0]) {
				t.Fatal("different official names are direct search aliases")
			}
			query := TokenizeSearchQuery(pair[0])
			for _, form := range query[0].Forms {
				if form.Value == pair[1] {
					t.Fatal("query contains the other official name")
				}
			}
			candidate := TokenizeCRMName(CRMClient{FirstName: pair[1]})
			if score := MatchNameTokens(query, candidate); score >= 820 || StrongMatchNameTokens(query, candidate) {
				t.Fatalf("different official names have a strong match: score %d", score)
			}
		})
	}
}

func containsNameAlias(name, alias string) bool {
	for _, candidate := range nameAliases[name] {
		if candidate == alias {
			return true
		}
	}
	for _, candidate := range searchAliases[name] {
		if candidate == alias {
			return true
		}
	}
	return false
}

func TestNameAliasGroupsDoNotJoinDifferentOfficialNames(t *testing.T) {
	for _, group := range nameAliasGroups {
		for _, pair := range [][2]string{{"георгий", "егор"}, {"даниил", "данил"}, {"савва", "савелий"}, {"наталия", "наталья"}, {"софия", "софья"}, {"александр", "александра"}} {
			contains := func(want string) bool {
				for _, name := range group {
					if NormalizeName(name) == want {
						return true
					}
				}
				return false
			}
			if contains(pair[0]) && contains(pair[1]) {
				t.Errorf("alias group %v joins distinct official names %q and %q", group, pair[0], pair[1])
			}
		}
	}
}

func TestAuthoritativeCRMSearchTokens(t *testing.T) {
	for _, tc := range []struct {
		title, last, first, patronymic, query string
		words                                 int
		matched                               bool
	}{
		{"  Иванов Александр  ", "Петров", "Александр", "", "Саша Иванов", 2, true},
		{"Иванов Александр", "Петров", "Александр", "", "Петров", 2, false},
		{"Иванов", "", "Иван", "", "Ваня", 1, false},
		{"Иванов Александр Александр", "", "Александр", "", "Саша Иванов", 3, false},
		{"Иванов Александр", "Александр", "Александр", "", "Саша Иванов", 2, false},
		{"Иванов Александр", "Иванов", "Саша", "", "Саша Иванов", 2, false},
		{"Иванов Александр", "Иванов", "Алекснадр", "", "Саша Иванов", 2, false},
		{"Иванов-Сидоров Александр", "Иванов Сидоров", "Александр", "", "Саша Сидоров Иванов", 3, true},
		{"  ", "Иванов", "", "", "Иванов", 1, true},
	} {
		crm := CRMClient{SourceFullName: tc.title, LastName: tc.last, FirstName: tc.first, Patronymic: tc.patronymic}
		wantName := tc.title
		if strings.TrimSpace(wantName) == "" {
			wantName = tc.last
		}
		if crm.FullName() != wantName {
			t.Fatalf("display name %q: %q", tc.title, crm.FullName())
		}
		tokens := TokenizeCRMName(crm)
		if len(tokens) != tc.words || (MatchNameTokens(TokenizeSearchQuery(tc.query), tokens) > 0) != tc.matched {
			t.Fatalf("%q searched as %q: %+v", tc.title, tc.query, tokens)
		}
	}
}

func TestTokenizeCRMNameInfersGivenNameFromTitle(t *testing.T) {
	for _, tc := range []struct {
		name, title, last, first, patronymic string
		givenIndex                           int
	}{
		{"three words", "Волков Александр Николаевич", "", "", "", 1},
		{"whitespace", "Волков  	 Александр", "", "	 ", "", 1},
		{"confirmed surname takes priority", "Николаевич Волков Александр", "Волков", "", "Николаевич", 2},
		{"confirmed surname at end", "Николаевич Александр Волков", "Волков", "", "", -1},
		{"nonempty UF first", "Волков Александр Николаевич", "", "Алексей", "", -1},
		{"hyphen", "Волков-Александр Николаевич", "Волков", "", "", -1},
		{"dot", "Волков.Александр Николаевич", "", "", "", -1},
		{"punctuation after confirmed surname", "Николаевич Волков.Александр", "Волков", "", "", -1},
		{"surname conflict", "Волков Пётр", " ПЕТР ", "", "", -1},
		{"patronymic conflict", "Волков Пётр", "Волков", "", " ПЕТР ", -1},
		{"one word", "Александр", "", "", "", -1},
		{"four words without confirmed surname", "Волков Александр Николаевич Младший", "", "", "", -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tokens := TokenizeCRMName(CRMClient{SourceFullName: tc.title, LastName: tc.last, FirstName: tc.first, Patronymic: tc.patronymic})
			if tc.givenIndex >= len(tokens) {
				t.Fatalf("missing token at index %d", tc.givenIndex)
			}
			for i, token := range tokens {
				if token.IsGivenName != (i == tc.givenIndex) {
					t.Errorf("token %d (%s): IsGivenName = %v, want %v", i, token.Forms[0].Value, token.IsGivenName, i == tc.givenIndex)
				}
			}
		})
	}
}

func TestCRMSearchRepresentations(t *testing.T) {
	conflict := CRMClient{SourceFullName: "Иванов Иван", LastName: "Петров", FirstName: "Пётр"}
	alias := conflict
	alias.FirstName = "Александр"
	for _, tc := range []struct {
		name, query string
		card        CRMClient
		scores      []int
		strong      bool
	}{
		{"UF exact", "Петров Пётр", conflict, []int{0, 2000}, true},
		{"UF surname", "Петров", conflict, []int{0, 1000}, true},
		{"title exact", "Иванов Иван", conflict, []int{2000, 0}, true},
		{"UF alias", "Саша Петров", alias, []int{0, 1820}, true},
		{"mixed sources", "Петров Иван", conflict, []int{0, 0}, false},
		{"title alone", "Ваня Иванов", CRMClient{SourceFullName: "Иванов Иван", FirstName: " "}, []int{1820}, true},
		{"structured alone", "Петров Пётр", CRMClient{LastName: "Петров", FirstName: "Пётр"}, []int{2000}, true},
		{"unstructured alone", "Петров", CRMClient{UnstructuredName: "Петров"}, []int{1000}, true},
		{"empty", "Петров", CRMClient{}, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query := TokenizeSearchQuery(tc.query)
			representations := CRMNameSearchRepresentations(tc.card)
			var scores []int
			wantScore := 0
			for _, tokens := range representations {
				scores = append(scores, MatchNameTokens(query, tokens))
			}
			for _, score := range tc.scores {
				wantScore = max(wantScore, score)
			}
			if !reflect.DeepEqual(scores, tc.scores) {
				t.Errorf("per-representation scores = %v, want %v", scores, tc.scores)
			}
			if got := MatchCRMNameTokens(query, representations); got != wantScore {
				t.Errorf("score = %d, want %d", got, wantScore)
			}
			if got := StrongMatchCRMName(query, representations); got != tc.strong {
				t.Errorf("strong = %v, want %v", got, tc.strong)
			}
		})
	}
}
