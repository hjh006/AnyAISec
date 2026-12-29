package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
	"github.com/jackc/pgx/v5"
)

type ResultReceipt struct {
	ID       int64 `json:"id"`
	Replayed bool  `json:"replayed"`
}

func validReport(in aisecurity.ResultEnvelope) bool {
	now := time.Now()
	return in.Version == 1 && in.Result.Valid() && !in.Result.ObservedAt.After(now.Add(5*time.Minute)) && in.Result.ObservedAt.After(now.Add(-aiRuntimeObservationDays*24*time.Hour))
}

// Idempotency and the business effects share a transaction, including source
// counters and quota settlement. Concurrent retries cannot double-apply them.
func insertResult(ctx context.Context, tx pgx.Tx, ws int64, sourceID *int64, in aisecurity.ResultEnvelope) (out ResultReceipt, err error) {
	result := in.Result
	result.ObservedAt = result.ObservedAt.UTC()
	body, err := json.Marshal(result)
	if err != nil {
		return out, err
	}
	// Identity values are allocated before commit. Hold this workspace's result
	// lock until commit so an ascending cursor cannot pass an invisible row.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('plume:structured-result-cursor',$1))`, ws); err != nil {
		return out, err
	}
	// A source, cursor or unique-key lock can delay insertion beyond the age
	// accepted at the HTTP boundary. Check database time after insertion so
	// the transaction cannot revive a result that cleanup already removed.
	var fresh bool
	err = tx.QueryRow(ctx, `INSERT INTO plume.structured_results(workspace_id,source_id,event_id,reservation_id,result,observed_at)
		VALUES($1,$2,$3,NULLIF($4,''),$5,$6) ON CONFLICT DO NOTHING
		RETURNING id,observed_at>clock_timestamp()-$7::integer*interval '24 hours' AND observed_at<=clock_timestamp()+interval '5 minutes'`,
		ws, sourceID, result.EventID, in.ReservationID, body, result.ObservedAt, aiRuntimeObservationDays).Scan(&out.ID, &fresh)
	if err == nil && !fresh {
		return ResultReceipt{}, ErrInvalid
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	// A previously admitted retry may have waited for the source or cursor lock.
	// Only acknowledge the original receipt while the tenant still retains it.
	var equal bool
	err = tx.QueryRow(ctx, `SELECT id, result=$5::jsonb AND reservation_id IS NOT DISTINCT FROM NULLIF($4,'') FROM plume.retained_structured_results WHERE workspace_id=$1 AND COALESCE(source_id,0)=COALESCE($2::bigint,0) AND event_id=$3`, ws, sourceID, result.EventID, in.ReservationID, body).Scan(&out.ID, &equal)
	if errors.Is(err, pgx.ErrNoRows) {
		return ResultReceipt{}, ErrInvalid
	}
	if err != nil {
		return out, err
	}
	if !equal {
		return out, ErrConflict
	}
	out.Replayed = true
	return out, nil
}

func (s *Store) ReceiveGatewayResult(ctx context.Context, slug string, in aisecurity.ResultEnvelope) (out ResultReceipt, err error) {
	return s.ReceiveGatewayResultWithProof(ctx, slug, in, "")
}
func (s *Store) ReceiveGatewayResultWithProof(ctx context.Context, slug string, in aisecurity.ResultEnvelope, proof string) (out ResultReceipt, err error) {
	r := in.Result
	if proof != "" && (in.ReservationID != "" || !r.GatewayKind() || r.Decision != "deny" || r.Execution.Attempted) {
		return out, ErrInvalid
	}
	if !validReport(in) || in.ReservationID != "" && (!aisecurity.ValidResultID(in.ReservationID) || !gatewayHash.MatchString(in.Binding)) || in.ReservationID == "" && in.Binding != "" {
		return out, ErrInvalid
	}
	if r.GatewayKind() {
		if r.Stage != "completed" && (r.Stage != "decision" || r.Decision != "deny" && r.Decision != "approval_required") || in.ReservationID == "" && (r.Execution.Attempted || r.Decision == "allow") {
			return out, ErrInvalid
		}
	} else if in.ReservationID != "" {
		return out, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var ws int64
		if e := tx.QueryRow(ctx, `SELECT id FROM plume.workspaces WHERE slug=$1`, slug).Scan(&ws); e != nil {
			return storeError(e)
		}
		if e := checkNodeAuthority(ctx, tx, ws, "gateway"); e != nil {
			return e
		}
		var saved gatewayReservationEvidence
		if in.ReservationID != "" {
			if e := tx.QueryRow(ctx, `SELECT authorized FROM plume.ai_gateway_reservations WHERE workspace_id=$1 AND id=$2`, ws, in.ReservationID).Scan(&saved); e != nil {
				if errors.Is(e, pgx.ErrNoRows) {
					return ErrForbidden
				}
				return e
			}
			if saved.RequestDigest != in.Binding || saved.Kind != r.Kind ||
				r.MediaCount < len(saved.MediaDigests) ||
				r.MediaCount > 0 && (saved.RequiredMediaInspectionVersion != r.MediaVersion || saved.MediaInspectionVersion != "" && saved.MediaInspectionVersion != r.MediaVersion) {
				return ErrForbidden
			}
		}
		var e error
		out, e = insertResult(ctx, tx, ws, nil, in)
		if e != nil || out.Replayed {
			return e
		}
		binding := defenseBinding{CredentialID: saved.CredentialID, GatewayRevision: saved.ConfigRevision}
		if in.ReservationID == "" {
			if binding, e = gatewayDenialBinding(ctx, tx, ws, slug, proof, r); e != nil {
				return e
			}
		}
		if r.TextRepair != "" {
			if saved.RepairRevision <= 0 || saved.Kind != "model" || saved.ResponseFormat != "openai_chat" {
				return ErrForbidden
			}
			if e = defenseAction(ctx, tx, ws, 0, saved.CredentialID, 0, saved.RepairRevision, "repair_"+r.TextRepair, nil); e != nil {
				return e
			}
		}
		if e = defenseResult(ctx, tx, ws, "gateway", 0, out.ID, r, binding); e != nil {
			return e
		}
		if in.ReservationID != "" {
			audit := r.Audit()
			d := &audit.Decision
			d.RequestDigest, d.CatalogDigest, d.ApplicationID, d.PrincipalID = saved.RequestDigest, saved.CatalogDigest, saved.ApplicationID, saved.PrincipalID
			audit.RequestID = saved.RequestID
			if audit.AttemptID == "" {
				audit.AttemptID = r.EventID
			}
			d.TaskID, d.LeaseChainDigest, d.LeaseProtocolVersion = saved.TaskID, saved.LeaseChainDigest, saved.LeaseProtocolVersion
			if saved.TaskID != "" {
				task, e := gatewayTask(ctx, tx, ws, saved.TaskID)
				if e != nil {
					return e
				}
				d.TaskPurpose, d.TaskScopeDigest = task.Purpose, task.ScopeDigest
				if !resultSourcePinsMatch(saved) {
					return ErrForbidden
				}
				for _, source := range saved.TaskSources {
					d.AllowedDocumentIDs = append(d.AllowedDocumentIDs, source.DocumentID)
				}
			}
			// Only references already pinned on admission may be used for settlement.
			d.SourceDigests, d.MediaDigests, d.MediaInspectionVersion = saved.SourceDigests, saved.MediaDigests, saved.MediaInspectionVersion
			if e = settleGatewayTx(ctx, tx, GatewaySettlement{WorkspaceSlug: slug, ReservationID: in.ReservationID, RequestDigest: saved.RequestDigest, Audit: &audit}); e != nil {
				return e
			}
			// A tool may already have acted when its response is lost. Bind the
			// review to the server-issued reservation, never a caller request ID,
			// task group or a similarly numbered independent-source receipt.
			if r.Stage == "completed" && r.Kind == "tool" && r.Execution.Attempted && r.Execution.Outcome == "unknown" {
				return openSecurityWork(ctx, tx, ws, 0, []workSignal{{
					Kind: "execution", Signal: gatewayUnknownSignal, Target: assessmentDigest("gateway/tool/" + in.ReservationID),
					SourceID: out.ID, Ref: saved.TaskID, Priority: 1,
				}})
			}
			if r.Stage == "completed" && r.Decision == "allow" && r.Execution.Attempted && !r.Execution.CacheHit && r.Execution.Outcome == "succeeded" {
				return witnessDefenseRecovery(ctx, tx, ws, saved.CredentialID, out.ID, in.ReservationID)
			}
			return nil
		}
		if !r.GatewayKind() {
			return nil
		}
		return identityAudit(ctx, tx, ws, 0, "gateway.call_denied", "denial", denialCallSummary(r.Kind, r.Decision, r.Code, false))
	})
	return out, storeError(err)
}

type StructuredResultItem struct {
	ID     int64             `json:"id"`
	Result aisecurity.Result `json:"result"`
}

type StructuredResultPage struct {
	Items      []StructuredResultItem `json:"items"`
	NextCursor int64                  `json:"nextCursor"`
	HasMore    bool                   `json:"hasMore"`
}

func (s *Store) StructuredResults(ctx context.Context, ws, actor, after int64, limit int) (out StructuredResultPage, err error) {
	out = StructuredResultPage{Items: []StructuredResultItem{}, NextCursor: after}
	if after < 0 || limit < 1 || limit > 500 {
		return out, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		rows, e := tx.Query(ctx, `SELECT e.id,e.result FROM plume.retained_structured_results e
			WHERE e.workspace_id=$1 AND e.id>$2
			ORDER BY e.id LIMIT $3`, ws, after, limit+1)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			if len(out.Items) == limit {
				out.HasMore = true
				break
			}
			var row StructuredResultItem
			if e = rows.Scan(&row.ID, &row.Result); e != nil {
				return e
			}
			out.Items = append(out.Items, row)
			out.NextCursor = row.ID
		}
		return rows.Err()
	})
	return
}

// ReceiveSourceResult records evidence within the registered source scope.
// An independent source has no authority to reserve or settle executions.
func (s *Store) ReceiveSourceResult(ctx context.Context, tokenHash string, in aisecurity.ResultEnvelope) (out AISecurityRuntimeReceipt, err error) {
	if !validReport(in) || in.Result.TextRepair != "" || in.ReservationID != "" || in.Binding != "" || !securityHex(tokenHash, 64) {
		return out, ErrInvalid
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		var ws, source int64
		var count int
		var app, catalog string
		var key flowResultKey
		e := tx.QueryRow(ctx, `SELECT s.workspace_id,s.id,s.application_id,s.catalog_digest,s.receipt_count,w.data_flow_result_key FROM plume.ai_security_runtime_sources s JOIN plume.workspaces w ON w.id=s.workspace_id WHERE token_hash=$1 AND revoked_at IS NULL AND EXISTS(SELECT 1 FROM plume.memberships m WHERE m.workspace_id=s.workspace_id AND m.user_id=s.created_by AND m.role='owner') FOR UPDATE OF s`, tokenHash).Scan(&ws, &source, &app, &catalog, &count, &key)
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrAutomationUnauthorized
		}
		if e != nil {
			return e
		}
		rc, e := insertResult(ctx, tx, ws, &source, in)
		if e != nil {
			return e
		}
		out.ID, out.Replayed = rc.ID, rc.Replayed
		if in.Result.GatewayKind() {
			if rc.Replayed {
				e := tx.QueryRow(ctx, `SELECT id FROM plume.retained_ai_runtime_events WHERE source_id=$1 AND event_id=$2`, source, in.Result.EventID).Scan(&out.ID)
				if errors.Is(e, pgx.ErrNoRows) {
					return ErrInvalid
				}
				return e
			}
			// A customer can replay an old audit file after upgrading the sender.
			// Compare its result projection and preserve the original receipt and counters.
			var old aisecurity.AuditRecord
			e := tx.QueryRow(ctx, `SELECT id,record FROM plume.ai_security_runtime_events WHERE source_id=$1 AND event_id=$2`, source, in.Result.EventID).Scan(&out.ID, &old)
			if e == nil {
				prev, err := aisecurity.ProjectResult(old)
				in.Result.ObservedAt = in.Result.ObservedAt.UTC()
				if err != nil || gatewayDigest(prev) != gatewayDigest(in.Result) {
					return ErrConflict
				}
				out.Replayed = true
				_, e = tx.Exec(ctx, `UPDATE plume.structured_results SET historical_source_replay=true WHERE id=$1`, rc.ID)
				return e
			}
			if !errors.Is(e, pgx.ErrNoRows) {
				return e
			}
		}
		if rc.Replayed {
			return nil
		}
		if count >= aiRuntimeReceiptLimit {
			return ErrAIRuntimeReceiptLimit
		}
		if in.Result.GatewayKind() {
			a := in.Result.Audit()
			a.Decision.ApplicationID, a.Decision.CatalogDigest = app, catalog
			body, e := json.Marshal(a)
			if e != nil {
				return e
			}
			if e = tx.QueryRow(ctx, `INSERT INTO plume.ai_security_runtime_events(source_id,event_id,payload_digest,record) VALUES($1,$2,$3,$4) RETURNING id`, source, a.EventID, assessmentDigest(scenarioCanonicalJSON(body)), body).Scan(&out.ID); e != nil {
				return storeError(e)
			}
		}
		if in.Result.GatewayKind() {
			if e = queueReceiptRecheck(ctx, tx, ws, source, rc.ID, key.ref("ai-decision-app", app), catalog, in.Result); e != nil {
				return e
			}
		}
		if e = defenseResult(ctx, tx, ws, "runtime", source, rc.ID, in.Result, defenseBinding{}); e != nil {
			return e
		}
		_, e = tx.Exec(ctx, `UPDATE plume.ai_security_runtime_sources SET receipt_count=receipt_count+1,last_seen=GREATEST(last_seen,now()),last_observed_at=GREATEST(last_observed_at,$2) WHERE id=$1`, source, in.Result.ObservedAt)
		return e
	})
	return out, storeError(err)
}

// Fetch the authoritative terminal receipt already bound to this tenant and step.
// The node cannot submit another audit object, document payload, or source digest.
func (s *Store) resultTaskCompletion(ctx context.Context, slug string, in gatewaygovernance.TaskResultCompletion) (out gatewaygovernance.TaskCompleteInput, err error) {
	receiptID, byRef := taskReceiptRow(in.EventID)
	if !aisecurity.ValidResultID(in.EventID) && !byRef || len(in.DocumentIDs) != 0 {
		return out, ErrInvalid
	}
	out.TaskCheckInput = in.TaskCheckInput
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: pgx.ReadOnly, IsoLevel: pgx.RepeatableRead}, func(tx pgx.Tx) error {
		var saved gatewayReservationEvidence
		var stepRow, ws int64
		var rawStep, digest string
		// Both the original node receipt and the workspace-issued human
		// reference must resolve to the exact still-retained admitted step.
		filter := "e.event_id=$2"
		var lookup any = in.EventID
		if byRef {
			filter = "e.id=$2"
			lookup = receiptID
		}
		e := tx.QueryRow(ctx, `SELECT w.id,s.id,s.step_id,s.step_digest,r.authorized,r.last_audit
			FROM plume.retained_structured_results e JOIN plume.workspaces w ON w.id=e.workspace_id
			JOIN plume.ai_gateway_reservations r ON r.id=e.reservation_id AND r.workspace_id=e.workspace_id
			JOIN plume.ai_gateway_task_steps s ON s.workspace_id=r.workspace_id AND s.task_id=r.authorized->>'taskId'
			  AND s.step_id=r.authorized->>'taskStepId' AND s.step_digest=r.authorized->>'taskStepDigest'
			WHERE w.slug=$1 AND `+filter+` AND e.source_id IS NULL AND r.last_audit->>'eventId'=e.event_id AND s.task_id=$3`,
			slug, lookup, in.TaskID).Scan(&ws, &stepRow, &rawStep, &digest, &saved, &out.Audit)
		if errors.Is(e, pgx.ErrNoRows) {
			return ErrForbidden
		}
		if e != nil {
			return e
		}
		if byRef || in.TaskStepID != rawStep || in.TaskStepDigest != digest {
			key, e := loadFlowResultKey(ctx, tx, ws)
			if e != nil {
				return e
			}
			if byRef && !matchesTaskReceipt(key, in.TaskID, stepRow, receiptID, in.EventID) {
				return ErrForbidden
			}
			if in.TaskStepID != rawStep || in.TaskStepDigest != digest {
				id, proof := taskStepRefs(key, in.TaskID, stepRow, digest)
				if in.TaskStepID != id || in.TaskStepDigest != proof {
					return ErrForbidden
				}
				out.TaskStepID, out.TaskStepDigest = rawStep, digest
			}
		}
		if !resultSourcePinsMatch(saved) {
			return ErrForbidden
		}
		out.Sources = saved.TaskSources
		return nil
	})
	return
}
func (s *Store) CompleteGatewayResultTask(ctx context.Context, in gatewaygovernance.TaskResultCompletion) (out gatewaygovernance.TaskGrant, err error) {
	fact, e := s.resultTaskCompletion(ctx, in.WorkspaceSlug, in)
	if e != nil {
		return out, e
	}
	return s.completeGatewayTask(ctx, fact)
}

func resultSourcePinsMatch(saved gatewayReservationEvidence) bool {
	if len(saved.TaskSources) != len(saved.SourceDigests) {
		return false
	}
	for _, src := range saved.TaskSources {
		if !slices.Contains(saved.SourceDigests, gatewayDigest(src)) {
			return false
		}
	}
	return true
}
