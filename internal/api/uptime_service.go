package api

import (
	"cmp"
	"context"
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/durationpb"

	apiv1 "github.com/mcihad/kentos-izci/gen/izci/api/v1"
	"github.com/mcihad/kentos-izci/gen/izci/api/v1/apiv1connect"
	"github.com/mcihad/kentos-izci/internal/auth"
	"github.com/mcihad/kentos-izci/internal/ingest"
	"github.com/mcihad/kentos-izci/internal/monitor"
	"github.com/mcihad/kentos-izci/internal/netguard"
	"github.com/mcihad/kentos-izci/internal/store"
	"github.com/mcihad/kentos-izci/internal/uptime"
)

// UptimeServer implements izci.api.v1.UptimeService.
type UptimeServer struct {
	*base
	apiv1connect.UnimplementedUptimeServiceHandler
}

var _ apiv1connect.UptimeServiceHandler = (*UptimeServer)(nil)

const (
	// maxUptimeChecks an organization may have.
	maxUptimeChecks = 500
	// uptimeWindow is the time the availability of a check covers.
	uptimeWindow = 30 * 24 * time.Hour
)

// ListUptimeChecks implements UptimeService.ListUptimeChecks.
func (s *UptimeServer) ListUptimeChecks(ctx context.Context, req *connect.Request[apiv1.ListUptimeChecksRequest]) (*connect.Response[apiv1.ListUptimeChecksResponse], error) {
	var out apiv1.ListUptimeChecksResponse
	err := s.inOrg(ctx, func(tx pgx.Tx, t *auth.Tenant) error {
		f := store.UptimeFilter{OrgID: t.OrgID(), Query: strings.TrimSpace(req.Msg.GetQuery())}
		if slug := req.Msg.GetProject(); slug != "" {
			p, err := store.GetProjectBySlug(ctx, tx, t.OrgID(), strings.ToLower(slug))
			if errors.Is(err, store.ErrNotFound) {
				return errNotFound("project")
			}
			if err != nil {
				return err
			}
			f.ProjectID = &p.ID
		}
		checks, err := store.ListUptimeChecks(ctx, tx, f)
		if err != nil {
			return err
		}
		out.Checks, err = toUptimeChecks(ctx, tx, t, checks)
		return err
	})
	if err != nil {
		return nil, internal(ctx, s.log, "list uptime checks", err)
	}
	return connect.NewResponse(&out), nil
}

// GetUptimeCheck implements UptimeService.GetUptimeCheck.
func (s *UptimeServer) GetUptimeCheck(ctx context.Context, req *connect.Request[apiv1.GetUptimeCheckRequest]) (*connect.Response[apiv1.GetUptimeCheckResponse], error) {
	id, err := uuid.Parse(req.Msg.GetId())
	if err != nil {
		return nil, fieldError("id", "must be a UUID")
	}
	var out apiv1.GetUptimeCheckResponse
	err = s.inOrg(ctx, func(tx pgx.Tx, t *auth.Tenant) error {
		var err error
		out.Check, err = loadUptimeCheck(ctx, tx, t, id)
		return err
	})
	if err != nil {
		return nil, internal(ctx, s.log, "get uptime check", err)
	}
	return connect.NewResponse(&out), nil
}

// CreateUptimeCheck implements UptimeService.CreateUptimeCheck.
func (s *UptimeServer) CreateUptimeCheck(ctx context.Context, req *connect.Request[apiv1.CreateUptimeCheckRequest]) (*connect.Response[apiv1.CreateUptimeCheckResponse], error) {
	r := req.Msg
	c := &store.UptimeCheck{Name: r.GetName(), URL: r.GetUrl(), Method: uptimeMethod(r.GetMethod()), ExpectedStatus: r.GetExpectedStatus(),
		ExpectedText: r.GetExpectedText(), Environment: r.GetEnvironment(), IntervalSeconds: int(cmp.Or(r.GetIntervalSeconds(), 60)),
		TimeoutSeconds: int(cmp.Or(r.GetTimeoutSeconds(), 10)), FailureThreshold: int(cmp.Or(r.GetFailureThreshold(), 3)), NextCheckAt: time.Now()}
	if err := s.normalize(c); err != nil {
		return nil, err
	}
	var out apiv1.CreateUptimeCheckResponse
	err := s.inOrg(ctx, func(tx pgx.Tx, t *auth.Tenant) error {
		p, err := store.GetProjectBySlug(ctx, tx, t.OrgID(), strings.ToLower(r.GetProject()))
		if errors.Is(err, store.ErrNotFound) {
			return errNotFound("project")
		}
		if err != nil {
			return err
		}
		n, err := store.CountUptimeChecks(ctx, tx, t.OrgID())
		if err != nil {
			return err
		}
		if n >= maxUptimeChecks {
			return apiError(connect.CodeResourceExhausted, apiv1.ErrorReason_ERROR_REASON_LIMIT_REACHED,
				"the organization has as many uptime checks as it may have", "limit", strconv.Itoa(maxUptimeChecks))
		}
		c.OrgID, c.ProjectID = t.OrgID(), p.ID
		if p := auth.PrincipalFrom(ctx); p != nil && p.User != nil {
			c.CreatedBy = &p.User.ID
		}
		if err := store.InsertUptimeCheck(ctx, tx, c); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, "uptime.create", "uptime_check", c.ID.String(), c.Name, nil); err != nil {
			return err
		}
		out.Check, err = loadUptimeCheck(ctx, tx, t, c.ID)
		return err
	})
	if err != nil {
		return nil, internal(ctx, s.log, "create uptime check", err)
	}
	return connect.NewResponse(&out), nil
}

// UpdateUptimeCheck implements UptimeService.UpdateUptimeCheck.
func (s *UptimeServer) UpdateUptimeCheck(ctx context.Context, req *connect.Request[apiv1.UpdateUptimeCheckRequest]) (*connect.Response[apiv1.UpdateUptimeCheckResponse], error) {
	r := req.Msg
	id, err := uuid.Parse(r.GetId())
	if err != nil {
		return nil, fieldError("id", "must be a UUID")
	}
	var out apiv1.UpdateUptimeCheckResponse
	err = s.inOrg(ctx, func(tx pgx.Tx, t *auth.Tenant) error {
		c, err := lockUptimeCheck(ctx, tx, t, id)
		if err != nil {
			return err
		}
		before := *c
		if r.Name != nil {
			c.Name = r.GetName()
		}
		if r.Url != nil {
			c.URL = r.GetUrl()
		}
		if r.Method != nil {
			c.Method = uptimeMethod(r.GetMethod())
		}
		if r.ExpectedStatus != nil {
			c.ExpectedStatus = r.GetExpectedStatus()
		}
		if r.ExpectedText != nil {
			c.ExpectedText = r.GetExpectedText()
		}
		if r.Environment != nil {
			c.Environment = r.GetEnvironment()
		}
		if r.IntervalSeconds != nil {
			c.IntervalSeconds = int(r.GetIntervalSeconds())
		}
		if r.TimeoutSeconds != nil {
			c.TimeoutSeconds = int(r.GetTimeoutSeconds())
		}
		if r.FailureThreshold != nil {
			c.FailureThreshold = int(r.GetFailureThreshold())
		}
		if r.Paused != nil {
			c.Paused = r.GetPaused()
		}
		if err := s.normalize(c); err != nil {
			return err
		}
		now := time.Now()
		moved, action := c.URL != before.URL, "uptime.update"
		switch {
		case c.Paused && !before.Paused:
			action = "uptime.pause"
			err = uptime.Reset(ctx, tx, c, now, "uptime_paused")
		case before.Paused && !c.Paused:
			action = "uptime.resume"
			err = uptime.Reset(ctx, tx, c, now, "uptime_paused")
		case moved:
			err = uptime.Reset(ctx, tx, c, now, "uptime_changed")
		default:
			// The new settings take effect at once.
			c.NextCheckAt = now
			err = store.SaveUptimeState(ctx, tx, c)
		}
		if err == nil && moved {
			err = uptime.ForgetCertificate(ctx, tx, c, "uptime_changed")
		}
		if err != nil {
			return err
		}
		if err := store.UpdateUptimeCheck(ctx, tx, c); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, action, "uptime_check", c.ID.String(), c.Name, nil); err != nil {
			return err
		}
		out.Check, err = loadUptimeCheck(ctx, tx, t, id)
		return err
	})
	if err != nil {
		return nil, internal(ctx, s.log, "update uptime check", err)
	}
	return connect.NewResponse(&out), nil
}

// DeleteUptimeCheck implements UptimeService.DeleteUptimeCheck.
func (s *UptimeServer) DeleteUptimeCheck(ctx context.Context, req *connect.Request[apiv1.DeleteUptimeCheckRequest]) (*connect.Response[apiv1.DeleteUptimeCheckResponse], error) {
	id, err := uuid.Parse(req.Msg.GetId())
	if err != nil {
		return nil, fieldError("id", "must be a UUID")
	}
	err = s.inOrg(ctx, func(tx pgx.Tx, t *auth.Tenant) error {
		c, err := lockUptimeCheck(ctx, tx, t, id)
		if err != nil {
			return err
		}
		// Nothing would resolve the issues of a check that is gone.
		if err := uptime.Reset(ctx, tx, c, time.Now(), "uptime_deleted"); err != nil {
			return err
		}
		if err := uptime.ForgetCertificate(ctx, tx, c, "uptime_deleted"); err != nil {
			return err
		}
		if err := store.DeleteUptimeCheck(ctx, tx, t.OrgID(), id); err != nil {
			return err
		}
		return s.audit(ctx, tx, "uptime.delete", "uptime_check", c.ID.String(), c.Name, nil)
	})
	if err != nil {
		return nil, internal(ctx, s.log, "delete uptime check", err)
	}
	return connect.NewResponse(&apiv1.DeleteUptimeCheckResponse{}), nil
}

// SetUptimeMaintenance implements UptimeService.SetUptimeMaintenance.
func (s *UptimeServer) SetUptimeMaintenance(ctx context.Context, req *connect.Request[apiv1.SetUptimeMaintenanceRequest]) (*connect.Response[apiv1.SetUptimeMaintenanceResponse], error) {
	id, err := uuid.Parse(req.Msg.GetId())
	if err != nil {
		return nil, fieldError("id", "must be a UUID")
	}
	d := req.Msg.GetDuration().AsDuration()
	var out apiv1.SetUptimeMaintenanceResponse
	err = s.inOrg(ctx, func(tx pgx.Tx, t *auth.Tenant) error {
		c, err := lockUptimeCheck(ctx, tx, t, id)
		if err != nil {
			return err
		}
		now := time.Now()
		c.MutedUntil = nil
		action := "uptime.maintenance_end"
		var details map[string]string
		if d > 0 {
			until := now.Add(d)
			c.MutedUntil = &until
			action, details = "uptime.maintenance_start", map[string]string{"until": until.UTC().Format(time.RFC3339)}
			// Whatever is wrong now is part of the maintenance.
			if c.Status == store.UptimeDown {
				if err := uptime.Reset(ctx, tx, c, now, "uptime_maintenance"); err != nil {
					return err
				}
			}
		}
		if err := store.UpdateUptimeCheck(ctx, tx, c); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, action, "uptime_check", c.ID.String(), c.Name, details); err != nil {
			return err
		}
		out.Check, err = loadUptimeCheck(ctx, tx, t, id)
		return err
	})
	if err != nil {
		return nil, internal(ctx, s.log, "set uptime maintenance", err)
	}
	return connect.NewResponse(&out), nil
}

// RunUptimeCheck implements UptimeService.RunUptimeCheck.
func (s *UptimeServer) RunUptimeCheck(ctx context.Context, req *connect.Request[apiv1.RunUptimeCheckRequest]) (*connect.Response[apiv1.RunUptimeCheckResponse], error) {
	id, err := uuid.Parse(req.Msg.GetId())
	if err != nil {
		return nil, fieldError("id", "must be a UUID")
	}
	err = s.inOrg(ctx, func(tx pgx.Tx, t *auth.Tenant) error {
		c, err := lockUptimeCheck(ctx, tx, t, id)
		if err != nil {
			return err
		}
		if c.Paused {
			return fieldError("id", "the check is paused")
		}
		c.NextCheckAt = time.Now()
		return store.SaveUptimeState(ctx, tx, c)
	})
	if err != nil {
		return nil, internal(ctx, s.log, "run uptime check", err)
	}
	return connect.NewResponse(&apiv1.RunUptimeCheckResponse{}), nil
}

// GetUptimeSeries implements UptimeService.GetUptimeSeries.
func (s *UptimeServer) GetUptimeSeries(ctx context.Context, req *connect.Request[apiv1.GetUptimeSeriesRequest]) (*connect.Response[apiv1.GetUptimeSeriesResponse], error) {
	id, err := uuid.Parse(req.Msg.GetId())
	if err != nil {
		return nil, fieldError("id", "must be a UUID")
	}
	var out apiv1.GetUptimeSeriesResponse
	err = s.inOrg(ctx, func(tx pgx.Tx, t *auth.Tenant) error {
		if _, err := store.GetUptimeCheck(ctx, tx, t.OrgID(), id); errors.Is(err, store.ErrNotFound) {
			return errNotFound("uptime check")
		} else if err != nil {
			return err
		}
		w := periodWindow(req.Msg.GetPeriod(), time.Now(), orgLocation(t.Org))
		var rows []store.UptimeHour
		if w.minutes {
			rows, err = store.ListUptimeMinutes(ctx, tx, t.OrgID(), id, w.start)
		} else {
			rows, err = store.ListUptimeHours(ctx, tx, t.OrgID(), []uuid.UUID{id}, w.start)
		}
		if err != nil {
			return err
		}
		var total store.UptimeTime
		for i := range rows {
			total.MeasuredSeconds += rows[i].MeasuredSeconds
			total.DownSeconds += rows[i].DownSeconds
		}
		out.Start, out.Interval, out.Buckets = ts(w.start), durationpb.New(w.interval), uptimeBuckets(w, rows)
		out.Availability = availability(total)
		return nil
	})
	if err != nil {
		return nil, internal(ctx, s.log, "get uptime series", err)
	}
	return connect.NewResponse(&out), nil
}

// ListUptimeOutages implements UptimeService.ListUptimeOutages.
func (s *UptimeServer) ListUptimeOutages(ctx context.Context, req *connect.Request[apiv1.ListUptimeOutagesRequest]) (*connect.Response[apiv1.ListUptimeOutagesResponse], error) {
	limit := pageSize(req.Msg.GetPageSize())
	f := store.UptimeOutageFilter{Limit: limit + 1}
	if raw := req.Msg.GetCheckId(); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			return nil, fieldError("check_id", "must be a UUID")
		}
		f.CheckID = &id
	}
	if before, beforeID, ok := decodeCursor(req.Msg.GetPageToken()); ok {
		f.Before, f.BeforeID = &before, beforeID
	}
	var out apiv1.ListUptimeOutagesResponse
	err := s.inOrg(ctx, func(tx pgx.Tx, t *auth.Tenant) error {
		f.OrgID = t.OrgID()
		rows, err := store.ListUptimeOutages(ctx, tx, f)
		if err != nil {
			return err
		}
		if len(rows) > limit {
			last := rows[limit-1]
			out.NextPageToken = encodeCursor(last.StartedAt, last.ID)
			rows = rows[:limit]
		}
		for i := range rows {
			o := &rows[i]
			out.Outages = append(out.Outages, &apiv1.UptimeOutage{
				Id: o.ID.String(), CheckId: o.CheckID.String(), CheckName: o.CheckName,
				Project:   &apiv1.ProjectRef{Id: o.ProjectID.String(), Slug: o.ProjectSlug, Name: o.ProjectName},
				StartedAt: ts(o.StartedAt), EndedAt: tsp(o.EndedAt), Reason: uptimeReasons[o.Reason],
				StatusCode: uint32(o.StatusCode), Issue: issueRef(o.IssueID, o.ProjectSlug, o.IssueSeq),
			})
		}
		return nil
	})
	if err != nil {
		return nil, internal(ctx, s.log, "list uptime outages", err)
	}
	return connect.NewResponse(&out), nil
}

// normalize checks the settings of c and brings them into their stored form.
func (s *UptimeServer) normalize(c *store.UptimeCheck) error {
	if c.Name = truncateRunes(strings.TrimSpace(c.Name), 100); c.Name == "" {
		return fieldError("name", "a name is required")
	}
	address, err := uptime.ValidateURL(c.URL)
	if err != nil {
		return fieldError("url", err.Error())
	}
	c.URL = address
	// Names are checked when they are resolved, for every request.
	if u, err := url.Parse(address); err == nil {
		if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !netguard.Allowed(ip.WithZone(""), s.cfg.Uptime.AllowedNetworks) {
			return fieldError("url", "the address is in a private network; the server administrator allows networks with UPTIME_ALLOWED_NETWORKS")
		}
	}
	set, err := uptime.ParseStatusSet(c.ExpectedStatus)
	if err != nil {
		return fieldError("expected_status", err.Error())
	}
	c.ExpectedStatus = set.String()
	if c.ExpectedText = strings.TrimSpace(c.ExpectedText); c.ExpectedText != "" && c.Method != "GET" {
		return fieldError("expected_text", "finding a text needs GET")
	}
	c.Environment = monitor.NormalizeEnvironment(c.Environment)
	if c.IntervalSeconds < 60 {
		return fieldError("interval_seconds", "must be between 60 and 3600")
	}
	return nil
}

func lockUptimeCheck(ctx context.Context, tx pgx.Tx, t *auth.Tenant, id uuid.UUID) (*store.UptimeCheck, error) {
	c, err := store.LockUptimeCheck(ctx, tx, t.OrgID(), id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errNotFound("uptime check")
	}
	return c, err
}

func loadUptimeCheck(ctx context.Context, tx pgx.Tx, t *auth.Tenant, id uuid.UUID) (*apiv1.UptimeCheck, error) {
	c, err := store.GetUptimeCheck(ctx, tx, t.OrgID(), id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, errNotFound("uptime check")
	}
	if err != nil {
		return nil, err
	}
	list, err := toUptimeChecks(ctx, tx, t, []store.UptimeCheck{*c})
	if err != nil {
		return nil, err
	}
	return list[0], nil
}

// toUptimeChecks converts checks together with their availability and the
// last 24 hours.
func toUptimeChecks(ctx context.Context, tx pgx.Tx, t *auth.Tenant, checks []store.UptimeCheck) ([]*apiv1.UptimeCheck, error) {
	if len(checks) == 0 {
		return nil, nil
	}
	now := time.Now()
	ids := make([]uuid.UUID, len(checks))
	for i := range checks {
		ids[i] = checks[i].ID
	}
	totals, err := store.SumUptime(ctx, tx, t.OrgID(), ids, now.Add(-uptimeWindow))
	if err != nil {
		return nil, err
	}
	w := periodWindow(apiv1.StatsPeriod_STATS_PERIOD_LAST_24_HOURS, now, orgLocation(t.Org))
	rows, err := store.ListUptimeHours(ctx, tx, t.OrgID(), ids, w.start)
	if err != nil {
		return nil, err
	}
	hours := map[uuid.UUID][]store.UptimeHour{}
	for _, h := range rows {
		hours[h.CheckID] = append(hours[h.CheckID], h)
	}
	out := make([]*apiv1.UptimeCheck, len(checks))
	for i := range checks {
		c := &checks[i]
		out[i] = toUptimeCheck(c, now)
		out[i].Availability = availability(totals[c.ID])
		out[i].LastDay = uptimeBuckets(w, hours[c.ID])
	}
	return out, nil
}

var (
	uptimeStatuses = map[string]apiv1.UptimeStatus{
		store.UptimePending: apiv1.UptimeStatus_UPTIME_STATUS_PENDING,
		store.UptimeUp:      apiv1.UptimeStatus_UPTIME_STATUS_UP,
		store.UptimeDown:    apiv1.UptimeStatus_UPTIME_STATUS_DOWN,
	}
	uptimeOutcomes = map[string]apiv1.UptimeOutcome{
		uptime.OutcomeUp:          apiv1.UptimeOutcome_UPTIME_OUTCOME_UP,
		uptime.OutcomeDown:        apiv1.UptimeOutcome_UPTIME_OUTCOME_DOWN,
		uptime.OutcomeUnknown:     apiv1.UptimeOutcome_UPTIME_OUTCOME_UNKNOWN,
		uptime.OutcomeMaintenance: apiv1.UptimeOutcome_UPTIME_OUTCOME_MAINTENANCE,
	}
	uptimeReasons = map[string]apiv1.UptimeReason{
		uptime.ReasonDNS:         apiv1.UptimeReason_UPTIME_REASON_DNS,
		uptime.ReasonRefused:     apiv1.UptimeReason_UPTIME_REASON_REFUSED,
		uptime.ReasonConnect:     apiv1.UptimeReason_UPTIME_REASON_CONNECT,
		uptime.ReasonTimeout:     apiv1.UptimeReason_UPTIME_REASON_TIMEOUT,
		uptime.ReasonCertExpired: apiv1.UptimeReason_UPTIME_REASON_CERTIFICATE_EXPIRED,
		uptime.ReasonCertHost:    apiv1.UptimeReason_UPTIME_REASON_CERTIFICATE_HOST,
		uptime.ReasonCertUntrust: apiv1.UptimeReason_UPTIME_REASON_CERTIFICATE_UNTRUSTED,
		uptime.ReasonTLS:         apiv1.UptimeReason_UPTIME_REASON_TLS,
		uptime.ReasonStatus:      apiv1.UptimeReason_UPTIME_REASON_STATUS,
		uptime.ReasonText:        apiv1.UptimeReason_UPTIME_REASON_TEXT,
		uptime.ReasonRedirects:   apiv1.UptimeReason_UPTIME_REASON_REDIRECTS,
		uptime.ReasonProtocol:    apiv1.UptimeReason_UPTIME_REASON_PROTOCOL,
		uptime.ReasonBlocked:     apiv1.UptimeReason_UPTIME_REASON_BLOCKED,
	}
)

func toUptimeCheck(c *store.UptimeCheck, now time.Time) *apiv1.UptimeCheck {
	out := &apiv1.UptimeCheck{
		Id:                   c.ID.String(),
		Project:              &apiv1.ProjectRef{Id: c.ProjectID.String(), Slug: c.ProjectSlug, Name: c.ProjectName},
		Name:                 c.Name,
		Url:                  c.URL,
		Method:               apiv1.UptimeMethod_UPTIME_METHOD_GET,
		ExpectedStatus:       c.ExpectedStatus,
		ExpectedText:         c.ExpectedText,
		Environment:          c.Environment,
		IntervalSeconds:      uint32(c.IntervalSeconds),
		TimeoutSeconds:       uint32(c.TimeoutSeconds),
		FailureThreshold:     uint32(c.FailureThreshold),
		Paused:               c.Paused,
		Status:               uptimeStatuses[c.Status],
		StatusSince:          tsp(c.StatusSince),
		RecoveringSince:      tsp(c.RecoveringSince),
		Failures:             uint32(c.Failures),
		CertificateExpiresAt: tsp(c.CertificateExpiresAt),
		Issue:                issueRef(c.OutageIssueID, c.ProjectSlug, c.OutageIssueSeq),
		CertificateIssue:     issueRef(c.CertificateIssueID, c.ProjectSlug, c.CertificateIssueSeq),
		CreatedAt:            ts(c.CreatedAt),
		UpdatedAt:            ts(c.UpdatedAt),
	}
	if c.Method == "HEAD" {
		out.Method = apiv1.UptimeMethod_UPTIME_METHOD_HEAD
	}
	if c.Muted(now) {
		out.MaintenanceUntil = tsp(c.MutedUntil)
	}
	if !c.Paused {
		out.NextCheckAt = ts(c.NextCheckAt)
	}
	// A reset check has no result until its next request.
	if c.LastCheckedAt != nil && c.LastOutcome != "" {
		out.LastResult = &apiv1.UptimeResult{CheckedAt: ts(*c.LastCheckedAt), Outcome: uptimeOutcomes[c.LastOutcome],
			Reason: uptimeReasons[c.LastReason], StatusCode: uint32(c.LastStatusCode)}
		if c.LastLatencyMS != nil {
			out.LastResult.Latency = milliseconds(int64(*c.LastLatencyMS))
		}
	}
	return out
}

func issueRef(id *uuid.UUID, projectSlug string, seq int32) *apiv1.IssueRef {
	if id == nil {
		return nil
	}
	return &apiv1.IssueRef{Id: id.String(), ShortId: ingest.ShortID(projectSlug, seq)}
}

func milliseconds(ms int64) *durationpb.Duration {
	return durationpb.New(time.Duration(ms) * time.Millisecond)
}

// uptimeBuckets sums hourly (or minutely) totals up into the buckets of w.
func uptimeBuckets(w window, rows []store.UptimeHour) []*apiv1.UptimeBucket {
	sums := make([]store.UptimeHour, w.buckets)
	for _, r := range rows {
		i := w.bucketIndex(r.Hour)
		if i < 0 {
			continue
		}
		b := &sums[i]
		b.MeasuredSeconds += r.MeasuredSeconds
		b.DownSeconds += r.DownSeconds
		b.Checks += r.Checks
		b.Failed += r.Failed
		b.LatencyCount += r.LatencyCount
		b.LatencySumMS += r.LatencySumMS
		b.LatencyMaxMS = max(b.LatencyMaxMS, r.LatencyMaxMS)
	}
	out := make([]*apiv1.UptimeBucket, w.buckets)
	for i, b := range sums {
		out[i] = &apiv1.UptimeBucket{
			Measured: durationpb.New(time.Duration(b.MeasuredSeconds) * time.Second),
			// A long confirmation may belong partly to the bucket before.
			Down:   durationpb.New(time.Duration(min(b.DownSeconds, b.MeasuredSeconds)) * time.Second),
			Checks: uint32(b.Checks), Failed: uint32(b.Failed),
		}
		if b.LatencyCount > 0 {
			out[i].AverageLatency = milliseconds(b.LatencySumMS / int64(b.LatencyCount))
			out[i].MaxLatency = milliseconds(int64(b.LatencyMaxMS))
		}
	}
	return out
}

// availability is the share of the measured time an address was up; nil when
// nothing was measured.
func availability(t store.UptimeTime) *float64 {
	if t.MeasuredSeconds <= 0 {
		return nil
	}
	a := 1 - float64(min(t.DownSeconds, t.MeasuredSeconds))/float64(t.MeasuredSeconds)
	return &a
}

func uptimeMethod(m apiv1.UptimeMethod) string {
	if m == apiv1.UptimeMethod_UPTIME_METHOD_HEAD {
		return "HEAD"
	}
	return "GET"
}
