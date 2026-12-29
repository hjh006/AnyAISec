package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestInventoryTransferPreservesHistoryAndReplacesCredential(t *testing.T) {
	f := newOperationsFixture(t)
	ctx, repo, ws, actor := f.ctx, f.repo, f.workspace.ID, f.owner.ID
	job, config, historical, check := operationsPostgresFixture(t, f)
	f.must(t, repo.BindCheckPostgres(ctx, ws, actor, check.ID, job.ID))
	_, err := repo.CreateOperationsSource(ctx, ws, actor, OperationsSourceInput{Name: "Postgres status", Kind: "postgres_control", OwnerTeam: "Owner", JobID: job.ID}, operationsTestDigest(f.slug+"-operations"))
	f.must(t, err)
	probe := InventoryTransferRequest{}
	preview, err := repo.TransferInventoryLocal(ctx, f.slug, job.ID, probe)
	f.must(t, err)
	if preview.Enabled || preview.Applied || preview.Revision != 1 || preview.ControlSources != 1 {
		t.Fatal(preview)
	}
	old := operationsTestDigest(f.slug + "-pg")
	in := InventoryTransferRequest{Revision: 1, Apply: true, TokenDigest: operationsTestDigest(f.slug + "-new")}
	expect := func(who int64, req InventoryTransferRequest, expected error) {
		t.Helper()
		_, e := repo.TransferInventory(ctx, ws, who, job.ID, req)
		if !errors.Is(e, expected) {
			t.Fatalf("got %v want %v", e, expected)
		}
	}
	expect(0, in, ErrForbidden)
	expect(f.viewer.ID, in, ErrForbidden)
	expect(actor, in, ErrConflict)
	config.Enabled = true
	job, err = repo.UpdateManagedPostgresJob(ctx, ws, actor, job.ID, 1, config)
	f.must(t, err)
	expect(actor, in, ErrConflict)
	in.Revision = job.Managed.Revision
	expect(actor, InventoryTransferRequest{Revision: in.Revision, Apply: true, TokenDigest: old}, ErrConflict)
	expect(actor, InventoryTransferRequest{Revision: in.Revision, Apply: true}, ErrInvalid)
	_, err = f.pool.Exec(ctx, `UPDATE plume.managed_postgres_jobs SET lease_id='busy',lease_until=now()+interval '30 seconds' WHERE job_id=$1`, job.ID)
	f.must(t, err)
	expect(actor, in, ErrConflict)
	_, err = f.pool.Exec(ctx, `UPDATE plume.managed_postgres_jobs SET lease_id=NULL,lease_until=NULL WHERE job_id=$1`, job.ID)
	f.must(t, err)
	_, err = repo.TransferInventory(ctx, ws+987654, actor, job.ID, in)
	if err == nil {
		t.Fatal("wrong tenant")
	}
	before, err := repo.GetAssetClassification(ctx, ws, actor, historical.ID)
	f.must(t, err)
	if before.Collection == nil || before.Collection.Kind != "managed" || before.Collection.JobID != job.ID {
		t.Fatalf("managed binding missing: %+v", before.Collection)
	}
	moved, err := repo.TransferInventory(ctx, ws, actor, job.ID, in)
	f.must(t, err)
	if !moved.Applied || moved.Source != preview.Source || moved.IntervalMinutes != config.IntervalMinutes {
		t.Fatal(moved)
	}
	after, err := repo.GetAssetClassification(ctx, ws, f.viewer.ID, historical.ID)
	f.must(t, err)
	if after.Collection == nil || after.Collection.Kind != "inventory" || after.Collection.State != "inventory_only" || after.Automatic != nil || after.Collection.SourceID != 0 {
		t.Fatalf("inventory mistaken for discovery: %+v", after.Collection)
	}
	if before.Automatic != nil && (after.InventorySnapshot == nil || !after.InventorySnapshot.Stale) {
		t.Fatal("archived result lost or treated as current")
	}
	expect(actor, in, ErrNotFound)
	cmd, err := repo.ClaimPostgresControl(ctx, operationsTestDigest(f.slug+"-operations"), "retired-claim")
	f.want(t, err, ErrControlRetired)
	if cmd != nil {
		t.Fatal("retired source received a command")
	}
	_, err = repo.ClaimPostgresControl(ctx, in.TokenDigest, "unrelated-claim")
	f.want(t, err, ErrAutomationUnauthorized)
	var ok bool
	f.must(t, f.pool.QueryRow(ctx, `SELECT
	  NOT EXISTS(SELECT FROM plume.managed_postgres_jobs WHERE job_id=$1)
	  AND EXISTS(SELECT FROM plume.automation_runs WHERE job_id=$1)
	  AND EXISTS(SELECT FROM plume.postgres_asset_inspections WHERE job_id=$1 AND source_host='' AND source_database='')
	  AND EXISTS(SELECT FROM plume.postgres_check_bindings WHERE job_id=$1 AND source_host='' AND source_database='')
	  AND EXISTS(SELECT FROM plume.operations_sources WHERE workspace_id=$2 AND scope=jsonb_build_object('jobId',$1::bigint))`, job.ID, ws).Scan(&ok))
	if !ok {
		t.Fatal("connections not removed or history damaged")
	}
	jobs, err := repo.ListAutomationJobs(ctx, ws, actor)
	f.must(t, err)
	if len(jobs) != 1 || jobs[0].Managed != nil || jobs[0].LatestRun != nil {
		t.Fatal("old observations presented as current")
	}
	audit, err := repo.GatewayAudit(ctx, ws, actor, 0, 100)
	f.must(t, err)
	found := false
	for _, e := range audit.Items {
		if e.Action == "inventory.customer_bound" {
			found = true
			if strings.Contains(string(e.Payload), in.TokenDigest) || strings.Contains(string(e.Payload), config.Host) {
				t.Fatal("transfer included private information")
			}
		}
	}
	if !found || !audit.Valid {
		t.Fatal("missing transfer event or broken chain")
	}
	run := AutomationDelivery{RunID: "observed", Provider: "postgresql", Source: moved.Source, Digest: operationsTestDigest(f.slug + "-observed"), ObservedAt: time.Now().UTC(), Assets: []CollectedAsset{}}
	_, err = repo.DeliverAutomationRun(ctx, old, run)
	if !errors.Is(err, ErrAutomationUnauthorized) {
		t.Fatal("old credential accepted")
	}
	_, err = repo.DeliverAutomationRun(ctx, in.TokenDigest, run)
	f.must(t, err)
	status, err := repo.AutomationStatus(ctx, ws, actor)
	f.must(t, err)
	if ch := status.Channels[4]; ch.Kind != "operations" || ch.Total != 1 || ch.Paused != 1 || ch.Attention != 0 {
		t.Fatal("retired control must remain inactive", ch)
	}
	if status.Channels[1].Healthy != 1 {
		t.Fatal("new receipt not recognized", status.Channels[1])
	}
}
