package governanceops

import (
	"slices"
	"strings"
	"time"
)

// MarketSource is an applicability question for human review. A law, a
// sectoral directive and a non-binding guideline must not be interchangeable.
type MarketSource struct {
	Kind      string `json:"kind"`
	Title     string `json:"title"`
	Review    string `json:"review"`
	SourceURL string `json:"sourceUrl"`
}

type Market struct {
	Developments              []MarketSource `json:"developments,omitempty"`
	Name                      string         `json:"name"`
	M49                       string         `json:"m49,omitempty"`
	ReadinessReportURL        string         `json:"readinessReportUrl,omitempty"`
	PrivacyAuthorityDirectory string         `json:"privacyAuthorityDirectory,omitempty"`
	PolicyNavigatorURL        string         `json:"policyNavigatorUrl,omitempty"`
	DocumentIndexCovered      bool           `json:"documentIndexCovered"`
	PrivacyDocuments          int            `json:"privacyDocuments"`
	CybercrimeDocuments       int            `json:"cybercrimeDocuments"`
	SourceLevel               string         `json:"sourceLevel"`
	RegionalGuidance          []MarketSource `json:"regionalGuidance,omitempty"`
	Code                      string         `json:"code"`
	PrivacyTracker            string         `json:"privacyTracker"`
	CybercrimeTracker         string         `json:"cybercrimeTracker"`
	Sources                   []MarketSource `json:"sources"`
}

type MarketCatalog struct {
	DocumentIndexSHA256 string         `json:"documentIndexSha256"`
	DocumentIndexURL    string         `json:"documentIndexUrl"`
	PolicyNavigatorURL  string         `json:"policyNavigatorUrl"`
	NamesURL            string         `json:"namesUrl"`
	GlobalGuidance      []MarketSource `json:"globalGuidance"`
	Version             string         `json:"version"`
	ReviewDue           string         `json:"reviewDue"`
	RefreshRequired     bool           `json:"refreshRequired"`
	TrackerURL          string         `json:"trackerUrl"`
	TrackerSHA256       string         `json:"trackerSha256"`
	Markets             []Market       `json:"markets"`
}

const marketVersion = "2026-12-12"
const reviewDue = "2027-03-12"
const euMembers = "AT BE BG HR CY CZ DK EE FI FR DE GR HU IE IT LV LT LU MT NL PL PT RO SK SI ES SE"

// The UNCTAD tracker snapshot and links index have different coverage.
// Counts are research leads. They say nothing about applicability or force.
// Names use the UNSD M49 directory, plus the existing TW product selection.
type marketReference struct {
	name, number, profile, privacy, cybercrime string
	indexed                                    bool
	privacyRefs, cybercrimeRefs                int
}

var euAI = MarketSource{"law", "欧盟《人工智能法》", "先核对适用地域、主体角色、禁止用途和分阶段适用时间。高风险系统核对风险管理、日志、人工监督和稳健性。特定生成与交互场景另核第50条透明度。", "https://eur-lex.europa.eu/eli/reg/2024/1689"}
var mainMarkets = map[string][]MarketSource{
	"CN": {
		{"law", "生成式人工智能服务管理暂行办法", "面向境内公众提供生成服务时核对适用范围、输入与使用记录保护、训练数据和投诉处置。", "https://www.cac.gov.cn/2023-07/13/c_1690898327029107.htm"},
		{"law", "人工智能生成合成内容标识办法", "按服务和传播角色核对显式、隐式标识与导出保留，逐模态验收。", "https://www.cac.gov.cn/2025-03/14/c_1743654684782215.htm"},
		{"law", "促进和规范数据跨境流动规定", "涉及数据出境时核实主体、数据类型、人数、例外及适用路径，不能用请求数替代人数。", "https://www.cac.gov.cn/2024-03/22/c_1712776611775634.htm"},
	},
	"US": {
		{"law", "加州 SB 53", "核对是否属于受规管的前沿模型开发者及规模门槛，再检查前沿模型风险透明度和重大安全事件报告。", "https://www.gov.ca.gov/2025/09/29/governor-newsom-signs-sb-53-advancing-californias-world-leading-artificial-intelligence-industry/"},
		{"guidance", "NIST 生成式 AI 风险管理框架配置文件", "自愿参考。围绕开发、部署、评测和事件处理留存证据，联邦、州和行业要求另核。", "https://www.nist.gov/publications/artificial-intelligence-risk-management-framework-generative-artificial-intelligence"},
		{"guidance", "FTC 隐私和保密承诺提示", "核对模型提供者对客户数据用途、训练、留存和共享的承诺与实际行为。", "https://www.ftc.gov/policy/advocacy-research/tech-at-ftc/2024/01/ai-companies-uphold-your-privacy-confidentiality-commitments"},
	},
	"GB": {{"guidance", "AI 网络安全实践守则", "开发、部署和维护方按生命周期核对安全设计、供应链、监控和事件响应。", "https://www.gov.uk/government/publications/ai-cyber-security-code-of-practice/code-of-practice-for-the-cyber-security-of-ai"}},
	"KR": {{"law", "人工智能基本法第31条", "提供高影响或生成式 AI 产品、服务时核查事前告知和相应生成内容标识。", "https://www.law.go.kr/lsLinkCommonInfo.do?lsJoLnkSeq=1031810721"}},
	"JP": {{"guidance", "企业 AI 指南", "区分开发、提供和使用方，按各自职责核对安全、隐私、透明和治理流程。", "https://www.meti.go.jp/shingikai/mono_info_service/ai_shakai_jisso/pdf/20260331_15.pdf"}},
	"SG": {{"guidance", "智能体 AI 治理示范框架", "部署智能体时明确自动化边界、授权、人工干预与测试要求。", "https://www.imda.gov.sg/-/media/imda/files/about/emerging-tech-and-research/artificial-intelligence/mgf-for-agentic-ai.pdf"}},
	"AU": {{"guidance", "AI 采用指南", "采用 AI 的组织核对责任、影响评估、测试及持续监测。", "https://www.industry.gov.au/sites/default/files/2025-10/guidance-for-ai-adoption-implementation-practices.pdf"}},
	"NZ": {{"guidance", "隐私专员 AI 与信息隐私原则", "处理个人信息的机构评估收集目的、准确性、安全性和隐私影响。", "https://www.privacy.org.nz/resources-and-learning/a-z-topics/ai/"}},
	"CA": {{"directive", "自动化决策指令适用范围", "适用的联邦机构在行政决策中使用自动化系统时，核对影响评估、告知及救济。另核省级和私营部门要求。", "https://www.canada.ca/en/government/system/digital-government/digital-government-innovations/responsible-use-ai/automated-decision-making/guide-scope-directive-automated-decision-making.html"}},
	"IN": {{"law", "数字个人数据保护法分阶段实施通知", "对数字个人数据处理先核定具体条款生效时间及处理角色，不按一个日期切换全部义务。", "https://www.meity.gov.in/static/uploads/2025/11/c56ceae6c383460ca69577428d36828b.pdf"}},
	"BR": {{"law", "ANPD 第19/2024号决议", "国际传输个人数据前核实适用机制与合同条款，包括模型服务和再委托。", "https://www.gov.br/anpd/pt-br/acesso-a-informacao/institucional/atos-normativos/regulamentacoes_anpd/resolucao-cd-anpd-no-19-de-23-de-agosto-de-2024"}},
	"CH": {{"guidance", "联邦数据保护专员 AI 说明", "核对数据保护法适用、透明度、高风险数据处理影响评估及自动化决定的权利保障。", "https://www.edoeb.admin.ch/en/09112023-current-data-protection-legislation-is-directly-applicable-to-ai"}},
	"AE": {{"law", "联邦个人数据保护法官方说明", "按主体、自由区及行业核实适用法律和跨境共享、传输要求。", "https://u.ae/en/about-the-uae/digital-uae/data/data-protection-laws"}},
	"SA": {{"guidance", "SDAIA 人工智能伦理原则", "按场景检查数据访问控制、安全、可靠性、透明度及责任。", "https://dgp.sdaia.gov.sa/wps/wcm/connect/4c56ed1c-1b82-447d-ac29-638f5f99c12e/ai-principles-EN.pdf?MOD=AJPERES"}},
	"ZA": {{"law", "个人信息保护法", "对可能产生重大影响的自动化决策核对第71条，对跨境数据传输另核第72条。", "https://www.justice.gov.za/legislation/acts/2013-004.pdf"}},
}

// These regional materials are voluntary review references only. They never
// satisfy the separate need for country-specific sources or legal review.
var regionalGuidance = []struct {
	codes  string
	source MarketSource
}{
	{euMembers + " IS LI NO", MarketSource{"guidance", "欧洲数据保护委员会第 28/2024 号 AI 模型意见", "逐项核查模型能否认定为匿名、合法利益评估及开发阶段处理数据不当对后续部署的影响。", "https://www.edpb.europa.eu/system/files/documents/2024-12/edpb_opinion_202428_ai-models_en.pdf"}},
	{"AL BA ME MK RS", MarketSource{"policy", "西巴尔干 AI 路线图（至 2030 年）", "按本地采纳进度复核跨部门 AI 治理和负责任使用措施。", "https://www.gov.me/en/article/western-balkans-digital-summit-2026-presents-wb-artificial-intelligence-roadmap-to-2030"}},
	{"DZ AO BJ BW BF BI CV CM CF TD KM CG CD CI DJ EG GQ ER SZ ET GA GM GH GN GW KE LS LR LY MG MW ML MR MU MA MZ NA NE NG RW ST SN SC SL SO ZA SS SD TZ TG TN UG ZM ZW",
		MarketSource{"policy", "非盟《非洲大陆人工智能战略》", "核对本地实施方案、风险治理、数据保护及安全保障。区域战略不构成成员国统一法律。", "https://au.int/en/documents/20240809/continental-artificial-intelligence-strategy"}},
	{"BN KH ID LA MY MM PH SG TH TL VN",
		MarketSource{"guidance", "东盟生成式 AI 治理与伦理扩展指南", "生成式 AI 服务参考风险测试、可信开发、事件报告和内容来源治理，另核各地实施要求。", "https://asean.org/book/expanded-asean-guide-on-ai-governance-and-ethics-generative-ai/"}},
}

var marketIndex = func() map[string]Market {
	result := map[string]Market{}
	for code, g := range marketReferences {
		m := Market{Code: code, Name: g.name, M49: g.number, PrivacyTracker: g.privacy, CybercrimeTracker: g.cybercrime,
			DocumentIndexCovered: g.indexed, PrivacyDocuments: g.privacyRefs, CybercrimeDocuments: g.cybercrimeRefs, Sources: []MarketSource{}}
		if g.profile != "" {
			m.PolicyNavigatorURL = "https://oecd.ai/en/dashboards/national/" + g.profile
		}
		m.Developments = marketDevelopments[code]
		m.ReadinessReportURL = readinessReports[code]
		if code == "FR" || FrenchOverseas(code) {
			m.Sources = append(m.Sources, frDecision)
			if code != "FR" {
				m.Sources = append(m.Sources, frPrivacy)
			}
			switch code {
			case "NC", "PF", "WF", "TF":
				m.Sources = append(m.Sources, frTerritory)
			}
		}
		for _, region := range regionalGuidance {
			if slices.Contains(strings.Fields(region.codes), code) {
				m.RegionalGuidance = append(m.RegionalGuidance, region.source)
			}
		}
		if slices.Contains(strings.Fields(euMembers+" IS LI NO"), code) {
			m.PrivacyAuthorityDirectory = "https://www.edpb.europa.eu/about-edpb/our-members_en#" + strings.ToLower(code)
		}
		if EUMember(code) {
			m.Sources = append(m.Sources, euAI)
		}
		if AustralianExternalTerritory(code) {
			m.Sources = append(m.Sources, externalAustraliaSources...)
		}
		if AustralianDisclosure(code) {
			m.Sources = append(m.Sources, australianDisclosureSources...)
		}
		if USHealthData(code) {
			m.Sources = append(m.Sources, healthDataSources...)
		}
		for _, sources := range []map[string][]MarketSource{mainMarkets, asiaMarkets, europeMiddleEast, americasAfrica, additionalMarketSources, decisionSources, localControlSources} {
			m.Sources = append(m.Sources, sources[code]...)
		}
		switch {
		case slices.ContainsFunc(m.Sources, func(s MarketSource) bool { return s.Kind == "law" || s.Kind == "directive" }):
			m.SourceLevel = "scoped_instrument"
		case len(m.Sources) > 0:
			m.SourceLevel = "local_reference"
		case len(m.RegionalGuidance) > 0:
			m.SourceLevel = "regional_guidance"
		default:
			m.SourceLevel = "local_sources_required"
		}
		result[code] = m
	}
	return result
}()

func FrenchOverseas(code string) bool { return slices.Contains(strings.Fields(frenchOverseas), code) }

func EUMember(code string) bool { return slices.Contains(strings.Fields(euMembers), code) }

func KnownMarket(code string) bool { _, ok := marketIndex[code]; return ok }

// The directory alone contains no selected markets. A client can show the
// review date without inferring any jurisdiction from an IP or language.
func MarketDirectory(now time.Time) MarketCatalog {
	out := MarketCatalog{Markets: []Market{}, Version: marketVersion, ReviewDue: reviewDue, RefreshRequired: now.UTC().Format(time.DateOnly) >= reviewDue,
		TrackerURL:    "https://unctad.org/topic/ecommerce-and-digital-economy/ecommerce-law-reform/summary-adoption-e-commerce-legislation-worldwide",
		TrackerSHA256: trackerSHA256, DocumentIndexSHA256: documentIndexSHA256,
		DocumentIndexURL:   "https://storage.unctad.org/2026-cyberlaw_tracker/assets/data/document_links.json",
		NamesURL:           "https://unstats.un.org/unsd/methodology/m49/overview/",
		PolicyNavigatorURL: "https://oecd.ai/en/dashboards/national"}
	out.GlobalGuidance = []MarketSource{
		{"guidance", "联合国教科文组织 AI 伦理准备度评估方法", "在有当地评估报告的国家，结合其政策、能力和治理缺口开展现场核对。", "https://www.unesco.org/ethics-ai/en/ram"},
		{"guidance", "联合国教科文组织《人工智能伦理问题建议书》", "参考伦理影响评估、数据治理、监督与问责，按部署地和行业确认具体义务。", "https://www.unesco.org/en/legal-affairs/recommendation-ethics-artificial-intelligence"},
	}
	return out
}

func Markets(codes []string, now time.Time) (MarketCatalog, bool) {
	out := MarketDirectory(now)
	if codes == nil {
		for code := range marketIndex {
			codes = append(codes, code)
		}
	} else if len(codes) == 0 || len(codes) > len(marketIndex) {
		return MarketCatalog{}, false
	} else {
		codes = slices.Clone(codes)
	}
	slices.Sort(codes)
	for i, code := range codes {
		m, ok := marketIndex[code]
		if !ok || i > 0 && code == codes[i-1] {
			return MarketCatalog{}, false
		}
		m.Developments = slices.Clone(m.Developments)
		m.RegionalGuidance = slices.Clone(m.RegionalGuidance)
		m.Sources = slices.Clone(m.Sources)
		out.Markets = append(out.Markets, m)
	}
	return out, true
}
