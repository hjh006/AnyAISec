package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// A job token can maintain its own namespace only. Linking to a platform
// asset by ID is reserved for an interactive, authorized manual import.
func collectCMDB(ctx context.Context, tx pgx.Tx, job AutomationJob, input CMDBImport, run *AutomationRun) error {
	if input.Source != job.Source || !validCMDBResult(input) || input.BatchID != discoveryDigest(input.Records)[:32] {
		return ErrInvalid
	}
	for _, record := range input.Records {
		if record.AssetID != 0 || record.ParentRef == record.SourceRef {
			return ErrInvalid
		}
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1,$2)`, int32(job.workspaceID), int32(0x434d44)); err != nil {
		return err
	}
	var last time.Time
	var batch string
	err := tx.QueryRow(ctx, `SELECT r.observed_at,r.cmdb_batch_id FROM plume.automation_runs r
		JOIN plume.automation_jobs j ON j.id=r.job_id
		WHERE j.workspace_id=$1 AND j.provider='cmdb' AND j.source=$2 AND r.status='success'
		  AND r.cmdb_batch_id IS NOT NULL ORDER BY r.observed_at DESC LIMIT 1`, job.workspaceID, job.Source).Scan(&last, &batch)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	at := run.ObservedAt.Truncate(time.Microsecond)
	if at.Before(last) || time.Since(at) >= 24*time.Hour {
		run.Status, run.Code = "skipped", "stale_observation"
		return nil
	}
	if at.Equal(last) && input.BatchID != batch {
		return ErrConflict
	}
	// A -> B -> A must restore A. Only exact delivery retries use the
	// job/run idempotency ledger. Row comparison suppresses redundant history.
	var summary CMDBImportResult
	if err = mergeCMDB(ctx, tx, job.workspaceID, job.actorID, input, &summary); err != nil {
		return err
	}
	run.cmdbBatch = input.BatchID
	run.CreatedCount, run.ExistingCount = summary.created, summary.Imported-summary.created
	run.CMDBUpdated, run.CMDBConflicts = summary.updated, summary.Conflicts
	return nil
}
