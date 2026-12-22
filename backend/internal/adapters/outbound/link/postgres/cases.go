package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/437i/client-matcher/backend/internal/application/ports"
)

var _ ports.CaseRepo = (*PGLinkRepo)(nil)

const caseColumns = "site_id,source_created_at,discovered_at,state,reason_code,manual_only,search_status,search_completed_at,candidate_ids,candidate_count,verification_status,verification_checked_count,eligible_count,attempt_count,next_attempt_at,revision,linked_link_id,linked_crm_id,first_opened_at,updated_at"

func caseFields(c *ports.MatchingCase) []any {
	return []any{&c.SiteID, &c.SourceCreatedAt, &c.DiscoveredAt, &c.State, &c.ReasonCode, &c.ManualOnly, &c.SearchStatus, &c.SearchCompletedAt, &c.CandidateIDs, &c.CandidateCount, &c.VerificationStatus, &c.VerificationCheckedCount, &c.EligibleCount, &c.AttemptCount, &c.NextAttemptAt, &c.Revision, &c.LinkedLinkID, &c.LinkedCRMID, &c.FirstOpenedAt, &c.UpdatedAt}
}
func (r *PGLinkRepo) ClaimCase(ctx context.Context, owner string, duration time.Duration) (ports.MatchingCase, ports.Lease, error) {
	var c ports.MatchingCase
	var l ports.Lease
	err := r.pool.QueryRow(ctx, "UPDATE matching_cases SET lease_owner=$1,lease_until=clock_timestamp()+$2::interval,generation=generation+1,revision=revision+1 WHERE site_id=(SELECT site_id FROM matching_cases WHERE state IN ('pending','retry_wait') AND NOT manual_only AND (next_attempt_at IS NULL OR next_attempt_at<=clock_timestamp()) AND (lease_until IS NULL OR lease_until<=clock_timestamp()) ORDER BY next_attempt_at NULLS FIRST,site_id FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING "+caseColumns+",lease_owner,generation", owner, pgtype.Interval{Microseconds: duration.Microseconds(), Valid: true}).Scan(append(caseFields(&c), &l.Owner, &l.Generation)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return ports.MatchingCase{}, ports.Lease{}, ports.ErrCaseNotFound
	}
	l.Revision = c.Revision
	return c, l, err
}
func (r *PGLinkRepo) FinishCase(ctx context.Context, id int64, l ports.Lease, c ports.CaseResult) error {
	return pgx.BeginFunc(ctx, r.pool, func(tx pgx.Tx) error {
		err := requireAffected(tx.Exec(ctx, "UPDATE matching_cases SET state=$5,reason_code=$6,manual_only=manual_only OR $5 IN ('needs_review','no_candidates','insufficient_data','search_failed'),search_status=$7,search_completed_at=COALESCE($8,search_completed_at),candidate_ids=COALESCE($9,candidate_ids),candidate_count=CASE WHEN $9::text[] IS NULL THEN candidate_count ELSE $10 END,verification_status=CASE WHEN $11::text IS NULL THEN verification_status ELSE $11 END,verification_checked_count=CASE WHEN $11::text IS NULL THEN verification_checked_count ELSE $12 END,eligible_count=CASE WHEN $11::text IS NULL THEN eligible_count ELSE $13 END,next_attempt_at=$14,attempt_count=attempt_count+1,revision=revision+1,lease_owner=NULL,lease_until=NULL,updated_at=clock_timestamp() WHERE site_id=$1 AND lease_owner=$2 AND generation=$3 AND revision=$4 AND lease_until>clock_timestamp() AND $5 IN ('retry_wait','needs_review','no_candidates','insufficient_data','search_failed')", id, l.Owner, l.Generation, l.Revision, c.State, c.ReasonCode, c.SearchStatus, c.SearchCompletedAt, c.CandidateIDs, c.CandidateCount, c.VerificationStatus, c.VerificationCheckedCount, c.EligibleCount, c.NextAttemptAt))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "INSERT INTO matching_events(event_type,actor_type,site_id,reason_code) VALUES (CASE WHEN $3 IN ('retry_wait','search_failed') THEN 'source_error' ELSE 'search_completed' END,'automatic',$1,$2)", id, c.ReasonCode, c.State)
		return err
	})
}
func (r *PGLinkRepo) GetCase(ctx context.Context, id int64) (ports.MatchingCase, error) {
	var c ports.MatchingCase
	err := r.pool.QueryRow(ctx, "SELECT "+caseColumns+" FROM matching_cases WHERE site_id=$1", id).Scan(caseFields(&c)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return ports.MatchingCase{}, ports.ErrCaseNotFound
	}
	return c, err
}
func (r *PGLinkRepo) ListCases(ctx context.Context, f ports.CaseFilter) ([]ports.MatchingCase, error) {
	limit := f.Limit
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	rows, err := r.pool.Query(ctx, "SELECT "+caseColumns+" FROM matching_cases WHERE (COALESCE(cardinality($1::text[]),0)=0 OR state=ANY($1)) AND ($2::timestamptz IS NULL OR (updated_at,site_id)<($2,$3)) ORDER BY updated_at DESC,site_id DESC LIMIT $4", f.States, f.BeforeUpdatedAt, f.BeforeSiteID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (ports.MatchingCase, error) {
		var c ports.MatchingCase
		err := row.Scan(caseFields(&c)...)
		return c, err
	})
}
