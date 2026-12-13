package governanceops

var asiaMarkets = map[string][]MarketSource{
	"BN": {{"guidance", "AITI 人工智能治理与伦理指南", "组织为开发或部署 AI 收集、使用或披露个人数据时，宜确认必要同意或其他合法依据，并说明数据来源、用途和访问范围。", "https://www.aiti.gov.bn/guide-books/guide-on-ai-governance-and-ethics-for-brunei-darussalam#page=20"}},
	"HK": {{"guidance", "人工智能个人资料保障模范框架", "采购、实施或使用涉及个人资料的 AI 系统的机构，宜评估隐私风险，按风险确定人工监督程度并持续管理系统。", "https://www.pcpd.org.hk/english/resources_centre/publications/files/ai_protection_framework.pdf"}},
	"ID": {{"guidance", "通信与信息部 2023 年第 9 号 AI 伦理通函", "AI 编程经营者和公私部门电子系统运营者应保护用户和数据安全，依适用法规保护个人数据并监督可能的滥用。", "https://jdih.komdigi.go.id/produk_hukum/view/id/883/t/surat%2Bedaran%2Bmenteri%2Bkomunikasi%2Bdan%2Binformatika%2Bnomor%2B9%2Btahun%2B2023"}},
	"KZ": {
		{"law", "人工智能法第 15、18 条", "AI 系统所有者与持有者须持续管理风险，防范未经授权的访问和运行故障，至少每年更新一次风险清单。", "https://old.adilet.zan.kz/eng/docs/Z2500000230"},
		{"law", "人工智能法透明度与合成内容标识要求", "传播法定合成内容时须附机器可读标识和用户可感知的提示，系统所有者或持有者承担告知责任。", "https://www.gov.kz/org/maidd/press/news/details/1143060?lang=ru"},
	},
	"MY": {{"guidance", "国家人工智能治理与伦理指南 AIGE", "开发、部署或使用 AI 的组织宜按七项原则评估公平性、可靠性与安全控制、隐私、透明度及问责等事项。", "https://ai.gov.my/faq/ai-governance-policy/"}},
	"PH": {{"guidance", "国家隐私委员会第 2024-04 号 AI 隐私指引", "在 AI 开发、部署、训练或测试中处理个人数据的控制者须告知处理目的与范围，默认排除无助于该用途的个人数据。", "https://privacy.gov.ph/wp-content/uploads/2025/06/2024-COMPENDIUM_26-May-2025.pdf#page=60"}},
	"PK": {{"policy", "2026 年伊斯兰堡宣言", "政府及各行业推进主权 AI 时可将数据隐私与信任纳入治理目标，数据存放地要求须另行核实。", "https://pid.gov.pk/site/press_detail/31885"}},
	"TH": {{"guidance", "ETDA 组织生成式 AI 治理指南第一卷", "采用生成式 AI 的组织宜评估数据用途及隐私风险，对重要数据加密，监控未经授权的访问和数据泄漏。", "https://www.etda.or.th/getattachment/6050a4b7-defd-4dba-8cbc-ff6a444a3d08/20240910_GenerativeAIGovernanceGuideline_Vol1_AIGC.pdf.aspx#page=35"}},
	"TW": {{"law", "人工智慧基本法第 4、16 条", "政府推动 AI 研发和应用须遵循人工监督、数据最小化、安全及透明等原则，行业主管部门按需制定风险管理规则。", "https://law.nstc.gov.tw/EngLawContent.aspx?id=10099&lan=E&media=downloadPDF"}},
	"UZ": {{"law", "人工智能应用修法 ЗРУ-1115 号", "作出涉及个人权利与自由且具有法律意义的决定时，决策方不得仅依据 AI 信息资源或系统的结论。", "https://www.lex.uz/mact/8011377"}},
	"VN": {{"law", "人工智能法 134/2025/QH15 第 10 条", "提供者须在系统投入使用前自评风险，中高风险系统须建档并向科技部通报，部署方引入新增或更高风险时须配合重新分类。", "https://datafiles.chinhphu.vn/cpp/files/vbpq/2025/12/134-luat-qh.pdf"}},
}
