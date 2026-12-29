package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/apisecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/classificationml"
	"github.com/hjh006/scarlet-plume/backend/internal/classificationstandards"
	"github.com/hjh006/scarlet-plume/backend/internal/collector"
	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

// Exercise the real router, session/tenant middleware, service and storage.
// The shared helper leaves authorization expectations explicit at each call.
type contractClient struct {
	identityHTTPFixture
	t    *testing.T
	base string
}

func contractFor(t *testing.T, f identityHTTPFixture) contractClient {
	return contractClient{f, t, "/api/v1/workspaces/" + f.ws.Slug}
}
func newContractClient(t *testing.T) contractClient { return contractFor(t, newIdentityHTTPFixture(t)) }
func (c contractClient) call(method, path string, input any, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
	c.t.Helper()
	body := ""
	if b, ok := input.(string); ok {
		body = b
	} else if input != nil {
		body = gatewayHTTPJSON(c.t, input)
	}
	return identityHTTPRequest(c.t, c.handler, method, c.base+path, body, cookie, "", status)
}
func (c contractClient) role(role string) int64 {
	c.t.Helper()
	var id int64
	if e := c.pool.QueryRow(c.t.Context(), `UPDATE plume.memberships SET role=$2 WHERE workspace_id=$1 AND user_id<>$3 RETURNING user_id`, c.ws.ID, role, c.owner.ID).Scan(&id); e != nil {
		c.t.Fatal(e)
	}
	return id
}
func contractDecode[T any](t *testing.T, r *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if e := json.Unmarshal(r.Body.Bytes(), &value); e != nil {
		t.Fatal(e)
	}
	return value
}
func TestCapabilityReadContracts(t *testing.T) {
	c := newContractClient(t)
	other := newIdentityHTTPFixture(t)
	for _, path := range []string{
		"/ai-security/markets", "/ai-security/runtime-sources", "/ai-defense/cases",
		"/automation/managed", "/catalog/summary", "/discovery/rules",
		"/classification/assets", "/classification/knowledge", "/classification/publications", "/classification/taxonomy", "/classification/training/models",
		"/activities", "/api-security/runtime/findings", "/api-security/runtime/routes", "/api-validation/plans", "/endpoint/devices",
		"/operations-reports", "/audit/actions/export", "/overview",
	} {
		t.Run(strings.TrimPrefix(path, "/"), func(t *testing.T) {
			d := contractFor(t, c.identityHTTPFixture)
			d.call("GET", path, nil, nil, 401)
			d.call("GET", path, nil, other.cookie, 404)
			w := d.call("GET", path, nil, c.cookie, 200)
			if w.Body.Len() == 0 {
				t.Fatal("empty result")
			}
			if path == "/automation/managed" && !bytes.Contains(w.Body.Bytes(), []byte(`"enabled":false`)) {
				t.Fatal("standard service incorrectly advertises managed execution")
			}
		})
	}
}

func TestCapabilityAssetAndLegacyTrainingHTTP(t *testing.T) {
	c := newContractClient(t)
	const marker = "legacyprivateclassifier"
	asset := map[string]string{"name": marker, "system": "synthetic"}
	c.call("POST", "/assets", asset, c.viewerCookie, 403)
	a := contractDecode[store.Asset](t, c.call("POST", "/assets", asset, c.cookie, 201))
	if a.ID == 0 {
		t.Fatal("asset not created")
	}
	model, evaluation, e := classificationml.Train([]classificationml.Example{
		{Text: marker + " invoice", Category: "business", Split: "train"},
		{Text: marker + " purchase", Category: "business", Split: "train"},
		{Text: marker + " total", Category: "business", Split: "train"},
		{Text: "phone caller", Category: "personal", Split: "train"},
		{Text: "phone contact", Category: "personal", Split: "train"},
		{Text: "phone customer", Category: "personal", Split: "train"},
		{Text: marker + " invoice total", Category: "business", Split: "evaluation"},
		{Text: "phone caller contact", Category: "personal", Split: "evaluation"},
	}, .55)
	if e != nil {
		t.Fatal(e)
	}
	var id int64
	if e = c.pool.QueryRow(t.Context(), `INSERT INTO plume.classification_training_models(workspace_id,name,model,dataset,dataset_digest,model_digest,evaluation,created_by)
 VALUES($1,$2,$3,'[]',$4,$5,$6,$7) RETURNING id`, c.ws.ID, marker, model, strings.Repeat("a", 64), classificationml.Digest(model), evaluation, c.owner.ID).Scan(&id); e != nil {
		t.Fatal(e)
	}
	path := fmt.Sprintf("/classification/training/models/%d", id)
	result := c.call("GET", path, nil, c.cookie, 200)
	if bytes.Contains(result.Body.Bytes(), []byte(marker)) {
		t.Fatal("legacy tokens exposed")
	}
	request := map[string]int64{"assetId": a.ID, "revision": 0}
	c.call("POST", path+"/predict", request, c.viewerCookie, 403)
	r := c.call("POST", path+"/predict", request, c.cookie, 201)
	prediction := contractDecode[store.ClassificationTrainingPrediction](t, r)
	if prediction.Category != "business" || prediction.ID == 0 || bytes.Contains(r.Body.Bytes(), []byte(marker)) {
		t.Fatal("projection", prediction.ID)
	}
	request["revision"] = 2
	c.call("POST", path+"/predict", request, c.cookie, 409)
	other := newContractClient(t)
	other.call("GET", path, nil, other.cookie, 404)
}

func TestCapabilitySCIMReplacementAndMembershipRemoval(t *testing.T) {
	c := newContractClient(t)
	base := "/ai-gateway/identity"
	c.call("PUT", base, `{"expectedRevision":0,"enabled":true,"issuer":"https://issuer.example.invalid","clientId":"client","clientSecretRef":"env:SCARLET_IDP_TEST_SECRET","scimEnabled":true,"defaultRole":"viewer","groupRoles":{"operators":"operator"}}`, c.cookie, 200)
	token := contractDecode[struct{ Token string }](t, c.call("POST", base+"/scim-token", "{}", c.cookie, 201)).Token
	prefix := "/scim/v2/" + c.ws.Slug
	scim := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return identityHTTPRequest(t, c.handler, method, prefix+path, body, nil, token, status)
	}
	identityHTTPRequest(t, c.handler, "GET", prefix+"/Groups", "", nil, strings.Repeat("x", 43), 401)
	user := `{"schemas":["` + scimUserSchema + `"],"externalId":"subject","userName":"first@example.invalid","active":true}`
	id := contractDecode[struct{ ID string }](t, scim("POST", "/Users", user, 201)).ID
	scim("GET", "/Users/"+id, "", 200)
	scim("PUT", "/Users/"+id, `{"active":"not-a-boolean"}`, 400)
	scim("PUT", "/Users/"+id, strings.Replace(user, "first@", "changed@", 1), 200)
	group := `{"schemas":["` + scimGroupSchema + `"],"externalId":"operators","displayName":"Operators","members":[{"value":"` + id + `"}]}`
	gid := contractDecode[struct{ ID string }](t, scim("POST", "/Groups", group, 201)).ID
	path := "/Groups/" + gid
	scim("GET", "/Groups", "", 200)
	scim("GET", path, "", 200)
	check := func(want string) {
		t.Helper()
		v, e := c.repo.IdentityUsers(t.Context(), c.ws.ID, c.owner.ID)
		if e != nil || len(v) != 1 || v[0].Role != want {
			t.Fatalf("role want=%s: %+v %v", want, v, e)
		}
	}
	check("operator")
	scim("PATCH", path, `{"schemas":["`+scimPatchSchema+`"],"Operations":[{"op":"replace","path":"members","value":[]}]}`, 200)
	check("viewer")
	scim("PUT", path, strings.Replace(group, `"members":[`, `"members":[{"value":"invalid"},`, 1), 400)
	check("viewer")
	scim("PUT", path, group, 200)
	check("operator")
	scim("PATCH", path, `{"schemas":["`+scimPatchSchema+`"],"Operations":[{"op":"replace","path":"role","value":"owner"}]}`, 400)
	check("operator")
	scim("DELETE", path, "", 204)
	check("viewer")
	scim("GET", path, "", 404)
	scim("DELETE", path, "", 404)
	check("viewer")
}

func TestCapabilityApprovalsAndPackReview(t *testing.T) {
	c := newContractClient(t)
	ctx := t.Context()
	if _, err := c.repo.SaveAISecurityConfiguration(ctx, c.ws.ID, c.owner.ID, 0, contractApprovalCatalog()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	ref := store.CatalogApprovalRequest{RequestID: "0123456789abcdef0123456789abcdef", ApplicationID: "app", PrincipalID: "principal", ToolID: "tool", Action: "update", TargetRef: 1, ArgumentRefs: []store.CatalogArgumentRef{{Key: 1, Value: 1}}, IssuedAt: now, ExpiresAt: now.Add(time.Minute)}
	const base = "/ai-security/approvals"
	request := map[string]any{"request": ref, "expectedRevision": 1}
	c.call("POST", base, request, c.viewerCookie, 403)
	c.call("POST", base, map[string]any{"request": ref, "expectedRevision": 42}, c.cookie, 409)
	proposal := contractDecode[store.AISecurityApproval](t, c.call("POST", base, request, c.cookie, 201))
	path := fmt.Sprintf("%s/%d/review", base, proposal.ID)
	decision := `{"decision":"approved","note":"Independent exact-action approval"}`
	c.call("POST", path, decision, c.cookie, 403)
	c.call("POST", path, decision, c.viewerCookie, 403)
	c.role("reviewer")
	v := contractDecode[store.AISecurityApproval](t, c.call("POST", path, decision, c.viewerCookie, 200))
	if v.Status != "approved" || v.ID != proposal.ID {
		t.Fatal("invalid review")
	}
	c.call("POST", path, decision, c.viewerCookie, 409)
	pack, err := c.repo.ImportAISecurityRegressionPack(ctx, c.ws.ID, c.owner.ID, "", store.BaselineAISecurityRegressionPack())
	if err != nil {
		t.Fatal(err)
	}
	const plan = "/ai-security/continuous-verification"
	options := contractDecode[[]store.VerificationPackOption](t, c.call("GET", plan+"/packs", nil, c.viewerCookie, 200))
	if len(options) != 1 || !options[0].CanReview {
		t.Fatal("options", options)
	}
	review := fmt.Sprintf("%s/packs/%d/review", plan, pack.ID)
	body := map[string]any{"digest": pack.Digest, "approved": true, "revision": 0}
	c.call("POST", review, body, c.cookie, 403)
	c.call("POST", review, body, c.viewerCookie, 204)
	c.call("POST", review, body, c.viewerCookie, 409)
	state := contractDecode[store.ContinuousVerificationState](t, c.call("PUT", plan, map[string]any{"enabled": false, "expectedRevision": 0, "intervalHours": 6, "pack": store.VerificationPin{ID: pack.ID, Revision: 1, Digest: pack.Digest}}, c.cookie, 200))
	if state.Pack == nil || state.Pack.ID != pack.ID {
		t.Fatal("pin not saved")
	}
}

func TestCapabilityDefenseAttributionAndCacheRevision(t *testing.T) {
	f, _, _, _, _, _ := taskLeaseHTTPSetup(t)
	c := contractFor(t, f)
	const base = "/ai-defense"
	c.call("POST", base+"/observers", `{"name":"app","mode":"listen","requireActivity":true}`, c.cookie, 201)
	view := contractDecode[store.DefenseLandscape](t, c.call("GET", base+"/landscape", nil, c.cookie, 200))
	if len(view.Pending) == 0 {
		t.Fatal("missing pending source")
	}
	p := view.Pending[0]
	in := store.DefenseLinkInput{Key: p.Key, Signature: p.Signature, ApplicationID: "app"}
	c.call("PUT", base+"/attribution", in, c.viewerCookie, 403)
	c.call("PUT", base+"/attribution", in, c.cookie, 204)
	c.call("PUT", base+"/attribution", in, c.cookie, 409)
	const invalidate = "/ai-gateway/cache/invalidate"
	const body = `{"applicationId":"app"}`
	c.call("POST", invalidate, body, c.viewerCookie, 403)
	var old, now int64
	revision := func(v *int64) {
		if e := c.pool.QueryRow(t.Context(), `SELECT revision FROM plume.ai_gateway_settings WHERE workspace_id=$1`, c.ws.ID).Scan(v); e != nil {
			t.Fatal(e)
		}
	}
	revision(&old)
	c.call("POST", invalidate, `{"applicationId":"app","unapproved":true}`, c.cookie, 400)
	c.call("POST", invalidate, body, c.cookie, 200)
	revision(&now)
	if now != old+1 {
		t.Fatal("cache revision did not advance")
	}
}

func TestCapabilityCatalogAndDiscoveryMutations(t *testing.T) {
	c := newContractClient(t)
	const body = `{"version":1,"source":"site","records":[{"sourceRef":"local-id","name":"customer-private-name","kind":"application"}]}`
	data, _, err := store.ProjectCMDBDocument([]byte(body), "site", make([]byte, 32), false, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c.call("POST", "/catalog/cmdb", body, c.cookie, 400)
	c.call("POST", "/catalog/cmdb", data, c.viewerCookie, 403)
	c.call("POST", "/catalog/cmdb", data, c.cookie, 200)
	c.call("POST", "/catalog/cmdb", data, c.cookie, 200)
	entries, e := c.repo.ListCatalogEntries(t.Context(), c.ws.ID, "application", "")
	if e != nil || len(entries) != 1 {
		t.Fatal("not idempotent", len(entries), e)
	}
	path := fmt.Sprintf("/catalog/%d", entries[0].ID)
	input := map[string]any{"revision": entries[0].Revision, "metadata": map[string]string{"region": "CN"}}
	c.call("PUT", path+"/metadata", input, c.viewerCookie, 403)
	c.call("PUT", path+"/metadata", input, c.cookie, 200)
	c.call("PUT", path+"/metadata", input, c.cookie, 409)
	history := c.call("GET", path+"/history", nil, c.viewerCookie, 200)
	if bytes.Contains(history.Body.Bytes(), []byte("customer-private-name")) {
		t.Fatal("raw metadata returned")
	}
	const rule = `{"key":"customer.business","version":1,"kind":"keyword","target":"metadata","category":"business","status":"draft"}`
	const pub = `{"key":"customer.business","version":1}`
	c.call("POST", "/discovery/rules/references", rule, c.viewerCookie, 403)
	c.call("POST", "/discovery/rules/references", rule, c.cookie, 201)
	c.call("POST", "/discovery/rules/references", rule, c.cookie, 409)
	c.call("POST", "/discovery/rules/publish", pub, c.viewerCookie, 403)
	c.call("POST", "/discovery/rules/publish", pub, c.cookie, 200)
	c.call("POST", "/discovery/rules/publish", pub, c.cookie, 409)
	const source = `{"source":"mysql-local","provider":"mysql","system":"mysql","database":"approved","scopes":[],"service":"","intervalMinutes":15,"enabled":true,"revision":0}`
	type result struct {
		Source store.DiscoverySource
		Token  string
	}
	created := contractDecode[result](t, c.call("POST", "/discovery/sources", source, c.cookie, 200))
	sp := fmt.Sprintf("/discovery/sources/%d", created.Source.ID)
	next := strings.Replace(strings.Replace(source, `"revision":0`, fmt.Sprintf(`"revision":%d`, created.Source.Revision), 1), ":15,", ":30,", 1)
	c.call("PUT", sp, next, c.viewerCookie, 403)
	saved := contractDecode[result](t, c.call("PUT", sp, next, c.cookie, 200))
	if saved.Token != "" || saved.Source.Revision <= created.Source.Revision {
		t.Fatal("unsafe update response")
	}
	c.call("PUT", sp, next, c.cookie, 409)
	collect := map[string]any{"revision": saved.Source.Revision, "mode": "collect"}
	c.call("POST", sp+"/run", collect, c.viewerCookie, 403)
	c.call("POST", sp+"/run", collect, c.cookie, 202)
	collect["mode"] = "test"
	c.call("POST", sp+"/run", collect, c.cookie, 409)
	claim, err := c.repo.ClaimDiscovery(t.Context(), sessionHash(created.Token), strings.Repeat("7", 32))
	if err != nil || claim == nil || claim.Mode != "collect" {
		t.Fatal("dispatch", err)
	}
	c.call("PUT", "/classification/standards/default", map[string]string{"standardId": classificationstandards.DefaultID}, c.viewerCookie, 403)
	c.call("PUT", "/classification/standards/default", map[string]string{"standardId": classificationstandards.DefaultID}, c.cookie, 200)
}

func TestCapabilityBoundInspectionAndControlReceipts(t *testing.T) {
	c := newContractClient(t)
	ctx, repo, ws := t.Context(), c.repo, c.ws
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	config := store.ManagedPostgresInput{Host: "fixture-db", Port: 5432, Database: "app_db", User: "reader", Schemas: []string{"inventory"}, IntervalMinutes: 5, EncryptedPassword: []byte("fixture")}
	job, err := repo.CreateManagedPostgresJob(ctx, ws.ID, c.owner.ID, "Scoped PostgreSQL", sessionHash(ws.Slug+"-pg"), config)
	must(err)
	table := collector.PostgreSQLTable{Asset: collector.Asset{SourceRef: "inventory.actual_contacts", Name: "actual_contacts"}, Schema: "inventory", Owner: "source_owner", MetadataStatus: "complete", Columns: []collector.PostgreSQLColumn{{Name: "value", Type: "text", BaseType: "text", Ordinal: 1, CanSelect: true}}, Grants: []collector.PostgreSQLGrant{{Grantee: "PUBLIC", Grantor: "source_owner", Public: true, Privilege: "SELECT", SchemaUsage: true}}, PublicSelect: true, PublicSchemaUsage: true, PublicSelectColumns: []string{}, Constraints: []collector.PostgreSQLConstraint{}, Warnings: []string{}}
	must(repo.QueueManagedPostgresJob(ctx, ws.ID, c.owner.ID, job.ID))
	claim, err := repo.ClaimManagedPostgresJob(ctx, ws.Slug+"-claim", time.Minute)
	must(err)
	if claim == nil || claim.JobID != job.ID {
		t.Fatal("could not claim fixture source")
	}
	_, err = repo.FinishManagedPostgresJob(ctx, *claim, store.AutomationDelivery{Digest: sessionHash(ws.Slug + "-scan"), ObservedAt: time.Now().UTC(), Assets: []store.CollectedAsset{{SourceRef: table.SourceRef, Name: table.Name}}, PostgresTables: []collector.PostgreSQLTable{table}})
	must(err)
	assets, err := repo.ListAssets(ctx, ws.ID, 0, 20)
	must(err)
	if len(assets) != 1 {
		t.Fatalf("unexpected fixture assets: %+v", assets)
	}
	asset := assets[0]
	_, err = c.pool.Exec(ctx, `UPDATE plume.assets SET name='Display name is not a SQL identifier' WHERE id=$1`, asset.ID)
	must(err)
	check, err := repo.CreateCheck(ctx, ws.ID, c.owner.ID, store.CheckInput{AssetID: asset.ID, RequirementCode: "G03", OwnerTeam: "Security", Note: "Observed public table grant"})
	must(err)

	c.call("GET", fmt.Sprintf("/assets/%d/postgresql", asset.ID), nil, c.cookie, 200)
	binding := fmt.Sprintf("/checks/%d/postgresql", check.ID)
	req := map[string]int64{"jobId": job.ID}
	c.call("POST", binding, req, c.viewerCookie, 403)
	c.call("POST", binding, `{"jobId":0}`, c.cookie, 400)
	c.call("POST", binding, req, c.cookie, 204)
	detailPath := fmt.Sprintf("/classification/assets/%d", asset.ID)
	old := contractDecode[store.AssetClassificationDetail](t, c.call("GET", detailPath, nil, c.cookie, 200))
	if old.Collection == nil || old.Collection.State != "migration_required" {
		t.Fatal("managed status", old.Collection)
	}
	reviewer := c.role("reviewer")
	token, err := sessionToken()
	must(err)
	token = runtimeTokenPrefix + token
	src, err := repo.CreateOperationsSource(ctx, ws.ID, c.owner.ID, store.OperationsSourceInput{Name: "Synthetic control", Kind: "postgres_control", OwnerTeam: "Security", JobID: job.ID}, sessionHash(token))
	must(err)
	input := store.ControlActionInput{Kind: "revoke_select", OperationsSourceID: src.ID, AssetID: asset.ID, CheckID: check.ID, Reason: "Synthetic approval", DurationMinutes: 5}
	action, err := repo.CreateControlAction(ctx, ws.ID, c.owner.ID, input)
	must(err)
	action, err = repo.ApproveControlAction(ctx, ws.ID, reviewer, action.ID, action.Revision)
	must(err)
	// No executor or remote database participates. Only client protocol,
	// authority, revision and replay behavior are being exercised here.
	post := func(path string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		return identityHTTPRequest(t, c.handler, "POST", path, gatewayHTTPJSON(t, body), nil, token, status)
	}
	post(postgresControlClaimPath, map[string]int64{"actionId": action.ID}, 400)
	claimResult := contractDecode[struct{ Command *store.ControlCommand }](t, post(postgresControlClaimPath, struct{}{}, 200))
	command := claimResult.Command
	if command == nil || command.ID != action.ID || command.Phase != "apply" || command.Lease == "" {
		t.Fatal("missing claim")
	}
	had, has := true, false
	receipt := store.ControlReceipt{ActionID: command.ID, Revision: command.Revision, Lease: command.Lease, Result: store.ControlResult{Phase: "apply", Success: true, Code: "select_revoked", HadSelect: &had, HasSelect: &has, ObservedAt: command.IssuedAt}}
	identityHTTPRequest(t, c.handler, "POST", postgresControlReceiptsPath, gatewayHTTPJSON(t, receipt), nil, runtimeTokenPrefix+strings.Repeat("a", 43), 401)
	wrong := receipt
	wrong.Lease = "incorrect-lease"
	post(postgresControlReceiptsPath, wrong, 409)
	post(postgresControlReceiptsPath, receipt, 200)
	post(postgresControlReceiptsPath, receipt, 200)
	receipt.Result.ObservedAt = receipt.Result.ObservedAt.Add(time.Millisecond)
	post(postgresControlReceiptsPath, receipt, 409)
	saved, err := repo.ControlAction(ctx, ws.ID, c.owner.ID, action.ID)
	must(err)
	if saved.Status != "applied" {
		t.Fatal("receipt not confirmed")
	}
}

func TestCapabilityRuntimeRiskHTTP(t *testing.T) {
	c := newContractClient(t)
	const base = "/api-security/runtime"
	input := map[string]string{"name": "Risk observer", "service": "Risk fixture", "kind": "gateway"}
	c.call("POST", base+"/sources", input, c.viewerCookie, 403)
	c.call("POST", base+"/sources", `{"service":"Risk fixture","name":"Risk observer","kind":"invalid"}`, c.cookie, 400)
	source := contractDecode[struct {
		Token  string
		Source store.RuntimeSource
	}](t, c.call("POST", base+"/sources", input, c.cookie, 201))
	if source.Token == "" || source.Source.ID == 0 {
		t.Fatal("registration")
	}
	// Compatibility fixture for a historical contract in an isolated store.
	_, e := c.repo.ImportAPISecurityScan(t.Context(), c.ws.ID, c.owner.ID, input["service"], sessionHash("opening"), apisecurity.Scan{Version: "3.1.0", Operations: []apisecurity.Operation{{Method: "GET", Path: "/registered", Auth: "required"}}})
	if e != nil {
		t.Fatal(e)
	}
	_, e = c.repo.DeliverRuntimeBatch(t.Context(), "gateway", sessionHash(source.Token), sessionHash("opening request"), []runtimesecurity.Observation{{Method: "GET", Route: "/observed", Status: 200, ObservedAt: time.Now().UTC()}})
	if e != nil {
		t.Fatal(e)
	}
	list, e := c.repo.RuntimeFindingResults(t.Context(), c.ws.ID, false)
	if e != nil || len(list) != 1 {
		t.Fatal("runtime event not projected", len(list), e)
	}
	path := fmt.Sprintf("%s/findings/%d/triage", base, list[0].ID)
	risk := store.RuntimeRiskInput{Severity: "high", OwnerTeam: "Operations", DueDate: time.Now().UTC().AddDate(0, 0, 5).Format(time.DateOnly), Reason: "triage-private-reason"}
	c.call("PUT", path, risk, c.viewerCookie, 403)
	w := c.call("PUT", path, risk, c.cookie, 200)
	if bytes.Contains(w.Body.Bytes(), []byte(risk.Reason)) {
		t.Fatal("raw reason exposed")
	}
	c.call("PUT", path, risk, c.cookie, 409)
	list, e = c.repo.RuntimeFindingResults(t.Context(), c.ws.ID, false)
	if e != nil || list[0].Risk == nil || list[0].Risk.Severity != "high" {
		t.Fatal("triage not saved")
	}
	referred := contractDecode[store.SecurityWork](t, c.call("POST", "/ai-defense/work", map[string]any{"kind": "finding", "id": list[0].ID}, c.cookie, 200))
	if referred.SourceID != list[0].ID || referred.CaseID == 0 {
		t.Fatal("no associated work")
	}
}

func verifyBehaviorReviewHTTP(t *testing.T, f identityHTTPFixture) {
	t.Helper()
	c := contractFor(t, f)
	const path = "/ai-security/agent-behavior"
	report := contractDecode[store.AgentBehaviorReport](t, c.call("GET", path, nil, c.cookie, 200))
	if report.Evaluation == nil || len(report.Evaluation.Candidates) != 1 {
		t.Fatalf("missing verified historical step: %d/%d", report.VerifiedSteps, report.ScannedSteps)
	}
	body := map[string]any{"receiptId": report.Evaluation.Candidates[0].ReceiptID, "rule": "repeated_denials", "expected": false}
	c.call("POST", path+"/labels", body, c.viewerCookie, 403)
	label := contractDecode[store.BehaviorLabel](t, c.call("POST", path+"/labels", body, c.cookie, 201))
	route := fmt.Sprintf("%s/labels/%d/review", path, label.ID)
	review := map[string]bool{"approve": true}
	c.call("POST", route, review, c.cookie, 403)
	c.role("reviewer")
	c.call("POST", route, review, c.viewerCookie, 200)
	c.call("POST", route, review, c.viewerCookie, 200)
	c.call("POST", route, map[string]bool{"approve": false}, c.viewerCookie, 409)
	after := contractDecode[store.AgentBehaviorReport](t, c.call("GET", path, nil, c.cookie, 200))
	if after.Evaluation.Scorecard.Reviewed.Candidate.TN != 1 {
		t.Fatal("review had no effect")
	}
}
