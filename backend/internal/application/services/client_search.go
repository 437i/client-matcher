package services

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
)

// searchLimit ограничивает выдачу поиска: редактору нужен короткий список,
// а реальный CRM API не должен отдавать тысячи записей.
const searchLimit = 50

// candidateWindow оставляет место для учёта даты рождения до обрезки выдачи.
const candidateWindow = 200

type SiteCandidateSearchStatus string

const (
	SiteCandidateSearchCompleted    SiteCandidateSearchStatus = "completed"
	SiteCandidateSearchPartial      SiteCandidateSearchStatus = "partial"
	SiteCandidateSearchNotPerformed SiteCandidateSearchStatus = "not_performed"
	SiteCandidateSearchNoName       string                    = "no_searchable_name"
	SiteCandidateSearchPageBudget   string                    = "page_budget_exceeded"
	SiteCandidateSearchReadFailed   string                    = "read_failed"
	SiteCandidateSearchTooShort     string                    = "query_too_short"
)

type SiteCandidateSearchResult struct {
	SiteClient   client.SiteClient
	Candidates   []client.CRMClient
	SearchStatus SiteCandidateSearchStatus
	SearchReason string
}

var ErrQueryEmpty = errors.New("search query is empty")

type ClientSearchService struct {
	crmRepo  ports.CRMReader
	siteRepo ports.SiteReader
}

func NewClientSearchService(crmRepo ports.CRMReader, siteRepo ports.SiteReader) *ClientSearchService {
	return &ClientSearchService{
		crmRepo:  crmRepo,
		siteRepo: siteRepo,
	}
}

func (s *ClientSearchService) SearchClients(ctx context.Context, query string) ([]client.CRMClient, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, ErrQueryEmpty
	}

	clients, err := s.crmRepo.Search(ctx, query, ports.CRMSearchOptions{Limit: searchLimit, Origin: "legacy_get"})
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	return clients, err
}

type ManualSearchResult struct {
	Candidates   []client.CRMClient
	SearchStatus SiteCandidateSearchStatus
	SearchReason string
}

func (s *ClientSearchService) SearchManualClients(ctx context.Context, query string) (*ManualSearchResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, ErrQueryEmpty
	}
	candidates, err := s.crmRepo.Search(ctx, query, ports.CRMSearchOptions{Limit: searchLimit, Origin: "manual_name"})
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	status, reason := SiteCandidateSearchCompleted, ""
	if errors.Is(err, ports.ErrCRMSearchReadFailed) {
		status, reason = SiteCandidateSearchPartial, SiteCandidateSearchReadFailed
	} else if errors.Is(err, ports.ErrCRMSearchIncomplete) {
		status, reason = SiteCandidateSearchPartial, SiteCandidateSearchPageBudget
	} else if err != nil {
		return nil, err
	}
	if candidates == nil {
		candidates = []client.CRMClient{}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	return &ManualSearchResult{Candidates: candidates[:min(searchLimit, len(candidates))], SearchStatus: status, SearchReason: reason}, nil
}

func (s *ClientSearchService) GetCRMClient(ctx context.Context, id string) (client.CRMClient, error) {
	record, err := s.crmRepo.GetByID(ctx, id)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return client.CRMClient{}, ctxErr
	}
	return record, err
}

// GetSiteClient нужен интерфейсу, чтобы показать редактору, кому принадлежит
// введённый им ID сайта, до сохранения связи.
func (s *ClientSearchService) GetSiteClient(ctx context.Context, id int64) (client.SiteClient, error) {
	record, err := s.siteRepo.GetByID(ctx, id)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return client.SiteClient{}, ctxErr
	}
	return record, err
}

// SiteByID читает актуальную запись SITE перед финальной проверкой и записью связи.
func (s *ClientSearchService) SiteByID(ctx context.Context, id int64) (client.SiteClient, error) {
	record, err := s.siteRepo.GetByID(ctx, id)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return client.SiteClient{}, ctxErr
	}
	return record, err
}

// SearchSiteCandidates reads SITE first, then searches CRM using its original name.
func (s *ClientSearchService) SearchSiteCandidates(ctx context.Context, id int64) (*SiteCandidateSearchResult, error) {
	siteClient, err := s.GetSiteClient(ctx, id)
	if err != nil {
		return nil, err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	query := siteClient.FullName
	queryTokens := client.TokenizeSearchQuery(query)
	if len(queryTokens) == 0 {
		return &SiteCandidateSearchResult{
			SiteClient: siteClient, Candidates: []client.CRMClient{},
			SearchStatus: SiteCandidateSearchNotPerformed, SearchReason: SiteCandidateSearchNoName,
		}, nil
	}
	if utf8.RuneCountInString(strings.TrimSpace(query)) < 2 {
		return &SiteCandidateSearchResult{
			SiteClient: siteClient, Candidates: []client.CRMClient{},
			SearchStatus: SiteCandidateSearchNotPerformed, SearchReason: SiteCandidateSearchTooShort,
		}, nil
	}

	candidates, err := s.crmRepo.Search(ctx, query, ports.CRMSearchOptions{Limit: candidateWindow, Birthday: siteClient.Birthday, Origin: "site_first"})
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	status, reason := SiteCandidateSearchCompleted, ""
	if errors.Is(err, ports.ErrCRMSearchReadFailed) {
		status, reason = SiteCandidateSearchPartial, SiteCandidateSearchReadFailed
	} else if errors.Is(err, ports.ErrCRMSearchIncomplete) {
		status, reason = SiteCandidateSearchPartial, SiteCandidateSearchPageBudget
	} else if err != nil {
		return nil, err
	}
	if candidates == nil {
		candidates = []client.CRMClient{}
	}
	if len(candidates) > 0 {
		candidates = sortSiteCandidates(candidates, queryTokens, siteClient.Birthday)
		candidates = candidates[:min(searchLimit, len(candidates))]
	}
	return &SiteCandidateSearchResult{
		SiteClient: siteClient, Candidates: candidates, SearchStatus: status, SearchReason: reason,
	}, nil
}

func sortSiteCandidates(candidates []client.CRMClient, query []client.SearchToken, siteBirthday *client.Date) []client.CRMClient {
	type scoredCandidate struct {
		client.CRMClient
		nameScore     int
		birthdayMatch bool
	}
	scored := make([]scoredCandidate, len(candidates))
	for i, candidate := range candidates {
		scored[i] = scoredCandidate{
			CRMClient:     candidate,
			nameScore:     client.MatchCRMNameTokens(query, client.CRMNameSearchRepresentations(candidate)),
			birthdayMatch: client.SameBirthday(siteBirthday, candidate.Birthday),
		}
	}
	slices.SortStableFunc(scored, func(a, b scoredCandidate) int {
		if order := cmp.Compare(b.nameScore, a.nameScore); order != 0 {
			return order
		}
		if a.birthdayMatch == b.birthdayMatch {
			return 0
		}
		if a.birthdayMatch {
			return -1
		}
		return 1
	})
	result := make([]client.CRMClient, len(candidates))
	for i, candidate := range scored {
		result[i] = candidate.CRMClient
	}
	return result
}
