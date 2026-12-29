package store

import (
	"cmp"
	"context"
	"math"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/aiobserve"
	"github.com/jackc/pgx/v5"
)

type DefenseCase struct {
	ID             int64        `json:"id"`
	Lane           string       `json:"lane"`
	Origin         string       `json:"origin"`
	SourceID       int64        `json:"sourceId"`
	CredentialID   int64        `json:"credentialId"`
	Operation      string       `json:"operation"`
	Signal         string       `json:"signal"`
	Priority       int          `json:"priority"`
	State          string       `json:"state"`
	Hits           int64        `json:"hits"`
	Denied         int64        `json:"denied"`
	ReportedDenied int64        `json:"reportedDenied"`
	FirstSeen      time.Time    `json:"firstSeen"`
	LastSeen       time.Time    `json:"lastSeen"`
	ChangedAt      time.Time    `json:"changedAt"`
	Revision       int64        `json:"revision"`
	Hold           *DefenseHold `json:"hold,omitempty"`
	Categories     []string     `json:"categories"`
	WorkID         int64        `json:"workId,omitempty"`
}
type DefenseHold struct {
	ID           int64     `json:"id"`
	CaseID       int64     `json:"caseId"`
	CredentialID int64     `json:"credentialId"`
	ActorID      int64     `json:"actorId"`
	Until        time.Time `json:"until"`
}

type DefenseAction struct {
	ID             int64      `json:"id"`
	CaseID         int64      `json:"caseId,omitempty"`
	CredentialID   int64      `json:"credentialId,omitempty"`
	ActorID        int64      `json:"actorId"`
	PolicyRevision int64      `json:"policyRevision,omitempty"`
	Action         string     `json:"action"`
	OccurredAt     time.Time  `json:"occurredAt"`
	Until          *time.Time `json:"until,omitempty"`
}
type DefenseObservation struct {
	CaseID       int64     `json:"caseId,omitempty"`
	ChainCaseID  int64     `json:"chainCaseId,omitempty"`
	ID           int64     `json:"id"`
	SourceID     int64     `json:"sourceId"`
	ObservedAt   time.Time `json:"observedAt"`
	Linked       bool      `json:"linked"`
	ContextRisk  bool      `json:"contextRisk,omitempty"`
	Format       string    `json:"format"`
	Framework    string    `json:"framework"`
	Provider     string    `json:"provider"`
	Operation    string    `json:"operation"`
	Outcome      string    `json:"outcome"`
	Signal       string    `json:"signal"`
	Inspection   string    `json:"inspection"`
	Categories   []string  `json:"categories"`
	InputTokens  int64     `json:"inputTokens"`
	OutputTokens int64     `json:"outputTokens"`
	DurationMS   int64     `json:"durationMs"`
}
type DefenseEvidence struct {
	ReceivedAt      time.Time `json:"receivedAt"`
	ID              int64     `json:"id"`
	RefID           int64     `json:"refId"`
	ObservedAt      time.Time `json:"observedAt"`
	Outcome         string    `json:"outcome"`
	Categories      []string  `json:"categories"`
	GatewayRevision int64     `json:"gatewayRevision,omitempty"`
	PolicyRevision  int64     `json:"policyRevision,omitempty"`
}
type DefenseExecution struct {
	Stage     string `json:"stage"`
	Kind      string `json:"kind"`
	Decision  string `json:"decision"`
	Code      string `json:"code"`
	Attempted bool   `json:"attempted"`
	Outcome   string `json:"outcome"`
	Released  bool   `json:"outputReleased"`
	Cached    bool   `json:"cached"`
	Repair    string `json:"repair,omitempty"`
}

type DefenseCaseView struct {
	Proofs         []DefenseProof       `json:"proofs,omitempty"`
	Receipt        *DefenseExecution    `json:"receipt,omitempty"`
	SnapshotAt     *time.Time           `json:"snapshotAt,omitempty"`
	Later          []int64              `json:"later,omitempty"`
	SnapshotPolicy *DefenseSettings     `json:"snapshotPolicy,omitempty"`
	Item           DefenseCase          `json:"item"`
	Evidence       []DefenseEvidence    `json:"evidence"`
	Actions        []DefenseAction      `json:"actions"`
	Trace          []DefenseObservation `json:"trace"`
	TraceAnchor    int64                `json:"traceAnchor,omitempty"`
	TraceLimited   bool                 `json:"traceLimited"`
	ValueMatches   []DefenseValueMatch  `json:"valueMatches,omitempty"`
}
type DefenseFilter struct {
	Lane, State, Origin    string
	Priority, Page, Limit  int
	SourceID, CredentialID int64
}
type DefenseCases struct {
	Items []DefenseCase `json:"items"`
	Total int64         `json:"total"`
}
type DefenseMetrics struct {
	Open           int64 `json:"open"`
	Acknowledged   int64 `json:"acknowledged"`
	Critical       int64 `json:"critical"`
	AI             int64 `json:"ai"`
	Data           int64 `json:"data"`
	Coverage       int64 `json:"coverage"`
	Blocked        int64 `json:"blocked"`
	ReportedDenied int64 `json:"reportedDenied"`
	Alerts         int64 `json:"alerts"`
	Repairs        int64 `json:"repairs"`
	Observations   int64 `json:"observations"`
}

type DefenseHour struct {
	At      time.Time `json:"at"`
	Hits    int64     `json:"hits"`
	Blocked int64     `json:"blocked"`
}
type DefenseOverview struct {
	Readers   []AlertReader  `json:"readers"`
	AsOf      time.Time      `json:"asOf"`
	Metrics   DefenseMetrics `json:"metrics"`
	Policy    DefensePolicy  `json:"policy"`
	Observers []AIObserver   `json:"observers"`

	Credentials []DefenseCredential `json:"credentials"`
	Actions     []DefenseAction     `json:"actions"`
	Holds       []DefenseHold       `json:"holds"`
	Trend       []DefenseHour       `json:"trend"`
}

const caseWorkID = `(SELECT t.id FROM plume.security_work_items t JOIN plume.workspaces w ON w.id=t.workspace_id WHERE t.workspace_id=c.workspace_id AND t.case_id=c.id AND t.opened_at>transaction_timestamp()-w.result_retention_days*interval '24 hours')`
const visibleCase = ` AND (c.origin NOT IN ('verification','operations') OR ` + caseWorkID + ` IS NOT NULL) `
const defenseCaseColumns = `c.id,c.lane,c.origin,c.source_id,c.credential_id,c.operation,c.signal,c.priority,c.state,c.hits,c.denied,c.reported_denied,c.first_seen,c.last_seen,c.changed_at,c.revision,
 (SELECT jsonb_build_object('id',h.id,'caseId',h.case_id,'credentialId',h.credential_id,'actorId',h.actor_id,'until',h.until_at)
 FROM plume.ai_defense_holds h WHERE h.workspace_id=c.workspace_id AND h.credential_id=c.credential_id
 AND h.released_at IS NULL AND h.until_at>statement_timestamp() ORDER BY h.id DESC LIMIT 1),
 COALESCE((SELECT categories FROM plume.ai_defense_evidence WHERE case_id=c.id AND observed_at>statement_timestamp()-interval '7 days' ORDER BY observed_at DESC,id DESC LIMIT 1),'{}'),COALESCE(` + caseWorkID + `,0)`

const defenseObservationColumns = `
    COALESCE((SELECT e.case_id FROM plume.ai_defense_evidence e
      WHERE e.workspace_id=o.workspace_id AND e.ref_id=o.id AND e.ref_id>0 AND e.origin IN ('observer','observer_context')
      ORDER BY e.origin LIMIT 1),0),
    COALESCE((SELECT e.case_id FROM plume.ai_defense_evidence e
      WHERE e.workspace_id=o.workspace_id AND e.ref_id=o.id AND e.ref_id>0 AND e.origin='observer_chain'),0),
    o.id,o.source_id,o.observed_at,o.trace_ref IS NOT NULL,COALESCE(o.event->>'contextRisk'='true',false),
 o.event->>'format',o.event->>'framework',o.event->>'provider',o.event->>'operation',o.event->>'outcome',o.event->>'signal',o.event->>'inspection',
 ARRAY(SELECT jsonb_array_elements_text(o.event->'categories')),
 COALESCE((o.event->>'inputTokens')::bigint,0),COALESCE((o.event->>'outputTokens')::bigint,0),COALESCE((o.event->>'durationMs')::bigint,0)`

var defenseRead = pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}

func listDefenseRows[T any](ctx context.Context, tx pgx.Tx, q string, args ...any) ([]T, error) {
	rows, e := tx.Query(ctx, q, args...)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[T])
}

func readDefenseActions(ctx context.Context, tx pgx.Tx, ws, id int64) ([]DefenseAction, error) {
	return listDefenseRows[DefenseAction](ctx, tx, `SELECT id,coalesce(case_id,0),credential_id,actor_id,policy_revision,action,occurred_at,until_at
 FROM plume.ai_defense_actions WHERE workspace_id=$1 AND ($2::bigint=0 OR case_id=$2) AND occurred_at>statement_timestamp()-interval '90 days' ORDER BY id DESC LIMIT 40`, ws, id)
}

func (s *Store) DefenseCases(ctx context.Context, ws, actor int64, f DefenseFilter) (out DefenseCases, err error) {
	if !slices.Contains([]string{"", "ai", "data", "coverage"}, f.Lane) || !slices.Contains([]string{"", "open", "acknowledged", "resolved", "active", "held"}, f.State) ||
		!slices.Contains([]string{"", "gateway", "runtime", "observer", "observer_chain", "observer_context", "endpoint", "inventory", "discovery", "observer_health", "verification", "operations"}, f.Origin) ||
		f.Priority < 0 || f.Priority > 3 || f.Page < 1 || f.Page > 100000 || f.Limit < 1 || f.Limit > 100 || f.SourceID < 0 || f.CredentialID < 0 {
		return out, ErrInvalid
	}
	const filter = ` FROM plume.ai_defense_cases c WHERE c.workspace_id=$1 AND c.changed_at>statement_timestamp()-interval '90 days'` + visibleCase + `
 AND ($2='' OR c.lane=$2) AND ($3='' OR c.state=$3 OR ($3='active' AND c.state<>'resolved') OR ($3='held' AND EXISTS(
 SELECT FROM plume.ai_defense_holds h WHERE h.case_id=c.id AND h.credential_id=c.credential_id AND h.workspace_id=c.workspace_id AND h.released_at IS NULL AND h.until_at>statement_timestamp())))
 AND ($4='' OR c.origin=$4) AND ($5::int=0 OR c.priority=$5)
 AND ($6::bigint=0 OR c.source_id=$6) AND ($7::bigint=0 OR c.credential_id=$7)`
	err = pgx.BeginTxFunc(ctx, s.pool, defenseRead, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		args := []any{ws, f.Lane, f.State, f.Origin, f.Priority, f.SourceID, f.CredentialID}
		if e := tx.QueryRow(ctx, "SELECT count(*)"+filter, args...).Scan(&out.Total); e != nil {
			return e
		}
		var e error
		out.Items, e = listDefenseRows[DefenseCase](ctx, tx, "SELECT "+defenseCaseColumns+filter+` ORDER BY (c.state='resolved'),c.priority,c.last_seen DESC,c.id DESC LIMIT $8 OFFSET $9`, append(args, f.Limit, (f.Page-1)*f.Limit)...)
		return e
	})
	return out, storeError(err)
}
func (s *Store) DefenseCaseDetail(ctx context.Context, ws, actor, id, anchor int64) (out DefenseCaseView, err error) {
	if id < 1 || anchor < 0 {
		return out, ErrInvalid
	}
	out.Trace = []DefenseObservation{}
	err = pgx.BeginTxFunc(ctx, s.pool, defenseRead, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		rows, e := tx.Query(ctx, "SELECT "+defenseCaseColumns+` FROM plume.ai_defense_cases c WHERE c.workspace_id=$1 AND c.id=$2 AND c.changed_at>statement_timestamp()-interval '90 days'`+visibleCase, ws, id)
		if e != nil {
			return e
		}
		if out.Item, e = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[DefenseCase]); e != nil {
			return e
		}
		if out.Actions, e = readDefenseActions(ctx, tx, ws, id); e != nil {
			return e
		}
		if out.Evidence, e = listDefenseRows[DefenseEvidence](ctx, tx, `SELECT received_at,id,ref_id,observed_at,outcome,categories,gateway_revision,policy_revision FROM plume.ai_defense_evidence
    WHERE workspace_id=$1 AND case_id=$2 AND observed_at>statement_timestamp()-interval '7 days'
    ORDER BY observed_at DESC,id DESC LIMIT 30`, ws, id); e != nil {
			return e
		}
		observation := out.Item.Origin == "observer" || out.Item.Origin == "observer_chain" || out.Item.Origin == "observer_context"
		execution := out.Item.Origin == "gateway" || out.Item.Origin == "runtime"
		if anchor != 0 {
			if !observation && !execution {
				return ErrInvalid
			}
			if !slices.ContainsFunc(out.Evidence, func(v DefenseEvidence) bool { return v.RefID == anchor }) {
				selected, err := listDefenseRows[DefenseEvidence](ctx, tx, `SELECT received_at,id,ref_id,observed_at,outcome,categories,gateway_revision,policy_revision
                FROM plume.ai_defense_evidence WHERE workspace_id=$1 AND case_id=$2 AND ref_id=$3 AND ref_id>0
                   AND observed_at>statement_timestamp()-interval '7 days' LIMIT 1`, ws, id, anchor)
				if err != nil {
					return err
				}
				if len(selected) == 0 {
					return ErrInvalid
				}
				out.Evidence = append(selected, out.Evidence[:min(29, len(out.Evidence))]...)
			}
		}
		if out.Item.Origin == "gateway" {
			if out.Proofs, e = readDefenseProofs(ctx, tx, ws, id, math.MaxInt64, 20); e != nil {
				return e
			}
		}
		if (!observation && !execution) || len(out.Evidence) == 0 {
			return nil
		}
		if anchor == 0 {
			anchor = out.Evidence[0].RefID
		}
		if anchor <= 0 {
			return nil
		}
		out.TraceAnchor = anchor
		ev := out.Evidence[slices.IndexFunc(out.Evidence, func(v DefenseEvidence) bool { return v.RefID == anchor })]
		out.SnapshotAt = &ev.ReceivedAt
		if execution {
			if ev.PolicyRevision > 0 {
				if e = tx.QueryRow(ctx, `SELECT (SELECT settings FROM plume.ai_defense_policy_history WHERE workspace_id=$1 AND revision=$2)`, ws, ev.PolicyRevision).Scan(&out.SnapshotPolicy); e != nil {
					return e
				}
			}
			receipts, e := listDefenseRows[DefenseExecution](ctx, tx, `SELECT result->>'stage',result->>'kind',result->>'decision',result->>'code',
			 coalesce((result#>>'{execution,attempted}')::boolean,false),coalesce(result#>>'{execution,outcome}',''),
			 coalesce((result#>>'{execution,outputReleased}')::boolean,false),coalesce((result#>>'{execution,cacheHit}')::boolean,false),coalesce(result->>'textRepair','')
			 FROM plume.retained_structured_results WHERE workspace_id=$1 AND id=$2 AND coalesce(source_id,0)=$3`, ws, anchor, out.Item.SourceID)
			if e != nil {
				return e
			}
			if len(receipts) == 1 {
				out.Receipt = &receipts[0]
			}
			return nil
		}
		if observation {
			// Include the selected point even for unusually long traces. Restrict all
			// neighbours to the same tenant AND the same enrolled observation key.
			q := `WITH selected AS (SELECT id,trace_ref FROM plume.ai_observations WHERE workspace_id=$1 AND source_id=$2 AND id=$3),
   chain AS (SELECT o.* FROM plume.ai_observations o JOIN selected s ON (o.id=s.id OR o.trace_ref=s.trace_ref)
      WHERE o.workspace_id=$1 AND o.source_id=$2 AND o.observed_at>statement_timestamp()-interval '7 days'
      ORDER BY (o.id=$3) DESC,(o.received_at<=$4) DESC,o.observed_at,o.id LIMIT 65)
   SELECT ` + defenseObservationColumns + `,o.event_id,COALESCE(o.trace_ref,''),o.value_links,o.received_at FROM chain o ORDER BY (o.id=$3) DESC,(o.received_at<=$4) DESC,o.observed_at,o.id`
			type traceRow struct {
				DefenseObservation
				EventID  string
				TraceRef string
				Links    []aiobserve.ValueLink
				Received time.Time
			}
			rows, e := listDefenseRows[traceRow](ctx, tx, q, ws, out.Item.SourceID, anchor, ev.ReceivedAt)
			if e != nil {
				return e
			}
			if len(rows) > 64 {
				out.TraceLimited = true
				// Preserve the selected receipt and every available at-hit
				// observation before using remaining slots for late arrivals.
				rows = rows[:64]
			}
			slices.SortFunc(rows, func(a, b traceRow) int {
				if n := a.ObservedAt.Compare(b.ObservedAt); n != 0 {
					return n
				}
				return cmp.Compare(a.ID, b.ID)
			})
			points := make([]chainPoint, 0, len(rows))
			for _, r := range rows {
				out.Trace = append(out.Trace, r.DefenseObservation)
				if r.Received.After(ev.ReceivedAt) {
					out.Later = append(out.Later, r.ID)
				}
				if r.TraceRef != "" {
					points = append(points, chainPoint{ID: r.ID, Trace: r.TraceRef, EventID: r.EventID, Seen: r.ObservedAt, Operation: r.Operation, Inspection: r.Inspection, Outcome: r.Outcome, Classes: r.Categories, Links: r.Links})
				}
			}
			out.ValueMatches = matchChainValues(points)
		}
		return nil
	})
	return out, storeError(err)
}

func defenseObservers(ctx context.Context, tx pgx.Tx, ws int64) ([]AIObserver, error) {
	rows, e := tx.Query(ctx, `SELECT id,name,mode,require_activity,created_at,listener_at,last_received_at,last_observed_at,event_count,status
 FROM plume.ai_observer_health WHERE workspace_id=$1 ORDER BY id DESC LIMIT 50`, ws)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []AIObserver{}
	for rows.Next() {
		var v AIObserver
		if e = rows.Scan(&v.ID, &v.Name, &v.Mode, &v.RequireActivity, &v.CreatedAt, &v.ListenerAt, &v.LastReceivedAt, &v.LastObservedAt, &v.Count, &v.Status); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) DefenseOverview(ctx context.Context, ws, actor int64) (out DefenseOverview, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, defenseRead, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, false)
		if e != nil {
			return e
		}
		m := &out.Metrics
		e = tx.QueryRow(ctx, `SELECT statement_timestamp(),count(*) FILTER(WHERE state='open'),count(*) FILTER(WHERE state='acknowledged'),
    count(*) FILTER(WHERE priority=1),count(*) FILTER(WHERE lane='ai'),count(*) FILTER(WHERE lane='data'),count(*) FILTER(WHERE lane='coverage')
    FROM plume.ai_defense_cases WHERE workspace_id=$1 AND state<>'resolved' AND changed_at>statement_timestamp()-interval '90 days'`, ws).
			Scan(&out.AsOf, &m.Open, &m.Acknowledged, &m.Critical, &m.AI, &m.Data, &m.Coverage)
		if e != nil {
			return e
		}
		if e = readDefenseWindow(ctx, tx, ws, &out); e != nil {
			return e
		}
		if out.Policy, e = readDefensePolicy(ctx, tx, ws); e != nil {
			return e
		}
		out.Credentials = []DefenseCredential{}
		out.Readers = []AlertReader{}
		if role == "owner" {
			if out.Readers, e = listDefenseRows[AlertReader](ctx, tx, `SELECT r.id,r.name,r.max_priority,r.created_at,r.last_read_at,r.last_ack_at,COALESCE(m.role='owner',false)
      FROM plume.ai_alert_readers r LEFT JOIN plume.memberships m ON m.workspace_id=r.workspace_id AND m.user_id=r.actor_id
      WHERE r.workspace_id=$1 AND r.revoked_at IS NULL ORDER BY r.id DESC`, ws); e != nil {
				return e
			}
			cfg, e := gatewayConfig(ctx, tx, ws, "")
			if e != nil {
				return e
			}
			if out.Credentials, e = defenseCredentials(ctx, tx, ws, cfg, nil); e != nil {
				return e
			}
		}
		if out.Observers, e = defenseObservers(ctx, tx, ws); e != nil {
			return e
		}
		if out.Actions, e = readDefenseActions(ctx, tx, ws, 0); e != nil {
			return e
		}
		out.Holds, e = listDefenseRows[DefenseHold](ctx, tx, `SELECT id,case_id,credential_id,actor_id,until_at FROM plume.ai_defense_holds
    WHERE workspace_id=$1 AND released_at IS NULL AND until_at>clock_timestamp() ORDER BY until_at`, ws)
		return e
	})
	return out, storeError(err)
}
