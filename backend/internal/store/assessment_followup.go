package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

func insertAssessmentDraft(ctx context.Context, tx pgx.Tx, ws, owner int64, t AssessmentTemplate, a Activity, facts []AssessmentFact, due time.Time, minutes int, mode string, days int) (int64, error) {
	var id int64
	err := tx.QueryRow(ctx, `INSERT INTO plume.assessments(workspace_id,activity_id,template_revision_id,creator_id,kind,title,activity_snapshot,activity_digest,facts,facts_digest,answers,editor_ids,due_at,refresh_minutes,next_refresh_at,refresh_mode,reassessment_days)
 VALUES($1,$2,$3,$4,$5,'',$6,$7,$8,$9,$10,ARRAY[$4::bigint],$11,$12,clock_timestamp()+make_interval(mins=>$12),$13,$14) RETURNING id`, ws, a.ID, t.ID, owner, t.Kind, resultActivity(a), assessmentActivityDigest(a), facts, assessmentFactsDigest(facts), storedAssessmentAnswers(t, initialAssessmentAnswers(t, a, facts)), due, minutes, mode, days).Scan(&id)
	if err == nil && mode == "automatic" {
		err = boundAssessmentFreshness(ctx, tx, ws, id, a.AssetID)
	}
	return id, err
}

// The worker owns the activity share lock and the old assessment row. Never
// wait on a concurrent creator holding the advisory lock in the reverse order.
func prepareReassessment(ctx context.Context, tx pgx.Tx, ws int64, r assessmentRecord, a Activity, facts []AssessmentFact) error {
	var acquired, allowed bool
	err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended('plume:assessment-activity:'||$1::bigint::text||':'||$2::bigint::text,0))`, ws, a.ID).Scan(&acquired)
	if err != nil || !acquired {
		return err
	}
	// Do not duplicate an independently opened review, impersonate a former
	// employee or silently switch the version of the questionnaire.
	err = tx.QueryRow(ctx, `SELECT EXISTS(
 SELECT 1 FROM plume.assessment_reassessment_tasks t
 JOIN plume.memberships m ON m.workspace_id=$1 AND m.user_id=$3 AND m.role IN ('owner','operator')
 JOIN plume.assessment_template_revisions tr ON tr.revision_id=$4 AND tr.disabled_at IS NULL
 WHERE t.assessment_id=$2 AND t.successor_id IS NULL AND t.state='pending'
 AND NOT EXISTS(SELECT 1 FROM plume.assessments x WHERE x.workspace_id=$1 AND x.activity_id=$5 AND x.kind=$6 AND x.id>$2)
 FOR SHARE OF m,tr)`, ws, r.ID, r.CreatorID, r.TemplateRevisionID, a.ID, r.Kind).Scan(&allowed)
	if err != nil || !allowed {
		return err
	}
	t, err := readAssessmentTemplate(ctx, tx, ws, r.TemplateRevisionID)
	if err != nil {
		return err
	}
	if t.State != "published" || t.Kind != r.Kind {
		return nil
	}
	// The original preparer remains responsible. Only current facts seed the
	// new answers. Signatures, reviewer, notes and evidence are never copied.
	id, err := insertAssessmentDraft(ctx, tx, ws, r.CreatorID, t, a, facts, time.Now().UTC().AddDate(0, 0, r.ReassessmentDays), r.RefreshMinutes, r.RefreshMode, r.ReassessmentDays)
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE plume.assessment_reassessment_tasks SET successor_id=$2 WHERE assessment_id=$1 AND successor_id IS NULL AND state='pending'`, r.ID, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO plume.assessment_events(assessment_id,action) VALUES ($1,'reassessment_prepared'),($2,'reassessment_prepared')`, r.ID, id)
	return err
}

func resolveReassessment(ctx context.Context, tx pgx.Tx, ws, actor int64, r assessmentRecord) error {
	tag, err := tx.Exec(ctx, `UPDATE plume.assessment_reassessment_tasks SET state='resolved',resolved_at=clock_timestamp()
 WHERE assessment_id=$1 AND successor_id=$2 AND state='pending'`, r.ReassessesID, r.ID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	tag, err = tx.Exec(ctx, `UPDATE plume.assessments SET reassessment_pending=false,revision=revision+1,updated_at=clock_timestamp()
 WHERE workspace_id=$1 AND id=$2 AND activity_id=$3 AND kind=$4 AND status='approved' AND stale AND reassessment_pending`, ws, r.ReassessesID, r.ActivityID, r.Kind)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	_, err = tx.Exec(ctx, `INSERT INTO plume.assessment_events(assessment_id,actor_id,action) VALUES($1,$2,'reassessment_resolved')`, r.ReassessesID, actor)
	return err
}
