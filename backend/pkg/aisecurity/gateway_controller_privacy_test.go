package aisecurity

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestGatewayControllerRejectsUnprojectedFieldsBeforeSending(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer server.Close()
	cfg := fixture()
	c, err := NewGatewayController(GatewayControllerOptions{URL: server.URL, AllowLoopback: true, Token: strings.Repeat("x", 32), WorkspaceSlug: "workspace", Catalog: func(context.Context) (Config, error) { return cfg, nil }})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	const marker = "unregistered-private-canary"
	token := tokenHash("fixture")
	ctx := context.WithValue(t.Context(), gatewayCredentialHashKey{}, token)
	ctx = context.WithValue(ctx, gatewayCallIDKey{}, "call")
	check := func(field string, err error) {
		t.Helper()
		if err == nil || strings.Contains(err.Error(), marker) || calls.Swap(0) != 0 {
			t.Errorf("%s reached the network or exposed the value", field)
		}
	}
	_, err = c.Authenticate(ctx, marker)
	check("token", err)
	r := testRequest("model")
	r.ModelID = "enterprise"
	base := GatewayAuthorization{Identity: Identity{"app", "alice"}, TokenHash: token, Kind: "model", RequestID: r.RequestID, ModelID: r.ModelID, RequestDigest: RequestDigest(r), CatalogDigest: ConfigDigest(cfg)}
	for field, mutate := range map[string]func(*GatewayAuthorization){
		"credential":    func(v *GatewayAuthorization) { v.TokenHash = marker },
		"fallback":      func(v *GatewayAuthorization) { v.RootModelID = marker },
		"principal":     func(v *GatewayAuthorization) { v.PrincipalID = marker },
		"reservation":   func(v *GatewayAuthorization) { v.PreviousReservationID = marker },
		"media version": func(v *GatewayAuthorization) { v.MediaInspectionVersion = marker },
		"lease":         func(v *GatewayAuthorization) { v.LeaseChainDigest = marker },
		"protocol":      func(v *GatewayAuthorization) { v.LeaseProtocolVersion = marker },
	} {
		fact := base
		mutate(&fact)
		check(field, c.BeforeExecute(ctx, fact))
	}
	r.TaskID = strings.Repeat("a", 32)
	op := TaskOperation{Stage: "complete", Request: r, Decision: Decision{CatalogDigest: ConfigDigest(cfg)}, Audit: &AuditRecord{EventID: marker}}
	_, err = c.TaskControl(ctx, op)
	check("event id", err)
	op.Stage = "check"
	op.Request.ApplicationID = marker
	_, err = c.TaskControl(ctx, op)
	check("application", err)
	// A numeric business identifier is syntactically a valid approval ID.
	// It must still stay local unless this exact action was approved.
	tool := testRequest("tool")
	tool.RequestID = strings.Repeat("b", 32)
	tool.ToolID, tool.Action, tool.Target = "ticket", "close", "ticket-17"
	tool.Arguments = map[string]string{"resolution": "fixed"}
	tool.ApprovalID = "13900123456"
	op.Request = tool
	_, err = c.TaskControl(ctx, op)
	check("unregistered approval", err)
	approve(&cfg, &tool)
	cfg.Approvals[0].ID, tool.ApprovalID = "42", "42"
	op.Request = tool
	op.Request.RequestID = strings.Repeat("c", 32)
	_, err = c.TaskControl(ctx, op)
	check("unapproved request binding", err)
	op.Request = tool
	_, _ = c.TaskControl(ctx, op)
	if calls.Load() != 1 {
		t.Fatal("valid approval was not sent for live revalidation")
	}
	// Opaque nonces bind existing approvals and replay claims across node upgrades.
	if c.requestRef(r.TaskID) != r.TaskID || c.requestRef(marker) == marker {
		t.Fatal("request binding changed")
	}
}
