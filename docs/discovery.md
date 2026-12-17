# 多数据源发现、识别规则与统一目录

赤翎的 DDLC/DAI 切片由客户侧 `discovery-agent`、平台任务、版本化识别规则与统一目录组成。多源任务在“数据发现”页配置，无需向平台提交数据库连接凭据。

## 接入与权限边界

1. 先在客户节点按[自动接入说明](automation.md)配置提供方、授权范围和独立目录密钥。`-registration` 离线生成只含引用的登记对象，库、服务和范围分别使用 `dbref-`、`svcref-` 和 `scoperef-`。工作区负责人使用现有登录会话登记。未指定周期的新任务默认启用，每 15 分钟一次。
2. 在客户环境注入一次显示的 `SCARLET_DISCOVERY_TOKEN` 和平台源站 `SCARLET_URL`。连接由 `SCARLET_DISCOVERY_DSN`、`SCARLET_FILE_ROOT` 或 OpenMetadata 专用地址和令牌提供。客户目录密钥 `SCARLET_CATALOG_KEY_HEX` 须独立保存，令牌轮换不更换目录密钥。将 `SCARLET_DISCOVERY_BINDING` 设为 `private` 可拒绝旧版明文绑定。
3. 执行 `scarlet-discovery-agent -check-config` 核对本地参数，再用 `scarlet-discovery-agent -check-ready` 核对平台授权和当前规则版本。后者凭任务令牌向 `POST /api/v1/discovery-agent/results/preflight` 发送空对象，不读取业务源、不推进心跳或任务时间。`scarlet-discovery-agent` 默认每 15 秒领取到期任务。生产要求验证服务器证书和主机名。仅字面回环测试可显式使用 `-allow-insecure-loopback`。`-once` 只检查一次待领任务。
4. 连接测试会执行只读发现并记录覆盖，不更新目录。立即采集和自动采集均受窗口和租约约束。成功测试不能延长过期观测。上报遇到短时网络或服务故障时，在内存中复用同一份结果和任务标识，累计最多 40 秒、三次请求。明确拒绝、过期租约和无效回执不重发，平台指定等待时间时按指示延迟轮询。任务超时由服务端独立回收，下一次重试仍需持有当前授权。
5. 负责人可以改变计划、暂停或轮换令牌。轮换撤销旧令牌和在途租约，来源修订后按新范围重采，原创建人失去负责人权限后不能继续接收对应结果。客户节点的本地范围始终优先。多源调整使用[批量预览和提交](automation.md#调整一项或多项计划)。

客户侧日志只记录数字来源编号、通用状态码、数量和复用次数。旧配置如含真实目录名和业务标签，需先在客户侧完成引用登记和下游关联核对，再停用原任务。观察数据、目录指纹和登记引用用途不同，任何一项都不能替代来源授权。

## 客户侧结果和目录引用

采集器使用 `/api/v1/discovery-agent/results/claim` 领取任务，通过 `/api/v1/discovery-agent/results` 回传范围内的结果。平台保留任务已有的库和授权范围、表与字段的不透明引用、类别、命中和扫描数量、约束范围内的状态码，以及可见权限条数。权限主体、授权语句、注释、关联描述、值指纹、文件内容摘要和单元格位置仅在客户侧处理。失败回执只含错误码。CMDB 清单可用 `scarlet-collector -provider cmdb -source <本地来源别名>` 从标准输入转换为版本 2 的导入结果。

若要在数据流图中关联 OTLP 观察与目录表，请在客户侧的 `scarlet-gateway-log -otlp-listen` 中配置 `SCARLET_OTLP_CATALOG_SCOPES`。值为 JSON 数组，例如 `[{"sourceId":12,"revision":3,"provider":"postgresql","system":"postgresql","source":"inventory-reader","database":"inventory","schema":"public"}]`。其中 ID、修订和接入方式对应已登记的发现任务，其余三个来源标识精确匹配本地 trace；同时注入与该目录采集端相同的 `SCARLET_CATALOG_KEY_HEX`，链路自身的 `SCARLET_OTLP_PRIVACY_KEY` 仍可独立轮换。对使用独立目录密钥的来源分别运行接收器。命中配置后，链路结果携带来源 ID、修订和带密钥的表引用。缺少映射时标记 `catalog_mapping_missing`，目录修订不匹配、采集失效或表离开当前范围时，图中保留未匹配状态。源端 SQL 和属性内容始终在客户环境处理。

`scarlet-result-projector -kind <类型>` 从客户侧标准输入接收 OpenAPI 文档（`openapi_scan`）、规则校准输入（`rule_calibration`）或分类样本（`classification_training`、`classification_evaluation`）。标准输出仅包含统一结果信封，可直接传入来源已绑定的 `scarlet-ai-security-receipts`。

浏览器字段标注可在客户机器运行 `scarlet-result-projector -kind browser_annotation -asset-id 123`。从标准输入传入与扩展本地采集格式一致的版本 1 JSON，输出包含随机页面代号、字段槽号、元素类型和分类。首次投影后保留结果可供重试，重新投影同一份标注时可用 `-page-ref` 沿用代号。工作区负责人或操作员将结果提交到 `POST /api/v1/workspaces/{slug}/browser-annotations/results`。如有已登记的 OpenAPI 扫描，加 `-scan-id` 并将结果提交到同路径下的 `/match` 查询同类别候选。默认每页至多 1000 条，可用 `limit` 缩小页长；`hasMore` 为 true 时，将 `nextCursor` 作为下一次的 `after`，并提交相同的扫描、资产和所选字段。人工确认后可在对应字段填入返回的 `apiFieldSlot` 并保存。旧版浏览器页面仍使用已停用的原文保存与匹配入口，客户侧投影用于本次接入。

## 适配器能力和验收范围

下表描述客户侧可以读取和检测的内容。跨环境提交统一按上述结果边界投影。

| 接入方式 | 深元数据 | 内容识别 | 权限 | 血缘 | 验证证据 |
| --- | --- | --- | --- | --- | --- |
| PostgreSQL 原生 | schema、表、字段、类型、注释、约束、可见ACL、RLS范围 | 只读快照内的源内格式聚合和客户侧抽样、片段与分布检查 | 现有可见授权，受账号范围限制 | 未采集，unknown | PostgreSQL18、SCRAM只读角色，真实样本验证 |
| MySQL / MariaDB 原生 | 数据库、表、字段、类型、注释、可空性、约束 | 原值、片段、分布及客户自定义规则，样本不出客户环境 | 当前账号SHOW GRANTS；不等于全体主体有效权限。MariaDB认证条款从授权字符串移除 | 未采集，unknown | MySQL8.4与MariaDB11.8真实Docker验证；使用同一标准驱动与独立样本入口 |
| TiDB 原生 | 数据库、表、字段、类型、注释、约束，可按表名限定 | 同一客户侧聚合规则，样本留在客户环境 | 当前账号可见授权，应使用仅有 `SELECT` 权限的独立账号 | 未采集，unknown | TiDB 8.5.7 隔离真实实例验证 TLS、表范围及汇总；普通 MySQL 目标拒绝作为 TiDB 采集 |
| MongoDB 原生 | 集合、JSON Schema validator声明字段及说明、受限文档字段路径、类型 | 客户侧抽取受限文档，检查嵌套路径值及分布，跳过数组元素 | 未采集源ACL，unknown | 未采集，unknown | MongoDB 8.0 真实合成库，覆盖只读角色、嵌套对象、词典命中及 TLS 副本集种子连接 |
| OpenMetadata 深目录 | service/database/schema/table/column、嵌套字段、注释、标签、约束 | 不读取源数据值，标签与元数据规则仅为候选 | 源数据库ACL unknown；OpenMetadata owners不当作源ACL | `/v1/lineage/table/{id}` 一跳边，权限拒绝记unknown | 真实OpenMetadata2.0.7与官方PostgreSQL采集工作流已联调；新增源表/视图自动同步、真实401使旧批次失效、目录证据及报告通过；其他源系统仍须分别验收 |
| 本地文件 `local_files` | 匿名文件资产、格式、大小、修改时间、识别计数 | TXT/CSV/JSON/JSONL、XLSX 静态值、DOCX 主文档与 PPTX 文字；显式本地Poppler PDF文本层、Tesseract图片OCR | 不推定文件有效ACL，unknown | 不推定业务血缘，unknown | 真实本地提取、隔离PostgreSQL资产/候选/指纹查询；原名、路径及正文不上送，格式和预算边界见[文件与指纹说明](file-content-and-value-evidence.md) |

客户已有 OpenMetadata 时，可通过同一深元数据适配链路接入 SQL Server、Oracle、DB2、Hive、ClickHouse、Snowflake、BigQuery 等来源。来源配置允许填写 OpenMetadata 实际使用的数据库服务类型，例如 `SQLite`、`DynamoDB`、`Cassandra`、`Couchbase`、`Doris` 或 `StarRocks`。平台严格绑定 service/database/schema，并核对每张返回表的 `serviceType`，缺失或矛盾时拒绝该批次。该方式的覆盖取决于客户使用的 OpenMetadata 版本和实际采集结果。源数据库权限及内容值保持未知，必须分别验收。服务类型见 [OpenMetadata databaseService schema](https://github.com/open-metadata/OpenMetadata/blob/main/openmetadata-spec/src/main/resources/json/schema/entity/services/databaseService.json)。

列式和分析数据库可选择 `Clickhouse`、`Doris`、`StarRocks`、`Databend`、`Clickzetta` 等服务类型。已用合成目录响应核对这些服务类型的表、字段和服务类型不匹配拒绝。客户侧仍须使用自己的 OpenMetadata 版本和授权账号核对服务、库、schema 与实际覆盖。OceanBase、openGauss、GaussDB、达梦、人大金仓和 TDengine 需按实际版本确认兼容协议或目录连接器及读权限。

TiDB 来源在「接入方式」选 MySQL，在「数据库产品」选 TiDB。客户侧需更新采集器，沿用 `SCARLET_DISCOVERY_DSN`，填写指定库的 MySQL 协议 DSN 和可验证 TLS 配置。授权范围填写表名；留空时按账号可见范围采集。采集器在同一连接核验 `TIDB_VERSION()`，发出的采集语句限于读取。只读权限由源端账号授权落实。 [TiDB 只读事务兼容说明](https://docs.pingcap.com/tidb/stable/sql-statement-start-transaction/)

## 抽样与交叉验证

每轮最多 100 张表、合计 10,000 个字段，单表最多 1,000 个字段。客户节点先分析表名、表注释、字段名和字段注释，再结合授权范围内实际读取的值。平台只收到有限的信号来源代码、策略引用、命中与检查计数和覆盖情况，无法从页面查看原始片段。

- PostgreSQL、MySQL、MariaDB 和 TiDB 的扩展原值检查覆盖前 10 张表，每表最多 200 行、16 个可读取字段。宽表会沿列序分散选择已知和未知字段，最多为无名称线索的列预留 4 个位置。每个值取前 256 个字符匹配，额外的第 257 个字符只用于判断截断边界。自定义内容规则沿用 256 字节的完整值限制。MySQL 和 MariaDB 采用只读事务。
- PostgreSQL 还会在同一只读快照中执行源内基础格式统计。对同一列的同一策略只保留一组计数，取命中条数较多的结果。命中条数相同时优先显示客户侧抽样，能区分完整值和片段，并剔除空串及纯空白。仅有源内聚合或其命中更多时保留源内口径，分母为非 NULL 数，含空串。
- MongoDB 对前 10 个集合各读取最多 200 个文档，使用声明和实际观测的标量路径，最多 8 层，不展开数组。OpenMetadata 只使用目录元数据。
- 本地目录每批最多 100 个文件，每个文件最多检查 200 个内容单元。CSV 表头、JSON 键和文件名仅在本地参与匹配。详见[文件内容识别](file-content-and-value-evidence.md)。
- 格式检查包括完整值及正文中的片段，相同规则在一条记录内重复命中只计一次。内置策略可归一化全角字母、数字和常见标点，自定义词典和正则保留原值。24 项正文键值策略可从备注、日志和 JSON 字符串中同时检查明确的标签和值。例如 `诊断结果: 肺炎` 是一条正文线索，不能代替独立的字段注释或整列分布。分布证据要求同列至少 3 个不同值命中且占比至少 60%。能相互印证的元数据与内容必须来自同一字段。文件名和表名不能作为具体字段的语义证明。

采样属于有限的前缀检查，结果不能推断未读取行、未覆盖表或人员数量。一次未命中不会降低现有等级。抽样限制和读取失败见 `coverage`、`warnings`。未采样、零个非空样本、已采样但未命中应分别理解。

### MongoDB 托管实例与客户侧副本集

客户侧的 `SCARLET_DISCOVERY_DSN` 接受单主机、多个种子主机和 DNS SRV 地址。连接串路径须写明任务中的数据库，身份验证库可单独指定 `authSource`。常见 Atlas URI 的 `appName`、`w=majority` 和 `retryWrites` 选项可以保留。采集器会关闭可重试写入。专用 DNS 和数据库节点都必须在运行采集器的网络内可达。

```text
mongodb://reader:<密码>@mongo-a.example.net:27017,mongo-b.example.net:27017/inventory?authSource=admin&replicaSet=prod&tlsCAFile=%2Fetc%2Fscarlet%2Fprivate-ca.pem
mongodb+srv://reader:<密码>@cluster.example.net/inventory?retryWrites=true&w=majority&appName=Scarlet
```

生产连接逐节点校验证书链和主机名，使用 TLS 1.2 或更新版本。私有 CA 可通过 `tlsCAFile` 指向采集机上的 PEM 文件，路径按 URI 规则编码。现有明文开发选项固定到已配置的单个样例节点。MongoDB 8.0 合成副本集已验证私有 CA、多个种子、受控 DNS SRV/TXT 解析及主机名不匹配拒绝。实际客户 DNS 和托管集群仍需联调。 [MongoDB 连接串格式](https://www.mongodb.com/docs/manual/reference/connection-string-formats/) · [MongoDB Go 驱动 TLS](https://www.mongodb.com/docs/drivers/go/current/security/tls/)

## 识别规则和分类

owner/operator 可向 `POST /api/v1/workspaces/{slug}/discovery/rules/references` 登记规则的 key、version、kind、target、category 和 status。自定义规则实际匹配内容通过客户侧 `SCARLET_DISCOVERY_RULES` 注入，例如 `{"customer.project@1":{"dictionary":["synthetic-example"]}}`。关键词和 RE2 正则使用 `expression`。也可用 `SCARLET_DISCOVERY_RULES_FILE` 指向客户侧机密管理器提供的 JSON 只读挂载文件，宜使用内存卷。只选环境变量或文件一种，文件需要绝对路径，最大 1 MiB。节点在每次任务开始时重读，建议原子替换，并用新版本号发布有语义变化的规则。拒绝重复键、未知参数和内置规则覆盖。若客户节点缺少当前版本，采集任务报告失败，修复后会按退避计划重试。草稿不会下发；发布替换同标识的上一发布版本，旧版本与规则命中证据保留。每项命中保存规则标识、版本、方法、匹配数、扫描数、库表字段范围、来源批次与覆盖，结果协议无原值字段。负向结果只表示本次样本未匹配。

本版内置 350 项策略，包含元数据、格式和分布三类。`-check-ready` 可核对节点与平台所使用的规则引用。扩展策略集需要配套版本的采集器，升级后请重新执行发现任务。按工作区默认或资产已选标准处理，自动判定只上调有依据的数据属性与内部级别，不覆盖人工结论。重要、核心等法定类别需独立取证。自定义规则作为候选。详见[自动识别和分级](classification-workbench.md#自动识别和分级)。

## 目录、修订与CMDB

数据库、表、字段与 CMDB 的业务、应用共用 `plume.assets.id`。目录记录来源引用、父引用、当前批次与修订。业务归属、应用、责任团队、组织和保留规则使用别名。地区可用两位大写代码。共享对象及业务说明原文留在客户侧。历史每次最多读取 50 项。

推荐使用[定时 CMDB 接入](automation.md#定时读取-cmdb)。需要单次手工补充时，以下示例仅供客户本地输入，不可原样上传。

```json
{"version":1,"source":"enterprise-cmdb","records":[{"sourceRef":"item-1","kind":"application","metadata":{"ownerTeam":"team-a","region":"CN"}}]}
```

客户侧将版本 1 清单从标准输入传入 `scarlet-collector -provider cmdb -source enterprise-cmdb`，通过 `SCARLET_CATALOG_KEY_HEX` 注入本地目录密钥。只有经过该命令生成的版本 2 结果可由有权限的成员提交到 `POST /api/v1/workspaces/{slug}/catalog/cmdb`。手动导入按工作区、来源引用、批次摘要去重。相同批次不同内容会冲突。`sourceRef` 使用稳定源标识。仅受权人工导入允许用已有 `assetId` 关联同工作区资产。自动任务限于本来源，不接受指定平台资产。已人工确认的不同值会进入冲突列表。

`CurrentCatalogFlowTargets`/事务内 `readCatalogFlowTargets` 只返回同工作区、启用来源、当前配置修订、最新collect成功批次且仍在新鲜度窗口内的真实表。窗口为计划周期3倍且至少60分钟。测试成功批次不替换目录；连接测试失败或失败collect、漏表、来源修订、暂停或超时过期会失去精确匹配。helper在调用方的repeatable-read事务中读取，报告与图可以保持同一数据库快照。

## 本地合成样本

可在项目根目录执行 `docker/discovery-sample/verify-recognition.sh`，也可追加来源名，仅验证指定的一个或多个来源，例如 `docker/discovery-sample/verify-recognition.sh postgresql mongodb`。该脚本使用 Bash、OpenSSL、Go 和 Docker，本机需已有对应镜像 `postgres:18.6-alpine`、`mysql:8.4`、`mariadb:11.8`、`pingcap/tidb:v8.5.7`、`mongo:8.0`。TiDB 测试也会使用 MySQL 镜像内的客户端。

脚本按顺序为每种来源建立临时容器、随机本机端口、只读采集账号和 5 条合成记录，结束后移除本次创建的容器。两列诊疗数据相同，均命中 3/4，仅 SQL 注释或 MongoDB 键名能为对应列提供印证。测试同时检查空白值、NULL、完整与掩码邮箱、重复手机号、截断边界、正文中的日期和投影后的数据最小化。它独立于下述两行样例库，运行时无需现存业务连接。

MySQL、MariaDB 和 MongoDB 都使用独立项目中的合成数据。下列叠加配置移除原样例文件中的三个回环端口，只在 Docker 网络中提供服务。保留原有具名卷，使用客户自己保管的本地样例配置文件。

```sh
docker compose --env-file .env.scarlet-discovery -f docker/compose.discovery-sample.yaml -f docker/compose.discovery-internal.yaml up -d --wait mysql mariadb mongodb
```

Go测试使用客户环境变量 `SCARLET_MYSQL_TEST_DSN`、`SCARLET_MARIADB_TEST_DSN`、`SCARLET_MONGO_TEST_DSN`、`SCARLET_DISCOVERY_PG_TEST_DSN`；持久化测试用独立 `PLUME_STORE_TEST_DSN`。运行 `go test -race -p 1 ./internal/collector ./internal/store -run 'TestDiscovery|TestCatalogDiscovery' -count=1 -v`。不得把DSN明文提交到仓库。

原生 `*Live` 测试仅应指向合成样例库：MySQL、MariaDB、MongoDB使用 `discovery_sample`，PostgreSQL使用 `discovery_test` 数据库及 `catalog_sample` schema。四个测试需要各自真实服务和只读账号；缺少环境变量时的 `SKIP` 不表示已验证。宿主机明文开发连接必须使用字面回环地址，不能将任意容器名或私网地址当作回环连接。

`TestDiscoveryLocalDockerRealFixtures` 是另外的固定网络边界测试，需要在专用样例Docker网络内运行，并显式设置 `SCARLET_DISCOVERY_DOCKER_LIVE=1`。服务名及端口必须是 `mysql:3306`、`mariadb:3306`、`mongodb:27017`，且均绑定 `discovery_sample`；使用前先启动真实样例数据库，只有采集侧车在线不足以满足前提。该测试的MongoDB变量是 `SCARLET_MONGODB_TEST_DSN`，与原生 `TestDiscoveryMongoLive` 使用的 `SCARLET_MONGO_TEST_DSN` 不同；两者均须按各自运行环境配置。容器内固定名称的DSN不能直接用于宿主机的回环Live测试。隔离测试结束后清理新建容器及卷，不停止其他项目或共用服务。

`TestDiscoveryOpenMetadataLiveMetadataCoverage` 需要已经由官方连接器采集的真实合成目录。设置 `SCARLET_OPENMETADATA_TEST_URL` 为实际API基址（本地示例 `http://127.0.0.1:8585/api`），并通过受保护环境注入 `SCARLET_OPENMETADATA_TEST_TOKEN`。令牌应属于受限元数据只读身份；测试还会确认读取服务连接资源返回403，不能用管理员令牌代替。服务、表、字段与约束的准备方式见[OpenMetadata接入](openmetadata-live.md)。

官方依据：[Go MySQL driver](https://pkg.go.dev/github.com/go-sql-driver/mysql)、[MongoDB Go Driver](https://www.mongodb.com/docs/drivers/go/current/get-started/)、[OpenMetadata Table schema](https://github.com/open-metadata/OpenMetadata/blob/main/openmetadata-spec/src/main/resources/json/schema/entity/data/table.json)、[Lineage schema](https://github.com/open-metadata/OpenMetadata/blob/main/openmetadata-spec/src/main/resources/json/schema/type/entityLineage.json)、[Table API Resource](https://github.com/open-metadata/OpenMetadata/blob/main/openmetadata-service/src/main/java/org/openmetadata/service/resources/databases/TableResource.java)。

## 与数据流、检查和报告的绑定

多源真实库表进入数据流图；匹配键包含数据库系统、来源、数据库、schema与表，SQL Server/Oracle/DB2的标准系统别名归一，MySQL/MariaDB的数据库与同名schema视为同一命名空间。MySQL与MariaDB仍是不同系统；MongoDB使用空schema。源类型相同、别名相同但存在两个资产身份时标记ambiguous，不生成精确表边；不同系统同名不能误连。详情可核对字段候选、采用标准和有限采集范围。

每次成功collect保存不可变分类评估，含来源配置修订、运行、资产/人工分类修订、标准完整规则、客户识别规则、命中计数和缺条件，并为表创建G02检查。证据按同事实及检查周期去重。只有人工确认后重新领取任务得到的新的正向源端统计相容，且当前来源、规则、标准和采集范围仍有效时，才允许提交与独立复核。来源失败、漏表、配置修订、在途任务领取后的人工改判、规则替换或内容权限/读取缺口会使旧证据失效。手工登记的retest不能替代新来源复测；整改后须重新采集，自动生成相应retest。已验证检查后出现更高的数据属性冲突会创建关联上一检查的新周期，原人工判定与历史报告均保留。

工作区合规报告在同一repeatable-read快照中列出来源状态与检查采用的不可变目录评估。每项有check/evidence/assessment/source/run引用和当前有效标记；报告归档后随JSON冻结。来源未知权限不会被展示成通过权限审计；G02仅核验其可观察分类范围，不自动认定重要或核心数据。

同一个来源的provider不可修改，避免旧目录身份混用不同驱动。迁移到其他provider应新建来源，旧来源暂停后其精确关联即失效。

统一报告还冻结运行时发现采用的策略版本、实际统计窗口、请求/信号分母和缺口，策略后续编辑不会改写旧发现采用的策略。与列明检查关联的处置、审批/回执和来源安全事件，以及关联活动的最近专项评估引用分别列示；applied只是来源回执，不替代来源复测及独立复核。HTML导出对来源、规则、批注等动态文字进行转义，JSON保留结构化引用。

## 本地Docker持续采集

`compose.discovery-agents.yaml` 可叠加到根项目Compose中。先独立启动 `docker/compose.discovery-sample.yaml` 样例项目，再启动三个侧车：`discovery-mysql-agent`、`discovery-mariadb-agent`、`discovery-mongodb-agent`。它们同时加入根默认网络和既有外部网络 `scarlet-discovery-sample_default`，不新增数据库端口或改动数据库数据。应用镜像须包含 `scarlet-discovery-agent`。

将平台创建的三个任务令牌和客户侧连接字符串写入被忽略、权限受控的env文件，使用以下变量：`SCARLET_DISCOVERY_MYSQL_TOKEN` / `SCARLET_DISCOVERY_MYSQL_DSN`、`SCARLET_DISCOVERY_MARIADB_TOKEN` / `SCARLET_DISCOVERY_MARIADB_DSN`、`SCARLET_DISCOVERY_MONGODB_TOKEN` / `SCARLET_DISCOVERY_MONGODB_DSN`。MySQL/MariaDB的DSN使用 `mysql:3306` / `mariadb:3306` 和 `discovery_sample`；MongoDB使用 `mongodb:27017/discovery_sample`、`authSource=discovery_sample`。凭据不写进Compose文件。

已有三个样例令牌和 DSN 时，运行下列命令补齐独立目录密钥并启动采集。准备命令不替换已有密钥，发现错误格式会停止。请先确认本地镜像包含对应版本的后端程序。

```sh
node docker/discovery-sample/prepare.mjs
docker compose --env-file .env.scarlet-local --env-file .env.scarlet-integrations -f compose.local.yaml -f compose.discovery-agents.yaml up -d --no-build --no-deps discovery-mysql-agent discovery-mariadb-agent discovery-mongodb-agent
```

显式 `-local-docker` 模式仅允许平台 `http://app:8080`、上述三个固定服务及 `sample-db:5432/scarlet_sample` 的PostgreSQL样例；OpenMetadata另仅允许固定 `http://openmetadata:8585[/api]`，绑定PostgreSQL类型、`scarlet_sample`数据库和`inventory`范围。拒绝任意私网、公网地址、其他端口、路径及数据库。该模式可用2秒轮询；生产仍要求验证TLS证书和主机名，原回环开发选项不扩展为任意私网明文。侧车设置 `restart: unless-stopped`，不依赖Mac终端会话持续存在。

OpenMetadata服务、官方CLI采集、独立读写账号及验证步骤见[OpenMetadata接入](openmetadata-live.md)。当前连接器提供目录元数据，不采集内容识别统计和完整源ACL；G02会记录缺口，不能仅凭元数据标签判定内容分类核验通过。部署后应使用实际授权账号核对目录范围、权限缺项、来源失效及新采集结果。

首页“已配置来源”按配置渠道计数：非撤销自动任务、运行时来源、全部发现任务（包括暂停）及非撤销运营来源。来源最多预览6项，显示最近记录状态；不表示实时连通、成功覆盖或去重物理系统数。

## CI 样例运行器兼容性

原生采集CI使用独立的Ubuntu22.04运行器验证三个真实数据库容器。MongoDB8.0对内核兼容性有要求；参考[MongoDB上游问题](https://jira.mongodb.org/browse/SERVER-121912)和[GitHub运行器清单](https://github.com/actions/runner-images/blob/main/images/ubuntu/Ubuntu2204-Readme.md)，该任务采用6.8内核运行器。此选择仅限该测试任务；上游版本修复与运行器退役前需再次验证迁移。
