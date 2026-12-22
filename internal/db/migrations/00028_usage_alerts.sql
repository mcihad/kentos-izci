-- +goose Up

-- Events a project lost to its rate limit or to the organization's monthly
-- quota, per hour. usage_daily keeps the organization's totals; this says
-- which project lost them, when and why.
CREATE TABLE project_rejected_hourly (
  org_id     uuid NOT NULL,
  project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  hour       timestamptz NOT NULL,
  -- izci.api.v1.RejectionReason
  reason     smallint NOT NULL,
  count      bigint NOT NULL,
  PRIMARY KEY (project_id, hour, reason)
);
CREATE INDEX project_rejected_hourly_org_idx ON project_rejected_hourly (org_id, hour);
CREATE INDEX project_rejected_hourly_hour_idx ON project_rejected_hourly (hour);
SELECT izci_enable_tenant_rls('project_rejected_hourly');

-- Usage notices already sent, so that a full quota or a flooding project is
-- announced once instead of every minute.
CREATE TABLE usage_alerts (
  id         uuid PRIMARY KEY DEFAULT uuidv7(),
  org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
  -- Set for lost events; quota notices are about the organization.
  project_id uuid REFERENCES projects (id) ON DELETE CASCADE,
  -- 1 quota nearly used, 2 quota exhausted, 3 events lost to a rate limit.
  kind       smallint NOT NULL,
  -- Quota notices: the month they are about and the limit that applied. A
  -- changed limit is announced again.
  month       date,
  event_limit bigint,
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX usage_alerts_org_idx ON usage_alerts (org_id, kind, created_at DESC);
SELECT izci_enable_tenant_rls('usage_alerts');

-- Usage notices have no issue.
ALTER TABLE user_notifications ALTER COLUMN issue_id DROP NOT NULL;

-- Recovery notices go to the channels that heard about the issue.
CREATE INDEX notification_outbox_issue_idx ON notification_outbox (issue_id, created_at DESC) WHERE issue_id IS NOT NULL;

-- When the current streak of failed runs began: recovery notices say how
-- long the job was failing.
ALTER TABLE monitor_environments ADD COLUMN failing_since timestamptz;

-- +goose Down
ALTER TABLE monitor_environments DROP COLUMN failing_since;
DROP INDEX notification_outbox_issue_idx;
DELETE FROM user_notifications WHERE issue_id IS NULL;
ALTER TABLE user_notifications ALTER COLUMN issue_id SET NOT NULL;
DROP TABLE usage_alerts;
DROP TABLE project_rejected_hourly;
