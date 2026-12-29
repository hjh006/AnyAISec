package store

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

// VerificationLinks describes which historical references are still available.
type VerificationLinks struct {
	Tasks           []string `json:"tasks"`
	Receipts        []int64  `json:"receipts"`
	GatewayReceipts []int64  `json:"gatewayReceipts"`
}

func loadVerificationLinks(ctx context.Context, tx pgx.Tx, ws int64, r *VerificationReport) error {
	var tasks []string
	var receipts, gateway []int64
	for _, c := range r.GatewayCoverage {
		if c.TaskID != "" {
			tasks = append(tasks, c.TaskID)
		}
	}
	for _, item := range r.Recommendations {
		if item.TaskID != "" {
			tasks = append(tasks, item.TaskID)
		}
		if item.ReceiptID > 0 {
			receipts = append(receipts, item.ReceiptID)
		}
		if item.GatewayReceiptID > 0 {
			gateway = append(gateway, item.GatewayReceiptID)
		}
	}
	r.Links = &VerificationLinks{}
	return tx.QueryRow(ctx, `SELECT
 ARRAY(SELECT id FROM plume.ai_gateway_tasks WHERE workspace_id=$1 AND id=ANY($2::text[]) ORDER BY id),
 ARRAY(SELECT e.id FROM plume.retained_ai_runtime_events e JOIN plume.ai_security_runtime_sources s ON e.source_id=s.id WHERE s.workspace_id=$1 AND e.id=ANY($3::bigint[]) ORDER BY e.id),
 ARRAY(SELECT id FROM plume.retained_structured_results WHERE workspace_id=$1 AND source_id IS NULL AND id=ANY($4::bigint[]) ORDER BY id)`, ws, tasks, receipts, gateway).Scan(&r.Links.Tasks, &r.Links.Receipts, &r.Links.GatewayReceipts)
}

const verificationGraphVersion = "risk-graph-v1"

type VerificationGraph struct {
	ScopeLimit   int         `json:"scopeLimit,omitempty"`
	PathLimit    int         `json:"pathLimit,omitempty"`
	RunID        int64       `json:"runId"`
	Version      string      `json:"version"`
	Engine       string      `json:"engine"`
	Inspection   string      `json:"inspection"`
	Behavior     string      `json:"behavior"`
	Observation  string      `json:"observation"`
	StepLimit    int         `json:"stepLimit"`
	TaskLimit    int         `json:"taskLimit"`
	ReceiptLimit int         `json:"receiptLimit"`
	NodeLimit    int         `json:"nodeLimit"`
	EdgeLimit    int         `json:"edgeLimit"`
	Graph        AIRiskGraph `json:"graph"`
}

func freezeVerificationGraph(run VerificationRun, g AIRiskGraph) VerificationGraph {
	return VerificationGraph{ScopeLimit: dataGraphLinkLimit, PathLimit: dataGraphPathLimit, RunID: run.ID, Version: verificationGraphVersion, Engine: run.EngineVersion, Inspection: run.InspectionVersion,
		Behavior: behaviorBaseVersion, Observation: behaviorVersion, StepLimit: agentBehaviorStepLimit, TaskLimit: riskGraphTaskLimit, ReceiptLimit: riskGraphReceiptLimit, NodeLimit: riskGraphNodeLimit, EdgeLimit: riskGraphEdgeLimit, Graph: g}
}

func saveVerificationGraph(ctx context.Context, tx pgx.Tx, ws int64, run VerificationRun, g AIRiskGraph) (string, error) {
	snapshot := freezeVerificationGraph(run, g)
	sum := assessmentDigest(snapshot)
	_, err := tx.Exec(ctx, `INSERT INTO plume.ai_verification_graphs(workspace_id,run_id,snapshot,digest)VALUES($1,$2,$3,$4)`, ws, run.ID, snapshot, sum)
	return sum, err
}
func readVerificationGraph(ctx context.Context, tx pgx.Tx, ws, id int64) (VerificationGraph, VerificationReport, error) {
	var snapshot VerificationGraph
	var report VerificationReport
	if err := loadVerificationReport(ctx, tx, ws, id, &report); err != nil {
		return snapshot, report, err
	}
	if report.GraphDigest == "" {
		return snapshot, report, ErrNotFound
	}
	var digest string
	if err := tx.QueryRow(ctx, `SELECT snapshot,digest FROM plume.ai_verification_graphs WHERE workspace_id=$1 AND run_id=$2`, ws, id).Scan(&snapshot, &digest); err != nil {
		if err == pgx.ErrNoRows {
			err = ErrConflict
		}
		return snapshot, report, err
	}
	if snapshot.RunID != id || digest != report.GraphDigest || assessmentDigest(snapshot) != digest || len(snapshot.Graph.Nodes) != report.GraphNodes || len(snapshot.Graph.Edges) != report.GraphEdges {
		return snapshot, report, ErrConflict
	}
	return snapshot, report, nil
}

// VerificationGraphDiff describes sample differences. A link may disappear
// when a window shifts, so absence cannot prove revocation or closure.
type VerificationGraphDiff struct {
	ScopesChanged bool              `json:"scopesChanged"`
	Against       int64             `json:"against"`
	AsOf          time.Time         `json:"asOf"`
	Catalog       string            `json:"catalog"`
	Revision      int64             `json:"revision"`
	Truncated     bool              `json:"truncated"`
	RulesChanged  bool              `json:"rulesChanged"`
	OnlyOriginal  []string          `json:"onlyOriginal"`
	OnlyCompared  []AIRiskGraphNode `json:"onlyCompared"`
	Changed       []AIRiskGraphNode `json:"changed"`
	OriginalEdges []AIRiskGraphEdge `json:"originalEdges"`
	ComparedEdges []AIRiskGraphEdge `json:"comparedEdges"`
}
type VerificationGraphReview struct {
	Snapshot     VerificationGraph      `json:"snapshot"`
	Digest       string                 `json:"digest"`
	ReportDigest string                 `json:"reportDigest"`
	Diff         *VerificationGraphDiff `json:"diff,omitempty"`
}

func graphDifference(a, b VerificationGraph) VerificationGraphDiff {
	d := VerificationGraphDiff{ScopesChanged: assessmentDigest(a.Graph.DataScopes) != assessmentDigest(b.Graph.DataScopes), Against: b.RunID, AsOf: b.Graph.GeneratedAt, Catalog: b.Graph.CatalogSource, Revision: b.Graph.Revision,
		Truncated: a.Graph.Truncated || b.Graph.Truncated, RulesChanged: a.Version != b.Version || a.Engine != b.Engine || a.Inspection != b.Inspection || a.Behavior != b.Behavior || a.Observation != b.Observation,
		OnlyOriginal: []string{}, OnlyCompared: []AIRiskGraphNode{}, Changed: []AIRiskGraphNode{}, OriginalEdges: []AIRiskGraphEdge{}, ComparedEdges: []AIRiskGraphEdge{}}
	nodes := map[string]AIRiskGraphNode{}
	for _, n := range a.Graph.Nodes {
		nodes[n.ID] = n
	}
	for _, n := range b.Graph.Nodes {
		old, ok := nodes[n.ID]
		if !ok {
			d.OnlyCompared = append(d.OnlyCompared, n)
		} else if assessmentDigest(old) != assessmentDigest(n) {
			d.Changed = append(d.Changed, n)
		}
		delete(nodes, n.ID)
	}
	for _, n := range a.Graph.Nodes {
		if _, ok := nodes[n.ID]; ok {
			d.OnlyOriginal = append(d.OnlyOriginal, n.ID)
		}
	}
	edges := map[AIRiskGraphEdge]bool{}
	for _, e := range a.Graph.Edges {
		edges[e] = true
	}
	for _, e := range b.Graph.Edges {
		if !edges[e] {
			d.ComparedEdges = append(d.ComparedEdges, e)
		}
		delete(edges, e)
	}
	for _, e := range a.Graph.Edges {
		if edges[e] {
			d.OriginalEdges = append(d.OriginalEdges, e)
		}
	}
	return d
}

func (s *Store) ReviewVerificationGraph(ctx context.Context, ws, actor, id, against int64, compare bool) (out VerificationGraphReview, err error) {
	if id <= 0 || against < 0 || against == id || !compare && against != 0 {
		return out, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		a, r, e := readVerificationGraph(ctx, tx, ws, id)
		if e != nil {
			return e
		}
		out = VerificationGraphReview{Snapshot: a, Digest: r.GraphDigest, ReportDigest: r.Digest}
		if !compare {
			return nil
		}
		var b VerificationGraph
		if against == 0 {
			behavior, e := readAgentBehavior(ctx, tx, ws, a.Graph.Hours)
			if e != nil {
				return e
			}
			current, e := buildAIRiskGraph(ctx, tx, ws, behavior)
			if e != nil {
				return e
			}
			b = freezeVerificationGraph(VerificationRun{EngineVersion: aisecurity.RuntimeProtocolVersion, InspectionVersion: aisecurity.InspectionVersion}, current)
		} else {
			b, _, e = readVerificationGraph(ctx, tx, ws, against)
			if e != nil {
				return e
			}
		}
		diff := graphDifference(a, b)
		out.Diff = &diff
		return nil
	})
	if err != nil {
		return VerificationGraphReview{}, storeError(err)
	}
	return out, nil
}

type VerificationExport struct {
	ID           int64     `json:"id"`
	ActorID      int64     `json:"actorId"`
	PreparedAt   time.Time `json:"preparedAt"`
	Format       string    `json:"format"`
	ReportDigest string    `json:"reportDigest"`
	GraphDigest  string    `json:"graphDigest,omitempty"`
	FileDigest   string    `json:"fileDigest"`
	Bytes        int       `json:"bytes"`
}

func (s *Store) PrepareVerificationExport(ctx context.Context, ws, actor, id int64, format, reportDigest string, file []byte) (out VerificationExport, err error) {
	if !slices.Contains([]string{"markdown", "graph_json"}, format) || len(file) == 0 || len(file) > 1<<20 {
		return out, ErrInvalid
	}
	sum := fmt.Sprintf("%x", sha256.Sum256(file))
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		var r VerificationReport
		if e := loadVerificationReport(ctx, tx, ws, id, &r); e != nil {
			return e
		}
		if reportDigest != r.Digest || format == "graph_json" && r.GraphDigest == "" {
			return ErrConflict
		}
		if r.GraphDigest != "" {
			if _, _, e := readVerificationGraph(ctx, tx, ws, id); e != nil {
				return e
			}
		}
		return tx.QueryRow(ctx, `INSERT INTO plume.ai_verification_exports(workspace_id,run_id,actor_id,format,report_digest,graph_digest,file_digest,byte_count)
   VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id,actor_id,prepared_at,format,report_digest,graph_digest,file_digest,byte_count`,
			ws, id, actor, format, r.Digest, r.GraphDigest, sum, len(file)).Scan(&out.ID, &out.ActorID, &out.PreparedAt, &out.Format, &out.ReportDigest, &out.GraphDigest, &out.FileDigest, &out.Bytes)
	})
	if err != nil {
		return VerificationExport{}, storeError(err)
	}
	return out, nil
}

func (s *Store) VerificationExports(ctx context.Context, ws, actor, id, before int64) (out []VerificationExport, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		var report VerificationReport
		if e := loadVerificationReport(ctx, tx, ws, id, &report); e != nil {
			return e
		}
		rows, e := tx.Query(ctx, `SELECT id,actor_id,prepared_at,format,report_digest,graph_digest,file_digest,byte_count FROM plume.ai_verification_exports
  WHERE workspace_id=$1 AND run_id=$2 AND ($3::bigint=0 OR id<$3) ORDER BY id DESC LIMIT 30`, ws, id, before)
		if e != nil {
			return e
		}
		out, e = pgx.CollectRows(rows, pgx.RowToStructByPos[VerificationExport])
		return e
	})
	if err != nil {
		return nil, storeError(err)
	}
	return out, nil
}

// A run can outlive the individual events it sampled. Resolve all retained
// references for the history page together, without mutating the report.
func annotateReceiptAvailability(ctx context.Context, tx pgx.Tx, ws int64, runs []VerificationRun) error {
	refs := map[int64][]*bool{}
	for _, r := range runs {
		if r.Retest != nil {
			for i := range r.Retest.Items {
				v := &r.Retest.Items[i]
				if v.ReceiptID > 0 {
					refs[v.ReceiptID] = append(refs[v.ReceiptID], &v.ReceiptUnavailable)
				}
			}
		}
		for _, a := range r.Evidence.Items {
			for i := range a.Checks {
				c := &a.Checks[i]
				if c.ReceiptID > 0 {
					refs[c.ReceiptID] = append(refs[c.ReceiptID], &c.ReceiptUnavailable)
				}
			}
		}
	}
	if len(refs) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(refs))
	for id := range refs {
		ids = append(ids, id)
	}
	rows, e := tx.Query(ctx, `SELECT e.id FROM plume.retained_ai_runtime_events e JOIN plume.ai_security_runtime_sources s ON s.id=e.source_id WHERE s.workspace_id=$1 AND e.id=ANY($2::bigint[])`, ws, ids)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if e = rows.Scan(&id); e != nil {
			return e
		}
		delete(refs, id)
	}
	if e = rows.Err(); e != nil {
		return e
	}
	for _, flags := range refs {
		for _, p := range flags {
			*p = true
		}
	}
	return nil
}
