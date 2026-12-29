# 模型、Skills 与 MCP 制品准入

接入步骤见[客户侧签名组件清单、版本变更和时效](customer-assurance.md#组件清单和变更)。

按工作区登记经独立核实的发布者公钥、制品版本、来源和摘要。工作台分别显示已保存草稿和已发布目录的签名校验与目录比对结果。对需要强制准入的受管 MCP 工具，在已发布的 `policy.artifactProvenance.requiredMcpToolIds` 中放入现有工具 ID。

## 生成完整包证据

在发布侧将本次交付的 Skill 或 MCP 完整文件打包为 ZIP。包括实际随包交付的脚本与依赖清单。保持 ZIP 和定义文件在取证过程中不变。

```sh
cd backend
go run ./cmd/ai-artifact-evidence -package '/path/to/release.zip'
go run ./cmd/ai-artifact-evidence -package '/path/to/release.zip' \
  -mcp-definitions '/path/to/approved-tool-definitions.json'
```

本机输出存有 ZIP 原字节的 `packageSha256`、普通文件路径和每个文件的摘要，以及按文件路径排序的清单摘要 `manifestSha256`。报告含文件名，按客户侧制品证据管理。支持单包 128 MiB、最多 4096 个条目、展开总量 256 MiB。归档损坏、重复或冲突路径、异常名称、链接和内容不完整会使取证失败。工具逐个验证归档成员，无需在本机解压。

MCP 定义文件是发布侧批准的完整 Tool 对象 JSON 数组。仅放入该目录工具的全部允许动作，每个动作对应一个对象。报告的 `mcpDefinitionDigests` 写入工具的 `definitionDigests`，`mcpDefinitionsDigest` 写入版本声明。外置依赖、远程下载和运行环境需要发布方提供对应证据。端侧 Skills 盘点使用负责人登记的设备专属基线核对来源上报的标记指纹，受管 Skills 准入另外核对整包和文件清单。

## 受管 Skills 签名与读取

将 `SKILL.md` 放在 ZIP 根目录。使用 `kind: skill` 声明，`assetId` 格式为 `运行环境:名称`，现有 `digest` 使用报告中根目录 `SKILL.md` 的文件摘要。设置 `skillPackage.archiveSha256` 为 `packageSha256`，`skillPackage.manifestSha256` 为 `manifestSha256`，并登记 `skillPackage.expiresAt`。通过 `skillApplications` 将 Skill 关联到允许读取的已启用应用。

签名原文使用以下十行，行之间用 LF，末尾没有换行。有效期使用 UTC 的 RFC 3339 格式，与 Go 的 `time.RFC3339Nano` 格式一致，例如 `2026-12-31T12:00:00Z`。

```text
scarlet-skill-package-v1
skill
<assetId>
<publisherId>
<version>
<sourceRef>
<digest>
<archiveSha256>
<manifestSha256>
<expiresAt>
```

发布目录后，受管启动器从当前可信发布取得目录文件、目录摘要和应用标识，通过 CLI 或 `aisecurity.ReadManagedSkill` 读取批准的成员。目录文件由部署账户管理，访问权限只开放给所有者。目录摘要和应用标识由启动器从可信部署获取。

```sh
go run ./cmd/ai-artifact-evidence -package /path/to/approved-skill.zip \
  -catalog /path/to/current-catalog.json -catalog-digest "$SCARLET_SKILL_CATALOG_DIGEST" \
  -application approved-assistant -skill codex:sample-skill -skill-version v1
```

默认只将验证过的 `SKILL.md` 写入标准输出。`-member` 允许显式读取同一 ZIP 中另一个普通文件。单个成员上限为 4 MiB，根目录 `SKILL.md` 上限为 64 KiB，并须是非空 UTF-8。准入先核对当前目录和发布者，验证整个 ZIP 与文件清单，再重读目录并核对撤销、到期、目录切换和应用关联变化。拒绝时退出失败且无正文输出。调用方直接使用准入返回的字节。

受管入口适用于接入该 CLI 或库的启动器。已有员工 IDE、第三方 Skills 加载器和独立复制文件流程需要分别接入，后续执行、隔离和脚本权限由启动器控制。

### 设备盘点的比对依据

部署人员可以在客户环境使用 `scarlet-endpoint-agent -mode skill-baseline` 读取批准的完整包并生成设备专属的预期指纹。工作区负责人登记该结果后，工作台对当前发布目录中有效的声明统计近期设备观测。某份声明显示零条匹配、零条不符时，表示缺少可比较的当前观测。离线命令、登记接口和撤销流程参见[端侧 AI 发现的基线登记](endpoint-channel-enforcement.md#登记已发布制品的设备基线)。

## MCP 签名与受管执行点

在目录工具设置 `protocol: mcp_http`、`version`、`sourceRef`、`integrityDigest` 和完整 `definitionDigests`。`version` 用最多 80 字节的字母、数字、点、下划线或连字符标识，首字符为字母或数字。`integrityDigest` 使用实际部署 ZIP 的 `packageSha256`。选择经过验证的固定 HTTPS 工具地址和受保护的服务凭据。

发布方使用 Ed25519 签署以下八行 UTF-8 字符串。行之间用 LF，末尾没有换行。

```text
scarlet-artifact-v2
tool
<assetId>
<publisherId>
<version>
<sourceRef>
<digest>
<mcpDefinitionsDigest>
```

用 128 位小写十六进制 `signature` 登记声明。`version`、`sourceRef`、`digest` 和 `mcpDefinitionsDigest` 都须与当前工具匹配。工作区管理员独立核实并登记发布者公钥，再按现有回归及独立复核流程发布。已有 v1 声明继续用原签名格式，并在资产盘点提供来源于目录的证据。

受管执行端用 `aisecurity.BindMCPArtifact` 包装绑定到不可变版本的 MCP 处理器，或在客户可信接入层实现相同契约。执行端独立确定真实部署版本和原包摘要。每个请求在交给工具前比较网关的 `X-Scarlet-Mcp-Expected-Version` 及 `X-Scarlet-Mcp-Expected-Sha256`，不符时返回 409。符合时返回端点自己的 `X-Scarlet-Mcp-Deployed-Version` 与 `X-Scarlet-Mcp-Deployed-Sha256`。同一地址后面的每一个实例均需实施检查。部署值来自独立测量，禁止直接回显请求值。启用前确认服务身份、路由和版本的绑定。

赤翎会在实际调用前先审核签名和目录，再从固定目标取得 `tools/list` 并核对部署版本、包摘要及所有已批准动作的完整定义。实际 `tools/call` 仍须满足工具授权和独立批准，调用响应须带相符的部署值。前置校验失败时不会发送工具动作。已发送后若缺少匹配证明，输出被抑制并记录未知结果，外部业务状态由目标系统核对。运行回执记录校验范围和阶段。

紧急停止继续使用工具授权撤销或任务停止。发布方撤销后，保持 `requiredMcpToolIds`，移除对应声明和受影响公钥，并按现有发布门禁同步变更。需要发布明确的停用状态时，也停用对应工具。新请求和在途结果会按当前发布和授权复核。实际运行进程的证明由客户可信部署层提供，使用本契约前应在客户环境验收签名失效、版本漂移、节点切换和撤权。

完整包文件摘要可用于完整性与变更核对。模型权重、训练数据集、组件漏洞及恶意内容由客户批准的扫描器检查。

## 模型扫描准入

对需要强制扫描准入的模型，在目录模型条目填入准确的 `id`、`version`、`sourceRef` 和 `integrityDigest`。最后一项使用已批准制品的完整 SHA-256。分片模型的摘要应采用扫描与发布双方约定的确定性清单口径。

在现有策略 `policy.artifactProvenance.modelScan` 中填写以下字段。

| 字段 | 内容 |
| --- | --- |
| `requiredModelIds` | 需要扫描准入的目录模型 ID。只有启用的模型会阻止发布。 |
| `scanners` | 每项包含 `id`、`publicKey` 和 `profileSha256`。公钥采用 Ed25519 的 64 位小写十六进制，`profileSha256` 是获准扫描配置的 SHA-256。扫描器标识和公钥须与发布者不同。 |
| `attestations` | 每个模型最多一项。填写下方签名原文对应字段及 `signature`，使用扫描器私钥签署。签名编码为 128 位小写十六进制。 |

工作区负责人登记或撤销扫描器、公钥、获准配置和模型范围。经办人可以登记签名结果。扫描器在实际扫描完成后只签署明确结论，`outcome` 为 `completed_pass` 或 `completed_fail`。`reportSha256` 固定客户侧原始报告，`expiresAt` 须晚于 `scannedAt`，最长有效期为七天。扫描结果保存原始报告以便独立复核。[事件桥扫描接入](ai-artifact-scan.md)可继续投递发现。

签名原文为以下十一行 UTF-8 字符串，行之间用 LF，末尾没有换行。时间转为 UTC 并采用 Go 的 RFC 3339 Nano 格式。`aisecurity.ModelScanSignatureMessage` 可生成同样的签名原文。

```text
scarlet-model-scan-v1
<modelId>
<modelVersion>
<sourceRef>
<artifactSha256>
<scannerId>
<profileSha256>
<reportSha256>
<outcome>
<scannedAt>
<expiresAt>
```

独立发布前核对全部启用且要求准入的模型。证据必须签名有效、在有效期内、获准配置匹配、精确绑定目录中的制品版本、来源及摘要，且扫描结论为 `completed_pass`。已有制品 API 分别返回草稿和已发布目录的扫描准入状态。证据过期、扫描器撤销或制品变更后需要采用新证据重新发布。

受管网关和运行时在模型请求发出前重新核对已发布目录和证据时效。启用策略前，应先更新使用该目录的运行节点。准入验证的是签名报告与目录固定值，远端服务实际加载的权重需由部署方独立证明。报送内容使用报告摘要，原始报告、数据集、权重及签名私钥保存在客户环境。
