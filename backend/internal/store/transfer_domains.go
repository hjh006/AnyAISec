package store

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type TransferDomain struct {
	ID        int64      `json:"id"`
	KeyRef    string     `json:"keyRef"`
	Sources   []int64    `json:"sources"`
	ActorID   int64      `json:"actorId"`
	CreatedAt time.Time  `json:"createdAt"`
	ExpiresAt time.Time  `json:"expiresAt"`
	RevokedAt *time.Time `json:"revokedAt,omitempty"`
	RevokedBy int64      `json:"revokedBy,omitempty"`
	Current   bool       `json:"current"`
}
type TransferDomainCommand struct {
	Action  string  `json:"action"`
	ID      int64   `json:"id,omitempty"`
	KeyRef  string  `json:"keyRef"`
	Sources []int64 `json:"sources,omitempty"`
	Days    int     `json:"days,omitempty"`
}

const activeTransferOwner = `EXISTS(SELECT 1 FROM plume.memberships m WHERE m.workspace_id=d.workspace_id AND m.user_id=d.actor_id AND m.role='owner')`
const activeTransferSource = `s.revoked_at IS NULL AND s.kind='security_events' AND EXISTS(SELECT 1 FROM plume.memberships m WHERE m.workspace_id=s.workspace_id AND m.user_id=s.actor_id AND m.role='owner')`

func (s *Store) ChangeTransferDomain(ctx context.Context, ws, actor int64, in TransferDomainCommand) (int64, error) {
	// A raw 32-byte privacy key must never be accepted as a public identifier.
	var tagged bool
	in.KeyRef, tagged = strings.CutPrefix(in.KeyRef, "td1_")
	if !tagged || !securityHex(in.KeyRef, 64) {
		return 0, ErrInvalid
	}
	switch in.Action {
	case "register":
		if in.ID != 0 || in.Days < 1 || in.Days > 90 || len(in.Sources) == 0 || len(in.Sources) > 32 {
			return 0, ErrInvalid
		}
		in.Sources = slices.Clone(in.Sources)
		slices.Sort(in.Sources)
		if in.Sources[0] < 1 || len(slices.Compact(slices.Clone(in.Sources))) != len(in.Sources) {
			return 0, ErrInvalid
		}
	case "revoke":
		if in.ID < 1 || len(in.Sources) != 0 || in.Days != 0 {
			return 0, ErrInvalid
		}
	default:
		return 0, ErrInvalid
	}
	id := in.ID
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := runtimeOwner(ctx, tx, ws, actor); e != nil {
			return e
		}
		if in.Action == "register" {
			if _, e := tx.Exec(ctx, "SELECT id FROM plume.workspaces WHERE id=$1 FOR UPDATE", ws); e != nil {
				return e
			}
			var active, approved int
			if e := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM plume.transfer_domains WHERE workspace_id=$1 AND revoked_at IS NULL AND expires_at>now()),count(*)
     FROM plume.operations_sources s WHERE s.workspace_id=$1 AND s.id=ANY($2) AND `+activeTransferSource, ws, in.Sources).Scan(&active, &approved); e != nil {
				return e
			}
			if approved != len(in.Sources) {
				return ErrInvalid
			}
			if active >= 64 {
				return ErrRuntimeLimit
			}
			e := tx.QueryRow(ctx, `INSERT INTO plume.transfer_domains(workspace_id,key_ref,source_ids,actor_id,expires_at)
   VALUES($1,$2,$3,$4,now()+$5::int*interval '24 hours') ON CONFLICT(workspace_id,key_ref) DO NOTHING RETURNING id`, ws, in.KeyRef, in.Sources, actor, in.Days).Scan(&id)
			if e == pgx.ErrNoRows {
				return ErrConflict
			}
			if e != nil {
				return e
			}
		} else {
			tag, e := tx.Exec(ctx, `UPDATE plume.transfer_domains SET revoked_at=clock_timestamp(),revoked_by=$4 WHERE workspace_id=$1 AND id=$2 AND key_ref=$3 AND revoked_at IS NULL`, ws, id, in.KeyRef, actor)
			if e != nil {
				return e
			}
			if tag.RowsAffected() != 1 {
				return ErrConflict
			}
		}
		return identityAudit(ctx, tx, ws, actor, "data.transfer_domain_"+in.Action, strconv.FormatInt(id, 10), map[string]any{"id": id, "sourceCount": len(in.Sources)})
	})
	if err != nil {
		return 0, storeError(err)
	}
	return id, nil
}
func readTransferDomains(ctx context.Context, tx pgx.Tx, ws int64) ([]TransferDomain, error) {
	rows, e := tx.Query(ctx, `SELECT d.id,'td1_'||d.key_ref,d.source_ids,d.actor_id,d.created_at,d.expires_at,d.revoked_at,coalesce(d.revoked_by,0),
 d.expires_at>now() AND d.revoked_at IS NULL AND `+activeTransferOwner+` FROM plume.transfer_domains d JOIN plume.workspaces w ON w.id=d.workspace_id
 WHERE d.workspace_id=$1 AND coalesce(d.revoked_at,d.expires_at)>now()-w.result_retention_days*interval '24 hours'
 ORDER BY (d.expires_at>now() AND d.revoked_at IS NULL) DESC,d.id DESC LIMIT 100`, ws)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[TransferDomain])
}
