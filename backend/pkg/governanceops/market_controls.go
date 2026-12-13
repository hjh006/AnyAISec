package governanceops

import (
	"slices"
	"strings"
)

// Coverage is specific to the cited instrument. A health-sector reference
// must not be interpreted as a general rule for every deployment.
func AustralianDisclosure(code string) bool {
	return slices.Contains(strings.Fields("AU CC CX HM NF"), code)
}

var australianDisclosureSources = []MarketSource{
	{"law", "澳大利亚《隐私法》附表 1 第 1.7 至 1.9 款修订", "核对受规管实体是否使用个人信息，由程序作出或直接且实质参与可能显著影响个人权益的决定。核对隐私政策中信息和决定类型的披露。", "https://www.legislation.gov.au/C2024A00128/asmade/2024-12-10/text/1/pdf#page=64"},
	{"guidance", "澳大利亚信息专员办公室关于自动化决定透明度的说明", "核对自 2026 年 12 月 10 日起适用的披露条件和例外。实际决定与程序参与的环节需分别核查。", "https://www.oaic.gov.au/news/media-centre/new-ai-transparency-rule-gives-australians-greater-control-over-their-data"},
}

func AustralianExternalTerritory(code string) bool {
	return slices.Contains(strings.Fields("CC CX HM NF"), code)
}

var externalAustraliaSources = []MarketSource{
	{"law", "澳大利亚《隐私法》第 5A 条", "核查外部领地适用范围、附表 2 例外及最新修订。未开展业务或未处理当地数据时先确认关联。", "https://www.legislation.gov.au/C2004A03712/2026-06-04/2026-06-04/text/original/epub/OEBPS/document_1/document_1.html"},
}

func USHealthData(code string) bool {
	return slices.Contains(strings.Fields("AS GU MP PR US VI"), code)
}

var healthDataSources = []MarketSource{
	{"law", "美国 45 CFR § 160.103 医疗信息规则的定义", "先核对是否属于适用的医疗机构、健康计划、信息交换机构或业务伙伴。联邦设立或规管的健康计划另核其专用的州定义。", "https://www.ecfr.gov/current/title-45/subtitle-A/subchapter-C/part-160/subpart-A/section-160.103"},
	{"guidance", "美国卫生与公众服务部关于云服务处理电子受保护健康信息的答复", "涉及受保护的电子健康信息时，核查云服务商角色、业务伙伴协议、允许的处理与披露以及配套风险管理。另查当地要求。", "https://www.hhs.gov/hipaa/for-professionals/faq/may-a-hipaa-covered-entity-or-business-associate-use-cloud-service-to-store-or-process-ephi/index.html"},
}

var localControlSources = map[string][]MarketSource{
	"AG": {{"law", "安提瓜和巴布达《数据保护法》第 8 条", "核实适用主体和生效范围。按数据性质及潜在损害核对防丢失、误用、篡改和越权访问措施。", "https://laws.gov.ag/wp-content/uploads/2019/02/a2013-10.pdf#page=9"}},
	"AI": {{"guidance", "安圭拉儿童保护条例公开文本中的数据保护原则", "仅针对儿童保护场景，核对适用版本、敏感数据处理条件及防止越权和意外丢失的措施。先查正式公布及生效情况。", "https://www.gov.ai/document/Anguilla%20Child%20Protection%20Regulations%20ExCo%20Version.pdf#page=77"}},
	"AW": {{"law", "阿鲁巴政府法规目录中的个人登记条例", "核对 0208AB11.037 及最新修订，确认训练、评测与运行时记录是否构成适用的个人登记。", "https://www.gobierno.aw/nl/0208-uitoefening-overige-grondrechten"}},
	"BD": {{"law", "孟加拉国 2026 年《个人数据保护法》第 29 条", "单独核实生效条款、个人数据分类、出境条件及大量敏感可识别数据跨境通知要求。AI 政策的起草进度另行跟踪。", "https://bdlaws.minlaw.gov.bd/act-print-1692.html"}},
	"BI": {{"law", "布隆迪第 1/03 号个人数据保护法（2026 年 3 月 10 日）", "核对处理主体、个人数据类别、地域范围、配套规定和实施时间，再决定是否允许相关处理。", "https://arct.gov.bi/2026/03/18/loi-n1-03-du-10-mars-2026-portant-protection-des-donnees-a-caractere-personnel/"}},
	"BQ": {{"law", "荷兰加勒比地区个人数据保护法第 13 条", "对博纳尔、圣俄斯塔休斯和萨巴的适用处理核查技术和组织措施。结合现行修订核对处理者保障，单独判断其他法律的地域范围。", "https://zoek.officielebekendmakingen.nl/stb-2010-349.html"}},
	"BY": {{"guidance", "白俄罗斯税务部门个人数据处理政策及其引用的第 99-З 号法律", "涉及电子税务服务时查处理范围、终端标识和隐私告知。其他场景另查现行法律原文，部门政策仅作参考。", "https://nalog.gov.by/policy/privacy_policy.php"}},
	"CD": {{"law", "刚果民主共和国第 23/010 号数字法典", "核对自动处理、个人数据和服务角色的定义，再检查采集、存储、查询和传输的适用条件。", "https://are.gouv.cd/wp-content/uploads/2023/05/04042023-ORDONNANCE-LOI-23-010-DU-13-MARS-PORTANT-CODE-DU-NUMERIQUE_compressed.pdf#page=10"}},
	"CF": {{"law", "中非共和国第 24.001 号个人数据保护法", "核对数据处理者和受托方的地域联系、合法处理依据、采集目的及后续用途。检查监管机构公布的配套文本。", "https://acdd.gouv.cf/documents/loi-24-001-protection-donnees-personnelles.pdf"}},
	"CG": {{"law", "刚果共和国 2019 年个人数据保护法第 79 条", "新技术及自动画像可能对个人造成重大影响时，核实影响评估触发条件、评估范围与事前咨询程序。", "https://sgg.cg/JO/2019/congo-jo-2019-45.pdf#page=13"}},
	"CK": {{"policy", "库克群岛《国家信息通信技术政策》", "核查政府数据治理、隐私责任和保障措施。对具体 AI 服务另核法律、行业标准及授权边界。", "https://www.pmoffice.gov.ck/wp-content/uploads/2023/08/National-ICT-Policy-2023.pdf#page=31"}},
	"CU": {{"law", "古巴第 149 号个人数据保护法（2022 年）", "核查个人数据收集与保存限制、处理目的和个人权利。区分国家准备度资料与现行法律，另查配套法规。", "https://www.wipo.int/wipolex/es/legislation/details/21647"}},
	"CW": {{"law", "库拉索个人数据保护条例生效法令", "核对 2013 年公报第 92 号对应的 2010 年第 84 号条例及后续修订。查明处理、披露和跨境安排适用的现行条文。", "https://gobiernu.cw/wp-content/uploads/2019/07/P.B_2013__no._92.pdf#page=1"}},
	"DJ": {{"law", "吉布提第 019/AN/23/9ème L 号数字法典通过法", "官方公报确认通过数字法典。核验具体条款、适用主体和生效时间须查法典正文及实施文件，早期会议稿仅供追溯。", "https://www.journalofficiel.dj/texte-juridique/loi-n019-an-23-9eme-l-portant-code-numerique/"}},
	"DM": {{"law", "多米尼克 2013 年第 19 号电子交易法", "在电子签名或电子审批场景中，核实签署要求、签署人责任和适用的安全程序。另查个人信息处理依据。", "https://www.dominica.gov.dm/laws/2013/Electronic%20Transactions%20Act%2C%202013%20Act%2019%20of%202013.pdf#page=22"}},
	"FK": {{"law", "福克兰群岛（马尔维纳斯群岛）2008 年宪制令附表第 9 条", "涉及公共部门数据处理或通信访问时核实私人生活、通信保护及法定干预的条件和例外。另查适用修订。", "https://www.legislation.gov.uk/uksi/2008/2846/schedules/made"}},
	"FM": {{"guidance", "密克罗尼西亚联邦财政部门 Digital FSM 项目资料", "限数字政务项目背景。复核数据保护、安全认证、透明度和非歧视的落实情况。立法建议与已生效义务须另行区分。", "https://dofa.gov.fm/wp-content/uploads/2025/07/Digital-FSM-ESMP-FINAL-2019-1.pdf#page=30"}},
	"GM": {{"policy", "冈比亚政府云政策（2023 年）", "限政府上云场景，核查云服务提供方的加密、访问控制、合同和数据最小化。另核后续法律和现行政策版本。", "https://policies.gov.gm/d/b007fc10-80d2-11ef-b086-029254d29bb1#page=43"}},
	"GN": {{"law", "几内亚网络安全和个人数据保护法", "针对评价个人行为的司法、行政或私人决定，分别核查画像和自动化处理限制，保留人工判断及决定依据。", "https://mceni.gov.gn/file/2026/09/Loi-L-2016-037-AN-relative-a-la-Cybersecurite-et-protection-des-donnees-a-caractere-personnel.pdf#page=44"}},
	"GQ": {{"law", "赤道几内亚公共服务准入制度法", "涉及公共行政服务时核查个人和家庭数据保护、隐私及适用例外。私营部门和通用 AI 应用另查依据。", "https://minttsia.gob.gq/wp-content/uploads/LEY-DE-REGIMEN-DE-ACCESO-A-SERVICIOS-PUBLICOS-1.pdf#page=5"}},
	"GS": {{"policy", "南乔治亚岛和南桑德韦奇岛政府申请表隐私政策", "仅供处理该政府申请表信息时核对采集目的、使用与共享范围。先确认当前表格和实际处理部门，另查当地法律。", "https://gov.gs/wp-content/uploads/2022/10/Privacy-Policy_2021.pdf#page=1"}},
	"GT": {{"law", "危地马拉《公共信息获取法》个人资料章节", "涉及公共信息处理时，核查个人资料访问与更正的受理流程、权限和人员培训。", "https://mcd.gob.gt/wp-content/uploads/2024/06/LeyDeAccesoInformacionPublica.pdf#page=37"}},
	"GW": {{"law", "几内亚比绍议会公布的宪法第 48 条", "涉及私人通信或通信内容自动分析时核对保密要求和法定例外。另核现行宪制安排和适用配套法规。", "https://www.parlamento.gw/leis/constituicao/constituicao-da-republica"}},
	"HN": {{"law", "洪都拉斯《透明度和公共信息获取法》个人数据与人身资料保护章节", "涉及公共信息披露时核查访问例外、个人数据保护、权利请求和救济机制。", "https://portalunico.iaip.gob.hn/ver_archivo/ODg4OTQ%3D#page=13"}},
	"HT": {{"guidance", "海地统计与信息研究所电子政务技术指引", "涉及公共服务时核对公民数据权利、安全措施和数字主权安排。另查主管部门采纳情况及适用法。", "https://www.ihsi.gouv.ht/directives"}},
	"IO": {{"policy", "英属印度洋领土行政部门特别类别数据处理政策（2025 年 6 月）", "仅核查该机构处理特殊类别数据及犯罪相关数据的适用条件、披露和保留。另核当前管辖和负责部门。", "https://www.biot.gov.io/wp-content/uploads/BIOT-Appropriate-Policy-Document-June-2025.pdf"}},
	"IR": {{"law", "伊朗《电子商务法》第 58、59 条", "在适用的电子商务场景核对涉及敏感信息的数据电文及同意要求，检查处理目的、收集必要性、后续用途和个人权利。", "https://www.wipo.int/wipolex/en/legislation/details/7711"}},
	"KH": {{"law", "柬埔寨《电子商务法》第 32 条", "在适用范围内核查电子个人资料的合理安全措施，防止丢失、未获允许的访问、修改、泄露或披露，并核实授权例外。", "https://www.khmersme.gov.kh/wp-content/uploads/2022/06/Law-on-E-commerce-EN.pdf#page=11"}},
	"KI": {{"law", "基里巴斯 2025 年《数据保护法》第 17 条", "核实对个人产生法律或类似重大影响的纯自动化处理，以及合同、法律授权等例外和权利保障。", "https://www.mict.gov.ki/sites/default/files/publications/Data%20Protection%20Act%202025.pdf#page=11"}},
	"KM": {{"law", "科摩罗 2014 年 6 月 26 日个人数据保护法", "包含自动化处理的场景应先核对适用范围、采集目的及处理依据，另查后续修订和行业细则。", "https://justice.gouv.km/wp-content/pdfjs/web/viewer.html?file=https%3A%2F%2Fjustice.gouv.km%2Fwp-content%2Fuploads%2F2025%2F03%2Floi-du-26-juin-2014-portant-protection-des-donnees-a-caractere-personnel.pdf"}},
	"KP": {{"law", "世界知识产权组织收录的朝鲜计算机软件保护法（2003 年文本）", "仅核实软件供应链涉及的开发者署名、软件内容修改和授权范围。必须复核当前版本、交付限制和适用法，不据此判断个人数据或 AI 服务合规。", "https://www.wipo.int/wipolex/en/legislation/details/9773"}},
	"LA": {{"law", "老挝《电子交易法》官方公报收录的非正式译本", "电子认证服务先核验数据完整性、安全和客户个人信息保密措施。按现行老挝文原文复核，并另查电子数据保护法。", "https://laoofficialgazette.gov.la/kcfinder/upload/files/Law%20on%20Electronic%20Transactions%20.pdf#page=10"}},
	"LR": {{"policy", "利比里亚邮电部 2026 年数据治理政策文件", "复核数据安全、管理责任及跨部门协作。核实当前采纳版本和实施细则，文件提到的研究中法案需另行确认。", "https://mopt.gov.lr/wp-content/uploads/2022/06/2026-Liberia-Data-Governance-Policy-REVISED-CIPESA-1.pdf#page=18"}},
	"LS": {{"law", "莱索托《数据保护法》第 51 条", "对具有法律或重大影响的自动画像决定，核对适用例外和个人保障措施，另核法令生效日期及修订。", "https://lesotholii.org/akn/ls/act/2012/5/eng%402012-02-22"}},
	"LY": {{"directive", "利比亚中央银行 2025 年第 18 号通告及银行业数据保护规则", "仅在相关银行业务中核查敏感数据访问限制、独立处理记录和加密。先确认适用机构、版本和生效条件。", "https://cbl.gov.ly/micifaf/2025/07/%D9%85%D9%86%D8%B4%D9%88%D8%B1-18-%D9%84%D8%B3%D9%86%D8%A9-2025-%D8%A8%D8%B4%D8%A3%D9%86-%D9%86%D8%B8%D8%A7%D9%85-%D8%AD%D9%85%D8%A7%D9%8A%D8%A9-%D8%A7%D9%84%D8%A8%D9%8A%D8%A7%D9%86%D8%A7%D8%AA-%D9%88%D8%A7%D9%84%D9%84%D8%A7%D8%A6%D8%AD%D8%A9-%D8%A7%D9%84%D8%AA%D9%86%D8%B8%D9%8A%D9%85%D9%8A%D8%A9-%D9%84%D8%AD%D9%85%D8%A7%D9%8A%D8%A9-%D8%A7%D9%84%D8%A8%D9%8A%D8%A7%D9%86%D8%A7%D8%AA-%D9%88%D8%A7%D9%84%D9%85%D8%B9%D9%84%D9%88%D9%85%D8%A7%D8%AA-%D9%84%D9%84%D9%82%D8%B7%D8%A7%D8%B9-%D8%A7%D9%84%D9%85%D8%B5%D8%B1%D9%81%D9%8A.pdf#page=12"}},
	"MG": {{"policy", "马达加斯加财政部门 ROHI 隐私政策", "仅作该政务系统的实施例。核实涉及任用、评价或服务准入时如何保留人工决定，并另查第 2014-038 号法律及实施细则。", "https://rohi.mef.gov.mg/politique-confidentialite.html"}},
	"MH": {{"law", "马绍尔群岛议会 2025 年公共法律目录，第 2025-43 号个人数据保护法", "从议会公布的法律目录取得最终文本，核对适用主体、处理原则、生效与例外。数字身份项目另查实施规则。", "https://www.rmiparliament.org/cms/library/public-laws-by-years/60-2025.html?start=20"}},
	"MR": {{"law", "毛里塔尼亚第 2017-020 号个人数据保护法第 19 条", "核查司法行为评价的自动处理限制和产生法律效果的纯自动画像决定。跨境传输另核后续条款。", "https://www.apd.mr/fr/wp-content/uploads/2023/10/Loi-2017-020-sur-la-protection-des-donnees-a-caractere-personnel.pdf#page=9"}},
	"MS": {{"law", "蒙特塞拉特《电子交易法》数据保护章节", "核对制定个人数据处理标准的授权条款，另查实际颁布的配套条例、适用主体与生效日期。", "https://www.gov.ms/wp-content/uploads/2026/02/11.32-Electronic-Transactions-Act.pdf#page=26"}},
	"NA": {{"guidance", "纳米比亚政府关于数字欺诈的部长声明", "核查深度伪造、合成媒体和冒名欺诈的识别、核实及事件处置。声明仅供风险复核，另查约束性文件。", "https://www.gov.na/documents/869282/5958308/Ministerial%2BStatements%2Bon%2BScams_10April2025.pdf/76148deb-4ff5-982b-4c3f-d132b58e7580?download=true&t=1746690198367#page=2"}},
	"NR": {{"policy", "瑙鲁国家数字化转型战略", "关注隐私保护、网络安全和电子交易法规建设。按实际业务核查已通过的立法及实施情况。", "https://www.nauru.gov.nr/media/204028/nndts_final_version_2025.pdf#page=21"}},
	"NU": {{"policy", "纽埃国家信息通信技术政策（2023—2030 年）", "核对隐私、消费者数据安全和政府及关键基础设施保护措施，另查现行法律和适用的行业要求。", "https://gov.nu/media/pages/strategies-and-initiatives/01318d430d-1749589151/niue_national_ict_policy_2023-2030.pdf#page=14"}},
	"PG": {{"policy", "巴布亚新几内亚通信技术部获批政策目录", "结合 2024 年数据治理和数据保护政策及政府云政策核查部署环境、数据访问和适用范围。", "https://www.ict.gov.pg/endorsed-policies/"}},
	"PN": {{"law", "皮特凯恩 2010 年宪制令中私人生活及通信保护条款", "限相关公共权力行使场景。核查对私人通信的干预是否有法律依据及符合适用限制，并查后续修订。", "https://www.legislation.gov.uk/uksi/2010/244/made"}},
	"PW": {{"directive", "帕劳财政部数字居民计划网络安全条例", "仅针对数字居民计划核验个人身份信息的保护、访问、存储和事件管理。其他业务另查适用要求。", "https://palaugov.pw/wp-content/uploads/Digital-Residency-Program-Cyber-Security-Regulation.pdf#page=3"}},
	"SB": {{"policy", "所罗门群岛国家电子商务战略行动进度", "复核网络安全政策的实施情况，区分已经采纳的政策与数据隐私立法工作计划。", "https://ecommerce.gov.sb/national-strategy/priority/4"}},
	"SD": {{"guidance", "苏丹中央银行银行及金融机构网络安全框架", "限金融服务场景。核对客户及交易数据保护、访问权限和事件处理，确认当前行业要求、采用范围及版本。", "https://cbos.gov.sd/sites/default/files/document.pdf#page=80"}},
	"SH": {{"law", "圣赫勒拿、阿森松和特里斯坦-达库尼亚 2009 年宪制令", "逐岛核对私人生活和通信保护条款、同意、法定干预条件及适用修订。圣赫勒拿岛政府政策咨询另列。", "https://www.legislation.gov.uk/uksi/2009/1751/made?timeline=false&view=plain"}},
	"SJ": {{"law", "挪威个人数据处理条例第 1 条", "分别核查斯瓦尔巴和扬马延的个人数据处理要求。斯瓦尔巴另核监管协作例外及个案豁免，AI 专项规定单独判断。", "https://lovdata.no/nav/forskrift/2018-06-15-876"}},
	"SL": {{"law", "塞拉利昂 2021 年网络安全与网络犯罪法", "先判断服务提供者角色，核查数据保密、合法保全及披露程序。另查国家 AI 战略的正式采纳情况。", "https://parliament.gov.sl/uploads/acts/THE%20CYBERSECURITY%20AND%20CRIME%20ACT%2C%202021%20-%20%2025TH%20NOVEMBER%2C%202021.pdf#page=37"}},
	"SO": {{"law", "索马里第 005 号《数据保护法》第 23 条", "检查纯自动化处理或画像是否产生法律或类似重大影响，核对适用例外与个人干预渠道。", "https://dpa.gov.so/forms/data-protection-act-2023.pdf#page=17"}},
	"SR": {{"law", "苏里南 2018 年身份证法第 16 条", "限身份证相关处理。核查实施环节人员的保密责任、授权及敏感字段保护，不将特定场景扩大为通用立法。", "https://burgerzaken.gov.sr/idkaartenwet#page=11"}},
	"SS": {{"policy", "南苏丹信息通信主管部门国家网络安全战略材料", "按适用版本核查事件准备、人员培训、处置和恢复。另查正式采纳情况及现行行业报告义务。", "https://mictps.gov.ss/wp-content/uploads/2024/11/South-Sudan-National-Cybersecurity-Strategy-Final-Version-1.pdf#page=2"}},
	"ST": {{"guidance", "圣多美和普林西比国家数据保护机构处理登记说明", "核对所涉数据、处理者及国际传输的目的地、接收方和数据类型。另查第 3/2016 号法律正文及适用程序。", "https://anpdp.st/docs_comprimidos/formularios/dados_gerais/dados_gerais.pdf#page=6"}},
	"SX": {{"law", "荷属圣马丁个人数据保护条例第 13 条", "核查防止数据丢失和非法处理的技术与组织措施，以及向外部模型或处理者提供数据时的保障。", "https://lokaleregelgeving.overheid.nl/CVDR673452"}},
	"SY": {{"guidance", "叙利亚通讯部门关于电子表单采集个人信息的通告报道", "通过电子表单收集公民信息时，核对主管机构批准的平台及适用主体。按现行通告原文确认要求，另查数据保护立法。", "https://sana.sy/locals/2207943/"}},
	"SZ": {{"law", "斯威士兰《数据保护法》第 45 条", "检查依靠自动画像做出重大决定的条件、例外和人工复查安排。", "https://gov.sz/images/ICT/DATA-PROTECTION-ACT.pdf#page=27"}},
	"TC": {{"law", "特克斯和凯科斯群岛信托公司许可与监管条例及附属规则", "限受监管信托业务。核验外包合同中客户信息保密、服务商责任及审计获取信息的条件。", "https://www.tcifsc.tc/assets/documents/16.11-Trust-Companies-Licensing-and-Supervision-Ord-20240516060750.pdf#page=74"}},
	"TD": {{"law", "乍得国家信息安全机构公布的个人数据保护实施法令目录", "核对第 007/PR/2015 号法律及第 075/PR/2019 号实施法令的现行文本、适用范围和处理手续。", "https://ansice.td/publications"}},
	"TK": {{"directive", "托克劳 2013 年统计规则第 11 条", "仅限官方统计资料。核对统计用途限制、获准查阅个人表单的人员范围与法定例外，确认当前版本。", "https://www.tokelau.org.nz/site/tokelau/files/TokelauNSO/Tokelau%20Statistics%20Rules%20GF-Endorsed%20October%202013.pdf#page=4"}},
	"TL": {{"law", "东帝汶宪法第 38 条个人数据保护", "核实公民对计算机系统所存个人数据的访问、更正权和受限制的敏感类别。另查现行配套法律。", "https://timor-leste.gov.tl/wp-content/uploads/2010/03/Constitution_RDTL_ENG.pdf#page=22"}},
	"TM": {{"law", "土库曼斯坦议会公布的个人信息及保护法", "核实个人信息处理条件。按第 17 条核对境内数据库、传输目的地保护条件和例外，教育领域 AI 制度进展另核。", "https://mejlis.gov.tm/single-law/66?lang=ru"}},
	"TV": {{"policy", "图瓦卢国家信息通信技术政策", "根据客户角色核查网络安全战略和配套立法进度，补充现行安全和隐私要求。", "https://ict.gov.tv/wp-content/uploads/2024/11/Tuvalu-National-ICT-Policy_final-y.pdf#page=19"}},
	"VC": {{"guidance", "圣文森特和格林纳丁斯公报第 63 期第 7.3 节", "先核实金融服务主管机构文件所覆盖的注册人。涉及客户信息时核查加密、访问控制及存储保护，另核文件效力。", "https://legal.gov.vc/legal/images/PDF/2025Gazettes/Gazette_No63_2025.pdf#page=16"}},
	"VE": {{"law", "委内瑞拉《电子政务法》个人数据保护章节", "涉及公共部门信息技术应用时，核查个人隐私、保密、肖像及名誉保护。其他业务另核适用规则。", "https://www.cebm.gob.ve/wp-content/uploads/2021/09/LEY-INFOGOBIERNO.pdf#page=16"}},
	"VG": {{"law", "英属维尔京群岛 2021 年第 3 号《数据保护法》第 10 条", "核实数据控制者在处理中的安全措施，覆盖丢失、误用、未经授权或意外访问和披露。", "https://eservices.gov.vg/gazette/sites/eservices.gov.vg.gazette/files/newattachments/Act%20No.%203%20of%202021-Data%20Protection%20Act%2C%202021.pdf#page=9"}},
	"YE": {{"law", "也门议会公开的信息获取权法文本", "涉及公共信息索取和公开时核对个人隐私例外、法定披露及救济程序。按实际主管机构和服务地区另核适用版本。", "https://yemenparliament.gov.ye/uploads/posts/documents/2018/10/12182018103815132.pdf#page=5"}},
}
