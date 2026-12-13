package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

// Seed an authenticated previous-version file at its real byte boundary,
// preserving the selected operation and its original object identity.
func fillHistoricalJournal(t *testing.T, a *controlAgent, leave int) {
	t.Helper()
	entry := journalEntry{State: "completed", Result: store.ControlResult{Phase: "apply", Code: "expired", ObservedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}}
	now, _ := json.Marshal(journalFile{1, a.journal})
	blob, _ := json.Marshal(entry)
	row := 64 + 4 + len(blob)
	for i := 0; i < (journalCap-len(now)-leave)/row; i++ {
		a.journal[fmt.Sprintf("%064x", i)] = entry
	}
	data, err := json.Marshal(journalFile{1, a.journal})
	if err != nil || len(data) > journalCap || journalCap-len(data) > row+leave || journalCap-len(data) < leave {
		t.Fatal("fixture outside historical admission boundary")
	}
	a.journalHead = a.tag("journal-head", data)
	if err = os.WriteFile(a.path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err = a.saveKey(""); err != nil {
		t.Fatal(err)
	}
	t.Logf("authenticated historical journal: %d bytes, %d receipts", len(data), len(a.journal))
}

func requireCapacityRefusal(t *testing.T, result store.ControlResult, err error, direct, wantDirect bool) {
	t.Helper()
	if !errors.Is(err, errJournalCapacity) || result.Success || direct != wantDirect {
		t.Fatalf("expected journal capacity refusal with direct SELECT=%t, got code=%q success=%t err=%v direct SELECT=%t", wantDirect, result.Code, result.Success, err, direct)
	}
}

func TestControlAgentFullHistoricalJournalRestoresWithoutNewRevocations(t *testing.T) {
	ctx, conn, a, apply := controlPGFixture(t)
	original := executeControl(t, a, ctx, apply)
	if !confirmedOriginal(&original) || controlDirect(t, ctx, conn, apply.Spec) {
		t.Fatal("original revoke was not committed")
	}
	fillHistoricalJournal(t, a, 0)
	n := len(a.journal)
	if err := a.loadJournal(); err != nil {
		t.Fatal(err)
	}
	rollback := apply
	rollback.Phase, rollback.Original = "rollback", &original
	unrelated := rollback
	unrelated.ID++
	result, err := a.execute(ctx, unrelated, a.commandKey(unrelated))
	requireCapacityRefusal(t, result, err, controlDirect(t, ctx, conn, apply.Spec), false)
	restored := executeControl(t, a, ctx, rollback)
	if !restored.Success || !controlDirect(t, ctx, conn, apply.Spec) {
		t.Fatal("full journal stranded the revoked permission")
	}
	if err := a.loadJournal(); err != nil || len(a.journal) != n+1 || !a.journal[a.commandKey(rollback)].Result.Success {
		t.Fatal("reopened recovery journal lost a frozen receipt")
	}
	apply.ID++
	result, err = a.execute(ctx, apply, a.commandKey(apply))
	requireCapacityRefusal(t, result, err, controlDirect(t, ctx, conn, apply.Spec), true)
}

func TestControlJournalAdmissionReservesOneRollbackPerOpenApply(t *testing.T) {
	yes, no := true, false
	const ref = "1111111111111111111111111111111111111111111111111111111111111111"
	r := store.ControlResult{Phase: "apply", Success: true, Code: "select_revoked", HadSelect: &yes, HasSelect: &no, ObservedAt: time.Now().UTC()}
	a := &controlAgent{journal: map[string]journalEntry{"a": {State: "completed", Result: r, ActionRef: ref}}}
	if a.admissionSize(journalCap-100) <= journalCap {
		t.Fatal("new command would consume an outstanding restoration's space")
	}
	r.Phase, r.Code, r.HasSelect = "rollback", "select_restored", &yes
	a.journal["b"] = journalEntry{State: "completed", Result: r, ActionRef: ref}
	if a.admissionSize(journalCap) != journalCap {
		t.Fatal("fulfilled restoration retains its reservation")
	}
}

func TestControlAgentAdmissionAtRollbackBoundary(t *testing.T) {
	for _, tc := range []struct {
		name    string
		free    int
		allowed bool
	}{{"insufficient", 600, false}, {"reserved", 1700, true}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, conn, a, apply := controlPGFixture(t)
			fillHistoricalJournal(t, a, tc.free)
			res, err := a.execute(ctx, apply, a.commandKey(apply))
			if !tc.allowed {
				requireCapacityRefusal(t, res, err, controlDirect(t, ctx, conn, apply.Spec), true)
				return
			}
			if err != nil || !confirmedOriginal(&res) {
				t.Fatalf("approved apply: %v, %v", res.Code, err)
			}
			k := a.commandKey(apply)
			if err := a.recordCommand(apply, k, journalEntry{State: "completed", Result: res, ActionRef: a.actionRef(apply.ID), TargetRef: a.journal[k].TargetRef}); err != nil {
				t.Fatal(err)
			}
			rollback := apply
			rollback.Phase, rollback.Original = "rollback", &res
			if r := executeControl(t, a, ctx, rollback); !r.Success || !controlDirect(t, ctx, conn, apply.Spec) {
				t.Fatal("reserved rollback failed")
			}
			if info, err := os.Stat(a.path); err != nil || info.Size() > journalCap {
				t.Fatal("new admission depended on historical recovery capacity")
			}
		})
	}
}
