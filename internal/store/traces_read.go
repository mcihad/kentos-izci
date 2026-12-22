package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// TimeRange bounds when rows were received, both ends included.
//
// Every query on a table with daily partitions must have one: PostgreSQL
// locks each partition it cannot rule out while planning, with all its
// indexes, and the lock table is shared by the whole server. Reading one
// trace out of 90 days of events would take 700 locks of about 6400.
type TimeRange struct{ From, To time.Time }

// planEachTime makes PostgreSQL plan a query with its arguments every time.
// For a named prepared statement it also tries a plan for any argument on
// the sixth use, and that attempt locks every partition.
const planEachTime = pgx.QueryExecModeCacheDescribe

const (
	// lateRows is how long after its mark rows of a trace are looked for:
	// phones send when they are online again.
	lateRows = 7 * 24 * time.Hour
	// clockSlack allows for clocks of several izci instances.
	clockSlack = time.Hour
)

// FindTraceRange says when the rows of a trace were received. A trace that
// is kept has a mark; others are only in the tables that hold recentDays.
func FindTraceRange(ctx context.Context, q Querier, orgID uuid.UUID, traceID []byte, recentDays int, now time.Time) (r TimeRange, kept bool, err error) {
	r = TimeRange{From: now.AddDate(0, 0, -recentDays-1), To: now.Add(clockSlack)}
	var marked time.Time
	err = q.QueryRow(ctx, `SELECT created_at FROM trace_marks WHERE org_id = $1 AND trace_id = $2`, orgID, traceID).Scan(&marked)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, false, nil
	}
	if err != nil {
		return r, false, fmt.Errorf("find trace: %w", err)
	}
	r.From = marked.AddDate(0, 0, -recentDays-1)
	if late := marked.Add(lateRows); late.Before(r.To) {
		r.To = late
	}
	return r, true, nil
}

// ListTraceSpans returns the rows of a trace, oldest first, at most limit.
func ListTraceSpans(ctx context.Context, q Querier, orgID uuid.UUID, traceID []byte, in TimeRange, limit int) ([]TraceSpans, error) {
	// A kept row is a copy of a recent one with the same id.
	rows, err := q.Query(ctx, `
		SELECT DISTINCT ON (received_at, id) id, received_at, org_id, project_id, trace_id, span_count, spans::text FROM (
		  SELECT * FROM trace_spans WHERE org_id = $1 AND trace_id = $2 AND received_at BETWEEN $3 AND $4
		  UNION ALL
		  SELECT * FROM trace_spans_kept WHERE org_id = $1 AND trace_id = $2 AND received_at BETWEEN $3 AND $4) t
		ORDER BY received_at, id LIMIT $5`, planEachTime, orgID, traceID, in.From, in.To, limit)
	if err != nil {
		return nil, fmt.Errorf("list trace spans: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (TraceSpans, error) {
		var r TraceSpans
		err := row.Scan(&r.ID, &r.ReceivedAt, &r.OrgID, &r.ProjectID, &r.TraceID, &r.SpanCount, &r.Spans)
		return r, err
	})
}

// ListTraceLogs returns the log lines of a trace, oldest first, at most
// limit.
func ListTraceLogs(ctx context.Context, q Querier, orgID uuid.UUID, traceID []byte, in TimeRange, limit int) ([]LogLine, error) {
	rows, err := q.Query(ctx, `
		SELECT DISTINCT ON (logged_at, id) `+logColumns+` FROM (
		  SELECT `+logColumns+` FROM logs WHERE org_id = $1 AND trace_id = $2 AND received_at BETWEEN $3 AND $4
		  UNION ALL
		  SELECT `+logColumns+` FROM logs_recent WHERE org_id = $1 AND trace_id = $2 AND received_at BETWEEN $3 AND $4) t
		ORDER BY logged_at, id LIMIT $5`, planEachTime, orgID, traceID, in.From, in.To, limit)
	if err != nil {
		return nil, fmt.Errorf("list trace logs: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (LogLine, error) {
		var r LogLine
		err := row.Scan(&r.ID, &r.ReceivedAt, &r.OrgID, &r.ProjectID, &r.TraceID, &r.SpanID, &r.LoggedAt, &r.Severity, &r.Logger, &r.Body,
			&r.Environment, &r.Release, &r.CustomerKey, &r.ServerName, &r.Attributes)
		return r, err
	})
}

// TraceEvent is an error event of a trace.
type TraceEvent struct {
	ID          uuid.UUID
	IssueID     uuid.UUID
	ProjectID   uuid.UUID
	ProjectSlug string
	IssueSeq    int32
	SpanID      string
	OccurredAt  time.Time
	Level       int16
	Title       string
}

// ListTraceEvents returns the error events of a trace, oldest first, at most
// limit.
func ListTraceEvents(ctx context.Context, q Querier, orgID uuid.UUID, traceID []byte, in TimeRange, limit int) ([]TraceEvent, error) {
	rows, err := q.Query(ctx, `
		SELECT e.id, e.issue_id, e.project_id, p.slug, coalesce(i.short_seq, 0), coalesce(e.payload->'contexts'->'trace'->>'span_id', ''), e.occurred_at, e.level, e.title
		FROM events e JOIN issues i ON i.id = e.issue_id JOIN projects p ON p.id = i.project_id
		WHERE e.org_id = $1 AND e.trace_id = $2 AND e.received_at BETWEEN $3 AND $4 ORDER BY e.occurred_at, e.id LIMIT $5`,
		planEachTime, orgID, traceID, in.From, in.To, limit)
	if err != nil {
		return nil, fmt.Errorf("list trace events: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (TraceEvent, error) {
		var r TraceEvent
		err := row.Scan(&r.ID, &r.IssueID, &r.ProjectID, &r.ProjectSlug, &r.IssueSeq, &r.SpanID, &r.OccurredAt, &r.Level, &r.Title)
		return r, err
	})
}

// EndpointFilter selects sums of trace_hourly. An empty text means all.
type EndpointFilter struct {
	OrgID       uuid.UUID
	ProjectID   *uuid.UUID
	EndpointID  *uuid.UUID
	Environment string
	Customer    string
	Since       time.Time
}

func (f EndpointFilter) where() (string, []any) {
	args := []any{f.OrgID, f.Since, f.Customer}
	sql := "h.org_id = $1 AND h.hour >= $2 AND h.customer_key = $3"
	add := func(cond string, v any) {
		args = append(args, v)
		sql += fmt.Sprintf(" AND "+cond, len(args))
	}
	if f.ProjectID != nil {
		add("h.project_id = $%d", *f.ProjectID)
	}
	if f.EndpointID != nil {
		add("h.endpoint_id = $%d", *f.EndpointID)
	}
	if f.Environment != "" {
		add("h.environment = $%d", f.Environment)
	}
	return sql, args
}

// EndpointSums are the summed requests of one group.
type EndpointSums struct {
	Count       int64
	Failed      int64
	DurationSum time.Duration
	DurationMax time.Duration
	Buckets     []int64
}

// Add adds o to s.
func (s *EndpointSums) Add(o *EndpointSums) {
	s.Count, s.Failed, s.DurationSum, s.DurationMax = s.Count+o.Count, s.Failed+o.Failed, s.DurationSum+o.DurationSum, max(s.DurationMax, o.DurationMax)
	if len(s.Buckets) < len(o.Buckets) {
		s.Buckets = append(s.Buckets, make([]int64, len(o.Buckets)-len(s.Buckets))...)
	}
	for i, n := range o.Buckets {
		s.Buckets[i] += n
	}
}

func (s *EndpointSums) targets(sum, longest *int64) []any {
	return []any{&s.Count, &s.Failed, sum, longest, &s.Buckets}
}

// sumColumns adds up trace_hourly rows. Naming every bucket is seven times
// faster than unnesting the arrays.
func sumColumns(buckets int) string {
	var b strings.Builder
	b.WriteString("sum(h.count)::bigint AS requests, sum(h.failed)::bigint, sum(h.duration_sum_us)::bigint, max(h.duration_max_us), ARRAY[")
	for i := 1; i <= buckets; i++ {
		if i > 1 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, "coalesce(sum(h.buckets[%d]),0)::bigint", i)
	}
	b.WriteByte(']')
	return b.String()
}

// EndpointRow is an endpoint with its sums.
type EndpointRow struct {
	TraceEndpoint
	EndpointSums
}

// ListEndpointSums returns every endpoint with requests that match, in no
// particular order; query is a text its name must contain.
func ListEndpointSums(ctx context.Context, q Querier, f EndpointFilter, query string, buckets int) ([]*EndpointRow, error) {
	where, args := f.where()
	name := ""
	if query != "" {
		args = append(args, "%"+strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(query)+"%")
		name = fmt.Sprintf(" WHERE e.name ILIKE $%d", len(args))
	}
	rows, err := q.Query(ctx, `
		SELECT e.id, e.org_id, e.project_id, e.op, e.name, s.* FROM (
		  SELECT h.endpoint_id, `+sumColumns(buckets)+` FROM trace_hourly h WHERE `+where+` GROUP BY 1) s
		JOIN trace_endpoints e ON e.id = s.endpoint_id`+name, args...)
	if err != nil {
		return nil, fmt.Errorf("list endpoints: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*EndpointRow, error) {
		var r EndpointRow
		var id uuid.UUID
		var sum, longest int64
		err := row.Scan(append([]any{&r.ID, &r.OrgID, &r.ProjectID, &r.Op, &r.Name, &id}, r.targets(&sum, &longest)...)...)
		r.DurationSum, r.DurationMax = time.Duration(sum)*time.Microsecond, time.Duration(longest)*time.Microsecond
		return &r, err
	})
}

// EndpointHour is the sum of an hour.
type EndpointHour struct {
	Hour time.Time
	EndpointSums
}

// ListEndpointHours returns sums per hour, oldest first.
func ListEndpointHours(ctx context.Context, q Querier, f EndpointFilter, buckets int) ([]*EndpointHour, error) {
	where, args := f.where()
	rows, err := q.Query(ctx, `SELECT h.hour, `+sumColumns(buckets)+` FROM trace_hourly h WHERE `+where+` GROUP BY 1 ORDER BY 1`, args...)
	if err != nil {
		return nil, fmt.Errorf("list endpoint hours: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*EndpointHour, error) {
		var r EndpointHour
		var sum, longest int64
		err := row.Scan(append([]any{&r.Hour}, r.targets(&sum, &longest)...)...)
		r.DurationSum, r.DurationMax = time.Duration(sum)*time.Microsecond, time.Duration(longest)*time.Microsecond
		return &r, err
	})
}

// EndpointCustomer is the share of a customer.
type EndpointCustomer struct {
	Key, Name string
	EndpointSums
}

// ListEndpointCustomers returns the customers with the most requests. The
// Customer of the filter is ignored.
func ListEndpointCustomers(ctx context.Context, q Querier, f EndpointFilter, buckets, limit int) ([]*EndpointCustomer, error) {
	f.Customer = ""
	where, args := f.where()
	where = strings.Replace(where, "h.customer_key = $3", "h.customer_key <> $3", 1)
	args = append(args, limit)
	rows, err := q.Query(ctx, `
		SELECT coalesce(c.name, ''), s.* FROM (
		  SELECT h.customer_key, `+sumColumns(buckets)+` FROM trace_hourly h WHERE `+where+` GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT $`+fmt.Sprint(len(args))+`) s
		LEFT JOIN customers c ON c.org_id = $1 AND c.key = s.customer_key ORDER BY s.requests DESC, s.customer_key`, args...)
	if err != nil {
		return nil, fmt.Errorf("list endpoint customers: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (*EndpointCustomer, error) {
		var r EndpointCustomer
		var sum, longest int64
		err := row.Scan(append([]any{&r.Name, &r.Key}, r.targets(&sum, &longest)...)...)
		r.DurationSum, r.DurationMax = time.Duration(sum)*time.Microsecond, time.Duration(longest)*time.Microsecond
		return &r, err
	})
}

// ListTraceEnvironments returns the environments with requests. The
// Environment and Customer of the filter are ignored.
func ListTraceEnvironments(ctx context.Context, q Querier, f EndpointFilter) ([]string, error) {
	f.Environment, f.Customer = "", ""
	where, args := f.where()
	rows, err := q.Query(ctx, `SELECT DISTINCT h.environment FROM trace_hourly h WHERE `+where+` ORDER BY 1 LIMIT 100`, args...)
	if err != nil {
		return nil, fmt.Errorf("list trace environments: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// ListTraceCustomers returns key and name of the customers with requests.
// The Customer of the filter is ignored.
func ListTraceCustomers(ctx context.Context, q Querier, f EndpointFilter, limit int) ([][2]string, error) {
	f.Customer = ""
	where, args := f.where()
	where = strings.Replace(where, "h.customer_key = $3", "h.customer_key <> $3", 1)
	args = append(args, limit)
	rows, err := q.Query(ctx, `
		SELECT s.customer_key, coalesce(c.name, '') FROM (SELECT DISTINCT h.customer_key FROM trace_hourly h WHERE `+where+`) s
		LEFT JOIN customers c ON c.org_id = $1 AND c.key = s.customer_key
		ORDER BY lower(coalesce(nullif(c.name, ''), s.customer_key)) LIMIT $`+fmt.Sprint(len(args)), args...)
	if err != nil {
		return nil, fmt.Errorf("list trace customers: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) ([2]string, error) {
		var r [2]string
		err := row.Scan(&r[0], &r[1])
		return r, err
	})
}

// GetTraceEndpoint returns an endpoint.
func GetTraceEndpoint(ctx context.Context, q Querier, orgID, id uuid.UUID) (*TraceEndpoint, error) {
	var e TraceEndpoint
	err := q.QueryRow(ctx, `SELECT id, org_id, project_id, op, name FROM trace_endpoints WHERE org_id = $1 AND id = $2`, orgID, id).
		Scan(&e.ID, &e.OrgID, &e.ProjectID, &e.Op, &e.Name)
	if err != nil {
		return nil, notFound(err)
	}
	return &e, nil
}

// RequestFilter selects requests of an endpoint.
type RequestFilter struct {
	OrgID       uuid.UUID
	EndpointID  uuid.UUID
	Since       time.Time
	Environment string
	Customer    string
	FailedOnly  bool
	// Slowest orders by duration instead of time and ignores Before.
	Slowest  bool
	Before   *time.Time
	BeforeID uuid.UUID
	Limit    int
}

// RequestRow is a request with what lists show.
type RequestRow struct {
	TraceRequest
	CustomerName string
	// HasTrace reports whether its steps are stored.
	HasTrace bool
}

// ListTraceRequests returns requests of an endpoint.
func ListTraceRequests(ctx context.Context, q Querier, f RequestFilter) ([]*RequestRow, error) {
	args := []any{f.OrgID, f.EndpointID, f.Since, f.Limit}
	where := "r.org_id = $1 AND r.endpoint_id = $2 AND r.received_at >= $3"
	add := func(cond string, v ...any) {
		n := make([]any, len(v))
		for i := range v {
			args = append(args, v[i])
			n[i] = len(args)
		}
		where += fmt.Sprintf(" AND "+cond, n...)
	}
	if f.Environment != "" {
		add("r.environment = $%d", f.Environment)
	}
	if f.Customer != "" {
		add("r.customer_key = $%d", f.Customer)
	}
	if f.FailedOnly {
		add("r.failed")
	}
	order := "r.received_at DESC, r.id DESC"
	if f.Slowest {
		order = "r.duration_us DESC"
	} else if f.Before != nil {
		add("(r.received_at, r.id) < ($%d, $%d)", *f.Before, f.BeforeID)
	}
	rows, err := q.Query(ctx, `
		SELECT r.id, r.received_at, r.trace_id, r.span_id, r.started_at, r.duration_us, r.failed, r.http_status, r.environment, r.release,
		       r.customer_key, coalesce(c.name, ''), r.server_name
		FROM (SELECT * FROM trace_requests r WHERE `+where+` ORDER BY `+order+` LIMIT $4) r
		LEFT JOIN customers c ON r.customer_key <> '' AND c.org_id = r.org_id AND c.key = r.customer_key
		ORDER BY `+order, append([]any{planEachTime}, args...)...)
	if err != nil {
		return nil, fmt.Errorf("list requests: %w", err)
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*RequestRow, error) {
		var r RequestRow
		var us int64
		var status int16
		err := row.Scan(&r.ID, &r.ReceivedAt, &r.TraceID, &r.SpanID, &r.StartedAt, &us, &r.Failed, &status, &r.Environment, &r.Release,
			&r.CustomerKey, &r.CustomerName, &r.ServerName)
		r.Duration, r.HTTPStatus = time.Duration(us)*time.Microsecond, int(status)
		return &r, err
	})
	if err != nil {
		return nil, fmt.Errorf("list requests: %w", err)
	}
	return list, markStoredTraces(ctx, q, f.OrgID, list)
}

func markStoredTraces(ctx context.Context, q Querier, orgID uuid.UUID, list []*RequestRow) error {
	if len(list) == 0 {
		return nil
	}
	// The steps of a request are stored with it.
	ids, in := make([][]byte, len(list)), TimeRange{From: list[0].ReceivedAt, To: list[0].ReceivedAt}
	for i, r := range list {
		ids[i] = r.TraceID
		if r.ReceivedAt.Before(in.From) {
			in.From = r.ReceivedAt
		}
		if r.ReceivedAt.After(in.To) {
			in.To = r.ReceivedAt
		}
	}
	rows, err := q.Query(ctx, `
		SELECT trace_id FROM trace_spans WHERE org_id = $1 AND trace_id = ANY($2) AND received_at BETWEEN $3 AND $4
		UNION SELECT trace_id FROM trace_spans_kept WHERE org_id = $1 AND trace_id = ANY($2) AND received_at BETWEEN $3 AND $4`,
		planEachTime, orgID, ids, in.From, in.To)
	if err != nil {
		return fmt.Errorf("find stored traces: %w", err)
	}
	stored := map[string]bool{}
	found, err := pgx.CollectRows(rows, pgx.RowTo[[]byte])
	if err != nil {
		return fmt.Errorf("find stored traces: %w", err)
	}
	for _, id := range found {
		stored[string(id)] = true
	}
	for _, r := range list {
		r.HasTrace = stored[string(r.TraceID)]
	}
	return nil
}
