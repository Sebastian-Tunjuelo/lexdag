-- +goose Up

ALTER TABLE pull_requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE pull_requests FORCE ROW LEVEL SECURITY;

CREATE POLICY pull_requests_tenant_isolation ON pull_requests
    FOR ALL
    TO lexdag_app
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid))
    WITH CHECK (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

ALTER TABLE pr_citations ENABLE ROW LEVEL SECURITY;
ALTER TABLE pr_citations FORCE ROW LEVEL SECURITY;

CREATE POLICY pr_citations_tenant_isolation ON pr_citations
    FOR ALL
    TO lexdag_app
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid))
    WITH CHECK (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

ALTER TABLE pr_reviews ENABLE ROW LEVEL SECURITY;
ALTER TABLE pr_reviews FORCE ROW LEVEL SECURITY;

CREATE POLICY pr_reviews_tenant_select ON pr_reviews
    FOR SELECT
    TO lexdag_app
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

CREATE POLICY pr_reviews_tenant_insert ON pr_reviews
    FOR INSERT
    TO lexdag_app
    WITH CHECK (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

ALTER TABLE pr_checks ENABLE ROW LEVEL SECURITY;
ALTER TABLE pr_checks FORCE ROW LEVEL SECURITY;

CREATE POLICY pr_checks_tenant_isolation ON pr_checks
    FOR ALL
    TO lexdag_app
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid))
    WITH CHECK (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

REVOKE ALL ON TABLE
    pull_requests,
    pr_citations,
    pr_reviews,
    pr_checks
FROM PUBLIC, lexdag_app;

GRANT SELECT, INSERT, UPDATE ON TABLE pull_requests, pr_checks TO lexdag_app;
GRANT SELECT, INSERT, DELETE ON TABLE pr_citations TO lexdag_app;
GRANT SELECT, INSERT ON TABLE pr_reviews TO lexdag_app;

-- +goose Down

REVOKE ALL ON TABLE
    pull_requests,
    pr_citations,
    pr_reviews,
    pr_checks
FROM lexdag_app;

DROP POLICY IF EXISTS pr_checks_tenant_isolation ON pr_checks;
ALTER TABLE pr_checks NO FORCE ROW LEVEL SECURITY;
ALTER TABLE pr_checks DISABLE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS pr_reviews_tenant_insert ON pr_reviews;
DROP POLICY IF EXISTS pr_reviews_tenant_select ON pr_reviews;
ALTER TABLE pr_reviews NO FORCE ROW LEVEL SECURITY;
ALTER TABLE pr_reviews DISABLE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS pr_citations_tenant_isolation ON pr_citations;
ALTER TABLE pr_citations NO FORCE ROW LEVEL SECURITY;
ALTER TABLE pr_citations DISABLE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS pull_requests_tenant_isolation ON pull_requests;
ALTER TABLE pull_requests NO FORCE ROW LEVEL SECURITY;
ALTER TABLE pull_requests DISABLE ROW LEVEL SECURITY;
