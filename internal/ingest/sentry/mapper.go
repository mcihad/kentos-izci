// Package sentry accepts events from unmodified Sentry SDKs.
//
// Applications point their DSN at izci ("https://izk_…@izci.example.com/42")
// and keep using the Sentry SDK of their platform. The envelope and legacy
// store endpoints decode the Sentry event format, map it onto
// izci.ingest.v1.Event and hand it to the regular ingest service, so grouping,
// alerts and AI analysis are identical for both transports. Item types izci
// does not store (transactions, spans, profiles, replays, logs, …) are
// accepted and dropped.
package sentry

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	ingestv1 "github.com/mcihad/kentos-izci/sdk/go/proto/izci/ingest/v1"
)

// sentryEvent is the subset of the Sentry event payload izci understands.
// Polymorphic fields are kept raw and decoded by helpers; the others use the
// tolerant types of lenient.go.
type sentryEvent struct {
	EventID     text                       `json:"event_id"`
	Type        text                       `json:"type"`
	Timestamp   json.RawMessage            `json:"timestamp"`
	Platform    text                       `json:"platform"`
	Level       text                       `json:"level"`
	Logger      text                       `json:"logger"`
	Transaction text                       `json:"transaction"`
	Culprit     text                       `json:"culprit"` // transaction of legacy SDKs
	ServerName  text                       `json:"server_name"`
	Release     text                       `json:"release"`
	Dist        text                       `json:"dist"`
	Environment text                       `json:"environment"`
	Message     json.RawMessage            `json:"message"`
	LogEntry    *logEntry                  `json:"logentry"`
	Exception   json.RawMessage            `json:"exception"`
	Stacktrace  *stacktrace                `json:"stacktrace"`
	Threads     json.RawMessage            `json:"threads"`
	Breadcrumbs json.RawMessage            `json:"breadcrumbs"`
	Request     *request                   `json:"request"`
	User        map[string]any             `json:"user"`
	Contexts    map[string]json.RawMessage `json:"contexts"`
	Tags        json.RawMessage            `json:"tags"`
	Extra       map[string]any             `json:"extra"`
	Fingerprint []text                     `json:"fingerprint"`
	SDK         *sdkInfo                   `json:"sdk"`
	Modules     map[string]any             `json:"modules"`
	DebugMeta   *debugMeta                 `json:"debug_meta"`
}

type debugMeta struct {
	Images []debugImage `json:"images"`
}

// debugImage is an entry of debug_meta.images: a script with a debug id
// ("sourcemap") or a native image.
type debugImage struct {
	Type      text            `json:"type"`
	DebugID   text            `json:"debug_id"`
	UUID      text            `json:"uuid"` // older Apple SDKs
	CodeID    text            `json:"code_id"`
	CodeFile  text            `json:"code_file"`
	ImageAddr json.RawMessage `json:"image_addr"`
	ImageSize integer         `json:"image_size"`
	Arch      text            `json:"arch"`
}

type logEntry struct {
	Formatted jsonText `json:"formatted"`
	Message   jsonText `json:"message"`
	// Params is a list, or an object for named placeholders.
	Params json.RawMessage `json:"params"`
}

type exception struct {
	Type       text        `json:"type"`
	Value      jsonText    `json:"value"`
	Module     text        `json:"module"`
	ThreadID   any         `json:"thread_id"`
	Mechanism  *mechanism  `json:"mechanism"`
	Stacktrace *stacktrace `json:"stacktrace"`
}

type mechanism struct {
	Type             text           `json:"type"`
	Handled          flag           `json:"handled"`
	Synthetic        flag           `json:"synthetic"`
	Description      text           `json:"description"`
	HelpLink         text           `json:"help_link"`
	Data             map[string]any `json:"data"`
	ExceptionID      integer        `json:"exception_id"`
	ParentID         integer        `json:"parent_id"`
	IsExceptionGroup flag           `json:"is_exception_group"`
	Source           text           `json:"source"`
}

type stacktrace struct {
	Frames    []*frame       `json:"frames"`
	Registers map[string]any `json:"registers"`
}

type frame struct {
	Function        text            `json:"function"`
	RawFunction     text            `json:"raw_function"`
	Module          text            `json:"module"`
	Package         text            `json:"package"`
	Filename        text            `json:"filename"`
	AbsPath         text            `json:"abs_path"`
	Lineno          integer         `json:"lineno"`
	Colno           integer         `json:"colno"`
	ContextLine     text            `json:"context_line"`
	PreContext      []text          `json:"pre_context"`
	PostContext     []text          `json:"post_context"`
	InApp           flag            `json:"in_app"`
	Vars            map[string]any  `json:"vars"`
	InstructionAddr json.RawMessage `json:"instruction_addr"`
	Symbol          text            `json:"symbol"`
	Platform        text            `json:"platform"`
}

type thread struct {
	ID         any         `json:"id"`
	Name       text        `json:"name"`
	Crashed    flag        `json:"crashed"`
	Current    flag        `json:"current"`
	Main       flag        `json:"main"`
	State      text        `json:"state"`
	Stacktrace *stacktrace `json:"stacktrace"`
}

type breadcrumb struct {
	Timestamp json.RawMessage `json:"timestamp"`
	Type      text            `json:"type"`
	Category  text            `json:"category"`
	Level     text            `json:"level"`
	Message   jsonText        `json:"message"`
	Data      map[string]any  `json:"data"`
}

type request struct {
	Method      text            `json:"method"`
	URL         text            `json:"url"`
	QueryString json.RawMessage `json:"query_string"`
	Data        json.RawMessage `json:"data"`
	Cookies     json.RawMessage `json:"cookies"`
	Headers     json.RawMessage `json:"headers"`
	Env         map[string]any  `json:"env"`
	Fragment    text            `json:"fragment"`
}

type sdkInfo struct {
	Name         text   `json:"name"`
	Version      text   `json:"version"`
	Integrations []text `json:"integrations"`
	Packages     []struct {
		Name    text `json:"name"`
		Version text `json:"version"`
	} `json:"packages"`
}

// errTransaction is returned for a transaction sent as an event, as SDKs
// older than the envelope format do; DecodeTransaction reads it.
var errTransaction = errors.New("the event is a transaction")

// Decode parses a Sentry event JSON document into an izci event. Values of
// an unexpected type are dropped, as Sentry does; the rest of the event is
// kept.
func Decode(data []byte) (*ingestv1.Event, error) {
	var se sentryEvent
	if err := unmarshalObject(data, &se); err != nil {
		return nil, fmt.Errorf("invalid Sentry event JSON: %w", err)
	}
	if se.Type == "transaction" {
		return nil, errTransaction
	}
	return convert(&se), nil
}

func convert(se *sentryEvent) *ingestv1.Event {
	ev := &ingestv1.Event{
		EventId:     string(se.EventID),
		Platform:    platform(string(se.Platform), se.SDK),
		Level:       level(string(se.Level)),
		Logger:      string(se.Logger),
		Transaction: string(se.Transaction),
		ServerName:  string(se.ServerName),
		Release:     string(se.Release),
		Dist:        string(se.Dist),
		Environment: string(se.Environment),
		Fingerprint: stringsOf(se.Fingerprint),
	}
	if ev.Transaction == "" {
		ev.Transaction = string(se.Culprit)
	}
	if t, ok := parseTime(se.Timestamp); ok {
		ev.Timestamp = timestamppb.New(t)
	}

	// Message: "message" may be a string or an object; "logentry" carries the
	// template.
	if m := message(se.Message, se.LogEntry); m != nil {
		ev.Message = m
	}

	for _, ex := range listOf[exception](se.Exception) {
		ev.Exceptions = append(ev.Exceptions, convertException(ex))
	}
	for _, th := range listOf[thread](se.Threads) {
		ev.Threads = append(ev.Threads, &ingestv1.Thread{Id: anyString(th.ID), Name: string(th.Name),
			Crashed: th.Crashed.value, Current: th.Current.value, Main: th.Main.value, State: string(th.State),
			Stacktrace: convertStacktrace(th.Stacktrace)})
	}
	attachStacktrace(ev, convertStacktrace(se.Stacktrace))
	for _, b := range listOf[breadcrumb](se.Breadcrumbs) {
		bc := &ingestv1.Breadcrumb{Type: string(b.Type), Category: string(b.Category), Level: level(string(b.Level)), Message: string(b.Message)}
		if t, ok := parseTime(b.Timestamp); ok {
			bc.Timestamp = timestamppb.New(t)
		}
		if len(b.Data) > 0 {
			bc.Data, _ = structpb.NewStruct(jsonSafe(b.Data))
		}
		ev.Breadcrumbs = append(ev.Breadcrumbs, bc)
	}
	if se.Request != nil {
		if req := convertRequest(se.Request); !proto.Equal(req, &ingestv1.Request{}) {
			ev.Request = req
		}
	}
	if len(se.User) > 0 {
		ev.User = convertUser(se.User)
	}

	tags := pairs(se.Tags)
	ev.Contexts = convertContexts(se.Contexts, ev)
	applyIzciMapping(ev, tags, se.Contexts)
	if len(tags) > 0 {
		ev.Tags = tags
	}
	if len(se.Extra) > 0 {
		ev.Extra, _ = structpb.NewStruct(jsonSafe(se.Extra))
	}
	if se.SDK != nil {
		ev.Sdk = &ingestv1.Sdk{Name: string(se.SDK.Name), Version: string(se.SDK.Version), Integrations: stringsOf(se.SDK.Integrations)}
		for _, p := range se.SDK.Packages {
			ev.Sdk.Packages = append(ev.Sdk.Packages, &ingestv1.SdkPackage{Name: string(p.Name), Version: string(p.Version)})
		}
	}
	if len(se.Modules) > 0 {
		ev.Modules = stringMap(se.Modules)
	}
	if se.DebugMeta != nil {
		for _, im := range se.DebugMeta.Images {
			img := &ingestv1.DebugImage{Type: string(im.Type), DebugId: string(im.DebugID), CodeId: string(im.CodeID),
				CodeFile: string(im.CodeFile), ImageAddr: address(im.ImageAddr), ImageSize: uint64(im.ImageSize.positive()),
				Arch: string(im.Arch)}
			if img.DebugId == "" {
				img.DebugId = string(im.UUID)
			}
			ev.DebugImages = append(ev.DebugImages, img)
		}
	}
	return ev
}

// attachStacktrace places the event-level "stacktrace" some SDKs send
// (sentry-php with attach_stacktrace, older clients). As in Sentry it belongs
// to the only exception when that has none; otherwise it is where the event
// was captured, which newer SDKs report as the current thread.
func attachStacktrace(ev *ingestv1.Event, st *ingestv1.Stacktrace) {
	if len(st.GetFrames()) == 0 {
		return
	}
	if len(ev.Exceptions) == 1 && len(ev.Exceptions[0].GetStacktrace().GetFrames()) == 0 {
		ev.Exceptions[0].Stacktrace = st
		return
	}
	for _, th := range ev.Threads {
		if th.GetCurrent() && len(th.GetStacktrace().GetFrames()) > 0 {
			return
		}
	}
	ev.Threads = append(ev.Threads, &ingestv1.Thread{Current: true, Stacktrace: st})
}

// address reads an address given as a hex string or as a number.
func address(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	if raw[0] == '"' {
		return rawString(raw)
	}
	n, err := strconv.ParseUint(string(raw), 10, 64)
	if err != nil {
		return ""
	}
	return "0x" + strconv.FormatUint(n, 16)
}

// izciNaming is the customer and tenant a sender names.
type izciNaming struct{ customer, customerName, tenant, tenantName string }

func (n izciNaming) ids() (customer, tenant string) { return n.customer, n.tenant }

// izciMapping reads customer and tenant from well-known tags ("customer",
// "customer_name", "tenant", "tenant_name", with or without an "izci."
// prefix) or from a context named "izci", and removes those tags.
func izciMapping(tags map[string]string, contexts map[string]json.RawMessage) izciNaming {
	take := func(keys ...string) string {
		for _, k := range keys {
			for _, cand := range []string{k, "izci." + k} {
				if v, ok := tags[cand]; ok {
					delete(tags, cand)
					return v
				}
			}
		}
		return ""
	}
	n := izciNaming{customer: take("customer", "customer_id"), customerName: take("customer_name"),
		tenant: take("tenant", "tenant_id"), tenantName: take("tenant_name")}
	raw, ok := contexts["izci"]
	if !ok {
		return n
	}
	var c map[string]any
	if json.Unmarshal(raw, &c) != nil {
		return n
	}
	for key, dst := range map[string]*string{"customer": &n.customer, "customer_name": &n.customerName, "tenant": &n.tenant, "tenant_name": &n.tenantName} {
		if *dst == "" {
			*dst = anyString(c[key])
		}
	}
	return n
}

func applyIzciMapping(ev *ingestv1.Event, tags map[string]string, contexts map[string]json.RawMessage) {
	n := izciMapping(tags, contexts)
	if n.customer != "" || n.customerName != "" {
		ev.Customer = &ingestv1.Customer{Id: n.customer, Name: n.customerName}
	}
	if n.tenant != "" || n.tenantName != "" {
		ev.Tenant = &ingestv1.Tenant{Id: n.tenant, Name: n.tenantName}
	}
}

func convertException(ex exception) *ingestv1.Exception {
	out := &ingestv1.Exception{Type: string(ex.Type), Value: string(ex.Value), Module: string(ex.Module),
		ThreadId: anyString(ex.ThreadID), Stacktrace: convertStacktrace(ex.Stacktrace)}
	if m := ex.Mechanism; m != nil {
		out.Mechanism = &ingestv1.Mechanism{
			Type: string(m.Type), Handled: m.Handled.ptr(), Synthetic: m.Synthetic.value, Description: string(m.Description),
			HelpLink: string(m.HelpLink), IsExceptionGroup: m.IsExceptionGroup.value, Source: string(m.Source),
			ParentId: m.ParentID.int32Ptr(),
		}
		if id := m.ExceptionID.int32Ptr(); id != nil {
			out.Mechanism.ExceptionId = *id
		}
		if len(m.Data) > 0 {
			out.Mechanism.Data = stringMap(m.Data)
		}
	}
	return out
}

func convertStacktrace(st *stacktrace) *ingestv1.Stacktrace {
	if st == nil {
		return nil
	}
	out := &ingestv1.Stacktrace{}
	for _, f := range st.Frames {
		if f == nil {
			continue
		}
		fr := &ingestv1.Frame{
			Function: string(f.Function), RawFunction: string(f.RawFunction), Module: string(f.Module), Package: string(f.Package),
			Filename: string(f.Filename), AbsPath: string(f.AbsPath), ContextLine: string(f.ContextLine),
			PreContext: stringsOf(f.PreContext), PostContext: stringsOf(f.PostContext), InApp: f.InApp.ptr(),
			InstructionAddr: address(f.InstructionAddr), Symbol: string(f.Symbol), Platform: string(f.Platform),
			Lineno: uint32(f.Lineno.positive()), Colno: uint32(f.Colno.positive()),
		}
		if len(f.Vars) > 0 {
			fr.Vars = stringMap(f.Vars)
		}
		out.Frames = append(out.Frames, fr)
	}
	if len(st.Registers) > 0 {
		out.Registers = stringMap(st.Registers)
	}
	return out
}

func convertRequest(r *request) *ingestv1.Request {
	out := &ingestv1.Request{Method: string(r.Method), Url: string(r.URL), Fragment: string(r.Fragment)}
	switch q := rawString(r.QueryString); {
	case q != "":
		out.QueryString = strings.TrimPrefix(q, "?")
	default:
		var parts []string
		for k, v := range pairsOrdered(r.QueryString) {
			for _, one := range listValue(v) {
				parts = append(parts, k+"="+anyString(one))
			}
		}
		out.QueryString = strings.Join(parts, "&")
	}
	for name, value := range pairsOrdered(r.Headers) {
		// PHP sends every header as a list of values.
		var values []string
		for _, one := range listValue(value) {
			values = append(values, anyString(one))
		}
		out.Headers = append(out.Headers, &ingestv1.Header{Name: name, Value: strings.Join(values, ", ")})
	}
	if c := rawString(r.Cookies); c != "" {
		out.Cookies = map[string]string{}
		for _, part := range strings.Split(c, ";") {
			k, v, _ := strings.Cut(strings.TrimSpace(part), "=")
			if k != "" {
				out.Cookies[k] = v
			}
		}
	} else if m := pairs(r.Cookies); len(m) > 0 {
		out.Cookies = m
	}
	var body jsonText
	_ = body.UnmarshalJSON(r.Data)
	out.Body, out.BodySize = string(body), int64(len(body))
	if len(r.Env) > 0 {
		out.Env = stringMap(r.Env)
		out.RemoteAddr = out.Env["REMOTE_ADDR"]
	}
	return out
}

func convertUser(u map[string]any) *ingestv1.User {
	out := &ingestv1.User{
		Id: anyString(u["id"]), Username: anyString(u["username"]), Email: anyString(u["email"]),
		Name: anyString(u["name"]), IpAddress: anyString(u["ip_address"]), Segment: anyString(u["segment"]),
	}
	if g, ok := u["geo"].(map[string]any); ok {
		out.Geo = &ingestv1.Geo{CountryCode: anyString(g["country_code"]), Region: anyString(g["region"]), City: anyString(g["city"])}
	}
	attrs := map[string]string{}
	for k, v := range u {
		switch k {
		case "id", "username", "email", "name", "ip_address", "segment", "geo":
		default:
			attrs[k] = anyString(v)
		}
	}
	if data, ok := u["data"].(map[string]any); ok {
		delete(attrs, "data")
		for k, v := range data {
			attrs[k] = anyString(v)
		}
	}
	if len(attrs) > 0 {
		out.Attributes = attrs
	}
	return out
}

// knownContextFields lists the fields izci models for each well-known
// context type; anything else an SDK sends is kept under Contexts.custom with
// the context's name, so that no reported detail is lost.
var knownContextFields = map[string][]string{
	"device": {"name", "family", "model", "model_id", "manufacturer", "brand", "arch", "device_type", "orientation",
		"simulator", "charging", "online", "battery_level", "processor_count", "cpu_description", "processor_frequency",
		"memory_size", "free_memory", "usable_memory", "low_memory", "storage_size", "free_storage", "screen_resolution",
		"screen_width_pixels", "screen_height_pixels", "screen_density", "screen_dpi", "boot_time"},
	"os":             {"name", "version", "build", "kernel_version", "raw_description", "rooted"},
	"client_os":      {"name", "version", "build", "kernel_version", "raw_description", "rooted"},
	"runtime":        {"name", "version", "build", "raw_description"},
	"browser":        {"name", "version"},
	"app":            {"app_identifier", "app_name", "app_version", "app_build", "app_memory", "in_foreground", "app_start_time"},
	"gpu":            {"name", "vendor_name", "memory_size", "api_type", "driver_version"},
	"culture":        {"locale", "timezone", "calendar", "is_24_hour_format"},
	"trace":          {"trace_id", "span_id", "parent_span_id", "op", "status"},
	"response":       {"status_code", "body_size"},
	"cloud_resource": {"cloud.provider", "cloud.region", "cloud.availability_zone", "cloud.account.id", "host.id", "cloud.platform"},
	// .NET reports CultureInfo.CurrentCulture as "Current Culture".
	"current culture": {"name", "calendar"},
}

// leftover returns the fields of m that the context type does not model,
// without empty values.
func leftover(typ string, m map[string]any) map[string]any {
	known := knownContextFields[typ]
	out := map[string]any{}
	for k, v := range m {
		if k == "type" || slices.Contains(known, k) || v == nil || v == "" {
			continue
		}
		out[k] = v
	}
	return out
}

func convertContexts(ctxs map[string]json.RawMessage, ev *ingestv1.Event) *ingestv1.Contexts {
	if len(ctxs) == 0 {
		return nil
	}
	out := &ingestv1.Contexts{}
	custom := map[string]*structpb.Struct{}
	for name, raw := range ctxs {
		var m map[string]any
		if unmarshalObject(raw, &m) != nil {
			continue
		}
		typ := strings.ToLower(anyString(m["type"]))
		if typ == "" {
			typ = strings.ToLower(name)
		}
		if len(leftover("", m)) == 0 {
			continue // {} or only a type
		}
		if _, known := knownContextFields[typ]; known {
			if rest := leftover(typ, m); len(rest) > 0 {
				if st, err := structpb.NewStruct(jsonSafe(rest)); err == nil {
					custom[name] = st
				}
			}
		}
		switch typ {
		case "device":
			out.Device = convertDevice(m)
		case "os", "client_os":
			if typ == "os" || out.Os == nil {
				out.Os = &ingestv1.OsContext{Name: str(m, "name"), Version: str(m, "version"), Build: str(m, "build"),
					KernelVersion: str(m, "kernel_version"), RawDescription: str(m, "raw_description"), Rooted: boolPtr(m, "rooted")}
			}
		case "runtime":
			out.Runtime = &ingestv1.RuntimeContext{Name: str(m, "name"), Version: str(m, "version"), Build: str(m, "build"), RawDescription: str(m, "raw_description")}
		case "browser":
			out.Browser = &ingestv1.BrowserContext{Name: str(m, "name"), Version: str(m, "version")}
		case "app":
			a := &ingestv1.AppContext{Id: str(m, "app_identifier"), Name: str(m, "app_name"), Version: str(m, "app_version"),
				Build: str(m, "app_build"), MemoryBytes: uint64(num(m, "app_memory")), InForeground: boolPtr(m, "in_foreground")}
			if t, ok := parseTime(rawOf(m["app_start_time"])); ok {
				a.StartTime = timestamppb.New(t)
			}
			out.App = a
		case "gpu":
			out.Gpu = &ingestv1.GpuContext{Name: str(m, "name"), VendorName: str(m, "vendor_name"),
				MemoryBytes: uint64(num(m, "memory_size")) << 20, ApiType: str(m, "api_type"), DriverVersion: str(m, "driver_version")}
		case "culture":
			c := &ingestv1.CultureContext{Locale: str(m, "locale"), Timezone: str(m, "timezone"), Calendar: str(m, "calendar"),
				Is_24HourFormat: boolPtr(m, "is_24_hour_format")}
			if out.Culture != nil && c.Timezone == "" {
				c.Timezone = out.Culture.Timezone
			}
			out.Culture = c
		case "current culture":
			if out.Culture == nil {
				out.Culture = &ingestv1.CultureContext{}
			}
			if out.Culture.Locale == "" {
				out.Culture.Locale = str(m, "name")
			}
			if out.Culture.Calendar == "" {
				out.Culture.Calendar = str(m, "calendar")
			}
		case "trace":
			out.Trace = &ingestv1.TraceContext{TraceId: str(m, "trace_id"), SpanId: str(m, "span_id"),
				ParentSpanId: str(m, "parent_span_id"), Op: str(m, "op"), Status: str(m, "status")}
		case "response":
			if ev.Response == nil {
				ev.Response = &ingestv1.Response{}
			}
			ev.Response.StatusCode = uint32(num(m, "status_code"))
			ev.Response.BodySize = int64(num(m, "body_size"))
		case "cloud_resource":
			out.Cloud = &ingestv1.CloudContext{Provider: str(m, "cloud.provider"), Region: str(m, "cloud.region"),
				AvailabilityZone: str(m, "cloud.availability_zone"), AccountId: str(m, "cloud.account.id"),
				InstanceId: str(m, "host.id"), Platform: str(m, "cloud.platform")}
		case "izci":
			// Consumed by applyIzciMapping.
		default:
			delete(m, "type")
			if st, err := structpb.NewStruct(jsonSafe(m)); err == nil {
				custom[name] = st
			}
		}
	}
	if len(custom) > 0 {
		out.Custom = custom
	}
	if proto.Equal(out, &ingestv1.Contexts{}) {
		return nil
	}
	return out
}

func convertDevice(m map[string]any) *ingestv1.DeviceContext {
	d := &ingestv1.DeviceContext{
		Name: str(m, "name"), Family: str(m, "family"), Model: str(m, "model"), ModelId: str(m, "model_id"),
		Manufacturer: str(m, "manufacturer"), Brand: str(m, "brand"), Arch: str(m, "arch"),
		DeviceType: strings.ToLower(str(m, "device_type")), Orientation: str(m, "orientation"),
		Simulator: boolOf(m, "simulator"), Charging: boolPtr(m, "charging"), Online: boolPtr(m, "online"),
	}
	if v, ok := m["battery_level"]; ok {
		f := float32(toFloat(v))
		d.BatteryLevel = &f
	}
	if c := num(m, "processor_count"); c > 0 || str(m, "cpu_description") != "" {
		d.Cpu = &ingestv1.CpuInfo{Count: uint32(c), Model: str(m, "cpu_description"), FrequencyMhz: toFloat(m["processor_frequency"])}
	}
	if total := num(m, "memory_size"); total > 0 || num(m, "free_memory") > 0 {
		d.Memory = &ingestv1.MemoryInfo{TotalBytes: uint64(total), FreeBytes: uint64(num(m, "free_memory")),
			AvailableBytes: uint64(num(m, "usable_memory")), LowMemory: boolOf(m, "low_memory")}
		if total > 0 && d.Memory.AvailableBytes > 0 {
			used := 100 * (1 - float64(d.Memory.AvailableBytes)/float64(total))
			d.Memory.UsedPercent = &used
		}
	}
	if total := num(m, "storage_size"); total > 0 {
		d.Storage = &ingestv1.StorageInfo{TotalBytes: uint64(total), FreeBytes: uint64(num(m, "free_storage"))}
	}
	if res := str(m, "screen_resolution"); res != "" || num(m, "screen_width_pixels") > 0 {
		s := &ingestv1.ScreenInfo{Density: toFloat(m["screen_density"]), Dpi: uint32(num(m, "screen_dpi")),
			WidthPixels: uint32(num(m, "screen_width_pixels")), HeightPixels: uint32(num(m, "screen_height_pixels"))}
		if w, h, ok := strings.Cut(res, "x"); ok {
			wi, _ := strconv.Atoi(strings.TrimSpace(w))
			hi, _ := strconv.Atoi(strings.TrimSpace(h))
			s.WidthPixels, s.HeightPixels = uint32(wi), uint32(hi)
		}
		d.Screen = s
	}
	if t, ok := parseTime(rawOf(m["boot_time"])); ok {
		d.BootTime = timestamppb.New(t)
	}
	return d
}

// ── helpers ──────────────────────────────────────────────────────────────

// listOf decodes {"values":[…]}, […] or a single object. Entries that are
// not objects are skipped.
func listOf[T any](raw json.RawMessage) []T {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	entries := []json.RawMessage{raw}
	if raw[0] == '[' {
		entries = nil
		_ = unmarshal(raw, &entries)
	} else {
		var obj map[string]json.RawMessage
		if unmarshalObject(raw, &obj) != nil || len(obj) == 0 {
			return nil
		}
		if values, ok := obj["values"]; ok {
			entries = nil
			_ = unmarshal(values, &entries)
		}
	}
	var list []T
	for _, e := range entries {
		var v T
		if unmarshalObject(e, &v) == nil {
			list = append(list, v)
		}
	}
	return list
}

// message builds the event message from "message" (text or a log entry) and
// "logentry".
func message(raw json.RawMessage, le *logEntry) *ingestv1.Message {
	m := &ingestv1.Message{}
	var obj logEntry
	if unmarshalObject(raw, &obj) == nil {
		le = mergeLogEntry(le, &obj)
	} else {
		var s text
		_ = s.UnmarshalJSON(raw)
		m.Formatted = string(s)
	}
	if le != nil {
		params := logParams(le.Params)
		for _, p := range params {
			if p.name != "" {
				m.Params = append(m.Params, p.name+"="+p.value)
			} else {
				m.Params = append(m.Params, p.value)
			}
		}
		m.Template = string(le.Message)
		if m.Formatted == "" {
			m.Formatted = string(le.Formatted)
		}
		if m.Formatted == "" {
			m.Formatted = formatTemplate(m.Template, params)
		}
	}
	if m.Formatted == "" && m.Template == "" {
		return nil
	}
	return m
}

func mergeLogEntry(a, b *logEntry) *logEntry {
	if a == nil {
		return b
	}
	if a.Formatted == "" {
		a.Formatted = b.Formatted
	}
	if a.Message == "" {
		a.Message = b.Message
	}
	if len(a.Params) == 0 {
		a.Params = b.Params
	}
	return a
}

// logParam is a message parameter; name is set for named placeholders.
type logParam struct{ name, value string }

// logParams reads the parameters of a log entry: a list, or an object as
// Python's logger.error("%(id)s", {"id": 7}) sends it.
func logParams(raw json.RawMessage) []logParam {
	raw = bytes.TrimSpace(raw)
	var out []logParam
	if len(raw) > 0 && raw[0] == '[' {
		var list []any
		_ = unmarshal(raw, &list)
		for _, v := range list {
			out = append(out, logParam{value: anyString(v)})
		}
		return out
	}
	for k, v := range pairsOrdered(raw) {
		out = append(out, logParam{name: k, value: anyString(v)})
	}
	return out
}

// rePlaceholder matches printf (%s, %(name)s) and brace ({}, {0}, {name})
// placeholders.
var rePlaceholder = regexp.MustCompile(`%%|%(?:\((\w+)\))?[-+#0]*\d*(?:\.\d+)?[a-zA-Z]|\{(\w*)\}`)

// Bounds of formatTemplate, so that a small request cannot ask for a huge
// message: messages are cut to a few KiB later anyway.
const (
	maxFormatTemplate = 16 << 10
	maxFormatParams   = 100
	maxFormatParam    = 1 << 10
)

// formatTemplate fills a message template with its parameters, for SDKs that
// leave this to the server (Sentry.parameterize in JavaScript). Placeholders
// without a parameter stay as they are.
func formatTemplate(template string, params []logParam) string {
	if len(params) == 0 || len(template) > maxFormatTemplate {
		return template
	}
	params = slices.Clone(params[:min(len(params), maxFormatParams)])
	for i, p := range params {
		if len(p.value) > maxFormatParam {
			params[i].value = strings.ToValidUTF8(p.value[:maxFormatParam], "") + "…"
		}
	}
	next := 0
	return rePlaceholder.ReplaceAllStringFunc(template, func(ph string) string {
		if ph == "%%" {
			return "%"
		}
		sub := rePlaceholder.FindStringSubmatch(ph)
		key := sub[1] + sub[2]
		if key == "" {
			if next++; next <= len(params) {
				return params[next-1].value
			}
			return ph
		}
		if i, err := strconv.Atoi(key); err == nil && i < len(params) {
			return params[i].value
		}
		for _, p := range params {
			if p.name == key {
				return p.value
			}
		}
		return ph
	})
}

// pairs decodes {"k":"v"} or [["k","v"], …] into a map.
func pairs(raw json.RawMessage) map[string]string {
	out := map[string]string{}
	for k, v := range pairsOrdered(raw) {
		out[k] = anyString(v)
	}
	return out
}

// pairsOrdered yields key/value pairs in document order.
func pairsOrdered(raw json.RawMessage) iter.Seq2[string, any] {
	return func(yield func(string, any) bool) {
		raw := bytes.TrimSpace(raw)
		if len(raw) == 0 {
			return
		}
		switch raw[0] {
		case '[':
			var list [][]any
			_ = unmarshal(raw, &list)
			for _, p := range list {
				if len(p) == 2 && !yield(anyString(p[0]), p[1]) {
					return
				}
			}
		case '{':
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.UseNumber()
			if _, err := dec.Token(); err != nil {
				return
			}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return
				}
				var v any
				if dec.Decode(&v) != nil {
					return
				}
				if !yield(anyString(kt), v) {
					return
				}
			}
		}
	}
}

// listValue returns the entries of a list, or v itself as the only one.
func listValue(v any) []any {
	if list, ok := v.([]any); ok {
		return list
	}
	return []any{v}
}

func rawString(raw json.RawMessage) string {
	if len(raw) == 0 || raw[0] != '"' {
		return ""
	}
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

func rawOf(v any) json.RawMessage {
	if v == nil {
		return nil
	}
	b, _ := json.Marshal(v)
	return b
}

// parseTime accepts RFC 3339 strings (with or without zone) and Unix
// seconds as numbers. Times outside the years 1970 to 9999, such as .NET's
// DateTimeOffset.MinValue, count as absent.
func parseTime(raw json.RawMessage) (time.Time, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return time.Time{}, false
	}
	if raw[0] == '"' {
		s := rawString(raw)
		for _, layout := range timeLayouts {
			if t, err := time.Parse(layout, s); err == nil {
				return t.UTC(), t.Unix() > 0 && t.Unix() < maxUnixTime
			}
		}
		raw = json.RawMessage(s)
	}
	f, err := strconv.ParseFloat(string(raw), 64)
	if err != nil || !(f > 0 && f < maxUnixTime) {
		return time.Time{}, false
	}
	return unixFloat(f), true
}

// timeLayouts are the text formats of timestamps; each also takes a fraction
// after the seconds.
var timeLayouts = []string{
	time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04:05Z0700",
	"2006-01-02 15:04:05", "2006-01-02 15:04:05Z07:00",
}

// maxUnixTime is the year 10000, the end of what protobuf timestamps hold.
const maxUnixTime = 253402300800

func unixFloat(f float64) time.Time {
	sec, frac := math.Modf(f)
	return time.Unix(int64(sec), int64(frac*1e9)).UTC()
}

// level maps a level name, or a Python logging number as legacy clients send
// it.
func level(s string) ingestv1.Level {
	switch strings.ToLower(s) {
	case "fatal", "critical", "50":
		return ingestv1.Level_LEVEL_FATAL
	case "error", "40":
		return ingestv1.Level_LEVEL_ERROR
	case "warning", "warn", "30":
		return ingestv1.Level_LEVEL_WARNING
	case "info", "log", "20":
		return ingestv1.Level_LEVEL_INFO
	case "debug", "10":
		return ingestv1.Level_LEVEL_DEBUG
	}
	return ingestv1.Level_LEVEL_UNSPECIFIED
}

// sdkPlatforms maps Sentry SDK name prefixes to platforms, for SDKs that
// report a generic platform ("other", "native") or none.
var sdkPlatforms = []struct{ prefix, platform string }{
	{"sentry.dart", "dart"},
	{"sentry.rust", "rust"},
	{"sentry.dotnet", "dotnet"},
	{"sentry.unity", "dotnet"},
	{"sentry.javascript", "javascript"}, // before "sentry.java", its prefix
	{"sentry.java", "java"},
	{"sentry.kotlin", "kotlin"},
	{"sentry.cocoa", "cocoa"},
	{"sentry.python", "python"},
	{"sentry.go", "go"},
	{"sentry.php", "php"},
	{"sentry.ruby", "ruby"},
	{"sentry.elixir", "elixir"},
}

// platform maps Sentry platform names onto izci's well-known values.
func platform(p string, sdk *sdkInfo) string {
	p = strings.ToLower(p)
	name := ""
	if sdk != nil {
		name = strings.ToLower(string(sdk.Name))
	}
	if (p == "" || p == "other" || p == "native") && name != "" {
		for _, sp := range sdkPlatforms {
			if strings.HasPrefix(name, sp.prefix) {
				p = sp.platform
				break
			}
		}
	}
	switch p {
	case "csharp", "dotnet":
		return "dotnet"
	case "javascript":
		if strings.Contains(name, "node") || strings.Contains(name, "nestjs") || strings.Contains(name, "bun") {
			return "node"
		}
		return "javascript"
	case "node":
		return "node"
	case "go", "python", "java", "php", "ruby", "elixir", "rust", "native", "dart", "cocoa", "objc", "kotlin":
		return p
	case "flutter":
		return "dart"
	}
	if p == "" {
		return ""
	}
	return p
}

func str(m map[string]any, k string) string { return anyString(m[k]) }

func num(m map[string]any, k string) int64 {
	switch v := m[k].(type) {
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return i
		}
		f, _ := v.Float64()
		return int64(f)
	case float64:
		return int64(v)
	case string:
		i, _ := strconv.ParseInt(v, 10, 64)
		return i
	}
	return 0
}

func toFloat(v any) float64 {
	switch x := v.(type) {
	case json.Number:
		f, _ := x.Float64()
		return f
	case float64:
		return x
	case string:
		f, _ := strconv.ParseFloat(x, 64)
		return f
	}
	return 0
}

func boolOf(m map[string]any, k string) bool {
	b, _ := m[k].(bool)
	return b
}

func boolPtr(m map[string]any, k string) *bool {
	if b, ok := m[k].(bool); ok {
		return &b
	}
	return nil
}

// anyString renders a JSON value as text (objects and arrays as JSON).
func anyString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		return strconv.FormatBool(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

func stringMap(m map[string]any) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = anyString(v)
	}
	return out
}

// jsonSafe converts json.Number values so structpb accepts the map.
func jsonSafe(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = jsonSafeValue(v)
	}
	return out
}

func jsonSafeValue(v any) any {
	switch x := v.(type) {
	case json.Number:
		// Struct numbers are doubles: whole numbers they cannot hold exactly
		// (64-bit ids) and numbers out of range are kept as text.
		f, err := x.Float64()
		if whole := !strings.ContainsAny(x.String(), ".eE"); err != nil || (whole && math.Abs(f) > 1<<53-1) {
			return x.String()
		}
		return f
	case map[string]any:
		return jsonSafe(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = jsonSafeValue(item)
		}
		return out
	}
	return v
}
