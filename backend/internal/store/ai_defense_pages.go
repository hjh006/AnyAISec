package store

import (
	"context"
	"math"
	"slices"

	"github.com/jackc/pgx/v5"
)

// Positions are exclusive server-generated row IDs, never a grant. Each
// request rechecks membership, the workspace, retention and the full filter.
type DefensePageFilter struct {
	Before   int64
	SourceID int64
	Limit    int
	Facet    string
}
type DefensePage[T any] struct {
	Items      []T   `json:"items"`
	NextBefore int64 `json:"nextBefore,omitempty"`
}

func (f *DefensePageFilter) valid(allowed ...string) bool {
	if f.Before == 0 {
		f.Before = math.MaxInt64
	}
	return f.Before > 0 && f.Limit > 0 && f.Limit <= 100 && f.SourceID >= 0 && (f.Facet == "" || f.Facet == "all" || slices.Contains(allowed, f.Facet))
}
func (s *Store) DefenseObservations(ctx context.Context, ws, actor int64, f DefensePageFilter) (out DefensePage[DefenseObservation], err error) {
	if !f.valid("metadata", "absent", "limited", "sampled", "knowledge_scan", "risk", "linked") {
		return out, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, defenseRead, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		// Apply filters before seeking to avoid misleading "empty" origin
		// selections when a noisy second source owns the newest records.
		var e error
		out.Items, e = listDefenseRows[DefenseObservation](ctx, tx, `SELECT `+defenseObservationColumns+`
            FROM plume.ai_observations o WHERE o.workspace_id=$1 AND o.id<$2
            AND observed_at>statement_timestamp()-interval '7 days'
            AND ($3::bigint=0 OR o.source_id=$3)
            AND ($4 IN ('','all') OR o.event->>'inspection'=$4
                OR ($4='knowledge_scan' AND o.event->>'operation'='knowledge_scan')
                OR ($4='linked' AND o.trace_ref IS NOT NULL)
                OR ($4='risk' AND (o.event->>'signal'<>'none' OR o.event->>'contextRisk'='true'
                    OR o.event->>'outcome' IN ('denied','error') OR jsonb_array_length(o.event->'categories')>0)))
            ORDER BY o.id DESC LIMIT $5`, ws, f.Before, f.SourceID, f.Facet, f.Limit+1)
		if e != nil {
			return e
		}
		if len(out.Items) > f.Limit {
			out.Items = out.Items[:f.Limit]
			out.NextBefore = out.Items[f.Limit-1].ID
		}
		return nil
	})
	return out, storeError(err)
}

func (s *Store) DefenseActions(ctx context.Context, ws, actor int64, f DefensePageFilter) (out DefensePage[DefenseAction], err error) {
	if !f.valid("system", "human", "repair", "hold") || f.SourceID != 0 {
		return out, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, defenseRead, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		var e error
		out.Items, e = listDefenseRows[DefenseAction](ctx, tx, `SELECT id,coalesce(case_id,0),credential_id,actor_id,policy_revision,action,occurred_at,until_at
         FROM plume.ai_defense_actions WHERE workspace_id=$1 AND id<$2 AND occurred_at>statement_timestamp()-interval '90 days'
         AND ($3 IN ('','all') OR ($3='system' AND actor_id=0) OR ($3='human' AND actor_id<>0)
         OR ($3='repair' AND action IN ('repair_input','repair_output','repair_both'))
         OR ($3='hold' AND action IN ('release','manual_hold','automatic_hold','expired')))
         ORDER BY id DESC LIMIT $4`, ws, f.Before, f.Facet, f.Limit+1)
		if e != nil {
			return e
		}
		if len(out.Items) > f.Limit {
			out.Items = out.Items[:f.Limit]
			out.NextBefore = out.Items[f.Limit-1].ID
		}
		return nil
	})
	return out, storeError(err)
}
