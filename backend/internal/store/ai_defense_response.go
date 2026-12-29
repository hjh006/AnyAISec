package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

func gatewayDenialBinding(ctx context.Context, tx pgx.Tx, ws int64, slug, proof string, r aisecurity.Result) (b defenseBinding, err error) {
	if proof == "" {
		return
	}
	id, rev, ok := aisecurity.GatewayDenialIdentity(proof)
	if !ok {
		return b, ErrInvalid
	}
	var hash, catalog string
	var dedicated bool
	e := tx.QueryRow(ctx, `SELECT c.token_hash,g.configuration->>'catalogDigest',EXISTS(SELECT FROM plume.ai_gateway_workload_bindings b WHERE b.workspace_id=c.workspace_id AND b.id=c.workload_binding_id AND b.revision=c.workload_binding_revision AND b.spear_scope='dedicated')
 FROM plume.ai_gateway_credentials c JOIN plume.ai_gateway_settings g ON g.workspace_id=c.workspace_id
 WHERE c.workspace_id=$1 AND c.id=$2 AND c.enabled AND c.revoked_at IS NULL AND (c.expires_at IS NULL OR c.expires_at>clock_timestamp())
 AND g.revision=$3 AND g.configuration->'enabled'='true'::jsonb`, ws, id, rev).Scan(&hash, &catalog, &dedicated)
	// A stale proof cannot address a credential. Retain only an unbound denial.
	if errors.Is(e, pgx.ErrNoRows) {
		return b, nil
	}
	if e != nil {
		return b, e
	}
	ref, valid := aisecurity.VerifyGatewayDenial(hash, slug, catalog, proof, r)
	if !valid {
		return b, ErrForbidden
	}
	b = defenseBinding{CredentialID: id, GatewayRevision: rev}
	// Only the binding-scoped format can contribute to cross-token decisions.
	if dedicated != (len(ref) == 65) {
		return b, nil
	}
	if dedicated {
		ref = ref[1:]
	}
	// An authenticated session or a legacy node key is insufficient. Bind the
	// verified denial to the current node registration, never a client field.
	if signal := gatewaySignal(r); ref != "" && (signal == "injection" || signal == "tool_abuse") {
		if p, ok := ctx.Value(nodeAuthorityKey{}).(nodeAuthority); ok && p.id > 0 && p.ws == ws && p.purpose == "gateway" {
			e = tx.QueryRow(ctx, `SELECT n.id,n.revision FROM plume.node_registrations n
    JOIN plume.node_secrets k ON k.workspace_id=n.workspace_id AND k.node_id=n.id AND k.revision=n.revision
    WHERE n.workspace_id=$1 AND n.id=$2 AND n.purpose='gateway' AND n.heartbeat_ref=$3 AND k.token_digest=$4
      AND n.revoked_at IS NULL AND least(n.expires_at,k.valid_until)>clock_timestamp()`, ws, p.id, p.ref, p.digest).Scan(&b.SpearNodeID, &b.SpearNodeRevision)
			if e != nil && !errors.Is(e, pgx.ErrNoRows) {
				return defenseBinding{}, e
			}
			if e == nil {
				b.SpearRequestRef, b.SpearDedicated = ref, dedicated
			}
		}
	}
	return b, nil
}

func defenseAction(ctx context.Context, tx pgx.Tx, ws, caseID, credential, actor, revision int64, action string, until *time.Time) error {
	_, e := tx.Exec(ctx, `INSERT INTO plume.ai_defense_actions(workspace_id,case_id,credential_id,actor_id,policy_revision,action,until_at)
 VALUES($1,NULLIF($2::bigint,0),$3,$4,$5,$6,$7)`, ws, caseID, credential, actor, revision, action, until)
	return e
}

func startDefenseHold(ctx context.Context, tx pgx.Tx, ws, caseID, credential, actor, revision, trigger int64, minutes int) error {
	var until time.Time
	e := tx.QueryRow(ctx, `INSERT INTO plume.ai_defense_holds(workspace_id,case_id,credential_id,actor_id,policy_revision,trigger_ref,until_at)
 SELECT $1,$2,c.id,$4,$5,NULLIF($7::bigint,0),clock_timestamp()+make_interval(mins=>$6)
 FROM plume.ai_gateway_credentials c WHERE c.workspace_id=$1 AND c.id=$3 AND c.enabled AND c.revoked_at IS NULL
 AND (c.expires_at IS NULL OR c.expires_at>clock_timestamp())
 AND NOT EXISTS(SELECT FROM plume.ai_defense_holds h WHERE h.workspace_id=$1 AND h.credential_id=$3 AND h.released_at IS NULL AND h.until_at>clock_timestamp())
 RETURNING until_at`, ws, caseID, credential, actor, revision, minutes, trigger).Scan(&until)
	if errors.Is(e, pgx.ErrNoRows) {
		return ErrConflict
	}
	if e != nil {
		return e
	}
	action := "manual_hold"
	if actor == 0 {
		action = "automatic_hold"
	}
	return defenseAction(ctx, tx, ws, caseID, credential, actor, revision, action, &until)
}

func defenseDecision(ctx context.Context, tx pgx.Tx, ws int64, b defenseBinding, h defenseHit) error {
	// Serialize threshold and hourly budget across nodes. No third-party channel
	// can enter this branch. Historical uploads are visible but cannot arm a hold.
	if e := defenseLock(ctx, tx, ws); e != nil {
		return e
	}
	policy, e := readDefensePolicy(ctx, tx, ws)
	if e != nil {
		return e
	}
	p := policy.Settings
	if policy.Current && p.Mode != "monitor" && p.Isolate && policy.GatewayRevision == b.GatewayRevision && slices.Contains(p.Credentials, b.CredentialID) {
		var fresh bool
		e = tx.QueryRow(ctx, `SELECT $1::timestamptz BETWEEN clock_timestamp()-interval '2 minutes' AND clock_timestamp()+interval '15 seconds'
   AND $1>=$2 AND NOT EXISTS(SELECT FROM plume.ai_defense_holds WHERE workspace_id=$3 AND credential_id=$4
    AND COALESCE(released_at,until_at)+interval '5 minutes'>=LEAST(clock_timestamp(),$1))`, h.ObservedAt, policy.UpdatedAt, ws, b.CredentialID).Scan(&fresh)
		if e != nil {
			return e
		}
		if fresh {
			b.PolicyRevision = policy.Revision
		}
	}
	// Under defenseLock, bind only the first receipt for a logical request.
	// Preserve later denials for investigation without giving retries another vote.
	if b.SpearRequestRef != "" {
		var seen bool
		// A cross-token retry must not open a watch with a first reference
		// that the decision's distinct-request check will later discard.
		e = tx.QueryRow(ctx, `SELECT EXISTS(
			SELECT FROM plume.ai_gateway_credentials current_key
			JOIN plume.ai_gateway_credentials sibling ON sibling.workspace_id=current_key.workspace_id
			  AND (sibling.id=current_key.id OR ($4 AND sibling.application_id=current_key.application_id
			    AND sibling.workload_binding_id=current_key.workload_binding_id
			    AND sibling.workload_binding_revision=current_key.workload_binding_revision))
			JOIN plume.ai_defense_evidence e ON e.workspace_id=sibling.workspace_id AND e.credential_id=sibling.id
			WHERE current_key.workspace_id=$1 AND current_key.id=$2 AND e.spear_request_ref=$3)`,
			ws, b.CredentialID, b.SpearRequestRef, b.SpearDedicated).Scan(&seen)
		if e != nil {
			return e
		}
		if seen {
			b.SpearRequestRef, b.SpearNodeID, b.SpearNodeRevision = "", 0, 0
		}
	}
	id, e := defenseHits(ctx, tx, ws, "gateway", 0, b, []defenseHit{h})
	if e == nil && b.SpearNodeID > 0 {
		e = observeSpear(ctx, tx, ws, id, b, h.Ref)
	}
	if e != nil || b.PolicyRevision == 0 {
		return e
	}
	var enough, limited, recent bool
	e = tx.QueryRow(ctx, `SELECT
  (SELECT count(*) FROM (SELECT 1 FROM plume.ai_defense_evidence e
    WHERE workspace_id=$1 AND credential_id=$2 AND gateway_revision=$3 AND policy_revision=$4 AND outcome='blocked' AND origin='gateway'
    AND observed_at>clock_timestamp()-make_interval(mins=>$5)
    AND NOT EXISTS(SELECT FROM plume.ai_defense_holds h WHERE h.workspace_id=$1 AND h.credential_id=$2 AND h.started_at>=e.observed_at)
    LIMIT $6) hits)>=$6,
  (SELECT count(*) FROM plume.ai_defense_holds WHERE workspace_id=$1 AND actor_id=0 AND started_at>clock_timestamp()-interval '1 hour')>=$7,
  EXISTS(SELECT FROM plume.ai_defense_actions WHERE workspace_id=$1 AND credential_id=$2 AND policy_revision=$4
   AND action IN ('would_hold','hourly_limit') AND occurred_at>clock_timestamp()-make_interval(mins=>$5))`, ws, b.CredentialID, b.GatewayRevision, b.PolicyRevision, p.WindowMinutes, p.Threshold, p.HourlyLimit).Scan(&enough, &limited, &recent)
	if e != nil || !enough {
		return e
	}
	if p.Mode == "simulate" || limited {
		if recent {
			return nil
		}
		action := "would_hold"
		if p.Mode != "simulate" {
			action = "hourly_limit"
		}
		return defenseAction(ctx, tx, ws, id, b.CredentialID, 0, b.PolicyRevision, action, nil)
	}
	if p.Mode != "protect" {
		return nil
	}
	e = startDefenseHold(ctx, tx, ws, id, b.CredentialID, 0, b.PolicyRevision, h.Ref, p.HoldMinutes)
	// Revocation or expiry can race the receipt. Preserve the original result
	// and settlement when the credential is already unusable.
	if errors.Is(e, ErrConflict) {
		return defenseAction(ctx, tx, ws, id, b.CredentialID, 0, b.PolicyRevision, "inactive", nil)
	}
	return e
}

// Read at every new admission, task authorization and identity recheck. The
// deadline does not depend on a cleanup process. The underlying credential
// must still pass all pre-existing access checks after release.
func checkDefenseHold(ctx context.Context, tx pgx.Tx, ws, credential int64) error {
	var held bool
	if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM plume.ai_defense_holds WHERE workspace_id=$1 AND credential_id=$2
 AND released_at IS NULL AND until_at>clock_timestamp())`, ws, credential).Scan(&held); e != nil {
		return e
	}
	if held {
		return ErrForbidden
	}
	return nil
}
func defenseRepairRevision(ctx context.Context, tx pgx.Tx, ws, credential, revision int64) (int64, error) {
	p, e := readDefensePolicy(ctx, tx, ws)
	if e != nil {
		return 0, e
	}
	if p.Settings.Mode != "protect" || !p.Settings.RepairText || !slices.Contains(p.Settings.Credentials, credential) {
		return 0, nil
	}
	// Never send clear text after a previously selected scope drifts.
	if !p.Current || p.GatewayRevision != revision {
		return 0, ErrForbidden
	}
	return p.Revision, nil
}

type DefenseCommand struct {
	Revision     int64  `json:"revision"`
	Action       string `json:"action"`
	CredentialID int64  `json:"credentialId,omitempty"`
	HoldID       int64  `json:"holdId,omitempty"`
	Minutes      int    `json:"minutes,omitempty"`
}

func (s *Store) ActOnDefenseCase(ctx context.Context, ws, actor, id int64, in DefenseCommand) error {
	control := in.Action == "hold" || in.Action == "release"
	if id <= 0 || in.Revision <= 0 || control != (in.CredentialID > 0) || in.CredentialID < 0 || in.HoldID < 0 ||
		in.Action == "hold" && (in.Minutes < 1 || in.Minutes > 120) || in.Action != "hold" && in.Minutes != 0 ||
		(in.Action == "release") != (in.HoldID > 0) || !slices.Contains([]string{"acknowledge", "mitigated", "benign", "hold", "release"}, in.Action) {
		return ErrInvalid
	}
	return storeError(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := gatewayRole(ctx, tx, ws, actor, control); e != nil {
			return e
		}
		if e := defenseLock(ctx, tx, ws); e != nil {
			return e
		}
		var credential, revision int64
		var state, origin string
		e := tx.QueryRow(ctx, `SELECT credential_id,revision,state,origin FROM plume.ai_defense_cases WHERE workspace_id=$1 AND id=$2 FOR UPDATE`, ws, id).Scan(&credential, &revision, &state, &origin)
		if e != nil {
			return e
		}
		if origin == "verification" || origin == "operations" {
			return ErrForbidden
		}
		if !control {
			var linked bool
			if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM plume.security_work_items t JOIN plume.workspaces w ON w.id=t.workspace_id WHERE t.workspace_id=$1 AND t.case_id=$2 AND t.state<>'closed' AND t.opened_at>now()-w.result_retention_days*interval '24 hours')`, ws, id).Scan(&linked); e != nil {
				return e
			}
			if linked {
				return ErrConflict
			}
		}
		if control && (origin != "gateway" || credential <= 0 || credential != in.CredentialID) {
			return ErrForbidden
		}
		if in.Revision != revision || state == "resolved" {
			return ErrConflict
		}
		next := state
		switch in.Action {
		case "acknowledge":
			if state != "open" {
				return ErrConflict
			}
			next = "acknowledged"
		case "mitigated", "benign":
			if origin == "observer_health" {
				return ErrConflict
			}
			if e = checkDefenseHold(ctx, tx, ws, credential); errors.Is(e, ErrForbidden) {
				return ErrConflict
			} else if e != nil {
				return e
			}
			next = "resolved"
		case "hold":
			if e = startDefenseHold(ctx, tx, ws, id, credential, actor, 0, 0, in.Minutes); e != nil {
				return e
			}
			next = "acknowledged"
		case "release":
			tag, e := tx.Exec(ctx, `UPDATE plume.ai_defense_holds SET released_at=clock_timestamp() WHERE workspace_id=$1 AND case_id=$2 AND id=$3
   AND credential_id=$4 AND released_at IS NULL AND until_at>clock_timestamp()`, ws, id, in.HoldID, credential)
			if e != nil {
				return e
			}
			if tag.RowsAffected() != 1 {
				return ErrConflict
			}
		}
		if _, e = tx.Exec(ctx, `UPDATE plume.ai_defense_cases SET state=$2,revision=revision+1,changed_at=clock_timestamp() WHERE id=$1`, id, next); e != nil {
			return e
		}
		if in.Action != "hold" {
			if e = defenseAction(ctx, tx, ws, id, credential, actor, 0, in.Action, nil); e != nil {
				return e
			}
		}
		return identityAudit(ctx, tx, ws, actor, "defense.case_changed", "defense", map[string]any{"caseId": id, "command": in})
	}))
}
