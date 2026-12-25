package ports

import (
	"context"
	"time"

	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
)

type StrictVerificationMode string

const (
	StrictVerificationUnverified  StrictVerificationMode = ""
	StrictVerificationDayAndFull  StrictVerificationMode = "day_and_full"
	StrictVerificationDayAndTitle StrictVerificationMode = "day_and_title"
)

// StrictPredicateVersion — версия алгоритма построения surname-only предикатов
// ветви B. Профиль стратегии должен быть подтверждён именно для этой версии.
const StrictPredicateVersion = 1

type StrictVerificationStage string

const (
	StrictStageInitial    StrictVerificationStage = "initial"
	StrictStageFinal      StrictVerificationStage = "final"
	StrictStageDiagnostic StrictVerificationStage = "diagnostic"
)

type StrictVerificationCoverage string

const (
	StrictCoverageComplete   StrictVerificationCoverage = "complete"
	StrictCoverageIncomplete StrictVerificationCoverage = "incomplete"
	StrictCoverageUnknown    StrictVerificationCoverage = "unknown"
)

type StrictVerificationReason string

const (
	StrictReasonNone                  StrictVerificationReason = ""
	StrictReasonPageBudgetExhausted   StrictVerificationReason = "page_budget_exhausted"
	StrictReasonReadFailed            StrictVerificationReason = "read_failed"
	StrictReasonTimeout               StrictVerificationReason = "timeout"
	StrictReasonQuota                 StrictVerificationReason = "quota"
	StrictReasonPaginationIntegrity   StrictVerificationReason = "pagination_integrity"
	StrictReasonDateFilterUnverified  StrictVerificationReason = "date_filter_unverified"
	StrictReasonTitleFilterUnverified StrictVerificationReason = "title_filter_unverified"
	StrictReasonUnsupported           StrictVerificationReason = "unsupported"
	StrictReasonAccessDenied          StrictVerificationReason = "access_denied"
	StrictReasonEntityNotFound        StrictVerificationReason = "entity_not_found"
	StrictReasonFieldNotVisible       StrictVerificationReason = "field_not_visible"
	StrictReasonSiteBirthdayMissing   StrictVerificationReason = "site_birthday_missing"
	StrictReasonSiteBirthdayInvalid   StrictVerificationReason = "site_birthday_invalid"
	StrictReasonSiteNameUnusable      StrictVerificationReason = "site_name_unusable"
)

// StrictCharacterClass — класс символов/представлений, подтверждённый профилем
// для surname-only предикатов.
type StrictCharacterClass string

const (
	StrictCharacterClassCyrillic   StrictCharacterClass = "cyrillic"
	StrictCharacterClassYo         StrictCharacterClass = "yo"
	StrictCharacterClassHyphen     StrictCharacterClass = "hyphen"
	StrictCharacterClassUnicodeNFC StrictCharacterClass = "unicode_nfc"
)

// StrictCharacterClassValid сообщает, относится ли класс к допустимым значениям
// подтверждённого профиля.
func StrictCharacterClassValid(class StrictCharacterClass) bool {
	switch class {
	case StrictCharacterClassCyrillic, StrictCharacterClassYo, StrictCharacterClassHyphen, StrictCharacterClassUnicodeNFC:
		return true
	default:
		return false
	}
}

// StrictTitleFilterSemantics — подтверждённые свойства серверного фильтра %title.
type StrictTitleFilterSemantics struct {
	Substring         bool
	OrLogic           bool
	CaseInsensitive   bool
	UnicodeNormalized bool
	YoEquivalent      bool
	HyphenLiteral     bool
}

// StrictVerificationFields — имена полей сущности, участвующих в строгой проверке.
type StrictVerificationFields struct {
	ID       string
	Title    string
	Birthday string
}

type StrictVisibilityScope string

const (
	StrictVisibilityOwnerAssumptionAll StrictVisibilityScope = "owner_assumption_all"
	StrictVisibilityVerifiedAll        StrictVisibilityScope = "verified_all"
)

func StrictVisibilityScopeValid(scope StrictVisibilityScope) bool {
	switch scope {
	case StrictVisibilityOwnerAssumptionAll, StrictVisibilityVerifiedAll:
		return true
	default:
		return false
	}
}

// StrictVerificationProfile — версионированное подтверждённое описание стратегии
// строгой проверки. Не является простым глобальным флагом.
type StrictVerificationProfile struct {
	RuleVersion      int
	PredicateVersion int
	CharacterClasses []StrictCharacterClass
	FilterSemantics  *StrictTitleFilterSemantics
	EntityTypeID     int
	Fields           StrictVerificationFields
	Visibility       StrictVisibilityScope
	VerifiedAt       time.Time
	ValidUntil       time.Time
	ReviewCondition  string
}

// StrictTitlePlan — план предикатов ветви B. Surname — нормализованная фамилия
// строгого разбора SITE (внутреннее значение, не логировать и не отдавать в HTTP).
// Predicates — готовые подстроки %title без собственных %; пустой список означает,
// что предикаты ещё не сформированы адаптером.
type StrictTitlePlan struct {
	Surname    string
	Predicates []string
	Proven     bool
}

type CRMStrictVerificationRequest struct {
	Site      client.SiteClient
	Mode      StrictVerificationMode
	Stage     StrictVerificationStage
	Profile   StrictVerificationProfile
	TitlePlan StrictTitlePlan
	// TitlePredicates оставлен для совместимости с текущим адаптером до пакета 4;
	// новый код передаёт план через TitlePlan.
	TitlePredicates []string
	// TitleSupersetProven — только внутренний результат применимости профиля;
	// НЕ принимается из пользовательского/HTTP-запроса.
	TitleSupersetProven bool
	Purpose             string // worker|diagnostic|unknown
}

type CRMStrictVerificationResult struct {
	Coverage StrictVerificationCoverage
	Reason   StrictVerificationReason
	// Mode и Stage — фактически выполненные режим и стадия проверки.
	Mode  StrictVerificationMode
	Stage StrictVerificationStage
	// Summary — факт классификации прочитанных карточек; значим для допуска
	// только при Coverage==StrictCoverageComplete, иначе частичный.
	Summary matcher.StrictSummary
	// EligibleIDs — ID подходящих карточек из прочитанного; при incomplete/unknown
	// список частичный и не разрешает запись.
	EligibleIDs     []string
	UniqueCRMID     string // заполнять ТОЛЬКО при Coverage==complete и len(EligibleIDs)==1
	RuleVersion     int    // matcher.StrictRuleVersion
	PagesRead       int
	RecordsExamined int
	UniqueRecords   int
	DuplicateRows   int
	HTTPAttempts    int
	HTTPFailures    int
	// BranchAPages/BranchBPages и BranchARecords/BranchBRecords — раздельные
	// внутренние счётчики ветвей для телеметрии и диагностики.
	BranchAPages   int
	BranchBPages   int
	BranchARecords int
	BranchBRecords int
	// PredicatesCount — число построенных предикатов ветви B без значений.
	PredicatesCount int
	// RetryAfter задаёт остаточный срок общего cooldown при Reason=quota.
	RetryAfter time.Duration
}

type CRMStrictVerifier interface {
	VerifyStrict(ctx context.Context, req CRMStrictVerificationRequest) (CRMStrictVerificationResult, error)
}
