package api_test

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	apiv1 "github.com/mcihad/kentos-izci/gen/izci/api/v1"
	"github.com/mcihad/kentos-izci/internal/ingest"
	"github.com/mcihad/kentos-izci/internal/store"
	"github.com/mcihad/kentos-izci/internal/trace"
	ingestv1 "github.com/mcihad/kentos-izci/sdk/go/proto/izci/ingest/v1"
)

func TestTraceService(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.client(map[string]string{"Izci-Org": "kentos"})
	if _, err := owner.auth.CompleteSetup(ctx, req(&apiv1.CompleteSetupRequest{SetupToken: testSetupToken, Name: "Owner", Email: "owner@example.com",
		Password: "uzun ve güçlü parola", OrganizationName: "KentOS", OrganizationSlug: "kentos", ProjectName: "Kalem"})); err != nil {
		t.Fatal(err)
	}
	viewer := joinAs(t, e, owner, "viewer@example.com", apiv1.Role_ROLE_VIEWER)
	now := time.Now()
	if _, err := e.db.EnsureAllPartitions(ctx, now.AddDate(0, 0, -1), now.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	var org *store.Organization
	var project *store.Project
	err := e.db.InSystem(ctx, func(tx pgx.Tx) error {
		var err error
		if org, err = store.GetOrganizationBySlug(ctx, tx, "kentos"); err != nil {
			return err
		}
		project, err = store.GetProjectBySlug(ctx, tx, org.ID, "kalem")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	svc := trace.NewService(e.db, slog.New(slog.DiscardHandler), trace.Options{SpansPerMinute: 1e6, LogsPerMinute: 1e6})
	svc.Start()
	caller := &ingest.Caller{Key: &store.ResolvedKey{Key: &store.APIKey{OrgID: org.ID, ProjectID: project.ID}, ProjectSettings: &apiv1.ProjectSettings{}}}
	id := func(n int) trace.ID { v, _ := trace.ParseID(fmt.Sprintf("%032x", n)); return v }
	span := func(n int) trace.SpanID { v, _ := trace.ParseSpanID(fmt.Sprintf("%016x", n)); return v }
	resource := func(environment, customer string) *trace.Resource {
		return &trace.Resource{Service: "kalem", Environment: environment, Release: "1.0", Customer: customer}
	}
	send := func(n int, name string, d time.Duration, failed bool, r *trace.Resource) {
		status := 200
		if failed {
			status = 500
		}
		svc.Accept(ctx, caller, []*trace.Span{
			{Resource: r, TraceID: id(n), ID: span(1), Name: name, Op: "http.server", Kind: trace.KindServer, Start: now, Duration: d, Segment: true, Failed: failed, HTTPStatus: status, FixedName: true},
			{Resource: r, TraceID: id(n), ID: span(2), ParentID: span(1), Name: "SELECT 1", Op: "db.query", Kind: trace.KindClient, Start: now.Add(time.Millisecond), Duration: d / 2,
				Attributes: map[string]any{"rows": int64(7), "db.system": "postgresql"}},
		}, []*trace.Log{{Resource: r, TraceID: id(n), SpanID: span(2), Time: now, Severity: trace.SeverityWarning, Logger: "orders", Body: "yavaş sorgu", Attributes: map[string]any{"order": "A-7"}}})
	}
	for n := 1; n <= 20; n++ {
		send(n, "GET /orders", time.Duration(n)*10*time.Millisecond, n > 18, resource("production", "sivas"))
	}
	send(30, "GET /slow_page", 4*time.Second, false, resource("test", "izmir"))
	if err := svc.Close(ctx); err != nil {
		t.Fatal(err)
	}

	t.Run("endpoints", func(t *testing.T) {
		list := func(r *apiv1.ListEndpointsRequest) *apiv1.ListEndpointsResponse {
			t.Helper()
			res, err := viewer.trace.ListEndpoints(ctx, req(r))
			if err != nil {
				t.Fatal(err)
			}
			return res.Msg
		}
		names := func(r *apiv1.ListEndpointsResponse) string {
			var out []string
			for _, x := range r.GetEndpoints() {
				out = append(out, x.GetName())
			}
			return strings.Join(out, ", ")
		}
		all := list(&apiv1.ListEndpointsRequest{})
		if names(all) != "GET /slow_page, GET /orders" || all.GetTotalCount() != 2 || all.GetSummary().GetCount() != 21 || all.GetSummary().GetFailed() != 2 ||
			strings.Join(all.GetEnvironments(), ",") != "production,test" || len(all.GetCustomers()) != 2 {
			t.Errorf("all: %v", all)
		}
		orders := all.GetEndpoints()[1]
		s := orders.GetStats()
		if s.GetCount() != 20 || s.GetFailed() != 2 || s.GetAverage().AsDuration() != 105*time.Millisecond || s.GetMax().AsDuration() != 200*time.Millisecond ||
			s.GetP50().AsDuration() < 85*time.Millisecond || s.GetP50().AsDuration() > 120*time.Millisecond || s.GetP95().AsDuration() < 160*time.Millisecond ||
			orders.GetProject().GetSlug() != "kalem" || orders.GetOp() != "http.server" {
			t.Errorf("orders: %v", orders)
		}
		for _, tc := range []struct {
			name string
			r    *apiv1.ListEndpointsRequest
			want string
		}{
			{"by count", &apiv1.ListEndpointsRequest{Sort: apiv1.EndpointSort_ENDPOINT_SORT_COUNT}, "GET /orders, GET /slow_page"},
			{"by p95", &apiv1.ListEndpointsRequest{Sort: apiv1.EndpointSort_ENDPOINT_SORT_P95}, "GET /slow_page, GET /orders"},
			{"by failures", &apiv1.ListEndpointsRequest{Sort: apiv1.EndpointSort_ENDPOINT_SORT_FAILURE_RATE}, "GET /orders, GET /slow_page"},
			{"by name", &apiv1.ListEndpointsRequest{Sort: apiv1.EndpointSort_ENDPOINT_SORT_NAME, Project: "kalem"}, "GET /orders, GET /slow_page"},
			{"environment", &apiv1.ListEndpointsRequest{Environment: "test", Period: apiv1.StatsPeriod_STATS_PERIOD_LAST_30_DAYS}, "GET /slow_page"},
			{"customer", &apiv1.ListEndpointsRequest{Customer: "sivas"}, "GET /orders"},
			{"unknown customer", &apiv1.ListEndpointsRequest{Customer: "yok"}, ""},
			{"text", &apiv1.ListEndpointsRequest{Query: "ORD"}, "GET /orders"},
			{"text is no pattern", &apiv1.ListEndpointsRequest{Query: "w_p"}, "GET /slow_page"},
			{"percent sign", &apiv1.ListEndpointsRequest{Query: "%"}, ""},
		} {
			if got := names(list(tc.r)); got != tc.want {
				t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
			}
		}
		first := list(&apiv1.ListEndpointsRequest{PageSize: 1})
		second := list(&apiv1.ListEndpointsRequest{PageSize: 1, PageToken: first.GetNextPageToken()})
		if names(first) != "GET /slow_page" || names(second) != "GET /orders" || second.GetNextPageToken() != "" {
			t.Errorf("pages: %q, %q", names(first), names(second))
		}
		for _, r := range []*apiv1.ListEndpointsRequest{{Period: apiv1.StatsPeriod_STATS_PERIOD_LAST_HOUR}, {PageToken: "-1"}, {PageSize: 101}} {
			if _, err := viewer.trace.ListEndpoints(ctx, req(r)); connect.CodeOf(err) != connect.CodeInvalidArgument {
				t.Errorf("%v: %v", r, err)
			}
		}
		if _, err := viewer.trace.ListEndpoints(ctx, req(&apiv1.ListEndpointsRequest{Project: "yok"})); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("unknown project: %v", err)
		}
	})

	t.Run("endpoint", func(t *testing.T) {
		all, err := viewer.trace.ListEndpoints(ctx, req(&apiv1.ListEndpointsRequest{Query: "orders"}))
		if err != nil {
			t.Fatal(err)
		}
		eid := all.Msg.GetEndpoints()[0].GetId()
		got, err := viewer.trace.GetEndpoint(ctx, req(&apiv1.GetEndpointRequest{Id: eid}))
		if err != nil {
			t.Fatal(err)
		}
		m := got.Msg
		var counted uint64
		for _, b := range m.GetBuckets() {
			counted += b.GetStats().GetCount()
		}
		if m.GetEndpoint().GetStats().GetCount() != 20 || len(m.GetBuckets()) != 24 || counted != 20 || m.GetInterval().AsDuration() != time.Hour ||
			len(m.GetCustomers()) != 1 || m.GetCustomers()[0].GetCustomer().GetKey() != "sivas" || m.GetCustomers()[0].GetStats().GetCount() != 20 ||
			m.GetSlowThreshold().AsDuration() != time.Second || strings.Join(m.GetEnvironments(), ",") != "production" {
			t.Errorf("endpoint: %v", m)
		}
		requests := func(r *apiv1.ListEndpointRequestsRequest) *apiv1.ListEndpointRequestsResponse {
			t.Helper()
			r.Id = eid
			res, err := viewer.trace.ListEndpointRequests(ctx, req(r))
			if err != nil {
				t.Fatal(err)
			}
			return res.Msg
		}
		slowest := requests(&apiv1.ListEndpointRequestsRequest{Selection: apiv1.RequestSelection_REQUEST_SELECTION_SLOWEST, PageSize: 2})
		if r := slowest.GetRequests(); len(r) != 2 || r[0].GetDuration().AsDuration() != 200*time.Millisecond || r[0].GetHttpStatus() != 500 ||
			r[0].GetTraceId() != id(20).String() || r[0].GetSpanId() != span(1).String() || !r[0].GetHasTrace() || slowest.GetNextPageToken() != "" {
			t.Errorf("slowest: %v", slowest)
		}
		if r := requests(&apiv1.ListEndpointRequestsRequest{Selection: apiv1.RequestSelection_REQUEST_SELECTION_FAILED}); len(r.GetRequests()) != 2 {
			t.Errorf("failed: %v", r)
		}
		seen := map[string]bool{}
		for token, pages := "", 0; pages == 0 || token != ""; pages++ {
			page := requests(&apiv1.ListEndpointRequestsRequest{PageSize: 7, PageToken: token, Customer: "sivas", Environment: "production"})
			for _, r := range page.GetRequests() {
				seen[r.GetId()] = true
			}
			token = page.GetNextPageToken()
		}
		if len(seen) != 20 {
			t.Errorf("%d requests over all pages, want 20", len(seen))
		}
		if _, err := viewer.trace.GetEndpoint(ctx, req(&apiv1.GetEndpointRequest{Id: uuid.NewString()})); connect.CodeOf(err) != connect.CodeNotFound {
			t.Errorf("unknown endpoint: %v", err)
		}
	})

	t.Run("trace", func(t *testing.T) {
		sendEvent(t, e, "kalem", "trace", func(ev *ingestv1.Event) {
			ev.Exceptions, ev.Message = nil, &ingestv1.Message{Formatted: "Sipariş bulunamadı"}
			ev.Contexts = &ingestv1.Contexts{Trace: &ingestv1.TraceContext{TraceId: id(20).String(), SpanId: span(2).String()}}
		})
		got, err := viewer.trace.GetTrace(ctx, req(&apiv1.GetTraceRequest{TraceId: id(20).String()}))
		if err != nil {
			t.Fatal(err)
		}
		m := got.Msg
		if len(m.GetSpans()) != 2 || len(m.GetSources()) != 1 || len(m.GetLogs()) != 1 || len(m.GetErrors()) != 1 || m.GetTruncated() {
			t.Fatalf("trace: %v", m)
		}
		root, query := m.GetSpans()[0], m.GetSpans()[1]
		if !root.GetEntry() || !root.GetFailed() || root.GetKind() != apiv1.SpanKind_SPAN_KIND_SERVER || root.GetDuration().AsDuration() != 200*time.Millisecond ||
			query.GetParentId() != root.GetId() || query.GetAttributes()["rows"] != "7" || query.GetAttributes()["db.system"] != "postgresql" {
			t.Errorf("steps: %v", m.GetSpans())
		}
		if src := m.GetSources()[0]; src.GetService() != "kalem" || src.GetCustomer().GetKey() != "sivas" || src.GetProject().GetSlug() != "kalem" {
			t.Errorf("source: %v", src)
		}
		if l := m.GetLogs()[0]; l.GetBody() != "yavaş sorgu" || l.GetLevel() != ingestv1.Level_LEVEL_WARNING || l.GetSpanId() != query.GetId() || l.GetAttributes()["order"] != "A-7" {
			t.Errorf("log: %v", l)
		}
		if x := m.GetErrors()[0]; x.GetTitle() != "Sipariş bulunamadı" || x.GetSpanId() != query.GetId() || !strings.HasPrefix(x.GetIssue().GetShortId(), "KALEM-") {
			t.Errorf("error: %v", x)
		}
		none, err := viewer.trace.GetTrace(ctx, req(&apiv1.GetTraceRequest{TraceId: strings.Repeat("ab", 16)}))
		if err != nil || len(none.Msg.GetSpans()) != 0 {
			t.Errorf("an unknown trace is empty: %v, %v", none, err)
		}
		if _, err := viewer.trace.GetTrace(ctx, req(&apiv1.GetTraceRequest{TraceId: strings.Repeat("x", 32)})); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("bad trace id: %v", err)
		}
	})

	t.Run("usage", func(t *testing.T) {
		got, err := owner.org.GetUsage(ctx, req(&apiv1.GetUsageRequest{}))
		if err != nil || got.Msg.GetSpans() != 42 || got.Msg.GetLogs() != 21 || got.Msg.GetSpansDropped() != 0 {
			t.Errorf("usage: %v, %v", got, err)
		}
	})

	// Last, since it deletes: the data of a customer goes with the customer.
	t.Run("delete a customer", func(t *testing.T) {
		svc := trace.NewService(e.db, slog.New(slog.DiscardHandler), trace.Options{SpansPerMinute: 1e6, LogsPerMinute: 1e6})
		svc.Start()
		step := func(n, s int, r *trace.Resource) *trace.Span {
			return &trace.Span{Resource: r, TraceID: id(n), ID: span(s), ParentID: span(2), Name: "GET /imza", Op: "http.server", Kind: trace.KindServer,
				Start: now, Duration: time.Millisecond, Segment: true, FixedName: true}
		}
		// The trace of the customer went through a service that does not
		// know the customer, and one that worked for another.
		svc.Accept(ctx, caller, []*trace.Span{step(30, 3, resource("test", "")), step(30, 4, resource("test", "sivas"))},
			[]*trace.Log{{Resource: resource("test", "izmir"), Time: now, Severity: trace.SeverityError, Body: "izi olmayan satır"}})
		if err := svc.Close(ctx); err != nil {
			t.Fatal(err)
		}
		subject := &apiv1.DataSubject{Customer: "izmir"}
		found, err := owner.privacy.FindSubjectData(ctx, req(&apiv1.FindSubjectDataRequest{Subject: subject}))
		if err != nil || found.Msg.GetRequests() != 1 {
			t.Fatalf("found %v %v", found, err)
		}
		inProject := &apiv1.DataSubject{Customer: "izmir", Project: "kalem"}
		del, err := owner.privacy.DeleteSubjectData(ctx, req(&apiv1.DeleteSubjectDataRequest{Subject: inProject}))
		if err != nil || !del.Msg.GetDone() || del.Msg.GetRequests() != 1 {
			t.Fatalf("deleted %v %v", del, err)
		}
		for _, table := range []string{"trace_requests", "trace_spans", "trace_spans_kept", "logs", "logs_recent", "trace_hourly"} {
			if n := countRows(t, e, `SELECT count(*) FROM `+table+` WHERE customer_key = 'izmir'`); n != 0 {
				t.Errorf("%s: %d rows of the customer left", table, n)
			}
		}
		trace30 := id(30)
		if n := countRows(t, e, `SELECT count(*) FROM trace_spans WHERE trace_id = $1`, trace30[:]); n != 1 {
			t.Errorf("%d rows of the trace left, want the other customer's", n)
		}
		if n := countRows(t, e, `SELECT count(*) FROM trace_requests WHERE customer_key = 'sivas'`); n != 21 {
			t.Errorf("%d requests of the other customer, want 21", n)
		}
	})
}
