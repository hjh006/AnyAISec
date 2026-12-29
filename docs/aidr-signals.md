# AIDR 终端与多源信号接入

从赤翎 AIDR 工作台签发专用来源令牌。每个令牌只能向一个工作区和一个通道写入信号。负责人可以撤销令牌，重建时要重新配置采集器。端侧和第三方消息均为调查线索，不能触发网关凭据隔离或证明工具已执行。请只在已授权设备和数据源上启用。

## 准备采集器

在下载目录获取 `aidr-collector-<os>-<arch>.tar.gz` 及 `aidr-collector-sha256.txt`，按组织发布清单核对摘要。支持 macOS（darwin）、Linux、Windows 的 amd64 和 arm64。Windows 程序带 `.exe`。从源码构建可在 backend 目录执行 `go build -trimpath -o aidr-collector ./cmd/aidr-collector`，发布全部平台用 `sh cmd/aidr-collector/package.sh /path/to/downloads`。

在工作台生成来源时选择通道，或由负责人通过现有工作区 `POST /operations/sources` 提交以下结构。名称为 `source-` 加 32 位小写十六进制字符。

```json
{"name":"source-1d1c3ab4bc5114ab0e81f183b32a6fc1","kind":"aidr","signalChannel":"endpoint","ownerTeam":"security"}
```

将一次性令牌通过部署环境注入 `SCARLET_AIDR_TOKEN`，不写进命令行、扩展或日志。平台地址使用固定 HTTPS 根地址，拒绝路径、重定向及代理。仅隔离测试可给 watch 或 feed 传 `-local` 允许回环 HTTP。示例中的 `SCARLET_URL` 为服务地址。每个通道使用独立的签发令牌。

## 设备关联

同一设备在各来源使用相同的本地设备标识。优先使用统一的资产管理代号或已登记的设备 ID。在客户内网投影节点设置 `SCARLET_ENDPOINT_KEY_HEX`（32 字节随机密钥的十六进制表示）、`SCARLET_ENDPOINT_SCOPE`（本组织唯一范围）、`SCARLET_ENDPOINT_DEVICE_ID`，执行以下命令得到 64 位设备代号。

```sh
./aidr-collector -mode device-ref
```

与原终端代理使用相同范围、密钥及设备 ID 时，代号相同。仅将该设备自己的代号作为 `SCARLET_AIDR_DEVICE_REF` 部署到设备，不下发共享投影密钥。跨源关联仅依据同一工作区内相同设备代号。控制台再按工作区生成展示代号。异构标识须先在客户侧映射，名字相似、时间接近都无法证明属于同一设备。

## 受管编程工具和桌面助手

使用 endpoint 通道。首次采样上报当前可见的已知 AI 进程，后续按变化报告发现与消失，默认每五秒采样一次。仅使用平台支持的完整可执行文件名，不采参数、命令、代码、模型输入输出、文件和账号。采样不完整时只能新增发现，不能推断进程消失。短于采样周期的进程、未识别别名、通用解释器和浏览器内插件可能不可见。发现进程不代表刚启动或确实进行了模型调用。

```sh
./aidr-collector -mode watch -preview -once
./aidr-collector -mode watch -url "$SCARLET_URL" -interval 5s
```

可将第二条命令交给企业终端管理系统运行并监控退出码。停止进程即停止采集。网络临时故障最多尝试三次，事件代号不变。连续失败会退出并报告未确认，进程状态只保存在内存中，恢复后重新采样，离线期间的中间动作可能缺失。

## 受管浏览器

使用 endpoint 通道。默认扩展没有消息权限。`--aidr` 在[受管页面](managed-browser-ai-dlp.md)的既有检查上增加本机消息桥，仅适用于配置的主框架及表单。示例在解压包目录执行，扩展 ID 由浏览器企业部署确定。

```sh
python3 browser-ai-dlp/pack.py --origin https://assistant.example.org --page /managed-chat \
  --mode block --category email --category phone --version v1 --aidr --output managed.zip
./aidr-collector -mode browser-enroll -url "$SCARLET_URL" -extension-id "$EXTENSION_ID"
./aidr-collector -mode browser-manifest -extension-id "$EXTENSION_ID" > com.anyaisec.aidr.json
```

先将程序置于固定目录，按[Chrome Native Messaging](https://developer.chrome.com/docs/extensions/develop/concepts/native-messaging) 或 [Edge 本机消息](https://learn.microsoft.com/en-us/microsoft-edge/extensions/developer-guide/native-messaging)部署受管扩展与对应浏览器的宿主清单，限制允许的扩展 ID 为已批准的一个。宿主清单绑定生成清单时程序的绝对路径。Windows 写入 UTF-8 无 BOM 文件，并按浏览器配置本机消息注册表。扩展 ID 变化后重新登记。撤销部署时撤销令牌，移除扩展和宿主注册，再删除专用登记文件。

登记命令使用当前用户配置目录中的 `AIDR/native.json` 保存固定地址、设备代号、扩展 ID 和专用令牌。macOS 位于 `~/Library/Application Support`，Linux 使用 `$XDG_CONFIG_HOME` 或 `~/.config`，Windows 使用 `%AppData%`。仅接受当前用户私有文件，Windows 需预先限制目录 ACL 到用户和 SYSTEM。不会覆盖旧文件，轮换时先撤销旧令牌、移除旧登记文件后重新登记。

消息只含 `ai_usage`（提交尝试）或 `policy_block`（本地策略阻断）。单次表单操作可能有多个检查。消息不含 URL、检测类别、提示词、附件和表单内容。消息桥失败时浏览器控制台提示回执缺失，不改变本地阻断或放行决策。未部署本机消息或未接入的站点没有信号。浏览器自动化测试使用隔离配置与模拟宿主边界，生产验收需核对真实宿主和平台回执。

## 安全平台与身份事件

使用 edr、xdr、siem 或 identity 通道。适配器在客户侧逐行读取 JSONL，每行一个原始对象，最大 1 MiB。由客户现有导出程序筛选批准的事件、处理分页、时间范围和进度；不得将原始告警直接提交平台。投影节点使用前述范围和密钥。预览模式不连接平台。

```sh
./aidr-collector -mode feed -source edr -format normalized -preview < alerts.jsonl
./aidr-collector -mode feed -source edr -format normalized -url "$SCARLET_URL" < alerts.jsonl
./aidr-collector -mode feed -source siem -format wazuh -url "$SCARLET_URL" < wazuh.jsonl
./aidr-collector -mode feed -source xdr -format defender -url "$SCARLET_URL" < defender.jsonl
./aidr-collector -mode feed -source identity -format entra -url "$SCARLET_URL" < signins.jsonl
```

| 输入格式 | 范围和字段 |
| --- | --- |
| normalized | 四类来源通用，严格接收 id、deviceId、observedAt、severity。时间使用 RFC 3339，级别为 P1/P2/P3 或 critical/high/medium/low/informational |
| wazuh | SIEM 单条 Wazuh 告警，使用 id、agent.id、timestamp、rule.level。级别 10–15 映射 P1，7–9 映射 P2，1–6 映射 P3 |
| defender | EDR 或 XDR 的 [Graph 警报](https://learn.microsoft.com/en-us/graph/api/resources/security-alert?view=graph-rest-1.0)，使用 id、createdDateTime、severity 及 [deviceEvidence](https://learn.microsoft.com/en-us/graph/api/resources/security-deviceevidence?view=graph-rest-1.0) 的 azureAdDeviceId，缺少时用 mdeDeviceId。仅接受唯一明确设备 |
| entra | identity 的 [Graph 风险登录记录](https://learn.microsoft.com/en-us/graph/api/resources/signin?view=graph-rest-1.0)，使用 id、createdDateTime、deviceDetail.deviceId、riskLevelDuringSignIn。仅接受 low、medium、high，请在源端过滤无风险或未评估记录 |

通用格式示例，投递前换成真实事件及观察时间。

```json
{"id":"record-831","deviceId":"device-203","observedAt":"2026-12-22T01:00:00Z","severity":"high"}
```

## 回执与排障

`POST /api/v1/aidr/signals` 使用来源 Bearer 令牌、32 位小写十六进制 `X-Scarlet-Receipt-Nonce` 与 JSON。请求最大 1024 字节，只接受 eventRef、entityRef、source、kind、severity、product、observedAt，时间在过去 24 小时内，最多允许快 60 秒。每条已提交记录返回 ID、事件引用、接收时间与重投标记，采集器核对回执绑定。每个工作区按来源和事件引用去重，相同事件改变内容返回 409，记录不同事件须使用独立的来源事件编号。未确认时从提示的行重新交付同一份输入，不更换事件编号。仅新事件计入租户观察额度，暂停或停用的租户不接受写入。保留期 7 天，查询立即过滤过期数据，后台分批清理。来源端需保留受控的完整证据，以便调查时按原始事件核对。
