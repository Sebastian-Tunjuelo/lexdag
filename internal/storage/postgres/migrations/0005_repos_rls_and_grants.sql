-- +goose Up

ALTER TABLE user_keys ENABLE ROW LEVEL SECURITY;
ALTER TABLE user_keys FORCE ROW LEVEL SECURITY;

CREATE POLICY user_keys_tenant_isolation ON user_keys
    FOR ALL
    TO lexdag_app
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid))
    WITH CHECK (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

ALTER TABLE repositories ENABLE ROW LEVEL SECURITY;
ALTER TABLE repositories FORCE ROW LEVEL SECURITY;

CREATE POLICY repositories_tenant_isolation ON repositories
    FOR ALL
    TO lexdag_app
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid))
    WITH CHECK (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

ALTER TABLE commits ENABLE ROW LEVEL SECURITY;
ALTER TABLE commits FORCE ROW LEVEL SECURITY;

CREATE POLICY commits_tenant_select ON commits
    FOR SELECT
    TO lexdag_app
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

CREATE POLICY commits_tenant_insert ON commits
    FOR INSERT
    TO lexdag_app
    WITH CHECK (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

ALTER TABLE commit_documents ENABLE ROW LEVEL SECURITY;
ALTER TABLE commit_documents FORCE ROW LEVEL SECURITY;

CREATE POLICY commit_documents_tenant_select ON commit_documents
    FOR SELECT
    TO lexdag_app
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

CREATE POLICY commit_documents_tenant_insert ON commit_documents
    FOR INSERT
    TO lexdag_app
    WITH CHECK (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

ALTER TABLE branches ENABLE ROW LEVEL SECURITY;
ALTER TABLE branches FORCE ROW LEVEL SECURITY;

CREATE POLICY branches_tenant_isolation ON branches
    FOR ALL
    TO lexdag_app
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid))
    WITH CHECK (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

REVOKE ALL ON TABLE
    user_keys,
    repositories,
    commits,
    commit_documents,
    branches
FROM PUBLIC, lexdag_app;

GRANT SELECT, INSERT, UPDATE ON TABLE user_keys, repositories TO lexdag_app;
GRANT SELECT, INSERT ON TABLE commits, commit_documents TO lexdag_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE branches TO lexdag_app;

-- +goose Down

REVOKE ALL ON TABLE
    user_keys,
    repositories,
    commits,
    commit_documents,
    branches
FROM lexdag_app;

DROP POLICY IF EXISTS branches_tenant_isolation ON branches;
ALTER TABLE branches NO FORCE ROW LEVEL SECURITY;
ALTER TABLE branches DISABLE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS commit_documents_tenant_insert ON commit_documents;
DROP POLICY IF EXISTS commit_documents_tenant_select ON commit_documents;
ALTER TABLE commit_documents NO FORCE ROW LEVEL SECURITY;
ALTER TABLE commit_documents DISABLE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS commits_tenant_insert ON commits;
DROP POLICY IF EXISTS commits_tenant_select ON commits;
ALTER TABLE commits NO FORCE ROW LEVEL SECURITY;
ALTER TABLE commits DISABLE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS repositories_tenant_isolation ON repositories;
ALTER TABLE repositories NO FORCE ROW LEVEL SECURITY;
ALTER TABLE repositories DISABLE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS user_keys_tenant_isolation ON user_keys;
ALTER TABLE user_keys NO FORCE ROW LEVEL SECURITY;
ALTER TABLE user_keys DISABLE ROW LEVEL SECURITY;
