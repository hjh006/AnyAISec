package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// The first minute straddles the exact rolling cut-off. Read only that
// fraction from the three indexed sources. Group the remaining minute
// counters once, rolling any accepted clock skew into the latest slot.
// Neither the trigger nor these summaries can authorize a response.
func readDefenseWindow(ctx context.Context, tx pgx.Tx, ws int64, out *DefenseOverview) error {
	start := out.AsOf.UTC().Add(-24 * time.Hour)
	first := start.Truncate(time.Minute)
	next := first.Add(time.Minute)
	rows, e := tx.Query(ctx, `WITH bucket AS (
 SELECT minute_at,observations,hits,blocked,reported,repairs
 FROM plume.ai_defense_minutes WHERE workspace_id=$1 AND minute_at>=$3
 UNION ALL
 SELECT $2::timestamptz,
     (SELECT count(*) FROM plume.ai_observations WHERE workspace_id=$1 AND observed_at>$2 AND observed_at<$3),
     count(*),count(*) FILTER(WHERE outcome='blocked'),count(*) FILTER(WHERE outcome='reported_denied'),
     (SELECT count(*) FROM plume.ai_defense_actions WHERE workspace_id=$1 AND occurred_at>$2 AND occurred_at<$3
       AND action IN ('repair_input','repair_output','repair_both'))
 FROM plume.ai_defense_evidence WHERE workspace_id=$1 AND observed_at>$2 AND observed_at<$3
 )
 SELECT least(23,floor(extract(epoch FROM minute_at-$4::timestamptz)/3600))::int,
        sum(observations)::bigint,sum(hits)::bigint,sum(blocked)::bigint,sum(reported)::bigint,sum(repairs)::bigint
 FROM bucket GROUP BY 1`, ws, start, next, first)
	if e != nil {
		return e
	}
	defer rows.Close()
	out.Trend = make([]DefenseHour, 24)
	for i := range out.Trend {
		out.Trend[i].At = first.Add(time.Duration(i) * time.Hour)
	}
	m := &out.Metrics
	for rows.Next() {
		var slot int
		var observations, hits, blocked, reported, repairs int64
		if e = rows.Scan(&slot, &observations, &hits, &blocked, &reported, &repairs); e != nil {
			return e
		}
		out.Trend[slot].Hits += hits
		out.Trend[slot].Blocked += blocked
		m.Blocked += blocked
		m.ReportedDenied += reported
		m.Observations += observations
		m.Repairs += repairs
		m.Alerts += hits
	}
	return rows.Err()
}
