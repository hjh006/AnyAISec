package store

import (
	"context"
	"github.com/jackc/pgx/v5"
	"time"
)

// Called only after the control-plane caller and its presented credential have
// been authenticated. An operator checking a record never enters this path.
func witnessDefenseHold(ctx context.Context, tx pgx.Tx, ws, credential int64) (bool, error) {
	var held bool
	e := tx.QueryRow(ctx, `WITH active AS MATERIALIZED (
    SELECT id,clock_timestamp() AS seen FROM plume.ai_defense_holds
    WHERE workspace_id=$1 AND credential_id=$2 AND released_at IS NULL AND until_at>clock_timestamp()
    ORDER BY until_at DESC LIMIT 1
 ), proof AS (
    UPDATE plume.ai_defense_holds h SET enforced_at=a.seen
    FROM active a WHERE h.id=a.id AND h.enforced_at IS NULL AND a.seen<h.until_at
    AND (h.released_at IS NULL OR a.seen<=h.released_at)
 ) SELECT EXISTS(SELECT FROM active)`, ws, credential).Scan(&held)
	return held, e
}

// An old in-flight request completing after a release cannot prove recovery.
// Only a completed, successful, non-cached execution whose *reservation* started
// after release can serve as a witness. Never apply it to multiple holds.
func witnessDefenseRecovery(ctx context.Context, tx pgx.Tx, ws, credential, receipt int64, reservation string) error {
	_, e := tx.Exec(ctx, `WITH last AS (
 SELECT id FROM plume.ai_defense_holds WHERE workspace_id=$1 AND credential_id=$2
 ORDER BY id DESC LIMIT 1
 )
 UPDATE plume.ai_defense_holds h SET restored_at=clock_timestamp(),restore_receipt_id=$3
 FROM last,plume.ai_gateway_reservations r
 WHERE h.id=last.id AND h.restored_at IS NULL AND r.workspace_id=h.workspace_id AND r.credential_id=h.credential_id
 AND r.id=$4 AND r.state='settled' AND r.created_at>=COALESCE(h.released_at,h.until_at)
 AND h.started_at>clock_timestamp()-interval '90 days'`, ws, credential, receipt, reservation)
	return e
}

type DefenseProof struct {
	TriggerRef   int64            `json:"triggerRef,omitempty"`
	ID           int64            `json:"id"`
	CaseID       int64            `json:"caseId"`
	CredentialID int64            `json:"credentialId"`
	ActorID      int64            `json:"actorId"`
	Revision     int64            `json:"revision"`
	StartedAt    time.Time        `json:"startedAt"`
	Until        time.Time        `json:"until"`
	ReleasedAt   *time.Time       `json:"releasedAt,omitempty"`
	EnforcedAt   *time.Time       `json:"enforcedAt,omitempty"`
	RestoredAt   *time.Time       `json:"restoredAt,omitempty"`
	ReceiptID    int64            `json:"receiptId,omitempty"`
	ReviewAt     *time.Time       `json:"reviewAt,omitempty"`
	ReviewResult string           `json:"reviewResult,omitempty"`
	Active       bool             `json:"active"`
	Latest       bool             `json:"latest"`
	Policy       *DefenseSettings `json:"policy,omitempty"`
}

func readDefenseProofs(ctx context.Context, tx pgx.Tx, ws, caseID, before int64, limit int) ([]DefenseProof, error) {
	return listDefenseRows[DefenseProof](ctx, tx, `SELECT coalesce(h.trigger_ref,0),h.id,h.case_id,h.credential_id,h.actor_id,h.policy_revision,h.started_at,h.until_at,
 coalesce(h.released_at,CASE WHEN h.until_at<=statement_timestamp() THEN h.until_at END),h.enforced_at,h.restored_at,coalesce(h.restore_receipt_id,0),
 h.review_at,coalesce(h.review_result,''),h.released_at IS NULL AND h.until_at>statement_timestamp(),
 NOT EXISTS(SELECT 1 FROM plume.ai_defense_holds n WHERE n.workspace_id=h.workspace_id AND n.credential_id=h.credential_id AND n.id>h.id),
 p.settings FROM plume.ai_defense_holds h
 LEFT JOIN plume.ai_defense_policy_history p ON p.workspace_id=h.workspace_id AND p.revision=h.policy_revision
 WHERE h.workspace_id=$1 AND ($2::bigint=0 OR h.case_id=$2) AND h.id<$3 AND h.started_at>statement_timestamp()-interval '90 days'
 ORDER BY h.id DESC LIMIT $4`, ws, caseID, before, limit)
}
func (s *Store) DefenseProofs(ctx context.Context, ws, actor int64, f DefensePageFilter) (out DefensePage[DefenseProof], err error) {
	if !f.valid() || f.SourceID != 0 {
		return out, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, defenseRead, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		var e error
		out.Items, e = readDefenseProofs(ctx, tx, ws, 0, f.Before, f.Limit+1)
		if e == nil && len(out.Items) > f.Limit {
			out.Items = out.Items[:f.Limit]
			out.NextBefore = out.Items[f.Limit-1].ID
		}
		return e
	})
	return out, storeError(err)
}

// Read-back of the exact enforcement record. Does not mint a token, simulate
// traffic, remove a hold, change incident state or assert end-to-end success.
func (s *Store) ReviewDefenseHold(ctx context.Context, ws, actor, id int64) (string, error) {
	var result string
	if id < 1 {
		return "", ErrInvalid
	}
	e := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := gatewayRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		if e := defenseLock(ctx, tx, ws); e != nil {
			return e
		}
		err := tx.QueryRow(ctx, `UPDATE plume.ai_defense_holds h SET review_at=statement_timestamp(),
   review_result=CASE WHEN NOT c.enabled OR c.revoked_at IS NOT NULL OR c.expires_at<=statement_timestamp()
    OR NOT EXISTS (SELECT FROM plume.ai_gateway_settings g CROSS JOIN LATERAL jsonb_array_elements(g.configuration->'applications') app
    WHERE g.workspace_id=h.workspace_id AND g.configuration->'enabled'='true' AND app->>'id'=c.application_id AND app->'enabled'='true') THEN 'unavailable'
    WHEN h.released_at IS NULL AND h.until_at>statement_timestamp() THEN 'held' ELSE 'clear' END
   FROM plume.ai_gateway_credentials c WHERE h.workspace_id=$1 AND h.id=$2
   AND c.id=h.credential_id AND c.workspace_id=h.workspace_id
   AND h.started_at>statement_timestamp()-interval '90 days'
   AND NOT EXISTS(SELECT FROM plume.ai_defense_holds n WHERE n.workspace_id=h.workspace_id AND n.credential_id=h.credential_id AND n.id>h.id)
   RETURNING h.review_result`, ws, id).Scan(&result)
		if err != nil {
			return err
		}
		return identityAudit(ctx, tx, ws, actor, "defense.reviewed", "defense", map[string]any{"holdId": id, "result": result})
	})
	return result, storeError(e)
}
