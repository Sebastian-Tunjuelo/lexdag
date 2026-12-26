-- +goose Up

ALTER TABLE embeddings ENABLE ROW LEVEL SECURITY;
ALTER TABLE embeddings FORCE ROW LEVEL SECURITY;

REVOKE ALL ON TABLE embeddings FROM PUBLIC, lexdag_app, lexdag_worker;
GRANT SELECT, INSERT ON TABLE embeddings TO lexdag_app, lexdag_worker;

CREATE POLICY embeddings_app_select ON embeddings
    FOR SELECT
    TO lexdag_app
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

CREATE POLICY embeddings_app_insert ON embeddings
    FOR INSERT
    TO lexdag_app
    WITH CHECK (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

CREATE POLICY embeddings_worker_select ON embeddings
    FOR SELECT
    TO lexdag_worker
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

CREATE POLICY embeddings_worker_insert ON embeddings
    FOR INSERT
    TO lexdag_worker
    WITH CHECK (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

-- +goose Down

DROP POLICY IF EXISTS embeddings_worker_insert ON embeddings;
DROP POLICY IF EXISTS embeddings_worker_select ON embeddings;
DROP POLICY IF EXISTS embeddings_app_insert ON embeddings;
DROP POLICY IF EXISTS embeddings_app_select ON embeddings;

REVOKE ALL ON TABLE embeddings FROM lexdag_app, lexdag_worker;
