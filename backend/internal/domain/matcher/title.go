package matcher

import (
	"strings"
	"unicode/utf8"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

func assessTitle(raw string, site client.SiteClient) ([]FieldCheck, *FullNameMismatch) {
	words := client.TitleWords(raw)
	structured := client.HasCRMTitleRoles(raw, words)
	var last, first string
	if structured {
		last = raw[words[0].Start:words[0].End]
		first = raw[words[1].Start:words[1].End]
	} else if len(words) == 1 && words[0].HasSpaceBoundaries(raw) {
		part := raw[words[0].Start:words[0].End]
		normalized := client.NormalizeName(part)
		matchesLast := normalized == client.NormalizeName(site.LastName)
		matchesFirst := normalized == client.NormalizeName(site.ShortName)
		switch {
		case matchesLast && !matchesFirst:
			last = part
		case matchesFirst && !matchesLast:
			first = part
		}
	} else if len(words) >= 2 && words[0].HasSpaceBoundaries(raw) &&
		strings.TrimSpace(raw[:words[0].Start]) == "" && strings.TrimSpace(raw[words[0].End:words[1].Start]) == "" {
		// Preserve uniquely matched leading components when reporting an unexplained remainder.
		if client.UniqueNameSpan(words, site.LastName) == (client.NameSpan{Start: 0, End: 1}) {
			last = raw[words[0].Start:words[0].End]
		}
		if words[1].HasSpaceBoundaries(raw) && client.UniqueNameSpan(words, site.ShortName) == (client.NameSpan{Start: 1, End: 2}) {
			first = raw[words[1].Start:words[1].End]
		}
	}
	lastCheck := FieldCheck{FieldLastName, compareName(last, site.LastName, false), value(last), value(site.LastName)}
	firstCheck := FieldCheck{FieldFirstName, compareName(first, site.ShortName, structured), value(first), value(site.ShortName)}
	checks := []FieldCheck{lastCheck, firstCheck}
	direct := agrees(lastCheck.Code) && agrees(firstCheck.Code)
	swapped := structured && !direct && agrees(compareName(first, site.LastName, true)) && agrees(compareName(last, site.ShortName, false))
	if swapped {
		checks = []FieldCheck{{Field: FieldFullName, Code: CodeProbableMatch}}
	}
	unexplained := !structured || len(words) == 3 && !explainedPatronymic(words[2].Primary)
	if (direct || swapped) && unexplained {
		checks = append(checks, FieldCheck{Field: FieldFullName, Code: CodeMismatch})
		return checks, &FullNameMismatch{CRMValue: raw, SiteValue: strings.TrimSpace(site.ShortName + " " + site.LastName)}
	}
	return checks, nil
}

func agrees(code Code) bool {
	return code == CodeExact || code == CodeNormalizedMatch || code == CodeAliasMatch || code == CodeProbableMatch
}

func explainedPatronymic(normalized string) bool {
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
