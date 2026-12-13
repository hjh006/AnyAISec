package httpapi

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestResultReportIsolationAndReplay(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	token := strings.Repeat("x", 40)
	t.Setenv("SCARLET_GATEWAY_CONTROL_TOKENS", gatewayHTTPJSON(t, map[string]string{f.ws.Slug: token, "foreign": strings.Repeat("z", 40)}))
	report := aisecurity.ResultEnvelope{Version: 1, Result: aisecurity.Result{EventID: strings.Repeat("a", 32), ObservedAt: time.Now().UTC(), Stage: "decision", Kind: "model", Decision: "deny", Code: "input_category_denied", Categories: []string{"national_id"}, Execution: aisecurity.Execution{Outcome: "not_attempted"}}}
	nonces := []string{strings.Repeat("c", 32)}
	post := func(slug, bearer, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Scarlet-Workspace", slug)
		r.Header.Set("Authorization", "Bearer "+bearer)
		for _, n := range nonces {
			r.Header.Add("X-Scarlet-Receipt-Nonce", n)
		}
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s: got %d want %d %s", path, w.Code, status, w.Body.String())
		}
		binding := w.Header().Get("X-Scarlet-Receipt-For")
		if status == 200 && len(nonces) == 1 {
			if binding != nonces[0]+"."+report.Result.EventID {
				t.Fatal("accepted result missing request-bound receipt")
			}
		} else if binding != "" {
			t.Fatal("unexpected write acknowledgement")
		}
		return w
	}
	path := "/api/v1/internal/ai-gateway/results"
	body := gatewayHTTPJSON(t, report)
	post("foreign", token, path, body, 401)
	post(f.ws.Slug, "wrong", path, body, 401)
	for _, bad := range []string{strings.Replace(body, `"result":{`, `"result":{"prompt":"acceptance-raw-marker",`, 1), strings.Replace(body, `"input_category_denied"`, `"acceptance-raw-marker"`, 1), strings.Replace(body, `"national_id"`, `"acceptance-raw-marker"`, 1), strings.Replace(body, `"code":`, `"code":"acceptance-raw-marker","code":`, 1), strings.Replace(body, `"code":`, `"CODE":"acceptance-raw-marker","code":`, 1), strings.Replace(body, report.Result.EventID, "acceptance-raw-marker", 1)} {
		w := post(f.ws.Slug, token, path, bad, 400)
		if strings.Contains(w.Body.String(), "acceptance-raw-marker") {
			t.Fatal("echoed untrusted field")
		}
	}
	for _, invalid := range [][]string{{"private-customer-text"}, {strings.Repeat("a", 32), strings.Repeat("b", 32)}} {
		nonces = invalid
		w := post(f.ws.Slug, token, path, body, 400)
		if strings.Contains(w.Body.String(), "private-customer-text") {
			t.Fatal("echoed invalid receipt header")
		}
	}
	nonces = []string{strings.Repeat("c", 32)}
	var count int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM plume.structured_results WHERE workspace_id=$1`, f.ws.ID).Scan(&count); err != nil || count != 0 {
		t.Fatal("rejected reports persisted", err, count)
	}
	w := post(f.ws.Slug, token, path, body, 200)
	var first, again store.ResultReceipt
	if json.Unmarshal(w.Body.Bytes(), &first) != nil || first.ID == 0 || first.Replayed {
		t.Fatal("bad receipt")
	}
	w = post(f.ws.Slug, token, path, body, 200)
	if json.Unmarshal(w.Body.Bytes(), &again) != nil || again.ID != first.ID || !again.Replayed {
		t.Fatal("bad replay")
	}
	nonces = nil
	post(f.ws.Slug, token, path, body, 200)
	post(f.ws.Slug, token, path, strings.Replace(body, "input_category_denied", "policy_denied", 1), 409)
	post(f.ws.Slug, token, "/api/v1/internal/ai-gateway/settle", `{"audit":"acceptance-raw-marker"}`, 410)
	post(f.ws.Slug, token, "/api/v1/internal/ai-gateway/events", `{"audit":"acceptance-raw-marker"}`, 410)
	get := "/api/v1/workspaces/" + f.ws.Slug + "/ai-gateway/results"
	identityHTTPRequest(t, f.handler, http.MethodGet, get, "", nil, "", 401)
	view := identityHTTPRequest(t, f.handler, http.MethodGet, get, "", f.viewerCookie, "", 200)
	if !bytes.Contains(view.Body.Bytes(), []byte("national_id")) || bytes.Contains(view.Body.Bytes(), []byte("acceptance-raw-marker")) {
		t.Fatal("content-free result read failed")
	}
}

func TestGatewayNodeConfirmsCommittedResultAfterLostReply(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	token := strings.Repeat("x", 40)
	t.Setenv("SCARLET_GATEWAY_CONTROL_TOKENS", gatewayHTTPJSON(t, map[string]string{f.ws.Slug: token}))
	var calls atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/internal/ai-gateway/results" && calls.Add(1) == 1 {
			committed := httptest.NewRecorder()
			f.handler.ServeHTTP(committed, r)
			if committed.Code != 200 {
				t.Error("actual receiver failed before reply interruption")
			}
			for k, vs := range committed.Header() {
				for _, v := range vs {
					w.Header().Add(k, v)
				}
			}
			w.Header().Set("Content-Length", "120")
			w.Write([]byte(`{"id":`))
			return
		}
		f.handler.ServeHTTP(w, r)
	}))
	defer origin.Close()
	node, err := aisecurity.NewGatewayController(aisecurity.GatewayControllerOptions{URL: origin.URL, Token: token, WorkspaceSlug: f.ws.Slug, Catalog: func(context.Context) (aisecurity.Config, error) { return aisecurity.Config{}, nil }, AllowLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := node.Heartbeat(t.Context(), "private-node-name", "healthy", 0); err != nil {
		t.Fatal(err)
	}
	record := aisecurity.AuditRecord{EventID: strings.Repeat("b", 32), RequestID: "private-original-request", Stage: "decision", ObservedAt: time.Now().UTC(), Decision: aisecurity.Decision{Kind: "model", Code: "policy_denied", Outcome: "deny"}, Execution: aisecurity.Execution{Outcome: "not_attempted"}}
	if err := node.Audit(t.Context(), record); err != nil || calls.Load() != 2 {
		t.Fatalf("sends=%d err=%v", calls.Load(), err)
	}
	var results, audits, nodes int
	err = f.pool.QueryRow(t.Context(), `SELECT
 (SELECT count(*) FROM plume.structured_results WHERE workspace_id=$1 AND event_id=$2 AND result::text NOT LIKE '%private-original%'),
 (SELECT count(*) FROM plume.ai_gateway_audit WHERE workspace_id=$1 AND action='gateway.call_denied'),
 (SELECT count(*) FROM plume.ai_gateway_nodes WHERE workspace_id=$1 AND id <> 'private-node-name' AND status='healthy')`, f.ws.ID, record.EventID).Scan(&results, &audits, &nodes)
	if err != nil || results != 1 || audits != 1 || nodes != 1 {
		t.Fatalf("committed state results=%d audits=%d nodes=%d err=%v", results, audits, nodes, err)
	}
}

func resultEnvelopeJSON(t *testing.T, record aisecurity.AuditRecord, reservation, binding string) string {
	t.Helper()
	result, err := aisecurity.ProjectResult(record)
	if err != nil {
		t.Fatal(err)
	}
	return gatewayHTTPJSON(t, aisecurity.ResultEnvelope{Version: 1, Result: result, ReservationID: reservation, Binding: binding})
}
func postGatewayResultFixture(t *testing.T, f identityHTTPFixture, token, body string, status int) {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/v1/internal/ai-gateway/results", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Scarlet-Workspace", f.ws.Slug)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	if w.Code != status {
		t.Fatalf("results %d want %d: %s", w.Code, status, w.Body.String())
	}
}

// Exercise readers against genuine pre-v1 record shapes without enabling the
// historical ingestion format in either production binary.
func historicalRuntimeReceipt(f identityHTTPFixture, ctx context.Context, tokenHash string, a aisecurity.AuditRecord) (out store.AISecurityRuntimeReceipt, err error) {
	body, err := json.Marshal(a)
	if err != nil {
		return out, err
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(body))
	err = f.pool.QueryRow(ctx, `INSERT INTO plume.ai_security_runtime_events(source_id,event_id,payload_digest,record)
	SELECT id,$2,$3,$4 FROM plume.ai_security_runtime_sources WHERE token_hash=$1 AND revoked_at IS NULL
	ON CONFLICT(source_id,event_id) DO UPDATE SET event_id=EXCLUDED.event_id WHERE ai_security_runtime_events.payload_digest=EXCLUDED.payload_digest
	RETURNING id,(xmax<>0)`, tokenHash, a.EventID, digest, body).Scan(&out.ID, &out.Replayed)
	if err != nil || out.Replayed {
		return out, err
	}
	_, err = f.pool.Exec(ctx, `UPDATE plume.ai_security_runtime_sources SET receipt_count=receipt_count+1,last_seen=now(),last_observed_at=GREATEST(last_observed_at,$2) WHERE token_hash=$1`, tokenHash, a.ObservedAt)
	return
}

func TestResultSourceConcurrentRetryRetentionAndRevocation(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	key := strings.Repeat("a", 43)
	token := "spai_" + key
	var sid int64
	if err := f.pool.QueryRow(t.Context(), `INSERT INTO plume.ai_security_runtime_sources(workspace_id,created_by,name,application_id,catalog_digest,token_hash) VALUES($1,$2,'Synthetic','app',$3,$4) RETURNING id`, f.ws.ID, f.owner.ID, strings.Repeat("c", 64), sessionHash(token)).Scan(&sid); err != nil {
		t.Fatal(err)
	}
	r := aisecurity.ResultEnvelope{Version: 1, Result: aisecurity.Result{EventID: strings.Repeat("2", 32), Stage: "completed", Kind: "model", Decision: "allow", Code: "allowed", ObservedAt: time.Now().UTC(), Execution: aisecurity.Execution{Attempted: true, Outcome: "succeeded", HTTPStatus: 200}}}
	type reply struct {
		store.AISecurityRuntimeReceipt
		err error
	}
	replies := make(chan reply, 8)
	for i := 0; i < 8; i++ {
		go func() {
			rc, err := f.repo.ReceiveSourceResult(t.Context(), sessionHash(token), r)
			replies <- reply{rc, err}
		}()
	}
	fresh := 0
	var firstID int64
	for i := 0; i < 8; i++ {
		v := <-replies
		if v.err != nil || v.ID < 1 || firstID != 0 && v.ID != firstID {
			t.Fatal(v)
		}
		firstID = v.ID
		if !v.Replayed {
			fresh++
		}
	}
	if fresh != 1 {
		t.Fatal("concurrent source double count", fresh)
	}
	path := "/api/v1/workspaces/" + f.ws.Slug + "/ai-gateway/results/retention"
	identityHTTPRequest(t, f.handler, "PUT", path, `{"days":8}`, f.viewerCookie, "", 403)
	identityHTTPRequest(t, f.handler, "PUT", path, `{"days":6}`, f.cookie, "", 400)
	identityHTTPRequest(t, f.handler, "PUT", path, `{"days":30}`, f.cookie, "", 200)
	identityHTTPRequest(t, f.handler, "GET", path, "", f.viewerCookie, "", 200)
	finalCount := func(want int) {
		t.Helper()
		var rows, mirrors, counter int
		if err := f.pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM plume.structured_results WHERE workspace_id=$1),(SELECT count(*) FROM plume.ai_security_runtime_events WHERE source_id=$2),(SELECT receipt_count FROM plume.ai_security_runtime_sources WHERE id=$2)`, f.ws.ID, sid).Scan(&rows, &mirrors, &counter); err != nil || rows != want || mirrors != want || counter != want {
			t.Fatalf("result=%d mirror=%d count=%d want=%d err=%v", rows, mirrors, counter, want, err)
		}
	}
	if _, err := f.pool.Exec(t.Context(), `UPDATE plume.structured_results SET observed_at=now()-interval '8 days' WHERE workspace_id=$1`, f.ws.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.PruneExpiredResults(t.Context()); err != nil {
		t.Fatal(err)
	}
	finalCount(1)
	identityHTTPRequest(t, f.handler, "PUT", path, `{"days":7}`, f.cookie, "", 200)
	if _, err := f.repo.PruneExpiredResults(t.Context()); err != nil {
		t.Fatal(err)
	}
	finalCount(0)
	r.Result.ObservedAt = time.Now().Add(-8 * 24 * time.Hour)
	identityHTTPRequest(t, f.handler, "POST", aiSecurityRuntimePath, gatewayHTTPJSON(t, r), nil, token, 400)
	r.Result.ObservedAt = time.Now().UTC()
	legacy := r.Result.Audit()
	legacy.Decision.CatalogDigest = strings.Repeat("c", 64)
	legacy.Decision.ApplicationID = "app"
	if _, err := historicalRuntimeReceipt(f, t.Context(), sessionHash(token), legacy); err != nil {
		t.Fatal(err)
	}
	op := r
	op.Result.Kind, op.Result.Code = "openapi_scan", "processed"
	if _, err := f.repo.ReceiveSourceResult(t.Context(), sessionHash(token), op); err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(t.Context(), `UPDATE plume.structured_results SET observed_at=now()-interval '8 days' WHERE source_id=$1`, sid); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.PruneExpiredResults(t.Context()); err != nil {
		t.Fatal(err)
	}
	var legacyCount int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM plume.ai_security_runtime_events WHERE source_id=$1`, sid).Scan(&legacyCount); err != nil || legacyCount != 1 {
		t.Fatal("unrelated historical receipt removed", err, legacyCount)
	}
	if err := f.repo.RevokeAISecurityRuntimeSource(t.Context(), f.ws.ID, f.owner.ID, sid); err != nil {
		t.Fatal(err)
	}
	identityHTTPRequest(t, f.handler, "POST", aiSecurityRuntimePath, gatewayHTTPJSON(t, r), nil, token, 401)
	var rows int
	if err := f.pool.QueryRow(t.Context(), `SELECT count(*) FROM plume.structured_results WHERE source_id=$1`, sid).Scan(&rows); err != nil || rows != 0 {
		t.Fatal("revoked source wrote a result", rows, err)
	}
}

func TestCustomerUploadRejectsExtraChannelsBeforeBody(t *testing.T) {
	const secret = "private-header-marker"
	for _, tc := range []struct {
		name   string
		status int
		mutate func(*http.Request)
	}{
		{"query", 400, func(r *http.Request) { r.URL.RawQuery = "prompt=" + secret }},
		{"trailer", 400, func(r *http.Request) { r.Trailer = http.Header{"Customer-Text": {secret}} }},
		{"authorization", 400, func(r *http.Request) { r.Header.Add("Authorization", "Bearer "+secret) }},
		{"protocol", 400, func(r *http.Request) {
			r.Header.Add("X-Scarlet-Node-Protocol", "results-v1")
			r.Header.Add("X-Scarlet-Node-Protocol", secret)
		}},
		{"cookie", 403, func(r *http.Request) { r.Header.Set("Cookie", secret) }},
		{"origin", 403, func(r *http.Request) { r.Header.Set("Origin", "https://example.invalid") }},
		{"content type", 415, func(r *http.Request) { r.Header.Add("Content-Type", secret) }},
		{"content metadata", 415, func(r *http.Request) { r.Header.Set("Content-Type", "application/json; name="+secret) }},
		{"compression", 415, func(r *http.Request) { r.Header.Set("Content-Encoding", "gzip") }},
		{"oversized", 413, func(r *http.Request) { r.ContentLength = 8193 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/v1/internal/ai-gateway/results", endpointUnreadBody{t})
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Authorization", "Bearer fixture")
			tc.mutate(r)
			w := httptest.NewRecorder()
			var result aisecurity.ResultEnvelope
			if readResult(w, r, &result) || w.Code != tc.status || strings.Contains(w.Body.String(), secret) || w.Header().Get("X-Scarlet-Receipt-For") != "" {
				t.Fatal("unexpected intake status or acknowledgement", w.Code)
			}
		})
	}
}

func TestCustomerJSONRejectsAmbiguousFields(t *testing.T) {
	type wire struct {
		Facts []struct {
			Code string `json:"code"`
		} `json:"facts"`
	}
	for _, raw := range []string{
		`null`, `{"facts":[{"code":"canary","code":"ok"}]}`,
		`{"facts":[{"CODE":"canary","code":"ok"}]}`,
		`{"facts":[{"c\u006fde":"canary","code":"ok"}]}`,
		`{"facts":[{"code":"ok","private":"canary"}]}`,
		`{"facts":[]}{"private":"canary"}`,
		"{\"facts\":[{\"code\":\"\xff\"}]}",
		`{"facts":[{"code":"ok"}]}`,
	} {
		r := httptest.NewRequest("POST", CatalogDiscoveryRunPath, strings.NewReader(raw))
		r.Header.Set("Content-Type", "application/json; charset=UTF-8")
		w := httptest.NewRecorder()
		var report wire
		got := readCustomerJSON(w, r, &report, 1024)
		if raw == `{"facts":[{"code":"ok"}]}` {
			if !got || len(report.Facts) != 1 || report.Facts[0].Code != "ok" {
				t.Fatal("legitimate report rejected")
			}
		} else if got || w.Code != 400 || strings.Contains(w.Body.String(), "canary") {
			t.Fatal("ambiguous report accepted or value disclosed")
		}
	}
}
