# 从待办到验证

以下管理接口均相对于 `/api/v1/workspaces/{slug}`，使用工作区登录会话。客户节点单独使用来源凭证。不要把客户原文、供应商 URL、令牌、扫描报告、合同或模型文件放进配置请求。

## 先检查，再按缺项操作

| 接口 | 处理人 | 用途 |
| --- | --- | --- |
| `GET /automation/status` | 工作区成员 | 人工待办、后台重试、监听在线和真实观测分别统计。AI 技术控制另见 `aiMonitor.lastCheck.controls` |
| `GET /ai-security/market-readiness?markets=auto` | 工作区成员 | 按实际发布版本计算控制覆盖。`publicationReviewSource` 为 `recorded`、`legacy_verified` 或 `missing` |
| `GET /ai-security/automation/setup` | 负责人 | 查看草稿缺项和已发布目录的候选身份、模型、接收能力、执行证据及网关阻塞原因 |
| `GET /assessments/{id}/completion` | 负责人或操作员 | 查看可编辑草稿当前缺项、题号和可引用的已核验证据 |

`prepare`、`intake`、`gateway` 和 `completion` 默认预览，不写入。确认范围后原样增加 `"apply":true` 再提交。序号从 1 开始，禁用条目也占位。`prepare` 使用草稿当前修订号，网关和接收登记使用已发布修订号。收到 409 时重新预览并核对变化。用真实审核结果完成业务判断。

## 监听与结果来源

- 客户节点先用 `POST /api/v1/automation/feeds/preflight` 核对专用凭证、通道及一次性随机编号。预检不刷新心跳或业务时间。
- Java、Python、OTLP、服务样例与事件队列在监听就绪后通常每分钟报告一次。只提交通道、状态和时间。监听失联超过 3 分钟，且没有更新的有效业务信号时会恢复告警。投递阻塞会单独告警。
- `listening` 表示在线、没有近期业务观测。`healthy` 表示有业务观测。一天内必须有真实活动的来源，负责人可以设置 `PUT /automation/listeners/policy` 并发送 `{"channel":"otlp","sourceId":2,"requireActivity":true}`。设为 `false` 恢复允许静默监听。通道可选 `gateway`、`otlp` 或 `security_events`。
- 对已有获准的规范化事件结果流，客户侧使用 `SCARLET_OPERATIONS_TOKEN`。先执行 `scarlet-event-bridge -url https://platform.example -check-ready`，再执行 `scarlet-event-bridge -url https://platform.example -follow -file /customer/events.results.jsonl`。默认 60 秒，可用 `-interval` 指定 30 至 120 秒。持续模式只接受已投影的 `normalized` 结果，单条集成从标准输入进行内存转换。没有获准输入时保留待办。
- 事件和 AI 回执的持续模式都要求私有普通文件、逐行 JSON 和换行结尾。每轮最多 200 行，单行含换行至多 64 KiB。半行等待追加，失败从未确认位置重试。拒绝指向文件的符号链接和带组或其他用户权限的文件。不要把原始日志作为结果文件。
- 默认在私有、可写的结果目录保存进度。建议目录权限 `0700`、结果文件权限 `0600`。目录权限不符时提示并退回内存模式。只读挂载可指定 `-checkpoint-dir /customer/progress` 指向已有的独立私有可写目录，`-checkpoint-dir -` 强制仅用内存。指定目录不安全、进度文件损坏或写入失败时会报错并退避，不会根据损坏的进度跳过记录。
- 每份进度为 80 字节，只有已确认字节位置和带密钥的校验值，不含正文、地址、路径或令牌。每批写入，包括失败记录之前已确认的部分。重启会核对已确认的文件前缀。平台、输入路径或凭据改变时不复用旧位置。进程异常中断可能重放最后一批，平台按回执去重。
- 结果文件应只追加。先确认前一份已投递再轮转，保留未确认结果以备重投。事件与 AI 执行结果各自校验 7 天接收时限。过期未确认记录会阻塞投递，需要在客户侧单独核对和处理，不能重写原观测时间。

## 复评草稿

事实变化后，后台检查原编制人权限、模板状态和同活动后续评估。符合条件时单独生成草稿，继承刷新节奏，用当前事实填写可确定项。原报告和既有审核证据保持冻结。原编制人已离岗、模板停用或有更新评估时，先核对责任人与后续记录。

`PUT /assessments/{id}/refresh-policy` 可仅发送 `{"revision":5,"autoReassessment":true,"reassessmentDays":7}`。期限允许 1 至 365 天。开关只影响后续准备工作，不删除已有草稿。原刷新参数可以单独保留。

`POST /assessments/{id}/completion` 支持批量补缺。以下为虚构数据，只在同一份已核验证据确实覆盖多题时合并引用。

```json
{
  "revision": 1,
  "applicable": true,
  "evidence": [
    {"questions": [3, 5], "evidenceIds": [101]},
    {"questions": [6, 7], "evidenceIds": [102]}
  ],
  "apply": false
}
```

系统仅推荐同工作区、同资产、适用活动范围、变更后观测且所属检查已核验的证据，按适用要求编号过滤。取最近 200 条，超出时返回 `moreEvidence`。选择后自动关联对应检查。缺少合适证据时需要重新取证。`applicable:false` 仍需明确的范围依据及证据。其它题型可用已有完整问卷。保存后继续走提交与独立复核流程。仅在独立批准后关闭旧复评任务。


## AI 目录与证据

1. 负责人先读 `GET /ai-security/automation/setup`。`draft` 针对可编辑版本，`applications`、`profiles` 和 `gatewayBlockers` 针对已发布版本。先用 `POST /ai-security/automation/prepare` 提交 `{"revision":2}` 查看本次回归、缺项和影响。`revision` 换成实际草稿版本。
2. 按下表只提交有依据的字段。相同授权范围与到期时间可合并，每类对象同一序号只出现一次。时间使用带时区的 RFC 3339。摘要为 64 位小写十六进制 SHA-256。已固定的摘要或版本不一致时回到完整目录核实，不覆盖原值。
3. 预览显示 `baseRevision`、预计的 `draft.revision`、`invalidations` 和 `intakeBindingsToRenew`、`gatewayRebindRequired`。后两项指**未来发布**可能需要续接的来源数和网关重绑。确认失效范围后，如 `invalidations` 非零，原请求需加 `confirmInvalidations` 并填入该数量。保留原 `revision`，补 `apply:true` 才保存草稿。无变化时不重复写入。
4. 默认选唯一回归包系列的最新版本。`choose_pack` 时在 `packId` 选择所需系列的最新记录 ID，`pack_required` 时先建立回归包。检查 `regression`、`gateEligible` 和 `evaluationId`。已保存但没有可用评估时，按既有流程运行回归。回归通过只说明该包得到预期结果，实际控制覆盖仍看已发布版本。
5. 沿用 `POST /ai-security/publish` 独立审核。由未修改当前目录的负责人或复核人核对 `expectedRevision`、`evaluationId` 和 `note`。请用非敏感审核代号。发布后重新读取 `setup`，按新版本检查接收和网关。旧版 `legacy_verified` 仅用于核验历史发布，不代替新版本审批。

| 选填字段 | 每组最少需要提供的内容 |
| --- | --- |
| `leases` | `principals` 和/或 `documents` 的序号数组，实际授权到期时间 `expiresAt` |
| `terms` | `models` 和/或 `tools` 序号数组，条款凭证摘要 `evidenceSha256`、有效期 `expiresAt` 及经核实的 `zeroRetentionNoTraining:true`。不同条款分组填写 |
| `documents` | `document` 序号与客户核验的 `sha256`。已有文档摘要只缺租期时只填 `leases` |
| `models` | `model` 序号、`version`、`sourceRef`（`artifact:` 加非敏感标识）和独立核验的 `artifactSha256` |
| `trustedScanners` | 负责人核准的 `id`、Ed25519 公钥 `publicKey`（64 位小写十六进制）和扫描策略摘要 `profileSha256`。不从报告自动信任签名方 |
| `scans` | `model` 序号、`reportSha256`、`outcome`、`scannedAt`、`expiresAt` 和 `signature`（128 位小写十六进制）。不提交报告原文 |
| `openaiChat` | 确认支持 `openai_chat` 的模型序号数组。没有确认就留空 |

以下时间和序号仅演示按同一到期日分组的预览，不能作为授权依据。

```json
{
  "revision": 2,
  "leases": [
    {"principals": [1, 2], "documents": [1], "expiresAt": "2027-01-01T00:00:00Z"}
  ],
  "apply": false
}
```

默认在各组前提齐备时分别启用授权期限、文档摘要和零保留禁训练策略。显式 `enforceCompletePolicies:false` 可略过本次自动收紧，不会关闭已启用的策略。未要求扫描的模型可能显示 `scan:"not_required"`，这仍然无法满足 `signed_model_scan` 覆盖要求。

客户侧扫描器用 [ModelScanSignatureMessage](../backend/pkg/aisecurity/artifact_model_scan.go) 对应的规范消息签名，结果为 `completed_pass` 或 `completed_fail`，时效最多 7 天。后端从模型固定信息和已信任公钥还原签名上下文，验证签名、结果时效及更新顺序。有效失败结果会阻止该模型通过准入。旧的通过结论不能覆盖更新的失败结果。一般制品发现、文件校验、回归通过都不能替代这份签名。

## 客户侧 AI 回执

负责人向 `POST /ai-security/automation/intake` 提交 `{}`，仅处理 `needsBinding` 中的应用。返回空数组时无需新建来源。

批量登记时将这个响应原样交给客户侧命令的标准输入。每个工作区单独使用一个已有的 `0700` 私有目录。命令离线检查应用序号、剩余容量及版本，为每个缺项生成独立的 `revision-N-application-M.token`，同一修订可重复执行。不会替换已有令牌或向平台自动提交。若某个文件不可用，核对权限后重新运行，前面成功创建的文件会复用。

```sh
scarlet-ai-security-receipts -registration -token-dir /customer/secrets/receipts < intake-plan.json
```

也可单独指定一个应用。以下示例使用已发布修订 2 和应用序号 1。

```sh
scarlet-ai-security-receipts -registration -published-revision 2 -application 1 -token-file /customer/secrets/r2-app1.token
```

命令只输出登记用的 `publishedRevision` 和 `bindings`（每项包含 `application` 与 `tokenDigest`）。负责人可合并同一修订下的多项，提交到 `intake` 预览，核对后加 `apply:true`。同一负责人重放相同登记不会轮换已有令牌。令牌文件和令牌值不进配置请求。新版本需按新的 `needsBinding` 使用独立文件重新核对。来源达容量上限时由负责人处理旧来源，不自动吊销。

客户侧用专用令牌预检，再由进程管理器持续投递已投影的结果流。预检使用认证头，不读取业务文件。`-interval` 默认 30 秒，可选 30 秒到 24 小时。`-local` 只用于本机回环 HTTP 验证。

```sh
scarlet-ai-security-receipts -platform https://platform.example -token-file /customer/secrets/r2-app1.token -check-ready
scarlet-ai-security-receipts -platform https://platform.example -token-file /customer/secrets/r2-app1.token -follow -audit-file /customer/receipts.results.jsonl
```

`intakeReady` 表示已登记且有剩余容量。`executionObserved` 只按本次已发布目录下最近 7 天的实际执行回执判定。预检、监听心跳、旧日志重放均不能代替新执行。

## 初始化客户网关

1. 重新读取 `setup`。候选身份仅来自应用与主体双向授权。唯一候选会自动选择，多候选必须由负责人指定。对照同版本目录确认实际身份，避免按序号猜测用途。
2. 向 `POST /ai-security/automation/gateway` 发送含 `publishedRevision` 的预览。下例演示两条人工选择，仅在对应应用确有授权时填写。默认按应用限速 60 请求/分钟、60,000 令牌/分钟，可设置 `requestsPerMinute` 和 `tokensPerMinute`。不计费，不自动授予工具、文档检索或缓存权限。

```json
{
  "publishedRevision": 3,
  "bindings": [
    {"application": 1, "principal": 2},
    {"application": 2, "principal": 4}
  ],
  "apply": false
}
```

3. `gatewayBlockers` 为空时，负责人可用 `apply:true` 初始化。此入口只创建初始配置，已配置的网关（含已停用的网关）沿用既有的版本化配置流程。使用 `profiles` 返回的环境变量名在客户侧注入真实地址和密钥。相同的端点引用可合并，同组提供商和区域须一致，最多 8 组。
4. 在已有[客户网关部署](ai-gateway-bifrost.md)中，使用 `-auto-profile-revision N` 让节点按同版本的 `-catalog` 生成配置，替代手工 `-bifrost-profile`。变量名形如 `SCARLET_GATEWAY_R3_DEST_1_URL` 和 `SCARLET_GATEWAY_R3_DEST_1_KEY`。生产环境继续使用 HTTPS、受管 Bifrost、节点凭证、客户侧隐私密钥和审核日志。初始化不签发节点凭据，不启动节点或发送模型请求。
5. 节点上线后检查 `recent_healthy_node` 的 90 秒健康窗口，再看按应用统计的 `recent_execution_receipt`。市场信息和需人工判断的条款仍见[市场准备度](ai-market-readiness.md)。技术覆盖不代表法律结论。


## 本地样例的监听范围

[内部网络覆盖文件](../docker/compose.runtime-internal.yaml) 只适用于已登记的本地样例。它移除样例的宿主端口，保留与本地控制台的内部通信。不要用默认样例端口判断监听状态。先在仓库根目录离线检查，不打印展开的凭据。

```sh
docker compose \
  --env-file .env.scarlet-local --env-file .env.scarlet-runtime \
  --env-file .env.scarlet-flow --env-file .env.scarlet-integrations \
  -f compose.local.yaml -f compose.sample.yaml -f compose.runtime.yaml \
  -f compose.flow-sample.yaml -f compose.service-sample.yaml \
  -f docker/compose.runtime-internal.yaml config --quiet
```

先确保独立来源凭据、样例 TLS 文件和客户侧 `SCARLET_OTLP_PRIVACY_KEY` 已配置。令牌和私钥保存在客户侧受限目录。内部网络文件须放在最后。仅需恢复本地已部署实例时，按上述顺序使用同一组配置文件，限于 `runtime-java`、`runtime-python`、`trace-java`、`trace-python`、`runtime-edge-java`、`runtime-edge-python`、`flow-sample`、`service-sample-a`、`service-sample-b`。Wazuh 仍按既有队列和独立来源配置。请用 `automation/status` 查看监听状态，无需产生模拟业务或访问额外的本机端口。
