-- +goose Up

REVOKE ALL ON TABLE outbox_jobs FROM PUBLIC, lexdag_app, lexdag_worker;
GRANT SELECT, INSERT, UPDATE ON TABLE outbox_jobs TO lexdag_app;
GRANT SELECT, UPDATE ON TABLE outbox_jobs TO lexdag_worker;

REVOKE ALL ON TABLE
    repositories,
    branches,
    commits,
    commit_documents,
    pull_requests,
    pr_checks,
    audit_logs
FROM lexdag_worker;

GRANT SELECT ON TABLE
    repositories,
    branches,
    commits,
    commit_documents,
    pull_requests
TO lexdag_worker;

GRANT SELECT, INSERT, UPDATE ON TABLE pr_checks TO lexdag_worker;
GRANT SELECT, INSERT ON TABLE audit_logs TO lexdag_worker;
REVOKE UPDATE, DELETE, TRUNCATE ON TABLE audit_logs FROM lexdag_worker;

CREATE POLICY repositories_worker_select ON repositories
    FOR SELECT
    TO lexdag_worker
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

CREATE POLICY branches_worker_select ON branches
    FOR SELECT
    TO lexdag_worker
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

CREATE POLICY commits_worker_select ON commits
    FOR SELECT
    TO lexdag_worker
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

CREATE POLICY commit_documents_worker_select ON commit_documents
    FOR SELECT
    TO lexdag_worker
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

CREATE POLICY pull_requests_worker_select ON pull_requests
    FOR SELECT
    TO lexdag_worker
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

CREATE POLICY pr_checks_worker_isolation ON pr_checks
    FOR ALL
    TO lexdag_worker
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid))
    WITH CHECK (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

CREATE POLICY audit_logs_worker_select ON audit_logs
    FOR SELECT
    TO lexdag_worker
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

CREATE POLICY audit_logs_worker_insert ON audit_logs
    FOR INSERT
    TO lexdag_worker
    WITH CHECK (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

-- +goose Down

DROP POLICY IF EXISTS audit_logs_worker_insert ON audit_logs;
DROP POLICY IF EXISTS audit_logs_worker_select ON audit_logs;
DROP POLICY IF EXISTS pr_checks_worker_isolation ON pr_checks;
DROP POLICY IF EXISTS pull_requests_worker_select ON pull_requests;
DROP POLICY IF EXISTS commit_documents_worker_select ON commit_documents;
DROP POLICY IF EXISTS commits_worker_select ON commits;
DROP POLICY IF EXISTS branches_worker_select ON branches;
DROP POLICY IF EXISTS repositories_worker_select ON repositories;

REVOKE ALL ON TABLE
    repositories,
    branches,
    commits,
    commit_documents,
    pull_requests,
    pr_checks,
    audit_logs
FROM lexdag_worker;

REVOKE ALL ON TABLE outbox_jobs FROM lexdag_worker, lexdag_app;
