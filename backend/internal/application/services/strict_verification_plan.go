package services

import (
	"strings"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
)

// strictVerificationPlan — построенный из конкретной записи SITE план строгой
// проверки. Surname является внутренним значением и не попадает в логи/HTTP.
type strictVerificationPlan struct {
	Site     client.SiteClient
	Surname  string
	Birthday client.Date
	Request  ports.CRMStrictVerificationRequest
}

type strictPlanOutcome struct {
	Plan    *strictVerificationPlan
	Unknown ports.CRMStrictVerificationResult
}

// buildStrictVerificationPlan проверяет пригодность SITE и применимость
// подтверждённого профиля. При любой неприменимости возвращает Unknown
// (coverage=unknown) без запроса к verifier.
func buildStrictVerificationPlan(profile ports.StrictVerificationProfile, site client.SiteClient, stage ports.StrictVerificationStage, now time.Time, purpose string) strictPlanOutcome {
	if reason := matcher.StrictSiteReason(site); reason != "" {
		return strictPlanOutcome{Unknown: ports.CRMStrictVerificationResult{
			Coverage: ports.StrictCoverageUnknown,
			Reason:   strictSiteReasonToPort(reason),
			Summary:  matcher.StrictSummary{Reason: reason},
		}}
	}
	surname, _, ok := matcher.StrictSiteSurname(site)
	if !ok || surname == "" {
		return strictPlanOutcome{Unknown: ports.CRMStrictVerificationResult{
			Coverage: ports.StrictCoverageUnknown,
			Reason:   ports.StrictReasonTitleFilterUnverified,
		}}
	}
	if !strictProfileApplicable(profile, now) {
		return strictPlanOutcome{Unknown: ports.CRMStrictVerificationResult{
			Coverage: ports.StrictCoverageUnknown,
			Reason:   ports.StrictReasonUnsupported,
		}}
	}
	if !strictProfileCoversSurname(profile, surname) {
		return strictPlanOutcome{Unknown: ports.CRMStrictVerificationResult{
			Coverage: ports.StrictCoverageUnknown,
			Reason:   ports.StrictReasonTitleFilterUnverified,
		}}
	}
	request := ports.CRMStrictVerificationRequest{
		Site:    site,
		Mode:    ports.StrictVerificationDayAndTitle,
		Stage:   stage,
		Profile: profile,
		TitlePlan: ports.StrictTitlePlan{
			Surname:    surname,
			Predicates: nil,
			Proven:     true,
		},
		// Предикаты формирует адаптер в пакете 4; пока список пуст и адаптер
		// fail-closed возвращает title_filter_unverified.
		TitlePredicates:     nil,
		TitleSupersetProven: true, // внутренний результат применимости профиля
		Purpose:             purpose,
	}
	return strictPlanOutcome{Plan: &strictVerificationPlan{
		Site:     site,
		Surname:  surname,
		Birthday: *site.Birthday,
		Request:  request,
	}}
}

func strictProfileApplicable(profile ports.StrictVerificationProfile, now time.Time) bool {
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
	if profile.EntityTypeID <= 0 {
		return false
	}
	if profile.Fields.ID == "" || profile.Fields.Title == "" || profile.Fields.Birthday == "" {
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
	if now.Before(profile.VerifiedAt) {
		return false
	}
	if now.After(profile.ValidUntil) {
		return false
	}
	return true
}

// strictProfileCoversSurname проверяет, что подтверждённые классы профиля
// покрывают конкретную нормализованную фамилию SITE и семантику сервера.
func strictProfileCoversSurname(profile ports.StrictVerificationProfile, surname string) bool {
	confirmed := make(map[ports.StrictCharacterClass]bool, len(profile.CharacterClasses))
	for _, class := range profile.CharacterClasses {
		confirmed[class] = true
	}
	// Строгая фамилия SITE всегда кириллическая.
	if !confirmed[ports.StrictCharacterClassCyrillic] {
		return false
	}
	if strings.Contains(surname, "-") && !confirmed[ports.StrictCharacterClassHyphen] {
		return false
	}
	// Нормализация заменяет ё→е, поэтому любая е/ё требует подтверждения класса.
	if strings.ContainsAny(surname, "её") && !confirmed[ports.StrictCharacterClassYo] {
		return false
	}
	if profile.FilterSemantics != nil && !profile.FilterSemantics.UnicodeNormalized &&
		!confirmed[ports.StrictCharacterClassUnicodeNFC] {
		return false
	}
	return true
}

func strictSiteReasonToPort(reason matcher.StrictReason) ports.StrictVerificationReason {
	switch reason {
	case matcher.ReasonSiteBirthdayMissing:
		return ports.StrictReasonSiteBirthdayMissing
	case matcher.ReasonSiteBirthdayInvalid:
		return ports.StrictReasonSiteBirthdayInvalid
	default:
		return ports.StrictReasonSiteNameUnusable
	}
}

func normalizeStrictVerificationResult(result *ports.CRMStrictVerificationResult, request ports.CRMStrictVerificationRequest) {
	if result.Mode == "" {
		result.Mode = request.Mode
	}
	if result.Stage == "" {
		result.Stage = request.Stage
	}
}

// strictVerificationModeMismatch сообщает, что адаптер выполнил режим, отличный
// от запрошенного. Положительный путь в этом случае запрещён.
func strictVerificationModeMismatch(result ports.CRMStrictVerificationResult, request ports.CRMStrictVerificationRequest) bool {
	return result.Mode != "" && result.Mode != request.Mode
}

// strictVerificationReasonDurable сообщает, что причина устойчива и не должна
// автоматически повторяться тем же планом.
func strictVerificationReasonDurable(reason ports.StrictVerificationReason) bool {
	switch reason {
	case ports.StrictReasonPageBudgetExhausted,
		ports.StrictReasonTitleFilterUnverified,
		ports.StrictReasonDateFilterUnverified,
		ports.StrictReasonUnsupported,
		ports.StrictReasonAccessDenied,
		ports.StrictReasonEntityNotFound,
		ports.StrictReasonFieldNotVisible:
		return true
	default:
		return false
	}
}

// strictVerificationReasonTemporary сообщает, что причина временная и допускает
// ограниченный повтор по существующей схеме backoff.
func strictVerificationReasonTemporary(reason ports.StrictVerificationReason) bool {
	switch reason {
	case ports.StrictReasonReadFailed,
		ports.StrictReasonTimeout,
		ports.StrictReasonQuota,
		ports.StrictReasonPaginationIntegrity:
		return true
	default:
		return false
	}
}

// strictVerificationReasonSite сообщает о непригодности записи SITE.
func strictVerificationReasonSite(reason ports.StrictVerificationReason) bool {
	switch reason {
	case ports.StrictReasonSiteBirthdayMissing,
		ports.StrictReasonSiteBirthdayInvalid,
		ports.StrictReasonSiteNameUnusable:
		return true
	default:
		return false
	}
}

// strictNonCompleteCoverage гарантирует, что ошибка или устойчивая/временная
// причина никогда не выставляют покрытие complete.
func strictNonCompleteCoverage(coverage ports.StrictVerificationCoverage) ports.StrictVerificationCoverage {
	if coverage == ports.StrictCoverageUnknown {
		return coverage
	}
	return ports.StrictCoverageIncomplete
}
