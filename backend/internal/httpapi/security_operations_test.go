package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/datasafety"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSecurityOperationsHTTPBoundariesAndSourceCredentials(t *testing.T) {
	dsn := os.Getenv("PLUME_STORE_TEST_DSN")
	if dsn == "" {
		t.Skip("set PLUME_STORE_TEST_DSN to a disposable PostgreSQL database")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	repo := store.New(pool)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(repo.Migrate(ctx))
	slug := fmt.Sprintf("operations-http-%d", time.Now().UnixNano())
	names := []string{slug + "-owner", slug + "-reviewer", slug + "-viewer", slug + "-foreign"}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := pool.Exec(cleanup, `DELETE FROM plume.workspaces WHERE slug=ANY($1)`, []string{slug, slug + "-foreign"})
		if err != nil {
			t.Error(err)
		}
		_, err = pool.Exec(cleanup, `DELETE FROM plume.users WHERE username=ANY($1)`, names)
		if err != nil {
			t.Error(err)
		}
	})
	must(repo.Bootstrap(ctx, names[0], "unused", slug, "Operations HTTP"))
	must(repo.ProvisionReviewer(ctx, slug, names[1], "unused"))
	must(repo.ProvisionReviewer(ctx, slug, names[2], "unused"))
	must(repo.Bootstrap(ctx, names[3], "unused", slug+"-foreign", "Foreign operations HTTP"))
	users := []store.User{}
	sessions := []string{}
	for _, name := range names {
		user, err := repo.FindUser(ctx, name)
		must(err)
		users = append(users, user)
		token, err := sessionToken()
		must(err)
		must(repo.CreateSession(ctx, user.ID, sessionHash(token), time.Now().Add(time.Hour)))
		sessions = append(sessions, token)
	}
	ws, err := repo.Membership(ctx, users[0].ID, slug)
	must(err)
	_, err = pool.Exec(ctx, `UPDATE plume.memberships SET role='viewer' WHERE workspace_id=$1 AND user_id=$2`, ws.ID, users[2].ID)
	must(err)
	handler := New(repo, "https://example.invalid", true)
	base := "/api/v1/workspaces/" + slug + "/operations"
	call := func(method, path, cookie, bearer, body, origin string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "__Host-scarlet-session", Value: cookie})
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		if method != "GET" {
			r.Header.Set("Content-Type", "application/json")
			if origin != "" {
				r.Header.Set("Origin", origin)
			}
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s %s =%d want%d: %.300s", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
	owner, reviewer, viewer, foreign := sessions[0], sessions[1], sessions[2], sessions[3]
	call("GET", base+"/overview", "", "", "", "", 401)
	call("GET", base+"/sources", foreign, "", "", "", 404)
	call("GET", base+"/controls", viewer, "", "", "", 200)
	for _, query := range []string{"limit=0", "limit=201", "limit=", "limit=1&limit=2", "before=not-a-cursor", "status=unknown", "openOnly=true"} {
		call("GET", base+"/controls?"+query, viewer, "", "", "", 400)
	}
	for _, query := range []string{"category=invented", "severity=unknown", "openOnly=1", "openOnly=true&openOnly=false", "sourceId=0", "sourceId=", "status=proposed"} {
		call("GET", base+"/events?"+query, viewer, "", "", "", 400)
	}
	const sourceMarker = "SYNTHETIC-PRIVATE-source-name"
	body := `{"name":"` + sourceMarker + `","kind":"security_events","ownerTeam":"Security"}`
	call("POST", base+"/sources", owner, "", body, "https://untrusted.invalid", 403)
	call("POST", base+"/sources", viewer, "", body, "https://example.invalid", 403)
	call("POST", base+"/sources", owner, "", `{"name":"hidden","token":"private"}`, "https://example.invalid", 400)
	var issued struct {
		Source store.OperationsSource `json:"source"`
		Token  string                 `json:"token"`
	}
	must(json.Unmarshal(call("POST", base+"/sources", owner, "", body, "https://example.invalid", 201).Body.Bytes(), &issued))
	if runtimeDigest("Bearer "+issued.Token) == "" || issued.Source.ID == 0 {
		t.Fatal("source token not generated once")
	}
	listed := call("GET", base+"/sources", viewer, "", "", "", 200)
	if !bytes.Contains(listed.Body.Bytes(), []byte(sourceMarker)) || bytes.Contains(listed.Body.Bytes(), []byte(issued.Token)) || bytes.Contains(listed.Body.Bytes(), []byte(sessionHash(issued.Token))) {
		t.Fatal("list leaked source credential or digest")
	}
	batchPath := base + "/sources/batch"
	batch := `{"names":["  Endpoint A  ","Endpoint B"],"ownerTeam":" Endpoint team "}`
	call("POST", batchPath, owner, "", batch, "https://untrusted.invalid", 403)
	call("POST", batchPath, reviewer, "", batch, "https://example.invalid", 403)
	call("POST", batchPath, viewer, "", batch, "https://example.invalid", 403)
	call("POST", batchPath, foreign, "", batch, "https://example.invalid", 404)
	call("POST", batchPath, owner, "", `{"names":[],"ownerTeam":"Endpoint team"}`, "https://example.invalid", 400)
	call("POST", batchPath, owner, "", `{"names":["Endpoint X"," Endpoint X "],"ownerTeam":"Endpoint team"}`, "https://example.invalid", 400)
	call("POST", batchPath, owner, "", `{"names":["Endpoint X"," "],"ownerTeam":"Endpoint team"}`, "https://example.invalid", 400)
	call("POST", batchPath, owner, "", `{"names":["Uncommitted Endpoint","`+sourceMarker+`"],"ownerTeam":"Endpoint team"}`, "https://example.invalid", 409)
	var issuedBatch struct {
		Items []struct {
			Source store.OperationsSource `json:"source"`
			Token  string                 `json:"token"`
		} `json:"items"`
	}
	must(json.Unmarshal(call("POST", batchPath, owner, "", batch, "https://example.invalid", 201).Body.Bytes(), &issuedBatch))
	if len(issuedBatch.Items) != 2 || issuedBatch.Items[0].Token == issuedBatch.Items[1].Token {
		t.Fatal("batch must return two distinct credentials")
	}
	listed = call("GET", base+"/sources", viewer, "", "", "", 200)
	audit := call("GET", "/api/v1/workspaces/"+slug+"/audit/actions", owner, "", "", "", 200)
	for i, name := range []string{"Endpoint A", "Endpoint B"} {
		item := issuedBatch.Items[i]
		if item.Source.ID == 0 || item.Source.Name != name || item.Source.OwnerTeam != "Endpoint team" ||
			item.Source.Kind != "security_events" || runtimeDigest("Bearer "+item.Token) == "" {
			t.Fatal("batch response lost credentials, normalization or request order")
		}
		for _, exported := range []*httptest.ResponseRecorder{listed, audit} {
			if bytes.Contains(exported.Body.Bytes(), []byte(item.Token)) || bytes.Contains(exported.Body.Bytes(), []byte(sessionHash(item.Token))) {
				t.Fatal("read response leaked a batch credential or digest")
			}
		}
		// A malformed body reaches payload validation only after source authentication.
		call("POST", securityEventsPath, "", item.Token, `{"raw":"private-raw-request"}`, "", 400)
	}
	if bytes.Contains(listed.Body.Bytes(), []byte("Uncommitted Endpoint")) {
		t.Fatal("collision should roll back previous inserts in the batch")
	}
	call("POST", securityEventsPath, "", "", "{", "", 401)
	call("POST", securityEventsPath, "", runtimeTokenPrefix+strings.Repeat("A", 43), "{", "", 401)
	call("POST", securityEventsPath, "", issued.Token, `{"raw":"private-raw-request"}`, "", 400)
	call("POST", securityEventsPath, "", issued.Token, `{"eventId":"`+strings.Repeat("x", 17000)+`"}`, "", 413)
	input := store.SecurityEventInput{Outcome: "observed", EventID: "shirudo:status:" + strings.Repeat("b", 64), ObservedAt: time.Now().UTC(), Category: "config", Rule: "shirudo:status:tampered", Severity: "high", Count: 1, WindowSeconds: 60}
	raw, _ := json.Marshal(input)
	var received struct {
		Event    store.OperationsSecurityEvent `json:"event"`
		Replayed bool                          `json:"replayed"`
	}
	must(json.Unmarshal(call("POST", securityEventsPath, "", issued.Token, string(raw), "", 200).Body.Bytes(), &received))
	if received.Event.CheckID == 0 || received.Event.AssetID == 0 {
		t.Fatal("source intake not linked to check")
	}
	if received.Event.Source != fmt.Sprintf("来源 #%d", issued.Source.ID) || received.Event.SourceID != issued.Source.ID {
		t.Fatal("machine acknowledgement exposed the configured source label or lost its binding")
	}
	if received.Event.Rule != input.Rule {
		t.Fatal("host protection intake changed the stored rule identity")
	}
	for _, target := range []string{base + "/events", base + "/events?limit=10"} {
		if strings.Contains(call("GET", target, viewer, "", "", "", 200).Body.String(), sourceMarker) {
			t.Fatal("event list exposed the source management label")
		}
	}
	var eventPage store.OperationsPage[store.OperationsSecurityEvent]
	eventQuery := fmt.Sprintf("?limit=1&sourceId=%d&category=config&severity=high&openOnly=true", issued.Source.ID)
	must(json.Unmarshal(call("GET", base+"/events"+eventQuery, viewer, "", "", "", 200).Body.Bytes(), &eventPage))
	if eventPage.Limit != 1 || len(eventPage.Items) != 1 || eventPage.Items[0].ID != received.Event.ID || eventPage.HasMore || eventPage.NextCursor != "" {
		t.Fatalf("incorrect open events page: %+v", eventPage)
	}
	call("GET", base+"/events"+eventQuery, foreign, "", "", "", 404)
	exported := call("GET", "/api/v1/workspaces/"+slug+"/reports/compliance/export?format=html", viewer, "", "", "", 200).Body.String()
	if strings.Contains(exported, input.Rule) || strings.Count(exported, "主机防护状态疑似篡改") < 3 {
		t.Fatal("host rule label is missing from the report's security event, check, or evidence")
	}
	must(json.Unmarshal(call("POST", securityEventsPath, "", issued.Token, string(raw), "", 200).Body.Bytes(), &received))
	if !received.Replayed || received.Event.AssetID == 0 {
		t.Fatal("replay lost source-bound projection")
	}
	input.Count = 2
	raw, _ = json.Marshal(input)
	call("POST", securityEventsPath, "", issued.Token, string(raw), "", 409)
	call("POST", postgresControlClaimPath, "", issued.Token, `{}`, "", 401)
	call("GET", runtimeControlsPath, "", issued.Token, "", "", 401)
	random, err := sessionToken()
	must(err)
	gatewayToken := runtimeTokenPrefix + random
	gateway, err := repo.CreateRuntimeSource(ctx, ws.ID, users[0].ID, "Authorized gateway", "Gateway app", "gateway", sessionHash(gatewayToken))
	must(err)
	result, err := runtimesecurity.ProjectGateway([]byte(fmt.Sprintf(`[{"eventId":"00000000000000000000000000000001","method":"GET","route":"/contacts/{id}","status":200,"observedAt":%q}]`, time.Now().UTC().Format(time.RFC3339Nano))), []byte(strings.Repeat("r", 32)))
	must(err)
	observations, err := runtimesecurity.ParseGatewayResults(result)
	must(err)
	_, err = repo.DeliverRuntimeBatch(ctx, "gateway", sessionHash(gatewayToken), sessionHash("ops-http-observation"), observations)
	must(err)
	call("POST", securityEventsPath, "", gatewayToken, string(raw), "", 401)
	call("GET", runtimeControlsPath, "", gatewayToken, "", "", 200)
	nodePath := base + hostProtectionNodesPath
	legacyNodePath := base + legacyHostProtectionNodesPath
	call("GET", nodePath, foreign, "", "", "", 404)
	call("GET", legacyNodePath, foreign, "", "", "", 404)
	call("POST", hostProtectionSnapshotsPath, "", gatewayToken, "{}", "", 401)
	call("POST", hostProtectionSnapshotsPath, "", issued.Token, `{"quote":"private-proof"}`, "", 400)
	observed := time.Now().UTC().Truncate(time.Second)
	snapshot := store.HostProtectionSnapshot{
		NodeRef: strings.Repeat("a", 64), AssetID: received.Event.AssetID, ObservedAt: observed,
		Fleet: store.HostProtectionFleet{Status: "healthy", Trust: "enrolled", LastSeen: observed, Loaded: 1},
		Exposures: []store.HostProtectionExposure{{Advisory: "CVE-2026-1234", Source: "kernel", Severity: "high",
			Exposure: "shielded", Binding: "verified", UpatchID: "demo-shield", AppliedOperation: "add", AppliedSequence: 1}},
	}
	reportJSON, err := json.Marshal(snapshot)
	must(err)
	for _, path := range []string{hostProtectionSnapshotsPath, legacyHostProtectionSnapshotsPath} {
		refused := call("POST", path, "", issued.Token, string(reportJSON), "", 400)
		if strings.Contains(refused.Body.String(), "demo-shield") {
			t.Fatal("unprojected host label echoed")
		}
	}
	exposure := &snapshot.Exposures[0]
	exposure.Advisory, exposure.UpatchID, err = store.ProjectHostReferences(exposure.Advisory, exposure.UpatchID, store.EventCredentialKey(issued.Token), "source")
	must(err)
	reportJSON, err = json.Marshal(snapshot)
	must(err)
	initial := call("POST", hostProtectionSnapshotsPath, "", issued.Token, string(reportJSON), "", 200)
	if bytes.Contains(initial.Body.Bytes(), []byte("nodeRef")) {
		t.Fatal("unnegotiated receipt exposed a node reference")
	}
	boundRequest := httptest.NewRequest(http.MethodPost, hostProtectionSnapshotsPath, bytes.NewReader(reportJSON))
	boundRequest.Header.Set("Content-Type", "application/json")
	boundRequest.Header.Set("Authorization", "Bearer "+issued.Token)
	boundRequest.Header.Set("X-Scarlet-Receipt", "bound-v1")
	boundResponse := httptest.NewRecorder()
	handler.ServeHTTP(boundResponse, boundRequest)
	var bound struct {
		NodeRef     string    `json:"nodeRef"`
		ObservedAt  time.Time `json:"observedAt"`
		FleetStatus string    `json:"fleetStatus"`
		store.EndpointAIReceipt
	}
	must(json.Unmarshal(boundResponse.Body.Bytes(), &bound))
	if boundResponse.Code != 200 || !bound.Replayed || bound.ReceivedAt.IsZero() || bound.NodeRef != snapshot.NodeRef ||
		!bound.ObservedAt.Equal(snapshot.ObservedAt.Truncate(time.Microsecond)) || bound.FleetStatus != snapshot.Fleet.Status {
		t.Fatal("negotiated snapshot receipt did not match the stored snapshot")
	}
	var duplicate store.EndpointAIReceipt
	must(json.Unmarshal(call("POST", legacyHostProtectionSnapshotsPath, "", issued.Token, string(reportJSON), "", 200).Body.Bytes(), &duplicate))
	if !duplicate.Replayed {
		t.Fatal("host protection replay did not preserve the original receipt")
	}
	snapshot.NodeRef = strings.Repeat("b", 64)
	changed, err := json.Marshal(snapshot)
	must(err)
	call("POST", hostProtectionSnapshotsPath, "", issued.Token, string(changed), "", 409)
	report := call("GET", nodePath, viewer, "", "", "", 200)
	legacyReport := call("GET", legacyNodePath, viewer, "", "", "", 200)
	if !bytes.Equal(report.Body.Bytes(), legacyReport.Body.Bytes()) {
		t.Fatal("canonical and legacy node routes returned different snapshots")
	}
	var nodes struct {
		Items []store.HostProtectionNode `json:"items"`
	}
	must(json.Unmarshal(report.Body.Bytes(), &nodes))
	if len(nodes.Items) != 1 || !nodes.Items[0].Fresh || nodes.Items[0].Fleet.Trust != "enrolled" ||
		nodes.Items[0].AssetID != received.Event.AssetID || len(nodes.Items[0].Exposures) != 1 ||
		bytes.Contains(report.Body.Bytes(), []byte("nodeRef")) || bytes.Contains(report.Body.Bytes(), []byte("demo-shield")) || bytes.Contains(report.Body.Bytes(), []byte(issued.Token)) {
		t.Fatal("host protection node lost asset, exposure or freshness, or leaked its private binding")
	}
	routes, err := repo.RuntimePosture(ctx, ws.ID)
	must(err)
	if len(routes) != 1 {
		t.Fatal("missing runtime route")
	}
	proposal := store.ControlActionInput{Kind: "block_api", RuntimeSourceID: gateway.ID, Method: "GET", Route: routes[0].Route, Reason: "Limited approved block", DurationMinutes: 5}
	raw, _ = json.Marshal(proposal)
	var action store.ControlAction
	must(json.Unmarshal(call("POST", base+"/controls", owner, "", string(raw), "https://example.invalid", 201).Body.Bytes(), &action))
	assertControlResult := func(result store.ControlAction) {
		t.Helper()
		data, err := json.Marshal(result)
		must(err)
		for _, original := range []string{proposal.Reason, users[0].Username, users[1].Username, "Gateway app", observations[0].Route, "fixture-private-rollback"} {
			if strings.Contains(string(data), original) {
				t.Fatal("operator response included private control data")
			}
		}
		if result.Spec.Service != routes[0].Service || result.Spec.Route != routes[0].Route || result.Actor != fmt.Sprintf("成员 #%d", users[0].ID) {
			t.Fatal("human control and enrolled target scope do not match")
		}
	}
	assertControlResult(action)

	var controlPage store.OperationsPage[store.ControlAction]
	must(json.Unmarshal(call("GET", base+"/controls?status=proposed", viewer, "", "", "", 200).Body.Bytes(), &controlPage))
	if controlPage.Limit != 50 || len(controlPage.Items) != 1 || controlPage.Items[0].ID != action.ID || controlPage.HasMore {
		t.Fatalf("incorrect pending approvals page: %+v", controlPage)
	}
	assertControlResult(controlPage.Items[0])
	path := fmt.Sprintf("%s/controls/%d", base, action.ID)
	approval := fmt.Sprintf(`{"revision":%d}`, action.Revision)
	call("GET", path, foreign, "", "", "", 404)
	call("POST", path+"/approve", owner, "", approval, "https://example.invalid", 403)
	call("POST", path+"/approve", viewer, "", approval, "https://example.invalid", 403)
	call("POST", path+"/approve", reviewer, "", `{"revision":1,"approvedBy":"forged"}`, "https://example.invalid", 400)
	must(json.Unmarshal(call("POST", path+"/approve", reviewer, "", approval, "https://example.invalid", 200).Body.Bytes(), &action))
	assertControlResult(action)
	if action.ApprovedBy != fmt.Sprintf("成员 #%d", users[1].ID) {
		t.Fatal("approval lost member identity")
	}
	var commands struct {
		Items []store.ControlCommand `json:"items"`
	}
	must(json.Unmarshal(call("GET", runtimeControlsPath, "", gatewayToken, "", "", 200).Body.Bytes(), &commands))
	if len(commands.Items) != 1 || commands.Items[0].ID != action.ID || commands.Items[0].Spec.Route != observations[0].Route {
		t.Fatal("approved gateway command missing")
	}
	receipt := store.ControlReceipt{ActionID: action.ID, Revision: action.Revision, Result: store.ControlResult{Phase: "apply", Success: true, Code: "route_blocked", ObservedAt: commands.Items[0].IssuedAt}}
	badReceipt := receipt
	badReceipt.Result.Code = "free-form SQL or raw request is not a result code"
	badRaw, _ := json.Marshal(badReceipt)
	call("POST", runtimeControlReceiptsPath, "", gatewayToken, string(badRaw), "", 400)
	call("POST", runtimeControlReceiptsPath, "", gatewayToken, `{"raw":"private-execution-output"}`, "", 400)
	raw, _ = json.Marshal(receipt)
	call("POST", runtimeControlReceiptsPath, "", gatewayToken, string(raw), "", 200)
	call("POST", runtimeControlReceiptsPath, "", gatewayToken, string(raw), "", 200)
	originalApply := string(raw)
	receipt.Result.ObservedAt = receipt.Result.ObservedAt.Add(time.Microsecond)
	raw, _ = json.Marshal(receipt)
	call("POST", runtimeControlReceiptsPath, "", gatewayToken, string(raw), "", 409)
	var applied store.ControlAction
	must(json.Unmarshal(call("GET", path, viewer, "", "", "", 200).Body.Bytes(), &applied))
	assertControlResult(applied)
	if applied.Result == nil || applied.Result.Code != "route_blocked" || !applied.Result.Success {
		t.Fatal("source receipt result lost")
	}
	raw, _ = json.Marshal(map[string]any{"revision": applied.Revision, "reason": "fixture-private-rollback"})
	must(json.Unmarshal(call("POST", path+"/rollback", owner, "", string(raw), "https://example.invalid", 200).Body.Bytes(), &action))
	assertControlResult(action)
	var retained bool
	must(pool.QueryRow(ctx, `SELECT EXISTS(SELECT FROM plume.control_actions WHERE id=$1 AND reason=$2) OR EXISTS(SELECT FROM plume.control_action_events WHERE action_id=$1 AND note IN ($2,'fixture-private-rollback'))`, action.ID, proposal.Reason).Scan(&retained))
	if retained {
		t.Fatal("operator or rollback note persisted")
	}

	rollback, _ := json.Marshal(store.ControlReceipt{ActionID: action.ID, Revision: action.Revision, Result: store.ControlResult{Phase: "rollback", Success: true, Code: "route_released", ObservedAt: action.UpdatedAt}})
	call("POST", runtimeControlReceiptsPath, "", gatewayToken, string(rollback), "", 200)
	call("POST", runtimeControlReceiptsPath, "", gatewayToken, originalApply, "", 200)
	var history store.ControlAction
	must(json.Unmarshal(call("GET", path, viewer, "", "", "", 200).Body.Bytes(), &history))
	if history.Status != "rolled_back" || len(history.Receipts) != 2 || history.Receipts[0].Result.Code != "route_blocked" || history.Receipts[1].Result.Code != "route_released" || history.Receipts[0].Digest == history.Receipts[1].Digest {
		t.Fatalf("independent receipt history incomplete: %+v", history.Receipts)
	}
	// Only the customer-side projection may cross the intake boundary.
	// Rejected attempts must not consume the later valid event identity.
	const privateCanary = "fixture-private-marker"
	privateEvent := store.SecurityEventInput{
		EventID: privateCanary + "@example.invalid", Rule: privateCanary + ".custom", Service: privateCanary,
		Method: "GET", Route: "/" + privateCanary + "/{id}", ObservedAt: time.Now().UTC(), Outcome: "observed",
		Category: "custom", Severity: "low", Count: 1, WindowSeconds: 1,
	}
	privateBody, err := json.Marshal(privateEvent)
	must(err)
	if w := call("POST", securityEventsPath, "", issued.Token, string(privateBody), "", 400); strings.Contains(w.Body.String(), privateCanary) {
		t.Fatal("unprojected event label echoed")
	}
	projected, err := store.ProjectExternalEvent(privateEvent, store.EventCredentialKey(issued.Token), "source", time.Now())
	must(err)
	privateBody, err = json.Marshal(projected)
	must(err)
	for _, bad := range []string{
		strings.Replace(string(privateBody), projected.EventID, privateEvent.EventID, 1),
		strings.Replace(string(privateBody), projected.Service, privateEvent.Service, 1),
		strings.Replace(string(privateBody), projected.Rule, privateEvent.Rule, 1),
		strings.Replace(string(privateBody), projected.Route, privateEvent.Route, 1),
		strings.Replace(string(privateBody), `"rule":`, `"RULE":"fixture-private-marker","rule":`, 1),
	} {
		if w := call("POST", securityEventsPath, "", issued.Token, bad, "", 400); strings.Contains(w.Body.String(), privateCanary) {
			t.Fatal("event rejection echoed a private value")
		}
	}
	privateResponse := call("POST", securityEventsPath, "", issued.Token, string(privateBody), "", 200)
	if strings.Contains(privateResponse.Body.String(), privateCanary) {
		t.Fatal("source label in acknowledgement")
	}
	var persisted struct {
		Event    store.OperationsSecurityEvent
		Replayed bool
	}
	must(json.Unmarshal(privateResponse.Body.Bytes(), &persisted))
	var safe bool
	must(pool.QueryRow(ctx, `SELECT to_jsonb(e)::text NOT LIKE $2 AND c.note NOT LIKE $2
		FROM plume.operations_security_events e JOIN plume.checks c ON c.id=e.check_id AND c.workspace_id=e.workspace_id
		WHERE e.id=$1`, persisted.Event.ID, "%"+privateCanary+"%").Scan(&safe))
	if persisted.Replayed || !safe || !strings.HasPrefix(persisted.Event.EventID, "event-ref:") || !strings.HasPrefix(persisted.Event.Rule, "rule-ref:") {
		t.Fatal("unexpected stored event or check metadata")
	}
	must(json.Unmarshal(call("POST", securityEventsPath, "", issued.Token, string(privateBody), "", 200).Body.Bytes(), &received))
	if !received.Replayed || received.Event.ID != persisted.Event.ID {
		t.Fatal("legacy writer retry duplicated a projected result")
	}
	// Seed an event through the pre-projection store contract. It creates the
	// same note and evidence summary as an older installation.
	var derivedSafe bool
	must(pool.QueryRow(ctx, `SELECT a.name NOT LIKE $2 AND a.source NOT LIKE $2 AND e.summary NOT LIKE $2 FROM plume.assets a JOIN plume.check_evidence e ON e.check_id=$3 WHERE a.id=$1 AND e.source_record=$4`, persisted.Event.AssetID, "%"+sourceMarker+"%", persisted.Event.CheckID, fmt.Sprintf("operations-event:%d", persisted.Event.ID)).Scan(&derivedSafe))
	if !derivedSafe {
		t.Fatal("source management label copied to derived asset or evidence")
	}
	// Seed the prior collector-owned asset identity. New events must continue
	// to attach to this asset, and existing rows must remain intact.
	_, err = pool.Exec(ctx, `UPDATE plume.assets SET name='安全信号 · '||$2,source=$2 WHERE id=$1 AND workspace_id=$3 AND source_provider='security-events'`, persisted.Event.AssetID, sourceMarker, ws.ID)
	must(err)
	const oldMarker = "historical-private-rule"
	historical, _, err := repo.ReceiveSecurityEvent(ctx, sessionHash(issued.Token), store.SecurityEventInput{
		DataContext: &datasafety.Context{Kind: "ai", Channel: "ai_prompt", Operation: "upload", Enforcement: "blocked", Capture: "complete", DestinationDomain: oldMarker + ".example", Categories: []string{"email"}},
		EventID:     oldMarker + ".1", Rule: oldMarker, Service: oldMarker, Method: "GET", Route: "/" + oldMarker,
		ObservedAt: time.Now().UTC(), Outcome: "observed", Category: "custom", Severity: "high", Count: 2, WindowSeconds: 15,
	})
	must(err)
	var currentNote string
	must(pool.QueryRow(ctx, `SELECT note FROM plume.checks WHERE id=$1`, historical.CheckID).Scan(&currentNote))
	if strings.Contains(currentNote, oldMarker) {
		t.Fatal("new check note copied a private rule")
	}
	_, err = pool.Exec(ctx, `UPDATE plume.checks SET note='外部安全信号：'||$1||'。该结果为已授权来源的声明，需结合范围和证据复核。' WHERE id=$2`, oldMarker, historical.CheckID)
	must(err)
	if historical.AssetID != persisted.Event.AssetID {
		t.Fatal("upgrade created a duplicate automatic asset")
	}
	_, err = pool.Exec(ctx, `UPDATE plume.check_evidence SET summary=$1 WHERE check_id=$2 AND source_record=$3`, "来源声明 "+sourceMarker+" · 规则 "+oldMarker+" · 类别 custom · 2 次 / 15 秒 · observed。原始日志未上传。", historical.CheckID, fmt.Sprintf("operations-event:%d", historical.ID))
	must(err)
	legacyAsset, err := repo.Asset(ctx, ws.ID, historical.AssetID)
	must(err)
	if strings.Contains(legacyAsset.Name, sourceMarker) || strings.Contains(legacyAsset.Source, sourceMarker) || legacyAsset.SourceProvider != "security-events" {
		t.Fatal("auto asset read exposed the legacy source label")
	}
	workspacePath := "/api/v1/workspaces/" + slug
	checkPath := fmt.Sprintf("%s/checks/%d", workspacePath, historical.CheckID)
	from := time.Now().UTC().Add(-time.Hour).Format(time.RFC3339Nano)
	to := time.Now().UTC().Add(time.Second).Format(time.RFC3339Nano)
	windowPath := workspacePath + "/data-security/events?from=" + from + "&to=" + to
	for _, target := range []string{base + "/events", base + "/events?limit=10", windowPath, workspacePath + "/checks", checkPath, checkPath + "/export", workspacePath + "/reports/compliance/export?format=html"} {
		view := call("GET", target, viewer, "", "", "", 200).Body.String()
		if strings.Contains(view, oldMarker) || strings.Contains(view, sourceMarker) {
			t.Fatalf("historical source field in %s", target)
		}
	}
	var historyUnchanged bool
	must(pool.QueryRow(ctx, `SELECT e.metadata->>'eventId'=$2 AND e.rule=$3 AND c.note LIKE $4 FROM plume.operations_security_events e JOIN plume.checks c ON c.id=e.check_id AND c.workspace_id=e.workspace_id WHERE e.id=$1`, historical.ID, oldMarker+".1", oldMarker, "%"+oldMarker+"%").Scan(&historyUnchanged))
	if !historyUnchanged {
		t.Fatal("historical event was rewritten by read")
	}
	snapshot.NodeRef = strings.Repeat("a", 64)
	snapshot.ObservedAt = snapshot.ObservedAt.Add(time.Microsecond)
	snapshot.Exposures[0].Advisory, snapshot.Exposures[0].UpatchID = oldMarker, oldMarker
	_, err = repo.ReceiveHostProtectionSnapshot(ctx, sessionHash(issued.Token), snapshot)
	must(err)
	var hostView struct{ Items []store.HostProtectionNode }
	hostRead := call("GET", nodePath, viewer, "", "", "", 200)
	must(json.Unmarshal(hostRead.Body.Bytes(), &hostView))
	if strings.Contains(hostRead.Body.String(), oldMarker) || strings.Contains(hostRead.Body.String(), sourceMarker) || len(hostView.Items) != 1 || len(hostView.Items[0].Exposures) != 1 || hostView.Items[0].Exposures[0].AppliedSequence != 1 {
		t.Fatal("legacy host finding lost its result or exposed the original label")
	}
	manual, err := repo.CreateAsset(ctx, ws.ID, "Manual example", "internal", "audit")
	must(err)
	manual, err = repo.Asset(ctx, ws.ID, manual.ID)
	must(err)
	if manual.Name != "Manual example" || manual.SourceProvider != "" {
		t.Fatal("manual asset display changed")
	}
	call("DELETE", fmt.Sprintf("%s/sources/%d", base, issued.Source.ID), owner, "", "", "https://example.invalid", 204)
	call("POST", securityEventsPath, "", issued.Token, string(raw), "", 401)
	call("POST", hostProtectionSnapshotsPath, "", issued.Token, string(reportJSON), "", 401)
	call("POST", legacyHostProtectionSnapshotsPath, "", issued.Token, string(reportJSON), "", 401)
	must(json.Unmarshal(call("GET", nodePath, viewer, "", "", "", 200).Body.Bytes(), &nodes))
	if len(nodes.Items) != 1 || nodes.Items[0].Fresh || nodes.Items[0].SourceRevokedAt == nil {
		t.Fatal("revoked host protection source should show historical, non-fresh evidence")
	}
	call("GET", base+"/overview", viewer, "", "", "", 200)
	call("GET", base+"/events", viewer, "", "", "", 200)
}

func TestOperationsExternalConcurrencyLimitBeforePayload(t *testing.T) {
	traffic, e := NewTraffic(nil, `{"ingest":1}`, "")
	if e != nil {
		t.Fatal(e)
	}
	s := &server{traffic: traffic}
	s.traffic.gates[ingestLane].slots <- struct{}{}
	called := false
	handler := s.operationsExternal("security_events", func(http.ResponseWriter, *http.Request, string) { called = true })
	r := httptest.NewRequest(http.MethodPost, securityEventsPath, strings.NewReader(strings.Repeat("x", operationsBodyLimit+1)))
	r.Header.Set("Authorization", "Bearer "+runtimeTokenPrefix+strings.Repeat("A", 43))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if called || w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatal("receiver did not bound unauthenticated parsing pressure")
	}
}
