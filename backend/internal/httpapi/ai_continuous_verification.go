package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/hjh006/scarlet-plume/backend/internal/store"
)

func (s *server) aiVerificationRoutes(mux *http.ServeMux) {
	const base = "/api/v1/workspaces/{slug}/ai-security"
	mux.HandleFunc("GET "+base+"/continuous-verification/packs", s.workspace(false, s.verificationPacks))
	mux.HandleFunc("POST "+base+"/continuous-verification/packs/{id}/review", s.workspace(false, s.reviewVerificationPack))
	mux.HandleFunc("GET "+base+"/agent-behavior", s.workspace(false, s.agentBehavior))
	mux.HandleFunc("POST "+base+"/agent-behavior/labels", s.workspace(true, s.labelBehavior))
	mux.HandleFunc("POST "+base+"/agent-behavior/labels/{id}/review", s.workspace(false, s.reviewBehavior))
	mux.HandleFunc("GET "+base+"/risk-graph", s.workspace(false, s.aiRiskGraph))
	mux.HandleFunc("GET "+base+"/continuous-verification/{run}/report", s.workspace(false, s.verificationReport))
	mux.HandleFunc("GET "+base+"/continuous-verification/{run}/report/graph", s.workspace(false, s.verificationGraph))
	mux.HandleFunc("GET "+base+"/continuous-verification/{run}/report/graph/export", s.workspace(false, s.verificationGraph))
	mux.HandleFunc("GET "+base+"/continuous-verification/{run}/report/exports", s.workspace(false, s.verificationExports))
	mux.HandleFunc("GET "+base+"/continuous-verification/{run}/report/export", s.workspace(false, s.verificationReport))
	mux.HandleFunc("GET "+base+"/continuous-verification", s.workspace(false, s.continuousVerification))
	mux.HandleFunc("PUT "+base+"/continuous-verification", s.workspace(true, s.continuousVerification))
	mux.HandleFunc("POST "+base+"/continuous-verification/run", s.workspace(true, s.continuousVerification))
}

func verificationWindow(w http.ResponseWriter, r *http.Request, fallback int) (int, bool) {
	w.Header().Set("Cache-Control", "no-store")
	q, e := exactQuery(r, "hours")
	if e != nil || q.Has("hours") && q.Get("hours") != "24" && q.Get("hours") != "168" {
		fail(w, 400, "请选择最近 24 小时或 7 天。")
		return 0, false
	}
	if q.Get("hours") == "24" {
		return 24, true
	}
	if q.Get("hours") == "168" {
		return 168, true
	}
	return fallback, true
}

func (s *server) aiRiskGraph(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	hours, ok := verificationWindow(w, r, 168)
	if !ok {
		return
	}
	out, e := s.store.AIRiskGraph(r.Context(), ws.ID, u.ID, hours)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, http.StatusOK, out)
}

func (s *server) agentBehavior(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	hours, ok := verificationWindow(w, r, 24)
	if !ok {
		return
	}
	out, e := s.store.AgentBehavior(r.Context(), ws.ID, u.ID, hours)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, http.StatusOK, out)
}

func (s *server) continuousVerification(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	if _, e := exactQuery(r); e != nil {
		operationsFailure(w, e)
		return
	}
	var result store.ContinuousVerificationState
	var err error
	switch r.Method {
	case http.MethodPut:
		if ws.Role != "owner" {
			operationsFailure(w, store.ErrForbidden)
			return
		}
		var in struct {
			Pack             *store.VerificationPin `json:"pack,omitempty"`
			ExpectedRevision *int64                 `json:"expectedRevision"`
			Enabled          *bool                  `json:"enabled"`
			IntervalHours    *int                   `json:"intervalHours"`
		}
		if !readStrictResultJSON(w, r, &in, 512) {
			return
		}
		if in.ExpectedRevision == nil || in.Enabled == nil || in.IntervalHours == nil {
			fail(w, 400, "请提供当前计划版本、启用状态及验证间隔。")
			return
		}
		result, err = s.store.SetContinuousVerification(r.Context(), ws.ID, u.ID, store.ContinuousVerificationPlan{
			Pack: in.Pack, Revision: *in.ExpectedRevision, Enabled: *in.Enabled, IntervalHours: *in.IntervalHours,
		})
		if err == store.ErrInvalid {
			fail(w, 400, "请核对计划版本，并选择 1、6 或 24 小时的验证间隔。")
			return
		}
	case http.MethodPost:
		if !readStrictResultJSON(w, r, &struct{}{}, 128) {
			return
		}
		result, err = s.store.RunContinuousVerification(r.Context(), ws.ID, u.ID)
	default:
		result, err = s.store.ContinuousVerification(r.Context(), ws.ID, u.ID)
	}
	if err != nil {
		operationsFailure(w, err)
		return
	}
	respond(w, http.StatusOK, result)
}

func (s *server) verificationReport(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	id, e := positiveID(r.PathValue("run"))
	if _, err := exactQuery(r); e != nil || err != nil {
		fail(w, 400, "请提供有效的验证编号。")
		return
	}
	out, e := s.store.VerificationReport(r.Context(), ws.ID, u.ID, id)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	if !strings.HasSuffix(r.Pattern, "/export") {
		respond(w, http.StatusOK, out)
		return
	}
	file := []byte(verificationMarkdown(out))
	if !s.prepareVerificationFile(w, r, ws.ID, u.ID, id, "markdown", out.Digest, file) {
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="anyaisec-verification-%d.md"`, id))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(file)
}

// This export is intentionally limited to the sealed report. All labels
// come from the built-in rules, all identifiers are aliases or server IDs.
func verificationMarkdown(r store.VerificationReport) string {
	var b strings.Builder
	priority := map[string]string{"high": "优先处理", "review": "待复核", "insufficient": "证据不足", "clear": "未发现待处理问题", "attention": "需关注"}
	trigger := map[string]string{"scheduled": "定时验证", "manual": "手动验证", "retest": "整改复测"}
	fmt.Fprintf(&b, "# 赤翎 · AI 安全验证报告 #%d\n\n%s · %s · %s\n\n%s\n\n", r.RunID, r.GeneratedAt.UTC().Format(time.RFC3339), trigger[r.Trigger], priority[r.Priority], r.Summary)
	fmt.Fprintf(&b, "草稿 v%d · 发布版 v%d · 近 24 小时核对 %d/%d 个步骤 · %d 条行为线索 · 图谱 %d 个节点、%d 条关系\n\n", r.ConfigurationRevision, r.PublishedRevision, r.VerifiedSteps, r.ScannedSteps, r.BehaviorFindings, r.GraphNodes, r.GraphEdges)
	b.WriteString("## 分工与依据\n\n")
	roles := map[string]string{}
	for _, a := range r.Agents {
		roles[a.Role] = a.Label
		fmt.Fprintf(&b, "- **%s · %s**　%s\n", a.Label, priority[a.Status], a.Summary)
	}
	if len(r.Recommendations) > 0 {
		b.WriteString("\n## 影响与整改建议\n")
	}
	for i, item := range r.Recommendations {
		fmt.Fprintf(&b, "\n### %d. %s · %s\n\n%s · %s\n\n%s\n\n", i+1, priority[item.Priority], item.Title, roles[item.Role], item.Detail, item.Action)
		var refs []string
		for _, entry := range [][2]string{{"任务", item.TaskID}, {"探针", item.Probe}, {"应用", item.ApplicationRef}, {"资产", item.AssetRef}} {
			if entry[1] != "" {
				refs = append(refs, entry[0]+" `"+entry[1]+"`")
			}
		}
		if item.ReceiptID > 0 {
			refs = append(refs, fmt.Sprintf("运行回执 #%d", item.ReceiptID))
		}
		if item.GatewayReceiptID > 0 {
			refs = append(refs, fmt.Sprintf("网关回执 #%d", item.GatewayReceiptID))
		}
		if len(refs) > 0 {
			b.WriteString(strings.Join(refs, " · ") + "\n")
		}
	}
	b.WriteString("\n## 复测与适用范围\n\n")
	fmt.Fprintf(&b, "本轮恢复 %d 项，另有 %d 项待核实。修正后请复测，发布后请核对新回执。\n\n", r.Recovered, r.Open)
	b.WriteString("本报告按验证当时的数据生成。目录关系描述配置范围，行为线索仍需人工核实。发布审批独立执行。\n\n")
	if r.Truncated {
		b.WriteString("部分证据或建议因留存期限或数量上限未列出。\n\n")
	}
	if r.Pack != nil {
		fmt.Fprintf(&b, "固定回归包 #%d · 审批修订 %d · 摘要 `%s`\n\n", r.Pack.ID, r.Pack.Revision, r.Pack.Digest)
	}
	if c := r.Components; c != nil {
		fmt.Fprintf(&b, "制品 %d 个，抽样 %d 份清单，高危或严重风险组件 %d 个，摘要不符 %d 份，未评估 %d 份，过期 %d 份。\n\n", c.Targets, c.Sampled, c.HighRisk, c.Mismatched, c.Unassessed, c.Expired)
	}
	if c := r.Effectiveness; c != nil {
		b.WriteString("## 检测效果\n\n")
		fmt.Fprintf(&b, "网关步骤 %d/%d，独立来源检查 %d/%d，观察线索 %d 条。\n\n", c.GatewayVerified, c.GatewayScanned, c.SourcesObserved, c.SourcesExpected, c.ShadowSignals)
		b.WriteString("| 样本 | 版本 | 计分 | 命中 | 正确排除 | 误报 | 漏报 | 未核验 | 其中截断 |\n|---|---|---:|---:|---:|---:|---:|---:|---:|\n")
		row := func(name, version string, v store.BehaviorScore) {
			fmt.Fprintf(&b, "| %s | %s | %d | %d | %d | %d | %d | %d | %d |\n", name, version, v.Scored, v.TP, v.TN, v.FP, v.FN, v.Unverified, v.Limited)
		}
		row("固定行为", c.BaseVersion, c.Fixed.Base)
		row("固定行为", c.CandidateVersion, c.Fixed.Candidate)
		row("复核行为", c.BaseVersion, c.Reviewed.Base)
		row("复核行为", c.CandidateVersion, c.Reviewed.Candidate)
		if v := c.Context; v != nil {
			row("固定上下文", v.BaseVersion, v.Scores.Base)
			row("固定上下文", v.CandidateVersion, v.Scores.Candidate)
			fmt.Fprintf(&b, "\n上下文样例摘要 `%s`\n", v.SampleDigest)
		}
		fmt.Fprintf(&b, "\n行为样例摘要 `%s`，复核记录集合摘要 `%s`。固定样例只用于验证规则逻辑。\n\n", c.FixtureDigest, c.ReviewedDigest)
		if c.Limited {
			b.WriteString("本轮采样不完整，请核对有效样本范围。\n\n")
		}
	}
	if r.GraphDigest != "" {
		fmt.Fprintf(&b, "历史图谱结构摘要（SHA-256） `%s`\n\n", r.GraphDigest)
	}
	b.WriteString("结构摘要用于核对报告数据。文件字节摘要见工作区导出记录，两者均不提供数字签名。\n\n")
	fmt.Fprintf(&b, "基线摘要 `%s`\n\n报告数据摘要（SHA-256） `%s`\n", r.BaselineDigest, r.Digest)
	return b.String()
}

func (s *server) verificationPacks(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	q, e := exactQuery(r, "before")
	var before int64
	if e == nil && q.Has("before") {
		before, e = positiveID(q.Get("before"))
	}
	if e != nil {
		operationsFailure(w, e)
		return
	}
	out, e := s.store.VerificationPacks(r.Context(), ws.ID, u.ID, before)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, 200, out)
}

func (s *server) reviewVerificationPack(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	w.Header().Set("Cache-Control", "no-store")
	if ws.Role != "owner" && ws.Role != "reviewer" {
		operationsFailure(w, store.ErrForbidden)
		return
	}
	if _, e := exactQuery(r); e != nil {
		operationsFailure(w, e)
		return
	}
	id, e := positiveID(r.PathValue("id"))
	if e != nil {
		operationsFailure(w, e)
		return
	}
	var in struct {
		Approved *bool  `json:"approved"`
		Revision *int64 `json:"revision"`
		Digest   string `json:"digest"`
	}
	if !readStrictResultJSON(w, r, &in, 512) {
		return
	}
	if in.Approved == nil || in.Revision == nil {
		operationsFailure(w, store.ErrInvalid)
		return
	}
	if e = s.store.ReviewVerificationPack(r.Context(), ws.ID, u.ID, store.VerificationPin{ID: id, Revision: *in.Revision, Digest: in.Digest}, *in.Approved); e != nil {
		operationsFailure(w, e)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) labelBehavior(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	var in store.BehaviorLabelInput
	if !readGovernanceJSON(w, r, &in, 1024) {
		return
	}
	out, e := s.store.LabelBehavior(r.Context(), ws.ID, u.ID, in)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, 201, out)
}

func (s *server) reviewBehavior(w http.ResponseWriter, r *http.Request, u store.User, ws store.Workspace) {
	id, e := positiveID(r.PathValue("id"))
	if e != nil {
		operationsFailure(w, e)
		return
	}
	var input struct {
		Approve *bool `json:"approve"`
	}
	if !readGovernanceJSON(w, r, &input, 512) {
		return
	}
	if input.Approve == nil {
		operationsFailure(w, store.ErrInvalid)
		return
	}
	out, e := s.store.ReviewBehaviorLabel(r.Context(), ws.ID, u.ID, id, *input.Approve)
	if e != nil {
		operationsFailure(w, e)
		return
	}
	respond(w, 200, out)
}
