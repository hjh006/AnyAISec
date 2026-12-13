package store

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var reportEvidenceRecord = regexp.MustCompile(`^(runtime-audit:[0-9]+/source:[0-9]+|runtime-policy:[0-9]+/revision:[0-9]+|api-validation:[0-9]+)$`)
var reportRuleRevision = regexp.MustCompile(`^v[0-9]+/id[0-9]+$`)

func operationsReportTimezone(raw string) string {
	if raw == "" || len(raw) > 80 {
		return ""
	}
	if _, e := time.LoadLocation(raw); e != nil {
		return ""
	}
	return raw
}

// Every retained text field is generated in this projection or checked against
// an enum. Legacy findings can have private identifiers embedded in their IDs,
// evidence references, descriptions and remediation target.
func operationsReportResult(k flowResultKey, r OperationsInvestigationReport) OperationsInvestigationReport {
	scope := projectEvidenceScope(k, r.Scope, false)
	out := OperationsInvestigationReport{ResultVersion: 2, ID: r.ID, Title: "运行调查报告", CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, ScheduleID: r.ScheduleID, Period: resultEnum(r.Period, "daily", "weekly", "monthly"), Timezone: operationsReportTimezone(r.Timezone), Scope: scope,
		Window:   RuntimeEvidenceWindow{Scope: scope, Total: r.Window.Total, Limit: r.Window.Limit, Truncated: r.Window.Truncated, RetentionDays: r.Window.RetentionDays, RetentionLimitPerSource: r.Window.RetentionLimitPerSource, Items: []RuntimeEvidenceEntry{}},
		Findings: []RuntimeFinding{}, Actions: []ControlAction{}, Evidence: []ScenarioCheckEvidence{}, Analysis: []ScenarioCheckFinding{}, MissingConditions: []string{}}
	for _, w := range r.Window.Warnings {
		if resultEnum(w, "observed_requests_only_not_complete_business_traffic", "matching_rows_truncated_after_scope_filter", "requested_window_exceeds_retained_audit") != "" {
			out.Window.Warnings = append(out.Window.Warnings, w)
		}
	}
	for _, entry := range r.Window.Items {
		out.Window.Items = append(out.Window.Items, k.evidenceEntryResult(entry))
	}
	for _, f := range r.Findings {
		v := reportFinding(f)
		if rule := resultEnum(f.Rule, "deprecated_success", "unregistered_success"); rule != "" {
			v.Rule = rule
		}
		out.Findings = append(out.Findings, v)
	}
	for _, a := range r.Actions {
		out.Actions = append(out.Actions, reportControl(a))
	}
	refs := map[string]string{}
	for i, e := range r.Evidence {
		var facts scenarioEvidenceResult
		if len(e.Snapshot) == 0 || json.Unmarshal(e.Snapshot, &facts) != nil {
			continue
		}
		raw, err := json.Marshal(facts)
		if err != nil {
			continue
		}
		id := fmt.Sprintf("evidence-%d", i+1)
		if _, exists := refs[e.ID]; exists {
			refs[e.ID] = ""
		} else {
			refs[e.ID] = id
		}
		entry := ScenarioCheckEvidence{ID: id, Source: resultEnum(e.Source, "runtime", "runtime_policy", "api_validation"), ObservedAt: e.ObservedAt, Snapshot: raw, Digest: assessmentDigest(json.RawMessage(raw))}
		if reportEvidenceRecord.MatchString(e.Record) {
			entry.Record = e.Record
		}
		out.Evidence = append(out.Evidence, entry)
	}
	for i, f := range r.Analysis {
		v := ScenarioCheckFinding{ID: fmt.Sprintf("finding-%d", i+1), Title: "运行时技术检查", Outcome: resultEnum(f.Outcome, "compliant", "non_compliant", "needs_verification"), RequirementCode: resultEnum(f.RequirementCode, "G03"), CheckID: f.CheckID, ActionID: f.ActionID, EvidenceRefs: []string{}}
		if v.Outcome == "" {
			v.Outcome = "needs_verification"
		}
		if rule, revision, ok := strings.Cut(f.RuleVersion, "/"); ok && resultEnum(rule, runtimeDetectionRules...) != "" && reportRuleRevision.MatchString(revision) {
			v.RuleVersion = rule + "/" + revision
			v.Title = runtimeDetectionTitle(rule)
		}
		for _, old := range f.EvidenceRefs {
			if ref := refs[old]; ref != "" {
				v.EvidenceRefs = append(v.EvidenceRefs, ref)
			}
		}
		v.Observed = fmt.Sprintf("关联 %d 项结果证据。", len(v.EvidenceRefs))
		if v.Outcome == "needs_verification" {
			v.MissingConditions = []string{"现有观察不足以核实该项。"}
		}
		out.Analysis = append(out.Analysis, v)
	}
	out.Coverage = []string{fmt.Sprintf("选定范围内有 %d 项保留观察，本报告采用 %d 项。", out.Window.Total, len(out.Window.Items))}
	if out.Window.Truncated {
		out.MissingConditions = append(out.MissingConditions, "匹配观察超过本报告采用上限。")
	}
	if len(out.Window.Items) == 0 {
		out.MissingConditions = append(out.MissingConditions, "所选范围内没有可用的保留观察。")
	}
	if !scope.From.IsZero() && !r.CreatedAt.IsZero() && scope.From.Before(r.CreatedAt.Add(-RuntimeAuditRetentionDays*24*time.Hour)) {
		out.MissingConditions = append(out.MissingConditions, "所选范围部分超出访问明细保留期。")
	}
	return out
}
