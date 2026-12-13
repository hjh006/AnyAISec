# AI 安全商业交付预检

适用于客户自建、客户网关接 SaaS 两种部署。验收时先选真实服务市场、处理角色和行业，再核对当前发布版本与客户现场证据。客户模型、知识原文、输入输出、工具参数、身份凭据和审批正文不作为预检输入。

## 工作区接口

有工作区读取权限的成员可使用以下只读接口。使用既有会话鉴权，后台不会把查询发给法规网站。目录可离线读取。

| GET 路径 | 用法 |
| --- | --- |
| `/api/v1/workspaces/{slug}/ai-security/markets` | 查询代码列表、资料版本、建议复核日期及来源。 |
| `/api/v1/workspaces/{slug}/ai-security/market-readiness?markets=auto` | 合并负责人配置的服务市场和已发布、已启用模型中能识别的处理地，去重后生成复核项。两者都没有时返回空列表和核查说明 |
| `/api/v1/workspaces/{slug}/ai-security/market-readiness?markets=all` | 批量生成 249 个国家及地区的复核事项。业务涉及范围仍由负责人确认 |
| `/api/v1/workspaces/{slug}/ai-security/market-readiness?markets=CN,DE,SG,US` | 按逗号分隔的大写两位代码提交，可一次选多个市场。重复、未知、空代码或额外参数返回 400。 |

预检使用同一工作区的只读数据库快照。草稿不能改善已发布版本的指标。结果包含版本号、检查时间、各项观测数量和分母、待核验事项，以及静态法规来源。不要在查询中放入客户名、用户标识或业务内容。

| 输出 | 验收动作 |
| --- | --- |
| `technicalStatus` 与 `controls` | 存在 `gap` 时按检查码补齐证据。分母为零标为 `not_applicable`。空目录、无生效应用、无主体或无资源均会提示缺口。`observed` 只描述本次技术观测。 |
| `coverage` | 核对最近 7 天启用应用、仍获授权的来源、接收容量和执行回执。执行必须由同一条完成回执同时满足观察时间和接收时间。失败、未知或拦截的执行也属于尝试，不代表业务成功。 |
| `intake` | 查看工作区留存天数和是否存在等待清理的过期结果。最近 7 天最多检查 1,000 条，超过时标记 `truncated`。按网关、分类训练与评估、API 验证、规则校准、发现、OpenAPI 扫描和其他分组。没有回执时需查接入方式和是否启用。 |
| `reviews` | `otherMarketModels` 按模型登记的两位代码计数。自定义地域、云区域名和 `local` 都计入 `unresolvedModelRegions`。同名地域不能证明数据驻留，还须核对备援、工具、分包商和日志实际位置。 |
| `selection` 与 `reviewTasks` | `serviceMarkets` 表示负责人配置的服务市场，`processingMarkets` 给出可识别的处理地区，`additionalMarkets` 提醒显式选择遗漏的服务市场或处理地。复核任务按负责人、技术人员和复核人分组。涉及高风险 AI 的部署后监测、内容标识等事项应先判断适用条件 |
| `manualReviewRequired` | 恒为真。需核定适用角色、禁止用途、风险分级、适用日期、行业及地方规则、告知与人工复核、跨境、事件通报和证据保留。缺少专项来源时追加 `local_sources_required`。 |
| `catalog.refreshRequired` | 资料到达建议复核日后标记为真。该日期是内部复核提示。正式交付前还应核查已公布的修订、过渡期和执行指南。 |

## 配置服务市场

默认可直接使用 `markets=auto`。负责人可以通过 `PUT /api/v1/workspaces/{slug}/ai-security/automation` 根据当前修订一次登记业务范围。假设查询到的修订为 0，示例请求如下。

```json
{"revision":0,"serviceMarkets":["CN","DE","SG"]}
```

- 请使用目录中不重复的两位大写代码。未提供该字段时保留现有市场。`"serviceMarkets":[]` 清除手动配置，继续自动识别模型处理地。
- 查询显式地区仅影响本次结果。重复保存相同设置或只调换代码顺序不会增加修订、重排任务或重复写审计。多人修改冲突时先读取新修订。
- 这些代码只用于复核范围，不能授权路由、证明驻留或决定跨境路径。系统不会根据 IP、用户语言、客户原文或模型名称猜测适用法域。
- 巡检返回 `lastCheck.marketReview`，含选中地区数、缺当地专项资料数、政策动向涉及地区数、无法识别的模型地区数、复核任务组数和目录版本。旧快照在下一次巡检后出现此项。即使技术检查全部通过，仍需人工判断适用性。

## 自动巡检

使用已有会话访问 `/api/v1/workspaces/{slug}/ai-security/automation`。GET 返回当前策略、下一次巡检、最近的汇总观测和按优先级排列的操作建议。负责人用 PUT 提供当前 `revision`，只需同时给出要改的参数。例如 `{"revision":0,"renewalDays":14}`。有编辑权的成员可向同一路径下的 `/check` 发送空对象立即复查。人工复查不会授予批准或产生签名证明。

| 模式 | 行为 |
| --- | --- |
| `automatic` | 发布后默认每 15 分钟检查。网关配置、节点状态变更及接入或撤销 AI 上报源均可触发复查。授权到期或进入提醒期会提前安排 |
| `interval` | 保持自定义固定周期。发布后如没有任何计划则启动首次检查 |
| `manual` | 仅按请求检查，超过有效期会提示过期 |

`intervalMinutes` 取 5 至 1440，`renewalDays` 取 1 至 90，默认提前 30 天提示到期。模型扫描证明、模型处理约定、工具处理约定、主体权限和文档权限分开计数。仅保留最新的汇总快照，异常快照不会直接返回。尚未发布、配置已变、重试、过期和待复查都有单独的状态。`observed` 只描述检查时刻的技术观测，实际请求仍按当时有效的准入策略处理。

`healthyGatewayNow` 按本次查询时刻计算，只有最近 90 秒内来自健康节点的心跳才有效。自动模式到时会先核对心跳，节点持续在线时只续期，最后一个健康节点失效时才重做完整检查。固定周期和手动模式仍会提示实时状态已变，`lastCheck` 保留上次检查的时间，不能代替当前状态。

## 交付控制

1. **数据处理条件**。工作区所有者可在现有安全配置的 `policy` 中显式设置 `requireZeroRetentionNoTraining` 为 `true`，保留其他配置并按既有修订号保存。所有启用的模型、备选路由对应模型及工具均需有效的 `handling`，其中 `retentionHours` 为 0，`trainingUse` 为 `prohibited`，`evidenceRef` 使用非敏感引用，`authorizationExpiresAt` 必须在未来。未通过时评测显示 `destination_privacy_evidence_required`，发布被拒。独立复核后发布并更新客户节点。已有工作区不会被静默改写。未开启严格模式时，已登记的授权过期也会停止放行。供应商合同与实际处理行为需额外取证。
2. **智能体委托**。客户网关核对任务批准的模型、文档、工具、动作及目标。准入必须明确成功，到期取消进行中的本地请求。对已提交的外部副作用须在客户系统核对。工作区首次发布后，网关选择的目录摘要必须匹配当前已发布版本。升级前核对依赖草稿的节点并先完成复核。
3. **制品和模型**。必检模型的扫描证据要绑定目录、制品、可信密钥和有效期。技能包的签名结果与当前目录信任状态分开记录。托管模型需核验供应商部署证明，客户安装包还需终端实际字节证明。
4. **可靠性与留存**。启动先检查数据库迁移。就绪探测合并并发访问，超时或停机返回 503。结果、缓存和限流窗口独立分批清理，个别清理任务失败会等下一轮重试。少量 `expiredPending` 可能来自后台清理间隔，连续多轮存在时需排查任务和数据库负载。保留期按客户政策配置，另核日志、备份和恢复副本。
5. **商业验收**。在客户网络内用合成样本分别验证正常调用、敏感输入、输出拦截、备用路由、审批失效、跨租户拒绝和回执中断恢复。再按客户约定的峰值与持续时长测量延迟、可用率、误拦率、回执完整率及恢复时间。应用单机健康检查不能证明跨节点容灾或生产服务等级。

## 资料与工程要求的关系

[Gartner 2026 技术趋势](https://www.gartner.com/en/articles/top-technology-trends-2026)提出 AI 安全平台、主动防御和数字来源验证。[Gartner 对智能体扩张的治理建议](https://www.gartner.com/en/newsroom/press-releases/2026-04-28-gartner-identifies-six-steps-to-manage-artificial-intelligence-agent-sprawl)包括集中盘点和持续监测。对应实现包括客户侧定时获取智能体清单、配置变更触发复核、扫描证据与授权到期提醒。执行证据、发布门禁和人工复核还参考 [NIST 生成式 AI 风险管理框架配置文件](https://www.nist.gov/publications/artificial-intelligence-risk-management-framework-generative-artificial-intelligence) 与 [UNESCO 人工智能伦理建议书](https://www.unesco.org/en/legal-affairs/recommendation-ethics-artificial-intelligence)。

目录按[联合国统计司 M49](https://unstats.un.org/unsd/methodology/m49/overview/)映射代码，并补充 TW 供技术路由使用。[UNCTAD 全球网络立法跟踪器](https://unctad.org/topic/ecommerce-and-digital-economy/ecommerce-law-reform/summary-adoption-e-commerce-legislation-worldwide)覆盖 195 个国家。代码中保留其[公开表格](https://storage.unctad.org/2026-cyberlaw_tracker/assets/data/data.csv)的隐私与网络犯罪两个维度、资料日期和文件 SHA-256。状态 `listed`、`draft`、`not_listed`、`no_data`、`outside_tracker` 只反映该份材料，均不能推断当地 AI 业务获准或豁免。更新目录时重新对照来源、更新摘要与复核日期，并跑目录和工作区接口测试。

专项资料区分法规、限定范围的指令、指南和政策。[欧盟 AI 法](https://eur-lex.europa.eu/eli/reg/2024/1689)须结合[实施时间表](https://digital-strategy.ec.europa.eu/en/policies/regulatory-framework-ai)和主体核定。适用[第 72 条](https://ai-act-service-desk.ec.europa.eu/en/ai-act/article-72)的高风险系统提供者，还需核对上市后监测计划与实施证据。中国公众生成式服务需分别核对[输入记录保护](https://www.cac.gov.cn/2023-07/13/c_1690898327029107.htm)和[生成内容标识](https://www.cac.gov.cn/2025-03/14/c_1743654684782215.htm)。[非盟战略](https://au.int/en/documents/20240809/continental-artificial-intelligence-strategy)与[东盟指南](https://asean.org/book/expanded-asean-guide-on-ai-governance-and-ethics-generative-ai/)单列为区域参考，不计作成员国专项法规。受[加纳央行指令附件 E](https://www.bog.gov.gh/wp-content/uploads/2020/06/Cyber-Information-Security-Directive-2026.pdf#page=115)约束的重大金融业务须另核客户侧留证要求。平台保持只接收结果，缺乏充分证据时不应宣称满足相关要求。

## 资料复核

本次 249 个国家及地区中，243 个有本地或共同适用的专项资料。其中 156 个收录法律或限定范围的指令，87 个有当地政策、项目资料或指南。其余 6 个都需补充当地资料，其中 1 个有区域参考，5 个尚无该类参考。18 个市场单列提案或咨询等动向（`developments`），可能与其他类别重叠。资料层级由 `sourceLevel` 区分。缺少当地材料的市场始终提示补充核查。`privacyAuthorityDirectory` 链接到 [EDPB 成员目录](https://www.edpb.europa.eu/about-edpb/our-members_en)，`policyNavigatorUrl` 指向 [OECD 政策资料](https://oecd.ai/en/dashboards/national)。UNCTAD 的文档索引覆盖 194 个市场，和状态表分别统计。索引计数代表待核对的线索，不能代替审阅原始文本、有效版本和属地适用性。

`readinessReportUrl` 单列 8 份联合国教科文组织的国别准备度资料，例如[柬埔寨评估](https://www.unesco.org/en/articles/cambodia-artificial-intelligence-readiness-assessment-report)和[古巴概况](https://www.unesco.org/ethics-ai/en/cuba)。这些资料不会消除当地法律来源缺口。复核按场景区分[亚美尼亚员工决策](https://www.arlis.am/hy/acts/205552)、[巴哈马保险机构工具使用](https://www.icb.gov.bs/wp-content/uploads/2026/05/Cybersecurity-Risk-Management-Guidelines-Final.pdf#page=24)、[法国自动化决策规则](https://www.legifrance.gouv.fr/loda/article_lc/LEGIARTI000037823131/2026-09-03)与[法国海外地区适用说明](https://www.cnil.fr/fr/loi-informatique-et-libertes-et-rgpd-ce-qui-change-pour-loutre-mer)。先判断具体场景和主体是否在范围内，再按主管机构最新文本复核。

复核任务按场景分组。收录的专项资料可能仅与政府表单、官方统计、特定行业、私人通信或软件授权有关。目录不提供任何市场的合规认证或自动上线许可。

- AF、AQ、BV、EH、ER、UM 暂缺足以作为当地专项参考的资料。系统同时通知负责人核实处理地点及管辖联系、复核人补足资料。目录保留当地索引空缺，不会将区域政策视为当地法。
- 已将[中非共和国第 24.001 号法律](https://acdd.gouv.cf/documents/loi-24-001-protection-donnees-personnelles.pdf)和[吉布提数字法典通过法](https://www.journalofficiel.dj/texte-juridique/loi-n019-an-23-9eme-l-portant-code-numerique/)与早期提案分开处理。后者还需取得法典正文以核对具体义务。[古巴第 149 号个人数据保护法](https://www.wipo.int/wipolex/es/legislation/details/21647)与国别准备度资料分别收录。
- 例如存在私人通信处理时，运维可核对[几内亚比绍宪法第 48 条](https://www.parlamento.gw/leis/constituicao/constituicao-da-republica)涉及的保密范围。政府上云或受监管外包业务可分别参考[冈比亚政府云政策](https://policies.gov.gm/d/b007fc10-80d2-11ef-b086-029254d29bb1#page=43)与[特克斯和凯科斯群岛信托监管规则](https://www.tcifsc.tc/assets/documents/16.11-Trust-Companies-Licensing-and-Supervision-Ord-20240516060750.pdf#page=74)。

- 负责人先判断受影响的业务。例如[澳大利亚自动化决定披露](https://www.oaic.gov.au/news/media-centre/new-ai-transparency-rule-gives-australians-greater-control-over-their-data)关注个人权益及程序的参与程度。[美国医疗信息云服务指引](https://www.hhs.gov/hipaa/for-professionals/faq/may-a-hipaa-covered-entity-or-business-associate-use-cloud-service-to-store-or-process-ephi/index.html)先核对机构和业务伙伴角色。
- 复核人按实际处理活动验证[基里巴斯自动化决定保障](https://www.mict.gov.ki/sites/default/files/publications/Data%20Protection%20Act%202025.pdf#page=11)、[土库曼斯坦本地存储及跨境条件](https://mejlis.gov.tm/single-law/66?lang=ru)、[孟加拉国个人数据分类及跨境处理](https://bdlaws.minlaw.gov.bd/act-print-1692.html)等。按适用范围检查真实运行、例外与补救渠道。对未生效条款、提案和准备度评估分别记录后续核查日期。

运维可在仓库根目录运行以下检查。系统处理客户数据时不主动联网核对法规。

- `python3 -B backend/tools/market_index.py --check-public` 只读取内置的四个 HTTPS 地址，核对目录映射、资料摘要与生成内容。拒绝跳转，不发送工作区信息，不写入代码。
- 隔离环境用 `python3 -B backend/tools/market_index.py /path/to/snapshots`，目录中放置经复核的 `m49.html`、`national.html`、`data.csv` 和 `document_links.json`。
- 出现变更先核对来源、增删及适用范围。经人工确认后再更新固定摘要和复核日期，使用本地快照配合 `--write` 生成索引，并复跑目录和工作区测试。工具不自动发布政策变更、授予权限或更新专项法律结论。
