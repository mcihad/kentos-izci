package api_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apiv1 "github.com/mcihad/kentos-izci/gen/izci/api/v1"
	"github.com/mcihad/kentos-izci/internal/api"
	"github.com/mcihad/kentos-izci/internal/config"
	"github.com/mcihad/kentos-izci/internal/notify"
	"github.com/mcihad/kentos-izci/internal/store"
	"github.com/mcihad/kentos-izci/internal/usage"
)

// TestUsageNotices follows lost events from the counters to the usage page,
// the inbox of the owner and the channels of a usage rule.
func TestUsageNotices(t *testing.T) {
	email, err := notify.NewEmail(config.SMTPConfig{Host: "127.0.0.1", Port: 2525, From: "izci@kentos.example", TLS: "none"})
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, func(_ *env, d *api.Deps) {
		d.Email = email
		d.Config.Notify.AllowPrivateNetworks = true // the fake Jira is on loopback
	})
	ctx := context.Background()
	owner, _ := setupOrg(t, e)
	member := joinAs(t, e, owner, "member@example.com", apiv1.Role_ROLE_MEMBER)
	mail, err := owner.alert.CreateChannel(ctx, req(&apiv1.CreateChannelRequest{Name: "Ekip", Settings: &apiv1.ChannelSettings{
		Kind: &apiv1.ChannelSettings_Email{Email: &apiv1.EmailSettings{Recipients: []string{"ekip@kentos.example"}}}}}))
	if err != nil {
		t.Fatal(err)
	}
	jiraSrv, _ := fakeJira(t)
	jira, err := owner.alert.CreateChannel(ctx, req(&apiv1.CreateChannelRequest{Name: "Jira", Settings: &apiv1.ChannelSettings{
		Kind: &apiv1.ChannelSettings_Jira{Jira: &apiv1.JiraInput{BaseUrl: jiraSrv.URL, ProjectKey: "KALEM", Token: "pat-token"}}}}))
	if err != nil {
		t.Fatal(err)
	}
	rule := func(channel string) (*apiv1.AlertRule, error) {
		res, err := owner.alert.CreateAlertRule(ctx, req(&apiv1.CreateAlertRuleRequest{Rule: &apiv1.AlertRuleInput{Name: "Kota", Enabled: true,
			Trigger: &apiv1.AlertTrigger{Kind: apiv1.TriggerKind_TRIGGER_KIND_USAGE}, ChannelIds: []string{channel},
			Filters: &apiv1.AlertFilters{Environments: []string{"production"}}}}))
		if err != nil {
			return nil, err
		}
		return res.Msg.GetRule(), nil
	}
	if _, err := rule(jira.Msg.GetChannel().GetId()); reason(err) != apiv1.ErrorReason_ERROR_REASON_INVALID_ARGUMENT {
		t.Fatalf("a usage notice is no Jira ticket: %v", err)
	}
	if r, err := rule(mail.Msg.GetChannel().GetId()); err != nil || r.GetTrigger().GetKind() != apiv1.TriggerKind_TRIGGER_KIND_USAGE ||
		len(r.GetFilters().GetEnvironments()) != 0 {
		t.Fatalf("usage rule: %v %v", r, err)
	}

	projects, err := owner.project.ListProjects(ctx, req(&apiv1.ListProjectsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	org, err := owner.org.GetOrganization(ctx, req(&apiv1.GetOrganizationRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	orgID, projectID := uuid.MustParse(org.Msg.GetOrganization().GetId()), uuid.MustParse(projects.Msg.GetProjects()[0].GetId())
	if err := e.db.InOrg(ctx, orgID, func(tx pgx.Tx) error {
		return store.AddRejected(ctx, tx, orgID, projectID, time.Now().UTC().Truncate(time.Hour), store.RejectedByRateLimit, 120)
	}); err != nil {
		t.Fatal(err)
	}
	page, err := owner.org.GetUsage(ctx, req(&apiv1.GetUsageRequest{}))
	if err != nil || len(page.Msg.GetRejections()) != 1 {
		t.Fatalf("usage: %v %v", page, err)
	}
	if r := page.Msg.GetRejections()[0]; r.GetProject().GetSlug() != "kalem" || r.GetCount() != 120 ||
		r.GetReason() != apiv1.RejectionReason_REJECTION_REASON_RATE_LIMIT || r.GetLastAt() == nil {
		t.Fatalf("rejection: %v", r)
	}

	if err := usage.NewChecker(e.db, slog.New(slog.DiscardHandler)).Run(ctx); err != nil {
		t.Fatal(err)
	}
	inbox, err := owner.user.ListNotifications(ctx, req(&apiv1.ListNotificationsRequest{}))
	if err != nil || len(inbox.Msg.GetNotifications()) != 1 {
		t.Fatalf("owner's inbox: %v %v", inbox, err)
	}
	if n := inbox.Msg.GetNotifications()[0]; n.GetKind() != apiv1.UserNotificationKind_USER_NOTIFICATION_KIND_USAGE ||
		n.GetTitle() == "" || n.GetText() == "" || n.GetIssue() != nil || n.GetOrganization().GetSlug() != "kentos" {
		t.Fatalf("usage entry: %v", n)
	}
	if inbox, err := member.user.ListNotifications(ctx, req(&apiv1.ListNotificationsRequest{})); err != nil || len(inbox.Msg.GetNotifications()) != 0 {
		t.Fatalf("members do not run the organization: %v %v", inbox, err)
	}
	var queued int
	if err := e.db.InSystem(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*) FROM notification_outbox WHERE kind = $1 AND issue_id IS NULL`, store.NotifyUsage).Scan(&queued)
	}); err != nil || queued != 1 {
		t.Fatalf("%d notices queued for channels, %v", queued, err)
	}
}
