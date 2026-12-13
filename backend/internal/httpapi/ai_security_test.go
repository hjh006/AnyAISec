package httpapi

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiendpointdiscovery"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestAISecurityHTTPRolesGateExportAndNoRawBody(t *testing.T) {
	dsn := os.Getenv("PLUME_STORE_TEST_DSN")
	if dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	ctx := t.Context()
	pool, e := pgxpool.New(ctx, dsn)
	if e != nil {
		t.Fatal("test database unavailable")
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
	slug := fmt.Sprintf("ai-http-%d", time.Now().UnixNano())
	must(repo.Bootstrap(ctx, slug, "unused", slug, "AI HTTP"))
	must(repo.ProvisionReviewer(ctx, slug, slug+"-reviewer", "unused"))
	owner, e := repo.FindUser(ctx, slug)
	must(e)
	reviewer, e := repo.FindUser(ctx, slug+"-reviewer")
	must(e)
	ws, e := repo.Membership(ctx, owner.ID, slug)
	must(e)
	var viewer int64
	must(pool.QueryRow(ctx, `INSERT INTO plume.users(username,password_hash) VALUES($1,'unused') RETURNING id`, slug+"-viewer").Scan(&viewer))
	_, e = pool.Exec(ctx, `INSERT INTO plume.memberships(workspace_id,user_id,role) VALUES($1,$2,'viewer')`, ws.ID, viewer)
	must(e)
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = pool.Exec(c, `DELETE FROM plume.workspaces WHERE id=$1`, ws.ID)
		_, _ = pool.Exec(c, `DELETE FROM plume.users WHERE id=ANY($1)`, []int64{owner.ID, reviewer.ID, viewer})
	})
	session := func(id int64) string {
		token, e := sessionToken()
		must(e)
		must(repo.CreateSession(ctx, id, sessionHash(token), time.Now().Add(time.Hour)))
		return token
	}
	ownerCookie, reviewCookie, viewerCookie := session(owner.ID), session(reviewer.ID), session(viewer)
	handler := New(repo, "https://console.invalid", true)
	base := "/api/v1/workspaces/" + slug + "/ai-security"
	call := func(method, path string, body any, cookie, origin string, status int) *httptest.ResponseRecorder {
		t.Helper()
		raw, e := json.Marshal(body)
		must(e)
		r := httptest.NewRequest(method, path, bytes.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: "__Host-scarlet-session", Value: cookie})
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s status %d want%d: %.250s", method, path, w.Code, status, w.Body.String())
		}
		return w
	}
	origin := "https://console.invalid"
	call("GET", base, nil, viewerCookie, origin, 200)
	call("GET", base+"/runtime-config", nil, ownerCookie, origin, 409)
	call("POST", base+"/evaluations", struct{}{}, viewerCookie, origin, 403)
	cfg := aisecurity.DefaultConfig()
	cfg.Policy.MaxRequestAgeSeconds = 5
	cfg.Applications = []aisecurity.Application{{ID: "application", Enabled: true, PrincipalIDs: []string{"principal"}, DocumentIDs: []string{"document"}}}
	cfg.Principals = []aisecurity.Principal{{ID: "principal", Enabled: true, ApplicationIDs: []string{"application"}}}
	cfg.Documents = []aisecurity.Document{{ID: "document", Version: "v1", ACLVersion: "acl-v1", KnowledgeBaseID: "kb", Enabled: true, AllowedPrincipalIDs: []string{"principal"}}}
	pub, key, e := ed25519.GenerateKey(nil)
	must(e)
	statement := aisecurity.ArtifactStatement{Kind: "skill", AssetID: "agents:skill-" + strings.Repeat("a", 32), PublisherID: "test-publisher",
		Version: "v1", SourceRef: "private-registry/skills", Digest: strings.Repeat("a", 64),
		SkillPackage: &aisecurity.SignedSkillPackage{ArchiveSHA256: strings.Repeat("7", 64), ManifestSHA256: strings.Repeat("8", 64), ExpiresAt: time.Now().UTC().Truncate(time.Second).Add(time.Hour)}}
	statement.Signature = hex.EncodeToString(ed25519.Sign(key, aisecurity.ArtifactSignatureMessage(statement)))
	cfg.Policy.ArtifactProvenance = &aisecurity.ArtifactProvenancePolicy{
		Publishers:        []aisecurity.ArtifactPublisher{{ID: statement.PublisherID, PublicKey: hex.EncodeToString(pub)}},
		Statements:        []aisecurity.ArtifactStatement{statement},
		SkillApplications: map[string][]string{statement.AssetID: {"application"}},
	}
	input := map[string]any{"expectedRevision": 0, "configuration": cfg}
	call("PUT", base+"/configuration", input, ownerCookie, "", 403)
	call("PUT", base+"/configuration", input, reviewCookie, origin, 403)
	_, e = pool.Exec(ctx, `UPDATE plume.memberships SET role='operator' WHERE workspace_id=$1 AND user_id=$2`, ws.ID, viewer)
	must(e)
	call("PUT", base+"/configuration", input, viewerCookie, origin, 403)
	_, e = pool.Exec(ctx, `UPDATE plume.memberships SET role='viewer' WHERE workspace_id=$1 AND user_id=$2`, ws.ID, viewer)
	must(e)
	call("PUT", base+"/configuration", input, ownerCookie, origin, 200)
	var artifacts store.AIArtifactInventory
	must(json.Unmarshal(call("GET", base+"/artifacts", nil, viewerCookie, origin, 200).Body.Bytes(), &artifacts))
	if len(artifacts.Draft) != 1 || artifacts.Draft[0].Signature != "verified" || len(artifacts.Published) != 0 {
		t.Fatalf("unexpected draft artifact evidence %+v", artifacts)
	}
	call("PUT", base+"/configuration", input, ownerCookie, origin, 409)
	var batch store.AISecurityEvaluation
	must(json.Unmarshal(call("POST", base+"/evaluations", struct{}{}, ownerCookie, origin, 201).Body.Bytes(), &batch))
	if batch.Status != "passed" {
		t.Fatalf("short TTL live config gate failed %+v", batch.Cases)
	}
	call("POST", base+"/publish", map[string]any{"expectedRevision": 1, "evaluationId": batch.ID, "note": "Legacy must not publish"}, reviewCookie, origin, 422)
	p := store.BaselineAISecurityRegressionPack()
	call("GET", base+"/regression-packs/baseline", nil, viewerCookie, origin, 200)
	call("POST", base+"/regression-packs/validate", map[string]any{"pack": p}, viewerCookie, origin, 403)
	call("POST", base+"/regression-packs/validate", map[string]any{"pack": p}, ownerCookie, origin, 200)
	call("POST", base+"/regression-packs", map[string]any{"expectedLatestVersion": "", "pack": p}, reviewCookie, origin, 403)
	var pack store.AISecurityRegressionPackSummary
	must(json.Unmarshal(call("POST", base+"/regression-packs", map[string]any{"expectedLatestVersion": "", "pack": p}, ownerCookie, origin, 201).Body.Bytes(), &pack))
	call("GET", base+"/regression-packs/"+fmt.Sprint(pack.ID), nil, viewerCookie, origin, 200)
	must(json.Unmarshal(call("POST", base+"/evaluations", map[string]any{"packId": pack.ID}, ownerCookie, origin, 201).Body.Bytes(), &batch))
	if !batch.GateEligible {
		t.Fatalf("versioned gate failed: %+v", batch)
	}
	publish := map[string]any{"expectedRevision": 1, "evaluationId": batch.ID, "note": "Independent HTTP review"}
	call("POST", base+"/publish", publish, ownerCookie, origin, 403)
	call("POST", base+"/publish", publish, reviewCookie, origin, 200)
	collection := call("GET", base+"/evaluations/export?limit=10", nil, viewerCookie, origin, 200)
	if !strings.Contains(collection.Body.String(), `"note":"independent_review"`) || strings.Contains(collection.Body.String(), "Independent HTTP review") {
		t.Fatal("export omitted the independent review or exposed the reviewer's note")
	}

	must(json.Unmarshal(call("GET", base+"/artifacts", nil, viewerCookie, origin, 200).Body.Bytes(), &artifacts))
	if len(artifacts.Published) != 1 || artifacts.Published[0].CatalogMatch != "endpoint_observation_required" ||
		len(artifacts.Published[0].ApplicationIDs) != 1 || artifacts.Published[0].ApplicationIDs[0] != "application" {
		t.Fatalf("unexpected published artifact evidence %+v", artifacts)
	}
	sourceDigest := sessionHash("artifact-observation-fixture")
	endpointSource, e := repo.CreateOperationsSource(ctx, ws.ID, owner.ID, store.OperationsSourceInput{Name: "Verified skill fixture", Kind: "security_events", OwnerTeam: "QA"}, sourceDigest)
	must(e)
	report := aiendpointdiscovery.Report{DeviceRef: strings.Repeat("b", 64), OS: "darwin", ObservedAt: time.Now().UTC(),
		ProcessScan: "unavailable", SkillScans: []aiendpointdiscovery.SkillScan{{Runtime: "agents", Status: "complete"}},
		Skills: []aiendpointdiscovery.Skill{{Runtime: "agents", Name: strings.TrimPrefix(statement.AssetID, "agents:"), MarkerDigest: statement.Digest}}}
	_, e = repo.ReceiveEndpointAIDiscovery(ctx, sourceDigest, report)
	must(e)
	report.DeviceRef = strings.Repeat("c", 64)
	report.Skills[0].Name = "skill-" + strings.Repeat("c", 32)
	report.Skills[0].MarkerDigest = strings.Repeat("d", 64)
	_, e = repo.ReceiveEndpointAIDiscovery(ctx, sourceDigest, report)
	must(e)
	must(json.Unmarshal(call("GET", base+"/artifacts", nil, viewerCookie, origin, 200).Body.Bytes(), &artifacts))
	if artifacts.Published[0].MarkerComparison != "unverified" || artifacts.Draft[0].MarkerComparison != "unverified" || artifacts.Published[0].MarkerMatches != 0 || artifacts.Published[0].MarkerMismatches != 0 {
		t.Fatalf("unexpected marker observation counts %+v", artifacts.Published[0])
	}
	// Only a separately enrolled, device-scoped expected marker can supply
	// comparison evidence, including when an alias resembles a catalog name.
	var published aisecurity.Config
	must(json.Unmarshal(call("GET", base+"/runtime-config", nil, viewerCookie, origin, 200).Body.Bytes(), &published))
	statementRef, ok := aisecurity.SkillBaselineStatementRef(published, statement.AssetID, time.Now())
	if !ok {
		t.Fatal("expected a usable signed statement")
	}
	skill := report.Skills[0]
	baseline := aiendpointdiscovery.SkillBaseline{DeviceRef: report.DeviceRef, Runtime: skill.Runtime, SkillRef: skill.Name,
		ExpectedMarkerRef: skill.MarkerDigest, CatalogDigest: aisecurity.ConfigDigest(published), StatementRef: statementRef}
	baselinePath := fmt.Sprintf("%s/endpoint-inventory/baselines/%d/%s/%s/%s", base, endpointSource.ID, baseline.DeviceRef, baseline.Runtime, baseline.SkillRef)
	enroll := map[string]any{"baseline": baseline, "expectedRevision": 0}
	identityHTTPRequest(t, handler, http.MethodGet, baselinePath, "", nil, "artifact-observation-fixture", http.StatusUnauthorized)
	identityHTTPRequest(t, handler, http.MethodGet, baselinePath, "", &http.Cookie{Name: "__Host-scarlet-session", Value: ownerCookie}, "artifact-observation-fixture", http.StatusForbidden)
	call("PUT", baselinePath, enroll, ownerCookie, "", 403)
	call("PUT", baselinePath, enroll, reviewCookie, origin, 403)
	call("PUT", baselinePath, map[string]any{"baseline": baseline}, ownerCookie, origin, 400)
	call("PUT", baselinePath, map[string]any{"baseline": baseline, "expectedRevision": 0, "sourcePath": "synthetic-private"}, ownerCookie, origin, 400)
	call("PUT", baselinePath+"1", enroll, ownerCookie, origin, 400)
	call("PUT", baselinePath, enroll, ownerCookie, origin, 200)
	call("PUT", baselinePath, enroll, ownerCookie, origin, 409)
	get := call("GET", baselinePath, nil, ownerCookie, origin, 200)
	if get.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("owner baseline can be cached")
	}
	assertCounters := func(matches, mismatches int, status string) {
		t.Helper()
		var view store.AIArtifactInventory
		must(json.Unmarshal(call("GET", base+"/artifacts", nil, viewerCookie, origin, 200).Body.Bytes(), &view))
		if len(view.Published) != 1 || view.Published[0].MarkerMatches != matches || view.Published[0].MarkerMismatches != mismatches || view.Published[0].MarkerComparison != status {
			t.Fatal("wrong source-reported artifact comparison")
		}
	}
	assertCounters(1, 0, "source_reported_marker")
	report.ObservedAt = report.ObservedAt.Add(time.Second)
	report.Skills[0].MarkerDigest = strings.Repeat("e", 64)
	_, e = repo.ReceiveEndpointAIDiscovery(ctx, sourceDigest, report)
	must(e)
	assertCounters(0, 1, "source_reported_marker")
	call("DELETE", baselinePath, map[string]any{"expectedRevision": 1}, ownerCookie, origin, 200)
	assertCounters(0, 0, "unverified")
	now := time.Now().UTC()
	request := aisecurity.Request{RequestID: "http-raw-body-check-001", Kind: "rag", ApplicationID: "application", PrincipalID: "principal", DocumentIDs: []string{"document"}, Input: "raw-body-secret-must-not-return", IssuedAt: now, ExpiresAt: now.Add(4 * time.Second)}
	rejected := call("POST", base+"/evaluate", request, ownerCookie, origin, 400)
	if strings.Contains(rejected.Body.String(), request.Input) {
		t.Fatal("rejection echoed input")
	}
	call("POST", base+"/evaluate", map[string]string{"fixtureId": "catalog-baseline"}, ownerCookie, origin, 201)
	export := call("GET", base+"/export", nil, viewerCookie, origin, 200)
	if strings.Contains(export.Body.String(), request.Input) || strings.Contains(export.Body.String(), "Independent HTTP review") || !strings.Contains(export.Body.String(), "independent_review") {
		t.Fatal("export exposed text or lost independent publication evidence")
	}
	var obj map[string]any
	raw, _ := json.Marshal(request)
	must(json.Unmarshal(raw, &obj))
	obj["trustedAcl"] = []string{"all"}
	call("POST", base+"/evaluate", obj, ownerCookie, origin, 400)
	call("GET", "/api/v1/workspaces/not-a-workspace/ai-security", nil, ownerCookie, origin, 404)
}
