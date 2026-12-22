package store

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Why a trace is kept (trace_marks.reason, izci.api.v1.TraceKeptReason).
const (
	TraceKeptError  int16 = 1
	TraceKeptFailed int16 = 2
	TraceKeptSlow   int16 = 3
	TraceKeptSample int16 = 4
)

// TraceSpans is a row of trace_spans: spans of one trace that arrived
// together.
type TraceSpans struct {
	ID         uuid.UUID
	ReceivedAt time.Time
	OrgID      uuid.UUID
	ProjectID  uuid.UUID
	TraceID    []byte
	// CustomerKey is the customer the service named, if any.
	CustomerKey string
	SpanCount   int
	// Spans is a trace.Piece as JSON.
	Spans string
}

// InsertTraceSpans stores spans.
func InsertTraceSpans(ctx context.Context, q Querier, rows []TraceSpans) error {
	if len(rows) == 0 {
		return nil
	}
	n := len(rows)
	id, received, org, project := make([]uuid.UUID, n), make([]time.Time, n), make([]uuid.UUID, n), make([]uuid.UUID, n)
	trace, customer, count, spans := make([][]byte, n), make([]string, n), make([]int32, n), make([]string, n)
	for i, r := range rows {
		id[i], received[i], org[i], project[i], trace[i] = r.ID, r.ReceivedAt, r.OrgID, r.ProjectID, r.TraceID
		customer[i], count[i], spans[i] = r.CustomerKey, int32(r.SpanCount), r.Spans
	}
	_, err := q.Exec(ctx, `
		INSERT INTO trace_spans (id, received_at, org_id, project_id, trace_id, customer_key, span_count, spans)
		SELECT i, r, o, p, t, k, c, s::jsonb
		FROM unnest($1::uuid[], $2::timestamptz[], $3::uuid[], $4::uuid[], $5::bytea[], $6::text[], $7::int[], $8::text[]) AS u(i, r, o, p, t, k, c, s)`,
		id, received, org, project, trace, customer, count, spans)
	if err != nil {
		return fmt.Errorf("insert trace spans: %w", err)
	}
	return nil
}

// TraceRequest is a request a service answered.
type TraceRequest struct {
	ID          uuid.UUID
	ReceivedAt  time.Time
	OrgID       uuid.UUID
	ProjectID   uuid.UUID
	EndpointID  uuid.UUID
	TraceID     []byte
	SpanID      []byte
	StartedAt   time.Time
	Duration    time.Duration
	Failed      bool
	HTTPStatus  int
	Environment string
	Release     string
	CustomerKey string
	TenantKey   string
	ServerName  string
}

// InsertTraceRequests stores requests.
func InsertTraceRequests(ctx context.Context, q Querier, rows []TraceRequest) error {
	if len(rows) == 0 {
		return nil
	}
	n := len(rows)
	id, org, project, endpoint := make([]uuid.UUID, n), make([]uuid.UUID, n), make([]uuid.UUID, n), make([]uuid.UUID, n)
	received, started := make([]time.Time, n), make([]time.Time, n)
	trace, span := make([][]byte, n), make([][]byte, n)
	duration, failed, status := make([]int64, n), make([]bool, n), make([]int16, n)
	env, release, customer, tenant, server := make([]string, n), make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	for i, r := range rows {
		id[i], org[i], project[i], endpoint[i], received[i], started[i] = r.ID, r.OrgID, r.ProjectID, r.EndpointID, r.ReceivedAt, r.StartedAt
		trace[i], span[i], duration[i], failed[i], status[i] = r.TraceID, r.SpanID, r.Duration.Microseconds(), r.Failed, int16(r.HTTPStatus)
		env[i], release[i], customer[i], tenant[i], server[i] = r.Environment, r.Release, r.CustomerKey, r.TenantKey, r.ServerName
	}
	_, err := q.Exec(ctx, `
		INSERT INTO trace_requests (id, received_at, org_id, project_id, endpoint_id, trace_id, span_id, started_at, duration_us,
		                            failed, http_status, environment, release, customer_key, tenant_key, server_name)
		SELECT * FROM unnest($1::uuid[], $2::timestamptz[], $3::uuid[], $4::uuid[], $5::uuid[], $6::bytea[], $7::bytea[], $8::timestamptz[],
		                     $9::bigint[], $10::bool[], $11::smallint[], $12::text[], $13::text[], $14::text[], $15::text[], $16::text[])`,
		id, received, org, project, endpoint, trace, span, started, duration, failed, status, env, release, customer, tenant, server)
	if err != nil {
		return fmt.Errorf("insert trace requests: %w", err)
	}
	return nil
}

// TraceHour sums the requests of an endpoint in an hour. An empty
// CustomerKey stands for the requests of all customers together.
type TraceHour struct {
	EndpointID  uuid.UUID
	Hour        time.Time
	Environment string
	CustomerKey string
	OrgID       uuid.UUID
	ProjectID   uuid.UUID
	Count       int64
	Failed      int64
	DurationSum time.Duration
	DurationMax time.Duration
	// Buckets is a histogram of the durations (trace.BucketOf).
	Buckets []int32
}

// AddTraceHours adds sums to trace_hourly. The rows must be unique and in a
// fixed order.
func AddTraceHours(ctx context.Context, q Querier, rows []TraceHour) error {
	if len(rows) == 0 {
		return nil
	}
	b := &pgx.Batch{}
	for _, r := range rows {
		b.Queue(`
			INSERT INTO trace_hourly AS t (endpoint_id, hour, environment, customer_key, org_id, project_id, count, failed,
			                               duration_sum_us, duration_max_us, buckets)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
			ON CONFLICT (endpoint_id, hour, environment, customer_key) DO UPDATE SET
			  count = t.count + excluded.count, failed = t.failed + excluded.failed,
			  duration_sum_us = t.duration_sum_us + excluded.duration_sum_us,
			  duration_max_us = greatest(t.duration_max_us, excluded.duration_max_us),
			  buckets = (SELECT array_agg(coalesce(a, 0) + coalesce(b, 0) ORDER BY i)
			             FROM unnest(t.buckets, excluded.buckets) WITH ORDINALITY AS u(a, b, i))`,
			r.EndpointID, r.Hour, r.Environment, r.CustomerKey, r.OrgID, r.ProjectID, r.Count, r.Failed,
			r.DurationSum.Microseconds(), r.DurationMax.Microseconds(), r.Buckets)
	}
	if err := q.SendBatch(ctx, b).Close(); err != nil {
		return fmt.Errorf("add trace hours: %w", err)
	}
	return nil
}

// TraceEndpoint is a name requests are counted under.
type TraceEndpoint struct {
	ID        uuid.UUID
	OrgID     uuid.UUID
	ProjectID uuid.UUID
	Op        string
	Name      string
}

// CountTraceEndpoints counts the endpoints of a project.
func CountTraceEndpoints(ctx context.Context, q Querier, projectID uuid.UUID) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM trace_endpoints WHERE project_id = $1`, projectID).Scan(&n)
	return n, err
}

func endpointColumns(list []TraceEndpoint) (ops, names []string) {
	for _, e := range list {
		ops, names = append(ops, e.Op), append(names, e.Name)
	}
	return ops, names
}

// FindTraceEndpoints reports which of the endpoints (op, name) exist.
func FindTraceEndpoints(ctx context.Context, q Querier, projectID uuid.UUID, list []TraceEndpoint) (map[[2]string]bool, error) {
	ops, names := endpointColumns(list)
	rows, err := q.Query(ctx, `
		SELECT e.op, e.name FROM trace_endpoints e JOIN unnest($2::text[], $3::text[]) AS u(o, n) ON e.op = u.o AND e.name = u.n
		WHERE e.project_id = $1`, projectID, ops, names)
	if err != nil {
		return nil, fmt.Errorf("find endpoints: %w", err)
	}
	defer rows.Close()
	out := map[[2]string]bool{}
	for rows.Next() {
		var k [2]string
		if err := rows.Scan(&k[0], &k[1]); err != nil {
			return nil, err
		}
		out[k] = true
	}
	return out, rows.Err()
}

// UpsertTraceEndpoints creates the endpoints of one project that do not
// exist, refreshes last_seen of the others and returns the ids by (op, name)
// and how many it created.
func UpsertTraceEndpoints(ctx context.Context, q Querier, list []TraceEndpoint) (map[[2]string]uuid.UUID, int, error) {
	out := map[[2]string]uuid.UUID{}
	if len(list) == 0 {
		return out, 0, nil
	}
	ops, names := endpointColumns(list)
	rows, err := q.Query(ctx, `
		INSERT INTO trace_endpoints (org_id, project_id, op, name)
		SELECT DISTINCT $1::uuid, $2::uuid, o, n FROM unnest($3::text[], $4::text[]) AS u(o, n) ORDER BY o, n
		ON CONFLICT (project_id, op, name) DO UPDATE SET last_seen = now()
		RETURNING id, op, name, xmax = 0`, list[0].OrgID, list[0].ProjectID, ops, names)
	if err != nil {
		return nil, 0, fmt.Errorf("upsert endpoints: %w", err)
	}
	defer rows.Close()
	created := 0
	for rows.Next() {
		var id uuid.UUID
		var k [2]string
		var isNew bool
		if err := rows.Scan(&id, &k[0], &k[1], &isNew); err != nil {
			return nil, 0, err
		}
		out[k] = id
		if isNew {
			created++
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("upsert endpoints: %w", err)
	}
	return out, created, nil
}

// LogTable is one of the tables log lines are stored in.
type LogTable string

// Log tables: lines from warning up stay in LogsKept, others in LogsRecent.
const (
	LogsKept   LogTable = "logs"
	LogsRecent LogTable = "logs_recent"
)

// LogLine is a stored log line.
type LogLine struct {
	ID          uuid.UUID
	ReceivedAt  time.Time
	OrgID       uuid.UUID
	ProjectID   uuid.UUID
	TraceID     []byte
	SpanID      []byte
	LoggedAt    time.Time
	Severity    int16
	Logger      string
	Body        string
	Environment string
	Release     string
	CustomerKey string
	ServerName  string
	// Attributes is a JSON object.
	Attributes string
}

const logColumns = `id, received_at, org_id, project_id, trace_id, span_id, logged_at, severity, logger, body, environment, release,
	customer_key, server_name, attributes`

// InsertLogs stores log lines.
func InsertLogs(ctx context.Context, q Querier, table LogTable, rows []LogLine) error {
	if len(rows) == 0 {
		return nil
	}
	n := len(rows)
	id, received, org, project := make([]uuid.UUID, n), make([]time.Time, n), make([]uuid.UUID, n), make([]uuid.UUID, n)
	trace, span, logged, severity := make([][]byte, n), make([][]byte, n), make([]time.Time, n), make([]int16, n)
	logger, body, env, release := make([]string, n), make([]string, n), make([]string, n), make([]string, n)
	customer, server, attributes := make([]string, n), make([]string, n), make([]string, n)
	for i, r := range rows {
		id[i], received[i], org[i], project[i], trace[i], span[i], logged[i], severity[i] = r.ID, r.ReceivedAt, r.OrgID, r.ProjectID, r.TraceID, r.SpanID, r.LoggedAt, r.Severity
		logger[i], body[i], env[i], release[i], customer[i], server[i], attributes[i] = r.Logger, r.Body, r.Environment, r.Release, r.CustomerKey, r.ServerName, r.Attributes
	}
	_, err := q.Exec(ctx, `
		INSERT INTO `+string(table)+` (`+logColumns+`)
		SELECT i, r, o, p, t, s, l, v, g, b, e, x, c, h, a::jsonb
		FROM unnest($1::uuid[], $2::timestamptz[], $3::uuid[], $4::uuid[], $5::bytea[], $6::bytea[], $7::timestamptz[], $8::smallint[],
		            $9::text[], $10::text[], $11::text[], $12::text[], $13::text[], $14::text[], $15::text[]) AS u(i, r, o, p, t, s, l, v, g, b, e, x, c, h, a)`,
		id, received, org, project, trace, span, logged, severity, logger, body, env, release, customer, server, attributes)
	if err != nil {
		return fmt.Errorf("insert %s: %w", table, err)
	}
	return nil
}

// TraceMark asks to keep a trace.
type TraceMark struct {
	OrgID   uuid.UUID
	TraceID []byte
	Reason  int16
}

// MarkTraces records that traces are worth keeping. The first reason stays,
// except that an error event replaces the others.
func MarkTraces(ctx context.Context, q Querier, marks []TraceMark) error {
	if len(marks) == 0 {
		return nil
	}
	type key struct {
		org   uuid.UUID
		trace string
	}
	unique := map[key]int16{}
	for _, m := range marks {
		k := key{m.OrgID, string(m.TraceID)}
		if r, ok := unique[k]; !ok || m.Reason < r {
			unique[k] = m.Reason
		}
	}
	keys := make([]key, 0, len(unique))
	for k := range unique {
		keys = append(keys, k)
	}
	// Two writers may mark the same traces: a fixed order prevents
	// deadlocks.
	slices.SortFunc(keys, func(a, b key) int {
		if c := bytes.Compare(a.org[:], b.org[:]); c != 0 {
			return c
		}
		return bytes.Compare([]byte(a.trace), []byte(b.trace))
	})
	org, trace, reason := make([]uuid.UUID, len(keys)), make([][]byte, len(keys)), make([]int16, len(keys))
	for i, k := range keys {
		org[i], trace[i], reason[i] = k.org, []byte(k.trace), unique[k]
	}
	_, err := q.Exec(ctx, `
		INSERT INTO trace_marks AS m (org_id, trace_id, reason)
		SELECT * FROM unnest($1::uuid[], $2::bytea[], $3::smallint[])
		ON CONFLICT (org_id, trace_id) DO UPDATE SET reason = excluded.reason WHERE excluded.reason = 1 AND m.reason <> 1`, org, trace, reason)
	if err != nil {
		return fmt.Errorf("mark traces: %w", err)
	}
	return nil
}

// KeepWindow says which marked traces are due.
type KeepWindow struct {
	// Traces marked before First are copied, those marked before Second
	// once more.
	First, Second time.Time
	// Since bounds how far back their rows are looked for.
	Since time.Time
	Limit int
}

// KeepMarkedTraces copies the spans and log lines of due traces to the
// tables that keep them longer and returns how many traces it handled.
func KeepMarkedTraces(ctx context.Context, q Querier, w KeepWindow) (int, error) {
	rows, err := q.Query(ctx, `
		SELECT org_id, trace_id FROM trace_marks
		WHERE copies < 2 AND created_at < $1 AND (copies = 0 OR created_at < $2)
		ORDER BY created_at LIMIT $3 FOR UPDATE SKIP LOCKED`, w.First, w.Second, w.Limit)
	if err != nil {
		return 0, fmt.Errorf("due traces: %w", err)
	}
	var org []uuid.UUID
	var trace [][]byte
	for rows.Next() {
		var o uuid.UUID
		var t []byte
		if err := rows.Scan(&o, &t); err != nil {
			rows.Close()
			return 0, err
		}
		org, trace = append(org, o), append(trace, t)
	}
	if err := rows.Err(); err != nil {
		return 0, fmt.Errorf("due traces: %w", err)
	}
	if len(org) == 0 {
		return 0, nil
	}
	for _, step := range []struct{ name, sql string }{
		{"keep spans", `
			INSERT INTO trace_spans_kept (id, received_at, org_id, project_id, trace_id, customer_key, span_count, spans)
			SELECT s.id, s.received_at, s.org_id, s.project_id, s.trace_id, s.customer_key, s.span_count, s.spans
			FROM unnest($1::uuid[], $2::bytea[]) AS d(o, t) JOIN trace_spans s ON s.trace_id = d.t AND s.org_id = d.o
			WHERE s.received_at >= $3
			ON CONFLICT (id, received_at) DO NOTHING`},
		{"keep logs", `
			INSERT INTO logs (` + logColumns + `)
			SELECT s.id, s.received_at, s.org_id, s.project_id, s.trace_id, s.span_id, s.logged_at, s.severity, s.logger, s.body, s.environment,
			       s.release, s.customer_key, s.server_name, s.attributes
			FROM unnest($1::uuid[], $2::bytea[]) AS d(o, t) JOIN logs_recent s ON s.trace_id = d.t AND s.org_id = d.o
			WHERE s.received_at >= $3
			ON CONFLICT (id, received_at) DO NOTHING`},
	} {
		if _, err := q.Exec(ctx, step.sql, planEachTime, org, trace, w.Since); err != nil {
			return 0, fmt.Errorf("%s: %w", step.name, err)
		}
	}
	if _, err := q.Exec(ctx, `
		UPDATE trace_marks m SET copies = m.copies + 1
		FROM unnest($1::uuid[], $2::bytea[]) AS d(o, t) WHERE m.org_id = d.o AND m.trace_id = d.t`, org, trace); err != nil {
		return 0, fmt.Errorf("mark copied traces: %w", err)
	}
	return len(org), nil
}

// TraceUsage is what an organization stored and lost on a day.
type TraceUsage struct {
	OrgID               uuid.UUID
	Day                 time.Time
	Spans, SpansDropped int64
	Logs, LogsDropped   int64
}

// AddTraceUsage adds to usage_daily.
func AddTraceUsage(ctx context.Context, q Querier, u TraceUsage) error {
	_, err := q.Exec(ctx, `
		INSERT INTO usage_daily AS d (org_id, day, spans, spans_dropped, logs, logs_dropped)
		SELECT $1, $2::date, $3, $4, $5, $6 WHERE EXISTS (SELECT 1 FROM organizations WHERE id = $1)
		ON CONFLICT (org_id, day) DO UPDATE SET spans = d.spans + excluded.spans, spans_dropped = d.spans_dropped + excluded.spans_dropped,
		  logs = d.logs + excluded.logs, logs_dropped = d.logs_dropped + excluded.logs_dropped`,
		u.OrgID, u.Day.UTC().Format("2006-01-02"), u.Spans, u.SpansDropped, u.Logs, u.LogsDropped)
	if err != nil {
		return fmt.Errorf("add trace usage: %w", err)
	}
	return nil
}
