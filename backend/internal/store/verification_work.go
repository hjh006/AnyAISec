package store

import (
	"context"
	"slices"

	"github.com/jackc/pgx/v5"
)

// The digest is an internal deduplication key. Nothing in this projection
// supplies a gateway identity, control action, tool arguments or credentials.
type workSignal struct {
	Kind     string `json:"kind"`
	Target   string `json:"target"`
	Signal   string `json:"signal"`
	SourceID int64  `json:"source_id"`
	Ref      string `json:"ref"`
	Priority int    `json:"priority"`
	Origin   int64  `json:"origin"`
}

func excludeReviewedExecutions(ctx context.Context, tx pgx.Tx, ws int64, lists ...*[]VerificationRetestItem) error {
	var keys []string
	for _, list := range lists {
		for _, item := range *list {
			if item.Kind == "execution" {
				keys = append(keys, assessmentDigest(item.target()))
			}
		}
	}
	if len(keys) == 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT t.target_digest,max(t.source_id)
 FROM plume.security_work_items t JOIN plume.workspaces w ON t.workspace_id=w.id
 WHERE t.workspace_id=$1 AND t.kind='execution' AND t.state='closed' AND t.target_digest=ANY($2)
 AND t.opened_at>now()-w.result_retention_days*interval '24 hours'
 GROUP BY t.target_digest`, ws, keys)
	if err != nil {
		return err
	}
	defer rows.Close()
	reviewed := map[string]int64{}
	for rows.Next() {
		var k string
		var id int64
		if err := rows.Scan(&k, &id); err != nil {
			return err
		}
		reviewed[k] = id
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, list := range lists {
		*list = slices.DeleteFunc(*list, func(i VerificationRetestItem) bool {
			if i.Kind != "execution" {
				return false
			}
			latest, ok := reviewed[assessmentDigest(i.target())]
			return ok && i.ReceiptID <= latest
		})
	}
	return nil
}

// Work is projected in the same transaction as the report. A second
// verification of the same target updates its last-seen observation only.
// The case is never a gateway denial and cannot trigger a credential hold.
func projectVerificationWork(ctx context.Context, tx pgx.Tx, ws int64, run VerificationRun, r VerificationReport) error {
	signals := r.supplySignals
	var recovered []string
	if run.Retest != nil {
		for _, item := range append(run.Retest.Items, run.overflow...) {
			if item.Kind == "runtime" {
				continue
			}
			key := assessmentDigest(item.target())
			if item.Status == "recovered" {
				recovered = append(recovered, key)
				continue
			}
			if item.Status != "pending" && item.Status != "failed" && item.Kind != "execution" {
				continue
			}
			origin := item.OriginRunID
			if origin == 0 {
				origin = run.ID
			}
			s := workSignal{Target: key, Kind: "policy", Origin: origin, Signal: "verification_failed", Priority: 1, Ref: item.Key}
			if item.Kind == "execution" {
				s.Kind = "execution"
				s.Signal = "execution_" + item.Key
				s.SourceID = item.ReceiptID
				s.Ref = item.ApplicationRef
				s.Priority = 2
			}
			signals = append(signals, s)
		}
	}
	// Correlate all high recommendations before the presentation cap. Multiple
	// rules involving the same root task describe one investigation.
	for _, issue := range r.highTasks {
		signals = append(signals, workSignal{Kind: "behavior", Target: assessmentDigest(issue.TaskID), Signal: "task_risk", Priority: 1, SourceID: issue.GatewayReceiptID, Ref: issue.TaskID, Origin: run.ID})
	}
	if len(recovered) > 0 {
		_, err := tx.Exec(ctx, `WITH cleared AS (
   UPDATE plume.security_work_items SET recovery_run_id=$2, latest_run_id=$2,revision=revision+1,changed_at=clock_timestamp()
   WHERE workspace_id=$1 AND state<>'closed' AND kind='policy' AND target_digest=ANY($3::text[]) AND recovery_run_id IS NULL
   RETURNING id,revision
  ) INSERT INTO plume.security_work_events(workspace_id,work_id,revision,action)
    SELECT $1,id,revision,'retested' FROM cleared`, ws, run.ID, recovered)
		if err != nil {
			return err
		}
	}
	if err := openSecurityWork(ctx, tx, ws, run.ID, signals); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `INSERT INTO plume.ai_verification_work(workspace_id,run_id,work_id)
   SELECT workspace_id,$2,id FROM plume.security_work_items WHERE workspace_id=$1 AND latest_run_id=$2 AND state<>'closed'
   ON CONFLICT DO NOTHING`, ws, run.ID)
	return err
}

// All inputs are server-constructed. A single SQL batch avoids an unbounded
// number of database round trips when many checks fail simultaneously.
func openSecurityWork(ctx context.Context, tx pgx.Tx, ws, runID int64, signals []workSignal) error {
	if len(signals) == 0 {
		return nil
	}
	keys := make([]string, len(signals))
	for i, s := range signals {
		keys[i] = s.Target
	}
	if _, err := expireWork(ctx, tx, ws, keys); err != nil {
		return err
	}
	const incoming = `WITH incoming AS (
  SELECT DISTINCT ON (kind,target) * FROM jsonb_to_recordset($2::jsonb)
   AS x(kind text,target text,signal text,source_id bigint,ref text,priority smallint,origin bigint)
   ORDER BY kind,target,source_id DESC
 ) `
	// A new conflicting receipt or a regression after a successful retest
	// invalidates a pending approval. Keep the original owner and deadline.
	_, err := tx.Exec(ctx, incoming+`,changed AS (
  UPDATE plume.security_work_items t SET revision=t.revision+1,recovery_run_id=NULL,
   state=CASE WHEN t.owner_id IS NULL THEN 'open' ELSE 'assigned' END,
   resolution='',evidence_digest='',submitted_by=NULL,changed_at=clock_timestamp()
  FROM incoming i WHERE t.workspace_id=$1 AND t.kind=i.kind AND t.target_digest=i.target AND t.state<>'closed'
   AND (t.recovery_run_id IS NOT NULL OR i.source_id>t.source_id)
  RETURNING t.id,t.case_id,t.revision
 ), notify AS (
  UPDATE plume.ai_defense_cases c SET revision=c.revision+1,changed_at=clock_timestamp(),last_seen=now(),hits=hits+1
  FROM changed WHERE c.workspace_id=$1 AND c.id=changed.case_id
 ) INSERT INTO plume.security_work_events(workspace_id,work_id,revision,action)
    SELECT $1,id,revision,'regressed' FROM changed`, ws, signals)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, incoming+`, saved AS (
 INSERT INTO plume.security_work_items AS t
 (workspace_id,kind,target_digest,signal,source_id,source_ref,origin_run_id,latest_run_id,priority,due_at)
 SELECT $1,i.kind,i.target,i.signal,i.source_id,i.ref,NULLIF(i.origin,0),NULLIF($3::bigint,0),i.priority,
  now()+CASE i.priority WHEN 1 THEN interval '4 hours' WHEN 2 THEN interval '24 hours' ELSE interval '72 hours' END
 FROM incoming i WHERE NOT EXISTS (
    SELECT FROM plume.security_work_items p JOIN plume.workspaces w ON w.id=p.workspace_id
    WHERE p.workspace_id=$1 AND p.kind=i.kind AND p.target_digest=i.target AND p.state='closed'
     AND p.opened_at>now()-w.result_retention_days*interval '24 hours'
     AND i.kind<>'policy' AND p.source_id>=i.source_id)
 ORDER BY i.kind,i.target
 ON CONFLICT (workspace_id,kind,target_digest) WHERE state<>'closed' DO UPDATE SET
  latest_run_id=EXCLUDED.latest_run_id,last_seen=now(),source_id=greatest(t.source_id,excluded.source_id)
 RETURNING id,case_id
 ) SELECT id FROM saved WHERE case_id IS NULL`, ws, signals, runID)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil || len(ids) == 0 {
		return err
	}
	_, err = tx.Exec(ctx, `WITH alerted AS (
  INSERT INTO plume.ai_defense_cases(workspace_id,lane,origin,source_id,operation,signal,priority,hits,first_seen,last_seen)
  SELECT $1, CASE WHEN kind IN ('transfer','data_case','contract','data_link') THEN 'data' ELSE 'ai' END,
  CASE WHEN kind IN ('execution','behavior','policy') THEN 'verification' ELSE 'operations' END,
  id,kind,signal,priority,1,opened_at,last_seen FROM plume.security_work_items
  WHERE workspace_id=$1 AND id=ANY($2::bigint[]) AND case_id IS NULL
  RETURNING id,source_id
 ),linked AS (
  UPDATE plume.security_work_items w SET case_id=a.id FROM alerted a
  WHERE w.workspace_id=$1 AND w.id=a.source_id RETURNING w.id,w.revision
 ) INSERT INTO plume.security_work_events(workspace_id,work_id,revision,action)
 SELECT $1,id,revision,'opened' FROM linked`, ws, ids)
	return err
}
