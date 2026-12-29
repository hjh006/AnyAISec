package store

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	agentBehaviorStepLimit    = 2000
	agentBehaviorFindingLimit = 50
)

// AgentBehaviorReport summarizes task evidence using workspace references.
// It confers no execution or containment authority.
type AgentBehaviorReport struct {
	Evaluation    *BehaviorEvaluation `json:"evaluation,omitempty"`
	sampleLimited bool
	baselines     map[behaviorProfile]bool
	Observation   *BehaviorObservation `json:"observation,omitempty"`
	points        []behaviorPoint
	hits          map[behaviorHit]bool
	Coverage      []GatewayCoverage `json:"coverage,omitempty"`
	graphSteps    []AgentBehaviorStep
	Hours         int                    `json:"hours"`
	GeneratedAt   time.Time              `json:"generatedAt"`
	ScannedSteps  int                    `json:"scannedSteps"`
	VerifiedSteps int                    `json:"verifiedSteps"`
	RootCount     int                    `json:"rootCount"`
	FindingCount  int                    `json:"findingCount"`
	Truncated     bool                   `json:"truncated"`
	Findings      []AgentBehaviorFinding `json:"findings"`
}

type AgentBehaviorFinding struct {
	Rule           string              `json:"rule"`
	Severity       string              `json:"severity"`
	RootTaskID     string              `json:"rootTaskId"`
	ApplicationRef string              `json:"applicationRef"`
	PrincipalRef   string              `json:"principalRef"`
	OccurredAt     time.Time           `json:"occurredAt"`
	Timeline       []AgentBehaviorStep `json:"timeline"`
}

type AgentBehaviorStep struct {
	TaskID            string    `json:"taskId"`
	ParentTaskID      string    `json:"parentTaskId,omitempty"`
	StepID            int64     `json:"stepId"`
	ReceiptID         int64     `json:"receiptId"`
	Kind              string    `json:"kind"`
	Outcome           string    `json:"outcome"`
	At                time.Time `json:"at"`
	SettlementPending bool      `json:"settlementPending,omitempty"`
}

type behaviorPoint struct {
	AgentBehaviorStep
	root, application, principal   string
	catalog, code, category, lease string
	rebind                         int64
	reboundAt                      time.Time
	admitted                       time.Time
	sources                        []string
}

// Sample before filtering terminal evidence, so missing/expired receipts and
// in-flight work remain visible as coverage gaps. Step admission and closure
// use the database clock. A node's reported time does not order other nodes.
// Replay the stored ancestry (depth is constrained to 0..4), never a client
// trace ID. Every link must stay inside the original identity and catalog.
// CatalogTaskSource derives contentDigest from catalog and document identity.
// Compare only those server-pinned references, never document names or bodies.
const agentBehaviorSQL = `
WITH RECURSIVE sampled AS (
 SELECT id,task_id,step_id,step_digest,kind,status,document_ids,lease_chain_digest,
        created_at,completed_at,closure_evidence
 FROM plume.ai_gateway_task_steps
 WHERE workspace_id=$1 AND created_at >= $2 AND created_at <= $3
 ORDER BY created_at DESC,id DESC LIMIT $4
), lineage AS (
 SELECT t.id AS leaf,t.parent_task_id AS leaf_parent,t.scope_digest AS leaf_scope,
        t.id,t.parent_task_id,t.root_task_id,t.depth,t.application_id,t.principal_id,
        t.configuration->>'catalogDigest' AS catalog
 FROM (SELECT DISTINCT task_id FROM sampled) s
 JOIN plume.ai_gateway_tasks t ON t.workspace_id=$1 AND t.id=s.task_id
 WHERE t.parent_task_id=COALESCE(t.configuration->>'parentTaskId','')
 UNION ALL
 SELECT a.leaf,a.leaf_parent,a.leaf_scope,p.id,p.parent_task_id,p.root_task_id,
        p.depth,p.application_id,p.principal_id,a.catalog
 FROM lineage a JOIN plume.ai_gateway_tasks p
   ON p.workspace_id=$1 AND p.id=a.parent_task_id AND p.depth=a.depth-1
   AND p.root_task_id=a.root_task_id AND p.application_id=a.application_id
   AND p.principal_id=a.principal_id AND p.configuration->>'catalogDigest'=a.catalog
   AND p.parent_task_id=COALESCE(p.configuration->>'parentTaskId','')
)
SELECT s.id,s.task_id,s.kind,s.status,s.created_at,COALESCE(s.completed_at,e.received_at,s.created_at),
       COALESCE(t.root_task_id,''),COALESCE(t.leaf_parent,''),
       COALESCE(t.application_id,''),COALESCE(t.principal_id,''),COALESCE(t.catalog,''),
       COALESCE(e.id,0),COALESCE(e.result->>'decision',''),
       COALESCE(e.result#>>'{execution,outcome}',''),
       COALESCE(e.result#>'{execution,attempted}'='true'::jsonb,false),
       CASE WHEN e.result->'categories' ?| ARRAY['email','phone','national_id','financial_account','credential','business','confidential']
         THEN ARRAY(SELECT src->>'contentDigest' FROM jsonb_array_elements(r.authorized->'taskSources') src
                    WHERE (s.kind='tool' OR s.document_ids ? (src->>'documentId'))
                      AND length(src->>'contentDigest')=64) END,
       COALESCE(e.result->>'code',''),COALESCE(s.lease_chain_digest,''),
       CASE WHEN e.result->'categories' ? 'credential' THEN 'credential'
            WHEN e.result->'categories' ?| ARRAY['phone','email','personal','national_id','financial_account','sensitive_personal'] THEN 'personal'
            WHEN e.result->'categories' ?| ARRAY['business','confidential'] THEN 'business'
            ELSE 'other' END
FROM sampled s
LEFT JOIN lineage t ON t.leaf=s.task_id AND t.depth=0 AND t.parent_task_id='' AND t.id=t.root_task_id
LEFT JOIN plume.ai_gateway_reservations r
 ON r.workspace_id=$1 AND r.request_id=COALESCE(s.closure_evidence->>'requestId',s.step_id)
 AND (r.request_id=s.step_id OR r.parent_request_id=s.step_id)
 AND r.authorized->>'taskId'=s.task_id AND r.authorized->>'taskStepId'=s.step_id
 AND r.authorized->>'taskStepDigest'=s.step_digest AND r.authorized->>'kind'=s.kind
 AND r.authorized->>'leaseChainDigest'=s.lease_chain_digest
 AND r.application_id=t.application_id AND r.authorized->>'principalId'=t.principal_id
 AND r.authorized->>'catalogDigest'=t.catalog
 AND r.last_audit#>>'{decision,taskId}'=s.task_id
 AND r.last_audit#>>'{decision,leaseChainDigest}'=s.lease_chain_digest
 AND r.last_audit#>>'{decision,taskScopeDigest}'=t.leaf_scope
 AND ((r.state='settled' AND r.last_audit=s.closure_evidence
       AND s.status IN ('completed','closed') AND s.completed_at BETWEEN s.created_at AND $3)
      -- Some nodes close only successful steps. Accept an original, non-fallback
      -- pre-dispatch refusal or failed/held tool report without inferring success.
      OR (s.status='admitted' AND s.closure_evidence IS NULL AND s.completed_at IS NULL
          AND r.parent_request_id='' AND
            ((r.state='unknown' AND s.kind='tool')
             OR (r.state='settled' AND r.last_audit#>>'{execution,outcome}'='not_attempted'))))
LEFT JOIN plume.retained_structured_results e
 ON e.workspace_id=$1 AND e.reservation_id=r.id AND e.source_id IS NULL AND COALESCE(e.source_id,0)=0
 AND e.received_at BETWEEN s.created_at AND $3
 AND e.event_id=r.last_audit->>'eventId' AND e.result->>'eventId'=e.event_id
 AND e.result->>'kind'=s.kind AND e.result->>'decision'=r.last_audit#>>'{decision,outcome}'
 AND e.result->'execution'=r.last_audit->'execution'
 AND COALESCE(e.result->'categories','[]'::jsonb)=COALESCE(NULLIF(r.last_audit#>'{decision,categories}','null'::jsonb),'[]'::jsonb)
ORDER BY s.created_at DESC,s.id DESC`

func (s *Store) AgentBehavior(ctx context.Context, ws, actor int64, hours int) (AgentBehaviorReport, error) {
	if hours != 24 && hours != 168 {
		return AgentBehaviorReport{}, ErrInvalid
	}
	var report AgentBehaviorReport
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, false)
		if e != nil {
			return e
		}
		report, e = readAgentBehavior(ctx, tx, ws, hours)
		if e != nil {
			return e
		}
		evidence, e := continuousEvidence(ctx, tx, ws)
		if e != nil {
			return e
		}
		report.Evaluation, e = evaluateBehavior(ctx, tx, ws, actor, role, report, evidence)
		return e
	})
	return report, storeError(err)
}

// Callers verify membership or acquire the workspace plan before reading.
func readAgentBehavior(ctx context.Context, tx pgx.Tx, ws int64, hours int) (AgentBehaviorReport, error) {
	report := AgentBehaviorReport{Hours: hours, Findings: []AgentBehaviorFinding{}}
	key, e := loadFlowResultKey(ctx, tx, ws)
	if e != nil {
		return AgentBehaviorReport{}, e
	}
	if e = tx.QueryRow(ctx, `SELECT transaction_timestamp()`).Scan(&report.GeneratedAt); e != nil {
		return AgentBehaviorReport{}, e
	}
	start := report.GeneratedAt.Add(-time.Duration(hours) * time.Hour)
	points, e := sampleBehavior(ctx, tx, ws, key, start, report.GeneratedAt, &report)
	if e != nil {
		return AgentBehaviorReport{}, e
	}
	if e = report.observeBehavior(ctx, tx, ws, key, start, points); e != nil {
		return AgentBehaviorReport{}, e
	}
	report.points = points
	report.analyze(key, points)
	return report, nil
}

func sampleBehavior(ctx context.Context, tx pgx.Tx, ws int64, key flowResultKey, start, stop time.Time, report *AgentBehaviorReport) ([]behaviorPoint, error) {
	rows, e := tx.Query(ctx, agentBehaviorSQL, ws, start, stop, agentBehaviorStepLimit+1)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	matrix := gatewayMatrix{}
	var points []behaviorPoint
	for rows.Next() {
		if report.ScannedSteps == agentBehaviorStepLimit {
			report.Truncated = true
			report.sampleLimited = true
			break
		}
		report.ScannedSteps++
		var p behaviorPoint
		var status, decision, catalog string
		var attempted bool
		if e = rows.Scan(&p.StepID, &p.TaskID, &p.Kind, &status, &p.admitted, &p.At, &p.root, &p.ParentTaskID,
			&p.application, &p.principal, &catalog, &p.ReceiptID, &decision, &p.Outcome, &attempted, &p.sources, &p.code, &p.lease, &p.category); e != nil {
			return nil, e
		}
		p.catalog = catalog
		entry := matrix.sample(key, p.application, catalog)
		if p.ReceiptID == 0 || !gatewayReserveID.MatchString(p.TaskID) || !gatewayReserveID.MatchString(p.root) ||
			p.ParentTaskID != "" && !gatewayReserveID.MatchString(p.ParentTaskID) {
			continue
		}
		switch {
		case status == "completed" && decision == "allow" && attempted && p.Outcome == "succeeded":
		case status == "admitted" && attempted && (p.Outcome == "blocked_output" || p.Outcome == "failed"):
			p.SettlementPending = true
		case (status == "closed" || status == "admitted") && decision == "deny" && !attempted && p.Outcome == "not_attempted":
			p.Outcome = "denied"
			// Offline nodes can upload and close hours of denied requests
			// together. Count the original admissions, never the replay burst.
			p.At = p.admitted
		default:
			continue
		}
		entry.valid(p)
		points = append(points, p)
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	matrix.finish(report)
	return points, nil
}

// Evidence is deduplicated by root and rule. A shared catalog source is
// evidence of inherited restrictions, not of the tool receiving document text.
func (r *AgentBehaviorReport) analyze(key flowResultKey, points []behaviorPoint) {
	r.VerifiedSteps = len(points)
	slices.SortFunc(points, func(a, b behaviorPoint) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.StepID, b.StepID))
	})
	type history struct {
		denials []AgentBehaviorStep
		reads   map[string][]int
		latest  map[string]AgentBehaviorFinding
	}
	trees := map[string]*history{}
	for i, p := range points {
		h := trees[p.root]
		if h == nil {
			h = &history{reads: map[string][]int{}, latest: map[string]AgentBehaviorFinding{}}
			trees[p.root] = h
		}
		record := func(rule, severity string, timeline []AgentBehaviorStep) {
			r.hit(rule, p.ReceiptID)
			h.latest[rule] = AgentBehaviorFinding{
				RootTaskID: p.root, Rule: rule, Severity: severity, OccurredAt: p.At, Timeline: timeline,
				ApplicationRef: taskEvidenceRef(key, "application", p.application), PrincipalRef: taskEvidenceRef(key, "principal", p.principal),
			}
		}
		step := p.AgentBehaviorStep
		r.graphSteps = append(r.graphSteps, step)
		if p.Outcome == "denied" {
			if p.code == "tool_approval_required_or_mismatched" {
				continue
			}
			h.denials = append(h.denials, step)
			if n := len(h.denials); n >= 3 && p.At.Sub(h.denials[n-3].At) <= 10*time.Minute {
				record("repeated_denials", "medium", h.denials[n-3:])
			}
			continue
		}
		if p.Kind != "tool" {
			if p.Outcome == "succeeded" {
				for _, src := range p.sources {
					h.reads[src] = append(h.reads[src], i)
				}
			}
			continue
		}
		if p.Outcome == "blocked_output" {
			record("blocked_tool_output", "high", []AgentBehaviorStep{step})
		}
		var read AgentBehaviorStep
		for _, src := range p.sources {
			indices := h.reads[src]
			// Ignore overlapping requests even if tool settlement arrived later.
			index, _ := slices.BinarySearchFunc(indices, p.admitted, func(i int, t time.Time) int { return points[i].At.Compare(t) })
			if index > 0 && points[indices[index-1]].At.After(read.At) {
				read = points[indices[index-1]].AgentBehaviorStep
			}
		}
		if !read.At.IsZero() && p.At.Sub(read.At) <= 30*time.Minute {
			record("sensitive_then_tool", "medium", []AgentBehaviorStep{read, step})
		}
	}
	r.RootCount = len(trees)
	for _, h := range trees {
		for _, f := range h.latest {
			r.Findings = append(r.Findings, f)
		}
	}
	slices.SortFunc(r.Findings, func(a, b AgentBehaviorFinding) int {
		return cmp.Or(b.OccurredAt.Compare(a.OccurredAt), cmp.Compare(a.RootTaskID, b.RootTaskID), cmp.Compare(a.Rule, b.Rule))
	})
	r.FindingCount = len(r.Findings)
	if r.FindingCount > agentBehaviorFindingLimit {
		// Don't let recent low-severity traffic displace an earlier blocked
		// tool action or a correlated task. Keep newest first within a tier.
		rank := func(f AgentBehaviorFinding) int {
			switch {
			case f.Severity == "high":
				return 0
			case len(trees[f.RootTaskID].latest) > 1:
				return 1
			case f.Rule == "sensitive_then_tool":
				return 2
			default:
				return 3
			}
		}
		slices.SortStableFunc(r.Findings, func(a, b AgentBehaviorFinding) int {
			return cmp.Compare(rank(a), rank(b))
		})
		r.Truncated = true
		r.Findings = r.Findings[:agentBehaviorFindingLimit]
	}
}
