# API 运行时观测

接入步骤见[版本化 OpenAPI 操作投影和差异](customer-assurance.md#openapi-运行契约)。

在「API 安全 → 运行时观测」中，赤翎按观测来源、HTTP 方法和路由模板汇总请求数、4xx、5xx 和最近观测时间，并按服务别名对照最新 OpenAPI 契约。可以看到契约已记录、契约未记录、已弃用但仍有流量，以及无匹配契约的情况。契约未记录是一条核对线索，判定范围取决于已接入的流量和契约。运行时发现可以自动生成 G03 检查和证据，整改后的新观测会生成复测记录，最终由独立复核人确认。

## 监测、审计与分类分级

「API 安全 → 运行时观测」按来源提供最近 1、6、24 小时的请求、4xx、5xx 和路由统计。不同来源可以观测到同一请求，比较时可选择一个来源。趋势从启用本次采集版本起累积。热门路由使用保留范围内的请求明细；超出明细范围时界面会标示。

运行时发现保留研判等级、责任团队引用、整改期限和依据类别。自由填写的团队名称在工作区内转换为稳定代号。自由填写的依据仅记录已完成研判，接口也可直接提交 `evidence_reviewed`、`exposure_confirmed`、`remediation_pending`、`scope_verified`。可按等级与逾期筛选。责任团队同步到关联检查，复测和独立复核继续使用检查流程。每次研判生成审计记录，已验证的检查保留原研判。

「日志审计」可按时间、来源、方法、精确状态码及页面返回的路由代号筛选请求记录并导出 JSON。每个来源可查询最近 7 天内最多 20,000 条，列表和单次导出最多 500 条。来源接收新批次时清理过期明细。结果包含路由代号、方法、状态、时间和来源引用。平台操作审计单独展示检查流转、契约扫描、观测来源创建和撤销、风险研判以及分类确认。历史撤销记录缺少操作者时不进入操作列表。

「分类分级」从 PostgreSQL 目录字段和 OpenAPI 契约生成候选，显示来源批次及分类建议。负责人和经办人按资产确认数据类别、内部业务等级和法定分类，并填写依据。人工确认按版本保留修改历史。法定重要和核心属性由人员结合适用目录和业务情境判定。 [GB/T 43697-2024 数据分类分级规则](https://std.samr.gov.cn/gb/search/gbDetailed?id=u1xWg29MDII%3D&mode=p)

## 在客户侧登记运行时契约

网关来源可以关联一份由工作区负责人独立登记的 API 契约。请在客户环境使用该来源正在使用的 `SCARLET_OTLP_PRIVACY_KEY`，对覆盖该来源全部路由、已获授权的 OpenAPI 3.0 或 3.1 JSON 发布件运行以下命令。当前投影器支持最大 1 MiB 和 200 个操作。它会拒绝无法完整解释的路径引用、路由前缀或重复定义。发布件如果本身只向调用者显示部分操作，应保留未核对状态。

```sh
scarlet-result-projector -kind runtime_contract < authorized-openapi.json
```

标准输出包含 `keyRef`、`complete` 和 `operations`。每个操作仅含方法、路由代号和弃用标记。同一模板的参数改名后仍能比对，源端密钥、路径文字、查询示例和响应说明留在客户环境。该命令可以离线运行。

负责人通过现有登录会话管理 `/api/v1/workspaces/{slug}/api-security/runtime/sources/{source}/contract`，写入时沿用平台的同源要求。

| 操作 | 请求 |
| --- | --- |
| 查看登记状态 | `GET`，返回当前修订、启用状态和已登记的操作。首次登记前返回 404。 |
| 首次登记 | `PUT ?expectedRevision=0`，以投影器输出作为 JSON 请求体。 |
| 更新或重新登记 | `PUT ?expectedRevision=<当前修订>`，提交完整投影。版本冲突返回 409。 |
| 停用 | `DELETE ?expectedRevision=<当前修订>`，请求体为空。保留最近五个登记或停用修订。 |

新版 `scarlet-runtime-agent` 和 `scarlet-gateway-log` 用来源令牌提交观察。平台将登记状态、签发与登记人的当前权限、密钥代号和 24 小时内的新观察一并核对。路由清单可显示已登记、已弃用仍活跃、仅观测到三种结论，并返回依据 `baselineBasis=source_reported_contract` 和修订 `baselineRevision`。缺少可比证据、密钥轮换、来源停用或权限失效时显示 `no_baseline`。比对采用 HTTP 方法和规范化后的模板形状。仅观测到表示未找到相同模板，仍须核对源端代理的路由配置。HEAD、OPTIONS 需在契约中显式声明才可判断。登记新修订后，要等客户侧再次实际观察到该路由才会产生新结论。此契约用于路由清单核对，自动创建或核销 G03 检查仍遵循相应的独立证据规则。

## 从运行时发现到独立复核

只有已接入来源的**新观测**会触发评估。规则按来源的服务别名匹配最新 OpenAPI，并比较 HTTP 方法和路由模板；模板参数名可以不同。客户侧密钥生成的路由代号无法与历史明文契约直接比对，此时返回 `no_baseline`，保留流量计数。相关规则需有可比对的契约证据才能生成未登记或弃用结论。

| 规则 | 触发条件 | 自动复测验收 |
| --- | --- | --- |
| 未登记接口成功响应 | 已有契约中缺少该操作，且观测到 HTTP 2xx | 独立复核要求整改，登记整改记录后，由原观测来源再次观测到 2xx，且新版契约已登记该操作、未标记弃用。新流量需晚于整改和新契约 |
| 弃用接口仍成功响应 | 最新契约标记该操作为弃用，且观测到 HTTP 2xx | 独立复核要求整改，登记整改记录后，由原观测来源明确观测到 HTTP 410；同一路由同一批次不得有 2xx |

首版的未登记接口自动复测覆盖完成登记的整改路径；关闭未登记接口的自动验收后续补齐。工作台通过「运行时发现」进入关联检查，查看初次证据、整改记录、复测和独立复核。证据记录来源、对应 OpenAPI 扫描编号、批次、路由模板、时间和状态码。沉默、采集停止、普通 404、重放旧观测都不足以通过复测。验证范围限于该来源和该次观测。后续出现矛盾观测时不能用旧复测提交或核验；已验证的发现再次出现时生成关联新检查，原复核历史仍可查看。

同一工作区、服务、方法、模板及规则会合并到同一当前检查，网关与应用探针不会各开一份。运行时路由计数依然按来源展示。每批最多评估 50 项候选，每个工作区保留最多 250 个发现周期；超限或评估失败时页面会显示来源告警，遥测仍可入库。现有工作区合规报告包含检查、证据和复核结果，可导出 HTML 或 JSON。

这些是可验证的接口治理信号。当前不执行主动扫描、越权探测或阻断，也不采集请求与响应正文。挂接 Linux 旁路采集、源侧敏感数据识别及风险规则覆盖，仍按 [API 安全能力对照](api-security.md) 验收。

## 接入架构

| 接入方式 | 部署位置 | 观测范围 |
| --- | --- | --- |
| 独立 Go Agent | 服务入口，反向代理到固定上游 | 同一个 `scarlet-runtime-agent` 可连接 Java、Python、Go 等 HTTP 服务，应用侧只需保持正常的 HTTP 接口。Agent 根据配置的受信任路由模板识别请求 |
| 既有网关日志，可选 | 网关终止 TLS 并匹配路由之后 | 在客户环境将匹配模板、方法、响应状态、时间和事件 ID 以 NDJSON 交给 `scarlet-gateway-log`。它投递带密钥的路由和事件代号 |
| OpenTelemetry 追踪，可选 | 应用或客户侧 Collector | 接收 HTTP SERVER span 的路由和状态，以及在同一个导出批次内沿父链关联的数据库 CLIENT span 系统类型。支持不同语言的标准 OTLP HTTP protobuf 发送端。数据库关联受探针、采样和同批父链覆盖范围影响。 [OTLP 规范](https://opentelemetry.io/docs/specs/otlp/) · [HTTP span 约定](https://opentelemetry.io/docs/specs/semconv/http/http-spans/) · [数据库 span 约定](https://opentelemetry.io/docs/specs/semconv/db/database-spans/) |

独立 Agent 在客户侧匹配配置的路由模板，发送方法、路由代号、状态码、观测时间和事件代号。启用检查时还会提交字段类别、命中次数和限定的信号码。实际路径参数、查询参数、请求头、Cookie、请求体、响应体和 TLS 私钥留在业务传输或源端。队列上限为 512 条，每批最多 100 条。短时重试沿用相同批次和事件 ID。平台返回 429 或 503 时，采集器遵守可在本批时间预算内完成的 Retry-After 等待。代理收到停止信号后先停止接收新连接，在共享的 5 秒宽限期内完成在途请求和内存队列投递。队列满、投递超时或重试耗尽时，代理记录丢弃条数，业务请求仍由反向代理处理。界面按来源分别计数，同一次请求可能同时出现在 Agent 和 OTLP 来源中。

独立 Agent 覆盖经过代理且匹配配置模板的 HTTP 流量。已有网关接入可在现有转发链路上提供同类元数据。当前不提供生产旁路流量镜像或 OpenTelemetry eBPF Instrumentation（OBI）采集，不能从代理或 OTLP 测试推导其覆盖率、性能和字段支持。

后续接口风险监测的用例设计可参考 GB/T 46796-2025《数据安全技术 数据接口安全风险监测方法》。 [全国标准信息公共服务平台](https://std.samr.gov.cn//gb/search/gbDetailed?id=4507EFE13D6CCB6AE06397BE0A0A601F)

## 部署独立 Agent

客户 OTLP 接收器通过来源令牌向 `POST /api/v1/runtime/otlp/results` 提交处理结果，节点直接发送时无需浏览器 Origin。平台返回 JSON 回执，其中 `accepted` 等于本批的观察条数，重报还会带 `replayed`。客户接收器确认条数后才向采集端应答成功。同一来源在回执保留窗口内重试相同的一组 span，即使顺序变化，也只计一次。

工作区负责人在「运行时观测」点击「新增观测来源」，接入类型选择「独立采集 Agent / 网关日志」。服务别名应与对应 OpenAPI 扫描的来源名称一致。每个来源签发自己的令牌，部署时通过 `SCARLET_RUNTIME_GATEWAY_TOKEN` 注入。撤销后该来源停止上报，已有观测仍可查看。

从 `backend/` 运行以下示例。将域名、证书路径和路由替换为实际配置，通过部署端的凭据配置提供 `SCARLET_RUNTIME_GATEWAY_TOKEN` 和 `SCARLET_OTLP_PRIVACY_KEY`。后者使用至少 32 字节的独立客户侧随机密钥，保留在客户信任域。需要按 trace 和 span 关联的日志采集器与 OTLP 接收器使用同一把密钥。续发来源令牌可沿用原有关联，轮换客户密钥后新观测使用新的代号。

```sh
go run ./cmd/runtime-agent \
  -listen 0.0.0.0:8443 \
  -upstream https://orders.internal:8443 \
  -url https://scarlet.example.com \
  -tls-cert /run/scarlet-tls/server.crt \
  -tls-key /run/scarlet-tls/server.key \
  -upstream-ca /run/scarlet-tls/upstream-ca.pem \
  -route '/v1/orders/{id}' \
  -route '/v1/orders/status'
```

- `-listen` 是业务监听地址。构建后的本地镜像自带 `scarlet-runtime-agent` 命令。上游和平台配置使用固定 HTTP(S) 地址，源端模板用可重复的 `-route` 指定。
- `-tls-cert` 和 `-tls-key` 成对配置，用服务所有方授权的证书与私钥在源端终止 HTTPS，支持 TLS 1.2 及以上与 HTTP/2。需要客户端证书时添加 `-tls-client-ca /run/scarlet-tls/client-ca.pem`。将密钥作为只读挂载提供，并授权 Agent 用户读取。
- `-upstream` 使用 HTTPS 时校验上游证书和主机名。私有 CA 用 `-upstream-ca` 指定，公开可信证书使用系统信任库。平台上报默认要求 HTTPS。受限本地样例通过 `-local` 允许向回环地址或 Docker 服务 `app` 使用 HTTP。
- TLS 透传时 HTTP 方法、路由和状态保持加密，应在获授权的终止端或应用侧获取观测。字段级密文的语义取证需要合法的业务解密点。独立 Agent 的上报范围始终是路由级元数据。 [TLS 1.3 规范](https://www.rfc-editor.org/info/rfc9846)

### 显式启用受控AI出口

需要在已授权的AI调用路径实际阻止请求时，可同时配置`-ai-egress`和`-data-policy`。此模式只接受已配置路由的POST、无查询参数、未压缩的UTF-8 `application/json`，固定上游必须是具有有效证书的HTTPS域名；私有CA仍使用`-upstream-ca`。未启用时原网关行为保持不变。

本地策略示例（由服务所有方配置并保存为受限本地文件）：

```json
{"version":"ai-egress-v1","protectedCategories":["email","phone","national_id","financial_account"],"allowedChannels":[],"approvedAiDomains":["ai.internal.example"],"blockUnapprovedAi":true}
```

```sh
go run ./cmd/runtime-agent \
  -listen 127.0.0.1:8080 \
  -upstream https://ai.internal.example \
  -url https://scarlet.example.com \
  -route '/v1/chat/completions' \
  -ai-egress \
  -data-policy /run/scarlet-policy/ai-egress.json
```

部署端除原有`SCARLET_RUNTIME_GATEWAY_TOKEN`，还须注入一个安全事件来源令牌`SCARLET_OPERATIONS_TOKEN`。检查最多读取1MiB，严格解码JSON转义及有界标量（深度最多16，token/词预算16384，结构标量最多64KiB）；最多8个请求并发占用检查与转发槽位。完整检查后采用固定上游主机名作为实际目的地，与精确域名表和类别/通道策略比较。禁止的请求在转发前返回403；未知格式、压缩、截断、预算超限或未实现的保护类别返回422，不向上游发请求。支持的本地格式类别为上述四种，不检测编码附件、提示词语义、代码秘密或工具权限。

每次范围内的决定同步投递`POST /api/v1/operations/security-events`，发送类别、目的地和路由的客户侧代号、策略摘要与决策，不发送提示词、正文、文件摘要、凭据或请求头。允许日志使用`outcome=activity`保存正常审计，不产生G03风险待办；阻断和未知仍使用`outcome=observed`进入风险取证链。允许请求必须先取得平台2xx接收；投递失败返回503且不转发。阻断或未知决定即使投递失败也不放行。允许后，原始请求体字节才交给现有反向代理，不重写JSON。`allowed`记录是源端策略允许声明，不证明上游已成功处理，更不代替独立复核。

AI出口拒绝上游全部3xx响应并返回不含`Location`的502，防止调用客户端自动跟随307/308时把已许可正文重放到另一个目的地；不会跟随重定向或放松TLS。允许的非重定向响应保持流式转发。普通未启用AI出口的代理仍保留原重定向行为。

此功能覆盖显式经过该出口的请求，不提供系统级AI客户端、USB、打印、邮件、剪贴板或IDE/MCP拦截，也不检查模型返回内容。策略文件在启动时加载，变更后需重启，事件保留其实际策略摘要。[真实本机HTTP/TLS测试](../backend/cmd/runtime-agent/ai_egress_test.go)验证阻断请求未到达上游、允许请求字节一致、审计失败关闭、跨域307/308不会重放正文、流式响应与正文不进入事件；合成上游不产生真实模型费用，也不证明生产识别精度。

## 接入已有网关或 OTLP

已有网关日志在源侧转换为每行一个 JSON 对象，只保留下面字段。路由必须来自已匹配的配置模板。观测时间使用 RFC 3339，事件 ID 由每次事件生成的 32 个小写十六进制字符组成。

```json
{"method":"GET","route":"/v1/orders/{id}","status":200,"observedAt":"2026-11-10T08:00:00Z","eventId":"b7ee1d4e35ab4903a8c83a59b61248b8"}
```

从 `backend/` 启动转发器。转发器在本地处理路由和事件标识，使用工作区来源令牌向 `POST /api/v1/runtime/gateway/results` 提交结果数组，其中 `routeRef` 和 `eventRef` 为 32 位小写十六进制代号。原 `POST /api/v1/runtime/gateway` 返回 HTTP 410。接入本版本时请同步更新客户侧代理和日志转发器。重发时保留原批次边界和每条事件的 ID。平台会识别同一组事件的重排及等价 JSON 表示，同一组 ID 对应不同结果时返回 HTTP 409。已用同一客户密钥投影的旧日志转发器回执可按同一事件集合核对。旧独立代理传过明文模板，跨版本请从未投递的新事件开始；代理只在内存中暂存并重试当前批次。

```sh
go run ./cmd/gateway-log -url https://scarlet.example.com < /path/to/normalized-observations.ndjson
```

在「运行时观测」另建「应用探针（OTLP）」来源。将来源令牌和独立的客户侧标识密钥注入客户主机，在应用所在主机或同一网络命名空间启动接收器。接收器在内存中处理原始 span，只将处理后的结果发送到平台的 `/api/v1/runtime/otlp/results`。

```sh
export SCARLET_RUNTIME_GATEWAY_TOKEN="${SCARLET_RUNTIME_OTLP_TOKEN:?Set the OTLP source token}"
: "${SCARLET_OTLP_PRIVACY_KEY:?Set an independent customer secret of at least 32 bytes}"
scarlet-gateway-log -otlp-listen 127.0.0.1:4318 -url https://scarlet.example.com
```

在应用进程的环境中设置本机接收地址和同一来源令牌。

```sh
export OTEL_EXPORTER_OTLP_TRACES_PROTOCOL=http/protobuf
export OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=http://127.0.0.1:4318/v1/traces
export OTEL_EXPORTER_OTLP_TRACES_HEADERS="Authorization=Bearer%20${SCARLET_RUNTIME_OTLP_TOKEN:?Set the OTLP source token}"
export OTEL_BSP_MAX_EXPORT_BATCH_SIZE=128
```

OTLP 接收端支持未压缩或 gzip 的 HTTP protobuf，每批最多 250 条符合条件的 HTTP 观测。只有带有效 `http.route` 的 HTTP SERVER span 能形成路由观测。数据库类型要求数据库 CLIENT span 与 HTTP SERVER span 的父链在同一接收批次内可追溯。 [OTLP 导出配置](https://opentelemetry.io/docs/specs/otel/protocol/exporter/)

## 本机 Docker 样例

从仓库根目录执行。按[本机 Docker 部署](../README.md#本机-docker)准备 `.env.scarlet-local`、工作区和登录账号。[样例库](../compose.sample.yaml)还需要 `SCARLET_SAMPLE_DB_PASSWORD` 和 `SCARLET_SAMPLE_READER_PASSWORD`，分别供样例库管理员和只读账号使用。新建样例时使用独立随机口令，已有卷沿用原配置。需要同步资产时参考[只读 PostgreSQL 接入](automation.md#最短接入流程)。

升级旧环境先按[升级校验与恢复演练](release-assurance.md)核对备份，构建新版平台镜像并运行数据库迁移，再登录工作台签发来源令牌。

```sh
scarlet_base() { docker compose --env-file .env.scarlet-local -f compose.local.yaml -f compose.sample.yaml "$@"; }
scarlet_base build app sample-db
scarlet_base up -d --wait db sample-db
scarlet_base run --rm -T app -local-docker -mode migrate
scarlet_base up -d --wait app
```

在默认地址 `http://127.0.0.1:8890` 登录。创建下列四个来源，把对应令牌填入本机的 `.env.scarlet-runtime`。同一业务服务的 Agent 和 OTLP 来源使用相同的服务别名，来源名称分别填写。

| 令牌变量 | 接入类型 | 示例服务别名 |
| --- | --- | --- |
| `SCARLET_RUNTIME_EDGE_JAVA_TOKEN` | 独立采集 Agent / 网关日志 | 赤翎 Java 运行时样例 |
| `SCARLET_RUNTIME_EDGE_PYTHON_TOKEN` | 独立采集 Agent / 网关日志 | 赤翎 Python 运行时样例 |
| `SCARLET_RUNTIME_JAVA_TOKEN` | 应用探针（OTLP） | 赤翎 Java 运行时样例 |
| `SCARLET_RUNTIME_PYTHON_TOKEN` | 应用探针（OTLP） | 赤翎 Python 运行时样例 |

首次运行生成回环测试证书。样例目录和环境文件由 Git 忽略。Linux 宿主机需保证挂载后的证书和私钥可由镜像中的 UID 10001 读取，并限制宿主机上的密钥访问。

```sh
umask 077
mkdir -p .scarlet-runtime-tls
if [ ! -e .scarlet-runtime-tls/server.crt ] && [ ! -e .scarlet-runtime-tls/server.key ]; then
  openssl req -x509 -newkey rsa:3072 -sha256 -nodes -days 7 \
    -subj '/CN=localhost' -addext 'subjectAltName=DNS:localhost,IP:127.0.0.1' \
    -keyout .scarlet-runtime-tls/server.key -out .scarlet-runtime-tls/server.crt
fi
chmod 600 .env.scarlet-runtime
test -s .scarlet-runtime-tls/server.crt && test -s .scarlet-runtime-tls/server.key

scarlet_runtime() { docker compose --env-file .env.scarlet-local --env-file .env.scarlet-runtime -f compose.local.yaml -f compose.sample.yaml -f compose.runtime.yaml "$@"; }
scarlet_runtime up -d --build --wait
```

两个入口运行同一 Agent 镜像并使用同一 TLS 测试证书，各自指向 Java 和 Python 样例。默认 HTTPS 端口为 `8891` 和 `8892`，仅绑定本机回环地址。端口可通过 `SCARLET_RUNTIME_JAVA_PORT` 和 `SCARLET_RUNTIME_PYTHON_PORT` 调整。

```sh
cert=.scarlet-runtime-tls/server.crt
curl --fail --cacert "$cert" https://127.0.0.1:8891/runtime/customers/123
curl --fail --cacert "$cert" https://127.0.0.1:8891/runtime/undocumented
curl --fail --cacert "$cert" https://127.0.0.1:8892/runtime/python/orders/123
curl --cacert "$cert" -sS -o /dev/null -w '%{http_code}\n' https://127.0.0.1:8892/runtime/python/legacy
```

最后一条预期返回 410。等待导出后刷新「运行时观测」，核对两个 Agent 来源的路由模板和状态统计。Java 应用探针可在样例查询成功时关联 `postgresql`，独立 Agent 的数据库系统栏显示空白。

若要验证契约对照，在 API 安全页分别以服务别名为来源名称上传 [Java 样例契约](../examples/openapi-runtime-java.json) 和 [Python 样例契约](../examples/openapi-runtime-python.json)。Java 契约声明 `GET /runtime/customers/{id}`，保留 `/runtime/undocumented` 作为未登记样例。Python 契约声明 `GET /runtime/python/orders/{id}`，将 `GET /runtime/python/legacy` 标记为 `deprecated: true`。回到运行时页面核对普通、契约未记录和弃用后仍被调用三类状态。以服务别名和最新契约为准，示例请求与计数随本机采样变化。

本机可复现「弃用仍成功响应 → 410 复测」：仅对合成 Python 样例，以环境变量 `SCARLET_RUNTIME_DEMO_LEGACY_STATUS=200` 重新创建 `runtime-python` 服务并调用弃用路由。提交检查并由独立复核人要求整改后，登记整改证据，再以 `SCARLET_RUNTIME_DEMO_LEGACY_STATUS=410` 恢复该服务并调用同一路由。两次都保持原 Agent 和来源配置。生产业务不需要这个演示变量。
