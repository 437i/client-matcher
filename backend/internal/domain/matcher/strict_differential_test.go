package matcher

import (
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

const differentialCorpusSize = 25304

type differentialCorpus struct {
	cards []client.CRMClient
	tags  map[string]string
}

type deterministicSource struct {
	state uint64
}

func newDeterministicSource(seed uint64) *deterministicSource {
	if seed == 0 {
		seed = 1
	}
	return &deterministicSource{state: seed}
}

func (s *deterministicSource) next() uint64 {
	x := s.state
	x ^= x << 13
	x ^= x >> 7
	x ^= x << 17
	s.state = x
	return x
}

func (s *deterministicSource) intn(n int) int {
	if n <= 0 {
		return 0
	}
	return int(s.next() % uint64(n))
}

func differentialDate(year, month, day int) *client.Date {
	return &client.Date{Year: year, Month: month, Day: day}
}

func swapYo(s string) string {
	return strings.NewReplacer("ё", "е", "е", "ё", "Ё", "Е", "Е", "Ё").Replace(s)
}

func replaceFirstCyrillicEWithLatin(s string) (string, bool) {
	runes := []rune(s)
	for i, r := range runes {
		if r == 'е' || r == 'ё' || r == 'Е' || r == 'Ё' {
			runes[i] = 'e'
			return string(runes), true
		}
	}
	return s, false
}

func buildDifferentialCorpus(site client.SiteClient, seed uint64) differentialCorpus {
	rng := newDeterministicSource(seed)
	fields := strings.Fields(site.FullName)
	givenRaw, surnameRaw := fields[0], fields[1]
	surnameNorm := client.NormalizeName(surnameRaw)

	siteDate := *site.Birthday
	dateCopy := func() *client.Date {
		d := siteDate
		return &d
	}
	otherDate := differentialDate(1985, 4, 12)
	invalidDate := differentialDate(2000, 2, 30)

	corpus := differentialCorpus{
		tags: make(map[string]string),
	}
	nextID := 1
	add := func(tag, title string, birthday *client.Date) string {
		id := strconv.Itoa(nextID)
		nextID++
		corpus.cards = append(corpus.cards, client.CRMClient{
			ID:             id,
			SourceFullName: title,
			Birthday:       birthday,
		})
		if tag != "" {
			corpus.tags[tag] = id
		}
		return id
	}

	add("start_match", surnameRaw+" "+givenRaw, dateCopy())
	add("start_patronymic", surnameRaw+" "+givenRaw+" Иванович", dateCopy())
	add("yo_match", swapYo(surnameRaw)+" "+swapYo(givenRaw), dateCopy())
	add("upper_match", strings.ToUpper(surnameRaw+" "+givenRaw), dateCopy())
	add("nfd_match", norm.NFD.String(surnameRaw+" "+givenRaw), dateCopy())
	add("spaces_match", "  "+surnameRaw+"   "+givenRaw+"  ", dateCopy())
	add("no_date", surnameRaw+" "+givenRaw, nil)
	add("invalid_date", surnameRaw+" "+givenRaw, invalidDate)
	add("other_date", surnameRaw+" "+givenRaw, otherDate)
	add("middle_match", givenRaw+" "+surnameRaw+" Иванович", dateCopy())
	add("middle_no_date", givenRaw+" "+surnameRaw+" Иванович", nil)
	add("end_match", givenRaw+" "+surnameRaw, dateCopy())
	add("end_no_date", givenRaw+" "+surnameRaw, nil)
	add("end_unstructured", "Сидор "+givenRaw+" "+surnameRaw, dateCopy())
	add("substring_noise", surnameRaw+"ский "+givenRaw, nil)
	add("punctuation", surnameRaw+", "+givenRaw, dateCopy())
	add("punctuation_no_date", surnameRaw+", "+givenRaw, nil)
	add("multiple_people", surnameRaw+" "+givenRaw+" и Сидоров", dateCopy())
	add("multiple_people_and", surnameRaw+" "+givenRaw+" and Сидоров", dateCopy())
	add("multiple_people_no_date", surnameRaw+" "+givenRaw+" и Сидоров", nil)
	add("mixed_given", surnameRaw+" Ив\u0061н", nil)
	add("mixed_given_same_date", surnameRaw+" Ив\u0061н", dateCopy())
	if mixedSurname, ok := replaceFirstCyrillicEWithLatin(surnameRaw); ok {
		add("mixed_surname", mixedSurname+" "+givenRaw, nil)
	}
	if strings.Contains(surnameRaw, "-") {
		add("hyphen_mismatch", strings.ReplaceAll(surnameRaw, "-", " ")+" "+givenRaw, dateCopy())
	} else {
		add("hyphen_mismatch", surnameRaw+"-Водкин "+givenRaw, dateCopy())
	}

	add("same_date_other_surname", "Кузнецов "+givenRaw, dateCopy())

	aliases := map[string]string{
		"иван":      "ваня",
		"ваня":      "иван",
		"петр":      "петя",
		"петя":      "петр",
		"александр": "саша",
		"саша":      "александр",
	}
	if alias, ok := aliases[client.NormalizeName(givenRaw)]; ok {
		add("alias_same_date", surnameRaw+" "+alias, dateCopy())
		add("alias_no_date", surnameRaw+" "+alias, nil)
	}

	noiseSurnames := []string{
		"Иванов", "Смирнов", "Кузнецов", "Соколов", "Попов",
		"Лебедев", "Козлов", "Новиков", "Морозов", "Волков",
		"Зайцев", "Павлов", "Семёнов", "Голубев", "Виноградов",
		"Богданов", "Воробьёв", "Фёдоров", "Михайлов", "Беляев",
	}
	filteredSurnames := make([]string, 0, len(noiseSurnames))
	for _, surname := range noiseSurnames {
		if strings.Contains(client.NormalizeName(surname), surnameNorm) {
			continue
		}
		filteredSurnames = append(filteredSurnames, surname)
	}
	noiseGivens := []string{
		"Алексей", "Мария", "Дмитрий", "Ольга", "Сергей", "Екатерина",
		"Андрей", "Татьяна", "Николай", "Елена", "Максим", "Ирина",
		"Владимир", "Наталья", "Павел", "Светлана", "Артём", "Пётр",
	}
	noisePatronymics := []string{
		"Сергеевич", "Дмитриевич", "Алексеевич", "Николаевич",
		"Михайлович", "Олегович", "Сергеевна", "Дмитриевна",
	}
	noiseDates := []*client.Date{
		differentialDate(2000, 1, 14),
		differentialDate(2000, 1, 16),
		differentialDate(2000, 2, 28),
		differentialDate(2000, 3, 1),
		differentialDate(1999, 12, 31),
		differentialDate(1985, 4, 13),
		differentialDate(2000, 5, 4),
		differentialDate(2000, 5, 6),
		differentialDate(2000, 6, 5),
		differentialDate(2000, 6, 7),
	}

	for len(corpus.cards) < differentialCorpusSize {
		i := len(corpus.cards)
		surname := filteredSurnames[rng.intn(len(filteredSurnames))]
		given := noiseGivens[rng.intn(len(noiseGivens))]
		patronymic := noisePatronymics[rng.intn(len(noisePatronymics))]
		secondSurname := filteredSurnames[rng.intn(len(filteredSurnames))]

		var title string
		switch rng.intn(10) {
		case 0:
			title = surname + " " + given
		case 1:
			title = surname + " " + given + " " + patronymic
		case 2:
			title = given + " " + surname
		case 3:
			title = surname + ", " + given
		case 4:
			title = surname + "-" + secondSurname + " " + given
		case 5:
			title = strings.ToUpper(surname + " " + given)
		case 6:
			title = norm.NFD.String(surname + " " + given)
		case 7:
			title = "  " + surname + "   " + given + " "
		case 8:
			title = surname
		default:
			title = surname + " " + given + " и " + secondSurname
		}

		var birthday *client.Date
		switch rng.intn(10) {
		case 0, 1:
			birthday = nil
		case 2:
			birthday = invalidDate
		default:
			birthday = noiseDates[rng.intn(len(noiseDates))]
		}
		id := strconv.Itoa(100000 + i)
		corpus.cards = append(corpus.cards, client.CRMClient{
			ID:             id,
			SourceFullName: title,
			Birthday:       birthday,
		})
	}

	return corpus
}

// surnameTitlePredicates строит OR-варианты %title-предикатов ветви B из уже
// нормализованной фамилии SITE: NFC, нижний регистр, все варианты е/ё и
// буквальный дефис.
func surnameTitlePredicates(surname string) []string {
	base := strings.ToLower(norm.NFC.String(surname))
	variants := []string{""}
	for _, r := range base {
		choices := []rune{r}
		if r == 'е' || r == 'ё' {
			choices = []rune{'е', 'ё'}
		}
		next := make([]string, 0, len(variants)*len(choices))
		for _, variant := range variants {
			for _, choice := range choices {
				next = append(next, variant+string(choice))
			}
		}
		variants = next
	}
	return variants
}

// modelAB — доменная модель будущих предикатов адаптера Bitrix24.
// Ветвь A: все карточки с валидной датой, равной календарному дню рождения
// SITE, без фильтра имени. Ветвь B: все карточки, чей title содержит фамилию
// SITE по OR-предикатам %title (е/ё, регистр/NFC, буквальный дефис), без
// фильтра даты и имени. Объединение A∪B дедуплицируется по CRM ID.
// В пакете 4 эта модель сверяется с фактическими предикатами адаптера.
func modelAB(site client.SiteClient, surname string, cards []client.CRMClient) ([]client.CRMClient, map[string]bool, map[string]bool) {
	predicates := surnameTitlePredicates(surname)
	branchA := make(map[string]bool)
	branchB := make(map[string]bool)
	union := make([]client.CRMClient, 0)
	seen := make(map[string]bool)
	for _, card := range cards {
		inA := site.Birthday != nil && site.Birthday.IsValid() &&
			card.Birthday != nil && card.Birthday.IsValid() &&
			*card.Birthday == *site.Birthday
		normalizedTitle := strings.ToLower(norm.NFC.String(card.SourceFullName))
		inB := false
		for _, predicate := range predicates {
			if strings.Contains(normalizedTitle, predicate) {
				inB = true
				break
			}
		}
		if inA {
			branchA[card.ID] = true
		}
		if inB {
			branchB[card.ID] = true
		}
		if (inA || inB) && !seen[card.ID] {
			seen[card.ID] = true
			union = append(union, card)
		}
	}
	return union, branchA, branchB
}

func hasValidBirthday(card client.CRMClient) bool {
	return card.Birthday != nil && card.Birthday.IsValid()
}

func TestStrictDifferentialCorpus(t *testing.T) {
	sites := []struct {
		name string
		site client.SiteClient
	}{
		{
			name: "petrov",
			site: client.SiteClient{FullName: "Иван Петров", Birthday: differentialDate(2000, 1, 15)},
		},
		{
			name: "korolev_yo",
			site: client.SiteClient{FullName: "Пётр Королёв", Birthday: differentialDate(2000, 2, 29)},
		},
		{
			name: "hyphenated",
			site: client.SiteClient{FullName: "Анна-Мария Петрова-Водкина", Birthday: differentialDate(2000, 5, 5)},
		},
		{
			name: "short_vanya",
			site: client.SiteClient{FullName: "Ваня Иванов", Birthday: differentialDate(2000, 6, 6)},
		},
		{
			name: "ambiguous_sasha",
			site: client.SiteClient{FullName: "Саша Александров", Birthday: differentialDate(2000, 7, 7)},
		},
	}
	for index, scenario := range sites {
		t.Run(scenario.name, func(t *testing.T) {
			seed := uint64(0x9e3779b97f4a7c15) + uint64(index+1)*uint64(0x100000001b3)
			corpus := buildDifferentialCorpus(scenario.site, seed)
			verifyDifferential(t, scenario.site, corpus)
		})
	}
}

func verifyDifferential(t *testing.T, site client.SiteClient, corpus differentialCorpus) {
	t.Helper()
	if len(corpus.cards) < differentialCorpusSize {
		t.Fatalf("corpus size = %d, want >= %d", len(corpus.cards), differentialCorpusSize)
	}
	surname, reason, ok := StrictSiteSurname(site)
	if !ok {
		t.Fatalf("StrictSiteSurname() not ok: %q", reason)
	}

	full := EvaluateStrictVerification(site, corpus.cards)
	union, branchA, branchB := modelAB(site, surname, corpus.cards)
	fromUnion := EvaluateStrictVerification(site, union)

	if full.Summary != fromUnion.Summary {
		t.Fatalf("full summary %+v != A+B summary %+v", full.Summary, fromUnion.Summary)
	}
	if !slices.Equal(full.EligibleIDs, fromUnion.EligibleIDs) {
		t.Fatalf("full eligible IDs %v != A+B eligible IDs %v", full.EligibleIDs, fromUnion.EligibleIDs)
	}

	fullByID := make(map[string]StrictClassification, len(corpus.cards))
	competingWithoutValidDate := 0
	for _, card := range corpus.cards {
		classification := ClassifyCandidate(site, card)
		fullByID[card.ID] = classification
		if classification.Class == StrictCompetingAmbiguous && !hasValidBirthday(card) {
			competingWithoutValidDate++
			if !branchA[card.ID] && !branchB[card.ID] {
				t.Fatalf("card %q competing_ambiguous without valid date is outside A∪B: %+v", card.ID, card)
			}
			parsed := parseStrictCRM(card)
			if !parsed.strict || parsed.surname != surname {
				t.Fatalf("card %q competing_ambiguous without valid date violates strict surname property: %+v", card.ID, card)
			}
		}
		if classification.Class == StrictEligible || classification.Class == StrictCompetingAmbiguous {
			if !branchA[card.ID] && !branchB[card.ID] {
				t.Fatalf("card %q with class %s is outside A∪B", card.ID, classification.Class)
			}
		}
		if !branchA[card.ID] && !branchB[card.ID] && classification.Class != StrictNotEligible {
			t.Fatalf("card %q outside A∪B has unexpected class %+v", card.ID, classification)
		}
	}
	if competingWithoutValidDate == 0 {
		givenParts := strings.Fields(site.FullName)
		givenNorm := client.NormalizeName(givenParts[0])
		if client.StrictGivenNameRelation(givenNorm, givenNorm) != client.GivenNameAmbiguousShort {
			t.Fatalf("corpus did not include competing cards without valid date")
		}
	}

	for _, card := range union {
		classification, exists := fullByID[card.ID]
		if !exists {
			t.Fatalf("A∪B card %q is not in full corpus", card.ID)
		}
		if got := ClassifyCandidate(site, card); got != classification {
			t.Fatalf("A∪B classification for %q = %+v, full = %+v", card.ID, got, classification)
		}
	}

	requireIn := func(tag string, inA, inB bool) {
		t.Helper()
		id, exists := corpus.tags[tag]
		if !exists {
			t.Fatalf("corpus missing tag %q", tag)
		}
		if inA && !branchA[id] || inB && !branchB[id] {
			t.Fatalf("tag %q (id %q) not in expected branches: A=%v B=%v", tag, id, branchA[id], branchB[id])
		}
	}
	requireIn("start_match", true, true)
	requireIn("middle_match", true, true)
	requireIn("end_match", true, true)
	requireIn("end_unstructured", true, true)
	requireIn("yo_match", true, true)
	requireIn("upper_match", true, true)
	requireIn("nfd_match", true, true)
	requireIn("spaces_match", true, true)
	requireIn("no_date", false, true)
	requireIn("invalid_date", false, true)
	requireIn("substring_noise", false, true)
	requireIn("punctuation", true, true)
	requireIn("multiple_people", true, true)
	requireIn("multiple_people_and", true, true)
	requireIn("mixed_given", false, true)
	requireIn("same_date_other_surname", true, false)
	if id, exists := corpus.tags["alias_same_date"]; exists {
		if !branchA[id] || !branchB[id] {
			t.Fatalf("alias same-date card not in A∪B: A=%v B=%v", branchA[id], branchB[id])
		}
	}
	if id, exists := corpus.tags["alias_no_date"]; exists {
		if branchA[id] || !branchB[id] {
			t.Fatalf("alias no-date card not in branch B only: A=%v B=%v", branchA[id], branchB[id])
		}
	}

	if id := corpus.tags["same_date_other_surname"]; fullByID[id].Class != StrictNotEligible {
		t.Fatalf("same-date unrelated card class = %+v, want not_eligible", fullByID[id])
	}
	if id := corpus.tags["substring_noise"]; fullByID[id].Class != StrictNotEligible {
		t.Fatalf("substring noise card class = %+v, want not_eligible", fullByID[id])
	}
	if id, exists := corpus.tags["mixed_surname"]; exists {
		if branchB[id] || branchA[id] {
			t.Fatalf("mixed-script surname card unexpectedly in branches: A=%v B=%v", branchA[id], branchB[id])
		}
		if fullByID[id].Class != StrictNotEligible {
			t.Fatalf("mixed-script surname card class = %+v, want not_eligible", fullByID[id])
		}
	}
	if id := corpus.tags["hyphen_mismatch"]; !branchA[id] {
		t.Fatalf("hyphen mismatch same-date card not in branch A")
	}
	if id := corpus.tags["end_match"]; !branchA[id] || !branchB[id] {
		t.Fatalf("end-of-title surname card not in A∪B: A=%v B=%v", branchA[id], branchB[id])
	}
}

func TestStrictDifferentialCorpusDeterministic(t *testing.T) {
	site := client.SiteClient{FullName: "Иван Петров", Birthday: differentialDate(2000, 1, 15)}
	const seed = uint64(0x123456789abcdef)
	first := buildDifferentialCorpus(site, seed)
	second := buildDifferentialCorpus(site, seed)
	if !reflect.DeepEqual(first.cards, second.cards) {
		t.Fatalf("same seed produced different corpus")
	}
	if !reflect.DeepEqual(first.tags, second.tags) {
		t.Fatalf("same seed produced different tags")
	}
	surname, _, ok := StrictSiteSurname(site)
	if !ok {
		t.Fatalf("StrictSiteSurname() not ok")
	}
	unionFirst, _, _ := modelAB(site, surname, first.cards)
	unionSecond, _, _ := modelAB(site, surname, second.cards)
	if !reflect.DeepEqual(unionFirst, unionSecond) {
		t.Fatalf("same seed produced different A∪B union")
	}
	firstEval := EvaluateStrictVerification(site, first.cards)
	secondEval := EvaluateStrictVerification(site, second.cards)
	if firstEval.Summary != secondEval.Summary || !slices.Equal(firstEval.EligibleIDs, secondEval.EligibleIDs) {
		t.Fatalf("same seed produced different evaluation: %+v vs %+v", firstEval, secondEval)
	}
	if len(first.cards) < differentialCorpusSize {
		t.Fatalf("corpus size = %d, want >= %d", len(first.cards), differentialCorpusSize)
	}
}
