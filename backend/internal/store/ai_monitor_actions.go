package store

import (
	"slices"
	"time"
)

const defaultRenewalDays = 30

// The buckets are disjoint. Missing or unverifiable evidence cannot create
// a future reminder that hides a current gap.
type AIRenewal struct {
	Kind           string     `json:"kind"`
	Missing        int        `json:"missingOrInvalid"`
	Expired        int        `json:"expired"`
	DueSoon        int        `json:"dueSoon"`
	Current        int        `json:"current"`
	EarliestExpiry *time.Time `json:"earliestExpiry,omitempty"`
	NextChange     *time.Time `json:"nextChange,omitempty"`
}

func (r *AIRenewal) add(expiry *time.Time, now time.Time, days int) {
	switch {
	case expiry == nil || expiry.IsZero():
		r.Missing++
	case !expiry.After(now):
		r.Expired++
	default:
		at := expiry.UTC()
		if r.EarliestExpiry == nil || at.Before(*r.EarliestExpiry) {
			r.EarliestExpiry = &at
		}
		notification := at.AddDate(0, 0, -days)
		if notification.After(now) {
			r.Current++
		} else {
			r.DueSoon++
			notification = at
		}
		if r.NextChange == nil || notification.Before(*r.NextChange) {
			r.NextChange = &notification
		}
	}
}

// Action text is fixed by control code. Operators and reviewers see no model,
// principal, application, customer text, connection or document identifiers.
type AIMonitorAction struct {
	Code     string `json:"code"`
	Priority string `json:"priority"`
	Role     string `json:"role"`
	Affected int64  `json:"affected"`
	Guidance string `json:"guidance"`
}

type monitorAdvice struct{ priority, role, message string }

var monitorNextSteps = map[string]monitorAdvice{
	"published_catalog":            {"urgent", "owner", "核对应用、模型和资源，提交候选配置并完成回归测试。"},
	"publication_review":           {"urgent", "reviewer", "由独立复核人核对当前版本和回归结果，确认发布范围。"},
	"enabled_application":          {"review", "owner", "为授权场景启用应用，绑定允许使用的身份及资源。"},
	"gateway_catalog_binding":      {"urgent", "owner", "通过 setup 核对已发布目录和阻塞原因。首次接入可预览 gateway，已有配置请按原范围核对重绑。"},
	"recent_healthy_node":          {"urgent", "operator", "检查客户侧网关进程、令牌、时间同步和心跳，等待健康回执。"},
	"intake_capacity":              {"review", "owner", "通过 intake 获取缺项。客户侧用 -registration -token-dir 批量生成登记摘要，核对后应用。无需轮换已有来源。"},
	"recent_execution_receipt":     {"review", "operator", "用 -check-ready 核对客户回执来源。通过 -follow 投递已获准的真实执行结果，确认近 7 天的应用覆盖。"},
	"gateway_application_identity": {"urgent", "owner", "用 setup 查看应用与身份的双向授权。首次接入只需从多候选中选择实际使用的身份。"},
	"strict_destination_policy":    {"urgent", "owner", "核对全部目的地条款。有效凭证齐备后，prepare 默认启用零留存、禁训练策略并运行回归预览。"},
	"zero_retention_no_training":   {"urgent", "owner", "核验模型、备用通道和工具的零留存与禁训练凭证。到期或不符时暂停该目的地。"},
	"model_region_allowlist":       {"urgent", "owner", "核实模型实际处理地和转移依据，仅把已获准的地区加入允许范围。"},
	"signed_model_scan":            {"urgent", "operator", "核对模型版本、摘要和批准的扫描配置。将签名结果交给负责人通过 prepare 批量验证，保留原始报告在客户侧。"},
	"tool_application_task_scope":  {"urgent", "owner", "限制工具调用到明确任务，核对可用操作、目标、时限和审批。"},
	"enabled_principal":            {"review", "owner", "为获准应用配置最小权限身份和有限的授权期限。"},
	"current_principal_lease":      {"urgent", "owner", "核对主体授权范围，撤销无主身份。相同到期时间可用 prepare 按主体序号批量登记。"},
	"pinned_document_with_lease":   {"urgent", "owner", "核实文档摘要和使用期限。已有摘要只需通过 prepare 按文档序号补充有效授权期限。"},
	"enabled_resource":             {"review", "owner", "选择已核验的模型、工具或知识文档并限制应用访问范围。"},
	"renew_model_scan":             {"renew", "operator", "提前安排模型复扫，确认新签名、版本与已启用的模型一致。"},
	"renew_model_handling":         {"renew", "owner", "在模型处理约定到期前核验留存、训练、地区与供应商责任。"},
	"renew_tool_handling":          {"renew", "owner", "在工具处理约定到期前核验其用途、接收范围与留存。"},
	"renew_principal":              {"renew", "owner", "提前复核即将到期的身份，不再使用的身份无需续期。"},
	"renew_document":               {"renew", "owner", "请数据负责人核对即将到期的文档访问权限和版本。"},
}

func monitorActions(controls []AIControlCoverage, renewals []AIRenewal) []AIMonitorAction {
	actions := []AIMonitorAction{}
	appendAction := func(code string, n int64) {
		a, ok := monitorNextSteps[code]
		if !ok || n < 1 {
			return
		}
		actions = append(actions, AIMonitorAction{code, a.priority, a.role, n, a.message})
	}
	for _, c := range controls {
		if c.Status == "gap" {
			appendAction(c.Code, c.Required-c.Observed)
		}
	}
	for _, r := range renewals {
		appendAction("renew_"+r.Kind, int64(r.DueSoon))
	}
	order := map[string]int{"urgent": 0, "renew": 1, "review": 2}
	slices.SortStableFunc(actions, func(a, b AIMonitorAction) int { return order[a.Priority] - order[b.Priority] })
	return actions
}
