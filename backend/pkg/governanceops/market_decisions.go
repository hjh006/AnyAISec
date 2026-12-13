package governanceops

// The employment rule, the insurance supervisor's guidance and national
// strategies have distinct scopes. None confers general approval to deploy.
var decisionSources = map[string][]MarketSource{
	"AM": {{"law", "亚美尼亚《劳动法》第 132 条第 6 项", "用人单位就员工做决定时，核对是否仅依赖经自动处理或电子方式取得的个人数据，并检查其他依据和人工复核。", "https://www.arlis.am/hy/acts/205552"}},
	"BS": {{"guidance", "巴哈马保险委员会《网络安全风险管理指南》", "保险业适用机构核对 AI 工具使用是否符合内部数据保护和网络安全政策，另查专项监管更新。", "https://www.icb.gov.bs/wp-content/uploads/2026/05/Cybersecurity-Risk-Management-Guidelines-Final.pdf#page=24"}},
	"IM": {{"law", "马恩岛 2018 年 GDPR 与 LED 实施条例第 16 条", "针对法律授权、仅依靠自动处理的重大决定，核查适用例外、通知、请求重新考虑以及非纯自动化重新决定的程序。", "https://legislation.gov.im/cms/images/LEGISLATION/SUBORDINATE/2018/2018-0145/2018-0145_8.pdf#page=20"}},
	"MD": {{"law", "摩尔多瓦个人数据保护法第 22 条", "对产生法律或相似重大影响的纯自动化决定及画像，核查例外条件、人工干预、陈述意见和异议渠道。", "https://datepersonale.md/data-subjects/right-of-the-data-subjects/articolul-22-procesul-decizional-individual-automatizat-inclusiv-crearea-de-profiluri/"}},
	"TJ": {{"policy", "塔吉克斯坦人工智能发展战略（至 2040 年）", "按部署行业核对国家战略的实施计划和责任机构，另查有约束力的数据保护及技术安全要求。", "https://mmih.adlia.tj/SEARCH/DocumentView?DocumentId=143399"}},
	"TT": {{"policy", "特立尼达和多巴哥 FutureReadyTT 公共部门计划", "公共服务和教育场景核查获准工具、数据保护、责任使用指引和培训。计划本身不能作为全行业授权。", "https://www.mpaai.gov.tt/initiatives/futurereadytt/"}},
}

const frenchOverseas = "BL GF GP MF MQ NC PF PM RE TF WF YT"

var frDecision = MarketSource{"law", "法国《信息、文件与自由法》第 47 条", "对产生法律或重大影响的纯自动化决定及画像，核对适用条件、例外和告知。另查具体属地的适用条款。", "https://www.legifrance.gouv.fr/loda/article_lc/LEGIARTI000037823131/2026-09-03"}
var frTerritory = MarketSource{"law", "法国《信息、文件与自由法》第 125 条", "核对本法在指定海外地区适用的版本及当地调整，结合第 47 条审查自动化决定。", "https://www.legifrance.gouv.fr/codes/article_lc/LEGIARTI000043887879"}
var frPrivacy = MarketSource{"guidance", "法国数据保护机构 CNIL 海外地区适用说明", "具体核实当地适用方式、法国法律对欧盟数据保护规则的援引及特别条款，另核当地 AI 适用范围。", "https://www.cnil.fr/fr/loi-informatique-et-libertes-et-rgpd-ce-qui-change-pour-loutre-mer"}

// Country assessments document readiness and gaps. They are kept apart from
// binding texts, policies and bills and never remove a local-source gap.
var readinessReports = map[string]string{
	"CU": "https://www.unesco.org/ethics-ai/en/cuba",
	"KE": "https://www.unesco.org/ethics-ai/en/kenya",
	"KH": "https://www.unesco.org/en/articles/cambodia-artificial-intelligence-readiness-assessment-report",
	"LA": "https://www.unesco.org/ethics-ai/en/laos",
	"NA": "https://www.unesco.org/en/articles/namibia-launches-artificial-intelligence-readiness-assessment-report?hub=343",
	"SN": "https://www.unesco.org/ethics-ai/en/senegal",
	"ST": "https://www.unesco.org/ethics-ai/en/global-hub/sao-tome-and-principe",
	"TD": "https://www.unesco.org/ethics-ai/en/chad",
}
