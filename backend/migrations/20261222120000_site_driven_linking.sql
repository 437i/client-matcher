-- +goose Up
ALTER TABLE client_links
    ADD COLUMN decision_origin TEXT NOT NULL DEFAULT 'manual',
    ADD COLUMN decision_rule_version INTEGER,
    ADD CONSTRAINT chk_client_links_decision_origin CHECK (
        (decision_origin = 'manual' AND decision_rule_version IS NULL) OR
        (decision_origin = 'automatic' AND decision_rule_version IS NOT NULL AND decision_rule_version > 0
         AND NOT manually_confirmed AND assessment_rule_version IS NULL)
    );
CREATE TABLE site_discovery (
    source_key TEXT PRIMARY KEY,
    initial_boundary_at TIMESTAMP(6),
    initial_max_id BIGINT,
    initial_max_created_at TIMESTAMP(6),
    cursor_created_at TIMESTAMP(6),
    cursor_id BIGINT,
    reconcile_cursor_id BIGINT,
    reconcile_upper_id BIGINT,
    initialized_at TIMESTAMPTZ,
    last_success_at TIMESTAMPTZ,
    last_reconciled_at TIMESTAMPTZ,
    lease_owner TEXT,
    lease_until TIMESTAMPTZ,
    generation BIGINT NOT NULL DEFAULT 0,
    auto_write_paused BOOLEAN NOT NULL DEFAULT FALSE,
    last_error_category TEXT CHECK (last_error_category IN ('unavailable', 'invalid_data', 'timeout', 'storage_error'))
);
CREATE TABLE site_discovery_baseline_ids (
    source_key TEXT NOT NULL REFERENCES site_discovery(source_key),
    site_id BIGINT NOT NULL,
    PRIMARY KEY (source_key, site_id)
);
CREATE TABLE matching_cases (
    site_id BIGINT PRIMARY KEY,
    source_created_at TIMESTAMP(6),
    discovered_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    state TEXT NOT NULL CHECK (state IN ('pending', 'retry_wait', 'needs_review', 'no_candidates', 'insufficient_data', 'search_failed', 'linked')),
    reason_code TEXT,
    manual_only BOOLEAN NOT NULL DEFAULT FALSE,
    search_status TEXT,
    search_completed_at TIMESTAMPTZ,
    candidate_ids TEXT[] NOT NULL DEFAULT '{}',
    candidate_count INTEGER NOT NULL DEFAULT 0 CHECK (candidate_count >= 0),
    verification_status TEXT,
    verification_checked_count INTEGER NOT NULL DEFAULT 0 CHECK (verification_checked_count >= 0),
    eligible_count INTEGER NOT NULL DEFAULT 0 CHECK (eligible_count >= 0),
    attempt_count INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    next_attempt_at TIMESTAMPTZ,
    lease_owner TEXT,
    lease_until TIMESTAMPTZ,
    generation BIGINT NOT NULL DEFAULT 0,
    revision BIGINT NOT NULL DEFAULT 0,
    linked_link_id UUID,
    linked_crm_id TEXT,
    first_opened_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE INDEX matching_cases_queue_idx ON matching_cases(state, next_attempt_at);
CREATE INDEX matching_cases_list_idx ON matching_cases(updated_at, site_id);
CREATE TABLE matching_events (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    event_type TEXT NOT NULL CHECK (event_type IN ('discovered', 'search_completed', 'auto_linked', 'manual_linked', 'manual_required', 'retry_requested', 'link_revoked', 'link_replaced', 'auto_paused', 'auto_resumed', 'source_error', 'would_auto_link')),
    actor_type TEXT NOT NULL CHECK (actor_type IN ('automatic', 'manual', 'system')),
    actor_ref TEXT,
    site_id BIGINT,
    link_id UUID,
    crm_id TEXT,
    previous_link_id UUID,
    previous_crm_id TEXT,
    rule_version INTEGER,
    reason_code TEXT,
    comment TEXT,
    snapshot JSONB NOT NULL DEFAULT '{}'
);
CREATE INDEX matching_events_site_time_idx ON matching_events(site_id, occurred_at);
CREATE INDEX matching_events_pair_idx ON matching_events(site_id, crm_id);
-- +goose StatementBegin
CREATE FUNCTION reject_matching_event_mutation() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'matching_events history is immutable';
END;
$$;
-- +goose StatementEnd
CREATE TRIGGER matching_events_immutable BEFORE UPDATE OR DELETE OR TRUNCATE ON matching_events
    FOR EACH STATEMENT EXECUTE FUNCTION reject_matching_event_mutation();
-- +goose Down
LOCK TABLE client_links, site_discovery, site_discovery_baseline_ids, matching_cases, matching_events IN ACCESS EXCLUSIVE MODE;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM client_links WHERE decision_origin = 'automatic')
        OR EXISTS (SELECT 1 FROM site_discovery)
        OR EXISTS (SELECT 1 FROM site_discovery_baseline_ids)
        OR EXISTS (SELECT 1 FROM matching_cases)
        OR EXISTS (SELECT 1 FROM matching_events) THEN
        RAISE EXCEPTION 'site-driven linking contains data; cannot roll back without preserving history';
    END IF;
END;
$$;
-- +goose StatementEnd
DROP TABLE matching_events, matching_cases, site_discovery_baseline_ids, site_discovery;
DROP FUNCTION reject_matching_event_mutation();
ALTER TABLE client_links DROP CONSTRAINT chk_client_links_decision_origin,
    DROP COLUMN decision_origin, DROP COLUMN decision_rule_version;
