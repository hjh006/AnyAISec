package store

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

type RegisteredNode struct {
	ID            int64      `json:"id"`
	Name          string     `json:"name"`
	Purpose       string     `json:"purpose"`
	Revision      int64      `json:"revision"`
	CreatedAt     time.Time  `json:"createdAt"`
	ExpiresAt     time.Time  `json:"expiresAt"`
	RotatedAt     *time.Time `json:"rotatedAt,omitempty"`
	RevokedAt     *time.Time `json:"revokedAt,omitempty"`
	LastUsedAt    *time.Time `json:"lastUsedAt,omitempty"`
	CurrentUsedAt *time.Time `json:"currentUsedAt,omitempty"`
	GraceUntil    *time.Time `json:"graceUntil,omitempty"`
	HeartbeatAt   *time.Time `json:"heartbeatAt,omitempty"`
	Status        string     `json:"status"`
	Version       string     `json:"version,omitempty"`
	Failures      int        `json:"failures,omitempty"`
	ExpiresSoon   bool       `json:"expiresSoon,omitempty"`
}

type NodeDirectory struct {
	Items            []RegisteredNode `json:"items"`
	LegacyAllowed    bool             `json:"legacyAllowed"`
	LegacyConfigured bool             `json:"legacyConfigured"`
	Revision         int64            `json:"revision"`
	NextCursor       int64            `json:"nextCursor,omitempty"`
}

func scopeNodeSecrets(ctx context.Context, tx pgx.Tx, ws int64) error {
	_, e := tx.Exec(ctx, `SELECT set_config('plume.node_workspace',$1,true)`, strconv.FormatInt(ws, 10))
	return e
}

func nodeOwner(ctx context.Context, tx pgx.Tx, ws, actor int64, write bool) error {
	role, e := checkRole(ctx, tx, ws, actor, write)
	if e != nil {
		return e
	}
	if role != "owner" {
		return ErrForbidden
	}
	return scopeNodeSecrets(ctx, tx, ws)
}

func (s *Store) NodeDirectory(ctx context.Context, ws, actor, before int64, query, state string) (out NodeDirectory, err error) {
	query = strings.TrimSpace(query)
	if before < 0 || query != "" && !gatewayText(query, 64) || !slices.Contains([]string{"", "valid", "pending", "attention", "expiring", "revoked"}, state) {
		return out, ErrInvalid
	}
	out.Items = []RegisteredNode{}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if e := nodeOwner(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		if e := tx.QueryRow(ctx, `SELECT legacy_gateway_allowed,gateway_access_revision FROM plume.workspaces WHERE id=$1`, ws).Scan(&out.LegacyAllowed, &out.Revision); e != nil {
			return storeError(e)
		}
		rows, e := tx.Query(ctx, `WITH inventory AS (SELECT n.id,n.name,n.purpose,n.revision,n.created_at,n.expires_at,n.rotated_at,n.revoked_at,
   n.last_used_at,n.current_used_at,k.valid_until,h.last_seen_at,
   CASE WHEN n.revoked_at IS NOT NULL THEN 'revoked' WHEN n.expires_at<=now() THEN 'expired'
     WHEN n.purpose='audit' THEN CASE WHEN n.last_used_at IS NULL THEN 'pending' ELSE 'active' END
     WHEN h.last_seen_at IS NULL THEN 'pending' WHEN h.last_seen_at<now()-interval '90 seconds' THEN 'stale'
     ELSE h.status END AS state, coalesce(h.version,''),coalesce(h.failures,0),
   (n.revoked_at IS NULL AND n.expires_at>now() AND n.expires_at<=now()+interval '7 days') AS expiring
   FROM plume.node_registrations n LEFT JOIN plume.node_secrets k ON k.workspace_id=n.workspace_id
    AND k.node_id=n.id AND k.revision=n.revision-1 AND k.valid_until>now()
   LEFT JOIN plume.ai_gateway_nodes h ON h.workspace_id=n.workspace_id AND h.id=n.heartbeat_ref AND h.last_seen_at>=n.created_at
   WHERE n.workspace_id=$1 AND ($2::bigint=0 OR n.id<$2) AND ($3='' OR strpos(lower(n.name),lower($3))>0))
  SELECT * FROM inventory WHERE CASE $4::text
    WHEN 'valid' THEN state NOT IN ('revoked','expired')
    WHEN 'expiring' THEN expiring
    WHEN 'attention' THEN state IN ('expired','open','stale','degraded')
    WHEN 'pending' THEN state='pending'
    WHEN 'revoked' THEN state='revoked'
    ELSE true END
  ORDER BY id DESC LIMIT 51`, ws, before, query, state)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			if len(out.Items) == 50 {
				out.NextCursor = out.Items[49].ID
				break
			}
			var v RegisteredNode
			if e = rows.Scan(&v.ID, &v.Name, &v.Purpose, &v.Revision, &v.CreatedAt, &v.ExpiresAt, &v.RotatedAt, &v.RevokedAt, &v.LastUsedAt,
				&v.CurrentUsedAt, &v.GraceUntil, &v.HeartbeatAt, &v.Status, &v.Version, &v.Failures, &v.ExpiresSoon); e != nil {
				return e
			}
			out.Items = append(out.Items, v)
		}
		return rows.Err()
	})
	return
}

func (s *Store) GatewayControlConfigured(ctx context.Context, ws int64, legacy bool) (bool, error) {
	var ready bool
	e := s.pool.QueryRow(ctx, `SELECT ($2 AND legacy_gateway_allowed) OR EXISTS(
 SELECT FROM plume.node_registrations WHERE workspace_id=$1 AND purpose='gateway' AND revoked_at IS NULL AND expires_at>now())
 FROM plume.workspaces WHERE id=$1`, ws, legacy).Scan(&ready)
	return ready, storeError(e)
}

func (s *Store) SetLegacyGatewayAccess(ctx context.Context, ws, actor, revision int64, allow bool) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := nodeOwner(ctx, tx, ws, actor, true); e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, `UPDATE plume.workspaces SET legacy_gateway_allowed=$3,gateway_access_revision=gateway_access_revision+1
    WHERE id=$1 AND gateway_access_revision=$2`, ws, revision, allow)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		return identityAudit(ctx, tx, ws, actor, "gateway.legacy_access_changed", "workspace", map[string]any{"revision": revision + 1, "enabled": allow})
	})
}

type NodeIssue struct {
	ID         int64      `json:"id"`
	Revision   int64      `json:"revision"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	GraceUntil *time.Time `json:"graceUntil,omitempty"`
}

func (s *Store) IssueNodeKey(ctx context.Context, ws, actor, id, revision int64, name, purpose, digest string, days, graceMinutes int) (out NodeIssue, err error) {
	name = strings.TrimSpace(name)
	if id < 0 || !digestPattern.MatchString(digest) || days < 1 || days > 365 || graceMinutes < 0 || graceMinutes > 15 ||
		(id == 0 && (revision != 0 || graceMinutes != 0 || !gatewayText(name, 64) || purpose != "gateway" && purpose != "audit")) ||
		(id > 0 && (revision < 1 || name != "" || purpose != "")) {
		return out, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := nodeOwner(ctx, tx, ws, actor, true); e != nil {
			return e
		}
		var tenant int64
		var limit int
		var paused bool
		if e := tx.QueryRow(ctx, `SELECT t.id,t.node_limit,(t.paused OR t.suspended) FROM plume.tenants t JOIN plume.workspaces w ON w.tenant_id=t.id
   WHERE w.id=$1 FOR UPDATE OF t`, ws).Scan(&tenant, &limit, &paused); e != nil {
			return storeError(e)
		}
		active := false
		if id > 0 {
			var version int64
			e := tx.QueryRow(ctx, `SELECT revision,purpose,expires_at>clock_timestamp() FROM plume.node_registrations
    WHERE workspace_id=$1 AND id=$2 AND revoked_at IS NULL FOR UPDATE`, ws, id).Scan(&version, &purpose, &active)
			if e != nil {
				return storeError(e)
			}
			if revision != version {
				return ErrConflict
			}
		}
		if !active {
			if paused {
				return ErrTenantPaused
			}
			var used int
			if e := tx.QueryRow(ctx, `SELECT count(*) FROM plume.node_registrations n JOIN plume.workspaces w ON w.id=n.workspace_id
    WHERE w.tenant_id=$1 AND n.revoked_at IS NULL AND n.expires_at>clock_timestamp()`, tenant).Scan(&used); e != nil {
				return e
			}
			if used >= limit {
				return ErrTenantCapacity
			}
		}
		action := "gateway.node_registered"
		if id == 0 {
			e := tx.QueryRow(ctx, `INSERT INTO plume.node_registrations(workspace_id,name,purpose,expires_at)
     VALUES($1,$2,$3,clock_timestamp()+$4::integer*interval '24 hours') RETURNING id,revision,expires_at`,
				ws, name, purpose, days).Scan(&out.ID, &out.Revision, &out.ExpiresAt)
			if e != nil {
				return storeError(e)
			}
		} else {
			action = "gateway.node_rotated"
			// At most one previous key. Rotation can shorten, never extend, its validity.
			if _, e := tx.Exec(ctx, `DELETE FROM plume.node_secrets WHERE workspace_id=$1 AND node_id=$2
      AND (revision<>$3 OR $4::integer=0 OR valid_until<=clock_timestamp())`, ws, id, revision, graceMinutes); e != nil {
				return e
			}
			if graceMinutes > 0 {
				e := tx.QueryRow(ctx, `UPDATE plume.node_secrets SET valid_until=least(valid_until,clock_timestamp()+$4::integer*interval '1 minute')
     WHERE workspace_id=$1 AND node_id=$2 AND revision=$3 RETURNING valid_until`, ws, id, revision, graceMinutes).Scan(&out.GraceUntil)
				if e != nil && !errors.Is(e, pgx.ErrNoRows) {
					return e
				}
			}
			e := tx.QueryRow(ctx, `UPDATE plume.node_registrations SET revision=revision+1,current_used_at=NULL,rotated_at=clock_timestamp(),
    expires_at=clock_timestamp()+$3::integer*interval '24 hours' WHERE workspace_id=$1 AND id=$2 RETURNING id,revision,expires_at`,
				ws, id, days).Scan(&out.ID, &out.Revision, &out.ExpiresAt)
			if e != nil {
				return e
			}
		}
		if _, e := tx.Exec(ctx, `INSERT INTO plume.node_secrets(workspace_id,node_id,revision,token_digest,valid_until) VALUES($1,$2,$3,$4,$5)`,
			ws, out.ID, out.Revision, digest, out.ExpiresAt); e != nil {
			return storeError(e)
		}
		return identityAudit(ctx, tx, ws, actor, action, strconv.FormatInt(out.ID, 10), map[string]any{
			"purpose": purpose, "revision": out.Revision, "expiresAt": out.ExpiresAt, "graceUntil": out.GraceUntil})
	})
	return
}

func (s *Store) RevokeNode(ctx context.Context, ws, actor, id, revision int64) error {
	if id <= 0 || revision <= 0 {
		return ErrInvalid
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := nodeOwner(ctx, tx, ws, actor, true); e != nil {
			return e
		}
		var current int64
		e := tx.QueryRow(ctx, `SELECT revision FROM plume.node_registrations WHERE workspace_id=$1 AND id=$2 AND revoked_at IS NULL FOR UPDATE`, ws, id).Scan(&current)
		if e != nil {
			return storeError(e)
		}
		if current != revision {
			return ErrConflict
		}
		if _, e = tx.Exec(ctx, `UPDATE plume.node_registrations SET revision=revision+1,revoked_at=clock_timestamp() WHERE workspace_id=$1 AND id=$2`, ws, id); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `DELETE FROM plume.node_secrets WHERE workspace_id=$1 AND node_id=$2`, ws, id); e != nil {
			return e
		}
		return identityAudit(ctx, tx, ws, actor, "gateway.node_revoked", strconv.FormatInt(id, 10), map[string]any{"revision": revision + 1})
	})
}
