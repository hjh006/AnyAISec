package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

// Real GatewayController, HTTP control plane, durable receipts and PostgreSQL.
// Only the chat provider is synthetic. Both sides use canaries to ensure the
// added repair is applied to wire content without relaxing a policy denial.
func TestDefenseGatewayFullPath(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	ctx, ws, actor := t.Context(), f.ws.ID, f.owner.ID
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	catalog := aisecurity.DefaultConfig()
	catalog.Applications = []aisecurity.Application{{ID: "app", Enabled: true, PrincipalIDs: []string{"principal"}, ModelIDs: []string{"model"}}}
	catalog.Principals = []aisecurity.Principal{{ID: "principal", Enabled: true, ApplicationIDs: []string{"app"}}}
	allowed := []string{"email", "phone"}
	catalog.Models = []aisecurity.Model{{ID: "model", Enabled: true, EndpointRef: "model", Provider: "openai", Region: "us-east-1", UpstreamModel: "fixed-model", ResponseFormat: "openai_chat", AllowedApplicationIDs: []string{"app"}, AllowedInputCategories: allowed, AllowedOutputCategories: allowed}}
	catalog.Policy.AllowedModelRegions = []string{"us-east-1"}
	catalog.Policy.AllowedInputCategories = allowed
	catalog.Policy.AllowedOutputCategories = allowed
	catalog.Policy.RequiredInspectionVersion = aisecurity.InspectionVersion
	catalog.Policy.Inspection = &aisecurity.InspectionPolicy{Version: aisecurity.InspectionVersion, BuiltinPacks: []string{"credential-v1"}}
	cfg := gatewayHTTPConfig()
	cfg.CatalogDigest = aisecurity.ConfigDigest(catalog)
	cfg.Applications[0].BudgetMicros, cfg.Applications[0].TokensPerMinute = 1000000, 100000
	_, err := f.repo.SaveGatewayConfig(ctx, ws, actor, 0, cfg)
	must(err)
	c, token, err := f.repo.CreateGatewayCredential(ctx, ws, actor, "app", "Protected")
	must(err)
	_, other, err := f.repo.CreateGatewayCredential(ctx, ws, actor, "app", "Unselected")
	must(err)
	d := store.DefenseProposal{Settings: store.DefenseSettings{Mode: "protect", Credentials: []int64{c.ID}, Isolate: true, RepairText: true, WindowMinutes: 10, Threshold: 2, HoldMinutes: 5, HourlyLimit: 3}}
	api := contractFor(t, f)
	api.call("POST", "/ai-defense/policy/preview", d, f.viewerCookie, 403)
	api.call("POST", "/ai-defense/policy/preview", `{"invalid":true}`, f.cookie, 400)
	preview := contractDecode[store.DefensePreview](t, api.call("POST", "/ai-defense/policy/preview", d, f.cookie, 200))
	d.Confirmation = preview.Confirmation
	api.call("PUT", "/ai-defense/policy", d, f.viewerCookie, 403)
	policy := contractDecode[store.DefensePolicy](t, api.call("PUT", "/ai-defense/policy", d, f.cookie, 200))
	api.call("PUT", "/ai-defense/policy", d, f.cookie, 409)

	const email = "local-canary@example.test"
	const phone = "13800000000"
	const denied = "api_key=syntheticcredential0123456789"
	control := strings.Repeat("synthetic-auto-response-", 3)
	t.Setenv("SCARLET_GATEWAY_CONTROL_TOKENS", gatewayHTTPJSON(t, map[string]string{f.ws.Slug: control}))
	var signed atomic.Int32
	platform := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		for _, s := range []string{email, phone, denied, token, other} {
			if bytes.Contains(raw, []byte(s)) {
				t.Error("customer content on control plane")
			}
		}
		if proof := r.Header.Get(aisecurity.GatewayDenialHeader); proof != "" {
			id, _, ok := aisecurity.GatewayDenialIdentity(proof)
			if id != c.ID || !ok || !strings.HasSuffix(r.URL.Path, "/results") {
				t.Error("proof scope")
			}
			signed.Add(1)
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		f.handler.ServeHTTP(w, r)
	}))
	defer platform.Close()
	path := filepath.Join(t.TempDir(), "journal")
	journal, err := aisecurity.OpenReplayJournal(path)
	must(err)
	defer journal.Close()
	lookup := func(context.Context) (aisecurity.Config, error) { return catalog, nil }
	ctrl, err := aisecurity.NewGatewayController(aisecurity.GatewayControllerOptions{LocalAudit: func(aisecurity.AuditRecord) error { return nil }, ResultJournal: path, URL: platform.URL, Token: control, WorkspaceSlug: f.ws.Slug, Catalog: lookup, AllowLoopback: true, Profile: aisecurity.BifrostProfile{Provider: "openai", Region: "us-east-1", EndpointRef: "env:SCARLET_GATEWAY_BIFROST", APIKeyEnv: "SCARLET_GATEWAY_API_KEY"}})
	must(err)
	defer ctrl.Close()
	var calls atomic.Int32
	var last atomic.Value
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		last.Store(string(raw))
		reply := "请联系 " + phone
		if bytes.Contains(raw, []byte("output check")) {
			reply = denied
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"object":"chat.completion","model":"fixed-model","choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}]}`, reply)
	}))
	defer model.Close()
	handler, err := aisecurity.NewGateway(aisecurity.GatewayOptions{Runtime: aisecurity.RuntimeOptions{Catalog: lookup, Authenticate: ctrl.Authenticate, Targets: map[string]aisecurity.Target{"model": {URL: model.URL}}, Audit: ctrl.Audit, TaskControl: ctrl.TaskControl, Journal: journal, AllowLoopback: true}, BeforeExecute: ctrl.BeforeExecute})
	must(err)
	number := 0
	call := func(tok, content string, status int) string {
		t.Helper()
		number++
		now := time.Now().UTC()
		wire := aisecurity.RuntimeRequest{RequestID: fmt.Sprintf("defense-synthetic-%08d", number), Kind: "model", ModelID: "model", Input: fmt.Sprintf(`{"messages":[{"role":"user","content":%q}],"max_tokens":32}`, content), IssuedAt: now, ExpiresAt: now.Add(time.Minute)}
		request := httptest.NewRequest("POST", "/v1/execute", strings.NewReader(gatewayHTTPJSON(t, wire)))
		request.Header.Set("Authorization", "Bearer "+tok)
		request.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		handler.ServeHTTP(out, request)
		if out.Code != status {
			t.Fatalf("request %d status %d wanted %d body %s", number, out.Code, status, out.Body.String())
		}
		if strings.Contains(out.Body.String(), denied) {
			t.Fatal("denied output leaked")
		}
		return out.Body.String()
	}
	protected := call(token, "联系 "+email, 200)
	if upstream := last.Load().(string); strings.Contains(upstream, email) || !strings.Contains(upstream, "[REDACTED email]") || strings.Contains(protected, phone) || !strings.Contains(protected, "[REDACTED phone]") {
		t.Fatal("missing two-sided repair")
	}
	original := call(other, "联系 "+email, 200)
	if !strings.Contains(original, phone) || !strings.Contains(last.Load().(string), email) {
		t.Fatal("scope leaked to other identity")
	}
	call(token, denied, 403)
	if signed.Load() != 1 || calls.Load() != 2 {
		t.Fatal("pre-dispatch denial receipt", signed.Load(), calls.Load())
	}
	view, err := f.repo.DefenseOverview(ctx, ws, actor)
	must(err)
	if len(view.Holds) != 0 || view.Metrics.Blocked != 1 {
		t.Fatal("threshold or denial", view.Metrics)
	}
	call(token, "output check", 403)
	view, err = f.repo.DefenseOverview(ctx, ws, actor)
	must(err)
	if len(view.Holds) != 1 || view.Holds[0].CredentialID != c.ID || view.Metrics.Blocked != 2 {
		cases, _ := f.repo.DefenseCases(ctx, ws, actor, store.DefenseFilter{Page: 1, Limit: 10})
		t.Fatalf("missing hold, cases %+v", cases.Items)
	}
	repaired := false
	for _, a := range view.Actions {
		if a.Action == "repair_both" && a.PolicyRevision == policy.Revision && a.CredentialID == c.ID {
			repaired = true
		}
	}
	if !repaired {
		t.Fatal("no verified repair receipt")
	}
	projected, _ := json.Marshal(view)
	if bytes.Contains(projected, []byte(email)) || bytes.Contains(projected, []byte(phone)) {
		t.Fatal("overview leaked content")
	}
	call(token, "hello", 401)
	if calls.Load() != 3 {
		t.Fatal("held credential reached upstream")
	}
	call(other, "hello", 200)
	hold := view.Holds[0]
	info, err := f.repo.DefenseCaseDetail(ctx, ws, actor, hold.CaseID, 0)
	must(err)
	if len(info.Proofs) != 1 || info.Proofs[0].TriggerRef != info.TraceAnchor || info.Proofs[0].EnforcedAt == nil || info.Proofs[0].RestoredAt != nil ||
		info.Proofs[0].Policy == nil || info.SnapshotPolicy == nil || len(info.SnapshotPolicy.Credentials) > 0 || info.Receipt == nil || info.Receipt.Outcome != "blocked_output" {
		t.Fatalf("incomplete or incorrectly attributed evidence %+v %+v", info.Proofs, info.Receipt)
	}
	reviewPath := fmt.Sprintf("/ai-defense/holds/%d/review", hold.ID)
	api.call("POST", reviewPath, "{}", f.viewerCookie, 403)
	api.call("POST", reviewPath, `{"release":true}`, f.cookie, 400)
	checked := contractDecode[struct{ Result string }](t, api.call("POST", reviewPath, "{}", f.cookie, 200)).Result
	if checked != "held" {
		t.Fatal(checked)
	}
	must(f.repo.ActOnDefenseCase(ctx, ws, actor, hold.CaseID, store.DefenseCommand{Action: "release", Revision: info.Item.Revision, CredentialID: c.ID, HoldID: hold.ID}))
	checked = contractDecode[struct{ Result string }](t, api.call("POST", reviewPath, "{}", f.cookie, 200)).Result
	pg, err := f.repo.DefenseProofs(ctx, ws, actor, store.DefensePageFilter{Limit: 2})
	must(err)
	if checked != "clear" || len(pg.Items) != 1 || pg.Items[0].RestoredAt != nil || pg.Items[0].Active {
		t.Fatalf("control check must not synthesize recovery %+v", pg)
	}
	call(other, "hello", 200)
	pg, err = f.repo.DefenseProofs(ctx, ws, actor, store.DefensePageFilter{Limit: 2})
	must(err)
	if pg.Items[0].RestoredAt != nil {
		t.Fatal("other credential used as recovery proof")
	}
	call(token, "hello", 200)
	pg, err = f.repo.DefenseProofs(ctx, ws, actor, store.DefensePageFilter{Limit: 2})
	must(err)
	if pg.Items[0].RestoredAt == nil || pg.Items[0].ReceiptID <= 0 || pg.Items[0].ReviewResult != "clear" {
		t.Fatal("missing live verification", pg)
	}
	if calls.Load() != 6 {
		t.Fatal("release failed")
	}
	brief, err := f.repo.DefenseBriefing(ctx, ws, actor, store.DefenseQuestion{Intent: "sensitive"})
	must(err)
	if brief.Counts["attempted"] != 6 || brief.Counts["unmatchedExecutions"] != 0 || brief.Counts["classified"] == 0 {
		t.Fatalf("pre-dispatch rejection counted or missing completion %+v", brief.Counts)
	}
	cfg.Applications[0].Name = "New application generation"
	_, err = f.repo.SaveGatewayConfig(ctx, ws, actor, 1, cfg)
	must(err)
	stale, err := f.repo.DefenseBriefing(ctx, ws, actor, store.DefenseQuestion{Intent: "sensitive"})
	must(err)
	if stale.Counts["attempted"] != 0 || stale.Counts["unmatchedExecutions"] != 6 || stale.Counts["unmatchedSensitive"] != brief.Counts["classified"] || len(stale.Apps) != 0 {
		t.Fatalf("misattributed stale execution to current app %+v", stale.Counts)
	}
}
