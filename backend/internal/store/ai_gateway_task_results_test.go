package store

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

func TestGatewayTaskLifecyclePagesProtectHistoricalScope(t *testing.T) {
	f, in := gatewayTestSetup(t, 1000, 20, 1000)
	ctx := t.Context()
	const note = "legacy-private-lifecycle-marker"
	req := taskTestInput(t, f, in)
	req.Purpose = note + "-purpose"
	task, err := f.repo.CreateGatewayTask(ctx, f.ws.ID, f.user.ID, req)
	if err != nil {
		t.Fatal(err)
	}
	head, err := f.repo.GatewayAuditMachine(ctx, f.ws.Slug, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	actions := []string{"gateway.task_created", "gateway.task_step_admitted", "gateway.task_cancelled", "gateway.task_completed"}
	err = pgx.BeginFunc(ctx, f.pool, func(tx pgx.Tx) error {
		for _, a := range actions {
			if e := identityAudit(ctx, tx, f.ws.ID, f.user.ID, a, task.ID, map[string]any{"scope": req, "stepId": note, "stepDigest": strings.Repeat("9", 64), "reason": note}); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	viewer := gatewayTestMember(t, f, "viewer")
	for _, browser := range []bool{true, false} {
		var page GatewayAuditPage
		if browser {
			page, err = f.repo.GatewayAudit(ctx, f.ws.ID, viewer, head.HeadSequence, 10)
		} else {
			page, err = f.repo.GatewayAuditMachine(ctx, f.ws.Slug, head.HeadSequence, 10)
		}
		if err != nil || !page.Valid || len(page.Items) != len(actions) {
			t.Fatal("incomplete chain", err)
		}
		wire, _ := json.Marshal(page)
		if bytes.Contains(wire, []byte(note)) || bytes.Contains(wire, []byte(strings.Repeat("9", 64))) {
			t.Fatal("legacy policy or fingerprint escaped")
		}
		last := head.HeadHash
		for i, e := range page.Items {
			if !e.PayloadWithheld || e.PreviousHash != last || e.Payload != nil || e.Target != "" || browser && (e.Action != actions[i] || e.OccurredAt.IsZero()) ||
				!browser && (e.Action != "" || !e.OccurredAt.IsZero()) {
				t.Fatal("incorrect historical anchor or browser summary", i)
			}
			last = e.Hash
		}
		if last != page.HeadHash {
			t.Fatal("head mismatch")
		}
	}
	var n int
	if err = f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.ai_gateway_audit WHERE workspace_id=$1 AND payload LIKE $2`, f.ws.ID, "%"+note+"%").Scan(&n); err != nil || n != len(actions) {
		t.Fatal("new write retained a private value or original evidence changed", n, err)
	}
	// A result-only client need not upload a note to terminate a task.
	if _, err = f.repo.SetGatewayTaskStatus(ctx, f.ws.ID, f.user.ID, task.ID, GatewayTaskStatusInput{ExpectedRevision: 1, Status: "completed"}); err != nil {
		t.Fatal(err)
	}
}
