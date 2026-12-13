package store

import (
	"regexp"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/hjh006/scarlet-plume/backend/pkg/gatewaygovernance"
)

var decisionContextCoverage = regexp.MustCompile("^context_guard_v[12]_(request|document|tool_output|model_output)_(clear|observed|blocked|rule_(authority_override|role_impersonation|protected_prompt_request))$")

func decisionCoverage(value string) bool {
	return decisionContextCoverage.MatchString(value) || resultEnum(value,
		"catalog_acl_and_exact_allowlists", "bounded_four_format_categories", "configured_regex_not_general_prompt_injection_detection",
		"evaluation_is_not_execution", "credential_shape_and_business_checksum_are_not_validity_or_secrecy_proof",
		"principal_authorization_without_expiry", "principal_authorization_lease_checked", "trusted_task_scope_and_context_labels",
		"immutable_task_execution_lease_chain", "source_id_version_acl_and_actual_content_digest", aisecurity.MediaInspectionVersion,
		"model_input_text_redacted_v1", "model_output_text_redacted_v1", "text_attachment_input_checked_v1",
		"model_scan_attestation_and_catalog_pin_verified", "mcp_http_2026_07_28", "mcp_tool_definition_unpinned", "mcp_artifact_signature_and_catalog_verified") != ""
}

func decisionCode(value string) bool {
	return aisecurity.ValidResultCode(value) || resultEnum(value,
		"document_authorization_lease_missing_or_expired", "mcp_artifact_untrusted_or_changed", "model_payload_target_or_protocol_invalid",
		"tool_argument_missing", "tool_target_argument_override", "destination_handling_missing_or_expired", "destination_privacy_terms_denied", "document_content_pin_required",
		"model_scope_invalid", "rag_scope_invalid", "task_context_required_or_invalid", "tool_scope_invalid", "application_principal_not_allowed",
		"document_scope_invalid", "input_content_budget_or_encoding", "output_content_budget_or_encoding", "principal_authorization_lease_missing_or_expired") != ""
}

// The policy engine uses the exact request and catalog for authorization. Only
// this projection crosses into human-readable or persistent decision history.
func decisionHistoryResult(key flowResultKey, d aisecurity.Decision) aisecurity.Decision {
	out := aisecurity.Decision{
		Kind: resultEnum(d.Kind, "model", "rag", "tool", "unknown"), Outcome: resultEnum(d.Outcome, "allow", "deny", "approval_required", "unknown"),
		RequiresApproval: d.RequiresApproval, ApplicationID: key.value("ai-decision-app", d.ApplicationID, true),
		PrincipalID: key.value("ai-decision-principal", d.PrincipalID, true), TaskID: key.value("ai-decision-task", d.TaskID, true),
		LeaseProtocolVersion:   resultEnum(d.LeaseProtocolVersion, gatewaygovernance.TaskLeaseProtocolVersion),
		MediaInspectionVersion: resultEnum(d.MediaInspectionVersion, aisecurity.MediaInspectionVersion, aisecurity.LegacyMediaInspectionVersion),
		AllowedDocumentIDs:     []string{}, Categories: aisecurity.ResultCategories(d.Categories), Coverage: []string{}, Rules: []string{},
	}
	if out.Kind == "" {
		out.Kind = "unknown"
	}
	if out.Outcome == "" {
		out.Outcome = "unknown"
	}
	if decisionCode(d.Code) {
		out.Code = d.Code
	} else if out.Outcome == "deny" || out.Outcome == "approval_required" {
		out.Code = "policy_denied"
	} else {
		out.Code = "policy_evaluated"
	}
	out.CatalogVersion = d.CatalogVersion
	if d.CatalogVersion != "ai-security-v1" {
		out.CatalogVersion = key.value("ai-decision-catalog-version", d.CatalogVersion, true)
	}
	for _, doc := range d.AllowedDocumentIDs {
		if doc != "" {
			out.AllowedDocumentIDs = append(out.AllowedDocumentIDs, key.value("ai-decision-document", doc, true))
		}
	}
	for _, rule := range d.Rules {
		if decisionCode(rule) || rule == "catalog_policy_satisfied" {
			out.Rules = append(out.Rules, rule)
		}
	}
	for _, coverage := range d.Coverage {
		if decisionCoverage(coverage) {
			out.Coverage = append(out.Coverage, coverage)
		}
	}

	return out
}
