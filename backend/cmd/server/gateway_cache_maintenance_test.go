package main

import (
	"context"
	"errors"
	"testing"
)

func TestRetentionFailureDoesNotStarveOrSpin(t *testing.T) {
	var failed, cache, windows int
	jobs := []retentionJob{
		{"results", 1, func(context.Context) (int64, error) { failed++; return 0, errors.New("transient") }},
		{"cache", 1, func(ctx context.Context) (int64, error) {
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("missing independent batch timeout")
			}
			cache++
			if cache <= 2 {
				return 1, nil
			}
			return 0, nil
		}},
		{"rate_windows", 1, func(context.Context) (int64, error) { windows++; return 0, nil }},
	}
	runRetentionCycle(t.Context(), jobs)
	if failed != 1 || cache != 3 || windows != 1 {
		t.Fatal(failed, cache, windows)
	}
	runRetentionCycle(t.Context(), jobs)
	if failed != 2 || cache != 4 || windows != 2 {
		t.Fatal("lost job between cycles")
	}
}
func TestRetentionShutdownStopsBetweenBatches(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	prune := func(context.Context) (int64, error) { calls++; cancel(); return 1, nil }
	runRetentionCycle(ctx, []retentionJob{{"results", 1, prune}, {"cache", 1, prune}})
	if calls != 1 {
		t.Fatal(calls)
	}
}
