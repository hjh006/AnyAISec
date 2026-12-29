package httpapi

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestVerificationReportAndRiskGraphHTTP(t *testing.T) {
	f, other := newIdentityHTTPFixture(t), newIdentityHTTPFixture(t)
	base := "/api/v1/workspaces/" + f.ws.Slug + "/ai-security"
	graph := base + "/risk-graph"
	identityHTTPRequest(t, f.handler, "GET", graph, "", nil, "", 401)
	identityHTTPRequest(t, f.handler, "GET", graph, "", other.cookie, "", 404)
	for _, query := range []string{"?hours=0", "?node=app", "?hours=24&hours=24", "?hours=024", "?hours="} {
		identityHTTPRequest(t, f.handler, "GET", graph+query, "", f.cookie, "", 400)
	}
	for query, hours := range map[string]int{"": 168, "?hours=168": 168, "?hours=24": 24} {
		w := identityHTTPRequest(t, f.handler, "GET", graph+query, "", f.viewerCookie, "", 200)
		var g store.AIRiskGraph
		if err := json.Unmarshal(w.Body.Bytes(), &g); err != nil || g.Hours != hours || g.CatalogSource != "none" || g.Edges == nil || g.Nodes == nil || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("graph", g, err)
		}
	}
	verify := base + "/continuous-verification"
	w := identityHTTPRequest(t, f.handler, "POST", verify+"/run", "{}", f.cookie, "", 200)
	var result store.ContinuousVerificationState
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || len(result.Runs) != 1 || !result.Runs[0].HasReport {
		t.Fatal("manual", result, err)
	}
	id := result.Runs[0].ID
	path := fmt.Sprintf("%s/%d/report", verify, id)
	for _, suffix := range []string{"", "/export", "/exports", "/graph", "/graph/export"} {
		identityHTTPRequest(t, f.handler, "GET", path+suffix, "", nil, "", 401)
		identityHTTPRequest(t, f.handler, "GET", path+suffix, "", other.cookie, "", 404)
		identityHTTPRequest(t, other.handler, "GET", strings.Replace(path, f.ws.Slug, other.ws.Slug, 1)+suffix, "", other.cookie, "", 404)
		identityHTTPRequest(t, f.handler, "GET", path+suffix+"?slug=x", "", f.cookie, "", 400)
		identityHTTPRequest(t, f.handler, "GET", verify+"/01/report"+suffix, "", f.cookie, "", 400)
	}
	w = identityHTTPRequest(t, f.handler, "GET", path, "", f.viewerCookie, "", 200)
	var r store.VerificationReport
	if err := json.Unmarshal(w.Body.Bytes(), &r); err != nil || r.RunID != id || len(r.Agents) != 5 || len(r.Digest) != 64 || r.Priority != "insufficient" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(r, err)
	}
	w = identityHTTPRequest(t, f.handler, "GET", path+"/export", "", f.viewerCookie, "", 200)
	if w.Header().Get("Content-Type") != "text/markdown; charset=utf-8" || w.Header().Get("Content-Disposition") != fmt.Sprintf(`attachment; filename="anyaisec-verification-%d.md"`, id) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Header())
	}
	for _, want := range []string{"AI 安全验证报告", "行为分析", "交叉复核", "证据不足", "固定上下文", "误报", "漏报", "复核记录集合摘要", "context-observe-v3", r.Digest} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatal("incomplete export", want)
		}
	}
	fileDigest := fmt.Sprintf("%x", sha256.Sum256(w.Body.Bytes()))
	if fileDigest != w.Header().Get("X-File-SHA256") || w.Header().Get("X-Export-ID") == "" || fileDigest == r.Digest || r.GraphDigest == "" {
		t.Fatal("file identity", w.Header())
	}
	get := func(s string) []byte {
		return identityHTTPRequest(t, f.handler, "GET", path+s, "", f.viewerCookie, "", 200).Body.Bytes()
	}
	var review store.VerificationGraphReview
	if err := json.Unmarshal(get("/graph"), &review); err != nil || review.Digest != r.GraphDigest || review.Diff == nil || review.Diff.Against != 0 || review.Snapshot.Graph.Hours != 24 {
		t.Fatal("snapshot", err, review)
	}
	for _, s := range []string{"/graph?snapshot=0", "/graph/export?snapshot=1", "/graph?against=0", "/graph?against=01", fmt.Sprintf("/graph?against=%d", id), "/exports?before=-1"} {
		identityHTTPRequest(t, f.handler, "GET", path+s, "", f.viewerCookie, "", 400)
	}
	raw := get("/graph/export")
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != r.GraphDigest {
		t.Fatal("snapshot file digest")
	}
	var exports []store.VerificationExport
	if err := json.Unmarshal(get("/exports"), &exports); err != nil || len(exports) != 2 || exports[0].Format != "graph_json" || exports[0].Bytes != len(raw) || exports[1].FileDigest != fileDigest || exports[1].GraphDigest != r.GraphDigest || exports[1].ReportDigest != r.Digest || exports[1].ActorID == 0 || exports[0].ActorID != exports[1].ActorID {
		t.Fatal("export history", err, exports)
	}
	if err := json.Unmarshal(get(fmt.Sprintf("/exports?before=%d", exports[0].ID)), &exports); err != nil || len(exports) != 1 || exports[0].Format != "markdown" {
		t.Fatal("history cursor", err, exports)
	}
	if _, err := f.pool.Exec(t.Context(), `UPDATE plume.ai_verification_graphs SET snapshot=jsonb_set(snapshot,'{graph,revision}','901') WHERE workspace_id=$1 AND run_id=$2`, f.ws.ID, id); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"/graph", "/graph/export", "/export"} {
		identityHTTPRequest(t, f.handler, "GET", path+s, "", f.viewerCookie, "", 409)
	}
	if err := json.Unmarshal(get("/exports"), &exports); err != nil || len(exports) != 2 {
		t.Fatal("failed export left a trace of preparation", err)
	}
	if _, err := f.pool.Exec(t.Context(), `UPDATE plume.ai_verification_runs SET analysis=analysis||'{"priority":"clear"}'::jsonb WHERE workspace_id=$1 AND id=$2`, f.ws.ID, id); err != nil {
		t.Fatal(err)
	}
	identityHTTPRequest(t, f.handler, "GET", path, "", f.viewerCookie, "", 409)
	identityHTTPRequest(t, f.handler, "GET", path+"/export", "", f.viewerCookie, "", 409)
}
