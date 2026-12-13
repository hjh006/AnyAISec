package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// A migrated job has no remaining database authority. A mere change to
// the configured scope is a conflict, never proof of retirement.
var ErrControlRetired = errors.New("postgres control retired after inventory transfer")

const retiredPostgresControl = `o.kind='postgres_control' AND EXISTS(
            SELECT 1 FROM plume.automation_jobs j WHERE j.workspace_id=o.workspace_id AND j.provider='postgresql'
            AND j.customer_bound_at IS NOT NULL AND o.scope=jsonb_build_object('jobId',j.id))
    AND NOT EXISTS(SELECT 1 FROM plume.control_actions c WHERE c.workspace_id=o.workspace_id AND c.operations_source_id=o.id
        AND (c.status IN ('applied','rollback_requested') OR c.lease_until>now() OR
             (c.status IN ('approved','proposed') AND c.expires_at>now())))`

// The node provisions the new key before applying a plan. Only the digest
// travels to the control plane, so losing the HTTP response loses no secret.
type InventoryTransferRequest struct {
	Revision    int64  `json:"revision"`
	Apply       bool   `json:"apply"`
	TokenDigest string `json:"tokenDigest"`
}

type InventoryTransfer struct {
	JobID             int64  `json:"jobId"`
	Revision          int64  `json:"revision"`
	Source            string `json:"source"`
	IntervalMinutes   int    `json:"intervalMinutes"`
	Running           bool   `json:"running"`
	Enabled           bool   `json:"enabled"`
	LegacyAutoChecks  bool   `json:"legacyAutoChecks"`
	LegacyAutoReports bool   `json:"legacyAutoReports"`
	ControlSources    int    `json:"controlSources"`
	PendingControls   bool   `json:"pendingControls"`
	Applied           bool   `json:"applied"`
}

func (s *Store) TransferInventory(ctx context.Context, ws, actor, job int64, in InventoryTransferRequest) (InventoryTransfer, error) {
	if ws < 1 || actor < 1 {
		return InventoryTransfer{}, ErrForbidden
	}
	return s.moveInventory(ctx, ws, actor, job, in)
}

// For the database administrator's maintenance command only. An actor of zero
// produces an explicit system event, never an event attributed to a member.
func (s *Store) TransferInventoryLocal(ctx context.Context, slug string, job int64, in InventoryTransferRequest) (InventoryTransfer, error) {
	var ws int64
	if e := s.pool.QueryRow(ctx, "SELECT id FROM plume.workspaces WHERE slug=$1", slug).Scan(&ws); e != nil {
		return InventoryTransfer{}, storeError(e)
	}
	return s.moveInventory(ctx, ws, 0, job, in)
}

func (s *Store) moveInventory(ctx context.Context, ws, actor, job int64, in InventoryTransferRequest) (out InventoryTransfer, err error) {
	if job < 1 || in.Revision < 0 || !in.Apply && in.TokenDigest != "" || in.Apply && (in.Revision < 1 || !securityHex(in.TokenDigest, 64)) {
		return out, ErrInvalid
	}
	opts := pgx.TxOptions{AccessMode: pgx.ReadOnly}
	lock := ""
	if in.Apply {
		opts.AccessMode = pgx.ReadWrite
		lock = " FOR UPDATE OF j,mp"
	}
	err = pgx.BeginTxFunc(ctx, s.pool, opts, func(tx pgx.Tx) error {
		if actor > 0 {
			role, e := checkRole(ctx, tx, ws, actor, in.Apply)
			if e != nil {
				return e
			}
			if role != "owner" {
				return ErrForbidden
			}
		}
		var authorized, reused bool
		out.JobID = job
		out.Source = fmt.Sprintf("pg-inventory-%d", job)
		e := tx.QueryRow(ctx, `SELECT mp.revision,mp.interval_minutes,mp.enabled,
			coalesce(mp.lease_until>clock_timestamp(),false) OR mp.requested_at IS NOT NULL,
			mp.auto_checks,mp.auto_reports,
			EXISTS(SELECT FROM plume.memberships m WHERE m.workspace_id=j.workspace_id AND m.user_id=j.actor_id AND m.role='owner'),
			j.token_digest=$3 FROM plume.automation_jobs j JOIN plume.managed_postgres_jobs mp ON mp.job_id=j.id
			WHERE j.workspace_id=$1 AND j.id=$2 AND j.revoked_at IS NULL AND j.provider='postgresql' AND j.check_id IS NULL`+lock, ws, job, in.TokenDigest).
			Scan(&out.Revision, &out.IntervalMinutes, &out.Enabled, &out.Running, &out.LegacyAutoChecks, &out.LegacyAutoReports, &authorized, &reused)
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if e != nil {
			return e
		}
		if !authorized {
			return ErrForbidden
		}
		if in.Revision != 0 && in.Revision != out.Revision {
			return ErrConflict
		}
		// An old connection may still be needed to roll back an approved
		// operation. Never detach it or transfer its authority to the agent.
		e = tx.QueryRow(ctx, `SELECT count(*),coalesce(bool_or(EXISTS(
			SELECT FROM plume.control_actions c WHERE c.workspace_id=s.workspace_id AND c.operations_source_id=s.id
			AND (c.status IN ('applied','rollback_requested') OR c.lease_until>clock_timestamp() OR
				(c.status IN ('approved','proposed') AND c.expires_at>clock_timestamp()))
		)),false) FROM plume.operations_sources s WHERE s.workspace_id=$1 AND s.kind='postgres_control' AND s.scope->>'jobId'=$2`, ws, fmt.Sprint(job)).Scan(&out.ControlSources, &out.PendingControls)
		if e != nil {
			return e
		}
		if !in.Apply {
			return nil
		}
		if reused || out.Running || out.PendingControls || !out.Enabled {
			return ErrConflict
		}
		head, err := verifyHistoryHead(ctx, tx, ws)
		if err != nil {
			return err
		}
		// Keep the original run, inspection, check and evidence rows. They
		// cannot represent current controls once the connection is retired.
		if _, e = tx.Exec(ctx, `UPDATE plume.automation_jobs SET source=$3,token_digest=$4,customer_bound_at=clock_timestamp() WHERE workspace_id=$1 AND id=$2`, ws, job, out.Source, in.TokenDigest); e != nil {
			return e
		}
		// Remove direct locators while preserving foreign keys and observation IDs.
		for _, q := range []string{
			`UPDATE plume.postgres_check_bindings SET source_host='',source_port=0,source_database='' WHERE job_id=$1`,
			`UPDATE plume.postgres_asset_inspections SET source_host='',source_port=0,source_database='' WHERE job_id=$1`,
		} {
			if _, e = tx.Exec(ctx, q, job); e != nil {
				return e
			}
		}
		if _, e = tx.Exec(ctx, `UPDATE plume.operations_sources SET scope=jsonb_build_object('jobId',$2::bigint)
			WHERE workspace_id=$1 AND kind='postgres_control' AND scope->>'jobId'=$2::bigint::text`, ws, job); e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, `DELETE FROM plume.managed_postgres_jobs WHERE job_id=$1 AND revision=$2`, job, in.Revision)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			return ErrConflict
		}
		out.Applied = true
		if e = identityAudit(ctx, tx, ws, actor, "inventory.customer_bound", "inventory", out); e != nil {
			return e
		}
		after, err := verifyHistoryHead(ctx, tx, ws)
		if err != nil || after.sequence != head.sequence+1 {
			return ErrConflict
		}
		return nil
	})
	if err != nil {
		return InventoryTransfer{}, storeError(err)
	}
	return out, nil
}

func publicInventoryTransfer(event GatewayAuditEvent) GatewayAuditEvent {
	var plan InventoryTransfer
	if event.Target == "inventory" && json.Unmarshal(event.Payload, &plan) == nil && plan.Applied && plan.JobID > 0 && plan.Revision > 0 &&
		plan.IntervalMinutes >= 1 && plan.IntervalMinutes <= 1440 && plan.Enabled && !plan.Running && !plan.PendingControls && plan.ControlSources >= 0 && plan.Source == fmt.Sprintf("pg-inventory-%d", plan.JobID) {
		encoded, _ := json.Marshal(plan)
		if string(encoded) == string(event.Payload) {
			return event
		}
	}
	return withheldGatewayAuditEvent(event)
}
