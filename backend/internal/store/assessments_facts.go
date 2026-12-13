package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func assessmentDigest(value any) string {
	raw, _ := json.Marshal(value)
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:])
}
func assessmentActivityDigest(activity Activity) string {
	return assessmentDigest(resultActivity(activity))
}
func assessmentFacts(ctx context.Context, tx pgx.Tx, workspaceID int64, activity Activity) ([]AssessmentFact, error) {
	facts := []AssessmentFact{}
	add := func(key, value, source, record string, observed *time.Time) {
		state := "known"
		if strings.TrimSpace(value) == "" || value == "unknown" {
			state = "unknown"
			value = ""
		}
		facts = append(facts, AssessmentFact{Key: key, State: state, Value: value, Source: source, Record: record, ObservedAt: observed})
	}
	ref := fmt.Sprint(activity.ID)
	add("activity_kind", activity.Kind, "activity", ref, nil)
	if activity.Kind == "ai" || activity.Kind == "cross_border" {
		add("assessment_scope", activity.Kind, "activity", ref, nil)
	} else {
		add("assessment_scope", "", "business_fact", "requires_verified_business_evidence", nil)
	}
	add("activity_purpose", activity.Purpose, "activity", ref, nil)
	add("activity_recipient", activity.Recipient, "activity", ref, nil)
	add("activity_region", activity.Region, "activity", ref, nil)
	add("activity_retention", activity.RetentionPolicy, "activity", ref, nil)
	add("activity_transfer", activity.TransferPath, "activity", ref, nil)
	add("activity_safeguards", activity.Safeguards, "activity", ref, nil)
	classification, _, err := classificationAssessmentFacts(ctx, tx, workspaceID, activity.AssetID)
	if err != nil {
		return nil, err
	}
	facts = append(facts, classification...)
	collected, err := collectedAssessmentFacts(ctx, tx, workspaceID, activity.AssetID)
	if err != nil {
		return nil, err
	}
	facts = append(facts, collected...)
	// Business/legal facts are never inferred from a field count or a server region.
	for _, key := range []string{"deduplicated_subject_count", "cii_status", "cross_border_exception", "public_ai_service", "automated_decision", "processing_start_time", "lawful_basis", "notice_consent"} {
		add(key, "", "business_fact", "requires_verified_business_evidence", nil)
	}
	return facts, nil
}
func sortedAssessmentKeys(values map[string]bool) []string {
	keys := []string{}
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
func markAssessmentsStale(ctx context.Context, tx pgx.Tx, workspaceID, activityID, actorID int64) error {
	rows, err := tx.Query(ctx, `UPDATE plume.assessments SET stale=true,reassessment_pending=true,revision=revision+1,updated_at=clock_timestamp(),
 next_refresh_at=CASE WHEN status='approved' AND auto_reassessment AND next_refresh_at IS NOT NULL THEN LEAST(next_refresh_at,now()) ELSE next_refresh_at END
 WHERE workspace_id=$1 AND activity_id=$2 AND NOT stale RETURNING id`, workspaceID, activityID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.Exec(ctx, `INSERT INTO plume.assessment_reassessment_tasks(assessment_id,reason)VALUES($1,'activity_changed')ON CONFLICT(assessment_id)DO UPDATE SET state='pending',reason=excluded.reason,resolved_at=NULL`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO plume.assessment_events(assessment_id,actor_id,action,note)VALUES($1,$2,'stale','activity_changed')`, id, actorID); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) RefreshDueAssessments(ctx context.Context, limit int) (int, error) {
	// Skip edited activities and locked assessments independently.
	return s.runDue(ctx, limit, 50, pgx.ReadCommitted, "assessments", `SELECT a.workspace_id,a.id,0::bigint FROM plume.assessments a
        JOIN plume.activities p ON p.id=a.activity_id AND p.workspace_id=a.workspace_id
        WHERE a.next_refresh_at<=statement_timestamp() AND (a.worker_retry_at IS NULL OR a.worker_retry_at<=statement_timestamp())
        AND NOT EXISTS (SELECT 1 FROM plume.assessment_reassessment_tasks t WHERE t.assessment_id=a.id AND t.successor_id IS NOT NULL)
        ORDER BY a.next_refresh_at,a.id FOR SHARE OF p SKIP LOCKED FOR UPDATE OF a SKIP LOCKED LIMIT 1`,
		func(tx pgx.Tx, ws, id, actor int64) error {
			return refreshAssessmentFacts(ctx, tx, ws, actor, id, false)
		})
}
