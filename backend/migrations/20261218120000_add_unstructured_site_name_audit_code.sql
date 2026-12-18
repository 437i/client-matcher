-- +goose Up
LOCK TABLE client_links IN ACCESS EXCLUSIVE MODE;

ALTER TABLE client_links DROP CONSTRAINT IF EXISTS chk_client_links_confirmation_codes;
ALTER TABLE client_links ADD CONSTRAINT chk_client_links_confirmation_codes CHECK (
    confirmation_codes <@ ARRAY['name:alias_match','name:probable_match','name:mismatch','name:missing','birthday:mismatch','birthday:missing','name:crm_title_uf_conflict','name:crm_title_uf_role_uncertain','name:unstructured_site_name']::TEXT[]
);

-- +goose Down
LOCK TABLE client_links IN ACCESS EXCLUSIVE MODE;

-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM client_links WHERE confirmation_codes && ARRAY['name:unstructured_site_name']::TEXT[]) THEN
        RAISE EXCEPTION 'client_links contains name:unstructured_site_name; cannot restore previous CHECK';
    END IF;
END;
$$;
-- +goose StatementEnd

ALTER TABLE client_links DROP CONSTRAINT IF EXISTS chk_client_links_confirmation_codes;
ALTER TABLE client_links ADD CONSTRAINT chk_client_links_confirmation_codes CHECK (
    confirmation_codes <@ ARRAY['name:alias_match','name:probable_match','name:mismatch','name:missing','birthday:mismatch','birthday:missing','name:crm_title_uf_conflict','name:crm_title_uf_role_uncertain']::TEXT[]
);
