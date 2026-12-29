package store

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const behaviorVersion = "agent-observe-v2"
const behaviorBaseVersion = "agent-verified-v1"

var productionBehaviorRules = []string{"repeated_denials", "sensitive_then_tool", "blocked_tool_output"}
var shadowBehaviorRules = []string{"tool_burst", "multi_root_denials", "post_rebind_tool", "frequency_drift", "context_then_tool"}

type behaviorHit struct {
	rule    string
	receipt int64
}

func (r *AgentBehaviorReport) hit(rule string, receipt int64) {
	if r.hits == nil {
		r.hits = map[behaviorHit]bool{}
	}
	r.hits[behaviorHit{rule, receipt}] = true
}

type BehaviorObservation struct {
	Engine             string           `json:"engine"`
	BaselineStart      time.Time        `json:"baselineStart"`
	BaselineEnd        time.Time        `json:"baselineEnd"`
	BaselineScanned    int              `json:"baselineScanned"`
	BaselineVerified   int              `json:"baselineVerified"`
	BaselineIncomplete bool             `json:"baselineIncomplete"`
	EligibleProfiles   int              `json:"eligibleProfiles"`
	Profiles           int              `json:"profiles"`
	Count              int              `json:"count"`
	Limited            bool             `json:"limited"`
	Items              []BehaviorSignal `json:"items"`
}
type BehaviorSignal struct {
	Rule           string    `json:"rule"`
	RootTaskID     string    `json:"rootTaskId"`
	ApplicationRef string    `json:"applicationRef"`
	PrincipalRef   string    `json:"principalRef"`
	Kind           string    `json:"kind"`
	Category       string    `json:"category"`
	ReceiptID      int64     `json:"receiptId"`
	OccurredAt     time.Time `json:"occurredAt"`
	Count          int       `json:"count"`
	WindowSeconds  int       `json:"windowSeconds"`
	BaselinePeak   int       `json:"baselinePeak,omitempty"`
	Roots          int       `json:"roots,omitempty"`
	ChangeID       int64     `json:"changeId,omitempty"`
	Evidence       []int64   `json:"evidence"`
}
type behaviorProfile struct{ app, principal, catalog string }

func (p behaviorPoint) profile() behaviorProfile {
	return behaviorProfile{p.application, p.principal, p.catalog}
}

func (r *AgentBehaviorReport) observeBehavior(ctx context.Context, tx pgx.Tx, ws int64, key flowResultKey, start time.Time, points []behaviorPoint) error {
	o := &BehaviorObservation{Engine: behaviorVersion, BaselineStart: start.Add(-7 * 24 * time.Hour), BaselineEnd: start, Items: []BehaviorSignal{}}
	r.Observation = o
	if len(points) == 0 {
		return nil
	}
	var previous AgentBehaviorReport
	prior, e := sampleBehavior(ctx, tx, ws, key, o.BaselineStart, start.Add(-time.Microsecond), &previous)
	if e != nil {
		return e
	}
	var days int
	if e = tx.QueryRow(ctx, `SELECT result_retention_days FROM plume.workspaces WHERE id=$1`, ws).Scan(&days); e != nil {
		return e
	}
	o.BaselineScanned, o.BaselineVerified = previous.ScannedSteps, len(prior)
	o.BaselineIncomplete = previous.Truncated || previous.ScannedSteps != len(prior) || days*24 < r.Hours+7*24
	if e = markLeaseChanges(ctx, tx, ws, points); e != nil {
		return e
	}
	r.observePoints(key, points, prior)
	return nil
}

// Require both a real approval and the exact post-change lease chain, not
// just a credential switch somewhere in the tenant. Renewals never qualify.
func markLeaseChanges(ctx context.Context, tx pgx.Tx, ws int64, points []behaviorPoint) error {
	var ids []int64
	index := map[int64]int{}
	for i, p := range points {
		if p.Kind == "tool" && p.Outcome != "denied" && p.lease != "" {
			index[p.StepID] = i
			ids = append(ids, p.StepID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, e := tx.Query(ctx, `SELECT DISTINCT ON (s.id) s.id,c.id,c.created_at FROM plume.ai_gateway_task_steps s
  JOIN plume.ai_gateway_task_lease_changes c ON c.workspace_id=s.workspace_id AND c.task_id=s.task_id
   AND c.after_digest=s.lease_chain_digest AND c.mode='rebind' AND c.before_digest<>c.after_digest
   AND c.created_at BETWEEN s.created_at-interval '10 minutes' AND s.created_at
  JOIN plume.ai_gateway_task_lease_proposals p ON p.workspace_id=c.workspace_id AND p.id=c.proposal_id
   AND p.status='applied' AND p.reviewed_by=c.actor_id AND p.proposed_by<>p.reviewed_by
  WHERE s.workspace_id=$1 AND s.id=ANY($2::bigint[]) ORDER BY s.id,c.id DESC`, ws, ids)
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var step, change int64
		var reboundAt time.Time
		if e = rows.Scan(&step, &change, &reboundAt); e != nil {
			return e
		}
		points[index[step]].rebind = change
		points[index[step]].reboundAt = reboundAt
	}
	return rows.Err()
}

type observationProfile struct {
	past, tools, denied, activity []behaviorPoint
	peak                          int
	days                          map[string]bool
	instructions                  map[string]behaviorPoint
}

func within(window []behaviorPoint, p behaviorPoint, width time.Duration) []behaviorPoint {
	for len(window) > 0 && p.admitted.Sub(window[0].admitted) > width {
		window = window[1:]
	}
	return append(window, p)
}
func sortAdmissions(points []behaviorPoint) {
	slices.SortFunc(points, func(a, b behaviorPoint) int {
		return cmp.Or(a.admitted.Compare(b.admitted), cmp.Compare(a.StepID, b.StepID))
	})
}

func (r *AgentBehaviorReport) observePoints(key flowResultKey, points, prior []behaviorPoint) {
	o := r.Observation
	sortAdmissions(points)
	sortAdmissions(prior)
	profiles := map[behaviorProfile]*observationProfile{}
	for _, p := range points {
		profiles[p.profile()] = &observationProfile{days: map[string]bool{}, instructions: map[string]behaviorPoint{}}
	}
	o.Profiles = len(profiles)
	for _, p := range prior {
		h := profiles[p.profile()]
		if h == nil || p.Outcome != "succeeded" {
			continue
		}
		h.days[p.admitted.UTC().Format("2006-01-02")] = true
		h.past = within(h.past, p, time.Hour)
		h.peak = max(h.peak, len(h.past))
	}
	r.baselines = map[behaviorProfile]bool{}
	for id, h := range profiles {
		if len(h.days) >= 3 && !o.BaselineIncomplete {
			r.baselines[id] = true
			o.EligibleProfiles++
		}
	}
	type bucket struct {
		profile behaviorProfile
		rule    string
	}
	latest := map[bucket]BehaviorSignal{}
	for _, p := range points {
		h := profiles[p.profile()]
		record := func(rule string, rows []behaviorPoint, width, roots, peak int) {
			r.hit(rule, p.ReceiptID)
			item := BehaviorSignal{Rule: rule, ApplicationRef: taskEvidenceRef(key, "application", p.application), PrincipalRef: taskEvidenceRef(key, "principal", p.principal), RootTaskID: p.root, Kind: p.Kind, Category: p.category, ReceiptID: p.ReceiptID, OccurredAt: p.admitted, Count: len(rows), WindowSeconds: width, Roots: roots, BaselinePeak: peak}
			if rule == "post_rebind_tool" {
				item.ChangeID = p.rebind
			}
			for _, entry := range rows[max(0, len(rows)-8):] {
				item.Evidence = append(item.Evidence, entry.ReceiptID)
			}
			latest[bucket{p.profile(), rule}] = item
		}
		if p.Outcome == "denied" {
			if p.code == "tool_approval_required_or_mismatched" {
				continue
			}
			if strings.HasPrefix(p.code, "context_instruction_") {
				h.instructions[p.root] = p
			}
			h.denied = within(h.denied, p, 10*time.Minute)
			if len(h.denied) >= 5 {
				roots := map[string]bool{}
				for _, v := range h.denied {
					roots[v.root] = true
				}
				if len(roots) >= 3 {
					record("multi_root_denials", h.denied, 600, len(roots), 0)
				}
			}
			continue
		}
		if p.Kind == "tool" {
			if p.rebind > 0 {
				record("post_rebind_tool", []behaviorPoint{p}, 600, 1, 0)
			}
			if earlier, ok := h.instructions[p.root]; ok && earlier.At.Before(p.admitted) && p.admitted.Sub(earlier.At) <= 10*time.Minute {
				record("context_then_tool", []behaviorPoint{earlier, p}, 600, 1, 0)
			}
			if p.Outcome == "succeeded" {
				h.tools = within(h.tools, p, time.Minute)
				if len(h.tools) >= 8 {
					record("tool_burst", h.tools, 60, 0, 0)
				}
			}
		}
		if p.Outcome == "succeeded" && len(h.days) >= 3 && !o.BaselineIncomplete {
			h.activity = within(h.activity, p, time.Hour)
			if len(h.activity) >= max(6, 3*h.peak) {
				record("frequency_drift", h.activity, 3600, 0, h.peak)
			}
		}
	}
	for _, item := range latest {
		o.Items = append(o.Items, item)
	}
	slices.SortFunc(o.Items, func(a, b BehaviorSignal) int {
		return cmp.Or(b.OccurredAt.Compare(a.OccurredAt), cmp.Compare(b.ReceiptID, a.ReceiptID), cmp.Compare(a.Rule, b.Rule))
	})
	o.Count = len(o.Items)
	if len(o.Items) > 50 {
		o.Items = o.Items[:50]
		o.Limited = true
	}
}
