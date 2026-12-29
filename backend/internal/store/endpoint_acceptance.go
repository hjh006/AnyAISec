package store

import (
	"context"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/datasafety"
	"github.com/jackc/pgx/v5"
)

// EndpointAcceptance separates advertised capabilities, loaded policies,
// terminal operations and synthetic tests. Each requires independent evidence.
type EndpointAcceptance struct {
	Device             EndpointDevice          `json:"device"`
	AsOf               time.Time               `json:"asOf"`
	Rows               []EndpointAcceptanceRow `json:"rows"`
	BrowserSuiteDigest string                  `json:"browserSuiteDigest"`
	Browser            []BrowserTrialRecord    `json:"browser"`
	Truncated          bool                    `json:"truncated"`
	OtherPolicyEvents  int                     `json:"otherPolicyEvents"`
}
type EndpointAcceptanceRow struct {
	Channel         string `json:"channel"`
	Scope           string `json:"scope"`
	Support         string `json:"support"`
	PolicyID        int64  `json:"policyId,omitempty"`
	Revision        int64  `json:"revision,omitempty"`
	Mode            string `json:"mode,omitempty"`
	Status          string `json:"status,omitempty"`
	Deployment      string `json:"deployment,omitempty"`
	Current         bool   `json:"current"`
	Expired         bool   `json:"expired"`
	Receipts        int64  `json:"receipts"`
	LoadReceipts    int64  `json:"loadReceipts"`
	Functional      int64  `json:"functional"`
	Rollbacks       int64  `json:"rollbacks"`
	ReceiptFailures int64  `json:"receiptFailures"`
	Observations    int    `json:"observations"`
	Blocked         int    `json:"blocked"`
	Completed       int    `json:"completed"`
	Failed          int    `json:"failed"`
	Unknown         int    `json:"unknown"`
	Conflicts       int    `json:"conflicts"`
	Replayed        int    `json:"replayed"`
	Delayed         int    `json:"delayed"`
	Historical      int    `json:"historical"`
	AfterChange     int    `json:"afterChange"`
	EmailBlocked    int    `json:"emailBlocked"`
	PlainCompleted  int    `json:"plainCompleted"`
	OtherBuild      int    `json:"otherBuild"`
	FixturePair     bool   `json:"fixturePair"`
}

type endpointAttempt struct {
	observed, blocked, completed, failed, unknown int
	fixture, build                                string
	mismatch                                      bool
}

func (a *endpointAttempt) add(c datasafety.Context) {
	e := c.Endpoint
	if a.observed+a.blocked+a.completed+a.failed+a.unknown == 0 {
		a.fixture = e.Fixture
		a.build = e.OSVersion
	} else if a.fixture != e.Fixture || a.build != e.OSVersion {
		a.mismatch = true
	}
	switch {
	case e.Stage == "observed" && c.Enforcement == "observed":
		a.observed++
	case e.Stage == "preflight" && c.Enforcement == "blocked":
		a.blocked++
	case e.Stage == "completed" && c.Enforcement == "allowed":
		a.completed++
	case e.Stage == "post_action" && c.Enforcement == "failed":
		a.failed++
	default:
		a.unknown++
	}
}

func (r *EndpointAcceptanceRow) applyAttempt(a endpointAttempt, d EndpointDevice) {
	r.Observations += a.observed
	matches := a.fixture != "" && d.OS == "windows" && a.build != "" && a.build == d.OSVersion
	if a.fixture != "" && !matches {
		r.OtherBuild++
	}
	switch {
	case a.mismatch || a.blocked+a.completed+a.failed+a.unknown > 1 || a.observed > 1 || a.blocked > 0 && a.observed > 0:
		r.Conflicts++
	case a.blocked == 1:
		r.Blocked++
		if matches && a.fixture == "email" {
			r.EmailBlocked++
		}
	case a.observed == 0 || a.unknown != 0:
		r.Unknown++
	case r.Scope == "observation":
	// Passive observations have no terminal completion or block.
	case a.completed == 1:
		r.Completed++
		if matches && a.fixture == "plain" {
			r.PlainCompleted++
		}
	case a.failed == 1:
		r.Failed++
	default:
		r.Unknown++
	}
}

func readAcceptanceReceipts(ctx context.Context, tx pgx.Tx, ws int64, r *EndpointAcceptanceRow) error {
	if err := tx.QueryRow(ctx, `SELECT count(*),
 count(*) FILTER (WHERE receipt->>'status' IN ('applied','loaded') AND coalesce(receipt->>'phase','')=''),
 count(*) FILTER (WHERE receipt->>'phase'='functional_verified'),
 count(*) FILTER (WHERE receipt->>'phase'='rolled_back'),
 count(*) FILTER (WHERE receipt->>'status' IN ('failed','unsupported') OR receipt->>'phase' IN ('failed','conflict'))
 FROM plume.endpoint_channel_receipts WHERE workspace_id=$1 AND policy_id=$2`, ws, r.PolicyID).Scan(
		&r.Receipts, &r.LoadReceipts, &r.Functional, &r.Rollbacks, &r.ReceiptFailures); err != nil {
		return err
	}
	if r.Scope != "session_response" {
		return nil
	}
	return tx.QueryRow(ctx, `SELECT count(*),
 count(*) FILTER (WHERE snapshot->>'historical'='true'),
 count(*) FILTER (WHERE event->>'status'='cleared_after_change'),
 count(*) FILTER (WHERE event->>'status' IN ('unknown','stale','busy','unavailable','unsupported','failed'))
 FROM plume.endpoint_session_events WHERE workspace_id=$1 AND policy_id=$2 AND created_at>now()-interval '24 hours'`, ws, r.PolicyID).Scan(&r.Observations, &r.Historical, &r.AfterChange, &r.Unknown)
}

func (s *Store) EndpointAcceptance(ctx context.Context, ws, actor, source int64) (EndpointAcceptance, error) {
	var out EndpointAcceptance
	if source < 1 {
		return out, ErrInvalid
	}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		role, err := checkRole(ctx, tx, ws, actor, false)
		if err != nil {
			return err
		}
		d, err := readEndpointDevice(ctx, tx, ws, source)
		if err != nil {
			return err
		}
		out.Device = d
		out.BrowserSuiteDigest = ManagedBrowserSuiteDigest
		out.AsOf = time.Now().UTC()
		out.Browser, err = readBrowserTrials(ctx, tx, ws, d)
		if err != nil {
			return err
		}
		out.Rows = make([]EndpointAcceptanceRow, 0, 10)
		indices := map[string]int{}
		for _, channel := range []string{"usb", "print", "clipboard"} {
			for _, scope := range []string{"observation", "controlled_operations", "native_control", "session_response"} {
				if scope == "session_response" && channel != "clipboard" {
					continue
				}
				cap, h := endpointCapability(d, channel, scope)
				r := EndpointAcceptanceRow{Channel: channel, Scope: scope, Support: "unreported"}
				if h != "" {
					r.Support = "unsupported"
					if cap.Supported {
						r.Support = "supported"
					}
				}
				indices[channel+":"+scope] = len(out.Rows)
				out.Rows = append(out.Rows, r)
			}
		}
		rows, err := tx.Query(ctx, endpointPolicySelect+` AND p.source_id=$2 AND p.id IN
 (SELECT DISTINCT ON(channel,scope) id FROM plume.endpoint_channel_policies WHERE workspace_id=$1 AND source_id=$2 AND approved_at IS NOT NULL ORDER BY channel,scope,revision DESC)`, ws, source)
		if err != nil {
			return err
		}
		policies, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (EndpointPolicy, error) { return scanEndpointPolicy(row) })
		if err != nil {
			return err
		}
		for _, p := range policies {
			if err = refreshEndpointPolicy(ctx, tx, ws, actor, role, &p); err != nil {
				return err
			}
			idx, ok := indices[p.Channel+":"+p.Scope]
			if !ok {
				continue
			}
			r := &out.Rows[idx]
			r.PolicyID, r.Revision, r.Mode = p.ID, p.Revision, p.Mode
			r.Status, r.Deployment, r.Current = p.Status, p.DeploymentState, p.Current
			r.Expired = !p.ExpiresAt.After(out.AsOf)
			if err = readAcceptanceReceipts(ctx, tx, ws, r); err != nil {
				return err
			}
		}
		return out.scanAttempts(ctx, tx, ws, source, indices)
	})
	return out, err
}

func (out *EndpointAcceptance) scanAttempts(ctx context.Context, tx pgx.Tx, ws, source int64, indices map[string]int) error {
	rows, err := tx.Query(ctx, `SELECT e.metadata->'dataContext',a.event_id IS NOT NULL,e.created_at>e.observed_at+interval '60 seconds'
 FROM plume.operations_security_events e LEFT JOIN plume.endpoint_replay_ack a ON a.event_id=e.id
 WHERE e.workspace_id=$1 AND e.source_id=$2 AND e.metadata->'dataContext'->'endpoint' IS NOT NULL
 AND e.observed_at>now()-interval '24 hours' ORDER BY e.id DESC LIMIT 1001`, ws, source)
	if err != nil {
		return err
	}
	defer rows.Close()
	type key struct {
		idx int
		ref string
	}
	groups := map[key]endpointAttempt{}
	seen := 0
	for rows.Next() {
		if seen == 1000 {
			out.Truncated = true
			break
		}
		seen++
		var c datasafety.Context
		var replay, late bool
		if err = rows.Scan(&c, &replay, &late); err != nil {
			return err
		}
		e := c.Endpoint
		if e == nil || c.DeviceRef != out.Device.DeviceRef {
			out.OtherPolicyEvents++
			continue
		}
		idx, ok := indices[c.Channel+":"+e.Scope]
		if !ok || out.Rows[idx].PolicyID != e.PolicyID || out.Rows[idx].Revision != e.PolicyRevision {
			out.OtherPolicyEvents++
			continue
		}
		if replay {
			out.Rows[idx].Replayed++
		}
		if late {
			out.Rows[idx].Delayed++
		}
		k := key{idx, e.OperationRef}
		a := groups[k]
		a.add(c)
		groups[k] = a
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for k, a := range groups {
		out.Rows[k.idx].applyAttempt(a, out.Device)
	}
	for i := range out.Rows {
		r := &out.Rows[i]
		r.FixturePair = !out.Truncated && out.Device.Current && r.Current && r.Scope == "controlled_operations" &&
			r.Deployment == "applied" && r.EmailBlocked > 0 && r.PlainCompleted > 0 && r.Conflicts == 0 && r.Unknown == 0 && r.Failed == 0
	}
	return nil
}
