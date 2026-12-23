package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/437i/client-matcher/backend/internal/application/ports"
	"github.com/437i/client-matcher/backend/internal/domain/link"
)

var (
	_ ports.MatchingLinkRepo = (*PGLinkRepo)(nil)
	_ ports.CaseAutoLinkRepo = (*PGLinkRepo)(nil)
)

func (r *PGLinkRepo) SaveLink(ctx context.Context, w ports.LinkWrite) (link.ClientLink, error) {
	var saved link.ClientLink
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		var err error
		saved, err = saveLink(ctx, tx, w, false)
		return err
	})
	if err != nil {
		return link.ClientLink{}, err
	}
	return saved, nil
}

// Serialize operations per SITE ID, including historical records without a case.
func lockSite(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", id)
	return err
}
func saveLink(ctx context.Context, tx pgx.Tx, w ports.LinkWrite, requireInsert bool) (link.ClientLink, error) {
	d := w.Decision
	var saved link.ClientLink

	origin, event := "manual", "manual_linked"
	var version *int
	if w.AutomaticLease != nil {
		var allowed bool
		err := tx.QueryRow(ctx, "SELECT initialized_at IS NOT NULL AND NOT auto_write_paused FROM site_discovery WHERE source_key=$1 FOR UPDATE", w.SourceKey).Scan(&allowed)
		if err != nil {
			return saved, err
		}
		if !allowed {
			return saved, ports.ErrAutomaticBlocked
		}
		if err := lockSite(ctx, tx, d.SiteID); err != nil {
			return saved, err
		}
		l := w.AutomaticLease
		err = tx.QueryRow(ctx, "SELECT COALESCE(NOT manual_only AND state IN ('pending','retry_wait') AND lease_owner=$2 AND generation=$3 AND revision=$4 AND lease_until>clock_timestamp(),false) FROM matching_cases WHERE site_id=$1 FOR UPDATE", d.SiteID, l.Owner, l.Generation, l.Revision).Scan(&allowed)
		if err != nil {
			return saved, err
		}
		if !allowed {
			return saved, ports.ErrLeaseLost
		}
		revoked, err := wasRevoked(ctx, tx, d.SiteID, d.CRMID)
		if err != nil {
			return saved, err
		}
		if revoked {
			return saved, ports.ErrRevokedPair
		}
		origin, event = "automatic", "auto_linked"
		version = &d.RuleVersion
	} else if err := lockSite(ctx, tx, d.SiteID); err != nil {
		return saved, err
	}
	var reason *string
	var confirmed *time.Time
	var assessment *int
	codes := []string{}
	if d.Confirmation != nil {
		reason = &d.Confirmation.Reason
		confirmed = &d.Confirmation.At
		assessment = &d.RuleVersion
		codes = d.Confirmation.Codes
	}
	err := tx.QueryRow(ctx, "INSERT INTO client_links(crm_id,site_id,manually_confirmed,confirmation_reason,confirmation_codes,confirmed_at,assessment_rule_version,decision_origin,decision_rule_version) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT DO NOTHING RETURNING id,crm_id,site_id,created_at", d.CRMID, d.SiteID, d.Confirmation != nil, reason, codes, confirmed, assessment, origin, version).Scan(&saved.ID, &saved.CRMID, &saved.SiteID, &saved.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, "SELECT id,crm_id,site_id,created_at FROM client_links WHERE site_id=$1", d.SiteID).Scan(&saved.ID, &saved.CRMID, &saved.SiteID, &saved.CreatedAt)
		if err == nil {
			if !requireInsert && saved.CRMID == d.CRMID {
				if w.AutomaticLease != nil {
					_, err = tx.Exec(ctx, "UPDATE matching_cases SET state='linked',reason_code=NULL,manual_only=manual_only,linked_link_id=$2,linked_crm_id=$3,revision=revision+1,lease_owner=NULL,lease_until=NULL,next_attempt_at=NULL,updated_at=clock_timestamp() WHERE site_id=$1", d.SiteID, saved.ID, saved.CRMID)
					return saved, err
				}
				return saved, nil
			}
			return saved, link.ErrSiteAlreadyLinked
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return saved, link.ErrCRMAlreadyLinked
		}
		return saved, err
	}
	if err != nil {
		return saved, mapCreateError(err)
	}
	_, err = tx.Exec(ctx, "INSERT INTO matching_events(event_type,actor_type,actor_ref,site_id,link_id,crm_id,rule_version,snapshot) SELECT $1,$2,$3,site_id,id,crm_id,$4,to_jsonb(client_links) FROM client_links WHERE id=$5", event, origin, w.ActorRef, d.RuleVersion, saved.ID)
	if err != nil {
		return saved, err
	}
	_, err = tx.Exec(ctx, "UPDATE matching_cases SET state='linked',reason_code=NULL,manual_only=manual_only OR $4,linked_link_id=$2,linked_crm_id=$3,revision=revision+1,lease_owner=NULL,lease_until=NULL,next_attempt_at=NULL,updated_at=clock_timestamp() WHERE site_id=$1", d.SiteID, saved.ID, d.CRMID, w.AutomaticLease == nil)
	return saved, err
}

type pairReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func wasRevoked(ctx context.Context, q pairReader, id int64, crm string) (bool, error) {
	var revoked bool
	err := q.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM matching_events WHERE site_id=$1 AND crm_id=$2 AND event_type IN ('link_revoked','link_replaced'))", id, crm).Scan(&revoked)
	return revoked, err
}
func (r *PGLinkRepo) WasPairRevoked(ctx context.Context, id int64, crm string) (bool, error) {
	return wasRevoked(ctx, r.pool, id, crm)
}
func revoke(ctx context.Context, tx pgx.Tx, id uuid.UUID, actor, comment, event string) error {
	var site int64
	if err := tx.QueryRow(ctx, "SELECT site_id FROM client_links WHERE id=$1", id).Scan(&site); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return link.ErrNotFound
		}
		return err
	}
	if err := lockSite(ctx, tx, site); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, "WITH removed AS (DELETE FROM client_links WHERE id=$1 RETURNING *) INSERT INTO matching_events(event_type,actor_type,actor_ref,site_id,link_id,crm_id,comment,snapshot) SELECT $2,'manual',$3,site_id,id,crm_id,$4,to_jsonb(removed) FROM removed", id, event, actor, comment)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return link.ErrNotFound
	}
	_, err = tx.Exec(ctx, "UPDATE matching_cases SET state='needs_review',reason_code='link_revoked',manual_only=true,linked_link_id=NULL,linked_crm_id=NULL,lease_owner=NULL,lease_until=NULL,revision=revision+1,updated_at=clock_timestamp() WHERE site_id=$1", site)
	return err
}
func (r *PGLinkRepo) RevokeLink(ctx context.Context, id uuid.UUID, actor, comment string) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error { return revoke(ctx, tx, id, actor, comment, "link_revoked") })
}
func (r *PGLinkRepo) ReplaceLink(ctx context.Context, id uuid.UUID, w ports.LinkWrite, comment string) (link.ClientLink, error) {
	var saved link.ClientLink
	if w.AutomaticLease != nil {
		return saved, ports.ErrAutomaticBlocked
	}
	err := pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		if err := revoke(ctx, tx, id, w.ActorRef, comment, "link_replaced"); err != nil {
			return err
		}
		var err error
		saved, err = saveLink(ctx, tx, w, true)
		return err
	})
	if err != nil {
		return link.ClientLink{}, err
	}
	return saved, nil
}
