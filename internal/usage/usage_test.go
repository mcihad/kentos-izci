package usage_test

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apiv1 "github.com/mcihad/kentos-izci/gen/izci/api/v1"
	"github.com/mcihad/kentos-izci/internal/db"
	"github.com/mcihad/kentos-izci/internal/store"
	"github.com/mcihad/kentos-izci/internal/testutil"
	"github.com/mcihad/kentos-izci/internal/usage"
)

type env struct {
	db       *db.DB
	org      uuid.UUID
	projects map[string]uuid.UUID
	channels map[string]uuid.UUID
	now      time.Time
}

// setup creates an organization with an owner, an administrator, a member,
// two projects and two channels: "genel" hears about everything, "kalem"
// only about the project of that name.
func setup(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	e := &env{db: testutil.NewDB(t), projects: map[string]uuid.UUID{}, channels: map[string]uuid.UUID{},
		now: time.Date(2026, 6, 11, 0, 0, 0, 0, time.UTC)}
	e.system(t, func(tx pgx.Tx) error {
		org, err := store.CreateOrganization(ctx, tx, "kentos", "KentOS")
		if err != nil {
			return err
		}
		e.org = org.ID
		for email, role := range map[string]apiv1.Role{"owner@example.com": apiv1.Role_ROLE_OWNER,
			"admin@example.com": apiv1.Role_ROLE_ADMIN, "member@example.com": apiv1.Role_ROLE_MEMBER} {
			u, err := store.CreateUser(ctx, tx, store.NewUserInput{Email: email, Name: email})
			if err != nil {
				return err
			}
			if err := store.AddMember(ctx, tx, org.ID, u.ID, role); err != nil {
				return err
			}
		}
		for i, slug := range []string{"kalem", "bildirim"} {
			p, err := store.CreateProject(ctx, tx, org.ID, slug, strings.ToUpper(slug), "go")
			if err != nil {
				return err
			}
			e.projects[slug] = p.ID
			name := []string{"kalem", "genel"}[i]
			ch, _, err := store.UpsertTelegramChannel(ctx, tx, org.ID, nil, nil, name, store.TelegramTarget{ChatID: int64(-1 - i)})
			if err != nil {
				return err
			}
			e.channels[name] = ch.ID
		}
		kalem := e.projects["kalem"]
		for _, r := range []store.AlertRule{
			{Name: "genel", ChannelIDs: []uuid.UUID{e.channels["genel"]}},
			// A second rule with the same channel must not send twice.
			{Name: "genel 2", ChannelIDs: []uuid.UUID{e.channels["genel"]}},
			{Name: "kalem", ProjectID: &kalem, ChannelIDs: []uuid.UUID{e.channels["kalem"]}},
		} {
			r.OrgID, r.Enabled, r.Trigger = org.ID, true, store.RuleTrigger{Kind: usage.TriggerUsage}
			if _, err := store.SaveAlertRule(ctx, tx, &r); err != nil {
				return err
			}
		}
		return nil
	})
	return e
}

func (e *env) system(t *testing.T, fn func(tx pgx.Tx) error) {
	t.Helper()
	if err := e.db.InSystem(context.Background(), fn); err != nil {
		t.Fatal(err)
	}
}

func (e *env) limit(t *testing.T, events uint64) {
	t.Helper()
	e.system(t, func(tx pgx.Tx) error {
		_, err := store.UpdateOrganizationPlan(context.Background(), tx, e.org, "", &apiv1.OrganizationLimits{MonthlyEvents: events})
		return err
	})
}

func (e *env) accepted(t *testing.T, day string, n int) {
	t.Helper()
	e.system(t, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `INSERT INTO usage_daily AS u (org_id, day, accepted) VALUES ($1, $2::date, $3)
			ON CONFLICT (org_id, day) DO UPDATE SET accepted = u.accepted + excluded.accepted`, e.org, day, n)
		return err
	})
}

func (e *env) rejected(t *testing.T, project string, at time.Time, reason int16, n int64) {
	t.Helper()
	e.system(t, func(tx pgx.Tx) error {
		return store.AddRejected(context.Background(), tx, e.org, e.projects[project], at.Truncate(time.Hour), reason, n)
	})
}

// sent is what one check queued.
type sent struct {
	personal []map[string]string
	channels map[string][]map[string]any
}

func (e *env) check(t *testing.T) sent {
	t.Helper()
	ctx := context.Background()
	c := usage.NewChecker(e.db, slog.New(slog.DiscardHandler))
	c.Now = func() time.Time { return e.now }
	if err := c.Run(ctx); err != nil {
		t.Fatal(err)
	}
	out := sent{channels: map[string][]map[string]any{}}
	e.system(t, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `DELETE FROM user_notifications WHERE kind = $1 AND issue_id IS NULL RETURNING data`, store.NotifyUsageNotice)
		if err != nil {
			return err
		}
		if out.personal, err = pgx.CollectRows(rows, pgx.RowTo[map[string]string]); err != nil {
			return err
		}
		items, err := store.ClaimNotifications(ctx, tx, 100, time.Hour)
		if err != nil {
			return err
		}
		for _, it := range items {
			for name, id := range e.channels {
				if it.Kind == store.NotifyUsage && it.ChannelID == id {
					out.channels[name] = append(out.channels[name], it.Payload)
				}
			}
		}
		return nil
	})
	return out
}

func (s sent) none() bool { return len(s.personal) == 0 && len(s.channels) == 0 }

func TestQuotaNotices(t *testing.T) {
	e := setup(t)
	// 60 a day since the first: 600 on the morning of the 11th.
	for day := 1; day <= 10; day++ {
		e.accepted(t, time.Date(2026, 6, day, 0, 0, 0, 0, time.UTC).Format("2006-01-02"), 60)
	}
	if s := e.check(t); !s.none() {
		t.Fatalf("an unlimited organization was warned: %+v", s)
	}
	e.limit(t, 1000)
	if s := e.check(t); !s.none() {
		t.Fatalf("warned at 60 %%: %+v", s)
	}

	e.accepted(t, "2026-06-11", 200)
	e.now = time.Date(2026, 6, 11, 12, 0, 0, 0, time.UTC)
	s := e.check(t)
	// The owner and the administrator, not the member; the project's rule
	// does not hear about the organization's quota.
	if len(s.personal) != 2 || len(s.channels["genel"]) != 1 || len(s.channels["kalem"]) != 0 {
		t.Fatalf("at 80 %%: %+v", s)
	}
	n := s.personal[0]
	// 560 events in the last 6.5 days leave 200 for a bit over two days.
	if n["event"] != usage.EventQuotaWarning || n["headline"] != "Aylık olay kotasının %80 kadarı kullanıldı" ||
		!strings.Contains(n["text"], "800 olay") || !strings.Contains(n["text"], "sınır 1.000") ||
		!strings.Contains(n["text"], "13 Haziran günü dolacak") || n["path"] != "/o/kentos/settings?tab=usage" {
		t.Fatalf("warning: %+v", n)
	}
	if s.channels["genel"][0]["headline"] != n["headline"] {
		t.Fatalf("channel payload: %+v", s.channels["genel"][0])
	}
	if s := e.check(t); !s.none() {
		t.Fatalf("warned twice: %+v", s)
	}

	e.accepted(t, "2026-06-11", 200)
	if s := e.check(t); len(s.personal) != 2 || s.personal[0]["event"] != usage.EventQuotaExhausted ||
		!strings.Contains(s.personal[0]["text"], "1 Temmuz") {
		t.Fatalf("full quota: %+v", s)
	}
	if s := e.check(t); !s.none() {
		t.Fatalf("a full quota was announced twice: %+v", s)
	}

	// A raised limit is watched anew.
	e.limit(t, 10_000)
	if s := e.check(t); !s.none() {
		t.Fatalf("at 10 %% of the new limit: %+v", s)
	}
	e.accepted(t, "2026-06-11", 9_000)
	if s := e.check(t); len(s.personal) != 2 || s.personal[0]["event"] != usage.EventQuotaExhausted {
		t.Fatalf("new limit reached: %+v", s)
	}

	// A new month starts from zero.
	e.now = time.Date(2026, 7, 1, 1, 0, 0, 0, time.UTC)
	e.accepted(t, "2026-07-01", 10)
	if s := e.check(t); !s.none() {
		t.Fatalf("new month: %+v", s)
	}
}

func TestLostEvents(t *testing.T) {
	e := setup(t)
	e.now = time.Date(2026, 6, 11, 11, 20, 0, 0, time.UTC)
	e.rejected(t, "kalem", e.now, store.RejectedByRateLimit, 1200)
	e.rejected(t, "kalem", e.now, store.RejectedByRateLimit, 34)
	// Losses to a full quota have their own notice.
	e.rejected(t, "bildirim", e.now, store.RejectedByQuota, 500)
	s := e.check(t)
	if len(s.personal) != 2 || len(s.channels["genel"]) != 1 || len(s.channels["kalem"]) != 1 {
		t.Fatalf("lost events: %+v", s)
	}
	n := s.personal[0]
	if n["event"] != usage.EventRateLimited || n["project"] != "kalem" || n["count"] != "1234" ||
		n["headline"] != "KALEM projesi olay kaybediyor" || !strings.Contains(n["text"], "saat 14.00") || !strings.Contains(n["text"], "1.234 olay") {
		t.Fatalf("notice: %+v", n)
	}

	// Still losing: quiet for six hours, then once more.
	for range 5 {
		e.now = e.now.Add(time.Hour)
		e.rejected(t, "kalem", e.now, store.RejectedByRateLimit, 10)
		if s := e.check(t); !s.none() {
			t.Fatalf("announced again at %v: %+v", e.now, s)
		}
	}
	// Another project is announced on its own.
	e.rejected(t, "bildirim", e.now, store.RejectedByRateLimit, 7)
	if s := e.check(t); len(s.personal) != 2 || s.personal[0]["project"] != "bildirim" || len(s.channels["kalem"]) != 0 {
		t.Fatalf("second project: %+v", s)
	}
	e.now = e.now.Add(time.Hour)
	e.rejected(t, "kalem", e.now, store.RejectedByRateLimit, 10)
	if s := e.check(t); len(s.personal) != 2 || s.personal[0]["project"] != "kalem" {
		t.Fatalf("after six hours: %+v", s)
	}
	// Over since a while: nothing to say.
	e.now = e.now.Add(24 * time.Hour)
	if s := e.check(t); !s.none() {
		t.Fatalf("old losses were announced: %+v", s)
	}
}

// TestOneInstanceAnnounces: several instances check at the same moment, the
// notice goes out once.
func TestOneInstanceAnnounces(t *testing.T) {
	e := setup(t)
	e.rejected(t, "kalem", e.now, store.RejectedByRateLimit, 5)
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			c := usage.NewChecker(e.db, slog.New(slog.DiscardHandler))
			c.Now = func() time.Time { return e.now }
			if err := c.Run(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	var alerts, personal int
	e.system(t, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM usage_alerts), (SELECT count(*) FROM user_notifications)`).
			Scan(&alerts, &personal)
	})
	if alerts != 1 || personal != 2 {
		t.Fatalf("%d alerts, %d personal notifications", alerts, personal)
	}
}
