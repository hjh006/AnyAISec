package store

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/hjh006/scarlet-plume/backend/pkg/governanceops"
	"github.com/jackc/pgx/v5"
)

type AIMonitorPolicy struct {
	Revision        int64    `json:"revision"`
	Mode            string   `json:"mode"`
	IntervalMinutes int      `json:"intervalMinutes"`
	RenewalDays     int      `json:"renewalDays"`
	ServiceMarkets  []string `json:"serviceMarkets,omitempty"`
}

func (p AIMonitorPolicy) valid() bool {
	return validServiceMarkets(p.ServiceMarkets) && p.Revision >= 0 && (p.Mode == "automatic" || p.Mode == "interval" || p.Mode == "manual") &&
		p.IntervalMinutes >= 5 && p.IntervalMinutes <= 1440 && p.RenewalDays >= 1 && p.RenewalDays <= 90
}

type AIMonitorCheck struct {
	AsOf              time.Time           `json:"asOf"`
	PolicyRevision    int64               `json:"policyRevision"`
	PublishedRevision int64               `json:"publishedRevision"`
	GatewayRevision   int64               `json:"gatewayRevision"`
	EngineVersion     string              `json:"engineVersion"`
	TechnicalStatus   string              `json:"technicalStatus"`
	MarketReview      *AIMarketSummary    `json:"marketReview,omitempty"`
	Controls          []AIControlCoverage `json:"controls"`
	Renewals          []AIRenewal         `json:"renewals"`
}

type AIMonitor struct {
	HealthyGatewayNow bool `json:"healthyGatewayNow"`
	AIMonitorPolicy
	WorkerRecovery
	State       string            `json:"state"`
	NextCheckAt *time.Time        `json:"nextCheckAt,omitempty"`
	LastCheck   *AIMonitorCheck   `json:"lastCheck,omitempty"`
	Actions     []AIMonitorAction `json:"actions"`
}

func (p AIMonitorPolicy) next(check AIMonitorCheck) *time.Time {
	if p.Mode == "manual" {
		return nil
	}
	at := check.AsOf.Add(time.Duration(p.IntervalMinutes) * time.Minute)
	if p.Mode == "automatic" {
		for _, r := range check.Renewals {
			if r.NextChange != nil && r.NextChange.Before(at) {
				at = *r.NextChange
			}
		}
		if minTime := check.AsOf.Add(time.Second); at.Before(minTime) {
			at = minTime
		}
	}
	return &at
}

func queueAIMonitor(ctx context.Context, tx pgx.Tx, ws int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO plume.ai_security_monitors AS m(workspace_id,next_check_at) VALUES($1,now())
        ON CONFLICT(workspace_id) DO UPDATE SET next_check_at=CASE WHEN m.mode='automatic' OR (m.mode='interval' AND m.next_check_at IS NULL) THEN now() ELSE m.next_check_at END,
        node_deadline=NULL,worker_retry_at=NULL,worker_failures=0,last_check=NULL`, ws)
	return err
}

// Gateway changes and runtime source registration alter the controls. Preserve
// any in-progress backoff, as well as fixed and manual customer schedules.
func queueControlCheck(ctx context.Context, tx pgx.Tx, ws int64) error {
	_, err := tx.Exec(ctx, `UPDATE plume.ai_security_monitors SET next_check_at=least(next_check_at,now())
        WHERE workspace_id=$1 AND mode='automatic' AND EXISTS (
            SELECT 1 FROM plume.ai_security_configurations WHERE workspace_id=$1 AND published_revision>0)`, ws)
	return err
}

// These strings are never supplied by a customer. Fail closed on a partial,
// unknown or damaged snapshot without making the other channels unreadable.
func (r *AIMonitorCheck) valid(now time.Time) bool {
	if !r.MarketReview.valid(r.AsOf) || r.AsOf.IsZero() || r.AsOf.After(now) || r.PublishedRevision <= 0 || r.GatewayRevision < 0 || r.PolicyRevision < 0 ||
		r.EngineVersion != aisecurity.RuntimeProtocolVersion || len(r.Controls) != 17 || len(r.Renewals) != 5 {
		return false
	}
	seen := make(map[string]bool, len(monitorNextSteps))
	status := "observed"
	for _, c := range r.Controls {
		if _, ok := monitorNextSteps[c.Code]; !ok || seen[c.Code] || strings.HasPrefix(c.Code, "renew_") ||
			c.Observed < 0 || c.Required < c.Observed {
			return false
		}
		seen[c.Code] = true
		expected := "observed"
		if c.Required == 0 {
			expected = "not_applicable"
		} else if c.Required != c.Observed {
			expected, status = "gap", "gaps"
		}
		if c.Status != expected {
			return false
		}
	}
	for _, b := range r.Renewals {
		key := "renew_" + b.Kind
		if _, ok := monitorNextSteps[key]; !ok || seen[key] || min(b.Missing, b.Expired, b.DueSoon, b.Current) < 0 {
			return false
		}
		seen[key] = true
		active := b.DueSoon > 0 || b.Current > 0
		if (b.EarliestExpiry != nil) != active || (b.NextChange != nil) != active ||
			active && (!b.NextChange.After(r.AsOf) || b.NextChange.After(*b.EarliestExpiry)) {
			return false
		}
	}
	return status == r.TechnicalStatus
}

func (r *AIMonitorCheck) hasHealthyGateway() bool {
	for _, c := range r.Controls {
		if c.Code == "recent_healthy_node" {
			return c.Status == "observed"
		}
	}
	return false
}

func readAIMonitor(ctx context.Context, tx pgx.Tx, ws int64) (AIMonitor, error) {
	var m AIMonitor
	var now time.Time
	var published, gateway int64
	var snapshot []byte
	m.Actions = []AIMonitorAction{}
	err := tx.QueryRow(ctx, `SELECT coalesce(m.revision,0),coalesce(m.mode,'automatic'),coalesce(m.interval_minutes,15),
        coalesce(m.renewal_days,30),coalesce(m.service_markets,'{}'::text[]),m.next_check_at,m.last_check,coalesce(m.worker_failures,0),m.worker_retry_at,
        coalesce(c.published_revision,0),coalesce(g.revision,0),statement_timestamp(),
        EXISTS(SELECT 1 FROM plume.ai_gateway_nodes n WHERE n.workspace_id=w.id AND n.status='healthy'
           AND n.last_seen_at>statement_timestamp()-interval '90 seconds' AND n.last_seen_at<=statement_timestamp())
        FROM plume.workspaces w LEFT JOIN plume.ai_security_monitors m ON m.workspace_id=w.id
        LEFT JOIN plume.ai_security_configurations c ON c.workspace_id=w.id
        LEFT JOIN plume.ai_gateway_settings g ON g.workspace_id=w.id WHERE w.id=$1`, ws).
		Scan(&m.Revision, &m.Mode, &m.IntervalMinutes, &m.RenewalDays, &m.ServiceMarkets, &m.NextCheckAt, &snapshot, &m.WorkerFailures, &m.WorkerRetryAt, &published, &gateway, &now, &m.HealthyGatewayNow)
	if err != nil {
		return AIMonitor{}, err
	}
	if !m.AIMonitorPolicy.valid() {
		return AIMonitor{}, ErrInvalid
	}
	if len(snapshot) > 0 {
		var check AIMonitorCheck
		if json.Unmarshal(snapshot, &check) != nil || !check.valid(now) {
			m.State = "invalid_snapshot"
			return m, nil
		}
		m.LastCheck = &check
	}
	r := m.LastCheck
	switch {
	case published == 0:
		m.State = "awaiting_publication"
	case m.WorkerFailures > 0:
		m.State = "retrying"
	case m.NextCheckAt != nil && m.NextCheckAt.Before(now.Add(-2*time.Minute)):
		m.State = "overdue"
	case r == nil && m.Mode == "manual":
		m.State = "manual"
	case r == nil:
		m.State = "pending"
	case r.PublishedRevision != published || r.GatewayRevision != gateway || r.PolicyRevision != m.Revision:
		m.State = "changed"
	case r.hasHealthyGateway() != m.HealthyGatewayNow:
		m.State = "changed"
	case m.NextCheckAt != nil && !m.NextCheckAt.After(now):
		m.State = "pending"
	case m.Mode == "manual" && !r.AsOf.Add(time.Duration(m.IntervalMinutes)*time.Minute).After(now):
		m.State = "stale"
	default:
		m.State = r.TechnicalStatus
		m.Actions = monitorActions(r.Controls, r.Renewals)
		if len(m.Actions) > 0 && m.State == "observed" {
			m.State = "renewal_due"
		}
	}
	return m, nil
}

func (s *Store) AIMonitor(ctx context.Context, ws, actor int64) (m AIMonitor, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		var e error
		m, e = readAIMonitor(ctx, tx, ws)
		return e
	})
	return m, storeError(err)
}

func (s *Store) SetAIMonitorPolicy(ctx context.Context, ws, actor int64, p AIMonitorPolicy) (m AIMonitor, err error) {
	p.ServiceMarkets = slices.Clone(p.ServiceMarkets)
	slices.Sort(p.ServiceMarkets)
	if !p.valid() {
		return m, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		if role != "owner" {
			return ErrForbidden
		}
		if _, e = tx.Exec(ctx, `INSERT INTO plume.ai_security_monitors(workspace_id) VALUES ($1) ON CONFLICT DO NOTHING`, ws); e != nil {
			return e
		}
		tag, e := tx.Exec(ctx, `UPDATE plume.ai_security_monitors SET revision=revision+1,mode=$3,interval_minutes=$4,renewal_days=$5,service_markets=coalesce($6::text[],'{}'::text[]),node_deadline=NULL,
            next_check_at=CASE WHEN $3<>'manual' AND EXISTS (SELECT 1 FROM plume.ai_security_configurations WHERE workspace_id=$1 AND published_revision>0) THEN now() END,
            worker_retry_at=NULL,worker_failures=0 WHERE workspace_id=$1 AND revision=$2
			AND (mode,interval_minutes,renewal_days,service_markets) IS DISTINCT FROM
				($3::text,$4::int,$5::int,coalesce($6::text[],'{}'::text[]))`, ws, p.Revision, p.Mode, p.IntervalMinutes, p.RenewalDays, p.ServiceMarkets)
		if e != nil {
			return e
		}
		if tag.RowsAffected() != 1 {
			m, e = readAIMonitor(ctx, tx, ws)
			if e != nil {
				return e
			}
			if m.Revision != p.Revision {
				return ErrConflict
			}
			return nil
		}
		p.Revision++
		if e = identityAudit(ctx, tx, ws, actor, "gateway.monitor_policy_changed", "ai_monitor", p); e != nil {
			return e
		}
		m, e = readAIMonitor(ctx, tx, ws)
		return e
	})
	return m, storeError(err)
}

// Validate the exact shape before exposing a policy audit entry. Legacy or
// malformed data keeps its chain anchor only.
func publicMonitorAudit(event GatewayAuditEvent) GatewayAuditEvent {
	var p AIMonitorPolicy
	if event.Target == "ai_monitor" && json.Unmarshal(event.Payload, &p) == nil && p.valid() {
		b, _ := json.Marshal(p)
		if string(b) == string(event.Payload) {
			return event
		}
	}
	return withheldGatewayAuditEvent(event)
}

func runAIMonitor(ctx context.Context, tx pgx.Tx, ws int64) error {
	var p AIMonitorPolicy
	var out AIMarketReadiness
	err := tx.QueryRow(ctx, `SELECT revision,mode,interval_minutes,renewal_days,statement_timestamp()
        FROM plume.ai_security_monitors WHERE workspace_id=$1 FOR UPDATE`, ws).Scan(&p.Revision, &p.Mode, &p.IntervalMinutes, &p.RenewalDays, &out.AsOf)
	if err != nil {
		return err
	}
	out.AsOf = out.AsOf.UTC()
	out.RenewalDays = p.RenewalDays
	out.Selection.Mode = "auto"
	out.Catalog = governanceops.MarketDirectory(out.AsOf)
	if err = readAIControls(ctx, tx, ws, &out); err != nil {
		return err
	}
	if out.PublishedRevision < 1 {
		return ErrConflict
	}
	snapshot := AIMonitorCheck{
		AsOf: out.AsOf, PolicyRevision: p.Revision, PublishedRevision: out.PublishedRevision, GatewayRevision: out.GatewayRevision,
		EngineVersion: aisecurity.RuntimeProtocolVersion, TechnicalStatus: out.TechnicalStatus, Controls: out.Controls, Renewals: out.Renewals, MarketReview: out.marketSummary(),
	}
	_, err = tx.Exec(ctx, `UPDATE plume.ai_security_monitors SET last_check=$2,next_check_at=$3,
		node_deadline=CASE WHEN mode='automatic' THEN $4::timestamptz END,worker_retry_at=NULL,worker_failures=0 WHERE workspace_id=$1`, ws, snapshot, p.next(snapshot), out.nodeDeadline)
	return err
}

func (s *Store) CheckAIMonitor(ctx context.Context, ws, actor int64) (m AIMonitor, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		if e := aiEditor(ctx, tx, ws, actor); e != nil {
			return e
		}
		if _, e := tx.Exec(ctx, `INSERT INTO plume.ai_security_monitors(workspace_id) VALUES ($1) ON CONFLICT DO NOTHING`, ws); e != nil {
			return e
		}
		if e := runAIMonitor(ctx, tx, ws); e != nil {
			return e
		}
		var e error
		m, e = readAIMonitor(ctx, tx, ws)
		return e
	})
	return m, storeError(err)
}

func (s *Store) RunDueAIMonitors(ctx context.Context, limit int) (int, error) {
	return s.runDue(ctx, limit, 50, pgx.RepeatableRead, "ai_security_monitors", `SELECT m.workspace_id,m.id,
			CASE WHEN m.next_check_at>statement_timestamp() THEN 1 ELSE 0 END
        FROM plume.ai_security_monitors m WHERE m.mode<>'manual' AND least(m.next_check_at,m.node_deadline)<=statement_timestamp()
          AND (m.worker_retry_at IS NULL OR m.worker_retry_at<=statement_timestamp())
          AND EXISTS (SELECT 1 FROM plume.ai_security_configurations c WHERE c.workspace_id=m.workspace_id AND c.published_revision>0)
        ORDER BY least(m.next_check_at,m.node_deadline),m.id FOR UPDATE OF m SKIP LOCKED LIMIT 1`,
		func(tx pgx.Tx, ws, _, heartbeatOnly int64) error {
			if heartbeatOnly == 1 {
				// Keep the normal full-check cadence while a node is still
				// reporting. Loss of the last healthy node requires a full check.
				tag, e := tx.Exec(ctx, `WITH signal AS (
					SELECT max(last_seen_at)+interval '90 seconds' AS expires FROM plume.ai_gateway_nodes
					WHERE workspace_id=$1 AND status='healthy' AND last_seen_at<=statement_timestamp()
				) UPDATE plume.ai_security_monitors SET node_deadline=signal.expires,worker_retry_at=NULL,worker_failures=0
				FROM signal WHERE workspace_id=$1 AND signal.expires>statement_timestamp()`, ws)
				if e != nil || tag.RowsAffected() > 0 {
					return e
				}
			}
			return runAIMonitor(ctx, tx, ws)
		})
}
