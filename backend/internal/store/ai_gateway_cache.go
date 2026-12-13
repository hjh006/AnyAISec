package store

import (
	"context"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
	"github.com/jackc/pgx/v5"
)

type GatewayCacheScope = gatewaygovernance.CacheScope
type GatewayCacheResult = gatewaygovernance.CacheResult
type GatewayCachePut = gatewaygovernance.CachePut

// PruneExpiredGatewayCache removes a bounded batch of expired ciphertext,
// even for idle applications. The database clocks both expiry and reclamation.
func (s *Store) PruneExpiredGatewayCache(ctx context.Context) (int64, error) {
	result, err := s.pool.Exec(ctx, `
		WITH expired AS (
			SELECT workspace_id,application_id,scope_hash FROM plume.ai_gateway_cache
			WHERE expires_at<=statement_timestamp()
			ORDER BY expires_at LIMIT 1000 FOR UPDATE SKIP LOCKED
		)
		DELETE FROM plume.ai_gateway_cache AS cached USING expired
		WHERE (cached.workspace_id,cached.application_id,cached.scope_hash)=
		      (expired.workspace_id,expired.application_id,expired.scope_hash)`)
	return result.RowsAffected(), err
}

func (s *Store) InvalidateGatewayCache(ctx context.Context, ws, actor int64, app string) (count int64, err error) {
	if app != "" && !gatewayRuntimeID.MatchString(app) {
		return 0, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if e := gatewayRole(ctx, tx, ws, actor, true); e != nil {
			return e
		}
		// Configuration lock orders invalidation with cache readers and writers.
		if _, e := gatewayConfig(ctx, tx, ws, " FOR UPDATE"); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `UPDATE plume.ai_gateway_settings SET revision=revision+1,updated_at=clock_timestamp() WHERE workspace_id=$1`, ws); e != nil {
			return e
		}
		if e := queueControlCheck(ctx, tx, ws); e != nil {
			return e
		}
		result, e := tx.Exec(ctx, `DELETE FROM plume.ai_gateway_cache WHERE workspace_id=$1 AND ($2='' OR application_id=$2)`, ws, app)
		if e != nil {
			return e
		}
		count = result.RowsAffected()
		return identityAudit(ctx, tx, ws, actor, "gateway.cache_invalidated", app, map[string]any{"invalidated": count})
	})
	return
}
