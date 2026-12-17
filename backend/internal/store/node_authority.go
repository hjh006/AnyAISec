package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

type nodeAuthorityKey struct{}
type nodeAuthority struct {
	ws, id               int64
	digest, purpose, ref string
}

// Legacy authentication is performed by the environment credential verifier.
// New credentials are scoped by BOTH a workspace join and the row policy.
func (s *Store) AuthenticateNode(ctx context.Context, slug, digest, purpose, ref string, legacy bool) (context.Context, error) {
	if !gatewayText(slug, 128) || purpose != "gateway" && purpose != "audit" ||
		!legacy && (!digestPattern.MatchString(digest) || purpose == "gateway" && !digestPattern.MatchString(ref) || purpose == "audit" && ref != "") {
		return ctx, ErrForbidden
	}
	principal := nodeAuthority{digest: digest, purpose: purpose, ref: ref}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var enabled bool
		if e := tx.QueryRow(ctx, `SELECT id,legacy_gateway_allowed FROM plume.workspaces WHERE slug=$1`, slug).Scan(&principal.ws, &enabled); e != nil {
			return e
		}
		if legacy {
			if !enabled {
				return ErrForbidden
			}
			return nil
		}
		if e := scopeNodeSecrets(ctx, tx, principal.ws); e != nil {
			return e
		}
		var update bool
		var version int64
		e := tx.QueryRow(ctx, `SELECT n.id,k.revision,
   (n.last_used_at IS NULL OR n.last_used_at<=now()-interval '1 minute' OR
   (n.current_used_at IS NULL AND k.revision=n.revision) OR (n.purpose='gateway' AND n.heartbeat_ref IS NULL))
   FROM plume.node_secrets k JOIN plume.node_registrations n ON n.workspace_id=k.workspace_id AND n.id=k.node_id
   WHERE k.workspace_id=$1 AND k.token_digest=$2 AND k.valid_until>clock_timestamp() AND n.purpose=$3
    AND n.revoked_at IS NULL AND n.expires_at>clock_timestamp() AND (n.heartbeat_ref IS NULL OR n.heartbeat_ref=$4)`,
			principal.ws, digest, purpose, ref).Scan(&principal.id, &version, &update)
		if e != nil || !update {
			return e
		}
		tag, e := tx.Exec(ctx, `UPDATE plume.node_registrations n SET last_used_at=clock_timestamp(),
   current_used_at=CASE WHEN revision=$4 THEN clock_timestamp() ELSE current_used_at END,
   heartbeat_ref=coalesce(heartbeat_ref,nullif($3,''))
   WHERE workspace_id=$1 AND id=$2 AND revoked_at IS NULL AND expires_at>clock_timestamp()
    AND (heartbeat_ref IS NULL OR heartbeat_ref=$3) AND EXISTS(SELECT FROM plume.node_secrets k
    WHERE k.workspace_id=n.workspace_id AND k.node_id=n.id AND k.revision=$4 AND k.valid_until>clock_timestamp())`,
			principal.ws, principal.id, ref, version)
		if e != nil {
			return storeError(e)
		}
		if tag.RowsAffected() != 1 {
			return ErrForbidden
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) || errors.Is(err, ErrConflict) {
		return ctx, ErrForbidden
	}
	if err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, nodeAuthorityKey{}, principal), nil
}

// Revalidate inside the business transaction. Rotation or revocation while the
// HTTP body is being received cannot authorize a subsequent side effect.
func checkNodeAuthority(ctx context.Context, tx pgx.Tx, ws int64, purpose string) error {
	p, ok := ctx.Value(nodeAuthorityKey{}).(nodeAuthority)
	if !ok {
		return nil
	} // trusted in-process callers do not use the machine HTTP interface
	if p.ws != ws || p.purpose != purpose {
		return ErrForbidden
	}
	var valid bool
	var e error
	lock := " FOR SHARE"
	// Audit exports run on a read-only, repeatable snapshot. Recheck
	// authorization on that snapshot without holding locks while it is read.
	if purpose == "audit" {
		lock = ""
	}
	if p.id == 0 {
		e = tx.QueryRow(ctx, `SELECT legacy_gateway_allowed FROM plume.workspaces WHERE id=$1`+lock, ws).Scan(&valid)
	} else {
		if e = scopeNodeSecrets(ctx, tx, ws); e != nil {
			return e
		}
		e = tx.QueryRow(ctx, `SELECT true FROM plume.node_registrations n JOIN plume.node_secrets k ON k.workspace_id=n.workspace_id AND k.node_id=n.id
    WHERE n.workspace_id=$1 AND n.id=$2 AND k.token_digest=$3 AND n.purpose=$4 AND n.revoked_at IS NULL
    AND n.expires_at>clock_timestamp() AND k.valid_until>clock_timestamp() AND coalesce(n.heartbeat_ref,'')=$5`+lock,
			ws, p.id, p.digest, p.purpose, p.ref).Scan(&valid)
	}
	if errors.Is(e, pgx.ErrNoRows) || e == nil && !valid {
		return ErrForbidden
	}
	return e
}
