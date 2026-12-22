package uptime

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/text/encoding/charmap"

	"github.com/mcihad/kentos-izci/internal/netguard"
	"github.com/mcihad/kentos-izci/internal/version"
)

// Why a request failed (uptime_results.reason, izci.api.v1.UptimeReason).
const (
	ReasonDNS          = "dns"           // the host name does not resolve
	ReasonRefused      = "refused"       // the server refused the connection
	ReasonConnect      = "connect"       // no connection for another reason
	ReasonTimeout      = "timeout"       // no answer in time
	ReasonCertExpired  = "tls_expired"   // the certificate expired or is not valid yet
	ReasonCertHost     = "tls_host"      // the certificate is for another host
	ReasonCertUntrust  = "tls_untrusted" // nobody known signed the certificate
	ReasonTLS          = "tls"           // another TLS error
	ReasonStatus       = "status"        // an unexpected status code
	ReasonText         = "text"          // the expected text is missing
	ReasonRedirects    = "redirects"     // too many redirects
	ReasonProtocol     = "protocol"      // the answer is not valid HTTP
	ReasonBlocked      = "blocked"       // the address is in a network checks may not reach
	maxRedirects       = 5
	maxBody            = 2 << 20
	maxResponseHeaders = 64 << 10
)

// network reports whether a reason can come from izci's own connection
// rather than from the address.
func network(reason string) bool {
	return reason == ReasonDNS || reason == ReasonConnect || reason == ReasonTimeout
}

// Target is what one request checks.
type Target struct {
	URL    string
	Method string
	// Status holds the codes that count as up.
	Status StatusSet
	// Text the page must contain; empty accepts any page.
	Text    string
	Timeout time.Duration
}

// Result of a request.
type Result struct {
	OK     bool
	Reason string
	// StatusCode of the last answer, 0 when there was none.
	StatusCode int
	// Latency is the time until the answer began, redirects included; set
	// when there was an answer.
	Latency time.Duration
	// Certificate of the address; nil without TLS.
	Certificate *Certificate
	// Private is set when the address is in an allowed private network.
	Private bool
}

// Certificate is when a certificate is valid.
type Certificate struct{ From, Until time.Time }

// warnBefore is how long before its end a certificate needs attention: 14
// days, less for certificates that never live long.
func (c Certificate) warnBefore() time.Duration {
	return min(certificateWarning, c.Until.Sub(c.From)/4)
}

// StatusSet is a set of HTTP status codes and ranges.
type StatusSet [][2]int

// DefaultStatus accepts successful answers.
const DefaultStatus = "200-299"

// ParseStatusSet reads codes and ranges, e.g. "200-299,401"; an empty text
// means DefaultStatus.
func ParseStatusSet(raw string) (StatusSet, error) {
	if strings.TrimSpace(raw) == "" {
		raw = DefaultStatus
	}
	var out StatusSet
	for part := range strings.SplitSeq(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		from, to, ranged := strings.Cut(part, "-")
		lo, err := strconv.Atoi(strings.TrimSpace(from))
		hi := lo
		if err == nil && ranged {
			hi, err = strconv.Atoi(strings.TrimSpace(to))
		}
		if err != nil || lo < 100 || hi > 599 || lo > hi {
			return nil, fmt.Errorf("%q is not a status code or range between 100 and 599", part)
		}
		out = append(out, [2]int{lo, hi})
	}
	if len(out) == 0 || len(out) > 20 {
		return nil, errors.New("between 1 and 20 status codes or ranges are allowed")
	}
	slices.SortFunc(out, func(a, b [2]int) int { return a[0] - b[0] })
	return out, nil
}

// Contains reports whether the set has a code.
func (s StatusSet) Contains(code int) bool {
	return slices.ContainsFunc(s, func(r [2]int) bool { return r[0] <= code && code <= r[1] })
}

func (s StatusSet) String() string {
	parts := make([]string, len(s))
	for i, r := range s {
		if parts[i] = strconv.Itoa(r[0]); r[1] != r[0] {
			parts[i] += "-" + strconv.Itoa(r[1])
		}
	}
	return strings.Join(parts, ",")
}

// ValidateURL checks an address somebody entered and returns it normalized.
func ValidateURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return "", errors.New("not an absolute URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("the URL must start with http:// or https://")
	}
	if u.User != nil {
		return "", errors.New("the URL must not contain a user name or password")
	}
	u.Fragment, u.RawFragment = "", ""
	return u.String(), nil
}

var (
	errBlocked   = errors.New("the address is in a network uptime checks may not reach")
	errRedirects = errors.New("too many redirects")
)

// Prober makes the requests.
type Prober struct {
	networks []netip.Prefix
	client   *http.Client
}

type traceKey struct{}

// trace collects what the dialer sees of one request.
type trace struct{ private atomic.Bool }

// NewProber creates a prober that reaches public addresses and the given
// private networks. Every connection is checked when dialing, after DNS
// resolution and for every redirect, and no proxy is used: behind a proxy
// the check would not see the address.
func NewProber(networks []netip.Prefix) *Prober {
	p := &Prober{networks: networks}
	dialer := &net.Dialer{Timeout: 30 * time.Second, ControlContext: func(ctx context.Context, _, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		ip, err := netip.ParseAddr(host)
		if err != nil {
			return err
		}
		if !netguard.Allowed(ip.WithZone(""), networks) {
			return errBlocked
		}
		if t, ok := ctx.Value(traceKey{}).(*trace); ok && !netguard.Public(ip) {
			t.private.Store(true)
		}
		return nil
	}}
	p.client = &http.Client{
		Transport: &http.Transport{
			DialContext: dialer.DialContext,
			// Every request connects anew: that is part of what is checked.
			DisableKeepAlives:      true,
			ForceAttemptHTTP2:      true,
			TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12},
			MaxResponseHeaderBytes: maxResponseHeaders,
		},
	}
	return p
}

// Allows reports whether checks may reach an address given as an IP.
func (p *Prober) Allows(ip netip.Addr) bool { return netguard.Allowed(ip, p.networks) }

// Probe requests a target once. Nothing of the answer is kept but what
// Result says.
func (p *Prober) Probe(ctx context.Context, t Target) Result {
	tr := &trace{}
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, traceKey{}, tr), t.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, t.Method, t.URL, nil)
	if err != nil {
		return Result{Reason: ReasonProtocol}
	}
	req.Header.Set("User-Agent", "izci-uptime/"+version.Get().Version)
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Cache-Control", "no-cache")

	client := *p.client
	client.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		// A redirect that is itself the expected answer is not followed.
		if next.Response != nil && t.Status.Contains(next.Response.StatusCode) {
			return http.ErrUseLastResponse
		}
		if len(via) > maxRedirects {
			return errRedirects
		}
		return nil
	}
	start := time.Now()
	res, err := client.Do(req)
	latency := time.Since(start)
	if err != nil {
		r := Result{Reason: classify(err), Private: tr.private.Load()}
		// An expired certificate is worth its date.
		var invalid *tls.CertificateVerificationError
		if errors.As(err, &invalid) && len(invalid.UnverifiedCertificates) > 0 {
			r.Certificate = validity(invalid.UnverifiedCertificates[0])
		}
		return r
	}
	defer res.Body.Close()
	r := Result{StatusCode: res.StatusCode, Latency: latency, Private: tr.private.Load()}
	if res.TLS != nil && len(res.TLS.PeerCertificates) > 0 {
		r.Certificate = validity(res.TLS.PeerCertificates[0])
	}
	if !t.Status.Contains(res.StatusCode) {
		r.Reason = ReasonStatus
		return r
	}
	if t.Text != "" && t.Method != http.MethodHead {
		body, err := io.ReadAll(io.LimitReader(res.Body, maxBody))
		if !contains(body, t.Text) {
			if r.Reason = ReasonText; err != nil {
				r.Reason = classify(err)
			}
			return r
		}
	}
	r.OK = true
	return r
}

func validity(c *x509.Certificate) *Certificate {
	return &Certificate{From: c.NotBefore, Until: c.NotAfter}
}

// contains looks for text in a page. Older Turkish sites are written in
// windows-1254 rather than UTF-8.
func contains(body []byte, text string) bool {
	if bytes.Contains(body, []byte(text)) {
		return true
	}
	old, err := charmap.Windows1254.NewEncoder().String(text)
	return err == nil && old != text && bytes.Contains(body, []byte(old))
}

// classify names the reason of a failed request.
func classify(err error) string {
	var (
		dns      *net.DNSError
		invalid  x509.CertificateInvalidError
		host     x509.HostnameError
		record   tls.RecordHeaderError
		alert    tls.AlertError
		verify   *tls.CertificateVerificationError
		netErr   net.Error
		opErr    *net.OpError
		timedOut = errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout())
	)
	switch {
	case errors.Is(err, errBlocked):
		return ReasonBlocked
	case errors.Is(err, errRedirects):
		return ReasonRedirects
	case errors.As(err, &dns):
		return ReasonDNS
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		return ReasonCertExpired
	case errors.As(err, &host):
		return ReasonCertHost
	case errors.As(err, &verify):
		// The type of the error inside depends on the operating system.
		return ReasonCertUntrust
	case errors.As(err, &record), errors.As(err, &alert), errors.Is(err, http.ErrSchemeMismatch):
		return ReasonTLS
	case timedOut:
		return ReasonTimeout
	case errors.Is(err, syscall.ECONNREFUSED):
		return ReasonRefused
	case errors.As(err, &opErr) && opErr.Op == "dial":
		return ReasonConnect
	case strings.Contains(err.Error(), "tls: "):
		return ReasonTLS
	}
	return ReasonProtocol
}
