package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/knowledgetest"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
)

// Exercise a separate customer process, with only its own credentials. The
// controller never has direct access to this database or its receipt log.
func pilotSource(t *testing.T, workspace string, f knowledgetest.Fixture) (aisecurity.DocumentSource, func()) {
	t.Helper()
	if !filepath.IsAbs(contractBinaries()) {
		t.Fatal("absolute client path required")
	}
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	addr := listener.Addr().String()
	if e = listener.Close(); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	const name = "ai-document-file-source"
	cmd := exec.CommandContext(ctx, filepath.Join(contractBinaries(), name), "-local", "-listen", addr, "-workspace", workspace,
		"-knowledge-dsn-file", f.ReaderPath, "-token-file", f.TokenPath, "-knowledge-proof-key-file", f.KeyPath, "-knowledge-receipts", f.Log)
	cmd.Env = []string{}
	if e = cmd.Start(); e != nil {
		cancel()
		t.Fatal("knowledge process not started")
	}
	exited := make(chan struct{})
	go func() { defer close(exited); _ = cmd.Wait() }()
	stop := sync.OnceFunc(func() { cancel(); <-exited })
	t.Cleanup(stop)
	base := "http://" + addr
	httpClient := &http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for deadline := time.Now().Add(10 * time.Second); ; {
		select {
		case <-exited:
			t.Fatal("knowledge process unavailable")
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("knowledge source did not become ready")
		}
		resp, e := httpClient.Get(base + "/healthz")
		if e == nil {
			resp.Body.Close()
			if resp.StatusCode == 204 {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	resolve, e := aisecurity.NewHTTPDocumentSourceForWorkspace(base+"/resolve", f.Token, workspace, true)
	if e != nil {
		t.Fatal(e)
	}
	return resolve, func() {
		stop()
		args := []string{"-verify-knowledge-receipts", "-workspace", workspace, "-knowledge-receipts", f.Log, "-knowledge-proof-key-file", f.KeyPath}
		raw := runCustomerTool(t, name, []string{}, nil, true, args...)
		var status struct {
			Tail                                     string
			Records, Authorized, Denied, Unavailable int
			AnchorChecked                            bool
		}
		if json.Unmarshal(raw, &status) != nil || status.Records != status.Authorized+status.Denied+status.Unavailable || status.Denied < 1 || status.Authorized < 3 || status.Unavailable < 1 || status.AnchorChecked || len(status.Tail) != 64 {
			t.Fatal("local decisions missing")
		}
		args = append(args, "-knowledge-expected-tail")
		raw = runCustomerTool(t, name, []string{}, nil, true, append(args, status.Tail)...)
		if json.Unmarshal(raw, &status) != nil || !status.AnchorChecked {
			t.Fatal("anchor was not checked")
		}
		runCustomerTool(t, name, []string{}, nil, false, append(args, strings.Repeat("0", 64))...)
		t.Logf("verified local receipts authorized=%d denied=%d unavailable=%d", status.Authorized, status.Denied, status.Unavailable)
	}
}

func pilotCatalog() aisecurity.Config {
	catalog := aisecurity.DefaultConfig()
	catalog.Applications = []aisecurity.Application{{ID: "app", Name: "Support", Enabled: true, PrincipalIDs: []string{"alice"}, ModelIDs: []string{"model"}, ToolIDs: []string{"lookup"}, DocumentIDs: []string{"doc"}, RequireTask: true}}
	catalog.Principals = []aisecurity.Principal{{ID: "alice", Enabled: true, ApplicationIDs: []string{"app"}}}
	catalog.Models = []aisecurity.Model{{ID: "model", Enabled: true, EndpointRef: "model", Provider: "openai", Region: "us-east-1", UpstreamModel: "fixed-model", ResponseFormat: "openai_chat", AllowedApplicationIDs: []string{"app"}}}
	catalog.Tools = []aisecurity.Tool{{ID: "lookup", Enabled: true, EndpointRef: "tool", AllowedPrincipalIDs: []string{"alice"}, AllowedApplicationIDs: []string{"app"}, Actions: []string{"read"}, Targets: []string{"item1"}}}
	catalog.Documents = []aisecurity.Document{{ID: "doc", KnowledgeBaseID: "knowledge", Version: "v1", ACLVersion: "acl1", Enabled: true, AllowedPrincipalIDs: []string{"alice"}, IntegrityDigest: sessionHash("Synthetic support reference")}}
	catalog.Policy.AllowedModelRegions = []string{"us-east-1"}
	catalog.Policy.RequirePinnedSourceContent = true
	return catalog
}

func pilotTask(t *testing.T, c contractClient, catalog aisecurity.Config) (string, string) {
	t.Helper()
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	saved, e := c.repo.SaveAISecurityConfiguration(ctx, c.ws.ID, c.owner.ID, 0, catalog)
	must(e)
	pack, e := c.repo.ImportAISecurityRegressionPack(ctx, c.ws.ID, c.owner.ID, "", store.BaselineAISecurityRegressionPack())
	must(e)
	result, e := c.repo.RunAISecurityRegression(ctx, c.ws.ID, c.owner.ID, pack.ID)
	must(e)
	_, e = c.repo.PublishAISecurity(ctx, c.ws.ID, c.role("reviewer"), saved.Revision, result.ID, "Independent knowledge pilot publication")
	must(e)
	cfg := gatewayHTTPConfig()
	cfg.CatalogDigest = aisecurity.ConfigDigest(catalog)
	app := &cfg.Applications[0]
	app.PrincipalID = "alice"
	app.RequireTask = true
	app.ToolIDs = []string{"lookup"}
	app.BudgetMicros, app.TokensPerMinute, app.RequestsPerMinute = 100000, 100000, 120
	_, e = c.repo.SaveGatewayConfig(ctx, c.ws.ID, c.owner.ID, 0, cfg)
	must(e)
	credential, token, e := c.repo.CreateGatewayCredential(ctx, c.ws.ID, c.owner.ID, "app", "Synthetic support pilot")
	must(e)
	task, e := c.repo.CreateGatewayTask(ctx, c.ws.ID, c.owner.ID, store.GatewayTaskInput{ApplicationID: "app", PrincipalID: "alice", CredentialID: credential.ID,
		Purpose: "support", CatalogDigest: cfg.CatalogDigest, ModelIDs: []string{"model"}, DocumentIDs: []string{"doc"}, ToolIDs: []string{"lookup"},
		ToolScopes: []gatewaygovernance.TaskToolScope{{ToolID: "lookup", Actions: []string{"read"}, Targets: []string{"item1"}}},
		MaxSteps:   20, BudgetMicros: 90000, ExpiresAt: time.Now().Add(time.Hour)})
	must(e)
	return token, task.ID
}

// Test the real gateway and central controller against a customer ACL process.
// Only the model and read-only tool are synthetic, with explicit hit counters.
func TestKnowledgeGatewayContract(t *testing.T) {
	if contractBinaries() == "" {
		t.Skip("requires the scoped HTTP contract client bundle")
	}
	c := newContractClient(t)
	ctx := t.Context()
	fixture := knowledgetest.New(t, c.ws.Slug, "../../cmd/ai-document-file-source/testdata/knowledge.sql")
	resolve, verify := pilotSource(t, c.ws.Slug, fixture)
	catalog := pilotCatalog()
	token, task := pilotTask(t, c, catalog)
	secret := strings.Repeat("knowledge-gateway-control-", 2)
	t.Setenv("SCARLET_GATEWAY_CONTROL_TOKENS", gatewayHTTPJSON(t, map[string]string{c.ws.Slug: secret}))
	var receiptMu sync.Mutex
	var unknown []byte
	var headers http.Header
	controller := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, e := io.ReadAll(r.Body)
		if e != nil {
			w.WriteHeader(400)
			return
		}
		for _, marker := range []string{"Synthetic support reference", "employee-11", "summarize the reference", "local-only-knowledge-request", "synthetic answer", fixture.Token, token} {
			if bytes.Contains(raw, []byte(marker)) {
				t.Errorf("private source material reached %s", r.URL.Path)
			}
		}
		if strings.HasSuffix(r.URL.Path, "/results") && bytes.Contains(raw, []byte(`"outcome":"unknown"`)) {
			receiptMu.Lock()
			unknown = bytes.Clone(raw)
			headers = r.Header.Clone()
			receiptMu.Unlock()
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		c.handler.ServeHTTP(w, r)
	}))
	defer controller.Close()
	var modelHits, toolHits atomic.Int32
	var disconnect atomic.Bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		modelHits.Add(1)
		raw, _ := io.ReadAll(r.Body)
		if !bytes.Contains(raw, []byte("Synthetic support reference")) {
			t.Error("authorized reference not delivered")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"chat.completion","model":"fixed-model","choices":[{"index":0,"message":{"role":"assistant","content":"synthetic answer"},"finish_reason":"stop"}]}`)
	}))
	defer upstream.Close()
	tool := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		toolHits.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		if disconnect.Load() {
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"available":true}`)
	}))
	defer tool.Close()
	readCatalog := func(context.Context) (aisecurity.Config, error) { return catalog, nil }
	client, e := aisecurity.NewGatewayController(aisecurity.GatewayControllerOptions{URL: controller.URL, WorkspaceSlug: c.ws.Slug, Token: secret, Catalog: readCatalog, AllowLoopback: true,
		Profile: aisecurity.BifrostProfile{Provider: "openai", Region: "us-east-1", EndpointRef: "env:SCARLET_GATEWAY_BIFROST", APIKeyEnv: "SCARLET_GATEWAY_API_KEY"}})
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	journal, e := aisecurity.OpenReplayJournal(filepath.Join(t.TempDir(), "journal"))
	if e != nil {
		t.Fatal(e)
	}
	defer journal.Close()
	h, e := aisecurity.NewGateway(aisecurity.GatewayOptions{BeforeExecute: client.BeforeExecute, Runtime: aisecurity.RuntimeOptions{ResolveDocuments: resolve,
		Targets:      map[string]aisecurity.Target{"model": {URL: upstream.URL}, "tool": {URL: tool.URL}},
		Authenticate: client.Authenticate, Audit: client.Audit, TaskControl: client.TaskControl, Catalog: readCatalog, Journal: journal, AllowLoopback: true}})
	if e != nil {
		t.Fatal(e)
	}
	start := time.Now().Add(-time.Second).UTC()
	invoke := func(n int, kind string, want int, reason string) {
		t.Helper()
		wire := aisecurity.RuntimeRequest{Kind: kind, RequestID: fmt.Sprintf("local-only-knowledge-request-%05d", n), TaskID: task, IssuedAt: start, ExpiresAt: start.Add(time.Minute)}
		switch kind {
		case "model":
			wire.ModelID = "model"
			wire.DocumentIDs = []string{"doc"}
			wire.Input = `{"messages":[{"role":"user","content":"summarize the reference"}],"max_tokens":12}`
		case "tool":
			wire.ToolID = "lookup"
			wire.Action = "read"
			wire.Target = "item1"
		case "rag":
			wire.DocumentIDs = []string{"doc"}
		}
		r := httptest.NewRequest("POST", "/v1/execute", strings.NewReader(gatewayHTTPJSON(t, wire)))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || !strings.Contains(w.Body.String(), reason) {
			var reply struct{ Code string }
			_ = json.Unmarshal(w.Body.Bytes(), &reply)
			t.Fatalf("step %d %s got %d (%s) want %d", n, kind, w.Code, reply.Code, want)
		}
	}
	invoke(1, "rag", 200, "Synthetic support reference")
	invoke(2, "model", 200, "synthetic answer")
	invoke(3, "tool", 200, "available")
	fixture.Run("UPDATE scarlet_kb.memberships SET group_id='suspended' WHERE subject_id='employee-11'")
	revoked := time.Now()
	invoke(4, "tool", 403, "document_source_access_denied")
	t.Logf("group revocation to gateway refusal %s", time.Since(revoked))
	fixture.Run("UPDATE scarlet_kb.memberships SET group_id='support' WHERE subject_id='employee-11'")
	fixture.Run("UPDATE scarlet_kb.documents SET acl_version='acl2'")
	invoke(5, "tool", 409, "document_source_acl_changed")
	fixture.Run("UPDATE scarlet_kb.documents SET acl_version='acl1',version='v2'")
	invoke(6, "tool", 409, "document_version_or_source_missing")
	fixture.Run("UPDATE scarlet_kb.documents SET version='v1'")
	fixture.Run("ALTER TABLE scarlet_kb.permissions RENAME TO unavailable_permissions")
	invoke(7, "tool", 503, "document_source_unavailable")
	fixture.Run("ALTER TABLE scarlet_kb.unavailable_permissions RENAME TO permissions")
	if modelHits.Load() != 1 || toolHits.Load() != 1 {
		t.Fatal("unapproved model or tool dispatch")
	}
	disconnect.Store(true)
	invoke(8, "tool", 502, "upstream_result_unknown")
	if got := toolHits.Load(); got != 2 {
		t.Fatalf("single allowed request with lost response dispatched %d times before replay", got-1)
	}
	disconnect.Store(false)
	invoke(8, "tool", 409, "")
	receiptMu.Lock()
	original := bytes.Clone(unknown)
	originalHeaders := headers.Clone()
	receiptMu.Unlock()
	if len(original) == 0 {
		t.Fatal("no unknown result reported to gateway")
	}
	replay := func() int64 {
		t.Helper()
		req := httptest.NewRequest("POST", "/api/v1/internal/ai-gateway/results", bytes.NewReader(original))
		req.Header = originalHeaders.Clone()
		resp := httptest.NewRecorder()
		c.handler.ServeHTTP(resp, req)
		var confirmation store.ResultReceipt
		if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &confirmation) != nil || !confirmation.Replayed || confirmation.ID <= 0 {
			t.Fatalf("receipt replay %d", resp.Code)
		}
		return confirmation.ID
	}
	receiptID := replay()
	if toolHits.Load() != 2 {
		t.Fatal("replay repeated tool action")
	}
	page, err := c.repo.SecurityWorkQueue(ctx, c.ws.ID, c.owner.ID, store.WorkFilter{Kind: "execution", Page: 1, Limit: 10})
	if err != nil || len(page.Items) != 1 || page.Items[0].Signal != "gateway_execution_unknown" || page.Items[0].SourceRef != task {
		t.Fatal("unexpected gateway work", err)
	}
	ref := page.Items[0]
	path := fmt.Sprintf("/ai-defense/work/%d", ref.ID)
	w := contractDecode[store.WorkDetail](t, c.call("GET", path, nil, c.cookie, 200))
	if w.Item.SourceID != receiptID || !w.ReceiptAvailable || w.GatewayEvidence == nil || w.GatewayEvidence.AttemptRef == "" || w.GatewayEvidence.SubsequentlySettled || len(w.Events) != 1 {
		t.Fatal("incorrect gateway proof")
	}
	other := newContractClient(t)
	other.call("GET", path, nil, other.cookie, 404)
	invoke(9, "tool", 200, "available")
	if toolHits.Load() != 3 {
		t.Fatal("subsequent read missing")
	}
	after := contractDecode[store.WorkDetail](t, c.call("GET", path, nil, c.cookie, 200))
	if after.Item.State != "open" || after.Item.Revision != ref.Revision || after.GatewayEvidence == nil || after.GatewayEvidence.SubsequentlySettled {
		t.Fatal("separate success changed original outcome")
	}
	c.call("POST", path+"/actions", store.WorkCommand{Action: "claim", Revision: ref.Revision}, c.cookie, 204)
	c.call("POST", path+"/actions", store.WorkCommand{Action: "submit", Resolution: "remediated", EvidenceDigest: sessionHash("independent synthetic receipt"), Revision: ref.Revision + 1}, c.cookie, 400)
	c.call("POST", path+"/actions", store.WorkCommand{Action: "submit", Resolution: "verified_effect", EvidenceDigest: sessionHash("independent synthetic receipt"), Revision: ref.Revision + 1}, c.cookie, 204)
	approve := store.WorkCommand{Action: "approve", Revision: ref.Revision + 2}
	c.call("POST", path+"/actions", approve, c.cookie, 403)
	c.call("POST", path+"/actions", approve, c.viewerCookie, 204)
	if replay() != receiptID || toolHits.Load() != 3 {
		t.Fatal("review or replay repeated the tool")
	}
	final := contractDecode[store.WorkDetail](t, c.call("GET", path, nil, c.cookie, 200))
	if final.Item.State != "closed" || final.Item.ReviewedBy == final.Item.OwnerID || len(final.Events) != 4 {
		t.Fatal("independent decision not retained")
	}
	// A different admission in the same task has a different uncertainty.
	disconnect.Store(true)
	invoke(10, "tool", 502, "upstream_result_unknown")
	disconnect.Store(false)
	page, err = c.repo.SecurityWorkQueue(ctx, c.ws.ID, c.owner.ID, store.WorkFilter{Kind: "execution", State: "active", Page: 1, Limit: 10})
	if err != nil || len(page.Items) != 1 || page.Items[0].ID == ref.ID || page.Items[0].SourceID == receiptID || page.Items[0].SourceRef != task || toolHits.Load() != 4 {
		t.Fatal("a new uncertain dispatch was merged with a closed one", err)
	}
	// Joint acceptance: gateway evidence is available while the independent
	// source denominator stays empty, even after running continuous checks.
	state, err := c.repo.RunContinuousVerification(ctx, c.ws.ID, c.owner.ID)
	if err != nil || len(state.Runs) != 1 || state.Runs[0].Evidence.Observed != 0 {
		t.Fatal("independent coverage changed", err)
	}
	behavior, err := c.repo.AgentBehavior(ctx, c.ws.ID, c.owner.ID, 24)
	if err != nil || behavior.VerifiedSteps < 4 || behavior.VerifiedSteps >= behavior.ScannedSteps {
		t.Fatalf("gateway coverage scanned=%d verified=%d err=%v", behavior.ScannedSteps, behavior.VerifiedSteps, err)
	}
	t.Logf("task steps scanned=%d verified=%d independent evidence=%d", behavior.ScannedSteps, behavior.VerifiedSteps, state.Runs[0].Evidence.Observed)
	if _, err = c.pool.Exec(ctx, `UPDATE plume.structured_results SET observed_at=now()-interval '400 days' WHERE workspace_id=$1 AND id=$2`, c.ws.ID, receiptID); err != nil {
		t.Fatal(err)
	}
	expired := contractDecode[store.WorkDetail](t, c.call("GET", path, nil, c.cookie, 200))
	if expired.ReceiptAvailable || expired.GatewayEvidence != nil || expired.Item.State != "closed" {
		t.Fatal("expired proof still reachable or decision lost")
	}
	verify()
}
