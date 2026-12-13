package governanceops

var americasAfrica = map[string][]MarketSource{
	"AR": {{"guidance", "第 2/2023 号决定附件《可信人工智能建议》", "公共部门 AI 项目负责人、开发和采购团队宜在系统全生命周期持续评估隐私、安全与偏差风险。", "https://www.argentina.gob.ar/normativa/nacional/disposici%C3%B3n-2-2023-384656/texto"}},
	"CL": {{"guidance", "透明度委员会算法透明度公开指南", "公共机构使用自动或半自动系统辅助行政决定时，宜向公众说明系统用途、适用服务及运作方式。", "https://www.consejotransparencia.cl/docs/transparencia-algoritmica-plantillas/"}},
	"CO": {{"directive", "SIC 第 002/2024 号外部通函《AI 系统个人数据处理指引》", "受监管的数据控制者及受托处理者应在设计、开发可能给个人带来高风险的 AI 系统前开展并记录隐私影响评估。", "https://sedeelectronica.sic.gov.co/sites/default/files/normativa/Circular%20Externa%20No.%20002%20del%2021%20de%20agosto%20de%202024.pdf"}},
	"EC": {{"directive", "SPDP 第 2026-0009-R 号决议《AI 系统个人数据保护通则》", "涉及个人数据的控制者和受托处理者应在 AI 系统开发前依法开展风险管理与影响评估，并持续落实安全措施。", "https://www.spdp.gob.ec/wp-content/uploads/2026/08/ResolIA.pdf"}},
	"EG": {{"guidance", "国家 AI 治理框架指南第 3.3 节", "政府 AI 项目应在批准前评估影响并比较非 AI 方案，试点应有明确成功标准和人工监督。", "https://ai.gov.eg/SynchedFiles/ar/Resources/Guide%20to%20Egypt%E2%80%99s%20National%20AI%20Governance%20Framework%2015-3-2026.pdf#page=19"}},
	"GH": {{"directive", "央行《网络与信息安全指令》2026 年版附件 E", "适用的受监管金融机构应独立验证高风险模型，并核对重大交易或决策的模型输入输出、版本和人工干预等防篡改日志要求，仅有结果摘要不足以证明满足要求。", "https://www.bog.gov.gh/wp-content/uploads/2020/06/Cyber-Information-Security-Directive-2026.pdf#page=115"}},
	"KE": {{"guidance", "数据保护专员办公室《人工智能指导说明》", "处理肯尼亚境内个人数据的公私机构应评估高风险处理对数据保护的影响，并为影响重大的全自动决策提供人工复核及解释。", "https://odpc.go.ke/wp-content/uploads/2026/11/GUIDANCE-NOTE-ON-ARTIFICIAL-INTELLIGENCE-.pdf"}},
	"MX": {{"guidance", "《数字环境中的个人权利宪章》良好实践准则第八章", "AI 开发者及数据处理责任方宜核实处理目的与法律依据，仅收集必要的个人数据并确保数据准确、及时更新。", "https://dof.gob.mx/2023/INAI/CONAIP-SNT-ACUERDO-ORD02-09-10-2023-04.pdf#page=34"}},
	"NG": {{"policy", "《国家人工智能战略》2025 年版第 5.1.4 节", "政府战略提出建立国家 AI 风险管理框架，识别、评估和缓解安全风险，企业落地时另核具体行业义务。", "https://ncair.nitda.gov.ng/wp-content/uploads/2025/09/National-Artificial-Intelligence-Strategy-19092025.pdf"}},
	"PE": {{"law", "第 115-2025-PCM 号最高法令《第 31814 号法律实施条例》第 31 条", "私营开发者和部署者按行业及企业规模核对分阶段期限，建立安全与隐私规程，高风险系统留存数据来源和算法逻辑记录，指定领域重大决策须可由人工干预。", "https://cdn.www.gob.pe/uploads/document/file/8619777/7133522-decreto-supremo-n-115-2025-pcm.PDF?v=1757422328#page=9"}},
	"UY": {{"guidance", "Agesic《算法透明度建议》影响评估指引", "涉及个人数据的机构 AI 项目应按适用法规开展数据保护影响评估，另建议开展算法影响评估并制定风险处置方案。", "https://www.gub.uy/agencia-gobierno-electronico-sociedad-informacion-conocimiento/comunicacion/publicaciones/recomendaciones-sobre-transparencia-algoritmica/recomendaciones-2"}},
}
