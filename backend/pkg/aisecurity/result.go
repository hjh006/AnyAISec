package aisecurity

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"time"
)

// Result is the outbound result contract. Every string apart from the random
// event ID and timestamp is selected from a finite vocabulary. New audit fields
// cannot implicitly become part of the reporting protocol.
type Result struct {
	TextRepair        string       `json:"textRepair,omitempty"`
	AttemptID         string       `json:"attemptId,omitempty"`
	RuntimeVersion    string       `json:"runtimeVersion,omitempty"`
	InspectionVersion string       `json:"inspectionVersion,omitempty"`
	MediaVersion      string       `json:"mediaVersion,omitempty"`
	MediaCount        int          `json:"mediaCount,omitempty"`
	EventID           string       `json:"eventId"`
	ObservedAt        time.Time    `json:"observedAt"`
	Stage             string       `json:"stage"`
	Kind              string       `json:"kind"`
	Decision          string       `json:"decision"`
	Code              string       `json:"code"`
	Categories        []string     `json:"categories,omitempty"`
	Execution         Execution    `json:"execution"`
	Usage             *ResultUsage `json:"usage,omitempty"`
	CheckedCount      int64        `json:"checkedCount,omitempty"`
	MatchedCount      int64        `json:"matchedCount,omitempty"`
	FailedCount       int64        `json:"failedCount,omitempty"`
}

type ResultUsage struct {
	Source       string `json:"source"`
	InputTokens  int64  `json:"inputTokens"`
	OutputTokens int64  `json:"outputTokens"`
	TotalTokens  int64  `json:"totalTokens"`
}

type ResultEnvelope struct {
	Version       int    `json:"version"`
	ReservationID string `json:"reservationId,omitempty"`
	Binding       string `json:"binding,omitempty"`
	Result        Result `json:"result"`
}

var resultCodes = []string{
	"allowed", "processed", "incomplete", "policy_denied", "execution_error", "policy_evaluated",
	"input_category_denied", "output_category_denied", "model_input_category_denied", "model_output_category_denied",
	"document_category_denied", "tool_input_category_denied", "document_acl_denied", "model_not_allowed", "tool_not_allowed",
	"destination_privacy_terms_denied", "destination_handling_missing_or_expired",
	"model_region_denied", "tool_action_or_target_denied", "tool_argument_denied", "tool_approval_required_or_mismatched",
	"input_configured_pattern_match", "output_configured_pattern_match", "source_input_configured_pattern_match", "tool_input_configured_pattern_match",
	"context_instruction_input_denied", "context_instruction_document_denied", "context_instruction_model_output_denied", "context_instruction_tool_output_denied", "tool_output_denied", "model_input_text_redaction_failed", "model_output_text_redaction_failed", "media_input_inspection_required", "media_output_inspection_required",
	"catalog_invalid", "request_invalid_or_expired", "application_or_principal_unknown", "task_required", "model_scan_evidence_required",
}
var resultCategories = []string{"email", "phone", "national_id", "financial_account", "credential", "business", "confidential", "image", "audio", "other"}
var gatewayResultKinds = []string{"model", "tool", "rag", "output", "unknown"}
var operationResultKinds = []string{"classification_training", "classification_evaluation", "api_validation", "rule_calibration", "discovery", "openapi_scan"}

func ValidResultID(id string) bool {
	if len(id) != 32 {
		return false
	}
	var buf [16]byte
	_, err := hex.Decode(buf[:], []byte(id))
	return err == nil && hex.EncodeToString(buf[:]) == id
}

// ValidResultCode reports whether a decision label belongs to the wire vocabulary.
func ValidResultCode(code string) bool { return slices.Contains(resultCodes, code) }

func (r Result) GatewayKind() bool { return slices.Contains(gatewayResultKinds, r.Kind) }

func (r Result) Valid() bool {
	if r.TextRepair != "" && (!slices.Contains([]string{"input", "output", "both"}, r.TextRepair) || r.Kind != "model" || r.Decision != "allow" || r.Stage != "completed" || !r.Execution.Attempted || r.Execution.Outcome != "succeeded") {
		return false
	}
	if r.AttemptID != "" && !ValidResultID(r.AttemptID) || r.RuntimeVersion != "" && r.RuntimeVersion != RuntimeProtocolVersion || r.InspectionVersion != "" && r.InspectionVersion != InspectionVersion || r.MediaCount < 0 || r.MediaCount > 32 || (r.MediaCount == 0) != (r.MediaVersion == "") || r.MediaVersion != "" && r.MediaVersion != MediaInspectionVersion && r.MediaVersion != LegacyMediaInspectionVersion {
		return false
	}
	if !ValidResultID(r.EventID) || r.ObservedAt.IsZero() || !slices.Contains([]string{"decision", "prepared", "completed"}, r.Stage) ||
		!slices.Contains([]string{"allow", "deny", "approval_required", "unknown"}, r.Decision) || !ValidResultCode(r.Code) ||
		len(r.Categories) > len(resultCategories) || !slices.IsSorted(r.Categories) {
		return false
	}
	for i, v := range r.Categories {
		if !slices.Contains(resultCategories, v) || i > 0 && r.Categories[i-1] == v {
			return false
		}
	}
	x := r.Execution
	if x.CacheHit || !slices.Contains([]string{"not_attempted", "succeeded", "failed", "unknown", "blocked_output"}, x.Outcome) || x.Attempted == (x.Outcome == "not_attempted") ||
		x.HTTPStatus < 0 || x.HTTPStatus > 599 || x.HTTPStatus > 0 && (x.HTTPStatus < 100 || !x.Attempted) ||
		x.OutputReleased && (r.Stage != "completed" || x.Outcome != "succeeded" || r.Decision != "allow") ||
		x.Outcome == "succeeded" && r.Decision != "allow" || r.Stage != "completed" && x.Attempted {
		return false
	}
	if r.CheckedCount < 0 || r.CheckedCount > 1_000_000_000 || r.MatchedCount < 0 || r.MatchedCount > r.CheckedCount || r.FailedCount < 0 || r.FailedCount > r.CheckedCount {
		return false
	}
	if !r.GatewayKind() {
		return slices.Contains(operationResultKinds, r.Kind) && r.Stage == "completed" && r.Usage == nil && (r.Code == "processed" && r.Decision == "allow" && x.Outcome == "succeeded" || r.Code == "incomplete" && r.Decision == "unknown" && x.Outcome == "failed")
	}
	if r.CheckedCount != 0 || r.MatchedCount != 0 || r.FailedCount != 0 {
		return false
	}
	if u := r.Usage; u != nil {
		return r.Stage == "completed" && r.Kind == "model" && x.Attempted && x.HTTPStatus >= 200 && x.HTTPStatus < 300 &&
			(x.Outcome == "succeeded" || x.Outcome == "blocked_output") && (u.Source == GatewayUsageDirect || u.Source == GatewayUsageFixedBifrost) &&
			u.InputTokens >= 0 && u.InputTokens <= 1_000_000_000 && u.OutputTokens >= 0 && u.OutputTokens <= 1_000_000_000 && u.TotalTokens <= 1_000_000_000 && u.TotalTokens == u.InputTokens+u.OutputTokens
	}
	return true
}

// ResultCategories maps local and historical detector labels into the outbound vocabulary.
func ResultCategories(categories []string) []string {
	out := []string{}
	for _, category := range categories {
		if !slices.Contains(resultCategories, category) {
			category = "other"
		}
		if !slices.Contains(out, category) {
			out = append(out, category)
		}
	}
	slices.Sort(out)
	return out
}

func ProjectResult(a AuditRecord) (Result, error) {
	r := Result{EventID: a.EventID, ObservedAt: a.ObservedAt.UTC(), Stage: a.Stage, Kind: a.Decision.Kind, Decision: a.Decision.Outcome, Code: a.Decision.Code, Execution: a.Execution}
	if ValidResultID(a.AttemptID) {
		r.AttemptID = a.AttemptID
	}
	if a.RuntimeProtocolVersion == RuntimeProtocolVersion {
		r.RuntimeVersion = RuntimeProtocolVersion
	}
	if a.InspectionVersion == InspectionVersion {
		r.InspectionVersion = InspectionVersion
	}
	if len(a.Decision.MediaDigests) > 0 {
		r.MediaCount = len(a.Decision.MediaDigests)
		r.MediaVersion = a.Decision.MediaInspectionVersion
	}
	if !r.GatewayKind() {
		r.Kind = "unknown"
	}
	if r.Code == "output_policy_denied" && r.Decision == "deny" && r.Execution.Outcome == "blocked_output" {
		for _, rule := range a.Decision.Rules {
			if slices.Contains([]string{"output_category_denied", "model_output_category_denied", "output_configured_pattern_match", "context_instruction_model_output_denied", "context_instruction_tool_output_denied", "tool_output_denied"}, rule) {
				r.Code = rule
				break
			}
		}
	}
	if !ValidResultCode(r.Code) {
		switch {
		case r.Decision == "deny" || r.Decision == "approval_required":
			r.Code = "policy_denied"
		case r.Execution.Attempted && r.Execution.Outcome != "succeeded":
			r.Code = "execution_error"
		default:
			r.Code = "policy_evaluated"
		}
	}
	if slices.Contains(a.Decision.Coverage, "defense_input_checked_v1") {
		r.TextRepair = "input"
	}
	if slices.Contains(a.Decision.Coverage, "defense_output_checked_v1") {
		if r.TextRepair == "input" {
			r.TextRepair = "both"
		} else {
			r.TextRepair = "output"
		}
	}
	r.Categories = ResultCategories(a.Decision.Categories)
	if u := a.ProviderUsage; u != nil {
		r.Usage = &ResultUsage{u.Source, u.InputTokens, u.OutputTokens, u.TotalTokens}
	}
	if !r.Valid() {
		return Result{}, errors.New("invalid runtime result")
	}
	return r, nil
}

// Audit reconstructs only allowed result fields for existing report readers.
// Callers may add separately authenticated, server-owned admission context.
func (r Result) Audit() AuditRecord {
	a := AuditRecord{EventID: r.EventID, ObservedAt: r.ObservedAt.UTC(), Stage: r.Stage, Execution: r.Execution,
		AttemptID: r.AttemptID, RuntimeProtocolVersion: r.RuntimeVersion, InspectionVersion: r.InspectionVersion,
		Decision: Decision{Kind: r.Kind, Outcome: r.Decision, Code: r.Code, Categories: r.Categories}}
	a.RequestID = r.AttemptID
	if a.RequestID == "" {
		a.RequestID = r.EventID
	}
	if u := r.Usage; u != nil {
		a.ProviderUsage = &GatewayProviderUsage{Source: u.Source, InputTokens: u.InputTokens, OutputTokens: u.OutputTokens, TotalTokens: u.TotalTokens}
	}
	return a
}

// Existing JSON decoding is case insensitive. Check the exact spelling of keys
// too so aliases cannot overwrite earlier fields while passing duplicate checks.
func DecodeResultEnvelope(raw []byte, out *ResultEnvelope) error {
	if len(raw) > 8192 {
		return errors.New("result exceeds size limit")
	}
	if err := strictJSON(bytes.NewReader(raw), out); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	return resultJSONShape(decoder, "envelope")
}

func resultJSONShape(d *json.Decoder, parent string) error {
	t, err := d.Token()
	if err != nil {
		return err
	}
	switch t {
	case json.Delim('{'):
		var fields []string
		switch parent {
		case "envelope":
			fields = []string{"version", "result", "reservationId", "binding"}
		case "result":
			fields = []string{"textRepair", "attemptId", "runtimeVersion", "inspectionVersion", "mediaVersion", "mediaCount", "eventId", "observedAt", "stage", "kind", "decision", "code", "categories", "execution", "usage", "checkedCount", "matchedCount", "failedCount"}
		case "execution":
			fields = []string{"attempted", "outcome", "httpStatus", "outputReleased"}
		case "usage":
			fields = []string{"source", "inputTokens", "outputTokens", "totalTokens"}
		default:
			return errors.New("unexpected result object")
		}
		for d.More() {
			key, e := d.Token()
			if e != nil {
				return e
			}
			name, ok := key.(string)
			if !ok || !slices.Contains(fields, name) {
				return errors.New("unsupported result field")
			}
			if e = resultJSONShape(d, name); e != nil {
				return e
			}
		}
		_, err = d.Token()
	case json.Delim('['):
		if parent != "categories" {
			return errors.New("unexpected result list")
		}
		for d.More() {
			if e := resultJSONShape(d, "category"); e != nil {
				return e
			}
		}
		_, err = d.Token()
	case nil:
		return errors.New("null result field")
	}
	return err
}
