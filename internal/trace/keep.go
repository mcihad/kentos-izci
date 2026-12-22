package trace

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mcihad/kentos-izci/internal/metrics"
	"github.com/mcihad/kentos-izci/internal/store"
)

const (
	// keepBatch traces are copied per transaction, and at most keepRounds
	// of them per run.
	keepBatch  = 500
	keepRounds = 50
	// lateDelay after the first copy a second one takes the steps that
	// arrived late: phones send when they are online again.
	lateDelay = time.Hour
)

// Keep copies the rows of marked traces to the store that keeps them
// longer.
func (s *Service) Keep(ctx context.Context) error {
	for range keepRounds {
		var n int
		err := s.db.InSystem(ctx, func(tx pgx.Tx) error {
			now := time.Now()
			var err error
			n, err = store.KeepMarkedTraces(ctx, tx, store.KeepWindow{First: now.Add(-s.opt.KeepDelay), Second: now.Add(-s.opt.KeepDelay - lateDelay),
				Since: now.AddDate(0, 0, -s.opt.Days-1), Limit: keepBatch})
			return err
		})
		if err != nil {
			return err
		}
		metrics.TracesKept.Add(n)
		if n < keepBatch {
			return nil
		}
	}
	return nil
}
