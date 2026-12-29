package store

import (
	"context"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

const (
	riskGraphNodeLimit    = 512
	riskGraphEdgeLimit    = 1536
	riskGraphTaskLimit    = 96
	riskGraphReceiptLimit = 256
)

// AIRiskGraph is reconstructed from one database snapshot. Catalog paths
// describe declared scope, never an authorization decision or proof of access.
type AIRiskGraph struct {
	Components       *ComponentCoverage `json:"components,omitempty"`
	supplySignals    []workSignal
	DataScopes       []DataGraphScope `json:"dataScopes,omitempty"`
	applicationNodes map[string]string
	GeneratedAt      time.Time         `json:"generatedAt"`
	CatalogSource    string            `json:"catalogSource"`
	Revision         int64             `json:"revision"`
	Hours            int               `json:"hours"`
	ScannedSteps     int               `json:"scannedSteps"`
	VerifiedSteps    int               `json:"verifiedSteps"`
	Truncated        bool              `json:"truncated"`
	Nodes            []AIRiskGraphNode `json:"nodes"`
	Edges            []AIRiskGraphEdge `json:"edges"`
}

type AIRiskGraphNode struct {
	PolicyRef  string     `json:"policyRef,omitempty"`
	ID         string     `json:"id"`
	Kind       string     `json:"kind"`
	Status     string     `json:"status"`
	Sensitive  bool       `json:"sensitive,omitempty"`
	HighImpact bool       `json:"highImpact,omitempty"`
	Rule       string     `json:"rule,omitempty"`
	Severity   string     `json:"severity,omitempty"`
	OccurredAt *time.Time `json:"occurredAt,omitempty"`
}

type AIRiskGraphEdge struct {
	From      string `json:"from"`
	To        string `json:"to"`
	Relation  string `json:"relation"`
	Basis     string `json:"basis"`
	ReceiptID int64  `json:"receiptId,omitempty"`
	Outcome   string `json:"outcome,omitempty"`
}

func (s *Store) AIRiskGraph(ctx context.Context, ws, actor int64, hours int) (AIRiskGraph, error) {
	if hours != 24 && hours != 168 {
		return AIRiskGraph{}, ErrInvalid
	}
	var graph AIRiskGraph
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := checkRole(ctx, tx, ws, actor, false); err != nil {
			return err
		}
		behavior, err := readAgentBehavior(ctx, tx, ws, hours)
		if err != nil {
			return err
		}
		graph, err = buildAIRiskGraph(ctx, tx, ws, behavior)
		return err
	})
	return graph, storeError(err)
}

type riskAsset struct{ kind, id string }

type riskGraphBuilder struct {
	AIRiskGraph
	key       flowResultKey
	digest    string
	catalog   map[riskAsset]AIRiskGraphNode
	nodes     map[string]bool
	edges     map[AIRiskGraphEdge]bool
	riskTools map[int64]bool
}

// Call only with a freshly computed report from this workspace and transaction.
// The unexported verified step list is never accepted from a stored/client report.
func buildAIRiskGraph(ctx context.Context, tx pgx.Tx, ws int64, behavior AgentBehaviorReport) (AIRiskGraph, error) {
	key, err := loadFlowResultKey(ctx, tx, ws)
	if err != nil {
		return AIRiskGraph{}, err
	}
	state, err := aiConfiguration(ctx, tx, ws, false)
	if err != nil {
		return AIRiskGraph{}, err
	}
	g := riskGraphBuilder{
		AIRiskGraph: AIRiskGraph{GeneratedAt: behavior.GeneratedAt, Hours: behavior.Hours, ScannedSteps: behavior.ScannedSteps,
			VerifiedSteps: behavior.VerifiedSteps, Truncated: behavior.Truncated, CatalogSource: "none",
			Nodes: []AIRiskGraphNode{}, Edges: []AIRiskGraphEdge{}},
		key: key, catalog: map[riskAsset]AIRiskGraphNode{}, nodes: map[string]bool{}, edges: map[AIRiskGraphEdge]bool{},
	}
	cfg := state.Configuration
	switch {
	case state.PublishedRevision > 0:
		g.CatalogSource, g.Revision = "published", state.PublishedRevision
		cfg, g.digest, err = publishedAISecurityCatalog(ctx, tx, ws)
		if err != nil {
			return AIRiskGraph{}, err
		}
	case state.Revision > 0:
		g.CatalogSource, g.Revision, g.digest = "draft", state.Revision, aisecurity.ConfigDigest(cfg)
	}
	if aisecurity.ValidateConfig(cfg) != nil {
		return AIRiskGraph{}, ErrConflict
	}
	g.indexCatalog(cfg)
	if err = g.addActivity(ctx, tx, ws, behavior); err != nil {
		return AIRiskGraph{}, err
	}
	g.addCatalog(cfg)
	if err = g.addDataLinks(ctx, tx, ws, cfg); err != nil {
		return AIRiskGraph{}, err
	}
	if err = g.addComponents(ctx, tx, ws, cfg); err != nil {
		return AIRiskGraph{}, err
	}
	for ref, id := range g.applicationNodes {
		if !g.nodes[id] {
			delete(g.applicationNodes, ref)
		}
	}
	return g.AIRiskGraph, nil
}

func (g *riskGraphBuilder) node(n AIRiskGraphNode) {
	if g.nodes[n.ID] {
		return
	}
	if n.ID == "" || len(g.Nodes) >= riskGraphNodeLimit {
		g.Truncated = true
		return
	}
	g.nodes[n.ID] = true
	g.Nodes = append(g.Nodes, n)
}

// Only evidence edges carry receipts. Keep the latest receipt per task,
// asset and outcome, but preserve finding steps and the exact tool receipts for review.
func (g *riskGraphBuilder) link(a, b AIRiskGraphNode, basis, relation string, step AgentBehaviorStep) {
	e := AIRiskGraphEdge{From: a.ID, To: b.ID, Basis: basis, Relation: relation, ReceiptID: step.ReceiptID, Outcome: step.Outcome}
	k := e
	if relation != "task_finding" && !(relation == "task_tool" && g.riskTools[step.ReceiptID]) {
		k.ReceiptID = 0
	}
	if g.edges[k] {
		return
	}
	if len(g.Edges) >= riskGraphEdgeLimit {
		g.Truncated = true
		return
	}
	g.node(a)
	g.node(b)
	if !g.nodes[a.ID] || !g.nodes[b.ID] {
		return
	}
	g.edges[k] = true
	g.Edges = append(g.Edges, e)
}

// Shadow old identifiers under the originating catalog. A task recorded
// against another version must not imply a current grant to a reused ID.
func (g *riskGraphBuilder) asset(kind, id, digest string) AIRiskGraphNode {
	if id == "" {
		return AIRiskGraphNode{}
	}
	if digest == g.digest {
		if n, ok := g.catalog[riskAsset{kind, id}]; ok {
			return n
		}
	}
	return AIRiskGraphNode{ID: g.key.ref("risk-history-"+kind, digest+"/"+id), Kind: kind, Status: "historical"}
}

func (g *riskGraphBuilder) indexCatalog(c aisecurity.Config) {
	status := func(enabled bool, expires *time.Time, required bool) string {
		switch {
		case !enabled || required && expires == nil:
			return "disabled"
		case expires != nil && !expires.After(g.GeneratedAt):
			return "expired"
		default:
			return "active"
		}
	}
	destination := func(enabled bool, h *aisecurity.DataHandling) string {
		if enabled && h != nil && !h.AuthorizationExpiresAt.After(g.GeneratedAt) {
			return "expired"
		}
		return status(enabled && c.Policy.AllowsDestination(h, g.GeneratedAt), nil, false)
	}
	add := func(kind, id, state string, sensitive, highImpact bool, config any) {
		if id == "" {
			return
		}
		g.catalog[riskAsset{kind, id}] = AIRiskGraphNode{ID: taskEvidenceRef(g.key, kind, id), PolicyRef: g.key.ref("risk-policy-"+kind, assessmentDigest(config)), Kind: kind, Status: state, Sensitive: sensitive, HighImpact: highImpact}
	}
	g.applicationNodes = map[string]string{}
	for _, a := range c.Applications {
		add("application", a.ID, status(a.Enabled, nil, false), false, false, a)
		g.applicationNodes[g.key.ref("ai-decision-app", a.ID)] = g.catalog[riskAsset{"application", a.ID}].ID
	}
	for _, p := range c.Principals {
		add("principal", p.ID, status(p.Enabled, p.AuthorizationExpiresAt, c.Policy.RequireAuthorizationLeases), false, false, p)
	}
	for _, m := range c.Models {
		add("model", m.ID, destination(m.Enabled, m.Handling), false, false, m)
		add("provider", m.Provider, "active", false, false, m.Provider)
	}
	for _, t := range c.Tools {
		add("tool", t.ID, destination(t.Enabled, t.Handling), false, t.HighImpact, t)
	}
	for _, d := range c.Documents {
		sensitive := slices.ContainsFunc(d.Categories, func(k string) bool {
			switch k {
			case "email", "phone", "national_id", "financial_account", "credential", "business", "confidential", "personal_information", "sensitive_personal":
				return true
			}
			return false
		})
		add("document", d.ID, status(d.Enabled, d.AuthorizationExpiresAt, c.Policy.RequireAuthorizationLeases), sensitive, false, d)
		add("knowledge_base", d.KnowledgeBaseID, "active", false, false, d.KnowledgeBaseID)
	}
}

func (g *riskGraphBuilder) addCatalog(c aisecurity.Config) {
	lookup := func(kind, id string) AIRiskGraphNode { return g.catalog[riskAsset{kind, id}] }
	connect := func(a, b AIRiskGraphNode, rel string) { g.link(a, b, "catalog", rel, AgentBehaviorStep{}) }
	// Application and resource must agree. Document and tool ACLs are
	// separate predicates and must not become transitive "can access" edges.
	byTool, byModel, byPrincipal := map[string][]string{}, map[string][]string{}, map[string][]string{}
	for _, t := range c.Tools {
		byTool[t.ID] = t.AllowedApplicationIDs
	}
	for _, m := range c.Models {
		byModel[m.ID] = m.AllowedApplicationIDs
	}
	for _, p := range c.Principals {
		byPrincipal[p.ID] = p.ApplicationIDs
	}
	for _, a := range c.Applications {
		app := lookup("application", a.ID)
		g.node(app)
		for _, id := range a.ToolIDs {
			if slices.Contains(byTool[id], a.ID) {
				connect(app, lookup("tool", id), "application_tool")
			}
		}
		for _, id := range a.ModelIDs {
			if slices.Contains(byModel[id], a.ID) {
				connect(app, lookup("model", id), "application_model")
			}
		}
	}
	for _, m := range c.Models {
		model := lookup("model", m.ID)
		g.node(model)
		if m.Provider != "" {
			connect(model, lookup("provider", m.Provider), "model_provider")
		}
	}
	for _, a := range c.Applications {
		app := lookup("application", a.ID)
		for _, id := range a.PrincipalIDs {
			if slices.Contains(byPrincipal[id], a.ID) {
				connect(lookup("principal", id), app, "principal_application")
			}
		}
		for _, id := range a.DocumentIDs {
			connect(app, lookup("document", id), "application_document")
		}
	}
	for _, t := range c.Tools {
		tool := lookup("tool", t.ID)
		g.node(tool)
		for _, id := range t.AllowedPrincipalIDs {
			connect(lookup("principal", id), tool, "principal_tool")
		}
	}
	for _, d := range c.Documents {
		doc := lookup("document", d.ID)
		connect(doc, lookup("knowledge_base", d.KnowledgeBaseID), "document_base")
		for _, id := range d.AllowedPrincipalIDs {
			connect(lookup("principal", id), doc, "principal_document")
		}
	}
	for _, p := range c.Principals {
		g.node(lookup("principal", p.ID))
	}
}
