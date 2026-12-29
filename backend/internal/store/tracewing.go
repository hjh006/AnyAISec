package store

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/aidranalysis"
	"github.com/jackc/pgx/v5"
)

type TracewingDashboard struct {
	AIDRWindow
	Cases        []TracewingCase `json:"cases"`
	CasesLimited bool            `json:"casesLimited"`
	Automation   TracewingPlan   `json:"automation"`
	CanOperate   bool            `json:"canOperate"`
	CanConfigure bool            `json:"canConfigure"`
}

// The control checks work even in a workspace without any collectors. The
// runtime feed is read directly, without requiring an AIDR session or policy.
func tracewingWindow(ctx context.Context, tx pgx.Tx, ws int64, hours int) (AIDRWindow, error) {
	v, e := runtimeEvidenceWindow(ctx, tx, ws, hours)
	if e != nil {
		return v, e
	}
	controls, findings, e := tracewingAudit(ctx, tx, ws, v.GeneratedAt)
	if e != nil {
		return v, e
	}
	for _, ev := range controls {
		v.Events = append(v.Events, AIDREvent{Event: ev})
	}
	// Preserve room for transfers from AIDR even in a large catalog.
	// The worker receives all findings before dashboard pagination.
	v.Findings = append(v.Findings, findings...)
	if v.Findings == nil {
		v.Findings = make([]aidranalysis.Finding, 0)
	}
	return v, nil
}

func (s *Store) Tracewing(ctx context.Context, ws, actor int64, hours int) (v TracewingDashboard, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, defenseRead, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, false)
		if e != nil {
			return e
		}
		v.CanOperate, v.CanConfigure = checkEditor(role), role == "owner"
		if v.AIDRWindow, e = tracewingWindow(ctx, tx, ws, hours); e != nil {
			return e
		}
		if v.Automation, e = readTracewingPlan(ctx, tx, ws); e != nil {
			return e
		}
		if v.Cases, e = readTracewingCases(ctx, tx, ws); e != nil {
			return e
		}
		if len(v.Cases) > 100 {
			v.Cases = v.Cases[:100]
			v.CasesLimited = true
		}
		// Keep all current catalog results. Only the runtime feed is capped.
		runtime := 0
		v.Findings = slices.DeleteFunc(v.Findings, func(f aidranalysis.Finding) bool {
			if len(f.Evidence) > 0 && strings.HasPrefix(f.Evidence[0], "control:") {
				return false
			}
			runtime++
			if runtime > 200 {
				v.Truncated = true
				return true
			}
			return false
		})
		slices.SortStableFunc(v.Findings, func(a, b aidranalysis.Finding) int {
			return cmp.Or(cmp.Compare(a.Severity, b.Severity), b.At.Compare(a.At), cmp.Compare(a.Key, b.Key))
		})
		return nil
	})
	return v, storeError(err)
}
