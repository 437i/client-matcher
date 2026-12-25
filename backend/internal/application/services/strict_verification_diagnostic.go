package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
)

var ErrInvalidStrictDiagnosticSiteID = errors.New("invalid strict diagnostic site id")

// StrictVerificationDiagnosticOptions намеренно не содержит репозитория дел и
// автоссылки: диагностический двойной проход не может изменить дело или связь.
type StrictVerificationDiagnosticOptions struct {
	Clock         ports.Clock
	StrictProfile ports.StrictVerificationProfile
}

type StrictVerificationDiagnosticService struct {
	site     ports.SiteReader
	verifier ports.CRMStrictVerifier
	clock    ports.Clock
	profile  ports.StrictVerificationProfile
}

type StrictVerificationDiagnosticStageResult struct {
	Stage                string `json:"stage"`
	Mode                 string `json:"mode"`
	Coverage             string `json:"coverage"`
	Reason               string `json:"reason"`
	ClassificationReason string `json:"classification_reason"`
	RuleVersion          int    `json:"rule_version"`
	PredicateVersion     int    `json:"predicate_version"`
	PredicatesCount      int    `json:"predicates_count"`
	PagesRead            int    `json:"pages_read"`
	RecordsExamined      int    `json:"records_examined"`
	UniqueRecords        int    `json:"unique_records"`
	DuplicateRows        int    `json:"duplicate_rows"`
	EligibleCount        int    `json:"eligible_count"`
	CompetingCount       int    `json:"competing_count"`
	HTTPAttempts         int    `json:"http_attempts"`
	HTTPFailures         int    `json:"http_failures"`
	BranchAPages         int    `json:"branch_a_pages"`
	BranchARecords       int    `json:"branch_a_records"`
	BranchBPages         int    `json:"branch_b_pages"`
	BranchBRecords       int    `json:"branch_b_records"`
	DurationMs           int64  `json:"duration_ms"`
}

// StrictVerificationDiagnosticResult содержит только безопасные агрегаты без
// фамилии, имени, даты рождения, ID и содержимого фильтров.
type StrictVerificationDiagnosticResult struct {
	Stages      []StrictVerificationDiagnosticStageResult `json:"stages"`
	PlanChanged bool                                      `json:"plan_changed"`
}

func NewStrictVerificationDiagnosticService(site ports.SiteReader, verifier ports.CRMStrictVerifier, opts StrictVerificationDiagnosticOptions) (*StrictVerificationDiagnosticService, error) {
	if site == nil {
		return nil, fmt.Errorf("strict diagnostic site reader is required")
	}
	if verifier == nil {
		return nil, fmt.Errorf("strict diagnostic verifier is required")
	}
	clock := opts.Clock
	if clock == nil {
		clock = ports.SystemClock{}
	}
	return &StrictVerificationDiagnosticService{
		site:     site,
		verifier: verifier,
		clock:    clock,
		profile:  opts.StrictProfile,
	}, nil
}

// Run выполняет два чтения SITE и две строгие проверки (initial и final) без
// записи связи и без изменения дела.
func (s *StrictVerificationDiagnosticService) Run(ctx context.Context, siteID int64) (StrictVerificationDiagnosticResult, error) {
	var result StrictVerificationDiagnosticResult
	if siteID <= 0 {
		return result, ErrInvalidStrictDiagnosticSiteID
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	initialSite, err := s.site.GetByID(ctx, siteID)
	if err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	initialStage, initialPlan, err := s.runDiagnosticStage(ctx, initialSite, ports.StrictStageInitial)
	if err != nil {
		return result, err
	}
	result.Stages = append(result.Stages, initialStage)
	if err := ctx.Err(); err != nil {
		return result, err
	}
	freshSite, err := s.site.GetByID(ctx, siteID)
	if err != nil {
		return result, err
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	finalStage, finalPlan, err := s.runDiagnosticStage(ctx, freshSite, ports.StrictStageFinal)
	if err != nil {
		return result, err
	}
	result.Stages = append(result.Stages, finalStage)
	result.PlanChanged = strictDiagnosticPlanChanged(initialPlan, finalPlan)
	return result, nil
}

func (s *StrictVerificationDiagnosticService) runDiagnosticStage(ctx context.Context, site client.SiteClient, stage ports.StrictVerificationStage) (StrictVerificationDiagnosticStageResult, *strictVerificationPlan, error) {
	started := time.Now()
	outcome := buildStrictVerificationPlan(s.profile, site, stage, s.clock.Now(), "diagnostic")
	if outcome.Plan == nil {
		return strictDiagnosticStageResult(stage, outcome.Unknown, time.Since(started)), nil, nil
	}
	plan := outcome.Plan
	verifyResult, err := s.verifier.VerifyStrict(ctx, plan.Request)
	if err != nil {
		return StrictVerificationDiagnosticStageResult{}, nil, err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return StrictVerificationDiagnosticStageResult{}, nil, ctxErr
	}
	normalizeStrictVerificationResult(&verifyResult, plan.Request)
	return strictDiagnosticStageResult(stage, verifyResult, time.Since(started)), plan, nil
}

func strictDiagnosticStageResult(stage ports.StrictVerificationStage, result ports.CRMStrictVerificationResult, elapsed time.Duration) StrictVerificationDiagnosticStageResult {
	mode := result.Mode
	if mode == "" {
		mode = ports.StrictVerificationDayAndTitle
	}
	ruleVersion := result.RuleVersion
	if ruleVersion == 0 {
		ruleVersion = matcher.StrictRuleVersion
	}
	return StrictVerificationDiagnosticStageResult{
		Stage:                string(stage),
		Mode:                 string(mode),
		Coverage:             string(result.Coverage),
		Reason:               string(result.Reason),
		ClassificationReason: string(result.Summary.Reason),
		RuleVersion:          ruleVersion,
		PredicateVersion:     ports.StrictPredicateVersion,
		PredicatesCount:      result.PredicatesCount,
		PagesRead:            result.PagesRead,
		RecordsExamined:      result.RecordsExamined,
		UniqueRecords:        result.UniqueRecords,
		DuplicateRows:        result.DuplicateRows,
		EligibleCount:        result.Summary.EligibleCount,
		CompetingCount:       result.Summary.CompetingCount,
		HTTPAttempts:         result.HTTPAttempts,
		HTTPFailures:         result.HTTPFailures,
		BranchAPages:         result.BranchAPages,
		BranchARecords:       result.BranchARecords,
		BranchBPages:         result.BranchBPages,
		BranchBRecords:       result.BranchBRecords,
		DurationMs:           elapsed.Milliseconds(),
	}
}

func strictDiagnosticPlanChanged(initial, fresh *strictVerificationPlan) bool {
	if initial == nil || fresh == nil {
		return initial != fresh
	}
	return !sameStrictVerificationPlan(initial, fresh)
}
