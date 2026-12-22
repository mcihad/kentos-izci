-- +goose Up

-- Uptime checks: addresses izci requests at an interval to see whether they
-- answer as expected. A check belongs to a project; its outages become
-- issues of that project.
CREATE TABLE uptime_checks (
  id                     uuid PRIMARY KEY DEFAULT uuidv7(),
  org_id                 uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
  project_id             uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  name                   text NOT NULL,
  url                    text NOT NULL,
  method                 text NOT NULL DEFAULT 'GET' CHECK (method IN ('GET', 'HEAD')),
  -- Status codes that count as up: codes and ranges, e.g. "200-299,401".
  expected_status        text NOT NULL DEFAULT '200-299',
  -- Text the page must contain; empty accepts any page.
  expected_text          text NOT NULL DEFAULT '',
  environment            text NOT NULL DEFAULT 'production',
  interval_seconds       integer NOT NULL DEFAULT 60 CHECK (interval_seconds BETWEEN 60 AND 3600),
  timeout_seconds        integer NOT NULL DEFAULT 10 CHECK (timeout_seconds BETWEEN 1 AND 30),
  -- Failed requests in a row that make an outage.
  failure_threshold      integer NOT NULL DEFAULT 3 CHECK (failure_threshold BETWEEN 1 AND 10),
  paused                 boolean NOT NULL DEFAULT false,
  -- Planned maintenance: until then failures raise nothing and do not count
  -- against the availability.
  muted_until            timestamptz,
  -- Grows with every change of the settings; the result of a request made
  -- with older settings is dropped.
  revision               integer NOT NULL DEFAULT 1,

  -- State. "pending" until the first request finished.
  status                 text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'up', 'down')),
  status_since           timestamptz,
  -- Failed requests in a row, and since when.
  failures               integer NOT NULL DEFAULT 0,
  failing_since          timestamptz,
  -- While down: since when requests succeed again.
  recovering_since       timestamptz,
  -- When the next request is due; also the lease of the instance that is
  -- working on the check.
  next_check_at          timestamptz NOT NULL DEFAULT now(),
  last_checked_at        timestamptz,
  -- Result of the last request, as in uptime_results.
  last_outcome           text NOT NULL DEFAULT '',
  last_reason            text NOT NULL DEFAULT '',
  last_status_code       integer NOT NULL DEFAULT 0,
  last_latency_ms        integer,
  certificate_expires_at timestamptz,
  -- The open issue about an expiring certificate, and its last event.
  certificate_issue_id   uuid REFERENCES issues (id) ON DELETE SET NULL,
  certificate_warned_at  timestamptz,

  created_by             uuid REFERENCES users (id) ON DELETE SET NULL,
  created_at             timestamptz NOT NULL DEFAULT now(),
  updated_at             timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX uptime_checks_org_idx ON uptime_checks (org_id, name);
CREATE INDEX uptime_checks_project_idx ON uptime_checks (project_id);
CREATE INDEX uptime_checks_due_idx ON uptime_checks (next_check_at) WHERE NOT paused;
SELECT izci_enable_tenant_rls('uptime_checks');

-- Every request of the last 30 days.
CREATE TABLE uptime_results (
  check_id    uuid NOT NULL REFERENCES uptime_checks (id) ON DELETE CASCADE,
  org_id      uuid NOT NULL,
  checked_at  timestamptz NOT NULL,
  -- "up", "down", "unknown" (izci had no connection itself) or
  -- "maintenance" (failed while muted).
  outcome     text NOT NULL,
  -- Why it failed, e.g. "timeout" or "status"; see internal/uptime.
  reason      text NOT NULL DEFAULT '',
  status_code integer NOT NULL DEFAULT 0,
  latency_ms  integer,
  PRIMARY KEY (check_id, checked_at)
);
CREATE INDEX uptime_results_checked_idx ON uptime_results USING brin (checked_at);
SELECT izci_enable_tenant_rls('uptime_results');

-- Totals per hour, kept for 13 months.
CREATE TABLE uptime_hourly (
  check_id         uuid NOT NULL REFERENCES uptime_checks (id) ON DELETE CASCADE,
  org_id           uuid NOT NULL,
  hour             timestamptz NOT NULL,
  -- Seconds of the hour covered by requests with a known result. Gaps (izci
  -- was down, the check was paused) say nothing about the address.
  measured_seconds integer NOT NULL DEFAULT 0,
  -- The part of them that belongs to outages.
  down_seconds     integer NOT NULL DEFAULT 0,
  checks           integer NOT NULL DEFAULT 0,
  failed           integer NOT NULL DEFAULT 0,
  latency_count    integer NOT NULL DEFAULT 0,
  latency_sum_ms   bigint NOT NULL DEFAULT 0,
  latency_max_ms   integer NOT NULL DEFAULT 0,
  PRIMARY KEY (check_id, hour)
);
CREATE INDEX uptime_hourly_org_idx ON uptime_hourly (org_id, hour);
CREATE INDEX uptime_hourly_hour_idx ON uptime_hourly (hour);
SELECT izci_enable_tenant_rls('uptime_hourly');

-- Outages: from the first failed request to the first successful one.
CREATE TABLE uptime_outages (
  id          uuid PRIMARY KEY DEFAULT uuidv7(),
  org_id      uuid NOT NULL,
  check_id    uuid NOT NULL REFERENCES uptime_checks (id) ON DELETE CASCADE,
  started_at  timestamptz NOT NULL,
  -- NULL while the address is down.
  ended_at    timestamptz,
  -- Latest reason and status code.
  reason      text NOT NULL,
  status_code integer NOT NULL DEFAULT 0,
  issue_id    uuid REFERENCES issues (id) ON DELETE SET NULL,
  -- When the outage last added an event to its issue.
  event_at    timestamptz,
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX uptime_outages_open_idx ON uptime_outages (check_id) WHERE ended_at IS NULL;
CREATE INDEX uptime_outages_check_idx ON uptime_outages (check_id, started_at DESC, id DESC);
CREATE INDEX uptime_outages_org_idx ON uptime_outages (org_id, started_at DESC, id DESC);
SELECT izci_enable_tenant_rls('uptime_outages');

-- +goose Down
DROP TABLE uptime_outages;
DROP TABLE uptime_hourly;
DROP TABLE uptime_results;
DROP TABLE uptime_checks;
