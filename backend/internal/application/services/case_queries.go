package services

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
)

const (
	caseQueryDefaultLimit = 50
	caseQueryMaxLimit     = 100
	caseCursorSeparator   = "|"
)

var ErrInvalidCaseQuery = errors.New("invalid case query")

func defaultManualRetryTimeout() time.Duration { return 20 * time.Second }

type CaseQueryOptions struct {
	RetryTimeout time.Duration
	Verifier     ports.CRMStrictVerifier
	Safety       ports.CaseSafetyRepo
	SourceKey    string
	// StrictProfile — подтверждённый профиль стратегии day_and_title. Нулевое
	// значение означает отсутствие профиля и ведёт в ручной путь.
	StrictProfile ports.StrictVerificationProfile
}

type CaseQueryService struct {
	cases         ports.CaseRepo
	search        *ClientSearchService
	clock         ports.Clock
	logger        *slog.Logger
	retryTimeout  time.Duration
	verifier      ports.CRMStrictVerifier
	safety        ports.CaseSafetyRepo
	sourceKey     string
	strictProfile ports.StrictVerificationProfile
}

func NewCaseQueryService(cases ports.CaseRepo, search *ClientSearchService, clock ports.Clock, logger *slog.Logger, opts CaseQueryOptions) (*CaseQueryService, error) {
	if cases == nil {
		return nil, fmt.Errorf("case repository is required")
	}
	if search == nil {
		return nil, fmt.Errorf("case search service is required")
	}
	if clock == nil {
		return nil, fmt.Errorf("case clock is required")
	}
	if opts.RetryTimeout < 0 {
		return nil, fmt.Errorf("case retry timeout must not be negative")
	}
	if opts.RetryTimeout == 0 {
		opts.RetryTimeout = defaultManualRetryTimeout()
	}
	if logger == nil {
		logger = slog.Default()
	}
	sourceKey := strings.TrimSpace(opts.SourceKey)
	if sourceKey == "" {
		sourceKey = caseDefaultSourceKey
	}
	return &CaseQueryService{
		cases:         cases,
		search:        search,
		clock:         clock,
		logger:        logger,
		retryTimeout:  opts.RetryTimeout,
		verifier:      opts.Verifier,
		safety:        opts.Safety,
		sourceKey:     sourceKey,
		strictProfile: opts.StrictProfile,
	}, nil
}

func caseOpenStates() []string {
	return []string{"pending", "retry_wait", "needs_review", "no_candidates", "insufficient_data", "search_failed"}
}

func caseClosedStates() []string {
	return []string{"linked"}
}

func isCaseState(state string) bool {
	switch state {
	case "pending", "retry_wait", "needs_review", "no_candidates", "insufficient_data", "search_failed", "linked":
		return true
	default:
		return false
	}
}

func isCaseRetryableState(state string) bool {
	switch state {
	case caseStateNeedsReview, caseStateNoCandidates, caseStateInsufficient, caseStateSearchFailed:
		return true
	default:
		return false
	}
}

// CaseAllowedActions возвращает действия, доступные сотруднику для дела.
func CaseAllowedActions(state string, hasActiveLink bool) []string {
	if !hasActiveLink && isCaseRetryableState(state) {
		return []string{"retry_search"}
	}
	return []string{}
}

type CaseListQuery struct {
	Scope  string
	States string
	Limit  string
	Cursor string
}

type CaseListResult struct {
	Items      []ports.MatchingCase
	NextCursor *string
}

func (s *CaseQueryService) ListCases(ctx context.Context, query CaseListQuery) (CaseListResult, error) {
	if err := ctx.Err(); err != nil {
		return CaseListResult{}, err
	}
	var scopeStates []string
	scopeSet := map[string]struct{}{}
	switch strings.TrimSpace(query.Scope) {
	case "open":
		scopeStates = caseOpenStates()
	case "closed":
		scopeStates = caseClosedStates()
	default:
		return CaseListResult{}, ErrInvalidCaseQuery
	}
	for _, state := range scopeStates {
		scopeSet[state] = struct{}{}
	}

	var states []string
	if query.States != "" {
		seen := map[string]struct{}{}
		for _, raw := range strings.Split(query.States, ",") {
			state := strings.TrimSpace(raw)
			if !isCaseState(state) {
				return CaseListResult{}, ErrInvalidCaseQuery
			}
			if _, ok := scopeSet[state]; !ok {
				continue
			}
			if _, ok := seen[state]; ok {
				continue
			}
			seen[state] = struct{}{}
			states = append(states, state)
		}
		if len(states) == 0 {
			return CaseListResult{Items: []ports.MatchingCase{}}, nil
		}
	} else {
		states = scopeStates
	}

	limit := caseQueryDefaultLimit
	if strings.TrimSpace(query.Limit) != "" {
		parsed, err := strconv.Atoi(strings.TrimSpace(query.Limit))
		if err != nil || parsed < 1 || parsed > caseQueryMaxLimit {
			return CaseListResult{}, ErrInvalidCaseQuery
		}
		limit = parsed
	}

	var beforeUpdatedAt *time.Time
	var beforeSiteID int64
	if query.Cursor != "" {
		updatedAt, siteID, err := decodeCaseCursor(query.Cursor)
		if err != nil {
			return CaseListResult{}, ErrInvalidCaseQuery
		}
		beforeUpdatedAt = &updatedAt
		beforeSiteID = siteID
	}

	rows, err := s.cases.ListCases(ctx, ports.CaseFilter{
		States:          states,
		BeforeUpdatedAt: beforeUpdatedAt,
		BeforeSiteID:    beforeSiteID,
		Limit:           limit + 1,
	})
	if ctxErr := ctx.Err(); ctxErr != nil {
		return CaseListResult{}, ctxErr
	}
	if err != nil {
		return CaseListResult{}, err
	}
	if len(rows) > limit {
		rows = rows[:limit]
		next := encodeCaseCursor(rows[len(rows)-1].UpdatedAt, rows[len(rows)-1].SiteID)
		return CaseListResult{Items: rows, NextCursor: &next}, nil
	}
	if rows == nil {
		rows = []ports.MatchingCase{}
	}
	return CaseListResult{Items: rows}, nil
}

func encodeCaseCursor(updatedAt time.Time, siteID int64) string {
	raw := updatedAt.UTC().Format(time.RFC3339Nano) + caseCursorSeparator + strconv.FormatInt(siteID, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeCaseCursor(value string) (time.Time, int64, error) {
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return time.Time{}, 0, err
	}
	rawTime, rawSite, ok := strings.Cut(string(decoded), caseCursorSeparator)
	if !ok || rawTime == "" || rawSite == "" {
		return time.Time{}, 0, errors.New("invalid cursor format")
	}
	updatedAt, err := time.Parse(time.RFC3339Nano, rawTime)
	if err != nil {
		return time.Time{}, 0, err
	}
	siteID, err := strconv.ParseInt(rawSite, 10, 64)
	if err != nil {
		return time.Time{}, 0, err
	}
	return updatedAt, siteID, nil
}

type CaseDetailCandidate struct {
	CRMID string
	CRM   *client.CRMClient
}

type CaseDetailLink struct {
	Link link.ClientLink
	CRM  *client.CRMClient
}

type CaseDetailResult struct {
	Case       ports.MatchingCase
	Site       *client.SiteClient
	Candidates []CaseDetailCandidate
	ActiveLink *CaseDetailLink
}

func (s *CaseQueryService) GetCaseDetail(ctx context.Context, siteID int64) (CaseDetailResult, error) {
	if err := ctx.Err(); err != nil {
		return CaseDetailResult{}, err
	}
	savedCase, err := s.cases.GetCase(ctx, siteID)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return CaseDetailResult{}, ctxErr
	}
	if err != nil {
		return CaseDetailResult{}, err
	}

	activeLink, err := s.cases.ActiveLinkBySite(ctx, siteID)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return CaseDetailResult{}, ctxErr
	}
	var linkPtr *link.ClientLink
	if err == nil {
		linkPtr = &activeLink
	} else if !errors.Is(err, link.ErrNotFound) {
		return CaseDetailResult{}, fmt.Errorf("read active link: %w", err)
	}

	site, err := s.readDetailSite(ctx, siteID)
	if err != nil {
		return CaseDetailResult{}, err
	}

	crmIDs := make([]string, 0, len(savedCase.CandidateIDs)+1)
	seenCRM := make(map[string]struct{}, len(savedCase.CandidateIDs)+1)
	addCRM := func(id string) {
		if id == "" {
			return
		}
		if _, seen := seenCRM[id]; seen {
			return
		}
		seenCRM[id] = struct{}{}
		crmIDs = append(crmIDs, id)
	}
	for _, id := range savedCase.CandidateIDs {
		addCRM(id)
	}
	if linkPtr != nil {
		addCRM(linkPtr.CRMID)
	}
	crmRecords, err := s.readDetailCRM(ctx, crmIDs)
	if err != nil {
		return CaseDetailResult{}, err
	}

	candidates := make([]CaseDetailCandidate, 0, len(savedCase.CandidateIDs))
	for _, id := range savedCase.CandidateIDs {
		candidate := CaseDetailCandidate{CRMID: id}
		if record, ok := crmRecords[id]; ok {
			copied := record
			candidate.CRM = &copied
		}
		candidates = append(candidates, candidate)
	}
	var activeDetail *CaseDetailLink
	if linkPtr != nil {
		activeDetail = &CaseDetailLink{Link: *linkPtr}
		if record, ok := crmRecords[linkPtr.CRMID]; ok {
			copied := record
			activeDetail.CRM = &copied
		}
	}

	opened, err := s.cases.MarkCaseOpened(ctx, siteID)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return CaseDetailResult{}, ctxErr
	}
	if err != nil {
		return CaseDetailResult{}, err
	}
	return CaseDetailResult{
		Case:       opened,
		Site:       site,
		Candidates: candidates,
		ActiveLink: activeDetail,
	}, nil
}

func (s *CaseQueryService) readDetailSite(ctx context.Context, siteID int64) (*client.SiteClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	repo := s.search.siteRepo
	if batch, ok := repo.(ports.SiteReaderBatch); ok {
		records, err := batch.GetByIDs(ctx, []int64{siteID})
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err != nil {
			if errors.Is(err, client.ErrSiteNotFound) {
				return nil, nil
			}
			return nil, fmt.Errorf("read site record: %w", err)
		}
		record, found := records[siteID]
		if !found {
			return nil, nil
		}
		if record.Birthday != nil && !record.Birthday.IsValid() {
			return nil, client.ErrInvalidSourceData
		}
		return &record, nil
	}
	record, err := repo.GetByID(ctx, siteID)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if errors.Is(err, client.ErrSiteNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read site record: %w", err)
	}
	if record.Birthday != nil && !record.Birthday.IsValid() {
		return nil, client.ErrInvalidSourceData
	}
	return &record, nil
}

func (s *CaseQueryService) readDetailCRM(ctx context.Context, ids []string) (map[string]client.CRMClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return map[string]client.CRMClient{}, nil
	}
	repo := s.search.crmRepo
	if batch, ok := repo.(ports.CRMReaderBatch); ok {
		records, err := batch.GetByIDs(ctx, ids)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err != nil {
			return nil, fmt.Errorf("read CRM records: %w", err)
		}
		if records == nil {
			records = map[string]client.CRMClient{}
		}
		for _, record := range records {
			if record.Birthday != nil && !record.Birthday.IsValid() {
				return nil, client.ErrInvalidSourceData
			}
		}
		return records, nil
	}
	records := make(map[string]client.CRMClient, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		record, err := repo.GetByID(ctx, id)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if err != nil {
			if errors.Is(err, client.ErrCRMNotFound) || errors.Is(err, client.ErrInvalidCRMID) {
				continue
			}
			return nil, fmt.Errorf("read CRM record: %w", err)
		}
		if record.Birthday != nil && !record.Birthday.IsValid() {
			return nil, client.ErrInvalidSourceData
		}
		records[id] = record
	}
	return records, nil
}

func (s *CaseQueryService) RetrySearch(ctx context.Context, siteID, expectedRevision int64) (ports.MatchingCase, error) {
	if err := ctx.Err(); err != nil {
		return ports.MatchingCase{}, err
	}
	current, err := s.cases.GetCase(ctx, siteID)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ports.MatchingCase{}, ctxErr
	}
	if err != nil {
		return ports.MatchingCase{}, err
	}
	if current.Revision != expectedRevision {
		return ports.MatchingCase{}, ports.ErrRevisionConflict
	}

	result := s.performManualRetrySearch(ctx, siteID)
	if err := ctx.Err(); err != nil {
		return ports.MatchingCase{}, err
	}

	updated, err := s.cases.ApplyManualRetry(ctx, siteID, expectedRevision, result)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ports.MatchingCase{}, ctxErr
	}
	if err != nil {
		return ports.MatchingCase{}, err
	}
	s.logger.Info("matching case retried manually",
		"state", updated.State,
		"reason", caseReasonValue(updated.ReasonCode),
		"attempt", updated.AttemptCount,
	)
	return updated, nil
}

func (s *CaseQueryService) performManualRetrySearch(parent context.Context, siteID int64) ports.CaseResult {
	searchCtx, cancel := context.WithTimeout(parent, s.retryTimeout)
	defer cancel()

	result, err := s.search.SearchSiteCandidates(searchCtx, siteID)
	if parent.Err() != nil {
		return ports.CaseResult{}
	}
	now := s.clock.Now()
	if err != nil {
		switch {
		case errors.Is(err, client.ErrSiteNotFound):
			return caseDomainInsufficient("site_not_found")
		case errors.Is(err, client.ErrInvalidSourceData):
			return caseDomainInsufficient("site_invalid_data")
		default:
			return manualTechnicalResult(caseSourceErrorReason(err), caseSearchStatusFailed)
		}
	}
	if result == nil {
		return manualTechnicalResult(caseReasonSourceError, caseSearchStatusFailed)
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
		return manualTechnicalResult(reason, string(SiteCandidateSearchPartial))
	case SiteCandidateSearchCompleted, SiteCandidateSearchNotPerformed:
		if !needsStrictVerification(result) {
			return classifyDomainSearch(result, now)
		}
		base := strictVerificationBase(result, now)
		outcome := buildStrictVerificationPlan(s.strictProfile, result.SiteClient, ports.StrictStageInitial, now, "worker")
		if outcome.Plan == nil {
			classified, _ := classifyStrictVerification(searchCtx, base, outcome.Unknown, nil, strictVerificationClassifyOptions{
				manual: true,
				now:    now,
				siteID: siteID,
				mode:   ports.StrictVerificationDayAndTitle,
				stage:  ports.StrictStageInitial,
			})
			return classified
		}
		if s.verifier == nil {
			return classifyVerificationUnsupported(base)
		}
		plan := outcome.Plan
		verifyResult, verifyErr := s.verifier.VerifyStrict(searchCtx, plan.Request)
		if parent.Err() != nil {
			return ports.CaseResult{}
		}
		normalizeStrictVerificationResult(&verifyResult, plan.Request)
		result, _ := classifyStrictVerification(searchCtx, base, verifyResult, verifyErr, strictVerificationClassifyOptions{
			manual: true,
			now:    now,
			siteID: siteID,
			mode:   plan.Request.Mode,
			stage:  plan.Request.Stage,
		})
		return result
	default:
		return manualTechnicalResult(caseReasonSourceError, caseSearchStatusFailed)
	}
}

func manualTechnicalResult(reason, searchStatus string) ports.CaseResult {
	return ports.CaseResult{
		State:        caseStateSearchFailed,
		ReasonCode:   caseStringPtr(reason),
		SearchStatus: caseStringPtr(searchStatus),
		CandidateIDs: nil,
	}
}
