package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/runtimesecurity"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func TestArtifactCheckRecoveryAndReview(t *testing.T) {
	f, other := newIdentityHTTPFixture(t), newIdentityHTTPFixture(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	tkn, e := sessionToken()
	must(e)
	token := runtimesecurity.SourceTokenPrefix + tkn
	asset, e := f.repo.CreateAsset(ctx, f.ws.ID, "Test model", "model", "Curation")
	must(e)
	foreign, e := other.repo.CreateAsset(ctx, other.ws.ID, "Another model", "model", "Curation")
	must(e)
	src, e := f.repo.CreateOperationsSource(ctx, f.ws.ID, f.owner.ID, store.OperationsSourceInput{Name: "approved file check", Kind: "security_events", OwnerTeam: "Curation"}, sessionHash(token))
	must(e)
	base := "/api/v1/workspaces/" + f.ws.Slug + "/automation/artifacts"
	now := time.Now().UTC().Truncate(time.Microsecond).Add(-time.Minute)
	local := func(d time.Duration, status string) store.ArtifactCheck {
		at := now.Add(d)
		v := store.ArtifactCheck{Kind: "model_weights", AssetID: asset.ID, Method: "local_sha256", Status: status, CheckedAt: at, IntervalSeconds: 900}
		if status != "error" {
			v.ScannedAt = &at
		}
		if status == "mismatch" {
			v.Findings = 1
		}
		return v
	}
	send := func(v store.ArtifactCheck, want int) {
		t.Helper()
		b, _ := json.Marshal(v)
		out := identityHTTPRequest(t, f.handler, "POST", store.ArtifactCheckPath, string(b), nil, token, want)
		h := out.Header().Get(store.ArtifactReceiptHeader)
		if want == 204 && (h != v.Receipt() || out.Body.Len() > 0) || want != 204 && h != "" {
			t.Fatal("wrong receipt")
		}
	}
	counts := func(events, checks, artifacts int) {
		t.Helper()
		var n, c, a int
		must(f.pool.QueryRow(ctx, `SELECT count(*), count(distinct check_id),
    (SELECT count(*) FROM plume.artifact_checks WHERE workspace_id=$1)
    FROM plume.operations_security_events WHERE workspace_id=$1`, f.ws.ID).Scan(&n, &c, &a))
		if n != events || c != checks || a != artifacts {
			t.Fatalf("totals %d %d %d", n, c, a)
		}
	}
	state := func(want string) {
		t.Helper()
		a, e := f.repo.AutomationStatus(ctx, f.ws.ID, f.owner.ID)
		must(e)
		for _, ch := range a.Channels {
			if ch.Kind == "operations" {
				if ch.Total != 1 || map[string]int{"failed": ch.Failed, "limited": ch.Limited, "healthy": ch.Healthy, "stale": ch.Stale}[want] != 1 {
					t.Fatal(ch, want)
				}
				return
			}
		}
		t.Fatal("no channel")
	}
	ok := local(0, "matched")
	b, _ := json.Marshal(ok)
	for _, invalid := range []string{`{"raw":"fixture",` + string(b[1:]), `{"status":"matched",` + string(b[1:])} {
		identityHTTPRequest(t, f.handler, "POST", store.ArtifactCheckPath, invalid, nil, token, 400)
	}
	identityHTTPRequest(t, f.handler, "POST", store.ArtifactCheckPath, string(b), f.cookie, token, 403)
	identityHTTPRequest(t, f.handler, "POST", store.ArtifactCheckPath, string(b), nil, "", 401)
	invalid := ok
	invalid.AssetID = foreign.ID
	send(invalid, 401)
	invalid = ok
	invalid.AssetID = 0
	send(invalid, 400)
	invalid = ok
	invalid.IntervalSeconds = 1
	send(invalid, 400)
	invalid = ok
	invalid.Findings = 1
	send(invalid, 400)
	invalid = ok
	invalid.Status = "no_findings"
	send(invalid, 400)
	send(local(-10*time.Minute, "mismatch"), 400)
	send(local(10*time.Minute, "mismatch"), 400)
	counts(0, 0, 0)
	send(ok, 204)
	send(ok, 204)
	send(local(0, "mismatch"), 409)
	state("healthy")
	counts(0, 0, 1)
	send(local(time.Second, "mismatch"), 204)
	state("limited")
	counts(1, 1, 1)
	send(local(time.Second, "mismatch"), 204)
	send(local(2*time.Second, "mismatch"), 204)
	send(local(3*time.Second, "error"), 204)
	state("failed")
	send(local(4*time.Second, "mismatch"), 204)
	counts(1, 1, 1)
	send(local(5*time.Second, "matched"), 204)
	counts(1, 1, 1)
	state("healthy")
	send(local(time.Second, "mismatch"), 409)
	send(local(6*time.Second, "mismatch"), 204)
	counts(2, 1, 1)
	send(local(7*time.Second, "matched"), 204)
	var action string
	must(f.pool.QueryRow(ctx, "SELECT status FROM plume.checks WHERE workspace_id=$1 AND asset_id=$2", f.ws.ID, asset.ID).Scan(&action))
	if action != "draft" {
		t.Fatal("automatically cleared incident", action)
	}
	report := ok
	report.Method = "scanner_report"
	report.Status = "no_findings"
	report.AssetID = 0
	send(report, 204)
	counts(2, 1, 2)
	state("healthy")
	report.CheckedAt = now.Add(15 * time.Second)
	send(report, 204)
	report.Status = "findings"
	report.Findings = 1
	report.CheckedAt = now.Add(16 * time.Second)
	send(report, 409)
	scan := now.Add(10 * time.Second)
	report.ScannedAt = &scan
	send(report, 204)
	state("limited")
	report.CheckedAt = now.Add(17 * time.Second)
	report.Status = "error"
	report.ScannedAt = nil
	report.Findings = 0
	send(report, 204)
	state("failed")
	report.CheckedAt = now.Add(18 * time.Second)
	report.Status = "no_findings"
	report.ScannedAt = &now
	send(report, 409)
	_, e = f.pool.Exec(ctx, "UPDATE plume.artifact_checks SET checked_at=now()-interval '2 hours',status='no_findings',last_findings=0 WHERE source_id=$1 AND method='scanner_report'", src.ID)
	must(e)
	state("stale")
	page := func(q string, more bool) store.ArtifactCheckItem {
		t.Helper()
		r := identityHTTPRequest(t, f.handler, http.MethodGet, base+q, "", f.viewerCookie, "", 200)
		var out struct {
			Items     []store.ArtifactCheckItem
			HasMore   bool
			NextAfter int64
		}
		must(json.Unmarshal(r.Body.Bytes(), &out))
		if out.HasMore != more || len(out.Items) != 1 || more && out.NextAfter != out.Items[0].ID || strings.Contains(r.Body.String(), "receipt") || strings.Contains(r.Body.String(), token) {
			t.Fatal("page")
		}
		return out.Items[0]
	}
	first := page("?limit=1", true)
	second := page(fmt.Sprintf("?limit=1&after=%d", first.ID), false)
	if first.AssetID != asset.ID || first.Stale || !second.Stale || first.SourceID != src.ID || second.Method != "scanner_report" {
		t.Fatal("bad projection")
	}
	for _, q := range []string{"?limit=0", "?after=-1", "?limit=1&limit=2", "?assetId=1"} {
		identityHTTPRequest(t, f.handler, "GET", base+q, "", f.cookie, "", 400)
	}
	identityHTTPRequest(t, f.handler, "GET", base, "", nil, "", 401)
	must(f.repo.RevokeOperationsSource(ctx, f.ws.ID, f.owner.ID, src.ID))
	send(ok, 401)
	r := identityHTTPRequest(t, f.handler, "GET", base, "", f.viewerCookie, "", 200)
	if !strings.Contains(r.Body.String(), `"items":[]`) {
		t.Fatal("inactive feed in active list", r.Body.String())
	}
}
