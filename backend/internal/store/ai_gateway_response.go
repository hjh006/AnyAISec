package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

// GatewayResponseTarget contains only the controls bound by the gateway's own
// admission ledger. Independently uploaded events cannot select a target.
type GatewayResponseTarget struct {
	AuditSequence    int64                      `json:"auditSequence,omitempty"`
	ReservationID    string                     `json:"reservationId,omitempty"`
	ApplicationID    string                     `json:"applicationId"`
	PrincipalID      string                     `json:"principalId"`
	RequestID        string                     `json:"requestId"`
	Kind             string                     `json:"kind"`
	Destination      string                     `json:"destination,omitempty"`
	Decision         string                     `json:"decision,omitempty"`
	ExecutionStatus  string                     `json:"executionStatus"`
	ReservationState string                     `json:"reservationState,omitempty"`
	ObservedAt       time.Time                  `json:"observedAt"`
	Task             *GatewayResponseTask       `json:"task,omitempty"`
	Credential       *GatewayResponseCredential `json:"credential,omitempty"`
}

type GatewayResponseTask struct {
	ID         string    `json:"id"`
	Purpose    string    `json:"purpose"`
	RootTaskID string    `json:"rootTaskId"`
	Status     string    `json:"status"`
	Revision   int64     `json:"revision"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

type GatewayResponseCredential struct {
	ID                int64      `json:"id"`
	Name              string     `json:"name"`
	WorkloadBindingID *int64     `json:"workloadBindingId,omitempty"`
	RevokedAt         *time.Time `json:"revokedAt,omitempty"`
	ExpiresAt         *time.Time `json:"expiresAt,omitempty"`
	Enabled           bool       `json:"enabled"`
}

func gatewayResponseTask(ctx context.Context, tx pgx.Tx, ws int64, record aisecurity.AuditRecord, stepID, stepDigest string) (*GatewayResponseTask, string, error) {
	d := record.Decision
	if !gatewayRuntimeID.MatchString(d.TaskID) || !gatewayRuntimeID.MatchString(stepID) || !gatewayHash.MatchString(stepDigest) {
		return nil, "", nil
	}
	var task GatewayResponseTask
	var tool, model string
	err := tx.QueryRow(ctx, `
		SELECT t.id,t.configuration->>'purpose',t.root_task_id,t.status,t.revision,t.updated_at,s.tool_id,s.model_id
		FROM plume.ai_gateway_tasks t JOIN plume.ai_gateway_task_steps s
		  ON s.workspace_id=t.workspace_id AND s.task_id=t.id
		WHERE t.workspace_id=$1 AND t.id=$2 AND s.step_id=$3 AND s.step_digest=$4
		  AND t.application_id=$5 AND t.principal_id=$6 AND ($7='' OR t.scope_digest=$7)
		  AND t.configuration->>'catalogDigest'=$8 AND ($9='' OR t.configuration->>'purpose'=$9) AND s.kind=$10
	`, ws, d.TaskID, stepID, stepDigest, d.ApplicationID, d.PrincipalID, d.TaskScopeDigest, d.CatalogDigest, d.TaskPurpose, d.Kind).
		Scan(&task.ID, &task.Purpose, &task.RootTaskID, &task.Status, &task.Revision, &task.UpdatedAt, &tool, &model)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", nil
	}
	if model != "" {
		return &task, model, err
	}
	return &task, tool, err
}

func gatewayResponseFromReservation(ctx context.Context, tx pgx.Tx, ws int64, reservationID string, record *aisecurity.AuditRecord, observedAt time.Time) (GatewayResponseTarget, error) {
	var out GatewayResponseTarget
	var admission GatewayAuthorization
	var application, requestID, state string
	var credentialID int64
	var raw []byte
	if err := tx.QueryRow(ctx, `
		SELECT application_id,credential_id,request_id,state,authorized
		FROM plume.ai_gateway_reservations WHERE workspace_id=$1 AND id=$2
	`, ws, reservationID).Scan(&application, &credentialID, &requestID, &state, &raw); err != nil {
		return out, storeError(err)
	}
	if json.Unmarshal(raw, &admission) != nil || application != admission.ApplicationID ||
		credentialID != admission.CredentialID || requestID != admission.RequestID ||
		!gatewayHash.MatchString(admission.RequestDigest) || reservationID != admission.ReservationID {
		return out, ErrConflict
	}
	out = GatewayResponseTarget{ReservationID: reservationID, ApplicationID: application, PrincipalID: admission.PrincipalID,
		RequestID: requestID, Kind: admission.Kind, Destination: admission.ModelID, ReservationState: state, ObservedAt: observedAt,
		ExecutionStatus: "awaiting_result"}
	if record == nil {
		record = &aisecurity.AuditRecord{Decision: aisecurity.Decision{ApplicationID: admission.ApplicationID,
			PrincipalID: admission.PrincipalID, CatalogDigest: admission.CatalogDigest, TaskID: admission.TaskID, Kind: admission.Kind}}
	} else {
		d := record.Decision
		if record.RequestID != requestID || d.RequestDigest != admission.RequestDigest || d.ApplicationID != application ||
			d.PrincipalID != admission.PrincipalID || d.TaskID != admission.TaskID || d.CatalogDigest != admission.CatalogDigest || d.Kind != admission.Kind {
			return GatewayResponseTarget{}, ErrConflict
		}
		if err := tx.QueryRow(ctx, `
			SELECT 1 FROM plume.ai_gateway_runtime_events WHERE workspace_id=$1 AND event_id=$2 AND reservation_id=$3
		`, ws, record.EventID, reservationID).Scan(new(int)); err != nil {
			return GatewayResponseTarget{}, storeError(err)
		}
		out.Decision, out.ExecutionStatus = d.Outcome, record.Execution.Outcome
	}
	task, destination, err := gatewayResponseTask(ctx, tx, ws, *record, admission.TaskStepID, admission.TaskStepDigest)
	if err != nil {
		return GatewayResponseTarget{}, err
	}
	out.Task = task
	if destination != "" {
		out.Destination = destination
	}
	var credential GatewayResponseCredential
	err = tx.QueryRow(ctx, `
		SELECT id,workload_binding_id,revoked_at,expires_at,enabled
		FROM plume.ai_gateway_credentials WHERE workspace_id=$1 AND id=$2 AND application_id=$3
	`, ws, credentialID, application).Scan(&credential.ID, &credential.WorkloadBindingID,
		&credential.RevokedAt, &credential.ExpiresAt, &credential.Enabled)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return GatewayResponseTarget{}, err
	}
	if err == nil {
		credential.Name = "credential-" + strconv.FormatInt(credential.ID, 10)
		out.Credential = &credential
	}
	return out, nil
}

// Human-readable historical inputs are not control keys. Task and credential
// actions use the platform IDs, workspace and current revision returned below.
func projectGatewayResponse(ctx context.Context, tx pgx.Tx, ws int64, out *GatewayResponseTarget) error {
	if !slices.Contains([]string{"model", "rag", "tool"}, out.Kind) ||
		!slices.Contains([]string{"", "allow", "deny"}, out.Decision) ||
		!slices.Contains([]string{"awaiting_result", "not_attempted", "succeeded", "failed", "unknown", "blocked_output"}, out.ExecutionStatus) {
		return ErrConflict
	}
	key, err := loadFlowResultKey(ctx, tx, ws)
	if err != nil {
		return err
	}
	out.ApplicationID = gatewayHistoryAlias(key, "application", out.ApplicationID, nil)
	out.PrincipalID = gatewayHistoryAlias(key, "principal", out.PrincipalID, nil)
	if out.ReservationID != "" {
		if !gatewayReserveID.MatchString(out.ReservationID) {
			return ErrConflict
		}
		out.RequestID = "call-" + out.ReservationID
	} else {
		out.RequestID = "audit-" + strconv.FormatInt(out.AuditSequence, 10)
	}
	if out.Task != nil {
		if !gatewayReserveID.MatchString(out.Task.ID) || !gatewayReserveID.MatchString(out.Task.RootTaskID) {
			return ErrConflict
		}
		out.Task.Purpose = gatewayHistoryAlias(key, "purpose", out.Task.Purpose, nil)
	}
	if out.Destination != "" {
		cfg, err := gatewayConfig(ctx, tx, ws, "")
		if err != nil {
			return err
		}
		names := newGatewayHistoryCatalog(cfg).models
		if out.Kind == "tool" {
			names = map[string]bool{}
			for _, app := range cfg.Applications {
				for _, tool := range app.ToolIDs {
					names[tool] = true
				}
			}
		}
		out.Destination = gatewayHistoryAlias(key, out.Kind, out.Destination, names)
	}
	return nil
}

func (s *Store) GatewayAuditResponseTarget(ctx context.Context, ws, actor, sequence int64) (out GatewayResponseTarget, err error) {
	if sequence < 1 {
		return out, ErrInvalid
	}
	page, err := s.gatewayAudit(ctx, ws, actor, sequence-1, 1, false, false, "")
	if err != nil {
		return out, err
	}
	if !page.Valid {
		return out, ErrConflict
	}
	if len(page.Items) != 1 || page.Items[0].Sequence != sequence {
		return out, ErrNotFound
	}
	anchor := page.Items[0]
	var wrapper struct {
		Audit      aisecurity.AuditRecord `json:"audit"`
		StepID     string                 `json:"stepId"`
		StepDigest string                 `json:"stepDigest"`
	}
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, err := checkRole(ctx, tx, ws, actor, false); err != nil {
			return err
		}
		// Re-open only the requested row behind its verified chain hash.
		// Historical originals remain internal to this authorization check.
		event := GatewayAuditEvent{WorkspaceID: ws, Sequence: sequence}
		var raw string
		if err := tx.QueryRow(ctx, `SELECT actor_id,action,target,payload,occurred_at,previous_hash,hash FROM plume.ai_gateway_audit
			WHERE workspace_id=$1 AND sequence=$2`, ws, sequence).Scan(&event.ActorID, &event.Action, &event.Target, &raw, &event.OccurredAt, &event.PreviousHash, &event.Hash); err != nil {
			return storeError(err)
		}
		event.Payload = json.RawMessage(raw)
		if event.Hash != anchor.Hash || gatewayAuditHash(event) != anchor.Hash {
			return ErrConflict
		}
		summary, current := readCallSummary(event)
		var terminal *aisecurity.AuditRecord
		switch event.Action {
		case "gateway.call_reserved":
			if !current {
				var bound bool
				err := tx.QueryRow(ctx, `SELECT r.request_id=a.payload::jsonb->>'requestId' AND
					r.authorized->>'requestDigest'=a.payload::jsonb->>'requestDigest' AND r.application_id=a.payload::jsonb->>'applicationId'
					AND r.credential_id::text=a.payload::jsonb->>'credentialId' AND r.authorized->>'kind'=a.payload::jsonb->>'kind'
					FROM plume.ai_gateway_reservations r JOIN plume.ai_gateway_audit a ON a.workspace_id=r.workspace_id AND a.target=r.id
					WHERE a.workspace_id=$1 AND a.sequence=$2`, ws, sequence).Scan(&bound)
				if err != nil || !bound {
					return ErrConflict
				}
			}
		case "gateway.call_unknown", "gateway.call_settled":
			if current {
				if err := tx.QueryRow(ctx, `SELECT 1 FROM plume.ai_gateway_runtime_events WHERE workspace_id=$1 AND reservation_id=$2 AND audit_sequence=$3`, ws, event.Target, sequence).Scan(new(int)); err != nil {
					return storeError(err)
				}
			} else {
				if event.Action == "gateway.call_unknown" {
					err = json.Unmarshal(event.Payload, &wrapper.Audit)
				} else {
					err = json.Unmarshal(event.Payload, &wrapper)
				}
				if err != nil {
					return ErrConflict
				}
				terminal = &wrapper.Audit
				var slug, digest string
				if err := tx.QueryRow(ctx, `SELECT w.slug,g.event_hash FROM plume.ai_gateway_runtime_events g JOIN plume.workspaces w ON w.id=g.workspace_id
					WHERE g.workspace_id=$1 AND g.reservation_id=$2 AND g.event_id=$3`, ws, event.Target, terminal.EventID).Scan(&slug, &digest); err != nil {
					return storeError(err)
				}
				if digest != gatewayDigest(GatewaySettlement{WorkspaceSlug: slug, ReservationID: event.Target, RequestDigest: terminal.Decision.RequestDigest, Audit: terminal}) {
					return ErrConflict
				}
			}
		case "gateway.task_step_completed":
			if current {
				var evidence []byte
				if err := tx.QueryRow(ctx, `SELECT step_id,step_digest,closure_evidence FROM plume.ai_gateway_task_steps WHERE workspace_id=$1
					AND task_id=$2 AND id=$3 AND status IN ('completed','closed')`, ws, event.Target, summary.StepRowID).Scan(&wrapper.StepID, &wrapper.StepDigest, &evidence); err != nil {
					return storeError(err)
				}
				if err := json.Unmarshal(evidence, &wrapper.Audit); err != nil || wrapper.Audit.Decision.Kind != summary.Kind ||
					wrapper.Audit.Decision.Outcome != summary.Decision || wrapper.Audit.Execution.Outcome != summary.Execution {
					return ErrConflict
				}
			} else if err := json.Unmarshal(event.Payload, &wrapper); err != nil {
				return ErrConflict
			}
			if wrapper.Audit.Decision.TaskID != event.Target {
				return ErrConflict
			}
			record := wrapper.Audit
			task, destination, err := gatewayResponseTask(ctx, tx, ws, record, wrapper.StepID, wrapper.StepDigest)
			if err != nil {
				return err
			}
			if task == nil {
				return ErrNotFound
			}
			out = GatewayResponseTarget{AuditSequence: sequence, ApplicationID: record.Decision.ApplicationID,
				PrincipalID: record.Decision.PrincipalID, RequestID: record.RequestID, Kind: record.Decision.Kind,
				Destination: destination, Decision: record.Decision.Outcome, ExecutionStatus: record.Execution.Outcome,
				ObservedAt: event.OccurredAt, Task: task}
			return projectGatewayResponse(ctx, tx, ws, &out)
		default:
			return ErrNotFound
		}
		var err error
		out, err = gatewayResponseFromReservation(ctx, tx, ws, event.Target, terminal, event.OccurredAt)
		if err != nil {
			return err
		}
		if current {
			if summary.Kind != out.Kind {
				return ErrConflict
			}
			if event.Action == "gateway.call_reserved" {
				if out.Credential != nil && out.Credential.ID != summary.CredentialID {
					return ErrConflict
				}
			} else {
				out.Decision, out.ExecutionStatus = summary.Decision, summary.Execution
			}
		}
		out.AuditSequence = sequence
		return projectGatewayResponse(ctx, tx, ws, &out)
	})
	return out, storeError(err)
}

func gatewayReceiptResponseTarget(ctx context.Context, tx pgx.Tx, ws int64, receipt AISecurityRuntimeEvent) (*GatewayResponseTarget, error) {
	var reservationID, eventHash, slug string
	// The same event ID is insufficient: uploaded source facts must exactly
	// match a terminal gateway record independently accepted for the reservation.
	err := tx.QueryRow(ctx, `
		SELECT g.reservation_id,g.event_hash,w.slug FROM plume.ai_gateway_runtime_events g
		JOIN plume.workspaces w ON w.id=g.workspace_id
		WHERE g.workspace_id=$1 AND g.event_id=$2
	`, ws, receipt.EventID).Scan(&reservationID, &eventHash, &slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	settlement := GatewaySettlement{WorkspaceSlug: slug, ReservationID: reservationID, RequestDigest: receipt.RequestDigest, Audit: &receipt.Record}
	if gatewayDigest(settlement) != eventHash {
		return nil, nil
	}
	out, err := gatewayResponseFromReservation(ctx, tx, ws, reservationID, &receipt.Record, receipt.OccurredAt)
	if err != nil {
		return nil, err
	}
	if err := projectGatewayResponse(ctx, tx, ws, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
