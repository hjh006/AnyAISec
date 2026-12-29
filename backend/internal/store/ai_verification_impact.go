package store

import (
	"cmp"
	"fmt"
	"slices"
)

type verificationSignal struct {
	root  string
	rules []string
	steps []AgentBehaviorStep
}

func (r *VerificationReport) reviewBehavior(b AgentBehaviorReport) []*verificationSignal {
	a := VerificationAgent{Role: "behavior", Label: "行为分析", Status: "clear", Checked: b.VerifiedSteps, Raised: b.FindingCount}
	a.Summary = fmt.Sprintf("近 24 小时已核对 %d/%d 个步骤，在 %d 棵任务树中发现 %d 条线索。", b.VerifiedSteps, b.ScannedSteps, b.RootCount, b.FindingCount)
	if b.VerifiedSteps == 0 || b.ScannedSteps > b.VerifiedSteps || b.Truncated {
		a.Status = "insufficient"
	}
	if b.FindingCount > 0 {
		a.Status = "attention"
	}
	byRoot := map[string]*verificationSignal{}
	var signals []*verificationSignal
	for _, f := range b.Findings {
		s := byRoot[f.RootTaskID]
		if s == nil {
			s = &verificationSignal{root: f.RootTaskID}
			byRoot[s.root] = s
			signals = append(signals, s)
		}
		s.rules = append(s.rules, f.Rule)
		s.steps = append(s.steps, f.Timeline...)
		item := VerificationRecommendation{Role: a.Role, TaskID: f.RootTaskID, Priority: "review"}
		if len(f.Timeline) > 0 {
			item.GatewayReceiptID = f.Timeline[len(f.Timeline)-1].ReceiptID
		}
		switch f.Rule {
		case "repeated_denials":
			item.Title = "任务在短时间内多次被拒绝"
			item.Detail = "同一任务树在 10 分钟内至少有 3 个步骤在执行前被拒绝。"
			item.Action = "核对授权变更、凭据有效期及客户端重试策略。"
		case "sensitive_then_tool":
			item.Title = "读取敏感资料后调用工具"
			item.Detail = "读取和工具步骤报告了敏感类别，且受同一资料版本约束。仅凭关联无法判定正文流向。"
			item.Action = "复核父子任务的资料授权、调用用途与接收方。"
		case "blocked_tool_output":
			item.Title = "工具执行后输出被拦截"
			item.Priority = "high"
			item.Detail = "工具已尝试执行，目标系统可能已经产生写入或发送动作。"
			item.Action = "先查目标系统的变更和结算状态，再决定是否补偿或重试。"
		default:
			continue
		}
		r.Recommendations = append(r.Recommendations, item)
	}
	r.Agents = append(r.Agents, a)
	return signals
}

// A behavior signal can only be joined to the current release through the
// task's catalog-qualified graph edge. An alias alone can survive ID reuse.
func (r *VerificationReport) traceImpact(g AIRiskGraph, signals []*verificationSignal, gaps map[string]bool) {
	a := VerificationAgent{Role: "impact", Label: "影响分析", Status: "clear", Checked: len(g.Edges)}
	if len(g.Nodes) == 0 || g.Truncated {
		a.Status = "insufficient"
	}
	nodes := map[string]AIRiskGraphNode{}
	for _, n := range g.Nodes {
		nodes[n.ID] = n
	}
	taskApps := map[string]string{}
	toolEdges := map[int64]AIRiskGraphEdge{}
	shared := map[string][]string{}
	for _, e := range g.Edges {
		switch e.Relation {
		case "application_task":
			if e.Basis == "task" && nodes[e.From].Status == "active" {
				taskApps[e.To] = e.From
			}
		case "task_tool":
			if e.Basis == "observed" && e.ReceiptID > 0 {
				toolEdges[e.ReceiptID] = e
			}
		case "application_tool":
			if e.Basis == "catalog" && nodes[e.To].HighImpact && nodes[e.To].Status == "active" && nodes[e.From].Status == "active" {
				shared[e.To] = append(shared[e.To], e.From)
			}
		}
	}
	for _, s := range signals {
		app := taskApps[s.root]
		if app != "" && gaps[app] {
			a.Raised++
			r.Recommendations = append(r.Recommendations, VerificationRecommendation{Role: a.Role, Priority: "review", TaskID: s.root, ApplicationRef: app, Title: "行为线索关联到回执不全的应用",
				Detail: "该任务的目录与当前发布版匹配，应用的独立运行回执仍有缺口。", Action: "沿任务查看网关步骤，再单独核对发布版应用的回执来源和缺失检查项。"})
		}
		if len(s.rules) > 1 {
			a.Raised++
			r.Recommendations = append(r.Recommendations, VerificationRecommendation{Role: a.Role, Priority: "high", TaskID: s.root, Title: "同一任务树命中多条行为规则",
				Detail: fmt.Sprintf("该任务树同时命中 %d 条规则，需合并检查父任务和委托步骤。", len(s.rules)),
				Action: "按准入和执行顺序复核任务范围、敏感资料引用以及工具的实际影响。"})
		}
		for _, step := range s.steps {
			edge, ok := toolEdges[step.ReceiptID]
			if !ok || edge.From != step.TaskID || step.Outcome == "denied" || !nodes[edge.To].HighImpact {
				continue
			}
			a.Raised++
			r.Recommendations = append(r.Recommendations, VerificationRecommendation{Role: a.Role, Priority: "high", TaskID: s.root, AssetRef: edge.To, GatewayReceiptID: step.ReceiptID, Title: "行为线索涉及高影响工具",
				Detail: "该工具步骤有匹配的执行回执，需核查目标系统是否发生实际变更。", Action: "核对审批与实际动作的绑定关系，确认受影响对象和补偿措施。"})
			break
		}
	}
	for _, n := range g.Nodes {
		if apps := shared[n.ID]; len(apps) > 1 {
			a.Raised++
			r.Recommendations = append(r.Recommendations, VerificationRecommendation{Role: a.Role, Priority: "review", AssetRef: n.ID, Title: "多个应用绑定同一高影响工具",
				Detail: fmt.Sprintf("图谱中有 %d 个启用应用关联该工具。绑定关系仅表示目录范围。", len(apps)), Action: "逐个核查主体权限、审批要求及目标范围，评估共享工具的影响。"})
		}
	}
	if c := g.Components; c != nil {
		if c.HighRisk+c.Mismatched > 0 {
			a.Raised++
			r.Recommendations = append(r.Recommendations, VerificationRecommendation{Role: a.Role, Priority: "high", Title: "制品或组件存在高优先级风险",
				Detail: fmt.Sprintf("签名清单中有 %d 个高危或严重风险组件、%d 份制品实测摘要不符。", c.HighRisk, c.Mismatched), Action: "在制品来源中核对签名清单与登记版本，并独立核查实际部署范围。"})
		}
		if c.Missing+c.Historical+c.Untrusted+c.Expired+c.Unassessed > 0 || c.Sampled < c.Targets {
			a.Raised++
			r.Recommendations = append(r.Recommendations, VerificationRecommendation{Role: a.Role, Priority: "review", Title: "组件评估证据不足", Detail: fmt.Sprintf("已声明 %d 个制品，核对了 %d 份当前清单，另需确认签名、时效和评估覆盖。", c.Targets, c.Sampled), Action: "核对已发布目录和证据有效期，使用独立签名的近期组件清单复查。"})
		}
	}
	for _, scope := range g.DataScopes {
		if scope.CategoryGap {
			a.Raised++
			r.Recommendations = append(r.Recommendations, VerificationRecommendation{Role: a.Role, Priority: "review", AssetRef: scope.Asset, ApplicationRef: scope.Application, Title: "资料声明与资产分类不一致", Detail: "已复核来源的分类未完全体现在该资料声明中。", Action: "核对人工分类和来源证据，复核资料目录版本及处理限制。"})
		}
	}
	if a.Raised > 0 {
		a.Status = "attention"
	}
	a.Summary = fmt.Sprintf("在 %d 个节点和 %d 条关系中识别出 %d 项需复核的关联。", len(g.Nodes), len(g.Edges), a.Raised)
	r.Agents = append(r.Agents, a)
}

// Review evidence sufficiency separately from severity. A severe finding
// stays actionable even if the sample is incomplete. Limit after ranking.
func (r *VerificationReport) reconcile() {
	// Cross-check the four role verdicts plus revision alignment, unresolved
	// retests and sampling limits. Count each concern only once.
	a := VerificationAgent{Role: "review", Label: "交叉复核", Checked: len(r.Agents) + 3, Status: "clear"}
	for _, stage := range r.Agents {
		if stage.Status != "clear" {
			a.Raised++
		}
	}
	versionMismatch := r.ConfigurationRevision != r.PublishedRevision && r.PublishedRevision > 0
	if versionMismatch {
		a.Raised++
		r.Recommendations = append(r.Recommendations, VerificationRecommendation{Priority: "review", Role: a.Role, Title: "验证草稿与发布版不同",
			Detail: fmt.Sprintf("基线检查对应草稿 v%d，运行覆盖对应发布版 v%d。", r.ConfigurationRevision, r.PublishedRevision),
			Action: "完成独立发布复核，在新版本收到有效回执后再次验证。"})
	}
	if r.VerifiedSteps == 0 || r.ScannedSteps != r.VerifiedSteps {
		r.Recommendations = append(r.Recommendations, VerificationRecommendation{Priority: "review", Role: a.Role, Title: "行为证据不足",
			Detail: fmt.Sprintf("近 24 小时已核对 %d/%d 个步骤，无法据此排除未观测行为。", r.VerifiedSteps, r.ScannedSteps),
			Action: "确认是否有受管任务流量，并检查步骤结算、回执保留期和任务链完整性。"})
	}
	if r.Open > 0 {
		a.Raised++
		if len(r.Recommendations) == 0 {
			r.Recommendations = append(r.Recommendations, VerificationRecommendation{Role: a.Role, Priority: "review", Title: "历史问题仍需复测", Detail: "原始问题尚未取得同一范围内的恢复证据。", Action: "在整改复测中查看首次发现的记录，核对当时的应用、探针范围和最新回执。"})
		}
	}
	// Prefer correlated impact and observed actions at the same severity,
	// then retain input order for policy probes and evidence gaps.
	rank := map[string]int{"impact": 0, "behavior": 1, "policy": 2, "evidence": 2, "review": 2}
	slices.SortStableFunc(r.Recommendations, func(x, y VerificationRecommendation) int {
		if c := cmp.Compare(x.Priority, y.Priority); c != 0 {
			return c
		}
		return cmp.Compare(rank[x.Role], rank[y.Role])
	})
	if len(r.Recommendations) > recommendationLimit {
		r.Truncated = true
		r.Recommendations = r.Recommendations[:recommendationLimit]
	}
	if r.Truncated {
		a.Raised++
	}
	switch {
	case len(r.Recommendations) > 0 && r.Recommendations[0].Priority == "high":
		r.Priority, r.Summary, a.Status = "high", "有高优先级问题，建议先核查关联证据并确认实际影响。", "attention"
	case slices.ContainsFunc(r.Agents, func(v VerificationAgent) bool { return v.Status == "attention" }) || r.Open > 0 || versionMismatch:
		r.Priority, r.Summary, a.Status = "review", "仍有待核实的风险或整改项，请按建议逐项复核。", "attention"
	case a.Raised > 0 || r.Truncated || r.ScannedSteps != r.VerifiedSteps || r.VerifiedSteps == 0:
		r.Priority, r.Summary, a.Status = "insufficient", "可用证据不足，当前无法给出完整判断。", "insufficient"
	default:
		r.Priority, r.Summary = "clear", "本次已验证范围内未发现待处理问题。"
	}
	a.Summary = fmt.Sprintf("%d 项复核中有 %d 项需要关注。整改复测仍有 %d 项待核实，本次恢复 %d 项。", a.Checked, a.Raised, r.Open, r.Recovered)
	if r.Truncated {
		a.Summary += "部分证据或建议因数量上限或留存期限未列出。"
	}
	r.Agents = append(r.Agents, a)
}
