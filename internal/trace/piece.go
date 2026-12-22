package trace

import (
	"encoding/json"
	"time"
)

// Piece is what trace_spans.spans holds: the spans of one trace that arrived
// together from one program. Names are short because every span repeats
// them.
type Piece struct {
	Resource PieceResource `json:"r"`
	Spans    []PieceSpan   `json:"s"`
}

// PieceResource is the program that recorded the spans.
type PieceResource struct {
	Service     string         `json:"service,omitempty"`
	Environment string         `json:"env,omitempty"`
	Release     string         `json:"release,omitempty"`
	ServerName  string         `json:"server,omitempty"`
	SDK         string         `json:"sdk,omitempty"`
	Platform    string         `json:"platform,omitempty"`
	Customer    string         `json:"customer,omitempty"`
	Tenant      string         `json:"tenant,omitempty"`
	Attributes  map[string]any `json:"a,omitempty"`
}

// PieceSpan is one stored span.
type PieceSpan struct {
	ID       string `json:"i"`
	ParentID string `json:"p,omitempty"`
	Name     string `json:"n"`
	Op       string `json:"o,omitempty"`
	Kind     Kind   `json:"k,omitempty"`
	Status   Status `json:"st,omitempty"`
	Message  string `json:"m,omitempty"`
	// Start in microseconds since the Unix epoch, Duration in microseconds.
	Start      int64          `json:"t"`
	Duration   int64          `json:"d"`
	Segment    bool           `json:"g,omitempty"`
	Failed     bool           `json:"f,omitempty"`
	Attributes map[string]any `json:"a,omitempty"`
	Events     []PieceEvent   `json:"e,omitempty"`
	Links      []PieceLink    `json:"l,omitempty"`
}

// PieceEvent is something that happened during a span.
type PieceEvent struct {
	Name       string         `json:"n"`
	Time       int64          `json:"t"`
	Attributes map[string]any `json:"a,omitempty"`
}

// PieceLink points to a span of another trace.
type PieceLink struct {
	TraceID string `json:"t"`
	SpanID  string `json:"s"`
}

// DecodePiece reads a stored piece. Whole numbers come back as json.Number.
func DecodePiece(data []byte) (*Piece, error) {
	var p Piece
	return &p, json.Unmarshal(data, &p)
}

func newPiece(r *Resource, spans []*Span) *Piece {
	p := &Piece{Resource: PieceResource{Service: r.Service, Environment: r.Environment, Release: r.Release, ServerName: r.ServerName,
		SDK: r.SDK, Platform: r.Platform, Customer: r.Customer, Tenant: r.Tenant, Attributes: r.Attributes},
		Spans: make([]PieceSpan, len(spans))}
	for i, s := range spans {
		ps := PieceSpan{ID: s.ID.String(), ParentID: s.ParentID.String(), Name: s.Name, Op: s.Op, Kind: s.Kind, Status: s.Status,
			Message: s.StatusMessage, Start: s.Start.UnixMicro(), Duration: s.Duration.Microseconds(), Segment: s.Segment, Failed: s.Failed,
			Attributes: s.Attributes}
		for _, e := range s.Events {
			ps.Events = append(ps.Events, PieceEvent{Name: e.Name, Time: e.Time.UnixMicro(), Attributes: e.Attributes})
		}
		for _, l := range s.Links {
			ps.Links = append(ps.Links, PieceLink{TraceID: l.TraceID.String(), SpanID: l.SpanID.String()})
		}
		p.Spans[i] = ps
	}
	return p
}

// StartTime is when the span began.
func (s *PieceSpan) StartTime() time.Time { return time.UnixMicro(s.Start).UTC() }
