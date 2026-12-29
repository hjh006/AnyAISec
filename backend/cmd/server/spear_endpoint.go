package main

import (
	"context"
	"log"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/spearedr"
)

// The API and ingest processes never load endpoint registrations or dial
// adapters. Poll each statically bounded route independently, so one offline
// product cannot starve another endpoint's renewal.
func startSpearEDR(ctx context.Context, st *store.Store, path string) error {
	if path == "" {
		return nil
	}
	c, err := spearedr.Load(path)
	if err != nil {
		return err
	}
	for _, r := range c.Routes() {
		go func() {
			ticker := time.NewTicker(2 * time.Second)
			defer ticker.Stop()
			for ctx.Err() == nil {
				cycle, cancel := context.WithTimeout(ctx, 2*time.Second)
				err := st.SyncSpearEndpoint(cycle, c, r)
				cancel()
				if err != nil && ctx.Err() == nil {
					log.Print("Spear endpoint cycle unconfirmed")
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
	}
	return nil
}
