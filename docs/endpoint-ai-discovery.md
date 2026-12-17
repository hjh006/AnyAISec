# 端侧 AI 发现的采集范围和离线验收

管理人员可用本页选择巡检范围，再通过[设备登记流程](endpoint-channel-enforcement.md#端侧-ai-发现)部署。用户能在员工端查看当前范围、最近尝试、最近一次成功的摘要和检查覆盖。Linux 提供命令行工具，定时运行由客户已有调度系统负责。

## 先预览，再按授权启用

预览使用临时密钥，只在标准输出展示脱敏摘要。它不加载登记凭证、不联系平台、不写入检查记录。每次预览的代号不同，`preview: true` 和版本 0 区分预览与已确认的报告。离线预览也需要相应的本地检查权限。

```sh
./scarlet-endpoint-agent -ai-discovery -ai-discovery-preview
./scarlet-endpoint-agent -ai-discovery -ai-discovery-preview -ai-discovery-assets
```

macOS 图形包内的可执行文件位于 `赤翎端侧采集.app/Contents/Resources/scarlet-endpoint-agent`。Windows 在 PowerShell 中运行解压后的对应架构 EXE，参数相同。预览和报送互斥。

| 采集范围 | 命令行 | macOS 登记参数 | Windows 安装参数 |
| --- | --- | --- | --- |
| 基础 | `-ai-discovery` | `--enroll <文件>` | `-ExpectedOrigin <地址> -ProfilePath <文件> -Schedule` |
| 扩展目录 | 再加 `-ai-discovery-assets` | 再加 `--assets` | 再加 `-DiscoverAssets` |
| 默认模型 | 在扩展目录基础上加 `-ai-discovery-model-settings` | 加 `--model-settings` | 加 `-DiscoverModelSettings` |
| Skill 标记指纹 | 独立添加 `-ai-discovery-skill-fingerprints` | 图形包未启用 | 登录任务未启用 |

生产报送还需 `-url` 和已登记的环境变量。设备配置文件本身不能开启扩展检查。试点时按业务目的确定适用设备、告知方式、访问人员、地域和保留期限。命令行参数只控制软件行为，无法单独证明已取得相应授权。

## 如何理解结果

| 证据 | 本机检查 | 可见结果和限制 |
| --- | --- | --- |
| 进程 | 匹配各系统支持的完整进程名，不读取命令行参数 | 72 个产品标识中，45 个有进程规则。Windows 覆盖 43 个，macOS 覆盖 40 个，Linux 覆盖 28 个，跨平台有重叠。同名程序仍需复核，通用解释器、浏览器和短时进程可能漏报。 |
| 应用和插件 | 检查用户主目录下的固定应用目录，以及 VS Code、VS Code Insiders、Cursor、Windsurf 和 TRAE 的扩展目录。扩展须匹配发行者、扩展名、版本及普通文件 `package.json` | 显示产品、类别、来源。插件更新留下的多版本在同一编辑器内合并，目录可能是在卸载后残留的。 |
| Skills | 基础覆盖 6 个固定目录，扩展覆盖 32 个，识别一级目录内普通 `SKILL.md`。扩展模式支持多语言目录别名 | 发送运行环境、设备专属代号、覆盖状态。只有指纹开关开启后才读取标记字节，最多 64 KiB，原始散列留在本机。 |
| 本地模型 | 查看 Ollama 清单、LM Studio 的 GGUF 和 SafeTensors 文件、Hugging Face 和魔搭 ModelScope 的模型缓存。跳过数据集，不读取权重 | 显示来源、格式、设备专属代号。按名称中的已知标记推断模型系列、公开型号、用途、参数规模和量化方式。分片合并。清单和缓存不能证明完整下载、加载、调用或实际消耗。 |
| 默认模型 | 只在额外授权后解析下表中的文件，单个文件最多 128 KiB | 显示对应工具和已识别的默认模型线索。服务商仅来自显式的提供方配置。会话、项目、路由和网关都可能覆盖默认值。 |

模型词典含 106 个系列和 45 个提供方标签。用途包括文本、编程、推理、向量嵌入、重排序、视觉、音频、图像、视频和多模态。匹配只说明存在命名线索。未识别的私有模型仍可通过同一设备、来源和作用域内的代号跟踪，未确认的字段显示未知。模型代号关联的是配置选择或本地位置，原地更换权重未必改变代号。

### 国产工具与模型

控制台可按中文名称、英文名称和已知别名搜索。国产筛选使用平台维护的产品标识和模型系列。客户端、模型、服务商与缓存来源分别判断。例如 Kimi Code 配置的 Llama 或从魔搭下载的 Llama 仍归为 Llama。品牌标签不能证明调用发生在哪个地区或数据存放在哪里。

| 目录 | 当前覆盖 | 常用检索词 |
| --- | --- | --- |
| 国产工具 | 27 个标识，含不同版本、桌面助手、Agent、编程工具和扩展 | 豆包、腾讯元宝、WorkBuddy、QClaw、扣子、智谱清言、讯飞星火、[通义灵码](https://help.aliyun.com/zh/lingma/support/troubleshooting-guide)、[腾讯 CodeBuddy](https://marketplace.visualstudio.com/items?itemName=tencent-cloud.coding-copilot)、文心快码、TRAE、Qoder、Kimi、[DeepSeek Harness](https://github.com/deepseek-ai/deepseek-harness/blob/master/apps/desktop/README.md) |
| 国产模型 | 42 个系列，支持常见中英文名称、带版本号的名称和部分公开型号 | 通义千问、DeepSeek、GLM、MiniMax、文心、混元、阶跃星辰、书生浦语、智源 BGE、通义万相、可灵、Seedance、CosyVoice |
| 国内服务商 | 23 个提供方标签，同一公司不同服务可有独立标识 | 阿里云百炼、月之暗面、火山引擎、百度千帆、腾讯云、智谱、硅基流动、魔搭社区。只从配置中明确指定的[提供方标识](https://docs.openclaw.ai/concepts/model-providers/official-provider-plugins)匹配 |

各平台支持的证据不同。安装目录、插件、运行进程和默认配置分开记录。网页会话、通用启动器和未经验证的程序别名不用于推断具体产品。TRAE 与 TRAE 国内版的插件合并到同一来源，应用目录和进程仍区分版本。

部分 macOS 版本的 WorkBuddy 主进程名为 `Electron`。采集器在基础检查中向系统查询当前会话的 `com.tencent.workbuddy.mac`，核对应用标识和当前用户的进程号，两者匹配后才将该进程计为 WorkBuddy。单独的 Electron、辅助进程和安装目录均不能证明 WorkBuddy 正在运行。进程号和应用标识只在本机比对，平台收到的工具标识为 `workbuddy`。

### 默认模型的固定范围

| 工具 | 用户主目录下的文件 | 参与判断的字段 |
| --- | --- | --- |
| [Codex](https://developers.openai.com/codex/config-basic/) | `.codex/config.toml` | 顶层 `model`、`model_provider` |
| [Claude Code](https://code.claude.com/docs/en/settings) | `.claude/settings.json` | `model` |
| [Gemini CLI](https://geminicli.com/docs/cli/model-routing/) | `.gemini/settings.json` | `model.name` |
| [OpenCode](https://opencode.ai/docs/models/) | `.config/opencode/opencode.json` | `model` 中的提供方和模型 |
| [OpenClaw](https://docs.openclaw.ai/help/faq-models) | `.openclaw/openclaw.json` | `agents.defaults.model` 字符串或其 `primary` 字段 |
| [Qwen Code](https://qwenlm.github.io/qwen-code-docs/en/users/configuration/auth/) | `.qwen/settings.json` | `model.name`，兼容字符串形式的 `model` |
| [Kimi Code](https://www.kimi.com/code/docs/kimi-code-cli/configuration/config-files) | `.kimi-code/config.toml`，该文件不存在时才尝试[旧版](https://moonshotai.github.io/kimi-cli/en/configuration/config-files.html) `.kimi/config.toml` | 用 `default_model` 查找 `models` 下的对应项，只匹配其中的 `model` 和 `provider` |

配置文件可能含凭证。解析在本机内存中完成，不转发原文、环境变量、私有名称、令牌、路径或错误详情。不展开变量，不执行指令，不读取认证文件和对话记录。仅支持表中的 TOML 与标准 JSON，读取失败、异常重定向、硬链接、重复 JSON 键或超限会标记部分完成。JSONC、项目配置和自定义缓存路径不在本次范围。

本地模型目录按 [Ollama 清单布局](https://github.com/ollama/ollama/blob/main/manifest/paths.go)、[LM Studio 模型布局](https://lmstudio.ai/docs/app/advanced/import-model) 和 [Hugging Face 缓存结构](https://huggingface.co/docs/huggingface_hub/en/guides/manage-cache)识别。Ollama v2 的相对清单链接只比对固定格式和独立打开的 blobs 目录下的普通文件元数据。采集器不沿链接跳转，不扫描全盘，也不主动探测网络服务。

[魔搭缓存](https://github.com/modelscope/modelscope_hub/blob/main/src/modelscope_hub/_download.py)只检查主目录下的 `.cache/modelscope/models` 和 `.cache/modelscope/hub/models`。新版布局查找模型仓库下的快照版本目录，旧版布局要求仓库中存在非空普通配置或模型文件。只检查目录项和文件元数据，不解析缓存中的配置内容。

## 部署与验收

1. 先升级平台并应用数据库迁移 `113_endpoint_skill_runtimes.sql`，再分发采集器和配套脚本。新平台兼容既有引用协议，旧平台可能拒绝新字段或新工具。升级前核实原授权是否覆盖新增目录和默认配置，按需收窄范围。
2. 用同一台试点设备分别验收基础与获准的扩展范围。检查「端侧 AI 发现」中进程、扩展、缓存和配置是否分开展示。对照本机最近一次成功时间和平台观测时间。
3. 在测试环境模拟断网。对于网络不可达和暂时性 HTTP 错误，采集器等待 1 秒和 2 秒各重试一次，复用同一份结果，每次重新验证回执。拒绝授权、冲突和无效回执不会触发自动重发。连续失败由后续巡检重新采集，未确认的结果不会写到磁盘等待补传。
4. 检查各来源覆盖。每轮最多记录 256 个 Skills、128 条应用或扩展线索、128 条模型线索，结果体上限 128 KiB。每个编辑器最多检查 1,024 项，每类模型缓存最多检查 2,048 项并限制目录遍历。部分完成、无法采集和未授权的范围都不能作为不存在的依据。
5. 降级范围后检查本机摘要已清空，下一次成功报送会覆盖平台旧快照。按来源和设备保留最新观测，台账默认读取近 30 天的至多 100 条，24 小时内且来源有效的新版结果才作为当前观测。查询时间窗不保证到期物理删除，部署方需另行落实存储和备份保留策略。

[macOS 调度与停用](/downloads/macos-discovery-deployment.md) · [Windows 登录任务、组策略与卸载](/downloads/windows-discovery-deployment.md)
