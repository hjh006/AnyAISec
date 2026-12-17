# 赤翎 AI 防护中心

工作区首页以 AI 安全、AI 数据安全为主。先核对采集范围，再调查预警，最后决定要不要限制新的网关请求。默认仅监测，既有网关拒绝策略继续生效。侧栏顶部依次是「工作区概览」「自动化中心」「防护中心」。原有深链接继续可用。

## 选择接入路径

| 客户现场 | 首选路径 | 需要的授权 | 能执行的动作 |
| --- | --- | --- | --- |
| 应用可经赤翎网关请求模型、工具或知识库 | 受控网关、策略与执行回执 | 受控应用凭据、策略、模型路由 | 请求拒绝、输出拦截、临时隔离。兼容的文本路径可选自动脱敏和复检 |
| 已有 OTel Collector 或智能体埋点 | 本地采集器接收 OTLP Trace / Log | 来源密钥、独立接收密钥 | 预警、跨环节关联、调查 |
| 应用日志、模型响应、SIEM 检测发现 | HTTP 事件接口、JSONL 文件或 CloudEvents 批次 | 来源密钥、文件或接收权限 | 预警、按来源聚合，区分第三方报告拒绝与网关阻断 |
| 检索前的知识库 | 在客户侧只读抽检文档 | 独立只读密钥、一个集合和指定文本字段 | 数据分级线索、存量风险预警 |
| 数据库、文件、终端、浏览器、运行时、技能文件 | 使用既有数据发现、终端、应用和事件桥通道 | 按通道配置最小权限 | 按通道能力执行。本页也接收采集失败、端侧变更等预警 |
| 外部告警运营 | 独立订阅方拉取 CloudEvents | 只读告警订阅密钥 | 同步与接收确认，无权操作凭据 |

观测节点只上报受限字段。内容抽样、来源密钥、网关处置必须分别授权。没有流量经过实际执行点时，赤翎只能观测已接入的信号。来源在线只证明最近有心跳。未命中、缺少文本和抽样受限是不同状态。

## 安装与验证

1. 部署平台前备份数据库，按版本顺序迁移，包括 `117_ai_defense.sql`、`118_ai_alert_delivery.sql`、`119_ai_observer_pages.sql`、`120_ai_observer_value_links.sql` 和 `121_ai_defense_counters.sql`。更新平台及网关执行节点，确认正常请求和已有拒绝策略，初期保留「仅监测」。
2. 在「防护中心 → 采集接入」选择操作系统及架构。发布包支持 Linux、macOS 和 Windows 的 amd64、arm64。下载归档与 `scarlet-ai-observer-sha256.txt`，用可信发布渠道的摘要核对所选文件，解压到受控目录。源码构建可在 `backend` 目录运行 `go build -trimpath -o scarlet-ai-observer ./cmd/ai-observer`。Windows 示例将 `./scarlet-ai-observer` 替换为 `.\scarlet-ai-observer.exe`。
3. 工作区负责人为每个环境和来源创建独立授权。把一次性来源密钥注入客户机器的 `SCARLET_AI_OBSERVER_TOKEN`，勿写进命令、仓库或日志。以下地址、集合和字段都需要替换为已授权值。
4. 先核对平台授权。此步骤不会读取客户接口，也不会创建业务事件。生产环境使用 HTTPS。仅在本机调试时可显式允许回环 IP 的 HTTP。

```sh
./scarlet-ai-observer -url https://security.example.org -check-ready
```

### 持续监听

另设至少 32 个可见 ASCII 字符的高熵入口密钥 `SCARLET_AI_INGRESS_TOKEN`，避免与来源密钥复用。应用请求通过 HTTP `Authorization: Bearer <入口密钥>` 或 gRPC `authorization` 元数据传递该凭据。远程监听必须同时配置 `-tls-cert`、`-tls-key` 和 `-client-ca`，双向 TLS 和入口密钥都要校验。请将监听器放在受控网络中。

```sh
./scarlet-ai-observer -url https://security.example.org \
  -listen 127.0.0.1:4318 -grpc-listen 127.0.0.1:4317
```

| 协议 | 入口 | 范围 |
| --- | --- | --- |
| OTLP/HTTP | `POST /v1/traces`、`POST /v1/logs` | Protobuf 二进制或 OTLP JSON，支持 gzip、部分成功、无关记录跳过 |
| OTLP/gRPC | TraceService.Export、LogsService.Export | 二进制、gzip、部分成功，需显式开启 |
| 事件 | `POST /v1/events` | `application/json`、`application/x-ndjson`、结构化 CloudEvents 1.0 单条或批次、`text/event-stream` 单条完整响应 |
| 文件 | `-file events.jsonl -format jsonl` | 也支持 `events`、`sse`、`traces`、`traces-json`、`logs`、`logs-json`，`-file -` 从标准输入读取 |

OTLP 协议参考 [OpenTelemetry OTLP](https://opentelemetry.io/docs/specs/otlp/)。本入口不接收 OTLP Metrics 或 Profiles。使用 [GenAI 语义约定](https://github.com/open-telemetry/semantic-conventions-genai/blob/main/docs/gen-ai/gen-ai-spans.md)、[OpenInference span 类型](https://arize-ai.github.io/openinference/spec/general/span-kinds.html)、[MCP 属性](https://opentelemetry.io/docs/specs/semconv/registry/attributes/mcp/) 等已识别字段。推荐提供 `gen_ai.operation.name`、`gen_ai.provider.name`、`gen_ai.usage.input_tokens` 和 `gen_ai.usage.output_tokens`。仅有 SDK 名的通用 HTTP 请求不会被当成模型调用。

可识别 LangGraph、LangChain、LlamaIndex、OpenAI Agents、AutoGen、CrewAI、Pydantic AI、Semantic Kernel、Langfuse、Haystack、DSPy、smolagents、Strands、Google ADK、Traceloop、MCP、A2A 等已知埋点标签。工具调用可用 `mcp.method.name=tools/call`。框架名表示观测约定匹配，不能据此确认框架版本或认证覆盖。自定义框架可用统一事件格式。供应商标签来源于埋点，兼容 OpenAI 的响应不会自动归为 OpenAI 的服务。

### 通过现有 OpenTelemetry Collector 采集

每个采集器压缩包中都有 `otelcol.yaml`，仓库路径为 `backend/cmd/ai-observer/otelcol.yaml`。该示例使用 [OpenTelemetry Collector 配置](https://opentelemetry.io/docs/collector/configuration/)中的独立流水线，已在 [Core 0.167.0](https://github.com/open-telemetry/opentelemetry-collector-releases/releases/tag/v0.167.0) 本机互通验证。按以下步骤在受信任的同一主机测试。

1. 启动上面的双协议采集器。只给赤翎采集器配置来源密钥。向本机 Collector 单独注入相同的接收密钥 `SCARLET_AI_INGRESS_TOKEN`，勿把密钥写入 YAML。
2. 用 `otelcol validate --config=otelcol.yaml` 校验，再用 `otelcol --config=otelcol.yaml` 启动。应用把已授权的 AI Trace 和 Log 通过 OTLP/gRPC 发送到 `127.0.0.1:14317`，或通过 OTLP/HTTP 发到 `http://127.0.0.1:14318`。这些入口仅绑定本机，示例未为应用端另设认证，不适用于多租户共享机器。
3. Collector 将 Trace 经 gzip gRPC 送至 `4317`，将 Log 经 gzip HTTP 送至 `4318`。批量最多 128 条，仍需控制单条日志和解压后的批次字节数。模板的队列只保存在内存。平台可按同一来源和 Trace 标识关联两路记录，是否抽样和比对原值由赤翎采集器独立控制。
4. 在「采集接入」核对来源心跳、最近业务事件和累计接收量。在 Collector 遇到 `non-AI records skipped` 时检查是否混入普通 HTTP 等无关记录。`invalid records` 表示格式有误。重复的事件不重复入库。

已有 Collector 时请只合并需要的组件并保留原有输出、认证、监控和重试设置，避免让 Trace 或 Log 重复流入同一接收端。跨主机部署须将明文回环链路换为双向 TLS，增加应用侧接入授权。Collector 转发前可能已接触完整文本，日志筛选和脱敏须在源头执行。

### 无埋点应用

```sh
./scarlet-ai-observer -url https://security.example.org -file events.jsonl -format jsonl
```

文件每行一个对象。将 `time` 换成实际 RFC 3339 时间，每次请求提供稳定、唯一的 `id`。同一次调用链共用 `trace_id`，请勿复用长期会话号。适配 OpenAI 兼容 Chat/Responses、Anthropic Messages、Gemini、Bedrock Converse、Dify、LiteLLM 等特定响应形态。缺少时间或事件标识时使用 [CloudEvents 结构化 JSON](https://github.com/cloudevents/spec/blob/main/cloudevents/formats/json-format.md) 包裹，设置 `specversion`、`source`、`id`、`type`、`time` 和对象类型的 `data`。安全发现支持 [OCSF Detection Finding 2004](https://github.com/ocsf/ocsf-schema/blob/main/events/findings/detection_finding.json)。

```json
{"id":"example-01","time":"2026-12-14T09:00:00Z","trace_id":"run-042","framework":"llamaindex","operation":"retrieval","result":"联络邮箱 demo@example.test"}
{"id":"example-02","time":"2026-12-14T09:00:01Z","trace_id":"run-042","framework":"mcp","operation":"tools/call","arguments":{"text":"demo@example.test"}}
```

默认只解析元数据。授权后加 `-inspect-content`，在客户侧按指定消息字段提取有限文本。对话、结果、检索和工具内容分别识别。每条最多 12 段，每段最多 256 个字符，每批最多 1024 段。请先在应用端限制埋点，不要把密钥、受限原文或不必要的附件发到集中日志。本观测通道只向平台投递类别、链路代号、时间、来源、操作、用量与检查状态，不接收原文、原始链路 ID、调用参数或任意附加属性。
本地检查会提取消息正文和嵌套工具参数的有限标量，检查数据类别、凭据特征，以及中英文的越权改写指令、角色冒充和索取受保护提示词三类上下文信号。来源上报的风险与本地抽检并存。截断、多轮拆分、表达变体、编码及样本不足都可能影响命中。外部来源报告的成功或拒绝不改变受控网关权限。

### 流式响应采集

应用侧可将一次完整的 UTF-8 SSE 响应以 `Content-Type: text/event-stream` 发给本地 `POST /v1/events`，也可使用本地文件。请使用获准的留存方式，避免为了采集而长期保存原始响应。单次最多 4 MiB、8192 帧。只处理完整捕获的响应，监听器不会主动连接第三方模型，也不会代替在线网关阻断。

```sh
./scarlet-ai-observer -url https://security.example.org -file response.sse -format sse -inspect-content
```

- [OpenAI Chat Completions](https://developers.openai.com/api/reference/resources/chat/subresources/completions/streaming-events) 按候选编号重组可见文本，需要结束原因与 `[DONE]`。兼容接口不会被自动标为 OpenAI 服务。[Responses](https://developers.openai.com/api/reference/resources/responses/streaming-events) 采用 `response.completed` 的最终文本快照，不重复统计增量。
- [Anthropic Messages](https://platform.claude.com/docs/en/build-with-claude/streaming) 按内容块编号拼接可见文本，要求 `message_stop`。[Gemini](https://ai.google.dev/api/generate-content) 读取带终止原因的候选文本。Dify 适配带 `message_id` 的 `message` 或 `agent_message` 文本和 `message_end`。这里只覆盖指定事件结构，需用客户实际版本的脱敏报文复测。
- 缺少时间时，用 JSON 或 JSONL 在 `response_sse` 中传入完整响应字符串，并用 `time` 补充稳定的 RFC 3339 时间。可选 `trace_id`、`framework` 和 `provider`。原生标识缺失且格式允许时可由外层 `id` 补足。不同回复必须分开，重试使用相同标识和时间。
- 默认只报告元数据。启用文本检查后，跨增量的敏感值按同一候选、同一文本块重新识别。每条最多 12 段，每段 256 个字符。隐藏推理、媒体和非文本增量不作为模型正文。缺失终止帧、混杂不同回复或格式无法识别时，采集器拒收该次捕获。请保留应用侧的失败指标和重试记录。

### 可选的链路原值比对

为已授权的监听或事件文件同时设置 `-inspect-content -match-values`。在同一采集进程、来源和链路内，比较**检索结果**与 10 分钟内出现的**工具参数或模型输入**。比对完整的邮箱、手机号、身份证号与通过格式校验的金融账号，逐字节相同才计为同值。不同邮箱只算同类。时间相同、调用失败、缺少链路、只有查询词或只有工具返回值时不判为同值。可用以下合成数据核对，将时间和 ID 换成本次演练的值。

```jsonl
{"id":"a","trace_id":"lab-01","time":"2026-12-14T11:00:00Z","operation":"retrieve","result":"测试资料 lab@example.test"}
{"id":"b","trace_id":"lab-01","time":"2026-12-14T11:00:02Z","operation":"tools/call","framework":"mcp","arguments":{"recipient":"lab@example.test"}}
{"id":"c","trace_id":"lab-01","time":"2026-12-14T11:00:03Z","operation":"chat","input":"other@example.test"}
```

- 采集端使用进程随机密钥和链路代号在内存计算 HMAC，最多保留 16384 个比对项，每个值查看最近 16 个记录，每条最多抽取 8 个值、报告 8 个关联，每批最多 512 个关联。记录进入进程满 10 分钟不再参与匹配，空闲时每分钟清理。停机后无法恢复比对缓存。
- 只向平台报告事件代号之间的关系和类别。原值、比对密钥和原值指纹均不外发。平台复核两端的授权来源、时间、链路、类别和操作，按首次上报保留比对证据，重试不会改写旧事件。链路里能识别倒序交付的事件，跨采集进程、截断、重启、设备时钟偏差和样本不足可能导致遗漏。
- 「检索与工具入参出现同一敏感值」仍属于来源报告的调查线索。即使采集器确认相同，也无法据此证明外泄、因果或违规。新版本先升级平台再开启比对。原有节点保留同类关联。

## 知识库静态抽检

为每个来源创建「知识库 · 只读抽检」授权。通过 `SCARLET_AI_VECTOR_KEY` 注入服务侧只读凭据，来源授权只用于赤翎平台。在客户侧配置服务地址、单一集合与最多 4 个普通文本字段。字段必须是顶层标量，不能使用通配符。当前不会搜索向量相似度、删除记录、改写向量或变更权限。

```sh
./scarlet-ai-observer -url https://security.example.org \
  -vector-source qdrant -vector-url https://vector.example.org \
  -collection documents -text-fields title,text -vector-limit 20 -inspect-content
```

| 选择值 | 只读接口 | 鉴权方式 | 本机联调镜像 |
| --- | --- | --- | --- |
| `qdrant` | [Points Scroll](https://api.qdrant.tech/api-reference/points/scroll-points)，只选 payload，关闭向量 | api-key | Qdrant 1.20.3 |
| `milvus` | [Query](https://milvus.io/api-reference/restful/v2.6.x/v2/Vector%20%28v2%29/Query.md)，指定 outputFields | Bearer | Milvus 2.6.6 单机 |
| `elasticsearch` | [检索指定字段](https://www.elastic.co/docs/reference/elasticsearch/rest-apis/retrieve-selected-fields) | ApiKey | Elasticsearch 9.3.0 |
| `opensearch` | [Search API](https://docs.opensearch.org/latest/api-reference/search/)，指定 _source | ApiKey，按服务版本配置 | OpenSearch 3.3.2 |
| `weaviate` | [GraphQL Get](https://docs.weaviate.io/weaviate/api/graphql/get)，选择指定属性 | Bearer | Weaviate 1.41.3 |
| `chroma` | [v2 Get](https://github.com/chroma-core/chroma/blob/main/rust/frontend/src/server.rs)，只取 documents | x-chroma-token | Chroma 1.5.3 |

Chroma 使用 `-collection` 指定集合 UUID，`-text-fields documents`，必要时设置 `-chroma-tenant` 和 `-chroma-database`。Weaviate 请按实际类名大小写填写。受控脚本只能使用固定读取路径，禁止跟随重定向。自签服务证书应在客户机器上按组织要求安装信任链。

单次取一页，默认 20 条，最大 50 条、响应最大 4 MiB。无指定文本时如实报告缺少样本。长文本在起始、中间、末尾取窗口。可加 `-vector-interval 1h` 周期执行，间隔 30 秒到 24 小时。Qdrant 轮换滚动游标，其他接口轮换偏移量，偏移查询最多取前 10000 条。重启、遇到末页或达到偏移上限时从头开始。数据变化、默认排序及采样窗口可能造成遗漏或重复，无法据此出具全库无风险结论。周期任务在内存保留尚未收到回执的结果，停止进程会丢失该状态。单次导入不发心跳，预期每日有样本的来源可开启 24 小时静默预警。

**验证范围**　六个临时服务分别插入三条合成文档。实际运行采集器，平台各收到两条风险和一条普通记录。数据库未出现测试邮箱、电话和未选字段内容。试验使用本机隔离环境，服务端各类认证头另用模拟服务检查。未覆盖托管版专有身份、生产环境代理、厂商全部版本或客户数据分布。通用数据库、文件和对象存储继续用「数据发现」，不必把数据迁入向量库。

## 从信号到处置

1. 在「风险预警」查看未结案事件，按风险紧急程度和最近命中时间排序。同一来源、凭据、环节和原因重复命中会聚合。结案后的新命中另起预警。操作员和负责人可认领或结案，负责人可管理授权、隔离和自动策略。
2. 选择一条证据，查看同一工作区、同一来源和同一链路的事件。关联规则在前 64 个观测点中查找 10 分钟内的先后关系。注入信号之后出现工具调用、检索与后续工具或模型调用命中同类数据都会生成调查线索。只采用已观测或报告成功的环节。类别相同不能证明原文相同，注入信号后出现工具调用也不能直接证明调用由注入触发。缺少链路标识时不会按相近时间拼接用户。
3. 先核对执行证据。仅网关在授权、原有策略和受控执行路径上的真实拒绝可进入隔离计数。需能通过网关预留或绑定凭据、工作区、目录和版本的证明核实身份。外部系统的拒绝、观测、链路关联和回放都不能使网关凭据失效。
4. 在「自动处置」选择 1 到 50 个有效凭据，设置时间窗、次数、持续时间与小时上限。先看历史影响预演，再选模拟或自动处置。预演票据与用户、策略版本、网关版本和选择范围绑定，5 分钟内一次有效。历史命中不会在上线时补触发隔离。模拟模式不拦截新请求，也不修改正文。
5. 在配置的 1 至 60 分钟窗口内，每个凭据只累计策略启用后符合要求的 P1 网关阻断。触发次数为 2 至 20。首次接收时最多滞后 2 分钟，允许时钟快 15 秒。每小时最多自动隔离 1 至 10 次。隔离持续 1 至 120 分钟，限制新的准入与身份复核，不终止已发送的请求。到期或由负责人提前解除后，原凭据其他约束仍生效。冷却 5 分钟，不重复使用上次隔离前的命中。
6. 自动文本修复仅用于兼容的 OpenAI Chat 文本路由。在原有规则允许后，对选定凭据的模型输入、拼装后的检索文本与模型输出执行邮箱、电话、身份证号和金融账号掩码，复检未通过时拒绝。修复只作用于流经执行点的文本，不改源库、权限、模型权重或客户文件。未覆盖的模态、工具参数、加密内容、未配置路由仍须依靠各自控制。网关版本不兼容或修复范围失效时，选中路径拒绝准入，负责人应复核并重新发布或切回仅监测。
7. 「响应记录」可追溯发布、模拟阈值、隔离、解除、修复和采集恢复。紧急停用时切回「仅监测」，另行核对并解除仍在生效的隔离。解除隔离和结案是两项操作。

首页趋势按分钟汇总后分为 24 个时段，可用方向键或指针查看每段命中和阻断。汇总与业务写入同一事务，滚动窗口最早一分钟按原始时间边界计算。允许的少量时钟偏差归入最新时段。分钟计数超过 26 小时分批回收。策略阈值仍逐条核对可信网关证据。升级时第 121 项迁移会回填最近 25 小时的统计，请安排升级窗口。

## 用五个视图核对一次处置

1. **采集质量**。在「AI 观测」按来源选择最近 1 小时、24 小时或 7 天。可计数事件分成新增、重复和未入库，内容采样及受限标记都属于新增。不可读的批次只计批数。展开最近 64 批查看原因，核对重试、协议、时钟或额度。只统计到达赤翎且能确认来源的批次，无法据此判断发送前是否丢失。切到「数据发现」核对运行失败、内容抽样和规则快照，同一次采集可能同时满足后两项。
2. **应用归集**。选择应用，核对发布目录、网关、模型与工具的双向声明，再看处理活动、数据资产、运行时和采集来源。终端安装、同名记录和人工关联都不能证明实际调用。近 24 小时执行量限于能归属当前应用和版本、已尝试执行且已上报完成的回执。版本不匹配的网关回执另计。负责人可在「待确认」核对并关联来源，或从归集依据中解除。来源或目录变化后要重新核对，操作不授予权限。
3. **预警调查**。从命中证据选择回执，在关系图和时间线间切换。方向键可逐个查看节点。默认还原该次命中接收时可见的链路，后到记录需要主动勾选。图中“本地原值比对”来自采集侧同一链内的比对结果。类别相同不能证明原值相同。可复制带回执编号的链接，接收人仍需工作区访问权限。网关回执区分调用前拒绝、已尝试执行、输出拦截和缺少执行记录。
4. **响应记录 → 处置验证**。依次核对隔离开始、同一凭据实际被拒、隔离结束和恢复回执。负责人或操作员可以核对最新一轮隔离配置，系统记录核对结果，不发起模型请求。仅隔离结束后新建预留、实际执行、完成结算且未命中缓存的成功调用可验证恢复。切换模式不会提前解除已生效的隔离。尚缺回执时，先在演练环境用相同凭据发起普通请求再刷新。
5. **运营助手**。负责人、操作员和复核员可查询当前工作区的预警、近 24 小时敏感类别和采集质量、工具与模型授权、知识库、近 7 天误报和整改复测计划。知识库逐个核对应用引用的资料。隔离影响仅负责人和操作员可查。可输入“隔离凭据 #5 会影响什么”或“预警 #8 怎么处理”，编号使用当前工作区的记录。输入仅在浏览器解析为固定查询。助手不会更改权限、执行隔离或结案。

默认使用本地证据。只有负责人启用分类分级的「AI 增强」、选择允许传输元数据的连接、核对统计并对本次请求明确授权后，才会调用模型复核。业务载荷只有问题类型和预览的数字。问题原文、对象名称、对象编号、密钥和样本不作为业务载荷发送。连接本身仍按配置向模型服务认证。模型意见仅供人工复核。

升级时第 122、123 项迁移新增质量计数、关联记录、处置与版本证据。质量计数从升级后到达的批次开始。既有隔离记录不会补造触发回执或拒绝证明，缺少历史策略版本时保留“无留存快照”标记。

## 健康检查与故障恢复

每个工作区最多 50 个有效观测来源。每个来源每自然小时最多新增 10 万条。导入记录最多滞后 24 小时，最多允许快 2 分钟。客户端和平台要同步时钟。事件唯一标识和原始链路标识由客户侧用来源密钥分别计算 HMAC 代号。重用同一个事件 ID 但改变事实内容会冲突，完全相同的重试不累计风险或刷新最近业务时间。

- 监听模式每分钟独立报告心跳。持续 3 分钟没有心跳、投递受阻、授权失效或选定来源连续 24 小时没有业务事件时会产生预警。来源恢复与实际收到业务事件分开计算。
- 每轮先核对平台授权。授权无法核对时不会主动读取知识库，在线监听器向发送端表示暂不可用，由上游保留和重试。通过授权后投递过程中遇到网络错误或临时服务错误，监听模式可选 `-retry-queue /private/path/results.db`。Linux 和 macOS 下目录权限须为 0700，文件为 0600。队列只保存加密的结构化结果，最多 64 批，24 小时过期，绑定平台地址和来源密钥。队列接受代表客户侧持久化成功，需检查平台最近接收时间。密钥撤销前应核对积压。新密钥无法读取旧队列。
- 观测和命中明细保留 7 天，预警与响应记录按 90 天窗口展示。持续命中的预警累计数可超过可见明细。撤销来源停止新写入，历史证据按原窗口处理。
「采集接入」可按来源和检查结果查看观测明细，「响应记录」可按处置类型查找历史操作。末次时间相同的记录以唯一编号排序。翻到较早页面时暂停自动刷新，返回首页可查看新记录。从观测明细进入关联预警会定位到当时的证据，超过保留期的明细不再展示。

## 向外部告警系统同步

负责人在「告警订阅」为每个接收系统创建独立密钥，选择仅 P1、P1 与 P2 或全部。使用 HTTPS 和 `Authorization: Bearer <订阅密钥>`。密钥与观测、入口和网关凭据相互独立。不要带浏览器会话或跨站请求头。

1. `GET /api/v1/ai-alerts?limit=50`，每批不超过 100 条。返回近 7 天内变更的预警，按 CloudEvents 批处理。同一预警只返回最新状态和累计值，不保证每个中间状态均送达。请按 `source` 和 `id` 去重。
2. 在本地保存后，以 `Content-Type: application/json` 调用 `POST /api/v1/ai-alerts/ack`。用实际事件 `data` 中的字段组成 `{"items":[{"caseId":123,"revision":2}]}`。未确认的预警在窗口内可再次拉取，确认旧版本不会吞掉新更新。确认接收不等于认领、解除隔离或结案。
3. 客户网络无需向平台开放回调。持续拉取由接收系统负责，建议设置失败退避、末次同步过期提醒和接收端访问控制。

### 主动通知

在客户侧单独运行转发进程。每个接收目标单独创建一个订阅，每个工作区最多 8 个有效订阅。将 `SCARLET_AI_ALERT_TOKEN` 设为该订阅的密钥，将 `SCARLET_AI_ALERT_WEBHOOK` 设为目标 HTTPS 地址。使用凭据管理服务注入，不要把密钥或整个回调地址写入命令行、工单或日志。请先用合成事件在测试目标验证。启动示例如下。

```sh
./scarlet-ai-observer -url https://security.example.org -relay feishu -relay-interval 30s
```

| `-relay` | 目标 | 额外授权 |
| --- | --- | --- |
| `feishu` | [飞书自定义机器人](https://open.feishu.cn/document/client-docs/bot-v3/add-custom-bot?lang=zh-CN) 或 Lark，域名 `open.feishu.cn` 或 `open.larksuite.com` | 配置签名校验时注入 `SCARLET_AI_ALERT_SECRET` |
| `wecom` | 企业微信群机器人，域名 `qyapi.weixin.qq.com` | 地址包含 `key` |
| `dingtalk` | [钉钉自定义机器人](https://open.dingtalk.com/document/robots/custom-robot-access)，域名 `oapi.dingtalk.com` | 地址包含 `access_token`，使用[加签](https://open.dingtalk.com/document/robots/customize-robot-security-settings)时注入 `SCARLET_AI_ALERT_SECRET` |
| `slack` | [Slack Incoming Webhooks](https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/)，域名 `hooks.slack.com` | 地址内的路径也是密钥 |
| `cloudevents` | 客户自选接收端，须含明确路径且不带查询参数 | 可设 `SCARLET_AI_ALERT_BEARER`，仅发往目标端 |

不设间隔时只处理一批。持续模式接受 30 秒至 24 小时的间隔。聊天消息每批最多 6 条，仅包含预警编号、级别、类型、状态和计数。CloudEvents 每批最多 50 条，带批次 `Idempotency-Key`。目标收到并持久化后建议返回 HTTP 204。转发器也接受 200、201 和 202，遇到登录页、重定向、限流和业务失败不确认。确认失败可能产生重复通知，接收系统仍须按事件去重。平台确认成功仅表示接收端已接受，无法证明有人阅读或完成处置。

本版本使用本地模拟接收端验证各格式、签名字段、失败重试与回执行为。机器人须符合客户侧的 IP、关键词、签名及群权限设置，上线前请分别完成租户联调。

## 产品取舍与外部参考

把预警调查中的三件事放在一起。首先查知识库原先有哪些敏感类别，再核对模型和工具在调用链中接触的内容类别，最后核实实际执行点是否已拒绝或修复请求。只提供外部日志的环境保留调查能力，不赋予日志写入者处置权限。

- 输入、输出和智能体保护参考 [Google Cloud Model Armor](https://cloud.google.com/security/products/model-armor) 与 [阿里云 AI 安全护栏](https://help.aliyun.com/zh/document_detail/3047076.html)。本次重点放在可验证拒绝、输出复检与凭据级恢复。
- [Microsoft Purview DSPM](https://learn.microsoft.com/en-us/purview/data-security-posture-management-application-card) 展示 AI 交互与数据风险的关联工作流。赤翎把客户侧存量抽样与实际工作流的证据分开呈现，限制原文集中化。
- [AWS AgentCore Policy](https://docs.aws.amazon.com/bedrock-agentcore-control/latest/APIReference/API_Policy.html) 和 [OWASP 智能体工具误用风险](https://genai.owasp.org/agentic-applications-2026/asi02-tool-misuse-and-exploitation/) 为运行时权限控制提供参考。智能体和工具应各自有最小授权，无法信任外部事件自行声明的凭据。
- [NIST SP 800-61 Rev.3](https://csrc.nist.gov/pubs/sp/800/61/r3/final) 强调事件响应与恢复。平台保留处置前预演、有限时长、人工解除和事后复核入口。上述引用是设计依据，未取得这些产品或标准的认证。
