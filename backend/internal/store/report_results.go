// Report projections are constructed from explicitly selected results. Adding
// a field to a workflow object cannot put it into an archive or an export.
package store

import (
	"fmt"
	"slices"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationstandards"
)

func resultEnum(value string, allowed ...string) string {
	if slices.Contains(allowed, value) {
		return value
	}
	return ""
}

func reportCheckStatus(v string) string {
	return resultEnum(v, "draft", "in_review", "needs_work", "verified")
}

func reportFinding(v RuntimeFinding) RuntimeFinding {
	out := RuntimeFinding{Rule: resultEnum(v.Rule, runtimeDetectionRules...), ID: v.ID, SourceID: v.SourceID, BaselineScanID: v.BaselineScanID, CheckID: v.CheckID, CheckStatus: reportCheckStatus(v.CheckStatus), FirstSeen: v.FirstSeen, LastSeen: v.LastSeen, PreviousCheckID: v.PreviousCheckID, RetestAt: v.RetestAt}
	if det := v.Detection; det != nil {
		p := det.Policy
		out.Detection = &RuntimeDetection{SourceID: det.SourceID, Matched: det.Matched, Observed: det.Observed, Requests: det.Requests, WindowStart: det.WindowStart, WindowEnd: det.WindowEnd, Policy: RuntimeDetectionPolicy{ID: p.ID, Rule: resultEnum(p.Rule, runtimeDetectionRules...), Revision: p.Revision, Enabled: p.Enabled, Threshold: p.Threshold, MinRequests: p.MinRequests, WindowMinutes: p.WindowMinutes}}
	}
	return out
}

func reportControl(v ControlAction) ControlAction {
	out := ControlAction{ID: v.ID, Kind: resultEnum(v.Kind, "block_api", "revoke_select"), CheckID: v.CheckID, AssetID: v.AssetID, RuntimeSourceID: v.RuntimeSourceID, OperationsSourceID: v.OperationsSourceID, Revision: v.Revision, Status: resultEnum(v.Status, "proposed", "approved", "applied", "failed", "rollback_requested", "rolled_back"), CreatedAt: v.CreatedAt, UpdatedAt: v.UpdatedAt, ExpiresAt: v.ExpiresAt}
	if r := v.Result; r != nil {
		out.Result = &ControlResult{Phase: resultEnum(r.Phase, "apply", "rollback"), Success: r.Success, Code: resultEnum(r.Code, "route_blocked", "route_released", "select_revoked", "select_restored", "scope_changed", "database_unavailable", "permission_denied", "execution_failed", "expired", "configuration_mismatch"), ObservedAt: r.ObservedAt, HadSelect: r.HadSelect, HasSelect: r.HasSelect}
	}
	return out
}

func resultClassification(v *AutomaticClassification) *AutomaticClassification {
	if v == nil {
		return nil
	}
	e := v.Evaluation
	out := &AutomaticClassification{JobID: v.JobID, ObservedAt: v.ObservedAt, ClassificationRevision: v.ClassificationRevision, Stale: v.Stale, Comparison: resultEnum(v.Comparison, "consistent", "conflict", "insufficient", "unreviewed", "matched"), Evaluation: classificationstandards.Evaluation{Status: resultEnum(e.Status, "detected", "insufficient_data", "review_required", "no_signal"), AutoApplicable: e.AutoApplicable, Category: resultEnum(e.Category, "unknown", "business", "personal", "sensitive_personal"), BusinessLevel: resultEnum(e.BusinessLevel, "unknown", "internal", "confidential")}}
	standards, _ := classificationstandards.List()
	for _, standard := range standards {
		if standard.ID != e.Standard.ID {
			continue
		}
		out.Evaluation.Standard = standard
		for _, reported := range e.Rules {
			for _, rule := range standard.Rules {
				if rule.ID == reported.Rule.ID {
					out.Evaluation.Rules = append(out.Evaluation.Rules, classificationstandards.RuleEvaluation{Rule: rule, Status: resultEnum(reported.Status, "detected", "review_required", "no_signal", "insufficient_data")})
					break
				}
			}
		}
		break
	}
	if len(e.MissingConditions) > 0 {
		out.Evaluation.MissingConditions = []string{"additional_evidence_required"}
	}
	return out
}
func reportPostgres(p *PostgresObservation) *PostgresObservation {
	if p == nil {
		return nil
	}
	return &PostgresObservation{Assessment: resultEnum(p.Assessment, "review_required", "no_signal"), ColumnCount: p.ColumnCount, SensitiveCandidateCount: p.SensitiveCandidateCount, GrantCount: p.GrantCount, PublicSchemaUsage: p.PublicSchemaUsage, PublicSelect: p.PublicSelect, PublicSelectColumnCount: p.PublicSelectColumnCount, Classification: resultClassification(p.Classification)}
}
func resultComplianceReport(v ComplianceReport) ComplianceReport {
	hostEvents := map[int64]OperationsSecurityEvent{}

	r := ComplianceReport{GeneratedAt: v.GeneratedAt, Counts: v.Counts, Identification: v.Identification, Workspace: ReportWorkspace{Name: "工作区"}, Scope: ReportScope{ActivityID: v.Scope.ActivityID, Basis: reportBasis}, Checks: []ReportCheck{}}
	if a := v.Scope.Activity; a != nil {
		r.Scope.Activity = &Activity{ID: a.ID, Revision: a.Revision, UpdatedAt: a.UpdatedAt, ActivityInput: ActivityInput{AssetID: a.AssetID, Kind: resultEnum(a.Kind, "sharing", "cross_border", "ai")}}
	}
	if s := v.Scope.Source; s != nil {
		r.Scope.Basis = reportArchiveBasis
		r.Scope.Source = &ReportSource{JobID: s.JobID, ObservedAt: s.ObservedAt}
	}
	if f := v.DataFlows; f != nil {
		r.DataFlows = &ReportDataFlows{SnapshotID: f.SnapshotID, CapturedAt: f.CapturedAt, Summary: f.Summary, Warnings: []string{}}
	}
	if c := v.CatalogDiscovery; c != nil {
		r.CatalogDiscovery = &ReportCatalogDiscovery{Tables: c.Tables, Fields: c.Fields, RuleHits: c.RuleHits, Truncated: c.Truncated, Sources: []ReportCatalogSource{}, Assessments: []ReportCatalogAssessment{}, Warnings: []string{}}
		for _, src := range c.Sources {
			r.CatalogDiscovery.Sources = append(r.CatalogDiscovery.Sources, ReportCatalogSource{ID: src.ID, Revision: src.Revision, RunID: src.RunID, ObservedAt: src.ObservedAt, Status: resultEnum(src.Status, "success", "failed", "not_observed"), Current: src.Current})
		}
		for _, a := range c.Assessments {
			r.CatalogDiscovery.Assessments = append(r.CatalogDiscovery.Assessments, ReportCatalogAssessment{CheckID: a.CheckID, EvidenceID: a.EvidenceID, Kind: resultEnum(a.Kind, "observation", "retest", "remediation"), Current: a.Current, Assessment: CatalogClassificationAssessment{ID: a.Assessment.ID}})
		}
	}
	if o := v.Operations; o != nil {
		r.Operations = &ReportOperations{CapturedAt: o.CapturedAt, Controls: []ControlAction{}, SecurityEvents: []OperationsSecurityEvent{}}
		for _, c := range o.Controls {
			r.Operations.Controls = append(r.Operations.Controls, reportControl(c))
		}
		for _, e := range o.SecurityEvents {
			rule := resultEnum(e.Rule, "shirudo:status:tampered", "shirudo:status:lsm-off", "shirudo:status:degraded", "shirudo:kernel-obs.priv", "shirudo:kernel-obs.file")
			if rule != "" {
				hostEvents[e.CheckID] = e
			}
			r.Operations.SecurityEvents = append(r.Operations.SecurityEvents, OperationsSecurityEvent{ID: e.ID, SourceID: e.SourceID, CheckID: e.CheckID, CheckStatus: reportCheckStatus(e.CheckStatus), SecurityEventInput: SecurityEventInput{Rule: rule, Outcome: resultEnum(e.Outcome, "observed", "cleared"), Category: resultEnum(e.Category, "config", "access", "network", "data", "application", "host"), ObservedAt: e.ObservedAt, AssetID: e.AssetID, Count: e.Count, WindowSeconds: e.WindowSeconds, Severity: resultEnum(e.Severity, "unknown", "low", "medium", "high", "critical")}})
		}
	}
	if a := v.AssessmentReferences; a != nil {
		r.AssessmentReferences = &ReportAssessmentReferences{Truncated: a.Truncated, Items: []ReportAssessmentReference{}}
		for _, i := range a.Items {
			r.AssessmentReferences.Items = append(r.AssessmentReferences.Items, ReportAssessmentReference{ID: i.ID, Kind: resultEnum(i.Kind, "pia", "ai", "cross_border", "business_change"), Revision: i.Revision, ActivityID: i.ActivityID, TemplateRevisionID: i.TemplateRevisionID, UpdatedAt: i.UpdatedAt, Status: resultEnum(i.Status, "draft", "submitted", "needs_work", "approved"), Stale: i.Stale, ReassessmentPending: i.ReassessmentPending})
		}
	}
	if g := v.GovernanceReferences; g != nil {
		r.GovernanceReferences = &ReportGovernanceReferences{Truncated: g.Truncated, Items: []ReportGovernanceReference{}}
		for _, i := range g.Items {
			ref := ReportGovernanceReference{ID: i.ID, Kind: resultEnum(i.Kind, "rights_request", "consent", "vendor", "audit", "incident", "labeling"), Revision: i.Revision, UpdatedAt: i.UpdatedAt, Status: resultEnum(i.Status, "draft", "in_progress", "in_review", "needs_work", "completed", "withdrawal_pending", "withdrawn", "cancelled"), EvidenceRefs: i.EvidenceRefs, ReceiptRefs: i.ReceiptRefs}
			for _, c := range i.Checks {
				ref.Checks = append(ref.Checks, ReportGovernanceCheck{ID: c.ID, Status: reportCheckStatus(c.Status)})
			}
			r.GovernanceReferences.Items = append(r.GovernanceReferences.Items, ref)
		}
	}
	for _, item := range v.Checks {
		c := item.Check
		entry := ReportCheck{Check: Check{ID: c.ID, AssetID: c.AssetID, AssetName: fmt.Sprintf("资产 #%d", c.AssetID), Status: reportCheckStatus(c.Status), CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt, Requirement: Requirement{Code: resultEnum(c.Requirement.Code, "G01", "G02", "G03", "G04", "G05", "I01", "I03", "I05", "P01", "P04", "P05", "T01", "T03", "X01")}}, Evidence: []Evidence{}, Events: []CheckEvent{}}
		event, hasHostEvent := hostEvents[c.ID]
		if hasHostEvent {
			entry.Check.Note = OperationsRuleLabel(event.Rule)
		}
		if t := c.Template; t != nil {
			entry.Check.Template = &TemplateReference{RevisionID: t.RevisionID, Version: t.Version, BuiltIn: t.BuiltIn}
		}
		if a := c.Activity; a != nil {
			entry.Check.Activity = &ActivityReference{ID: a.ID, Kind: resultEnum(a.Kind, "sharing", "cross_border", "ai")}
		}
		for _, e := range item.Evidence {
			ev := Evidence{ID: e.ID, Kind: resultEnum(e.Kind, "observation", "remediation", "retest"), ObservedAt: e.ObservedAt, CreatedAt: e.CreatedAt, AutomationJobID: e.AutomationJobID, Postgres: reportPostgres(e.Postgres)}
			if hasHostEvent && e.SourceRecord == fmt.Sprintf("operations-event:%d", event.ID) {
				ev.SourceRecord, ev.Summary = e.SourceRecord, OperationsRuleLabel(event.Rule)
			}
			for _, a := range item.AIRuntimeReceipts {
				if a.EvidenceID == e.ID && a.ID > 0 {
					ev.SourceRecord = fmt.Sprintf("runtime-receipt:%d", a.ID)
					break
				}
			}
			entry.Evidence = append(entry.Evidence, ev)
		}
		for _, e := range item.Events {
			entry.Events = append(entry.Events, CheckEvent{ID: e.ID, Action: resultEnum(e.Action, "created", "submitted", "changes", "verified", "evidence"), CreatedAt: e.CreatedAt})
		}
		if e := item.LatestReview; e != nil {
			entry.LatestReview = &CheckEvent{ID: e.ID, Action: resultEnum(e.Action, "changes", "verified"), CreatedAt: e.CreatedAt}
		}
		entry.AutomaticEvaluation = reportPostgres(item.AutomaticEvaluation)
		if a := item.Classification; a != nil {
			entry.Classification = &AssetClassificationItem{Asset: Asset{ID: a.Asset.ID, Category: resultEnum(a.Asset.Category, "unknown", "business", "personal", "sensitive_personal"), BusinessLevel: resultEnum(a.Asset.BusinessLevel, "unknown", "internal", "confidential")}, Revision: a.Revision, CandidateCount: a.CandidateCount, Automatic: resultClassification(a.Automatic), TaxonomyStale: a.TaxonomyStale}
			if v := a.Standard; v != nil {
				if ref, err := classificationstandards.Select(v.ID, v.LevelCode, v.RuleID, a.Asset.StatutoryCategory); err == nil {
					entry.Classification.Standard = ref
					entry.Classification.Asset.StatutoryCategory = resultEnum(a.Asset.StatutoryCategory, "unknown", "general", "important", "core")
				}
			}

		}
		if f := item.RuntimeFinding; f != nil {
			v := reportFinding(*f)
			entry.RuntimeFinding = &v
		}
		for _, a := range item.AIRuntimeReceipts {
			digest := ""
			if digestPattern.MatchString(a.CatalogDigest) {
				digest = a.CatalogDigest
			}
			entry.AIRuntimeReceipts = append(entry.AIRuntimeReceipts, ReportAIRuntimeReceipt{CatalogDigest: digest, ID: a.ID, SourceID: a.SourceID, EvidenceID: a.EvidenceID, EvidenceKind: resultEnum(a.EvidenceKind, "observation", "remediation", "retest"), Kind: resultEnum(a.Kind, "rag", "model", "tool", "output"), Outcome: resultEnum(a.Outcome, "allow", "deny", "approval_required", "unknown"), ExecutionStatus: resultEnum(a.ExecutionStatus, "succeeded", "failed", "not_attempted", "unknown", "blocked_output"), Stage: resultEnum(a.Stage, "decision", "prepared", "completed")})
		}
		r.Checks = append(r.Checks, entry)
	}
	return r
}
