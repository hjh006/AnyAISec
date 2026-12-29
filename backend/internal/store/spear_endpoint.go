package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/spearedr"
	"github.com/jackc/pgx/v5"
)

// Show only the confirmed state or the latest attempt. Expiry of the lease
// is not a positive acknowledgement from the endpoint product.
const spearEndpointProjection = `
 coalesce((SELECT CASE WHEN u.status='released' THEN 'released'
   WHEN u.lease_until<=statement_timestamp() THEN 'expired'
   WHEN u.status='pending' AND u.claimed_at<statement_timestamp()-interval '2 seconds' THEN 'unconfirmed' ELSE u.status END
    FROM plume.spear_endpoint_receipts u WHERE u.workspace_id=s.workspace_id AND u.guard_id=s.id),'none'),
 (SELECT u.lease_until FROM plume.spear_endpoint_receipts u WHERE u.workspace_id=s.workspace_id AND u.guard_id=s.id)`

// An expired credential does not extend an endpoint lease. A live *binding*
// response can carry across rotation only on the same certificate and device.
// Expiry, loss of authority or ambiguous registration stops renewals.
const endpointResponse = `
SELECT s.id, s.created_at, statement_timestamp(),
   least(s.response_until,$9::timestamptz,d.last_seen_at+interval '5 minutes',d.observed_at+interval '5 minutes'),
   coalesce(s.ended_at IS NULL AND s.response_until>statement_timestamp()
    AND s.level IN (4,5) AND s.scope_type='dedicated' AND s.snapshot->'mtlsBound'='true'::jsonb AND s.snapshot->'gates'=$10::jsonb
    AND (s.snapshot->>'level')::int=s.level AND s.executed_at<=statement_timestamp()
    AND (h.released_at IS NULL OR h.released_at>=h.until_at)
    AND NOT(t.paused OR t.suspended) AND t.revision=s.tenant_revision
    AND w.gateway_access_revision=s.access_revision
    AND g.revision=s.gateway_revision AND g.configuration->'enabled'='true'::jsonb
    AND g.configuration->>'catalogDigest'=s.catalog_digest
    AND b.application_id=s.application_id AND b.enabled AND b.revision=s.binding_revision
    AND b.spear_scope='dedicated' AND b.require_mtls
    AND d.device_ref=$7 AND d.observed_at<=statement_timestamp() AND d.last_seen_at<=statement_timestamp()
    AND NOT EXISTS(SELECT FROM plume.endpoint_devices alt WHERE alt.device_ref=$7 AND alt.source_id<>d.source_id)
    AND EXISTS(SELECT FROM plume.operations_sources src JOIN plume.memberships m
      ON m.workspace_id=src.workspace_id AND m.user_id=src.actor_id AND m.role='owner'
      WHERE src.workspace_id=s.workspace_id AND src.id=d.source_id AND src.revoked_at IS NULL
        AND src.kind='security_events' AND src.created_at<=s.created_at)
    AND EXISTS(SELECT FROM plume.ai_gateway_credentials c
      JOIN plume.ai_defense_evidence e ON e.workspace_id=c.workspace_id AND e.credential_id=c.id
      WHERE c.workspace_id=s.workspace_id AND c.application_id=s.application_id
       AND c.workload_binding_id=s.binding_id AND c.workload_binding_revision=s.binding_revision
       AND c.mtls_thumbprint=$8 AND c.id=s.credential_id AND e.ref_id=h.trigger_ref AND e.gateway_revision=s.gateway_revision
       AND e.spear_request_ref IS NOT NULL AND e.spear_node_id IS NOT NULL)
    AND NOT EXISTS(SELECT FROM plume.ai_gateway_credentials other
       WHERE other.workspace_id=s.workspace_id AND other.expires_at>s.created_at
       AND ((other.workload_binding_id=s.binding_id AND other.mtls_thumbprint IS DISTINCT FROM $8)
         OR (other.mtls_thumbprint=$8 AND other.workload_binding_id<>s.binding_id)))
    AND NOT EXISTS(SELECT FROM plume.ai_gateway_reservations r JOIN plume.ai_gateway_credentials c
        ON c.workspace_id=r.workspace_id AND c.id=r.credential_id
        WHERE r.workspace_id=s.workspace_id AND c.workload_binding_id=s.binding_id AND r.state<>'settled')
    AND NOT EXISTS(SELECT FROM plume.ai_gateway_task_execution_leases l
        JOIN plume.ai_gateway_tasks a ON a.workspace_id=l.workspace_id AND a.id=l.task_id
        JOIN plume.ai_gateway_credentials c ON c.workspace_id=l.workspace_id AND c.id=l.credential_id
        WHERE l.workspace_id=s.workspace_id AND c.workload_binding_id=s.binding_id AND a.status='active'),false),
   coalesce(u.revision,0),coalesce(u.action,''),coalesce(u.status,''),u.claimed_at,u.lease_until
 FROM plume.spear_guards s
 JOIN plume.workspaces w ON w.id=s.workspace_id AND w.slug=$2
 JOIN plume.tenants t ON w.tenant_id=t.id
 JOIN plume.ai_defense_holds h ON h.workspace_id=s.workspace_id AND h.id=s.hold_id
   AND h.credential_id=s.credential_id AND h.case_id=s.case_id
 LEFT JOIN plume.endpoint_devices d ON d.workspace_id=s.workspace_id AND d.source_id=$6
 LEFT JOIN plume.ai_gateway_workload_bindings b ON b.workspace_id=s.workspace_id AND b.id=s.binding_id
 LEFT JOIN plume.ai_gateway_settings g ON g.workspace_id=s.workspace_id
 LEFT JOIN plume.spear_endpoint_receipts u ON u.workspace_id=s.workspace_id AND u.guard_id=s.id
 WHERE s.workspace_id=$1 AND s.application_id=$3 AND s.binding_id=$4 AND s.binding_revision=$5
   AND s.automatic AND s.executed_at IS NOT NULL AND s.level>=4
   AND ((s.response_until>statement_timestamp() AND s.ended_at IS NULL) OR u.lease_until>statement_timestamp())
   AND (u.guard_id IS NULL OR (u.status<>'released' AND u.route_digest=$11))
 ORDER BY (u.lease_until>statement_timestamp()) DESC NULLS LAST,s.id DESC
 LIMIT 1 FOR UPDATE OF s SKIP LOCKED`

type endpointDispatch struct {
	guard int64
	lease spearedr.Lease
}

func (v endpointDispatch) audit(ctx context.Context, tx pgx.Tx, ws int64, action, status string) error {
	return identityAudit(ctx, tx, ws, 0, action, "spear", map[string]any{
		"id": v.guard, "operation": v.lease.Action, "revision": v.lease.Revision, "status": status, "until": v.lease.Until})
}

// Persist a pending attempt before I/O. Only one process may claim a renewal.
// A lost acknowledgement never earns an "isolated" indicator.
func claimSpearEndpoint(ctx context.Context, tx pgx.Tx, r spearedr.Route) (endpointDispatch, error) {
	var v endpointDispatch
	var created, at, cap time.Time
	var prior, until *time.Time
	var operation, status string
	var authorized bool
	digest := gatewayDigest(r)
	gates := []SpearGate{{"scope", true}, {"identity", true}, {"lineage", true}, {"proof", true}, {"severity", true},
		{"sustained", true}, {"diversity", true}, {"quiet", true}, {"impact", true}, {"budget", true}}
	err := tx.QueryRow(ctx, endpointResponse, r.WorkspaceID, r.Workspace, r.ApplicationID, r.BindingID, r.BindingRevision,
		r.SourceID, r.DeviceRef, r.CertificateThumbprint, r.ValidUntil, gates, digest).
		Scan(&v.guard, &created, &at, &cap, &authorized, &v.lease.Revision, &operation, &status, &prior, &until)
	if errors.Is(err, pgx.ErrNoRows) {
		return endpointDispatch{}, nil
	}
	if err != nil {
		return endpointDispatch{}, err
	}
	if prior != nil && at.Sub(*prior) < 2*time.Second && status != "isolated" {
		return endpointDispatch{}, nil
	}
	// Never extend an unacknowledged or lapsed lease. If a receipt was lost,
	// request scoped release until its original deadline, not another isolation.
	if until != nil && !until.After(at) {
		return endpointDispatch{}, nil
	}
	if !authorized || !cap.After(at) || operation == spearedr.Release || status == "pending" || status == "unconfirmed" {
		if until == nil {
			return endpointDispatch{}, nil
		}
		v.lease.Action = spearedr.Release
		v.lease.Until = until.UTC()
	} else {
		if status == "isolated" && until != nil && (!until.Before(cap) || until.Sub(at) > 5*time.Second) {
			return endpointDispatch{}, nil
		}
		v.lease.Action = spearedr.Isolate
		v.lease.Until = at.Add(spearedr.MaxLease - time.Second)
		if cap.Before(v.lease.Until) {
			v.lease.Until = cap
		}
		if v.lease.Until.Sub(at) < time.Second {
			return endpointDispatch{}, nil
		}
	}
	v.lease.Until = v.lease.Until.UTC()
	v.lease.Revision++
	v.lease.IssuedAt = at.UTC()
	v.lease.DeviceRef = r.DeviceRef
	v.lease.LeaseID = gatewayDigest([]any{spearedr.Protocol, digest, v.guard, created.UTC()})
	tag, err := tx.Exec(ctx, `INSERT INTO plume.spear_endpoint_receipts AS old
  (workspace_id,guard_id,source_id,device_ref,route_digest,revision,action,status,claimed_at,lease_until)
  VALUES($1,$2,$3,$4,$5,$6,$7,'pending',$8,$9)
  ON CONFLICT(guard_id) DO UPDATE SET revision=excluded.revision,action=excluded.action,
   status='pending',claimed_at=excluded.claimed_at,lease_until=excluded.lease_until,received_at=NULL
  WHERE old.revision=excluded.revision-1 AND old.workspace_id=excluded.workspace_id
    AND old.route_digest=excluded.route_digest AND old.status<>'released'`,
		r.WorkspaceID, v.guard, r.SourceID, r.DeviceRef, digest, v.lease.Revision, v.lease.Action, v.lease.IssuedAt, v.lease.Until)
	if err != nil || tag.RowsAffected() != 1 {
		return endpointDispatch{}, err
	}
	return v, v.audit(ctx, tx, r.WorkspaceID, "spear.endpoint_request", "pending")
}

func (s *Store) SyncSpearEndpoint(ctx context.Context, c *spearedr.Client, r spearedr.Route) error {
	if c == nil || !r.Dedicated || !slices.Contains(c.Routes(), r) {
		return ErrForbidden
	}
	var v endpointDispatch
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var e error
		v, e = claimSpearEndpoint(ctx, tx, r)
		return e
	})
	if err != nil || v.guard == 0 {
		return err
	}
	ack, delivery := c.Apply(ctx, r, v.lease)
	status := ack.State
	if delivery != nil {
		status = "unconfirmed"
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, e := tx.Exec(ctx, `UPDATE plume.spear_endpoint_receipts SET received_at=clock_timestamp(),status=$4
   WHERE workspace_id=$1 AND guard_id=$2 AND revision=$3 AND status='pending'`,
			r.WorkspaceID, v.guard, v.lease.Revision, status)
		if e != nil || tag.RowsAffected() != 1 {
			return e
		}
		return v.audit(ctx, tx, r.WorkspaceID, "spear.endpoint_receipt", status)
	})
	return errors.Join(err, delivery)
}
