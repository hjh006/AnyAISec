package store

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// SecurityWork is a disposition record, never an instruction to execute a
// tool or an implicit acknowledgement from a remote target.
type SecurityWork struct {
	ID             int64      `json:"id"`
	Kind           string     `json:"kind"`
	Signal         string     `json:"signal"`
	SourceID       int64      `json:"sourceId,omitempty"`
	SourceRef      string     `json:"sourceRef,omitempty"`
	CaseID         int64      `json:"caseId"`
	OriginRunID    int64      `json:"originRunId,omitempty"`
	LatestRunID    int64      `json:"latestRunId,omitempty"`
	RecoveryRunID  int64      `json:"recoveryRunId,omitempty"`
	Priority       int        `json:"priority"`
	State          string     `json:"state"`
	OwnerID        int64      `json:"ownerId,omitempty"`
	SubmittedBy    int64      `json:"submittedBy,omitempty"`
	ReviewedBy     int64      `json:"reviewedBy,omitempty"`
	Resolution     string     `json:"resolution,omitempty"`
	EvidenceDigest string     `json:"evidenceDigest,omitempty"`
	Revision       int64      `json:"revision"`
	OpenedAt       time.Time  `json:"openedAt"`
	LastSeen       time.Time  `json:"lastSeen"`
	ChangedAt      time.Time  `json:"changedAt"`
	DueAt          time.Time  `json:"dueAt"`
	Overdue        bool       `json:"overdue"`
	EscalatedAt    *time.Time `json:"escalatedAt,omitempty"`
	ClosedAt       *time.Time `json:"closedAt,omitempty"`
}

type WorkEvent struct {
	Revision       int64     `json:"revision"`
	ActorID        int64     `json:"actorId,omitempty"`
	Action         string    `json:"action"`
	AssignedTo     int64     `json:"assignedTo,omitempty"`
	Resolution     string    `json:"resolution,omitempty"`
	EvidenceDigest string    `json:"evidenceDigest,omitempty"`
	At             time.Time `json:"at"`
}

const gatewayUnknownSignal = "gateway_execution_unknown"

// GatewayWorkEvidence shows the retained result timing and any subsequent
// settlement of the same reservation.
type GatewayWorkEvidence struct {
	AttemptRef          string    `json:"attemptRef"`
	ObservedAt          time.Time `json:"observedAt"`
	ReceivedAt          time.Time `json:"receivedAt"`
	SubsequentlySettled bool      `json:"subsequentlySettled"`
}

type WorkDetail struct {
	GatewayEvidence  *GatewayWorkEvidence `json:"gatewayEvidence,omitempty"`
	Item             SecurityWork         `json:"item"`
	Events           []WorkEvent          `json:"events"`
	Earlier          bool                 `json:"earlier"`
	ReceiptAvailable bool                 `json:"receiptAvailable,omitempty"`
	CanReview        bool                 `json:"canReview"`
}
type WorkFilter struct {
	Priority      int
	Kind, State   string
	Mine          bool
	CaseID, RunID int64
	Page, Limit   int
}

type SecurityWorkPage struct {
	Items     []SecurityWork `json:"items"`
	Total     int64          `json:"total"`
	Overdue   int64          `json:"overdue"`
	ActorID   int64          `json:"actorId"`
	Assignees []WorkAssignee `json:"assignees"`
}
type WorkAssignee struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}
type WorkCommand struct {
	Revision       int64  `json:"revision"`
	Action         string `json:"action"`
	AssignTo       int64  `json:"assignTo,omitempty"`
	Resolution     string `json:"resolution,omitempty"`
	EvidenceDigest string `json:"evidenceDigest,omitempty"`
}

const workSelect = `SELECT t.id,t.kind,t.signal,t.source_id,t.source_ref,t.case_id,
 COALESCE(t.origin_run_id,0),COALESCE(t.latest_run_id,0),COALESCE(t.recovery_run_id,0),t.priority,t.state,
 COALESCE(t.owner_id,0),COALESCE(t.submitted_by,0),COALESCE(t.reviewed_by,0),
 t.resolution,t.evidence_digest,t.revision,t.opened_at,t.last_seen,t.changed_at,t.due_at,
 t.due_at<=now() AND t.state<>'closed',t.escalated_at,t.closed_at `
const workFrom = ` FROM plume.security_work_items t JOIN plume.workspaces w ON w.id=t.workspace_id
 WHERE t.workspace_id=$1 AND t.opened_at>now()-w.result_retention_days*interval '24 hours' `

func (s *Store) SecurityWorkQueue(ctx context.Context, ws, actor int64, f WorkFilter) (out SecurityWorkPage, err error) {
	if f.Priority < 0 || f.Priority > 3 || f.Limit < 1 || f.Limit > 100 || f.Page < 1 || f.Page > 100000 || f.CaseID < 0 || f.RunID < 0 ||
		!slices.Contains([]string{"", "open", "assigned", "submitted", "closed", "active", "overdue"}, f.State) ||
		!slices.Contains([]string{"", "policy", "execution", "behavior", "defense", "event", "finding", "data_case", "supply", "transfer", "contract", "data_link"}, f.Kind) {
		return out, ErrInvalid
	}
	const filter = workFrom + ` AND ($2='' OR t.kind=$2) AND ($3='' OR t.state=$3 OR
 ($3='active' AND t.state<>'closed') OR ($3='overdue' AND t.state<>'closed' AND t.due_at<=now()))
 AND ($4::bigint=0 OR t.owner_id=$4) AND ($5::bigint=0 OR t.case_id=$5)
 AND ($6::bigint=0 OR $6 IN (t.origin_run_id,t.latest_run_id,t.recovery_run_id) OR EXISTS(
 SELECT FROM plume.ai_verification_work x WHERE x.workspace_id=t.workspace_id AND x.work_id=t.id AND x.run_id=$6)) AND ($7::smallint=0 OR t.priority=$7) `
	err = pgx.BeginTxFunc(ctx, s.pool, defenseRead, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, false)
		if e != nil {
			return e
		}
		out.ActorID = actor
		out.Assignees = []WorkAssignee{}
		if role == "owner" {
			out.Assignees, e = listDefenseRows[WorkAssignee](ctx, tx, `SELECT m.user_id,u.username FROM plume.memberships m JOIN plume.users u ON u.id=m.user_id WHERE m.workspace_id=$1 AND m.role IN ('owner','operator') ORDER BY m.user_id LIMIT 500`, ws)
			if e != nil {
				return e
			}
		}
		mine := int64(0)
		if f.Mine {
			mine = actor
		}
		args := []any{ws, f.Kind, f.State, mine, f.CaseID, f.RunID, f.Priority}
		if e = tx.QueryRow(ctx, `SELECT count(*),count(*) FILTER(WHERE t.due_at<=now() AND t.state<>'closed')`+filter, args...).Scan(&out.Total, &out.Overdue); e != nil {
			return e
		}
		out.Items, e = listDefenseRows[SecurityWork](ctx, tx, workSelect+filter+`ORDER BY (t.state='closed'),t.priority,t.due_at,t.id LIMIT $8 OFFSET $9`, append(args, f.Limit, (f.Page-1)*f.Limit)...)
		return e
	})
	return out, storeError(err)
}

func getWork(ctx context.Context, tx pgx.Tx, ws, id int64, lock bool) (SecurityWork, error) {
	q := workSelect + workFrom + ` AND t.id=$2`
	if lock {
		q += " FOR UPDATE OF t"
	}
	rows, err := tx.Query(ctx, q, ws, id)
	if err != nil {
		return SecurityWork{}, err
	}
	return pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[SecurityWork])
}

func independentWorkReviewer(ctx context.Context, tx pgx.Tx, ws, actor int64, role string, t SecurityWork) (bool, error) {
	if t.State != "submitted" || (role != "owner" && role != "reviewer") || actor == t.OwnerID || actor == t.SubmittedBy {
		return false, nil
	}
	var ok bool
	e := tx.QueryRow(ctx, `SELECT NOT EXISTS (SELECT FROM plume.security_work_events WHERE workspace_id=$1 AND work_id=$2
 AND (actor_id=$3 AND action IN ('claim','submit') OR assigned_to=$3)) AND EXISTS (
 SELECT FROM plume.memberships WHERE workspace_id=$1 AND user_id=$4 AND role IN ('owner','operator') FOR SHARE)`, ws, t.ID, actor, t.SubmittedBy).Scan(&ok)
	return ok, e
}

func (s *Store) SecurityWorkDetail(ctx context.Context, ws, actor, id int64) (out WorkDetail, err error) {
	if id < 1 {
		return out, ErrInvalid
	}
	// The detail is read-only. Authorization is rechecked under locks on write.
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, false)
		if e != nil {
			return e
		}
		out.Item, e = getWork(ctx, tx, ws, id, false)
		if e != nil {
			return e
		}
		if out.Item.Kind == "execution" && out.Item.Signal == gatewayUnknownSignal {
			var fact GatewayWorkEvidence
			e = tx.QueryRow(ctx, `SELECT coalesce(nullif(e.result->>'attemptId',''),e.event_id),
				e.observed_at,e.received_at,coalesce(r.state='settled',false)
				FROM plume.retained_structured_results e
				LEFT JOIN plume.ai_gateway_reservations r ON r.workspace_id=e.workspace_id AND r.id=e.reservation_id
				WHERE e.workspace_id=$1 AND e.id=$2 AND e.source_id IS NULL AND e.reservation_id IS NOT NULL
				  AND e.result->>'kind'='tool' AND e.result->>'stage'='completed'
				  AND e.result#>>'{execution,attempted}'='true' AND e.result#>>'{execution,outcome}'='unknown'`, ws, out.Item.SourceID).
				Scan(&fact.AttemptRef, &fact.ObservedAt, &fact.ReceivedAt, &fact.SubsequentlySettled)
			if e == nil {
				out.GatewayEvidence = &fact
				out.ReceiptAvailable = true
			} else if !errors.Is(e, pgx.ErrNoRows) {
				return e
			}
		} else if out.Item.Kind == "execution" && out.Item.SourceID > 0 {
			if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM plume.retained_ai_runtime_events r JOIN plume.ai_security_runtime_sources s ON s.id=r.source_id WHERE s.workspace_id=$1 AND r.id=$2)`, ws, out.Item.SourceID).Scan(&out.ReceiptAvailable); e != nil {
				return e
			}
		}
		if out.Item.Kind == "transfer" && out.Item.SourceID > 0 {
			if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM plume.transfer_observations o JOIN plume.workspaces w ON w.id=o.workspace_id WHERE o.workspace_id=$1 AND o.event_id=$2 AND o.observed_at>now()-w.result_retention_days*interval '24 hours')`, ws, out.Item.SourceID).Scan(&out.ReceiptAvailable); e != nil {
				return e
			}
		}
		out.CanReview, e = independentWorkReviewer(ctx, tx, ws, actor, role, out.Item)
		if e != nil {
			return e
		}
		out.Events, e = listDefenseRows[WorkEvent](ctx, tx, `SELECT revision,actor_id,action,COALESCE(assigned_to,0),resolution,evidence_digest,at
 FROM plume.security_work_events WHERE workspace_id=$1 AND work_id=$2 ORDER BY revision DESC LIMIT 101`, ws, id)
		if len(out.Events) > 100 {
			out.Earlier = true
			out.Events = out.Events[:100]
		}
		return e
	})
	return out, storeError(err)
}

// ReferSecurityWork links an existing observation using server-resolved data.
func (s *Store) ReferSecurityWork(ctx context.Context, ws, actor int64, kind string, id int64) (out SecurityWork, err error) {
	var q, signal string
	if id < 1 {
		return out, ErrInvalid
	}
	switch kind {
	case "event":
		q = `SELECT CASE WHEN severity IN ('high','critical') THEN 1 ELSE 2 END FROM plume.operations_security_events WHERE workspace_id=$1 AND id=$2 FOR SHARE`
		signal = "security_event"
	case "data_case":
		q = `SELECT 2 FROM plume.data_security_cases WHERE workspace_id=$1 AND id=$2 FOR SHARE`
		signal = "data_investigation"
	case "finding":
		q = `SELECT 2 FROM plume.runtime_findings WHERE workspace_id=$1 AND id=$2 FOR SHARE`
		signal = "runtime_finding"
	case "defense":
		q = `SELECT priority FROM plume.ai_defense_cases WHERE workspace_id=$1 AND id=$2 AND state<>'resolved' AND lane<>'coverage' AND origin NOT IN ('verification','operations','observer_health') AND changed_at>now()-interval '90 days' FOR UPDATE`
		signal = "defense_case"
	default:
		return out, ErrInvalid
	}
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if e := aiEditor(ctx, tx, ws, actor); e != nil {
			return e
		}
		if e := defenseLock(ctx, tx, ws); e != nil {
			return e
		}
		var priority int
		if e := tx.QueryRow(ctx, q, ws, id).Scan(&priority); e != nil {
			return e
		}
		key := assessmentDigest([]any{kind, id})
		if kind == "defense" {
			if _, e := expireWork(ctx, tx, ws, []string{key}); e != nil {
				return e
			}
			_, e := tx.Exec(ctx, `WITH created AS(
   INSERT INTO plume.security_work_items(workspace_id,kind,target_digest,source_id,signal,case_id,priority,due_at)
   VALUES($1,'defense',$2,$3,'defense_case',$3,$4,now()+CASE $4::smallint WHEN 1 THEN interval '4 hours' WHEN 2 THEN interval '24 hours' ELSE interval '72 hours' END)
   ON CONFLICT DO NOTHING RETURNING id)
   INSERT INTO plume.security_work_events(workspace_id,work_id,revision,action,actor_id) SELECT $1,id,1,'opened',$5 FROM created`, ws, key, id, priority, actor)
			if e != nil {
				return e
			}
		} else {
			if e := openSecurityWork(ctx, tx, ws, 0, []workSignal{{Kind: kind, Target: key, Signal: signal, SourceID: id, Priority: priority}}); e != nil {
				return e
			}
		}
		rows, e := tx.Query(ctx, workSelect+workFrom+` AND t.kind=$2 AND t.target_digest=$3 ORDER BY t.id DESC LIMIT 1`, ws, kind, key)
		if e != nil {
			return e
		}
		out, e = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[SecurityWork])
		if e != nil {
			return e
		}
		return identityAudit(ctx, tx, ws, actor, "operations.work_referred", "work", map[string]any{"workId": out.ID, "kind": kind, "sourceId": id})
	})
	return out, storeError(err)
}

// Validate both submission and final approval against the item's origin.
// Only execution reviews can certify an effect on an external system.
func validWorkResolution(kind, resolution string) bool {
	switch kind {
	case "execution":
		return slices.Contains([]string{"verified_effect", "no_effect", "corrected"}, resolution)
	case "policy":
		return resolution == "remediated"
	case "behavior", "event", "defense", "data_case", "finding", "supply", "transfer", "contract", "data_link":
		return slices.Contains([]string{"remediated", "false_positive", "accepted_change"}, resolution)
	}
	return false
}

func validWorkCommand(c WorkCommand) bool {
	if c.Revision <= 0 || c.AssignTo < 0 || (c.Action == "assign") != (c.AssignTo > 0) {
		return false
	}
	if c.Action == "submit" {
		return digestPattern.MatchString(c.EvidenceDigest) && len(c.Resolution) > 0 && len(c.Resolution) <= 32
	}
	return c.EvidenceDigest == "" && c.Resolution == "" && slices.Contains([]string{"assign", "claim", "approve", "return"}, c.Action)
}

func (s *Store) ActOnSecurityWork(ctx context.Context, ws, actor, id int64, c WorkCommand) error {
	if id <= 0 || !validWorkCommand(c) {
		return ErrInvalid
	}
	return storeError(pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		role, e := checkRole(ctx, tx, ws, actor, true)
		if e != nil {
			return e
		}
		// Verification acquires this row before projecting any work. Observe the
		// same lock order when queuing a recheck during approval.
		if c.Action == "approve" {
			if _, e = tx.Exec(ctx, `SELECT id FROM plume.ai_verification_plans WHERE workspace_id=$1 FOR UPDATE`, ws); e != nil {
				return e
			}
		}
		if e = defenseLock(ctx, tx, ws); e != nil {
			return e
		}
		// Native receipt aggregation locks the case before invalidating a
		// submission. Follow the same order to avoid racing a changed incident.
		if _, e = tx.Exec(ctx, `SELECT c.id FROM plume.ai_defense_cases c JOIN plume.security_work_items t ON t.workspace_id=c.workspace_id AND t.case_id=c.id WHERE t.workspace_id=$1 AND t.id=$2 AND t.kind='defense' FOR UPDATE OF c`, ws, id); e != nil {
			return e
		}
		t, e := getWork(ctx, tx, ws, id, true)
		if e != nil {
			return e
		}
		if c.Revision != t.Revision || t.State == "closed" {
			return ErrConflict
		}
		var assign int64
		switch c.Action {
		case "claim", "assign":
			if !checkEditor(role) || c.Action == "assign" && role != "owner" {
				return ErrForbidden
			}
			if c.Action == "claim" && t.State != "open" {
				return ErrConflict
			}
			assign = actor
			if c.Action == "assign" {
				assign = c.AssignTo
			}
			if assign == t.OwnerID {
				return ErrConflict
			}
			if t.State == "submitted" {
				// A departed submitter must not prevent reassignment indefinitely.
				var active bool
				if e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM plume.memberships WHERE workspace_id=$1 AND user_id=$2 AND role IN ('owner','operator'))`, ws, t.SubmittedBy).Scan(&active); e != nil {
					return e
				}
				if active {
					return ErrConflict
				}
			}
			newRole, e := checkRole(ctx, tx, ws, assign, true)
			if e != nil {
				return e
			}
			if !checkEditor(newRole) {
				return ErrForbidden
			}
			t.OwnerID, t.State = assign, "assigned"
			t.SubmittedBy, t.Resolution, t.EvidenceDigest = 0, "", ""
		case "submit":
			if !checkEditor(role) || actor != t.OwnerID {
				return ErrForbidden
			}
			if t.State != "assigned" {
				return ErrConflict
			}
			if t.Kind == "policy" && t.RecoveryRunID <= 0 {
				return ErrConflict
			}
			if !validWorkResolution(t.Kind, c.Resolution) {
				return ErrInvalid
			}
			t.State, t.SubmittedBy, t.Resolution, t.EvidenceDigest = "submitted", actor, c.Resolution, c.EvidenceDigest
		case "approve", "return":
			allowed, e := independentWorkReviewer(ctx, tx, ws, actor, role, t)
			if e != nil {
				return e
			}
			if !allowed {
				return ErrForbidden
			}
			if c.Action == "return" {
				t.State, t.SubmittedBy, t.Resolution, t.EvidenceDigest = "assigned", 0, "", ""
			} else {
				if !validWorkResolution(t.Kind, t.Resolution) || t.Kind == "policy" && t.RecoveryRunID == 0 {
					return ErrConflict
				}
				t.State, t.ReviewedBy = "closed", actor
				if t.Kind == "execution" && t.Signal != gatewayUnknownSignal {
					if e = queueVerificationRetest(ctx, tx, ws); e != nil {
						return e
					}
				}
			}
		}
		next := "acknowledged"
		if t.State == "closed" {
			next = "resolved"
		}
		var credential int64
		if e = tx.QueryRow(ctx, `UPDATE plume.ai_defense_cases SET state=$3,revision=revision+1,changed_at=clock_timestamp()
     WHERE workspace_id=$1 AND id=$2 AND state<>'resolved' RETURNING credential_id`, ws, t.CaseID, next).Scan(&credential); e != nil {
			return e
		}
		if t.State == "closed" && credential > 0 {
			if e = checkDefenseHold(ctx, tx, ws, credential); errors.Is(e, ErrForbidden) {
				return ErrConflict
			} else if e != nil {
				return e
			}
		}
		if _, e = tx.Exec(ctx, `UPDATE plume.security_work_items SET owner_id=$3,state=$4,submitted_by=NULLIF($5::bigint,0),reviewed_by=NULLIF($6::bigint,0),
   resolution=$7,evidence_digest=$8,revision=revision+1,changed_at=clock_timestamp(),closed_at=CASE WHEN $4='closed' THEN clock_timestamp() END
   WHERE workspace_id=$1 AND id=$2`, ws, id, t.OwnerID, t.State, t.SubmittedBy, t.ReviewedBy, t.Resolution, t.EvidenceDigest); e != nil {
			return e
		}
		if _, e = tx.Exec(ctx, `INSERT INTO plume.security_work_events(workspace_id,work_id,revision,actor_id,action,assigned_to,resolution,evidence_digest)
   VALUES($1,$2,$3,$4,$5,NULLIF($6::bigint,0),$7,$8)`, ws, id, c.Revision+1, actor, c.Action, assign, t.Resolution, t.EvidenceDigest); e != nil {
			return e
		}
		if e = defenseAction(ctx, tx, ws, t.CaseID, credential, actor, 0, "work_"+c.Action, nil); e != nil {
			return e
		}
		return identityAudit(ctx, tx, ws, actor, "operations.work_changed", "work", map[string]any{"id": id, "revision": t.Revision + 1, "action": c.Action, "resolution": t.Resolution})
	}))
}
