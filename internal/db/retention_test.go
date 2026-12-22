package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mcihad/kentos-izci/internal/testutil"
)

// TestApplyRetention runs every statement of a retention pass: one that does
// not run stops all that follow it. The uptime tables, which have rules of
// their own, are checked row by row.
func TestApplyRetention(t *testing.T) {
	for _, c := range []struct {
		name string
		// days is the retention; the rest are the rows that stay.
		days                     int
		results, hourly, outages int
		rejected, alerts         int
	}{
		{name: "default", days: 90, results: 2, hourly: 3, outages: 4, rejected: 3, alerts: 3},
		{name: "short", days: 7, results: 1, hourly: 3, outages: 4, rejected: 3, alerts: 3},
		{name: "longer than 13 months", days: 1000, results: 2, hourly: 4, outages: 5, rejected: 4, alerts: 4},
	} {
		t.Run(c.name, func(t *testing.T) {
			database := testutil.NewDB(t)
			ctx := context.Background()
			f := seedTwoTenants(t, database)
			err := database.InOrg(ctx, f.orgA, func(tx pgx.Tx) error {
				var project, check string
				if err := tx.QueryRow(ctx, `SELECT id FROM projects`).Scan(&project); err != nil {
					return err
				}
				if err := tx.QueryRow(ctx, `INSERT INTO uptime_checks (org_id, project_id, name, url)
					VALUES ($1, $2, 'Portal', 'https://portal.example.com') RETURNING id`, f.orgA, project).Scan(&check); err != nil {
					return err
				}
				// One row each 1, 20, 100 and 500 days ago, and an outage of
				// 500 days ago that is still open.
				for _, sql := range []string{
					`INSERT INTO uptime_results (check_id, org_id, checked_at, outcome)
						SELECT $1::uuid, $2::uuid, now() - make_interval(days => d), 'up' FROM unnest('{1,20,100,500}'::int[]) d`,
					`INSERT INTO uptime_hourly (check_id, org_id, hour)
						SELECT $1::uuid, $2::uuid, date_trunc('hour', now()) - make_interval(days => d) FROM unnest('{1,20,100,500}'::int[]) d`,
					`INSERT INTO uptime_outages (check_id, org_id, started_at, ended_at, reason)
						SELECT $1::uuid, $2::uuid, now() - make_interval(days => d, hours => 1), now() - make_interval(days => d), 'timeout'
						FROM unnest('{1,20,100,500}'::int[]) d
						UNION ALL SELECT $1::uuid, $2::uuid, now() - interval '500 days', NULL, 'timeout'`,
				} {
					if _, err := tx.Exec(ctx, sql, check, f.orgA); err != nil {
						return err
					}
				}
				if _, err := tx.Exec(ctx, `INSERT INTO project_rejected_hourly (org_id, project_id, hour, reason, count)
					SELECT $1::uuid, $2::uuid, date_trunc('hour', now()) - make_interval(days => d), 1, 5 FROM unnest('{1,20,100,500}'::int[]) d`,
					f.orgA, project); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, `INSERT INTO usage_alerts (org_id, project_id, kind, created_at)
					SELECT $1::uuid, $2::uuid, 3, now() - make_interval(days => d) FROM unnest('{1,20,100,500}'::int[]) d`, f.orgA, project)
				return err
			})
			if err != nil {
				t.Fatalf("seed: %v", err)
			}

			res, err := database.ApplyRetention(ctx, time.Now().AddDate(0, 0, -c.days))
			if err != nil {
				t.Fatalf("retention: %v", err)
			}
			// The last step of each part ran.
			for _, name := range []string{"audit_log", "sessions", "user_devices"} {
				if _, ok := res.Rows[name]; !ok {
					t.Errorf("%s was not cleaned: %v", name, res.Rows)
				}
			}
			err = database.InOrg(ctx, f.orgA, func(tx pgx.Tx) error {
				for table, want := range map[string]int{"uptime_results": c.results, "uptime_hourly": c.hourly,
					"uptime_outages": c.outages, "project_rejected_hourly": c.rejected, "usage_alerts": c.alerts} {
					if n := count(t, ctx, tx, table); n != want {
						t.Errorf("%s keeps %d rows, want %d", table, n, want)
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
