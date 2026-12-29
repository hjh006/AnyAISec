package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

type retentionJob struct {
	name  string
	limit int64
	prune func(context.Context) (int64, error)
}

// A failed cleaner waits for its next scheduled tick. It must not starve
// independent cleaners or be retried in a hot loop while another has backlog.
func runRetentionCycle(ctx context.Context, jobs []retentionJob) {
	pending := append([]retentionJob(nil), jobs...)
	for len(pending) > 0 && ctx.Err() == nil {
		next := pending[:0]
		for _, job := range pending {
			if ctx.Err() != nil {
				return
			}
			batch, cancel := context.WithTimeout(ctx, 15*time.Second)
			n, err := job.prune(batch)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					slog.Warn("gateway retention cleanup failed", "job", job.name)
				}
			} else if n >= job.limit {
				next = append(next, job)
			}
		}
		pending = next
	}
}

func runGatewayResultMaintenance(ctx context.Context, st *store.Store) {
	jobs := []retentionJob{
		{"results", 500, st.PruneExpiredResults},
		{"aidr_signals", 500, st.PruneExpiredAIDRSignals},
		{"verification", 500, st.PruneExpiredVerifications},
		{"security_work", 500, st.MaintainSecurityWork},
		{"cache", 1000, st.PruneExpiredGatewayCache},
		{"rate_windows", 1000, st.PruneExpiredGatewayRateWindows},
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		runRetentionCycle(ctx, jobs)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
