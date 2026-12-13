package main

import (
	"context"
	"sync"
)

// Share only overlapping probes. A burst of health checks must not consume
// the API's connection pool, and a recovered database needs a fresh verdict.
func sharedReadiness(shutdown context.Context, check func(context.Context) error) func(context.Context) error {
	type probe struct {
		done      chan struct{}
		err       error
		abandoned bool
	}
	var mu sync.Mutex
	var active *probe
	return func(ctx context.Context) error {
		for ctx.Err() == nil && shutdown.Err() == nil {
			mu.Lock()
			current := active
			if current == nil {
				current = &probe{done: make(chan struct{}), err: context.Canceled}
				active = current
				mu.Unlock()
				defer func() {
					mu.Lock()
					active = nil
					close(current.done)
					mu.Unlock()
				}()
				probeCtx, cancel := context.WithCancel(ctx)
				defer cancel()
				stop := context.AfterFunc(shutdown, cancel)
				defer stop()
				current.err = check(probeCtx)
				if ctx.Err() != nil {
					current.err = ctx.Err()
					current.abandoned = current.err == context.Canceled
				}
			} else {
				mu.Unlock()
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-shutdown.Done():
					return shutdown.Err()
				case <-current.done:
					// Retry when a disconnected leader canceled the shared query.
					if current.abandoned {
						continue
					}
				}
			}
			if ctx.Err() != nil || shutdown.Err() != nil {
				break
			}
			return current.err
		}
		return context.Canceled
	}
}
