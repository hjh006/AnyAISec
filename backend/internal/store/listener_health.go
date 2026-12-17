package store

import (
	"context"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/jackc/pgx/v5"
)

func listenerSource(channel string) string {
	switch channel {
	case "gateway", "otlp":
		return "plume.runtime_security_sources"
	case "ai_observer":
		return "plume.ai_observer_sources"
	case "security_events":
		return "plume.operations_sources"
	}
	return ""
}

// Scope and workspace follow the dedicated credential. SQL identifiers are
// exclusively drawn from the fixed map above. Store only a monotonic clock and
// a single error bit. Stale replays cannot refresh the timestamp.
func (s *Store) RecordListenerHeartbeat(ctx context.Context, digest string, h agentpoll.ListenerHeartbeat) error {
	table := listenerSource(h.Channel)
	if table == "" || (h.State != "listening" && h.State != "blocked") || h.ObservedAt.IsZero() || h.ObservedAt.Before(time.Now().Add(-time.Minute)) || h.ObservedAt.After(time.Now().Add(15*time.Second)) {
		return ErrInvalid
	}
	if !digestPattern.MatchString(digest) {
		return ErrAutomationUnauthorized
	}
	var found bool
	err := s.pool.QueryRow(ctx, `WITH allowed AS (
 SELECT s.id FROM `+table+` s JOIN plume.memberships m ON m.workspace_id=s.workspace_id AND m.user_id=s.actor_id AND m.role='owner'
 WHERE s.token_digest=$1 AND s.kind=$2 AND s.revoked_at IS NULL FOR SHARE OF m
 ), recorded AS (
 UPDATE `+table+` s SET listener_at=LEAST(statement_timestamp(),$3::timestamptz),listener_blocked=$4
 FROM allowed a WHERE s.id=a.id AND s.revoked_at IS NULL AND s.token_digest=$1
 AND (s.listener_at IS NULL OR (s.listener_at<LEAST(statement_timestamp(),$3::timestamptz)
 AND (s.listener_blocked<>$4 OR s.listener_at<statement_timestamp()-interval '15 seconds')))
 ) SELECT EXISTS(SELECT 1 FROM allowed)`, digest, h.Channel, h.ObservedAt, h.State == "blocked").Scan(&found)
	if err != nil {
		return storeError(err)
	}
	if !found {
		return ErrAutomationUnauthorized
	}
	return nil
}

// A workspace owner can require a real observation every day even for a
// connected listener. The listener's credential cannot change this setting.
type ListenerPolicy struct {
	Channel         string `json:"channel"`
	SourceID        int64  `json:"sourceId"`
	RequireActivity *bool  `json:"requireActivity"`
}

// ListenerPolicy reads the configured requirement, independently of recent
// traffic or heartbeats. Source IDs are local to each source table.
func (s *Store) ListenerPolicy(ctx context.Context, ws, actor int64, channel string, sourceID int64) (ListenerPolicy, error) {
	table := listenerSource(channel)
	if table == "" || sourceID <= 0 {
		return ListenerPolicy{}, ErrInvalid
	}
	p := ListenerPolicy{Channel: channel, SourceID: sourceID}
	err := s.pool.QueryRow(ctx, `SELECT s.require_activity FROM `+table+` s
		JOIN plume.memberships m ON m.workspace_id=s.workspace_id AND m.user_id=$4
		WHERE s.workspace_id=$1 AND s.id=$2 AND s.kind=$3 AND s.revoked_at IS NULL`,
		ws, sourceID, channel, actor).Scan(&p.RequireActivity)
	return p, storeError(err)
}

func (s *Store) SetListenerPolicy(ctx context.Context, ws, actor int64, p ListenerPolicy) error {
	table := listenerSource(p.Channel)
	if table == "" || p.SourceID <= 0 || p.RequireActivity == nil {
		return ErrInvalid
	}
	return storeError(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := runtimeOwner(ctx, tx, ws, actor); e != nil {
			return e
		}
		var current bool
		e := tx.QueryRow(ctx, "SELECT require_activity FROM "+table+" WHERE workspace_id=$1 AND id=$2 AND kind=$3 AND revoked_at IS NULL FOR UPDATE", ws, p.SourceID, p.Channel).Scan(&current)
		if e != nil {
			return e
		}
		if current == *p.RequireActivity {
			return nil
		}
		if _, e = tx.Exec(ctx, "UPDATE "+table+" SET require_activity=$3 WHERE workspace_id=$1 AND id=$2", ws, p.SourceID, *p.RequireActivity); e != nil {
			return e
		}
		return identityAudit(ctx, tx, ws, actor, "listener.policy_changed", "listener", p)
	}))
}
