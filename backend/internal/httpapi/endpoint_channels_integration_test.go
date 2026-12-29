package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationml"
	"github.com/hjh006/scarlet-plume/backend/internal/endpointguard"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/datasafety"
	"github.com/jackc/pgx/v5/pgxpool"
)

// This is a real PostgreSQL + HTTP contract test with synthetic endpoint facts.
// Native Win32 hardware/clipboard/printer runtime validation remains separate.
func TestEndpointHTTPThreeChannelsEvidenceAndBoundaries(t *testing.T) {
	dsn := os.Getenv("PLUME_STORE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Second)
	defer cancel()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(pool.Close)
	repo := store.New(pool)
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	must(repo.Migrate(ctx))
	slug := fmt.Sprintf("endpoint-http-%d", time.Now().UnixNano())
	must(repo.Bootstrap(ctx, slug, "unused", slug, "Synthetic endpoint protocol"))
	must(repo.ProvisionReviewer(ctx, slug, slug+"-reviewer", "unused"))
	owner, e := repo.FindUser(ctx, slug)
	must(e)
	reviewer, e := repo.FindUser(ctx, slug+"-reviewer")
	must(e)
	ws, e := repo.Membership(ctx, owner.ID, slug)
	must(e)
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		_, _ = pool.Exec(cleanup, "DELETE FROM plume.workspaces WHERE id=$1", ws.ID)
		_, _ = pool.Exec(cleanup, "DELETE FROM plume.users WHERE id=ANY($1)", []int64{owner.ID, reviewer.ID})
	})
	session := func(actor int64) string {
		s, e := sessionToken()
		must(e)
		must(repo.CreateSession(ctx, actor, sessionHash(s), time.Now().Add(time.Hour)))
		return s
	}
	ownerCookie, reviewCookie := session(owner.ID), session(reviewer.ID)
	tokenValue, e := sessionToken()
	must(e)
	token := runtimeTokenPrefix + tokenValue
	source, e := repo.CreateOperationsSource(ctx, ws.ID, owner.ID, store.OperationsSourceInput{Name: "Synthetic Windows endpoint contract", Kind: "security_events", OwnerTeam: "test"}, sessionHash(token))
	must(e)
	handler := New(repo, "https://example.invalid", true)
	call := func(method, path, cookie, bearer string, body any, status int, delivery ...string) *httptest.ResponseRecorder {
		t.Helper()
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "__Host-scarlet-session", Value: cookie})
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		for _, v := range delivery {
			r.Header.Add("X-Scarlet-Endpoint-Delivery", v)
		}
		if method != "GET" {
			r.Header.Set("Content-Type", "application/json")
			if cookie != "" {
				r.Header.Set("Origin", "https://example.invalid")
			}
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s got%d want%d %.300s", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
	decode := func(w *httptest.ResponseRecorder, out any) { t.Helper(); must(json.Unmarshal(w.Body.Bytes(), out)) }
	device := strings.Repeat("a", 64)
	caps := []store.EndpointCapability{}
	for _, channel := range []string{"usb", "print", "clipboard"} {
		executor := map[string]string{"usb": "usb_copy_guard", "print": "windows_print_gdi", "clipboard": "windows_clipboard_write"}[channel]
		caps = append(caps, store.EndpointCapability{Channel: channel, Scope: "controlled_operations", Supported: true, Modes: []string{"monitor", "block_sensitive", "block_all"}, Executor: executor, Reason: "synthetic protocol fixture; not physical Windows acceptance"})
	}
	hb := store.EndpointHeartbeatInput{DeviceRef: device, OS: "windows", OSVersion: "10.0.26100", AgentVersion: "synthetic-endpoint-v1", ObservedAt: time.Now().UTC(), Capabilities: caps}
	call("POST", endpointHeartbeatPath, "", token, hb, 200)
	other := hb
	other.DeviceRef = strings.Repeat("b", 64)
	call("POST", endpointHeartbeatPath, "", token, other, 409)
	base := "/api/v1/workspaces/" + slug + "/endpoint"
	for _, query := range []string{"sourceId=", "sourceId=0", "sourceId=1&sourceId=2", "channel=usb&channel=print",
		"scope=native_control&scope=controlled_operations", "scope=unknown", "channel=", "scope=", "other=1"} {
		call("GET", base+"/policies?"+query, ownerCookie, "", nil, 400)
	}
	list := func(query string) []store.EndpointPolicy {
		t.Helper()
		var page struct {
			Items []store.EndpointPolicy `json:"items"`
		}
		decode(call("GET", base+"/policies?"+query, reviewCookie, "", nil, 200), &page)
		if page.Items == nil {
			t.Fatal("endpoint policies must return a JSON array")
		}
		return page.Items
	}
	acceptancePath := fmt.Sprintf("%s/acceptance?sourceId=%d", base, source.ID)
	call("GET", acceptancePath+"&sourceId=1", ownerCookie, "", nil, 400)
	call("GET", base+"/acceptance", ownerCookie, "", nil, 400)
	trial := store.BrowserTrialInput{SourceID: source.ID, Report: store.BrowserTrial{Protocol: "managed-form-v1", DeviceRef: device, OS: hb.OS, OSVersion: hb.OSVersion, Browser: "edge", Build: "142.0.0.1", SuiteDigest: store.ManagedBrowserSuiteDigest, CheckedAt: time.Now().UTC(), Checks: []string{"sensitive_paste", "sensitive_submit", "sensitive_csv", "unsupported_pdf", "normal_submit", "changed_action", "unmanaged_page", "observe_delivery"}}}
	call("POST", base+"/acceptance", reviewCookie, "", trial, 403)
	bad := trial
	bad.Report.Checks = bad.Report.Checks[:2]
	call("POST", base+"/acceptance", ownerCookie, "", bad, 400)
	bad = trial
	bad.Report.OSVersion = "10.0.12345"
	call("POST", base+"/acceptance", ownerCookie, "", bad, 409)
	bad = trial
	bad.Report.SuiteDigest = strings.Repeat("e", 64)
	call("POST", base+"/acceptance", ownerCookie, "", bad, 409)
	bad.Report.SuiteDigest = "raw-browser-title"
	call("POST", base+"/acceptance", ownerCookie, "", bad, 400)
	call("POST", base+"/acceptance", ownerCookie, "", trial, 201)
	call("POST", base+"/acceptance", ownerCookie, "", trial, 200)
	if filename := os.Getenv("PLUME_ENDPOINT_BROWSER_TRIAL"); filename != "" {
		// Optional integration with the local managed-form runner. The registration
		// is an isolated test record and does not attest production deployment.
		data, e := os.ReadFile(filename)
		must(e)
		var local store.BrowserTrial
		must(json.Unmarshal(data, &local))
		value, e := sessionToken()
		must(e)
		tkn := runtimeTokenPrefix + value
		src, e := repo.CreateOperationsSource(ctx, ws.ID, owner.ID, store.OperationsSourceInput{Name: "Isolated browser trial", Kind: "security_events", OwnerTeam: "test"}, sessionHash(tkn))
		must(e)
		call("POST", endpointHeartbeatPath, "", tkn, store.EndpointHeartbeatInput{DeviceRef: local.DeviceRef, OS: local.OS, OSVersion: local.OSVersion, AgentVersion: "endpoint-agent-v2", ObservedAt: time.Now().UTC(), Capabilities: []store.EndpointCapability{{Channel: "usb", Scope: "controlled_operations", Supported: false, Executor: "usb_copy_guard", Modes: []string{}, Reason: "unsupported_os"}}}, 200)
		call("POST", base+"/acceptance", ownerCookie, "", store.BrowserTrialInput{SourceID: src.ID, Report: local}, 201)
		var check store.EndpointAcceptance
		decode(call("GET", fmt.Sprintf("%s/acceptance?sourceId=%d", base, src.ID), reviewCookie, "", nil, 200), &check)
		if len(check.Browser) != 1 || !check.Browser[0].MatchesBuild || check.Browser[0].Report.SuiteDigest != local.SuiteDigest || check.BrowserSuiteDigest != local.SuiteDigest {
			t.Fatal("browser trial did not round-trip")
		}
		t.Logf("local %s build %s %s %s, %d checks received", local.Browser, local.Build, local.OS, local.OSVersion, len(local.Checks))
	}
	var frozenExports []int64
	for index, channel := range []string{"usb", "print", "clipboard"} {
		in := store.EndpointPolicyInput{SourceID: source.ID, DeviceRef: device, Channel: channel, Scope: "controlled_operations", Mode: "block_sensitive", Categories: []string{"email"}, Reason: "Synthetic channel acceptance <script>unsafe</script>", DurationMinutes: 60}
		var p store.EndpointPolicy
		decode(call("POST", base+"/policies", ownerCookie, "", in, 201), &p)
		family := fmt.Sprintf("sourceId=%d&channel=%s&scope=", source.ID, channel)
		if rows := list(family + in.Scope); len(rows) != 1 || rows[0].ID != p.ID || !rows[0].CanReview || rows[0].LatestReceipt != nil {
			t.Fatal("missing scoped policy or incorrect review state")
		}
		if rows := list(family + "native_control"); len(rows) != 0 {
			t.Fatal("policy from a different scope leaked into revision lookup")
		}
		path := fmt.Sprintf("%s/policies/%d", base, p.ID)
		call("POST", path+"/approve", ownerCookie, "", map[string]any{"revision": p.Revision}, 403)
		decode(call("POST", path+"/approve", reviewCookie, "", map[string]any{"revision": p.Revision}, 200), &p)
		var bundle store.EndpointPolicyBundle
		decode(call("GET", endpointPolicyPath+"?deviceRef="+device, "", token, nil, 200), &bundle)
		if len(bundle.Policies) != index+1 {
			t.Fatal("approved policy missing")
		}
		receipt := store.EndpointReceiptInput{ReceiptRef: fmt.Sprintf("%064x", index+1), DeviceRef: device, PolicyID: p.ID, PolicyRevision: p.Revision, PolicyDigest: p.Digest, Channel: channel, Scope: p.Scope, Executor: p.Executor, Status: "applied", Code: "policy_loaded", ObservedAt: time.Now().UTC()}
		call("POST", endpointReceiptsPath, "", token, receipt, 201)
		call("POST", endpointReceiptsPath, "", token, receipt, 200)
		rows := list("")
		if len(rows) != index+1 || rows[0].ID != p.ID {
			t.Fatal("unfiltered endpoint policy order changed")
		}
		for _, row := range rows {
			if row.CanReview || !row.Current || row.LatestReceipt == nil || row.LatestReceipt.PolicyID != row.ID ||
				row.DeploymentState != row.LatestReceipt.Status || row.Reason != "endpoint_policy_request" {
				t.Fatal("policy list lost receipt, crossed revisions or exposed input text")
			}
		}
		wrong := receipt
		wrong.ReceiptRef = strings.Repeat("f", 64)
		wrong.PolicyDigest = strings.Repeat("f", 64)
		call("POST", endpointReceiptsPath, "", token, wrong, 409)
		operationRef := fmt.Sprintf("%064x", index+101)
		nativeCalls := 0
		audit := func(fact datasafety.Context) error {
			fact.Endpoint.Fixture = "email"
			fact.Endpoint.OSVersion = hb.OSVersion
			event := store.SecurityEventInput{DataContext: &fact, EventID: "endpoint:" + operationRef, ObservedAt: time.Now().UTC(), Outcome: "observed", Category: "data_leak", Rule: "endpoint:blocked", Severity: "high", Count: 1, WindowSeconds: 1}
			call("POST", securityEventsPath, "", token, event, 200)
			call("POST", securityEventsPath, "", token, event, 200, "replay")
			call("POST", securityEventsPath, "", token, event, 200, "replay")
			call("POST", securityEventsPath, "", token, event, 400, "replay", "replay")
			return nil
		}
		fact, err := endpointguard.Run(endpointguard.Policy{ID: p.ID, Revision: p.Revision, DeviceRef: device, Channel: channel, Scope: p.Scope, Mode: p.Mode, Digest: p.Digest, Categories: p.Categories, ExpiresAt: p.ExpiresAt}, endpointguard.Identity{DeviceRef: device, OperationRef: operationRef}, "json", []byte(`{"value":"private\u0040example.test"}`), audit, func([]byte) error { nativeCalls++; return nil })
		if err != endpointguard.ErrBlocked || nativeCalls != 0 || fact.Endpoint.Stage != "preflight" {
			t.Fatal("sensitive action reached native boundary")
		}
		// A source cannot turn a known protected hit into an allowed receipt.
		forged := fact
		evidence := *fact.Endpoint
		forged.Endpoint = &evidence
		forged.Enforcement = "allowed"
		forged.Endpoint.Stage = "completed"
		call("POST", securityEventsPath, "", token, store.SecurityEventInput{DataContext: &forged, EventID: fmt.Sprintf("endpoint:%064x", p.ID+1000), ObservedAt: time.Now().UTC(), Outcome: "activity", Category: "data_leak", Rule: "endpoint:activity", Severity: "low", Count: 1, WindowSeconds: 1}, 400)
		var exported store.EndpointEvidenceExport
		decode(call("POST", path+"/exports", ownerCookie, "", map[string]any{}, 201), &exported)
		if len(exported.Snapshot.Events) != 1 || len(exported.Snapshot.Receipts) != 1 || exported.SnapshotDigest == "" {
			t.Fatal("frozen proof missing source events or receipts")
		}
		var rawStored bool
		must(pool.QueryRow(ctx, `SELECT (p.body::text || d.heartbeat::text || r.snapshot::text || x.snapshot::text)
			~ 'Synthetic channel acceptance|synthetic protocol fixture|synthetic-endpoint-v1'
			FROM plume.endpoint_channel_policies p JOIN plume.endpoint_devices d ON d.source_id=p.source_id
			JOIN plume.endpoint_channel_receipts r ON r.policy_id=p.id JOIN plume.endpoint_channel_exports x ON x.policy_id=p.id
			WHERE p.id=$1 AND x.id=$2`, p.ID, exported.ID).Scan(&rawStored))
		if rawStored || p.Reason == in.Reason || p.Digest != exported.Snapshot.Policy.Digest {
			t.Fatal("raw policy/device detail persisted or approved digest changed")
		}
		if index == 0 {
			const marker = "old-private-endpoint-rule"
			legacy := exported.Snapshot
			legacy.Events[0].Rule, legacy.Events[0].EventID = marker, marker
			legacy.Events[0].Source = marker
			legacy.Policy.Reason, legacy.Policy.DecisionNote, legacy.Policy.Capability.Reason = marker, marker, marker
			legacy.Policy.SourceName, legacy.Policy.Creator, legacy.Policy.Approver = marker, marker, marker
			legacy.Device.SourceName, legacy.Device.AgentVersion, legacy.Device.Capabilities[0].Reason = marker, marker, marker
			originalDigest := classificationml.Digest(legacy)
			var oldID int64
			must(pool.QueryRow(ctx, `INSERT INTO plume.endpoint_channel_exports(workspace_id,policy_id,actor_id,actor,snapshot,snapshot_digest)VALUES($1,$2,$3,$4,$5,$6) RETURNING id`, ws.ID, p.ID, owner.ID, exported.Actor, legacy, originalDigest).Scan(&oldID))
			oldPath := fmt.Sprintf("%s/exports/%d/export?format=", base, oldID)
			var view store.EndpointEvidenceExport
			jsonBody := call("GET", oldPath+"json", ownerCookie, "", nil, 200)
			decode(jsonBody, &view)
			if strings.Contains(jsonBody.Body.String(), marker) || strings.Contains(call("GET", oldPath+"html", ownerCookie, "", nil, 200).Body.String(), marker) || view.SnapshotDigest != originalDigest || view.ProjectedSnapshotDigest != classificationml.Digest(view.Snapshot) || view.ProjectedSnapshotDigest == originalDigest {
				t.Fatal("historical endpoint export leaked labels or lost snapshot integrity references")
			}
		}
		serial := index*10 + 4000
		plainAudit := func(c datasafety.Context) error {
			serial++
			c.Endpoint.Fixture = "plain"
			c.Endpoint.OSVersion = hb.OSVersion
			input := store.SecurityEventInput{DataContext: &c, EventID: fmt.Sprintf("endpoint:%064x", serial), ObservedAt: time.Now().UTC(), Outcome: "activity", Category: "data_leak", Rule: "endpoint:activity", Severity: "low", Count: 1, WindowSeconds: 1}
			call("POST", securityEventsPath, "", token, input, 200)
			return nil
		}
		_, err = endpointguard.Run(endpointguard.Policy{ID: p.ID, Revision: p.Revision, DeviceRef: device, Channel: channel, Scope: p.Scope, Mode: p.Mode, Digest: p.Digest, Categories: p.Categories, ExpiresAt: p.ExpiresAt}, endpointguard.Identity{DeviceRef: device, OperationRef: fmt.Sprintf("%064x", index+201)}, "txt", []byte("public synthetic plain"), plainAudit, func([]byte) error { nativeCalls++; return nil })
		if err != nil || nativeCalls != 1 {
			t.Fatal("synthetic action was not completed once")
		}
		frozenExports = append(frozenExports, exported.ID)
		html := call("GET", fmt.Sprintf("%s/exports/%d/export?format=html", base, exported.ID), ownerCookie, "", nil, 200).Body.String()
		if strings.Contains(html, "<script>unsafe</script>") || strings.Contains(html, "private@example.test") || strings.Contains(html, token) {
			t.Fatal("unsafe export content")
		}
	}
	var matrix store.EndpointAcceptance
	decode(call("GET", acceptancePath, reviewCookie, "", nil, 200), &matrix)
	if len(matrix.Rows) != 10 || len(matrix.Browser) != 1 || !matrix.Browser[0].MatchesBuild || matrix.OtherPolicyEvents != 0 {
		t.Fatal("incomplete endpoint acceptance matrix")
	}
	for _, r := range matrix.Rows {
		if r.Scope == "controlled_operations" {
			if r.Support != "supported" || r.Observations != 1 || r.Blocked != 1 || r.Completed != 1 || r.Replayed != 1 || !r.FixturePair || r.Receipts != 1 || r.LoadReceipts != 1 {
				t.Fatalf("terminal vs receipt facts %+v", r)
			}
		} else if r.Support != "unreported" || r.FixturePair {
			t.Fatal("unreported scope counted as verified")
		}
	}
	hb.OSVersion = "10.0.26101"
	hb.ObservedAt = time.Now().UTC()
	call("POST", endpointHeartbeatPath, "", token, hb, 200)
	decode(call("GET", acceptancePath, ownerCookie, "", nil, 200), &matrix)
	if matrix.Browser[0].MatchesBuild {
		t.Fatal("old browser fixture was presented as current after system upgrade")
	}
	for _, r := range matrix.Rows {
		if r.FixturePair || r.Scope == "controlled_operations" && r.OtherBuild != 2 {
			t.Fatalf("system update retained evidence %+v", r)
		}
	}
	// Frozen exports stay available after source revocation, but no new source
	// heartbeat/policy fetch can restore this revoked token.
	must(repo.RevokeOperationsSource(ctx, ws.ID, owner.ID, source.ID))
	call("GET", endpointPolicyPath+"?deviceRef="+device, "", token, nil, 401)
	decode(call("GET", acceptancePath, ownerCookie, "", nil, 200), &matrix)
	if matrix.Device.Current {
		t.Fatal("revoked source is presented as current")
	}
	for _, id := range frozenExports {
		call("GET", fmt.Sprintf("%s/exports/%d/export?format=json", base, id), ownerCookie, "", nil, 200)
	}
}
