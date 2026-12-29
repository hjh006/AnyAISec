package store

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

// No customer-supplied identifiers or content fingerprints belong in these
// immutable events. Exact terminal bindings are held separately by the ledger.
type gatewayCallSummary struct {
	Version            int    `json:"summaryVersion"`
	Kind               string `json:"kind"`
	Decision           string `json:"decision,omitempty"`
	Execution          string `json:"outcome,omitempty"`
	OutcomeCode        string `json:"outcomeCode,omitempty"`
	HTTPStatus         int    `json:"httpStatus,omitempty"`
	OutputReleased     bool   `json:"outputReleased,omitempty"`
	ReservedMicros     int64  `json:"reservedMicros,omitempty"`
	ChargedQuoteMicros int64  `json:"chargedQuoteMicros,omitempty"`
	CredentialID       int64  `json:"credentialId,omitempty"`
	Attempt            int    `json:"attempt,omitempty"`
	ReservedTokens     int64  `json:"reservedTokens,omitempty"`
	ChargedTokens      int64  `json:"chargedBoundTokens,omitempty"`
	Revision           int64  `json:"configRevision,omitempty"`
	StepRowID          int64  `json:"stepRowId,omitempty"`
	MediaVersion       string `json:"mediaInspectionVersion,omitempty"`
	Verified           *bool  `json:"verified,omitempty"`
	EvidenceStatus     string `json:"evidenceStatus,omitempty"`
	BillingEffect      string `json:"billingEffect,omitempty"`
}

func terminalCallSummary(a aisecurity.AuditRecord) gatewayCallSummary {
	v := gatewayCallSummary{Version: 1, Kind: a.Decision.Kind, Decision: a.Decision.Outcome, Execution: a.Execution.Outcome}
	if aisecurity.ValidResultCode(a.Decision.Code) {
		v.OutcomeCode = a.Decision.Code
	}
	if a.Execution.HTTPStatus >= 100 && a.Execution.HTTPStatus <= 599 {
		v.HTTPStatus = a.Execution.HTTPStatus
	}
	v.OutputReleased = a.Execution.OutputReleased
	switch a.Decision.MediaInspectionVersion {
	case aisecurity.MediaInspectionVersion, aisecurity.LegacyMediaInspectionVersion:
		v.MediaVersion = a.Decision.MediaInspectionVersion
	}
	return v
}

func denialCallSummary(kind, decision, code string, verified bool) gatewayCallSummary {
	status := "unverified_denial_metadata"
	if verified {
		status = "verified_denial_metadata"
	}
	return gatewayCallSummary{Version: 1, Kind: kind, Decision: decision, OutcomeCode: code, Execution: "not_attempted", Verified: &verified, EvidenceStatus: status, BillingEffect: "none"}
}

func callAuditAction(action string) bool {
	switch action {
	case "gateway.call_reserved", "gateway.call_settled", "gateway.call_unknown", "gateway.call_denied", "gateway.task_step_completed":
		return true
	}
	return false
}

// Reject legacy payloads, alternate encodings, unknown strings and extra fields
// before returning original hash-verifiable bytes to an export client.
func readCallSummary(e GatewayAuditEvent) (gatewayCallSummary, bool) {
	var v gatewayCallSummary
	if json.Unmarshal(e.Payload, &v) != nil || v.Version != 1 || !slices.Contains([]string{"model", "rag", "tool", "discovery", "output", "unknown"}, v.Kind) {
		return v, false
	}
	canonical, err := json.Marshal(v)
	if err != nil || !bytes.Equal(canonical, e.Payload) {
		return v, false
	}
	if v.OutcomeCode != "" && !aisecurity.ValidResultCode(v.OutcomeCode) || v.HTTPStatus != 0 && (v.HTTPStatus < 100 || v.HTTPStatus > 599) {
		return v, false
	}
	if e.Action == "gateway.call_denied" {
		if e.Target != "denial" || v.Verified == nil || !slices.Contains([]string{"deny", "approval_required", "unknown"}, v.Decision) {
			return v, false
		}
		denied, _ := json.Marshal(denialCallSummary(v.Kind, v.Decision, v.OutcomeCode, *v.Verified))
		return v, bytes.Equal(denied, e.Payload)
	}
	if !gatewayReserveID.MatchString(e.Target) || v.Verified != nil || v.EvidenceStatus != "" || v.BillingEffect != "" ||
		v.MediaVersion != "" && v.MediaVersion != aisecurity.MediaInspectionVersion && v.MediaVersion != aisecurity.LegacyMediaInspectionVersion {
		return v, false
	}
	if e.Action == "gateway.call_reserved" {
		return v, v.Decision == "" && v.Execution == "" && v.CredentialID > 0
	}
	if !slices.Contains([]string{"allow", "deny"}, v.Decision) || !slices.Contains([]string{"succeeded", "failed", "unknown", "blocked_output", "not_attempted"}, v.Execution) {
		return v, false
	}
	return v, e.Action == "gateway.call_settled" || e.Action == "gateway.call_unknown" || e.Action == "gateway.task_step_completed" && v.StepRowID > 0
}

func recordGatewayTerminalAudit(ctx context.Context, tx pgx.Tx, writes *pgx.Batch, ws int64, action, reservationID string, a aisecurity.AuditRecord, chargedMicros, chargedTokens int64) error {
	summary := terminalCallSummary(a)
	summary.ChargedQuoteMicros, summary.ChargedTokens = chargedMicros, chargedTokens
	if err := identityAuditAfter(ctx, tx, writes, ws, 0, action, reservationID, summary); err != nil {
		return err
	}
	// identityAuditAfter owns the head row lock until commit. Two submissions can
	// never claim one another's sequence, even for the same reservation.
	result, err := tx.Exec(ctx, `UPDATE plume.ai_gateway_runtime_events e SET audit_sequence=h.sequence
		FROM plume.ai_gateway_audit_heads h WHERE h.workspace_id=$1 AND e.workspace_id=h.workspace_id
		AND e.event_id=$2 AND e.reservation_id=$3 AND e.audit_sequence IS NULL`, ws, a.EventID, reservationID)
	if err != nil {
		return err
	}
	if result.RowsAffected() != 1 {
		return ErrConflict
	}
	return nil
}
