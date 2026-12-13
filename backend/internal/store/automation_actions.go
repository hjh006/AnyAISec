package store

import (
	"errors"
	"time"
)

// Reasons are bounded by the query, not supplied by the producer. Roles are
// suggested responders, not an authorization decision or a transfer of rights.
type AutomationAction struct {
	Kind          string     `json:"kind"`
	Reason        string     `json:"reason"`
	Count         int        `json:"count"`
	TargetIDs     []int64    `json:"targetIds,omitempty"`
	NextAttemptAt *time.Time `json:"nextAttemptAt,omitempty"`
	AutomationAdvice
}

type AutomationAdvice struct {
	State    string `json:"state"`
	Role     string `json:"role"`
	Guidance string `json:"guidance"`
}

var automationAdvice = map[string]AutomationAdvice{
	"authorization_required":   {"authorization", "owner", "核对来源的发起人、角色、版本与授权范围。由负责人恢复有效绑定后再采集。"},
	"worker_retry":             {"failed", "system", "平台已安排重试。后续成功将自动消除此项，无需重复提交。"},
	"worker_failed":            {"failed", "operator", "检查后台任务与数据库状态。保留原计划，避免手工创建重复任务。"},
	"worker_overdue":           {"failed", "operator", "计划已逾期，请检查任务处理进程和数据库连接。"},
	"collection_retry":         {"failed", "system", "已安排重新采集。客户节点须保持运行，领取仍遵守授权时段。"},
	"collection_failed":        {"failed", "operator", "采集持续失败，请检查客户节点、只读授权和连接。按原计划继续尝试。"},
	"agent_offline":            {"stale", "operator", "任务已到期且缺少近期轮询。检查客户节点进程，并执行 -check-ready 核对绑定。"},
	"test_failed":              {"failed", "operator", "连接测试失败。检查本地配置，再以一次正式采集验证恢复。"},
	"rules_unavailable":        {"failed", "operator", "在客户节点补齐当前发布版本的识别规则，再执行 -check-ready。"},
	"upstream_stale":           {"failed", "operator", "检查上游目录的抽取时间、令牌、权限和时钟。数据更新后会自动复采。"},
	"result_limit":             {"failed", "owner", "在原授权范围内拆成不重叠的较小来源，避免遗漏。"},
	"configuration_required":   {"failed", "operator", "在客户节点使用 -check-config 检查本地配置。"},
	"scope_denied":             {"failed", "owner", "将采集范围收窄到双方已授权的部分，再核对本地只读权限。"},
	"discovery_expired":        {"stale", "operator", "核对时区、允许的时间段和最近一次完整采集。"},
	"coverage_limited":         {"limited", "operator", "检查批次覆盖、文件类型、大小、权限及提取组件。下一轮自动复查。"},
	"inventory_failed":         {"failed", "operator", "核对客户节点的只读接口、授权与快照格式。使用 -check-ready 复核任务。"},
	"inventory_expired":        {"stale", "operator", "核对清单节点与上游实际更新时间。不要使用重复的旧快照作为新观测。"},
	"cmdb_conflict":            {"limited", "owner", "核对 CMDB 与人工确认值的冲突。平台会保留人工确认的属性。"},
	"application_failed":       {"failed", "operator", "检查只读快照接口、资产编号和权限。客户节点恢复后自动采集。"},
	"application_expired":      {"stale", "operator", "核对应用采集周期、最新快照和来源有效期。"},
	"runtime_idle":             {"stale", "operator", "一天内没有运行时观测。先确认有无授权流量，再核对客户侧转换器和上报状态。"},
	"delivery_blocked":         {"failed", "operator", "采集进程报告投递失败，检查本地队列、平台授权及结果格式。不能用心跳替代投递。"},
	"listener_offline":         {"stale", "operator", "监听进程已超过 3 分钟未确认在线。检查客户侧进程与平台连接，恢复后自动复查。"},
	"operations_idle":          {"stale", "operator", "一天内没有事件或执行记录。用 -check-ready 核对来源授权。已有规范化事件结果可用 -follow 持续投递。"},
	"artifact_failed":          {"failed", "operator", "检查本地文件可读性、登记版本和报告接口。上次扫描结论仍保留。"},
	"artifact_expired":         {"stale", "operator", "检查制品采集进程和真实扫描时间。报告过期时需要重新扫描。"},
	"artifact_findings":        {"limited", "reviewer", "核查制品检查结果与安全事件，按 G03 流程验证整改和复测。"},
	"inventory_agents_expired": {"stale", "operator", "核实已授权命名空间及完整清单，检查客户节点盘点任务。"},
	"gateway_expired":          {"stale", "operator", "核实网关运行情况、平台连接和最近 90 秒的健康心跳。"},
	"gateway_failed":           {"failed", "operator", "检查节点时钟、运行状态及发布版本同步情况。"},
	"receipts_expired":         {"stale", "operator", "检查近七天是否有真实执行。用 -check-ready 核对当前目录与容量，再用 -follow 持续投递客户侧结果。"},
	"reassessment_draft":       {"limited", "owner", "系统已生成独立草稿。通过 completion 核对适用性和可用证据，按题号补充缺项后提交独立复核。历史报告保持冻结。"},
	"reassessment_review":      {"limited", "reviewer", "复评已提交，等待非编制人员独立核对。批准后系统会关闭原复评待办。"},
	"reassessment_required":    {"stale", "owner", "关联事实已经变化。核实变化并重新评估，定时刷新不会替代人工复核。"},
	"assessment_expired":       {"stale", "owner", "复核过期的关联事实和证据，确认评估是否需要更新。"},
}

func (s *AutomationStatus) addSignals(a AutomationAction, observed *time.Time) error {
	for i := range s.Channels {
		c := &s.Channels[i]
		if c.Kind != a.Kind {
			continue
		}
		c.Total += a.Count
		if observed != nil && (c.LastObservedAt == nil || observed.After(*c.LastObservedAt)) {
			c.LastObservedAt = observed
		}
		switch a.Reason {
		case "listening":
			c.Listening += a.Count
			c.ListeningTargetIDs = a.TargetIDs
			return nil
		case "healthy":
			c.Healthy += a.Count
			return nil
		case "pending":
			c.Pending += a.Count
			return nil
		case "paused":
			c.Paused += a.Count
			return nil
		}
		a.AutomationAdvice = automationAdvice[a.Reason]
		switch a.State {
		case "limited":
			c.Limited += a.Count
		case "authorization":
			c.AuthorizationRequired += a.Count
		case "failed":
			c.Failed += a.Count
		case "stale":
			c.Stale += a.Count
		default:
			return errors.New("unknown automation signal")
		}
		if a.Role == "system" {
			s.AutomaticRecovery += a.Count
		} else {
			s.ManualAttention += a.Count
			// A scheduled check is not a promise to repair a configuration
			// or override a human review.
			a.NextAttemptAt = nil
		}
		c.Attention += a.Count
		s.Attention += a.Count
		s.Actions = append(s.Actions, a)
		return nil
	}
	return errors.New("unknown automation channel")
}
