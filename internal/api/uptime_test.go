package api_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	apiv1 "github.com/mcihad/kentos-izci/gen/izci/api/v1"
	"github.com/mcihad/kentos-izci/internal/api"
	"github.com/mcihad/kentos-izci/internal/ingest"
	"github.com/mcihad/kentos-izci/internal/uptime"
)

func TestUptimeChecks(t *testing.T) {
	loopback := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	e := newEnv(t, func(_ *env, d *api.Deps) { d.Config.Uptime.AllowedNetworks = loopback })
	ctx := context.Background()
	owner := e.client(map[string]string{"Izci-Org": "kentos"})
	if _, err := owner.auth.CompleteSetup(ctx, req(&apiv1.CompleteSetupRequest{SetupToken: testSetupToken, Name: "Owner", Email: "owner@example.com",
		Password: "uzun ve güçlü parola", OrganizationName: "KentOS", OrganizationSlug: "kentos", ProjectName: "Kalem"})); err != nil {
		t.Fatal(err)
	}
	member := joinAs(t, e, owner, "member@example.com", apiv1.Role_ROLE_MEMBER)
	viewer := joinAs(t, e, owner, "viewer@example.com", apiv1.Role_ROLE_VIEWER)

	var code atomic.Int64
	code.Store(200)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(int(code.Load())) }))
	defer site.Close()
	now := time.Now()
	svc := uptime.NewService(e.db, slog.New(slog.DiscardHandler), ingest.NewIncidentEmitter(e.db, e.pipeline, 30*24*time.Hour),
		uptime.NewProber(loopback), nil)
	svc.Now = func() time.Time { return now }
	run := func(c *apiv1.UptimeCheck) *apiv1.UptimeCheck {
		t.Helper()
		now = now.Add(61 * time.Second)
		if n, err := svc.RunDue(ctx); err != nil || n != 1 {
			t.Fatalf("requests: %d, %v", n, err)
		}
		got, err := viewer.uptime.GetUptimeCheck(ctx, req(&apiv1.GetUptimeCheckRequest{Id: c.GetId()}))
		if err != nil {
			t.Fatal(err)
		}
		return got.Msg.GetCheck()
	}

	created, err := owner.uptime.CreateUptimeCheck(ctx, req(&apiv1.CreateUptimeCheckRequest{Project: "kalem", Name: " Portal ",
		Url: site.URL + "#ust", FailureThreshold: 1}))
	if err != nil {
		t.Fatal(err)
	}
	c := created.Msg.GetCheck()
	if c.GetName() != "Portal" || c.GetUrl() != site.URL || c.GetExpectedStatus() != "200-299" || c.GetIntervalSeconds() != 60 ||
		c.GetTimeoutSeconds() != 10 || c.GetEnvironment() != "production" || c.GetStatus() != apiv1.UptimeStatus_UPTIME_STATUS_PENDING ||
		c.GetLastResult() != nil || c.Availability != nil || len(c.GetLastDay()) != 24 {
		t.Fatalf("created: %v", c)
	}

	// Settings are checked.
	for field, r := range map[string]*apiv1.CreateUptimeCheckRequest{
		"url (scheme)":      {Url: "ftp://example.com"},
		"url (private)":     {Url: "http://10.0.0.5/"},
		"url (metadata)":    {Url: "http://169.254.169.254/latest"},
		"url (user)":        {Url: "https://ad:parola@example.com"},
		"expected_status":   {Url: "https://example.com", ExpectedStatus: "iyi"},
		"expected_text":     {Url: "https://example.com", ExpectedText: "x", Method: apiv1.UptimeMethod_UPTIME_METHOD_HEAD},
		"interval_seconds":  {Url: "https://example.com", IntervalSeconds: 5},
		"failure_threshold": {Url: "https://example.com", FailureThreshold: 11},
	} {
		r.Project, r.Name = "kalem", "Bozuk"
		if _, err := owner.uptime.CreateUptimeCheck(ctx, req(r)); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: %v", field, err)
		}
	}

	// Members run checks and start maintenance, administrators edit.
	name := "Vatandaş portalı"
	if _, err := member.uptime.UpdateUptimeCheck(ctx, req(&apiv1.UpdateUptimeCheckRequest{Id: c.GetId(), Name: &name})); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("a member edits: %v", err)
	}
	if _, err := viewer.uptime.RunUptimeCheck(ctx, req(&apiv1.RunUptimeCheckRequest{Id: c.GetId()})); connect.CodeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("a viewer runs a check: %v", err)
	}
	if _, err := member.uptime.RunUptimeCheck(ctx, req(&apiv1.RunUptimeCheckRequest{Id: c.GetId()})); err != nil {
		t.Fatal(err)
	}

	run(c)
	c = run(c)
	if c.GetStatus() != apiv1.UptimeStatus_UPTIME_STATUS_UP || c.GetLastResult().GetStatusCode() != 200 || c.GetAvailability() != 1 ||
		c.GetLastResult().GetLatency() == nil {
		t.Fatalf("up: %v", c)
	}
	code.Store(503)
	run(c)
	c = run(c)
	if c.GetStatus() != apiv1.UptimeStatus_UPTIME_STATUS_DOWN || c.GetIssue().GetShortId() == "" ||
		c.GetLastResult().GetReason() != apiv1.UptimeReason_UPTIME_REASON_STATUS || c.GetAvailability() >= 1 || c.GetAvailability() <= 0 {
		t.Fatalf("down: %v", c)
	}
	list, err := viewer.uptime.ListUptimeChecks(ctx, req(&apiv1.ListUptimeChecksRequest{Project: "kalem", Query: "PORT"}))
	if err != nil || len(list.Msg.GetChecks()) != 1 || list.Msg.GetChecks()[0].GetIssue().GetId() != c.GetIssue().GetId() {
		t.Fatalf("list: %v %v", list, err)
	}
	if list, _ := viewer.uptime.ListUptimeChecks(ctx, req(&apiv1.ListUptimeChecksRequest{Query: "yok"})); len(list.Msg.GetChecks()) != 0 {
		t.Fatalf("query: %v", list.Msg.GetChecks())
	}
	out, err := viewer.uptime.ListUptimeOutages(ctx, req(&apiv1.ListUptimeOutagesRequest{CheckId: c.GetId()}))
	if err != nil || len(out.Msg.GetOutages()) != 1 || out.Msg.GetOutages()[0].GetEndedAt() != nil ||
		out.Msg.GetOutages()[0].GetStatusCode() != 503 || out.Msg.GetOutages()[0].GetIssue().GetShortId() != c.GetIssue().GetShortId() {
		t.Fatalf("outages: %v %v", out, err)
	}
	for period, buckets := range map[apiv1.StatsPeriod]int{apiv1.StatsPeriod_STATS_PERIOD_LAST_HOUR: 60,
		apiv1.StatsPeriod_STATS_PERIOD_UNSPECIFIED: 24, apiv1.StatsPeriod_STATS_PERIOD_LAST_30_DAYS: 30} {
		series, err := viewer.uptime.GetUptimeSeries(ctx, req(&apiv1.GetUptimeSeriesRequest{Id: c.GetId(), Period: period}))
		if err != nil || len(series.Msg.GetBuckets()) != buckets {
			t.Fatalf("series %s: %v %v", period, series, err)
		}
	}

	// Maintenance ends what is wrong now; the address is still requested.
	muted, err := member.uptime.SetUptimeMaintenance(ctx, req(&apiv1.SetUptimeMaintenanceRequest{Id: c.GetId(), Duration: durationpb.New(time.Hour)}))
	if err != nil || muted.Msg.GetCheck().GetMaintenanceUntil() == nil || muted.Msg.GetCheck().GetStatus() != apiv1.UptimeStatus_UPTIME_STATUS_PENDING ||
		muted.Msg.GetCheck().GetIssue() != nil {
		t.Fatalf("maintenance: %v %v", muted, err)
	}
	if c = run(c); c.GetLastResult().GetOutcome() != apiv1.UptimeOutcome_UPTIME_OUTCOME_MAINTENANCE {
		t.Fatalf("during maintenance: %v", c)
	}
	ended, err := member.uptime.SetUptimeMaintenance(ctx, req(&apiv1.SetUptimeMaintenanceRequest{Id: c.GetId()}))
	if err != nil || ended.Msg.GetCheck().GetMaintenanceUntil() != nil {
		t.Fatalf("maintenance ended: %v %v", ended, err)
	}

	paused := true
	upd, err := owner.uptime.UpdateUptimeCheck(ctx, req(&apiv1.UpdateUptimeCheckRequest{Id: c.GetId(), Name: &name, Paused: &paused}))
	if err != nil || !upd.Msg.GetCheck().GetPaused() || upd.Msg.GetCheck().GetName() != name || upd.Msg.GetCheck().GetNextCheckAt() != nil {
		t.Fatalf("paused: %v %v", upd, err)
	}
	if _, err := member.uptime.RunUptimeCheck(ctx, req(&apiv1.RunUptimeCheckRequest{Id: c.GetId()})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("a paused check runs: %v", err)
	}
	if _, err := owner.uptime.DeleteUptimeCheck(ctx, req(&apiv1.DeleteUptimeCheckRequest{Id: c.GetId()})); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.uptime.GetUptimeCheck(ctx, req(&apiv1.GetUptimeCheckRequest{Id: c.GetId()})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("deleted: %v", err)
	}
}
