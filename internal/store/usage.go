package store

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apiv1 "github.com/mcihad/kentos-izci/gen/izci/api/v1"
)

// Why an event was rejected (izci.api.v1.RejectionReason).
const (
	RejectedByRateLimit int16 = 1
	RejectedByQuota     int16 = 2
)

// Kinds of usage notices (usage_alerts.kind).
const (
	UsageQuotaWarning   int16 = 1
	UsageQuotaExhausted int16 = 2
	UsageRateLimited    int16 = 3
)

// AddRejected adds events a project lost in an hour. Counts of a project
// that was deleted meanwhile are dropped.
func AddRejected(ctx context.Context, q Querier, orgID, projectID uuid.UUID, hour time.Time, reason int16, n int64) error {
	_, err := q.Exec(ctx, `
		INSERT INTO project_rejected_hourly AS r (org_id, project_id, hour, reason, count)
		SELECT $1, $2, $3, $4, $5 WHERE EXISTS (SELECT 1 FROM projects WHERE id = $2)
		ON CONFLICT (project_id, hour, reason) DO UPDATE SET count = r.count + excluded.count`, orgID, projectID, hour, reason, n)
	return err
}

// Rejection is what a project lost for one reason.
type Rejection struct {
	ProjectID   uuid.UUID
	ProjectSlug string
	ProjectName string
	Reason      int16
	Count       int64
	// First and Last hour with losses.
	First, Last time.Time
}

// ListRejections sums the events an organization's projects lost in
// [from, to), largest loss first.
func ListRejections(ctx context.Context, q Querier, orgID uuid.UUID, from, to time.Time) ([]Rejection, error) {
	rows, err := q.Query(ctx, `
		SELECT p.id, p.slug, p.name, r.reason, sum(r.count)::bigint, min(r.hour), max(r.hour)
		FROM project_rejected_hourly r JOIN projects p ON p.id = r.project_id AND p.deleted_at IS NULL
		WHERE r.org_id = $1 AND r.hour >= $2 AND r.hour < $3
		GROUP BY p.id, p.slug, p.name, r.reason ORDER BY 5 DESC, p.name, r.reason`, orgID, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Rejection, error) {
		var r Rejection
		err := row.Scan(&r.ProjectID, &r.ProjectSlug, &r.ProjectName, &r.Reason, &r.Count, &r.First, &r.Last)
		return r, err
	})
}

// QuotaUsage is how much of its monthly event quota an organization used.
type QuotaUsage struct {
	OrgID    uuid.UUID
	OrgSlug  string
	Timezone string
	Limit    int64
	Used     int64
	// Recent counts the events accepted since RecentSince, at most the last
	// seven days: the current pace.
	Recent      int64
	RecentSince time.Time
}

// ListQuotaUsage returns the usage of every organization with a monthly
// event quota (system scope).
func ListQuotaUsage(ctx context.Context, q Querier, now time.Time) ([]QuotaUsage, error) {
	rows, err := q.Query(ctx, `
		SELECT o.id, o.slug, o.settings, o.limits, u.used, u.recent, coalesce(u.since, $1::date)::timestamp AT TIME ZONE 'UTC'
		FROM organizations o
		CROSS JOIN LATERAL (
		  SELECT coalesce(sum(d.accepted) FILTER (WHERE d.day >= date_trunc('month', $1::date)::date), 0)::bigint AS used,
		         coalesce(sum(d.accepted) FILTER (WHERE d.day > $1::date - 7), 0)::bigint AS recent,
		         min(d.day) FILTER (WHERE d.day > $1::date - 7 AND d.accepted > 0) AS since
		  FROM usage_daily d WHERE d.org_id = o.id AND d.day >= least(date_trunc('month', $1::date)::date, $1::date - 6)) u
		WHERE o.deleted_at IS NULL AND o.limits <> '{}'::jsonb AND u.used > 0`, now.UTC().Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QuotaUsage
	for rows.Next() {
		var u QuotaUsage
		var rawSettings, rawLimits []byte
		if err := rows.Scan(&u.OrgID, &u.OrgSlug, &rawSettings, &rawLimits, &u.Used, &u.Recent, &u.RecentSince); err != nil {
			return nil, err
		}
		settings, limits := &apiv1.OrganizationSettings{}, &apiv1.OrganizationLimits{}
		if err := unmarshalJSON(rawSettings, settings); err != nil {
			return nil, fmt.Errorf("decode organization settings: %w", err)
		}
		if err := unmarshalJSON(rawLimits, limits); err != nil {
			return nil, fmt.Errorf("decode organization limits: %w", err)
		}
		if limits.GetMonthlyEvents() == 0 {
			continue
		}
		u.Timezone, u.Limit = settings.GetTimezone(), int64(limits.GetMonthlyEvents())
		out = append(out, u)
	}
	return out, rows.Err()
}

// QuotaAlerted returns the quota notices already sent for an organization's
// month under a limit.
func QuotaAlerted(ctx context.Context, q Querier, orgID uuid.UUID, month time.Time, limit int64) (warned, exhausted bool, err error) {
	err = q.QueryRow(ctx, `
		SELECT coalesce(bool_or(kind = $4), false), coalesce(bool_or(kind = $5), false) FROM usage_alerts
		WHERE org_id = $1 AND month = $2::date AND event_limit = $3`,
		orgID, month.Format("2006-01-02"), limit, UsageQuotaWarning, UsageQuotaExhausted).Scan(&warned, &exhausted)
	return warned, exhausted, err
}

// ProjectLoss is a project that is losing events to a rate limit.
type ProjectLoss struct {
	OrgID       uuid.UUID
	OrgSlug     string
	Timezone    string
	ProjectID   uuid.UUID
	ProjectSlug string
	ProjectName string
	// Count of events lost since Since.
	Count int64
	Since time.Time
}

// ListProjectLosses returns the projects that lost events to a rate limit
// in the last hour and were not announced within quiet, with what they lost
// since the previous announcement, at most a day back (system scope).
func ListProjectLosses(ctx context.Context, q Querier, now time.Time, quiet time.Duration) ([]ProjectLoss, error) {
	rows, err := q.Query(ctx, `
		SELECT o.id, o.slug, o.settings, p.id, p.slug, p.name, l.count, l.since
		FROM (SELECT DISTINCT project_id FROM project_rejected_hourly
		      WHERE reason = $1 AND hour >= date_trunc('hour', $2::timestamptz - interval '1 hour')) active
		JOIN projects p ON p.id = active.project_id AND p.deleted_at IS NULL
		JOIN organizations o ON o.id = p.org_id AND o.deleted_at IS NULL
		CROSS JOIN LATERAL (SELECT max(a.created_at) AS at FROM usage_alerts a
		  WHERE a.org_id = o.id AND a.kind = $4 AND a.project_id = p.id) last
		CROSS JOIN LATERAL (SELECT sum(r.count)::bigint AS count, min(r.hour) AS since FROM project_rejected_hourly r
		  WHERE r.project_id = p.id AND r.reason = $1
		    AND r.hour >= date_trunc('hour', greatest(last.at, $2::timestamptz - interval '1 day'))) l
		WHERE (last.at IS NULL OR last.at <= $2::timestamptz - $3::interval) AND l.count > 0`,
		RejectedByRateLimit, now, quiet, UsageRateLimited)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectLoss
	for rows.Next() {
		var l ProjectLoss
		var raw []byte
		if err := rows.Scan(&l.OrgID, &l.OrgSlug, &raw, &l.ProjectID, &l.ProjectSlug, &l.ProjectName, &l.Count, &l.Since); err != nil {
			return nil, err
		}
		settings := &apiv1.OrganizationSettings{}
		if err := unmarshalJSON(raw, settings); err != nil {
			return nil, fmt.Errorf("decode organization settings: %w", err)
		}
		l.Timezone = settings.GetTimezone()
		out = append(out, l)
	}
	return out, rows.Err()
}

// UsageAlert records a usage notice.
type UsageAlert struct {
	OrgID     uuid.UUID
	ProjectID *uuid.UUID
	Kind      int16
	// Month and Limit of quota notices.
	Month *time.Time
	Limit *int64
	At    time.Time
}

// AddUsageAlert remembers that a usage notice was sent.
func AddUsageAlert(ctx context.Context, q Querier, a UsageAlert) error {
	_, err := q.Exec(ctx, `INSERT INTO usage_alerts (org_id, project_id, kind, month, event_limit, created_at)
		VALUES ($1, $2, $3, $4::date, $5, $6)`, a.OrgID, a.ProjectID, a.Kind, a.Month, a.Limit, a.At)
	return err
}

// OrganizationManagers returns the active owners and administrators of an
// organization.
func OrganizationManagers(ctx context.Context, q Querier, orgID uuid.UUID) ([]uuid.UUID, error) {
	rows, err := q.Query(ctx, `
		SELECT m.user_id FROM org_members m JOIN users u ON u.id = m.user_id AND NOT u.disabled
		WHERE m.org_id = $1 AND m.role >= $2 ORDER BY m.user_id`, orgID, int16(apiv1.Role_ROLE_ADMIN))
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}
