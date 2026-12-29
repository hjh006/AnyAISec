<p align="center">
  <img src="web/src/assets/phoenix-feather-mark.webp" width="72" height="72" alt="赤翎 · AnyAISec">
</p>

<h1 align="center">赤翎 · AI Security Platform</h1>

<p align="center">
  <a href="https://github.com/hjh006/AnyAISec/actions/workflows/verify.yml"><img src="https://github.com/hjh006/AnyAISec/actions/workflows/verify.yml/badge.svg?branch=main" alt="Verify · 持续集成"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-Apache_2.0-B5442A" alt="License · Apache 2.0"></a>
  <a href="backend/go.mod"><img src="https://img.shields.io/badge/Go-1.27-087F98?logo=go&amp;logoColor=white" alt="Go 1.27"></a>
  <a href="web/package.json"><img src="https://img.shields.io/badge/Vue-3-238463?logo=vuedotjs&amp;logoColor=white" alt="Vue 3"></a>
  <a href="compose.local.yaml"><img src="https://img.shields.io/badge/PostgreSQL-18-336791?logo=postgresql&amp;logoColor=white" alt="PostgreSQL 18"></a>
  <a href="#本机-docker"><img src="https://img.shields.io/badge/Docker-Compose-1966C8?logo=docker&amp;logoColor=white" alt="Docker Compose"></a>
</p>

<p align="center">
  <strong>AnyAISec</strong> 是一款可自部署的开源 AI 安全工具，保护 AI 应用、智能体和敏感数据。<br>
  <strong>AnyAISec</strong> is an open-source, self-hosted tool for securing AI apps, agents, and data.
</p>

<p align="center">
  <a href="#本机-docker"><strong>快&#8288;速&#8288;开&#8288;始&nbsp;·&nbsp;Quick&nbsp;start</strong></a> &emsp;
  <a href="#平台架构--architecture">架&#8288;构&nbsp;·&nbsp;Architecture</a> &emsp;
  <a href="#ai-安全接入--ai-security-integrations">接&#8288;入&nbsp;·&nbsp;Integrations</a> &emsp;
  <a href="https://github.com/hjh006/AnyAISec/issues/new">提&#8288;需&#8288;求&nbsp;·&nbsp;Feedback</a>
</p>

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/overview-dark.png">
    <img src="docs/screenshots/overview-light.png" width="100%" alt="工作区概览，展示 AI 运行决策、策略拦截和安全事件 · Workspace overview showing AI decisions, policy blocks, and security events">
  </picture>
</p>

## 平台架构 · Architecture

两个工作台共用一套策略目录。**AI 安全**管理应用和智能体的操作权限，**AI 数据安全**控制文档访问和模型输入输出。策略通过[评测与独立审核](docs/ai-security-control-plane.md)并部署后，**AI 网关**及其运行时按策略检查每个请求。

The two workbenches share a policy catalog. **AI Security** defines what apps and agents can do. **AI Data Security** controls document access, model inputs, and responses. After [testing and independent review](docs/ai-security-control-plane.md), the **AI Gateway** and its runtime enforce deployed policies on each request.

<p align="center">
  <a href="docs/diagrams/anyaisec-architecture.svg"><img src="docs/diagrams/anyaisec-architecture.svg" width="100%" alt="AI 安全和 AI 数据安全共同配置策略，AI 网关按策略处理模型推理、知识检索和工具调用，并回传运行回执 · AI Security and AI Data Security define policies that the AI Gateway enforces for inference, retrieval, and tool calls. Execution receipts return to the platform for review."></a>
</p>

只有模型推理经过私网中的 [Bifrost](docs/ai-gateway-bifrost.md)。知识检索按文档权限过滤结果，[MCP 工具调用](docs/ai-gateway-mcp.md)单独校验操作权限。通过[运行回执](docs/ai-security-runtime-evidence.md)和审计记录，可以核对实际执行结果。

Only model inference goes through the private [Bifrost](docs/ai-gateway-bifrost.md) instance. Retrieval filters results by document permissions. [MCP tool calls](docs/ai-gateway-mcp.md) require separate authorization for each action. Use [execution receipts](docs/ai-security-runtime-evidence.md) and audit logs to verify what ran.

## 主要功能 · Key features

<p align="center">
  <a href="#security">AI&nbsp;安&#8288;全&nbsp;·&nbsp;Security</a> &emsp;
  <a href="#data-security">数&#8288;据&#8288;安&#8288;全&nbsp;·&nbsp;Data&nbsp;security</a> &emsp;
  <a href="#gateway">AI&nbsp;网&#8288;关&nbsp;·&nbsp;Gateway</a> &emsp;
  <a href="#trace">调&#8288;用&#8288;链&nbsp;·&nbsp;Trace</a>
</p>

**客服智能体能查工单，就能把客户信息发给外部合作方吗？** 检索资料和调用工具需要分别授权。下面的截图和流程图使用本地模拟数据，展示[企业知识库问答](#knowledge-flow)、[通过 MCP 外发邮件](#mcp-flow)和[预警调查](#trace)。

**If a support agent can read a ticket, can it email customer data to an external partner?** Retrieval and tool use require separate permissions. The screenshots and diagrams use synthetic data to show [knowledge base Q&A](#knowledge-flow), [outbound email via MCP](#mcp-flow), and [alert investigation](#trace).

<a name="security"></a>

### AI 安全工作台 · AI Security Workbench

**智能体可以执行哪些操作？** 例如，允许客服助手查询工单，发送邮件则需要独立审批。先盘点应用和端侧 AI 工具，再限定可执行的动作、目标和参数，发布前用[回归测试](docs/ai-security-regression.md)验证策略。

**What can the agent do?** A support agent might be allowed to look up a ticket but need independent approval to send an email. Inventory applications and AI tools on endpoints, restrict actions by target and parameters, and [run regression tests](docs/ai-security-regression.md) before publishing a policy.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/ai-security-dark.png">
    <img src="docs/screenshots/ai-security-light.png" width="100%" alt="AI 安全工作台中的应用盘点、工具动作权限、独立审批与回归测试入口 · AI Security Workbench with app inventory, tool permissions, approvals, and regression tests">
  </picture>
</p>

<a name="data-security"></a>

### AI 数据安全工作台 · AI Data Security Workbench

**换一个身份，还能查到同一张工单吗？** 用两个权限不同的账号检索同一份资料，撤销访问权限后再查一次。检查模型输入和输出，确认哪些敏感信息可以发给模型，哪些可以出现在答复中。[知识库与数据防护](docs/ai-data-security-capabilities.md)

**Can a different user retrieve the same ticket?** Try the same query with two accounts that have different permissions. Revoke access and try again. Check model inputs and outputs to see which sensitive data may reach the model or appear in the reply. [Knowledge base and data protection](docs/ai-data-security-capabilities.md)

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/ai-data-security-dark.png">
    <img src="docs/screenshots/ai-data-security-light.png" width="100%" alt="AI 数据安全工作台中的知识库检索授权、身份核对和模型输入输出检查 · AI Data Security Workbench with retrieval permissions, caller identity, and model input and output checks">
  </picture>
</p>

<a name="gateway"></a>

### AI 网关 · AI Gateway

**请求走了哪条模型渠道？** 配置渠道，为应用选择可用模型并设置每分钟的请求数和令牌数上限。签发应用密钥、发起测试请求后，用请求 ID 在[调用审计](docs/ai-gateway-enterprise.md)中核对实际渠道和处理结果。

**Which route did the request take?** Configure a provider route, choose the models the app can use, and set per-minute request and token limits. Issue an application key and send a test request. Look up its ID in the [audit log](docs/ai-gateway-enterprise.md) to verify the route and outcome.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/ai-gateway-dark.png">
    <img src="docs/screenshots/ai-gateway-light.png" width="100%" alt="AI 网关的四步接入流程，从配置模型渠道到验证应用调用 · AI Gateway setup from provider configuration and app authorization to key issuance and request verification">
  </picture>
</p>

<a name="knowledge-flow"></a>

### 企业知识库问答 · Knowledge&nbsp;base&nbsp;Q&A

客服请 AI 查询退款进度，应用将问题和工单的文档 ID 发给 AI 网关。按**示例策略**，只有获授权的客服能读取工单。客户邮箱不得发给模型，也不能出现在答复中。

A support rep asks AI about a refund. The app sends the question and the ticket’s document ID to the AI Gateway. Under the **example policy**, only authorized staff can read the ticket. The policy blocks email addresses in both model inputs and replies.

<p align="center">
  <a href="docs/diagrams/knowledge-base-workflow.svg"><img src="docs/diagrams/knowledge-base-workflow.svg" width="100%" alt="无权限时不读工单。工单含邮箱时不调用模型，答复含邮箱时拦截输出。检查通过后返回退款进度。各分支均记录审计信息。 · Access is checked before reading the ticket. An email address in the ticket prevents the model call. An address in the reply blocks its release. A safe reply returns the refund status. All paths are audited."></a>
</p>

**模型收到工单了吗？** 图中三种拦截都返回 `403`。在[调用审计](docs/ai-gateway-enterprise.md)中按请求 ID 查找记录，核对同一次尝试的[运行回执](docs/ai-security-runtime-evidence.md)。本例中，`not_attempted` 表示没有调用模型，`blocked_output` 表示模型已生成答复，网关拦截了输出。回执记录命中规则和执行结果，不含工单或答复原文。

**Did the model receive the ticket?** All three blocks return `403`. Look up the request ID in the [audit log](docs/ai-gateway-enterprise.md) and check the [runtime receipt](docs/ai-security-runtime-evidence.md) for the same attempt. Here, `not_attempted` means the gateway never called the model. With `blocked_output`, the model generated a reply and the gateway withheld it. Receipts include the matched rules and outcome without the ticket or reply text.

<a name="mcp-flow"></a>

### AI 智能体调用 MCP 工具 · AI&nbsp;agents&nbsp;and&nbsp;MCP&nbsp;tools

客服智能体获准读取 17 号工单后，尝试把客户手机号发到外部合作方的邮箱。本例使用模拟的 [MCP 邮件工具](docs/ai-gateway-mcp.md) `send_email`，将发信设为高影响操作。AI 网关在工具参数中检测到手机号，按策略**在审批前直接拦截**。

After reading ticket #17, a support agent tries to email the customer’s phone number to an external partner. This example uses a mock [MCP email tool](docs/ai-gateway-mcp.md) called `send_email` and treats sending email as a high-impact action. The AI Gateway detects the phone number in the tool arguments and **blocks the request before review**.

<p align="center">
  <a href="docs/diagrams/agent-mcp-email-workflow.svg"><img src="docs/diagrams/agent-mcp-email-workflow.svg" width="100%" alt="网关拦截含客户手机号或收件人未获准的邮件请求。仅向指定合作方发送退款状态的请求需独立审批，批准匹配且权限有效时才调用工具。两条路径均记录审计信息。 · The gateway blocks a customer phone number or an unlisted recipient. A refund update to a listed partner requires independent approval and a final access check. Both paths are audited."></a>
</p>

**什么请求可以获批？** 另一条请求只向指定合作方发送退款状态。收件人和通知内容都在允许名单内，才能[申请独立审批](docs/ai-security-control-plane.md)。申请人和当前配置的作者均不能审批。智能体调用工具时须携带有效批准 ID，修改收件人或正文后需重新申请。

**Which request can be approved?** A separate request proposes sending only a refund update to a designated partner. Both the recipient and the message must be on the allowlist before [independent review](docs/ai-security-control-plane.md). Neither the requester nor the author of the current configuration can approve it. The agent must include a valid approval ID in the tool call. Changing the recipient or message requires a new approval.

**邮件发出去了吗？** 按请求 ID 查看[调用审计](docs/ai-gateway-enterprise.md)，核对同一次尝试的[运行回执](docs/ai-security-runtime-evidence.md)。本例中，手机号（`phone`）触发 `tool_input_category_denied`，执行结果 `not_attempted` 表示网关没有调用邮件工具。即使工具报告成功，实际投递结果仍需查邮件系统。

**Was the email sent?** Look up the request ID in the [audit log](docs/ai-gateway-enterprise.md) and check the [runtime receipt](docs/ai-security-runtime-evidence.md) for the same attempt. Here, the `phone` category triggered `tool_input_category_denied`. The outcome `not_attempted` confirms the gateway never called the tool. Even when the tool reports success, verify delivery in the mail system.

<a name="trace"></a>

### 预警调查 · Alert investigation

**同一个邮箱出现了两次。** 这次演练中，[防护中心](docs/ai-defense.md)在第 2 步的知识库检索结果和第 4 步的 MCP 工具参数中识别出同一邮箱地址。图中的蓝色弧线连接了这两次命中。判断是否发生外泄，还需核对接收方、授权范围和实际执行记录。

**The same email address appeared twice.** In this demo, the [Defense Center](docs/ai-defense.md) matched an address in the retrieval results at step 2 with an argument passed to an MCP tool at step 4. The blue arc connects the two matches. Check the recipient, permissions, and execution records before concluding that data was disclosed.

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/call-trace-dark.png">
    <img src="docs/screenshots/call-trace-light.png" width="704" alt="演练调用链中第 2 步检索结果与第 4 步 MCP 工具参数的邮箱匹配 · The trace links matching email addresses in step 2 retrieval results and step 4 MCP tool arguments">
  </picture>
</p>

从防护中心按优先级筛选预警，再到分类分级页面查看相关资产的数据类别和敏感级别。

Triage alerts by priority in the Defense Center, then check the data categories and sensitivity levels of the assets involved.

<table>
  <tr>
    <th width="50%" align="center">防护中心 · Defense&nbsp;Center</th>
    <th width="50%" align="center">分类分级 · Data&nbsp;classification</th>
  </tr>
  <tr>
    <td align="center">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/defense-dark.png">
        <img src="docs/screenshots/defense-light.png" width="100%" alt="按优先级查看风险预警和网关阻断结果 · Review alerts by priority and see which requests the gateway blocked">
      </picture>
    </td>
    <td align="center">
      <picture>
        <source media="(prefers-color-scheme: dark)" srcset="docs/screenshots/classification-dark.png">
        <img src="docs/screenshots/classification-light.png" width="100%" alt="按数据属性和敏感级别查看资产分布 · Explore assets by data category and sensitivity level">
      </picture>
    </td>
  </tr>
</table>

<p align="center">
  <a href="docs/screenshots/README.md">查看全部原图 · Full-size screenshots</a>
</p>

## 项目简介 · About AnyAISec

赤翎社区版采用 [Apache 2.0 许可证](LICENSE)，目前处于开发预览阶段。首个试点场景是企业内部知识库问答。实际防护范围取决于接入的身份服务、数据来源和执行点。

The community edition is a developer preview licensed under the [Apache License 2.0](LICENSE). The first pilot focuses on questions about an internal knowledge base. Protection depends on the identity services, data sources, and enforcement points you connect.

项目不定期更新。欢迎[在 GitHub Issues 提需求或反馈问题](https://github.com/hjh006/AnyAISec/issues/new)。简单说说你的使用场景和希望实现的效果即可。请勿公开密钥、个人信息或内部数据。

We release updates as needed, with no fixed schedule. [Request a feature or report a problem on GitHub Issues](https://github.com/hjh006/AnyAISec/issues/new). Tell us what you’re trying to do and what you’d like to see happen. Please keep credentials, personal information, and internal data out of public issues.

### 检查与审计 · Checks and audits

从已接入的库表、目录、文件、API 和终端收集证据，追踪数据流向和外发情况，评估处理活动的合规性。发布策略后，通过[运行回执](docs/ai-security-runtime-evidence.md)核对执行点实际采取的动作。

Collect evidence from connected tables, catalogs, files, APIs, and endpoints. Trace outbound data flows and assess compliance for each processing activity. After publishing a policy, use [runtime receipts](docs/ai-security-runtime-evidence.md) to verify what each enforcement point did.

工作区登记的 AI 处理活动和关联资产决定检查范围。你可以按资产或活动查询台账、检查、评估和报告。负责人可关联已发布的 AI 应用，按应用标识和发布目录摘要核对客户侧运行回执。

The AI processing activities and assets registered in a workspace determine which checks apply. Look up records, checks, assessments, and reports by asset or activity. Owners can link published AI apps and verify runtime receipts from customer environments against the app ID and release catalog digest.

浏览器字段标注支持用户主动授权采集、匹配 OpenAPI 同名字段和保存人工确认的快照。OpenMetadata 和 Wazuh 的接入步骤见[目录部署](docs/openmetadata-live.md)和[安全事件接入](docs/wazuh-live.md)。

Browser field labeling supports user-authorized collection, suggests matching OpenAPI fields by name, and saves snapshots after manual confirmation. See the [OpenMetadata deployment guide](docs/openmetadata-live.md) and the [Wazuh event integration guide](docs/wazuh-live.md).

连接器、检测和执行动作仅覆盖各模块文档列明的版本、格式和授权路径。请在部署环境中验证允许、拒绝、撤销和故障场景。合成测试无法证明生产环境的覆盖范围或检测精度。

Each module documents the versions, formats, and authorization paths its connectors, checks, and actions support. Test allow, deny, revocation, and failure cases in your environment. Synthetic tests cannot establish production coverage or detection accuracy.

## AIDR · Osiris · Spear of Judgment

[AIDR](docs/aidr.md) 和 [Osiris](docs/tracewing.md) 是工作区侧栏中的独立模块，与「AI 安全」「AI 网关」并列。AIDR 关联受管网关、终端、浏览器与安全平台的运行信号，支持受控响应。[采集器指南](docs/aidr-signals.md)介绍各通道接入方法。Osiris 可独立核验工作区防护配置，也可按运行线索建档、复测并导出脱敏报告。

Open **AIDR** and **Osiris** directly from the workspace sidebar alongside AI Security and AI Gateway. AIDR correlates gateway, endpoint, browser and security events and supports policy-controlled response. Osiris checks workspace controls even without collectors. It also supports evidence review, retesting and redacted investigation reports.

[Spear of Judgment](docs/spear.md) 独立运行。后台对受管网关的签名拒绝去重，每次处置或升级均需通过十项检查。专用工作负载可跨短期凭据关联，从限流、单凭据隔离到身份冻结和受管终端联动共五级，自动执行并恢复。已有绑定默认保留单凭据模式。共享、关键业务和演练用途不参与自动处置。终端联动需另行配置专用设备和[本地适配器](docs/spear-edr.md)。

**Spear of Judgment** correlates signed gateway denials across short-lived credentials for a dedicated workload. All ten checks must pass for each automatic response or escalation. Five levels cover rate limits, credential isolation, identity freezes and optional managed endpoint containment, with automatic recovery. Existing bindings retain single-credential protection by default. Shared, critical and exercise workloads are excluded. Endpoint actions require an authorized local adapter and a dedicated device.

## AI 安全接入 · AI security integrations

功能和适用范围见[能力范围](docs/ai-data-security-capabilities.md)、[控制面](docs/ai-security-control-plane.md)、[执行器](docs/ai-security-runtime.md)、[运行回执](docs/ai-security-runtime-evidence.md)与[版本化回归门禁](docs/ai-security-regression.md)。系统分别记录控制台评估、来源报告和独立复测。发布配置后，仍需确认执行点是否已接入。

See the guides to [capabilities and limits](docs/ai-data-security-capabilities.md), the [control plane](docs/ai-security-control-plane.md), [runtime enforcement](docs/ai-security-runtime.md), [runtime receipts](docs/ai-security-runtime-evidence.md), and [versioned regression gates](docs/ai-security-regression.md). AnyAISec records console assessments, source reports, and independent retests separately. After publishing a configuration, verify that the enforcement point is connected.

Bifrost OSS 的固定版本与运行命令见[网关接入](docs/ai-gateway-bifrost.md)。[网关治理](docs/ai-gateway-enterprise.md)介绍应用授权、跨节点占额、OIDC/SCIM、加密精确缓存、显式授权的供应商切换与审计。[审计导出器](backend/cmd/gateway-audit-export/README.md)提供部署和恢复步骤。缓存、备用路线和 [OCR/ASR 媒体服务](docs/ai-gateway-media.md)均需显式配置。

The [gateway setup guide](docs/ai-gateway-bifrost.md) lists the pinned Bifrost OSS version and launch commands. [Gateway administration](docs/ai-gateway-enterprise.md) covers app authorization, quota reservations across nodes, OIDC/SCIM, encrypted exact-match caching, explicitly authorized provider failover, and auditing. See the [audit exporter guide](backend/cmd/gateway-audit-export/README.md) for deployment and recovery. Enable caching, fallback routes, and [OCR/ASR media services](docs/ai-gateway-media.md) explicitly to use them.

[多步 Agent 任务](docs/ai-gateway-tasks.md)、[受控 MCP 接口](docs/ai-gateway-mcp.md)和[授权资料源连接器](docs/ai-security-source-connector.md)将任务、来源、敏感类别与用途限制贯通支持的执行路径。真实知识库权限映射、身份服务、媒体模型和生产恢复能力需在对应环境验证。

[Multi-step agent tasks](docs/ai-gateway-tasks.md), [controlled MCP interfaces](docs/ai-gateway-mcp.md), and [authorized data source connectors](docs/ai-security-source-connector.md) carry task, source, sensitivity, and permitted-use information through supported workflows. Validate knowledge base permissions, identity services, media models, and production recovery in the target environment.

[AI 安全交付与验收](docs/ai-security-market-delivery.md)说明企业知识库和受管工具的参考链路、文本防护、制品准入与隔离复测。

[Deployment and acceptance testing](docs/ai-security-market-delivery.md) covers reference workflows for enterprise knowledge bases and managed tools, text safeguards, artifact admission checks, and isolated retesting.

工作区默认打开[防护中心](docs/ai-defense.md)。侧栏聚焦 AI 安全和 AI 数据安全，保留原有接入与运营入口。客户侧采集器可接收 OTLP 数据、应用事件和文件，或抽检指定知识库。预警按来源与链路提供调查证据，可单独订阅通知。自动处置默认关闭。负责人可先预演，再对选定的受控网关凭据启用限时隔离或文本脱敏复检。

Workspaces open in the [Defense Center](docs/ai-defense.md). The sidebar groups AI security and AI data security alongside the existing integration and operations pages. Collectors in your environment can receive OTLP data, application events, and files, or sample a selected knowledge base. Alerts group evidence by source and trace, with separate notification subscriptions. Automated response is off by default. Owners can preview an action before enabling temporary isolation or text masking and rechecking for selected gateway credentials.

场景页根据所选资产或活动的采集记录执行技术检查，逐项列出符合、不符合、待核实结果及整改建议。首批检查覆盖多源分类一致性和托管 PostgreSQL 中直接授予 `PUBLIC` 的 `SELECT` 权限。覆盖不足的保护措施保留为待核实。可执行的问题依次经过整改申请、独立审批、来源执行和重新采集复查，原检查快照保持不变。[技术检查、整改与报告证据](docs/technical-scenario-checks.md)

Scenario pages run technical checks against observations collected for an asset or activity. Each check shows a pass, a failure, or a pending result, with remediation guidance. Initial checks cover classification consistency across sources and direct `SELECT` grants to `PUBLIC` in managed PostgreSQL. Controls with insufficient evidence remain pending. For supported actions, request remediation, obtain independent approval, apply the change at the source, and collect fresh evidence for review. The original snapshot stays intact. [Technical checks, remediation, and evidence](docs/technical-scenario-checks.md)

个人信息保护、国内合规与迎检、数据跨境合规场景会按资产或活动带入可信分类、标准、目录、发布版本和已有业务事实，并列出待补充或核实的证据。新建专项评估采用可用的分类信息，已有评估与报告保留原始快照。

Personal information protection, domestic compliance and inspection readiness, and cross-border transfer reviews reuse verified classifications, standards, catalogs, release versions, and business records for the selected asset or activity. They flag missing or unverified evidence. New assessments use available classification data. Existing assessments and reports retain their original snapshots.

每次技术检查可导出 HTML 报告、JSON 快照、CSV 发现清单及附有摘要清单的 ZIP 证据包。「监管报告要求」列出报告内容、技术证据覆盖范围、缺项及需另行完成的签章和报送程序。[场景数据联动说明](docs/scenario-data-automation.md)

Each technical check can produce an HTML report, a JSON snapshot, a CSV list of findings, and a ZIP evidence bundle with a checksum manifest. Regulatory reporting requirements identify report contents, available technical evidence, gaps, and any separate signing and submission steps. [How scenarios use collected data](docs/scenario-data-automation.md)

## Go 与 Vue 开发预览 · Go and Vue developer preview

开发预览采用 Go 1.27.3、Vue 3 / TypeScript、Node.js 26 LTS 和 PostgreSQL 18。工作区、资产、处理活动及检查共用身份和证据链，包含发现、风险、运营及专项评估模块。 [架构与迁移](docs/architecture.md)

The preview uses Go 1.27.3, Vue 3 with TypeScript, Node.js 26 LTS, and PostgreSQL 18. Workspaces, assets, processing activities, and checks share identity and evidence records across discovery, risk management, operations, and assessments. [Architecture and migration](docs/architecture.md)

负责人可以在 **AI 网关 → 组织与节点** 查看组织配额、管理工作区与节点凭据、核对采集回执。共享托管与单机私有化使用同一版本。升级边界、连接预算和历史整理见 [组织、节点与部署](docs/saas-tenants.md)。

Owners can open **AI Gateway → Organizations and nodes** to view quotas, manage workspace and node credentials, and verify collection receipts. Shared hosting and single-host private deployments use the same release. See [Organizations, nodes, and deployment](docs/saas-tenants.md) for upgrade constraints, connection budgets, and historical data maintenance.

<a name="本机-docker"></a>

### 本机 Docker · Run locally with Docker

以下命令从项目根目录执行。Docker Compose 会构建 Go 与 Vue 镜像，在独立卷中运行 PostgreSQL 18。控制台默认通过 `http://127.0.0.1:8890` 访问。如果需要更换端口，在 `.env.scarlet-local` 设置 `SCARLET_LOCAL_PORT`。

Run these commands from the project root. Docker Compose builds the Go and Vue application image and runs PostgreSQL 18 with a dedicated data volume. The console defaults to `http://127.0.0.1:8890`. To change the port, set `SCARLET_LOCAL_PORT` in `.env.scarlet-local`.

```sh
umask 077
if [ ! -e .env.scarlet-local ]; then
  printf 'SCARLET_LOCAL_DB_PASSWORD=%s\n' "$(openssl rand -hex 32)" > .env.scarlet-local
fi

scarlet() { docker compose --env-file .env.scarlet-local -f compose.local.yaml "$@"; }
scarlet up -d --wait db
scarlet build app
scarlet run --rm -T app -local-docker -mode migrate
```

为负责人设置并导出 `SCARLET_BOOTSTRAP_PASSWORD`，然后初始化工作区。再次初始化保留账号原密码。

Set and export `SCARLET_BOOTSTRAP_PASSWORD` for the owner, then initialize the workspace. Running this step again preserves the existing password.

```sh
export SCARLET_BOOTSTRAP_USER=scarlet-owner
export SCARLET_BOOTSTRAP_WORKSPACE=local
export SCARLET_BOOTSTRAP_WORKSPACE_NAME=赤翎本地工作区
: "${SCARLET_BOOTSTRAP_PASSWORD:?请先设置并导出负责人密码}"
scarlet run --rm -T -e SCARLET_BOOTSTRAP_USER -e SCARLET_BOOTSTRAP_PASSWORD \
  -e SCARLET_BOOTSTRAP_WORKSPACE -e SCARLET_BOOTSTRAP_WORKSPACE_NAME app -local-docker -mode bootstrap
unset SCARLET_BOOTSTRAP_PASSWORD
scarlet up -d --wait app
```

打开 [本机赤翎控制台](http://127.0.0.1:8890)，用初始化的账号登录。控制台端口绑定本机回环地址，数据库通过 Compose 私有网络连接。运行 `scarlet stop` 可暂停，`scarlet up -d --wait` 可恢复。升级时重新构建镜像并运行迁移，再启动新版容器。

Open the [local AnyAISec console](http://127.0.0.1:8890) and sign in with the owner account. The console listens on the loopback interface and connects to the database over the private Compose network. Use `scarlet stop` to stop the services and `scarlet up -d --wait` to restart them. When upgrading, rebuild the image and run migrations before starting the new containers.

需要在本机体验 PostgreSQL 自动采集时，可叠加 `compose.sample.yaml` 启动独立样例库，再在工作台创建采集任务。使用样例的部署应在升级时继续加载两份 Compose 文件。 [PostgreSQL 采集接入](docs/automation.md#最短接入流程)

To try automated PostgreSQL collection, add `compose.sample.yaml` to start a separate sample database and create a collection job in the console. Continue loading both Compose files during upgrades. [Set up PostgreSQL collection](docs/automation.md#最短接入流程)

### 可选的本地能力覆盖文件 · Optional Compose overrides

基础控制台仍使用[本机入口](http://127.0.0.1:8890)。新增模块时先用当前镜像执行 `-mode migrate`，再启动或更新服务与侧车。升级时保留正在使用的覆盖文件和已有数据卷，请勿清空数据库。

The [local console](http://127.0.0.1:8890) stays at the same address. When adding modules, run `-mode migrate` with the current image before starting or updating services and sidecars. Keep your active overrides and data volumes during upgrades. Do not clear the database.

| 文件<br>File | 本地用途<br>Local use | 配置说明<br>Guide |
| --- | --- | --- |
| `compose.sample.yaml` | 独立 PostgreSQL 样例库及托管采集<br>Separate PostgreSQL sample database and managed collection | [自动采集<br>Automated collection](docs/automation.md#最短接入流程) |
| `compose.runtime.yaml` | Java 和 Python 的 HTTP 与 HTTPS 观测样例<br>HTTP and HTTPS monitoring examples for Java and Python | [运行时接入<br>Runtime integration](docs/runtime-security.md) |
| `compose.flow-sample.yaml`<br>`compose.service-sample.yaml` | 真实 SQL 查询与双服务父子链样例<br>Live SQL queries and parent-child spans across two services | [数据流与调查<br>Data flows and investigations](docs/data-flows.md) |
| `docker/compose.discovery-sample.yaml` | 独立 Compose 项目中的 MySQL、MariaDB 和 MongoDB 样例<br>MySQL, MariaDB, and MongoDB samples in a separate Compose project | [原生发现样例<br>Native discovery examples](docs/discovery.md#本地合成样本) |
| `compose.discovery-agents.yaml` | 三个持续采集侧车，连接根项目默认网络和已有的外部样例网络<br>Three continuous collection sidecars on the default project network and existing external sample networks | [持续发现与六个外部配置变量<br>Continuous discovery and six external settings](docs/discovery.md#本地docker持续采集) |
| `compose.controls.yaml` | 在本地执行已审批的代理和 PostgreSQL 处置操作<br>Optional local execution of approved proxy and PostgreSQL actions | [安全运营与执行边界<br>Security operations and limits](docs/security-operations.md) |
| `compose.validation-sample.yaml` | 使用固定账号、合成对象和真实 PostgreSQL 查询的 API 主动验证样例<br>Active API validation with fixed accounts, synthetic objects, and live PostgreSQL queries | [批准范围及测试清单<br>Approved scope and test checklist](docs/api-validation.md) |
| `compose.openmetadata.yaml` | 独立 OpenMetadata 实例、官方 PostgreSQL 采集器和目录采集侧车<br>Standalone OpenMetadata instance, official PostgreSQL ingestion, and a catalog sidecar | [目录部署<br>Catalog deployment](docs/openmetadata-live.md) |
| `compose.wazuh.yaml` | 根项目中的 Wazuh 管理器、实际 HTTP 检查与事件桥接<br>Wazuh manager, live HTTP checks, and an event bridge in the main project | [事件与复测<br>Events and retesting](docs/wazuh-live.md) |

发现样例库使用独立项目和已有网络，其他覆盖文件按对应模块说明叠加到根项目。先创建已授权的工作区来源、绑定任务及令牌，再把凭据写入 Git 忽略且权限受限的环境文件。组合命令和来源配置以模块文档及实际部署为准。示例地址和来源标识不会自动创建采集任务。

The discovery sample databases use their own project and existing networks. Apply the other overrides to the main project as each module describes. Create an authorized workspace source, a linked job, and a token. Save credentials in a file with restricted permissions that Git ignores. Use the module guides and your deployment settings to select Compose files and configure sources. Example addresses and source IDs do not create collection jobs.

原有专项场景仍从相应 AI 工作流进入，共用页面按 URL 保留范围和工作流。场景页可按已有资产或处理活动读取采集事实，并接入客户侧应用配置 API。数据治理概览中的来源统计包含暂停的发现配置及未撤销集成。 [场景数据自动获取与接入](docs/scenario-data-automation.md)

Open specialized scenarios from the corresponding AI workflow. Shared pages preserve scope and workflow in the URL. Scenario pages can read observations for an existing asset or processing activity and connect to the application configuration API in your environment. Source counts in the data governance overview include paused discovery configurations and integrations that have not been revoked. [Scenario data and integrations](docs/scenario-data-automation.md)

### 在宿主机启动 Go 与 Vue · Run Go and Vue on the host

先按下文的本地数据库步骤启动 PostgreSQL。示例连接串使用 `openssl rand -hex 32` 生成的本地数据库密码。生产连接使用 `sslmode=verify-full`。

Start PostgreSQL by following the local database setup instructions below. The example connection string uses a local database password generated with `openssl rand -hex 32`. Use `sslmode=verify-full` in production.

```sh
set -a
. ./.env
set +a
docker compose up -d --wait db

export SCARLET_DB_DSN="postgresql://$APP_DB_USER:$APP_DB_PASSWORD@$APP_DB_HOST:$APP_DB_PORT/$APP_DB_NAME?sslmode=disable"
export SCARLET_ORIGIN=http://127.0.0.1:8080
export SCARLET_BOOTSTRAP_USER=demo-owner
export SCARLET_BOOTSTRAP_WORKSPACE=demo
export SCARLET_BOOTSTRAP_WORKSPACE_NAME=示例制造工作区
printf '为演示账号生成的密码：'
export SCARLET_BOOTSTRAP_PASSWORD="$(openssl rand -hex 16)"
printf '%s\n' "$SCARLET_BOOTSTRAP_PASSWORD"

npm ci --prefix web
npm run build --prefix web
cd backend
go run ./cmd/server -mode migrate -allow-insecure-loopback
go run ./cmd/server -mode bootstrap -allow-insecure-loopback
unset SCARLET_BOOTSTRAP_PASSWORD
go run ./cmd/server -web ../web/dist -allow-insecure-loopback
```

打开 [赤翎 Go 与 Vue 控制台](http://127.0.0.1:8080)，用首次初始化时生成的账号密码登录。再次执行初始化会保留已建立的账号。开发时也可用 `npm run dev --prefix web`，并将 Go API 的 `SCARLET_ORIGIN` 设为 `http://127.0.0.1:5173`。

Open the [AnyAISec Go and Vue console](http://127.0.0.1:8080) and sign in with the credentials generated during the first setup. Running setup again preserves existing accounts. For development, you can also run `npm run dev --prefix web` and set `SCARLET_ORIGIN` on the Go API to `http://127.0.0.1:5173`.

工作台的「自动采集」支持 PostgreSQL、OpenMetadata 和飞书权限定期采集。托管 PostgreSQL 可采集结构、注释、约束、权限和源内有界格式统计，自动判定数据属性并保存采用的标准与事实，按任务配置生成 G02/G03 证据、整改复测和合规报告快照。 [自动采集、检查与报告](docs/automation.md)

You can schedule collection jobs for PostgreSQL, OpenMetadata and Feishu permissions. Managed PostgreSQL jobs collect schemas, comments, constraints, permissions and format statistics computed within set limits at the source. They infer data attributes and record the standards and observations behind each decision. Depending on the job settings, they also produce G02/G03 evidence, retest fixes and take snapshots of compliance reports. See [Automated collection, checks and reports](docs/automation.md).

「API 安全」可扫描 OpenAPI 3.0 或 3.1 JSON，自动登记接口资产，将鉴权与疑似敏感字段等契约风险接入检查和取证流程，并导出扫描结果。 [API 安全与能力对照](docs/api-security.md)、[API 运行时观测与 HTTPS 接入](docs/runtime-security.md)

API security scans OpenAPI 3.0 and 3.1 JSON documents and registers endpoints as assets. It flags risks in the API contract, such as authentication issues or potentially sensitive fields, for inspection and evidence collection. You can export the scan results. See [API security capabilities](docs/api-security.md) and [Runtime API monitoring and HTTPS integration](docs/runtime-security.md).

“多源自动发现”支持客户侧计划、连接测试、立即采集与令牌轮换；“业务资产目录”保留自动来源、人工确认、CMDB冲突和修订历史。分类采用标准与识别规则版本，人工确认后须取得新的相容正向来源事实才能用于G02复核。[发现、规则与目录](docs/discovery.md)

Multi-source discovery supports local schedules, connection tests, on-demand collection and token rotation in your environment. The business asset catalog tracks automatically discovered sources, manual confirmations, CMDB conflicts and revision history. Each classification records the versions of the standard and detection rules used. After manual confirmation, a G02 review requires fresh evidence from the source that supports the classification. See [Discovery, rules and the catalog](docs/discovery.md).

“API生命周期”对照契约版本与运行时观测；“数据流转”汇总应用、接口、去标识主体和当前真实库表，支持结构快照、差异及来源核验的跨服务Span关系。客户侧JSON识别只上报类型统计。[数据流与本地真实查询样例](docs/data-flows.md)

API lifecycle management compares contract versions with observed traffic. The data flow view brings together applications, endpoints, de-identified subjects and current database tables. It shows schema snapshots, differences and source-verified links between spans across services. Local JSON analysis reports only type statistics. See [Data flows and local query examples](docs/data-flows.md).

“运营与处置”接收过滤后的安全事件，跟踪风险、独立审批、实际执行及回滚回执。PG权限动作仅处理已确认的直接表级SELECT，不覆盖所有者、继承或列级等其他路径。“API主动验证”使用客户侧批准清单，对固定GET目标执行双账号对象授权和显式弱测试凭据验证，结果进入原生G03整改复核链；无任意公网扫描、字典或爆破。[安全运营](docs/security-operations.md)、[API主动验证](docs/api-validation.md)

The security operations module receives filtered security events and tracks risks, independent approvals, actions taken and rollback receipts. PostgreSQL permission changes apply only to confirmed direct table-level `SELECT` grants. Ownership, inherited access, column-level grants and other access paths are outside scope. Active API validation uses an allowlist approved in your environment. It checks object-level authorization with two accounts and tests explicitly designated weak credentials against fixed `GET` endpoints. Results enter the G03 remediation and review workflow. The tool does not scan arbitrary public targets or perform dictionary or brute-force attacks. See [Security operations](docs/security-operations.md) and [Active API validation](docs/api-validation.md).

离线清单导入仍可使用。采集器从客户环境读取源连接配置。在 `backend/` 下运行下面的本地示例，盘点指定 schema 后生成 JSON，使用授权工作区的「集成与导入」上传。生产源使用专用元数据账号，并移除回环明文选项。

You can still import an offline inventory. The collector reads connection settings from your environment. Run this local example from `backend/` to inventory the specified schema and generate a JSON file. Upload the file through Integrations and imports in an authorized workspace. For production sources, use a dedicated metadata account and remove the option that allows unencrypted loopback connections.

```sh
export SCARLET_PG_DSN='postgresql://metadata_user@127.0.0.1:5432/inventory?sslmode=disable'
go run ./cmd/collector -provider postgresql -source CRM -schema public -allow-insecure-loopback > inventory.json
```

OpenMetadata 连接器通过 `SCARLET_OPENMETADATA_URL` 和 `SCARLET_OPENMETADATA_TOKEN` 接收客户侧配置，执行 `go run ./cmd/collector -provider openmetadata -source Catalog -service crm`。令牌由源系统的最小权限身份提供。这条旧离线命令的清单仅包含表名与源端标识；新“多源自动发现”任务使用深目录适配，另读schema、字段、注释、标签、约束与可得血缘。两种入口的覆盖不同，源权限缺项保留unknown。当前导入是增量发现，盘点缺项不会直接删除资产，但当前目录/证据有效性会按对应采集规则失效。

Set `SCARLET_OPENMETADATA_URL` and `SCARLET_OPENMETADATA_TOKEN` in your environment, then run `go run ./cmd/collector -provider openmetadata -source Catalog -service crm`. Use a token from a source account with the minimum required permissions. This older offline command lists only table names and source identifiers. Multi-source discovery jobs also read schemas, fields, comments, tags, constraints and available lineage. Information that source permissions prevent the collector from reading remains `unknown`. Imports are incremental. An asset missing from an inventory stays on record, though the relevant collection rules can invalidate its current catalog entry or evidence.

「分类分级」支持真实资产台账、分类与分级分布、业务分类目录、批量确认和独立评审发布，并提供冻结快照的 CSV/JSON 导出。工作区默认标准及资产逐项选标保存所用等级、条款和取证要求的版本快照。覆盖范围、官方来源及待补条款见 [分类分级标准库](docs/classification-standards.md)。

The classification view shows the asset inventory, distributions by category and sensitivity level, and a business taxonomy. It supports bulk confirmation, independent review before publication and CSV or JSON exports of frozen snapshots. Both workspace defaults and standards selected for individual assets retain versioned snapshots of the levels, clauses and evidence requirements used. See the [Classification standards library](docs/classification-standards.md) for coverage, official sources and outstanding clauses.

分类分级默认使用本地策略。客户侧采集器综合名称、注释、原值格式、正文片段和整列分布，按证据强度自动分类或交由人工确认。台账可直接发起抽样、核对同列证据及批量采用建议。「AI 增强」支持接入用户选择的 HTTPS 模型服务，兼容 Chat Completions 和 Responses 协议。明确授权和预览后才向模型发送匿名特征，原始样本留在客户环境。配置、接口及升级步骤见[分类分级工作台](docs/classification-workbench.md)。

Classification uses local policies by default. The collector in your environment examines names, comments, raw value formats, text excerpts and distributions across entire columns. It classifies data automatically or asks for confirmation based on the strength of the evidence. From the inventory, you can sample data, compare evidence for the same column and accept suggestions in bulk. Optional AI assistance works with an HTTPS model service of your choice that supports Chat Completions or Responses. You must preview and explicitly authorize the anonymized features before sending them to the model. Raw samples stay in your environment. See the [Classification workbench](docs/classification-workbench.md) for setup, interfaces and upgrades.

### 文件、指纹及识别增强 · Files, fingerprints and enhanced detection

本地文件Agent支持有界文本、CSV、JSON/JSONL、DOCX/PPTX识别；PDF及图片OCR需在采集机显式配置Poppler/Tesseract。只上传匿名文件引用、命中统计和覆盖，不上传正文。源端HMAC指纹支持文件/运行时等值调查；加解密转换SDK需要客户明确接入，保留同源审计及两侧指纹关系，不通用解密。[文件与指纹说明](docs/file-content-and-value-evidence.md)。

The local file agent scans text, CSV, JSON/JSONL and DOCX/PPTX files within set limits. For PDFs and image OCR, configure Poppler and Tesseract on the collection host. The agent uploads only anonymized file references, match statistics and coverage data. File contents stay local. HMAC fingerprints generated at the source help match identical values across files and runtime events. The optional encryption and decryption SDK requires explicit integration. It preserves audit records at the source and links fingerprints before and after each transformation. It cannot decrypt arbitrary data. See [Files and fingerprints](docs/file-content-and-value-evidence.md).

分类知识采用本地词项检索，逐次授权后将选定摘录交给自选模型。本地监督模型支持显式训练/评估划分、指标及版本化参考预测。独立发布快照及安全事件可由绑定客户侧Agent投递至明确接收方，接收回执与第三方内部应用分别记录。[知识、训练与交付](docs/classification-intelligence-and-delivery.md)。

Search the classification knowledge base locally by keyword. Sending selected excerpts to a model of your choice requires approval each time. Local supervised models support explicit training and evaluation splits, metrics and versioned reference predictions. A paired agent in your environment can deliver independently published snapshots and security events to designated recipients. Delivery receipts and the recipient’s internal use of the data are recorded separately. See [Knowledge, training and delivery](docs/classification-intelligence-and-delivery.md).

### 处理活动、历史数据与监管检查 · Processing activities, historical data and regulatory checks

对外共享、数据出境和 AI 使用均可从活动详情创建关联检查。证据、整改复测和独立复核沿用同一工作流，JSON 导出包含对应的活动范围。 [处理活动操作](docs/activities.md)

From the activity details, create linked checks for external data sharing, cross-border data transfers or AI use. Evidence collection, retesting after remediation and independent review follow the same workflow. JSON exports include the scope of the associated activity. See [Managing processing activities](docs/activities.md).

「检查模板」内置对外共享、数据出境和 AI 使用三套模板，共 11 项。工作区负责人可配置适用条件、取证要求、验收标准并发布新版本。已有检查保留原版本。「合规报告」可按工作区或活动导出 HTML 和 JSON。 [检查模板与报告说明](docs/templates-reports.md)

The three built-in templates cover external sharing, cross-border transfers and AI use, with 11 checks in total. Workspace owners can set applicability conditions, evidence requirements and acceptance criteria, then publish new versions. Existing checks retain their original template version. Export compliance reports by workspace or activity in HTML or JSON. See [Check templates and reports](docs/templates-reports.md).

“合规评估”提供PIA、出境、AI使用、业务变更四类版本化问卷，保留采用条款、活动和机器事实、答复、证据引用、缺口与独立复核；活动或来源变化触发待重评。专项报告独立导出，合规报告仅冻结相关活动的评估引用和状态，不把问卷完整性校验等同实质法律结论。[专项评估说明](docs/assessments.md)

Compliance assessments use versioned questionnaires for privacy impact assessments (PIAs), cross-border transfers, AI use and business changes. Each assessment records the applicable clauses, activity details, machine observations, responses, evidence references, gaps and independent review. When an activity or source changes, the system flags the assessment for another review. Export individual assessment reports separately. Compliance reports capture only the assessment references and status for the relevant activities. Questionnaire completeness alone cannot establish legal compliance. See [Assessment details](docs/assessments.md).

报告还冻结目录不可变评估、运行时命中时策略与实际窗口/分母、关联处置与来源回执、整改及独立复核。`applied`为执行来源回执，不自动认定检查“已验证”；客户样本和原始日志不进入这些报告。

Reports also preserve immutable catalog assessments, the policy in effect at each runtime match, the actual observation window and denominator, related actions, source receipts, remediation and independent review. An `applied` receipt confirms that the source executed an action. The check still requires verification. Reports exclude customer samples and raw logs.

原 Django 用户可使用一次性命令将工作区、资产分级、处理活动、检查、证据及审计事件导入同一 PostgreSQL 数据库的 `plume` schema。命令默认只预检，正式导入使用 `-apply`，迁入账号默认停用并按需设置新密码。 [Django 迁移手册](docs/django-migration.md)

If you previously used Django, a one-time command can import workspaces, asset sensitivity levels, processing activities, checks, evidence and audit events into the `plume` schema of the same PostgreSQL database. The command runs preflight checks by default. Use `-apply` to import the data. Imported accounts are disabled by default. Set new passwords as needed. See the [Django migration guide](docs/django-migration.md).

升级现有 Go 预览时，先执行 `go run ./cmd/server -mode migrate -allow-insecure-loopback`。该命令更新 Go 数据库结构。迁入 Django 历史数据时，按迁移手册另行执行导入。

To upgrade an existing Go preview, first run `go run ./cmd/server -mode migrate -allow-insecure-loopback` to update the database schema for the Go service. Follow the migration guide to import historical Django data separately.

从 `backend/` 为工作区创建独立复核账号。请在本机为 `SCARLET_REVIEWER_PASSWORD` 设置单独的密码，并在执行后清除环境变量。重复执行会保留已有复核账号密码。

From `backend/`, create an independent reviewer account for the workspace. Set `SCARLET_REVIEWER_PASSWORD` locally to a separate password and unset it afterward. Running the command again preserves the existing reviewer password.

```sh
export SCARLET_REVIEWER_USER=demo-reviewer
go run ./cmd/server -mode add-reviewer -allow-insecure-loopback
unset SCARLET_REVIEWER_PASSWORD
```

经办人可以在「监管检查」关联资产与规则、登记脱敏证据并提交。创建人、当前提交人和证据登记人都需要回避复核。飞书 G03 检查可绑定指定的直接协作者，要求整改后登记整改记录、重新采集同一目标，再由独立复核人核对。采集器通过模拟飞书接口测试，Go、PostgreSQL 与 Vue 通过合成清单跑通完整流程，真实飞书租户联调待进行。 [联调步骤与验收口径](docs/feishu.md)

Under Regulatory checks, operators can link assets and rules, record redacted evidence and submit a check. The creator, current submitter and anyone who recorded evidence must recuse themselves from review. A Feishu G03 check can target a specific direct collaborator. After applying a fix, record it and collect fresh evidence for the same target before independent review. The collector passed tests against a simulated Feishu API. The full Go, PostgreSQL and Vue workflow ran with a synthetic inventory. Testing with a live Feishu tenant is still pending. See [Integration steps and acceptance criteria](docs/feishu.md).

运行 `go test -race -p 1 ./...` 时，为 `PLUME_STORE_TEST_DSN` 配置可丢弃的独立PostgreSQL18/SCRAM测试库，以执行持久化和授权集成测试。各包共享全局采集队列，因此按包串行，仍启用竞态检测。原生数据库、PG权限执行、HTTP/HTTPS代理、跨服务链路、主动验证、问卷与报告的真实/协议测试边界分别见模块文档；没有对应环境变量的集成测试会跳过，不能把跳过计为已验收。GitHub Actions验证两个开发栈，并使用独立样例测试Django历史导入。

To run the persistence and authorization integration tests with `go test -race -p 1 ./...`, point `PLUME_STORE_TEST_DSN` to a separate, disposable PostgreSQL 18 test database with SCRAM authentication. Packages share a global collection queue, so they run one at a time with race detection enabled. The module guides describe which tests use live systems and which exercise protocols for native databases, PostgreSQL permission changes, HTTP/HTTPS proxies, cross-service tracing, active validation, questionnaires and reports. The test runner skips integration tests when required environment variables are missing. Skipped tests do not count toward acceptance. GitHub Actions checks both development stacks and tests the Django history import with a separate fixture.

## Django 基线本地运行 · Running the Django baseline locally

需要 Python 3.14 和 Docker Compose。开发、测试和生产均使用 PostgreSQL。本地 Compose 启动 PostgreSQL 18，默认只监听本机的 `127.0.0.1:5432`。

You need Python 3.14 and Docker Compose. All environments use PostgreSQL. The local Compose configuration starts PostgreSQL 18 and binds it only to `127.0.0.1:5432` by default.

首次运行时，在项目根目录创建本地配置并生成数据库密码。将生成的值填入 `.env` 的 `APP_DB_PASSWORD`，保留 `.env.example` 中的空值。

For the first run, create the local configuration file and generate a database password from the project root. Set `APP_DB_PASSWORD` in `.env` to the generated value. Leave it blank in `.env.example`.

```sh
cp .env.example .env
chmod 600 .env
openssl rand -hex 32
```

在同一个终端加载配置，启动数据库，再初始化工作区。为两个应用账号分别设置密码，用来体验提交和独立复核。

In the same terminal, load the configuration, start the database, and initialize the workspace. Set separate passwords for the two accounts so you can try submitting work under one account and reviewing it independently under the other.

```sh
set -a
. ./.env
set +a
docker compose up -d --wait db

python3.14 -m venv .venv
source .venv/bin/activate
python -m pip install -r requirements.txt

python manage.py migrate
python manage.py provision_workspace demo "演示工作区" demo-owner --role owner
python manage.py provision_workspace demo "演示工作区" demo-reviewer --role reviewer
python manage.py seed_demo demo
python manage.py runserver
```

新账号的密码按命令提示设置，自动化创建新账号时可通过环境变量 `APP_PROVISION_PASSWORD` 注入密码。`seed_demo` 为尚无业务数据的工作区写入合成样本。 [打开本地登录页](http://127.0.0.1:8000/login/)

Set the password for each new account when prompted. For automated provisioning, supply the password through `APP_PROVISION_PASSWORD`. The `seed_demo` command adds synthetic samples to a workspace only if it has no business data. [Open the local login page](http://127.0.0.1:8000/login/)

本地数据库使用 Docker 数据卷。若本机端口已被占用，修改 `.env` 中的 `APP_DB_PORT`，再加载配置并启动。已有数据库的数据卷沿用初始化时设置的账号密码。早期预览的演示数据可以在新库重新生成。有需保留的 SQLite 数据时，先保留原文件，再单独规划导入和核验。

The local database stores its data in a Docker volume. If the port is in use, change `APP_DB_PORT` in `.env`, reload the configuration, and start the database. Existing volumes retain the credentials set at initialization. You can regenerate demo data from earlier previews in a fresh database. To preserve SQLite data, keep the original file and plan a separate import and verification step.

## 验证 · Verification

在已激活虚拟环境、加载 `.env` 且 PostgreSQL 已启动的终端运行以下命令。

Run these commands in a terminal with the virtual environment active, `.env` loaded, and PostgreSQL running.

```sh
python manage.py makemigrations --check --dry-run
python manage.py test
```

GitHub Actions 使用临时 PostgreSQL 服务验证迁移和测试。Django 测试会创建独立的测试库，因此运行测试的本地账号需要创建数据库的权限。 [Django 测试数据库说明](https://docs.djangoproject.com/en/5.2/topics/testing/overview/#the-test-database)

GitHub Actions uses a temporary PostgreSQL service to check migrations and run tests. Django creates a separate test database, so the local database account running the tests needs permission to create databases. [Django test databases](https://docs.djangoproject.com/en/5.2/topics/testing/overview/#the-test-database)

## 生产配置与范围 · Production configuration and scope

### Go 与 Vue 控制台 · Go and Vue console

云端和私有化部署使用根目录 `Dockerfile` 构建的同一 Go/Vue 镜像。由负载均衡器或反向代理终止 HTTPS，把控制台页面、`/api/` 及企业身份开通使用的 `/scim/v2/` 转发到同一个私有 HTTP 服务。将 `SCARLET_ORIGIN` 设为用户实际访问的完整来源，例如 `https://security.example.net`，带非默认端口时也要包含端口，末尾不加斜线。代理保留请求的 `Origin`，服务端以配置值核对浏览器写请求。

Cloud and self-hosted deployments use the same Go/Vue image built from the `Dockerfile` at the project root. Terminate HTTPS at the load balancer or reverse proxy. Forward console pages, `/api/`, and the `/scim/v2/` endpoints for enterprise identity provisioning to the same private HTTP service. Set `SCARLET_ORIGIN` to the full origin users visit, such as `https://security.example.net`. Include any nondefault port and omit the trailing slash. The proxy must preserve the `Origin` header so the server can check browser write requests against the configured origin.

使用 `SCARLET_DB_DSN` 连接私网 PostgreSQL 18，设置 `sslmode=verify-full`，并使用与服务端证书匹配的数据库域名。需要私有 CA 时，将证书链只读挂载到迁移和服务容器都可读取的位置，在连接串中通过 `sslrootcert` 指定容器内路径。连接信息由部署环境注入。 [PostgreSQL TLS 校验](https://www.postgresql.org/docs/18/libpq-ssl.html)

Supply `SCARLET_DB_DSN` through the deployment environment to connect to PostgreSQL 18 on the private network. Set `sslmode=verify-full` and use a database hostname that matches the server certificate. If you use a private CA, mount its certificate chain read-only where both the migration and service containers can access it. Set `sslrootcert` in the connection string to the path inside the containers. [PostgreSQL TLS verification](https://www.postgresql.org/docs/18/libpq-ssl.html)

使用 `docker run` 时，在镜像名后直接传入下面的 `-mode` 和其他参数，由镜像入口调用 `scarlet-server`。

When using `docker run`, pass `-mode` and the other arguments below directly after the image name. The image entrypoint invokes `scarlet-server`.

1. 对已有工作区先备份 PostgreSQL，并保留原有的部署密钥及配置。使用具备目标 schema 迁移权限的数据库账号，独立运行当前镜像的 `scarlet-server -mode migrate`。迁移成功后再启动新版本服务。<br>For existing workspaces, back up PostgreSQL first and keep the deployment secrets and configuration. Run `scarlet-server -mode migrate` as a separate job using the current image and a database account with migration privileges on the target schema. Start the new service version only after the migration succeeds.
2. 首次初始化时，按本机 Docker 一节所列的 `SCARLET_BOOTSTRAP_*` 变量设置负责人和工作区，单独运行 `scarlet-server -mode bootstrap`。部署持续运行的服务时只注入运行所需配置。<br>On first setup, configure the owner and workspace with the `SCARLET_BOOTSTRAP_*` variables in the local Docker instructions. Run `scarlet-server -mode bootstrap` separately. Supply only the settings the long-running service needs at runtime.
3. 托管服务须与迁移账号分开。迁移后按[部署手册](docs/saas-tenants.md#托管服务的数据库身份)运行[服务账号授权脚本](docs/saas-runtime-grants.sql)。切换到受限连接后先执行 `scarlet-server -mode check-runtime-role`，再按需要设置 `SCARLET_SERVICE_ROLE` 为 `api`、`ingest`、`worker` 或 `all`。拆分运行时保留后台任务进程。<br>Hosted deployments require separate database accounts for the service and migrations. After migration, run the [service account grants script](docs/saas-runtime-grants.sql) as described in the [deployment guide](docs/saas-tenants.md#托管服务的数据库身份). Switch to the restricted connection and run `scarlet-server -mode check-runtime-role` before setting `SCARLET_SERVICE_ROLE` to `api`, `ingest`, `worker`, or `all` as needed. Keep a background worker running if you split the roles across processes.
4. 通过镜像入口运行 `scarlet-server -mode serve -addr 0.0.0.0:8080 -web /app/web`，由私有网络内的代理转发到容器端口 `8080`。单机代理与容器同宿主机时，可用 `-p 127.0.0.1:18080:8080` 将端口映射到回环地址，并由宿主机防火墙限制入口。生产服务和迁移使用 PostgreSQL TLS，不传入 `-local-docker`、`-local-docker-https` 或 `-allow-insecure-loopback`。 [Docker 端口映射](https://docs.docker.com/engine/network/port-publishing/)<br>Run `scarlet-server -mode serve -addr 0.0.0.0:8080 -web /app/web` through the image entrypoint and forward requests from the private network proxy to port `8080` in the container. If the proxy and container share a host, you can publish the port on the loopback interface with `-p 127.0.0.1:18080:8080` and restrict access with the host firewall. Use PostgreSQL TLS for both the production service and migrations. Omit `-local-docker`, `-local-docker-https`, and `-allow-insecure-loopback`. [Docker port publishing](https://docs.docker.com/engine/network/port-publishing/)
5. 内部 `GET /healthz` 返回 `204` 表示 HTTP 服务可响应。`GET /readyz` 返回 `204` 表示可以访问数据库且必需迁移已就绪。再经 HTTPS 入口打开控制台，用已授权账号读取工作区、配置和回执，并检查非代理网络无法直连服务。云上网络、数据库恢复、企业身份与客户侧执行点需要在实际部署环境各自验收。<br>A `204` response to an internal `GET /healthz` request confirms the HTTP service is responding. A `204` from `GET /readyz` confirms database connectivity and completion of required migrations. Open the console over HTTPS and use an authorized account to read the workspace, configuration, and receipts. Check that networks outside the proxy network cannot access the service directly. Validate cloud networking, database recovery, enterprise identity, and customer-side enforcement points separately in the actual deployment environment.

### Django 兼容项目 · Django compatibility project

未设置 `APP_ENV` 时按生产模式启动。生产建议使用私网可达的托管 PostgreSQL 18，及时更新小版本，并启用备份及时间点恢复。生产模式要求显式允许的主机列表和独立密钥，启用 HTTPS 跳转、HSTS 及安全会话和 CSRF Cookie。仓库中的 Compose 与 Django 开发服务器用于本地开发。 [PostgreSQL 版本支持](https://www.postgresql.org/support/versioning/)

The application starts in production mode when `APP_ENV` is unset. For production, we recommend managed PostgreSQL 18 on a private network, prompt minor version updates, backups, and point-in-time recovery. Production mode requires an explicit list of allowed hosts and a dedicated secret key. It enables HTTPS redirects, HSTS, and the Secure flag on session and CSRF cookies. The Compose configuration in this repository and the Django development server are for local development. [PostgreSQL version support](https://www.postgresql.org/support/versioning/)

| 环境变量<br>Environment variable | 用途<br>Purpose |
| --- | --- |
| `APP_SECRET_KEY` | 由部署环境注入的随机密钥，至少 50 个字符<br>A random secret key of at least 50 characters supplied by the deployment environment. |
| `APP_ALLOWED_HOSTS` | 逗号分隔的明确域名或地址<br>A comma-separated list of specific hostnames or addresses. |
| `APP_DB_NAME`、`APP_DB_USER`、`APP_DB_PASSWORD`、`APP_DB_HOST` | PostgreSQL 连接信息。主机应匹配服务端证书<br>PostgreSQL connection settings. The hostname should match the server certificate. |
| `APP_DB_PORT` | PostgreSQL 端口，默认 `5432`<br>The PostgreSQL port, which defaults to `5432`. |
| `APP_DB_SSLROOTCERT` | PostgreSQL CA 文件路径，未设置时使用客户端默认 CA 位置<br>The path to the PostgreSQL CA file. If unset, the client uses its default CA location. |
| `APP_TRUST_PROXY_HTTPS` | 仅在受信代理剥离客户端同名头并覆盖 `X-Forwarded-Proto` 时设为 `1`<br>Set to `1` only if a trusted proxy strips any client-supplied `X-Forwarded-Proto` header and sets its own value. |

数据库连接使用 `verify-full` 校验证书链和主机名。使用托管服务的数据库域名，并将其 CA 文件挂载到应用和迁移任务可读的位置。通过部署环境的密钥管理服务分别注入应用密钥和数据库凭据。 [PostgreSQL TLS 校验](https://www.postgresql.org/docs/18/libpq-ssl.html)

Database connections use `verify-full` to verify the certificate chain and hostname. Use the database hostname provided by the managed service and mount its CA file where the application and migration jobs can read it. Supply the application secret and database credentials separately through your deployment environment’s secrets manager. [PostgreSQL TLS verification](https://www.postgresql.org/docs/18/libpq-ssl.html)

为数据库准备两个角色。迁移角色可在应用 schema 中创建对象并拥有这些对象，用于发布时执行 `python manage.py migrate`。运行角色仅获得连接、schema 使用以及业务所需的表和序列权限。对迁移角色日后创建的对象配置对应的默认授权。发布任务和应用服务各自注入所属角色的 `APP_DB_USER` 和 `APP_DB_PASSWORD`。 [PostgreSQL 默认权限](https://www.postgresql.org/docs/18/sql-alterdefaultprivileges.html)

Create two database roles. The migration role creates and owns objects in the application schema and runs `python manage.py migrate` during deployment. Grant the runtime role only permission to connect, use the schema, and access the tables and sequences the application needs. Set matching default privileges for future objects created by the migration role. Supply `APP_DB_USER` and `APP_DB_PASSWORD` for the appropriate role to the deployment job and application service separately. [PostgreSQL default privileges](https://www.postgresql.org/docs/18/sql-alterdefaultprivileges.html)

生产环境使用 WSGI 服务加载 `config.wsgi:application`，通过部署平台提供 TLS 和静态文件服务。上线前运行 `python manage.py collectstatic --noinput` 和 `python manage.py check --deploy`，并配置登录限速、监控和恢复演练。

In production, load `config.wsgi:application` with a WSGI server. Use the deployment platform for TLS and static file serving. Before going live, run `python manage.py collectstatic --noinput` and `python manage.py check --deploy`, configure login rate limits and monitoring, and schedule recovery drills.

当前版本接收源系统引用和脱敏证据。已接入的目录和权限信息可定期采集。企业负责确认规则适用范围、执行授权整改和独立复核。

The current version accepts references to source systems and redacted evidence. It can collect catalog and permission data from connected sources on a schedule. Your organization is responsible for determining which rules apply, carrying out authorized remediation, and conducting independent reviews.

## 数据外发与事件调查 · Outbound data transfers and incident investigation

数据外发与事件调查支持与来源绑定的脱敏终端、数据库及 AI 上下文，整合 Wazuh FIM 与 pgAudit 记录。系统支持源端受控文本复制、AI 出口转发前检查、冻结调查记录，以及可选的模型辅助分析。正常活动审计和风险发现分别处理，允许的操作不会进入整改待办。[数据安全事件与调查](docs/data-security-events-and-cases.md)

Investigators can review redacted endpoint, database, and AI context linked to its source, along with records from Wazuh FIM and pgAudit. Controls cover text copying at the source and checks before the AI gateway forwards data. Investigators can freeze case records and optionally consult a model for analysis. Permitted actions stay in the audit log and out of the remediation queue. [Data security events and investigations](docs/data-security-events-and-cases.md)

登记整改或收到成功执行回执后，系统在相同范围内收集一个完整的新观测窗口，自动复测运行时规则并提交独立复核。来源无响应、采集状态未知、策略或来源失效、主体范围缩小均无法通过复测。原经办人不能独立核验。规则版本变化后，须按新版本重新整改并收集新的观测窗口。

After a remediation record or successful execution receipt arrives, the system collects a full new observation window with the same scope, retests the runtime rule, and submits the result for independent review. Retests cannot pass if a source falls silent, capture status is unknown, a policy or source becomes invalid, or the scope of monitored subjects narrows. The original operator cannot serve as the independent reviewer. A rule change requires fresh remediation and a new observation window under the revised rule.

### USB、打印与剪贴板 · USB, printing, and clipboard

终端设备支持临时通道策略、独立审批、源端加载回执及实际操作取证。Windows 执行器区分原生观察与显式受控动作。加载回执仅表明策略已加载，无法证明全系统拦截有效。下载与接入命令见[终端通道说明](docs/endpoint-channel-enforcement.md)。

Endpoint controls support temporary channel policies, independent approval, receipts confirming policy loading, and evidence of actual operations. The Windows agent distinguishes native observation from explicitly controlled actions. A load receipt alone cannot establish system-wide blocking. See the [endpoint channel guide](docs/endpoint-channel-enforcement.md) for downloads and setup commands.

Windows 企业终端提供[部署与验收包源文件](endpoint/windows-enterprise/README.md)及[原生控制契约](docs/windows-enterprise-native-controls.md)。支持的固定操作包括禁止写入可移动存储、暂停指定的本地打印队列、限制 RDP 剪贴板重定向。各项操作采用独立审批、限时租约、分阶段取证和保守恢复。Docker 构建生成 x64 和 ARM64 执行器、ZIP 包及独立的 SHA-256 清单，可从终端设备页下载。Windows 实机和 PowerShell/SCM 运行验收仍待完成，读取配置无法证明拦截生效。

For enterprise Windows endpoints, see the [deployment and acceptance test package source](endpoint/windows-enterprise/README.md) and [native control specifications](docs/windows-enterprise-native-controls.md). The predefined controls deny writes to removable storage, pause a selected local print queue, or restrict RDP clipboard redirection. Each uses independent approval, a time-limited lease, evidence collection at each stage, and a cautious recovery procedure. Docker builds produce x64 and ARM64 agents, ZIP packages, and a separate SHA-256 manifest for download from the endpoint devices page. Validation on Windows hardware and testing with PowerShell and the Service Control Manager (SCM) are pending. Reading back a setting alone cannot confirm that blocking works.

Windows 本地剪贴板支持按交互用户监听会话，命中四类文本规则后可按条件清除内容。系统使用稳定的匿名会话标识、独立审批和有效期限制，记录匿名的操作意图及结果。已明确集成的应用可在写入前执行受控阻断。变化后清除无法保证在任意应用粘贴前拦截，仍需在 Windows 实机验收。部署步骤和 Office、Edge、Chrome、记事本待测项见[用户会话说明](docs/windows-clipboard-session.md)和[部署包说明](endpoint/windows-enterprise/README.md)。

The local Windows clipboard listener runs per interactive user session and can conditionally clear content matching four categories of text rules. It uses stable anonymous session IDs, independent approval, and expiry limits, and records anonymized evidence of intended actions and results. Explicitly integrated applications can block writes before they occur. Clearing the clipboard after a change cannot guarantee interception before pasting in every app. Validation on Windows hardware is pending. For setup and remaining tests in Office, Edge, Chrome, and Notepad, see the [user session guide](docs/windows-clipboard-session.md) and [deployment package guide](endpoint/windows-enterprise/README.md).

## 许可证 · License

项目代码使用 Apache License 2.0，详见 [LICENSE](LICENSE)。界面字体 Grove Sans SC 是思源黑体的重命名子集，按 SIL Open Font License 1.1 分发。 [字体许可证](governance/static/governance/fonts/OFL.txt)

The project code is licensed under the [Apache License 2.0](LICENSE). Grove Sans SC, the interface font, is a renamed subset of Source Han Sans distributed under the [SIL Open Font License 1.1](governance/static/governance/fonts/OFL.txt).
