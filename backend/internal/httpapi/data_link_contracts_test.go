package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func TestReviewedDataLinkHTTP(t *testing.T) {
	c := newContractClient(t)
	other := newContractClient(t)
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	asset, e := c.repo.CreateAsset(ctx, c.ws.ID, "Private asset name", "Pilot", "Support")
	must(e)
	activity, e := c.repo.CreateActivity(ctx, c.ws.ID, c.owner.ID, store.ActivityInput{AssetID: asset.ID, Name: "Scope pilot", Kind: "ai", Purpose: "Controlled support"})
	must(e)
	cfg := aisecurity.DefaultConfig()
	cfg.Applications = []aisecurity.Application{{ID: "support-app", Enabled: true, PrincipalIDs: []string{"private-user"}, DocumentIDs: []string{"private-doc"}, ModelIDs: []string{"private-model"}, ToolIDs: []string{"reviewed-tool"}}}
	cfg.Principals = []aisecurity.Principal{{ID: "private-user", Enabled: true, ApplicationIDs: []string{"support-app"}}}
	cfg.Documents = []aisecurity.Document{{ID: "private-doc", KnowledgeBaseID: "private-kb", Version: "v1", ACLVersion: "acl-v1", Enabled: true, AllowedPrincipalIDs: []string{"private-user"}}}
	cfg.Models = []aisecurity.Model{{ID: "private-model", Enabled: true, AllowedApplicationIDs: []string{"support-app"}, Region: "CN", EndpointRef: "local-model"}}
	cfg.Policy.AllowedModelRegions = []string{"CN"}
	cfg.Tools = []aisecurity.Tool{{ID: "reviewed-tool", HighImpact: true, Enabled: true, AllowedPrincipalIDs: []string{"private-user"}, AllowedApplicationIDs: []string{"support-app"}, Actions: []string{"read"}, Targets: []string{"safe"}, EndpointRef: "local-tool"}}
	must(aisecurity.ValidateConfig(cfg))
	digest := aisecurity.ConfigDigest(cfg)
	raw, e := json.Marshal(cfg)
	must(e)
	_, e = c.pool.Exec(ctx, `INSERT INTO plume.ai_security_configurations(workspace_id,revision,configuration,updated_by,
 published_revision,published_configuration,published_digest,published_by,published_at) VALUES($1,1,$2,$3,1,$2,$4,$3,now())`, c.ws.ID, raw, c.owner.ID, digest)
	must(e)
	_, e = c.repo.SaveAIActivityApplication(ctx, c.ws.ID, c.owner.ID, activity.ID, store.AIActivityApplicationInput{ApplicationID: "support-app", CatalogDigest: digest, ExpectedActivityRevision: 1})
	must(e)
	path := fmt.Sprintf("/activities/%d/ai-data-links", activity.ID)
	get := func() store.DataLinkPage {
		return contractDecode[store.DataLinkPage](t, c.call("GET", path, nil, c.viewerCookie, 200))
	}
	graph := func() store.AIRiskGraph {
		return contractDecode[store.AIRiskGraph](t, c.call("GET", "/ai-security/risk-graph", nil, c.viewerCookie, 200))
	}
	c.call("GET", path+"?before=0", nil, c.cookie, 400)
	other.call("GET", path, nil, other.cookie, 404)
	if v := get(); v.Verified || !v.Current || len(v.Documents) != 1 {
		t.Fatal("unclassified", v)
	}
	manual := store.AssetClassificationInput{Category: "business", BusinessLevel: "confidential", StatutoryCategory: "general", Basis: "Confirmed using a controlled sample", StandardID: "gbt-43697-2024", LevelCode: "general", RuleID: "impact-assessment"}
	_, e = c.repo.UpdateAssetClassification(ctx, c.ws.ID, c.owner.ID, asset.ID, manual)
	must(e)
	v := get()
	if !v.Verified || v.ClassificationRevision != 1 || len(v.Documents) != 1 || v.Documents[0].ACLVersion != "acl-v1" {
		t.Fatal("unverified", v)
	}
	propose := store.DataLinkCommand{Action: "propose", ActivityRevision: 1, BindingRevision: 1, ClassificationRevision: 1, CatalogDigest: digest, DocumentRef: v.Documents[0].Ref, EvidenceDigest: strings.Repeat("a", 64), Days: 14}
	c.call("POST", path, propose, c.viewerCookie, 403)
	c.call("POST", path, `{"action":"propose","raw":"private"}`, c.cookie, 400)
	wrong := propose
	wrong.ClassificationRevision = 2
	c.call("POST", path, wrong, c.cookie, 409)
	c.call("POST", path, propose, c.cookie, 200)
	c.call("POST", path, propose, c.cookie, 409)
	if len(graph().DataScopes) != 0 {
		t.Fatal("pending path presented as reviewed")
	}
	l := get().Links[0]
	cmd := store.DataLinkCommand{Action: "approve", ID: l.ID, EvidenceDigest: l.EvidenceDigest}
	c.call("POST", path, cmd, c.cookie, 403)
	c.call("POST", path, cmd, c.viewerCookie, 403)
	reviewer := c.role("reviewer")
	other.call("POST", path, cmd, other.cookie, 404)
	wrong = cmd
	wrong.EvidenceDigest = strings.Repeat("b", 64)
	c.call("POST", path, wrong, c.viewerCookie, 409)
	c.call("POST", path, cmd, c.viewerCookie, 200)
	c.call("POST", path, cmd, c.viewerCookie, 409)
	l = get().Links[0]
	if l.Status != "approved" || l.ReviewerID != reviewer || len(l.Paths) != 2 || l.Paths[0].Reason != "candidate" || l.Paths[1].Reason != "approval_required" || !l.CategoryGap {
		t.Fatal(l)
	}
	g := graph()
	if len(g.DataScopes) != 1 || len(g.DataScopes[0].Paths) != 2 || g.DataScopes[0].Asset != v.AssetRef || !g.DataScopes[0].CategoryGap {
		t.Fatal("path", g)
	}
	body, _ := json.Marshal(g)
	for _, s := range []string{"private-doc", "private-model", "private-kb", "Private asset", "private-user", "reviewed-tool", l.EvidenceDigest} {
		if strings.Contains(string(body), s) {
			t.Fatal("private graph", s)
		}
	}
	var n int
	must(c.pool.QueryRow(ctx, `SELECT count(*) FROM plume.security_work_items WHERE workspace_id=$1 AND kind='data_link' AND source_id=$2`, c.ws.ID, l.ID).Scan(&n))
	if n != 1 {
		t.Fatal("classification disagreement missing")
	}
	snap, e := c.repo.RunContinuousVerification(ctx, c.ws.ID, c.owner.ID)
	must(e)
	manual.Revision = 1
	manual.BusinessLevel = "internal"
	_, e = c.repo.UpdateAssetClassification(ctx, c.ws.ID, c.owner.ID, asset.ID, manual)
	must(e)
	if l = get().Links[0]; l.Status != "stale" || len(l.Paths) != 0 || len(graph().DataScopes) != 0 {
		t.Fatal("stale classification", l)
	}
	history, e := c.repo.ReviewVerificationGraph(ctx, c.ws.ID, c.owner.ID, snap.Runs[0].ID, 0, true)
	must(e)
	if !history.Diff.ScopesChanged || len(history.Snapshot.Graph.DataScopes) != 1 {
		t.Fatal("lost historical relationship")
	}
	cmd.Action = "revoke"
	c.call("POST", path, cmd, c.cookie, 200)
	if get().Links[0].Status != "revoked" {
		t.Fatal("not revoked")
	}
	propose.ClassificationRevision = 2
	c.call("POST", path, propose, c.cookie, 200)
	pending := get().Links[0]
	_, e = c.pool.Exec(ctx, `UPDATE plume.ai_data_links SET proposed_at=now()-interval '2 days',expires_at=now()-interval '1 day' WHERE id=$1`, pending.ID)
	must(e)
	cmd.ID = pending.ID
	cmd.Action = "approve"
	c.call("POST", path, cmd, c.viewerCookie, 409)
	if get().Links[0].Status != "expired" {
		t.Fatal("expired evidence revived")
	}
}
