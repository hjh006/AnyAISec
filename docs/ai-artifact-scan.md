# 模型权重与数据集扫描结果接入

客户侧扫描器完成扫描后，事件桥可将制品发现发送到赤翎的 **运营与处置 → 安全事件**。正信号创建或更新现有 G03 检查，进入责任团队、证据、整改和独立复核流程。文件完整性核验由客户节点直接完成。恶意代码、来源和数据集内容等专项扫描仍由客户批准的工具执行。

## 定时校验客户侧文件

适用于客户希望自动发现已批准的模型权重或数据集文件是否发生变化的场景。每个来源、资产和制品类型对应一个稳定文件。多个分片分别登记，不要让两个作业用同一组标识轮流覆盖结果。

1. 在客户节点把制品挂到受信任的只读目录。用 `SCARLET_ARTIFACT_LOCAL_FILE` 指向规范绝对路径，必须是非空普通文件。不能经过软链接。
2. 从独立的受控登记记录注入 `SCARLET_ARTIFACT_EXPECTED_SHA256`，使用 64 位小写十六进制。不要在每次启动时从待检文件生成预期值。更新版本时先复核制品和变更单，再更新登记值。
3. 注入独立的 `security_events` 来源令牌 `SCARLET_OPERATIONS_TOKEN`。将下例的资产编号和平台源站换成工作区实际值。类型可用 `model_weights` 或 `dataset`。

```sh
scarlet-event-bridge -format ai_artifact_integrity -url https://scarlet.example \
  -artifact-kind model_weights -asset-id 42
```

可先加 `-check-config` 离线核对参数，或加 `-check-ready` 检查平台授权。两种检查均不打开文件。`-once` 执行一次，比对不符或读取失败时尝试上报后以非零退出。常驻时首次获准即校验，之后默认每 15 分钟一次。`-interval` 可设 30 秒至 24 小时。默认上限为 8,192 MiB，`-max-artifact-mib` 可设 1 至 262,144。每轮只读一个文件，按 128 KiB 分块处理，读取间检查 30 分钟时限，不反序列化文件，不写副本。底层文件系统阻塞可能推迟取消，应挂载可靠的本地存储。

每次校验只提交结构化状态、类型、检查方式、平台资产编号、时间、周期和发现计数。路径及两个摘要均留在本地。首次不符创建检查。相同问题连续出现时合并提醒，整改、复测或提交后再发现会补证或退回复核。已经通过的检查再出现新问题时另开一轮。后续比对一致只更新运行状态，不能替代独立复测和审核。

## 准备输入

从已批准的模型或数据集登记记录取得制品类型、完整 SHA-256 和扫描器标识。命令中的这些值用于独立比对，应从登记记录读取。模型分片和数据集目录可用客户约定的确定性清单摘要，扫描侧与登记侧使用同一摘要口径。

在客户侧把扫描器输出映射为以下 JSON。保留实际扫描时间，并为每次报告和每条规则提供稳定的标识。标识为 1–80 位字母、数字或 `_.:-`，首位为字母或数字。每份报告最多 64 KiB、32 条发现。扫描时间须在过去七天至未来五分钟内。

```json
{
  "version": "scarlet-artifact-scan-report-v1",
  "scannerId": "approved-scanner",
  "reportId": "scan-20261202-001",
  "artifactKind": "model_weights",
  "artifactSha256": "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
  "observedAt": "2026-12-02T04:20:00Z",
  "findings": [
    {"ruleId": "serialization-policy", "class": "unsafe_serialization", "severity": "high", "count": 1}
  ]
}
```

等级可选 `low`、`medium`、`high`、`critical`，计数为 1 至 10 亿之间的整数。类型与分类如下。

| 制品类型 | 支持分类 |
| --- | --- |
| `model_weights` 模型权重 | `unsafe_serialization`、`embedded_malware`、`integrity_violation`、`provenance_violation`、`known_vulnerability` |
| `dataset` 数据集 | `sensitive_data`、`poisoning_indicator`、`embedded_malware`、`integrity_violation`、`provenance_violation`、`known_vulnerability` |

报告标识、规则标识和扫描器标识经过摘要处理。发送内容包含制品摘要、类型、分类、等级、计数、扫描时间及可选工作区资产 ID。原始报告、扫描日志、路径、凭据、模型权重和数据集行留在客户侧。

## 预览与发送

先离线检查将发送的每条规范化事件。命令参数使用实际登记值，输入文件只包含上述扫描摘要。

```sh
scarlet-event-bridge -format ai_artifact_scan -project-only \
  -artifact-kind model_weights -artifact-sha256 "$APPROVED_ARTIFACT_SHA256" \
  -scanner-id approved-scanner -file normalized-scan-report.json
```

正式发送时，工作空间负责人先为该扫描器在安全运营创建独立 `security_events` 来源。由客户运行环境注入 `SCARLET_OPERATIONS_TOKEN`。配置固定 HTTPS 地址，并在已确认制品关联时传入现有工作区资产的数字 ID。

```sh
scarlet-event-bridge -format ai_artifact_scan -url 'https://scarlet.example' \
  -artifact-kind model_weights -artifact-sha256 "$APPROVED_ARTIFACT_SHA256" \
  -scanner-id approved-scanner -asset-id 42 -file normalized-scan-report.json
```

整份输入通过校验后，事件按发现逐条提交。遇到部分投递时，在有效时限内用相同报告、同一来源和同一资产重试，重复事件保持幂等。制品摘要参与核对范围，同一规则作用于不同制品时分别建证。空发现清单产生零条事件，已有检查继续按来源复测和独立复核要求处理。

平台的来源鉴权验证提交方。制品摘要比对基于登记记录及报告声明，扫描器签名、真实覆盖面和商业工具字段映射需在客户联调中核实。原始厂商报告与通用 CycloneDX 文件需在客户侧映射为此版本的摘要格式。

## 自动获取已完成的扫描报告

在客户节点设置 `SCARLET_ARTIFACT_SCAN_API_URL` 和独立只读令牌 `SCARLET_ARTIFACT_SCAN_API_TOKEN`，并注入平台来源令牌 `SCARLET_OPERATIONS_TOKEN`。客户接口返回上方约定的单份 JSON 报告，使用固定 HTTPS 地址，不含查询参数，与平台分开部署。

```sh
scarlet-event-bridge -format ai_artifact_scan -url https://scarlet.example \
  -artifact-kind model_weights -artifact-sha256 "$APPROVED_ARTIFACT_SHA256" \
  -scanner-id approved-scanner
```

`-check-config` 仅检查本地配置。`-check-ready` 仅核对平台侧授权。`-once` 读一次。持续模式默认每 15 分钟读一次，`-interval` 允许 30 秒至 24 小时。标签、扫描器和摘要由客户独立核定，不能由报告自证。更换制品后需核对摘要。原始报告仅用于内存投影，尚未确认的结果先尝试补送，进程重启后按稳定事件标识去重。空报告不生成通过凭证。该流程不代替客户的扫描引擎或模型签名准入证明。

## 怎样区分运行状态与扫描结论

自动获取报告和定时校验文件时，每轮读取前都会[先确认授权](automation.md#客户接口与文件的启动检查)。负责人撤销来源或失去权限后，无法取得新确认。报告需保留原始扫描时间，重复拉取同一份报告不能延长其七天有效期。已签发来源的人工文件投递仍走原有事件通道。

工作区成员可用 `GET /api/v1/workspaces/{slug}/automation/artifacts?limit=100` 查看有效来源的最新结果。按来源、资产、类型、方法区分。`hasMore` 为真时用 `nextAfter` 作为下一页的 `after`。正信号事件和审计记录按原有机制另行保留。`GET /api/v1/workspaces/{slug}/automation/status` 的 `operations` 通道按来源汇总。

| 检查方式 | 状态 | 应做的事 |
| --- | --- | --- |
| `local_sha256` | `matched` 或 `mismatch` | 不一致时核查本地文件和批准版本。不要直接以当前文件覆盖登记摘要 |
| `scanner_report` | `no_findings` 或 `findings` | 查看上次扫描时间及发现条数。零发现只代表这份报告的结果 |
| 两种方式 | `error` | 检查来源、权限、大小、时间和数据格式。上次有效的 `lastScanAt`、`lastFindings` 保留，第一次就失败时不返回这两个值 |
| 两种方式 | `stale=true` 或 `authorizationRequired=true` | 当前轮次已达到 60 分钟与三倍周期中的较大值、上次扫描已满七天，或需要负责人重新授权。先确认原因再恢复 |

客户节点和平台需要同步时钟。上报的检查时间允许往前五分钟、往后一分钟。旧结果不能覆盖新结果，相同扫描时间的发现数也不能改写。来源失联或平台没有确认回执时，从最近的有效时间和节点运行状态排查，不能据此认定零发现。
