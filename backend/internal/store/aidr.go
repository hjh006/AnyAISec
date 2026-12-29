package store

import (
	"cmp"
	"context"
	"encoding/hex"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aidranalysis"
	"github.com/jackc/pgx/v5"
)

// Each origin has its own upper bound. Collector bursts must never push
// trusted gateway receipts out of the analysis window.
const aidrSampleLimit = 1000

type AIDREvent struct {
	aidranalysis.Event
	SourceID      int64  `json:"sourceId,omitempty"`
	Product       string `json:"product,omitempty"`
	DefenseCaseID int64  `json:"defenseCaseId,omitempty"`
}

type AIDRWindow struct {
	GeneratedAt   time.Time              `json:"generatedAt"`
	Hours         int                    `json:"hours"`
	ScannedSteps  int                    `json:"scannedSteps"`
	VerifiedSteps int                    `json:"verifiedSteps"`
	Truncated     bool                   `json:"truncated"`
	Events        []AIDREvent            `json:"events"`
	Findings      []aidranalysis.Finding `json:"findings"`
}

type AIDRDashboard struct {
	AIDRWindow
	Policy       DefensePolicy  `json:"policy"`
	Proofs       []DefenseProof `json:"proofs"`
	CanOperate   bool           `json:"canOperate"`
	CanConfigure bool           `json:"canConfigure"`
}

func (s *Store) AIDR(ctx context.Context, ws, actor int64, hours int) (v AIDRDashboard, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, defenseRead, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, false)
		if e != nil {
			return e
		}
		v.CanOperate, v.CanConfigure = checkEditor(role), role == "owner"
		if v.AIDRWindow, e = runtimeEvidenceWindow(ctx, tx, ws, hours); e != nil {
			return e
		}
		if v.Policy, e = readDefensePolicy(ctx, tx, ws); e != nil {
			return e
		}
		if v.Proofs, e = readDefenseProofs(ctx, tx, ws, 0, math.MaxInt64, 20); e != nil {
			return e
		}
		if v.Proofs == nil {
			v.Proofs = []DefenseProof{}
		}
		if len(v.Findings) > 200 {
			v.Findings = v.Findings[:200]
			v.Truncated = true
		}
		return nil
	})
	return v, storeError(err)
}

// Normalize only established evidence. In particular, an unresolved approval
// is not a denied attack, and a blocked output is not a pre-execution refusal.
func aidrStep(p behaviorPoint) (kind, severity string) {
	switch {
	case p.Outcome == "blocked_output":
		return "output_blocked", "P1"
	case p.Outcome == "denied":
		switch {
		case p.code == "tool_approval_required_or_mismatched":
			return "", ""
		case strings.HasPrefix(p.code, "context_instruction_"):
			return "injection", "P1"
		case p.code == "tool_input_category_denied" || p.code == "tool_input_configured_pattern_match":
			return "sensitive_egress", "P1"
		case p.Kind == "tool":
			return "tool_blocked", "P1"
		case p.code == "document_acl_denied" || p.category == "credential":
			return "denied", "P1"
		default:
			return "denied", "P2"
		}
	case p.Outcome != "succeeded":
		return "", ""
	case p.Kind == "tool":
		return "tool", "P3"
	case p.Kind == "rag" && (len(p.sources) > 0 || p.category != "other" && p.category != ""):
		return "sensitive_read", "P3"
	case p.Kind == "model":
		return "model", "P3"
	default:
		return "allowed", "P3"
	}
}

func runtimeEvidenceWindow(ctx context.Context, tx pgx.Tx, ws int64, hours int) (v AIDRWindow, err error) {
	if hours != 24 && hours != 168 {
		return v, ErrInvalid
	}
	v.Hours = hours
	v.Events = []AIDREvent{}
	var days int
	err = tx.QueryRow(ctx, `SELECT transaction_timestamp(),result_retention_days FROM plume.workspaces WHERE id=$1`, ws).Scan(&v.GeneratedAt, &days)
	if err != nil {
		return v, err
	}
	v.Truncated = days*24 < hours
	start := v.GeneratedAt.Add(-time.Duration(min(days*24, hours)) * time.Hour)
	key, e := loadFlowResultKey(ctx, tx, ws)
	if e != nil {
		return v, e
	}
	alias := func(domain, val string) string { return hex.EncodeToString(key.mac("aidr", domain, []byte(val))) }
	var sample AgentBehaviorReport
	points, e := sampleBehavior(ctx, tx, ws, key, start, v.GeneratedAt, &sample)
	if e != nil {
		return v, e
	}
	if e = markLeaseChanges(ctx, tx, ws, points); e != nil {
		return v, e
	}
	v.ScannedSteps, v.VerifiedSteps = sample.ScannedSteps, len(points)
	v.Truncated = v.Truncated || sample.Truncated
	// Keep the task's identity and timestamps when the same receipt also
	// has a defense case. Case links have their own bounded lookup so a
	// burst of unrelated denials cannot displace them.
	linked := map[int64]int{}
	leases := map[int64]bool{}
	for _, p := range points {
		kind, sev := aidrStep(p)
		if kind == "" {
			continue
		}
		ref := alias("root", p.root)
		if p.rebind > 0 && !leases[p.rebind] && !p.reboundAt.Before(start) {
			leases[p.rebind] = true
			v.Events = append(v.Events, AIDREvent{Event: aidranalysis.Event{
				ID: fmt.Sprintf("lease:%d", p.rebind), EntityRef: ref, Source: "gateway", Kind: "credential_rebind", Severity: "P3", ObservedAt: p.reboundAt.UTC()}})
		}
		if p.Outcome == "denied" || p.Outcome == "blocked_output" {
			linked[p.ReceiptID] = len(v.Events)
		}
		v.Events = append(v.Events, AIDREvent{Event: aidranalysis.Event{
			ID: fmt.Sprintf("gateway:%d", p.ReceiptID), EntityRef: ref, Source: "gateway", Kind: kind, Severity: sev, ObservedAt: p.At.UTC()}})
	}
	// Denials can precede task creation. Check the original result before
	// sampling: a pending approval, failed dispatch or unknown tool outcome
	// can also carry decision=deny, but is not a pre-dispatch refusal.
	rows, e := tx.Query(ctx, `SELECT e.ref_id,e.case_id,e.signal,e.observed_at,e.credential_id,e.categories,
          r.result#>>'{execution,outcome}'
        FROM plume.ai_defense_evidence e
        JOIN plume.retained_structured_results r ON r.workspace_id=e.workspace_id AND r.id=e.ref_id AND r.source_id IS NULL
        WHERE e.workspace_id=$1 AND e.origin='gateway' AND e.outcome='blocked'
        AND (r.result#>>'{execution,outcome}'='blocked_output' OR
             (r.result#>>'{execution,outcome}'='not_attempted' AND r.result->>'decision'='deny'
              AND r.result->>'code'<>'tool_approval_required_or_mismatched'))
        AND e.observed_at BETWEEN $2 AND $3 ORDER BY e.observed_at DESC,e.id DESC LIMIT $4`, ws, start, v.GeneratedAt, aidrSampleLimit+1)
	if e != nil {
		return v, e
	}
	count := 0
	for rows.Next() {
		count++
		if count > aidrSampleLimit {
			v.Truncated = true
			break
		}
		var id, caseID, cred int64
		var hit defenseHit
		var outcome string
		var at time.Time
		if e = rows.Scan(&id, &caseID, &hit.Signal, &at, &cred, &hit.Categories, &outcome); e != nil {
			rows.Close()
			return v, e
		}
		if i, exists := linked[id]; exists {
			v.Events[i].DefenseCaseID = caseID
			delete(linked, id)
			continue
		}
		// A case's aggregate priority may have escalated on a later receipt.
		rankDefense(&hit)
		kind := "denied"
		switch {
		case outcome == "blocked_output":
			kind = "output_blocked"
		case hit.Signal == "injection":
			kind = "injection"
		case hit.Signal == "sensitive_tool":
			kind = "sensitive_egress"
		case hit.Signal == "sensitive_output":
			kind = "output_blocked"
		case hit.Signal == "tool_abuse":
			kind = "tool_blocked"
		}
		// Unbound receipts must never be joined via a common zero credential.
		entity := alias("credential", fmt.Sprint(cred))
		if cred == 0 {
			entity = alias("receipt", fmt.Sprint(id))
		}
		v.Events = append(v.Events, AIDREvent{DefenseCaseID: caseID, Event: aidranalysis.Event{
			ID: fmt.Sprintf("gateway:%d", id), EntityRef: entity, Source: "gateway", Kind: kind, Severity: fmt.Sprintf("P%d", hit.Priority), ObservedAt: at.UTC()}})
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return v, e
	}
	// The original tool was dispatched, but the provider did not return
	// a conclusive result. Never convert a missing reply into a denial.
	rows, e = tx.Query(ctx, `SELECT e.id,e.received_at,coalesce(t.root_task_id,'') FROM plume.security_work_items w
      JOIN plume.retained_structured_results e ON e.workspace_id=w.workspace_id AND e.id=w.source_id
      JOIN plume.ai_gateway_reservations r ON r.workspace_id=e.workspace_id AND r.id=e.reservation_id
      LEFT JOIN plume.ai_gateway_tasks t ON t.workspace_id=r.workspace_id AND t.id=r.authorized->>'taskId'
      WHERE w.workspace_id=$1 AND w.kind='execution' AND w.signal=$2 AND w.state<>'closed'
        AND e.source_id IS NULL AND e.result->>'kind'='tool' AND e.result->>'stage'='completed'
        AND e.result#>>'{execution,attempted}'='true' AND e.result#>>'{execution,outcome}'='unknown'
        AND r.state='unknown' AND e.received_at BETWEEN $3 AND $4
      ORDER BY e.received_at DESC,e.id DESC LIMIT 101`, ws, gatewayUnknownSignal, start, v.GeneratedAt)
	if e != nil {
		return v, e
	}
	count = 0
	for rows.Next() {
		count++
		if count > 100 {
			v.Truncated = true
			break
		}
		var id int64
		var at time.Time
		var root string
		if e = rows.Scan(&id, &at, &root); e != nil {
			rows.Close()
			return v, e
		}
		if _, exists := linked[id]; exists {
			continue
		}
		linked[id] = len(v.Events)
		entity := alias("receipt", fmt.Sprint(id))
		if root != "" {
			entity = alias("root", root)
		}
		v.Events = append(v.Events, AIDREvent{Event: aidranalysis.Event{ID: fmt.Sprintf("gateway:%d", id), EntityRef: entity,
			Source: "gateway", Kind: "tool_unknown", Severity: "P1", ObservedAt: at.UTC()}})
	}
	rows.Close()
	if e = rows.Err(); e != nil {
		return v, e
	}
	if len(linked) > 0 {
		ids := make([]int64, 0, len(linked))
		for id := range linked {
			ids = append(ids, id)
		}
		rows, e = tx.Query(ctx, `SELECT ref_id,case_id FROM plume.ai_defense_evidence
          WHERE workspace_id=$1 AND origin='gateway' AND ref_id>0 AND ref_id=ANY($2)
            AND observed_at BETWEEN $3 AND $4`, ws, ids, start, v.GeneratedAt)
		if e != nil {
			return v, e
		}
		for rows.Next() {
			var id, caseID int64
			if e = rows.Scan(&id, &caseID); e != nil {
				rows.Close()
				return v, e
			}
			v.Events[linked[id]].DefenseCaseID = caseID
		}
		rows.Close()
		if e = rows.Err(); e != nil {
			return v, e
		}
	}
	inputs, e := readAIDRSignals(ctx, tx, ws, start, aidrSampleLimit+1)
	if e != nil {
		return v, e
	}
	if len(inputs) > aidrSampleLimit {
		inputs = inputs[:aidrSampleLimit]
		v.Truncated = true
	}
	for _, r := range inputs {
		v.Events = append(v.Events, AIDREvent{SourceID: r.SourceID, Product: r.Product, Event: aidranalysis.Event{
			ID: fmt.Sprintf("signal:%d", r.ID), EntityRef: alias("device", r.EntityRef), Source: r.Source, Kind: r.Kind, Severity: r.Severity, ObservedAt: r.ObservedAt.UTC()}})
	}
	slices.SortFunc(v.Events, func(a, b AIDREvent) int { return cmp.Or(b.ObservedAt.Compare(a.ObservedAt), cmp.Compare(a.ID, b.ID)) })
	v.Findings = aidranalysis.Analyze(analysisEvents(v.Events))
	return v, nil
}

func analysisEvents(events []AIDREvent) []aidranalysis.Event {
	out := make([]aidranalysis.Event, len(events))
	for i, e := range events {
		out[i] = e.Event
	}
	return out
}
