package uptime_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"fmt"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/mcihad/kentos-izci/internal/uptime"
)

var loopback = []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}

func probe(t *testing.T, p *uptime.Prober, url string, change func(*uptime.Target)) uptime.Result {
	t.Helper()
	set, err := uptime.ParseStatusSet("")
	if err != nil {
		t.Fatal(err)
	}
	target := uptime.Target{URL: url, Method: http.MethodGet, Status: set, Timeout: 5 * time.Second}
	if change != nil {
		change(&target)
	}
	return p.Probe(context.Background(), target)
}

// unknownHost never resolves: its label is longer than names may be, so it
// fails without asking a server. Some networks answer every unknown name,
// "….invalid" too, with an address of their own.
var unknownHost = "http://" + strings.Repeat("yok", 22) + ".invalid/"

func TestProbe(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/ok", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "<h1>Açık</h1> şehir") })
	// "Çağrı" in windows-1254.
	mux.HandleFunc("/eski", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte{0xC7, 'a', 0xF0, 'r', 0xFD}) })
	mux.HandleFunc("/bakim", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	mux.HandleFunc("/yavas", func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	})
	mux.HandleFunc("/giris", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/ok", http.StatusFound) })
	mux.HandleFunc("/dongu", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/dongu", http.StatusFound) })
	mux.HandleFunc("/ic-ag", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data", http.StatusFound)
	})
	mux.HandleFunc("/bozuk", func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_, _ = conn.Write([]byte("merhaba\r\n\r\n"))
			_ = conn.Close()
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refused := "http://" + closed.Addr().String()
	_ = closed.Close()

	p := uptime.NewProber(loopback)
	accept := func(raw string) func(*uptime.Target) {
		return func(t *uptime.Target) { t.Status, _ = uptime.ParseStatusSet(raw) }
	}
	text := func(s string) func(*uptime.Target) { return func(t *uptime.Target) { t.Text = s } }
	for _, tc := range []struct {
		name, url string
		change    func(*uptime.Target)
		reason    string
		status    int
	}{
		{"up", srv.URL + "/ok", nil, "", 200},
		{"head", srv.URL + "/ok", func(t *uptime.Target) { t.Method = http.MethodHead }, "", 200},
		{"text found", srv.URL + "/ok", text("şehir"), "", 200},
		{"text missing", srv.URL + "/ok", text("Kapalı"), uptime.ReasonText, 200},
		{"windows-1254 page", srv.URL + "/eski", text("Çağrı"), "", 200},
		{"wrong status", srv.URL + "/bakim", nil, uptime.ReasonStatus, 503},
		{"status that is expected", srv.URL + "/bakim", accept("503"), "", 503},
		{"slow", srv.URL + "/yavas", func(t *uptime.Target) { t.Timeout = 200 * time.Millisecond }, uptime.ReasonTimeout, 0},
		{"redirect followed", srv.URL + "/giris", nil, "", 200},
		{"redirect expected", srv.URL + "/giris", accept("302"), "", 302},
		{"redirect loop", srv.URL + "/dongu", nil, uptime.ReasonRedirects, 0},
		{"redirect to a metadata service", srv.URL + "/ic-ag", nil, uptime.ReasonBlocked, 0},
		{"not http", srv.URL + "/bozuk", nil, uptime.ReasonProtocol, 0},
		{"refused", refused, nil, uptime.ReasonRefused, 0},
		{"unknown host", unknownHost, nil, uptime.ReasonDNS, 0},
		{"other private network", "http://10.255.255.1/", nil, uptime.ReasonBlocked, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := probe(t, p, tc.url, tc.change)
			if r.OK != (tc.reason == "") || r.Reason != tc.reason || r.StatusCode != tc.status {
				t.Fatalf("result: %+v", r)
			}
			if (r.StatusCode != 0) != (r.Latency > 0) {
				t.Fatalf("latency: %+v", r)
			}
		})
	}
	if r := probe(t, p, srv.URL+"/ok", nil); !r.Private || r.Certificate != nil {
		t.Fatalf("loopback is a private network without TLS: %+v", r)
	}
	// Nothing private is reached by default, whatever the name says.
	for _, u := range []string{srv.URL + "/ok", strings.Replace(srv.URL, "127.0.0.1", "localhost", 1) + "/ok", "http://[::1]:1/"} {
		if r := probe(t, uptime.NewProber(nil), u, nil); r.OK || r.Reason != uptime.ReasonBlocked {
			t.Fatalf("%s must be blocked: %+v", u, r)
		}
	}
}

// certificate signs a certificate for hosts that is valid for the given
// time.
func certificate(t *testing.T, ca *x509.Certificate, caKey *ecdsa.PrivateKey, host string, from, until time.Time) (tls.Certificate, *x509.Certificate, *ecdsa.PrivateKey) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: host}, NotBefore: from, NotAfter: until,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	if ip := net.ParseIP(host); ip != nil {
		tpl.IPAddresses = []net.IP{ip}
	} else {
		tpl.DNSNames = []string{host}
	}
	signer, signKey := ca, caKey
	if ca == nil {
		tpl.IsCA, tpl.BasicConstraintsValid, tpl.KeyUsage = true, true, x509.KeyUsageCertSign
		signer, signKey = tpl, key
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, signer, &key.PublicKey, signKey)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, leaf, key
}

func TestProbeCertificates(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	_, ca, caKey := certificate(t, nil, nil, "test ca", now.Add(-time.Hour), now.Add(100*24*time.Hour))
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	serve := func(host string, from, until time.Time) string {
		cert, _, _ := certificate(t, ca, caKey, host, from, until)
		srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "ok") }))
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
		srv.Config.ErrorLog = slog.NewLogLogger(slog.DiscardHandler, slog.LevelError)
		srv.StartTLS()
		t.Cleanup(srv.Close)
		return srv.URL
	}
	p := uptime.NewProber(loopback)
	p.Trust(pool)
	until := now.Add(60 * 24 * time.Hour)

	valid := serve("127.0.0.1", now.Add(-time.Hour), until)
	if r := probe(t, p, valid, nil); !r.OK || r.Certificate == nil || !r.Certificate.Until.Equal(until) {
		t.Fatalf("valid certificate: %+v", r)
	}
	if r := probe(t, uptime.NewProber(loopback), valid, nil); r.Reason != uptime.ReasonCertUntrust {
		t.Fatalf("unknown authority: %+v", r)
	}
	expired := now.Add(-time.Minute)
	if r := probe(t, p, serve("127.0.0.1", now.Add(-48*time.Hour), expired), nil); r.Reason != uptime.ReasonCertExpired ||
		r.Certificate == nil || !r.Certificate.Until.Equal(expired) {
		t.Fatalf("expired certificate: %+v", r)
	}
	if r := probe(t, p, serve("baska.example.com", now.Add(-time.Hour), until), nil); r.Reason != uptime.ReasonCertHost {
		t.Fatalf("certificate of another host: %+v", r)
	}
	plain := httptest.NewServer(http.NotFoundHandler())
	defer plain.Close()
	if r := probe(t, p, strings.Replace(plain.URL, "http://", "https://", 1), nil); r.Reason != uptime.ReasonTLS {
		t.Fatalf("https to an http server: %+v", r)
	}
}

func TestStatusSet(t *testing.T) {
	set, err := uptime.ParseStatusSet(" 401, 200 - 299 ,")
	if err != nil || set.String() != "200-299,401" {
		t.Fatalf("set: %q %v", set, err)
	}
	for code, want := range map[int]bool{199: false, 200: true, 299: true, 300: false, 401: true, 404: false} {
		if set.Contains(code) != want {
			t.Errorf("Contains(%d) = %v", code, !want)
		}
	}
	for _, bad := range []string{"abc", "99", "600", "299-200", "200-", ",", strings.Repeat("200,", 21)} {
		if set, err := uptime.ParseStatusSet(bad); err == nil {
			t.Errorf("%q must be refused, got %q", bad, set)
		}
	}
}

func TestValidateURL(t *testing.T) {
	if got, err := uptime.ValidateURL(" https://portal.example.com/durum?a=1#ust "); err != nil || got != "https://portal.example.com/durum?a=1" {
		t.Fatalf("normalized: %q %v", got, err)
	}
	for _, bad := range []string{"", "portal.example.com", "ftp://example.com", "https://", "https://ad:parola@example.com/", "file:///etc/passwd", "https://exa mple.com"} {
		if got, err := uptime.ValidateURL(bad); err == nil {
			t.Errorf("%q must be refused, got %q", bad, got)
		}
	}
}

func TestReference(t *testing.T) {
	ctx := context.Background()
	log := slog.New(slog.DiscardHandler)
	if uptime.NewReference(nil, log).Offline(ctx) {
		t.Fatal("without addresses the connection counts as working")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := ln.Addr().String()
	r := uptime.NewReference([]string{address, "127.0.0.1:1"}, log)
	r.Fresh()
	if r.Prime(ctx); r.Offline(ctx) {
		t.Fatal("one reachable address is enough")
	}
	_ = ln.Close()
	if !r.Offline(ctx) {
		t.Fatal("no address answers any more")
	}
	// Something public answers although they do not: they are blocked, not
	// izci's connection gone.
	r.Reached(time.Now())
	if r.Offline(ctx) {
		t.Fatal("references that say nothing must be ignored")
	}

	// Addresses that never answered say nothing either.
	never := uptime.NewReference([]string{address}, log)
	never.Fresh()
	if never.Offline(ctx) {
		t.Fatal("unreachable references must not hide outages")
	}
}
