package httpapi

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiagentinventory"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
)

func TestAIAgentInventoryHTTP(t *testing.T) {
	f, _, config, credential, token, task := taskLeaseHTTPSetup(t)
	other := newIdentityHTTPFixture(t)
	base := "/api/v1/workspaces/" + f.ws.Slug + "/ai-security/inventory/agents"
	now := time.Now().UTC()
	raw := store.AIAgentInventoryManifest{
		SourceID: "private-pilot-agents", ObservedAt: now.Add(-time.Hour),
		Assets: []store.AIAgentObservedAsset{{ID: "private-agent", Name: "private-name", Owner: "private-team", Platform: "dify", Environment: "test", ApplicationID: "app"}},
	}
	rawBody := gatewayHTTPJSON(t, raw)
	identityHTTPRequest(t, f.handler, "POST", base+"/import", rawBody, f.cookie, "", http.StatusBadRequest)
	manifest, err := aiagentinventory.ProjectManualInventory(strings.NewReader(rawBody), []byte(strings.Repeat("k", 32)), []string{"app"})
	if err != nil {
		t.Fatal(err)
	}
	payload := gatewayHTTPJSON(t, manifest)
	identityHTTPRequest(t, f.handler, "POST", base+"/import", strings.Replace(payload, `"applicationId":"app"`, `"applicationId":"unseen-app"`, 1), f.cookie, "", http.StatusBadRequest)
	identityHTTPRequest(t, f.handler, "POST", base+"/import", strings.Replace(payload, `"owner":"configured"`, `"owner":"private-team"`, 1), f.cookie, "", http.StatusBadRequest)
	var count int
	if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM plume.ai_agent_inventory_sources WHERE workspace_id=$1", f.ws.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("invalid manual report created a retained snapshot")
	}
	identityHTTPRequest(t, f.handler, "GET", base, "", f.viewerCookie, "", http.StatusForbidden)
	identityHTTPRequest(t, f.handler, "GET", base, "", other.cookie, "", http.StatusNotFound)
	identityHTTPRequest(t, f.handler, "POST", base+"/import", payload, f.viewerCookie, "", http.StatusForbidden)
	identityHTTPRequest(t, f.handler, "POST", base+"/import", strings.TrimSuffix(payload, "}")+`,"token":"never-ingest"`+"}", f.cookie, "", http.StatusBadRequest)
	identityHTTPRequest(t, f.handler, "POST", base+"/import", payload, f.cookie, "", http.StatusNoContent)
	read := func() store.AIAgentInventory {
		t.Helper()
		r := identityHTTPRequest(t, f.handler, "GET", base+"?applicationId=app&principalId=principal", "", f.cookie, "", http.StatusOK)
		if r.Header().Get("Cache-Control") != "no-store" || strings.Contains(r.Body.String(), token) || strings.Contains(r.Body.String(), "private-team") || strings.Contains(r.Body.String(), "private-pilot-agents") {
			t.Fatal("inventory leaked a credential or omitted cache policy")
		}
		var result store.AIAgentInventory
		if err := json.Unmarshal(r.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	first := read()
	if len(first.Sources) != 1 || first.Sources[0].Stale || !first.CanImport ||
		len(first.Applications) != 1 || first.Applications[0].Coverage != "unverified" ||
		first.Detail == nil || len(first.Detail.Paths) != 1 || !first.Detail.Paths[0].GatewayScoped ||
		len(first.Detail.Tasks) != 1 || first.Detail.Tasks[0].CreatedBy == nil ||
		*first.Detail.Tasks[0].CreatedBy != f.owner.ID || first.Detail.Tasks[0].CredentialID != credential.ID ||
		first.Detail.Tasks[0].LastReceiptAt != nil {
		t.Fatalf("invalid baseline inventory: %+v detail: %+v", first, first.Detail)
	}
	identityHTTPRequest(t, f.handler, "POST", base+"/import", payload, f.cookie, "", http.StatusNoContent)
	if replay := read(); !replay.Sources[0].ReceivedAt.Equal(first.Sources[0].ReceivedAt) {
		t.Fatal("replay advanced source time")
	}
	manifest.ObservedAt = manifest.ObservedAt.Add(-time.Minute)
	identityHTTPRequest(t, f.handler, "POST", base+"/import", gatewayHTTPJSON(t, manifest), f.cookie, "", http.StatusConflict)

	sourceToken := fmt.Sprintf("%x", sha256.Sum256([]byte(f.ws.Slug)))
	source, err := f.repo.CreateAISecurityRuntimeSource(t.Context(), f.ws.ID, f.owner.ID, store.AISecurityRuntimeSourceInput{
		Name: "Pilot runtime", ApplicationID: "app", CatalogDigest: config.CatalogDigest,
	}, sourceToken)
	if err != nil {
		t.Fatal(err)
	}
	observe := func(eventID, digest string) {
		t.Helper()
		record := aisecurity.AuditRecord{
			EventID: eventID, RequestID: "agent-inventory-evidence", Stage: "completed", ObservedAt: now,
			Decision: aisecurity.Decision{Outcome: "allow", Code: "allowed", CatalogVersion: "ai-security-v1",
				CatalogDigest: config.CatalogDigest, RequestDigest: strings.Repeat("c", 64), Kind: "model",
				ApplicationID: "app", PrincipalID: "principal", TaskID: task.ID, TaskPurpose: task.Purpose, TaskScopeDigest: digest},
			Execution: aisecurity.Execution{Attempted: true, Outcome: "succeeded", HTTPStatus: 200},
		}
		if _, err := historicalRuntimeReceipt(f, t.Context(), sourceToken, record); err != nil {
			t.Fatal(err)
		}
	}
	observe(strings.Repeat("b", 32), strings.Repeat("b", 64))
	if receipt := read().Detail.Tasks[0]; receipt.LastReceiptAt != nil {
		t.Fatal("different task scope was reported as an attributed receipt")
	}
	observe(strings.Repeat("a", 32), task.ScopeDigest)
	attributed := read()
	if receipt := attributed.Detail.Tasks[0]; receipt.LastReceiptAt == nil || receipt.LastReceiptSourceID == nil ||
		*receipt.LastReceiptSourceID != source.ID || receipt.LastReceiptOutcome != "succeeded" ||
		attributed.Applications[0].Coverage != "observed_execution" {
		t.Fatalf("valid task receipt was omitted: %+v", receipt)
	}
	if err := f.repo.RevokeAISecurityRuntimeSource(t.Context(), f.ws.ID, f.owner.ID, source.ID); err != nil {
		t.Fatal(err)
	}
	if revoked := read(); revoked.Detail.Tasks[0].LastReceiptAt != nil || revoked.Applications[0].Coverage != "unverified" {
		t.Fatal("revoked source remained current")
	}

	control := strings.Repeat("inventory-fixture-control-", 2)
	t.Setenv("SCARLET_GATEWAY_CONTROL_TOKENS", gatewayHTTPJSON(t, map[string]string{f.ws.Slug: control}))
	machine := func(path string, body any) []byte {
		t.Helper()
		return identityHTTPRequest(t, f.handler, "POST", "/api/v1/internal/ai-gateway"+path,
			gatewayHTTPJSON(t, body), nil, control, http.StatusOK).Body.Bytes()
	}
	fact := gatewaygovernance.TaskCheckInput{
		TaskContext: gatewaygovernance.TaskContext{TaskID: task.ID, TaskStepID: strings.Repeat("d", 64),
			TaskStepDigest: strings.Repeat("d", 64), LeaseProtocolVersion: gatewaygovernance.TaskLeaseProtocolVersion},
		WorkspaceSlug: f.ws.Slug, TokenHash: sessionHash(token), ApplicationID: "app", PrincipalID: "principal",
		CatalogDigest: config.CatalogDigest, Kind: "model", ModelID: "model",
	}
	var grant gatewaygovernance.TaskGrant
	if err := json.Unmarshal(machine("/task/check", fact), &grant); err != nil {
		t.Fatal(err)
	}
	fact.LeaseChainDigest = grant.LeaseChainDigest
	machine("/task/steps/admit", fact)
	var admission store.GatewayAuthorization
	if err := json.Unmarshal(machine("/authorize", store.GatewayAuthorizeInput{
		TaskContext: fact.TaskContext, WorkspaceSlug: f.ws.Slug, TokenHash: fact.TokenHash,
		ApplicationID: "app", PrincipalID: "principal", Kind: "model", ModelID: "model",
		RequestID: fact.TaskStepID, RequestDigest: fact.TaskStepDigest, CatalogDigest: config.CatalogDigest,
		InputBytes: 2, MaxOutputTokens: 8,
	}), &admission); err != nil {
		t.Fatal(err)
	}
	audit := aisecurity.AuditRecord{
		AttemptID: "inventory-test-attempt-001", EventID: strings.Repeat("d", 32), RequestID: fact.TaskStepID,
		Stage: "completed", RuntimeProtocolVersion: aisecurity.RuntimeProtocolVersion, InspectionVersion: aisecurity.InspectionVersion,
		ObservedAt: time.Now().UTC(),
		Decision: aisecurity.Decision{TaskID: task.ID, TaskPurpose: task.Purpose, TaskScopeDigest: task.ScopeDigest,
			LeaseChainDigest: grant.LeaseChainDigest, LeaseProtocolVersion: grant.LeaseProtocolVersion,
			Kind: "model", Outcome: "allow", CatalogDigest: config.CatalogDigest, RequestDigest: fact.TaskStepDigest,
			ApplicationID: "app", PrincipalID: "principal", Categories: []string{}, AllowedDocumentIDs: []string{}},
		Execution: aisecurity.Execution{Attempted: true, Outcome: "succeeded", HTTPStatus: 200},
	}
	postGatewayResultFixture(t, f, control, resultEnvelopeJSON(t, audit, admission.ReservationID, fact.TaskStepDigest), 200)
	stepPage := identityHTTPRequest(t, f.handler, "GET", "/api/v1/workspaces/"+f.ws.Slug+"/ai-gateway/tasks/"+task.ID+"/steps", "", f.viewerCookie, "", 200)
	var results store.GatewayTaskStepPage
	if err := json.Unmarshal(stepPage.Body.Bytes(), &results); err != nil || len(results.Items) != 1 || results.Items[0].ResultEventID == audit.EventID ||
		results.Items[0].StepID == fact.TaskStepID {
		t.Fatal("historical step result included the original identifiers", err)
	}
	result := results.Items[0]
	recovery := fact
	recovery.TaskStepID, recovery.TaskStepDigest = result.StepID, result.StepDigest
	machine("/task/steps/complete", gatewaygovernance.TaskResultCompletion{TaskCheckInput: recovery, EventID: result.ResultEventID})
	// An existing node can still replay its original projected result id.
	machine("/task/steps/complete", gatewaygovernance.TaskResultCompletion{TaskCheckInput: fact, EventID: audit.EventID})
	if gateway := read().Detail.Tasks[0]; gateway.LastReceiptAuditSequence == nil || gateway.LastReceiptAt == nil ||
		gateway.LastReceiptSourceID != nil || gateway.LastReceiptOutcome != "succeeded" {
		t.Fatalf("gateway completion was omitted: %+v", gateway)
	}
	// A later independently authorized receipt has its own provenance. An ineligible
	// source record must leave the retained gateway outcome visible.
	sourceToken = fmt.Sprintf("%x", sha256.Sum256([]byte(f.ws.Slug+"-later")))
	later, err := f.repo.CreateAISecurityRuntimeSource(t.Context(), f.ws.ID, f.owner.ID, store.AISecurityRuntimeSourceInput{
		Name: "Second pilot runtime", ApplicationID: "app", CatalogDigest: config.CatalogDigest,
	}, sourceToken)
	if err != nil {
		t.Fatal(err)
	}
	observe(strings.Repeat("9", 32), task.ScopeDigest)
	if current := read().Detail.Tasks[0]; current.LastReceiptSourceID == nil || *current.LastReceiptSourceID != later.ID || current.LastReceiptAuditSequence != nil {
		t.Fatal("older gateway receipt hid the later authorized source receipt")
	}
	if _, err := f.pool.Exec(t.Context(), `UPDATE plume.ai_security_runtime_events SET record=jsonb_set(record,'{decision,kind}','"private-receipt-fixture"') WHERE source_id=$1`, later.ID); err != nil {
		t.Fatal(err)
	}
	if current := read().Detail.Tasks[0]; current.LastReceiptAuditSequence == nil || current.LastReceiptSourceID != nil || current.LastReceiptKind != "model" {
		t.Fatal("unrecognized result kind replaced attributable execution evidence")
	}
}
