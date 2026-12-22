package otlp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect"
	collogs "go.opentelemetry.io/proto/slim/otlp/collector/logs/v1"
	coltrace "go.opentelemetry.io/proto/slim/otlp/collector/trace/v1"
	rpcstatus "google.golang.org/genproto/googleapis/rpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"

	apiv1 "github.com/mcihad/kentos-izci/gen/izci/api/v1"
	"github.com/mcihad/kentos-izci/internal/ingest"
	"github.com/mcihad/kentos-izci/internal/ingest/sentry"
	"github.com/mcihad/kentos-izci/internal/metrics"
	"github.com/mcihad/kentos-izci/internal/trace"
	ingestv1 "github.com/mcihad/kentos-izci/sdk/go/proto/izci/ingest/v1"
)

// maxBody bounds a gRPC message; HTTP bodies have the limits of the Sentry
// endpoints.
const maxBody = 20 << 20

// Handler serves the OTLP endpoints.
type Handler struct {
	svc    *ingest.Service
	traces *trace.Service
	log    *slog.Logger
}

// NewHandler creates the handler.
func NewHandler(svc *ingest.Service, traces *trace.Service, log *slog.Logger) *Handler {
	return &Handler{svc: svc, traces: traces, log: log}
}

// signal is one kind of data and how to take it.
type signal struct {
	name string
	// categories of Sentry's rate limit header.
	categories string
	// request creates the message to decode; nil drops the body unread.
	request  func() proto.Message
	accept   func(ctx context.Context, c *ingest.Caller, msg proto.Message, exceptions bool) (trace.Outcome, error)
	rejected func(n int, reason string) proto.Message
}

func (h *Handler) signals() []signal {
	return []signal{
		{name: "traces", categories: "transaction;span", request: func() proto.Message { return new(coltrace.ExportTraceServiceRequest) },
			accept: func(ctx context.Context, c *ingest.Caller, msg proto.Message, exceptions bool) (trace.Outcome, error) {
				return h.acceptSpans(ctx, c, msg.(*coltrace.ExportTraceServiceRequest), exceptions)
			}, rejected: rejectedSpans},
		{name: "logs", categories: "log_item;log_byte", request: func() proto.Message { return new(collogs.ExportLogsServiceRequest) },
			accept: func(ctx context.Context, c *ingest.Caller, msg proto.Message, exceptions bool) (trace.Outcome, error) {
				return h.acceptLogs(ctx, c, msg.(*collogs.ExportLogsServiceRequest), exceptions)
			}, rejected: rejectedLogs},
		// Programs send metrics to the same address; an error would fill
		// their logs, so they are accepted and dropped.
		{name: "metrics"},
	}
}

func rejectedSpans(n int, reason string) proto.Message {
	res := new(coltrace.ExportTraceServiceResponse)
	if n > 0 {
		res.PartialSuccess = &coltrace.ExportTracePartialSuccess{RejectedSpans: int64(n), ErrorMessage: reason}
	}
	return res
}

func rejectedLogs(n int, reason string) proto.Message {
	res := new(collogs.ExportLogsServiceResponse)
	if n > 0 {
		res.PartialSuccess = &collogs.ExportLogsPartialSuccess{RejectedLogRecords: int64(n), ErrorMessage: reason}
	}
	return res
}

// Register mounts the endpoints.
func (h *Handler) Register(handle func(pattern string, handler http.Handler)) {
	for _, s := range h.signals() {
		handle("/v1/"+s.name, ingest.CORS(h.serve(s, false)))
		fromSentry := ingest.CORS(h.serve(s, true))
		handle("/api/{project}/integration/otlp/v1/"+s.name, fromSentry)
		handle("/api/{project}/integration/otlp/v1/"+s.name+"/{$}", fromSentry)
	}
	const services = "/opentelemetry.proto.collector."
	limit := connect.WithReadMaxBytes(maxBody)
	traces, logs, numbers := services+"trace.v1.TraceService/Export", services+"logs.v1.LogsService/Export", services+"metrics.v1.MetricsService/Export"
	handle(traces, ingest.CORS(connect.NewUnaryHandler(traces, func(ctx context.Context, req *connect.Request[coltrace.ExportTraceServiceRequest]) (*connect.Response[coltrace.ExportTraceServiceResponse], error) {
		n, err := h.unary(ctx, req, func(c *ingest.Caller) (trace.Outcome, error) { return h.acceptSpans(ctx, c, req.Msg, true) })
		if err != nil {
			return nil, err
		}
		return connect.NewResponse(rejectedSpans(n, quotaReason).(*coltrace.ExportTraceServiceResponse)), nil
	}, limit)))
	handle(logs, ingest.CORS(connect.NewUnaryHandler(logs, func(ctx context.Context, req *connect.Request[collogs.ExportLogsServiceRequest]) (*connect.Response[collogs.ExportLogsServiceResponse], error) {
		n, err := h.unary(ctx, req, func(c *ingest.Caller) (trace.Outcome, error) { return h.acceptLogs(ctx, c, req.Msg, true) })
		if err != nil {
			return nil, err
		}
		return connect.NewResponse(rejectedLogs(n, quotaReason).(*collogs.ExportLogsServiceResponse)), nil
	}, limit)))
	// An empty message has the encoding of an ExportMetricsServiceResponse
	// that reports no problem.
	handle(numbers, ingest.CORS(connect.NewUnaryHandler(numbers, func(ctx context.Context, req *connect.Request[emptypb.Empty]) (*connect.Response[emptypb.Empty], error) {
		if _, err := h.unary(ctx, req, func(*ingest.Caller) (trace.Outcome, error) { return trace.Outcome{}, nil }); err != nil {
			return nil, err
		}
		metrics.OTLPMetricsDropped.Inc()
		return connect.NewResponse(new(emptypb.Empty)), nil
	}, limit)))
}

const quotaReason = "the monthly quota of the organization is used up"

var errBusy = errors.New("temporarily unavailable")

// unary authenticates a gRPC call and maps the outcome to gRPC's codes. It
// returns how many items the quota refused.
func (h *Handler) unary(ctx context.Context, req connect.AnyRequest, accept func(*ingest.Caller) (trace.Outcome, error)) (int, error) {
	c, err := h.svc.Authenticate(ctx, ingest.KeyFromHeader(req.Header()), apiv1.ApiKeyScope_API_KEY_SCOPE_INGEST, req.Header(), req.Peer().Addr)
	if err != nil {
		return 0, err
	}
	o, err := accept(c)
	if err != nil {
		return 0, ingest.RetryError(connect.CodeUnavailable, err.Error(), time.Second)
	}
	switch o.Refusal {
	case trace.RateLimited:
		return 0, ingest.RetryError(connect.CodeResourceExhausted, "rate limit of the project exceeded", o.Retry)
	case trace.Overloaded:
		return 0, ingest.RetryError(connect.CodeUnavailable, errBusy.Error(), o.Retry)
	}
	return o.Refused, nil
}

// serve handles one signal over HTTP, with protobuf or JSON bodies.
// fromSentry is set for the addresses a Sentry SDK builds from its DSN:
// there the SDK reports exceptions itself, so those on spans and logs open
// no issue.
func (h *Handler) serve(s signal, fromSentry bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asJSON := false
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err == nil && mt == "application/json" {
			asJSON = true
		}
		fail := func(status int, code connect.Code, msg string) {
			write(w, status, &rpcstatus.Status{Code: int32(code), Message: msg}, asJSON)
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST, OPTIONS")
			fail(http.StatusMethodNotAllowed, connect.CodeUnimplemented, "method not allowed")
			return
		}
		c, err := h.authenticate(r, fromSentry)
		if err != nil {
			status, code := http.StatusServiceUnavailable, connect.CodeOf(err)
			switch code {
			case connect.CodeUnauthenticated:
				status = http.StatusUnauthorized
			case connect.CodePermissionDenied:
				status = http.StatusForbidden
			case connect.CodeInvalidArgument:
				status = http.StatusBadRequest
			default:
				w.Header().Set("Retry-After", "5")
			}
			msg := err.Error()
			if cerr := (*connect.Error)(nil); errors.As(err, &cerr) {
				msg = cerr.Message()
			}
			fail(status, code, msg)
			return
		}
		if s.request == nil {
			_, _ = io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, maxBody))
			metrics.OTLPMetricsDropped.Inc()
			write(w, http.StatusOK, new(emptypb.Empty), asJSON)
			return
		}
		body, status, err := sentry.ReadBody(w, r)
		if err != nil {
			fail(status, connect.CodeInvalidArgument, err.Error())
			return
		}
		msg := s.request()
		if asJSON {
			err = unmarshalJSON(body, msg)
		} else {
			err = proto.Unmarshal(body, msg)
		}
		if err != nil {
			fail(http.StatusBadRequest, connect.CodeInvalidArgument, "the body is not a valid OTLP message: "+err.Error())
			return
		}
		o, err := s.accept(r.Context(), c, msg, !fromSentry)
		if err != nil {
			w.Header().Set("Retry-After", "1")
			fail(http.StatusServiceUnavailable, connect.CodeUnavailable, err.Error())
			return
		}
		seconds := strconv.Itoa(max(int(math.Ceil(o.Retry.Seconds())), 1))
		switch o.Refusal {
		case trace.RateLimited:
			w.Header().Set("Retry-After", seconds)
			if fromSentry {
				w.Header().Set("X-Sentry-Rate-Limits", fmt.Sprintf("%s:%s:project", seconds, s.categories))
			}
			fail(http.StatusTooManyRequests, connect.CodeResourceExhausted, "rate limit of the project exceeded")
		case trace.Overloaded:
			w.Header().Set("Retry-After", seconds)
			fail(http.StatusServiceUnavailable, connect.CodeUnavailable, errBusy.Error())
		default:
			// Trying again within the month is pointless, so a used up
			// quota is a success that rejected everything.
			write(w, http.StatusOK, s.rejected(o.Refused, quotaReason), asJSON)
		}
	})
}

func (h *Handler) authenticate(r *http.Request, fromSentry bool) (*ingest.Caller, error) {
	token := sentry.AuthToken(r)
	if !fromSentry {
		return h.svc.Authenticate(r.Context(), token, apiv1.ApiKeyScope_API_KEY_SCOPE_INGEST, r.Header, r.RemoteAddr)
	}
	project, ok := sentry.ParseProject(r.PathValue("project"))
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("project id in the URL must be numeric"))
	}
	return h.svc.AuthenticateForProject(r.Context(), token, project, r.Header, r.RemoteAddr)
}

func write(w http.ResponseWriter, status int, msg proto.Message, asJSON bool) {
	var body []byte
	var err error
	contentType := "application/x-protobuf"
	if asJSON {
		contentType = "application/json"
		body, err = protojson.Marshal(msg)
	} else {
		body, err = proto.Marshal(msg)
	}
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (h *Handler) acceptSpans(ctx context.Context, c *ingest.Caller, msg *coltrace.ExportTraceServiceRequest, exceptions bool) (trace.Outcome, error) {
	spans := convertSpans(msg.GetResourceSpans())
	if exceptions {
		if err := h.report(ctx, c, spans, nil); err != nil {
			return trace.Outcome{}, err
		}
	}
	return h.traces.Accept(ctx, c, spans, nil).Spans, nil
}

func (h *Handler) acceptLogs(ctx context.Context, c *ingest.Caller, msg *collogs.ExportLogsServiceRequest, exceptions bool) (trace.Outcome, error) {
	logs := convertLogs(msg.GetResourceLogs())
	if exceptions {
		if err := h.report(ctx, c, nil, logs); err != nil {
			return trace.Outcome{}, err
		}
	}
	return h.traces.Accept(ctx, c, nil, logs).Logs, nil
}

// report stores the exceptions of a request as error events. They count
// against the limits of errors, not those of traces. An error means that
// the sender should send the request again; nothing is stored twice then.
func (h *Handler) report(ctx context.Context, c *ingest.Caller, spans []*trace.Span, logs []*trace.Log) error {
	if c.Key.ProjectSettings.GetTraces().GetIgnoreOtlpExceptions() {
		return nil
	}
	events := errorEvents(c.Key.Key.ProjectID, spans, logs)
	if len(events) == 0 {
		return nil
	}
	// The sender is a server, not the user's device.
	c.NoIPInference = true
	results, _ := h.svc.Accept(ctx, c, events)
	for _, r := range results {
		if r.GetOutcome() != ingestv1.EventOutcome_EVENT_OUTCOME_INVALID {
			continue
		}
		if strings.HasPrefix(r.GetError(), errBusy.Error()) {
			return errBusy
		}
		h.log.Debug("exception not stored", slog.String("error", r.GetError()))
	}
	return nil
}

// unmarshalJSON reads OTLP's JSON, which is protobuf's JSON except that ids
// are hexadecimal.
func unmarshalJSON(data []byte, msg proto.Message) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return err
	}
	convertIDs(doc)
	data, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	return protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(data, msg)
}

func convertIDs(v any) {
	switch x := v.(type) {
	case []any:
		for _, item := range x {
			convertIDs(item)
		}
	case map[string]any:
		for k, item := range x {
			switch k {
			case "traceId", "spanId", "parentSpanId", "trace_id", "span_id", "parent_span_id":
				if s, ok := item.(string); ok {
					if id, err := hex.DecodeString(s); err == nil {
						x[k] = base64.StdEncoding.EncodeToString(id)
					}
				}
			default:
				convertIDs(item)
			}
		}
	}
}
