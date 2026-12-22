package uptime

import (
	"context"
	"crypto/x509"
	"net/http"
	"time"

	"github.com/mcihad/kentos-izci/internal/store"
)

// Fresh makes every question to the reference addresses ask anew.
func (r *Reference) Fresh() { r.fresh = 0 }

// Trust makes the prober accept certificates signed by pool.
func (p *Prober) Trust(pool *x509.CertPool) {
	p.client.Transport.(*http.Transport).TLSClientConfig.RootCAs = pool
}

// Record applies a result as if the address had answered with it.
func (s *Service) Record(ctx context.Context, c *store.UptimeCheck, r Result, at time.Time) error {
	incidents, err := s.record(ctx, c, r, false, at)
	for _, inc := range incidents {
		if err := s.raise(ctx, inc); err != nil {
			return err
		}
	}
	return err
}
