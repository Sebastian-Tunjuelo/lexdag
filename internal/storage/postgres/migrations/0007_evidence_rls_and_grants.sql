-- +goose Up

ALTER TABLE evidence_items ENABLE ROW LEVEL SECURITY;
ALTER TABLE evidence_items FORCE ROW LEVEL SECURITY;

CREATE POLICY evidence_items_tenant_select ON evidence_items
    FOR SELECT
    TO lexdag_app
    USING (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

CREATE POLICY evidence_items_tenant_insert ON evidence_items
    FOR INSERT
    TO lexdag_app
    WITH CHECK (organization_id = (SELECT NULLIF(current_setting('app.org_id', true), '')::uuid));

REVOKE ALL ON TABLE evidence_items FROM PUBLIC, lexdag_app;
GRANT SELECT, INSERT ON TABLE evidence_items TO lexdag_app;

-- +goose Down

REVOKE ALL ON TABLE evidence_items FROM lexdag_app;

DROP POLICY IF EXISTS evidence_items_tenant_insert ON evidence_items;
DROP POLICY IF EXISTS evidence_items_tenant_select ON evidence_items;
ALTER TABLE evidence_items NO FORCE ROW LEVEL SECURITY;
ALTER TABLE evidence_items DISABLE ROW LEVEL SECURITY;
