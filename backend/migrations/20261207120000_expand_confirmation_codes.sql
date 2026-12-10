-- +goose Up
LOCK TABLE client_links IN ACCESS EXCLUSIVE MODE;

ALTER TABLE client_links DROP CONSTRAINT IF EXISTS chk_client_links_confirmation_codes;
ALTER TABLE client_links ADD CONSTRAINT chk_client_links_confirmation_codes CHECK (
    confirmation_codes <@ ARRAY['name:alias_match','name:probable_match','name:mismatch','name:missing','birthday:mismatch','birthday:missing','name:crm_title_uf_conflict','name:crm_title_uf_role_uncertain']::TEXT[]
);

ALTER TABLE client_links DROP CONSTRAINT IF EXISTS chk_client_links_confirmation_consistency;
ALTER TABLE client_links ADD CONSTRAINT chk_client_links_confirmation_consistency CHECK (
    (manually_confirmed = FALSE AND confirmation_reason IS NULL AND confirmed_at IS NULL AND cardinality(confirmation_codes) = 0)
    OR
    (manually_confirmed = TRUE AND confirmation_reason IS NOT NULL AND char_length(btrim(confirmation_reason)) BETWEEN 0 AND 1000 AND confirmed_at IS NOT NULL AND assessment_rule_version IS NOT NULL AND assessment_rule_version > 0 AND cardinality(confirmation_codes) > 0)
);

-- +goose Down
LOCK TABLE client_links IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM client_links WHERE confirmation_codes && ARRAY['name:crm_title_uf_conflict','name:crm_title_uf_role_uncertain']::TEXT[]) THEN
        RAISE EXCEPTION 'client_links contains new confirmation codes; cannot restore previous CHECK';
    END IF;
    IF EXISTS (SELECT 1 FROM client_links WHERE manually_confirmed = TRUE AND char_length(btrim(confirmation_reason)) < 1) THEN
        RAISE EXCEPTION 'client_links contains zero-length confirmation reasons; cannot restore previous CHECK';
    END IF;
END;
$$;
-- +goose StatementEnd

ALTER TABLE client_links DROP CONSTRAINT IF EXISTS chk_client_links_confirmation_codes;
ALTER TABLE client_links ADD CONSTRAINT chk_client_links_confirmation_codes CHECK (
    confirmation_codes <@ ARRAY['name:alias_match','name:probable_match','name:mismatch','name:missing','birthday:mismatch','birthday:missing']::TEXT[]
);

ALTER TABLE client_links DROP CONSTRAINT IF EXISTS chk_client_links_confirmation_consistency;
ALTER TABLE client_links ADD CONSTRAINT chk_client_links_confirmation_consistency CHECK (
    (manually_confirmed = FALSE AND confirmation_reason IS NULL AND confirmed_at IS NULL AND cardinality(confirmation_codes) = 0)
    OR
    (manually_confirmed = TRUE AND confirmation_reason IS NOT NULL AND char_length(btrim(confirmation_reason)) BETWEEN 1 AND 1000 AND confirmed_at IS NOT NULL AND assessment_rule_version IS NOT NULL AND assessment_rule_version > 0 AND cardinality(confirmation_codes) > 0)
);
