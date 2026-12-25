-- +goose Up

ALTER TABLE invitations ENABLE ROW LEVEL SECURITY;
ALTER TABLE invitations FORCE ROW LEVEL SECURITY;

CREATE POLICY invitations_tenant_isolation ON invitations
    FOR ALL
    TO lexdag_app
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid))
    WITH CHECK (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

ALTER TABLE audit_logs ENABLE ROW LEVEL SECURITY;
ALTER TABLE audit_logs FORCE ROW LEVEL SECURITY;

CREATE POLICY audit_logs_tenant_select ON audit_logs
    FOR SELECT
    TO lexdag_app
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

CREATE POLICY audit_logs_tenant_insert ON audit_logs
    FOR INSERT
    TO lexdag_app
    WITH CHECK (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

REVOKE ALL ON TABLE
    organizations,
    users,
    memberships,
    sessions,
    personal_access_tokens,
    invitations,
    server_keys,
    audit_logs
FROM PUBLIC, lexdag_app;

GRANT SELECT, INSERT, UPDATE, DELETE ON TABLE
    organizations,
    users,
    memberships,
    sessions,
    personal_access_tokens,
    invitations
TO lexdag_app;

GRANT SELECT, INSERT, UPDATE ON TABLE server_keys TO lexdag_app;
GRANT SELECT, INSERT ON TABLE audit_logs TO lexdag_app;
REVOKE UPDATE, DELETE, TRUNCATE ON TABLE audit_logs FROM lexdag_app;

-- +goose Down

REVOKE ALL ON TABLE
    organizations,
    users,
    memberships,
    sessions,
    personal_access_tokens,
    invitations,
    server_keys,
    audit_logs
FROM lexdag_app;

DROP POLICY IF EXISTS audit_logs_tenant_insert ON audit_logs;
DROP POLICY IF EXISTS audit_logs_tenant_select ON audit_logs;
ALTER TABLE audit_logs NO FORCE ROW LEVEL SECURITY;
ALTER TABLE audit_logs DISABLE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS invitations_tenant_isolation ON invitations;
ALTER TABLE invitations NO FORCE ROW LEVEL SECURITY;
ALTER TABLE invitations DISABLE ROW LEVEL SECURITY;
