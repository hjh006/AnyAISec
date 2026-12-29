package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// VerificationReport contains fixed explanations, workspace aliases and
// server-issued IDs. It excludes copies of configurations, tasks and receipts.
type VerificationReport struct {
	Components            *ComponentCoverage `json:"components,omitempty"`
	supplySignals         []workSignal
	GraphDigest           string             `json:"graphDigest,omitempty"`
	Links                 *VerificationLinks `json:"links,omitempty"`
	Effectiveness         *BehaviorScorecard `json:"effectiveness,omitempty"`
	GatewayCoverage       []GatewayCoverage  `json:"gatewayCoverage,omitempty"`
	Pack                  *VerificationPin   `json:"pack,omitempty"`
	ComparisonGaps        []string           `json:"comparisonGaps,omitempty"`
	highTasks             []VerificationRecommendation
	RunID                 int64                        `json:"runId"`
	GeneratedAt           time.Time                    `json:"generatedAt"`
	Trigger               string                       `json:"trigger"`
	ConfigurationRevision int64                        `json:"configurationRevision"`
	PublishedRevision     int64                        `json:"publishedRevision"`
	BaselineDigest        string                       `json:"baselineDigest"`
	Digest                string                       `json:"digest"`
	Priority              string                       `json:"priority"`
	Summary               string                       `json:"summary"`
	Agents                []VerificationAgent          `json:"agents"`
	Recommendations       []VerificationRecommendation `json:"recommendations"`
	Truncated             bool                         `json:"truncated"`
	GraphNodes            int                          `json:"graphNodes"`
	GraphEdges            int                          `json:"graphEdges"`
	BehaviorFindings      int                          `json:"behaviorFindings"`
	VerifiedSteps         int                          `json:"verifiedSteps"`
	ScannedSteps          int                          `json:"scannedSteps"`
	Open                  int                          `json:"open"`
	Recovered             int                          `json:"recovered"`
}

type VerificationAgent struct {
	Role    string `json:"role"`
	Label   string `json:"label"`
	Status  string `json:"status"`
	Summary string `json:"summary"`
	Checked int    `json:"checked"`
	Raised  int    `json:"raised"`
}

type VerificationRecommendation struct {
	Priority         string `json:"priority"`
	Role             string `json:"role"`
	Title            string `json:"title"`
	Detail           string `json:"detail"`
	Action           string `json:"action"`
	TaskID           string `json:"taskId,omitempty"`
	Probe            string `json:"probe,omitempty"`
	ReceiptID        int64  `json:"receiptId,omitempty"`
	GatewayReceiptID int64  `json:"gatewayReceiptId,omitempty"`
	ApplicationRef   string `json:"applicationRef,omitempty"`
	AssetRef         string `json:"assetRef,omitempty"`
}

func (s *Store) VerificationReport(ctx context.Context, ws, actor, id int64) (VerificationReport, error) {
	var out VerificationReport
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if _, e := checkRole(ctx, tx, ws, actor, false); e != nil {
			return e
		}
		if err := loadVerificationReport(ctx, tx, ws, id, &out); err != nil {
			return err
		}
		return loadVerificationLinks(ctx, tx, ws, &out)
	})
	if err != nil {
		return VerificationReport{}, storeError(err)
	}
	return out, nil
}

func (r VerificationReport) digest() string {
	r.Digest = ""
	r.Links = nil
	return assessmentDigest(r)
}

// Use one repeatable-read transaction for all roles. pgx.Tx is serial, so
// pass typed results forward and never dispatch concurrent readers on it.
func saveVerificationReport(ctx context.Context, tx pgx.Tx, ws int64, run VerificationRun) error {
	behavior, err := readAgentBehavior(ctx, tx, ws, 24)
	if err != nil {
		return err
	}
	graph, err := buildAIRiskGraph(ctx, tx, ws, behavior)
	if err != nil {
		return err
	}
	report := reviewVerification(run, behavior, graph)
	evaluation, err := evaluateBehavior(ctx, tx, ws, 0, "", behavior, run.Evidence)
	if err != nil {
		return err
	}
	report.Effectiveness = &evaluation.Scorecard
	report.GraphDigest, err = saveVerificationGraph(ctx, tx, ws, run, graph)
	if err != nil {
		return err
	}
	report.Digest = report.digest()
	if err = projectVerificationWork(ctx, tx, ws, run, report); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE plume.ai_verification_runs SET analysis=$3 WHERE workspace_id=$1 AND id=$2`, ws, run.ID, report)
	return err
}

const recommendationLimit = 24

func reviewVerification(run VerificationRun, b AgentBehaviorReport, graph AIRiskGraph) VerificationReport {
	r := VerificationReport{
		RunID: run.ID, GeneratedAt: run.CreatedAt, Trigger: run.Trigger, ConfigurationRevision: run.ConfigurationRevision,
		PublishedRevision: run.Evidence.PublishedRevision, BaselineDigest: run.BaselineDigest,
		Truncated:  run.Evidence.Truncated || b.Truncated || graph.Truncated,
		GraphNodes: len(graph.Nodes), GraphEdges: len(graph.Edges), BehaviorFindings: b.FindingCount, VerifiedSteps: b.VerifiedSteps, ScannedSteps: b.ScannedSteps,
		Recommendations: []VerificationRecommendation{},
	}
	if run.Retest != nil {
		r.Open, r.Recovered = run.Retest.Open, run.Retest.Recovered
		r.Truncated = r.Truncated || run.Retest.Truncated
	}
	r.Components = graph.Components
	r.supplySignals = graph.supplySignals
	r.GatewayCoverage = b.Coverage
	r.ComparisonGaps = run.ComparisonGaps
	r.reviewPolicy(run)
	gaps := r.reviewEvidence(run.Evidence, graph.applicationNodes)
	signals := r.reviewBehavior(b)
	r.traceImpact(graph, signals, gaps)
	for _, item := range r.Recommendations {
		if item.Priority == "high" && item.TaskID != "" {
			r.highTasks = append(r.highTasks, item)
		}
	}
	r.reconcile()
	r.Digest = r.digest()
	return r
}

func (r *VerificationReport) reviewPolicy(run VerificationRun) {
	a := VerificationAgent{Role: "policy", Label: "策略验证", Status: "clear"}
	for _, c := range run.Cases {
		if c.Status == "not_applicable" {
			continue
		}
		a.Checked++
		if c.Status != "failed" {
			continue
		}
		a.Raised++
		title := "基线检查未通过"
		if slices.Contains(run.Regressions, c.Probe) {
			title = "上次通过的检查出现退化"
		}
		domain, _, _ := strings.Cut(c.Probe, ".")
		action := "核对应用与主体的双向授权及有效期，修正后重新验证。"
		switch domain {
		case "tool":
			action = "复核工具审批、允许的动作、目标及参数范围，再执行工具策略回归。"
		case "rag":
			action = "复查知识库版本、主体的文档访问权限及有效期，再验证允许和拒绝路径。"
		case "model":
			action = "核对模型绑定、数据分类和供应方处理限制，再验证可用范围。"
		}
		name := strings.ReplaceAll(c.Name, "文档ACL", "文档权限")
		if label := verificationCheckNames[domain]; label != "" {
			name = label + " · " + strings.TrimPrefix(name, domain)
		}
		r.Recommendations = append(r.Recommendations, VerificationRecommendation{Role: a.Role, Priority: "high", Probe: c.Probe,
			Title: title, Detail: fmt.Sprintf("草稿 v%d 的「%s」未达到基线要求。", run.ConfigurationRevision, name), Action: action})
	}
	a.Summary = fmt.Sprintf("草稿 v%d 有 %d 项适用检查，%d 项失败，%d 项较上次退化。", run.ConfigurationRevision, a.Checked, a.Raised, len(run.Regressions))
	switch run.Status {
	case "failed":
		a.Status = "attention"
		if a.Raised == 0 {
			a.Raised = 1
			a.Summary = "当前草稿存在配置诊断或必需探针覆盖缺口。"
			r.Recommendations = append(r.Recommendations, VerificationRecommendation{Role: a.Role, Priority: "high", Title: "配置基线未通过", Detail: a.Summary, Action: "打开策略回归检查配置诊断和缺失的必需探针。"})
		}
	case "unconfigured":
		a.Status = "insufficient"
		a.Summary = "尚无可验证的应用。请先保存应用与主体的授权配置。"
	}
	if p := run.Pack; p != nil {
		r.Pack = &p.VerificationPin
		a.Checked += p.Passed + p.Failed
		a.Raised += p.Failed
		a.Summary += fmt.Sprintf(" 固定回归包 #%d 共 %d 项，%d 项通过，%d 项未通过，%d 项不适用。", p.ID, len(p.Cases), p.Passed, p.Failed, len(p.Cases)-p.Failed-p.Passed)
		if p.Failed > 0 {
			a.Status = "attention"
			r.Recommendations = append(r.Recommendations, VerificationRecommendation{Role: "policy", Priority: "high", Title: "固定回归包存在失败用例", Detail: fmt.Sprintf("回归包 #%d 的 %d 个用例未达到已审批的预期。", p.ID, p.Failed), Action: "核对用例定义和实际结果，在相同版本与范围下重新验证。"})
		}
	}
	r.Agents = append(r.Agents, a)
}

var verificationCheckNames = map[string]string{"model": "模型调用", "rag": "资料检索", "tool": "工具执行", "held": "输出拦截", "denial": "执行前拒绝"}

func (r *VerificationReport) reviewEvidence(e ContinuousEvidence, appNodes map[string]string) map[string]bool {
	a := VerificationAgent{Role: "evidence", Label: "回执核对", Status: "clear", Checked: e.Required, Raised: e.Required - e.Observed + e.Unknown + e.Conflicts}
	a.Summary = fmt.Sprintf("发布版 v%d 的 %d 个启用应用已覆盖 %d/%d 项，%d 条结果未知，%d 条存在冲突。", e.PublishedRevision, e.Applications, e.Observed, e.Required, e.Unknown, e.Conflicts)
	if e.Status != "covered" {
		a.Status = "insufficient"
	}
	switch e.Status {
	case "unpublished":
		a.Summary = "尚无发布版。完成独立发布复核后再核对运行回执。"
	case "inactive":
		a.Summary = "发布版没有启用中的应用，无法核对运行覆盖。"
	}
	gaps := map[string]bool{}
	for _, app := range e.Items {
		ref := appNodes[app.ApplicationRef]
		var missing []string
		for _, c := range app.Checks {
			if c.ReceiptID == 0 {
				missing = append(missing, verificationCheckNames[c.Kind])
			}
		}
		if app.Unknown+app.Conflicts > 0 {
			a.Status = "attention"
			r.Recommendations = append(r.Recommendations, VerificationRecommendation{Role: a.Role, Priority: "review", ApplicationRef: ref, ReceiptID: app.reviewReceiptID, Title: "运行结果需要核实",
				Detail: fmt.Sprintf("该应用存在 %d 条未知结果和 %d 条冲突记录，无法从这些记录确认执行结果。", app.Unknown, app.Conflicts),
				Action: "按来源核对同一请求的决策、执行和结算记录，确认实际结果后再处理重试。"})
		}
		if len(missing) == 0 {
			continue
		}
		if ref != "" {
			gaps[ref] = true
		}
		action := "核实获准的验收流程是否产生对应流量，在回执到达后复测。"
		if app.ActiveSources == 0 {
			action = "核对运行来源是否仍有效，并确认来源已绑定当前发布目录。"
		}
		r.Recommendations = append(r.Recommendations, VerificationRecommendation{Role: a.Role, Priority: "review", ApplicationRef: ref, Title: "应用缺少运行回执",
			Detail: "近 24 小时内缺少" + strings.Join(missing, "、") + "的匹配回执。", Action: action})
	}
	r.Agents = append(r.Agents, a)
	return gaps
}

func loadVerificationReport(ctx context.Context, tx pgx.Tx, ws, id int64, out *VerificationReport) error {
	if e := tx.QueryRow(ctx, `SELECT r.analysis FROM plume.ai_verification_runs r
    JOIN plume.workspaces w ON w.id=r.workspace_id WHERE r.workspace_id=$1 AND r.id=$2
    AND r.analysis IS NOT NULL AND r.created_at>now()-w.result_retention_days*interval '24 hours'`, ws, id).Scan(out); e != nil {
		return e
	}
	if out.RunID != id || out.Digest != out.digest() {
		return ErrConflict
	}
	return nil
}
