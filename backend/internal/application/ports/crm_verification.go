package ports

import (
	"context"

	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
)

type StrictVerificationMode string

const (
	StrictVerificationUnverified  StrictVerificationMode = ""
	StrictVerificationDayAndFull  StrictVerificationMode = "day_and_full"
	StrictVerificationDayAndTitle StrictVerificationMode = "day_and_title"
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

type CRMStrictVerificationRequest struct {
	Site                client.SiteClient
	Mode                StrictVerificationMode
	TitlePredicates     []string // только day_and_title: доказанное надмножество %title
	TitleSupersetProven bool     // без подтверждения Gate 2 — unknown
	Purpose             string   // worker|diagnostic|unknown
}

type CRMStrictVerificationResult struct {
	Coverage StrictVerificationCoverage
	Reason   StrictVerificationReason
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
}

type CRMStrictVerifier interface {
	VerifyStrict(ctx context.Context, req CRMStrictVerificationRequest) (CRMStrictVerificationResult, error)
}
