package store

import (
	"context"
	"errors"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type ContinuousVerificationPlan struct {
	Pack          *VerificationPin `json:"pack,omitempty"`
	Revision      int64            `json:"revision"`
	Enabled       bool             `json:"enabled"`
	IntervalHours int              `json:"intervalHours"`
}

type ContinuousVerificationState struct {
	ContinuousVerificationPlan
	NextRunAt                *time.Time        `json:"nextRunAt,omitempty"`
	ReceiptDueAt             *time.Time        `json:"receiptDueAt,omitempty"`
	RetestRequestedAt        *time.Time        `json:"retestRequestedAt,omitempty"`
	WorkerFailures           int               `json:"workerFailures"`
	WorkerRetryAt            *time.Time        `json:"workerRetryAt,omitempty"`
	CurrentRevision          int64             `json:"currentRevision"`
	CurrentPublishedRevision int64             `json:"currentPublishedRevision"`
	Runs                     []VerificationRun `json:"runs"`
}

type VerificationCase struct {
	Probe  string `json:"probe"`
	Name   string `json:"name"`
	Status string `json:"status"`
	Code   string `json:"code"`
}

type VerificationRun struct {
	HasGraph              bool                     `json:"hasGraph,omitempty"`
	Pack                  *VerificationPackResult  `json:"pack,omitempty"`
	ComparisonGaps        []string                 `json:"comparisonGaps,omitempty"`
	overflow              []VerificationRetestItem // also project current findings above the presentation cap
	ID                    int64                    `json:"id,omitempty"`
	Trigger               string                   `json:"trigger"`
	CreatedAt             time.Time                `json:"createdAt"`
	ConfigurationRevision int64                    `json:"configurationRevision"`
	BaselineVersion       string                   `json:"baselineVersion"`
	BaselineDigest        string                   `json:"baselineDigest"`
	EngineVersion         string                   `json:"engineVersion"`
	InspectionVersion     string                   `json:"inspectionVersion"`
	Status                string                   `json:"status"`
	Cases                 []VerificationCase       `json:"cases"`
	CoverageGaps          []string                 `json:"coverageGaps"`
	ComparedTo            int64                    `json:"comparedTo,omitempty"`
	Regressions           []string                 `json:"regressions"`
	Recoveries            []string                 `json:"recoveries"`
	Evidence              ContinuousEvidence       `json:"evidence"`
	Retest                *VerificationRetest      `json:"retest,omitempty"`
	HasReport             bool                     `json:"hasReport,omitempty"`
}

// This report tests the saved draft. Runtime coverage belongs to a different
// revision (the published catalog) and never changes the policy verdict.
func verifyDraft(v AISecurityConfiguration, at time.Time) VerificationRun {
	pack := BaselineAISecurityRegressionPack()
	run := VerificationRun{
		CreatedAt: at.UTC(), ConfigurationRevision: v.Revision,
		BaselineVersion: pack.Version, BaselineDigest: pack.Digest,
		EngineVersion: aisecurity.RuntimeProtocolVersion, InspectionVersion: aisecurity.InspectionVersion,
		Cases: []VerificationCase{}, CoverageGaps: []string{}, Regressions: []string{}, Recoveries: []string{},
	}
	if v.Revision == 0 || len(v.Configuration.Applications) == 0 {
		run.Status = "unconfigured"
		return run
	}
	evaluation := aiEvaluateRegression(v.Configuration, v.Revision, pack, aiPackSummary(0, pack, at), at)
	run.Status, run.CoverageGaps = evaluation.Status, evaluation.CoverageGaps
	for _, c := range evaluation.Cases {
		// A missing mandatory probe is a failure even when there was no
		// usable catalog scope from which to construct a decision.
		if c.Status == "failed" && c.Code == "probe_not_applicable" {
			c.Code = "required_probe_missing"
		}
		run.Cases = append(run.Cases, VerificationCase{c.Probe, c.Name, c.Status, c.Code})
	}
	return run
}

func (run *VerificationRun) compare(old VerificationRun) {
	run.ComparedTo = 0
	run.Regressions = []string{}
	run.Recoveries = []string{}
	run.ComparisonGaps = nil
	if old.ID == 0 {
		return
	}
	if old.EngineVersion != run.EngineVersion {
		run.ComparisonGaps = append(run.ComparisonGaps, "engine")
	}
	if old.InspectionVersion != run.InspectionVersion {
		run.ComparisonGaps = append(run.ComparisonGaps, "inspection")
	}
	if old.BaselineDigest != run.BaselineDigest {
		run.ComparisonGaps = append(run.ComparisonGaps, "baseline")
	}
	if old.Status == "unconfigured" || run.Status == "unconfigured" {
		run.ComparisonGaps = append(run.ComparisonGaps, "catalog")
	}
	comparable := len(run.ComparisonGaps) == 0
	if old.Pack != nil && run.Pack == nil || run.Pack != nil && (old.Pack == nil || old.Pack.Digest != run.Pack.Digest) {
		run.ComparisonGaps = append(run.ComparisonGaps, "pack")
	}
	if !comparable {
		return
	}
	run.ComparedTo = old.ID
	run.Pack.compare(old.Pack, old.ID)
	previous := make(map[string]string, len(old.Cases))
	for _, c := range old.Cases {
		previous[c.Probe] = c.Status
	}
	for _, c := range run.Cases {
		if previous[c.Probe] == "passed" && c.Status == "failed" {
			run.Regressions = append(run.Regressions, c.Probe)
		}
		if previous[c.Probe] == "failed" && c.Status == "passed" {
			run.Recoveries = append(run.Recoveries, c.Probe)
		}
	}
}

func verificationHistory(ctx context.Context, tx pgx.Tx, ws int64, limit int) ([]VerificationRun, error) {
	rows, e := tx.Query(ctx, `SELECT r.id,r.report,r.analysis IS NOT NULL,coalesce(r.analysis ? 'graphDigest',false) FROM plume.ai_verification_runs r
    JOIN plume.workspaces w ON w.id=r.workspace_id WHERE r.workspace_id=$1
    AND r.created_at>now()-w.result_retention_days*interval '24 hours'
    ORDER BY r.id DESC LIMIT $2`, ws, limit)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []VerificationRun{}
	for rows.Next() {
		var id int64
		var run VerificationRun
		var hasReport bool
		if e := rows.Scan(&id, &run, &hasReport, &run.HasGraph); e != nil {
			return nil, e
		}
		run.ID = id
		run.HasReport = hasReport
		out = append(out, run)
	}
	return out, rows.Err()
}

func readVerification(ctx context.Context, tx pgx.Tx, ws int64) (v ContinuousVerificationState, err error) {
	var pin VerificationPin
	err = tx.QueryRow(ctx, `SELECT coalesce(p.pack_id,0),coalesce(p.pack_revision,0),coalesce(p.pack_digest,''),coalesce(p.revision,0),coalesce(p.interval_hours,24),p.next_run_at,
        p.retest_requested_at,p.receipt_due_at,coalesce(p.worker_failures,0),p.worker_retry_at,coalesce(c.revision,0),coalesce(c.published_revision,0)
        FROM plume.workspaces w LEFT JOIN plume.ai_verification_plans p ON p.workspace_id=w.id
        LEFT JOIN plume.ai_security_configurations c ON c.workspace_id=w.id WHERE w.id=$1`, ws).
		Scan(&pin.ID, &pin.Revision, &pin.Digest, &v.Revision, &v.IntervalHours, &v.NextRunAt, &v.RetestRequestedAt, &v.ReceiptDueAt, &v.WorkerFailures, &v.WorkerRetryAt, &v.CurrentRevision, &v.CurrentPublishedRevision)
	if err != nil {
		return v, err
	}
	if pin.ID > 0 {
		v.Pack = &pin
	}
	v.Enabled = v.NextRunAt != nil
	v.Runs, err = verificationHistory(ctx, tx, ws, 30)
	if err == nil {
		err = annotateOriginAvailability(ctx, tx, ws, v.Runs)
	}
	if err == nil {
		err = annotateReceiptAvailability(ctx, tx, ws, v.Runs)
	}
	return
}

func (s *Store) ContinuousVerification(ctx context.Context, ws, actor int64) (v ContinuousVerificationState, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		var e error
		v, e = readVerification(ctx, tx, ws)
		return e
	})
	return v, storeError(err)
}

func (s *Store) SetContinuousVerification(ctx context.Context, ws, actor int64, plan ContinuousVerificationPlan) (v ContinuousVerificationState, err error) {
	if plan.Revision < 0 || (plan.IntervalHours != 1 && plan.IntervalHours != 6 && plan.IntervalHours != 24) {
		return v, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		if role != "owner" {
			return ErrForbidden
		}
		if _, e = tx.Exec(ctx, `INSERT INTO plume.ai_verification_plans(workspace_id) VALUES($1) ON CONFLICT DO NOTHING`, ws); e != nil {
			return e
		}
		var pin VerificationPin
		var revision int64
		if e = tx.QueryRow(ctx, `SELECT revision,coalesce(pack_id,0),coalesce(pack_revision,0),coalesce(pack_digest,'') FROM plume.ai_verification_plans WHERE workspace_id=$1 FOR UPDATE`, ws).Scan(&revision, &pin.ID, &pin.Revision, &pin.Digest); e != nil {
			return e
		}
		if revision != plan.Revision {
			return ErrConflict
		}
		// An older client changing only the cadence may not clear an existing pin.
		if plan.Pack != nil {
			pin = *plan.Pack
			if pin.ID == 0 && pin != (VerificationPin{}) || pin.ID < 0 || pin.ID > 0 && (pin.Revision <= 0 || !digestPattern.MatchString(pin.Digest)) {
				return ErrInvalid
			}
		}
		if pin.ID > 0 {
			if _, _, e = approvedVerificationPack(ctx, tx, ws, pin); e != nil {
				return e
			}
		}
		tag, e := tx.Exec(ctx, `UPDATE plume.ai_verification_plans SET revision=revision+1,interval_hours=$3,
   pack_id=nullif($5::bigint,0),pack_revision=nullif($6::bigint,0),pack_digest=nullif($7::text,''),
            next_run_at=CASE WHEN $4 THEN clock_timestamp() END,retest_requested_at=NULL,receipt_due_at=NULL,worker_failures=0,worker_retry_at=NULL
            WHERE workspace_id=$1 AND revision=$2 AND (interval_hours<>$3 OR (next_run_at IS NOT NULL)<>$4 OR coalesce(pack_id,0)<>$5 OR coalesce(pack_revision,0)<>$6)`,
			ws, plan.Revision, plan.IntervalHours, plan.Enabled, pin.ID, pin.Revision, pin.Digest)
		if e != nil {
			return e
		}
		if tag.RowsAffected() == 1 {
			plan.Revision++
			if e = identityAudit(ctx, tx, ws, actor, "gateway.verification_plan_changed", "ai_verification", plan); e != nil {
				return e
			}
		}
		v, e = readVerification(ctx, tx, ws)
		if e == nil && v.Revision != plan.Revision {
			return ErrConflict
		}
		return e
	})
	return v, storeError(err)
}

// Both callers hold the plan row. Updating it even on a manual run forces
// overlapping repeatable-read snapshots to retry against the winning report.
func runVerification(ctx context.Context, tx pgx.Tx, ws, actor int64, trigger string) error {
	var at time.Time
	var pin VerificationPin
	if e := tx.QueryRow(ctx, `UPDATE plume.ai_verification_plans SET last_run_at=now(),
        next_run_at=CASE WHEN $2 AND next_run_at<=now() THEN now()+interval_hours*interval '1 hour' ELSE next_run_at END,
        worker_failures=CASE WHEN $2 OR retest_requested_at IS NOT NULL THEN 0 ELSE worker_failures END,
        worker_retry_at=CASE WHEN $2 OR retest_requested_at IS NOT NULL THEN NULL ELSE worker_retry_at END,
        receipt_last_run_at=CASE WHEN receipt_due_at IS NOT NULL THEN now() ELSE receipt_last_run_at END,
        receipt_due_at=NULL,retest_requested_at=NULL WHERE workspace_id=$1 RETURNING last_run_at,coalesce(pack_id,0),coalesce(pack_revision,0),coalesce(pack_digest,'')`, ws, trigger != "manual").Scan(&at, &pin.ID, &pin.Revision, &pin.Digest); e != nil {
		return e
	}
	draft, e := aiConfiguration(ctx, tx, ws, false)
	if e != nil {
		return e
	}
	run := verifyDraft(draft, at)
	run.Trigger = trigger
	if e = run.evaluatePack(ctx, tx, ws, pin, draft); e != nil {
		return e
	}
	run.Evidence, e = continuousEvidence(ctx, tx, ws)
	if e != nil {
		return e
	}
	if _, e = tx.Exec(ctx, `UPDATE plume.ai_verification_plans SET missing_evidence=$2 WHERE workspace_id=$1 AND missing_evidence<>$2`, ws, run.Evidence.Required > run.Evidence.Observed); e != nil {
		return e
	}
	previous, e := verificationHistory(ctx, tx, ws, 1)
	if e != nil {
		return e
	}
	if len(previous) > 0 {
		run.compare(previous[0])
	}
	if e = trackVerificationRetest(ctx, tx, ws, &run, previous, draft); e != nil {
		return e
	}
	if e = tx.QueryRow(ctx, `INSERT INTO plume.ai_verification_runs(workspace_id,actor_id,report)
        VALUES($1,NULLIF($2::bigint,0),$3) RETURNING id`, ws, actor, run).Scan(&run.ID); e != nil {
		return e
	}
	if run.Retest != nil && run.Retest.Open > 0 {
		if _, e = tx.Exec(ctx, `INSERT INTO plume.ai_verification_origins(workspace_id,run_id,first_seen,configuration_revision,baseline_digest,engine_version,inspection_version)
       VALUES($1,$2,$3,$4,$5,$6,$7)`, ws, run.ID, run.CreatedAt, run.ConfigurationRevision, run.BaselineDigest, run.EngineVersion, run.InspectionVersion); e != nil {
			return e
		}
	}
	if e = saveVerificationReport(ctx, tx, ws, run); e != nil {
		return e
	}
	_, e = tx.Exec(ctx, `DELETE FROM plume.ai_verification_runs WHERE workspace_id=$1 AND id IN
        (SELECT id FROM plume.ai_verification_runs WHERE workspace_id=$1 ORDER BY id DESC OFFSET 30)`, ws)
	return e
}

func (s *Store) RunContinuousVerification(ctx context.Context, ws, actor int64) (v ContinuousVerificationState, err error) {
	for range 3 {
		err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
			if e := aiEditor(ctx, tx, ws, actor); e != nil {
				return e
			}
			if _, e := tx.Exec(ctx, `INSERT INTO plume.ai_verification_plans(workspace_id) VALUES($1) ON CONFLICT DO NOTHING`, ws); e != nil {
				return e
			}
			if e := runVerification(ctx, tx, ws, actor, "manual"); e != nil {
				return e
			}
			var e error
			v, e = readVerification(ctx, tx, ws)
			return e
		})
		if !verificationSnapshotChanged(err) {
			return v, storeError(err)
		}
	}
	return ContinuousVerificationState{}, ErrConflict
}

func verificationSnapshotChanged(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "40001"
}

func (s *Store) RunDueContinuousVerifications(ctx context.Context, limit int) (int, error) {
	const due = `SELECT p.workspace_id,p.id,(p.retest_requested_at IS NOT NULL OR COALESCE(p.receipt_due_at<=now(),false))::int
        FROM plume.ai_verification_plans p
        JOIN plume.workspaces w ON w.id=p.workspace_id JOIN plume.tenants t ON t.id=w.tenant_id
        WHERE NOT (t.paused OR t.suspended) AND p.next_run_at IS NOT NULL
        AND (p.retest_requested_at IS NOT NULL OR p.receipt_due_at<=now() OR p.next_run_at<=now())
        AND (p.worker_retry_at IS NULL OR p.worker_retry_at<=now())
        ORDER BY least(p.retest_requested_at,p.receipt_due_at,p.next_run_at),p.id FOR UPDATE OF p SKIP LOCKED LIMIT 1`
	// A concurrent worker can finish after this snapshot starts but before
	// the lock attempt. Re-select only the remaining jobs in a fresh snapshot.
	completed := 0
	for range 3 {
		n, err := s.runDue(ctx, limit-completed, 25, pgx.RepeatableRead, "ai_verification_plans", due,
			func(tx pgx.Tx, ws, _, retest int64) error {
				trigger := "scheduled"
				if retest != 0 {
					trigger = "retest"
				}
				return runVerification(ctx, tx, ws, 0, trigger)
			})
		completed += n
		if !verificationSnapshotChanged(err) {
			return completed, err
		}
	}
	return completed, ErrConflict
}

func (s *Store) PruneExpiredVerifications(ctx context.Context) (int64, error) {
	if _, e := s.pool.Exec(ctx, `DELETE FROM plume.tracewing_investigations WHERE id IN (
        SELECT i.id FROM plume.tracewing_investigations i JOIN plume.workspaces w ON w.id=i.workspace_id
        WHERE i.created_at<=now()-w.result_retention_days*interval '24 hours'
        ORDER BY i.created_at LIMIT 500 FOR SHARE OF w SKIP LOCKED FOR UPDATE OF i SKIP LOCKED)`); e != nil {
		return 0, e
	}
	if _, e := s.pool.Exec(ctx, `DELETE FROM plume.endpoint_browser_trials WHERE id IN (
        SELECT t.id FROM plume.endpoint_browser_trials t JOIN plume.workspaces w ON w.id=t.workspace_id
        WHERE t.checked_at<=now()-w.result_retention_days*interval '24 hours'
        ORDER BY t.checked_at LIMIT 500 FOR SHARE OF w SKIP LOCKED)`); e != nil {
		return 0, e
	}
	if _, e := s.pool.Exec(ctx, `DELETE FROM plume.ai_component_inventories WHERE id IN (
        SELECT i.id FROM plume.ai_component_inventories i JOIN plume.workspaces w ON w.id=i.workspace_id
        WHERE i.observed_at<=now()-w.result_retention_days*interval '24 hours'
        ORDER BY i.observed_at LIMIT 500 FOR SHARE OF w SKIP LOCKED FOR UPDATE OF i SKIP LOCKED)`); e != nil {
		return 0, e
	}
	if _, e := s.pool.Exec(ctx, `DELETE FROM plume.ai_data_links WHERE id IN (
        SELECT l.id FROM plume.ai_data_links l JOIN plume.workspaces w ON w.id=l.workspace_id
        WHERE l.proposed_at<=now()-w.result_retention_days*interval '24 hours'
        ORDER BY l.proposed_at LIMIT 500 FOR SHARE OF w SKIP LOCKED FOR UPDATE OF l SKIP LOCKED)`); e != nil {
		return 0, e
	}
	if _, e := s.pool.Exec(ctx, `DELETE FROM plume.ai_verification_origins o WHERE (workspace_id,run_id) IN (
        SELECT a.workspace_id,a.run_id FROM plume.ai_verification_origins a JOIN plume.workspaces w ON w.id=a.workspace_id
        WHERE a.first_seen<=now()-w.result_retention_days*interval '24 hours'
        ORDER BY a.first_seen LIMIT 500 FOR SHARE OF w SKIP LOCKED FOR UPDATE OF a SKIP LOCKED)`); e != nil {
		return 0, e
	}
	tag, e := s.pool.Exec(ctx, `DELETE FROM plume.ai_verification_runs WHERE id IN (
        SELECT r.id FROM plume.ai_verification_runs r JOIN plume.workspaces w ON w.id=r.workspace_id
        WHERE r.created_at<=now()-w.result_retention_days*interval '24 hours'
        LIMIT 500 FOR SHARE OF w SKIP LOCKED FOR UPDATE OF r SKIP LOCKED)`)
	return tag.RowsAffected(), e
}
