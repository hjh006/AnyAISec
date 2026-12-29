package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/knowledgetest"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
	"github.com/jackc/pgx/v5"
)

func kbFixture(t *testing.T) (*fileSource, string, func(string), string) {
	t.Helper()
	f := knowledgetest.New(t, "pilot", "testdata/knowledge.sql")
	if privileged, e := newKnowledgeSource("pilot", f.AdminPath, f.TokenPath, f.KeyPath, f.Log, true); e == nil {
		privileged.knowledge.db.Close()
		privileged.knowledge.log.Close()
		t.Fatal("database administrator accepted")
	}
	source, e := newKnowledgeSource("pilot", f.ReaderPath, f.TokenPath, f.KeyPath, f.Log, true)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { source.knowledge.db.Close(); source.knowledge.log.Close() })
	return source, f.Token, f.Run, f.Log
}

func TestKnowledgeSourcePilot(t *testing.T) {
	ctx := t.Context()
	src, token, run, log := kbFixture(t)
	server := httptest.NewServer(src.handler())
	defer server.Close()
	resolve, e := aisecurity.NewHTTPDocumentSourceForWorkspace(server.URL+"/resolve", token, "pilot", true)
	if e != nil {
		t.Fatal(e)
	}
	read := func(who string, expected bool) {
		t.Helper()
		docs, err := resolve(ctx, aisecurity.Identity{ApplicationID: "app", PrincipalID: who}, []string{"doc"})
		if expected != (err == nil) || !expected && len(docs) > 0 {
			t.Fatalf("grant=%t expected=%t err=%v", err == nil, expected, err)
		}
		if expected && (docs["doc"].Version != "v1" || docs["doc"].ACLVersion != "acl1" || docs["doc"].AuthorizationExpiresAt == nil || !strings.Contains(docs["doc"].Content, "Synthetic")) {
			t.Fatal("unbound source version")
		}
	}
	read("alice", true)
	if !src.knowledge.ready(ctx) {
		t.Fatal("read-only source should be ready")
	}
	reader := pgx.Identifier{src.knowledge.db.Config().ConnConfig.User}.Sanitize()
	run("GRANT UPDATE(body) ON scarlet_kb.documents TO " + reader)
	if src.knowledge.ready(ctx) {
		t.Fatal("write access left source healthy")
	}
	read("alice", false)
	run("REVOKE UPDATE(body) ON scarlet_kb.documents FROM " + reader)
	run("UPDATE scarlet_kb.snapshots SET synced_at=now()-interval '4 minutes 45 seconds'")
	docs, err := resolve(ctx, aisecurity.Identity{ApplicationID: "app", PrincipalID: "alice"}, []string{"doc"})
	if err != nil || docs["doc"].AuthorizationExpiresAt == nil || time.Until(*docs["doc"].AuthorizationExpiresAt) > 17*time.Second {
		t.Fatal("authorization survived snapshot freshness")
	}
	run("UPDATE scarlet_kb.snapshots SET synced_at=now()")
	read("bob", false)
	run("INSERT INTO scarlet_kb.permissions VALUES ('pilot','app','doc','employee-11',NULL,'deny',now()+interval '1 hour')")
	read("alice", false)
	run("DELETE FROM scarlet_kb.permissions WHERE effect='deny'")
	run("UPDATE scarlet_kb.snapshots SET complete=false")
	if src.knowledge.ready(ctx) {
		t.Fatal("incomplete authorization snapshot should be unhealthy")
	}
	read("alice", false)
	run("UPDATE scarlet_kb.snapshots SET complete=true,synced_at=now()-interval '10 minutes'")
	read("alice", false)
	run("UPDATE scarlet_kb.snapshots SET synced_at=now()")
	run("UPDATE scarlet_kb.memberships SET valid_until=now()-interval '1 second' WHERE subject_id='employee-11'")
	read("alice", false)
	run("UPDATE scarlet_kb.memberships SET valid_until=now()+interval '1 hour' WHERE subject_id='employee-11'")
	run("UPDATE scarlet_kb.documents SET body='unreviewed change'")
	read("alice", false)
	run("UPDATE scarlet_kb.documents SET body='Synthetic support reference'")
	exerciseKnowledgeRuntime(t, resolve, run)
	run("UPDATE scarlet_kb.snapshots SET valid_until=now()-interval '1 second'")
	read("alice", false)
	run("ALTER TABLE scarlet_kb.permissions RENAME TO unavailable_permissions")
	read("alice", false)
	data, e := os.ReadFile(log)
	if e != nil {
		t.Fatal(e)
	}
	for _, v := range []string{token, "alice", "bob", "Synthetic", "employee", "support", "acl1", "pilot"} {
		if bytes.Contains(data, []byte(v)) {
			t.Fatal("raw identifier in local evidence")
		}
	}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	counts := map[string]int{}
	for scanner.Scan() {
		var entry knowledgeReceipt
		if json.Unmarshal(scanner.Bytes(), &entry) != nil {
			t.Fatal("invalid receipt")
		}
		d := entry.Digest
		entry.Digest = ""
		if d != src.knowledge.ref("receipt", entry) || entry.Count != 1 || entry.Decision == "authorized" && len(entry.Revisions) != 1 {
			t.Fatal("invalid source proof")
		}
		counts[entry.Decision]++
	}
	if counts["authorized"] < 3 || counts["denied"] < 6 || counts["unavailable"] < 1 {
		t.Fatalf("missing outcomes: %v", counts)
	}
	t.Logf("source receipts %+v", counts)
}

// Real source, HTTP authorization, runtime and journal. The test controller,
// provider and read-only tool are in-process and perform no external actions.
func exerciseKnowledgeRuntime(t *testing.T, resolve aisecurity.DocumentSource, run func(string)) {
	var mHits, tHits atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf, _ := io.ReadAll(r.Body)
		if !bytes.Contains(buf, []byte("Synthetic support reference")) {
			t.Error("model missing reviewed document")
		}
		mHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"reply":"synthetic summary"}`)
	}))
	defer model.Close()
	tool := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"available":true}`)
	}))
	defer tool.Close()
	digest := func(text string) string { sum := sha256.Sum256([]byte(text)); return hex.EncodeToString(sum[:]) }
	cfg := aisecurity.DefaultConfig()
	cfg.Applications = []aisecurity.Application{{ID: "app", Name: "Pilot", Enabled: true, RequireTask: true, PrincipalIDs: []string{"alice"}, DocumentIDs: []string{"doc"}, ModelIDs: []string{"answer"}, ToolIDs: []string{"lookup"}}}
	cfg.Principals = []aisecurity.Principal{{ID: "alice", Enabled: true, ApplicationIDs: []string{"app"}}}
	cfg.Models = []aisecurity.Model{{ID: "answer", Region: "CN", Enabled: true, EndpointRef: "model", AllowedApplicationIDs: []string{"app"}}}
	cfg.Documents = []aisecurity.Document{{ID: "doc", KnowledgeBaseID: "knowledge", Version: "v1", ACLVersion: "acl1", AllowedPrincipalIDs: []string{"alice"}, Enabled: true, IntegrityDigest: digest("Synthetic support reference")}}
	cfg.Tools = []aisecurity.Tool{{ID: "lookup", Enabled: true, EndpointRef: "tool", AllowedApplicationIDs: []string{"app"}, AllowedPrincipalIDs: []string{"alice"}, Actions: []string{"read"}, Targets: []string{"item1"}}}
	cfg.Policy.AllowedModelRegions = []string{"CN"}
	cfg.Policy.RequirePinnedSourceContent = true
	if err := aisecurity.ValidateConfig(cfg); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	expiry := time.Now().Add(time.Hour)
	grant := gatewaygovernance.TaskGrant{Allowed: true, Required: true, TaskID: "task-pilot", Purpose: "support", ScopeDigest: digest("scope"), LeaseChainDigest: digest("grant"), LeaseProtocolVersion: gatewaygovernance.TaskLeaseProtocolVersion, ExpiresAt: &expiry, ModelIDs: []string{"answer"}, DocumentIDs: []string{"doc"}, ToolIDs: []string{"lookup"}, ToolScopes: []gatewaygovernance.TaskToolScope{{ToolID: "lookup", Actions: []string{"read"}, Targets: []string{"item1"}}}}
	admissions, complete := 0, 0
	evidence := []aisecurity.AuditRecord{}
	control := func(ctx context.Context, op aisecurity.TaskOperation) (gatewaygovernance.TaskGrant, error) {
		mu.Lock()
		defer mu.Unlock()
		if op.Request.TaskID != grant.TaskID || op.Request.PrincipalID != "alice" || op.Request.ApplicationID != "app" {
			return gatewaygovernance.TaskGrant{}, errors.New("unbound")
		}
		if op.Stage == "admit" {
			admissions++
			grant.Admitted = true
		}
		if op.Stage == "complete" {
			if op.Audit == nil || op.Audit.Stage != "completed" || op.Audit.Execution.Outcome != "succeeded" || len(op.Decision.SourceDigests) == 0 {
				return gatewaygovernance.TaskGrant{}, errors.New("missing actual proof")
			}
			complete++
			if op.Request.Kind == "model" {
				grant.SourceDocumentIDs = []string{"doc"}
				grant.Sources = []gatewaygovernance.TaskSource{{DocumentID: "doc", Version: "v1", ACLVersion: "acl1", ContentDigest: cfg.Documents[0].IntegrityDigest}}
			}
		}
		return grant, nil
	}
	token := "enterprise-synthetic-model-token-001"
	journal, e := aisecurity.OpenReplayJournal(filepath.Join(t.TempDir(), "journal"))
	if e != nil {
		t.Fatal(e)
	}
	defer journal.Close()
	runtime, e := aisecurity.NewRuntime(aisecurity.RuntimeOptions{
		Catalog: func(context.Context) (aisecurity.Config, error) { return cfg, nil }, AllowLoopback: true, Journal: journal, ResolveDocuments: resolve,
		Targets: map[string]aisecurity.Target{"model": {URL: model.URL}, "tool": {URL: tool.URL}}, TaskControl: control,
		Credentials: []aisecurity.Credential{{TokenHash: digest(token), Identity: aisecurity.Identity{ApplicationID: "app", PrincipalID: "alice"}}},
		Audit: func(_ context.Context, entry aisecurity.AuditRecord) error {
			mu.Lock()
			defer mu.Unlock()
			evidence = append(evidence, entry)
			return nil
		},
	})
	if e != nil {
		t.Fatal(e)
	}
	invoke := func(n int, kind string, status int) {
		t.Helper()
		r := aisecurity.RuntimeRequest{TaskID: "task-pilot", Kind: kind, RequestID: fmt.Sprintf("pilot-request-%05d", n), IssuedAt: time.Now().Add(-time.Second), ExpiresAt: time.Now().Add(time.Minute)}
		if kind == "model" {
			r.ModelID = "answer"
			r.DocumentIDs = []string{"doc"}
			r.Input = `{"prompt":"summarize the reference"}`
		} else {
			r.ToolID = "lookup"
			r.Action = "read"
			r.Target = "item1"
		}
		raw, _ := json.Marshal(r)
		req := httptest.NewRequest("POST", "/v1/execute", bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		runtime.ServeHTTP(w, req)
		if n >= 3 {
			want := map[int]string{3: "document_source_access_denied", 4: "document_version_or_source_missing", 5: "document_source_acl_changed", 6: "document_source_unavailable"}
			if !strings.Contains(w.Body.String(), want[n]) {
				t.Errorf("tool %d missing source failure code %s", n, want[n])
			}
		}
		if w.Code != status {
			t.Fatalf("pilot %s %d got %d want %d %.250s", kind, n, w.Code, status, w.Body.String())
		}
	}
	invoke(1, "model", 200)
	invoke(2, "tool", 200)
	run("DELETE FROM scarlet_kb.memberships WHERE workspace='pilot' AND group_id='support'")
	revoked := time.Now()
	invoke(3, "tool", 403)
	elapsed := time.Since(revoked)
	t.Logf("local commit to first denied inherited tool response %s", elapsed)
	run("INSERT INTO scarlet_kb.memberships VALUES('pilot','support','employee-11',now()+interval '1 hour')")
	run("UPDATE scarlet_kb.documents SET version='v2',acl_version='acl2'")
	invoke(4, "tool", 409)
	run("UPDATE scarlet_kb.documents SET version='v1'")
	invoke(5, "tool", 409)
	run("UPDATE scarlet_kb.documents SET acl_version='acl1'")
	run("ALTER TABLE scarlet_kb.permissions RENAME TO unavailable_permissions")
	invoke(6, "tool", 503)
	run("ALTER TABLE scarlet_kb.unavailable_permissions RENAME TO permissions")
	mu.Lock()
	defer mu.Unlock()
	if admissions != 2 || complete != 2 || mHits.Load() != 1 || tHits.Load() != 1 {
		t.Fatalf("admission/completion=%d/%d model/tool hits=%d/%d", admissions, complete, mHits.Load(), tHits.Load())
	}
	stages := map[string]int{}
	for _, r := range evidence {
		if r.Decision.ApplicationID != "app" || r.Decision.PrincipalID != "alice" {
			t.Fatal("identity lost")
		}
		stages[r.Stage]++
	}
	if stages["completed"] != 2 || stages["decision"] < 2 {
		t.Fatalf("missing terminal results: %v", stages)
	}
}
