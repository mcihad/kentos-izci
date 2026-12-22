package uptime

import (
	"context"
	"log/slog"
	"net"
	"sync"
	"time"
)

// Reference tells izci's own connection problems from outages: when a check
// cannot connect, it tries a few well-known addresses. Only a connection is
// opened, nothing is sent.
type Reference struct {
	addresses []string
	log       *slog.Logger
	dial      func(ctx context.Context, network, address string) (net.Conn, error)

	// fresh is how long an answer is reused.
	fresh time.Duration

	mu sync.Mutex
	// reached is set once an address answered. Until then (a firewall that
	// lets nothing but the checked addresses through) the test says nothing.
	reached bool
	warned  bool
	at      time.Time
	online  bool
}

// NewReference creates the test; without addresses it always reports a
// working connection.
func NewReference(addresses []string, log *slog.Logger) *Reference {
	d := &net.Dialer{Timeout: 5 * time.Second}
	return &Reference{addresses: addresses, log: log, dial: d.DialContext, fresh: 10 * time.Second}
}

// primeEvery is how often addresses that never answered are tried again.
const primeEvery = 10 * time.Minute

// Prime finds out whether the addresses can be reached at all, so that the
// first failure can already be judged. It does nothing once they were.
func (r *Reference) Prime(ctx context.Context) {
	if r == nil || len(r.addresses) == 0 {
		return
	}
	r.mu.Lock()
	need := !r.reached && time.Since(r.at) > primeEvery
	r.mu.Unlock()
	if need {
		r.Offline(ctx)
	}
}

// Offline reports whether izci itself seems to have lost its connection. The
// answer is kept for a few seconds: when that happens every check fails.
func (r *Reference) Offline(ctx context.Context) bool {
	if r == nil || len(r.addresses) == 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.at) > r.fresh {
		online := r.test(ctx)
		if ctx.Err() != nil {
			return false
		}
		if online != r.online && r.reached {
			r.log.Warn("uptime: izci's own internet connection changed", slog.Bool("online", online))
		}
		r.online, r.at = online, time.Now()
		r.reached = r.reached || online
	}
	if !r.reached {
		if !r.warned {
			r.warned = true
			r.log.Warn("uptime: no reference address can be reached, so outages cannot be told from izci's own connection problems; "+
				"set UPTIME_REFERENCE_ADDRESSES", slog.Any("addresses", r.addresses))
		}
		return false
	}
	return !r.online
}

// Reached notes that a request to a public address succeeded. When the
// references did not answer before it began, they say nothing about izci's
// connection (a firewall blocks them now) and are ignored until they answer
// again.
func (r *Reference) Reached(began time.Time) {
	if r == nil || len(r.addresses) == 0 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.reached && !r.online && began.After(r.at) {
		r.reached = false
	}
}

func (r *Reference) test(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	results := make(chan bool, len(r.addresses))
	for _, a := range r.addresses {
		go func() {
			conn, err := r.dial(ctx, "tcp", a)
			if err == nil {
				_ = conn.Close()
			}
			results <- err == nil
		}()
	}
	for range r.addresses {
		if <-results {
			return true
		}
	}
	return false
}
