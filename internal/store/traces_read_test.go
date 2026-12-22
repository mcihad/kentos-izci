package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mcihad/kentos-izci/internal/store"
	"github.com/mcihad/kentos-izci/internal/testutil"
)

// TestTraceReadsLockFewPartitions guards the time bounds of the reads behind
// a trace. Without them PostgreSQL locks every daily partition with its
// indexes, and a few people opening issues would fill the lock table of the
// whole server.
func TestTraceReadsLockFewPartitions(t *testing.T) {
	database := testutil.NewDB(t)
	ctx, now := context.Background(), time.Now()
	if _, err := database.EnsureAllPartitions(ctx, now.AddDate(0, 0, -40), now.AddDate(0, 0, 7)); err != nil {
		t.Fatal(err)
	}
	org, id := uuid.New(), []byte("0123456789abcdef")
	err := database.InSystem(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO trace_marks (org_id, trace_id, reason, created_at) VALUES ($1, $2, 1, $3)`, org, id, now.AddDate(0, 0, -20))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for name, trace := range map[string][]byte{"kept 20 days ago": id, "recent": []byte("fedcba9876543210")} {
		// Prepared statements may switch to a plan for any argument after
		// five uses; that plan could not rule out partitions.
		for range 8 {
			err := database.InOrg(ctx, org, func(tx pgx.Tx) error {
				in, _, err := store.FindTraceRange(ctx, tx, org, trace, 2, now)
				if err != nil {
					return err
				}
				if _, err := store.ListTraceSpans(ctx, tx, org, trace, in, 100); err != nil {
					return err
				}
				if _, err := store.ListTraceLogs(ctx, tx, org, trace, in, 100); err != nil {
					return err
				}
				if _, err := store.ListTraceEvents(ctx, tx, org, trace, in, 100); err != nil {
					return err
				}
				var locks int
				if err := tx.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE pid = pg_backend_pid() AND locktype = 'relation'`).Scan(&locks); err != nil {
					return err
				}
				// At most 11 of the 48 days, in five tables with up to
				// seven relations a day.
				if locks > 350 {
					t.Errorf("%s: %d locks", name, locks)
				}
				t.Logf("%s: %d locks", name, locks)
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestFindTraceRange(t *testing.T) {
	database := testutil.NewDB(t)
	ctx, now := context.Background(), time.Now().Truncate(time.Second)
	org, old, fresh := uuid.New(), []byte("0123456789abcdef"), []byte("0123456789abcdee")
	err := database.InSystem(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO trace_marks (org_id, trace_id, reason, created_at) VALUES ($1, $2, 1, $4), ($1, $3, 2, $5)`,
			org, old, fresh, now.AddDate(0, 0, -20), now.Add(-time.Hour))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name     string
		id       []byte
		kept     bool
		from, to time.Time
	}{
		{"old", old, true, now.AddDate(0, 0, -23), now.AddDate(0, 0, -13)},
		{"fresh", fresh, true, now.Add(-time.Hour).AddDate(0, 0, -3), now.Add(time.Hour)},
		{"without a mark", []byte("fedcba9876543210"), false, now.AddDate(0, 0, -3), now.Add(time.Hour)},
	} {
		err := database.InOrg(ctx, org, func(tx pgx.Tx) error {
			in, kept, err := store.FindTraceRange(ctx, tx, org, tc.id, 2, now)
			if err == nil && (kept != tc.kept || !in.From.Equal(tc.from) || !in.To.Equal(tc.to)) {
				t.Errorf("%s: %v %v, want %v %v", tc.name, in, kept, tc.from, tc.to)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
