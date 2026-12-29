package aidranalysis

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

type Step struct {
	Role     string   `json:"role"`
	Summary  string   `json:"summary"`
	Evidence []string `json:"evidence"`
}

type Investigation struct {
	Mode  string   `json:"mode"`
	Steps []Step   `json:"steps"`
	Gaps  []string `json:"gaps"`
	Focus string   `json:"focus"`
}

// InvestigateOffline is pure. Workers may run it while a snapshot is open.
func InvestigateOffline(f Finding, events []Event) Investigation {
	return investigate(f, events, byRule)
}

// Investigate offers a shortlist of evidence-based hypotheses to an optional
// local model. No answer changes the finding, severity, remedy, or retest.
func Investigate(ctx context.Context, f Finding, events []Event) Investigation {
	return investigate(f, events, func(b briefing) (string, []hypothesis) { return prioritize(ctx, b) })
}

func byRule(b briefing) (string, []hypothesis) {
	return "rules", b.options[:min(2, len(b.options))]
}

func investigate(f Finding, events []Event, rank func(briefing) (string, []hypothesis)) Investigation {
	verified, chain, related := verifyEvidence(f, events)
	if len(chain) == 0 {
		return Investigation{Mode: "rules", Focus: "重新获取证据",
			Steps: []Step{{Role: "证据核验", Summary: "原命中无法从当前事件重建，暂停后续研判。", Evidence: []string{}}},
			Gaps:  []string{"检查窗口、保留期和事件版本，重新选择当前线索。"}}
	}
	evidence, brief := describeEvidence(verified, chain)
	scope, gaps := assessScope(verified, related, &brief)
	mode, hypotheses := rank(brief)
	steps := []Step{evidence, scope}
	for _, h := range hypotheses {
		steps = append(steps, Step{Role: "假设复核", Summary: h.issue + "。" + h.review, Evidence: slices.Clone(scope.Evidence)})
		gaps = append(gaps, h.required)
	}
	steps = append(steps,
		Step{Role: "处置建议", Summary: verified.Recommendation, Evidence: slices.Clone(verified.Evidence)},
		Step{Role: "复测计划", Summary: verified.Retest, Evidence: slices.Clone(verified.Evidence)})
	return Investigation{Mode: mode, Focus: hypotheses[0].issue, Steps: steps, Gaps: gaps}
}

// Re-derive the rule and statements from the event subset. Do not trust
// caller-provided text, severity, or a newly arrived anonymous event.
func verifyEvidence(f Finding, events []Event) (Finding, []Event, []Event) {
	if len(f.Evidence) == 0 || len(f.Evidence) > 8 || len(f.Key) != 64 {
		return Finding{}, nil, nil
	}
	refs := map[string]bool{}
	for _, id := range f.Evidence {
		refs[id] = true
	}
	var subset []Event
	for _, e := range events {
		if refs[e.ID] {
			subset = append(subset, e)
		}
	}
	for _, v := range Analyze(subset) {
		if v.Key != f.Key || v.Rule != f.Rule || v.EntityRef != f.EntityRef || !slices.Equal(v.Evidence, f.Evidence) {
			continue
		}
		chain := normalize(subset)
		var candidates []Event
		start, stop := v.At.Add(-15*time.Minute), v.At.Add(15*time.Minute)
		for _, e := range events {
			if !refs[e.ID] && e.scope() == chain[0].scope() && !e.ObservedAt.Before(start) && !e.ObservedAt.After(stop) {
				candidates = append(candidates, e)
			}
		}
		return v, chain, normalize(candidates)
	}
	return Finding{}, nil, nil
}

// A briefing contains closed vocabulary and counts only. Neither the original
// record nor its pseudonymous identifiers are eligible for model input.
type briefing struct {
	Rule        string         `json:"rule"`
	Severity    string         `json:"severity"`
	Signals     []string       `json:"signals"`
	SpanSeconds int64          `json:"spanSeconds"`
	Related     map[string]int `json:"related"`
	options     []hypothesis
}

var kindNames = map[string]string{
	"sensitive_read": "敏感读取", "model": "模型调用", "tool": "工具调用", "tool_blocked": "工具拒绝",
	"denied": "请求拒绝", "injection": "注入信号", "credential_rebind": "凭据重绑", "tool_unknown": "结果未知",
	"allowed": "准入", "sensitive_egress": "敏感外发信号", "output_blocked": "输出拦截", "ai_usage": "AI 使用",
	"process_start": "发现进程", "process_stop": "进程消失", "policy_block": "策略阻断",
	"endpoint_alert": "端点告警", "correlated_alert": "关联告警", "identity_risk": "身份风险",
}

func describeEvidence(f Finding, chain []Event) (Step, briefing) {
	brief := briefing{Rule: f.Rule, Severity: f.Severity, Related: map[string]int{}, SpanSeconds: int64(f.At.Sub(chain[0].ObservedAt).Seconds())}
	var labels []string
	for _, e := range chain {
		brief.Signals = append(brief.Signals, e.Source+"/"+e.Kind)
		label := kindNames[e.Kind]
		if e.Source != "gateway" {
			label = strings.ToUpper(e.Source) + " " + label
		}
		if len(labels) == 0 || labels[len(labels)-1] != label {
			labels = append(labels, label)
		}
	}
	if chain[0].Source == "control" {
		return Step{Role: "证据核验", Summary: "已核对本地检查版本、对象和证据摘要。" + f.Title + "。", Evidence: slices.Clone(f.Evidence)}, brief
	}
	summary := fmt.Sprintf("已核对 %d 条事件，观测时间相隔 %d 秒。涉及%s。", len(chain), brief.SpanSeconds, strings.Join(labels, "、"))
	return Step{Role: "证据核验", Summary: summary, Evidence: slices.Clone(f.Evidence)}, brief
}

func assessScope(f Finding, related []Event, b *briefing) (Step, []string) {
	ids := slices.Clone(f.Evidence)
	if strings.HasPrefix(b.Signals[0], "control/") {
		b.options = controlReview(f.Rule)
		return Step{Role: "范围分析", Summary: f.Impact, Evidence: ids}, []string{"本次核验只读取工作区现有记录，实际业务执行效果需要独立回执。"}
	}
	before, after := 0, 0
	kinds := map[string]bool{}
	gateway := strings.HasPrefix(b.Signals[0], "gateway/")
	for _, signal := range b.Signals {
		_, kind, _ := strings.Cut(signal, "/")
		kinds[kind] = true
	}
	// The cardinality of source/kind pairs is bounded by Event.valid.
	// Keep the most recent sample of each pair so that every hypothesis
	// prompted by context has a concrete event in the stored snapshot.
	latest := map[string]string{}
	for _, e := range related {
		if e.ObservedAt.Before(f.At) {
			before++
		} else if e.ObservedAt.After(f.At) {
			after++
		}
		signal := e.Source + "/" + e.Kind
		b.Related[signal]++
		latest[signal] = e.ID
		kinds[e.Kind] = true
	}
	for _, e := range related {
		if latest[e.Source+"/"+e.Kind] == e.ID {
			ids = append(ids, e.ID)
		}
	}
	summary := f.Impact + fmt.Sprintf(" 当前样本中，末次命中前后各十五分钟内，同一对象另有 %d 条较早事件、%d 条较晚事件和 %d 条同时事件。", before, after, len(related)-before-after)
	var gaps []string
	if len(latest) < len(related) {
		gaps = append(gaps, "关联事件按来源和类型各保留最近一条示例，完整次数以分析时窗口为准。")
	}
	if gateway {
		if kinds["tool_unknown"] || kinds["output_blocked"] || kinds["tool"] {
			b.options = append(b.options, hypothesis{"核实目标系统是否已经执行", "比对派发记录与接收方业务状态，核对执行次数及结果。", "待补目标系统的独立执行回执。"})
			gaps = append(gaps, "仅凭网关记录无法排除已经产生的外部影响。")
		}
		if kinds["injection"] {
			b.options = append(b.options, hypothesis{"核实上下文是否改变了任务目标", "比较原始业务意图和后续工具授权，检查是否出现额外操作。", "待补任务发起人与审批人的目的确认。"})
		}
		if kinds["sensitive_read"] || kinds["sensitive_egress"] {
			b.options = append(b.options, hypothesis{"核对资料是否超出允许接收范围", "将来源权限与批准的接收范围逐项对照，核实调用时权限是否仍然有效。", "待补资料授权版本与接收端记录。"})
			gaps = append(gaps, "事件不包含原文，无法据此判断实际传递的数据。")
		}
		if kinds["credential_rebind"] {
			b.options = append(b.options, hypothesis{"核实凭据变更是否引入额外权限", "对照变更单和实际租约，检查权限、有效期与委托范围。", "待补变更审批和新旧租约的范围对比。"})
		}
		b.options = append(b.options, hypothesis{"核对任务授权与审批范围", "按发起人、动作和目标核对生效时的审批，区分拒绝和实际执行。", "待补动作发生时有效的授权依据。"},
			hypothesis{"排查策略更新造成的差异", "比较变更前后的规则命中，核实节点所用策略版本。", "待补最近一次策略下发及确认记录。"})
		gaps = append(gaps, "时间接近不能证明事件之间存在因果关系。")
	} else {
		if kinds["identity_risk"] {
			b.options = append(b.options, hypothesis{"核实登录会话与设备归属", "比对身份系统登录会话和终端登记，确认同一时段的实际使用者。", "待补会话归属与设备登记记录。"})
		}
		if kinds["policy_block"] {
			b.options = append(b.options, hypothesis{"排查页面提交是否确实被阻止", "核对扩展启用范围和接收端提交记录，区分本地拦截与服务端接收。", "待补受管页面的提交结果。"})
		}
		b.options = append(b.options, hypothesis{"排查告警是否重复转发", "回到原系统核验告警编号及转发来源，标记同一事件的副本。", "待补来源系统的告警关联记录。"},
			hypothesis{"核对设备映射与采集时钟", "核对采集器设备映射范围和时钟偏差，确认关联窗口是否可信。", "待补终端登记与时钟校准记录。"})
		gaps = append(gaps, "设备事件无法直接归属到网关凭据，也不能证明具体用户执行了动作。")
	}
	if after == 0 {
		gaps = append(gaps, "当前样本没有后续事件，尚无法确认风险是否消除。")
	}
	return Step{Role: "范围分析", Summary: summary, Evidence: ids}, gaps
}

type hypothesis struct {
	issue, review, required string
}
