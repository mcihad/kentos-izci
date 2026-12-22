package trace

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/hashicorp/golang-lru/v2/expirable"
	"github.com/jackc/pgx/v5"

	"github.com/mcihad/kentos-izci/internal/ingest"
	"github.com/mcihad/kentos-izci/internal/metrics"
	"github.com/mcihad/kentos-izci/internal/store"
)

const (
	writers = 2
	// batchJobs and batchBytes bound one transaction.
	batchJobs  = 200
	batchBytes = 8 << 20
	// linger waits for more data after the first request of a batch: traces
	// are not acknowledged after the write, so nobody waits for it.
	linger = 200 * time.Millisecond

	// maxEndpoints is how many names one project may have; further ones
	// count together under an empty name.
	maxEndpoints = 2000
)

// job is the rows of one request.
type job struct {
	org, project uuid.UUID
	receivedAt   time.Time
	spans        int
	pieces       []pieceRow
	requests     []requestRow
	logs         []logRow
	marks        []markRow
	bytes        int
}

func (j *job) empty() bool { return len(j.pieces) == 0 && len(j.logs) == 0 }

type pieceRow struct {
	trace    ID
	customer string
	spans    int
	body     string
}

type requestRow struct {
	span     *Span
	start    time.Time
	endpoint endpointKey
}

type logRow struct {
	*Log
	attributes string
}

type markRow struct {
	trace  ID
	reason int16
}

type endpointKey struct {
	project  uuid.UUID
	op, name string
}

// endpointCache remembers the ids of trace_endpoints rows and how many names
// a project has. An entry expires after an hour, which refreshes last_seen.
type endpointCache struct {
	ids    *expirable.LRU[endpointKey, uuid.UUID]
	counts *expirable.LRU[uuid.UUID, int]
}

func newEndpointCache() *endpointCache {
	return &endpointCache{ids: expirable.NewLRU[endpointKey, uuid.UUID](50_000, nil, time.Hour),
		counts: expirable.NewLRU[uuid.UUID, int](10_000, nil, time.Hour)}
}

// Start launches the writers.
func (s *Service) Start() {
	for range writers {
		s.wg.Add(1)
		go s.run()
	}
}

// Close stops accepting data, writes what is queued and waits for the
// writers (or ctx).
func (s *Service) Close(ctx context.Context) error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.queue)
	}
	s.mu.Unlock()
	done := make(chan struct{})
	go func() { s.wg.Wait(); close(done) }()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) run() {
	defer s.wg.Done()
	for first := range s.queue {
		batch, size := []*job{first}, first.bytes
		timer := time.NewTimer(linger)
	collect:
		for len(batch) < batchJobs && size < batchBytes {
			select {
			case j, ok := <-s.queue:
				if !ok {
					break collect
				}
				batch, size = append(batch, j), size+j.bytes
			case <-timer.C:
				break collect
			}
		}
		timer.Stop()
		s.flush(batch)
		s.queued.Add(-int64(size))
	}
}

// flush writes a batch. One that fails for good is retried request by
// request, so that one project (deleted a moment ago, say) cannot cost the
// others their data.
func (s *Service) flush(batch []*job) {
	start := time.Now()
	err := s.writeWithRetry(batch)
	if err != nil && len(batch) > 1 && !ingest.IsTransient(err) {
		for _, j := range batch {
			s.flush([]*job{j})
		}
		return
	}
	metrics.TraceBatchDuration.UpdateDuration(start)
	if err != nil {
		n := 0
		for _, j := range batch {
			n += j.spans + len(j.logs)
		}
		metrics.TraceDropped("failed", n)
		s.log.Error("store traces", slog.Int("requests", len(batch)), slog.Int("items", n), slog.Any("err", err))
		return
	}
	metrics.TraceBatches.Inc()
}

func (s *Service) writeWithRetry(batch []*job) error {
	var err error
	for attempt := range 4 {
		if attempt > 0 {
			time.Sleep(time.Duration(attempt*attempt) * 100 * time.Millisecond)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err = s.write(ctx, batch)
		cancel()
		if err == nil || !ingest.IsTransient(err) {
			return err
		}
	}
	return err
}

func (s *Service) write(ctx context.Context, batch []*job) error {
	var resolved map[endpointKey]uuid.UUID
	err := s.db.InSystem(ctx, func(tx pgx.Tx) error {
		var err error
		if resolved, err = s.resolveEndpoints(ctx, tx, batch); err != nil {
			return err
		}
		if err := store.InsertTraceSpans(ctx, tx, pieceRows(batch)); err != nil {
			return err
		}
		requests, hours := requestRows(batch, resolved)
		if err := store.InsertTraceRequests(ctx, tx, requests); err != nil {
			return err
		}
		if err := store.AddTraceHours(ctx, tx, hours); err != nil {
			return err
		}
		recent, kept := logRows(batch)
		if err := store.InsertLogs(ctx, tx, store.LogsRecent, recent); err != nil {
			return err
		}
		if err := store.InsertLogs(ctx, tx, store.LogsKept, kept); err != nil {
			return err
		}
		if err := store.MarkTraces(ctx, tx, markRows(batch)); err != nil {
			return err
		}
		for _, u := range usageOf(batch) {
			if err := store.AddTraceUsage(ctx, tx, u); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Only ids that were committed may be remembered.
	for k, id := range resolved {
		s.endpoints.ids.Add(k, id)
	}
	return nil
}

// resolveEndpoints finds or creates the endpoints of a batch.
func (s *Service) resolveEndpoints(ctx context.Context, tx pgx.Tx, batch []*job) (map[endpointKey]uuid.UUID, error) {
	out := map[endpointKey]uuid.UUID{}
	missing := map[uuid.UUID][]store.TraceEndpoint{}
	var projects []uuid.UUID
	for _, j := range batch {
		for _, r := range j.requests {
			if _, ok := out[r.endpoint]; ok {
				continue
			}
			if id, ok := s.endpoints.ids.Get(r.endpoint); ok {
				out[r.endpoint] = id
				continue
			}
			out[r.endpoint] = uuid.Nil
			if _, ok := missing[j.project]; !ok {
				projects = append(projects, j.project)
			}
			missing[j.project] = append(missing[j.project], store.TraceEndpoint{OrgID: j.org, ProjectID: j.project, Op: r.endpoint.op, Name: r.endpoint.name})
		}
	}
	// A fixed order keeps the writers from locking rows crosswise.
	slices.SortFunc(projects, func(a, b uuid.UUID) int { return cmp.Compare(a.String(), b.String()) })
	for _, p := range projects {
		count, ok := s.endpoints.counts.Get(p)
		if !ok {
			var err error
			if count, err = store.CountTraceEndpoints(ctx, tx, p); err != nil {
				return nil, err
			}
		}
		list := missing[p]
		full := count >= maxEndpoints
		wanted := list
		if full {
			// Known names keep their entry, new ones share one per kind.
			known, err := store.FindTraceEndpoints(ctx, tx, p, list)
			if err != nil {
				return nil, err
			}
			wanted = nil
			for _, e := range list {
				if !known[[2]string{e.Op, e.Name}] {
					e.Name = ""
				}
				wanted = append(wanted, e)
			}
		}
		ids, created, err := store.UpsertTraceEndpoints(ctx, tx, wanted)
		if err != nil {
			return nil, err
		}
		s.endpoints.counts.Add(p, count+created)
		for i, e := range list {
			out[endpointKey{p, e.Op, e.Name}] = ids[[2]string{wanted[i].Op, wanted[i].Name}]
		}
	}
	return out, nil
}

func pieceRows(batch []*job) []store.TraceSpans {
	var out []store.TraceSpans
	for _, j := range batch {
		for _, p := range j.pieces {
			out = append(out, store.TraceSpans{ID: uuid.Must(uuid.NewV7()), ReceivedAt: j.receivedAt, OrgID: j.org, ProjectID: j.project,
				TraceID: p.trace[:], CustomerKey: p.customer, SpanCount: p.spans, Spans: p.body})
		}
	}
	return out
}

type hourKey struct {
	endpoint              uuid.UUID
	hour                  time.Time
	environment, customer string
}

func requestRows(batch []*job, endpoints map[endpointKey]uuid.UUID) ([]store.TraceRequest, []store.TraceHour) {
	var out []store.TraceRequest
	hours := map[hourKey]*store.TraceHour{}
	for _, j := range batch {
		for _, r := range j.requests {
			sp, res := r.span, r.span.Resource
			endpoint := endpoints[r.endpoint]
			out = append(out, store.TraceRequest{ID: uuid.Must(uuid.NewV7()), ReceivedAt: j.receivedAt, OrgID: j.org, ProjectID: j.project,
				EndpointID: endpoint, TraceID: sp.TraceID[:], SpanID: sp.ID[:], StartedAt: r.start, Duration: sp.Duration,
				Failed: sp.Failed, HTTPStatus: sp.HTTPStatus, Environment: res.Environment, Release: res.Release,
				CustomerKey: res.Customer, TenantKey: res.Tenant, ServerName: res.ServerName})
			// The row without a customer counts everything, so that the
			// common question needs few rows.
			customers := []string{""}
			if res.Customer != "" {
				customers = append(customers, res.Customer)
			}
			for _, customer := range customers {
				k := hourKey{endpoint, j.receivedAt.Truncate(time.Hour), res.Environment, customer}
				h := hours[k]
				if h == nil {
					h = &store.TraceHour{EndpointID: endpoint, Hour: k.hour, Environment: k.environment, CustomerKey: k.customer,
						OrgID: j.org, ProjectID: j.project, Buckets: make([]int32, Buckets)}
					hours[k] = h
				}
				h.Count++
				if sp.Failed {
					h.Failed++
				}
				h.DurationSum += sp.Duration
				h.DurationMax = max(h.DurationMax, sp.Duration)
				h.Buckets[BucketOf(sp.Duration)]++
			}
		}
	}
	list := make([]store.TraceHour, 0, len(hours))
	for _, h := range hours {
		list = append(list, *h)
	}
	slices.SortFunc(list, func(a, b store.TraceHour) int {
		return cmp.Or(cmp.Compare(a.EndpointID.String(), b.EndpointID.String()), a.Hour.Compare(b.Hour),
			cmp.Compare(a.Environment, b.Environment), cmp.Compare(a.CustomerKey, b.CustomerKey))
	})
	return out, list
}

func logRows(batch []*job) (recent, kept []store.LogLine) {
	for _, j := range batch {
		for _, l := range j.logs {
			row := store.LogLine{ID: uuid.Must(uuid.NewV7()), ReceivedAt: j.receivedAt, OrgID: j.org, ProjectID: j.project,
				LoggedAt: l.Time, Severity: int16(l.Severity), Logger: l.Logger, Body: l.Body, Environment: l.Resource.Environment,
				Release: l.Resource.Release, CustomerKey: l.Resource.Customer, ServerName: l.Resource.ServerName, Attributes: l.attributes}
			if !l.TraceID.IsZero() {
				row.TraceID = l.TraceID[:]
			}
			if !l.SpanID.IsZero() {
				row.SpanID = l.SpanID[:]
			}
			if l.Severity >= SeverityWarning {
				kept = append(kept, row)
			} else {
				recent = append(recent, row)
			}
		}
	}
	return recent, kept
}

func markRows(batch []*job) []store.TraceMark {
	var out []store.TraceMark
	for _, j := range batch {
		for _, m := range j.marks {
			out = append(out, store.TraceMark{OrgID: j.org, TraceID: m.trace[:], Reason: m.reason})
		}
	}
	return out
}

func usageOf(batch []*job) []store.TraceUsage {
	byOrg := map[uuid.UUID]*store.TraceUsage{}
	var order []uuid.UUID
	for _, j := range batch {
		u := byOrg[j.org]
		if u == nil {
			u = &store.TraceUsage{OrgID: j.org, Day: j.receivedAt}
			byOrg[j.org] = u
			order = append(order, j.org)
		}
		u.Spans += int64(j.spans)
		u.Logs += int64(len(j.logs))
	}
	slices.SortFunc(order, func(a, b uuid.UUID) int { return cmp.Compare(a.String(), b.String()) })
	out := make([]store.TraceUsage, len(order))
	for i, id := range order {
		out[i] = *byOrg[id]
	}
	return out
}
