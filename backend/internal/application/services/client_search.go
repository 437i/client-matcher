package services

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
)

// searchLimit ограничивает выдачу поиска: редактору нужен короткий список,
// а реальный CRM API не должен отдавать тысячи записей.
const searchLimit = 50

type SiteCandidateSearchStatus string

const (
	SiteCandidateSearchCompleted    SiteCandidateSearchStatus = "completed"
	SiteCandidateSearchPartial      SiteCandidateSearchStatus = "partial"
	SiteCandidateSearchNotPerformed SiteCandidateSearchStatus = "not_performed"
	SiteCandidateSearchNoName       string                    = "no_searchable_name"
	SiteCandidateSearchPageBudget   string                    = "page_budget_exceeded"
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

	clients, err := s.crmRepo.Search(ctx, query, searchLimit)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	return clients, err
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

// SearchSiteCandidates reads SITE first, then searches CRM using its original name.
func (s *ClientSearchService) SearchSiteCandidates(ctx context.Context, id int64) (*SiteCandidateSearchResult, error) {
	siteClient, err := s.GetSiteClient(ctx, id)
	if err != nil {
		return nil, err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if len(client.TokenizeSearchQuery(siteClient.FullName)) == 0 {
		return &SiteCandidateSearchResult{
			SiteClient: siteClient, Candidates: []client.CRMClient{},
			SearchStatus: SiteCandidateSearchNotPerformed, SearchReason: SiteCandidateSearchNoName,
		}, nil
	}
	if utf8.RuneCountInString(strings.TrimSpace(siteClient.FullName)) < 2 {
		return &SiteCandidateSearchResult{
			SiteClient: siteClient, Candidates: []client.CRMClient{},
			SearchStatus: SiteCandidateSearchNotPerformed, SearchReason: SiteCandidateSearchTooShort,
		}, nil
	}

	candidates, err := s.crmRepo.Search(ctx, siteClient.FullName, searchLimit)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if errors.Is(err, ports.ErrCRMSearchIncomplete) {
		if candidates == nil {
			candidates = []client.CRMClient{}
		}
		return &SiteCandidateSearchResult{
			SiteClient: siteClient, Candidates: candidates, SearchStatus: SiteCandidateSearchPartial, SearchReason: SiteCandidateSearchPageBudget,
		}, nil
	}
	if err != nil {
		return nil, err
	}
	if candidates == nil {
		candidates = []client.CRMClient{}
	}
	return &SiteCandidateSearchResult{
		SiteClient: siteClient, Candidates: candidates, SearchStatus: SiteCandidateSearchCompleted,
	}, nil
}
