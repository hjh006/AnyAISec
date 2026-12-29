package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

func graphNodes(t *testing.T, g AIRiskGraph) map[string]AIRiskGraphNode {
	t.Helper()
	nodes := map[string]AIRiskGraphNode{}
	for _, n := range g.Nodes {
		if n.ID == "" || nodes[n.ID].ID != "" {
			t.Fatal("missing or duplicate node", n)
		}
		nodes[n.ID] = n
	}
	for _, e := range g.Edges {
		if nodes[e.From].ID == "" || nodes[e.To].ID == "" {
			t.Fatal("dangling edge", e)
		}
		if e.Basis == "observed" {
			if e.ReceiptID <= 0 || e.Outcome == "" {
				t.Fatal("observation without proof", e)
			}
		} else if e.ReceiptID != 0 || e.Outcome != "" {
			t.Fatal("declared edge claimed real execution", e)
		}
	}
	return nodes
}

func TestAIRiskGraphBehavior(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	for _, h := range []int{0, 1, 25, 169} {
		if _, err := f.repo.AIRiskGraph(ctx, f.ws.ID, f.user.ID, h); !errors.Is(err, ErrInvalid) {
			t.Fatalf("invalid window accepted %d %v", h, err)
		}
	}
	foreign := assessmentSourceTestStore(t)
	if _, err := f.repo.AIRiskGraph(ctx, f.ws.ID, foreign.user.ID, 24); !errors.Is(err, ErrNotFound) {
		t.Fatal("foreign graph read", err)
	}
	viewer := gatewayTestMember(t, f, "viewer")
	read := func() AIRiskGraph {
		t.Helper()
		g, err := f.repo.AIRiskGraph(ctx, f.ws.ID, viewer, 168)
		if err != nil {
			t.Fatal(err)
		}
		return g
	}
	g := read()
	if g.CatalogSource != "none" || g.Nodes == nil || g.Edges == nil || len(g.Nodes)+len(g.Edges) != 0 || g.Truncated {
		t.Fatalf("no catalog: %+v", g)
	}
	root, child := seedAgentBehavior(t, f)
	g = read()
	if g.CatalogSource != "draft" || g.Revision != 1 || g.Hours != 168 || g.VerifiedSteps != 5 || g.ScannedSteps != 5 || g.Truncated {
		t.Fatalf("unexpected graph: %+v", g)
	}
	nodes := graphNodes(t, g)
	if len(nodes) != 12 || nodes[root.ID].Kind != "task" || nodes[child.ID].Status != "active" {
		t.Fatalf("unexpected nodes %+v", g.Nodes)
	}
	key, err := loadFlowResultKey(ctx, f.pool, f.ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	app := taskEvidenceRef(key, "application", "app")
	if g.applicationNodes[key.ref("ai-decision-app", "app")] != app || nodes[app].Kind != "application" {
		t.Fatal("missing application correlation")
	}
	relations := map[string]int{}
	var readReceipt int64
	for _, e := range g.Edges {
		relations[e.Relation]++
		switch e.Relation {
		case "task_delegation":
			if e.From != root.ID || e.To != child.ID || e.Basis != "task" {
				t.Fatal("delegation reversed", e)
			}
		case "task_document":
			if e.From != root.ID || e.Outcome != "succeeded" || !nodes[e.To].Sensitive {
				t.Fatal("incorrect read", e)
			}
			readReceipt = e.ReceiptID
		case "task_tool":
			if e.From != child.ID || e.Outcome != "blocked_output" {
				t.Fatal("incorrect tool association", e)
			}
		case "task_model":
			if e.Outcome != "denied" {
				t.Fatal("denial shown as execution", e)
			}
		case "task_finding":
			if nodes[e.To].Rule == "" || nodes[e.To].OccurredAt == nil || nodes[e.To].Status != "observed" {
				t.Fatal("missing risk provenance", e)
			}
		}
	}
	for _, r := range []string{"task_delegation", "task_document", "task_tool", "application_model", "model_provider", "application_tool", "document_base", "principal_document", "application_document", "principal_tool", "principal_application"} {
		if relations[r] != 1 {
			t.Fatalf("missing or duplicate %s: %v", r, relations)
		}
	}
	if relations["task_model"] != 2 || relations["task_finding"] != 6 {
		t.Fatalf("incorrect receipt aggregation %+v", relations)
	}
	data, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{`"app"`, `"openai"`, `"doc"`, `"id":"principal"`, "ticket-17", child.CatalogDigest, "private-behavior-", key.ref("ai-decision-app", "app"), "confidential"} {
		if strings.Contains(string(data), raw) {
			t.Fatalf("leaked metadata %s", raw)
		}
	}
	if _, err = f.pool.Exec(ctx, `UPDATE plume.structured_results SET observed_at=now()-interval '90 days' WHERE id=$1`, readReceipt); err != nil {
		t.Fatal(err)
	}
	g = read()
	if g.VerifiedSteps != 4 || slices.ContainsFunc(g.Edges, func(e AIRiskGraphEdge) bool { return e.ReceiptID == readReceipt || e.Relation == "task_document" }) || slices.ContainsFunc(g.Nodes, func(n AIRiskGraphNode) bool { return n.Rule == "sensitive_then_tool" }) {
		t.Fatal("stale observation survived refresh")
	}
	if _, err = f.repo.SaveAISecurityConfiguration(ctx, f.ws.ID, f.user.ID, 1, aisecurity.DefaultConfig()); err != nil {
		t.Fatal(err)
	}
	g = read()
	nodes = graphNodes(t, g)
	if g.Revision != 2 || g.CatalogSource != "draft" || nodes[root.ID].Status != "historical" || nodes[app].ID != "" || len(g.applicationNodes) != 0 {
		t.Fatalf("old task linked to current config %+v", g)
	}
}

func TestAIRiskGraphPublishedScope(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	c := aiTestConfig()
	c.Models[0].Provider = "private-vendor"
	expired := time.Now().Add(-time.Hour)
	c.Principals[0].AuthorizationExpiresAt = &expired
	c.Documents[0].Enabled = false
	app := c.Applications[0]
	app.ID = "second-app"
	c.Applications = append(c.Applications, app)
	c.Tools[0].AllowedApplicationIDs = append(c.Tools[0].AllowedApplicationIDs, app.ID)
	if _, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_security_configurations(
		workspace_id,revision,configuration,updated_by,published_revision,published_configuration,published_digest,published_by,published_at)
		VALUES($1,2,$2,$3,1,$4,$5,$3,now()-interval '2 days')`, f.ws.ID, aisecurity.DefaultConfig(), f.user.ID, c, aisecurity.ConfigDigest(c)); err != nil {
		t.Fatal(err)
	}
	g, err := f.repo.AIRiskGraph(ctx, f.ws.ID, f.user.ID, 24)
	if err != nil || g.CatalogSource != "published" || g.Revision != 1 || g.VerifiedSteps != 0 || g.Truncated {
		t.Fatalf("draft substituted: %v %+v", err, g)
	}
	nodes := graphNodes(t, g)
	relations := map[string]int{}
	for _, e := range g.Edges {
		if e.Basis != "catalog" {
			t.Fatal("invented actual activity", e)
		}
		relations[e.Relation]++
		if e.Relation == "application_tool" && !nodes[e.To].HighImpact {
			t.Fatal("lost high-impact metadata")
		}
		if e.Relation == "principal_document" && (nodes[e.From].Status != "expired" || nodes[e.To].Status != "disabled") {
			t.Fatal("inactive authorization appeared active")
		}
	}
	if relations["application_tool"] != 2 || relations["principal_application"] != 1 || relations["application_model"] != 1 || relations["model_provider"] != 1 {
		t.Fatal("one-sided binding or missing declared scope", relations)
	}
	data, _ := json.Marshal(g)
	for _, raw := range []string{"private-vendor", "second-app", "enterprise-app", "branch-user", "approved-document", "crm-approved"} {
		if strings.Contains(string(data), raw) {
			t.Fatalf("raw catalog data leaked: %s", raw)
		}
	}
	if _, err = f.pool.Exec(ctx, `UPDATE plume.ai_security_configurations SET published_digest=repeat('0',64) WHERE workspace_id=$1`, f.ws.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.repo.AIRiskGraph(ctx, f.ws.ID, f.user.ID, 24); !errors.Is(err, ErrConflict) {
		t.Fatal("invalid publication adopted", err)
	}
}

func TestAIRiskGraphBounds(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	c := aisecurity.DefaultConfig()
	for i := 0; i < riskGraphNodeLimit+3; i++ {
		c.Principals = append(c.Principals, aisecurity.Principal{ID: fmt.Sprintf("principal-%03d", i), Enabled: true})
	}
	if _, err := f.repo.SaveAISecurityConfiguration(ctx, f.ws.ID, f.user.ID, 0, c); err != nil {
		t.Fatal(err)
	}
	g, err := f.repo.AIRiskGraph(ctx, f.ws.ID, f.user.ID, 24)
	if err != nil || len(g.Nodes) != riskGraphNodeLimit || !g.Truncated {
		t.Fatal("node bound", len(g.Nodes), err)
	}
	graphNodes(t, g)
	c.Principals = c.Principals[:40]
	for i := range 40 {
		a := aisecurity.Application{ID: fmt.Sprintf("a-%d", i), Enabled: true}
		for j, p := range c.Principals {
			a.PrincipalIDs = append(a.PrincipalIDs, p.ID)
			c.Principals[j].ApplicationIDs = append(c.Principals[j].ApplicationIDs, a.ID)
		}
		c.Applications = append(c.Applications, a)
	}
	if _, err = f.repo.SaveAISecurityConfiguration(ctx, f.ws.ID, f.user.ID, 1, c); err != nil {
		t.Fatal(err)
	}
	g, err = f.repo.AIRiskGraph(ctx, f.ws.ID, f.user.ID, 24)
	if err != nil || len(g.Edges) != riskGraphEdgeLimit || !g.Truncated {
		t.Fatal("edge bound", len(g.Edges), err)
	}
	graphNodes(t, g)
}

// A surge of new, idle tasks must not crowd the verified parent/child chain
// out of the graph or imply a tool call. Cancellation changes task state,
// not the outcome reported by a previous execution.
func TestAIRiskGraphPrioritizesEvidence(t *testing.T) {
	f := assessmentSourceTestStore(t)
	ctx := t.Context()
	root, child := seedAgentBehavior(t, f)
	if _, err := f.repo.SetGatewayTaskStatus(ctx, f.ws.ID, f.user.ID, root.ID, GatewayTaskStatusInput{ExpectedRevision: root.Revision, Status: "cancelled"}); err != nil {
		t.Fatal(err)
	}
	_, err := f.pool.Exec(ctx, `INSERT INTO plume.ai_gateway_tasks
		(workspace_id,id,root_task_id,depth,application_id,principal_id,credential_id,configuration,scope_digest)
		SELECT workspace_id,lpad(to_hex(i),32,'0'),lpad(to_hex(i),32,'0'),0,application_id,principal_id,credential_id,configuration,scope_digest
		FROM plume.ai_gateway_tasks CROSS JOIN generate_series(1,$3::integer) i WHERE workspace_id=$1 AND id=$2`, f.ws.ID, root.ID, riskGraphTaskLimit+1)
	if err != nil {
		t.Fatal(err)
	}
	g, err := f.repo.AIRiskGraph(ctx, f.ws.ID, f.user.ID, 24)
	if err != nil {
		t.Fatal(err)
	}
	nodes := graphNodes(t, g)
	if !g.Truncated || nodes[root.ID].Status != "cancelled" || nodes[child.ID].Status != "cancelled" {
		t.Fatal("lost verified task tree")
	}
	tasks, findings := 0, 0
	for _, n := range g.Nodes {
		switch n.Kind {
		case "task":
			tasks++
		case "finding":
			findings++
		}
	}
	if tasks != riskGraphTaskLimit || findings != 3 {
		t.Fatal("unexpected graph size", tasks, findings)
	}
	for _, e := range g.Edges {
		if e.Basis == "observed" && e.From != root.ID && e.From != child.ID {
			t.Fatal("idle task credited with execution", e)
		}
	}
}
