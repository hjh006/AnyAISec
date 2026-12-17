# 自动扫描、采集与复核

最少需要客户确定两件事。第一，哪些来源和范围已经获准。第二，在哪个客户节点注入只读凭据。节点运行后会自行领取任务、处理数据、上报结果并处理短时失败。默认配置不会寻找未登记的服务器、尝试获取凭据、扩大授权或自动签署审查结论。

遇到待办时，先看[监听、复评和 AI 接入配置](automation-readiness.md)。其中包含按题号补充证据、批量配置租期、接收凭证登记和网关初始化的示例。

## 选择接入方式

| 要完成的工作 | 运行在客户环境的程序 | 默认行为 |
| --- | --- | --- |
| 观测模型、智能体和工具调用，抽检知识库 | [scarlet-ai-observer](ai-defense.md) | 接收 OTLP、事件或文件，按需对指定文本做本地抽样。网关主动控制默认仅监测 |
| 推送预警或同步 SIEM | [scarlet-ai-observer -relay](ai-defense.md#主动通知) | 单独配置订阅与接收端，接受后才确认，可选持续运行 |
| 识别数据库、目录和文件 | [scarlet-discovery-agent](discovery.md) | 每 15 秒询问平台。新建来源省略周期时每 15 分钟采集，已明确的周期和暂停状态优先 |
| 更新 PostgreSQL、OpenMetadata 或 CMDB 资产清单，观察飞书权限 | `scarlet-agent` | 每 15 分钟提交一次清单或权限结果 |
| 更新应用事实 | [scarlet-application-agent](scenario-data-automation.md) | 每分钟读取已批准的只读快照 |
| 盘点 AI 智能体 | [scarlet-ai-agent-inventory](ai-agent-kubernetes-inventory.md) | 指定固定客户 API 后每 15 分钟读取一个命名空间的完整清单 |
| 校验模型或数据集文件 | [scarlet-event-bridge](ai-artifact-scan.md#定时校验客户侧文件) | 独立登记文件、预期摘要和资产后，每 15 分钟流式校验。首次不符时创建 G03 检查 |
| 接收模型或数据集扫描发现 | [scarlet-event-bridge](ai-artifact-scan.md) | 指定固定客户 API 和制品绑定后每 15 分钟读取批准的扫描报告 |
| 复查已发布 AI 配置与到期证据 | [服务端巡检](ai-market-readiness.md) | 默认每 15 分钟执行，发布、网关变更及临近到期可提前检查 |

只有客户节点能连接数据源。SaaS 与自建平台使用相同的结果接口。连接串、服务账号、访问密钥、目录密钥、业务原文和扫描报告正文留在客户侧。数据源展示名、任务名和应用编号应使用不含业务信息的运维代号。部分旧任务已有明文库名或范围配置。新增任务建议使用下方登记引用，升级前逐一核对旧绑定。

## 最短接入流程

以只读 PostgreSQL 为例。客户节点通过密钥管理工具提供 `SCARLET_CATALOG_KEY_HEX` 和 `SCARLET_DISCOVERY_DSN`。每个来源使用独立、长期稳定的 32 字节随机目录密钥，以 64 位十六进制表示。连接使用可信证书和校验主机名的 TLS。以下命令里的库名和范围是客户侧示例值。

```sh
export SCARLET_DISCOVERY_PROVIDER=postgresql
export SCARLET_DISCOVERY_DATABASE=sample
export SCARLET_DISCOVERY_ALLOWED_SCOPES='["inventory"]'
export SCARLET_DISCOVERY_BINDING=private
scarlet-discovery-agent -registration
```

1. 上条命令只生成登记 JSON。工作区负责人用现有会话和同源 Origin 将输出原样提交到 `POST /api/v1/workspaces/{slug}/discovery/sources`。不要粘贴本地环境变量、真实库名、路径或连接串。
2. 将响应中一次性返回的令牌通过客户的密钥管理工具注入 `SCARLET_DISCOVERY_TOKEN`，并设置平台 HTTPS 源站 `SCARLET_URL`。轮换平台令牌时沿用原目录密钥。
3. 运行 `scarlet-discovery-agent -check-config` 离线检查格式，再运行 `scarlet-discovery-agent -check-ready` 核对平台任务、授权范围和已发布的规则。在线核对只提交空对象与专用认证头，无需连接业务库，不占用任务，不更新心跳。通过后用客户的进程管理器常驻运行 `scarlet-discovery-agent`。首次成功回执才能证明实际采集成功。`-once` 仅尝试领取一次，到期之前可能领不到任务。

文件来源改设 `SCARLET_DISCOVERY_PROVIDER=local_files`，用非敏感本地代号设置 `SCARLET_DISCOVERY_DATABASE`，用 `SCARLET_FILE_ROOT` 指定只读根目录。授权范围按根目录下的相对路径列出，`["."]` 代表整个指定目录，只在确实获准时使用。数据库、服务和目录的私有登记须使用同一套客户配置生成和解析。平台选取的范围只能是客户允许的子集。

### 客户接口与文件的启动检查

应用快照、Kubernetes 清单、扫描报告和本地制品校验支持相同的三步检查。先用 `-check-config` 检查本地参数，再用 `-check-ready` 确认来源有效、负责人仍有权限、相应资产或命名空间引用有效。最后用 `-once` 进行一次授权读取并检查回执。持续运行时去掉这些参数。

新版客户节点在每轮读取前向 `POST /api/v1/automation/feeds/preflight` 发送专用令牌、通道、必要的绑定引用和一次性随机编号。平台必须返回与本次请求对应的确认。预检失败会跳过该轮读取。先升级平台，再升级客户节点。预检不会读取业务接口、打开制品、领取任务或刷新心跳。撤销后服务端拒收尚未完成的结果。对已开始的本地读取，还需在客户侧停用进程或收回本地权限。

## 调整一项或多项计划

下列端点都在 `/api/v1/workspaces/{slug}` 下。需工作区会话，写入需负责人权限和同源 Origin。预览和提交均只接受列明的结构化参数。

| 请求 | 结果 |
| --- | --- |
| `GET /ai-security/market-readiness?markets=auto` | 自动合并已发布模型的处理地与负责人指定的[服务市场](ai-market-readiness.md#配置服务市场)。未识别的模型地区仍需核实 |
| `GET /automation/status` | 10 个通道的数量和处置建议、默认采集计划与单列的 AI 巡检。`attention` 汇总通道中的失效、失败、授权和覆盖不足数量，AI 巡检操作建议见 `aiMonitor.actions` |
| `GET /automation/artifacts?limit=100` | 查看每个有效来源的最近制品检查状态、上次成功扫描时间和发现数。`hasMore` 为真时用 `nextAfter` 继续查询 |
| `GET /discovery/sources?limit=50` | 逐源状态、修订、最近运行、时间和建议。出现 `hasMore` 后将 `nextAfter` 作为下一页的 `after`，每页最多 100 条 |
| `POST /discovery/automation/preview` | 发送 `{}` 可查看默认方案。可指定 `intervalMinutes` 和 `schedule`，返回接下来五次预计启动时间、首次重试和新鲜度提示 |
| `POST /discovery/automation/batch` | 指定 1 至 50 项 `id` 和 `revision`，只修改列明的参数。默认预览，`apply=true` 才保存 |
| `GET /discovery/sources/{id}/runs` | 查看触发原因、结果状态、覆盖限制、变更数量及文件轮次 |
| `PUT /assessments/{id}/refresh-policy` | 使用当前 `revision`、`refreshMode` 和 `refreshMinutes` 配置事实刷新 |

例如，把已选来源的运行时段限制在上海时间夜间，保留各自的采集频率和重试策略。

```json
{
  "targets": [{"id": 11, "revision": 2}, {"id": 18, "revision": 1}],
  "changes": {"window": {"timeZone": "Asia/Shanghai", "start": "22:00", "end": "06:00"}}
}
```

查看 `changed`、`restartsCycle`、`cancelsPending` 和每项 `plan`，在同一请求顶层添加 `"apply":true` 提交。版本不匹配或来源不可用时整批回滚。计划变化会更新来源修订并要求新观测。运行中、已排队或待续扫的任务默认受保护，可等本轮完成，或显式加 `"cancelPending":true` 取消旧批次并重排。明确暂停会立即撤销旧租约。值未变化时不修改修订，不重复记审计。该接口不接受库名、范围、服务名或凭据。这里只改变授权范围内的执行计划。

| 可选变更项 | 默认值与限制 |
| --- | --- |
| `enabled`、`intervalMinutes` | 新建默认开启，15 分钟，可设 1 至 1440 分钟。批量操作省略表示保持原值 |
| `window` | IANA 时区与本地 24 小时时分。支持跨午夜，结束时刻不含在内。明示 `clearWindow=true` 清除时段。手动任务也遵守时段 |
| `retry` | `automatic` 在短时故障后按约 1、2、4 分钟重试，前几次不晚于常规周期，持续失败降低频率。`interval` 保持客户周期 |
| `ruleChanges` | `automatic` 合并规则发布并安排复扫。`interval` 等下一周期，旧规则结果不作为当前证明 |
| `fileScan`、`fileBatches` | 仅文件来源。`incremental` 复用未变文件的内存识别结果，`full` 始终重新识别。`automatic` 约 30 秒后续批，`interval` 按客户周期续批 |

采集结果的有效时间是 60 分钟和三倍采集周期中的较大值。窄时段可能造成正常的空档，详见 `windowMayExceedFreshness`。扫描仍受目录项上限、文件大小、读取权限和格式支持限制。`changes` 中新增、更新、未变和未观察到是本次结果统计。缺项不会删除历史资产。`coverageLimited` 跨本轮文件批次保留，`partialFiles` 和 `unknownFiles` 仅统计本批。

## 资产清单和权限观察

负责人用 `POST /automation/jobs` 登记 `provider` 及非敏感 `source`，飞书任务提供已绑定目标的 `checkId`。设置 `SCARLET_AGENT_URL` 和专用 `SCARLET_AGENT_TOKEN`。PostgreSQL 和 OpenMetadata 资产清单还需要 `SCARLET_CATALOG_KEY_HEX`。

```sh
scarlet-agent -provider postgresql -source inventory-a -schema inventory -check-config
scarlet-agent -provider postgresql -source inventory-a -schema inventory -check-ready
scarlet-agent -provider postgresql -source inventory-a -schema inventory
scarlet-agent -provider openmetadata -source catalog-b -service sample
scarlet-agent -provider feishu
```

PostgreSQL 使用 `SCARLET_PG_DSN` 及显式 schema。OpenMetadata 使用 `SCARLET_OPENMETADATA_URL` 和 `SCARLET_OPENMETADATA_TOKEN`。飞书需要获准读取目标权限的自建应用，设置 `SCARLET_FEISHU_APP_ID`、`SCARLET_FEISHU_APP_SECRET`、`SCARLET_FEISHU_DOC_TOKEN` 和 `SCARLET_FEISHU_MEMBER_OPEN_ID`。客户节点自动续期应用令牌。短期 `SCARLET_FEISHU_ACCESS_TOKEN` 仅适用于 `-once`。可用 `-interval 30m` 调整清单周期。查看 `GET /automation/jobs/{job}/runs`，撤销使用 `DELETE /automation/jobs/{job}`。

`-check-config` 离线校验。`-check-ready` 仅向 `POST /api/v1/automation/runs/preflight` 发送任务令牌和绑定摘要，核对任务、发起人权限与来源代号，飞书核对登记目标。它不会建立业务连接或新增运行记录。新版 `scarlet-agent` 每轮采集前自动执行这项检查，旧平台需先升级。检查未通过时跳过读取。凭据被明确拒绝时需核对任务后重启，临时故障自动退避。上报时服务端在事务中再次校验。

## 定时读取 CMDB

1. 选择一个只返回已授权资产的只读 HTTPS 接口，并在客户节点配置 `SCARLET_CATALOG_KEY_HEX`。运行 `scarlet-agent -provider cmdb -source site-a -registration`。把输出的来源引用提交到 `POST /api/v1/workspaces/{slug}/automation/jobs`。平台不接收真实来源名称。
2. 将任务令牌放入 `SCARLET_AGENT_TOKEN`，设置 `SCARLET_AGENT_URL`。分别设置 `SCARLET_CMDB_API_URL` 和 `SCARLET_CMDB_API_TOKEN`。只读接口与平台必须使用不同的服务地址和令牌。只读接口不使用查询参数，不跟随重定向。
3. 先在下方运行命令末尾加 `-check-config` 和 `-check-ready` 分别检查，然后常驻运行。默认每 15 分钟获取一次，`-interval 30m` 可改成半小时，支持 1 分钟至 24 小时。`-once` 可做首次验收。

```sh
scarlet-agent -provider cmdb -source site-a
```

只读接口返回客户侧的版本 1 JSON。以下日期仅演示格式，`observedAt` 应为真实快照时间。每次 1 至 1000 项，单次读取上限 1 MiB，投影后上限 512 KiB。空清单、重复引用、相同字段重复出现、过期快照或来源错配不会被当作成功。

```json
{"version":1,"source":"site-a","observedAt":"2026-12-12T09:00:00Z","records":[{"kind":"application","sourceRef":"item-1","metadata":{"ownerTeam":"team-a","region":"CN"}}]}
```

`sourceRef` 使用稳定标识。`kind` 可用 `business`、`application`、`database`、`table` 或 `field`。节点本地处理真实引用、名称、团队与组织信息，平台仅接收目录别名、允许的分类属性和时间。平台保留两位大写地区代码。该任务不能指定其他资产的 `assetId`。人工关联流程见[目录导入](discovery.md#目录修订与cmdb)。

`createdCount` 和 `existingCount` 分别统计新增和已有资产，`cmdbUpdated` 是已有资产中发生变化的数量，`cmdbConflicts` 是本次与人工确认值不同的属性数，后两项为零时省略。重复快照不会新建目录修订，先变更后恢复的值会重新记录。冲突保留人工确认值并提示复核。不会因本轮缺项删除资产。快照应在 24 小时内，允许最多 5 分钟正向时钟偏差，晚到的旧快照不会覆盖更新的结果。

## 失败恢复和复核

先看 `GET /api/v1/workspaces/{slug}/automation/status`。`attention` 是十个通道需要关注的来源或任务总数，等于 `automaticRecovery` 与 `manualAttention` 之和。AI 配置巡检有独立的 `aiMonitor.actions`，不重复计数。

`actions` 按通道和原因分组，提供状态、建议处理人、中文建议及总数。`targetIds` 只列该通道内前 50 个平台数字编号，更多对象通过对应来源列表查询。智能体和网关的节点标识可能含客户命名，因此只显示汇总。建议处理人不改变任何实际权限。

| `role` | 如何处理 |
| --- | --- |
| `system` | 已排入重试的短期故障，`nextAttemptAt` 给出组内最早计划时间。第 4 次连续失败或计划逾期超过 3 分钟时转交运维检查 |
| `operator` | 核对节点、来源可用性、快照时间与覆盖范围。事件来源近期无记录时，先核实有无应上报的活动 |
| `owner` | 处理授权、范围、CMDB 人工值冲突或重新评估。权限和范围问题在首次识别时就提醒 |
| `reviewer` | 复核制品正信号与后续处置证据 |

重试提示取决于任务进程和客户节点保持在线。系统不会仅凭重试成功清除需要人工核实的处理项。第一次采集尚未到期、主动暂停和已经退役的权限执行来源不计入故障。

- 客户节点离线时平台不会接管数据库登录。缺少心跳、凭据失效、时段关闭、规则缺失及上游不新鲜分别处理。更换本地凭据后要让采集进程加载新环境。不要为连通性绕过 TLS。
- 新建评估默认使用 `automatic`。关联采集结果变化后会合并刷新，通常在 15 秒后进入待处理队列。固定周期选 `interval`，范围 5 至 43200 分钟。已有评估沿用原计划。已批准记录失效后，满足条件时会生成独立草稿，默认 7 天内办理。适用性、证据确认与独立复核仍由授权人员负责。
- 已配置的报告归档、事实刷新、租约回收和 AI 巡检按任务独立重试。连续失败从约 30 秒逐步退避至一小时。排查 `workerFailures`、`workerRetryAt`，结合原定时间确认恢复，单个失败不会回滚其他已完成任务。
- 未观察到事件、仅取得元数据或未收到扫描发现时，需检查实际覆盖范围。自动化不会替代授权、独立复核、客户现场验收或法律适用性判断。

## 迁移旧版 PostgreSQL 托管任务

适用于仍保留旧版托管连接的部署。迁移后客户节点读取授权的表目录，平台不再持有该任务的数据库连接与加密口令。既有任务编号、历史运行、检查绑定、检查证据和审计链均保留。平台没有把旧检查权限转给清单采集端。即使 `legacyAutoChecks` 或 `legacyAutoReports` 为真，资产清单也不能证明列权限、内容抽样或旧检查已重新执行。需要内容识别的来源按上面的发现流程接入，检查与报告的适用性另行复核。

1. 工作区负责人调用 `POST /api/v1/workspaces/{slug}/automation/jobs/{id}/customer-node`，发送 `{}` 预览。记下 `revision`、`source` 和 `intervalMinutes`。接口要求同源会话。任务已撤销、停用、仍在运行、有排队请求、所有者失权或有关联的未处置控制操作时，不执行迁移。
2. 在客户侧准备独立的目录密钥、只读 PostgreSQL 凭据与新的采集令牌。令牌格式为 `spl_` 后接 32 个随机字节的无填充 Base64URL 编码，由密钥管理工具生成并保存。使用预览返回的来源代号，设置 `SCARLET_PG_DSN`、`SCARLET_CATALOG_KEY_HEX`、`SCARLET_AGENT_URL`、`SCARLET_AGENT_TOKEN`，在客户环境验证只读连接。生产连接要求校验证书和主机名。
3. 用 `scarlet-agent -provider postgresql -schema inventory -source pg-inventory-1 -transfer-revision 3` 离线生成确认请求。示例中的模式名、来源代号及修订号要换成已批准的值。输出只有修订号、确认标志与新令牌的 SHA-256，提交到同一接口即执行不可逆的迁移。先按预览核对好所有客户节点。发生并发变更会被拒绝，勿盲目重复提交。
4. 客户侧按原间隔常驻运行清单采集器。示例为 `scarlet-agent -provider postgresql -schema inventory -source pg-inventory-1 -interval 5m`。在 `GET /automation/status` 的 `inventory` 通道核对最新上报。旧运行在 `GET /automation/jobs/{id}/runs` 中查询。停机时可用原来的客户侧密钥重启，不能用原托管凭据向平台上报。

部署管理员也可在平台数据库所在环境使用 `scarlet-server -mode transfer-inventory -inventory-workspace local -inventory-job 1` 预演。核对结果后将上述请求中的摘要单独注入 `SCARLET_INVENTORY_TOKEN_DIGEST`，追加 `-inventory-revision 3 -apply-inventory` 执行。管理员命令以系统身份追加审计事件。应用接口记录实际操作的工作区负责人。仅本机 Docker 样例附加 `-local-docker`，不要在生产上启用本机明文模式。

迁移成功后，绑定旧连接的权限来源保留平台编号并归入 `paused`。原执行器再次请求 `POST /api/v1/operations/control/claim` 时，服务端核对工作区、专用令牌、已迁移任务、已移除的范围与未完成的操作。全部符合时仅返回 `{"command":null,"retired":true}`。新执行器收到后停止轮询并等待进程管理器关闭，`-once` 模式直接退出。旧版忽略该标志，需停用对应的旧执行器。保留执行日志和配套密钥以便审计。单纯的范围不匹配仍报冲突。网络失败时执行器在 2 到 30 秒内退避重试。

本地样例可用 `node docker/discovery-sample/prepare.mjs --inventory pg-inventory-1 5` 向现有、已忽略的 `.env.scarlet-integrations` 文件补齐独立凭据。重复运行不重置已有密钥。`compose.inventory-agent.yaml` 只让采集端连接既有样例网络，锁定 `sample-db:5432` 的 `scarlet_sample` 数据库及 `inventory` 范围，不发布端口。四个演示发现节点需要共用已批准的非敏感规则配置时，可在各自的本机局部配置中设置 `SCARLET_SAMPLE_DISCOVERY_RULES`。真实业务规则应独立挂载在客户节点。
