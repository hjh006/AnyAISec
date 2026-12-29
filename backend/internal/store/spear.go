package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

type SpearRecord struct {
	BindingID       int64      `json:"bindingId,omitempty"`
	ScopeType       string     `json:"scopeType"`
	RecoveryUntil   *time.Time `json:"recoveryUntil,omitempty"`
	EndpointStatus  string     `json:"endpointStatus"`
	EndpointUntil   *time.Time `json:"endpointUntil,omitempty"`
	ID              int64      `json:"id"`
	CaseID          int64      `json:"caseId"`
	CredentialID    int64      `json:"credentialId"`
	GatewayRevision int64      `json:"gatewayRevision"`
	State           string     `json:"state"`
	CreatedAt       time.Time  `json:"createdAt"`
	ExpiresAt       time.Time  `json:"expiresAt"`
	Automatic       bool       `json:"automatic"`
	Until           *time.Time `json:"until,omitempty"`
	ReleasedAt      *time.Time `json:"releasedAt,omitempty"`
	EnforcedAt      *time.Time `json:"enforcedAt,omitempty"`
	CanStop         bool       `json:"canStop"`
	SpearDecision
	holdID int64
}

type SpearView struct {
	Records []SpearRecord `json:"records"`
}

// This command can only shorten a committed hold. There is no API to
// create a watch, override a gate or authorize an isolation.
type SpearCommand struct {
	Action string `json:"action"`
	ID     int64  `json:"id"`
}

const spearRecords = `SELECT s.id,s.case_id,s.credential_id,s.gateway_revision,s.automatic,
 s.created_at,s.expires_at,coalesce(s.hold_id,0),CASE WHEN s.scope_type='dedicated' THEN s.response_until ELSE h.until_at END,
 coalesce(s.ended_at,CASE WHEN h.released_at<h.until_at THEN h.released_at END),coalesce(h.enforced_at,s.restricted_at),
 CASE WHEN s.stopped_at IS NOT NULL THEN 'cancelled'
  WHEN s.ended_at IS NOT NULL OR h.released_at<h.until_at THEN 'released'
  WHEN s.scope_type='dedicated' AND s.executed_at IS NOT NULL THEN
   CASE WHEN s.response_until>statement_timestamp() THEN 'active'
   WHEN s.recovery_until>statement_timestamp() THEN 'recovering' ELSE 'expired' END
  WHEN s.hold_id IS NOT NULL THEN CASE WHEN h.released_at IS NULL AND h.until_at>statement_timestamp() THEN 'active' ELSE 'expired' END
  WHEN s.expires_at<=statement_timestamp() THEN 'expired'
  WHEN s.automatic THEN 'watching' ELSE 'cancelled' END, s.snapshot,coalesce(s.binding_id,0),s.scope_type,s.recovery_until,` + spearEndpointProjection + `
 FROM plume.spear_guards s LEFT JOIN plume.ai_defense_holds h ON h.workspace_id=s.workspace_id AND h.id=s.hold_id
 AND h.case_id=s.case_id AND h.credential_id=s.credential_id WHERE s.workspace_id=$1`

func scanSpear(row pgx.CollectableRow) (v SpearRecord, e error) {
	var snapshot *SpearDecision
	e = row.Scan(&v.ID, &v.CaseID, &v.CredentialID, &v.GatewayRevision, &v.Automatic, &v.CreatedAt, &v.ExpiresAt,
		&v.holdID, &v.Until, &v.ReleasedAt, &v.EnforcedAt, &v.State, &snapshot, &v.BindingID, &v.ScopeType, &v.RecoveryUntil, &v.EndpointStatus, &v.EndpointUntil)
	v.SpearDecision = spearFacts{}.decision()
	v.Level = 0
	if snapshot != nil {
		v.SpearDecision = *snapshot
	}
	return
}

// The dashboard is read-only. Even a fully green preview has no authority
// to apply a hold. The worker takes new locks and recomputes every fact.
func (s *Store) Spear(ctx context.Context, ws, actor int64) (v SpearView, err error) {
	v.Records = []SpearRecord{}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, false)
		if e != nil {
			return e
		}
		rows, e := tx.Query(ctx, spearRecords+` ORDER BY coalesce(s.ended_at IS NULL AND (h.released_at IS NULL OR h.released_at>=h.until_at) AND coalesce(s.recovery_until,h.until_at)>statement_timestamp(),false) DESC, s.id DESC LIMIT 50`, ws)
		if e != nil {
			return e
		}
		if v.Records, e = pgx.CollectRows(rows, scanSpear); e != nil {
			return e
		}
		for i := range v.Records {
			r := &v.Records[i]
			if r.State == "watching" {
				facts, e := readSpearFacts(ctx, tx, ws, r.ID)
				if e != nil {
					return e
				}
				r.SpearDecision = facts.decision()
			}
			r.CanStop = (r.State == "active" || r.State == "recovering") && (role == "owner" || role == "reviewer")
		}
		return nil
	})
	return v, storeError(err)
}

func (s *Store) ActOnSpear(ctx context.Context, ws, actor int64, in SpearCommand) error {
	if in.Action != "stop" || in.ID < 1 {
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
		r, e := lockSpear(ctx, tx, ws, in.ID)
		if e != nil {
			return e
		}
		if r.State != "active" && r.State != "recovering" {
			return ErrConflict
		}
		return releaseSpear(ctx, tx, ws, actor, r)
	}))
}

// Called only after a new, authenticated gateway denial was persisted in
// the same transaction. Only a dedicated binding may start a further
// observation after rate limiting. Each escalation needs fresh evidence.
func observeSpear(ctx context.Context, tx pgx.Tx, ws, caseID int64, b defenseBinding, ref int64) error {
	var id int64
	e := tx.QueryRow(ctx, `INSERT INTO plume.spear_guards(workspace_id,case_id,credential_id,gateway_revision,catalog_digest,
  tenant_revision,automatic,first_ref,binding_id,binding_revision,access_revision,scope_type,application_id,created_at,expires_at,next_run_at)
 SELECT e.workspace_id,e.case_id,e.credential_id,e.gateway_revision,g.configuration->>'catalogDigest',
  t.revision,true,e.ref_id,k.workload_binding_id,k.workload_binding_revision,w.gateway_access_revision,x.spear_scope,k.application_id,
  e.received_at,least(k.expires_at,e.received_at+interval '2 minutes'),e.received_at
 FROM plume.ai_defense_evidence e
 JOIN plume.ai_gateway_credentials k ON k.workspace_id=e.workspace_id AND k.id=e.credential_id
 JOIN plume.ai_gateway_workload_bindings x ON x.workspace_id=k.workspace_id AND x.id=k.workload_binding_id
    AND x.application_id=k.application_id AND x.enabled AND x.revision=k.workload_binding_revision
 JOIN plume.ai_gateway_settings g ON g.workspace_id=e.workspace_id AND g.revision=e.gateway_revision
 JOIN plume.workspaces w ON w.id=e.workspace_id JOIN plume.tenants t ON t.id=w.tenant_id
 WHERE e.workspace_id=$1 AND e.case_id=$2 AND e.ref_id=$3 AND e.origin='gateway' AND e.outcome='blocked'
    AND e.spear_request_ref IS NOT NULL AND e.spear_node_id=$4 AND e.spear_node_revision=$5 AND e.credential_id=$6
    AND e.signal IN ('injection','tool_abuse') AND e.gateway_revision>0 AND NOT(t.paused OR t.suspended)
    AND k.enabled AND k.revoked_at IS NULL AND k.expires_at>clock_timestamp()
    AND e.observed_at>=k.created_at AND e.received_at-e.observed_at BETWEEN interval '0' AND interval '10 seconds'
    AND g.configuration->>'catalogDigest' ~ '^[0-9a-f]{64}$'
    AND NOT EXISTS(SELECT FROM plume.spear_guards prev WHERE prev.workspace_id=$1 AND prev.credential_id=$6 AND prev.automatic
       AND (x.spear_scope<>'dedicated' OR prev.next_run_at IS NOT NULL OR prev.stopped_at IS NOT NULL
         OR prev.ended_at IS NOT NULL OR prev.level>=2))
 ON CONFLICT DO NOTHING RETURNING id`, ws, caseID, ref, b.SpearNodeID, b.SpearNodeRevision, b.CredentialID).Scan(&id)
	if errors.Is(e, pgx.ErrNoRows) {
		return nil
	}
	if e != nil {
		return e
	}
	return identityAudit(ctx, tx, ws, 0, "spear.detected", "spear", map[string]int64{"id": id, "caseId": caseID, "credentialId": b.CredentialID, "receipt": ref})
}

func lockSpear(ctx context.Context, tx pgx.Tx, ws, id int64) (SpearRecord, error) {
	var r SpearRecord
	// Re-read the hold after waiting for a concurrent decision or release.
	if e := tx.QueryRow(ctx, `SELECT id FROM plume.spear_guards WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, ws, id).Scan(&id); e != nil {
		return r, e
	}
	if e := defenseLock(ctx, tx, ws); e != nil {
		return r, e
	}
	rows, e := tx.Query(ctx, spearRecords+" AND s.id=$2", ws, id)
	if e != nil {
		return r, e
	}
	return pgx.CollectExactlyOneRow(rows, scanSpear)
}

func releaseSpear(ctx context.Context, tx pgx.Tx, ws, actor int64, r SpearRecord) error {
	if r.ScopeType == "dedicated" {
		tag, e := tx.Exec(ctx, `UPDATE plume.spear_guards SET ended_at=clock_timestamp()
 WHERE workspace_id=$1 AND id=$2 AND ended_at IS NULL AND recovery_until>clock_timestamp()`, ws, r.ID)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
	}
	tag, e := tx.Exec(ctx, `UPDATE plume.ai_defense_holds SET released_at=clock_timestamp() WHERE workspace_id=$1 AND id=$2
   AND case_id=$3 AND credential_id=$4 AND released_at IS NULL AND until_at>clock_timestamp()`, ws, r.holdID, r.CaseID, r.CredentialID)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 && r.ScopeType != "dedicated" {
		return ErrConflict
	}
	if _, e = tx.Exec(ctx, `UPDATE plume.ai_defense_cases SET revision=revision+1,changed_at=clock_timestamp()
     WHERE workspace_id=$1 AND id=$2`, ws, r.CaseID); e != nil {
		return e
	}
	if e = defenseAction(ctx, tx, ws, r.CaseID, r.CredentialID, actor, 0, "release", nil); e != nil {
		return e
	}
	return identityAudit(ctx, tx, ws, actor, "spear.release", "spear", map[string]int64{"id": r.ID, "holdId": r.holdID})
}

func cancelSpear(ctx context.Context, tx pgx.Tx, ws, id int64, f spearFacts) error {
	tag, e := tx.Exec(ctx, `UPDATE plume.spear_guards SET stopped_at=clock_timestamp(),next_run_at=NULL,snapshot=$3
  WHERE workspace_id=$1 AND id=$2 AND automatic AND hold_id IS NULL AND stopped_at IS NULL`, ws, id, f.decision())
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return identityAudit(ctx, tx, ws, 0, "spear.cancel", "spear", map[string]any{"id": id, "decision": f.decision()})
}
