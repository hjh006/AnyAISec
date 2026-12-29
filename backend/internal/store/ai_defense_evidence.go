package store

import (
	"context"
	"slices"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

// All keys are selected by platform code. A receiver can only set its own
// evidence reference and finite result fields. Never infer enforcement from
// a third-party "denied" label, even on a matching trace.
type defenseHit struct {
	Ref        int64     `json:"ref"`
	Operation  string    `json:"operation"`
	Signal     string    `json:"signal"`
	Outcome    string    `json:"outcome"`
	Categories []string  `json:"categories,omitempty"`
	ObservedAt time.Time `json:"seen"`
	Lane       string    `json:"lane"`
	Priority   int       `json:"priority"`
}

type defenseBinding struct {
	SpearNodeID, SpearNodeRevision int64
	SpearRequestRef                string
	SpearDedicated                 bool
	CredentialID                   int64
	GatewayRevision                int64
	PolicyRevision                 int64
}

func rankDefense(h *defenseHit) {
	h.Lane, h.Priority = "ai", 2
	switch h.Signal {
	case "retrieval_value_tool", "retrieval_value_model", "retrieval_then_tool", "secret", "sensitive_output", "sensitive_tool", "sensitive_retrieval", "acl", "data_exposure":
		h.Lane, h.Priority = "data", 1
	case "retrieval_then_model", "sensitive_storage", "sensitive_input", "privacy", "residency", "media_unchecked":
		h.Lane = "data"
		if slices.Contains(h.Categories, "credential") || slices.Contains(h.Categories, "national_id") || slices.Contains(h.Categories, "financial_account") || slices.Contains(h.Categories, "sensitive_personal") {
			h.Priority = 1
		}
	case "injection_then_tool", "tool_abuse", "injection", "unapproved_model":
		h.Priority = 1
	case "repair_failed", "feed_blocked", "feed_silent", "feed_stale", "collector_error", "scan_required", "incomplete", "source_owner":
		h.Lane = "coverage"
	case "request_error", "approval", "token_spike":
		h.Priority = 3
	}
}

// Idempotency is established by the originating receipt in this transaction.
// Aggregate first, so an OTLP batch causes at most one update per case.
// Actors do not share alert keys with the trusted gateway.
func defenseHits(ctx context.Context, tx pgx.Tx, ws int64, origin string, source int64, b defenseBinding, hits []defenseHit) (int64, error) {
	if len(hits) == 0 {
		return 0, nil
	}
	for i := range hits {
		rankDefense(&hits[i])
	}
	var id int64
	err := tx.QueryRow(ctx, `WITH incoming AS (
 SELECT * FROM jsonb_to_recordset($7::jsonb) AS h(ref bigint,operation text,signal text,outcome text,categories text[],seen timestamptz,lane text,priority smallint)
 ), grouped AS (
 INSERT INTO plume.ai_defense_cases AS c(workspace_id,lane,origin,source_id,credential_id,operation,signal,priority,hits,denied,reported_denied,first_seen,last_seen)
 SELECT $1,lane,$2,$3,$4,operation,signal,min(priority),count(*),count(*) FILTER (WHERE outcome='blocked'),count(*) FILTER (WHERE outcome='reported_denied'),min(seen),max(seen)
 FROM incoming GROUP BY operation,signal,lane ORDER BY operation,signal,lane
 ON CONFLICT (workspace_id,origin,source_id,credential_id,operation,signal) WHERE state<>'resolved'
 DO UPDATE SET hits=c.hits+excluded.hits,denied=c.denied+excluded.denied,reported_denied=c.reported_denied+excluded.reported_denied,
 priority=least(c.priority,excluded.priority),first_seen=least(c.first_seen,excluded.first_seen),last_seen=greatest(c.last_seen,excluded.last_seen),
 state=CASE WHEN excluded.priority<c.priority THEN 'open' ELSE c.state END,changed_at=clock_timestamp(),revision=c.revision+1
 RETURNING id,operation,signal,priority,last_seen
 ), reopen AS (
  UPDATE plume.security_work_items t SET submitted_by=NULL,resolution='',evidence_digest='',
   state=CASE WHEN t.owner_id IS NULL THEN 'open' ELSE 'assigned' END,priority=least(t.priority,g.priority),
   last_seen=greatest(t.last_seen,g.last_seen),revision=t.revision+1,changed_at=clock_timestamp()
  FROM grouped g WHERE t.workspace_id=$1 AND t.kind='defense' AND t.case_id=g.id AND t.state='submitted'
  RETURNING t.id,t.revision
 ), invalidate AS (
  INSERT INTO plume.security_work_events(workspace_id,work_id,revision,action)
  SELECT $1,id,revision,'regressed' FROM reopen
 ), refresh AS (
  UPDATE plume.security_work_items t SET last_seen=greatest(t.last_seen,g.last_seen),priority=least(t.priority,g.priority)
  FROM grouped g WHERE t.workspace_id=$1 AND t.kind='defense' AND t.case_id=g.id AND t.state IN ('open','assigned')
 ), evidence AS (
 INSERT INTO plume.ai_defense_evidence(workspace_id,case_id,origin,ref_id,credential_id,signal,outcome,categories,observed_at,gateway_revision,policy_revision,spear_node_id,spear_node_revision,spear_request_ref)
 SELECT $1,g.id,$2,h.ref,$4,h.signal,h.outcome,coalesce(h.categories,'{}'),h.seen,$5,$6,NULLIF($8::bigint,0),NULLIF($9::bigint,0),NULLIF($10::text,'')
 FROM incoming h JOIN grouped g USING(operation,signal) ORDER BY h.ref RETURNING case_id
 ) SELECT min(case_id) FROM evidence`, ws, origin, source, b.CredentialID, b.GatewayRevision, b.PolicyRevision, hits, b.SpearNodeID, b.SpearNodeRevision, b.SpearRequestRef).Scan(&id)
	return id, err
}

func gatewaySignal(r aisecurity.Result) string {
	if !r.GatewayKind() {
		if r.Code == "incomplete" {
			return "incomplete"
		}
		return ""
	}
	if r.Decision == "approval_required" {
		return "approval"
	}
	if r.Decision != "deny" && r.Execution.Outcome != "blocked_output" {
		if r.Execution.Outcome == "failed" || r.Execution.Outcome == "unknown" {
			return "request_error"
		}
		return ""
	}
	switch r.Code {
	case "input_category_denied", "model_input_category_denied", "input_configured_pattern_match", "source_input_configured_pattern_match":
		if slices.Contains(r.Categories, "credential") {
			return "secret"
		}
		return "sensitive_input"
	case "tool_output_denied", "output_category_denied", "model_output_category_denied", "output_configured_pattern_match":
		return "sensitive_output"
	case "tool_input_category_denied", "tool_input_configured_pattern_match":
		return "sensitive_tool"
	case "document_category_denied":
		return "sensitive_retrieval"
	case "document_acl_denied":
		return "acl"
	case "model_input_text_redaction_failed", "model_output_text_redaction_failed":
		return "repair_failed"
	case "context_instruction_model_output_denied", "context_instruction_tool_output_denied", "context_instruction_input_denied", "context_instruction_document_denied":
		return "injection"
	case "tool_not_allowed", "tool_action_or_target_denied", "tool_argument_denied":
		return "tool_abuse"
	case "model_not_allowed":
		return "unapproved_model"
	case "model_region_denied":
		return "residency"
	case "model_scan_evidence_required":
		return "scan_required"
	case "media_input_inspection_required", "media_output_inspection_required":
		return "media_unchecked"
	case "destination_privacy_terms_denied", "destination_handling_missing_or_expired":
		return "privacy"
	}
	return "policy_denied"
}

func defenseResult(ctx context.Context, tx pgx.Tx, ws int64, origin string, source, ref int64, r aisecurity.Result, b defenseBinding) error {
	signal := gatewaySignal(r)
	if signal == "" {
		return nil
	}
	h := defenseHit{Ref: ref, Operation: r.Kind, Signal: signal, Outcome: "observed", Categories: r.Categories, ObservedAt: r.ObservedAt}
	if r.Decision == "deny" || r.Execution.Outcome == "blocked_output" {
		h.Outcome = "reported_denied"
		if origin == "gateway" {
			h.Outcome = "blocked"
		}
	}
	rankDefense(&h)
	if origin != "gateway" || b.CredentialID == 0 || b.GatewayRevision == 0 || h.Priority != 1 || h.Outcome != "blocked" {
		b.GatewayRevision = 0
		_, err := defenseHits(ctx, tx, ws, origin, source, b, []defenseHit{h})
		return err
	}
	return defenseDecision(ctx, tx, ws, b, h)
}
