package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aidranalysis"
	"github.com/jackc/pgx/v5"
)

type TracewingSnapshot struct {
	Finding       aidranalysis.Finding       `json:"finding"`
	Investigation aidranalysis.Investigation `json:"investigation"`
	Events        []AIDREvent                `json:"events"`
}

type TracewingVerification struct {
	RunID    int64     `json:"runId"`
	At       time.Time `json:"at"`
	Result   string    `json:"result"`
	FollowUp string    `json:"followUp"`
	Sampled  int       `json:"sampled"`
}

type TracewingCase struct {
	TracewingSnapshot
	ID           int64                  `json:"id"`
	Revision     int64                  `json:"revision"`
	Status       string                 `json:"status"`
	Resolution   string                 `json:"resolution,omitempty"`
	Automatic    bool                   `json:"automatic"`
	CreatedAt    time.Time              `json:"createdAt"`
	UpdatedAt    time.Time              `json:"updatedAt"`
	Verification *TracewingVerification `json:"verification,omitempty"`
}

const tracewingCaseFields = `id,revision,status,resolution,automatic,created_at,updated_at,snapshot,verification`
const tracewingCaseQuery = `SELECT ` + tracewingCaseFields + ` FROM plume.tracewing_investigations
 WHERE workspace_id=$1 AND created_at > now() -
   (SELECT result_retention_days FROM plume.workspaces WHERE id=$1)*interval '24 hours'`

func scanTracewingCase(row pgx.Row) (c TracewingCase, err error) {
	err = row.Scan(&c.ID, &c.Revision, &c.Status, &c.Resolution, &c.Automatic, &c.CreatedAt, &c.UpdatedAt, &c.TracewingSnapshot, &c.Verification)
	return
}
func readTracewingCases(ctx context.Context, tx pgx.Tx, ws int64) ([]TracewingCase, error) {
	rows, e := tx.Query(ctx, tracewingCaseQuery+` ORDER BY updated_at DESC,id DESC LIMIT 101`, ws)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (TracewingCase, error) { return scanTracewingCase(r) })
}

func snapshotTracewing(f aidranalysis.Finding, events []AIDREvent, analysis aidranalysis.Investigation) TracewingSnapshot {
	refs := map[string]bool{}
	for _, id := range f.Evidence {
		refs[id] = true
	}
	for _, step := range analysis.Steps {
		for _, id := range step.Evidence {
			refs[id] = true
		}
	}
	v := TracewingSnapshot{Finding: f, Investigation: analysis}
	for _, e := range events {
		if e.EntityRef == f.EntityRef && refs[e.ID] {
			v.Events = append(v.Events, e)
		}
	}
	slices.Reverse(v.Events)
	return v
}

func saveTracewingCase(ctx context.Context, tx pgx.Tx, ws, actor int64, snap TracewingSnapshot) (TracewingCase, error) {
	c, e := scanTracewingCase(tx.QueryRow(ctx, `INSERT INTO plume.tracewing_investigations(workspace_id,actor_id,automatic,finding_key,snapshot)
        VALUES($1,NULLIF($2::bigint,0),$2=0,$3,$4) ON CONFLICT(workspace_id,finding_key) DO NOTHING RETURNING `+tracewingCaseFields,
		ws, actor, snap.Finding.Key, snap))
	if errors.Is(e, pgx.ErrNoRows) {
		return scanTracewingCase(tx.QueryRow(ctx, tracewingCaseQuery+" AND finding_key=$2", ws, snap.Finding.Key))
	}
	if e != nil {
		return c, e
	}
	return c, identityAudit(ctx, tx, ws, actor, "tracewing.investigated", "tracewing", map[string]any{"investigationId": c.ID, "automatic": c.Automatic, "rule": c.Finding.Rule, "mode": c.Investigation.Mode})
}

// The request selects a server finding by its evidence-bound key only. Model
// consultation is outside any database transaction. Recheck the actor and
// finding before saving to handle revocation, replacement, or retention.
func (s *Store) OpenTracewingCase(ctx context.Context, ws, actor int64, hours int, key string) (c TracewingCase, err error) {
	if !gatewayHash.MatchString(key) || hours != 24 && hours != 168 {
		return c, ErrInvalid
	}
	var v AIDRWindow
	var f aidranalysis.Finding
	err = pgx.BeginTxFunc(ctx, s.pool, defenseRead, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, false)
		if e != nil {
			return e
		}
		if !checkEditor(role) {
			return ErrForbidden
		}
		c, e = scanTracewingCase(tx.QueryRow(ctx, tracewingCaseQuery+" AND finding_key=$2", ws, key))
		if !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		if v, e = tracewingWindow(ctx, tx, ws, hours); e != nil {
			return e
		}
		for _, item := range v.Findings {
			if item.Key == key {
				f = item
				return nil
			}
		}
		return ErrNotFound
	})
	if err != nil || c.ID != 0 {
		return c, storeError(err)
	}
	snap := snapshotTracewing(f, v.Events, aidranalysis.Investigate(ctx, f, analysisEvents(v.Events)))
	if v.Truncated {
		snap.Investigation.Gaps = append(snap.Investigation.Gaps, "分析窗口已截断，补查未纳入的事件。")
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := aiEditor(ctx, tx, ws, actor); e != nil {
			return e
		}
		current, e := tracewingWindow(ctx, tx, ws, hours)
		if e != nil {
			return e
		}
		if !slices.ContainsFunc(current.Findings, func(v aidranalysis.Finding) bool { return v.Key == key }) {
			return ErrConflict
		}
		for _, ref := range snap.Events {
			if !slices.ContainsFunc(current.Events, func(v AIDREvent) bool { return v == ref }) {
				return ErrConflict
			}
		}
		c, e = saveTracewingCase(ctx, tx, ws, actor, snap)
		return e
	})
	return c, storeError(err)
}

func (s *Store) UpdateTracewingCase(ctx context.Context, ws, actor, id, rev int64, action, resolution string) (c TracewingCase, err error) {
	if id < 1 || rev < 1 || (action != "retest" && action != "close" && action != "reopen") {
		return c, ErrInvalid
	}
	if action == "close" {
		if resolution != "verified" && resolution != "accepted_risk" && resolution != "false_positive" {
			return c, ErrInvalid
		}
	} else if resolution != "" {
		return c, ErrInvalid
	}
	for range 3 {
		err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
			if e := aiEditor(ctx, tx, ws, actor); e != nil {
				return e
			}
			var e error
			c, e = scanTracewingCase(tx.QueryRow(ctx, tracewingCaseQuery+" AND id=$2 FOR UPDATE", ws, id))
			if e != nil {
				return e
			}
			if c.Revision != rev {
				return ErrConflict
			}
			switch action {
			case "retest":
				if c.Status == "closed" {
					return ErrConflict
				}
				c.Verification, e = retestTracewing(ctx, tx, ws, actor, c)
				if e != nil {
					return e
				}
				c.Status = "review"
			case "close":
				if c.Status != "review" {
					return ErrConflict
				}
				if resolution == "verified" {
					if e = checkTracewingFix(ctx, tx, ws, c); e != nil {
						return e
					}
				}
				c.Status = "closed"
			case "reopen":
				if c.Status != "closed" {
					return ErrConflict
				}
				c.Status = "open"
			}
			c, e = scanTracewingCase(tx.QueryRow(ctx, `UPDATE plume.tracewing_investigations SET status=$4,verification=$5,resolution=$6,
             revision=revision+1,updated_at=clock_timestamp() WHERE workspace_id=$1 AND id=$2 AND revision=$3 RETURNING `+tracewingCaseFields, ws, id, rev, c.Status, c.Verification, resolution))
			if e != nil {
				return e
			}
			return identityAudit(ctx, tx, ws, actor, "tracewing."+action, "tracewing", map[string]any{"investigationId": id, "revision": c.Revision, "verification": c.Verification, "resolution": c.Resolution})
		})
		if !verificationSnapshotChanged(err) {
			return c, storeError(err)
		}
	}
	return TracewingCase{}, ErrConflict
}

// A fresh workspace policy test and a same-entity recurrence check are
// independent facts. Neither establishes remediation or replays an action.
func retestTracewing(ctx context.Context, tx pgx.Tx, ws, actor int64, c TracewingCase) (*TracewingVerification, error) {
	if _, e := tx.Exec(ctx, `INSERT INTO plume.ai_verification_plans(workspace_id) VALUES($1) ON CONFLICT DO NOTHING`, ws); e != nil {
		return nil, e
	}
	if e := runVerification(ctx, tx, ws, actor, "manual"); e != nil {
		return nil, e
	}
	runs, e := verificationHistory(ctx, tx, ws, 1)
	if e != nil {
		return nil, e
	}
	if len(runs) != 1 {
		return nil, ErrConflict
	}
	r := runs[0]
	check := &TracewingVerification{RunID: r.ID, At: r.CreatedAt, Result: "incomplete", FollowUp: "insufficient"}
	switch {
	case r.Status == "failed" || r.Pack != nil && r.Pack.Failed > 0:
		check.Result = "failed"
	case r.Status == "passed" && len(r.CoverageGaps) == 0:
		check.Result = "passed"
	}
	v, e := tracewingWindow(ctx, tx, ws, 168)
	if e != nil {
		return nil, e
	}
	if slices.ContainsFunc(c.Events, func(ev AIDREvent) bool { return ev.Source == "control" }) {
		for _, ev := range v.Events {
			if ev.Source != "control" || ev.EntityRef != c.Finding.EntityRef {
				continue
			}
			check.Sampled++
			if ev.Kind != "control_verified" {
				check.FollowUp = "still_present"
			} else if check.FollowUp != "still_present" {
				check.FollowUp = "no_longer_detected"
			}
		}
		return check, nil
	}
	for _, item := range v.Events {
		if item.EntityRef == c.Finding.EntityRef && item.ObservedAt.After(c.CreatedAt) {
			check.Sampled++
		}
	}
	if check.Sampled > 0 && !v.Truncated && v.VerifiedSteps == v.ScannedSteps && !c.CreatedAt.Before(v.GeneratedAt.Add(-168*time.Hour)) {
		check.FollowUp = "observed"
	}
	for _, f := range v.Findings {
		if f.EntityRef == c.Finding.EntityRef && f.Rule == c.Finding.Rule && f.Key != c.Finding.Key && f.At.After(c.CreatedAt) {
			check.FollowUp = "recurring"
		}
	}
	return check, nil
}

// Recheck the current control and revision before recording a verified fix.
// A prior successful retest becomes stale when its policy or scope changes.
func checkTracewingFix(ctx context.Context, tx pgx.Tx, ws int64, c TracewingCase) error {
	v := c.Verification
	if v == nil || v.FollowUp != "no_longer_detected" || v.Result != "passed" {
		return ErrEvidenceRequired
	}
	var now time.Time
	e := tx.QueryRow(ctx, `SELECT transaction_timestamp() FROM plume.ai_verification_runs r
       JOIN plume.ai_security_configurations a ON a.workspace_id=r.workspace_id
       WHERE r.workspace_id=$1 AND r.id=$2 AND a.revision=(r.report->>'configurationRevision')::bigint
       AND a.published_revision=(r.report#>>'{evidence,publishedRevision}')::bigint`, ws, v.RunID).Scan(&now)
	if errors.Is(e, pgx.ErrNoRows) {
		return ErrEvidenceRequired
	}
	if e != nil {
		return e
	}
	events, _, e := tracewingAudit(ctx, tx, ws, now)
	if e != nil {
		return e
	}
	for _, event := range events {
		if event.EntityRef == c.Finding.EntityRef && event.Kind == "control_verified" {
			return nil
		}
	}
	return ErrEvidenceRequired
}
