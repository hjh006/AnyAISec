package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func gatewayHTTPJSON(t *testing.T, v any) string {
	t.Helper()
	raw, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return string(raw)
}
func gatewayHTTPConfig() store.GatewayConfig {
	return store.GatewayConfig{Enabled: true, CatalogDigest: strings.Repeat("a", 64), Applications: []store.GatewayApplication{{ID: "app", Name: "App", Enabled: true, PrincipalID: "principal", AllowRag: true, ModelIDs: []string{"model"}, ToolIDs: []string{}, BudgetMicros: 100, RequestsPerMinute: 10, TokensPerMinute: 100}}, Providers: []store.GatewayProvider{{ID: "fixed", Name: "Fixed channel", Provider: "openai", ModelID: "model", UpstreamModel: "fixed-model", EndpointRef: "env:SCARLET_GATEWAY_BIFROST", SecretRef: "env:SCARLET_GATEWAY_API_KEY", Region: "us-east-1", ResponseFormat: "openai_chat", Enabled: true, InputMicrosPerMillion: 1_000_000, OutputMicrosPerMillion: 1_000_000}}}
}
func TestGatewayManagementAndMachineHTTP(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	base := "/api/v1/workspaces/" + f.ws.Slug + "/ai-gateway"
	machine := "/api/v1/internal/ai-gateway"
	cfg := gatewayHTTPConfig()
	configBody := gatewayHTTPJSON(t, map[string]any{"expectedRevision": 0, "enabled": cfg.Enabled, "catalogDigest": cfg.CatalogDigest, "applications": cfg.Applications, "providers": cfg.Providers})
	identityHTTPRequest(t, f.handler, "GET", base, "", nil, "", 401)
	identityHTTPRequest(t, f.handler, "GET", base, "", f.viewerCookie, "", 200)
	identityHTTPRequest(t, f.handler, "PUT", base+"/config", configBody, f.viewerCookie, "", 403)
	identityHTTPRequest(t, f.handler, "PUT", base+"/config", configBody, f.cookie, "", 200)
	identityHTTPRequest(t, f.handler, "PUT", base+"/config", configBody, f.cookie, "", 409)
	identityHTTPRequest(t, f.handler, "POST", base+"/credentials", `{"applicationId":"app","name":"Denied"}`, f.viewerCookie, "", 403)
	created := identityHTTPRequest(t, f.handler, "POST", base+"/credentials", `{"applicationId":"app","name":"One time token"}`, f.cookie, "", 201)
	var credential struct {
		Credential store.GatewayCredential `json:"credential"`
		Token      string                  `json:"token"`
	}
	if e := json.Unmarshal(created.Body.Bytes(), &credential); e != nil || len(credential.Token) != 68 || created.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing one-time credential")
	}
	overview := identityHTTPRequest(t, f.handler, "GET", base, "", f.cookie, "", 200)
	if bytes.Contains(overview.Body.Bytes(), []byte(credential.Token)) || bytes.Contains(overview.Body.Bytes(), []byte(sessionHash(credential.Token))) {
		t.Fatal("credential recovered from overview")
	}
	exported := identityHTTPRequest(t, f.handler, "GET", base+"/config/export", "", f.cookie, "", 200)
	if exported.Header().Get("Content-Disposition") == "" {
		t.Fatal("missing config attachment")
	}
	controlToken := strings.Repeat("c", 40)
	t.Setenv("SCARLET_GATEWAY_CONTROL_TOKENS", gatewayHTTPJSON(t, map[string]string{f.ws.Slug: controlToken}))
	t.Setenv("SCARLET_GATEWAY_CONTROL_TOKEN", "")
	resolve := store.GatewayResolveInput{WorkspaceSlug: f.ws.Slug, TokenHash: sessionHash(credential.Token)}
	body := gatewayHTTPJSON(t, resolve)
	identityHTTPRequest(t, f.handler, "POST", machine+"/resolve", body, nil, "", 401)
	identityHTTPRequest(t, f.handler, "POST", machine+"/resolve", body, nil, strings.Repeat("x", 40), 401)
	legacyScope := identityHTTPRequest(t, f.handler, "POST", machine+"/resolve", body, nil, controlToken, 200)
	if bytes.Contains(legacyScope.Body.Bytes(), []byte(`"modelIds"`)) {
		t.Fatal("ordinary resolution changed the legacy response")
	}
	modelScope := resolve
	modelScope.ModelDiscovery = true
	discovery := identityHTTPRequest(t, f.handler, "POST", machine+"/resolve", gatewayHTTPJSON(t, modelScope), nil, controlToken, 200)
	var discovered store.GatewayIdentity
	if e := json.Unmarshal(discovery.Body.Bytes(), &discovered); e != nil || discovered.ModelIDs == nil || len(*discovered.ModelIDs) != 1 || (*discovered.ModelIDs)[0] != "model" {
		t.Fatal("expected live chat-model scope", discovery.Body.String(), e)
	}
	// The machine request reaches the real mux without browser Origin; control auth remains mandatory.
	foreign := resolve
	foreign.WorkspaceSlug = "other-workspace"
	identityHTTPRequest(t, f.handler, "POST", machine+"/resolve", gatewayHTTPJSON(t, foreign), nil, controlToken, 503)
	identityHTTPRequest(t, f.handler, "POST", machine+"/resolve", `{"workspaceSlug":"`+f.ws.Slug+`","token":"`+credential.Token+`"}`, nil, controlToken, 400)
	in := store.GatewayAuthorizeInput{WorkspaceSlug: f.ws.Slug, TokenHash: resolve.TokenHash, ApplicationID: "app", PrincipalID: "principal", Kind: "model", RequestID: "44444444444444444444444444444444", ModelID: "model", RequestDigest: strings.Repeat("b", 64), CatalogDigest: cfg.CatalogDigest, InputBytes: 2, MaxOutputTokens: 8}
	admitted := identityHTTPRequest(t, f.handler, "POST", machine+"/authorize", gatewayHTTPJSON(t, in), nil, controlToken, 200)
	var auth store.GatewayAuthorization
	if e := json.Unmarshal(admitted.Body.Bytes(), &auth); e != nil || auth.MaxCostMicros != 10 {
		t.Fatalf("authorization %+v err=%v", auth, e)
	}
	replayed := identityHTTPRequest(t, f.handler, "POST", machine+"/authorize", gatewayHTTPJSON(t, in), nil, controlToken, 200)
	var replay store.GatewayAuthorization
	_ = json.Unmarshal(replayed.Body.Bytes(), &replay)
	if !replay.Replayed || replay.ReservationID != auth.ReservationID {
		t.Fatal("replay not marked")
	}
	st := store.GatewaySettlement{WorkspaceSlug: f.ws.Slug, ReservationID: auth.ReservationID, RequestDigest: in.RequestDigest, Audit: &aisecurity.AuditRecord{AttemptID: "attempt-http-00001", EventID: strings.Repeat("d", 32), RequestID: in.RequestID, Stage: "completed", ObservedAt: time.Now().UTC(), Decision: aisecurity.Decision{Kind: in.Kind, Outcome: "allow", CatalogDigest: in.CatalogDigest, RequestDigest: in.RequestDigest, ApplicationID: in.ApplicationID, PrincipalID: in.PrincipalID}, Execution: aisecurity.Execution{Attempted: true, Outcome: "succeeded", HTTPStatus: 200}}}
	st.Audit.ProviderUsage = &aisecurity.GatewayProviderUsage{
		Source: aisecurity.GatewayUsageFixedBifrost, InputTokens: 2, OutputTokens: 3, TotalTokens: 5,
		ResponseIDHash: aisecurity.GatewayProviderResponseIDHash("provider-http-00001"),
	}
	terminal := resultEnvelopeJSON(t, *st.Audit, st.ReservationID, st.RequestDigest)
	postGatewayResultFixture(t, f, controlToken, terminal, 200)
	// The receiver committed, but a customer node restarted before recording its
	// acknowledgement. Recover the original projected receipt against real storage.
	origin := httptest.NewServer(f.handler)
	defer origin.Close()
	journal := filepath.Join(t.TempDir(), "journal")
	scope := sha256.Sum256([]byte(gatewayHTTPJSON(t, []string{origin.URL, f.ws.Slug})))
	dir := fmt.Sprintf("%s.results-%x", journal, scope[:8])
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, st.Audit.EventID+".json")
	if err := os.WriteFile(file, []byte(terminal), 0600); err != nil {
		t.Fatal(err)
	}
	node, err := aisecurity.NewGatewayController(aisecurity.GatewayControllerOptions{URL: origin.URL, Token: controlToken, WorkspaceSlug: f.ws.Slug, AllowLoopback: true, Catalog: func(context.Context) (aisecurity.Config, error) { return aisecurity.Config{}, nil }, ResultJournal: journal})
	if err != nil {
		t.Fatal(err)
	}
	defer node.Close()
	if n, err := node.RecoverPendingResults(t.Context()); err != nil || n != 1 {
		t.Fatalf("recovered=%d err=%v", n, err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("confirmed result file remained")
	}
	var n int
	if err := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM plume.structured_results WHERE workspace_id=$1 AND reservation_id=$2", f.ws.ID, st.ReservationID).Scan(&n); err != nil || n != 1 {
		t.Fatal("settlement replay changed the durable result count")
	}

	identityHTTPRequest(t, f.handler, "POST", machine+"/heartbeat", gatewayHTTPJSON(t, map[string]any{"workspaceSlug": f.ws.Slug, "id": strings.Repeat("a", 64), "version": "scarlet-gateway-v4", "status": "healthy", "failures": 0}), nil, controlToken, 200)
	audit := identityHTTPRequest(t, f.handler, "GET", base+"/audit/export?limit=2", "", f.viewerCookie, "", 200)
	var page store.GatewayAuditPage
	if e := json.Unmarshal(audit.Body.Bytes(), &page); e != nil || !page.Valid || len(page.Items) != 2 {
		t.Fatal("audit export invalid")
	}
	identityHTTPRequest(t, f.handler, "GET", base+"/audit?after=-1", "", f.cookie, "", 400)
	identityHTTPRequest(t, f.handler, "GET", base+"/reservations?limit=100", "", f.cookie, "", 200)
	finops := base + "/finops"
	invoice := finops + "/" + auth.ReservationID + "/invoice"
	invoiceBody := `{"statementRef":"invoice-42","lineRef":"7","currency":"CNY","amountMicros":8}`
	identityHTTPRequest(t, f.handler, "GET", finops, "", f.viewerCookie, "", 403)
	identityHTTPRequest(t, f.handler, "PUT", invoice, invoiceBody, f.viewerCookie, "", 403)
	identityHTTPRequest(t, f.handler, "PUT", invoice, invoiceBody, f.cookie, "", http.StatusGone)
	historicalAmount := int64(12)
	if err := f.repo.RecordGatewayInvoice(t.Context(), f.ws.ID, f.owner.ID, auth.ReservationID, store.GatewayInvoiceInput{
		StatementRef: "invoice-42", LineRef: "7", Currency: "CNY", AmountMicros: &historicalAmount,
	}); err != nil {
		t.Fatal(err)
	}
	finopsReply := identityHTTPRequest(t, f.handler, "GET", finops+"?requestId="+in.RequestID, "", f.cookie, "", 200)
	var costs store.GatewayFinOpsPage
	if e := json.Unmarshal(finopsReply.Body.Bytes(), &costs); e != nil || len(costs.Items) != 1 ||
		costs.Items[0].Invoice == nil || costs.Items[0].Invoice.AmountMicros != historicalAmount ||
		costs.Items[0].Reconciliation != "currency_not_comparable" || finopsReply.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected scoped FinOps response %+v %v", costs, e)
	}
	usage := base + "/usage"
	identityHTTPRequest(t, f.handler, "GET", usage, "", nil, "", 401)
	identityHTTPRequest(t, f.handler, "GET", usage, "", f.viewerCookie, "", 403)
	identityHTTPRequest(t, f.handler, "GET", usage+"?before=invalid", "", f.cookie, "", 400)
	usageReply := identityHTTPRequest(t, f.handler, "GET", usage+"?requestId="+in.RequestID, "", f.cookie, "", 200)
	var usagePage struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(usageReply.Body.Bytes(), &usagePage); err != nil || len(usagePage.Items) != 1 || usageReply.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected usage response %s: %v", usageReply.Body, err)
	}
	usageItem := usagePage.Items[0]
	fields := []string{"reservationId", "requestId", "attempt", "applicationId", "modelId", "provider", "state", "createdAt", "attempted", "providerUsage"}
	if len(usageItem) != len(fields) {
		t.Fatalf("unexpected set of usage fields: %v", usageItem)
	}
	for _, field := range fields {
		if _, ok := usageItem[field]; !ok {
			t.Fatalf("missing usage field %q", field)
		}
	}
	expectedUsage := *st.Audit.ProviderUsage
	expectedUsage.ResponseIDHash = ""
	var measured aisecurity.GatewayProviderUsage
	if err := json.Unmarshal(usageItem["providerUsage"], &measured); err != nil || measured != expectedUsage ||
		string(usageItem["requestId"]) != gatewayHTTPJSON(t, "call-"+auth.ReservationID) || string(usageItem["attempted"]) != "true" {
		t.Fatalf("unexpected call telemetry %s: %v", usageReply.Body, err)
	}
	identityHTTPRequest(t, f.handler, "GET", usage+"?requestId=another-request", "", f.cookie, "", 400)
	for _, query := range []string{"?requestId=" + strings.Repeat("e", 32), "?before=" + auth.ReservationID} {
		empty := identityHTTPRequest(t, f.handler, "GET", usage+query, "", f.cookie, "", 200)
		if err := json.Unmarshal(empty.Body.Bytes(), &usagePage); err != nil || len(usagePage.Items) != 0 {
			t.Fatalf("usage query %s did not exclude the row: %s", query, empty.Body)
		}
	}
	machineExport := machine + "/audit/export?workspaceSlug=" + f.ws.Slug + "&limit=2"
	identityHTTPRequest(t, f.handler, "GET", machineExport, "", f.cookie, "", 401)
	exportedPage := identityHTTPRequest(t, f.handler, "GET", machineExport, "", nil, controlToken, 200)
	var exportedAudit store.GatewayAuditPage
	if e := json.Unmarshal(exportedPage.Body.Bytes(), &exportedAudit); e != nil || !exportedAudit.Valid || exportedAudit.WorkspaceID != f.ws.ID || len(exportedAudit.Items) != 2 {
		t.Fatal("machine audit export not bound to workspace")
	}
	identityHTTPRequest(t, f.handler, "GET", machine+"/audit/export?workspaceSlug=other-workspace", "", nil, controlToken, 503)
	identityHTTPRequest(t, f.handler, "GET", machineExport+"&after=-1", "", nil, controlToken, 400)

	identityHTTPRequest(t, f.handler, "DELETE", fmt.Sprintf("%s/credentials/%d", base, credential.Credential.ID), "", f.viewerCookie, "", 403)
	identityHTTPRequest(t, f.handler, "DELETE", fmt.Sprintf("%s/credentials/%d", base, credential.Credential.ID), "", f.cookie, "", 204)
	identityHTTPRequest(t, f.handler, "POST", machine+"/resolve", body, nil, controlToken, 403)
	// Prefix resemblance does not exempt arbitrary paths or methods from the browser Origin policy.
	r := httptest.NewRequest(http.MethodPut, machine+"/resolve", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+controlToken)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("PUT machine exemption: %d", w.Code)
	}
}
