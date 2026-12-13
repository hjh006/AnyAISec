package store

import (
	"context"
	"testing"
	"time"
)

func TestConcurrentRunsReturnSameFrozenOperationsReport(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	schedule, err := f.repo.SaveOperationsReportSchedule(ctx, f.ws.ID, f.user.ID, 0, OperationsReportScheduleInput{
		Title: "Synthetic schedule", Period: "daily", Timezone: "UTC", Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	gate, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Rollback(context.Background())
	var blocker int32
	err = gate.QueryRow(ctx, "SELECT pg_backend_pid() FROM plume.operations_report_schedules WHERE id=$1 FOR UPDATE", schedule.ID).Scan(&blocker)
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		report OperationsInvestigationReport
		err    error
	}
	runs := make(chan result, 2)
	for range 2 {
		go func() {
			report, err := f.repo.RunOperationsReportSchedule(ctx, f.ws.ID, f.user.ID, schedule.ID)
			runs <- result{report, err}
		}()
	}
	// Wait for both real requests to establish their transaction snapshots.
	// PostgreSQL can queue the second waiter behind the first one.
	for {
		var waiting int
		err = f.pool.QueryRow(ctx, `WITH RECURSIVE waiters(pid) AS (
			SELECT $1::int UNION SELECT a.pid FROM pg_stat_activity a JOIN waiters w ON w.pid=ANY(pg_blocking_pids(a.pid))
			WHERE a.datname=current_database()
		) SELECT count(*)-1 FROM waiters`, blocker).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := gate.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	first, second := <-runs, <-runs
	if first.err != nil || second.err != nil {
		t.Fatalf("concurrent schedule runs failed: %v, %v", first.err, second.err)
	}
	if first.report.ID <= 0 || second.report.ID != first.report.ID || first.report.SnapshotDigest != second.report.SnapshotDigest {
		t.Fatal("concurrent runs returned different frozen reports")
	}
	var count int
	if err := f.pool.QueryRow(ctx, "SELECT count(*) FROM plume.operations_investigation_reports WHERE workspace_id=$1 AND schedule_id=$2", f.ws.ID, schedule.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected one frozen report, got %d, err=%v", count, err)
	}
}

func TestReportWorkerIsolatesBadScheduleAndPreservesReportingPeriod(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	create := func(name string) OperationsReportSchedule {
		s, e := f.repo.SaveOperationsReportSchedule(ctx, f.ws.ID, f.user.ID, 0, OperationsReportScheduleInput{Title: name, Period: "daily", Timezone: "UTC", Enabled: true})
		must(e)
		return s
	}
	bad, good := create("Invalid calendar fixture"), create("Available schedule")
	period := time.Now().UTC().Truncate(24 * time.Hour)
	// Simulate a timezone no longer available in a migrated database.
	_, e := f.pool.Exec(ctx, `UPDATE plume.operations_report_schedules SET next_run_at=$1,timezone=CASE WHEN id=$2 THEN 'Missing/Zone' ELSE timezone END WHERE id IN ($2,$3)`, period, bad.ID, good.ID)
	must(e)
	count, e := f.repo.RunDueOperationsReportSchedules(ctx, 10)
	if e == nil || count < 1 {
		t.Fatalf("did not isolate worker failure: %d %v", count, e)
	}
	read := func(id int64) OperationsReportSchedule {
		items, e := f.repo.ListOperationsReportSchedules(ctx, f.ws.ID, f.user.ID)
		must(e)
		for _, s := range items {
			if s.ID == id {
				return s
			}
		}
		t.Fatal("missing schedule")
		return OperationsReportSchedule{}
	}
	deferred, completed := read(bad.ID), read(good.ID)
	if deferred.WorkerFailures != 1 || deferred.WorkerRetryAt == nil || time.Until(*deferred.WorkerRetryAt) < 10*time.Second || !deferred.NextRunAt.Equal(period) || deferred.LastReportID != nil ||
		completed.WorkerFailures != 0 || completed.WorkerRetryAt != nil || completed.LastReportID == nil || !completed.NextRunAt.Equal(period.AddDate(0, 0, 1)) {
		t.Fatal("bad retry state or missed period")
	}
	h, e := f.repo.AutomationStatus(ctx, f.ws.ID, f.user.ID)
	must(e)
	if len(h.Actions) != 1 || h.AutomaticRecovery != 1 || h.Actions[0].Reason != "worker_retry" || h.Actions[0].NextAttemptAt == nil || !h.Actions[0].NextAttemptAt.Equal(*deferred.WorkerRetryAt) {
		t.Fatal("missing worker retry", h.Actions)
	}
	for _, c := range h.Channels {
		if c.Kind == "reports" && (c.Healthy != 1 || c.Failed != 1 || c.Attention != 1) {
			t.Fatal("missed worker failure")
		}
	}
	_, e = f.repo.RunDueOperationsReportSchedules(ctx, 10)
	must(e)
	if read(bad.ID).WorkerFailures != 1 {
		t.Fatal("worker did not back off")
	}
	_, e = f.pool.Exec(ctx, `UPDATE plume.operations_report_schedules SET worker_retry_at=now(),timezone='UTC' WHERE id=$1`, bad.ID)
	must(e)
	count, e = f.repo.RunDueOperationsReportSchedules(ctx, 10)
	must(e)
	fixed := read(bad.ID)
	if count < 1 || fixed.WorkerRetryAt != nil || fixed.WorkerFailures != 0 || fixed.LastReportID == nil || !fixed.NextRunAt.Equal(period.AddDate(0, 0, 1)) {
		t.Fatal("automatic retry lost the original period")
	}
	var total int
	must(f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.operations_investigation_reports WHERE workspace_id=$1 AND schedule_id=ANY($2::bigint[])`, f.ws.ID, []int64{bad.ID, good.ID}).Scan(&total))
	if total != 2 {
		t.Fatal("worker duplicated a snapshot")
	}
}
