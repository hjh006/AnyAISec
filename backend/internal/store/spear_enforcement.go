package store

import (
	"context"

	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
	"github.com/jackc/pgx/v5"
)

// One server-side predicate for exchange, authorization, task changes and
// output rechecks. No token, clock or binding supplied by a caller is trusted.
const spearActiveBinding = ` FROM plume.spear_guards s
 JOIN plume.ai_gateway_workload_bindings b ON b.workspace_id=s.workspace_id AND b.id=s.binding_id
  AND b.revision=s.binding_revision AND b.application_id=s.application_id AND b.enabled AND b.spear_scope='dedicated'
 LEFT JOIN plume.ai_defense_holds h ON h.workspace_id=s.workspace_id AND h.id=s.hold_id
 WHERE s.workspace_id=$1 AND s.scope_type='dedicated' AND s.automatic AND s.executed_at IS NOT NULL
 AND s.level>0 AND s.ended_at IS NULL AND s.recovery_until>statement_timestamp()
 AND (h.released_at IS NULL OR h.released_at>=h.until_at) `

type spearAccess struct {
	id, binding, revision int64
	level                 int
	key                   string
}

func spearForCredential(ctx context.Context, tx pgx.Tx, ws, credential int64) (a spearAccess, err error) {
	// The opaque key is confined to the authenticated gateway resolve protocol.
	// It is unique to a binding revision and grants no admission authority.
	err = tx.QueryRow(ctx, `SELECT coalesce(c.workload_binding_id,0),coalesce(c.workload_binding_revision,0),
 coalesce(p.id,0),coalesce(p.effective,0),
 CASE WHEN b.spear_scope='dedicated' THEN encode(sha256(convert_to(b.spear_nonce::text||'/'||b.revision::text,'UTF8')),'hex') ELSE '' END
 FROM plume.ai_gateway_credentials c
 LEFT JOIN plume.ai_gateway_workload_bindings b ON b.workspace_id=c.workspace_id AND b.id=c.workload_binding_id
 AND b.revision=c.workload_binding_revision AND b.application_id=c.application_id AND b.enabled
 LEFT JOIN LATERAL (SELECT s.id,CASE WHEN s.response_until<=statement_timestamp() THEN 1
   WHEN s.level=2 AND s.credential_id<>c.id THEN 1 ELSE s.level END AS effective
 `+spearActiveBinding+` AND s.binding_id=c.workload_binding_id AND s.binding_revision=c.workload_binding_revision
 AND s.application_id=c.application_id ORDER BY effective DESC,s.id DESC LIMIT 1) p ON true
 WHERE c.workspace_id=$1 AND c.id=$2`, ws, credential).Scan(&a.binding, &a.revision, &a.id, &a.level, &a.key)
	return
}

func spearExchangeAllowed(ctx context.Context, tx pgx.Tx, ws, binding, revision int64) error {
	var blocked bool
	if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1`+spearActiveBinding+`
 AND s.binding_id=$2 AND s.binding_revision=$3 AND s.level>=3 AND s.response_until>statement_timestamp())`, ws, binding, revision).Scan(&blocked); e != nil {
		return e
	}
	if blocked {
		return ErrForbidden
	}
	return nil
}

// Record the first actual enforcement separately from a decision. This is
// used only by admission transactions that commit the refusal witness.
func (a spearAccess) witness(ctx context.Context, tx pgx.Tx, ws int64) error {
	if a.id == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `UPDATE plume.spear_guards SET restricted_at=clock_timestamp()
 WHERE workspace_id=$1 AND id=$2 AND restricted_at IS NULL AND ended_at IS NULL AND recovery_until>clock_timestamp()`, ws, a.id)
	return err
}

func spearLeaseAllowed(ctx context.Context, tx pgx.Tx, ws, credential int64) error {
	a, e := spearForCredential(ctx, tx, ws, credential)
	if e != nil {
		return e
	}
	if a.level > 0 {
		return ErrForbidden
	}
	return checkDefenseHold(ctx, tx, ws, credential)
}

func spearTaskAllowed(ctx context.Context, tx pgx.Tx, ws, credential int64, in gatewaygovernance.TaskCheckInput) error {
	a, e := spearForCredential(ctx, tx, ws, credential)
	if e != nil {
		return e
	}
	if a.level >= 2 || a.level > 0 && (in.TaskID != "" || in.Kind == "rag" || len(in.DocumentRefs) > 0 || len(in.DocumentIDs) > 0 || len(in.Categories) > 0) {
		return ErrForbidden
	}
	// A taskless tool can reach local policy evaluation for a signed denial,
	// never dispatch. AuthorizeGateway denies every restricted tool request.
	return nil
}

func (a spearAccess) permits(in GatewayAuthorizeInput) bool {
	return a.level == 0 || a.level == 1 && in.Kind == "model" && in.TaskID == "" && len(in.SourceDigests) == 0 &&
		len(in.MediaDigests) == 0 && in.ProjectionBytes == 0 && in.MediaBytes == 0 && in.InputBytes > 0 &&
		in.InputBytes+in.MaxOutputTokens <= 1024 && in.Attempt == 0
}

// Called under the application's account row lock, after idempotency and
// before the reservation. A new token never gets a new limit window.
func (a spearAccess) capacity(ctx context.Context, tx pgx.Tx, ws int64) error {
	var within bool
	err := tx.QueryRow(ctx, `SELECT count(*) FILTER(WHERE r.created_at>statement_timestamp()-interval '30 seconds')<2
 AND count(*) FILTER(WHERE r.state<>'settled')=0
 FROM plume.ai_gateway_reservations r JOIN plume.ai_gateway_credentials c ON c.workspace_id=r.workspace_id AND c.id=r.credential_id
 WHERE r.workspace_id=$1 AND c.workload_binding_id=$2 AND c.workload_binding_revision=$3
 AND (r.created_at>statement_timestamp()-interval '30 seconds' OR r.state<>'settled')`, ws, a.binding, a.revision).Scan(&within)
	if err != nil {
		return err
	}
	if !within {
		return ErrGatewayRate
	}
	return nil
}
