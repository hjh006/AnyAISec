package store

import (
	"slices"
	"time"
)

type DiscoveryHealth struct {
	State        string     `json:"state"`
	Action       string     `json:"action"`
	Attention    bool       `json:"attention"`
	Fresh        bool       `json:"fresh"`
	FreshUntil   *time.Time `json:"freshUntil,omitempty"`
	NextStart    *time.Time `json:"nextStart,omitempty"`
	WindowOpen   bool       `json:"windowOpen"`
	BatchPending bool       `json:"batchPending"`
}

func (s DiscoverySource) health(now time.Time) DiscoveryHealth {
	var h DiscoveryHealth
	state := func(code, action string, attention bool) DiscoveryHealth {
		h.State, h.Action, h.Attention = code, action, attention
		return h
	}
	if !s.Enabled {
		return state("paused", "已暂停。由负责人重新启用后才会继续采集。", false)
	}
	if !s.OwnerActive {
		return state("authorization_required", "来源创建人已无负责人权限。请由现任负责人核对范围，暂停旧来源并重新登记。", true)
	}
	if s.Schedule == nil {
		return state("invalid_schedule", "配置缺失，请检查调度参数。", true)
	}
	schedule := *s.Schedule
	calendar, e := schedule.normalize()
	if e != nil {
		return state("invalid_schedule", "请核对采集窗口的时区和时间。", true)
	}
	earliest := calendar.next(now)
	h.WindowOpen = !earliest.After(now)
	h.BatchPending = s.FileOffset > 0
	r := s.LatestRun
	if r != nil && r.Revision == s.Revision && r.Status == "success" && r.Mode == "collect" {
		until := r.ObservedAt.Add(time.Duration(max(s.IntervalMinutes*3, 60)) * time.Minute)
		h.FreshUntil = &until
		h.Fresh = until.After(now) && !s.RulesPending
	}
	if s.WorkerFailures > 0 {
		h.NextStart = s.WorkerRetryAt
		return state("recovery_pending", "平台正在重试超时任务的回收。持续失败时请检查平台数据库和任务状态。", true)
	}
	if s.Running {
		return state("running", "客户节点已领取任务，等待结果回执。", false)
	}
	due := s.NextRunAt
	if s.Queued || due.Before(now) {
		due = earliest
	}
	h.NextStart = &due
	if s.LastContactAt == nil && s.LastSuccessAt == nil && (r == nil || r.Revision != s.Revision) {
		return state("awaiting_agent", "请在客户环境启动 discovery-agent，先用 -check-config 核对配置。", true)
	}
	if (s.Queued || !s.NextRunAt.After(now.Add(-2*time.Minute))) && h.WindowOpen && (s.LastContactAt == nil || s.LastContactAt.Before(now.Add(-3*time.Minute))) {
		return state("agent_offline", "任务已到期，未见近期轮询。请检查客户节点进程、平台连接和令牌。", true)
	}
	if s.Queued {
		return state("queued", "任务已排队，客户节点会在允许时段内自动领取。", false)
	}
	if s.RulesPending {
		return state("rules_pending", "识别规则已更新，已安排重新采集。", false)
	}
	if r != nil && r.Revision == s.Revision && r.Mode == "test" && r.Status == "error" {
		return state("test_failed", "最近的连接测试未通过，请检查本地配置。正式采集成功后结果才会恢复有效。", true)
	}
	if s.ConsecutiveFailures > 0 && r != nil && r.Revision == s.Revision {
		switch r.ErrorCode {
		case "rules_unavailable":
			return state(r.ErrorCode, "请在客户节点补齐当前版本的本地识别规则。", true)
		case "upstream_stale":
			return state(r.ErrorCode, "上游目录抽取未成功或已过期。请检查抽取权限、令牌、状态文件及节点时钟，抽取恢复后会自动复采。", true)
		case "scope_denied":
			return state(r.ErrorCode, "请核对来源范围及客户侧只读授权，缩小到双方批准的范围。", true)
		case "configuration_required":
			return state(r.ErrorCode, "请使用 -check-config 检查客户侧连接或目录配置。", true)
		case "result_limit":
			return state(r.ErrorCode, "结果超过单次上报限制，请将来源拆分为多个不重叠的授权范围。", true)
		}
		if s.ConsecutiveFailures >= 4 {
			if schedule.Retry == "interval" {
				return state("repeated_failure", "多次采集失败，仍按自定义周期重试。请检查客户节点的只读权限与连接。", true)
			}
			return state("repeated_failure", "多次采集失败，已降低重试频率。请核对只读权限、可用性和采集范围。", true)
		}
		return state("retry_scheduled", "采集未完成，将按计划重试。", false)
	}
	if r != nil && r.Revision == s.Revision && slices.Contains(r.Coverage.Warnings, "file_walk_limit") {
		return state("scope_too_large", "目录遍历达到上限，请将授权目录拆为更小的独立来源。", true)
	}
	if r != nil && r.Revision == s.Revision && r.Changes != nil && r.Changes.CoverageLimited {
		return state("coverage_limited", "本轮部分文件读取或识别不完整。请在客户侧检查文件大小、只读权限和文本提取组件，下一轮会自动复查。", true)
	}
	if !h.WindowOpen {
		return state("waiting_window", "将于下个允许时段自动领取任务。", false)
	}
	if h.BatchPending {
		return state("next_batch", "已登记下一批文件的进度，后续按计划继续采集。", false)
	}
	if !h.Fresh && s.LastSuccessAt != nil {
		return state("stale", "最近有效结果已过期。请检查节点在线状态和采集时段。", true)
	}
	return state("scheduled", "客户节点按计划采集并提交结果。", false)
}
