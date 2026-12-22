package store

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// States of an uptime check (uptime_checks.status).
const (
	UptimePending = "pending"
	UptimeUp      = "up"
	UptimeDown    = "down"
)

// UptimeCheck is an address izci requests at an interval, with its state.
type UptimeCheck struct {
	ID               uuid.UUID
	OrgID            uuid.UUID
	ProjectID        uuid.UUID
	ProjectSlug      string
	ProjectName      string
	Name             string
	URL              string
	Method           string
	ExpectedStatus   string
	ExpectedText     string
	Environment      string
	IntervalSeconds  int
	TimeoutSeconds   int
	FailureThreshold int
	Paused           bool
	MutedUntil       *time.Time
	Revision         int

	Status               string
	StatusSince          *time.Time
	Failures             int
	FailingSince         *time.Time
	RecoveringSince      *time.Time
	NextCheckAt          time.Time
	LastCheckedAt        *time.Time
	LastOutcome          string
	LastReason           string
	LastStatusCode       int
	LastLatencyMS        *int
	CertificateExpiresAt *time.Time
	CertificateIssueID   *uuid.UUID
	CertificateWarnedAt  *time.Time

	CreatedBy *uuid.UUID
	CreatedAt time.Time
	UpdatedAt time.Time

	// OutageIssueID is the issue of the open outage; the sequences build
	// the short ids (see ingest.ShortID).
	OutageIssueID       *uuid.UUID
	OutageIssueSeq      int32
	CertificateIssueSeq int32
}

// Interval is the time between two requests.
func (c *UptimeCheck) Interval() time.Duration { return time.Duration(c.IntervalSeconds) * time.Second }

// Muted reports whether planned maintenance is under way.
func (c *UptimeCheck) Muted(now time.Time) bool {
	return c.MutedUntil != nil && now.Before(*c.MutedUntil)
}

const uptimeCheckColumns = `c.id, c.org_id, c.project_id, p.slug, p.name, c.name, c.url, c.method, c.expected_status,
	c.expected_text, c.environment, c.interval_seconds, c.timeout_seconds, c.failure_threshold, c.paused, c.muted_until,
	c.revision, c.status, c.status_since, c.failures, c.failing_since, c.recovering_since, c.next_check_at,
	c.last_checked_at, c.last_outcome, c.last_reason, c.last_status_code, c.last_latency_ms, c.certificate_expires_at,
	c.certificate_issue_id, c.certificate_warned_at, c.created_by, c.created_at, c.updated_at`

func scanUptimeCheck(row pgx.Row, extra ...any) (*UptimeCheck, error) {
	var c UptimeCheck
	dest := append([]any{&c.ID, &c.OrgID, &c.ProjectID, &c.ProjectSlug, &c.ProjectName, &c.Name, &c.URL, &c.Method,
		&c.ExpectedStatus, &c.ExpectedText, &c.Environment, &c.IntervalSeconds, &c.TimeoutSeconds, &c.FailureThreshold,
		&c.Paused, &c.MutedUntil, &c.Revision, &c.Status, &c.StatusSince, &c.Failures, &c.FailingSince,
		&c.RecoveringSince, &c.NextCheckAt, &c.LastCheckedAt, &c.LastOutcome, &c.LastReason, &c.LastStatusCode,
		&c.LastLatencyMS, &c.CertificateExpiresAt, &c.CertificateIssueID, &c.CertificateWarnedAt, &c.CreatedBy,
		&c.CreatedAt, &c.UpdatedAt}, extra...)
	if err := row.Scan(dest...); err != nil {
		return nil, notFound(err)
	}
	return &c, nil
}

// UptimeFilter selects uptime checks of an organization.
type UptimeFilter struct {
	OrgID     uuid.UUID
	ID        *uuid.UUID
	ProjectID *uuid.UUID
	// Query matches the name or address (case-insensitive substring).
	Query string
}

// ListUptimeChecks returns checks ordered by project and name, with the
// issues of an open outage and an expiring certificate.
func ListUptimeChecks(ctx context.Context, q Querier, f UptimeFilter) ([]UptimeCheck, error) {
	rows, err := q.Query(ctx, `SELECT `+uptimeCheckColumns+`, oi.id, coalesce(oi.short_seq, 0), coalesce(ci.short_seq, 0)
		FROM uptime_checks c
		JOIN projects p ON p.id = c.project_id
		LEFT JOIN uptime_outages o ON o.check_id = c.id AND o.ended_at IS NULL
		LEFT JOIN issues oi ON oi.id = o.issue_id
		LEFT JOIN issues ci ON ci.id = c.certificate_issue_id
		WHERE c.org_id = $1 AND p.deleted_at IS NULL AND ($2::uuid IS NULL OR c.id = $2)
		  AND ($3::uuid IS NULL OR c.project_id = $3)
		  AND ($4 = '' OR strpos(lower(c.name), lower($4)) > 0 OR strpos(lower(c.url), lower($4)) > 0)
		ORDER BY lower(p.name), p.id, lower(c.name), c.id`, f.OrgID, f.ID, f.ProjectID, f.Query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UptimeCheck
	for rows.Next() {
		var issue *uuid.UUID
		var seq, certSeq int32
		c, err := scanUptimeCheck(rows, &issue, &seq, &certSeq)
		if err != nil {
			return nil, err
		}
		c.OutageIssueID, c.OutageIssueSeq, c.CertificateIssueSeq = issue, seq, certSeq
		out = append(out, *c)
	}
	return out, rows.Err()
}

// GetUptimeCheck returns a check of the organization like ListUptimeChecks.
func GetUptimeCheck(ctx context.Context, q Querier, orgID, id uuid.UUID) (*UptimeCheck, error) {
	list, err := ListUptimeChecks(ctx, q, UptimeFilter{OrgID: orgID, ID: &id})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, ErrNotFound
	}
	return &list[0], nil
}

// CountUptimeChecks returns how many checks an organization has.
func CountUptimeChecks(ctx context.Context, q Querier, orgID uuid.UUID) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM uptime_checks WHERE org_id = $1`, orgID).Scan(&n)
	return n, err
}

// LockUptimeCheck returns a check, locked for the rest of the transaction.
func LockUptimeCheck(ctx context.Context, q Querier, orgID, id uuid.UUID) (*UptimeCheck, error) {
	return scanUptimeCheck(q.QueryRow(ctx, `SELECT `+uptimeCheckColumns+` FROM uptime_checks c
		JOIN projects p ON p.id = c.project_id
		WHERE c.id = $1 AND c.org_id = $2 AND p.deleted_at IS NULL FOR UPDATE OF c`, id, orgID))
}

// InsertUptimeCheck creates a check, due at once; the generated columns of c
// are set.
func InsertUptimeCheck(ctx context.Context, q Querier, c *UptimeCheck) error {
	return q.QueryRow(ctx, `
		INSERT INTO uptime_checks (org_id, project_id, name, url, method, expected_status, expected_text, environment,
		  interval_seconds, timeout_seconds, failure_threshold, paused, created_by, next_check_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
		RETURNING id, status, revision, created_at, updated_at`,
		c.OrgID, c.ProjectID, c.Name, c.URL, c.Method, c.ExpectedStatus, c.ExpectedText, c.Environment, c.IntervalSeconds,
		c.TimeoutSeconds, c.FailureThreshold, c.Paused, c.CreatedBy, c.NextCheckAt,
	).Scan(&c.ID, &c.Status, &c.Revision, &c.CreatedAt, &c.UpdatedAt)
}

// UpdateUptimeCheck saves the settings of c and starts a new revision, so
// that a request under way with the old ones is dropped.
func UpdateUptimeCheck(ctx context.Context, q Querier, c *UptimeCheck) error {
	return notFound(q.QueryRow(ctx, `
		UPDATE uptime_checks SET name = $3, url = $4, method = $5, expected_status = $6, expected_text = $7,
		  environment = $8, interval_seconds = $9, timeout_seconds = $10, failure_threshold = $11, paused = $12,
		  muted_until = $13, revision = revision + 1, updated_at = now()
		WHERE id = $1 AND org_id = $2
		RETURNING revision, updated_at`,
		c.ID, c.OrgID, c.Name, c.URL, c.Method, c.ExpectedStatus, c.ExpectedText, c.Environment, c.IntervalSeconds,
		c.TimeoutSeconds, c.FailureThreshold, c.Paused, c.MutedUntil).Scan(&c.Revision, &c.UpdatedAt))
}

// DeleteUptimeCheck removes a check with its history.
func DeleteUptimeCheck(ctx context.Context, q Querier, orgID, id uuid.UUID) error {
	tag, err := q.Exec(ctx, `DELETE FROM uptime_checks WHERE id = $1 AND org_id = $2`, id, orgID)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// ClaimUptimeChecks takes up to limit due checks. Each is pushed past its
// time limit plus lease, so that no other instance works on it meanwhile and
// a crashed one's checks come back.
func ClaimUptimeChecks(ctx context.Context, q Querier, now time.Time, limit int, lease time.Duration) ([]UptimeCheck, error) {
	rows, err := q.Query(ctx, `
		WITH due AS (
		  SELECT c.id FROM uptime_checks c JOIN projects p ON p.id = c.project_id
		  WHERE NOT c.paused AND c.next_check_at <= $1 AND p.deleted_at IS NULL
		  ORDER BY c.next_check_at LIMIT $2 FOR UPDATE OF c SKIP LOCKED)
		UPDATE uptime_checks c SET next_check_at = $1::timestamptz + make_interval(secs => c.timeout_seconds) + $3::interval
		FROM due, projects p WHERE c.id = due.id AND p.id = c.project_id
		RETURNING `+uptimeCheckColumns, now, limit, lease)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []UptimeCheck
	for rows.Next() {
		c, err := scanUptimeCheck(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

// SaveUptimeState stores the state of c.
func SaveUptimeState(ctx context.Context, q Querier, c *UptimeCheck) error {
	_, err := q.Exec(ctx, `
		UPDATE uptime_checks SET status = $2, status_since = $3, failures = $4, failing_since = $5, recovering_since = $6,
		  next_check_at = $7, last_checked_at = $8, last_outcome = $9, last_reason = $10, last_status_code = $11,
		  last_latency_ms = $12, certificate_expires_at = $13, certificate_issue_id = $14, certificate_warned_at = $15
		WHERE id = $1`,
		c.ID, c.Status, c.StatusSince, c.Failures, c.FailingSince, c.RecoveringSince, c.NextCheckAt, c.LastCheckedAt,
		c.LastOutcome, c.LastReason, c.LastStatusCode, c.LastLatencyMS, c.CertificateExpiresAt, c.CertificateIssueID,
		c.CertificateWarnedAt)
	return err
}

// SetUptimeCertificateIssue records the issue raised for a certificate.
func SetUptimeCertificateIssue(ctx context.Context, q Querier, checkID, issueID uuid.UUID) error {
	_, err := q.Exec(ctx, `UPDATE uptime_checks SET certificate_issue_id = $2 WHERE id = $1`, checkID, issueID)
	return err
}

// UptimeResult is one request of a check.
type UptimeResult struct {
	CheckID    uuid.UUID
	OrgID      uuid.UUID
	CheckedAt  time.Time
	Outcome    string
	Reason     string
	StatusCode int
	LatencyMS  *int
}

// UptimeTime is how much time a request accounts for.
type UptimeTime struct{ MeasuredSeconds, DownSeconds int }

// AddUptimeResult stores a request and adds it to the totals of its hour.
// Only requests with a known result (counted) enter the totals.
func AddUptimeResult(ctx context.Context, q Querier, r UptimeResult, counted, failed bool, t UptimeTime) error {
	if _, err := q.Exec(ctx, `INSERT INTO uptime_results (check_id, org_id, checked_at, outcome, reason, status_code, latency_ms)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, r.CheckID, r.OrgID, r.CheckedAt, r.Outcome, r.Reason, r.StatusCode, r.LatencyMS); err != nil {
		return err
	}
	if !counted {
		return nil
	}
	_, err := q.Exec(ctx, `
		INSERT INTO uptime_hourly AS h (check_id, org_id, hour, measured_seconds, down_seconds, checks, failed,
		  latency_count, latency_sum_ms, latency_max_ms)
		VALUES ($1, $2, date_trunc('hour', $3::timestamptz, 'UTC'), $4, $5, 1, $6::boolean::integer,
		  ($7::integer IS NOT NULL)::integer, coalesce($7, 0), coalesce($7, 0))
		ON CONFLICT (check_id, hour) DO UPDATE SET
		  measured_seconds = h.measured_seconds + excluded.measured_seconds,
		  down_seconds     = h.down_seconds + excluded.down_seconds,
		  checks           = h.checks + 1,
		  failed           = h.failed + excluded.failed,
		  latency_count    = h.latency_count + excluded.latency_count,
		  latency_sum_ms   = h.latency_sum_ms + excluded.latency_sum_ms,
		  latency_max_ms   = greatest(h.latency_max_ms, excluded.latency_max_ms)`,
		r.CheckID, r.OrgID, r.CheckedAt, t.MeasuredSeconds, t.DownSeconds, failed, r.LatencyMS)
	return err
}

// UptimeHour is the total of a check over a stretch of time.
type UptimeHour struct {
	CheckID uuid.UUID
	Hour    time.Time
	UptimeTime
	Checks       int
	Failed       int
	LatencyCount int
	LatencySumMS int64
	LatencyMaxMS int
}

// ListUptimeHours returns the hourly totals of checks from since on.
func ListUptimeHours(ctx context.Context, q Querier, orgID uuid.UUID, checkIDs []uuid.UUID, since time.Time) ([]UptimeHour, error) {
	rows, err := q.Query(ctx, `SELECT check_id, hour, measured_seconds, down_seconds, checks, failed, latency_count,
		  latency_sum_ms, latency_max_ms
		FROM uptime_hourly WHERE org_id = $1 AND check_id = ANY($2) AND hour >= $3 ORDER BY check_id, hour`, orgID, checkIDs, since)
	if err != nil {
		return nil, err
	}
	return collectUptimeHours(rows)
}

// ListUptimeMinutes returns the totals of a check per minute from since on;
// the time covered is not known at that scale.
func ListUptimeMinutes(ctx context.Context, q Querier, orgID, checkID uuid.UUID, since time.Time) ([]UptimeHour, error) {
	rows, err := q.Query(ctx, `SELECT check_id, date_trunc('minute', checked_at), 0, 0, count(*)::int,
		  count(*) FILTER (WHERE outcome = 'down')::int, count(latency_ms)::int, coalesce(sum(latency_ms), 0)::bigint,
		  coalesce(max(latency_ms), 0)::int
		FROM uptime_results
		WHERE org_id = $1 AND check_id = $2 AND checked_at >= $3 AND outcome IN ('up', 'down')
		GROUP BY 1, 2 ORDER BY 2`, orgID, checkID, since)
	if err != nil {
		return nil, err
	}
	return collectUptimeHours(rows)
}

func collectUptimeHours(rows pgx.Rows) ([]UptimeHour, error) {
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (UptimeHour, error) {
		var h UptimeHour
		err := row.Scan(&h.CheckID, &h.Hour, &h.MeasuredSeconds, &h.DownSeconds, &h.Checks, &h.Failed, &h.LatencyCount,
			&h.LatencySumMS, &h.LatencyMaxMS)
		return h, err
	})
}

// SumUptime returns the time covered per check from since on.
func SumUptime(ctx context.Context, q Querier, orgID uuid.UUID, checkIDs []uuid.UUID, since time.Time) (map[uuid.UUID]UptimeTime, error) {
	rows, err := q.Query(ctx, `SELECT check_id, sum(measured_seconds)::bigint, sum(down_seconds)::bigint FROM uptime_hourly
		WHERE org_id = $1 AND check_id = ANY($2) AND hour >= $3 GROUP BY 1`, orgID, checkIDs, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]UptimeTime{}
	for rows.Next() {
		var id uuid.UUID
		var t UptimeTime
		if err := rows.Scan(&id, &t.MeasuredSeconds, &t.DownSeconds); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}

// UptimeOutage is a stretch of time an address did not answer.
type UptimeOutage struct {
	ID         uuid.UUID
	OrgID      uuid.UUID
	CheckID    uuid.UUID
	StartedAt  time.Time
	EndedAt    *time.Time
	Reason     string
	StatusCode int
	IssueID    *uuid.UUID
	EventAt    *time.Time

	// Filled by ListUptimeOutages.
	CheckName   string
	ProjectSlug string
	ProjectName string
	ProjectID   uuid.UUID
	IssueSeq    int32
}

const uptimeOutageColumns = `o.id, o.org_id, o.check_id, o.started_at, o.ended_at, o.reason, o.status_code, o.issue_id, o.event_at`

func (o *UptimeOutage) fields() []any {
	return []any{&o.ID, &o.OrgID, &o.CheckID, &o.StartedAt, &o.EndedAt, &o.Reason, &o.StatusCode, &o.IssueID, &o.EventAt}
}

// InsertUptimeOutage opens an outage and sets o.ID.
func InsertUptimeOutage(ctx context.Context, q Querier, o *UptimeOutage) error {
	return q.QueryRow(ctx, `INSERT INTO uptime_outages (org_id, check_id, started_at, reason, status_code, event_at)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, o.OrgID, o.CheckID, o.StartedAt, o.Reason, o.StatusCode, o.EventAt).Scan(&o.ID)
}

// OpenUptimeOutage returns the outage a check is in.
func OpenUptimeOutage(ctx context.Context, q Querier, checkID uuid.UUID) (*UptimeOutage, error) {
	var o UptimeOutage
	if err := q.QueryRow(ctx, `SELECT `+uptimeOutageColumns+` FROM uptime_outages o
		WHERE o.check_id = $1 AND o.ended_at IS NULL FOR UPDATE`, checkID).Scan(o.fields()...); err != nil {
		return nil, notFound(err)
	}
	return &o, nil
}

// SaveUptimeOutage stores the end, reason and event time of an outage.
func SaveUptimeOutage(ctx context.Context, q Querier, o *UptimeOutage) error {
	_, err := q.Exec(ctx, `UPDATE uptime_outages SET ended_at = $2, reason = $3, status_code = $4, event_at = $5 WHERE id = $1`,
		o.ID, o.EndedAt, o.Reason, o.StatusCode, o.EventAt)
	return err
}

// SetUptimeOutageIssue records the issue raised for an outage and returns
// the outage, which may be over by now.
func SetUptimeOutageIssue(ctx context.Context, q Querier, outageID, issueID uuid.UUID) (*UptimeOutage, error) {
	var o UptimeOutage
	if err := q.QueryRow(ctx, `UPDATE uptime_outages o SET issue_id = $2 WHERE id = $1 RETURNING `+uptimeOutageColumns,
		outageID, issueID).Scan(o.fields()...); err != nil {
		return nil, notFound(err)
	}
	return &o, nil
}

// CountUptimeOutages returns how many outages of a check began since then.
func CountUptimeOutages(ctx context.Context, q Querier, checkID uuid.UUID, since time.Time) (int, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM uptime_outages WHERE check_id = $1 AND started_at >= $2`, checkID, since).Scan(&n)
	return n, err
}

// UptimeOutageFilter pages the outages of an organization, newest first.
type UptimeOutageFilter struct {
	OrgID     uuid.UUID
	CheckID   *uuid.UUID
	ProjectID *uuid.UUID
	Before    *time.Time
	BeforeID  uuid.UUID
	Limit     int
}

// ListUptimeOutages returns a page of outages.
func ListUptimeOutages(ctx context.Context, q Querier, f UptimeOutageFilter) ([]UptimeOutage, error) {
	rows, err := q.Query(ctx, `SELECT `+uptimeOutageColumns+`, c.name, p.slug, p.name, p.id, coalesce(i.short_seq, 0)
		FROM uptime_outages o
		JOIN uptime_checks c ON c.id = o.check_id
		JOIN projects p ON p.id = c.project_id
		LEFT JOIN issues i ON i.id = o.issue_id
		WHERE o.org_id = $1 AND p.deleted_at IS NULL AND ($2::uuid IS NULL OR o.check_id = $2)
		  AND ($3::uuid IS NULL OR c.project_id = $3)
		  AND ($4::timestamptz IS NULL OR (o.started_at, o.id) < ($4, $5))
		ORDER BY o.started_at DESC, o.id DESC LIMIT $6`, f.OrgID, f.CheckID, f.ProjectID, f.Before, f.BeforeID, f.Limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (UptimeOutage, error) {
		var o UptimeOutage
		err := row.Scan(append(o.fields(), &o.CheckName, &o.ProjectSlug, &o.ProjectName, &o.ProjectID, &o.IssueSeq)...)
		return o, err
	})
}
