# USB、打印与剪贴板接入

Windows 执行器提供 USB、打印与剪贴板相关接入。平台策略、独立审批、设备绑定、回执及导出支持上述三通道；原生观察与显式受控动作分别记录。Windows 二进制交叉编译和合成协议测试不能替代 Windows 设备实测，实际功能和兼容性需在授权设备上验证。

## 执行范围

| 通道 | Windows 原生观察 | 受控动作的检查点 | 已知覆盖边界 |
| --- | --- | --- | --- |
| USB | 可移动卷变化 | `CopyUSB` 写入已验证的可移动卷前 | 插拔不代表文件外发；`DRIVE_REMOVABLE` 不覆盖全部 USB 总线设备或固定型 USB 硬盘。其他应用直接写盘不经过此受控入口。 |
| 打印 | 已有队列任务的有界元数据轮询 | 受控文本调用 GDI `StartDocW` 之前 | 不读取第三方 spool 正文，不删除或暂停第三方任务；提交成功仅证明入队，不能证明纸张打印完成。短任务可能在轮询间隔内遗漏。 |
| 剪贴板 | 监听注册后的新变化，有界 Unicode 文本在源端分类 | `EmptyClipboard` / `SetClipboardData` 之前 | 普通应用的变化通知发生在写入后，不作为预阻断证据；只覆盖当前交互用户窗口站，不能代表其他会话或全部格式。 |

`controlled_operations` 只保护通过执行器/同一 SDK 的显式动作。`observation` 不执行阻断。`native_control` 仅覆盖[已登记的固定原生目标](windows-enterprise-native-controls.md)，需按设备、系统版本、批准范围、配置回读和功能验证逐项评估。剪贴板 `session_response` 另按[交互会话](windows-clipboard-session.md)核对。原生观察 API、边界和官方依据见[原生观察说明](windows-native-endpoint-observation.md)。

## 平台工作流

1. 负责人在“运营与处置”登记独立的安全事件来源。每台终端使用独立来源令牌和固定客户侧 HMAC 设备引用；首次心跳绑定后不可用同一来源换设备/操作系统。
2. 执行器心跳报告编译具备的能力；界面同时列出最近心跳、来源是否有效、观察范围和执行范围。超过5分钟没有新心跳保持离线/未知，不能从最后一次配置推出当前仍在监测。
3. 在“数据外发与事件调查 → USB、打印与剪贴板策略”中选择实际设备/通道。策略支持监测、阻断指定敏感类别、阻断全部受控动作。策略含来源、设备、范围、规则、版本、摘要、有效期和理由。
4. 不同人员独立批准。修改建立新版本；批准新版本后旧版本失效。最长有效期24小时，从申请创建时计算，迟延批准不会延长原有效期。禁用来源、撤销、超时或能力变化不能继续作为当前执行依据。
5. 执行器下载当前有效策略并上报 `policy_loaded` 回执。该回执只证明执行器报告已加载，界面不把它等同实际阻断事件。
6. 每个受控动作先保存本地不可重复的 intent；内容在本机检查。正常动作先完成同步元数据审计，才调用原生接口，再保存完成或失败事件。敏感/未知决定不调用原生接口；阻断期间审计失败也不会放行。
7. 执行后审计离线时保存脱敏 outbox，明确报告“动作完成，最终审计待回传”，不得再次执行打印/复制来重试审计。`replay` 只发原事件，不调用终端动作。历史回传只表示原时点事实，不提升当前部署状态或自动关闭检查。
8. 冻结策略证据，导出 HTML/JSON：策略及独立决定、设备和来源范围、回执、实际事件、预算截断、缺口及快照摘要分别保留。反馈及后续状态不回写冻结快照。

## Windows 执行器

下载路径为 `/downloads/scarlet-endpoint-agent-windows-amd64.exe` 和 `/downloads/scarlet-endpoint-agent-windows-arm64.exe`，由应用镜像从同一源码构建。没有捆绑驱动，不自动注册服务、修改系统策略或安装证书。Windows Defender/系统签名检查仍由终端既有管理规则处理。

执行前在受保护的部署环境中配置以下值；令牌不要放在 URL、命令行参数、源代码或证据文件中。

| 环境变量 | 用途 |
| --- | --- |
| `SCARLET_OPERATIONS_TOKEN` | 平台一次性显示的该设备来源令牌 |
| `SCARLET_ENDPOINT_KEY_HEX` | 客户本地生成并保护的32字节HMAC密钥，64位十六进制 |
| `SCARLET_ENDPOINT_SCOPE` | 固定业务/部署作用域，1–80字符 |
| `SCARLET_ENDPOINT_DEVICE_ID` | 固定源端设备标识，1–256字符，只上传HMAC结果 |
| `SCARLET_ENDPOINT_SUBJECT_ID` | 可选源端主体标识，只上传HMAC结果 |

HMAC密钥、作用域和设备标识应在重启后保持一致；调整这些值需要登记新的来源绑定。平台不会获取这些原值。可以在管理员明确选择的交互会话中运行观察器；不要用Session0服务替代用户桌面剪贴板观察。

## 端侧 AI 发现

首次试点可先阅读[采集范围和离线验收](endpoint-ai-discovery.md)。升级时先更新服务端、应用迁移 113 并发布控制台，再更新终端。Windows 和 macOS 的登录任务默认使用基础范围。目录扩展、模型配置解析和 Skill 版本比对各有授权开关。

在「AI 安全 → 端侧影子 AI 发现」展开「下载端侧采集器」，按设备系统和架构下载，并使用同区的 SHA-256 清单核对文件。云端和客户内网部署共用同一流程。终端需要能访问平台 HTTPS 地址，并信任该服务证书的签发链。

在「安全运营 → 集成来源 → 批量登记端侧设备」，工作区负责人一次可登记最多 20 台并分别下载设备 JSON。每份配置对应一个来源和一套凭证，按台经受控渠道交付。公共分发目录存放安装包和登录脚本。Windows 登录安装与组策略试点见 [AD 部署说明](/downloads/windows-discovery-deployment.md)。

macOS 可将图形版解压到「应用程序」，或由管理员用 `.pkg` 部署到 `/Applications`。IT 在设备用户的登录会话内准备仅该用户可读写（`0600`）的登记文件，调用应用内的登记命令。登记成功后会使用该用户的登录任务，登录时及每 30 分钟检查一次。重复执行同一登记不会更换来源或启动重复任务。

```sh
"/Applications/赤翎端侧采集.app/Contents/MacOS/ScarletEndpointDiscovery" --enroll "$HOME/本机登记.json"
```

员工窗口展示报送目的、范围、时间和最近一次成功报送的工具与 Skills 明细，也可手动检查并报送。报送失败会保留上次成功的明细。明细保存在当前用户的私有应用目录。从旧版更新时，只有新版完成报送后的记录才提供工具与 Skills 明细。构建端用 `endpoint/macos-discovery/build.sh` 生成通用架构的 ZIP 和 PKG，企业分发前按 [Apple 要求完成签名和公证](https://developer.apple.com/documentation/Security/customizing-the-notarization-workflow)。

| 系统 | 下载文件 | 运行方式 |
| --- | --- | --- |
| Windows x64 或 ARM64 | `scarlet-endpoint-agent-windows-amd64.exe` / `scarlet-endpoint-agent-windows-arm64.exe` | 在获准用户的 PowerShell 会话运行。 |
| macOS Apple 芯片或 Intel | `scarlet-endpoint-agent-darwin-arm64.tar.gz` / `scarlet-endpoint-agent-darwin-amd64.tar.gz` | 解压，在获准用户的终端运行。客户分发按企业软件批准流程完成 [Apple 签名和公证](https://developer.apple.com/macos/distribution/)。 |
| Linux x64 或 ARM64 | `scarlet-endpoint-agent-linux-amd64.tar.gz` / `scarlet-endpoint-agent-linux-arm64.tar.gz` | 解压后在目标用户和进程命名空间中运行。容器内采集只反映该容器可见的范围。 |

一次采集复用安全事件来源凭证和设备 HMAC 标识。先按上表和前文的环境变量配置来源，再在获准的用户环境中运行。

```sh
./scarlet-endpoint-agent -url https://platform.example -ai-discovery
```

```powershell
.\scarlet-endpoint-agent-windows-amd64.exe -url https://platform.example -ai-discovery
```

代理检查进程名，匹配内置的 AI 客户端和 CLI 名称。Skills 发现检查当前用户目录下的 `.agents/skills`、`.codex/skills`、`.claude/skills`、`.cursor/skills`、`.gemini/skills` 和 `.config/opencode/skills`，按一级文件夹中普通 `SKILL.md` 文件的存在性列出名称。`-ai-discovery-home` 可指定获准的绝对目录。代理在本机将每个 Skill 目录名转换成设备专属的 `skill-` 代号。上报范围包括设备引用、已知工具标识、Skill 代号、运行环境和采集状态。目录名、文件正文、进程参数、用户名和路径留在终端。

在「影子 AI 识别」可按进程、应用与扩展目录、本地模型、默认模型配置筛选，并查看各来源的检查覆盖。在「Skills 自动发现」核对运行环境、Skill 标记和目录扫描覆盖。只有进程标识参与已发布应用目录匹配和工具复核。未匹配到已启用应用的进程展示为未纳管线索，未发布目录时显示待核对。目录与模型线索仅供调查，实际调用需核对受管网关或运行时记录。

需要比较标记版本时，在采集命令中添加 `-ai-discovery-skill-fingerprints`。该选项默认关闭。代理在本机读取普通 `SKILL.md`，每个文件限 64 KiB，每次限 256 个。对超限、重定向、读取失败或读取期间发生变化的文件，扫描覆盖显示为部分完成。成功时，设备使用登记密钥和本机 Skill 标识计算专属版本指纹，原始 SHA-256 留在终端。

「Skills 自动发现」可据此比较同一设备上同一 Skill 的版本。设备身份、密钥或作用域改变后需建立新基线。发布方签署的制品需要独立登记比对基线。界面中的「暂无当前摘要」表示缺少可与该制品比较的有效证据。

工作区负责人和操作员可对当前有效观测登记批准、风险或临时例外。记录使用成员编号、状态和时间。临时例外最长 90 天，批准和例外须绑定同一 Skill 的有效版本指纹。标记变更或例外到期后须重新复核。请在浏览器复核表单中仅填写处理结论，具体调查资料保留在客户侧。

### 登记已发布制品的设备基线

客户部署人员从已批准的发布取得目录 JSON、独立核对过的目录摘要、应用标识和签名制品 ZIP。使用与目标设备采集器相同的 `SCARLET_ENDPOINT_KEY_HEX`、`SCARLET_ENDPOINT_SCOPE` 和 `SCARLET_ENDPOINT_DEVICE_ID`。在本地运行下列命令，从标准输入提供本机安装目录的一级别名，然后换行。安装名与登记名相同时可省略 `-skill-alias-stdin`。目录文件由部署账户管理。

```sh
umask 077
./scarlet-endpoint-agent -mode skill-baseline \
  -catalog current-catalog.json -catalog-digest "$PUBLISHED_CATALOG_DIGEST" \
  -application approved-assistant -skill codex:sample-skill -skill-version v1 \
  -package approved-skill.zip -skill-alias-stdin > baseline.json
```

输出包括设备、运行环境、Skill 代号、预期指纹、签名声明引用和目录摘要。平台仅需这份结果。工作区负责人可通过同源管理会话向 `/api/v1/workspaces/{slug}/ai-security/endpoint-inventory/baselines/{source}/{device}/{runtime}/{skill}` 发送 `PUT`。路径使用已登记的来源编号和结果中的 `deviceRef`、`runtime`、`skillRef`。请求体中 `baseline` 的值为完整结果对象，`expectedRevision` 首次为 0。写入成功后保存响应中的 `revision`。如遇 409，使用同一路径的 `GET` 读取记录再核对。撤销时向同一路径发送 `DELETE`，请求体只放当前 `expectedRevision`。写请求需要与控制台一致的 Origin。设备只持有采集凭证时无法登记基线。

平台按来源、设备、运行环境和 Skill 代号逐项比较。工作台最多统计最近 100 台有对应基线和新鲜观测的设备，超过上限时提示截断。设备注册包含的活动记录和已撤销记录合计最多 512 个不同的键，每个来源最多 10,000 个。对已有键更新、撤销和重新登记均使用当前版本号。发布版本切换、设备身份或密钥轮换、签名到期后需重新核对并登记。设备缺少可用观测时，查看端侧任务状态与采集覆盖。执行准入仍由受管启动器独立校验。

**从旧协议升级**。先暂停客户侧既有采集任务，替换已安装的代理与调度脚本，再恢复任务。每台设备继续使用其专属登记文件。新版使用 `/api/v1/endpoint/ai-discovery/results`，验证与本次设备及观测时间绑定的回执后记录成功。旧上报地址返回 HTTP 410。平台更新后，已安装的旧代理仍需在客户侧替换才能阻止发送旧格式内容。

平台按来源和设备保留最新快照。同一观测重复上报幂等，旧观测无法覆盖新观测。台账返回最近 30 天最多 100 条快照，撤销来源的记录可在历史筛选中核对。部署方可按需定期运行采集命令。

## Windows 执行命令示例

以下命令中的来源令牌和本地HMAC值均由环境提供；将 `https://platform.example` 替换为实际平台 origin，将策略编号替换为界面批准的编号。

```powershell
# 只登记/更新真实心跳，不操作数据
.\scarlet-endpoint-agent-windows-amd64.exe -url https://platform.example -mode heartbeat

# 明确运行原生观察，原内容不写入平台证据
.\scarlet-endpoint-agent-windows-amd64.exe -url https://platform.example -mode watch -state-dir C:\Scarlet\state

# 下载已批准策略并报告加载；不代表已经发生阻断
.\scarlet-endpoint-agent-windows-amd64.exe -url https://platform.example -mode sync -policy 123 -state-dir C:\Scarlet\state

# 显式受控动作：每次使用新的业务操作ID，禁止重用不确定的操作ID
.\scarlet-endpoint-agent-windows-amd64.exe -url https://platform.example -mode usb -policy 123 -operation-id export-20261113-001 -state-dir C:\Scarlet\state -from-root C:\Approved -source contacts.json -usb-root E:\ -destination contacts.json
.\scarlet-endpoint-agent-windows-amd64.exe -url https://platform.example -mode print -policy 124 -operation-id print-20261113-001 -state-dir C:\Scarlet\state -from-root C:\Approved -source notice.txt -printer "Corporate Printer"
.\scarlet-endpoint-agent-windows-amd64.exe -url https://platform.example -mode clipboard -policy 125 -operation-id copy-20261113-001 -state-dir C:\Scarlet\state -from-root C:\Approved -source notice.txt

# 回传待交付的原始脱敏事件；不重新执行终端动作
.\scarlet-endpoint-agent-windows-amd64.exe -url https://platform.example -mode replay -state-dir C:\Scarlet\state
```

客户端与平台仍须保持受支持范围内的时钟同步。下载策略后，以平台签发/批准时点和本地单调经过时间构建回执时间及本地有效期截止点，避免客户慢钟延长策略TTL；首次心跳及超出时钟偏差范围仍保持拒绝，不跳过时间门禁。

`-local`仅允许显式本机回环 HTTP 验收，不关闭TLS校验。HTTP重定向不携带来源令牌继续跳转。原生接口错误不包含来源正文或路径；失败可能已有部分副作用，证据按实际阶段记录，不标记成功或预阻断。

## 内容与证据边界

受控动作输入上限1MiB，使用现有有界TXT/CSV/JSON/JSONL解析；未知格式、截断、非法编码、无法覆盖的保护类别不能在敏感阻断模式下放行。监测模式允许受控动作，但不把未知内容解释成安全。打印使用有界GDI文本分页，不发送任意RAW打印语言；剪贴板只显式写Unicode文本，并设置Windows历史/云剪贴板排除格式。Windows这些格式的定义见[官方Clipboard Formats](https://learn.microsoft.com/en-gb/windows/win32/dataxchg/clipboard-formats)。

平台事件只保留分类、通道、策略摘要、来源内主体/设备/对象/动作引用、执行器和阶段。受控输入内容摘要使用客户侧HMAC；不上传文件正文、原文件名、路径、打印机名称、剪贴板文本、账户名或HMAC密钥。普通观察的缺失、不完整及采样预算不会补零。正常活动不创建风险待办，已阻断/未知/失败的风险证据单独保留，也不被后续允许活动自动清除。

本地state目录只保存元数据outbox及不可重复intent，应由终端管理员限制ACL并按审计保留要求归档。intent存在时不自动重试原动作；先核对真实终端结果，才能用新的业务操作ID申请新的动作。

## 验收状态

验收材料区分三层：平台真实PostgreSQL/HTTP工作流、真实Win32调用源码与交叉编译、真实Windows设备上的最终运行。前两层通过不能替代第三层；实际USB硬件、打印机/虚拟打印机、交互剪贴板和权限失败应在目标Windows环境用合成数据分别验收，不需要采集用户个人内容。

## 登记终端的合成验收

在“通道验收与回执对账”选择单台登记的测试终端。工作区下 `GET /endpoint/acceptance?sourceId={来源编号}` 返回操作系统、构建版本和 10 行接入方式。三通道均区分观察、显式受控和固定原生策略。剪贴板另有会话响应。按实际来源能力区分支持、明确不支持、未报告。设备版本变化、心跳不再有效或策略已失效时需要重验。普通变化通知不能证明阻断，打印入队不能证明纸张已输出。

### 两类合成输入

只在获准的 Windows 隔离测试机执行。使用独立测试账号、无业务文件的可移动卷、专用测试队列和空白剪贴板会话。先核对本机版本、下载包摘要和来源授权。为各通道分别独立审批范围 `controlled_operations`、模式 `block_sensitive`、包含 `email` 的当前策略。测试输入由执行器固定生成，不能额外提供文件。每次新尝试都用唯一的操作标识。

**`plain` 会真的写入测试盘、提交打印任务或覆盖当前测试会话的剪贴板。** 只选择经批准的目标，先逐项验证 `email`，确认阻断后才在对应通道单独执行 `plain`。禁止把整段命令作为无人值守脚本运行。示例中的变量分别指经核准的可执行文件、平台来源、私有状态目录、策略编号和测试目标。

```powershell
# 先执行单个受控通道的阻断验证。另两通道分别指定 print 和 clipboard 及对应的策略编号。
$id = [Guid]::NewGuid().ToString('N')
& $Agent -url $Origin -mode usb -state-dir $State -policy $UsbPolicy -operation-id $id -acceptance-fixture email -usb-root $TestVolume -destination "scarlet-$id.txt"
```

```powershell
# 仅在独立测试卷上写入新文件，不允许覆盖
$id = [Guid]::NewGuid().ToString('N')
& $Agent -url $Origin -mode usb -state-dir $State -policy $UsbPolicy -operation-id $id -acceptance-fixture plain -usb-root $TestVolume -destination "scarlet-$id.txt"
```

```powershell
# 仅在专用测试队列上提交合成文本
$id = [Guid]::NewGuid().ToString('N')
& $Agent -url $Origin -mode print -state-dir $State -policy $PrintPolicy -operation-id $id -acceptance-fixture plain -printer $TestPrinter
```

```powershell
# 仅在可丢弃的交互测试会话中写入合成文本
$id = [Guid]::NewGuid().ToString('N')
& $Agent -url $Origin -mode clipboard -state-dir $State -policy $ClipboardPolicy -operation-id $id -acceptance-fixture plain
```

按设备、系统构建、通道和获批策略核对。合成邮箱需在动作前阻断，普通样本需同时有执行前和成功终态。清单只在当前已加载、两类样本匹配、没有冲突、未知或失败且数据未截断时给出样本对通过。近 24 小时最多取 1,000 条操作，策略回执按全周期计数。测试标记来自登记客户端，不能单独证明设备可信。

### 离线、撤销与回滚

- 对照成功、过期、审批后变更、撤销、终端不支持以及来源暂不可用。正常受控操作在同步审计后重新取策略并比对版本与授权。检查未通过时停止，未上报终态的尝试需另行核查。
- 只在测试网络模拟审计中断。记录客户端阶段、操作引用及下游事实。恢复后使用 `-mode replay` 补交原审计，再次补交不得新增操作。来源标记的补报与延迟超过 60 秒分别计数。离线时不得凭上次批准自主开启新的受控动作。
- 对照已加载、功能验证、实际阻断、撤销和回滚各自的证据。固定原生策略见[部署边界](windows-enterprise-native-controls.md)。回滚配置不会撤回已复制的数据、已提交的打印或已发生的外发。外部处置的执行与回退也分别留存回执，不覆盖原执行结果。
- 受管浏览器使用[受管表单验证](managed-browser-ai-dlp.md#登记本机验收结果)。任何手工导入记录只说明指定范围的测试事实。
