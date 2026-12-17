package store

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

func discoveryAgentFailure(code string) bool {
	switch code {
	case "collection_failed", "collection_timeout", "rules_unavailable", "configuration_required", "scope_denied", "upstream_stale", "result_limit":
		return true
	}
	return false
}

// Coalesce multiple publications, including ones made during a test or a scan.
// Never resume a paused source or expand the scope of an authorization.
func queueDiscoveryRuleRefresh(ctx context.Context, tx pgx.Tx, ws int64) error {
	rows, e := tx.Query(ctx, `SELECT id,schedule,next_run_at,statement_timestamp() FROM plume.discovery_sources
        WHERE workspace_id=$1 AND enabled AND NOT rules_pending ORDER BY id FOR UPDATE`, ws)
	if e != nil {
		return e
	}
	defer rows.Close()
	var ids []int64
	var starts []time.Time
	for rows.Next() {
		var id int64
		var schedule DiscoverySchedule
		var next, now time.Time
		if e = rows.Scan(&id, &schedule, &next, &now); e != nil {
			return e
		}
		calendar, e := schedule.normalize()
		if e == nil && schedule.RuleChanges == "automatic" {
			next = calendar.next(now)
		}
		ids = append(ids, id)
		starts = append(starts, next)
	}
	if e = rows.Err(); e != nil || len(ids) == 0 {
		return e
	}
	_, e = tx.Exec(ctx, `UPDATE plume.discovery_sources d SET file_offset=0,rules_pending=true,next_run_at=t.due
        FROM unnest($2::bigint[],$3::timestamptz[]) AS t(id,due)
        WHERE d.workspace_id=$1 AND d.id=t.id`, ws, ids, starts)
	if e != nil {
		return e
	}
	return queueAffectedAssessments(ctx, tx, ws, ids, nil)
}

// Called with the source locked. The catalog, receipt and timer move together.
// Test failures invalidate evidence. Neither a failed nor a successful test
// may delay the scheduled collection or count as a successful observation.
func finishDiscovery(ctx context.Context, tx pgx.Tx, ws, actor int64, source DiscoverySource, mode string, in DiscoverySubmission) (DiscoveryRun, error) {
	var out DiscoveryRun
	calendar, e := source.Schedule.normalize()
	if e != nil {
		return out, e
	}
	coverage, _ := json.Marshal(in.Result.Coverage)
	var id int64
	var recorded time.Time
	e = tx.QueryRow(ctx, `INSERT INTO plume.discovery_runs(workspace_id,source_id,source_revision,run_ref,mode,status,error_code,observed_at,coverage,payload_digest,trigger_kind,collection_started_at,classification_rules)
        SELECT $1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,ds.lease_until-interval '2 minutes',
               CASE WHEN $5='collect' AND $6='success' THEN
                   (SELECT jsonb_agg(jsonb_build_object('key',r.value->'key','version',r.value->'version') ORDER BY r.value->>'key')
                    FROM jsonb_array_elements(ds.lease_rules) r)
               END
        FROM plume.discovery_sources ds WHERE ds.workspace_id=$1 AND ds.id=$2 RETURNING id,created_at`,
		ws, source.ID, source.Revision, in.RunRef, mode, in.Status, in.ErrorCode, in.ObservedAt, coverage, discoveryDigest(in), source.LeaseTrigger).Scan(&id, &recorded)
	if e != nil {
		return out, e
	}
	offset := source.FileOffset
	if mode == "collect" && in.Status == "success" {
		var cycle *int64
		partial := false
		var stats DiscoveryChanges
		if source.Provider == "local_files" {
			start := id
			stats.CoverageLimited = slices.Contains(in.Result.Coverage.Warnings, "file_walk_limit") || slices.Contains(in.Result.Coverage.Warnings, "file_read_error")
			for _, file := range in.Result.Files {
				switch file.Coverage.Status {
				case "partial":
					stats.PartialFiles++
				case "unknown":
					stats.UnknownFiles++
				}
			}
			stats.CoverageLimited = stats.CoverageLimited || stats.PartialFiles+stats.UnknownFiles > 0
			offset = 0
			if source.FileOffset > 0 && slices.Contains(in.Result.Coverage.Warnings, "file_batch_resumed") {
				// Only the server's current cursor may extend a previous cycle.
				var priorLimited bool
				e = tx.QueryRow(ctx, `SELECT file_cycle_id,coalesce(changes->>'coverageLimited'='true',false) FROM plume.discovery_runs WHERE workspace_id=$1 AND source_id=$2 AND source_revision=$3 AND id<$4 AND file_cycle_id IS NOT NULL ORDER BY id DESC LIMIT 1`, ws, source.ID, source.Revision, id).Scan(&start, &priorLimited)
				stats.CoverageLimited = stats.CoverageLimited || priorLimited
				if e != nil {
					return out, e
				}
				offset = source.FileOffset
			}
			cycle = &start
			if offset < 9900 && len(in.Result.Files) == 100 && slices.Contains(in.Result.Coverage.Warnings, "file_batch_continues") {
				offset += 100
				partial = true
			} else {
				offset = 0
			}
			partial = partial || stats.CoverageLimited
		}
		if e = saveDiscoveryCatalog(ctx, tx, ws, actor, source, id, in); e != nil {
			return out, e
		}
		if e = recordDiscoveryChanges(ctx, tx, ws, source, id, cycle, partial, stats); e != nil {
			return out, e
		}
	}
	failures, next := source.ConsecutiveFailures, source.NextRunAt
	if mode == "collect" {
		if in.Status == "success" {
			failures = 0
		} else if in.ErrorCode != "rules_changed" {
			failures = min(failures+1, 1000000)
		}
		due := recorded.Add(source.Schedule.delay(source.IntervalMinutes, failures, source.ID))
		if offset > 0 && in.Status == "success" && source.Schedule.FileBatches == "automatic" {
			// Continue a bounded scan promptly. Each start still needs a new
			// lease and must be inside the owner's processing window.
			due = recorded.Add(30 * time.Second)
		}
		if source.RulesPending && source.Schedule.RuleChanges == "automatic" && in.ErrorCode == "rules_changed" {
			due = recorded
		}
		next = calendar.next(due)
	}
	_, e = tx.Exec(ctx, `UPDATE plume.discovery_sources SET latest_run_id=CASE WHEN $3='collect' OR $7 THEN $2 ELSE latest_run_id END,
        lease_id=NULL,lease_until=NULL,lease_revision=NULL,requested_mode=NULL,lease_rules='[]',
        worker_retry_at=NULL,worker_failures=0,next_run_at=$4,consecutive_failures=$5,file_offset=$6,rules_pending=rules_pending AND ($3='test' OR $8) WHERE id=$1`, source.ID, id, mode, next, failures, offset, in.Status == "error", in.ErrorCode == "rules_changed")
	if e != nil {
		return out, e
	}
	if mode == "collect" || in.Status == "error" {
		if e = queueAssessmentRefresh(ctx, tx, ws, source.ID, nil); e != nil {
			return out, e
		}
		if e = captureDataFlowSnapshot(ctx, tx, ws, actor, "discovery"); e != nil {
			return out, e
		}
	}
	if e = projectDiscoveryCoverage(ctx, tx, ws, source.ID, id, mode, in.Status, in.ErrorCode, recorded); e != nil {
		return out, e
	}
	return readDiscoveryRun(ctx, tx, ws, source.ID, id)
}

// ExpireDiscoveryClaims records timeouts even when the customer node is offline.
// One transaction per lease keeps the lock local to a source and prevents two
// server instances from issuing duplicate timeout receipts.
func (s *Store) ExpireDiscoveryClaims(ctx context.Context, limit int) (int, error) {
	return s.runDue(ctx, limit, 100, pgx.ReadCommitted, "discovery_sources", `SELECT ds.workspace_id,ds.id,ds.created_by FROM plume.discovery_sources ds
        JOIN plume.memberships m ON m.workspace_id=ds.workspace_id AND m.user_id=ds.created_by AND m.role='owner'
        WHERE ds.enabled AND ds.lease_id IS NOT NULL AND ds.lease_until<=statement_timestamp()
        AND (ds.worker_retry_at IS NULL OR ds.worker_retry_at<=statement_timestamp())
        ORDER BY ds.lease_until,ds.id FOR SHARE OF m SKIP LOCKED FOR UPDATE OF ds SKIP LOCKED LIMIT 1`,
		func(tx pgx.Tx, ws, id, actor int64) error {
			source, _, e := scanDiscoverySource(tx.QueryRow(ctx, discoverySourceSelect+` AND id=$2`, ws, id))
			if e != nil {
				return e
			}
			in := DiscoverySubmission{Status: "error", ErrorCode: "collection_timeout", Revision: source.Revision, SourceID: id}
			var mode string
			e = tx.QueryRow(ctx, `SELECT lease_id,lease_until,coalesce(requested_mode,'collect')
                FROM plume.discovery_sources WHERE workspace_id=$1 AND id=$2`, ws, id).Scan(&in.RunRef, &in.ObservedAt, &mode)
			if e != nil {
				return e
			}
			_, e = finishDiscovery(ctx, tx, ws, actor, source, mode, in)
			return e
		})
}
