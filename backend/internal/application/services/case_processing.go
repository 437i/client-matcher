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
)

const (
	caseIdleWait             = 5 * time.Second
	caseFinishTimeout        = 5 * time.Second
	caseMaxAttemptsLimit     = 10
	caseLogCategoryDomain    = "domain"
	caseLogCategoryTechnical = "technical"

	caseStateRetryWait     = "retry_wait"
	caseStateNeedsReview   = "needs_review"
	caseStateNoCandidates  = "no_candidates"
	caseStateInsufficient  = "insufficient_data"
	caseStateSearchFailed  = "search_failed"
	caseSearchStatusFailed = "failed"
	caseReasonSourceError  = "source_error"
	caseReasonTimeout      = "timeout"
	caseReasonCandidates   = "candidates_require_review"
	caseReasonReadFailed   = "search_read_failed"
	caseReasonPageBudget   = "search_page_budget_exceeded"
)

type CaseOptions struct {
	Owner       string
	Lease       time.Duration
	Timeout     time.Duration
	MaxAttempts int
	BackoffBase time.Duration
	BackoffMax  time.Duration
	IdleWait    time.Duration
}

type CaseService struct {
	search *ClientSearchService
	repo   ports.CaseRepo
	clock  ports.Clock
	logger *slog.Logger
	opts   CaseOptions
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
	if logger == nil {
		logger = slog.Default()
	}
	return &CaseService{
		search: search,
		repo:   repo,
		clock:  clock,
		logger: logger,
		opts:   opts,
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

// ProcessNext захватывает одно готовое дело и сохраняет результат классификации.
func (s *CaseService) ProcessNext(ctx context.Context) (bool, error) {
	claimed, lease, err := s.repo.ClaimCase(ctx, s.opts.Owner, s.opts.Lease)
	if err != nil {
		if errors.Is(err, ports.ErrCaseNotFound) {
			return false, nil
		}
		return false, err
	}

	result, category, completed := s.processCase(ctx, claimed)
	if !completed || ctx.Err() != nil {
		return true, nil
	}

	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), caseFinishTimeout)
	defer cancel()
	if err := s.repo.FinishCase(finishCtx, claimed.SiteID, lease, result); err != nil {
		if errors.Is(err, ports.ErrLeaseLost) {
			return true, nil
		}
		return true, err
	}
	s.logger.Info("matching case processed",
		"state", result.State,
		"reason", caseReasonValue(result.ReasonCode),
		"attempt", claimed.AttemptCount+1,
		"category", category,
	)
	return true, nil
}

func (s *CaseService) processCase(parent context.Context, claimed ports.MatchingCase) (ports.CaseResult, string, bool) {
	opCtx, cancel := context.WithTimeout(parent, s.opts.Timeout)
	defer cancel()

	result, err := s.search.SearchSiteCandidates(opCtx, claimed.SiteID)
	if parent.Err() != nil {
		return ports.CaseResult{}, "", false
	}
	now := s.clock.Now()
	if err != nil {
		switch {
		case errors.Is(err, client.ErrSiteNotFound):
			return caseDomainInsufficient("site_not_found"), caseLogCategoryDomain, true
		case errors.Is(err, client.ErrInvalidSourceData):
			return caseDomainInsufficient("site_invalid_data"), caseLogCategoryDomain, true
		default:
			reason := caseSourceErrorReason(err)
			return s.technicalResult(claimed, now, reason, caseSearchStatusFailed), caseLogCategoryTechnical, true
		}
	}
	if result == nil {
		return s.technicalResult(claimed, now, caseReasonSourceError, caseSearchStatusFailed), caseLogCategoryTechnical, true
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
		return s.technicalResult(claimed, now, reason, string(SiteCandidateSearchPartial)), caseLogCategoryTechnical, true
	case SiteCandidateSearchCompleted, SiteCandidateSearchNotPerformed:
		return classifyDomainSearch(result, now), caseLogCategoryDomain, true
	default:
		return s.technicalResult(claimed, now, caseReasonSourceError, caseSearchStatusFailed), caseLogCategoryTechnical, true
	}
}

func (s *CaseService) technicalResult(claimed ports.MatchingCase, now time.Time, reason, searchStatus string) ports.CaseResult {
	attempt := claimed.AttemptCount + 1
	result := ports.CaseResult{
		State:        caseStateSearchFailed,
		ReasonCode:   caseStringPtr(reason),
		SearchStatus: caseStringPtr(searchStatus),
		CandidateIDs: nil,
	}
	if attempt < s.opts.MaxAttempts {
		result.State = caseStateRetryWait
		next := now.Add(caseBackoffDelay(s.opts.BackoffBase, s.opts.BackoffMax, attempt))
		result.NextAttemptAt = &next
	}
	return result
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
