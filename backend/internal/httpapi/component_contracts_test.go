package httpapi

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	ci "github.com/hjh006/scarlet-plume/backend/internal/componentinventory"
	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestSignedComponentInventoryHTTP(t *testing.T) {
	c, other := newContractClient(t), newContractClient(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	pub, key, e := ed25519.GenerateKey(nil)
	must(e)
	st := aisecurity.ArtifactStatement{Kind: "model", AssetID: "approved-model", PublisherID: "publisher", Version: "v1", SourceRef: "registry", Digest: strings.Repeat("a", 64)}
	st.Signature = hex.EncodeToString(ed25519.Sign(key, aisecurity.ArtifactSignatureMessage(st)))
	cfg := aisecurity.DefaultConfig()
	cfg.Applications = []aisecurity.Application{{ID: "support", Enabled: true, ModelIDs: []string{st.AssetID}}}
	cfg.Models = []aisecurity.Model{{ID: st.AssetID, Version: st.Version, SourceRef: st.SourceRef, IntegrityDigest: st.Digest, Region: "CN", EndpointRef: "local", AllowedApplicationIDs: []string{"support"}, Enabled: true}}
	cfg.Policy.AllowedModelRegions = []string{"CN"}
	cfg.Policy.ArtifactProvenance = &aisecurity.ArtifactProvenancePolicy{Publishers: []aisecurity.ArtifactPublisher{{ID: st.PublisherID, PublicKey: hex.EncodeToString(pub)}}, Statements: []aisecurity.ArtifactStatement{st}}
	must(aisecurity.ValidateConfig(cfg))
	digest := aisecurity.ConfigDigest(cfg)
	raw, e := json.Marshal(cfg)
	must(e)
	for _, f := range []contractClient{c, other} {
		_, e = c.pool.Exec(ctx, `INSERT INTO plume.ai_security_configurations(workspace_id,revision,configuration,updated_by,published_revision,published_configuration,published_digest,published_by,published_at) VALUES($1,1,$2,$3,1,$2,$4,$3,now())`, f.ws.ID, raw, f.owner.ID, digest)
		must(e)
	}
	path := "/ai-security/component-inventory"
	get := func(s string) store.ComponentPage {
		return contractDecode[store.ComponentPage](t, c.call("GET", path+s, nil, c.viewerCookie, 200))
	}
	targets := get("").Targets
	if len(targets) != 1 || !targets[0].Trusted || targets[0].Status != "missing" {
		t.Fatal(targets)
	}
	subject := targets[0].Subject
	q := "?target=" + subject.TargetRef
	now := time.Now().UTC().Add(-time.Hour)
	makeResult := func(version, observed string, at time.Time) ci.Inventory {
		src := fmt.Sprintf(`{"subject":%s,"observedDigest":%q,"observedAt":%q,"coverage":"reviewed","bom":{
   "bomFormat":"CycloneDX","specVersion":"1.6","components":[
    {"bom-ref":"app","type":"application","name":"secret-project","version":"private-version"},
    {"bom-ref":"lib","type":"library","name":"internal-lib","version":%q}],
   "dependencies":[{"ref":"app","dependsOn":["lib"]}],
   "vulnerabilities":[{"id":"internal-advisory","ratings":[{"severity":"high"}],"affects":[{"ref":"lib"}]}]}}`, gatewayHTTPJSON(t, subject), observed, at.Format(time.RFC3339Nano), version)
		result, err := ci.Project(strings.NewReader(src), bytes.Repeat([]byte{3}, 32), key.Seed())
		must(err)
		return checkComponentProjection(t, src, key, result)
	}
	v1 := makeResult("1", st.Digest, now)
	other.call("GET", path+q, nil, other.cookie, 404)
	other.call("POST", path, v1, other.cookie, 404)
	c.call("POST", path, v1, c.viewerCookie, 403)
	c.call("POST", path, `{"bom":{"components":[]}}`, c.cookie, 400)
	bad := v1
	bad.ObservedDigest = strings.Repeat("b", 64)
	c.call("POST", path, bad, c.cookie, 400)
	c.call("POST", path, makeResult("1", st.Digest, now.Add(-8*24*time.Hour)), c.cookie, 400)
	add := func(i ci.Inventory) store.ComponentReceipt {
		return contractDecode[store.ComponentReceipt](t, c.call("POST", path, i, c.cookie, 200))
	}
	one := add(v1)
	if dup := add(v1); !dup.Replayed || dup.ID != one.ID || one.Replayed {
		t.Fatal("idempotency")
	}
	c.call("POST", path, makeResult("0", st.Digest, now.Add(-time.Minute)), c.cookie, 409)
	two := add(makeResult("2", st.Digest, now.Add(time.Minute)))
	page := get(q)
	if len(page.Versions) != 2 || page.Versions[0].ID != two.ID || page.Versions[0].Comparison.ChangedVersions != 1 || page.Versions[0].Summary.High != 1 || page.Versions[0].Status != "attention" {
		t.Fatal("risk comparison", page)
	}
	if older := get(q + fmt.Sprintf("&before=%d", two.ID)); len(older.Versions) != 1 || older.Versions[0].ID != one.ID {
		t.Fatal("pagination")
	}
	body, _ := json.Marshal(page)
	for _, private := range []string{"internal-advisory", "secret-project", "private-version", "internal-lib"} {
		if bytes.Contains(body, []byte(private)) {
			t.Fatal("private evidence")
		}
	}
	graph := func() store.AIRiskGraph {
		return contractDecode[store.AIRiskGraph](t, c.call("GET", "/ai-security/risk-graph", nil, c.viewerCookie, 200))
	}
	g := graph()
	if g.Components == nil || g.Components.HighRisk != 1 || g.Components.Sampled != 1 || len(g.Edges) != 4 {
		t.Fatal("dependency graph", g)
	}
	check := func() int {
		var n int
		must(c.pool.QueryRow(ctx, `SELECT count(*) FROM plume.security_work_items WHERE workspace_id=$1 AND kind='supply'`, c.ws.ID).Scan(&n))
		return n
	}
	if check() != 2 {
		t.Fatal("risk and drift work", check())
	}
	run, e := c.repo.RunContinuousVerification(ctx, c.ws.ID, c.owner.ID)
	must(e)
	report, e := c.repo.VerificationReport(ctx, c.ws.ID, c.owner.ID, run.Runs[0].ID)
	must(e)
	if report.Priority != "high" || report.Components.HighRisk != 1 || check() != 2 {
		t.Fatal("repeated graph check", report.Priority, check())
	}
	add(makeResult("2", strings.Repeat("b", 64), now.Add(2*time.Minute)))
	g = graph()
	if g.Components.Mismatched != 1 || len(g.Edges) != 1 || check() != 3 {
		t.Fatal("misattributed dependencies", g.Components, check())
	}
	_, e = c.pool.Exec(ctx, `UPDATE plume.ai_component_inventories SET result=jsonb_set(result,'{coverage}','"inventory_only"') WHERE id=$1`, one.ID)
	must(e)
	c.call("GET", path+q, nil, c.viewerCookie, 409)
}
