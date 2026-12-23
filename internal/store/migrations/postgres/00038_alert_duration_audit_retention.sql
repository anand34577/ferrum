-- +goose Up
-- How long a rule's condition must hold before it raises an alert. 0 keeps
-- the original behaviour: the first reading over the limit alerts.
ALTER TABLE alert_rules ADD COLUMN duration_minutes INTEGER NOT NULL DEFAULT 0;

-- What a lifecycle action was about (the snapshot's name). Lets a dry-run
-- sweep refresh the row it already wrote instead of adding a copy every hour.
ALTER TABLE lifecycle_actions ADD COLUMN subject TEXT NOT NULL DEFAULT '';

-- How long administrative audit entries are kept. Failed sign-ins are capped
-- separately, so they can never push these out.
ALTER TABLE system_settings ADD COLUMN audit_retention_days INTEGER NOT NULL DEFAULT 365;
CREATE INDEX idx_audit_log_action ON audit_log(action, created_at);

-- REST API access now starts switched off, as documented. An instance that
-- never saved these settings but already has working API keys keeps them
-- working: its implicit "on" is written down before the default changes.
INSERT INTO agent_settings (id, mcp_enabled, api_enabled, max_tool_iterations, updated_at)
SELECT 1, 0, 1, 8, '2026-12-24T00:00:00Z'
WHERE NOT EXISTS (SELECT 1 FROM agent_settings)
  AND EXISTS (SELECT 1 FROM api_keys WHERE scope = 'api' AND revoked_at IS NULL);

-- +goose Down
DROP INDEX idx_audit_log_action;
ALTER TABLE system_settings DROP COLUMN audit_retention_days;
ALTER TABLE lifecycle_actions DROP COLUMN subject;
ALTER TABLE alert_rules DROP COLUMN duration_minutes;
