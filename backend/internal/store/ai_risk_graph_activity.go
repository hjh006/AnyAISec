package store

import (
	"context"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

type riskGraphTask struct {
	AIRiskGraphNode
	parent, root, catalog, app, principal string
	depth                                 int
}

// Resolve a bounded number of current observations first, then recent tasks
// without observations. Ancestors may predate the reporting window.
const riskGraphTaskSQL = `
WITH RECURSIVE recent AS (
 SELECT id,created_at FROM plume.ai_gateway_tasks
 WHERE workspace_id=$1 AND created_at BETWEEN $3 AND $4 ORDER BY created_at DESC,id DESC LIMIT $5
), picked AS (
 SELECT id,created_at,array_position($2::text[],id) AS priority FROM (
   SELECT * FROM recent
   UNION
   SELECT id,created_at FROM plume.ai_gateway_tasks WHERE workspace_id=$1 AND id=ANY($2::text[]) AND created_at<=$4
 ) candidates
 ORDER BY priority NULLS LAST,created_at DESC,id DESC LIMIT $5
), family AS (
 SELECT t.id AS leaf,t.id,t.parent_task_id,t.root_task_id,t.depth,t.application_id,t.principal_id,
        t.configuration->>'catalogDigest' AS catalog,t.configuration->>'expiresAt' AS expiry,t.status
 FROM picked p JOIN plume.ai_gateway_tasks t ON t.workspace_id=$1 AND t.id=p.id
 WHERE t.parent_task_id=COALESCE(t.configuration->>'parentTaskId','')
 UNION ALL
 SELECT f.leaf,t.id,t.parent_task_id,t.root_task_id,t.depth,t.application_id,t.principal_id,
        f.catalog,t.configuration->>'expiresAt',t.status
 FROM family f JOIN plume.ai_gateway_tasks t
 ON t.workspace_id=$1 AND t.id=f.parent_task_id AND t.depth=f.depth-1
 AND t.root_task_id=f.root_task_id AND t.application_id=f.application_id AND t.principal_id=f.principal_id
 AND t.configuration->>'catalogDigest'=f.catalog AND t.parent_task_id=COALESCE(t.configuration->>'parentTaskId','')
)
SELECT f.leaf,f.id,f.parent_task_id,f.root_task_id,f.depth,f.application_id,f.principal_id,f.catalog,f.expiry,f.status
FROM family f JOIN picked p ON p.id=f.leaf
ORDER BY p.priority NULLS LAST,p.created_at DESC,p.id DESC,f.depth`

func (g *riskGraphBuilder) tasks(ctx context.Context, tx pgx.Tx, ws int64, priority []string) (map[string]riskGraphTask, error) {
	start := g.GeneratedAt.Add(-time.Duration(g.Hours) * time.Hour)
	rows, err := tx.Query(ctx, riskGraphTaskSQL, ws, priority, start, g.GeneratedAt, riskGraphTaskLimit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := map[string]riskGraphTask{}
	var previous string
	leaves := 0
	for rows.Next() {
		var t riskGraphTask
		var leaf, expiry string
		if err = rows.Scan(&leaf, &t.ID, &t.parent, &t.root, &t.depth, &t.app, &t.principal, &t.catalog, &expiry, &t.Status); err != nil {
			return nil, err
		}
		if previous != leaf {
			previous = leaf
			leaves++
			if leaves > riskGraphTaskLimit {
				g.Truncated = true
				break
			}
		}
		if _, ok := found[t.ID]; ok {
			continue
		}
		parent, linked := found[t.parent]
		if !gatewayReserveID.MatchString(t.ID) || t.depth == 0 && (t.root != t.ID || t.parent != "") ||
			t.depth > 0 && (!linked || parent.root != t.root || parent.depth+1 != t.depth || parent.catalog != t.catalog || parent.app != t.app || parent.principal != t.principal) {
			g.Truncated = true
			continue
		}
		t.Kind = "task"
		expires, err := time.Parse(time.RFC3339Nano, expiry)
		if err != nil {
			return nil, ErrConflict
		}
		if t.catalog != g.digest {
			t.Status = "historical"
		} else if t.Status == "active" && !expires.After(g.GeneratedAt) {
			t.Status = "expired"
		}
		found[t.ID] = t
		if linked {
			g.link(parent.AIRiskGraphNode, t.AIRiskGraphNode, "task", "task_delegation", AgentBehaviorStep{})
		}
		g.link(g.asset("application", t.app, t.catalog), t.AIRiskGraphNode, "task", "application_task", AgentBehaviorStep{})
		g.link(g.asset("principal", t.principal, t.catalog), t.AIRiskGraphNode, "task", "principal_task", AgentBehaviorStep{})
	}
	return found, rows.Err()
}

// Resolve only the selected, still-retained receipts. Preserve the final
// reserved model after fallback. An inherited document restriction is not a
// new read, so only a directly selected, server-pinned source can form an edge.
const riskGraphReceiptSQL = `
SELECT e.id,s.task_id,s.id,s.kind,r.model_id,s.tool_id,
       ARRAY(SELECT src->>'documentId' FROM jsonb_array_elements(r.authorized->'taskSources') src
             WHERE s.document_ids ? (src->>'documentId'))
FROM plume.retained_structured_results e
JOIN plume.ai_gateway_reservations r ON r.workspace_id=e.workspace_id AND r.id=e.reservation_id
 AND r.last_audit->>'eventId'=e.event_id
JOIN plume.ai_gateway_task_steps s ON s.workspace_id=r.workspace_id
 AND s.task_id=r.authorized->>'taskId' AND s.step_id=r.authorized->>'taskStepId'
 AND s.step_digest=r.authorized->>'taskStepDigest' AND s.kind=r.authorized->>'kind'
 AND s.lease_chain_digest=r.authorized->>'leaseChainDigest'
WHERE e.workspace_id=$1 AND e.source_id IS NULL AND e.id=ANY($2::bigint[])`

type riskGraphReceipt struct {
	AgentBehaviorStep
	model, tool string
	documents   []string
}

func (g *riskGraphBuilder) addActivity(ctx context.Context, tx pgx.Tx, ws int64, behavior AgentBehaviorReport) error {
	// Reserve space for evidence linked to findings before sampling other work.
	var ids []int64
	var priority []string
	seen := map[int64]bool{}
	taskSeen := map[string]bool{}
	pick := func(s AgentBehaviorStep) {
		if seen[s.ReceiptID] {
			return
		}
		seen[s.ReceiptID] = true
		if len(ids) >= riskGraphReceiptLimit || !taskSeen[s.TaskID] && len(priority) >= riskGraphTaskLimit {
			g.Truncated = true
			return
		}
		ids = append(ids, s.ReceiptID)
		if !taskSeen[s.TaskID] {
			priority = append(priority, s.TaskID)
			taskSeen[s.TaskID] = true
		}
	}
	for _, finding := range behavior.Findings {
		for _, step := range finding.Timeline {
			pick(step)
		}
	}
	for i := len(behavior.graphSteps) - 1; i >= 0; i-- {
		pick(behavior.graphSteps[i])
	}
	tasks, err := g.tasks(ctx, tx, ws, priority)
	if err != nil || len(ids) == 0 {
		return err
	}
	rows, err := tx.Query(ctx, riskGraphReceiptSQL, ws, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	receipts := map[int64]riskGraphReceipt{}
	for rows.Next() {
		var r riskGraphReceipt
		if err = rows.Scan(&r.ReceiptID, &r.TaskID, &r.StepID, &r.Kind, &r.model, &r.tool, &r.documents); err != nil {
			return err
		}
		receipts[r.ReceiptID] = r
	}
	if err = rows.Err(); err != nil {
		return err
	}
	valid := map[int64]riskGraphReceipt{}
	for _, step := range behavior.graphSteps {
		r, ok := receipts[step.ReceiptID]
		if !ok || r.StepID != step.StepID || r.TaskID != step.TaskID || r.Kind != step.Kind || tasks[step.TaskID].ID == "" {
			g.Truncated = true
			continue
		}
		r.AgentBehaviorStep = step
		valid[step.ReceiptID] = r
	}
	g.riskTools = map[int64]bool{}
	for _, finding := range behavior.Findings {
		complete := len(finding.Timeline) > 0
		for _, s := range finding.Timeline {
			if v, ok := valid[s.ReceiptID]; !ok || v.AgentBehaviorStep != s || tasks[s.TaskID].root != finding.RootTaskID {
				complete = false
			}
		}
		if !complete {
			g.Truncated = true
			continue
		}
		last := finding.Timeline[len(finding.Timeline)-1]
		id := g.key.ref("risk-finding", finding.RootTaskID+"/"+finding.Rule+"/"+strconv.FormatInt(last.ReceiptID, 10))
		node := AIRiskGraphNode{ID: id, Kind: "finding", Status: "observed", Rule: finding.Rule, Severity: finding.Severity, OccurredAt: &finding.OccurredAt}
		for _, s := range finding.Timeline {
			if s.Kind == "tool" {
				g.riskTools[s.ReceiptID] = true
			}
			g.link(tasks[s.TaskID].AIRiskGraphNode, node, "observed", "task_finding", s)
		}
	}
	for i := len(behavior.graphSteps) - 1; i >= 0; i-- {
		r, ok := valid[behavior.graphSteps[i].ReceiptID]
		if !ok {
			continue
		}
		task := tasks[r.TaskID]
		connect := func(kind, id string) {
			g.link(task.AIRiskGraphNode, g.asset(kind, id, task.catalog), "observed", "task_"+kind, r.AgentBehaviorStep)
		}
		switch r.Kind {
		case "tool":
			connect("tool", r.tool)
		case "model":
			connect("model", r.model)
		}
		if r.Outcome == "succeeded" && (r.Kind == "rag" || r.Kind == "model") {
			for _, id := range r.documents {
				connect("document", id)
			}
		}
	}
	return nil
}
