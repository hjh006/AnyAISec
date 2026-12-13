package main

import (
	"context"
	"log"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func runDiscoveryWorker(ctx context.Context, st *store.Store) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		cycle, cancel := context.WithTimeout(ctx, 10*time.Second)
		_, err := st.ExpireDiscoveryClaims(cycle, 25)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Print("discovery lease recovery failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
