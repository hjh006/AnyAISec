package store

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aidrsignal"
)

func TestAIDRSignalConcurrentReplayQuotaAndExpiry(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx, ws := t.Context(), f.ws.ID
	token := operationsTestDigest(fmt.Sprintf("aidr-signal-%d", ws))
	_, err := f.repo.CreateOperationsSource(ctx, ws, f.user.ID, OperationsSourceInput{
		Name: "source-" + strings.Repeat("d", 32), OwnerTeam: "security", Kind: "aidr", SignalChannel: "identity",
	}, token)
	if err != nil {
		t.Fatal(err)
	}
	in := aidrsignal.Report{Source: "identity", Kind: "identity_risk", Product: "identity", Severity: "P2",
		EventRef: strings.Repeat("b", 64), EntityRef: strings.Repeat("d", 64), ObservedAt: time.Now().Add(-time.Minute)}
	exec := func(q string) {
		t.Helper()
		if _, e := f.pool.Exec(ctx, q, ws); e != nil {
			t.Fatal(e)
		}
	}
	exec("UPDATE plume.tenants SET observation_limit=1 WHERE id=$1")
	var pending sync.WaitGroup
	results := make(chan aidrsignal.Receipt, 8)
	for range cap(results) {
		pending.Go(func() {
			ack, e := f.repo.ReceiveAIDRSignal(ctx, token, in)
			if e != nil {
				t.Error(e)
			}
			results <- ack
		})
	}
	pending.Wait()
	close(results)
	var firstID int64
	var fresh int
	for ack := range results {
		if !ack.Replayed {
			fresh++
		}
		if firstID == 0 {
			firstID = ack.ID
		}
		if firstID != ack.ID || ack.ID == 0 {
			t.Fatal("duplicate accepted as new signal")
		}
	}
	if fresh != 1 {
		t.Fatalf("expected one fresh receipt, got %d", fresh)
	}
	in.EventRef = strings.Repeat("c", 64)
	if _, e := f.repo.ReceiveAIDRSignal(ctx, token, in); !errors.Is(e, ErrTenantRate) {
		t.Fatal("quota not applied", e)
	}
	exec("UPDATE plume.tenants SET paused=true,observation_limit=0 WHERE id=$1")
	if _, e := f.repo.ReceiveAIDRSignal(ctx, token, in); !errors.Is(e, ErrTenantPaused) {
		t.Fatal("paused source", e)
	}
	exec("UPDATE plume.tenants SET paused=false WHERE id=$1")
	exec("UPDATE plume.aidr_signals SET observed_at=now()-interval '169 hours' WHERE workspace_id=$1")
	if _, e := f.repo.ReceiveAIDRSignal(ctx, token, in); e != nil {
		t.Fatal(e)
	}
	check := func() {
		t.Helper()
		view, e := f.repo.AIDR(ctx, ws, f.user.ID, 168)
		if e != nil || len(view.Events) != 1 || view.Events[0].ID == fmt.Sprintf("signal:%d", firstID) || view.Events[0].EntityRef == in.EntityRef {
			t.Fatal("expiry or pseudonymization failed", e)
		}
	}
	check()
	if n, e := f.repo.PruneExpiredAIDRSignals(ctx); e != nil || n < 1 {
		t.Fatal("worker did not prune signals", n, e)
	}
	check()
	var num int
	if e := f.pool.QueryRow(ctx, "SELECT count(*) FROM plume.aidr_signals WHERE workspace_id=$1", ws).Scan(&num); e != nil || num != 1 {
		t.Fatal("wrong number of signals after expiry", num, e)
	}
}
