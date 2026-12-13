package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestGatewayClassificationReachesControllerOnlyAsResults(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	catalog := aisecurity.DefaultConfig()
	catalog.Applications = []aisecurity.Application{{ID: "app", Enabled: true, PrincipalIDs: []string{"principal"}, ModelIDs: []string{"model"}}}
	catalog.Principals = []aisecurity.Principal{{ID: "principal", Enabled: true, ApplicationIDs: []string{"app"}}}
	catalog.Models = []aisecurity.Model{{ID: "model", Enabled: true, EndpointRef: "model", Provider: "openai", Region: "us-east-1", UpstreamModel: "fixed-model", ResponseFormat: "openai_chat", AllowedApplicationIDs: []string{"app"}}}
	catalog.Policy.AllowedModelRegions = []string{"us-east-1"}
	catalog.Policy.RequiredInspectionVersion = aisecurity.InspectionVersion
	catalog.Policy.Inspection = &aisecurity.InspectionPolicy{Version: aisecurity.InspectionVersion, BuiltinPacks: []string{"credential-v1"}}
	cfg := gatewayHTTPConfig()
	cfg.CatalogDigest = aisecurity.ConfigDigest(catalog)
	cfg.Applications[0].BudgetMicros, cfg.Applications[0].TokensPerMinute = 100000, 100000
	cfg.Applications[0].CachePolicy = store.GatewayCachePolicy{Enabled: true, TTLSeconds: 60, MaxEntries: 2, MaxBytes: 4096, KeyRef: "env:SCARLET_GATEWAY_TEST_CACHE_KEY", KeyVersion: "classification-v1"}
	t.Setenv("SCARLET_GATEWAY_TEST_CACHE_KEY", base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x67}, 32)))
	if _, err := f.repo.SaveGatewayConfig(t.Context(), f.ws.ID, f.owner.ID, 0, cfg); err != nil {
		t.Fatal(err)
	}
	_, token, err := f.repo.CreateGatewayCredential(t.Context(), f.ws.ID, f.owner.ID, "app", "Synthetic classified HTTP client")
	if err != nil {
		t.Fatal(err)
	}
	control := strings.Repeat("synthetic-classification-control-", 2)
	t.Setenv("SCARLET_GATEWAY_CONTROL_TOKENS", gatewayHTTPJSON(t, map[string]string{f.ws.Slug: control}))
	markers := []string{"person@example.invalid", "api_key=syntheticcredential0123456789", "safe request", "checked synthetic answer", "classified-http-request-", "output-canary@example.invalid", "upstream-error-canary", "audit rotation case"}
	assertClean := func(raw []byte, where string) {
		t.Helper()
		for _, marker := range markers {
			if bytes.Contains(raw, []byte(marker)) || bytes.Contains(raw, []byte(base64.StdEncoding.EncodeToString([]byte(marker)))) {
				t.Error("customer content reached", where)
			}
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, e := io.ReadAll(r.Body)
		if e != nil {
			t.Error(e)
			w.WriteHeader(400)
			return
		}
		assertClean(raw, r.URL.Path)
		if strings.Contains(r.URL.Path, "/cache/") {
			t.Error("content cache contacted")
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		f.handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	stateDir := t.TempDir()
	writeAudit, closeAudit, err := aisecurity.AppendAudit(filepath.Join(stateDir, "audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer closeAudit()
	journal, err := aisecurity.OpenReplayJournal(filepath.Join(stateDir, "replay"))
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	var mu sync.Mutex
	var records []aisecurity.AuditRecord
	controller, err := aisecurity.NewGatewayController(aisecurity.GatewayControllerOptions{LocalAudit: func(record aisecurity.AuditRecord) error {
		mu.Lock()
		records = append(records, record)
		mu.Unlock()
		return writeAudit(record)
	}, ResultJournal: filepath.Join(stateDir, "replay"), URL: server.URL, Token: control, WorkspaceSlug: f.ws.Slug, Catalog: func(context.Context) (aisecurity.Config, error) { return catalog, nil }, AllowLoopback: true, Profile: aisecurity.BifrostProfile{Provider: "openai", Region: "us-east-1", EndpointRef: "env:SCARLET_GATEWAY_BIFROST", APIKeyEnv: "SCARLET_GATEWAY_API_KEY"}})
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		calls.Add(1)
		body, _ := io.ReadAll(req.Body)
		if bytes.Contains(body, []byte("audit rotation case")) {
			if e := os.Chmod(filepath.Join(stateDir, "audit.jsonl"), 0640); e != nil {
				t.Error(e)
			}
		}
		if bytes.Contains(body, []byte("request failed")) {
			http.Error(w, "upstream-error-canary", 503)
			return
		}
		if bytes.Contains(body, []byte("output case")) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"object":"chat.completion","model":"fixed-model","choices":[{"index":0,"message":{"role":"assistant","content":"output-canary@example.invalid"},"finish_reason":"stop"}]}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"object":"chat.completion","model":"fixed-model","choices":[{"index":0,"message":{"role":"assistant","content":"checked synthetic answer"},"finish_reason":"stop"}]}`)
	}))
	defer upstream.Close()
	handler, err := aisecurity.NewGateway(aisecurity.GatewayOptions{Runtime: aisecurity.RuntimeOptions{Catalog: func(context.Context) (aisecurity.Config, error) { return catalog, nil }, Authenticate: controller.Authenticate, Targets: map[string]aisecurity.Target{"model": {URL: upstream.URL}}, Audit: controller.Audit, TaskControl: controller.TaskControl, Journal: journal, AllowLoopback: true}, BeforeExecute: controller.BeforeExecute})
	if err != nil {
		t.Fatal(err)
	}
	for index, input := range []string{"person@example.invalid", "api_key=syntheticcredential0123456789", "safe request", "safe request", "output case", "request failed", "request failed", "audit rotation case"} {
		now := time.Now().UTC()
		wire := aisecurity.RuntimeRequest{RequestID: fmt.Sprintf("classified-http-request-%04d", index), Kind: "model", ModelID: "model", Input: fmt.Sprintf(`{"messages":[{"role":"user","content":%q}],"max_tokens":8}`, input), IssuedAt: now, ExpiresAt: now.Add(time.Minute)}
		request := httptest.NewRequest("POST", "/v1/execute", strings.NewReader(gatewayHTTPJSON(t, wire)))
		request.Header.Set("Authorization", "Bearer "+token)
		request.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, request)
		want := []int{403, 403, 200, 200, 403, 502, 502, 503}
		if out.Code != want[index] || calls.Load() != int32(max(0, index-1)) || out.Header().Get("X-Scarlet-Cache") != "" {
			t.Fatalf("unexpected result at %d: HTTP %d, upstream %d", index, out.Code, calls.Load())
		}
		if index == 2 || index == 3 {
			if !strings.Contains(out.Body.String(), "checked synthetic answer") {
				t.Fatal("missing allowed response")
			}
		} else if strings.Contains(out.Body.String(), "checked synthetic answer") || strings.Contains(out.Body.String(), "output-canary") || strings.Contains(out.Body.String(), "upstream-error-canary") {
			t.Fatal("unapproved response released")
		}

	}
	mu.Lock()
	defer mu.Unlock()
	if slices.ContainsFunc(records, func(record aisecurity.AuditRecord) bool {
		return record.Execution.CacheHit || record.CacheEvidence != nil
	}) {
		t.Fatal("remote cache used")
	}
	var reservations, cacheRows int
	if err := f.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM plume.ai_gateway_reservations WHERE workspace_id=$1),(SELECT count(*) FROM plume.ai_gateway_cache WHERE workspace_id=$1)`, f.ws.ID).Scan(&reservations, &cacheRows); err != nil || reservations != 6 || cacheRows != 0 {
		t.Fatal("full responses must not be cached", reservations, cacheRows, err)
	}
	last := records[len(records)-1]
	if last.Stage != "completed" || !last.Execution.Attempted {
		t.Fatal("fixture did not execute the final request")
	}
	var fact aisecurity.Result
	raw := []byte{}
	var state string
	if e := f.pool.QueryRow(t.Context(), `SELECT s.result,r.state FROM plume.structured_results s JOIN plume.ai_gateway_reservations r ON r.workspace_id=s.workspace_id AND r.id=s.reservation_id WHERE s.workspace_id=$1 AND s.event_id=$2`, f.ws.ID, last.EventID).Scan(&raw, &state); e != nil || json.Unmarshal(raw, &fact) != nil || !fact.Valid() || fact.Execution.OutputReleased || fact.Execution.Outcome != "succeeded" || state == "reserved" {
		t.Fatal("audit rotation lost the original reservation's terminal execution or falsely released output", e, state)
	}
	for _, name := range []string{"audit.jsonl", "replay"} {
		raw, e := os.ReadFile(filepath.Join(stateDir, name))
		if e != nil || len(raw) == 0 {
			t.Fatal("missing local evidence", name, e)
		}
		assertClean(raw, name)
	}
	for _, table := range []string{"ai_gateway_audit", "ai_gateway_reservations", "ai_gateway_runtime_events", "ai_gateway_denied_events", "ai_gateway_cache", "structured_results"} {
		for _, marker := range markers {
			var count int
			e := f.pool.QueryRow(t.Context(), "SELECT count(*) FROM plume."+table+" AS e WHERE workspace_id=$1 AND strpos(to_jsonb(e)::text,$2)>0", f.ws.ID, marker).Scan(&count)
			if e != nil || count != 0 {
				t.Fatal("database privacy boundary", table, count, e)
			}
		}
	}
	serialized, _ := json.Marshal(records)
	if bytes.Contains(serialized, []byte("person@example.invalid")) || bytes.Contains(serialized, []byte("syntheticcredential0123456789")) {
		t.Fatal("actual decision receipts contained raw input")
	}
}

func TestGatewayPinnedRAGTaskUsesOnlyCatalogReferences(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	ctx := t.Context()
	const original = "customer-side document canary 462913"
	const docID = "sensitive-local-file-name"
	digest := sessionHash(original)
	doc := aisecurity.Document{ID: docID, Enabled: true, Version: "one", ACLVersion: "v1", KnowledgeBaseID: "kb", AllowedPrincipalIDs: []string{"principal"}, IntegrityDigest: digest}
	c := aisecurity.DefaultConfig()
	c.Applications = []aisecurity.Application{{ID: "app", Enabled: true, PrincipalIDs: []string{"principal"}, DocumentIDs: []string{docID}, RequireTask: true}}
	c.Principals = []aisecurity.Principal{{ID: "principal", Enabled: true, ApplicationIDs: []string{"app"}}}
	c.Documents = []aisecurity.Document{doc}
	if _, err := f.repo.SaveAISecurityConfiguration(ctx, f.ws.ID, f.owner.ID, 0, c); err != nil {
		t.Fatal(err)
	}
	cfg := gatewayHTTPConfig()
	cfg.CatalogDigest = aisecurity.ConfigDigest(c)
	cfg.Applications[0].RequireTask = true
	cfg.Applications[0].ModelIDs = nil
	cfg.Providers = nil
	if _, err := f.repo.SaveGatewayConfig(ctx, f.ws.ID, f.owner.ID, 0, cfg); err != nil {
		t.Fatal(err)
	}
	credential, token, err := f.repo.CreateGatewayCredential(ctx, f.ws.ID, f.owner.ID, "app", "RAG test")
	if err != nil {
		t.Fatal(err)
	}
	task, err := f.repo.CreateGatewayTask(ctx, f.ws.ID, f.owner.ID, store.GatewayTaskInput{ApplicationID: "app", PrincipalID: "principal", CredentialID: credential.ID, Purpose: "support", CatalogDigest: cfg.CatalogDigest, DocumentIDs: []string{docID}, MaxSteps: 8, BudgetMicros: 100, ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	control := strings.Repeat("RAG-control-", 4)
	t.Setenv("SCARLET_GATEWAY_CONTROL_TOKENS", gatewayHTTPJSON(t, map[string]string{f.ws.Slug: control}))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		for _, canary := range []string{original, digest, docID, "customer-selected-nonce"} {
			if bytes.Contains(body, []byte(canary)) {
				t.Error("customer material crossed controller boundary", r.URL.Path)
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		f.handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	catalog := func(context.Context) (aisecurity.Config, error) { return c, nil }
	client, err := aisecurity.NewGatewayController(aisecurity.GatewayControllerOptions{URL: server.URL, WorkspaceSlug: f.ws.Slug, Token: control, Catalog: catalog, AllowLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	j, err := aisecurity.OpenReplayJournal(filepath.Join(t.TempDir(), "replay"))
	if err != nil {
		t.Fatal(err)
	}
	defer j.Close()
	var changed atomic.Bool
	load := func(_ context.Context) (map[string]aisecurity.LocalDocument, error) {
		body := original
		if changed.Load() {
			body += " changed"
		}
		return map[string]aisecurity.LocalDocument{docID: {ID: docID, Version: doc.Version, ACLVersion: doc.ACLVersion, Content: body}}, nil
	}
	handler, err := aisecurity.NewGateway(aisecurity.GatewayOptions{Runtime: aisecurity.RuntimeOptions{Documents: load, Targets: map[string]aisecurity.Target{}, Catalog: catalog, Journal: j, Authenticate: client.Authenticate, Audit: client.Audit, TaskControl: client.TaskControl}, BeforeExecute: client.BeforeExecute})
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		changed.Store(i == 2)
		now := time.Now()
		body := aisecurity.RuntimeRequest{RequestID: fmt.Sprintf("customer-selected-nonce-%d", i), Kind: "rag", TaskID: task.ID, DocumentIDs: []string{docID}, IssuedAt: now, ExpiresAt: now.Add(time.Minute)}
		r := httptest.NewRequest("POST", "/v1/execute", strings.NewReader(gatewayHTTPJSON(t, body)))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, r)
		if i < 2 && (out.Code != 200 || !strings.Contains(out.Body.String(), original)) || i == 2 && (out.Code < 400 || strings.Contains(out.Body.String(), original)) {
			t.Fatalf("source task %d: %d %s", i, out.Code, out.Body)
		}
	}
	var persisted string
	if err = f.pool.QueryRow(ctx, "SELECT sources::text FROM plume.ai_gateway_tasks WHERE id=$1 AND workspace_id=$2", task.ID, f.ws.ID).Scan(&persisted); err != nil || !strings.Contains(persisted, docID) || strings.Contains(persisted, digest) || strings.Contains(persisted, original) {
		t.Fatal("unsafe or missing pinned task reference", err)
	}
}
