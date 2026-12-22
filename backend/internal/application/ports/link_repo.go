package ports

import (
	"context"

	"github.com/437i/client-matcher/backend/internal/domain/link"
	"github.com/google/uuid"
)

type ClientLinkRepo interface {
	LinkByID(ctx context.Context, id uuid.UUID) (link.ClientLink, error)
	LookupExcluding(ctx context.Context, excludeLinkID uuid.UUID, crmID string, siteID int64) (crmOccupied, siteOccupied bool, err error)
	LookupBySourceIDs(ctx context.Context, crmID string, siteID int64) (crmOccupied, siteOccupied bool, err error)
	Create(ctx context.Context, data link.Decision) (link.ClientLink, error)
	RevokeLink(context.Context, uuid.UUID, string, string) error
	ReplaceLink(context.Context, uuid.UUID, LinkWrite, string) (link.ClientLink, error)
	List(ctx context.Context) ([]link.ClientLink, error)
}
