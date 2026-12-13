package aisecurity

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
)

func TestRuntimeTaskRequiresExactAuthority(t *testing.T) {
	model := leaseModelRequest("task-authority-model")
	model.DocumentIDs = []string{"doc"}
	tool := testRequest("tool")
	tool.TaskID, tool.ToolID, tool.Action, tool.Target = "task-one", "ticket", "close", "ticket-17"
	rag := testRequest("rag")
	rag.TaskID, rag.DocumentIDs = "task-one", []string{"doc"}
	for _, tc := range []struct {
		name    string
		request Request
		change  func(*gatewaygovernance.TaskGrant)
	}{
		{"model", model, func(g *gatewaygovernance.TaskGrant) { g.ModelIDs = []string{"public"} }},
		{"model-source", model, func(g *gatewaygovernance.TaskGrant) { g.DocumentIDs = nil }},
		{"rag-source", rag, func(g *gatewaygovernance.TaskGrant) { g.DocumentIDs = []string{"other"} }},
		{"tool", tool, func(g *gatewaygovernance.TaskGrant) { g.ToolIDs = nil }},
		{"action", tool, func(g *gatewaygovernance.TaskGrant) { g.ToolScopes[0].Actions = []string{"read"} }},
		{"target", tool, func(g *gatewaygovernance.TaskGrant) { g.ToolScopes[0].Targets = []string{"other"} }},
		{"absent-scope", tool, func(g *gatewaygovernance.TaskGrant) { g.ToolScopes = nil }},
		{"ambiguous-scope", tool, func(g *gatewaygovernance.TaskGrant) { g.ToolScopes = append(g.ToolScopes, g.ToolScopes[0]) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			grant := newTestTaskController().grant
			h := &runtimeHandler{options: RuntimeOptions{Now: time.Now, TaskControl: func(context.Context, TaskOperation) (gatewaygovernance.TaskGrant, error) { return grant, nil }}}
			r, _, err := h.task(t.Context(), tc.request, Decision{}, "check", nil)
			if err != nil {
				t.Fatal(err)
			}
			tc.change(&grant)
			grant.Admitted = true
			for _, stage := range []string{"check", "admit"} {
				if _, _, err = h.task(t.Context(), r, Decision{}, stage, nil); err == nil {
					t.Errorf("%s accepted an unrelated grant", stage)
				}
			}
		})
	}
}

func TestRuntimeAdmissionRequiresExplicitAcknowledgement(t *testing.T) {
	grant := newTestTaskController().grant
	h := &runtimeHandler{options: RuntimeOptions{Now: time.Now, TaskControl: func(context.Context, TaskOperation) (gatewaygovernance.TaskGrant, error) { return grant, nil }}}
	r := leaseModelRequest("admission-ack-required")
	execution := &gatewayTaskExecution{Binding: taskBinding(t.Context(), r)}
	ctx := context.WithValue(t.Context(), gatewayTaskExecutionKey{}, execution)
	r, _, err := h.task(ctx, r, Decision{}, "check", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = h.task(ctx, r, Decision{}, "admit", nil); err == nil || execution.Admitted {
		t.Fatal("a check response cannot admit a step")
	}
	grant.Admitted = true
	if _, _, err = h.task(ctx, r, Decision{}, "admit", nil); err != nil || !execution.Admitted {
		t.Fatal("explicit admission failed", err)
	}
}

func TestRuntimeTaskWatchPinsLocalExpiry(t *testing.T) {
	tasks := newTestTaskController()
	now := time.Now()
	expires := now.Add(100 * time.Millisecond)
	tasks.grant.ExpiresAt = &expires
	h := &runtimeHandler{options: RuntimeOptions{Now: func() time.Time { return now }, TaskControl: tasks.call}}
	r, err := ApplyTaskGrant(leaseModelRequest("local-expiry-guard"), tasks.grant)
	if err != nil {
		t.Fatal(err)
	}
	req, stop := h.watchTask(httptest.NewRequest("POST", "/v1/execute", nil), r, Decision{})
	defer stop()
	if _, ok := req.Context().Deadline(); !ok {
		t.Fatal("no local expiry while controller is unavailable")
	}
	select {
	case <-req.Context().Done():
		if req.Context().Err() != context.DeadlineExceeded {
			t.Fatal("expected local deadline")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("task continued past local expiry")
	}
}
