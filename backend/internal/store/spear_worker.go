package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Each evaluation runs on fresh committed facts after locks are acquired.
// The decision transaction never contacts an external endpoint. A separately
// authorized device adapter can only consume committed, unexpired decisions.
func (s *Store) RunDueSpear(ctx context.Context, limit int) (int, error) {
	const due = `SELECT workspace_id,id,0::bigint FROM plume.spear_guards
  WHERE next_run_at<=statement_timestamp() AND (worker_retry_at IS NULL OR worker_retry_at<=statement_timestamp())
   AND expires_at>statement_timestamp() AND stopped_at IS NULL AND executed_at IS NULL AND automatic
  ORDER BY next_run_at,id FOR UPDATE SKIP LOCKED LIMIT 1`
	return s.runDue(ctx, limit, 25, pgx.ReadCommitted, "spear_guards", due, func(tx pgx.Tx, ws, id, _ int64) error {
		r, e := lockSpear(ctx, tx, ws, id)
		if e != nil || r.State != "watching" {
			return e
		}
		if e = lockSpearScope(ctx, tx, ws, r); e != nil {
			return e
		}
		f, e := readSpearFacts(ctx, tx, ws, id)
		if e != nil {
			return e
		}
		if !f.allow() {
			// Loss of authority, a scope change or conflicting traffic terminates
			// this observation window permanently for the affected token.
			if !f.scope || !f.identity || !f.gateway || !f.credential || !f.incident || !f.quiet || !f.budget || !f.dedicated && !f.impact {
				return cancelSpear(ctx, tx, ws, id, f)
			}
			_, e = tx.Exec(ctx, `UPDATE plume.spear_guards SET next_run_at=clock_timestamp()+interval '5 seconds',
     worker_failures=0,worker_retry_at=NULL WHERE workspace_id=$1 AND id=$2`, ws, id)
			return e
		}
		level := f.level()
		minutes := [...]int{0, 1, 2, 5, 10, 15}[level]
		recovery := [...]int{0, 30, 30, 60, 60, 120}[level]
		if !f.dedicated {
			minutes = 5
		}
		var holdID int64
		var until time.Time
		if level >= 2 {
			// Recheck the earliest deadline inside the write. Any error rolls the
			// hold, case revision, snapshot, action and audit back together.
			e = tx.QueryRow(ctx, `INSERT INTO plume.ai_defense_holds(workspace_id,case_id,credential_id,actor_id,trigger_ref,started_at,until_at)
    SELECT workspace_id,case_id,credential_id,0,$3,statement_timestamp(),
      least(statement_timestamp()+make_interval(mins=>$5),(SELECT k.expires_at FROM plume.ai_gateway_credentials k
       WHERE k.workspace_id=s.workspace_id AND k.id=s.credential_id))
    FROM plume.spear_guards s WHERE workspace_id=$1 AND id=$2 AND stopped_at IS NULL AND hold_id IS NULL
      AND automatic AND clock_timestamp()<$4::timestamptz
      AND NOT EXISTS(SELECT FROM plume.ai_defense_holds h WHERE h.workspace_id=$1 AND h.credential_id=s.credential_id
        AND h.released_at IS NULL AND h.until_at>clock_timestamp())
    RETURNING id,until_at`, ws, id, f.trigger, f.validUntil, minutes).Scan(&holdID, &until)
			if e != nil {
				return e
			}
		}
		// The original credential hold ends at token expiry. The identity lease
		// remains effective across rotations, bounded independently by the level.
		e = tx.QueryRow(ctx, `UPDATE plume.spear_guards s SET hold_id=NULLIF($3::bigint,0),snapshot=$4,executed_at=statement_timestamp(),
    application_id=k.application_id,level=$6,
    response_until=CASE WHEN scope_type='dedicated' THEN statement_timestamp()+make_interval(mins=>$7) ELSE $9::timestamptz END,
    recovery_until=CASE WHEN scope_type='dedicated' THEN statement_timestamp()+make_interval(mins=>$7,secs=>$8) END,
    next_run_at=NULL,worker_failures=0,worker_retry_at=NULL FROM plume.ai_gateway_credentials k
    WHERE s.workspace_id=$1 AND s.id=$2 AND k.workspace_id=$1 AND k.id=s.credential_id
    AND s.executed_at IS NULL AND s.stopped_at IS NULL AND clock_timestamp()<$5
    RETURNING s.response_until`, ws, id, holdID, f.decision(), f.validUntil, level, minutes, recovery, until).Scan(&until)
		if e != nil {
			return e
		}
		if f.dedicated && f.activeLevel > 0 {
			// Retire the weaker restriction when the stronger, independently verified
			// response commits. Keep the old audit snapshot immutable.
			if _, e = tx.Exec(ctx, `UPDATE plume.spear_guards s SET ended_at=clock_timestamp()
  FROM plume.spear_guards current WHERE current.id=$2 AND current.workspace_id=$1 AND s.workspace_id=$1
  AND s.binding_id=current.binding_id AND s.binding_revision=current.binding_revision AND s.level>0 AND s.level<current.level
  AND s.recovery_until>clock_timestamp() AND s.ended_at IS NULL`, ws, id); e != nil {
				return e
			}
		}
		if _, e = tx.Exec(ctx, `UPDATE plume.ai_defense_cases SET revision=revision+1,changed_at=clock_timestamp()
    WHERE workspace_id=$1 AND id=$2`, ws, r.CaseID); e != nil {
			return e
		}
		action, audit := "spear_hold", "spear.hold"
		if level == 1 {
			action, audit = "spear_restrict", "spear.restrict"
		}
		if e = defenseAction(ctx, tx, ws, r.CaseID, r.CredentialID, 0, 0, action, &until); e != nil {
			return e
		}
		return identityAudit(ctx, tx, ws, 0, audit, "spear", map[string]any{
			"id": id, "caseId": r.CaseID, "credentialId": r.CredentialID, "gatewayRevision": r.GatewayRevision,
			"holdId": holdID, "until": until, "trigger": f.trigger, "decision": f.decision(),
		})
	})
}

// Hold the same credential row that admissions read FOR SHARE. Read the
// reservations in a later statement so admissions already in flight win.
func lockSpearScope(ctx context.Context, tx pgx.Tx, ws int64, r SpearRecord) error {
	// Serialize token exchange and lease rotation with the identity check.
	if err := gatewayWorkloadLock(ctx, tx, ws); err != nil {
		return err
	}
	if err := scopeNodeSecrets(ctx, tx, ws); err != nil {
		return err
	}
	var batch pgx.Batch
	batch.Queue(`SELECT t.id FROM plume.workspaces w JOIN plume.tenants t ON t.id=w.tenant_id WHERE w.id=$1 FOR SHARE OF t,w`, ws)
	batch.Queue(`SELECT n.id FROM plume.node_registrations n JOIN plume.node_secrets k ON k.workspace_id=n.workspace_id
   AND k.node_id=n.id AND k.revision=n.revision
   WHERE n.workspace_id=$1 AND n.id IN (SELECT e.spear_node_id FROM plume.ai_defense_evidence e
     WHERE e.workspace_id=$1 AND e.credential_id IN (SELECT id FROM plume.ai_gateway_credentials WHERE workspace_id=$1 AND (id=$2 OR (workload_binding_id=$4 AND $5))) AND e.gateway_revision=$3 AND e.observed_at>statement_timestamp()-interval '2 minutes')
   ORDER BY n.id FOR SHARE OF n,k`, ws, r.CredentialID, r.GatewayRevision, r.BindingID, r.ScopeType == "dedicated")
	batch.Queue(`SELECT id FROM plume.ai_gateway_credentials WHERE workspace_id=$1 AND (id=$2 OR (workload_binding_id=$3 AND $4 AND expires_at>statement_timestamp()-interval '2 minutes')) ORDER BY id FOR UPDATE`, ws, r.CredentialID, r.BindingID, r.ScopeType == "dedicated")
	batch.Queue(`SELECT b.id FROM plume.ai_gateway_workload_bindings b JOIN plume.ai_gateway_credentials k
      ON b.workspace_id=k.workspace_id AND b.id=k.workload_binding_id WHERE k.workspace_id=$1 AND k.id=$2 FOR SHARE OF b`, ws, r.CredentialID)
	batch.Queue(`SELECT revision FROM plume.ai_gateway_settings WHERE workspace_id=$1 FOR SHARE`, ws)
	batch.Queue(`SELECT revision FROM plume.ai_security_configurations WHERE workspace_id=$1 FOR SHARE`, ws)
	batch.Queue(`SELECT id FROM plume.ai_defense_cases WHERE workspace_id=$1 AND credential_id IN (SELECT id FROM plume.ai_gateway_credentials WHERE workspace_id=$1 AND (id=$2 OR (workload_binding_id=$3 AND $4))) AND origin='gateway'
  AND state<>'resolved' AND signal IN ('injection','tool_abuse') ORDER BY id FOR SHARE`, ws, r.CredentialID, r.BindingID, r.ScopeType == "dedicated")
	return tx.SendBatch(ctx, &batch).Close()
}
