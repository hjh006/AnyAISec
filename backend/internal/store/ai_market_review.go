package store

import (
	"github.com/hjh006/scarlet-plume/backend/pkg/governanceops"
	"time"
)

// This queue groups human review work. Membership conveys no decision about
// applicability or whether the relevant customer has met a requirement.
type AIMarketTask struct {
	Role     string   `json:"role"`
	Topic    string   `json:"topic"`
	Markets  []string `json:"markets"`
	Guidance string   `json:"guidance"`
}

var marketReviewTasks = []struct{ role, topic, guidance string }{
	{"owner", "resolve_processing_jurisdiction", "先核定所在地点、实际运营人、服务对象、数据处理机构和管辖联系。两位代码不能决定适用制度，未确认前暂缓当地上线判断。"},
	{"owner", "verify_sector_scope", "所列材料涉及特定机构、项目、行业、通信或制品。先判断是否覆盖本次用途，再补齐该服务真正适用的通用规则与主管机构要求。"},
	{"owner", "role_sector_and_effective_dates", "确认提供、部署、分销或委托角色，列出行业、服务对象、适用时间与监管机关。"},
	{"owner", "verify_service_locations_and_subprocessors", "核实主备模型、工具、分包商、日志和备份的实际处理地点。"},
	{"owner", "health_data_cloud_scope", "先确认是否处理受保护的电子健康信息，以及医疗和云服务各方的角色。适用时核实业务伙伴协议、允许的用途和安全措施，另查当地制度。"},
	{"owner", "significant_decision_disclosure", "识别使用个人信息、对个人权益有重大影响的程序化决定。逐项核对隐私政策披露的信息类型、自动决定及程序直接且实质参与的决定。"},
	{"owner", "financial_sector_recordkeeping", "先判断是否受当地金融监管，再核对业务记录保存、可追溯性与复核权限。"},
	{"owner", "employment_decision_evidence", "如涉及员工决定，核查决策依据、自动处理结果的使用方式和人工复核记录。"},
	{"operator", "protect_private_communications", "如需处理私人通信，按已确认的授权范围核实访问、字段最小化、留存与删除。检查网关日志和备份中是否保留了原文。"},
	{"operator", "protect_outsourced_data", "涉及行业外包或政府云时，核对获准服务商、加密、最小访问权限、审计权和分包商的限制。"},
	{"operator", "insurance_tool_usage", "面向适用保险机构，核对获批 AI 工具、内部数据保护政策与网络安全措施。"},
	{"operator", "incident_reporting_and_retention", "验证事件发现、隔离、通知和证据保留流程。用合成事件演练并记录恢复结果。"},
	{"operator", "content_provenance", "对于生成、导出和传播场景，逐项验证各模态标识和来源信息的保留情况。"},
	{"operator", "post_market_monitoring", "如属于高风险系统提供者，核查投放后监测计划、异常记录和持续风险处置。"},
	{"reviewer", "refresh_sources", "公开资料已到复核日。核验最新文本和过渡安排后再决定是否调整策略。"},
	{"reviewer", "local_sources_required", "补充当地主管机构的 AI、数据保护和网络安全原文。资料缺口不代表没有义务。"},
	{"reviewer", "confirm_binding_local_rules", "已收录参考资料。另行核实具有约束力的当地法律、行业规则和执行文件。"},
	{"reviewer", "verify_local_privacy_text", "向当地主管机关核实个人数据规则、适用范围及最新修订。"},
	{"reviewer", "verify_local_cybercrime_text", "确认当地网络犯罪相关法律文本，另查网络安全防护和报告要求。"},
	{"reviewer", "automated_profiling_safeguards", "按当地条文核对画像和自动化决定的限制、例外和影响评估条件。抽查真实人工干预、告知与申诉渠道。"},
	{"reviewer", "local_storage_and_transfers", "核对境内数据库要求及其适用数据，逐个检查接收地的保护条件和传输例外。留意备份与远程访问路径。"},
	{"reviewer", "classified_data_transfers", "按当地个人数据分类核对跨境处理条件，复核敏感可识别数据规模和通知要求。生成内容、转发日志和备份纳入同一检查。"},
	{"reviewer", "lawful_use_and_impact", "核实处理依据、禁止用途、风险分级和影响评估要求。"},
	{"reviewer", "notice_and_human_review", "检查告知、个人权利、重大自动化决定的异议与人工复核渠道。"},
	{"reviewer", "assess_international_transfers", "根据实际数据路径核对是否跨境、适用机制、例外和合同保障。"},
	{"reviewer", "model_data_protection", "核实模型匿名性、训练及部署所用处理依据和不当处理的后续影响。"},
	{"reviewer", "territorial_applicability", "核查法国数据保护规则在该地区的适用方式及例外，分别确认 AI 专项规定，不能按成员国身份直接推断。"},
	{"reviewer", "review_country_readiness", "查阅联合国教科文组织的当地准备度评估，结合主管机关的新文件复核治理差距。评估结论仅作参考。"},
	{"reviewer", "track_pending_policy", "跟踪草案、征询和后续公布情况，确认生效后再更新强制要求。"},
}

func groupMarketTasks(reviews []AIMarketReview) []AIMarketTask {
	byTopic := make(map[string][]string)
	for _, r := range reviews {
		for _, topic := range r.ReviewTopics {
			byTopic[topic] = append(byTopic[topic], r.Code)
		}
	}
	out := []AIMarketTask{}
	for _, task := range marketReviewTasks {
		if markets := byTopic[task.topic]; len(markets) > 0 {
			out = append(out, AIMarketTask{task.role, task.topic, markets, task.guidance})
		}
	}
	return out
}

func validServiceMarkets(codes []string) bool {
	if len(codes) > 249 {
		return false
	}
	for i, code := range codes {
		if !governanceops.KnownMarket(code) || i > 0 && codes[i-1] >= code {
			return false
		}
	}
	return true
}

// A scheduled check preserves bounded counts, never the list of URLs,
// regulatory text or the customer's routes. Detailed review stays on demand.
type AIMarketSummary struct {
	Selected               int    `json:"selected"`
	MissingLocalSources    int    `json:"missingLocalSources"`
	Developments           int    `json:"developments"`
	UnresolvedModelRegions int    `json:"unresolvedModelRegions"`
	ReviewTaskGroups       int    `json:"reviewTaskGroups"`
	CatalogVersion         string `json:"catalogVersion"`
	ReviewDue              string `json:"reviewDue"`
	RefreshRequired        bool   `json:"refreshRequired"`
	ManualReviewRequired   bool   `json:"manualReviewRequired"`
}

func (out AIMarketReadiness) marketSummary() *AIMarketSummary {
	r := &AIMarketSummary{Selected: len(out.Reviews), UnresolvedModelRegions: out.Selection.UnresolvedModelRegions, ReviewTaskGroups: len(out.ReviewTasks),
		CatalogVersion: out.Catalog.Version, ReviewDue: out.Catalog.ReviewDue, RefreshRequired: out.Catalog.RefreshRequired, ManualReviewRequired: true}
	for _, m := range out.Catalog.Markets {
		if len(m.Sources) == 0 {
			r.MissingLocalSources++
		}
		if len(m.Developments) > 0 {
			r.Developments++
		}
	}
	return r
}

func (r *AIMarketSummary) valid(at time.Time) bool {
	if r == nil {
		return true
	} // Older snapshots predate the service-market policy.
	_, vErr := time.Parse(time.DateOnly, r.CatalogVersion)
	_, dErr := time.Parse(time.DateOnly, r.ReviewDue)
	return vErr == nil && dErr == nil && r.CatalogVersion <= r.ReviewDue && r.RefreshRequired == (at.UTC().Format(time.DateOnly) >= r.ReviewDue) &&
		r.ManualReviewRequired && min(r.Selected, r.MissingLocalSources, r.Developments, r.ReviewTaskGroups, r.UnresolvedModelRegions) >= 0 &&
		r.Selected <= 249 && max(r.MissingLocalSources, r.Developments) <= r.Selected &&
		(r.Selected == 0) == (r.ReviewTaskGroups == 0) && r.ReviewTaskGroups <= len(marketReviewTasks)
}
