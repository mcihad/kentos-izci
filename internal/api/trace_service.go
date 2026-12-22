package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	apiv1 "github.com/mcihad/kentos-izci/gen/izci/api/v1"
	"github.com/mcihad/kentos-izci/gen/izci/api/v1/apiv1connect"
	"github.com/mcihad/kentos-izci/internal/auth"
	"github.com/mcihad/kentos-izci/internal/store"
	"github.com/mcihad/kentos-izci/internal/trace"
	ingestv1 "github.com/mcihad/kentos-izci/sdk/go/proto/izci/ingest/v1"
)

// TraceServer implements izci.api.v1.TraceService.
type TraceServer struct {
	*base
	apiv1connect.UnimplementedTraceServiceHandler
}

var _ apiv1connect.TraceServiceHandler = (*TraceServer)(nil)

const (
	// Bounds of a GetTrace response.
	maxTraceSpans  = 2000
	maxTraceRows   = 1000
	maxTraceLogs   = 500
	maxTraceErrors = 100
	// maxEndpointCustomers is how many customers an endpoint lists.
	maxEndpointCustomers = 20
	maxTraceCustomers    = 500
)

// GetTrace implements TraceService.GetTrace.
func (s *TraceServer) GetTrace(ctx context.Context, req *connect.Request[apiv1.GetTraceRequest]) (*connect.Response[apiv1.GetTraceResponse], error) {
	id, ok := trace.ParseID(strings.ReplaceAll(req.Msg.GetTraceId(), "-", ""))
	if !ok {
		return nil, fieldError("trace_id", "must be 32 hexadecimal characters")
	}
	var out apiv1.GetTraceResponse
	err := s.inOrg(ctx, func(tx pgx.Tx, t *auth.Tenant) error {
		projects, err := projectRefs(ctx, tx, t.OrgID())
		if err != nil {
			return err
		}
		now := time.Now()
		in, kept, err := store.FindTraceRange(ctx, tx, t.OrgID(), id[:], s.cfg.Trace.Days, now)
		if err != nil {
			return err
		}
		rows, err := store.ListTraceSpans(ctx, tx, t.OrgID(), id[:], in, maxTraceRows+1)
		if err != nil {
			return err
		}
		if err := addSpans(&out, rows, projects); err != nil {
			return err
		}
		if err := nameCustomers(ctx, tx, t.OrgID(), out.Sources); err != nil {
			return err
		}
		if !kept && len(rows) == 0 {
			// The steps are gone or never came, but log lines from
			// warning up stay longer than those of ordinary requests.
			in.From = now.AddDate(0, 0, -max(s.cfg.Trace.LogDays, s.cfg.Trace.Days)-1)
		}
		logs, err := store.ListTraceLogs(ctx, tx, t.OrgID(), id[:], in, maxTraceLogs+1)
		if err != nil {
			return err
		}
		if len(logs) > maxTraceLogs {
			logs, out.Truncated = logs[:maxTraceLogs], true
		}
		for _, l := range logs {
			var attrs map[string]any
			_ = json.Unmarshal([]byte(l.Attributes), &attrs)
			rec := &apiv1.LogRecord{Id: l.ID.String(), Time: ts(l.LoggedAt), Level: levelOf(int(l.Severity)), Body: l.Body, Logger: l.Logger,
				Project: projects[l.ProjectID], Attributes: textAttributes(attrs)}
			var span trace.SpanID
			copy(span[:], l.SpanID)
			rec.SpanId = span.String()
			out.Logs = append(out.Logs, rec)
		}
		events, err := store.ListTraceEvents(ctx, tx, t.OrgID(), id[:], in, maxTraceErrors)
		if err != nil {
			return err
		}
		for i := range events {
			e := &events[i]
			out.Errors = append(out.Errors, &apiv1.TraceError{EventId: e.ID.String(), Issue: issueRef(&e.IssueID, e.ProjectSlug, e.IssueSeq),
				SpanId: strings.ToLower(e.SpanID), OccurredAt: ts(e.OccurredAt), Level: ingestv1.Level(e.Level), Title: e.Title, Project: projects[e.ProjectID]})
		}
		return nil
	})
	if err != nil {
		return nil, internal(ctx, s.log, "get trace", err)
	}
	return connect.NewResponse(&out), nil
}

// addSpans unpacks stored rows. A span that was sent twice appears once.
func addSpans(out *apiv1.GetTraceResponse, rows []store.TraceSpans, projects map[uuid.UUID]*apiv1.ProjectRef) error {
	if len(rows) > maxTraceRows {
		rows, out.Truncated = rows[:maxTraceRows], true
	}
	seen := map[string]bool{}
	sources := map[string]uint32{}
	for _, row := range rows {
		piece, err := trace.DecodePiece([]byte(row.Spans))
		if err != nil {
			return err
		}
		r := piece.Resource
		src := &apiv1.TraceSource{Project: projects[row.ProjectID], Service: r.Service, Environment: r.Environment, Release: r.Release,
			ServerName: r.ServerName, Sdk: r.SDK, Tenant: r.Tenant, Attributes: textAttributes(r.Attributes)}
		if r.Customer != "" {
			src.Customer = &apiv1.CustomerRef{Key: r.Customer}
		}
		key, err := json.Marshal([]any{row.ProjectID, r})
		if err != nil {
			return err
		}
		index, ok := sources[string(key)]
		if !ok {
			index = uint32(len(out.Sources))
			sources[string(key)] = index
			out.Sources = append(out.Sources, src)
		}
		for i := range piece.Spans {
			sp := &piece.Spans[i]
			if seen[sp.ID] {
				continue
			}
			if len(out.Spans) >= maxTraceSpans {
				out.Truncated = true
				break
			}
			seen[sp.ID] = true
			out.Spans = append(out.Spans, toSpan(sp, index))
		}
	}
	slices.SortStableFunc(out.Spans, func(a, b *apiv1.Span) int {
		return cmp.Or(a.StartedAt.AsTime().Compare(b.StartedAt.AsTime()), cmp.Compare(b.Duration.AsDuration(), a.Duration.AsDuration()))
	})
	return nil
}

func toSpan(sp *trace.PieceSpan, source uint32) *apiv1.Span {
	out := &apiv1.Span{Id: sp.ID, ParentId: sp.ParentID, Name: sp.Name, Op: sp.Op, Kind: apiv1.SpanKind(sp.Kind), Status: apiv1.SpanStatus(sp.Status),
		StatusMessage: sp.Message, StartedAt: timestamppb.New(sp.StartTime()), Duration: microseconds(sp.Duration), Entry: sp.Segment, Failed: sp.Failed,
		Source: source, Attributes: textAttributes(sp.Attributes)}
	for _, e := range sp.Events {
		out.Events = append(out.Events, &apiv1.SpanEvent{Name: e.Name, Time: timestamppb.New(time.UnixMicro(e.Time)), Attributes: textAttributes(e.Attributes)})
	}
	for _, l := range sp.Links {
		out.Links = append(out.Links, &apiv1.SpanLink{TraceId: l.TraceID, SpanId: l.SpanID})
	}
	return out
}

func microseconds(us int64) *durationpb.Duration {
	return durationpb.New(time.Duration(us) * time.Microsecond)
}

func textAttributes(in map[string]any) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		switch x := v.(type) {
		case string:
			out[k] = x
		case float64:
			out[k] = strconv.FormatFloat(x, 'f', -1, 64)
		default:
			b, _ := json.Marshal(v)
			out[k] = string(b)
		}
	}
	return out
}

func levelOf(severity int) ingestv1.Level {
	switch {
	case severity >= trace.SeverityFatal:
		return ingestv1.Level_LEVEL_FATAL
	case severity >= trace.SeverityError:
		return ingestv1.Level_LEVEL_ERROR
	case severity >= trace.SeverityWarning:
		return ingestv1.Level_LEVEL_WARNING
	case severity >= trace.SeverityInfo:
		return ingestv1.Level_LEVEL_INFO
	}
	return ingestv1.Level_LEVEL_DEBUG
}

// nameCustomers fills the display names izci knows of the customers.
func nameCustomers(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, sources []*apiv1.TraceSource) error {
	var keys []string
	for _, s := range sources {
		if s.Customer != nil {
			keys = append(keys, s.Customer.Key)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT key, name FROM customers WHERE org_id = $1 AND key = ANY($2)`, orgID, keys)
	if err != nil {
		return err
	}
	names := map[string]string{}
	var key, name string
	if _, err := pgx.ForEachRow(rows, []any{&key, &name}, func() error { names[key] = name; return nil }); err != nil {
		return err
	}
	for _, s := range sources {
		if s.Customer != nil {
			s.Customer.Name = names[s.Customer.Key]
		}
	}
	return nil
}

func endpointStats(s *store.EndpointSums) *apiv1.EndpointStats {
	out := &apiv1.EndpointStats{Count: uint64(s.Count), Failed: uint64(s.Failed), Total: durationpb.New(s.DurationSum), Max: durationpb.New(s.DurationMax),
		P50: durationpb.New(trace.Quantile(s.Buckets, .5, s.DurationMax)), P95: durationpb.New(trace.Quantile(s.Buckets, .95, s.DurationMax)), Average: new(durationpb.Duration)}
	if s.Count > 0 {
		out.Average = durationpb.New(s.DurationSum / time.Duration(s.Count))
	}
	return out
}

// endpointWindow is the period of the endpoint numbers, which are kept per
// hour.
func endpointWindow(p apiv1.StatsPeriod, loc *time.Location) (window, error) {
	w := periodWindow(p, time.Now(), loc)
	if w.minutes {
		return w, fieldError("period", "the last hour is not supported")
	}
	return w, nil
}

func (s *TraceServer) endpointProject(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, slug string) (*uuid.UUID, error) {
	if slug == "" {
		return nil, nil
	}
	p, err := store.GetProjectBySlug(ctx, tx, orgID, strings.ToLower(slug))
	if errors.Is(err, store.ErrNotFound) {
		return nil, errNotFound("project")
	}
	if err != nil {
		return nil, err
	}
	return &p.ID, nil
}

// ListEndpoints implements TraceService.ListEndpoints.
func (s *TraceServer) ListEndpoints(ctx context.Context, req *connect.Request[apiv1.ListEndpointsRequest]) (*connect.Response[apiv1.ListEndpointsResponse], error) {
	r := req.Msg
	limit, offset := pageSize(r.GetPageSize()), 0
	if tok := r.GetPageToken(); tok != "" {
		n, err := strconv.Atoi(tok)
		if err != nil || n < 0 {
			return nil, fieldError("page_token", "is invalid")
		}
		offset = n
	}
	var out apiv1.ListEndpointsResponse
	err := s.inOrg(ctx, func(tx pgx.Tx, t *auth.Tenant) error {
		w, err := endpointWindow(r.GetPeriod(), orgLocation(t.Org))
		if err != nil {
			return err
		}
		f := store.EndpointFilter{OrgID: t.OrgID(), Environment: r.GetEnvironment(), Customer: r.GetCustomer(), Since: w.start}
		if f.ProjectID, err = s.endpointProject(ctx, tx, t.OrgID(), r.GetProject()); err != nil {
			return err
		}
		projects, err := projectRefs(ctx, tx, t.OrgID())
		if err != nil {
			return err
		}
		rows, err := store.ListEndpointSums(ctx, tx, f, strings.TrimSpace(r.GetQuery()), trace.Buckets)
		if err != nil {
			return err
		}
		// Endpoints of a project that is being deleted have no project.
		rows = slices.DeleteFunc(rows, func(e *store.EndpointRow) bool { return projects[e.ProjectID] == nil })
		var all store.EndpointSums
		for _, e := range rows {
			all.Add(&e.EndpointSums)
		}
		sortEndpoints(rows, r.GetSort())
		out.Summary, out.TotalCount = endpointStats(&all), uint32(len(rows))
		rows = rows[min(offset, len(rows)):]
		if len(rows) > limit {
			out.NextPageToken, rows = strconv.Itoa(offset+limit), rows[:limit]
		}
		for _, e := range rows {
			out.Endpoints = append(out.Endpoints, &apiv1.TraceEndpoint{Id: e.ID.String(), Project: projects[e.ProjectID], Op: e.Op, Name: e.Name, Stats: endpointStats(&e.EndpointSums)})
		}
		if out.Environments, err = store.ListTraceEnvironments(ctx, tx, f); err != nil {
			return err
		}
		customers, err := store.ListTraceCustomers(ctx, tx, f, maxTraceCustomers)
		for _, c := range customers {
			out.Customers = append(out.Customers, &apiv1.CustomerRef{Key: c[0], Name: c[1]})
		}
		return err
	})
	if err != nil {
		return nil, internal(ctx, s.log, "list endpoints", err)
	}
	return connect.NewResponse(&out), nil
}

func sortEndpoints(rows []*store.EndpointRow, by apiv1.EndpointSort) {
	key := func(e *store.EndpointRow) float64 { return float64(e.DurationSum) }
	switch by {
	case apiv1.EndpointSort_ENDPOINT_SORT_COUNT:
		key = func(e *store.EndpointRow) float64 { return float64(e.Count) }
	case apiv1.EndpointSort_ENDPOINT_SORT_P95:
		p95 := make(map[uuid.UUID]float64, len(rows))
		for _, e := range rows {
			p95[e.ID] = float64(trace.Quantile(e.Buckets, .95, e.DurationMax))
		}
		key = func(e *store.EndpointRow) float64 { return p95[e.ID] }
	case apiv1.EndpointSort_ENDPOINT_SORT_FAILURE_RATE:
		key = func(e *store.EndpointRow) float64 { return float64(e.Failed) / float64(max(e.Count, 1)) }
	case apiv1.EndpointSort_ENDPOINT_SORT_NAME:
		key = func(*store.EndpointRow) float64 { return 0 }
	}
	slices.SortFunc(rows, func(a, b *store.EndpointRow) int {
		return cmp.Or(cmp.Compare(key(b), key(a)), cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID.String(), b.ID.String()))
	})
}

// GetEndpoint implements TraceService.GetEndpoint.
func (s *TraceServer) GetEndpoint(ctx context.Context, req *connect.Request[apiv1.GetEndpointRequest]) (*connect.Response[apiv1.GetEndpointResponse], error) {
	r := req.Msg
	id, err := uuid.Parse(r.GetId())
	if err != nil {
		return nil, fieldError("id", "must be a UUID")
	}
	var out apiv1.GetEndpointResponse
	err = s.inOrg(ctx, func(tx pgx.Tx, t *auth.Tenant) error {
		w, err := endpointWindow(r.GetPeriod(), orgLocation(t.Org))
		if err != nil {
			return err
		}
		e, p, err := loadEndpoint(ctx, tx, t.OrgID(), id)
		if err != nil {
			return err
		}
		f := store.EndpointFilter{OrgID: t.OrgID(), EndpointID: &id, Environment: r.GetEnvironment(), Customer: r.GetCustomer(), Since: w.start}
		hours, err := store.ListEndpointHours(ctx, tx, f, trace.Buckets)
		if err != nil {
			return err
		}
		var all store.EndpointSums
		buckets := make([]store.EndpointSums, w.buckets)
		for _, h := range hours {
			all.Add(&h.EndpointSums)
			if i := w.bucketIndex(h.Hour); i >= 0 {
				buckets[i].Add(&h.EndpointSums)
			}
		}
		for i := range buckets {
			out.Buckets = append(out.Buckets, &apiv1.EndpointBucket{Start: ts(w.start.Add(w.interval * time.Duration(i))), Stats: endpointStats(&buckets[i])})
		}
		out.Interval = durationpb.New(w.interval)
		out.Endpoint = &apiv1.TraceEndpoint{Id: e.ID.String(), Op: e.Op, Name: e.Name, Stats: endpointStats(&all),
			Project: &apiv1.ProjectRef{Id: p.ID.String(), Slug: p.Slug, Name: p.Name, Platform: p.Platform}}
		out.SlowThreshold = durationpb.New(trace.SlowThreshold(p.Settings.GetTraces()))
		customers, err := store.ListEndpointCustomers(ctx, tx, f, trace.Buckets, maxEndpointCustomers)
		if err != nil {
			return err
		}
		for _, c := range customers {
			out.Customers = append(out.Customers, &apiv1.EndpointCustomer{Customer: &apiv1.CustomerRef{Key: c.Key, Name: c.Name}, Stats: endpointStats(&c.EndpointSums)})
		}
		out.Environments, err = store.ListTraceEnvironments(ctx, tx, f)
		return err
	})
	if err != nil {
		return nil, internal(ctx, s.log, "get endpoint", err)
	}
	return connect.NewResponse(&out), nil
}

func loadEndpoint(ctx context.Context, tx pgx.Tx, orgID, id uuid.UUID) (*store.TraceEndpoint, *store.Project, error) {
	e, err := store.GetTraceEndpoint(ctx, tx, orgID, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, errNotFound("endpoint")
	}
	if err != nil {
		return nil, nil, err
	}
	p, err := store.GetProject(ctx, tx, e.ProjectID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil, errNotFound("endpoint")
	}
	return e, p, err
}

// ListEndpointRequests implements TraceService.ListEndpointRequests.
func (s *TraceServer) ListEndpointRequests(ctx context.Context, req *connect.Request[apiv1.ListEndpointRequestsRequest]) (*connect.Response[apiv1.ListEndpointRequestsResponse], error) {
	r := req.Msg
	id, err := uuid.Parse(r.GetId())
	if err != nil {
		return nil, fieldError("id", "must be a UUID")
	}
	limit := pageSize(r.GetPageSize())
	f := store.RequestFilter{EndpointID: id, Environment: r.GetEnvironment(), Customer: r.GetCustomer(), Limit: limit + 1,
		FailedOnly: r.GetSelection() == apiv1.RequestSelection_REQUEST_SELECTION_FAILED, Slowest: r.GetSelection() == apiv1.RequestSelection_REQUEST_SELECTION_SLOWEST}
	if before, beforeID, ok := decodeCursor(r.GetPageToken()); ok {
		f.Before, f.BeforeID = &before, beforeID
	}
	var out apiv1.ListEndpointRequestsResponse
	err = s.inOrg(ctx, func(tx pgx.Tx, t *auth.Tenant) error {
		f.OrgID, f.Since = t.OrgID(), periodWindow(r.GetPeriod(), time.Now(), orgLocation(t.Org)).start
		if _, _, err := loadEndpoint(ctx, tx, t.OrgID(), id); err != nil {
			return err
		}
		rows, err := store.ListTraceRequests(ctx, tx, f)
		if err != nil {
			return err
		}
		if len(rows) > limit {
			if last := rows[limit-1]; !f.Slowest {
				out.NextPageToken = encodeCursor(last.ReceivedAt, last.ID)
			}
			rows = rows[:limit]
		}
		for _, q := range rows {
			var traceID trace.ID
			var spanID trace.SpanID
			copy(traceID[:], q.TraceID)
			copy(spanID[:], q.SpanID)
			row := &apiv1.EndpointRequest{Id: q.ID.String(), TraceId: traceID.String(), SpanId: spanID.String(), StartedAt: ts(q.StartedAt),
				Duration: durationpb.New(q.Duration), Failed: q.Failed, HttpStatus: uint32(q.HTTPStatus), Environment: q.Environment, Release: q.Release,
				ServerName: q.ServerName, HasTrace: q.HasTrace}
			if q.CustomerKey != "" {
				row.Customer = &apiv1.CustomerRef{Key: q.CustomerKey, Name: q.CustomerName}
			}
			out.Requests = append(out.Requests, row)
		}
		return nil
	})
	if err != nil {
		return nil, internal(ctx, s.log, "list endpoint requests", err)
	}
	return connect.NewResponse(&out), nil
}
