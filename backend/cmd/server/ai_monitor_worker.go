package main

import (
	"context"
	"log"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func runAIMonitorWorker(ctx context.Context, st *store.Store) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		cycle, cancel := context.WithTimeout(ctx, 10*time.Second)
		_, e := st.RunDueAIMonitors(cycle, 25)
		cancel()
		if e != nil && ctx.Err() == nil {
			log.Print("AI monitor cycle incomplete")
		}
		cycle, cancel = context.WithTimeout(ctx, 10*time.Second)
		e = st.MaintainDefense(cycle)
		cancel()
		if e != nil && ctx.Err() == nil {
			log.Print("AI defense maintenance incomplete")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
