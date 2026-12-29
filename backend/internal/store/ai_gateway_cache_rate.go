package store

import (
	"context"
	"errors"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

// PruneExpiredGatewayRateWindows retains an hour of completed windows for
// delayed settlements. Each reservation records its own outcome.
func (s *Store) PruneExpiredGatewayRateWindows(ctx context.Context) (int64, error) {
	result, err := s.pool.Exec(ctx, `
		WITH expired AS (
			SELECT workspace_id, application_id, window_start FROM plume.ai_gateway_windows
			WHERE window_start < date_trunc('minute', statement_timestamp()) - interval '1 hour'
			ORDER BY window_start LIMIT 1000 FOR UPDATE SKIP LOCKED
		)
		DELETE FROM plume.ai_gateway_windows w USING expired
		WHERE (w.workspace_id, w.application_id, w.window_start) =
		      (expired.workspace_id, expired.application_id, expired.window_start)`)
	return result.RowsAffected(), err
}

// Cache delivery has no provider charge, but consumes the same shared request
// and conservative byte-token rate limits as provider admission.
func gatewayCacheTerminalRate(ctx context.Context, tx pgx.Tx, ws int64, app GatewayApplication, evidence *aisecurity.CacheEvidence) error {
	var dummy int64
	if e := tx.QueryRow(ctx, `SELECT reserved_micros FROM plume.ai_gateway_accounts WHERE workspace_id=$1 AND application_id=$2 FOR UPDATE`, ws, app.ID).Scan(&dummy); e != nil {
		return e
	}
	_, err := chargeGatewayWindow(ctx, tx, ws, app, max(int64(1), evidence.InputBytes+evidence.OutputBytes))
	return err
}

// Cache and provider admissions already hold the application account lock.
// Select the database minute and charge it atomically, including on the
// first request. A rejected transaction must not create an empty window.
func chargeGatewayWindow(ctx context.Context, tx pgx.Tx, ws int64, app GatewayApplication, tokens int64) (time.Time, error) {
	var window time.Time
	if app.RequestsPerMinute < 1 || tokens < 1 || tokens > app.TokensPerMinute {
		return window, ErrGatewayRate
	}
	err := tx.QueryRow(ctx, `INSERT INTO plume.ai_gateway_windows AS w(workspace_id,application_id,window_start,requests,tokens)
		VALUES($1,$2,date_trunc('minute',clock_timestamp()),1,$3)
		ON CONFLICT(workspace_id,application_id,window_start) DO UPDATE
		SET requests=w.requests+1,tokens=w.tokens+EXCLUDED.tokens
		WHERE w.requests<$4 AND w.tokens<=$5
		RETURNING window_start`, ws, app.ID, tokens, app.RequestsPerMinute, app.TokensPerMinute-tokens).Scan(&window)
	if errors.Is(err, pgx.ErrNoRows) {
		return window, ErrGatewayRate
	}
	return window, err
}
