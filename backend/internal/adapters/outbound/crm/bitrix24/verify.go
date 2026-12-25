package bitrix24

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
	b24 "github.com/bitrix24/b24gosdk"
	"golang.org/x/text/unicode/norm"
)

var _ ports.CRMStrictVerifier = (*Repo)(nil)

const (
	// strictTitleFragmentMinRunes — эвристика селективности фрагмента при
	// неподтверждённой Unicode-нормализации сервера, а не математическая гарантия.
	// Полная фамилия без фрагмента этим порогом не ограничивается.
	strictTitleFragmentMinRunes = 3

	strictPredicateDefaultLimit   = 16
	strictPredicateTechnicalLimit = 128
	strictHTTPAttemptsDefault     = 24
	strictCooldownBaseDefault     = 60 * time.Second
	strictCooldownMaxDefault      = 5 * time.Minute
)

type strictVerifyFailure struct {
	reason   ports.StrictVerificationReason
	category string
	cause    error
}

func (e *strictVerifyFailure) Error() string {
	return "bitrix24 strict verification: " + string(e.reason)
}

func (e *strictVerifyFailure) Unwrap() error { return e.cause }

type strictBranchCounter struct {
	pages   int
	records int
}

func (r *Repo) VerifyStrict(ctx context.Context, req ports.CRMStrictVerificationRequest) (result ports.CRMStrictVerificationResult, err error) {
	started := time.Now()
	result.RuleVersion = matcher.StrictRuleVersion
	purpose := normalizeVerificationPurpose(req.Purpose)
	result.Stage = strictVerificationStage(req.Stage, purpose)
	switch req.Mode {
	case ports.StrictVerificationDayAndFull, ports.StrictVerificationDayAndTitle:
		result.Mode = req.Mode
	default:
		result.Mode = ports.StrictVerificationUnverified
	}
	stats := &searchHTTPStats{limit: r.effectiveHTTPAttemptLimit()}
	errorCategory := "none"
	branchA := &strictBranchCounter{}
	branchB := &strictBranchCounter{}
	defer func() {
		attempts, failures := stats.snapshot()
		result.HTTPAttempts = attempts
		result.HTTPFailures = failures
		result.BranchAPages = branchA.pages
		result.BranchARecords = branchA.records
		result.BranchBPages = branchB.pages
		result.BranchBRecords = branchB.records
		slog.InfoContext(ctx, "bitrix24: strict verification measurement",
			"purpose", purpose,
			"mode", string(result.Mode),
			"stage", string(result.Stage),
			"rule_version", result.RuleVersion,
			"predicate_version", ports.StrictPredicateVersion,
			"predicates_count", result.PredicatesCount,
			"branch_a_pages", result.BranchAPages,
			"branch_a_records", result.BranchARecords,
			"branch_b_pages", result.BranchBPages,
			"branch_b_records", result.BranchBRecords,
			"coverage", string(result.Coverage),
			"reason", string(result.Reason),
			"classification_reason", string(result.Summary.Reason),
			"pages_read", result.PagesRead,
			"records_examined", result.RecordsExamined,
			"unique_records", result.UniqueRecords,
			"duplicate_rows", result.DuplicateRows,
			"eligible_count", result.Summary.EligibleCount,
			"competing_ambiguous_count", result.Summary.CompetingCount,
			"duration_ms", time.Since(started).Milliseconds(),
			"http_attempts", attempts,
			"http_failures", failures,
			"error_category", errorCategory,
		)
	}()

	if ctxErr := ctx.Err(); ctxErr != nil {
		result.Coverage = ports.StrictCoverageUnknown
		errorCategory = verificationContextCategory(ctxErr)
		return result, ctxErr
	}

	switch req.Mode {
	case ports.StrictVerificationUnverified:
		result.Coverage = ports.StrictCoverageUnknown
		result.Reason = ports.StrictReasonDateFilterUnverified
		return result, nil
	case ports.StrictVerificationDayAndFull, ports.StrictVerificationDayAndTitle:
	default:
		result.Coverage = ports.StrictCoverageUnknown
		result.Reason = ports.StrictReasonUnsupported
		return result, nil
	}

	if req.Mode == ports.StrictVerificationDayAndFull &&
		len(normalizedTitlePredicates(req.TitlePredicates)) > r.policy.maxConditions {
		// day_and_full сохраняет прежнее поведение.
		result.Coverage = ports.StrictCoverageUnknown
		result.Reason = ports.StrictReasonUnsupported
		return result, nil
	}
	if siteReason := matcher.StrictSiteReason(req.Site); siteReason != "" {
		result.Coverage = ports.StrictCoverageUnknown
		result.Reason = strictVerificationSiteReason(siteReason)
		result.Summary = matcher.StrictSummary{Reason: siteReason}
		return result, nil
	}
	startDay, nextDay, ok := strictVerificationDayRange(req.Site.Birthday)
	if !ok {
		result.Coverage = ports.StrictCoverageUnknown
		result.Reason = ports.StrictReasonSiteBirthdayInvalid
		result.Summary = matcher.StrictSummary{Reason: matcher.ReasonSiteBirthdayInvalid}
		return result, nil
	}

	var predicates []string
	if req.Mode == ports.StrictVerificationDayAndTitle {
		built, reason := r.strictTitlePredicates(req)
		if reason != ports.StrictReasonNone {
			result.Coverage = ports.StrictCoverageUnknown
			result.Reason = reason
			return result, nil
		}
		predicates = built
		result.PredicatesCount = len(predicates)
	}

	verifyCtx, cancel := context.WithTimeout(ctx, r.policy.verificationTimeout)
	defer cancel()
	stats.limit = r.effectiveHTTPAttemptLimit()
	verifyCtx = context.WithValue(verifyCtx, searchHTTPStatsKey{}, stats)

	if !r.acquireVerification(verifyCtx) {
		if incomingErr := ctx.Err(); incomingErr != nil {
			result.Coverage = ports.StrictCoverageUnknown
			result.Reason = ports.StrictReasonNone
			errorCategory = verificationContextCategory(incomingErr)
			return result, incomingErr
		}
		result.Coverage = ports.StrictCoverageIncomplete
		result.Reason = ports.StrictReasonTimeout
		errorCategory = "timeout"
		return result, nil
	}
	defer r.releaseVerification()

	if req.Mode == ports.StrictVerificationDayAndTitle && !strictVerificationProfileConfirmed(req.Profile, r.currentTime()) {
		// Профиль мог истечь, пока вызов ждал освобождения тяжёлого прохода.
		result.Coverage = ports.StrictCoverageUnknown
		result.Reason = ports.StrictReasonUnsupported
		return result, nil
	}

	if remaining := r.cooldownRemaining(); remaining > 0 {
		result.Coverage = ports.StrictCoverageIncomplete
		result.Reason = ports.StrictReasonQuota
		result.RetryAfter = remaining
		errorCategory = "quota"
		return result, nil
	}

	remaining := r.policy.verificationMaxPages
	records := make(map[string]client.CRMClient)

	dayParams := strictVerificationParams(map[string]any{
		">=" + birthdayField: startDay,
		"<" + birthdayField:  nextDay,
	})
	var titleProfileCheck func() error
	if req.Mode == ports.StrictVerificationDayAndTitle {
		titleProfileCheck = func() error {
			if !strictVerificationProfileConfirmed(req.Profile, r.currentTime()) {
				return &strictVerifyFailure{reason: ports.StrictReasonUnsupported, category: "none"}
			}
			return nil
		}
	}
	runErr := r.collectStrictBranch(verifyCtx, ctx, &result, records, &remaining, dayParams, branchA, titleProfileCheck)
	if runErr == nil && remaining <= 0 {
		runErr = &strictVerifyFailure{reason: ports.StrictReasonPageBudgetExhausted, category: "none"}
	}
	if runErr == nil {
		var branchBParams map[string]any
		switch req.Mode {
		case ports.StrictVerificationDayAndFull:
			branchBParams = strictVerificationParams(nil)
		case ports.StrictVerificationDayAndTitle:
			branchBParams = strictVerificationParams(strictTitleFilter(predicates))
		}
		runErr = r.collectStrictBranch(verifyCtx, ctx, &result, records, &remaining, branchBParams, branchB, titleProfileCheck)
	}

	if runErr != nil {
		if incomingErr := ctx.Err(); incomingErr != nil {
			result.Coverage = ports.StrictCoverageUnknown
			result.Reason = ports.StrictReasonNone
			errorCategory = verificationContextCategory(incomingErr)
			return result, incomingErr
		}
		var failure *strictVerifyFailure
		if errors.As(runErr, &failure) {
			result.Coverage = strictReasonCoverage(failure.reason)
			result.Reason = failure.reason
			errorCategory = failure.category
			if failure.reason == ports.StrictReasonQuota {
				result.RetryAfter = r.activateQuotaCooldown(stats.retryAfter(r.currentTime()))
			} else {
				r.recordNonQuotaOutcome()
			}
		} else {
			result.Coverage = ports.StrictCoverageIncomplete
			result.Reason = ports.StrictReasonReadFailed
			errorCategory = "other"
		}
		finalizeStrictVerification(&result, req.Site, records)
		return result, nil
	}

	r.recordNonQuotaOutcome()
	result.Coverage = ports.StrictCoverageComplete
	result.Reason = ports.StrictReasonNone
	finalizeStrictVerification(&result, req.Site, records)
	return result, nil
}

func (r *Repo) strictTitlePredicates(req ports.CRMStrictVerificationRequest) ([]string, ports.StrictVerificationReason) {
	plan := req.TitlePlan
	if !plan.Proven || strings.TrimSpace(plan.Surname) == "" {
		return nil, ports.StrictReasonTitleFilterUnverified
	}
	surname, _, ok := matcher.StrictSiteSurname(req.Site)
	if !ok || surname == "" || plan.Surname != surname {
		return nil, ports.StrictReasonTitleFilterUnverified
	}
	if !strictVerificationProfileConfirmed(req.Profile, r.currentTime()) {
		return nil, ports.StrictReasonUnsupported
	}
	return buildStrictTitlePredicates(plan.Surname, req.Profile, r.effectivePredicateLimit())
}

func (r *Repo) currentTime() time.Time {
	if r.now != nil {
		return r.now()
	}
	return time.Now()
}

func (r *Repo) effectivePredicateLimit() int {
	limit := r.policy.verificationPredicateLimit
	if limit <= 0 {
		limit = strictPredicateDefaultLimit
	}
	if limit > strictPredicateTechnicalLimit {
		limit = strictPredicateTechnicalLimit
	}
	return limit
}

func (r *Repo) effectiveHTTPAttemptLimit() int {
	limit := r.policy.verificationMaxHTTPAttempts
	if limit <= 0 {
		limit = strictHTTPAttemptsDefault
	}
	return limit
}

func (r *Repo) acquireVerification(ctx context.Context) bool {
	if r.verifySem == nil {
		return ctx.Err() == nil
	}
	select {
	case r.verifySem <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (r *Repo) releaseVerification() {
	if r.verifySem != nil {
		<-r.verifySem
	}
}

func (r *Repo) cooldownRemaining() time.Duration {
	r.cooldownMutex.Lock()
	defer r.cooldownMutex.Unlock()
	remaining := r.cooldownUntil.Sub(r.currentTime())
	if remaining > 0 {
		return remaining
	}
	return 0
}

func (r *Repo) activateQuotaCooldown(serverHint time.Duration) time.Duration {
	base := r.policy.verificationCooldownBase
	if base <= 0 {
		base = strictCooldownBaseDefault
	}
	maxCooldown := r.policy.verificationCooldownMax
	if maxCooldown <= 0 || maxCooldown < base {
		maxCooldown = strictCooldownMaxDefault
		if maxCooldown < base {
			maxCooldown = base
		}
	}
	now := r.currentTime()
	r.cooldownMutex.Lock()
	defer r.cooldownMutex.Unlock()
	duration := base
	for i := 0; i < r.cooldownLevel && duration < maxCooldown; i++ {
		duration *= 2
		if duration > maxCooldown {
			duration = maxCooldown
		}
	}
	if serverHint > 0 {
		// Срок сервера применяется отдельно и не обрезается локальным максимумом.
		duration = serverHint
	}
	if duration <= 0 {
		duration = base
	}
	until := now.Add(duration)
	if until.After(r.cooldownUntil) {
		r.cooldownUntil = until
	}
	if r.cooldownLevel < 16 {
		r.cooldownLevel++
	}
	return r.cooldownUntil.Sub(now)
}

func (r *Repo) recordNonQuotaOutcome() {
	r.cooldownMutex.Lock()
	defer r.cooldownMutex.Unlock()
	if r.cooldownUntil.IsZero() || !r.currentTime().Before(r.cooldownUntil) {
		r.cooldownLevel = 0
	}
}

func (r *Repo) admitBackgroundPageForVerification(verifyCtx, incoming context.Context) (func(), error) {
	for {
		if err := incoming.Err(); err != nil {
			return nil, err
		}
		if err := verifyCtx.Err(); err != nil {
			return nil, strictVerifyTimeout(err)
		}
		release, wait := r.admitBackgroundPage()
		if wait == nil {
			return release, nil
		}
		select {
		case <-incoming.Done():
			return nil, incoming.Err()
		case <-verifyCtx.Done():
			return nil, strictVerifyTimeout(verifyCtx.Err())
		case <-wait:
		}
	}
}

func (r *Repo) waitPagePause(verifyCtx, incoming context.Context) error {
	pause := r.policy.verificationPagePause
	if pause <= 0 {
		return nil
	}
	timer := time.NewTimer(pause)
	defer timer.Stop()
	select {
	case <-incoming.Done():
		return incoming.Err()
	case <-verifyCtx.Done():
		return strictVerifyTimeout(verifyCtx.Err())
	case <-timer.C:
		return nil
	}
}

func (r *Repo) collectStrictBranch(
	verifyCtx, incoming context.Context,
	result *ports.CRMStrictVerificationResult,
	records map[string]client.CRMClient,
	remaining *int,
	params map[string]any,
	branch *strictBranchCounter,
	pageProfileCheck func() error,
) error {
	pager, err := r.sdk.Core().Pages(itemList, params, b24.WithCallOptions(b24.WithTimeout(r.policy.callTimeout)))
	if err != nil {
		return strictVerificationSDKFailure(incoming, verifyCtx, err)
	}
	var lastID int64
	offset := 0
	for {
		if incomingErr := incoming.Err(); incomingErr != nil {
			return incomingErr
		}
		if verifyCtx.Err() != nil {
			return strictVerifyTimeout(verifyCtx.Err())
		}
		if *remaining <= 0 {
			return &strictVerifyFailure{reason: ports.StrictReasonPageBudgetExhausted, category: "none"}
		}
		releasePage, err := r.admitBackgroundPageForVerification(verifyCtx, incoming)
		if err != nil {
			return err
		}
		endOfBranch, pageErr := func() (bool, error) {
			defer releasePage()
			if pageProfileCheck != nil {
				if err := pageProfileCheck(); err != nil {
					return false, err
				}
			}
			if !pager.Next(verifyCtx) {
				if err := pager.Err(); err != nil {
					if incomingErr := incoming.Err(); incomingErr != nil {
						return false, incomingErr
					}
					if verifyCtx.Err() != nil {
						return false, strictVerifyTimeout(verifyCtx.Err())
					}
					if errors.Is(err, b24.ErrCursorStalled) {
						return false, &strictVerifyFailure{reason: ports.StrictReasonPaginationIntegrity, category: "invalid_response", cause: err}
					}
					return false, strictVerificationSDKFailure(incoming, verifyCtx, err)
				}
				return true, nil
			}
			rows := pager.Rows()
			pageRecords := make([]client.CRMClient, 0, len(rows))
			for _, raw := range rows {
				if incomingErr := incoming.Err(); incomingErr != nil {
					return false, incomingErr
				}
				if verifyCtx.Err() != nil {
					return false, strictVerifyTimeout(verifyCtx.Err())
				}
				record, failure := decodeStrictVerificationItem(raw)
				if failure != nil {
					return false, failure
				}
				numeric, ok := strictVerificationNumericID(record.ID)
				if !ok {
					return false, &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "invalid_response"}
				}
				if numeric <= lastID {
					return false, &strictVerifyFailure{reason: ports.StrictReasonPaginationIntegrity, category: "invalid_response"}
				}
				lastID = numeric
				pageRecords = append(pageRecords, record)
			}
			*remaining = *remaining - 1
			result.PagesRead++
			result.RecordsExamined += len(pageRecords)
			if branch != nil {
				branch.pages++
				branch.records += len(pageRecords)
			}
			for _, record := range pageRecords {
				if existing, exists := records[record.ID]; exists {
					if !sameStrictVerificationRecord(existing, record) {
						// Изменение карточки между ветвями даёт pagination_integrity.
						return false, &strictVerifyFailure{reason: ports.StrictReasonPaginationIntegrity, category: "invalid_response"}
					}
					result.DuplicateRows++
					continue
				}
				records[record.ID] = record
				result.UniqueRecords++
			}
			if incomingErr := incoming.Err(); incomingErr != nil {
				return false, incomingErr
			}
			if verifyCtx.Err() != nil {
				return false, strictVerifyTimeout(verifyCtx.Err())
			}
			next := pager.Page().Next
			if next == nil {
				return true, nil
			}
			if *remaining <= 0 {
				return false, &strictVerifyFailure{reason: ports.StrictReasonPageBudgetExhausted, category: "none"}
			}
			if *next <= offset {
				return false, &strictVerifyFailure{reason: ports.StrictReasonPaginationIntegrity, category: "invalid_response"}
			}
			offset = *next
			return false, nil
		}()
		if pageErr != nil {
			return pageErr
		}
		if endOfBranch {
			return nil
		}
		if err := r.waitPagePause(verifyCtx, incoming); err != nil {
			return err
		}
	}
}

func strictVerificationParams(filter map[string]any) map[string]any {
	params := map[string]any{
		"entityTypeId": entityTypeID,
		"select":       []string{"id", titleField, birthdayField},
		"order":        map[string]string{"id": "ASC"},
	}
	if filter != nil {
		params["filter"] = filter
	}
	return params
}

func strictTitleFilter(predicates []string) map[string]any {
	or := map[string]any{"logic": "OR"}
	for i, predicate := range predicates {
		or[strconv.Itoa(i)] = map[string]string{"%" + titleField: predicate}
	}
	return map[string]any{"0": or}
}

func normalizedTitlePredicates(values []string) []string {
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		trimmed := string(bytes.TrimSpace([]byte(value)))
		if trimmed == "" {
			continue
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		result = append(result, trimmed)
	}
	return result
}

func strictVerificationProfileConfirmed(profile ports.StrictVerificationProfile, now time.Time) bool {
	if !matcher.StrictRuleVersionCompatible(profile.RuleVersion) {
		return false
	}
	if profile.PredicateVersion != ports.StrictPredicateVersion {
		return false
	}
	if len(profile.CharacterClasses) == 0 {
		return false
	}
	for _, class := range profile.CharacterClasses {
		if !ports.StrictCharacterClassValid(class) {
			return false
		}
	}
	if profile.FilterSemantics == nil || !profile.FilterSemantics.Substring || !profile.FilterSemantics.OrLogic {
		return false
	}
	if profile.EntityTypeID != entityTypeID {
		return false
	}
	if profile.Fields.ID != "id" || profile.Fields.Title != titleField || profile.Fields.Birthday != birthdayField {
		return false
	}
	if !ports.StrictVisibilityScopeValid(profile.Visibility) {
		return false
	}
	if profile.VerifiedAt.IsZero() || profile.ValidUntil.IsZero() || !profile.ValidUntil.After(profile.VerifiedAt) {
		return false
	}
	if strings.TrimSpace(profile.ReviewCondition) == "" {
		return false
	}
	if now.Before(profile.VerifiedAt) || now.After(profile.ValidUntil) {
		return false
	}
	return true
}

func buildStrictTitlePredicates(surname string, profile ports.StrictVerificationProfile, limit int) ([]string, ports.StrictVerificationReason) {
	if limit <= 0 {
		limit = strictPredicateDefaultLimit
	}
	if limit > strictPredicateTechnicalLimit {
		limit = strictPredicateTechnicalLimit
	}
	if !strictSurnameStructureValid(surname) {
		return nil, ports.StrictReasonUnsupported
	}
	semantics := profile.FilterSemantics
	if semantics == nil {
		return nil, ports.StrictReasonUnsupported
	}
	if !semantics.CaseInsensitive {
		return nil, ports.StrictReasonTitleFilterUnverified
	}
	// Класс CharacterClassUnicodeNFC — покрытие поддерживаемых классов, а не
	// подтверждение серверной канонической эквивалентности. Нормализация
	// доказывается только семантикой FilterSemantics.UnicodeNormalized.
	unicodeNormalized := semantics.UnicodeNormalized
	base, ok := strictSurnameSearchBase(surname, unicodeNormalized, semantics.HyphenLiteral)
	if !ok {
		return nil, ports.StrictReasonTitleFilterUnverified
	}
	if base == "" || strings.Contains(base, "%") {
		return nil, ports.StrictReasonUnsupported
	}
	predicates, ok := strictYoPredicateVariants(base, semantics.YoEquivalent, limit)
	if !ok || len(predicates) == 0 || len(predicates) > limit {
		return nil, ports.StrictReasonUnsupported
	}
	return predicates, ports.StrictReasonNone
}

// strictUnconfirmedUnicodeRuneStable сообщает, что руна сохраняется в любом
// допустимом представлении CRM title без подтверждённой Unicode-нормализации.
// «е» исключается, потому что нормализация потеряла различие е/ё, а NFD-форма
// «ё» — это «е» + combining mark; NFD-нестабильные руны (например, «й») тоже
// не допускаются.
func strictUnconfirmedUnicodeRuneStable(r rune) bool {
	if r == 'е' || r == 'ё' {
		return false
	}
	return norm.NFD.String(string(r)) == string(r)
}

// strictSurnameStructureValid допускает только нормализованную кириллицу
// (client.NormalizeName: NFC, lower, ё→е) и допустимые дефисы.
func strictSurnameStructureValid(surname string) bool {
	if surname == "" || client.NormalizeName(surname) != surname {
		return false
	}
	if strings.HasPrefix(surname, "-") || strings.HasSuffix(surname, "-") || strings.Contains(surname, "--") {
		return false
	}
	for _, r := range surname {
		if r == '-' {
			continue
		}
		if !unicode.IsLetter(r) || !unicode.Is(unicode.Cyrillic, r) {
			return false
		}
	}
	return true
}

func strictSurnameSearchBase(surname string, unicodeNormalized, hyphenLiteral bool) (string, bool) {
	candidate := surname
	hasHyphen := strings.Contains(surname, "-")
	if hasHyphen && !hyphenLiteral {
		candidate = strictLongestHyphenComponent(surname)
		if candidate == "" || utf8.RuneCountInString(candidate) < strictTitleFragmentMinRunes {
			return "", false
		}
	}
	if unicodeNormalized {
		if candidate == "" || (!hyphenLiteral && strings.Contains(candidate, "-")) {
			return "", false
		}
		return candidate, true
	}
	// Без подтверждённой Unicode-нормализации каждый итоговый предикат должен
	// сохраняться при любом представлении title: только непрерывный фрагмент из
	// NFD-стабильных символов без «е»/«ё», «й» и дефисов. Полная строка/кандидат
	// допустимы, только если целиком состоят из таких символов.
	if strictUnconfirmedUnicodeStable(candidate) && (hyphenLiteral || !strings.Contains(candidate, "-")) {
		return candidate, true
	}
	fragment := strictLongestUnconfirmedUnicodeStableFragment(candidate)
	if utf8.RuneCountInString(fragment) < strictTitleFragmentMinRunes {
		return "", false
	}
	return fragment, true
}

func strictLongestHyphenComponent(surname string) string {
	best := ""
	bestLen := 0
	for _, part := range strings.Split(surname, "-") {
		length := utf8.RuneCountInString(part)
		if length > bestLen {
			best = part
			bestLen = length
		}
	}
	return best
}

func strictUnconfirmedUnicodeStable(value string) bool {
	for _, r := range value {
		if r == '-' {
			continue
		}
		if !strictUnconfirmedUnicodeRuneStable(r) {
			return false
		}
	}
	return true
}

func strictLongestUnconfirmedUnicodeStableFragment(value string) string {
	var current []rune
	var best []rune
	flush := func() {
		if len(current) > len(best) {
			best = append(best[:0], current...)
		}
		current = current[:0]
	}
	for _, r := range value {
		if r == '-' || !strictUnconfirmedUnicodeRuneStable(r) {
			flush()
			continue
		}
		current = append(current, r)
	}
	flush()
	return string(best)
}

func strictYoPredicateVariants(base string, yoEquivalent bool, limit int) ([]string, bool) {
	if yoEquivalent {
		return []string{base}, true
	}
	runes := []rune(base)
	positions := make([]int, 0, 4)
	for i, r := range runes {
		if r == 'е' {
			positions = append(positions, i)
		}
	}
	count := 1
	for range positions {
		count *= 2
		if count > limit {
			return nil, false
		}
	}
	predicates := make([]string, 0, count)
	for mask := 0; mask < count; mask++ {
		variant := make([]rune, len(runes))
		copy(variant, runes)
		for bit, pos := range positions {
			if mask&(1<<bit) != 0 {
				variant[pos] = 'ё'
			}
		}
		predicates = append(predicates, string(variant))
	}
	return predicates, true
}

func strictVerificationStage(stage ports.StrictVerificationStage, purpose string) ports.StrictVerificationStage {
	switch stage {
	case ports.StrictStageInitial, ports.StrictStageFinal, ports.StrictStageDiagnostic:
		return stage
	}
	if purpose == "diagnostic" {
		return ports.StrictStageDiagnostic
	}
	return ports.StrictStageInitial
}

func strictVerificationDayRange(birthday *client.Date) (string, string, bool) {
	if birthday == nil || !birthday.IsValid() {
		return "", "", false
	}
	current := time.Date(birthday.Year, time.Month(birthday.Month), birthday.Day, 0, 0, 0, 0, time.UTC)
	next := current.AddDate(0, 0, 1)
	if next.Year() > 9999 {
		return "", "", false
	}
	return current.Format(time.DateOnly), next.Format(time.DateOnly), true
}

func strictVerificationSiteReason(reason matcher.StrictReason) ports.StrictVerificationReason {
	switch reason {
	case matcher.ReasonSiteBirthdayMissing:
		return ports.StrictReasonSiteBirthdayMissing
	case matcher.ReasonSiteBirthdayInvalid:
		return ports.StrictReasonSiteBirthdayInvalid
	default:
		return ports.StrictReasonSiteNameUnusable
	}
}

func strictReasonCoverage(reason ports.StrictVerificationReason) ports.StrictVerificationCoverage {
	switch reason {
	case ports.StrictReasonPageBudgetExhausted, ports.StrictReasonReadFailed, ports.StrictReasonTimeout,
		ports.StrictReasonQuota, ports.StrictReasonPaginationIntegrity:
		return ports.StrictCoverageIncomplete
	default:
		return ports.StrictCoverageUnknown
	}
}

func normalizeVerificationPurpose(purpose string) string {
	switch purpose {
	case "worker", "diagnostic":
		return purpose
	default:
		return "unknown"
	}
}

func verificationContextCategory(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "timeout"
	}
	if errors.Is(err, context.Canceled) {
		return "canceled"
	}
	return "other"
}

func strictVerifyTimeout(cause error) error {
	return &strictVerifyFailure{reason: ports.StrictReasonTimeout, category: "timeout", cause: cause}
}

func strictVerificationSDKFailure(incoming, verifyCtx context.Context, err error) error {
	if incomingErr := incoming.Err(); incomingErr != nil {
		return incomingErr
	}
	if verifyCtx.Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		return strictVerifyTimeout(err)
	}
	if errors.Is(err, errStrictHTTPAttemptsExceeded) {
		return &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "other", cause: err}
	}
	if errors.Is(err, errInvalidPagination) || errors.Is(err, errCursor) || errors.Is(err, b24.ErrCursorStalled) ||
		errors.Is(err, b24.ErrNoRows) {
		return &strictVerifyFailure{reason: ports.StrictReasonPaginationIntegrity, category: "invalid_response", cause: err}
	}
	var api *b24.APIError
	var network net.Error
	var request *url.Error
	var syntax *json.SyntaxError
	var shape *json.UnmarshalTypeError
	var status int
	var code b24.ErrorCode
	if errors.As(err, &api) {
		status = api.HTTPStatus
		code, _ = b24.CodeOf(api)
	}
	switch {
	case status == 429 || slices.Contains([]b24.ErrorCode{"QUERY_LIMIT_EXCEEDED", "OPERATION_TIME_LIMIT", "OVERLOAD_LIMIT"}, code):
		return &strictVerifyFailure{reason: ports.StrictReasonQuota, category: "quota", cause: err}
	case status == 402 || slices.Contains([]b24.ErrorCode{"PAYMENT_REQUIRED"}, code):
		return &strictVerifyFailure{reason: ports.StrictReasonAccessDenied, category: "auth", cause: err}
	case status == 401 || status == 403 || slices.Contains([]b24.ErrorCode{
		"INVALID_CREDENTIALS", "NO_AUTH_FOUND", "EXPIRED_TOKEN", "INVALID_TOKEN", "INVALID_GRANT",
		"ACCESS_DENIED", "INSUFFICIENT_SCOPE", b24.CodeV3AccessDenied,
	}, code):
		return &strictVerifyFailure{reason: ports.StrictReasonAccessDenied, category: "auth", cause: err}
	case status == 404 || code == "NOT_FOUND" || code == b24.CodeV3EntityNotFound:
		return &strictVerifyFailure{reason: ports.StrictReasonEntityNotFound, category: "not_found", cause: err}
	case status >= 500:
		return &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "server", cause: err}
	case errors.As(err, &network) && network.Timeout():
		return &strictVerifyFailure{reason: ports.StrictReasonTimeout, category: "timeout", cause: err}
	case errors.Is(err, errSearchTransport) || errors.As(err, &request) || errors.As(err, &network) || errors.Is(err, io.ErrUnexpectedEOF):
		return &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "transport", cause: err}
	case errors.Is(err, ports.ErrCRMSourceInvalidResponse), errors.Is(err, client.ErrInvalidSourceData),
		errors.As(err, &syntax), errors.As(err, &shape):
		return &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "invalid_response", cause: err}
	default:
		return &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "other", cause: err}
	}
}

func decodeStrictVerificationItem(raw json.RawMessage) (client.CRMClient, *strictVerifyFailure) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return client.CRMClient{}, &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "invalid_response", cause: err}
	}
	rawID, hasID := fields["id"]
	rawTitle, hasTitle := fields[titleField]
	rawBirthday, hasBirthday := fields[birthdayField]
	if !hasID || !hasTitle || !hasBirthday {
		return client.CRMClient{}, &strictVerifyFailure{reason: ports.StrictReasonFieldNotVisible, category: "invalid_response"}
	}
	var id b24.ID
	if err := json.Unmarshal(rawID, &id); err != nil || id <= 0 {
		return client.CRMClient{}, &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "invalid_response", cause: err}
	}
	title := ""
	if trimmed := bytes.TrimSpace(rawTitle); !bytes.Equal(trimmed, []byte("null")) {
		if err := json.Unmarshal(rawTitle, &title); err != nil {
			return client.CRMClient{}, &strictVerifyFailure{reason: ports.StrictReasonReadFailed, category: "invalid_response", cause: err}
		}
	}
	record := client.CRMClient{ID: id.String(), SourceFullName: title}
	record.Birthday = decodeStrictVerificationBirthday(rawBirthday)
	return record, nil
}

func decodeStrictVerificationBirthday(raw json.RawMessage) *client.Date {
	if trimmed := bytes.TrimSpace(raw); bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return &client.Date{}
	}
	if value == "" {
		return nil
	}
	if date, ok := parseStrictVerificationBirthday(value); ok {
		return &date
	}
	return &client.Date{}
}

func parseStrictVerificationBirthday(value string) (client.Date, bool) {
	rawDate := value
	if len(rawDate) != len(time.DateOnly) {
		if _, err := time.Parse(time.RFC3339, rawDate); err != nil || !validTimestampOffset(rawDate) {
			return client.Date{}, false
		}
		rawDate = rawDate[:len(time.DateOnly)]
	}
	date, err := client.ParseDate(rawDate)
	if err != nil {
		return client.Date{}, false
	}
	return date, true
}

func strictVerificationNumericID(id string) (int64, bool) {
	numeric, err := strconv.ParseInt(id, 10, 64)
	if err != nil || numeric <= 0 || strconv.FormatInt(numeric, 10) != id {
		return 0, false
	}
	return numeric, true
}

func sameStrictVerificationRecord(a, b client.CRMClient) bool {
	if a.SourceFullName != b.SourceFullName {
		return false
	}
	if a.Birthday == nil || b.Birthday == nil {
		return a.Birthday == nil && b.Birthday == nil
	}
	return *a.Birthday == *b.Birthday
}

func finalizeStrictVerification(result *ports.CRMStrictVerificationResult, site client.SiteClient, records map[string]client.CRMClient) {
	cards := make([]client.CRMClient, 0, len(records))
	for _, record := range records {
		cards = append(cards, record)
	}
	evaluation := matcher.EvaluateStrictVerification(site, cards)
	result.Summary = evaluation.Summary
	result.EligibleIDs = evaluation.EligibleIDs
	if result.Coverage == ports.StrictCoverageComplete && len(evaluation.EligibleIDs) == 1 {
		result.UniqueCRMID = evaluation.EligibleIDs[0]
	} else {
		result.UniqueCRMID = ""
	}
}
