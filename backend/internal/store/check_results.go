package store

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/hjh006/scarlet-plume/backend/internal/classificationstandards"
	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
)

// Static detector guidance contains no customer-supplied fields. Match the
// complete text so history projection never preserves an appended note.
const catalogCheckNote = "由多源目录采集创建。核对采用标准、客户规则、正向统计与人工分类；法定级别和完整影响条件独立取证。"
const manualCheckNote = "核对检查要求与已登记的结果证据。"

var checkTeamRef = regexp.MustCompile(`^team-[0-9a-f]{32}$`)

func checkOwnerResult(owner string) string {
	if checkTeamRef.MatchString(owner) {
		return owner
	}
	if owner = resultEnum(strings.ToLower(owner), "自动采集", "privacy", "legal", "security", "operations", "governance", "compliance"); owner != "" {
		return owner
	}
	return "未登记责任组"
}

// Result is the customer-visible check. The linked configuration is managed
// separately. Built-in templates and the installed requirement library are public.
func (c Check) Result() Check {
	c.AssetName = fmt.Sprintf("资产 #%d", c.AssetID)
	c.AssetSystem = resultEnum(c.AssetSystem, "postgresql", "mysql", "kubernetes", "openapi")
	c.OwnerTeam = checkOwnerResult(c.OwnerTeam)
	if strings.HasPrefix(c.Note, "外部安全信号：") && strings.HasSuffix(c.Note, "。该结果为已授权来源的声明，需结合范围和证据复核。") {
		c.Note = OperationsCheckNoteLabel(c.Note)
	} else if c.Note != catalogCheckNote {
		c.Note = manualCheckNote
	}
	if a := c.Activity; a != nil {
		c.Activity = &ActivityReference{ID: a.ID, Kind: resultEnum(a.Kind, "sharing", "cross_border", "ai"), Name: fmt.Sprintf("活动 #%d", a.ID)}
	}
	if t := c.Template; t != nil && !t.BuiltIn {
		c.Template = &TemplateReference{RevisionID: t.RevisionID, Version: t.Version, Kind: resultEnum(t.Kind, "sharing", "cross_border", "ai"), Title: fmt.Sprintf("模板 #%d", t.RevisionID), Item: TemplateItem{RequirementCode: c.Requirement.Code}}
	}
	return c
}

var (
	checkEvidenceRecord = regexp.MustCompile(`^(?:runtime-receipt:[1-9][0-9]{0,18}|operations-event:[1-9][0-9]{0,18}|control:[1-9][0-9]{0,18}:[1-9][0-9]{0,18}|API 扫描 #[1-9][0-9]{0,18}|采集任务 #[1-9][0-9]{0,18} · 运行 #[1-9][0-9]{0,18}|来源#[1-9][0-9]{0,18} · 运行#[1-9][0-9]{0,18} · 评估#[1-9][0-9]{0,18}|来源 #[1-9][0-9]{0,18} · (?:OpenAPI 扫描 #[1-9][0-9]{0,18}|策略 #[1-9][0-9]{0,18} v[1-9][0-9]{0,9}) · 批次 [a-f0-9]{64})$`)
	checkAISummary      = regexp.MustCompile(`^来源报告的回执阶段 (decision|prepared|completed)，调用类型 (rag|model|output|tool)，策略结果 (allow|deny|approval_required|unknown)，执行结果 (succeeded|failed|not_attempted|unknown|blocked_output)。目录摘要 [0-9a-f]{64}，请求摘要 [0-9a-f]{64}。$`)
	checkHTTPStatus     = regexp.MustCompile(`返回 HTTP ([1-5][0-9]{2})。`)
)

func checkEvidenceText(kind, source, record, summary string, feishu *FeishuObservation) (string, string, string) {
	if feishu != nil && digestPattern.MatchString(feishu.SnapshotDigest) && validFeishuPermission(*feishu) {
		if source != "飞书文档权限（采集任务）" && source != "飞书权限清单（客户侧上传）" {
			source = "飞书权限结果"
		}
		return source, feishu.SnapshotDigest, "飞书权限结果"
	}
	source = resultEnum(source, "manual", aiRuntimeEvidenceSource, "受控处置执行器", "多源目录自动分类", "API 运行时自动观测", "API 运行时自动复测", "PostgreSQL 自动采集", "OpenAPI 自动检查", "安全事件集成")
	if source == "" {
		return "历史来源", "recorded", kind
	}
	if source == "manual" {
		if !ValidEvidenceTicketRef(record) {
			record = "manual"
		}
		return source, record, kind
	}
	if !checkEvidenceRecord.MatchString(record) {
		record = "recorded"
	}
	switch source {
	case aiRuntimeEvidenceSource:
		if checkAISummary.MatchString(summary) {
			return source, record, summary
		}
	case "API 运行时自动复测":
		if m := checkHTTPStatus.FindStringSubmatch(summary); m != nil {
			return source, record, "复测返回 HTTP " + m[1] + "。"
		}
		return source, record, "原命中策略自动复测"
	case "API 运行时自动观测":
		return source, record, "策略观测"
	case "安全事件集成":
		_, rule, ok := strings.Cut(summary, " · 规则 ")
		if ok {
			rule, _, _ = strings.Cut(rule, " · 类别 ")
			return source, record, "来源声明 · 规则 " + operationsPublicRuleLabel(rule)
		}
	}
	return source, record, source + " · " + kind
}

func checkEventNote(action, note string) string {
	if v := resultEnum(note, "检查记录", "整改记录", "复测记录", "自动采集 · 检查记录", "自动采集 · 整改记录", "自动采集 · 复测记录"); v != "" {
		return v
	}
	return resultEnum(action, "created", "submitted", "changes", "verified", "postgres_binding", "evidence")
}

func checkClassificationResult(a *AssetClassificationItem) *AssetClassificationItem {
	if a == nil {
		return nil
	}
	asset := a.Asset
	out := &AssetClassificationItem{
		Asset: Asset{ID: asset.ID, Name: fmt.Sprintf("资产 #%d", asset.ID),
			Category:          resultEnum(asset.Category, "business", "personal", "sensitive_personal", "unknown"),
			BusinessLevel:     resultEnum(asset.BusinessLevel, "unknown", "internal", "confidential"),
			StatutoryCategory: resultEnum(asset.StatutoryCategory, "unknown", "general", "important", "core")},
		Revision: a.Revision, Origin: resultEnum(a.Origin, "manual", "automatic", "unclassified"),
		CandidateCount: a.CandidateCount, Candidates: []ClassificationCandidate{},
		Automatic: resultClassification(a.Automatic), TaxonomyStale: a.TaxonomyStale,
	}
	if t := a.Taxonomy; t != nil {
		out.Taxonomy = &ClassificationTaxonomyReference{ID: t.ID, Revision: t.Revision}
	}
	if s := a.Standard; s != nil {
		out.Standard, _ = classificationstandards.Select(s.ID, s.LevelCode, s.RuleID, asset.StatutoryCategory)
	}
	return out
}

func runtimeFindingResult(f RuntimeFinding) RuntimeFinding {
	result := reportFinding(f)
	result.Method = resultEnum(f.Method, "GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS", "TRACE")
	if result.Rule == "" {
		result.Rule = resultEnum(f.Rule, "unregistered_success", "deprecated_success")
	}
	if det := f.Detection; det != nil && det.AutomaticRetest != nil {
		v := det.AutomaticRetest
		proof := &RuntimeAutomaticRetest{
			Version: v.Version, PolicyID: v.PolicyID, PolicyRevision: v.PolicyRevision,
			OriginalPolicy: RuntimeDetectionPolicy{ID: v.OriginalPolicy.ID, Revision: v.OriginalPolicy.Revision, Rule: resultEnum(v.OriginalPolicy.Rule, runtimeDetectionRules...)},
			AdoptedPolicy:  RuntimeDetectionPolicy{ID: v.AdoptedPolicy.ID, Revision: v.AdoptedPolicy.Revision, Rule: resultEnum(v.AdoptedPolicy.Rule, runtimeDetectionRules...)},
			WindowStart:    v.WindowStart, WindowEnd: v.WindowEnd, Requests: v.Requests, Observed: v.Observed,
		}
		if v.ScopeKey != "" && v.PolicyID > 0 {
			proof.ScopeKey = fmt.Sprintf("policy:%d", v.PolicyID)
		}
		if digestPattern.MatchString(v.ScopeDigest) {
			proof.ScopeDigest = v.ScopeDigest
		}
		result.Detection.AutomaticRetest = proof
	}
	return result
}

func (d CheckDetail) Result() CheckDetail {
	d.Check = d.Check.Result()
	d.Classification = checkClassificationResult(d.Classification)
	if f := d.RuntimeFinding; f != nil {
		result := runtimeFindingResult(*f)
		d.RuntimeFinding = &result
	}
	for i, e := range d.Evidence {
		e.SourceSystem, e.SourceRecord, e.Summary = checkEvidenceText(e.Kind, e.SourceSystem, e.SourceRecord, e.Summary, e.Feishu)
		if e.SourceRecord == "recorded" || e.SourceRecord == "manual" {
			e.SourceRecord = fmt.Sprintf("evidence:%d", e.ID)
		}
		e.AutomationRunID = ""
		if e.automationRunKey > 0 {
			e.AutomationRunID = fmt.Sprintf("run:%d", e.automationRunKey)
		}
		if raw := e.Postgres; raw != nil {
			e.Postgres = reportPostgres(raw)
			for _, reason := range raw.AssessmentReasons {
				if keep := resultEnum(reason, "no_sensitive_candidate", "sensitive_candidate", "public_select", "named_select", "no_non_owner_select", "classification_insufficient", "classification_conflict", "classification_matched", "classification_unreviewed", "classification_consistent"); keep != "" {
					e.Postgres.AssessmentReasons = append(e.Postgres.AssessmentReasons, keep)
				}
			}
		}
		if a := e.Catalog; a != nil {
			e.Catalog = &CatalogClassificationAssessment{ID: a.ID, AssetID: a.AssetID, SourceID: a.SourceID, SourceRevision: a.SourceRevision, RunID: a.RunID, ObservedAt: a.ObservedAt, CollectionStartedAt: a.CollectionStartedAt, ClassificationRevision: a.ClassificationRevision, Comparison: resultEnum(a.Comparison, "matched", "conflict", "insufficient", "unreviewed"), Eligible: a.Eligible, PreviousCheckID: a.PreviousCheckID}
		}
		d.Evidence[i] = e
	}
	for i := range d.Events {
		e := &d.Events[i]
		e.Note = checkEventNote(e.Action, e.Note)
	}
	return d
}

// The application was independently bound by readCheckAIRuntimeReceipt to the
// currently published activity. No caller-supplied request ID or audit prose is included.
func checkReceiptResult(v AISecurityRuntimeEvent) AISecurityRuntimeEvent {
	out := AISecurityRuntimeEvent{
		ID: v.ID, SourceID: v.SourceID, ApplicationID: v.ApplicationID, Current: v.Current,
		RuntimeCompatibility: v.RuntimeCompatibility, OccurredAt: v.OccurredAt, ReceivedAt: v.ReceivedAt,
		Stage: resultEnum(v.Stage, "prepared", "completed", "decision"), Kind: resultEnum(v.Kind, "rag", "model", "tool", "output"),
		Outcome:         resultEnum(v.Outcome, "allow", "deny", "approval_required", "unknown"),
		ExecutionStatus: resultEnum(v.ExecutionStatus, "succeeded", "failed", "blocked_output", "not_attempted", "unknown"),
	}
	if digestPattern.MatchString(v.CatalogDigest) {
		out.CatalogDigest = v.CatalogDigest
	}
	if digestPattern.MatchString(v.RequestDigest) {
		out.RequestDigest = v.RequestDigest
	}
	if projected, err := aisecurity.ProjectResult(v.Record); err == nil {
		out.Record = projected.Audit()
		out.EventID = projected.EventID
	}
	out.Record.Decision.ApplicationID = out.ApplicationID
	out.Record.Decision.CatalogDigest = out.CatalogDigest
	out.Record.Decision.RequestDigest = out.RequestDigest
	return out
}
