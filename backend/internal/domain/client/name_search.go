package client

import (
	"strings"
	"unicode"
)

// SearchFormKind показывает, откуда получилась поисковая форма токена.
type SearchFormKind uint8

const (
	SearchFormPrimary SearchFormKind = iota
	SearchFormAlias
	SearchFormHomoglyph
)

// SearchForm — одна форма написания слова. Forms нужны только для поиска:
// в ответ API всегда возвращается исходное ФИО из источника.
type SearchForm struct {
	Value string
	Kind  SearchFormKind
}

// SearchToken представляет одно слово ФИО и допустимые формы его написания.
type SearchToken struct {
	Forms       []SearchForm
	IsGivenName bool // true только для слова с ролью имени в записи кандидата
}

// nameAliasGroups содержит только распространённые варианты имён, которые
// встречаются в тестовых данных проекта. Это словарь поиска, а не доказательство
// того, что два человека — один и тот же человек.
var nameAliasGroups = [][]string{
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
	{"лёва", "лев"},
	{"петя", "пётр"},
}

var nameAliases = buildNameAliases()
var searchAliases = mustBuildSearchAliases()

func buildNameAliases() map[string][]string {
	aliases := make(map[string][]string)
	for _, group := range nameAliasGroups {
		normalized := make([]string, 0, len(group))
		for _, value := range group {
			value = NormalizeName(value)
			if value != "" {
				normalized = append(normalized, value)
			}
		}
		for _, value := range normalized {
			for _, alias := range normalized {
				if alias != value {
					aliases[value] = append(aliases[value], alias)
				}
			}
		}
	}
	return aliases
}

// TokenizeName разбивает строку на поисковые токены и строит формы для
// смешения латиницы с кириллицей. Варианты имён добавляются отдельно, потому
// что они применимы к имени, но не к фамилии и отчеству.
func TokenizeName(value string) []SearchToken {
	return tokenizeName(value, false, false)
}

// TokenizeSearchQuery расширяет каждое слово поискового запроса известными
// вариантами имён: пользователь может ввести «Саша», а в CRM хранится «Александр».
func TokenizeSearchQuery(value string) []SearchToken {
	return tokenizeName(value, true, false)
}

// TokenizeSourceQuery adds the input spellings with ё for server-side selection.
func TokenizeSourceQuery(value string) []SearchToken {
	tokens := TokenizeSearchQuery(value)
	words := nameWords(foldNameCase(value))
	// Оба прохода используют nameWords: нормализация меняет написание,
	// сохраняя границы слов. Для серверного фильтра токены должны
	// соответствовать исходным словам по индексам.
	if len(tokens) != len(words) {
		return nil
	}
	for i, word := range words {
		if strings.ContainsRune(word, 'ё') {
			tokens[i].Forms = append(tokens[i].Forms, SearchForm{Value: word, Kind: SearchFormPrimary})
		}
	}
	return tokens
}

// TokenizeCRMName строит поисковое представление структурированного ФИО.
// Словарь кратких имён применяется только к слову с ролью имени.
// Исходные поля CRM при этом не изменяются.
func TokenizeCRMName(value CRMClient) []SearchToken {
	if strings.TrimSpace(value.SourceFullName) != "" {
		tokens := TokenizeName(value.SourceFullName)
		words := TitleWords(value.SourceFullName)
		last, first, patronymic := ConfirmedTitleRoles(words, value)
		if !first.Present() && strings.TrimSpace(value.FirstName) == "" {
			first = inferredTitleFirstName(words, value, last, patronymic)
		}
		for i := first.Start; i < min(first.End, len(tokens)); i++ {
			tokens[i].IsGivenName = true
			for _, alias := range searchAliases[tokens[i].Forms[0].Value] {
				tokens[i].Forms = append(tokens[i].Forms, SearchForm{Value: alias, Kind: SearchFormAlias})
			}
		}
		return tokens
	}
	if value.UnstructuredName != "" {
		return TokenizeName(value.UnstructuredName)
	}
	tokens := make([]SearchToken, 0, 5)
	tokens = append(tokens, tokenizeName(value.LastName, false, false)...)
	tokens = append(tokens, tokenizeName(value.FirstName, true, true)...)
	tokens = append(tokens, tokenizeName(value.Patronymic, false, false)...)
	return tokens
}

// CRMNameSearchRepresentations строит независимые представления для поиска карточки.
func CRMNameSearchRepresentations(card CRMClient) [][]SearchToken {
	var representations [][]SearchToken
	if tokens := TokenizeCRMName(card); len(tokens) > 0 {
		representations = append(representations, tokens)
	}
	if strings.TrimSpace(card.SourceFullName) != "" {
		uf := tokenizeName(card.LastName, false, false)
		uf = append(uf, tokenizeName(card.FirstName, true, true)...)
		uf = append(uf, tokenizeName(card.Patronymic, false, false)...)
		if len(uf) > 0 {
			representations = append(representations, uf)
		}
	}
	return representations
}

// MatchCRMNameTokens возвращает лучшую оценку по одному представлению.
func MatchCRMNameTokens(query []SearchToken, representations [][]SearchToken) int {
	best := 0
	for _, tokens := range representations {
		best = max(best, MatchNameTokens(query, tokens))
	}
	return best
}

// StrongMatchCRMName проверяет сильное совпадение по одному представлению.
func StrongMatchCRMName(query []SearchToken, representations [][]SearchToken) bool {
	for _, tokens := range representations {
		if StrongMatchNameTokens(query, tokens) {
			return true
		}
	}
	return false
}

func inferredTitleFirstName(words []NameWord, value CRMClient, last, patronymic NameSpan) NameSpan {
	index := 1
	if last.Present() {
		index = last.End
	} else if len(words) > 3 {
		return NameSpan{}
	}
	if index >= len(words) || patronymic.Contains(index) {
		return NameSpan{}
	}

	raw := value.SourceFullName
	if strings.TrimSpace(raw[words[0].End:words[1].Start]) != "" ||
		strings.TrimSpace(raw[words[index-1].End:words[index].Start]) != "" {
		return NameSpan{}
	}
	word := words[index].Primary
	if word == NormalizeName(value.LastName) || word == NormalizeName(value.Patronymic) {
		return NameSpan{}
	}
	return NameSpan{Start: index, End: index + 1}
}

func tokenizeName(value string, addAliases, isGivenName bool) []SearchToken {
	words := nameWords(NormalizeName(value))
	tokens := make([]SearchToken, 0, len(words))
	for _, word := range words {
		forms := []SearchForm{{Value: word, Kind: SearchFormPrimary}}
		if folded, ok := foldMixedCyrillicLatin(word); ok && folded != word {
			forms = append(forms, SearchForm{Value: folded, Kind: SearchFormHomoglyph})
		}
		if addAliases {
			for _, alias := range searchAliases[word] {
				forms = append(forms, SearchForm{Value: alias, Kind: SearchFormAlias})
			}
		}
		tokens = append(tokens, SearchToken{Forms: forms, IsGivenName: isGivenName})
	}
	return tokens
}

func nameWords(normalized string) []string {
	words := make([]string, 0, 4)
	var current strings.Builder

	flush := func() {
		if current.Len() == 0 {
			return
		}
		words = append(words, current.String())
		current.Reset()
	}

	for _, r := range normalized {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			current.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()

	return words
}

// MatchNameTokens возвращает оценку совпадения или 0, если запрос не подходит.
// Каждое слово короткой стороны должно соответствовать отдельному слову
// другой стороны. Если запрос длиннее ФИО, требуется минимум два слова в ФИО,
// а оценка уменьшается пропорционально доле сопоставленных слов запроса.
// Чем выше оценка, тем точнее совпадение.
func MatchNameTokens(query, candidate []SearchToken) int {
	if len(query) == 0 || len(candidate) == 0 || len(query) > 63 || len(candidate) > 63 {
		return 0
	}

	if len(query) > len(candidate) {
		if len(candidate) < 2 {
			return 0
		}
		scores := make([][]int, len(candidate))
		for i := range candidate {
			scores[i] = make([]int, len(query))
			for j := range query {
				scores[i][j] = matchToken(query[j], candidate[i])
			}
		}
		return maxAssignmentScore(scores) * len(candidate) / len(query)
	}

	n, m := len(query), len(candidate)
	scores := make([][]int, n)
	for i := range query {
		scores[i] = make([]int, m)
		for j := range candidate {
			scores[i][j] = matchToken(query[i], candidate[j])
		}
	}
	return maxAssignmentScore(scores)
}

// StrongMatchNameTokens проверяет, можно ли сопоставить каждое слово запроса
// отдельному слову карточки по точной форме, допустимому алиасу или гомоглифу.
func StrongMatchNameTokens(query, candidate []SearchToken) bool {
	if len(query) == 0 || len(query) > len(candidate) || len(candidate) > 63 {
		return false
	}

	scores := make([][]int, len(query))
	for i, q := range query {
		scores[i] = make([]int, len(candidate))
		for j, c := range candidate {
			if strongTokenMatch(q, c) {
				scores[i][j] = 1
			}
		}
	}
	return maxAssignmentScore(scores) == len(query)
}

func strongTokenMatch(query, candidate SearchToken) bool {
	for _, q := range query.Forms {
		if q.Kind == SearchFormAlias && !candidate.IsGivenName {
			continue
		}
		for _, c := range candidate.Forms {
			if q.Kind == SearchFormAlias && c.Kind == SearchFormAlias {
				continue
			}
			if q.Value == c.Value {
				return true
			}
		}
	}
	return false
}

func maxAssignmentScore(scores [][]int) int {
	n, m := len(scores), len(scores[0])
	// Прямоугольный алгоритм Венгера минимизирует отрицательные оценки.
	// Нулевые рёбра исключены: если увеличивающего пути нет, полного назначения нет.
	// Индекс 0 — фиктивный столбец для начала увеличивающего пути.
	// Назначение занимает O(n²m) времени и O(nm) памяти вместе с scores.
	rowPotential := make([]int, n+1)
	columnPotential := make([]int, m+1)
	assignedRow := make([]int, m+1)
	previousColumn := make([]int, m+1)
	const infinity = int(^uint(0)>>1) / 4
	for row := 1; row <= n; row++ {
		assignedRow[0] = row
		column := 0
		minimum := make([]int, m+1)
		visited := make([]bool, m+1)
		for j := 1; j <= m; j++ {
			minimum[j] = infinity
		}
		for {
			visited[column] = true
			currentRow := assignedRow[column]
			delta, nextColumn := infinity, 0
			for j := 1; j <= m; j++ {
				if visited[j] {
					continue
				}
				if score := scores[currentRow-1][j-1]; score > 0 {
					reducedCost := -score - rowPotential[currentRow] - columnPotential[j]
					if reducedCost < minimum[j] {
						minimum[j] = reducedCost
						previousColumn[j] = column
					}
				}
				// Минимум мог прийти от другой строки текущего чередующегося дерева.
				if minimum[j] < delta {
					delta, nextColumn = minimum[j], j
				}
			}
			if nextColumn == 0 {
				return 0
			}
			for j := 0; j <= m; j++ {
				if visited[j] {
					rowPotential[assignedRow[j]] += delta
					columnPotential[j] -= delta
				} else if minimum[j] != infinity {
					minimum[j] -= delta
				}
			}
			column = nextColumn
			if assignedRow[column] == 0 {
				break
			}
		}
		for column != 0 {
			previous := previousColumn[column]
			assignedRow[column] = assignedRow[previous]
			column = previous
		}
	}
	total := 0
	for column := 1; column <= m; column++ {
		if row := assignedRow[column]; row != 0 {
			total += scores[row-1][column-1]
		}
	}
	return total
}

func matchToken(query, candidate SearchToken) int {
	best := 0
	for _, q := range query.Forms {
		// Краткие формы имён разрешены только для компонента FirstName.
		// Иначе, например, запрос «Александр» мог бы находить фамилию «Саша».
		if q.Kind == SearchFormAlias && !candidate.IsGivenName {
			continue
		}
		for _, c := range candidate.Forms {
			if q.Kind == SearchFormAlias && c.Kind == SearchFormAlias {
				continue
			}
			if q.Value == c.Value {
				score := 1000
				switch {
				case q.Kind == SearchFormAlias || c.Kind == SearchFormAlias:
					score = 820
				case q.Kind == SearchFormHomoglyph || c.Kind == SearchFormHomoglyph:
					score = 950
				}
				if score > best {
					best = score
				}
				continue
			}

			if runeCount(q.Value) >= 2 && strings.HasPrefix(c.Value, q.Value) {
				score := 700
				if q.Kind == SearchFormAlias || c.Kind == SearchFormAlias {
					score = 620
				} else if q.Kind == SearchFormHomoglyph || c.Kind == SearchFormHomoglyph {
					score = 680
				}
				if score > best {
					best = score
				}
			}

			if runeCount(q.Value) >= 3 && strings.Contains(c.Value, q.Value) {
				score := 500
				if q.Kind == SearchFormAlias || c.Kind == SearchFormAlias {
					score = 450
				} else if q.Kind == SearchFormHomoglyph || c.Kind == SearchFormHomoglyph {
					score = 480
				}
				if score > best {
					best = score
				}
			}
		}
	}

	// Нечёткое сравнение ограничено одной опечаткой и длинными словами.
	// Проверяем также альтернативные формы смешанной кириллицы/латиницы,
	// иначе опечатка рядом с подменённым символом не будет найдена.
	// Варианты имён для fuzzy matching не используются.
	if best < 300 {
		for _, q := range query.Forms {
			if q.Kind == SearchFormAlias || runeCount(q.Value) < 5 {
				continue
			}
			for _, c := range candidate.Forms {
				if c.Kind == SearchFormAlias || runeCount(c.Value) < 5 {
					continue
				}
				if oneEditApart(q.Value, c.Value) {
					best = 300
					break
				}
			}
			if best == 300 {
				break
			}
		}
	}

	return best
}

func runeCount(value string) int {
	return len([]rune(value))
}

// oneEditApart допускает одну замену, вставку, удаление или перестановку
// соседних символов (частую опечатку при ручном вводе).
func oneEditApart(a, b string) bool {
	left, right := []rune(a), []rune(b)
	if abs(len(left)-len(right)) > 1 {
		return false
	}

	if len(left) == len(right) {
		mismatches := make([]int, 0, 2)
		for i := range left {
			if left[i] != right[i] {
				mismatches = append(mismatches, i)
				if len(mismatches) > 2 {
					return false
				}
			}
		}
		if len(mismatches) <= 1 {
			return true
		}
		first, second := mismatches[0], mismatches[1]
		return second == first+1 && left[first] == right[second] && left[second] == right[first]
	}

	if len(left) > len(right) {
		left, right = right, left
	}

	i, j, edits := 0, 0, 0
	for i < len(left) && j < len(right) {
		if left[i] == right[j] {
			i++
			j++
			continue
		}
		edits++
		if edits > 1 {
			return false
		}
		j++
	}
	return true
}

func abs(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

// foldMixedCyrillicLatin добавляет альтернативную форму только для токена,
// в котором одновременно обнаружены кириллица и латиница. Это помогает
// исправить визуальную подмену символов, не транслитерируя обычные имена.
func foldMixedCyrillicLatin(value string) (string, bool) {
	hasCyrillic, hasLatin := false, false
	for _, r := range value {
		switch {
		case unicode.In(r, unicode.Cyrillic):
			hasCyrillic = true
		case unicode.In(r, unicode.Latin):
			hasLatin = true
		}
	}
	if !hasCyrillic || !hasLatin {
		return "", false
	}

	var folded strings.Builder
	folded.Grow(len(value))
	for _, r := range value {
		switch r {
		case 'a':
			r = 'а'
		case 'c':
			r = 'с'
		case 'e':
			r = 'е'
		case 'k':
			r = 'к'
		case 'm':
			r = 'м'
		case 'o':
			r = 'о'
		case 'p':
			r = 'р'
		case 't':
			r = 'т'
		case 'x':
			r = 'х'
		case 'y':
			r = 'у'
		}
		folded.WriteRune(r)
	}
	return folded.String(), true
}
