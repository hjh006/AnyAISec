package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/evaluation"
	"github.com/jackc/pgx/v5"
)

type BehaviorLabelInput struct {
	ReceiptID int64  `json:"receiptId"`
	Rule      string `json:"rule"`
	Expected  *bool  `json:"expected"`
}
type BehaviorLabel struct {
	ID         int64     `json:"id"`
	ReceiptID  int64     `json:"receiptId"`
	Rule       string    `json:"rule"`
	Expected   bool      `json:"expected"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"createdAt"`
	ActorID    int64     `json:"actorId"`
	ReviewerID int64     `json:"reviewerId,omitempty"`
	CanReview  bool      `json:"canReview,omitempty"`
}
type BehaviorCandidate struct {
	ReceiptID      int64     `json:"receiptId"`
	ApplicationRef string    `json:"applicationRef"`
	Kind           string    `json:"kind"`
	Category       string    `json:"category"`
	Outcome        string    `json:"outcome"`
	At             time.Time `json:"at"`
	Hits           []string  `json:"hits"`
}
type BehaviorBreakdown struct {
	Rule           string       `json:"rule"`
	ApplicationRef string       `json:"applicationRef"`
	Kind           string       `json:"kind"`
	Category       string       `json:"category"`
	Scores         BehaviorPair `json:"scores"`
}
type BehaviorEvaluation struct {
	Scorecard  BehaviorScorecard       `json:"scorecard"`
	Fixtures   []BehaviorBenchmarkCase `json:"fixtures"`
	Labels     []BehaviorLabel         `json:"labels"`
	Candidates []BehaviorCandidate     `json:"candidates"`
	Groups     []BehaviorBreakdown     `json:"groups"`
}

const labelSelection = `SELECT l.id,l.receipt_id,l.rule,l.expected,l.status,l.created_at,l.actor_id,coalesce(l.reviewer_id,0)
 FROM plume.ai_behavior_labels l
 JOIN plume.retained_structured_results s ON s.workspace_id=l.workspace_id AND s.id=l.receipt_id AND s.source_id IS NULL
 WHERE l.workspace_id=$1 `

func scanBehaviorLabel(row pgx.Row) (l BehaviorLabel, e error) {
	e = row.Scan(&l.ID, &l.ReceiptID, &l.Rule, &l.Expected, &l.Status, &l.CreatedAt, &l.ActorID, &l.ReviewerID)
	return
}

func (s *Store) LabelBehavior(ctx context.Context, ws, actor int64, in BehaviorLabelInput) (out BehaviorLabel, err error) {
	if in.ReceiptID < 1 || in.Expected == nil || !(slices.Contains(productionBehaviorRules, in.Rule) || slices.Contains(shadowBehaviorRules, in.Rule)) {
		return out, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		if !checkEditor(role) {
			return ErrForbidden
		}
		// Re-derive from verified steps. A submitted reference alone cannot turn a
		// receipt from another tenant, an orphan or a missing result into a label.
		var exists bool
		if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM plume.retained_structured_results WHERE workspace_id=$1 AND id=$2 AND source_id IS NULL)`, ws, in.ReceiptID).Scan(&exists); e != nil {
			return e
		}
		if !exists {
			return ErrNotFound
		}
		report, e := readAgentBehavior(ctx, tx, ws, 168)
		if e != nil {
			return e
		}
		if !slices.ContainsFunc(report.points, func(p behaviorPoint) bool { return p.ReceiptID == in.ReceiptID }) {
			return ErrEvidenceRequired
		}
		_, e = tx.Exec(ctx, `INSERT INTO plume.ai_behavior_labels(workspace_id,actor_id,receipt_id,rule,expected) VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, ws, actor, in.ReceiptID, in.Rule, *in.Expected)
		if e != nil {
			return e
		}
		out, e = scanBehaviorLabel(tx.QueryRow(ctx, labelSelection+"AND l.receipt_id=$2 AND l.rule=$3 AND l.status='pending'", ws, in.ReceiptID, in.Rule))
		if e != nil {
			return e
		}
		if out.Expected != *in.Expected || out.ActorID != actor {
			return ErrConflict
		}
		return nil
	})
	if verificationSnapshotChanged(err) {
		return out, ErrConflict
	}
	return out, storeError(err)
}
func (s *Store) ReviewBehaviorLabel(ctx context.Context, ws, actor, id int64, approve bool) (out BehaviorLabel, err error) {
	if id < 1 {
		return out, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		if role != "owner" && role != "reviewer" {
			return ErrForbidden
		}
		l, e := scanBehaviorLabel(tx.QueryRow(ctx, labelSelection+"AND l.id=$2 FOR UPDATE OF l", ws, id))
		if e != nil {
			return e
		}
		if l.ActorID == actor {
			return ErrForbidden
		}
		status := "rejected"
		if approve {
			status = "approved"
		}
		if l.Status != "pending" {
			if l.Status == status && l.ReviewerID == actor {
				out = l
				return nil
			}
			return ErrConflict
		}
		if _, e = tx.Exec(ctx, `UPDATE plume.ai_behavior_labels SET reviewer_id=$3,reviewed_at=clock_timestamp(),status=$4 WHERE workspace_id=$1 AND id=$2`, ws, id, actor, status); e != nil {
			return e
		}
		out, e = scanBehaviorLabel(tx.QueryRow(ctx, labelSelection+"AND l.id=$2", ws, id))
		return e
	})
	return out, storeError(err)
}

func evaluateBehavior(ctx context.Context, tx pgx.Tx, ws, actor int64, role string, b AgentBehaviorReport, evidence ContinuousEvidence) (*BehaviorEvaluation, error) {
	key, e := loadFlowResultKey(ctx, tx, ws)
	if e != nil {
		return nil, e
	}
	out := &BehaviorEvaluation{Labels: []BehaviorLabel{}, Groups: []BehaviorBreakdown{}, Candidates: []BehaviorCandidate{}}
	card := &out.Scorecard
	card.BaseVersion, card.CandidateVersion = behaviorBaseVersion, behaviorVersion
	card.Fixed, out.Fixtures, card.FixtureDigest = fixedBehaviorBenchmark()
	contextSummary := evaluation.FixedContext()
	card.Context = &contextSummary
	card.GatewayScanned, card.GatewayVerified = b.ScannedSteps, b.VerifiedSteps
	card.SourcesExpected, card.SourcesObserved = evidence.Required, evidence.Observed
	card.Limited = b.Truncated || evidence.Truncated
	if b.Observation != nil {
		card.ShadowSignals = b.Observation.Count
		card.Limited = card.Limited || b.Observation.Limited
	}
	byReceipt := map[int64]behaviorPoint{}
	rules := append(slices.Clone(productionBehaviorRules), shadowBehaviorRules...)
	for i := len(b.points) - 1; i >= 0; i-- {
		p := b.points[i]
		byReceipt[p.ReceiptID] = p
		if actor == 0 || len(out.Candidates) >= 50 {
			continue
		}
		c := BehaviorCandidate{ReceiptID: p.ReceiptID, ApplicationRef: taskEvidenceRef(key, "application", p.application), At: p.At, Kind: p.Kind, Category: p.category, Outcome: p.Outcome, Hits: []string{}}
		for _, rule := range rules {
			if b.hits[behaviorHit{rule, p.ReceiptID}] {
				c.Hits = append(c.Hits, rule)
			}
		}
		out.Candidates = append(out.Candidates, c)
	}
	rows, e := tx.Query(ctx, labelSelection+"ORDER BY l.id DESC LIMIT 501", ws)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var keys []int64
	seen := map[behaviorHit]bool{}
	groups := map[[4]string]int{}
	for count := 0; rows.Next(); count++ {
		if count >= 500 {
			card.Limited = true
			break
		}
		l, err := scanBehaviorLabel(rows)
		if err != nil {
			return nil, err
		}
		l.CanReview = l.Status == "pending" && actor != l.ActorID && (role == "owner" || role == "reviewer")
		if len(out.Labels) < 100 {
			out.Labels = append(out.Labels, l)
		}
		if l.Status != "approved" {
			continue
		}
		k := behaviorHit{l.Rule, l.ReceiptID}
		if seen[k] {
			continue
		}
		seen[k] = true
		keys = append(keys, l.ID)
		p, verified := byReceipt[l.ReceiptID]
		limited := b.sampleLimited
		if l.Rule == "frequency_drift" && (b.Observation == nil || b.Observation.BaselineIncomplete || !b.baselines[p.profile()]) {
			verified = false
		}
		card.Reviewed.add(l.Rule, l.Expected, b.hits[k], verified, limited)
		if !verified {
			continue
		}
		ref := taskEvidenceRef(key, "application", p.application)
		group := [4]string{l.Rule, ref, p.Kind, p.category}
		index, ok := groups[group]
		if !ok {
			index = len(out.Groups)
			groups[group] = index
			out.Groups = append(out.Groups, BehaviorBreakdown{Rule: l.Rule, ApplicationRef: ref, Kind: p.Kind, Category: p.category})
		}
		out.Groups[index].Scores.add(l.Rule, l.Expected, b.hits[k], verified, limited)
	}
	if e = rows.Err(); e != nil && !errors.Is(e, pgx.ErrNoRows) {
		return nil, e
	}
	card.ReviewedDigest = assessmentDigest(keys)
	return out, nil
}
