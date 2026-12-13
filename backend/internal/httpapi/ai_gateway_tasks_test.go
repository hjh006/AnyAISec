package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
)

func TestGatewayTaskManagementAndAuthenticatedMachineHTTP(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	base := "/api/v1/workspaces/" + f.ws.Slug + "/ai-gateway"
	machine := "/api/v1/internal/ai-gateway"
	cfg := gatewayHTTPConfig()
	cfg.Applications[0].RequireTask = true
	identityHTTPRequest(t, f.handler, "PUT", base+"/config", gatewayHTTPJSON(t, map[string]any{"expectedRevision": 0, "enabled": cfg.Enabled, "catalogDigest": cfg.CatalogDigest, "applications": cfg.Applications, "providers": cfg.Providers}), f.cookie, "", 200)
	response := identityHTTPRequest(t, f.handler, "POST", base+"/credentials", `{"applicationId":"app","name":"Task workload"}`, f.cookie, "", 201)
	var credential struct {
		Credential store.GatewayCredential `json:"credential"`
		Token      string                  `json:"token"`
	}
	if json.Unmarshal(response.Body.Bytes(), &credential) != nil {
		t.Fatal("credential JSON")
	}
	input := store.GatewayTaskInput{ApplicationID: "app", PrincipalID: "principal", CredentialID: credential.Credential.ID, Purpose: "private-task-purpose-canary", CatalogDigest: cfg.CatalogDigest, ModelIDs: []string{"model"}, ToolIDs: []string{}, ToolScopes: []gatewaygovernance.TaskToolScope{}, DocumentIDs: []string{"private-task-document-canary"}, AllowedCategories: []string{}, MaxSteps: 3, BudgetMicros: 50, MaxDelegationDepth: 1, ExpiresAt: time.Now().UTC().Add(time.Hour)}
	identityHTTPRequest(t, f.handler, "GET", base+"/tasks", "", nil, "", 401)
	identityHTTPRequest(t, f.handler, "POST", base+"/tasks", gatewayHTTPJSON(t, input), f.viewerCookie, "", 403)
	created := identityHTTPRequest(t, f.handler, "POST", base+"/tasks", gatewayHTTPJSON(t, input), f.cookie, "", 201)
	var task store.GatewayTask
	if json.Unmarshal(created.Body.Bytes(), &task) != nil || task.ID == "" {
		t.Fatal("task create DTO")
	}
	// The existing editor delegates from the selected task configuration.
	// Collection and viewer results only use workspace-scoped references.
	readTask := func(path string, cookie *http.Cookie) string {
		t.Helper()
		w := identityHTTPRequest(t, f.handler, "GET", base+path, "", cookie, "", 200)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("task result was cacheable")
		}
		return w.Body.String()
	}
	for _, cookie := range []*http.Cookie{f.cookie, f.viewerCookie} {
		if body := readTask("/tasks", cookie); strings.Contains(body, input.Purpose) || strings.Contains(body, input.DocumentIDs[0]) {
			t.Fatal("private configuration reached task list")
		}
	}
	if body := readTask("/tasks/"+task.ID+"?limit=200", f.viewerCookie); strings.Contains(body, input.Purpose) || strings.Contains(body, input.DocumentIDs[0]) || strings.Contains(body, cfg.CatalogDigest) {
		t.Fatal("viewer export included the original scope")
	}
	var edit store.GatewayTaskDetail
	if err := json.Unmarshal([]byte(readTask("/tasks/"+task.ID+"?limit=100", f.cookie)), &edit); err != nil || edit.Task.Purpose != input.Purpose ||
		len(edit.Task.DocumentIDs) != 1 || edit.Task.DocumentIDs[0] != input.DocumentIDs[0] {
		t.Fatal("administrative delegation scope missing", err)
	}
	child := edit.Task.GatewayTaskInput
	child.ParentTaskID, child.MaxDelegationDepth, child.MaxSteps = task.ID, 0, 1
	identityHTTPRequest(t, f.handler, "POST", base+"/tasks", gatewayHTTPJSON(t, child), f.cookie, "", 201)
	identityHTTPRequest(t, f.handler, "GET", base+"/tasks?after=&after=unknown", "", f.cookie, "", 400)
	identityHTTPRequest(t, f.handler, "GET", base+"/tasks/"+task.ID+"/steps?unrecognized=filter", "", f.viewerCookie, "", 400)
	identityHTTPRequest(t, f.handler, "GET", base+"/tasks?limit=1", "", f.viewerCookie, "", 200)
	identityHTTPRequest(t, f.handler, "GET", base+"/tasks?limit=201", "", f.cookie, "", 400)
	identityHTTPRequest(t, f.handler, "GET", base+"/tasks/"+task.ID, "", f.viewerCookie, "", 200)
	identityHTTPRequest(t, f.handler, "GET", base+"/tasks/missing", "", f.cookie, "", 404)
	control := strings.Repeat("task-control-token", 3)
	t.Setenv("SCARLET_GATEWAY_CONTROL_TOKENS", gatewayHTTPJSON(t, map[string]string{f.ws.Slug: control}))
	fact := gatewaygovernance.TaskCheckInput{TaskContext: gatewaygovernance.TaskContext{TaskID: task.ID, LeaseProtocolVersion: gatewaygovernance.TaskLeaseProtocolVersion, TaskStepID: "11111111111111111111111111111111", TaskStepDigest: strings.Repeat("d", 64)}, WorkspaceSlug: f.ws.Slug, TokenHash: sessionHash(credential.Token), ApplicationID: "app", PrincipalID: "principal", CatalogDigest: cfg.CatalogDigest, Kind: "model", ModelID: "model"}
	identityHTTPRequest(t, f.handler, "POST", machine+"/task/check", gatewayHTTPJSON(t, fact), nil, "", 401)
	checked := identityHTTPRequest(t, f.handler, "POST", machine+"/task/check", gatewayHTTPJSON(t, fact), nil, control, 200)
	var grant gatewaygovernance.TaskGrant
	if json.Unmarshal(checked.Body.Bytes(), &grant) != nil || grant.LeaseChainDigest == "" {
		t.Fatal("missing lease pin")
	}
	fact.LeaseChainDigest = grant.LeaseChainDigest
	identityHTTPRequest(t, f.handler, "POST", machine+"/task/steps/admit", gatewayHTTPJSON(t, fact), nil, control, 200)
	identityHTTPRequest(t, f.handler, "GET", base+"/tasks/"+task.ID+"/steps?limit=1", "", f.viewerCookie, "", 200)
	identityHTTPRequest(t, f.handler, "GET", base+"/tasks/"+task.ID+"/steps?before=invalid", "", f.cookie, "", 400)
	identityHTTPRequest(t, f.handler, "GET", base+"/tasks/"+task.ID+"/steps?limit=", "", f.cookie, "", 400)
	identityHTTPRequest(t, f.handler, "GET", base+"/tasks/missing/steps", "", f.cookie, "", 404)
	bad := fact
	bad.Categories = []string{"confidential"}
	identityHTTPRequest(t, f.handler, "POST", machine+"/task/check", gatewayHTTPJSON(t, bad), nil, control, 403)
	// Task selection never authorizes caller-supplied identities or trusted labels.
	for _, extra := range []string{`"observedCategories":["safe"]`, `"sources":[]`} {
		body := strings.TrimSuffix(gatewayHTTPJSON(t, input), "}") + "," + extra + "}"
		identityHTTPRequest(t, f.handler, "POST", base+"/tasks", body, f.cookie, "", 400)
	}
	forgedPurpose := strings.TrimSuffix(gatewayHTTPJSON(t, fact), "}") + `,"purpose":"forged"}`
	identityHTTPRequest(t, f.handler, "POST", machine+"/task/check", forgedPurpose, nil, control, 400)
	request := httptest.NewRequest(http.MethodPut, machine+"/task/check", strings.NewReader(gatewayHTTPJSON(t, fact)))
	request.Header.Set("Authorization", "Bearer "+control)
	request.Header.Set("Content-Type", "application/json")
	out := httptest.NewRecorder()
	f.handler.ServeHTTP(out, request)
	if out.Code != 403 {
		t.Fatal("task origin exemption widened", out.Code)
	}
	for _, cookie := range []*http.Cookie{f.cookie, f.viewerCookie} {
		body := readTask("/tasks/"+task.ID+"/steps", cookie)
		if strings.Contains(body, fact.TaskStepID) || strings.Contains(body, fact.TaskStepDigest) {
			t.Fatal("step input or fingerprint escaped")
		}
	}
	// A historical observation must stay private even in a writer's export.
	src := gatewaygovernance.TaskSource{DocumentID: "private-observed-document", Version: "private-observed-version", ACLVersion: "private-observed-acl", ContentDigest: strings.Repeat("e", 64)}
	for _, q := range []string{`UPDATE plume.ai_gateway_tasks SET sources=$2::jsonb WHERE id=$1`, `UPDATE plume.ai_gateway_task_steps SET sources=$2::jsonb WHERE task_id=$1`} {
		if _, err := f.pool.Exec(t.Context(), q, task.ID, gatewayHTTPJSON(t, []gatewaygovernance.TaskSource{src})); err != nil {
			t.Fatal(err)
		}
	}
	for _, cookie := range []*http.Cookie{f.cookie, f.viewerCookie} {
		for _, path := range []string{"/tasks/" + task.ID + "?limit=200", "/tasks/" + task.ID + "/steps"} {
			body := readTask(path, cookie)
			if strings.Contains(body, "private-observed") || strings.Contains(body, src.ContentDigest) || !strings.Contains(body, "source-content-") {
				t.Fatal("runtime observation projection failed")
			}
		}
	}
	credStatus := identityHTTPRequest(t, f.handler, "GET", base+"/tasks/"+task.ID+"/credential-status", "", f.viewerCookie, "", 200)
	if strings.Contains(credStatus.Body.String(), "Task workload") || strings.Contains(credStatus.Body.String(), task.ScopeDigest) {
		t.Fatal("credential status returned original governance fields")
	}
	status := store.GatewayTaskStatusInput{ExpectedRevision: 1, Status: "cancelled", Reason: "Synthetic HTTP kill switch"}
	identityHTTPRequest(t, f.handler, "POST", base+"/tasks/"+task.ID+"/status", gatewayHTTPJSON(t, status), f.viewerCookie, "", 403)
	identityHTTPRequest(t, f.handler, "POST", base+"/tasks/"+task.ID+"/status", gatewayHTTPJSON(t, status), f.cookie, "", 200)
	identityHTTPRequest(t, f.handler, "POST", base+"/tasks/"+task.ID+"/status", gatewayHTTPJSON(t, status), f.cookie, "", 409)
	identityHTTPRequest(t, f.handler, "POST", machine+"/task/check", gatewayHTTPJSON(t, fact), nil, control, 403)
	var leaked int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM plume.ai_gateway_audit WHERE workspace_id=$1
		AND action IN ('gateway.task_created','gateway.task_step_admitted','gateway.task_cancelled')
		AND (payload LIKE '%'||$2||'%' OR payload LIKE '%'||$3||'%' OR payload LIKE '%'||$4||'%')`, f.ws.ID, input.Purpose, status.Reason, fact.TaskStepDigest).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatal("task audit duplicated a private value", err)
	}

}
