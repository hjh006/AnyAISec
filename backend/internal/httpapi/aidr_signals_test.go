package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aidrsignal"
	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestAIDRSignalContract(t *testing.T) {
	f, other := newIdentityHTTPFixture(t), newIdentityHTTPFixture(t)
	type issueResult struct {
		Source store.OperationsSource
		Token  string
	}
	issue := func(f identityHTTPFixture, n int, channel string, status int) issueResult {
		t.Helper()
		body := fmt.Sprintf(`{"name":"source-%032x","ownerTeam":"security","kind":"aidr","signalChannel":%q}`, n, channel)
		w := identityHTTPRequest(t, f.handler, "POST", "/api/v1/workspaces/"+f.ws.Slug+"/operations/sources", body, f.cookie, "", status)
		var v issueResult
		if status == 201 && (json.Unmarshal(w.Body.Bytes(), &v) != nil || v.Source.Kind != "aidr" || v.Token == "" || v.Source.Scope.Source != channel) {
			t.Fatal("missing isolated signal token")
		}
		return v
	}
	issue(f, 1, "security_events", 400)
	endpoint, edr := issue(f, 1, "endpoint", 201), issue(f, 2, "edr", 201)
	foreign := issue(other, 1, "endpoint", 201)
	ctx := t.Context()
	in := aidrsignal.Report{EventRef: strings.Repeat("f", 64), EntityRef: strings.Repeat("b", 64), Source: "coding", Kind: "process_start", Severity: "P3", Product: "cursor", ObservedAt: time.Now().UTC().Add(-time.Minute)}
	upload := func(b, token string, modify func(*http.Request), want int) aidrsignal.Receipt {
		t.Helper()
		r := httptest.NewRequest("POST", aidrsignal.Path, strings.NewReader(b))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(receipt.GatewayNonceHeader, endpointTestNonce)
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		if modify != nil {
			modify(r)
		}
		w := httptest.NewRecorder()
		IngestOnly(f.handler).ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("signal upload %d want %d, %s", w.Code, want, w.Body.String())
		}
		var ack aidrsignal.Receipt
		if want == 200 && (json.Unmarshal(w.Body.Bytes(), &ack) != nil || ack.ID <= 0 || ack.ReceivedAt.IsZero() || w.Header().Get(receipt.GatewayBindingHeader) != receipt.GatewayBinding(endpointTestNonce, ack.EventRef) || strings.Contains(w.Body.String(), in.EntityRef)) {
			t.Fatal("invalid receipt")
		}
		return ack
	}
	body := gatewayHTTPJSON(t, in)
	upload(body, "", nil, 401)
	upload(body, endpoint.Token, func(r *http.Request) { r.Header.Del(receipt.GatewayNonceHeader) }, 400)
	upload(body, endpoint.Token, func(r *http.Request) { r.Header.Add("Origin", "https://app.example.invalid") }, 404)
	upload(body, endpoint.Token, func(r *http.Request) { r.Header.Add("X-Scarlet-Workspace", other.ws.Slug) }, 400)
	upload(body, endpoint.Token, func(r *http.Request) { r.Header.Add("Cookie", "app=session") }, 404)
	upload(body, endpoint.Token, func(r *http.Request) { r.URL.Path += "/other" }, 404)
	upload(body, edr.Token, nil, 403)
	upload(`{"SeVeRiTy":"P1",`+body[1:], endpoint.Token, nil, 400)
	upload(`{"prompt":"forbidden",`+body[1:], endpoint.Token, nil, 400)
	for _, change := range []func(*aidrsignal.Report){
		func(v *aidrsignal.Report) { v.ObservedAt = time.Now().Add(-25 * time.Hour) },
		func(v *aidrsignal.Report) { v.ObservedAt = time.Now().Add(2 * time.Minute) },
		func(v *aidrsignal.Report) { v.Product = "copilot" },
		func(v *aidrsignal.Report) { v.Severity = "P1" },
		func(v *aidrsignal.Report) { v.EntityRef = "raw-hostname" },
		func(v *aidrsignal.Report) { v.Kind = "raw-command" },
	} {
		v := in
		change(&v)
		upload(gatewayHTTPJSON(t, v), endpoint.Token, nil, 400)
	}
	first := upload(body, endpoint.Token, nil, 200)
	second := upload(body, endpoint.Token, nil, 200)
	if first.Replayed || first.EventRef != in.EventRef || !second.Replayed || first.ID != second.ID || !first.ReceivedAt.Equal(second.ReceivedAt) {
		t.Fatal("unstable replay")
	}
	upload(strings.Replace(body, "process_start", "process_stop", 1), endpoint.Token, nil, 409)
	if upload(body, foreign.Token, nil, 200).ID == first.ID {
		t.Fatal("cross-workspace replay")
	}
	v := in
	v.Source, v.Product, v.Kind, v.Severity = "edr", "edr", "endpoint_alert", "P1"
	upload(gatewayHTTPJSON(t, v), edr.Token, nil, 200)
	v.Source, v.Product, v.Kind, v.Severity, v.EventRef = "browser", "managed_form", "policy_block", "P2", strings.Repeat("e", 64)
	upload(gatewayHTTPJSON(t, v), endpoint.Token, nil, 200)
	var count int
	if e := f.pool.QueryRow(ctx, `SELECT count(*) FROM plume.aidr_signals WHERE workspace_id=$1`, f.ws.ID).Scan(&count); e != nil || count != 3 {
		t.Fatal(count, e)
	}
	if e := f.pool.QueryRow(ctx, `SELECT used FROM plume.tenant_usage WHERE tenant_id=$1 AND kind='observation'`, f.ws.ID).Scan(&count); e != nil || count != 3 {
		t.Fatal("charged rejected or repeated submissions", count, e)
	}
	if e := f.repo.AuthorizeOperationsSource(ctx, "security_events", sessionHash(endpoint.Token)); e != store.ErrAutomationUnauthorized {
		t.Fatal("AIDR token acquired ordinary event authority", e)
	}
	if e := f.repo.RevokeOperationsSource(ctx, f.ws.ID, f.owner.ID, endpoint.Source.ID); e != nil {
		t.Fatal(e)
	}
	upload(body, endpoint.Token, nil, 401)
}

// The release contract uses the actual collector binary and ingest-only router.
// Fixture data never leaves a loopback server or reaches live security services.
func TestAIDRSignalProjectionExecutable(t *testing.T) {
	if contractBinaries() == "" {
		t.Skip("requires compiled customer tools")
	}
	f := newIdentityHTTPFixture(t)
	srv := httptest.NewServer(IngestOnly(f.handler))
	defer srv.Close()
	ctx := t.Context()
	now := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	for i, feed := range []struct{ source, format, raw string }{
		{"edr", "normalized", `{"id":"private-id","deviceId":"private-device","severity":"high","observedAt":"%s"}`},
		{"xdr", "defender", `{"id":"private-id","severity":"high","createdDateTime":"%s","evidence":[{"@odata.type":"#microsoft.graph.security.deviceEvidence","azureAdDeviceId":"private-device"}],"description":"private-text"}`},
		{"siem", "wazuh", `{"id":"private-id","timestamp":"%s","rule":{"level":12},"agent":{"id":"private-device"},"full_log":"private-text"}`},
		{"identity", "entra", `{"id":"private-id","riskLevelDuringSignIn":"high","createdDateTime":"%s","deviceDetail":{"deviceId":"private-device"},"userDisplayName":"private-text"}`},
	} {
		value, e := sessionToken()
		if e != nil {
			t.Fatal(e)
		}
		token := runtimeTokenPrefix + value
		_, e = f.repo.CreateOperationsSource(ctx, f.ws.ID, f.owner.ID, store.OperationsSourceInput{Name: fmt.Sprintf("source-%032x", i+10), Kind: "aidr", OwnerTeam: "security", SignalChannel: feed.source}, sessionHash(token))
		if e != nil {
			t.Fatal(e)
		}
		env := []string{"SCARLET_AIDR_TOKEN=" + token, "SCARLET_ENDPOINT_KEY_HEX=" + strings.Repeat("ed", 32), "SCARLET_ENDPOINT_SCOPE=synthetic"}
		args := []string{"-mode", "feed", "-source", feed.source, "-format", feed.format, "-local", "-url", srv.URL}
		raw := []byte(fmt.Sprintf(feed.raw, now) + "\n")
		runCustomerTool(t, "aidr-collector", env, raw, true, args...)
		runCustomerTool(t, "aidr-collector", env, raw, true, args...)
	}
	var total, devices int
	var leaked bool
	if e := f.pool.QueryRow(ctx, `SELECT count(*),count(DISTINCT entity_ref),bool_or(s::text LIKE '%private-%') FROM plume.aidr_signals s WHERE workspace_id=$1`, f.ws.ID).Scan(&total, &devices, &leaked); e != nil || total != 4 || devices != 1 || leaked {
		t.Fatal("unexpected signal projection", total, devices, leaked, e)
	}
}
