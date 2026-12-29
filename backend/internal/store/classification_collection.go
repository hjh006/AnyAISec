package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// ClassificationCollection follows the catalog binding. A job number or
// a matching display name cannot select a different collector.
type ClassificationCollection struct {
	Kind         string `json:"kind"`
	State        string `json:"state"`
	SourceID     int64  `json:"sourceId,omitempty"`
	Revision     int64  `json:"revision,omitempty"`
	LatestRun    int64  `json:"latestRun,omitempty"`
	LatestStatus string `json:"latestStatus,omitempty"`
	LatestMode   string `json:"latestMode,omitempty"`
	JobID        int64  `json:"jobId,omitempty"`
}

func classificationCollection(ctx context.Context, tx pgx.Tx, ws int64, out *AssetClassificationDetail) error {
	var c ClassificationCollection
	err := tx.QueryRow(ctx, `SELECT ds.id,ds.revision,coalesce(dr.id,0),coalesce(dr.status,''),coalesce(dr.mode,''),
  CASE WHEN m.user_id IS NULL THEN 'owner_lost'
    WHEN NOT ds.enabled THEN 'paused'
    WHEN ce.source_revision IS DISTINCT FROM ds.revision THEN 'revision_changed'
    WHEN ds.lease_id IS NOT NULL THEN 'running' WHEN ds.requested_mode IS NOT NULL THEN 'queued' ELSE 'ready' END
  FROM plume.catalog_entries ce
  JOIN plume.discovery_sources ds ON ds.workspace_id=ce.workspace_id AND ds.id=ce.source_id
  LEFT JOIN plume.memberships m ON m.workspace_id=ds.workspace_id AND m.user_id=ds.created_by AND m.role='owner'
  LEFT JOIN plume.discovery_runs dr ON dr.workspace_id=ds.workspace_id AND dr.source_id=ds.id AND dr.id=ds.latest_run_id
  WHERE ce.workspace_id=$1 AND ce.asset_id=$2 AND ce.kind IN ('table','field','file')`, ws, out.Asset.ID).Scan(&c.SourceID, &c.Revision, &c.LatestRun, &c.LatestStatus, &c.LatestMode, &c.State)
	if err == nil {
		c.Kind = "discovery"
		out.Collection = &c
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var archived *AutomaticClassification
	err = tx.QueryRow(ctx, `SELECT j.id,
  CASE WHEN p.job_id IS NULL THEN 'inventory' ELSE 'managed' END,
  CASE WHEN j.revoked_at IS NOT NULL THEN 'revoked' WHEN p.job_id IS NULL THEN 'inventory_only'
   WHEN p.enabled THEN 'managed' ELSE 'paused' END,
  CASE WHEN p.job_id IS NULL THEN i.classification END
  FROM plume.postgres_asset_inspections i JOIN plume.automation_jobs j ON j.id=i.job_id
  LEFT JOIN plume.managed_postgres_jobs p ON p.job_id=j.id
  WHERE j.workspace_id=$1 AND i.asset_id=$2`, ws, out.Asset.ID).Scan(&c.JobID, &c.Kind, &c.State, &archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	out.Collection = &c
	// Kept separately so a historical inventory transfer cannot qualify for a
	// current assessment, publication, automatic update or a passing check.
	if archived != nil {
		archived.Stale = true
		out.InventorySnapshot = resultClassification(archived)
	}
	return nil
}
