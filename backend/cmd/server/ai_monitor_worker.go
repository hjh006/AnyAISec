package main

import (
	"context"
	"log"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

// Keep verification work off the monitor's heartbeat schedule.
func runVerificationWorker(ctx context.Context, st *store.Store) {
	verifySchedule(ctx, st.RunDueContinuousVerifications)
}

// A queued retry is measured from the failed transaction, not from the
// previous tick. A full batch yields briefly to other workers, then drains
// the next page instead of leaving it idle for another polling interval.
func verifySchedule(ctx context.Context, run func(context.Context, int) (int, error)) {
	scheduleWorker(ctx, run, 30*time.Second, "AI verification")
}

func scheduleWorker(ctx context.Context, run func(context.Context, int) (int, error), interval time.Duration, name string) {
	const batch = 10
	for ctx.Err() == nil {
		cycle, cancel := context.WithTimeout(ctx, 20*time.Second)
		completed, err := run(cycle, batch)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Print(name + " cycle incomplete")
		}
		delay := interval
		if completed >= batch || err != nil && completed > 0 {
			delay = 250 * time.Millisecond
		}
		wait := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			wait.Stop()
			return
		case <-wait.C:
		}
	}
}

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
