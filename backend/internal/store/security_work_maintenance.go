package store

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// Delete only derived cases. Native incidents keep their own lifecycle.
// Before upsert, retire expired entries for the same keys even if the worker
// hasn't reached this workspace. A new observation must start a fresh SLA.
func expireWork(ctx context.Context, tx pgx.Tx, ws int64, targets []string) (int64, error) {
	const bounded = ` ORDER BY t.opened_at,t.id LIMIT 500 FOR UPDATE OF t SKIP LOCKED`
	const same = ` AND t.workspace_id=$1 AND t.target_digest=ANY($2) ORDER BY t.id FOR UPDATE OF t`
	q := bounded
	var args []any
	if ws > 0 {
		q = same
		args = []any{ws, targets}
	}
	var count int64
	err := tx.QueryRow(ctx, `WITH expired AS (
 SELECT t.id FROM plume.security_work_items t JOIN plume.workspaces w ON w.id=t.workspace_id
 WHERE t.opened_at<=now()-w.result_retention_days*interval '24 hours'`+q+`
 ), removed AS (
 DELETE FROM plume.security_work_items t USING expired e WHERE t.id=e.id RETURNING t.workspace_id,t.case_id
 ), clean AS (
 DELETE FROM plume.ai_defense_cases c USING removed r WHERE c.workspace_id=r.workspace_id AND c.id=r.case_id
 AND c.origin IN ('verification','operations')
 ) SELECT count(*) FROM removed`, args...).Scan(&count)
	return count, err
}

// MaintainSecurityWork expires retained facts and escalates overdue work once.
// It never changes gateway controls.
func (s *Store) MaintainSecurityWork(ctx context.Context) (int64, error) {
	var count int64
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for _, q := range []string{
			`DELETE FROM plume.transfer_observations WHERE event_id IN (SELECT o.event_id FROM plume.transfer_observations o JOIN plume.workspaces w ON w.id=o.workspace_id WHERE o.observed_at<=now()-w.result_retention_days*interval '24 hours' ORDER BY o.observed_at,o.event_id LIMIT 500 FOR UPDATE OF o SKIP LOCKED)`,
			`DELETE FROM plume.transfer_domains WHERE id IN (SELECT d.id FROM plume.transfer_domains d JOIN plume.workspaces w ON w.id=d.workspace_id WHERE coalesce(d.revoked_at,d.expires_at)<=now()-w.result_retention_days*interval '24 hours' AND NOT EXISTS (SELECT 1 FROM plume.transfer_observations o WHERE o.workspace_id=d.workspace_id AND o.domain_id=d.id) ORDER BY d.id LIMIT 500 FOR UPDATE OF d SKIP LOCKED)`,
		} {
			if _, e := tx.Exec(ctx, q); e != nil {
				return e
			}
		}
		n, err := expireWork(ctx, tx, 0, nil)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `WITH due AS (
 SELECT t.id FROM plume.security_work_items t JOIN plume.workspaces w ON w.id=t.workspace_id JOIN plume.tenants p ON p.id=w.tenant_id JOIN plume.ai_defense_cases c ON c.workspace_id=t.workspace_id AND c.id=t.case_id
 WHERE t.state<>'closed' AND t.escalated_at IS NULL AND t.due_at<=now()
 AND t.opened_at>now()-w.result_retention_days*interval '24 hours' AND NOT(p.paused OR p.suspended)
 ORDER BY t.due_at,t.id LIMIT 500 FOR UPDATE OF c,t SKIP LOCKED
 ), changed AS (
 UPDATE plume.security_work_items t SET escalated_at=clock_timestamp(),priority=greatest(1,priority-1),
 revision=revision+1,changed_at=clock_timestamp()
 FROM due WHERE t.id=due.id RETURNING t.workspace_id,t.id,t.case_id,t.revision,t.priority
 ), notified AS (
 UPDATE plume.ai_defense_cases c SET priority=least(c.priority,t.priority),revision=c.revision+1,changed_at=clock_timestamp()
 FROM changed t WHERE c.workspace_id=t.workspace_id AND c.id=t.case_id AND c.state<>'resolved'
 ) INSERT INTO plume.security_work_events(workspace_id,work_id,revision,action)
 SELECT workspace_id,id,revision,'escalate' FROM changed`)
		count = n + tag.RowsAffected()
		return err
	})
	return count, storeError(err)
}
