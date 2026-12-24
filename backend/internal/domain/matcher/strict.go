package matcher

import (
	"slices"
	"strings"
	"unicode"

	"github.com/437i/client-matcher/backend/internal/domain/client"
)

const StrictRuleVersion = 1

// StrictRuleVersionCompatible сообщает, совместима ли версия строгого правила
// с текущей классификацией и доказанным свойством надмножества ветви B.
func StrictRuleVersionCompatible(version int) bool {
	return version == StrictRuleVersion
}

type StrictClass string

const (
	StrictEligible           StrictClass = "eligible"
	StrictCompetingAmbiguous StrictClass = "competing_ambiguous"
	StrictNotEligible        StrictClass = "not_eligible"
)

type StrictReason string

const (
	ReasonSiteNameMissing                StrictReason = "site_name_missing"
	ReasonSiteNameNonstandard            StrictReason = "site_name_nonstandard"
	ReasonSiteMixedScript                StrictReason = "site_mixed_script"
	ReasonSiteBirthdayMissing            StrictReason = "site_birthday_missing"
	ReasonSiteBirthdayInvalid            StrictReason = "site_birthday_invalid"
	ReasonCRMTitleMissing                StrictReason = "crm_title_missing"
	ReasonCRMTitleUnstructured           StrictReason = "crm_title_unstructured"
	ReasonCRMTitleMixedScript            StrictReason = "crm_title_mixed_script"
	ReasonCRMMultiplePeople              StrictReason = "crm_multiple_people"
	ReasonCRMBirthdayMissing             StrictReason = "crm_birthday_missing"
	ReasonCRMBirthdayInvalid             StrictReason = "crm_birthday_invalid"
	ReasonCRMBirthdayMismatch            StrictReason = "crm_birthday_mismatch"
	ReasonSurnameMismatch                StrictReason = "surname_mismatch"
	ReasonGivenNameMismatch              StrictReason = "given_name_mismatch"
	ReasonGivenNameAmbiguousShort        StrictReason = "given_name_ambiguous_short"
	ReasonGivenNameTransitiveOnly        StrictReason = "given_name_transitive_only"
	ReasonRolesSwappedOrNonstandardOrder StrictReason = "roles_swapped_or_nonstandard_order"
	ReasonHyphenationMismatch            StrictReason = "hyphenation_mismatch"
	ReasonTitleCompetingParse            StrictReason = "title_competing_parse"
	ReasonNoEligibleCandidate            StrictReason = "no_eligible_candidate"
	ReasonMultipleEligibleCandidates     StrictReason = "multiple_eligible_candidates"
)

type StrictClassification struct {
	Class  StrictClass
	Reason StrictReason
}

type StrictSummary struct {
	EligibleCount  int
	CompetingCount int
	Admitted       bool
	Reason         StrictReason
}

type strictSite struct {
	given   string
	surname string
}

type strictCRM struct {
	strict  bool
	reason  StrictReason
	tokens  []string
	surname string
	given   string
}

type strictTokenKind uint8

const (
	strictTokenValid strictTokenKind = iota
	strictTokenNonstandard
	strictTokenMixedScript
)

type strictDateStatus uint8

const (
	strictDateMissing strictDateStatus = iota
	strictDateInvalid
	strictDateSame
	strictDateOther
)

func ClassifyCandidate(site client.SiteClient, crm client.CRMClient) StrictClassification {
	siteName, reason, ok := validateStrictSite(site)
	if !ok {
		return notEligible(reason)
	}
	parsed := parseStrictCRM(crm)
	if !parsed.strict {
		switch parsed.reason {
		case ReasonCRMTitleMissing, ReasonCRMTitleMixedScript:
			return notEligible(parsed.reason)
		}
		if crm.Birthday != nil && crm.Birthday.IsValid() && *crm.Birthday == *site.Birthday && looseNameEvidence(siteName, crm) {
			if parsed.reason == ReasonCRMMultiplePeople {
				return competing(ReasonCRMMultiplePeople)
			}
			if hyphenationMismatch(siteName, crm, parsed) {
				return competing(ReasonHyphenationMismatch)
			}
			return competing(ReasonTitleCompetingParse)
		}
		return notEligible(parsed.reason)
	}
	dateStatus := compareStrictBirthday(site.Birthday, crm.Birthday)
	switch dateStatus {
	case strictDateOther:
		return notEligible(ReasonCRMBirthdayMismatch)
	case strictDateMissing, strictDateInvalid:
		if strictNameMatch(siteName, parsed) {
			if dateStatus == strictDateMissing {
				return competing(ReasonCRMBirthdayMissing)
			}
			return competing(ReasonCRMBirthdayInvalid)
		}
		return notEligible(strictNameMismatchReason(siteName, parsed))
	}
	if strictNameMatch(siteName, parsed) {
		return StrictClassification{Class: StrictEligible}
	}
	if looseNameEvidence(siteName, crm) {
		if rolesSwappedOrNonstandard(siteName, parsed) {
			return competing(ReasonRolesSwappedOrNonstandardOrder)
		}
		if hyphenationMismatch(siteName, crm, parsed) {
			return competing(ReasonHyphenationMismatch)
		}
		if reason := looseGivenReason(siteName.given, crm, parsed); reason != "" {
			return competing(reason)
		}
		return competing(ReasonTitleCompetingParse)
	}
	if parsed.surname != siteName.surname {
		return notEligible(ReasonSurnameMismatch)
	}
	return notEligible(ReasonGivenNameMismatch)
}

func SummarizeCandidates(site client.SiteClient, cards []client.CRMClient) StrictSummary {
	if _, reason, ok := validateStrictSite(site); !ok {
		return StrictSummary{Reason: reason}
	}
	summary := StrictSummary{}
	var competingReasons []StrictReason
	for _, card := range cards {
		classification := ClassifyCandidate(site, card)
		switch classification.Class {
		case StrictEligible:
			summary.EligibleCount++
		case StrictCompetingAmbiguous:
			summary.CompetingCount++
			competingReasons = append(competingReasons, classification.Reason)
		}
	}
	if summary.EligibleCount == 1 && summary.CompetingCount == 0 {
		summary.Admitted = true
		return summary
	}
	switch {
	case summary.EligibleCount >= 2:
		summary.Reason = ReasonMultipleEligibleCandidates
	case summary.CompetingCount > 0:
		slices.Sort(competingReasons)
		competingReasons = slices.Compact(competingReasons)
		summary.Reason = competingReasons[0]
	default:
		summary.Reason = ReasonNoEligibleCandidate
	}
	return summary
}

func notEligible(reason StrictReason) StrictClassification {
	return StrictClassification{Class: StrictNotEligible, Reason: reason}
}

func competing(reason StrictReason) StrictClassification {
	return StrictClassification{Class: StrictCompetingAmbiguous, Reason: reason}
}

// StrictSiteSurname возвращает нормализованную фамилию из существующего
// строгого разбора SITE. Для StrictRuleVersion=1 карточка, признаваемая
// competing_ambiguous при отсутствии валидной даты, требует строгого совпадения
// имени и равенства нормализованной фамилии SITE, поэтому фамилия SITE —
// необходимый поисковый признак ветви B.
func StrictSiteSurname(site client.SiteClient) (string, StrictReason, bool) {
	parsed, reason, ok := parseStrictSite(site)
	if !ok {
		return "", reason, false
	}
	return parsed.surname, "", true
}

func validateStrictSite(site client.SiteClient) (strictSite, StrictReason, bool) {
	parsed, reason, ok := parseStrictSite(site)
	if !ok {
		return parsed, reason, false
	}
	if site.Birthday == nil {
		return parsed, ReasonSiteBirthdayMissing, false
	}
	if !site.Birthday.IsValid() {
		return parsed, ReasonSiteBirthdayInvalid, false
	}
	return parsed, "", true
}

func parseStrictSite(site client.SiteClient) (strictSite, StrictReason, bool) {
	if strings.TrimSpace(site.FullName) == "" {
		return strictSite{}, ReasonSiteNameMissing, false
	}
	tokens := strictTokens(site.FullName)
	if len(tokens) != 2 {
		return strictSite{}, ReasonSiteNameNonstandard, false
	}
	mixed, nonstandard := false, false
	for _, token := range tokens {
		switch classifyStrictToken(token) {
		case strictTokenMixedScript:
			mixed = true
		case strictTokenNonstandard:
			nonstandard = true
		}
	}
	if mixed {
		return strictSite{}, ReasonSiteMixedScript, false
	}
	if nonstandard || tokens[0] == tokens[1] {
		return strictSite{}, ReasonSiteNameNonstandard, false
	}
	return strictSite{given: tokens[0], surname: tokens[1]}, "", true
}

func parseStrictCRM(crm client.CRMClient) strictCRM {
	raw := crm.SourceFullName
	if strings.TrimSpace(raw) == "" {
		return strictCRM{reason: ReasonCRMTitleMissing}
	}
	tokens := strictTokens(raw)
	for _, token := range tokens {
		if token == "и" || token == "and" {
			return strictCRM{reason: ReasonCRMMultiplePeople}
		}
	}
	for _, token := range tokens {
		if hasLatinLetter(token) {
			return strictCRM{reason: ReasonCRMTitleMixedScript}
		}
	}
	if len(tokens) > 3 {
		return strictCRM{reason: ReasonCRMMultiplePeople}
	}
	if len(tokens) != 2 && len(tokens) != 3 {
		return strictCRM{reason: ReasonCRMTitleUnstructured}
	}
	for _, token := range tokens {
		if !isCyrillicComponent(token) {
			return strictCRM{reason: ReasonCRMTitleUnstructured}
		}
	}
	for i := 0; i < len(tokens); i++ {
		for j := i + 1; j < len(tokens); j++ {
			if tokens[i] == tokens[j] {
				return strictCRM{reason: ReasonCRMTitleUnstructured}
			}
		}
	}
	if len(tokens) == 3 && !explainedPatronymic(tokens[2]) {
		return strictCRM{reason: ReasonCRMTitleUnstructured}
	}
	return strictCRM{strict: true, tokens: tokens, surname: tokens[0], given: tokens[1]}
}

func strictTokens(raw string) []string {
	fields := strings.Fields(raw)
	tokens := make([]string, len(fields))
	for i, field := range fields {
		tokens[i] = client.NormalizeName(field)
	}
	return tokens
}

func classifyStrictToken(token string) strictTokenKind {
	if hasLatinLetter(token) {
		return strictTokenMixedScript
	}
	if !isCyrillicComponent(token) {
		return strictTokenNonstandard
	}
	return strictTokenValid
}

func hasLatinLetter(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) && unicode.Is(unicode.Latin, r) {
			return true
		}
	}
	return false
}

func isCyrillicComponent(s string) bool {
	if s == "" {
		return false
	}
	for _, part := range strings.Split(s, "-") {
		if part == "" {
			return false
		}
		for _, r := range part {
			if !unicode.IsLetter(r) || !unicode.Is(unicode.Cyrillic, r) {
				return false
			}
		}
	}
	return true
}

func compareStrictBirthday(siteDate, crmDate *client.Date) strictDateStatus {
	if crmDate == nil {
		return strictDateMissing
	}
	if !crmDate.IsValid() {
		return strictDateInvalid
	}
	if *siteDate == *crmDate {
		return strictDateSame
	}
	return strictDateOther
}

func strictNameMatch(site strictSite, crm strictCRM) bool {
	if crm.surname != site.surname {
		return false
	}
	switch client.StrictGivenNameRelation(site.given, crm.given) {
	case client.GivenNameEqual, client.GivenNameDirectUnique:
		return true
	}
	return false
}

func strictNameMismatchReason(site strictSite, crm strictCRM) StrictReason {
	if crm.surname != site.surname {
		return ReasonSurnameMismatch
	}
	switch client.StrictGivenNameRelation(site.given, crm.given) {
	case client.GivenNameAmbiguousShort:
		return ReasonGivenNameAmbiguousShort
	case client.GivenNameTransitiveOnly:
		return ReasonGivenNameTransitiveOnly
	default:
		return ReasonGivenNameMismatch
	}
}

func strictCyrillicRuns(raw string) []string {
	normalized := client.NormalizeName(raw)
	runs := make([]string, 0, 4)
	var current strings.Builder
	flush := func() {
		if current.Len() > 0 {
			runs = append(runs, current.String())
			current.Reset()
		}
	}
	for _, r := range normalized {
		if unicode.IsLetter(r) && unicode.Is(unicode.Cyrillic, r) {
			current.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return runs
}

func strictComponentParts(component string) []string {
	return strings.Split(component, "-")
}

func containsStrictSequence(haystack, needle []string) bool {
	if len(needle) == 0 || len(needle) > len(haystack) {
		return false
	}
	for i := 0; i+len(needle) <= len(haystack); i++ {
		if slices.Equal(haystack[i:i+len(needle)], needle) {
			return true
		}
	}
	return false
}

func looseNameEvidence(site strictSite, crm client.CRMClient) bool {
	runs := strictCyrillicRuns(crm.SourceFullName)
	if !containsStrictSequence(runs, strictComponentParts(site.surname)) {
		return false
	}
	givenParts := strictComponentParts(site.given)
	if len(givenParts) > 1 && containsStrictSequence(runs, givenParts) {
		return true
	}
	for _, word := range runs {
		if client.StrictGivenNameRelation(site.given, word) != client.GivenNameNoMatch {
			return true
		}
	}
	return false
}

func rolesSwappedOrNonstandard(site strictSite, parsed strictCRM) bool {
	if !parsed.strict || len(parsed.tokens) < 2 {
		return false
	}
	if parsed.tokens[1] != site.surname {
		return false
	}
	return client.StrictGivenNameRelation(site.given, parsed.tokens[0]) != client.GivenNameNoMatch
}

func strictGivenComponentMatch(a, b string) bool {
	switch client.StrictGivenNameRelation(a, b) {
	case client.GivenNameEqual, client.GivenNameDirectUnique:
		return true
	}
	return false
}

func strictHyphenatedTokenParts(raw string) [][]string {
	var result [][]string
	for _, field := range strings.Fields(raw) {
		if !strings.Contains(field, "-") {
			continue
		}
		result = append(result, strings.Split(client.NormalizeName(field), "-"))
	}
	return result
}

func hyphenationMismatch(site strictSite, crm client.CRMClient, parsed strictCRM) bool {
	if !strings.Contains(site.surname, "-") && !strings.Contains(site.given, "-") && !strings.Contains(crm.SourceFullName, "-") {
		return false
	}
	runs := strictCyrillicRuns(crm.SourceFullName)
	tokenPartsList := strictHyphenatedTokenParts(crm.SourceFullName)
	components := []struct {
		site   string
		strict bool
	}{
		{site.surname, parsed.strict && parsed.surname == site.surname},
		{site.given, parsed.strict && strictGivenComponentMatch(site.given, parsed.given)},
	}
	for _, component := range components {
		if component.strict {
			continue
		}
		parts := strictComponentParts(component.site)
		if len(parts) > 1 && containsStrictSequence(runs, parts) {
			return true
		}
		for _, tokenParts := range tokenPartsList {
			if containsStrictSequence(tokenParts, parts) {
				return true
			}
		}
	}
	return false
}

func looseGivenReason(siteGiven string, crm client.CRMClient, parsed strictCRM) StrictReason {
	ambiguous, transitive := false, false
	consider := func(word string) {
		if word == "" {
			return
		}
		switch client.StrictGivenNameRelation(siteGiven, word) {
		case client.GivenNameAmbiguousShort:
			ambiguous = true
		case client.GivenNameTransitiveOnly:
			transitive = true
		}
	}
	if parsed.strict {
		consider(parsed.given)
	}
	for _, word := range strictCyrillicRuns(crm.SourceFullName) {
		consider(word)
	}
	if ambiguous {
		return ReasonGivenNameAmbiguousShort
	}
	if transitive {
		return ReasonGivenNameTransitiveOnly
	}
	return ""
}
