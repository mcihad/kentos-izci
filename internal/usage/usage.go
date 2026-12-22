// Package usage tells the people who run an organization that events are
// being lost, or soon will be: the monthly event quota is nearly or fully
// used, or a project exceeds its rate limit. Owners and administrators get
// a personal notification; alert rules with the usage trigger also send the
// notice to channels.
package usage

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/mcihad/kentos-izci/internal/db"
	"github.com/mcihad/kentos-izci/internal/store"
)

const (
	// warnPercent of the monthly quota brings the first notice.
	warnPercent = 80
	// quiet is how long a project's lost events are not announced again.
	quiet = 6 * time.Hour
)

// TriggerUsage is the alert rule trigger of usage notices
// (izci.api.v1.TriggerKind).
const TriggerUsage int16 = 4

// Events of usage notices in webhook payloads.
const (
	EventQuotaWarning   = "usage.quota_warning"
	EventQuotaExhausted = "usage.quota_exhausted"
	EventRateLimited    = "usage.rate_limited"
)

// Checker finds usage problems and queues their notices.
type Checker struct {
	db  *db.DB
	log *slog.Logger
	// Now is the clock; tests set it.
	Now func() time.Time
}

// NewChecker creates the checker.
func NewChecker(database *db.DB, log *slog.Logger) *Checker {
	return &Checker{db: database, log: log, Now: time.Now}
}

// notice is one usage problem of an organization.
type notice struct {
	orgID     uuid.UUID
	projectID *uuid.UUID
	alert     store.UsageAlert
	// data is what is stored with the notification: the Turkish headline
	// and text, where they lead, and the figures for webhooks.
	data map[string]string
}

// Run looks for usage problems that were not announced yet. One instance
// works at a time: the lock lives as long as the transaction, so the next
// one sees what was announced.
func (c *Checker) Run(ctx context.Context) error {
	now := c.Now()
	return c.db.InSystem(ctx, func(tx pgx.Tx) error {
		var locked bool
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtext('izci:usage-alerts'))`).Scan(&locked); err != nil || !locked {
			return err
		}
		quota, err := quotaNotices(ctx, tx, now)
		if err != nil {
			return fmt.Errorf("check quotas: %w", err)
		}
		losses, err := lossNotices(ctx, tx, now)
		if err != nil {
			return fmt.Errorf("check lost events: %w", err)
		}
		for _, n := range append(quota, losses...) {
			if err := send(ctx, tx, n); err != nil {
				return fmt.Errorf("queue usage notice: %w", err)
			}
			c.log.Info("usage notice", slog.String("event", n.data["event"]), slog.String("organization", n.orgID.String()),
				slog.String("project", n.data["project"]))
		}
		return nil
	})
}

func quotaNotices(ctx context.Context, tx pgx.Tx, now time.Time) ([]notice, error) {
	list, err := store.ListQuotaUsage(ctx, tx, now)
	if err != nil {
		return nil, err
	}
	utc := now.UTC()
	month := time.Date(utc.Year(), utc.Month(), 1, 0, 0, 0, 0, time.UTC)
	var out []notice
	for _, u := range list {
		full := u.Used >= u.Limit
		// Division first: used*100 could overflow for absurd limits.
		if !full && float64(u.Used)/float64(u.Limit)*100 < warnPercent {
			continue
		}
		warned, exhausted, err := store.QuotaAlerted(ctx, tx, u.OrgID, month, u.Limit)
		if err != nil {
			return nil, err
		}
		// A full quota needs no notice that it is nearly full.
		if exhausted || (warned && !full) {
			continue
		}
		n := notice{orgID: u.OrgID, alert: store.UsageAlert{OrgID: u.OrgID, Kind: store.UsageQuotaWarning, Month: &month,
			Limit: &u.Limit, At: now}}
		if full {
			n.alert.Kind = store.UsageQuotaExhausted
		}
		n.data = describeQuota(u, full, month, now)
		out = append(out, n)
	}
	return out, nil
}

func lossNotices(ctx context.Context, tx pgx.Tx, now time.Time) ([]notice, error) {
	list, err := store.ListProjectLosses(ctx, tx, now, quiet)
	if err != nil {
		return nil, err
	}
	var out []notice
	for _, l := range list {
		out = append(out, notice{orgID: l.OrgID, projectID: &l.ProjectID, data: describeLoss(l, now),
			alert: store.UsageAlert{OrgID: l.OrgID, ProjectID: &l.ProjectID, Kind: store.UsageRateLimited, At: now}})
	}
	return out, nil
}

// send records the notice and queues it for the organization's owners and
// administrators and for the channels of its usage rules.
func send(ctx context.Context, tx pgx.Tx, n notice) error {
	if err := store.AddUsageAlert(ctx, tx, n.alert); err != nil {
		return err
	}
	managers, err := store.OrganizationManagers(ctx, tx, n.orgID)
	if err != nil {
		return err
	}
	var personal []store.PersonalNotification
	for _, u := range managers {
		personal = append(personal, store.PersonalNotification{OrgID: n.orgID, UserID: u, Kind: store.NotifyUsageNotice, Data: n.data})
	}
	if err := store.AddPersonalNotifications(ctx, tx, personal); err != nil {
		return err
	}
	rules, err := store.ListAlertRules(ctx, tx, []uuid.UUID{n.orgID}, true)
	if err != nil {
		return err
	}
	payload := make(map[string]any, len(n.data))
	for k, v := range n.data {
		payload[k] = v
	}
	var items []store.OutboxItem
	var channels, fired []uuid.UUID
	for _, r := range rules {
		// A rule of one project hears about that project's losses, not
		// about the organization's quota.
		if r.Trigger.Kind != TriggerUsage || (r.ProjectID != nil && (n.projectID == nil || *r.ProjectID != *n.projectID)) {
			continue
		}
		for _, ch := range r.ChannelIDs {
			if slices.Contains(channels, ch) {
				continue
			}
			channels = append(channels, ch)
			items = append(items, store.OutboxItem{OrgID: n.orgID, ChannelID: ch, RuleID: &r.ID, Kind: store.NotifyUsage, Payload: payload})
		}
		fired = append(fired, r.ID)
	}
	if err := store.EnqueueNotifications(ctx, tx, items); err != nil || len(fired) == 0 {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE alert_rules SET last_triggered_at = now() WHERE id = ANY($1)`, fired)
	return err
}

// usagePath is the usage tab of an organization's settings.
func usagePath(slug string) string { return "/o/" + slug + "/settings?tab=usage" }

func describeQuota(u store.QuotaUsage, full bool, month, now time.Time) map[string]string {
	loc := location(u.Timezone)
	next := month.AddDate(0, 1, 0)
	data := map[string]string{
		"path": usagePath(u.OrgSlug), "month": month.Format("2006-01"),
		"used": strconv.FormatInt(u.Used, 10), "limit": strconv.FormatInt(u.Limit, 10),
	}
	if full {
		data["event"] = EventQuotaExhausted
		data["headline"] = "Aylık olay kotası doldu"
		data["text"] = fmt.Sprintf("Bu ay için ayrılan %s olayın tamamı kullanıldı. Kota yükseltilene ya da yeni ay başlayana (%s) kadar "+
			"gelen olaylar kaydedilmeyecek.", number(u.Limit), day(next.In(loc)))
		return data
	}
	data["event"] = EventQuotaWarning
	percent := int(float64(u.Used) / float64(u.Limit) * 100)
	data["headline"] = fmt.Sprintf("Aylık olay kotasının %%%d kadarı kullanıldı", percent)
	text := fmt.Sprintf("Bu ay %s olay kaydedildi, sınır %s.", number(u.Used), number(u.Limit))
	if at, ok := fillsAt(u, now); ok && at.Before(next) {
		data["fills_at"] = at.UTC().Format(time.RFC3339)
		text += fmt.Sprintf(" Bu hızla giderse kota %s dolacak ve sonraki olaylar kaydedilmeyecek.", about(at.In(loc), now.In(loc)))
	} else {
		text += " Bu hızla giderse kota ay sonuna kadar yetecek."
	}
	data["text"] = text
	return data
}

// fillsAt projects when the quota is used up at the pace of the last days.
func fillsAt(u store.QuotaUsage, now time.Time) (time.Time, bool) {
	elapsed := max(now.Sub(u.RecentSince), time.Hour)
	if u.Recent <= 0 {
		return time.Time{}, false
	}
	left := float64(u.Limit-u.Used) / float64(u.Recent) * elapsed.Hours()
	if left > 24*62 {
		return time.Time{}, false
	}
	return now.Add(time.Duration(left * float64(time.Hour))), true
}

func describeLoss(l store.ProjectLoss, now time.Time) map[string]string {
	loc := location(l.Timezone)
	since, today := l.Since.In(loc), now.In(loc)
	from := "saat " + since.Format("15.04")
	if since.YearDay() != today.YearDay() || since.Year() != today.Year() {
		from = day(since) + " " + from
	}
	return map[string]string{
		"event": EventRateLimited, "path": usagePath(l.OrgSlug), "project": l.ProjectSlug, "project_name": l.ProjectName,
		"count": strconv.FormatInt(l.Count, 10), "since": l.Since.UTC().Format(time.RFC3339),
		"headline": fmt.Sprintf("%s projesi olay kaybediyor", l.ProjectName),
		"text": fmt.Sprintf("Proje hız sınırını aştığı için %s ile şimdi arasında en az %s olay kaydedilmedi. Sık tekrarlanan hatayı "+
			"düzeltin ya da projenin hız sınırını yükseltin.", from, number(l.Count)),
	}
}

func location(name string) *time.Location {
	if name == "" {
		name = "Europe/Istanbul"
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

var months = [...]string{"Ocak", "Şubat", "Mart", "Nisan", "Mayıs", "Haziran", "Temmuz", "Ağustos", "Eylül", "Ekim", "Kasım", "Aralık"}

// day writes a date in Turkish: "1 Ocak".
func day(t time.Time) string { return fmt.Sprintf("%d %s", t.Day(), months[t.Month()-1]) }

// about says roughly when something happens: "bugün", "yarın" or the day.
func about(t, now time.Time) string {
	switch midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()); {
	case t.Before(midnight.AddDate(0, 0, 1)):
		return "bugün"
	case t.Before(midnight.AddDate(0, 0, 2)):
		return "yarın"
	}
	return day(t) + " günü"
}

// number groups digits the Turkish way: 1.234.567.
func number(n int64) string {
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 && s[i-1] != '-' {
			b.WriteByte('.')
		}
		b.WriteRune(r)
	}
	return b.String()
}
