package services

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/client"
	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/437i/client-matcher/backend/internal/domain/matcher"
)

var (
	ErrInvalidID               = errors.New("invalid id")
	ErrConfirmationRequired    = errors.New("confirmation required")
	ErrInvalidConfirmation     = errors.New("invalid confirmation")
	ErrAssessmentTokenRequired = errors.New("assessment token required")
	ErrAssessmentStale         = errors.New("assessment stale")
)

type ClientLinkService struct {
	crmRepo  ports.CRMReader
	siteRepo ports.SiteReader
	linkRepo ports.ClientLinkRepo
	tokens   ports.AssessmentToken
	clock    ports.Clock
}

func NewClientLinkService(crm ports.CRMReader, site ports.SiteReader, links ports.ClientLinkRepo, tokens ports.AssessmentToken, clock ports.Clock) *ClientLinkService {
	return &ClientLinkService{crmRepo: crm, siteRepo: site, linkRepo: links, tokens: tokens, clock: clock}
}

type LinkDetails struct {
	Link link.ClientLink
	CRM  *client.CRMClient
}

func (s *ClientLinkService) CreateLinkDetails(ctx context.Context, crmID string, siteID int64, token *string, confirmed bool, reason string) (LinkDetails, error) {
	crmID = strings.TrimSpace(crmID)
	if crmID == "" {
		return LinkDetails{}, ErrInvalidID
	}
	if token == nil || strings.TrimSpace(*token) == "" {
		return LinkDetails{}, ErrAssessmentTokenRequired
	}
	claims, err := s.tokens.Verify(ctx, *token, crmID, siteID)
	if err != nil {
		return LinkDetails{}, err
	}
	if claims.RuleVersion != matcher.RuleVersion {
		return LinkDetails{}, ErrAssessmentStale
	}
	crm, err := s.readCRM(ctx, crmID)
	if err != nil {
		return LinkDetails{}, err
	}
	site, err := s.readSite(ctx, siteID)
	if err != nil {
		return LinkDetails{}, err
	}
	if claims.Fingerprint != s.tokens.Fingerprint(crm, site) {
		return LinkDetails{}, ErrAssessmentStale
	}
	crmOccupied, siteOccupied, err := s.linkRepo.LookupBySourceIDs(ctx, crmID, siteID)
	if err != nil {
		return LinkDetails{}, fmt.Errorf("lookup links: %w", err)
	}
	if crmOccupied {
		return LinkDetails{}, link.ErrCRMAlreadyLinked
	}
	if siteOccupied {
		return LinkDetails{}, link.ErrSiteAlreadyLinked
	}
	assessment := matcher.Assess(crm, site)
	reason = strings.TrimSpace(reason)
	decision := link.Decision{CRMID: crmID, SiteID: siteID, RuleVersion: matcher.RuleVersion}
	if assessment.ConfirmationRequired {
		if !confirmed {
			return LinkDetails{}, ErrConfirmationRequired
		}
		if utf8.RuneCountInString(reason) > 1000 || strings.ContainsRune(reason, 0) {
			return LinkDetails{}, ErrInvalidConfirmation
		}
		now := s.clock.Now().UTC()
		decision.Confirmation = &link.Confirmation{Reason: reason, Codes: assessment.ConfirmationCodes(), At: now}
	} else if confirmed || reason != "" {
		return LinkDetails{}, ErrInvalidConfirmation
	}
	if err := ctx.Err(); err != nil {
		return LinkDetails{}, err
	}
	createdLink, err := s.linkRepo.Create(ctx, decision)
	if err != nil {
		return LinkDetails{}, err
	}
	return LinkDetails{Link: createdLink, CRM: &crm}, nil
}

func (s *ClientLinkService) CreateLink(ctx context.Context, crmID string, siteID int64, token *string, confirmed bool, reason string) (link.ClientLink, error) {
	details, err := s.CreateLinkDetails(ctx, crmID, siteID, token, confirmed, reason)
	if err != nil {
		return link.ClientLink{}, err
	}
	return details.Link, nil
}

func (s *ClientLinkService) GetList(ctx context.Context) ([]link.ClientLink, error) {
	return s.linkRepo.List(ctx)
}

func (s *ClientLinkService) ListLinkDetails(ctx context.Context) ([]LinkDetails, error) {
	links, err := s.GetList(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}

	if len(links) == 0 {
		return []LinkDetails{}, nil
	}

	crmIDs := make([]string, 0, len(links))
	seenCRM := make(map[string]struct{}, len(links))
	for _, saved := range links {
		if _, seen := seenCRM[saved.CRMID]; !seen {
			seenCRM[saved.CRMID] = struct{}{}
			crmIDs = append(crmIDs, saved.CRMID)
		}
	}

	crmRecords, err := s.readListCRM(ctx, crmIDs)
	if err != nil {
		return nil, err
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	details := make([]LinkDetails, len(links))
	for i, saved := range links {
		details[i] = LinkDetails{Link: saved}
		if crm, ok := crmRecords[saved.CRMID]; ok {
			details[i].CRM = &crm
		}
	}

	return details, nil
}

func (s *ClientLinkService) readListCRM(ctx context.Context, ids []string) (map[string]client.CRMClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	batch, ok := s.crmRepo.(ports.CRMReaderBatch)
	if !ok {
		return s.readListCRMFallback(ctx, ids)
	}
	records, err := batch.GetByIDs(ctx, ids)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, fmt.Errorf("read CRM records for links: %w", err)
	}
	for id, record := range records {
		if record.Birthday != nil && !record.Birthday.IsValid() {
			record.Birthday = nil
			records[id] = record
		}
	}
	return records, nil
}

func (s *ClientLinkService) readListCRMFallback(ctx context.Context, ids []string) (map[string]client.CRMClient, error) {
	records := make(map[string]client.CRMClient, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		record, err := s.crmRepo.GetByID(ctx, id)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if errors.Is(err, client.ErrCRMNotFound) || errors.Is(err, client.ErrInvalidCRMID) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read CRM record for links: %w", err)
		}
		if record.Birthday != nil && !record.Birthday.IsValid() {
			record.Birthday = nil
		}
		records[id] = record
	}
	return records, nil
}

type ExportRow struct {
	CRMID  string
	SiteID int64
	CRM    *client.CRMClient
	Site   *client.SiteClient
}

func (s *ClientLinkService) ExportLinks(ctx context.Context) ([]ExportRow, error) {
	links, err := s.GetList(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, err
	}
	rows := make([]ExportRow, 0, len(links))
	if len(links) == 0 {
		return rows, nil
	}

	crmIDs := make([]string, 0, len(links))
	siteIDs := make([]int64, 0, len(links))
	seenCRM := make(map[string]struct{}, len(links))
	seenSite := make(map[int64]struct{}, len(links))
	for _, saved := range links {
		if _, seen := seenCRM[saved.CRMID]; !seen {
			seenCRM[saved.CRMID] = struct{}{}
			crmIDs = append(crmIDs, saved.CRMID)
		}
		if _, seen := seenSite[saved.SiteID]; !seen {
			seenSite[saved.SiteID] = struct{}{}
			siteIDs = append(siteIDs, saved.SiteID)
		}
	}
	crmRecords, err := s.readExportCRM(ctx, crmIDs)
	if err != nil {
		return nil, err
	}
	siteRecords, err := s.readExportSite(ctx, siteIDs)
	if err != nil {
		return nil, err
	}

	for _, saved := range links {
		row := ExportRow{CRMID: saved.CRMID, SiteID: saved.SiteID}
		if crm, ok := crmRecords[saved.CRMID]; ok {
			row.CRM = &crm
		}
		if site, ok := siteRecords[saved.SiteID]; ok {
			row.Site = &site
		}
		rows = append(rows, row)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *ClientLinkService) readExportCRM(ctx context.Context, ids []string) (map[string]client.CRMClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	batch, ok := s.crmRepo.(ports.CRMReaderBatch)
	if !ok {
		return readExportRecords(ctx, ids, s.readCRM, client.ErrCRMNotFound)
	}
	records, err := batch.GetByIDs(ctx, ids)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, fmt.Errorf("read CRM records for export: %w", err)
	}
	for _, record := range records {
		if record.Birthday != nil && !record.Birthday.IsValid() {
			return nil, client.ErrInvalidSourceData
		}
	}
	return records, nil
}

func (s *ClientLinkService) readExportSite(ctx context.Context, ids []int64) (map[int64]client.SiteClient, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	batch, ok := s.siteRepo.(ports.SiteReaderBatch)
	if !ok {
		return readExportRecords(ctx, ids, s.readSite, client.ErrSiteNotFound)
	}
	records, err := batch.GetByIDs(ctx, ids)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if err != nil {
		return nil, fmt.Errorf("read site records for export: %w", err)
	}
	for _, record := range records {
		if record.Birthday != nil && !record.Birthday.IsValid() {
			return nil, client.ErrInvalidSourceData
		}
	}
	return records, nil
}

func readExportRecords[ID comparable, Record any](ctx context.Context, ids []ID, read func(context.Context, ID) (Record, error), notFound error) (map[ID]Record, error) {
	records := make(map[ID]Record, len(ids))
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		record, err := read(ctx, id)
		if errors.Is(err, notFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		records[id] = record
	}
	return records, nil
}
