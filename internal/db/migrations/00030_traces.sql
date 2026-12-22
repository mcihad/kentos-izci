-- +goose Up

-- The trace an event belongs to: the steps and log lines of the same
-- request are found by it. Events stored before this migration have none;
-- no traces were kept for them either.
ALTER TABLE events ADD COLUMN trace_id bytea;
CREATE INDEX events_trace_idx ON events (trace_id) WHERE trace_id IS NOT NULL;

-- Like the events, the tables of this file carry no foreign keys on hot
-- paths and are partitioned by day on the server receive time, so that
-- removing old data is dropping partitions.

-- What requests, jobs and page loads are called: "GET /api/orders/{id}".
CREATE TABLE trace_endpoints (
  id         uuid PRIMARY KEY DEFAULT uuidv7(),
  org_id     uuid NOT NULL,
  project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
  -- Kind of work, e.g. "http.server", "queue.process" or "pageload".
  op         text NOT NULL,
  -- Empty for the shared entry that takes the names beyond the limit of a
  -- project.
  name       text NOT NULL,
  first_seen timestamptz NOT NULL DEFAULT now(),
  last_seen  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (project_id, op, name)
);
CREATE INDEX trace_endpoints_org_idx ON trace_endpoints (org_id);
SELECT izci_enable_tenant_rls('trace_endpoints');

-- One row per request a service answered (the entry span of the service in
-- the trace), for lists.
CREATE TABLE trace_requests (
  id           uuid NOT NULL,
  received_at  timestamptz NOT NULL,
  org_id       uuid NOT NULL,
  project_id   uuid NOT NULL,
  endpoint_id  uuid NOT NULL,
  trace_id     bytea NOT NULL,
  span_id      bytea NOT NULL,
  started_at   timestamptz NOT NULL,
  duration_us  bigint NOT NULL,
  failed       boolean NOT NULL,
  -- HTTP status code; 0 when there is none.
  http_status  smallint NOT NULL DEFAULT 0,
  environment  text NOT NULL DEFAULT '',
  release      text NOT NULL DEFAULT '',
  customer_key text NOT NULL DEFAULT '',
  tenant_key   text NOT NULL DEFAULT '',
  server_name  text NOT NULL DEFAULT '',
  PRIMARY KEY (id, received_at)
) PARTITION BY RANGE (received_at);
CREATE INDEX trace_requests_trace_idx ON trace_requests (trace_id);
CREATE INDEX trace_requests_endpoint_idx ON trace_requests (endpoint_id, received_at DESC, id DESC);
CREATE INDEX trace_requests_slowest_idx ON trace_requests (endpoint_id, duration_us DESC);
CREATE INDEX trace_requests_failed_idx ON trace_requests (endpoint_id, received_at DESC, id DESC) WHERE failed;
CREATE INDEX trace_requests_customer_idx ON trace_requests (org_id, customer_key) WHERE customer_key <> '';
CREATE TABLE trace_requests_default PARTITION OF trace_requests DEFAULT;
SELECT izci_enable_tenant_rls('trace_requests');

-- Requests per hour with a histogram of their durations, for the
-- performance page. Bucket i counts durations up to 1 ms * 1.2^i
-- (internal/trace/histogram.go).
CREATE TABLE trace_hourly (
  endpoint_id     uuid NOT NULL REFERENCES trace_endpoints (id) ON DELETE CASCADE,
  hour            timestamptz NOT NULL,
  environment     text NOT NULL,
  -- Empty: the requests of all customers together.
  customer_key    text NOT NULL,
  org_id          uuid NOT NULL,
  project_id      uuid NOT NULL,
  count           bigint NOT NULL,
  failed          bigint NOT NULL,
  duration_sum_us bigint NOT NULL,
  duration_max_us bigint NOT NULL,
  buckets         integer[] NOT NULL,
  PRIMARY KEY (endpoint_id, hour, environment, customer_key)
);
CREATE INDEX trace_hourly_org_idx ON trace_hourly (org_id, hour);
CREATE INDEX trace_hourly_project_idx ON trace_hourly (project_id, hour);
SELECT izci_enable_tenant_rls('trace_hourly');

-- The steps of traces. A row holds the steps of one trace that arrived
-- together from one service; a trace has one or more rows. Everything is
-- kept for TRACE_DAYS here.
CREATE TABLE trace_spans (
  id           uuid NOT NULL,
  received_at  timestamptz NOT NULL,
  org_id       uuid NOT NULL,
  project_id   uuid NOT NULL,
  trace_id     bytea NOT NULL,
  -- The customer the service named; the rows of a customer are found by
  -- it when their data is deleted.
  customer_key text NOT NULL DEFAULT '',
  span_count   integer NOT NULL,
  -- internal/trace.Piece as JSON.
  spans        jsonb NOT NULL,
  PRIMARY KEY (id, received_at)
) PARTITION BY RANGE (received_at);
ALTER TABLE trace_spans ALTER COLUMN spans SET COMPRESSION lz4;
CREATE INDEX trace_spans_trace_idx ON trace_spans (trace_id);
CREATE INDEX trace_spans_customer_idx ON trace_spans (org_id, customer_key) WHERE customer_key <> '';
CREATE TABLE trace_spans_default PARTITION OF trace_spans DEFAULT;
SELECT izci_enable_tenant_rls('trace_spans');

-- Copies of the traces worth keeping longer (trace_marks), for
-- TRACE_KEPT_DAYS.
CREATE TABLE trace_spans_kept (
  id           uuid NOT NULL,
  received_at  timestamptz NOT NULL,
  org_id       uuid NOT NULL,
  project_id   uuid NOT NULL,
  trace_id     bytea NOT NULL,
  customer_key text NOT NULL DEFAULT '',
  span_count   integer NOT NULL,
  spans        jsonb NOT NULL,
  PRIMARY KEY (id, received_at)
) PARTITION BY RANGE (received_at);
ALTER TABLE trace_spans_kept ALTER COLUMN spans SET COMPRESSION lz4;
CREATE INDEX trace_spans_kept_trace_idx ON trace_spans_kept (trace_id);
CREATE INDEX trace_spans_kept_customer_idx ON trace_spans_kept (org_id, customer_key) WHERE customer_key <> '';
CREATE TABLE trace_spans_kept_default PARTITION OF trace_spans_kept DEFAULT;
SELECT izci_enable_tenant_rls('trace_spans_kept');

-- Traces to keep and why. The trace-keep job copies their rows, once soon
-- after the mark and once more later for steps that arrived late.
CREATE TABLE trace_marks (
  org_id     uuid NOT NULL,
  trace_id   bytea NOT NULL,
  -- 1 error event, 2 failed request, 3 slow request, 4 sample.
  reason     smallint NOT NULL,
  copies     smallint NOT NULL DEFAULT 0,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (org_id, trace_id)
);
CREATE INDEX trace_marks_due_idx ON trace_marks (created_at) WHERE copies < 2;
CREATE INDEX trace_marks_created_idx ON trace_marks USING brin (created_at);
SELECT izci_enable_tenant_rls('trace_marks');

-- Log lines at or above the level a project keeps, for LOG_DAYS.
CREATE TABLE logs (
  id           uuid NOT NULL,
  received_at  timestamptz NOT NULL,
  org_id       uuid NOT NULL,
  project_id   uuid NOT NULL,
  trace_id     bytea,
  span_id      bytea,
  logged_at    timestamptz NOT NULL,
  -- OpenTelemetry severity number: 1-4 trace, 5-8 debug, 9-12 info,
  -- 13-16 warning, 17-20 error, 21-24 fatal.
  severity     smallint NOT NULL,
  logger       text NOT NULL DEFAULT '',
  body         text NOT NULL,
  environment  text NOT NULL DEFAULT '',
  release      text NOT NULL DEFAULT '',
  customer_key text NOT NULL DEFAULT '',
  server_name  text NOT NULL DEFAULT '',
  attributes   jsonb NOT NULL DEFAULT '{}',
  PRIMARY KEY (id, received_at)
) PARTITION BY RANGE (received_at);
ALTER TABLE logs ALTER COLUMN attributes SET COMPRESSION lz4;
CREATE INDEX logs_trace_idx ON logs (trace_id) WHERE trace_id IS NOT NULL;
CREATE INDEX logs_project_idx ON logs (project_id, received_at DESC, id DESC);
CREATE INDEX logs_customer_idx ON logs (org_id, customer_key) WHERE customer_key <> '';
CREATE TABLE logs_default PARTITION OF logs DEFAULT;
SELECT izci_enable_tenant_rls('logs');

-- Log lines below warning, for projects that ask for them: they stay for
-- TRACE_DAYS and are copied to logs when their trace is kept.
CREATE TABLE logs_recent (
  id           uuid NOT NULL,
  received_at  timestamptz NOT NULL,
  org_id       uuid NOT NULL,
  project_id   uuid NOT NULL,
  trace_id     bytea,
  span_id      bytea,
  logged_at    timestamptz NOT NULL,
  severity     smallint NOT NULL,
  logger       text NOT NULL DEFAULT '',
  body         text NOT NULL,
  environment  text NOT NULL DEFAULT '',
  release      text NOT NULL DEFAULT '',
  customer_key text NOT NULL DEFAULT '',
  server_name  text NOT NULL DEFAULT '',
  attributes   jsonb NOT NULL DEFAULT '{}',
  PRIMARY KEY (id, received_at)
) PARTITION BY RANGE (received_at);
ALTER TABLE logs_recent ALTER COLUMN attributes SET COMPRESSION lz4;
CREATE INDEX logs_recent_trace_idx ON logs_recent (trace_id) WHERE trace_id IS NOT NULL;
CREATE INDEX logs_recent_project_idx ON logs_recent (project_id, received_at DESC, id DESC);
CREATE INDEX logs_recent_customer_idx ON logs_recent (org_id, customer_key) WHERE customer_key <> '';
CREATE TABLE logs_recent_default PARTITION OF logs_recent DEFAULT;
SELECT izci_enable_tenant_rls('logs_recent');

-- Steps and log lines stored and lost to limits; the error quota does not
-- count them.
ALTER TABLE usage_daily
  ADD COLUMN spans bigint NOT NULL DEFAULT 0,
  ADD COLUMN spans_dropped bigint NOT NULL DEFAULT 0,
  ADD COLUMN logs bigint NOT NULL DEFAULT 0,
  ADD COLUMN logs_dropped bigint NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE usage_daily
  DROP COLUMN spans,
  DROP COLUMN spans_dropped,
  DROP COLUMN logs,
  DROP COLUMN logs_dropped;
DROP TABLE logs_recent;
DROP TABLE logs;
DROP TABLE trace_marks;
DROP TABLE trace_spans_kept;
DROP TABLE trace_spans;
DROP TABLE trace_hourly;
DROP TABLE trace_requests;
DROP TABLE trace_endpoints;
DROP INDEX events_trace_idx;
ALTER TABLE events DROP COLUMN trace_id;
