package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type VerificationPin struct {
	ID       int64  `json:"id"`
	Revision int64  `json:"revision"`
	Digest   string `json:"digest"`
}
type VerificationPackOption struct {
	VerificationPin
	Version    string     `json:"version"`
	Count      int        `json:"count"`
	Approved   bool       `json:"approved"`
	CanReview  bool       `json:"canReview"`
	ReviewerID int64      `json:"reviewerId,omitempty"`
	ReviewedAt *time.Time `json:"reviewedAt,omitempty"`
}
type VerificationPackCase struct {
	Key      string `json:"key"`
	Probe    string `json:"probe"`
	Expected string `json:"expected"`
	Actual   string `json:"actual"`
	Status   string `json:"status"`
}
type VerificationPackResult struct {
	VerificationPin
	Version     string                 `json:"version"`
	Cases       []VerificationPackCase `json:"cases"`
	Failed      int                    `json:"failed"`
	Passed      int                    `json:"passed"`
	ComparedTo  int64                  `json:"comparedTo,omitempty"`
	Regressions int                    `json:"regressions"`
	Recoveries  int                    `json:"recoveries"`
}

func (s *Store) VerificationPacks(ctx context.Context, ws, actor, before int64) (out []VerificationPackOption, err error) {
	if before < 0 {
		return nil, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, defenseRead, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, false)
		if e != nil {
			return e
		}
		page, e := aiRegressionPackHistory.read(ctx, tx, ws, before, AISecurityHistoryQuery{Limit: 50})
		if e != nil {
			return e
		}
		out = make([]VerificationPackOption, 0, len(page.Items))
		ids := make([]int64, 0, len(page.Items))
		for _, p := range page.Items {
			ids = append(ids, p.ID)
		}
		rows, e := tx.Query(ctx, `SELECT p.created_by,coalesce(r.revision,0),coalesce(r.approved AND r.digest=p.digest,false),
  coalesce(r.reviewer_id,0),r.reviewed_at FROM plume.ai_security_regression_packs p
  LEFT JOIN LATERAL (SELECT revision,approved,reviewer_id,reviewed_at,digest FROM plume.ai_verification_pack_reviews
   WHERE workspace_id=p.workspace_id AND pack_id=p.id ORDER BY revision DESC LIMIT 1) r ON true
  WHERE p.workspace_id=$1 AND p.id=ANY($2::bigint[]) ORDER BY p.id DESC`, ws, ids)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			p := page.Items[len(out)]
			var createdBy int64
			v := VerificationPackOption{VerificationPin: VerificationPin{ID: p.ID, Digest: p.Digest}, Version: p.Version, Count: p.CaseCount}
			if e = rows.Scan(&createdBy, &v.Revision, &v.Approved, &v.ReviewerID, &v.ReviewedAt); e != nil {
				return e
			}
			v.CanReview = (role == "owner" || role == "reviewer") && (actor != createdBy || v.Approved)
			out = append(out, v)
		}
		return rows.Err()
	})
	return out, storeError(err)
}

func (s *Store) ReviewVerificationPack(ctx context.Context, ws, actor int64, pin VerificationPin, approve bool) error {
	if pin.ID < 1 || pin.Revision < 0 || !digestPattern.MatchString(pin.Digest) {
		return ErrInvalid
	}
	return storeError(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		if role != "owner" && role != "reviewer" {
			return ErrForbidden
		}
		// Serialize selection, withdrawal and execution with the one plan row.
		if _, e = tx.Exec(ctx, `INSERT INTO plume.ai_verification_plans(workspace_id) VALUES ($1) ON CONFLICT DO NOTHING`, ws); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `SELECT id FROM plume.ai_verification_plans WHERE workspace_id=$1 FOR UPDATE`, ws); e != nil {
			return e
		}
		var creator, revision int64
		var approved bool
		if e = tx.QueryRow(ctx, `SELECT p.created_by,coalesce(r.revision,0),coalesce(r.approved,false)
   FROM plume.ai_security_regression_packs p LEFT JOIN LATERAL (
    SELECT revision,approved FROM plume.ai_verification_pack_reviews WHERE workspace_id=p.workspace_id AND pack_id=p.id
    ORDER BY revision DESC LIMIT 1) r ON true WHERE p.workspace_id=$1 AND p.id=$2 FOR SHARE OF p`, ws, pin.ID).Scan(&creator, &revision, &approved); e != nil {
			return e
		}
		if approve && creator == actor {
			return ErrForbidden
		}
		if pin.Revision != revision || approved == approve {
			return ErrConflict
		}
		_, summary, e := aiLoadPack(ctx, tx, ws, pin.ID)
		if e != nil {
			return e
		}
		if summary.Digest != pin.Digest {
			return ErrConflict
		}
		if _, e = tx.Exec(ctx, `INSERT INTO plume.ai_verification_pack_reviews(workspace_id,pack_id,revision,digest,approved,reviewer_id)
  VALUES ($1,$2,$3,$4,$5,$6)`, ws, pin.ID, pin.Revision+1, pin.Digest, approve, actor); e != nil {
			return e
		}
		paused := false
		if !approve {
			// Never silently continue an enabled schedule at a weaker scope.
			tag, e := tx.Exec(ctx, `UPDATE plume.ai_verification_plans SET pack_id=NULL,pack_revision=NULL,pack_digest=NULL,revision=revision+1,
    next_run_at=NULL,retest_requested_at=NULL,receipt_due_at=NULL,worker_failures=0,worker_retry_at=NULL WHERE workspace_id=$1 AND pack_id=$2`, ws, pin.ID)
			if e != nil {
				return e
			}
			paused = tag.RowsAffected() > 0
		}
		return identityAudit(ctx, tx, ws, actor, "gateway.verification_pack_reviewed", "ai_verification", map[string]any{"pack": pin.ID, "digest": pin.Digest, "revision": revision + 1, "approved": approve, "disconnected": paused})
	}))
}

func approvedVerificationPack(ctx context.Context, tx pgx.Tx, ws int64, pin VerificationPin) (AISecurityRegressionPack, AISecurityRegressionPackSummary, error) {
	var rev int64
	var digest string
	var approved bool
	var p AISecurityRegressionPack
	var summary AISecurityRegressionPackSummary
	e := tx.QueryRow(ctx, `SELECT revision,digest,approved FROM plume.ai_verification_pack_reviews WHERE workspace_id=$1 AND pack_id=$2 ORDER BY revision DESC LIMIT 1`, ws, pin.ID).Scan(&rev, &digest, &approved)
	if errors.Is(e, pgx.ErrNoRows) {
		return p, summary, ErrConflict
	}
	if e != nil {
		return p, summary, e
	}
	if !approved || rev != pin.Revision || digest != pin.Digest {
		return p, summary, ErrConflict
	}
	p, summary, e = aiLoadPack(ctx, tx, ws, pin.ID)
	if e == nil && summary.Digest != digest {
		e = ErrConflict
	}
	return p, summary, e
}

// A supplemental pack evaluates the reviewed recipes only. The independent
// built-in baseline always runs in full. No publication evaluation is issued.
func (run *VerificationRun) evaluatePack(ctx context.Context, tx pgx.Tx, ws int64, pin VerificationPin, draft AISecurityConfiguration) error {
	if pin.ID == 0 {
		return nil
	}
	p, summary, e := approvedVerificationPack(ctx, tx, ws, pin)
	if e != nil {
		return e
	}
	out := VerificationPackResult{VerificationPin: pin, Version: p.Version, Cases: []VerificationPackCase{}}
	eval := aiEvaluateRegression(draft.Configuration, draft.Revision, p, summary, run.CreatedAt)
	for _, c := range eval.Cases {
		status := c.Status
		if run.Status == "unconfigured" {
			status = "not_applicable"
		}
		switch status {
		case "failed":
			out.Failed++
		case "passed":
			out.Passed++
		}
		// Two checks may deliberately have different expectations for one probe.
		key := assessmentDigest([]string{pin.Digest, c.ID})[:40]
		out.Cases = append(out.Cases, VerificationPackCase{Key: key, Probe: c.Probe, Status: status, Expected: c.Expected, Actual: c.Actual})
	}
	run.Pack = &out
	return nil
}

func (v *VerificationPackResult) compare(old *VerificationPackResult, from int64) {
	if old == nil || v == nil || v.Digest != old.Digest || from <= 0 {
		return
	}
	v.ComparedTo = from
	status := make(map[string]string, len(old.Cases))
	for _, c := range old.Cases {
		status[c.Key] = c.Status
	}
	for _, c := range v.Cases {
		if c.Status == "passed" && status[c.Key] == "failed" {
			v.Recoveries++
		}
		if c.Status == "failed" && status[c.Key] == "passed" {
			v.Regressions++
		}
	}
}
