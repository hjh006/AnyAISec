package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestVerificationScheduleAfterFailureAndBacklog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		start := time.Now()
		calls := 0
		verifySchedule(ctx, func(job context.Context, n int) (int, error) {
			if job.Err() != nil || n != 10 {
				t.Fatal("invalid worker cycle")
			}
			calls++
			elapsed := time.Since(start)
			switch calls {
			case 1:
				return 10, nil
			case 2:
				if elapsed != 250*time.Millisecond {
					t.Fatal("full queue delayed", elapsed)
				}
				time.Sleep(2 * time.Second)
				return 5, errors.New("isolated failure")
			case 3:
				if elapsed != 2500*time.Millisecond {
					t.Fatal("other tenants delayed", elapsed)
				}
				return 0, nil
			case 4:
				if elapsed != 32500*time.Millisecond {
					t.Fatal("poll missed the retry deadline", elapsed)
				}
				time.Sleep(4 * time.Second)
				return 0, errors.New("database unavailable")
			case 5:
				if elapsed != 66500*time.Millisecond {
					t.Fatal("failed transaction caused premature polling", elapsed)
				}
				cancel()
				return 0, nil
			}
			t.Fatal("unexpected extra work")
			return 0, nil
		})
		if calls != 5 {
			t.Fatal(calls)
		}
	})
}
