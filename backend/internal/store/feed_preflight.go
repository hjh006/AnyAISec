package store

import (
	"context"
	"errors"

	"github.com/hjh006/scarlet-plume/backend/internal/agentpoll"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiagentinventory"
	"github.com/jackc/pgx/v5"
)

// The scope belongs to a dedicated source credential, never a workspace
// supplied by the caller. The ingest transactions independently recheck it.
func (s *Store) PreflightFeed(ctx context.Context, digest string, scope agentpoll.Scope) error {
	if !digestPattern.MatchString(digest) {
		return ErrAutomationUnauthorized
	}
	var row pgx.Row
	switch scope.Channel {
	case "gateway", "otlp":
		if scope.AssetID != 0 || scope.NamespaceRef != "" {
			return ErrInvalid
		}
		return s.AuthorizeRuntimeSource(ctx, scope.Channel, digest)
	case "ai_observer":
		if scope.AssetID != 0 || scope.NamespaceRef != "" {
			return ErrInvalid
		}
		row = s.pool.QueryRow(ctx, `SELECT 1 FROM plume.ai_observer_sources s
        JOIN plume.memberships m ON m.workspace_id=s.workspace_id AND m.user_id=s.actor_id AND m.role='owner'
        WHERE s.token_digest=$1 AND s.revoked_at IS NULL`, digest)
	case "ai_receipts":
		if scope.AssetID != 0 || scope.NamespaceRef != "" {
			return ErrInvalid
		}
		row = s.pool.QueryRow(ctx, `SELECT 1 FROM plume.ai_security_runtime_sources s
  JOIN plume.memberships m ON m.workspace_id=s.workspace_id AND m.user_id=s.created_by AND m.role='owner'
  JOIN plume.ai_security_configurations c ON c.workspace_id=s.workspace_id AND c.published_revision>0 AND c.published_digest=s.catalog_digest
  WHERE s.token_hash=$1 AND s.revoked_at IS NULL AND s.receipt_count<$2
  AND EXISTS (SELECT FROM jsonb_array_elements(c.published_configuration->'applications') a WHERE a->>'id'=s.application_id AND a->'enabled'='true'::jsonb)`, digest, aiRuntimeReceiptLimit)
	case "application":
		if scope.NamespaceRef != "" || scope.AssetID != 0 {
			return ErrInvalid
		}
		row = s.pool.QueryRow(ctx, `SELECT 1 FROM plume.application_sources s
   JOIN plume.memberships m ON m.workspace_id=s.workspace_id AND m.user_id=s.actor_id AND m.role='owner'
   WHERE s.token_digest=$1 AND s.revoked_at IS NULL
     AND cardinality(s.asset_ids) BETWEEN 1 AND 50
     AND cardinality(s.asset_ids)=(SELECT count(*) FROM plume.assets a WHERE a.workspace_id=s.workspace_id AND a.id=ANY(s.asset_ids))`, digest)
	case "kubernetes":
		if scope.AssetID != 0 || !aiagentinventory.ValidNamespaceRef(scope.NamespaceRef) {
			return ErrInvalid
		}
		row = s.pool.QueryRow(ctx, `SELECT 1 FROM plume.ai_agent_kubernetes_sources k
   JOIN plume.memberships m ON m.workspace_id=k.workspace_id AND m.user_id=k.created_by AND m.role='owner'
   WHERE k.token_hash=$1 AND k.namespace=$2 AND k.revoked_at IS NULL AND k.result_protocol=2`, digest, scope.NamespaceRef)
	case "artifact", "security_events":
		if scope.AssetID < 0 || scope.NamespaceRef != "" || scope.Channel == "security_events" && scope.AssetID != 0 {
			return ErrInvalid
		}
		row = s.pool.QueryRow(ctx, `SELECT 1 FROM plume.operations_sources o
   JOIN plume.memberships m ON m.workspace_id=o.workspace_id AND m.user_id=o.actor_id AND m.role='owner'
   WHERE o.token_digest=$1 AND o.kind='security_events' AND o.revoked_at IS NULL
     AND ($2::bigint=0 OR EXISTS(SELECT 1 FROM plume.assets a WHERE a.workspace_id=o.workspace_id AND a.id=$2))`, digest, scope.AssetID)
	default:
		return ErrInvalid
	}
	var ok int
	err := row.Scan(&ok)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAutomationUnauthorized
	}
	return storeError(err)
}
