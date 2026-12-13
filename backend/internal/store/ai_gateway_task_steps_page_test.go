package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
)

func TestGatewayTaskStepPagesAreStableAndTaskScoped(t *testing.T) {
	f, in := gatewayTestSetup(t, 1_000_000, 10000, 1_000_000)
	task, err := f.repo.CreateGatewayTask(t.Context(), f.ws.ID, f.user.ID, taskTestInput(t, f, in))
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if _, err = f.repo.AdmitGatewayTask(t.Context(), taskTestFact(t, f, task, in, fmt.Sprintf("paged-step-%016d", i))); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[int64]bool{}
	cursor := ""
	for {
		page, e := f.repo.GatewayTaskSteps(t.Context(), f.ws.ID, f.user.ID, task.ID, cursor, 2)
		if e != nil {
			t.Fatal(e)
		}
		for _, step := range page.Items {
			if seen[step.ID] {
				t.Fatal("duplicate step across pages")
			}
			seen[step.ID] = true
		}
		if !page.HasMore {
			if page.NextCursor != "" {
				t.Fatal("terminal cursor")
			}
			break
		}
		cursor = page.NextCursor
	}
	if len(seen) != 5 {
		t.Fatal("lost historical steps", len(seen))
	}
	other, err := f.repo.CreateGatewayTask(t.Context(), f.ws.ID, f.user.ID, taskTestInput(t, f, in))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.repo.GatewayTaskSteps(t.Context(), f.ws.ID, f.user.ID, other.ID, cursor, 2); !errors.Is(err, ErrInvalid) {
		t.Fatal("task cursor escaped", err)
	}
	if _, err = f.repo.GatewayTaskSteps(t.Context(), f.ws.ID, f.user.ID, task.ID, "", 201); !errors.Is(err, ErrInvalid) {
		t.Fatal("unbounded page accepted", err)
	}
}

func TestGatewayTaskStepShowsBoundRetainedResultWithoutClosingStep(t *testing.T) {
	f, in := gatewayTestSetup(t, 1_000_000, 10000, 1_000_000)
	ctx := t.Context()
	task, err := f.repo.CreateGatewayTask(ctx, f.ws.ID, f.user.ID, taskTestInput(t, f, in))
	if err != nil {
		t.Fatal(err)
	}
	fact := taskTestFact(t, f, task, in, strings.Repeat("7", 32))
	res := taskTestAuthorize(t, f, in, fact)
	check := func(step, id, status string) {
		t.Helper()
		d, err := f.repo.GatewayTaskDetail(ctx, f.ws.ID, f.user.ID, task.ID, 10)
		if err != nil {
			t.Fatal(err)
		}
		p, err := f.repo.GatewayTaskSteps(ctx, f.ws.ID, f.user.ID, task.ID, "", 10)
		if err != nil {
			t.Fatal(err)
		}
		var row, receiptRow int64
		if err := f.pool.QueryRow(ctx, `SELECT id FROM plume.ai_gateway_task_steps WHERE workspace_id=$1 AND task_id=$2 AND step_id=$3`, f.ws.ID, task.ID, step).Scan(&row); err != nil {
			t.Fatal(err)
		}
		if id != "" {
			if err := f.pool.QueryRow(ctx, `SELECT id FROM plume.structured_results WHERE workspace_id=$1 AND event_id=$2`, f.ws.ID, id).Scan(&receiptRow); err != nil {
				t.Fatal(err)
			}
		}
		for _, items := range [][]GatewayTaskStep{d.Steps, p.Items} {
			found := false
			for _, s := range items {
				if s.ID != row {
					continue
				}
				found = true
				got, bound := taskReceiptRow(s.ResultEventID)
				if s.StepID == step || s.Status != status || (id == "" && s.ResultEventID != "") || (id != "" && (!bound || got != receiptRow || s.ResultEventID == id)) {
					t.Fatalf("unexpected evidence=%q status=%q for step %s", s.ResultEventID, s.Status, step)
				}
			}
			if !found {
				t.Fatal("missing step")
			}
		}
	}
	check(fact.TaskStepID, "", "admitted")
	report := aisecurity.ResultEnvelope{Version: 1, ReservationID: res.ReservationID, Binding: res.RequestDigest, Result: aisecurity.Result{
		AttemptID: strings.Repeat("8", 32), EventID: strings.Repeat("9", 32), ObservedAt: time.Now().UTC(),
		RuntimeVersion: aisecurity.RuntimeProtocolVersion, InspectionVersion: aisecurity.InspectionVersion,
		Stage: "completed", Kind: "model", Decision: "allow", Code: "allowed", Execution: aisecurity.Execution{Attempted: true, Outcome: "succeeded", HTTPStatus: 200},
	}}
	receipt, err := f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, report)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, report)
	if err != nil || !replay.Replayed || replay.ID != receipt.ID {
		t.Fatalf("terminal replay: %v", err)
	}
	check(fact.TaskStepID, report.Result.EventID, "admitted")
	foreign := assessmentSourceTestStore(t)
	if _, err = f.repo.GatewayTaskSteps(ctx, f.ws.ID, foreign.user.ID, task.ID, "", 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign step access: %v", err)
	}
	if _, err = f.repo.GatewayTaskDetail(ctx, foreign.ws.ID, foreign.user.ID, task.ID, 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("task escaped workspace: %v", err)
	}

	update := func(sql string, args ...any) {
		t.Helper()
		if _, err := f.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	update("UPDATE plume.structured_results SET observed_at=now()-interval '90 days' WHERE id=$1", receipt.ID)
	check(fact.TaskStepID, "", "admitted")
	update("UPDATE plume.structured_results SET observed_at=$2 WHERE id=$1", receipt.ID, report.Result.ObservedAt)
	update("UPDATE plume.structured_results SET reservation_id=NULL WHERE id=$1", receipt.ID)
	check(fact.TaskStepID, "", "admitted")
	update("UPDATE plume.structured_results SET reservation_id=$2 WHERE id=$1", receipt.ID, res.ReservationID)
	update("UPDATE plume.ai_gateway_task_steps SET step_digest=$3 WHERE workspace_id=$1 AND task_id=$2", f.ws.ID, task.ID, strings.Repeat("0", 64))
	check(fact.TaskStepID, "", "admitted")
	update("UPDATE plume.ai_gateway_task_steps SET step_digest=$3 WHERE workspace_id=$1 AND task_id=$2", f.ws.ID, task.ID, fact.TaskStepDigest)
	page, err := f.repo.GatewayTaskSteps(ctx, f.ws.ID, f.user.ID, task.ID, "", 10)
	if err != nil || len(page.Items) != 1 || page.Items[0].ResultEventID == report.Result.EventID || !strings.HasPrefix(page.Items[0].ResultEventID, "result-") {
		t.Fatal("retained result was not restored")
	}
	complete := gatewaygovernance.TaskResultCompletion{TaskCheckInput: fact, EventID: page.Items[0].ResultEventID}
	wrong := complete
	wrong.TokenHash = strings.Repeat("c", 64)
	if _, err = f.repo.CompleteGatewayResultTask(ctx, wrong); !errors.Is(err, ErrForbidden) {
		t.Fatalf("receipt elevated an invalid credential: %v", err)
	}
	complete.TaskStepID, complete.TaskStepDigest = page.Items[0].StepID, page.Items[0].StepDigest
	mixed := complete
	mixed.TaskStepDigest = fact.TaskStepDigest
	if _, err = f.repo.CompleteGatewayResultTask(ctx, mixed); !errors.Is(err, ErrForbidden) {
		t.Fatal("mixed private and public step proofs accepted", err)
	}
	edited := complete
	if strings.HasSuffix(edited.EventID, "0") {
		edited.EventID = edited.EventID[:len(edited.EventID)-1] + "1"
	} else {
		edited.EventID = edited.EventID[:len(edited.EventID)-1] + "0"
	}
	if _, err = f.repo.CompleteGatewayResultTask(ctx, edited); !errors.Is(err, ErrForbidden) {
		t.Fatal("modified receipt tag accepted", err)
	}
	if _, err = f.repo.CompleteGatewayResultTask(ctx, complete); err != nil {
		t.Fatal(err)
	}
	check(fact.TaskStepID, report.Result.EventID, "completed")
	update("UPDATE plume.ai_gateway_task_steps SET closure_evidence=jsonb_set(closure_evidence,'{eventId}',to_jsonb($3::text)) WHERE workspace_id=$1 AND step_id=$2", f.ws.ID, fact.TaskStepID, strings.Repeat("f", 32))
	check(fact.TaskStepID, "", "completed")

	failed := taskTestFact(t, f, task, in, strings.Repeat("b", 32))
	res = taskTestAuthorize(t, f, in, failed)
	report.Result.EventID, report.Result.AttemptID = strings.Repeat("d", 32), strings.Repeat("e", 32)
	report.ReservationID, report.Binding = res.ReservationID, res.RequestDigest
	report.Result.Execution = aisecurity.Execution{Attempted: true, Outcome: "failed", HTTPStatus: 503}
	if _, err = f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, report); err != nil {
		t.Fatal(err)
	}
	check(failed.TaskStepID, "", "admitted")

	pending := taskTestFact(t, f, task, in, strings.Repeat("0", 32))
	res = taskTestAuthorize(t, f, in, pending)
	report.Result.EventID, report.Result.AttemptID = strings.Repeat("1", 32), strings.Repeat("2", 32)
	report.ReservationID, report.Binding = res.ReservationID, res.RequestDigest
	report.Result.Execution = aisecurity.Execution{Attempted: true, Outcome: "succeeded", HTTPStatus: 200}
	if _, err = f.repo.ReceiveGatewayResult(ctx, f.ws.Slug, report); err != nil {
		t.Fatal(err)
	}
	if _, err = f.repo.SetGatewayTaskStatus(ctx, f.ws.ID, f.user.ID, task.ID, GatewayTaskStatusInput{
		ExpectedRevision: task.Revision, Status: "cancelled", Reason: "Synthetic cancellation",
	}); err != nil {
		t.Fatal(err)
	}
	check(pending.TaskStepID, report.Result.EventID, "admitted")
	if _, err = f.repo.CompleteGatewayResultTask(ctx, gatewaygovernance.TaskResultCompletion{TaskCheckInput: pending, EventID: report.Result.EventID}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("retained result bypassed task cancellation: %v", err)
	}
}
