package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/jackc/pgx/v5"
)

func InventoryBindingDigest(provider, scope string) string {
	d := sha256.Sum256([]byte(provider + "\x00" + scope))
	return hex.EncodeToString(d[:])
}

// Check the current job owner and binding before a customer node reads
// anything. No lease, evidence, source values, or success timestamps here.
// DeliverAutomationRun still checks authorization under lock at commit.
func (s *Store) PreflightInventory(ctx context.Context, tokenDigest, binding string) error {
	if !digestPattern.MatchString(tokenDigest) {
		return ErrAutomationUnauthorized
	}
	if !digestPattern.MatchString(binding) {
		return ErrInvalid
	}
	var provider, scope string
	err := s.pool.QueryRow(ctx, `SELECT j.provider,COALESCE(j.source,c.feishu_target_digest,'')
		FROM plume.automation_jobs j
		JOIN plume.memberships m ON m.workspace_id=j.workspace_id AND m.user_id=j.actor_id
		LEFT JOIN plume.checks c ON c.workspace_id=j.workspace_id AND c.id=j.check_id
		WHERE j.token_digest=$1 AND j.revoked_at IS NULL
		  AND (m.role='owner' OR m.role='operator' AND j.provider<>'cmdb')
		  AND NOT EXISTS (SELECT 1 FROM plume.managed_postgres_jobs mp WHERE mp.job_id=j.id)`, tokenDigest).Scan(&provider, &scope)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrAutomationUnauthorized
	}
	if err != nil {
		return storeError(err)
	}
	if scope == "" || InventoryBindingDigest(provider, scope) != binding {
		return ErrAutomationUnauthorized
	}
	return nil
}
