package store

import (
	"context"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/datasafety"
	"github.com/jackc/pgx/v5"
)

type TransferStep struct {
	ID          int64     `json:"id"`
	SourceID    int64     `json:"sourceId"`
	Channel     string    `json:"channel"`
	Operation   string    `json:"operation"`
	Capture     string    `json:"capture"`
	Enforcement string    `json:"enforcement"`
	Stage       string    `json:"stage,omitempty"`
	Categories  []string  `json:"categories"`
	At          time.Time `json:"at"`
	Current     bool      `json:"current"`
	Risk        bool      `json:"risk"`
}
type TransferTrail struct {
	DomainID          int64          `json:"domainId"`
	Anchor            int64          `json:"anchor"`
	Steps             []TransferStep `json:"steps"`
	Channels          []string       `json:"channels"`
	Status            string         `json:"status"`
	Truncated         bool           `json:"truncated"`
	Blocked           int            `json:"blocked"`
	Unknown           int            `json:"unknown"`
	Risk              int            `json:"risk"`
	ReportedCompleted int            `json:"reportedCompleted"`
}
type TransferReview struct {
	Domains   []TransferDomain `json:"domains"`
	Sources   []int64          `json:"sources"`
	Trails    []TransferTrail  `json:"trails"`
	Truncated bool             `json:"truncated"`
}

const transferLimit = 64

// The grouping key is never sent to users or external incident channels.
// Serialize only a single trace. The source credential and its owner were
// checked and locked by operationsSourceActor in this transaction.
func recordTransfer(ctx context.Context, tx pgx.Tx, ws int64, event OperationsSecurityEvent, ref datasafety.TransferReference) (bool, error) {
	var domain int64
	e := tx.QueryRow(ctx, `SELECT d.id FROM plume.transfer_domains d JOIN plume.workspaces w ON w.id=d.workspace_id
 WHERE d.workspace_id=$1 AND d.key_ref=substr($2::text,5) AND $3=ANY(d.source_ids) AND d.revoked_at IS NULL
 AND d.created_at<=$4 AND d.expires_at>$4 AND d.expires_at>now() AND $4::timestamptz>now()-w.result_retention_days*interval '24 hours'
 AND `+activeTransferOwner+` FOR SHARE OF d`, ws, ref.KeyRef, event.SourceID, event.ObservedAt).Scan(&domain)
	if e == pgx.ErrNoRows {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	digest := assessmentDigest([]any{"transfer-v1", ws, domain, ref.TraceRef})
	if _, e = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,41983))`, digest); e != nil {
		return false, e
	}
	if _, e = tx.Exec(ctx, `INSERT INTO plume.transfer_observations(workspace_id,domain_id,event_id,correlation,content_ref,observed_at) VALUES($1,$2,$3,$4,$5,$6)`, ws, domain, event.ID, digest, ref.ContentRef, event.ObservedAt); e != nil {
		return false, e
	}
	trails, _, e := readTransferTrails(ctx, tx, ws, event.ID)
	if e != nil {
		return false, e
	}
	if len(trails) == 0 {
		return true, nil
	}
	t := trails[0]
	// Unknown, incomplete, conflicting and single-channel evidence cannot
	// establish an egress chain. Existing source risk alerts remain independent.
	if t.Status == "correlated" && t.Risk > 0 {
		priority := 2
		if t.ReportedCompleted > 0 || t.Unknown > 0 {
			priority = 1
		}
		e = openSecurityWork(ctx, tx, ws, 0, []workSignal{{Kind: "transfer", Signal: "cross_channel_risk", Target: digest, SourceID: t.Anchor, Priority: priority}})
	}
	return true, e
}

const recentTraces = `WITH recent AS (
 SELECT o.domain_id,o.correlation,o.event_id FROM plume.transfer_observations o JOIN plume.workspaces w ON w.id=o.workspace_id
 WHERE o.workspace_id=$1 AND ($2::bigint=0 OR o.event_id=$2)
 AND o.observed_at>now()-w.result_retention_days*interval '24 hours'
 AND ($2<>0 OR o.observed_at>=now()-interval '24 hours') ORDER BY o.event_id DESC LIMIT 1001
), picked AS (
 SELECT domain_id,correlation,max(event_id) AS anchor,(SELECT count(*)>1000 FROM recent) AS limited FROM (SELECT * FROM recent ORDER BY event_id DESC LIMIT 1000) sampled
 GROUP BY domain_id,correlation ORDER BY anchor DESC LIMIT 51
)
SELECT d.id,p.anchor,p.limited,o.event_id,e.source_id,o.observed_at,o.content_ref,e.metadata->'dataContext',e.metadata->>'outcome',
 (d.revoked_at IS NULL AND d.expires_at>now() AND ` + activeTransferOwner + ` AND ` + activeTransferSource + ` AND e.source_id=ANY(d.source_ids))
 FROM picked p JOIN plume.transfer_domains d ON d.id=p.domain_id AND d.workspace_id=$1 JOIN plume.workspaces w ON w.id=d.workspace_id
 CROSS JOIN LATERAL (
  SELECT r.event_id,r.content_ref,r.observed_at FROM plume.transfer_observations r
  WHERE r.workspace_id=$1 AND r.domain_id=p.domain_id AND r.correlation=p.correlation AND r.observed_at>now()-w.result_retention_days*interval '24 hours'
  ORDER BY r.event_id DESC LIMIT 65
 ) o
 JOIN plume.operations_security_events e ON e.workspace_id=$1 AND e.id=o.event_id AND e.observed_at=o.observed_at
 JOIN plume.operations_sources s ON s.workspace_id=e.workspace_id AND s.id=e.source_id
 ORDER BY p.anchor DESC,o.observed_at,o.event_id`

func readTransferTrails(ctx context.Context, tx pgx.Tx, ws, event int64) ([]TransferTrail, bool, error) {
	rows, e := tx.Query(ctx, recentTraces, ws, event)
	if e != nil {
		return nil, false, e
	}
	defer rows.Close()
	out := []TransferTrail{}
	var group int64
	limited := false
	var object string
	for rows.Next() {
		var d, anchor int64
		var hit bool
		var content, outcome string
		var step TransferStep
		var c datasafety.Context
		if e = rows.Scan(&d, &anchor, &hit, &step.ID, &step.SourceID, &step.At, &content, &c, &outcome, &step.Current); e != nil {
			return nil, false, e
		}
		if c.Validate() != nil {
			return nil, false, ErrConflict
		}
		limited = limited || hit
		if anchor != group {
			if len(out) == 50 {
				limited = true
				break
			}
			group, object = anchor, content
			out = append(out, TransferTrail{DomainID: d, Channels: []string{}, Status: "correlated"})
		}
		t := &out[len(out)-1]
		if len(t.Steps) == transferLimit {
			t.Truncated = true
			t.Status = "truncated"
			continue
		}
		if content != object {
			t.Status = "content_conflict"
		}
		step.At = step.At.UTC()
		step.Channel, step.Operation, step.Capture, step.Enforcement, step.Categories = c.Channel, c.Operation, c.Capture, c.Enforcement, c.Categories
		if c.Endpoint != nil {
			step.Stage = c.Endpoint.Stage
		}
		step.Risk = outcome == "observed" && len(c.Categories) > 0
		if step.Risk {
			t.Risk++
		}
		if c.Enforcement == "blocked" {
			t.Blocked++
		}
		if c.Enforcement == "failed" || c.Enforcement == "unknown" {
			t.Unknown++
		}
		if step.Stage == "completed" && c.Enforcement == "allowed" {
			t.ReportedCompleted++
		}
		t.Anchor = max(t.Anchor, step.ID)
		t.Steps = append(t.Steps, step)
		if !slices.Contains(t.Channels, c.Channel) {
			t.Channels = append(t.Channels, c.Channel)
		}
	}
	if e = rows.Err(); e != nil {
		return nil, false, e
	}
	for idx := range out {
		t := &out[idx]
		if t.Status != "correlated" {
			continue
		}
		switch {
		case slices.ContainsFunc(t.Steps, func(p TransferStep) bool { return !p.Current }):
			t.Status = "historical"
		case t.Steps[len(t.Steps)-1].At.Sub(t.Steps[0].At) > 30*time.Minute:
			t.Status = "time_conflict"
		case slices.ContainsFunc(t.Steps, func(p TransferStep) bool {
			return p.Capture != "complete" || p.Enforcement == "failed" || p.Enforcement == "unknown"
		}):
			t.Status = "incomplete"
		case len(t.Channels) < 2:
			t.Status = "single_channel"
		}
	}
	return out, limited, nil
}

func (s *Store) TransferReview(ctx context.Context, ws, actor, event int64) (out TransferReview, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		var e error
		if event == 0 {
			out.Domains, e = readTransferDomains(ctx, tx, ws)
			if e != nil {
				return e
			}
			rows, e := tx.Query(ctx, `SELECT s.id FROM plume.operations_sources s WHERE s.workspace_id=$1 AND `+activeTransferSource+` ORDER BY s.id LIMIT 500`, ws)
			if e != nil {
				return e
			}
			out.Sources, e = pgx.CollectRows(rows, pgx.RowTo[int64])
			if e != nil {
				return e
			}
		} else {
			out.Sources = []int64{}
			out.Domains = []TransferDomain{}
		}
		out.Trails, out.Truncated, e = readTransferTrails(ctx, tx, ws, event)
		if e == nil && event != 0 && len(out.Trails) == 0 {
			return ErrNotFound
		}
		return e
	})
	if err != nil {
		return TransferReview{}, storeError(err)
	}
	return out, nil
}
