package store

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/receipt"
	"github.com/hjh006/scarlet-plume/backend/pkg/aiagentinventory"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func gatewayAuditHash(e GatewayAuditEvent) string { return gatewaygovernance.HashEvent(e) }

const gatewayInvoiceAuditSummary = `{"invoiceMatched":true,"summaryVersion":1}`

// Verify original event bytes before publishing their summary or chain anchor.
func publicAuditEvent(event GatewayAuditEvent, browser bool) GatewayAuditEvent {
	if event.Action == "gateway.task_execution_lease_changed" || event.Action == "gateway.task_credential_binding_proposed" {
		return publicLeaseResultAudit(event, browser)
	}
	if callAuditAction(event.Action) {
		if _, ok := readCallSummary(event); ok {
			return event
		}
		anchor := withheldGatewayAuditEvent(event)
		if browser {
			// A list item still links to the membership-checked resolver by
			// sequence. Downloads use only canonical chain anchors.
			anchor.Action, anchor.OccurredAt = event.Action, event.OccurredAt
			if event.Action == "gateway.call_denied" {
				var old struct {
					Verified bool `json:"verified"`
					Audit    struct {
						Decision struct {
							Kind    string `json:"kind"`
							Outcome string `json:"outcome"`
							Code    string `json:"code"`
						} `json:"decision"`
					} `json:"audit"`
				}
				if json.Unmarshal(event.Payload, &old) == nil {
					kind := old.Audit.Decision.Kind
					switch kind {
					case "model", "tool", "rag", "discovery", "output", "unknown":
						d := old.Audit.Decision
						if d.Outcome == "deny" || d.Outcome == "approval_required" || d.Outcome == "unknown" {
							if !aisecurity.ValidResultCode(d.Code) {
								d.Code = ""
							}
							anchor.Payload, _ = json.Marshal(denialCallSummary(kind, d.Outcome, d.Code, old.Verified))
						}
					}
				}
			}
		}
		return anchor
	}

	switch event.Action {
	case "gateway.draft_prepared":
		var p aiPreparationAudit
		if event.Target == "ai_controls" && json.Unmarshal(event.Payload, &p) == nil && p.Revision > 0 && p.EvaluationID >= 0 && p.Invalidations >= 0 {
			if b, _ := json.Marshal(p); string(b) == string(event.Payload) {
				return event
			}
		}
		return withheldGatewayAuditEvent(event)
	case "gateway.intake_registered":
		var created []receipt.AIIntakeAssignment
		if event.Target == "ai_runtime" && json.Unmarshal(event.Payload, &created) == nil && len(created) > 0 && len(created) <= 100 {
			for _, item := range created {
				if item.SourceID < 1 || item.Application < 1 || !item.Created {
					return withheldGatewayAuditEvent(event)
				}
			}
			if b, _ := json.Marshal(created); string(b) == string(event.Payload) {
				return event
			}
		}
		return withheldGatewayAuditEvent(event)
	case "listener.policy_changed":
		var p ListenerPolicy
		if event.Target == "listener" && json.Unmarshal(event.Payload, &p) == nil && p.SourceID > 0 && listenerSource(p.Channel) != "" && p.RequireActivity != nil {
			if b, _ := json.Marshal(p); string(b) == string(event.Payload) {
				return event
			}
		}
		return withheldGatewayAuditEvent(event)
	case "inventory.customer_bound":
		return publicInventoryTransfer(event)
	case "discovery.schedule_changed":
		return publicDiscoverySettings(event)
	case "gateway.monitor_policy_changed":
		return publicMonitorAudit(event)
	case "gateway.workload_binding_saved", "gateway.workload_binding_revoked", "gateway.workload_token_exchanged":
		return publicWorkloadAudit(event, browser)
	case "gateway.task_created", "gateway.task_step_admitted", "gateway.task_cancelled", "gateway.task_completed":
		return taskAuditResult(event, browser)
	case "gateway.cache_hit", "gateway.cache_stored", "gateway.cache_completed":
		// Retired cache writers recorded content fingerprints in committed payloads.
	case "gateway.invoice_recorded":
		if gatewayReserveID.MatchString(event.Target) && string(event.Payload) == gatewayInvoiceAuditSummary {
			return event
		}
	case "endpoint_ai_review":
		if isEndpointAIReviewAuditSummary(event) {
			return event
		}
	case "agent.inventory_imported":
		if aiagentinventory.ValidManualSourceRef(event.Target) {
			return event
		}
	case "agent.inventory_source_created", "gateway.config_saved", "identity.settings", "gateway.credential_created":
		var summary struct {
			Version          int   `json:"summaryVersion"`
			Revision         int64 `json:"revision"`
			Enabled          bool  `json:"enabled"`
			SCIMEnabled      bool  `json:"scimEnabled"`
			GroupRoleCount   int   `json:"groupRoleCount"`
			ApplicationCount int   `json:"applicationCount"`
			ProviderCount    int   `json:"providerCount"`
			CredentialID     int64 `json:"credentialId"`
		}
		decoder := json.NewDecoder(bytes.NewReader(event.Payload))
		decoder.DisallowUnknownFields()
		if json.Valid(event.Payload) && decoder.Decode(&summary) == nil && summary.Version == 1 {
			return event
		}
	default:
		return event
	}
	return withheldGatewayAuditEvent(event)
}

func withheldGatewayAuditEvent(event GatewayAuditEvent) GatewayAuditEvent {
	return GatewayAuditEvent{WorkspaceID: event.WorkspaceID, Sequence: event.Sequence, PreviousHash: event.PreviousHash,
		Hash: event.Hash, PayloadWithheld: true}
}

// identityAudit appends a shared governance event inside the caller's transaction.
// The per-workspace head row serializes writers on every API and runtime node.
func identityAudit(ctx context.Context, tx pgx.Tx, ws, actor int64, action, target string, payload any) error {
	return identityAuditAfter(ctx, tx, &pgx.Batch{}, ws, actor, action, target, payload)
}

func oneGatewayRow(tag pgconn.CommandTag) error {
	if tag.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}

// Execute the caller's ordered writes and acquire the audit head in one
// round trip. Keep separate SQL statements so the lock sees the latest
// committed head, including when another node created it concurrently.
// Never issue the dependent append until every preceding write succeeded.
func identityAuditAfter(ctx context.Context, tx pgx.Tx, writes *pgx.Batch, ws, actor int64, action, target string, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	event := GatewayAuditEvent{WorkspaceID: ws, ActorID: actor, Action: action, Target: target, Payload: raw}
	writes.Queue(`INSERT INTO plume.ai_gateway_audit_heads(workspace_id) VALUES($1) ON CONFLICT DO NOTHING`, ws)
	writes.Queue(`SELECT sequence,head_hash FROM plume.ai_gateway_audit_heads WHERE workspace_id=$1 FOR UPDATE`, ws).QueryRow(func(row pgx.Row) error {
		return row.Scan(&event.Sequence, &event.PreviousHash)
	})
	if err := tx.SendBatch(ctx, writes).Close(); err != nil {
		return err
	}
	event.OccurredAt = time.Now().UTC().Truncate(time.Microsecond)
	event.Sequence++
	event.Hash = gatewayAuditHash(event)
	var appendEvent pgx.Batch
	appendEvent.Queue(`INSERT INTO plume.ai_gateway_audit(workspace_id,sequence,actor_id,action,target,payload,occurred_at,previous_hash,hash)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, ws, event.Sequence, actor, action, target, string(raw), event.OccurredAt, event.PreviousHash, event.Hash).Exec(oneGatewayRow)
	appendEvent.Queue(`UPDATE plume.ai_gateway_audit_heads SET sequence=$2,head_hash=$3 WHERE workspace_id=$1`, ws, event.Sequence, event.Hash).Exec(oneGatewayRow)
	return tx.SendBatch(ctx, &appendEvent).Close()
}

func (s *Store) GatewayAudit(ctx context.Context, ws, actor, after int64, limit int) (GatewayAuditPage, error) {
	return s.gatewayAudit(ctx, ws, actor, after, limit, false, true, "")
}

func (s *Store) GatewayAuditMachine(ctx context.Context, slug string, after int64, limit int) (GatewayAuditPage, error) {
	var ws int64
	if e := s.pool.QueryRow(ctx, `SELECT id FROM plume.workspaces WHERE slug=$1`, slug).Scan(&ws); e != nil {
		return GatewayAuditPage{}, storeError(e)
	}
	return s.gatewayAudit(ctx, ws, 0, after, limit, true, false, "")
}

func (s *Store) gatewayAudit(ctx context.Context, ws, actor, after int64, limit int, machine, browser bool, providerID string) (out GatewayAuditPage, err error) {
	if after < 0 || limit < 1 || limit > 500 || providerID != "" && !gatewayID.MatchString(providerID) {
		return out, ErrInvalid
	}
	out.WorkspaceID = ws
	out.Items = []GatewayAuditEvent{}
	out.Valid = true
	out.NextCursor = after
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if machine {
			if e := checkNodeAuthority(ctx, tx, ws, "audit"); e != nil {
				return e
			}
		}
		if !machine {
			if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
				return e
			}
		}
		if providerID != "" {
			// Only current management configuration can name a route filter.
			// Compare before binding the filter to any historical event data.
			cfg, err := gatewayConfig(ctx, tx, ws, "")
			if err != nil {
				return err
			}
			if !slices.ContainsFunc(cfg.Providers, func(p GatewayProvider) bool { return p.ID == providerID }) {
				return ErrInvalid
			}
			out.ProviderID = providerID
			out.RouteSequences = []int64{}
		}
		if e := tx.QueryRow(ctx, `SELECT COALESCE((SELECT sequence FROM plume.ai_gateway_audit_heads WHERE workspace_id=$1),0),COALESCE((SELECT head_hash FROM plume.ai_gateway_audit_heads WHERE workspace_id=$1),'')`, ws).Scan(&out.HeadSequence, &out.HeadHash); e != nil {
			return e
		}
		if after > out.HeadSequence {
			return ErrInvalid
		}
		if after > 0 {
			if e := tx.QueryRow(ctx, `SELECT hash FROM plume.ai_gateway_audit WHERE workspace_id=$1 AND sequence=$2`, ws, after).Scan(&out.PreviousHash); e != nil {
				return e
			}
		}
		rows, e := tx.Query(ctx, `SELECT a.sequence,a.actor_id,a.action,a.target,a.payload,a.occurred_at,a.previous_hash,a.hash,
			CASE WHEN $4::text='' THEN FALSE ELSE
				(EXISTS(SELECT 1 FROM plume.ai_gateway_reservations r WHERE r.workspace_id=a.workspace_id AND r.id=a.target AND r.authorized->>'providerId'=$4)
				OR COALESCE(a.payload::jsonb->>'providerId'=$4,false)) END
			FROM plume.ai_gateway_audit a WHERE a.workspace_id=$1 AND a.sequence>$2 ORDER BY a.sequence LIMIT $3`, ws, after, limit, providerID)
		if e != nil {
			return e
		}
		defer rows.Close()
		previous := out.PreviousHash
		for rows.Next() {
			event := GatewayAuditEvent{WorkspaceID: ws}
			var raw string
			var routeMatch bool
			if e = rows.Scan(&event.Sequence, &event.ActorID, &event.Action, &event.Target, &raw, &event.OccurredAt, &event.PreviousHash, &event.Hash, &routeMatch); e != nil {
				return e
			}
			event.OccurredAt = event.OccurredAt.UTC()
			event.Payload = json.RawMessage(raw)
			if event.Sequence != out.NextCursor+1 || event.PreviousHash != previous || gatewayAuditHash(event) != event.Hash {
				out.Valid = false
			}
			out.NextCursor = event.Sequence
			previous = event.Hash
			item := publicAuditEvent(event, browser)
			if routeMatch && (!item.PayloadWithheld || callAuditAction(event.Action)) {
				out.RouteSequences = append(out.RouteSequences, event.Sequence)
			}
			out.Items = append(out.Items, item)
		}
		if e = rows.Err(); e != nil {
			return e
		}
		if len(out.Items) < limit && out.NextCursor < out.HeadSequence {
			out.Valid = false
		}
		if out.NextCursor == out.HeadSequence && previous != out.HeadHash {
			out.Valid = false
		}
		return nil
	})
	return
}

// GatewayAuditRoute projects a selected route over an authenticated chain page.
// Keeping all page events preserves independently verifiable sequence continuity.
func (s *Store) GatewayAuditRoute(ctx context.Context, ws, actor int64, after int64, limit int, providerID string) (out GatewayAuditPage, err error) {
	return s.gatewayAudit(ctx, ws, actor, after, limit, false, true, providerID)
}

func (s *Store) GatewayAuditRouteExport(ctx context.Context, ws, actor, after int64, limit int, providerID string) (GatewayAuditPage, error) {
	return s.gatewayAudit(ctx, ws, actor, after, limit, false, false, providerID)
}
