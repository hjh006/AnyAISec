package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestSecurityOverviewBucketsDecisionAttemptsAndSecurityEventReceipts(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	foreign := newIdentityHTTPFixture(t)
	ctx := t.Context()
	base := "/api/v1/workspaces/" + f.ws.Slug + "/security-overview"
	zone := time.FixedZone("UTC+08:00", 8*60*60)
	now := time.Now().In(zone)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, zone)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	overview := func(query string) store.SecurityOverview {
		t.Helper()
		r := identityHTTPRequest(t, f.handler, http.MethodGet, base+query, "", f.viewerCookie, "", 200)
		var result store.SecurityOverview
		must(json.Unmarshal(r.Body.Bytes(), &result))
		if r.Header().Get("Cache-Control") != "no-store" || strings.Contains(r.Body.String(), "fixture-request") {
			t.Fatal("overview exposes workspace details or is cacheable")
		}
		return result
	}
	if empty := overview(""); empty.Counts != (store.SecurityOverviewCounts{}) ||
		empty.AICoverage != (store.AIPublishedCoverage{WindowDays: 7}) || len(empty.Trend) != 7 {
		t.Fatalf("empty workspace overview = %+v", empty)
	}
	identityHTTPRequest(t, f.handler, http.MethodGet, base, "", nil, "", 401)
	identityHTTPRequest(t, f.handler, http.MethodGet, base, "", foreign.cookie, "", 404)
	for _, query := range []string{"?days=", "?days=8", "?days=7&days=30", "?days=30&bad=%GG"} {
		identityHTTPRequest(t, f.handler, http.MethodGet, base+query, "", f.cookie, "", 400)
	}

	digest := strings.Repeat("a", 64)
	// A catalog can have empty fields serialized as JSON null.
	_, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_security_configurations
		(workspace_id,revision,configuration,updated_by,published_revision,published_digest)
		VALUES($1,1,'{"applications":[{"id":"app"}],"models":null,"tools":[{}],"documents":[{},{}]}',$2,1,$3)`,
		f.ws.ID, f.owner.ID, digest)
	must(err)
	source := func(tenant identityHTTPFixture, token string, revoked *time.Time) int64 {
		t.Helper()
		var id int64
		must(f.pool.QueryRow(ctx, `INSERT INTO plume.ai_security_runtime_sources
			(workspace_id,created_by,name,application_id,catalog_digest,token_hash,revoked_at)
			VALUES($1,$2,'Fixture','app',$3,$4,$5) RETURNING id`, tenant.ws.ID, tenant.owner.ID, digest, token, revoked).Scan(&id))
		return id
	}
	currentSource := source(f, strings.Repeat("b", 64), nil)
	revokedSource := source(f, strings.Repeat("c", 64), &now)
	foreignSource := source(foreign, strings.Repeat("d", 64), nil)
	receipt := func(sourceID int64, eventID, requestID, attemptID, stage, outcome string, receivedAt time.Time) {
		t.Helper()
		record := fmt.Sprintf(`{"requestId":%q,"attemptId":%q,"stage":%q,"decision":{"outcome":%q,"catalogDigest":%q,"requestDigest":%q}}`,
			requestID, attemptID, stage, outcome, digest, digest)
		_, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_security_runtime_events
			(source_id,event_id,payload_digest,record,received_at) VALUES($1,$2,$3,$4,$5)`,
			sourceID, eventID, digest, record, receivedAt)
		must(err)
	}
	yesterday := today.Add(-24 * time.Hour)
	receipt(currentSource, "a1", "fixture-request", "one", "decision", "allow", yesterday)
	receipt(currentSource, "a1-copy", "fixture-request", "one", "decision", "allow", yesterday.Add(time.Hour))
	receipt(currentSource, "a1-prepare", "fixture-request", "one", "prepared", "allow", yesterday.Add(time.Hour))
	receipt(currentSource, "a1-complete", "fixture-request", "one", "completed", "deny", yesterday.Add(2*time.Hour))
	receipt(currentSource, "a2", "fixture-request", "two", "decision", "deny", today.Add(-time.Microsecond))
	receipt(currentSource, "a3", "fixture-request", "three", "decision", "allow", today)
	receipt(currentSource, "mixed-a", "conflict", "", "decision", "allow", today)
	receipt(currentSource, "mixed-b", "conflict", "", "decision", "deny", today)
	receipt(currentSource, "approval", "approval", "", "decision", "approval_required", today)
	receipt(revokedSource, "revoked", "historical", "", "decision", "deny", today)
	receipt(currentSource, "out-of-7", "older-than-7", "", "decision", "deny", today.AddDate(0, 0, -7))
	receipt(currentSource, "out-of-30", "older-than-30", "", "decision", "deny", today.AddDate(0, 0, -30))
	receipt(foreignSource, "foreign", "foreign", "", "decision", "deny", today)

	asset, err := f.repo.CreateAsset(ctx, f.ws.ID, "Fixture Asset", "Fixture System", "Security")
	must(err)
	check, err := f.repo.CreateCheck(ctx, f.ws.ID, f.owner.ID, store.CheckInput{
		AssetID: asset.ID, RequirementCode: "G03", OwnerTeam: "Security", Note: "Fixture check",
	})
	must(err)
	opSource, err := f.repo.CreateOperationsSource(ctx, f.ws.ID, f.owner.ID, store.OperationsSourceInput{
		Name: "Fixture event source", Kind: "security_events", OwnerTeam: "Security",
	}, sessionHash(f.ws.Slug))
	must(err)
	event := func(id string, receivedAt time.Time) {
		t.Helper()
		_, err := f.pool.Exec(ctx, `INSERT INTO plume.operations_security_events
			(workspace_id,source_id,event_id,digest,observed_at,category,rule,scope_key,severity,asset_id,check_id,metadata,created_at)
			VALUES($1,$2,$3,$4,$5,'runtime','fixture-rule','fixture','low',$6,$7,'{}',$8)`,
			f.ws.ID, opSource.ID, id, digest, today.AddDate(0, 0, -31), asset.ID, check.ID, receivedAt)
		must(err)
	}
	event("recent", today.Add(-time.Microsecond))
	event("older", today.AddDate(0, 0, -7))
	_, err = f.pool.Exec(ctx, `INSERT INTO plume.ai_endpoint_inventory
		(workspace_id,source_id,device_ref,observed_at,report_digest,report,result_protocol)
		VALUES($1,$2,$3,$4,$5,'{}',1),($1,$2,$3,$4,$5,'{}',0),($1,$2,$6,$7,$5,'{}',0)`,
		f.ws.ID, opSource.ID, strings.Repeat("e", 64), today, digest, strings.Repeat("f", 64), today.AddDate(0, 0, -31))
	must(err)
	retiredEndpoint, err := f.repo.CreateOperationsSource(ctx, f.ws.ID, f.owner.ID, store.OperationsSourceInput{
		Name: "Fixture retired endpoint", Kind: "security_events", OwnerTeam: "Security",
	}, sessionHash(f.ws.Slug+"-retired-source"))
	must(err)
	_, err = f.pool.Exec(ctx, `INSERT INTO plume.ai_endpoint_inventory
		(workspace_id,source_id,device_ref,observed_at,report_digest,report)
		VALUES($1,$2,$3,$4,$5,'{}')`, f.ws.ID, retiredEndpoint.ID, strings.Repeat("a", 64), today, digest)
	must(err)
	must(f.repo.RevokeOperationsSource(ctx, f.ws.ID, f.owner.ID, retiredEndpoint.ID))

	short := overview("?days=7")
	wanted := store.SecurityOverviewPeriodCounts{Allowed: 2, Denied: 2, OtherDecisions: 2, Events: 1}
	if short.WindowDays != 7 || short.Timezone != "UTC+08:00" || len(short.Trend) != 7 ||
		short.Counts.SecurityOverviewPeriodCounts != wanted || short.Trend[6].Day != today.Format(time.DateOnly) ||
		short.Trend[5].SecurityOverviewPeriodCounts != (store.SecurityOverviewPeriodCounts{Allowed: 1, Denied: 1, Events: 1}) ||
		short.Trend[6].SecurityOverviewPeriodCounts != (store.SecurityOverviewPeriodCounts{Allowed: 1, Denied: 1, OtherDecisions: 2}) {
		t.Fatalf("unexpected short dashboard trend %v, counts %+v", short.Trend, short.Counts)
	}
	if short.Counts.PendingClassification != 1 || short.Counts.Checks != 1 || short.Counts.VerifiedChecks != 0 ||
		short.Counts.AIApplications != 1 || short.Counts.AIModels != 0 || short.Counts.AITools != 1 || short.Counts.AIDocuments != 2 ||
		short.Counts.PublishedRevision != 1 || short.Counts.ActiveRuntimeSources != 1 || short.Counts.EndpointReports != 2 ||
		short.Counts.FreshEndpointReports != 1 {
		t.Fatalf("unexpected current coverage %+v", short.Counts)
	}

	long := overview("?days=30")
	wanted.Denied++
	wanted.Events++
	if long.WindowDays != 30 || len(long.Trend) != 30 || long.Counts.SecurityOverviewPeriodCounts != wanted ||
		long.Trend[0].Day != today.AddDate(0, 0, -29).Format(time.DateOnly) {
		t.Fatalf("unexpected 30-day dashboard trend %v, counts %+v", long.Trend, long.Counts)
	}
}

func TestSecurityOverviewCountsGatewayTerminalResultsOnce(t *testing.T) {
	f := newIdentityHTTPFixture(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	cfg := gatewayHTTPConfig()
	_, err := f.repo.SaveGatewayConfig(ctx, f.ws.ID, f.owner.ID, 0, cfg)
	must(err)
	_, client, err := f.repo.CreateGatewayCredential(ctx, f.ws.ID, f.owner.ID, "app", "Fixture credential")
	must(err)
	control := strings.Repeat("overview-control", 3)
	t.Setenv("SCARLET_GATEWAY_CONTROL_TOKENS", gatewayHTTPJSON(t, map[string]string{f.ws.Slug: control}))
	sourceHash := sessionHash("overview-source-" + f.ws.Slug)
	_, err = f.pool.Exec(ctx, `INSERT INTO plume.ai_security_runtime_sources(workspace_id,created_by,name,application_id,catalog_digest,token_hash) VALUES($1,$2,'Fixture','app',$3,$4)`, f.ws.ID, f.owner.ID, cfg.CatalogDigest, sourceHash)
	must(err)
	base := "/api/v1/workspaces/" + f.ws.Slug
	check := func(allowed, denied, other int64) store.SecurityOverview {
		t.Helper()
		w := identityHTTPRequest(t, f.handler, "GET", base+"/security-overview?days=7", "", f.viewerCookie, "", 200)
		var overview store.SecurityOverview
		must(json.Unmarshal(w.Body.Bytes(), &overview))
		c := overview.Counts
		if c.Allowed != allowed || c.Denied != denied || c.OtherDecisions != other || c.Events != 0 || c.ActiveRuntimeSources != 0 {
			t.Fatalf("security counts %+v; want %d/%d/%d and no source bound to a published catalog", c, allowed, denied, other)
		}
		return overview
	}
	id := func(n int) string { return fmt.Sprintf("%032x", n) }
	result := func(event, attempt int, stage, decision, execution string) aisecurity.ResultEnvelope {
		return aisecurity.ResultEnvelope{Version: 1, Result: aisecurity.Result{EventID: id(event), AttemptID: id(attempt), ObservedAt: time.Now().UTC(), Kind: "model", Stage: stage, Decision: decision, Code: "policy_evaluated", Execution: aisecurity.Execution{Attempted: execution != "not_attempted", Outcome: execution}}}
	}
	fromSource := func(r aisecurity.ResultEnvelope) {
		t.Helper()
		r.Binding, r.ReservationID = "", ""
		_, err := f.repo.ReceiveSourceResult(ctx, sourceHash, r)
		must(err)
	}
	send := func(r aisecurity.ResultEnvelope) {
		t.Helper()
		postGatewayResultFixture(t, f, control, gatewayHTTPJSON(t, r), 200)
	}
	reserve := func(request int) (string, string) {
		t.Helper()
		binding := fmt.Sprintf("%064x", request)
		a, err := f.repo.AuthorizeGateway(ctx, store.GatewayAuthorizeInput{WorkspaceSlug: f.ws.Slug, TokenHash: sessionHash(client), ApplicationID: "app", PrincipalID: "principal", Kind: "model", RequestID: id(request), ModelID: "model", RequestDigest: binding, CatalogDigest: cfg.CatalogDigest, InputBytes: 2, MaxOutputTokens: 8})
		must(err)
		return a.ReservationID, binding
	}
	scan := aisecurity.ResultEnvelope{Version: 1, Result: aisecurity.Result{EventID: id(7), ObservedAt: time.Now().UTC(), Stage: "completed", Kind: "openapi_scan", Decision: "allow", Code: "processed", Execution: aisecurity.Execution{Attempted: true, Outcome: "succeeded"}}}
	fromSource(scan)
	send(scan)
	check(0, 0, 0)

	deny := result(10, 11, "decision", "deny", "not_attempted")
	fromSource(deny)
	check(0, 1, 0)
	send(deny)
	send(deny)
	check(0, 1, 0)
	// A second channel may have the same event but lack the optional attempt ID.
	_, err = f.pool.Exec(ctx, `UPDATE plume.ai_security_runtime_events SET record=record-'attemptId' WHERE source_id=(SELECT id FROM plume.ai_security_runtime_sources WHERE token_hash=$1) AND event_id=$2`, sourceHash, deny.Result.EventID)
	must(err)
	check(0, 1, 0)
	sameAttempt := result(12, 11, "decision", "deny", "not_attempted")
	fromSource(sameAttempt)
	check(0, 1, 0)

	unknown := result(20, 21, "completed", "deny", "unknown")
	unknown.ReservationID, unknown.Binding = reserve(25)
	send(unknown)
	yesterday := time.Now().UTC().Add(-24 * time.Hour)
	_, err = f.pool.Exec(ctx, `UPDATE plume.structured_results SET received_at=$1 WHERE workspace_id=$2 AND source_id IS NULL AND event_id=$3`, yesterday, f.ws.ID, unknown.Result.EventID)
	must(err)
	check(0, 1, 1)
	success := result(22, 21, "completed", "allow", "succeeded")
	success.ReservationID, success.Binding = unknown.ReservationID, unknown.Binding
	send(success)
	send(success)
	fromSource(result(24, 21, "decision", "allow", "not_attempted"))
	v := check(1, 1, 0)
	if v.Trend[len(v.Trend)-1].Allowed != 1 || v.Trend[len(v.Trend)-2].OtherDecisions != 0 {
		t.Fatal("correction counted on two days")
	}
	blocked := result(30, 31, "completed", "deny", "blocked_output")
	blocked.ReservationID, blocked.Binding = reserve(35)
	send(blocked)
	check(1, 2, 0)
	fromSource(result(40, 41, "decision", "allow", "not_attempted"))
	check(2, 2, 0)
	// The operations dashboard and independent source coverage keep their own scope.
	w := identityHTTPRequest(t, f.handler, "GET", base+"/operations/overview", "", f.viewerCookie, "", 200)
	var op store.OperationsOverview
	must(json.Unmarshal(w.Body.Bytes(), &op))
	if op.Counts.Events != 0 {
		t.Fatal("AI result incorrectly counted as an operations incident")
	}
}
