package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
)

const (
	caseIdleWait                  = 5 * time.Second
	caseFinishTimeout             = 5 * time.Second
	caseQuotaDefaultRetry         = 60 * time.Second
	caseMaxAttemptsLimit          = 10
	caseLogCategoryDomain         = "domain"
	caseLogCategoryTechnical      = "technical"
	caseDefaultSourceKey          = "site"
	caseDefaultVerificationMaxAge = 60 * time.Second

	caseStateRetryWait     = "retry_wait"
	caseStateNeedsReview   = "needs_review"
	caseStateNoCandidates  = "no_candidates"
	caseStateInsufficient  = "insufficient_data"
	caseStateSearchFailed  = "search_failed"
	caseStateLinked        = "linked"
	caseSearchStatusFailed = "failed"
	caseReasonSourceError  = "source_error"
	caseReasonTimeout      = "timeout"
	caseReasonCandidates   = "candidates_require_review"
	caseReasonReadFailed   = "search_read_failed"
	caseReasonPageBudget   = "search_page_budget_exceeded"

	caseReasonVerificationUnsupported  = "verification_unsupported"
	caseReasonVerificationFailed       = "verification_failed"
	caseReasonVerificationUnknown      = "verification_unknown"
	caseReasonVerificationInconsistent = "verification_inconsistent"
	caseReasonVerificationStale        = "verification_stale"
	caseReasonManualOnly               = "manual_only"
	caseReasonWouldAutoLink            = "would_auto_link"
	caseReasonSiteIDOccupied           = "site_id_occupied"
	caseReasonCRMIDOccupied            = "crm_id_occupied"
	caseReasonPairRevoked              = "pair_revoked"
	caseReasonAutoWritePaused          = "auto_write_paused"
)

type CaseOptions struct {
	Owner              string
	Lease              time.Duration
	Timeout            time.Duration
	MaxAttempts        int
	BackoffBase        time.Duration
	BackoffMax         time.Duration
	IdleWait           time.Duration
	VerificationMaxAge time.Duration
	Verifier           ports.CRMStrictVerifier
	Safety             ports.CaseSafetyRepo
	SourceKey          string
	AutoLinkEnabled    bool
	AutoLinker         ports.CaseAutoLinkRepo
	// StrictProfile — подтверждённый профиль стратегии day_and_title. Нулевое
	// значение означает отсутствие профиля и ведёт в ручной путь.
	StrictProfile ports.StrictVerificationProfile
}

type CaseService struct {
	search          *ClientSearchService
	repo            ports.CaseRepo
	clock           ports.Clock
	logger          *slog.Logger
	opts            CaseOptions
	verifier        ports.CRMStrictVerifier
	safety          ports.CaseSafetyRepo
	sourceKey       string
	autoLinkEnabled bool
	autoLinker      ports.CaseAutoLinkRepo
	strictProfile   ports.StrictVerificationProfile
}

func NewCaseService(search *ClientSearchService, repo ports.CaseRepo, clock ports.Clock, logger *slog.Logger, opts CaseOptions) (*CaseService, error) {
	if search == nil {
		return nil, fmt.Errorf("case search service is required")
	}
	if repo == nil {
		return nil, fmt.Errorf("case repository is required")
	}
	if clock == nil {
		return nil, fmt.Errorf("case clock is required")
	}
	if strings.TrimSpace(opts.Owner) == "" {
		return nil, fmt.Errorf("case owner is required")
	}
	if opts.Lease <= 0 {
		return nil, fmt.Errorf("case lease must be positive")
	}
	if opts.Timeout <= 0 {
		return nil, fmt.Errorf("case timeout must be positive")
	}
	if opts.Lease <= opts.Timeout {
		return nil, fmt.Errorf("case lease must exceed timeout")
	}
	if opts.MaxAttempts < 1 || opts.MaxAttempts > caseMaxAttemptsLimit {
		return nil, fmt.Errorf("case max attempts must be between 1 and %d", caseMaxAttemptsLimit)
	}
	if opts.BackoffBase <= 0 {
		return nil, fmt.Errorf("case backoff base must be positive")
	}
	if opts.BackoffMax < opts.BackoffBase {
		return nil, fmt.Errorf("case backoff max must not be less than base")
	}
	if opts.IdleWait < 0 {
		return nil, fmt.Errorf("case idle wait must not be negative")
	}
	if opts.IdleWait == 0 {
		opts.IdleWait = caseIdleWait
	}
	if opts.VerificationMaxAge < 0 {
		return nil, fmt.Errorf("case verification max age must not be negative")
	}
	if opts.VerificationMaxAge == 0 {
		opts.VerificationMaxAge = caseDefaultVerificationMaxAge
	}
	if logger == nil {
		logger = slog.Default()
	}
	sourceKey := strings.TrimSpace(opts.SourceKey)
	if sourceKey == "" {
		sourceKey = caseDefaultSourceKey
	}
	if opts.AutoLinkEnabled && opts.AutoLinker == nil {
		return nil, fmt.Errorf("auto link enabled requires auto linker")
	}
	return &CaseService{
		search:          search,
		repo:            repo,
		clock:           clock,
		logger:          logger,
		opts:            opts,
		verifier:        opts.Verifier,
		safety:          opts.Safety,
		sourceKey:       sourceKey,
		autoLinkEnabled: opts.AutoLinkEnabled,
		autoLinker:      opts.AutoLinker,
		strictProfile:   opts.StrictProfile,
	}, nil
}

// Run блокируется до отмены ctx. При пустой очереди ждёт IdleWait.
func (s *CaseService) Run(ctx context.Context) {
	for {
		if ctx.Err() != nil {
			return
		}
		processed, err := s.ProcessNext(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.logger.Warn("matching case processing failed", "category", caseErrorCategory(err))
		} else if processed {
			continue
		}
		timer := time.NewTimer(s.opts.IdleWait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

type caseProcessOutcome struct {
	result             ports.CaseResult
	category           string
	completed          bool
	finish             bool
	linked             bool
	release            bool
	releaseNextAttempt *time.Time
	err                error
}

func caseFinishOutcome(result ports.CaseResult, category string) caseProcessOutcome {
	return caseProcessOutcome{result: result, category: category, completed: true, finish: true}
}

// ProcessNext захватывает одно готовое дело и сохраняет результат классификации.
func (s *CaseService) ProcessNext(ctx context.Context) (bool, error) {
	claimed, lease, err := s.repo.ClaimCase(ctx, s.opts.Owner, s.opts.Lease)
	if err != nil {
		if errors.Is(err, ports.ErrCaseNotFound) {
			return false, nil
		}
		return false, err
	}

	outcome := s.processCase(ctx, claimed, lease)
	if !outcome.completed || ctx.Err() != nil {
		return true, nil
	}
	if outcome.err != nil {
		return true, outcome.err
	}
	if outcome.release {
		if releaser, ok := s.repo.(ports.CaseLeaseReleaser); ok {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), caseFinishTimeout)
			defer cancel()
			if err := releaser.ReleaseCase(releaseCtx, claimed.SiteID, lease, outcome.releaseNextAttempt); err != nil {
				if errors.Is(err, ports.ErrLeaseLost) {
					return true, nil
				}
				return true, err
			}
			s.logCaseReleased(claimed, outcome.category)
			return true, nil
		}
		// Репозиторий без ReleaseCase сохраняет прежнюю политику повторов.
		outcome.finish = true
	}
	if !outcome.finish {
		if outcome.linked {
			s.logCaseProcessed(claimed, outcome.result, outcome.category)
		}
		return true, nil
	}

	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), caseFinishTimeout)
	defer cancel()
	if err := s.repo.FinishCase(finishCtx, claimed.SiteID, lease, outcome.result); err != nil {
		if errors.Is(err, ports.ErrLeaseLost) {
			return true, nil
		}
		return true, err
	}
	s.logCaseProcessed(claimed, outcome.result, outcome.category)
	return true, nil
}

func (s *CaseService) logCaseProcessed(claimed ports.MatchingCase, result ports.CaseResult, category string) {
	s.logger.Info("matching case processed",
		"state", result.State,
		"reason", caseReasonValue(result.ReasonCode),
		"attempt", claimed.AttemptCount+1,
		"category", category,
	)
}

func (s *CaseService) logCaseReleased(claimed ports.MatchingCase, category string) {
	s.logger.Info("matching case released",
		"reason", "verification_quota",
		"attempt", claimed.AttemptCount,
		"category", category,
	)
}

func strictQuotaReleaseOutcome(result ports.CaseResult, category string, now time.Time, retryAfter time.Duration, fallback *time.Time) caseProcessOutcome {
	next := now.Add(caseQuotaDefaultRetry)
	if retryAfter > 0 {
		next = now.Add(retryAfter)
	} else if fallback != nil {
		next = *fallback
	}
	return caseProcessOutcome{
		result:             result,
		category:           category,
		completed:          true,
		release:            true,
		releaseNextAttempt: &next,
	}
}

func (s *CaseService) processCase(parent context.Context, claimed ports.MatchingCase, lease ports.Lease) caseProcessOutcome {
	opCtx, cancel := context.WithTimeout(parent, s.opts.Timeout)
	defer cancel()

	result, err := s.search.SearchSiteCandidates(opCtx, claimed.SiteID)
	if parent.Err() != nil {
		return caseProcessOutcome{}
	}
	now := s.clock.Now()
	if err != nil {
		switch {
		case errors.Is(err, client.ErrSiteNotFound):
			return caseFinishOutcome(caseDomainInsufficient("site_not_found"), caseLogCategoryDomain)
		case errors.Is(err, client.ErrInvalidSourceData):
			return caseFinishOutcome(caseDomainInsufficient("site_invalid_data"), caseLogCategoryDomain)
		default:
			reason := caseSourceErrorReason(err)
			return caseFinishOutcome(s.technicalResult(claimed, now, reason, caseSearchStatusFailed), caseLogCategoryTechnical)
		}
	}
	if result == nil {
		return caseFinishOutcome(s.technicalResult(claimed, now, caseReasonSourceError, caseSearchStatusFailed), caseLogCategoryTechnical)
	}
	switch result.SearchStatus {
	case SiteCandidateSearchPartial:
		reason := caseReasonSourceError
		switch result.SearchReason {
		case SiteCandidateSearchReadFailed:
			reason = caseReasonReadFailed
		case SiteCandidateSearchPageBudget:
			reason = caseReasonPageBudget
		}
		return caseFinishOutcome(s.technicalResult(claimed, now, reason, string(SiteCandidateSearchPartial)), caseLogCategoryTechnical)
	case SiteCandidateSearchCompleted, SiteCandidateSearchNotPerformed:
		if !needsStrictVerification(result) {
			return caseFinishOutcome(classifyDomainSearch(result, now), caseLogCategoryDomain)
		}
		return s.verifyStrictAndClassify(opCtx, parent, claimed, lease, result, now)
	default:
		return caseFinishOutcome(s.technicalResult(claimed, now, caseReasonSourceError, caseSearchStatusFailed), caseLogCategoryTechnical)
	}
}

func (s *CaseService) verifyStrictAndClassify(ctx, parent context.Context, claimed ports.MatchingCase, lease ports.Lease, search *SiteCandidateSearchResult, now time.Time) caseProcessOutcome {
	base := strictVerificationBase(search, now)
	outcome := buildStrictVerificationPlan(s.strictProfile, search.SiteClient, ports.StrictStageInitial, now, "worker")
	if outcome.Plan == nil {
		result, _ := classifyStrictVerification(ctx, base, outcome.Unknown, nil, s.strictClassifyOptions(claimed, now, s.autoLinkEnabled))
		return caseFinishOutcome(result, caseLogCategoryDomain)
	}
	if s.verifier == nil {
		return caseFinishOutcome(classifyVerificationUnsupported(base), caseLogCategoryDomain)
	}
	plan := outcome.Plan
	verifyResult, verifyErr := s.verifier.VerifyStrict(ctx, plan.Request)
	if parent.Err() != nil {
		return caseProcessOutcome{}
	}
	normalizeStrictVerificationResult(&verifyResult, plan.Request)
	if strictVerificationModeMismatch(verifyResult, plan.Request) {
		verifyResult.Coverage = ports.StrictCoverageUnknown
		verifyResult.Reason = ports.StrictReasonUnsupported
	}
	opts := s.strictClassifyOptions(claimed, now, s.autoLinkEnabled)
	opts.mode, opts.stage = plan.Request.Mode, plan.Request.Stage
	result, autoLinkCRMID := classifyStrictVerification(ctx, base, verifyResult, verifyErr, opts)
	category := caseLogCategoryDomain
	if verifyErr != nil || verifyResult.Coverage == ports.StrictCoverageIncomplete {
		category = caseLogCategoryTechnical
	}
	if verifyErr == nil && verifyResult.Reason == ports.StrictReasonQuota && verifyResult.RetryAfter > 0 {
		return strictQuotaReleaseOutcome(result, category, s.clock.Now(), verifyResult.RetryAfter, result.NextAttemptAt)
	}
	if autoLinkCRMID == "" {
		return caseFinishOutcome(result, category)
	}
	return s.finalizeAutoLink(ctx, parent, claimed, lease, result, autoLinkCRMID, plan)
}

func (s *CaseService) strictClassifyOptions(claimed ports.MatchingCase, now time.Time, autoLinkEnabled bool) strictVerificationClassifyOptions {
	return strictVerificationClassifyOptions{
		attempt:         claimed.AttemptCount + 1,
		maxAttempts:     s.opts.MaxAttempts,
		backoffBase:     s.opts.BackoffBase,
		backoffMax:      s.opts.BackoffMax,
		now:             now,
		siteID:          claimed.SiteID,
		sourceKey:       s.sourceKey,
		safety:          s.safety,
		autoLinkEnabled: autoLinkEnabled,
		mode:            ports.StrictVerificationDayAndTitle,
		stage:           ports.StrictStageInitial,
	}
}

// finalizeAutoLink повторно читает SITE, заново строит план и строго проверяет CRM непосредственно перед записью.
func (s *CaseService) finalizeAutoLink(ctx, parent context.Context, claimed ports.MatchingCase, lease ports.Lease, admitted ports.CaseResult, crmID string, initialPlan *strictVerificationPlan) caseProcessOutcome {
	attemptStartedAt := s.clock.Now()
	freshSite, err := s.search.SiteByID(ctx, claimed.SiteID)
	if parent.Err() != nil {
		return caseProcessOutcome{}
	}
	if err != nil {
		switch {
		case errors.Is(err, client.ErrSiteNotFound):
			return caseFinishOutcome(caseDomainInsufficient("site_not_found"), caseLogCategoryDomain)
		case errors.Is(err, client.ErrInvalidSourceData):
			return caseFinishOutcome(caseDomainInsufficient("site_invalid_data"), caseLogCategoryDomain)
		default:
			return caseFinishOutcome(s.technicalResult(claimed, s.clock.Now(), caseSourceErrorReason(err), caseSearchStatusFailed), caseLogCategoryTechnical)
		}
	}
	planNow := s.clock.Now()
	outcome := buildStrictVerificationPlan(s.strictProfile, freshSite, ports.StrictStageFinal, planNow, "worker")
	if outcome.Plan == nil {
		freshResult, _ := classifyStrictVerification(ctx, admitted, outcome.Unknown, nil, s.strictClassifyOptions(claimed, s.clock.Now(), true))
		freshResult.ShadowAutoLink = nil
		return caseFinishOutcome(freshResult, caseLogCategoryDomain)
	}
	freshPlan := outcome.Plan
	if !sameStrictVerificationPlan(initialPlan, freshPlan) {
		freshResult := admitted
		freshResult.State = caseStateNeedsReview
		freshResult.ReasonCode = caseStringPtr(caseReasonVerificationInconsistent)
		freshResult.ShadowAutoLink = nil
		freshResult.NextAttemptAt = nil
		return caseFinishOutcome(freshResult, caseLogCategoryDomain)
	}
	if s.verifier == nil {
		return caseFinishOutcome(classifyVerificationUnsupported(admitted), caseLogCategoryDomain)
	}
	verifyResult, verifyErr := s.verifier.VerifyStrict(ctx, freshPlan.Request)
	if parent.Err() != nil {
		return caseProcessOutcome{}
	}
	normalizeStrictVerificationResult(&verifyResult, freshPlan.Request)
	if strictVerificationModeMismatch(verifyResult, freshPlan.Request) {
		verifyResult.Coverage = ports.StrictCoverageUnknown
		verifyResult.Reason = ports.StrictReasonUnsupported
	}
	classifyNow := s.clock.Now()
	opts := s.strictClassifyOptions(claimed, classifyNow, true)
	opts.mode = freshPlan.Request.Mode
	opts.stage = freshPlan.Request.Stage
	freshResult, freshCRMID := classifyStrictVerification(ctx, admitted, verifyResult, verifyErr, opts)
	category := caseLogCategoryDomain
	if verifyErr != nil || verifyResult.Coverage == ports.StrictCoverageIncomplete {
		category = caseLogCategoryTechnical
	}
	if verifyErr == nil && verifyResult.Reason == ports.StrictReasonQuota && verifyResult.RetryAfter > 0 {
		freshResult.ShadowAutoLink = nil
		return strictQuotaReleaseOutcome(freshResult, category, s.clock.Now(), verifyResult.RetryAfter, freshResult.NextAttemptAt)
	}
	if freshCRMID == "" {
		freshResult.ShadowAutoLink = nil
		return caseFinishOutcome(freshResult, category)
	}
	if freshCRMID != crmID {
		freshResult.State = caseStateNeedsReview
		freshResult.ReasonCode = caseStringPtr(caseReasonVerificationInconsistent)
		freshResult.ShadowAutoLink = nil
		freshResult.NextAttemptAt = nil
		return caseFinishOutcome(freshResult, caseLogCategoryDomain)
	}
	freshResult.ReasonCode = nil
	freshResult.ShadowAutoLink = nil
	checkNow := s.clock.Now()
	if checkNow.Sub(attemptStartedAt) > s.opts.VerificationMaxAge {
		state, next := caseRetryState(claimed.AttemptCount+1, s.opts.MaxAttempts, checkNow, s.opts.BackoffBase, s.opts.BackoffMax)
		freshResult.State = state
		freshResult.ReasonCode = caseStringPtr(caseReasonVerificationStale)
		freshResult.NextAttemptAt = next
		return caseFinishOutcome(freshResult, caseLogCategoryTechnical)
	}
	if s.autoLinker == nil {
		return caseAutoLinkRejected(freshResult, caseReasonAutoWritePaused)
	}
	if !strictProfileApplicable(s.strictProfile, s.clock.Now()) {
		freshResult.State = caseStateNeedsReview
		freshResult.ReasonCode = caseStringPtr(caseReasonVerificationUnknown)
		freshResult.ShadowAutoLink = nil
		freshResult.NextAttemptAt = nil
		return caseFinishOutcome(freshResult, caseLogCategoryDomain)
	}
	_, err = s.autoLinker.SaveLink(ctx, ports.LinkWrite{
		Decision: link.Decision{
			CRMID:       crmID,
			SiteID:      claimed.SiteID,
			RuleVersion: matcher.StrictRuleVersion,
		},
		AutomaticLease: &lease,
		SourceKey:      s.sourceKey,
	})
	if err == nil {
		freshResult.State = caseStateLinked
		freshResult.ReasonCode = nil
		freshResult.ShadowAutoLink = nil
		return caseProcessOutcome{result: freshResult, category: caseLogCategoryDomain, completed: true, linked: true}
	}
	switch {
	case errors.Is(err, ports.ErrLeaseLost):
		return caseProcessOutcome{completed: true}
	case errors.Is(err, ports.ErrAutomaticBlocked):
		return caseAutoLinkRejected(freshResult, caseReasonAutoWritePaused)
	case errors.Is(err, ports.ErrRevokedPair):
		return caseAutoLinkRejected(freshResult, caseReasonPairRevoked)
	case errors.Is(err, link.ErrSiteAlreadyLinked):
		return caseAutoLinkRejected(freshResult, caseReasonSiteIDOccupied)
	case errors.Is(err, link.ErrCRMAlreadyLinked):
		return caseAutoLinkRejected(freshResult, caseReasonCRMIDOccupied)
	}
	if parent.Err() != nil {
		return caseProcessOutcome{}
	}
	return caseProcessOutcome{result: freshResult, category: caseLogCategoryDomain, completed: true, err: err}
}

func caseAutoLinkRejected(result ports.CaseResult, reason string) caseProcessOutcome {
	result.State = caseStateNeedsReview
	result.ReasonCode = caseStringPtr(reason)
	result.ShadowAutoLink = nil
	return caseFinishOutcome(result, caseLogCategoryDomain)
}

func (s *CaseService) technicalResult(claimed ports.MatchingCase, now time.Time, reason, searchStatus string) ports.CaseResult {
	state, next := caseRetryState(claimed.AttemptCount+1, s.opts.MaxAttempts, now, s.opts.BackoffBase, s.opts.BackoffMax)
	return ports.CaseResult{
		State:         state,
		ReasonCode:    caseStringPtr(reason),
		SearchStatus:  caseStringPtr(searchStatus),
		CandidateIDs:  nil,
		NextAttemptAt: next,
	}
}

func caseRetryState(attempt, maxAttempts int, now time.Time, backoffBase, backoffMax time.Duration) (string, *time.Time) {
	if attempt < maxAttempts {
		next := now.Add(caseBackoffDelay(backoffBase, backoffMax, attempt))
		return caseStateRetryWait, &next
	}
	return caseStateSearchFailed, nil
}

func caseSourceErrorReason(err error) string {
	switch {
	case errors.Is(err, ports.ErrSiteSourceUnavailable):
		return "site_unavailable"
	case errors.Is(err, ports.ErrCRMSourceUnavailable):
		return "search_unavailable"
	case errors.Is(err, ports.ErrCRMSourceInvalidResponse):
		return "search_invalid_response"
	case errors.Is(err, ports.ErrCRMSearchFailed):
		return "search_failed"
	case errors.Is(err, context.DeadlineExceeded):
		return caseReasonTimeout
	default:
		return caseReasonSourceError
	}
}

func caseErrorCategory(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "storage"
	}
}

func caseDomainInsufficient(reason string) ports.CaseResult {
	return ports.CaseResult{
		State:        caseStateInsufficient,
		ReasonCode:   caseStringPtr(reason),
		SearchStatus: caseStringPtr(string(SiteCandidateSearchNotPerformed)),
	}
}

func classifyDomainSearch(result *SiteCandidateSearchResult, now time.Time) ports.CaseResult {
	status := string(result.SearchStatus)
	completed := result.SearchStatus == SiteCandidateSearchCompleted
	insufficient := func(reason string) ports.CaseResult {
		res := ports.CaseResult{
			State:        caseStateInsufficient,
			ReasonCode:   caseStringPtr(reason),
			SearchStatus: caseStringPtr(status),
		}
		if completed {
			res.SearchCompletedAt = caseTimePtr(now)
			res.CandidateIDs = caseCandidateSnapshot(result.Candidates)
			res.CandidateCount = len(res.CandidateIDs)
		}
		return res
	}

	if len(client.TokenizeSearchQuery(result.SiteClient.FullName)) == 0 || result.SearchReason == SiteCandidateSearchNoName {
		return caseDomainInsufficient("site_name_missing")
	}
	if utf8.RuneCountInString(strings.TrimSpace(result.SiteClient.FullName)) < 2 || result.SearchReason == SiteCandidateSearchTooShort {
		return caseDomainInsufficient("site_name_too_short")
	}
	if result.SiteClient.UnstructuredName != "" {
		return insufficient("site_name_unstructured")
	}
	if result.SiteClient.Birthday == nil {
		return insufficient("site_birthday_missing")
	}
	if !completed {
		return insufficient("site_data_insufficient")
	}

	snapshot := caseCandidateSnapshot(result.Candidates)
	completedAt := now
	if len(snapshot) == 0 {
		return ports.CaseResult{
			State:             caseStateNoCandidates,
			SearchStatus:      caseStringPtr(status),
			SearchCompletedAt: &completedAt,
			CandidateIDs:      snapshot,
			CandidateCount:    0,
		}
	}
	return ports.CaseResult{
		State:             caseStateNeedsReview,
		ReasonCode:        caseStringPtr(caseReasonCandidates),
		SearchStatus:      caseStringPtr(status),
		SearchCompletedAt: &completedAt,
		CandidateIDs:      snapshot,
		CandidateCount:    len(snapshot),
	}
}

func caseCandidateSnapshot(candidates []client.CRMClient) []string {
	ids := make([]string, 0, min(searchLimit, len(candidates)))
	for _, candidate := range candidates {
		if len(ids) == searchLimit {
			break
		}
		id := strings.TrimSpace(candidate.ID)
		if id == "" {
			continue
		}
		ids = append(ids, id)
	}
	return ids
}

type strictVerificationClassifyOptions struct {
	manual          bool
	attempt         int
	maxAttempts     int
	backoffBase     time.Duration
	backoffMax      time.Duration
	now             time.Time
	siteID          int64
	sourceKey       string
	safety          ports.CaseSafetyRepo
	autoLinkEnabled bool
	mode            ports.StrictVerificationMode
	stage           ports.StrictVerificationStage
}

func sameStrictVerificationPlan(initial, fresh *strictVerificationPlan) bool {
	if initial == nil || fresh == nil {
		return false
	}
	return initial.Surname == fresh.Surname && initial.Birthday == fresh.Birthday
}

func strictVerificationBase(result *SiteCandidateSearchResult, now time.Time) ports.CaseResult {
	snapshot := caseCandidateSnapshot(result.Candidates)
	completedAt := now
	return ports.CaseResult{
		SearchStatus:      caseStringPtr(string(SiteCandidateSearchCompleted)),
		SearchCompletedAt: &completedAt,
		CandidateIDs:      snapshot,
		CandidateCount:    len(snapshot),
	}
}

func needsStrictVerification(result *SiteCandidateSearchResult) bool {
	if result == nil || result.SearchStatus != SiteCandidateSearchCompleted {
		return false
	}
	if len(client.TokenizeSearchQuery(result.SiteClient.FullName)) == 0 || result.SearchReason == SiteCandidateSearchNoName {
		return false
	}
	if utf8.RuneCountInString(strings.TrimSpace(result.SiteClient.FullName)) < 2 || result.SearchReason == SiteCandidateSearchTooShort {
		return false
	}
	if result.SiteClient.UnstructuredName != "" {
		return false
	}
	if result.SiteClient.Birthday == nil {
		return false
	}
	return len(caseCandidateSnapshot(result.Candidates)) > 0
}

func classifyVerificationUnsupported(base ports.CaseResult) ports.CaseResult {
	status := string(ports.StrictCoverageUnknown)
	base.State = caseStateNeedsReview
	base.ReasonCode = caseStringPtr(caseReasonVerificationUnsupported)
	base.VerificationStatus = &status
	base.VerificationCheckedCount = 0
	base.EligibleCount = 0
	return base
}

func setVerificationFields(result *ports.CaseResult, verifyResult ports.CRMStrictVerificationResult, coverage ports.StrictVerificationCoverage) {
	status := string(coverage)
	result.VerificationStatus = &status
	result.VerificationCheckedCount = verifyResult.UniqueRecords
	result.EligibleCount = verifyResult.Summary.EligibleCount
}

func classifyStrictVerification(ctx context.Context, base ports.CaseResult, verifyResult ports.CRMStrictVerificationResult, verifyErr error, opts strictVerificationClassifyOptions) (ports.CaseResult, string) {
	normalizeClassifyResult(&verifyResult, opts)
	reason := verifyResult.Reason
	coverage := verifyResult.Coverage

	// Непригодность SITE сохраняет семантику insufficient_data без повтора
	// независимо от ошибки или переданного покрытия.
	if strictVerificationReasonSite(reason) {
		result := base
		setVerificationFields(&result, verifyResult, ports.StrictCoverageUnknown)
		result.State = caseStateInsufficient
		if reason == ports.StrictReasonSiteBirthdayMissing {
			result.ReasonCode = caseStringPtr("site_birthday_missing")
		} else {
			result.ReasonCode = caseStringPtr("site_data_insufficient")
		}
		result.NextAttemptAt = nil
		result.ShadowAutoLink = nil
		return result, ""
	}

	// Устойчивая причина никогда не повторяется и не допускает положительный путь,
	// даже при ошибке verifier или переданном complete.
	if strictVerificationReasonDurable(reason) {
		result := base
		setVerificationFields(&result, verifyResult, strictNonCompleteCoverage(coverage))
		result.State = caseStateNeedsReview
		result.ReasonCode = caseStringPtr(verificationReasonCode(reason, caseReasonVerificationUnknown))
		result.NextAttemptAt = nil
		result.ShadowAutoLink = nil
		return result, ""
	}

	// Временная причина или ошибка verifier: ограниченный повтор, но не complete.
	if verifyErr != nil || strictVerificationReasonTemporary(reason) {
		result := base
		setVerificationFields(&result, verifyResult, strictNonCompleteCoverage(coverage))
		fallback := caseReasonVerificationUnknown
		if verifyErr != nil {
			fallback = caseReasonVerificationFailed
		}
		result.ReasonCode = caseStringPtr(verificationReasonCode(reason, fallback))
		applyVerificationRetryState(&result, opts)
		return result, ""
	}

	effective := coverage
	if effective == "" {
		effective = ports.StrictCoverageUnknown
	}
	switch effective {
	case ports.StrictCoverageComplete:
		return classifyCompleteStrictVerification(ctx, base, verifyResult, opts)
	case ports.StrictCoverageIncomplete:
		result := base
		setVerificationFields(&result, verifyResult, ports.StrictCoverageIncomplete)
		result.ReasonCode = caseStringPtr(verificationReasonCode(reason, caseReasonVerificationFailed))
		applyVerificationRetryState(&result, opts)
		return result, ""
	default:
		result := base
		setVerificationFields(&result, verifyResult, ports.StrictCoverageUnknown)
		result.State = caseStateNeedsReview
		result.ReasonCode = caseStringPtr(verificationReasonCode(reason, caseReasonVerificationUnknown))
		result.NextAttemptAt = nil
		result.ShadowAutoLink = nil
		return result, ""
	}
}

func normalizeClassifyResult(verifyResult *ports.CRMStrictVerificationResult, opts strictVerificationClassifyOptions) {
	if verifyResult.Mode == "" && opts.mode != "" {
		verifyResult.Mode = opts.mode
	}
	if verifyResult.Stage == "" && opts.stage != "" {
		verifyResult.Stage = opts.stage
	}
}

func applyVerificationRetryState(result *ports.CaseResult, opts strictVerificationClassifyOptions) {
	if opts.manual {
		result.State = caseStateSearchFailed
		result.NextAttemptAt = nil
		return
	}
	result.State, result.NextAttemptAt = caseRetryState(opts.attempt, opts.maxAttempts, opts.now, opts.backoffBase, opts.backoffMax)
}

func verificationReasonCode(reason ports.StrictVerificationReason, fallback string) string {
	if reason == "" {
		return fallback
	}
	return "verification_" + string(reason)
}

func classifyCompleteStrictVerification(ctx context.Context, base ports.CaseResult, verifyResult ports.CRMStrictVerificationResult, opts strictVerificationClassifyOptions) (ports.CaseResult, string) {
	result := base
	setVerificationFields(&result, verifyResult, ports.StrictCoverageComplete)
	summary := verifyResult.Summary
	if !summary.Admitted {
		reason := string(summary.Reason)
		if reason == "" {
			reason = string(matcher.ReasonNoEligibleCandidate)
		}
		result.State = caseStateNeedsReview
		result.ReasonCode = caseStringPtr(reason)
		return result, ""
	}
	if summary.EligibleCount != 1 || summary.CompetingCount != 0 || len(verifyResult.EligibleIDs) != 1 ||
		verifyResult.UniqueCRMID == "" || verifyResult.UniqueCRMID != verifyResult.EligibleIDs[0] {
		result.State = caseStateNeedsReview
		result.ReasonCode = caseStringPtr(caseReasonVerificationInconsistent)
		return result, ""
	}
	if opts.manual {
		result.State = caseStateNeedsReview
		result.ReasonCode = caseStringPtr(caseReasonManualOnly)
		return result, ""
	}
	return classifyAdmittedShadow(ctx, result, verifyResult, opts)
}

func classifyAdmittedShadow(ctx context.Context, result ports.CaseResult, verifyResult ports.CRMStrictVerificationResult, opts strictVerificationClassifyOptions) (ports.CaseResult, string) {
	result.State = caseStateNeedsReview
	if opts.safety == nil {
		result.ReasonCode = caseStringPtr(caseReasonAutoWritePaused)
		return result, ""
	}
	crmOccupied, siteOccupied, err := opts.safety.LookupBySourceIDs(ctx, verifyResult.UniqueCRMID, opts.siteID)
	if err != nil {
		result.ReasonCode = caseStringPtr(caseReasonAutoWritePaused)
		return result, ""
	}
	if siteOccupied {
		result.ReasonCode = caseStringPtr(caseReasonSiteIDOccupied)
		return result, ""
	}
	if crmOccupied {
		result.ReasonCode = caseStringPtr(caseReasonCRMIDOccupied)
		return result, ""
	}
	revoked, err := opts.safety.WasPairRevoked(ctx, opts.siteID, verifyResult.UniqueCRMID)
	if err != nil {
		result.ReasonCode = caseStringPtr(caseReasonAutoWritePaused)
		return result, ""
	}
	if revoked {
		result.ReasonCode = caseStringPtr(caseReasonPairRevoked)
		return result, ""
	}
	sourceKey := opts.sourceKey
	if sourceKey == "" {
		sourceKey = caseDefaultSourceKey
	}
	paused, err := opts.safety.AutoWritePaused(ctx, sourceKey)
	if err != nil || paused {
		result.ReasonCode = caseStringPtr(caseReasonAutoWritePaused)
		return result, ""
	}
	if opts.autoLinkEnabled {
		return result, verifyResult.UniqueCRMID
	}
	result.ReasonCode = caseStringPtr(caseReasonWouldAutoLink)
	result.ShadowAutoLink = &ports.ShadowAutoLink{
		CRMID:           verifyResult.UniqueCRMID,
		RuleVersion:     matcher.StrictRuleVersion,
		Coverage:        string(ports.StrictCoverageComplete),
		Reason:          string(verifyResult.Reason),
		PagesRead:       verifyResult.PagesRead,
		RecordsExamined: verifyResult.RecordsExamined,
		UniqueRecords:   verifyResult.UniqueRecords,
		EligibleCount:   verifyResult.Summary.EligibleCount,
		CompetingCount:  verifyResult.Summary.CompetingCount,
		Mode:            string(verifyResult.Mode),
	}
	return result, ""
}

func caseBackoffDelay(base, maxDelay time.Duration, attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := base
	for i := 1; i < attempt; i++ {
		if delay >= maxDelay/2 {
			return maxDelay
		}
		delay *= 2
	}
	if delay > maxDelay {
		return maxDelay
	}
	return delay
}

func caseStringPtr(value string) *string {
	return &value
}

func caseTimePtr(value time.Time) *time.Time {
	return &value
}

func caseReasonValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
