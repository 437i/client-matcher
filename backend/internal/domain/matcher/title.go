package matcher

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

func assessTitleUF(crm client.CRMClient) []CRMNameConflict {
	words := client.TitleWords(crm.SourceFullName)
	if strings.TrimSpace(crm.SourceFullName) == "" || len(words) == 0 {
		return nil
	}
	fields := [...]Field{FieldLastName, FieldFirstName, FieldPatronymic}
	values := [...]string{normalizeTitleUF(crm.LastName), normalizeTitleUF(crm.FirstName), normalizeTitleUF(crm.Patronymic)}
	last, first, patronymic := client.ConfirmedTitleRoles(words, crm)
	confirmed := [...]client.NameSpan{last, first, patronymic}
	inferred := inferTitleUFRoles(len(words), confirmed)
	var conflicts []CRMNameConflict
	for i, field := range fields {
		if values[i] == "" {
			continue
		}
		span := inferred[i]
		if !span.Present() {
			conflicts = append(conflicts, CRMNameConflict{Field: field, Code: CodeCRMTitleUFRoleUncertain})
		} else if normalizeTitleUF(titleSpanValue(crm.SourceFullName, words, span)) != values[i] {
			conflicts = append(conflicts, CRMNameConflict{Field: field, Code: CodeCRMTitleUFConflict})
		}
	}
	return conflicts
}

func titleSpanValue(raw string, words []client.NameWord, span client.NameSpan) string {
	return raw[words[span.Start].Start:words[span.End-1].End]
}

func inferTitleUFRoles(wordCount int, confirmed [3]client.NameSpan) [3]client.NameSpan {
	var common [3]client.NameSpan
	if confirmed == common {
		return common
	}
	var partitions [][3]client.NameSpan
	for lastEnd := 1; lastEnd < wordCount; lastEnd++ {
		last := client.NameSpan{Start: 0, End: lastEnd}
		if confirmed[0].Present() && last != confirmed[0] {
			continue
		}
		for firstEnd := lastEnd + 1; firstEnd <= wordCount; firstEnd++ {
			first := client.NameSpan{Start: lastEnd, End: firstEnd}
			patronymicEnd := wordCount
			// A confirmed patronymic can leave extra title words outside the name.
			if confirmed[2].Present() {
				patronymicEnd = confirmed[2].End
			}
			patronymic := client.NameSpan{Start: firstEnd, End: patronymicEnd}
			if confirmed[1].Present() && first != confirmed[1] || confirmed[2].Present() && patronymic != confirmed[2] {
				continue
			}
			partitions = append(partitions, [3]client.NameSpan{last, first, patronymic})
		}
	}
	if len(partitions) == 0 {
		return common
	}
	common = partitions[0]
	for _, partition := range partitions[1:] {
		for i, span := range partition {
			if common[i] != span {
				common[i] = client.NameSpan{}
			}
		}
	}
	return common
}

func normalizeTitleUF(value string) string {
	runes := []rune(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Pd, r) {
			return '-'
		}
		return r
	}, client.NormalizeName(value)))
	for i, r := range runes {
		if r != '-' {
			continue
		}
		left, right := i-1, i+1
		if left >= 0 && runes[left] == ' ' {
			left--
		}
		if right < len(runes) && runes[right] == ' ' {
			right++
		}
		if left >= 0 && right < len(runes) && nameComponentRune(runes[left]) && nameComponentRune(runes[right]) {
			runes[i] = ' '
		}
	}
	return strings.Join(strings.Fields(string(runes)), " ")
}

func nameComponentRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}

type titleRole struct {
	client.NameSpan
	direct bool
}

func assessTitle(crm client.CRMClient, site client.SiteClient, conflicts []CRMNameConflict) (FieldCheck, FieldCheck, *FullNameMismatch) {
	raw := crm.SourceFullName
	words := client.TitleWords(raw)
	ufLast, ufFirst, ufPatronymic := client.ConfirmedTitleRoles(words, crm)
	last := resolveTitleRole(words, site.LastName, ufLast, reliableTitleRole(ufLast, FieldLastName, conflicts))
	first := resolveTitleRole(words, site.ShortName, ufFirst, reliableTitleRole(ufFirst, FieldFirstName, conflicts))
	hadFirst := first.Present()
	if last.Overlaps(first.NameSpan) {
		switch {
		case last.direct && !first.direct:
			first = titleRole{}
		case first.direct && !last.direct:
			last = titleRole{}
		default:
			last, first = titleRole{}, titleRole{}
		}
	}
	if last.Present() && !hadFirst && client.NormalizeName(site.ShortName) != "" {
		first.NameSpan = uniqueAlias(words, last.NameSpan, site.ShortName)
	}
	lastCheck := titleCheck(raw, words, last, site.LastName, FieldLastName)
	firstCheck := titleCheck(raw, words, first, site.ShortName, FieldFirstName)
	if agrees(lastCheck.Code) && agrees(firstCheck.Code) && !explainedRemainder(raw, words, last.NameSpan, first.NameSpan, ufPatronymic) {
		return lastCheck, firstCheck, &FullNameMismatch{CRMValue: raw, SiteValue: strings.TrimSpace(site.ShortName + " " + site.LastName)}
	}
	return lastCheck, firstCheck, nil
}

func resolveTitleRole(words []client.NameWord, site string, uf client.NameSpan, preferUF bool) titleRole {
	direct := client.UniqueNameSpan(words, site)
	if preferUF && uf.Present() && direct != uf {
		if client.NormalizeName(site) == "" {
			return titleRole{}
		}
		return titleRole{NameSpan: uf}
	}
	if direct.Present() {
		return titleRole{NameSpan: direct, direct: true}
	}
	if client.NormalizeName(site) == "" {
		return titleRole{}
	}
	return titleRole{NameSpan: uf}
}

func uniqueAlias(words []client.NameWord, last client.NameSpan, value string) client.NameSpan {
	normalized := client.NormalizeName(value)
	var found client.NameSpan
	// Stage 0 aliases represent single words.
	for i, word := range words {
		if last.Contains(i) || !client.GivenNameAliases(word.Primary, normalized) {
			continue
		}
		if found.Present() {
			return client.NameSpan{}
		}
		found = client.NameSpan{Start: i, End: i + 1}
	}
	return found
}

func titleCheck(raw string, words []client.NameWord, role titleRole, site string, field Field) FieldCheck {
	var part string
	if role.Present() {
		part = raw[words[role.Start].Start:words[role.End-1].End]
	}
	code := compareName(part, site, field == FieldFirstName)
	if role.direct && code != CodeExact {
		code = CodeNormalizedMatch
	}
	return FieldCheck{Field: field, Code: code, CRMValue: value(part), SiteValue: value(site)}
}

func agrees(code Code) bool {
	return code == CodeExact || code == CodeNormalizedMatch || code == CodeAliasMatch || code == CodeProbableMatch
}

func explainedRemainder(raw string, words []client.NameWord, last, first, patronymic client.NameSpan) bool {
	remaining := -1
	for i := range words {
		if last.Contains(i) || first.Contains(i) {
			continue
		}
		if remaining >= 0 {
			return false
		}
		remaining = i
	}
	if remaining < 0 {
		return true
	}
	if patronymic.Start == remaining && patronymic.End == remaining+1 {
		return true
	}
	word := words[remaining]
	if !word.HasSpaceBoundaries(raw) {
		return false
	}
	normalized := client.NormalizeName(raw[word.Start:word.End])
	for _, r := range normalized {
		if r < 'а' || r > 'я' {
			return false
		}
	}
	for _, suffix := range []string{"ович", "евич", "овна", "евна", "ична"} {
		if stem, ok := strings.CutSuffix(normalized, suffix); ok {
			return utf8.RuneCountInString(stem) >= 2
		}
	}
	return false
}

func reliableTitleRole(span client.NameSpan, field Field, conflicts []CRMNameConflict) bool {
	if !span.Present() {
		return false
	}
	for _, conflict := range conflicts {
		if conflict.Field == field {
			return false
		}
	}
	return true
}

func swappedSiteRoles(crm client.CRMClient, site client.SiteClient, conflicts []CRMNameConflict) (bool, *FullNameMismatch) {
	raw := crm.SourceFullName
	words := client.TitleWords(raw)
	last, first, patronymic := client.ConfirmedTitleRoles(words, crm)
	if !reliableTitleRole(last, FieldLastName, conflicts) || !reliableTitleRole(first, FieldFirstName, conflicts) || last.Start != 0 || last.End > first.Start {
		return false, nil
	}
	if !agrees(titleCheck(raw, words, titleRole{NameSpan: first}, site.LastName, FieldFirstName).Code) || !agrees(titleCheck(raw, words, titleRole{NameSpan: last}, site.ShortName, FieldLastName).Code) {
		return false, nil
	}
	if !explainedRemainder(raw, words, last, first, patronymic) {
		return true, &FullNameMismatch{CRMValue: raw, SiteValue: strings.TrimSpace(site.ShortName + " " + site.LastName)}
	}
	return true, nil
}
