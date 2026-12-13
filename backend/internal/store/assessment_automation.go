package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Bring forward only the assessments for the affected assets. A burst of
// receipts cannot postpone an earlier refresh. Changes are visible to the
// existing worker only once the ingestion transaction commits.
func queueAssessmentRefresh(ctx context.Context, tx pgx.Tx, ws, source int64, assets []int64) error {
	var sources []int64
	if source > 0 {
		sources = []int64{source}
	}
	return queueAffectedAssessments(ctx, tx, ws, sources, assets)
}

func queueAffectedAssessments(ctx context.Context, tx pgx.Tx, ws int64, sources, assets []int64) error {
	_, e := tx.Exec(ctx, `WITH pending AS (
        SELECT a.id FROM plume.assessments a
        JOIN plume.activities p ON p.workspace_id=a.workspace_id AND p.id=a.activity_id
        WHERE a.workspace_id=$1 AND a.refresh_mode='automatic'
          AND a.next_refresh_at>statement_timestamp()+interval '15 seconds'
          AND (p.asset_id=ANY($3::bigint[]) OR EXISTS (
              SELECT 1 FROM plume.catalog_entries ce WHERE ce.workspace_id=a.workspace_id
              AND ce.source_id=ANY($2::bigint[]) AND ce.asset_id=p.asset_id))
        ORDER BY a.id FOR UPDATE OF a
    ) UPDATE plume.assessments a SET next_refresh_at=least(a.next_refresh_at,statement_timestamp()+interval '15 seconds')
    FROM pending p WHERE a.workspace_id=$1 AND a.id=p.id AND a.refresh_mode='automatic'`, ws, sources, assets)
	return e
}

// If the customer node goes offline, the existing timer will refresh at
// evidence expiry even when the normal assessment interval is much longer.
func boundAssessmentFreshness(ctx context.Context, tx pgx.Tx, ws, id, asset int64) error {
	_, e := tx.Exec(ctx, `WITH deadlines(deadline) AS (
        SELECT b.observed_at+make_interval(mins=>s.max_age_minutes)
        FROM plume.application_sources s JOIN plume.application_batches b
          ON b.workspace_id=s.workspace_id AND b.source_id=s.id AND b.id=s.latest_batch_id
        WHERE s.workspace_id=$1 AND $3::bigint=ANY(s.asset_ids) AND s.revoked_at IS NULL AND b.status='success'
        UNION ALL
        SELECT dr.observed_at+make_interval(mins=>greatest(ds.interval_minutes*3,60))
        FROM plume.catalog_entries ce JOIN plume.discovery_sources ds ON ds.id=ce.source_id AND ds.workspace_id=ce.workspace_id
        JOIN plume.discovery_runs dr ON dr.id=ce.run_id AND dr.source_id=ds.id AND dr.workspace_id=ce.workspace_id
        WHERE ce.workspace_id=$1 AND ce.asset_id=$3 AND `+catalogCurrent+`
    ), next AS (SELECT min(deadline)+interval '1 second' AS at_time FROM deadlines WHERE deadline>=now())
    UPDATE plume.assessments a SET next_refresh_at=next.at_time FROM next WHERE a.workspace_id=$1 AND a.id=$2
        AND a.refresh_mode='automatic' AND next.at_time<a.next_refresh_at`, ws, id, asset)
	return e
}

type AssessmentRefreshPolicy struct {
	AutoReassessment *bool  `json:"autoReassessment,omitempty"`
	ReassessmentDays *int   `json:"reassessmentDays,omitempty"`
	Revision         int64  `json:"revision"`
	RefreshMode      string `json:"refreshMode"`
	RefreshMinutes   int    `json:"refreshMinutes"`
}

// A timing change cannot acknowledge a pending reassessment, edit answers or
// rewrite a frozen report. Switching to automatic queues an immediate check.
func (s *Store) SetAssessmentRefreshPolicy(ctx context.Context, ws, actor, id int64, p AssessmentRefreshPolicy) (AssessmentDetail, error) {
	policyOnly := p.RefreshMode == "" && p.RefreshMinutes == 0 && (p.AutoReassessment != nil || p.ReassessmentDays != nil)
	if p.ReassessmentDays != nil && (*p.ReassessmentDays < 1 || *p.ReassessmentDays > 365) || p.Revision < 1 || !policyOnly && (p.RefreshMode != "automatic" && p.RefreshMode != "interval" || p.RefreshMinutes < 5 || p.RefreshMinutes > 43200) {
		return AssessmentDetail{}, ErrInvalid
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		if role != "owner" {
			return ErrForbidden
		}
		tag, e := tx.Exec(ctx, `UPDATE plume.assessments SET worker_retry_at=CASE WHEN $8 THEN worker_retry_at END,worker_failures=CASE WHEN $8 THEN worker_failures ELSE 0 END,
            refresh_mode=CASE WHEN $8 THEN refresh_mode ELSE $4 END,refresh_minutes=CASE WHEN $8 THEN refresh_minutes ELSE $5 END,
            auto_reassessment=COALESCE($6,auto_reassessment),reassessment_days=COALESCE($7,reassessment_days),revision=revision+1,updated_at=clock_timestamp(),
            next_refresh_at=CASE WHEN $6 IS TRUE AND reassessment_pending AND next_refresh_at IS NOT NULL THEN now() WHEN $8 THEN next_refresh_at WHEN $4='automatic' THEN now() ELSE now()+make_interval(mins=>$5) END
            WHERE workspace_id=$1 AND id=$2 AND revision=$3`, ws, id, p.Revision, p.RefreshMode, p.RefreshMinutes, p.AutoReassessment, p.ReassessmentDays, policyOnly)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		_, e = tx.Exec(ctx, `INSERT INTO plume.assessment_events(assessment_id,actor_id,action,snapshot)
            VALUES($1,$2,'refresh_policy_changed',$3)`, id, actor, p)
		return e
	})
	if err != nil {
		return AssessmentDetail{}, storeError(err)
	}
	return s.Assessment(ctx, ws, actor, id)
}
