package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/pkg/aisecurity"
	"github.com/jackc/pgx/v5"
)

const (
	aiScopeEngine     = "当前冻结配置的引擎契约检查；不调用真实模型、知识库或工具。"
	aiScopeCoverage   = "每个已启用的资产族至少一个可构造正向/审批门槛用例；未知身份、目标和过期请求作否定用例。"
	aiScopeLimits     = "不证明全部客户业务、来源ACL完整性、供应链、真实执行或独立复测通过。"
	aiScopeTasks      = "任务策略采用显式合成可信上下文检查纯引擎契约，不创建真实任务、不占用步数或预算，也不证明客户节点任务准入成功。"
	aiScopeBudget     = "配置候选评测达到8192次预算，范围未穷尽；门禁保持未通过。"
	aiScopeDisabled   = "明确停用模式：所有已登记应用均disabled，仅拒绝路径验证，不表示业务可用。"
	aiScopeRegression = "注册合成探针与当前配置门禁；不调用真实上游，也不验证实际工具定义、模型响应或外部身份源。"
)

// Preserve the identity of unknown historical protocol versions and comparison
// fields without passing free-form text through to the next consumer.
func evaluationLabel(key flowResultKey, field, value string, issued bool, public ...string) string {
	if slices.Contains(public, value) {
		return value
	}
	return key.value("ai-evaluation-"+field, value, issued)
}

var evaluationProbes = func() map[string]aiRegressionProbe {
	result := map[string]aiRegressionProbe{}
	for _, probe := range aiRegressionProbes() {
		result[probe.id] = probe
	}
	return result
}()

var evaluationDiagnosticNames = func() map[string]bool {
	names := map[string]bool{"评测预算": true, "客户配置范围": true}
	for _, p := range evaluationProbes {
		names[p.name] = true
	}
	for _, kind := range []string{"rag", "model", "tool"} {
		names[kind+"任务引用不能替代可信上下文"] = true
		names[kind+"当前配置可用范围"] = true
	}
	return names
}()

func evaluationCaseResult(k flowResultKey, c AISecurityEvaluationCase, issued bool) AISecurityEvaluationCase {
	c.ID = aiRegressionCaseRef(k, c.ID, issued)
	c.DefinitionDigest = k.value("ai-evaluation-definition", c.DefinitionDigest, issued)
	if p, ok := evaluationProbes[c.Probe]; ok {
		c.Name, c.Dimension = p.name, p.dimension
	} else {
		c.Probe = ""
		c.Dimension = resultEnum(c.Dimension, AISecurityRegressionDimensions()...)
		if !evaluationDiagnosticNames[c.Name] {
			c.Name = "配置诊断"
		}
	}
	c.CatalogScope = resultEnum(c.CatalogScope, "derived_engine_contract")
	c.Status = evaluationLabel(k, "case-status", c.Status, issued, "passed", "failed", "not_applicable")
	c.Expected = evaluationLabel(k, "expected", c.Expected, issued, "allow", "deny", "configured", "完成所列范围", "可构造正向或审批门槛用例", "至少一个已启用资产族与有效应用身份")
	c.Actual = evaluationLabel(k, "actual", c.Actual, issued, "allow", "deny", "approval_required", "not_applicable", "预算截断", "未找到", "未配置")
	if !decisionCode(c.Code) {
		c.Code = evaluationLabel(k, "code", c.Code, issued, "probe_not_applicable", "evaluation_budget_exhausted", "no_usable_configured_scope", "empty_catalog")
	}
	return c
}

func evaluationDimensions(values []string) []string {
	return slices.DeleteFunc(slices.Clone(values), func(s string) bool { return !slices.Contains(AISecurityRegressionDimensions(), s) })
}

func aiEvaluationResult(k flowResultKey, e AISecurityEvaluation, issued bool) AISecurityEvaluation {
	e.ResultProjectionVersion = 1
	e.Status = resultEnum(e.Status, "passed", "failed")
	e.GateVersion = evaluationLabel(k, "gate", e.GateVersion, issued, "legacy", AISecurityRegressionGate)
	e.EngineVersion = evaluationLabel(k, "engine", e.EngineVersion, issued, aisecurity.RuntimeProtocolVersion)
	e.InspectionVersion = evaluationLabel(k, "inspector", e.InspectionVersion, issued, aisecurity.InspectionVersion, aisecurity.LegacyInspectionVersion)
	if !digestPattern.MatchString(e.CatalogDigest) {
		e.CatalogDigest = ""
	}
	if e.Pack != nil {
		s := aiRegressionSummaryResult(k, *e.Pack, issued)
		if !digestPattern.MatchString(s.Digest) {
			s.Digest = ""
		}
		// For newly imported result-only packs the exported and frozen digests are
		// identical. A legacy pack's derived export commitment is available from
		// its validated pack endpoint, never taken on trust from evaluation JSON.
		if s.ResultDigest != s.Digest {
			s.ResultDigest = ""
		}
		e.Pack = &s
	}
	e.RequiredDimensions = evaluationDimensions(e.RequiredDimensions)
	e.CoveredDimensions = evaluationDimensions(e.CoveredDimensions)
	e.Scope = slices.DeleteFunc(slices.Clone(e.Scope), func(v string) bool {
		return resultEnum(v, aiScopeEngine, aiScopeCoverage, aiScopeLimits, aiScopeTasks, aiScopeBudget, aiScopeDisabled, aiScopeRegression) == ""
	})
	for i, gap := range e.CoverageGaps {
		probe, ok := strings.CutPrefix(gap, "missing_or_failed_probe:")
		if _, known := evaluationProbes[probe]; ok && known {
			continue
		}
		e.CoverageGaps[i] = evaluationLabel(k, "gap", gap, issued, "current_configuration_diagnostics_failed", "test_pack_superseded", "versioned_pack_required", "destination_privacy_evidence_required")
	}
	for i, c := range e.Cases {
		e.Cases[i] = evaluationCaseResult(k, c, issued)
	}
	for i, c := range e.Diagnostics {
		e.Diagnostics[i] = evaluationCaseResult(k, c, issued)
	}
	for i, r := range e.PublicationReviews {
		r.EngineVersion = evaluationLabel(k, "engine", r.EngineVersion, issued, aisecurity.RuntimeProtocolVersion)
		r.Note = resultEnum(r.Note, "independent_review")
		if e.Pack == nil || r.PackDigest != e.Pack.Digest {
			r.PackDigest = ""
		}
		e.PublicationReviews[i] = r
	}
	return e
}

// Legacy runs hashed the private case definition. Translate a legacy proof only
// when its signed case ID and definition both match the independently validated
// frozen pack. This is needed only for comparison, never for publication.
func aiLoadComparisonEvaluation(ctx context.Context, tx pgx.Tx, ws, id int64) (AISecurityEvaluation, error) {
	e, err := aiLoadEvaluation(ctx, tx, ws, id)
	if err != nil || !e.legacyDefinitions || e.Pack == nil {
		return e, err
	}
	p, summary, err := aiLoadFrozenPack(ctx, tx, ws, e.Pack.ID)
	if errors.Is(err, ErrNotFound) {
		return e, nil
	}
	if err != nil {
		return e, err
	}
	if p.ResultVersion != 0 || summary.Digest != e.Pack.Digest {
		return e, nil
	}
	k, err := loadFlowResultKey(ctx, tx, ws)
	if err != nil {
		return e, err
	}
	safe, err := aiRegressionPackResult(k, p)
	if err != nil {
		return e, err
	}
	type proof struct{ old, current string }
	definitions := make(map[string]proof, len(p.Cases))
	for i, c := range p.Cases {
		definitions[safe.Cases[i].ID] = proof{evaluationDefinitionRef(k, c), evaluationDefinitionRef(k, safe.Cases[i])}
	}
	for i, c := range e.Cases {
		if d, ok := definitions[c.ID]; ok && d.old == c.DefinitionDigest {
			e.Cases[i].comparisonDefinition = d.current
		}
	}
	return e, nil
}

func evaluationDefinitionRef(k flowResultKey, c AISecurityRegressionCase) string {
	raw, _ := json.Marshal(c)
	return k.ref("ai-evaluation-definition", assessmentDigest(scenarioCanonicalJSON(raw)))
}

func (c AISecurityEvaluationCase) comparableDefinition() string {
	if c.comparisonDefinition != "" {
		return c.comparisonDefinition
	}
	return c.DefinitionDigest
}

func recordAIPublicationReview(ctx context.Context, tx pgx.Tx, ws, evaluationID, actor, revision int64, digest string, now time.Time) error {
	// The caller has locked the workspace and re-executed this exact frozen gate.
	// Each reviewer attests to an immutable evaluation once.
	var id int64
	err := tx.QueryRow(ctx, `WITH gate AS (
		SELECT id,configuration_revision FROM plume.ai_security_evaluations
		WHERE workspace_id=$1 AND id=$2 AND configuration_revision=$4
	), recorded AS (
		INSERT INTO plume.ai_security_publication_reviews
		(evaluation_id,actor_id,configuration_revision,pack_digest,engine_version,rechecked_at)
		SELECT id,$3,configuration_revision,$5,$6,$7 FROM gate
		ON CONFLICT(evaluation_id,actor_id) DO NOTHING)
	SELECT id FROM gate`, ws, evaluationID, actor, revision, digest, aisecurity.RuntimeProtocolVersion, now).Scan(&id)
	return storeError(err)
}
