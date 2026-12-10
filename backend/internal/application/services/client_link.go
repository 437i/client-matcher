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

func (s *ClientLinkService) CreateLink(ctx context.Context, crmID string, siteID int64, token *string, confirmed bool, reason string) (link.ClientLink, error) {
	crmID = strings.TrimSpace(crmID)
	if crmID == "" {
		return link.ClientLink{}, ErrInvalidID
	}
	if token == nil || strings.TrimSpace(*token) == "" {
		return link.ClientLink{}, ErrAssessmentTokenRequired
	}
	claims, err := s.tokens.Verify(ctx, *token, crmID, siteID)
	if err != nil {
		return link.ClientLink{}, err
	}
	if claims.RuleVersion != matcher.RuleVersion {
		return link.ClientLink{}, ErrAssessmentStale
	}
	crm, err := s.readCRM(ctx, crmID)
	if err != nil {
		return link.ClientLink{}, err
	}
	site, err := s.readSite(ctx, siteID)
	if err != nil {
		return link.ClientLink{}, err
	}
	if claims.Fingerprint != s.tokens.Fingerprint(crm, site) {
		return link.ClientLink{}, ErrAssessmentStale
	}
	crmOccupied, siteOccupied, err := s.linkRepo.LookupBySourceIDs(ctx, crmID, siteID)
	if err != nil {
		return link.ClientLink{}, fmt.Errorf("lookup links: %w", err)
	}
	if crmOccupied {
		return link.ClientLink{}, link.ErrCRMAlreadyLinked
	}
	if siteOccupied {
		return link.ClientLink{}, link.ErrSiteAlreadyLinked
	}
	assessment := matcher.Assess(crm, site)
	reason = strings.TrimSpace(reason)
	decision := link.Decision{CRMID: crmID, SiteID: siteID, RuleVersion: matcher.RuleVersion}
	if assessment.ConfirmationRequired {
		if !confirmed {
			return link.ClientLink{}, ErrConfirmationRequired
		}
		if utf8.RuneCountInString(reason) > 1000 || strings.ContainsRune(reason, 0) {
			return link.ClientLink{}, ErrInvalidConfirmation
		}
		now := s.clock.Now().UTC()
		decision.Confirmation = &link.Confirmation{Reason: reason, Codes: assessment.ConfirmationCodes(), At: now}
	} else if confirmed || reason != "" {
		return link.ClientLink{}, ErrInvalidConfirmation
	}
	if err := ctx.Err(); err != nil {
		return link.ClientLink{}, err
	}
	return s.linkRepo.Create(ctx, decision)
}

func (s *ClientLinkService) GetList(ctx context.Context) ([]link.ClientLink, error) {
	return s.linkRepo.List(ctx)
}

type ExportRow struct {
	CRMID  string
	SiteID int64
	CRM    *client.CRMClient
	Site   *client.SiteClient
}

func (s *ClientLinkService) ExportLinks(ctx context.Context) ([]ExportRow, error) {
	links, err := s.GetList(ctx)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	rows := make([]ExportRow, 0, len(links))
	for _, saved := range links {
		row := ExportRow{CRMID: saved.CRMID, SiteID: saved.SiteID}
		crm, err := s.crmRepo.GetByID(ctx, saved.CRMID)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		switch {
		case err == nil:
			if crm.Birthday != nil && !crm.Birthday.IsValid() {
				return nil, client.ErrInvalidSourceData
			}
			row.CRM = &crm
		case !errors.Is(err, client.ErrCRMNotFound):
			return nil, fmt.Errorf("read CRM record for export: %w", err)
		}
		site, err := s.readSite(ctx, saved.SiteID)
		switch {
		case err == nil:
			row.Site = &site
		case !errors.Is(err, client.ErrSiteNotFound):
			return nil, err
		}
		rows = append(rows, row)
	}
	return rows, nil
}
