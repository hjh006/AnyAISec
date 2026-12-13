package store

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"time"

	"github.com/jackc/pgx/v5"
)

type DiscoveryTarget struct {
	ID       int64 `json:"id"`
	Revision int64 `json:"revision"`
}

// Omitted fields preserve the individual source policy, including windows.
// Neither a nil window nor a missing flag can broaden an approved time range.
type DiscoverySettings struct {
	Enabled         *bool            `json:"enabled,omitempty"`
	IntervalMinutes *int             `json:"intervalMinutes,omitempty"`
	Window          *DiscoveryWindow `json:"window,omitempty"`
	ClearWindow     bool             `json:"clearWindow,omitempty"`
	Retry           *string          `json:"retry,omitempty"`
	RuleChanges     *string          `json:"ruleChanges,omitempty"`
	FileScan        *string          `json:"fileScan,omitempty"`
	FileBatches     *string          `json:"fileBatches,omitempty"`
}

var ErrDiscoveryInProgress = errors.New("discovery source has pending work")

type DiscoveryBatch struct {
	CancelPending bool              `json:"cancelPending"`
	Targets       []DiscoveryTarget `json:"targets"`
	Changes       DiscoverySettings `json:"changes"`
	Apply         bool              `json:"apply"`
}

type DiscoveryImpact struct {
	DiscoveryTarget
	Changed        bool          `json:"changed"`
	Enabled        bool          `json:"enabled"`
	RestartsCycle  bool          `json:"restartsCycle"`
	CancelsPending bool          `json:"cancelsPending"`
	Plan           DiscoveryPlan `json:"plan"`
}

type DiscoveryBatchResult struct {
	Applied bool              `json:"applied"`
	Changed int               `json:"changed"`
	Items   []DiscoveryImpact `json:"items"`
}

func (p DiscoverySettings) impact(s DiscoverySource, now time.Time) (DiscoveryImpact, error) {
	out := DiscoveryImpact{DiscoveryTarget: DiscoveryTarget{s.ID, s.Revision}, Enabled: s.Enabled}
	if p == (DiscoverySettings{}) || p.ClearWindow && p.Window != nil || s.Schedule == nil ||
		s.Provider != "local_files" && (p.FileScan != nil || p.FileBatches != nil) {
		return out, ErrInvalid
	}
	plan, minutes := *s.Schedule, s.IntervalMinutes
	if p.IntervalMinutes != nil {
		minutes = *p.IntervalMinutes
	}
	if p.Enabled != nil {
		out.Enabled = *p.Enabled
	}
	if out.Enabled && !s.OwnerActive {
		return out, ErrForbidden
	}
	if p.Window != nil || p.ClearWindow {
		plan.Window = p.Window
	}
	for _, v := range []struct{ src, dst *string }{
		{p.Retry, &plan.Retry}, {p.RuleChanges, &plan.RuleChanges}, {p.FileScan, &plan.FileScan}, {p.FileBatches, &plan.FileBatches},
	} {
		if v.src != nil {
			if *v.src == "" {
				return out, ErrInvalid
			}
			*v.dst = *v.src
		}
	}
	out.Changed = out.Enabled != s.Enabled || minutes != s.IntervalMinutes || !reflect.DeepEqual(plan, *s.Schedule)
	out.RestartsCycle = out.Changed && out.Enabled
	out.CancelsPending = out.Changed && (s.Queued || s.Running || s.FileOffset > 0)
	if !out.Changed && s.NextRunAt.After(now) && !s.Queued {
		now = s.NextRunAt
	}
	preview, e := PreviewDiscoverySchedule(now, minutes, plan)
	if e != nil {
		return out, e
	}
	out.Plan = preview
	if !out.Enabled {
		out.Plan.Starts = []time.Time{}
	}
	return out, nil
}

// Revision changes fence old leases and receipts. The same reset is applied
// on the full source edit path. A dry run never acquires a source lock.
func (s *Store) PlanDiscoveryBatch(ctx context.Context, ws, actor int64, in DiscoveryBatch) (DiscoveryBatchResult, error) {
	var out DiscoveryBatchResult
	if len(in.Targets) < 1 || len(in.Targets) > 50 {
		return out, ErrInvalid
	}
	ids := make([]int64, 0, len(in.Targets))
	revs := make(map[int64]int64, len(in.Targets))
	for _, t := range in.Targets {
		if t.ID <= 0 || t.Revision <= 0 || revs[t.ID] != 0 {
			return out, ErrInvalid
		}
		ids = append(ids, t.ID)
		revs[t.ID] = t.Revision
	}
	q := discoverySourceSelect + ` AND ds.id=ANY($2::bigint[]) ORDER BY ds.id`
	options := pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}
	if in.Apply {
		q += " FOR UPDATE OF ds"
		options = pgx.TxOptions{}
	}
	err := pgx.BeginTxFunc(ctx, s.pool, options, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, in.Apply)
		if e != nil {
			return e
		}
		if role != "owner" {
			return ErrForbidden
		}
		rows, e := tx.Query(ctx, q, ws, ids)
		if e != nil {
			return e
		}
		defer rows.Close()
		now := time.Now().UTC()
		var changed []int64
		for rows.Next() {
			src, _, e := scanDiscoverySource(rows)
			if e != nil {
				return e
			}
			if revs[src.ID] != src.Revision {
				return ErrConflict
			}
			item, e := in.Changes.impact(src, now)
			if e != nil {
				return e
			}
			if in.Apply && item.CancelsPending && item.Enabled && !in.CancelPending {
				return ErrDiscoveryInProgress
			}
			if item.Changed {
				changed = append(changed, src.ID)
			}
			out.Items = append(out.Items, item)
		}
		if e = rows.Err(); e != nil {
			return e
		}
		if len(out.Items) != len(ids) {
			return ErrConflict
		}
		out.Applied, out.Changed = in.Apply, len(changed)
		if !in.Apply || len(changed) == 0 {
			return nil
		}
		for i := range out.Items {
			v := &out.Items[i]
			if !v.Changed {
				continue
			}
			next := now
			if v.Enabled {
				next = v.Plan.Starts[0]
			}
			e = tx.QueryRow(ctx, `UPDATE plume.discovery_sources SET enabled=$4,interval_minutes=$5,schedule=$6,next_run_at=$7,`+discoveryReset+`
				WHERE workspace_id=$1 AND id=$2 AND revision=$3 RETURNING revision`, ws, v.ID, v.Revision, v.Enabled, v.Plan.IntervalMinutes, v.Plan.Schedule, next).Scan(&v.Revision)
			if e != nil {
				return e
			}
		}
		if e = queueAffectedAssessments(ctx, tx, ws, changed, nil); e != nil {
			return e
		}
		if e = captureDataFlowSnapshot(ctx, tx, ws, actor, "discovery_config"); e != nil {
			return e
		}
		for _, v := range out.Items {
			if !v.Changed {
				continue
			}
			if e = auditDiscoverySettings(ctx, tx, ws, actor, v.DiscoveryTarget, v.Enabled, v.Plan.IntervalMinutes, v.Plan.Schedule); e != nil {
				return e
			}
		}
		return nil
	})
	if err != nil {
		return DiscoveryBatchResult{}, storeError(err)
	}
	return out, nil
}

const discoveryReset = `revision=revision+1,lease_id=NULL,lease_until=NULL,lease_revision=NULL,requested_mode=NULL,
    worker_retry_at=NULL,worker_failures=0,file_offset=0,consecutive_failures=0,rules_pending=false,lease_rules='[]'`

type discoverySettingsAudit struct {
	DiscoveryTarget
	Enabled         bool              `json:"enabled"`
	IntervalMinutes int               `json:"intervalMinutes"`
	Schedule        DiscoverySchedule `json:"schedule"`
}

func auditDiscoverySettings(ctx context.Context, tx pgx.Tx, ws, actor int64, target DiscoveryTarget, enabled bool, minutes int, schedule DiscoverySchedule) error {
	return identityAudit(ctx, tx, ws, actor, "discovery.schedule_changed", "discovery", discoverySettingsAudit{target, enabled, minutes, schedule})
}

func publicDiscoverySettings(event GatewayAuditEvent) GatewayAuditEvent {
	var p discoverySettingsAudit
	if event.Target == "discovery" && json.Unmarshal(event.Payload, &p) == nil && p.ID > 0 && p.Revision > 0 && p.IntervalMinutes >= 1 && p.IntervalMinutes <= 1440 {
		if _, err := p.Schedule.normalize(); err == nil {
			b, _ := json.Marshal(p)
			if string(b) == string(event.Payload) {
				return event
			}
		}
	}
	return withheldGatewayAuditEvent(event)
}
