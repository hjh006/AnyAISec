# 客户侧验证与接入手册

本页只说明客户网络内的证据产生、交付和核对方法。示例使用经批准的合成输入，二进制由本发布版 `backend/cmd` 下的同名目录构建。部署前核对[接口状态](client-contracts.md)。在专用账号的私有目录工作，设置 `umask 077`。不同工作区和不同用途分别生成密钥，由机密管理系统注入，不放在命令行、工单或控制台中。只向工作区提交下文明确列出的结果文件。

## 知识库与身份

使用 `ai-document-file-source` 的 PostgreSQL 模式替代文件模式。按[只读视图契约](../backend/cmd/ai-document-file-source/testdata/knowledge.sql)实现 `scarlet_kb` 下五个同名视图。该 SQL 带合成数据，只允许在独立空测试库运行。客户环境由数据方提供受限视图，将范围限定到获批工作区。

| 视图 | 权威来源和要求 |
| --- | --- |
| `snapshots` | 同步批次、修订、完整性、同步时点和有效期。权限、身份、目录必须在一个一致快照中发布，未完成时置为不完整。 |
| `identities` | 将工作区、应用和平台主体唯一映射到企业身份，含启用状态、修订和有效期。 |
| `memberships` | 提供已解析的有效组成员关系，处理嵌套组、禁用身份、离职与撤权。 |
| `permissions` | 应用和文档级授权，一行只能指向一个主体或一个组，明确拒绝优先。 |
| `documents` | 正文、启用状态、内容版本、ACL 修订、有效期以及正文 UTF-8 字节的 SHA-256。 |

来源登录仅授予相应 schema 的使用权和五个视图的读取权，限制登录可继承或切换的角色。连接使用 `sslmode=verify-full`，证书和主机名匹配。保存私有来源令牌、单独的 32 字节十六进制回执密钥和单独的数据库连接文件。Unix 文件归服务账号所有且权限 0600，父目录 0700。Windows 使用只允许服务账号和 SYSTEM 的专用 ACL，排除重解析点。

```sh
ai-document-file-source -workspace pilot -listen 127.0.0.1:8901 \
  -tls-cert "$SOURCE_CERT" -tls-key "$SOURCE_TLS_KEY" \
  -knowledge-dsn-file "$KB_DSN_FILE" -token-file "$SOURCE_TOKEN_FILE" \
  -knowledge-proof-key-file "$PROOF_KEY_FILE" -knowledge-receipts "$RECEIPTS"
```

按[授权资料源](ai-security-source-connector.md)接入 `/resolve` 并核对 `/healthz`。HTTP 明文只允许隔离测试显式使用 `-local` 和回环地址。文件模式的 `-config` 与数据库模式互斥。每次读取使用只读事务，并在返回之前再次核对独立快照。组权限、文档版本、内容摘要、身份及同步批次发生变化时停止放行。同步记录五分钟后失效，授权最多 30 秒，且不超过同步、主体、成员、权限和资料的最早适用截止时间。超时、记录异常或证据不可写时不得回退到旧副本。

### 核对回执

每个实例独占一个私有 JSONL 文件。每行含序号、前一条摘要、工作区和范围的 HMAC 引用、时间、决定、数量、耗时、适用版本引用及本条 HMAC。授权回执证明资料源作出了决定，不能证明调用方收到结果或外部工具已执行。网络观测、授权、工具开始和最终回执分开核对。原始资料和身份映射只在客户侧留存。

停止该实例后封存文件，使用独立留存的末条摘要复核。首次封存时去掉 `-knowledge-expected-tail`，将输出的 `tail` 与封存日期、工作区和密钥版本一起保存到独立可信位置。轮换后使用新路径，保留历史密钥直至留存期结束。

```sh
ai-document-file-source -verify-knowledge-receipts -workspace pilot \
  -knowledge-proof-key-file "$PROOF_KEY_FILE" -knowledge-receipts "$RECEIPTS" \
  -knowledge-expected-tail "$TRUSTED_TAIL"
```

工具离线核验序号、链条、工作区、HMAC 和行完整性。通过时输出总数、允许、拒绝、不可用计数、末条摘要和 `anchorChecked`。缺少独立锚点时无法识别连续尾部被整体删去。持有密钥的一方可以重算 HMAC。请把原件、密钥和独立留存的摘要分权管理。断电残行需封存调查，不得静默截断后继续。

验收时先使用独立空库和临时账号，在 `backend` 下运行 `go test -race -count=3 -v ./cmd/ai-document-file-source -run TestKnowledge`。通过 `PLUME_KNOWLEDGE_TEST_DSN` 注入本机专用空库，缺失该参数会跳过数据库试点。测试账号只在隔离库创建合成结构和临时只读登录。核对正常检索、跨组拒绝、显式否决、错误增权、组撤销、过期、内容与 ACL 变化及不可用。模拟工具仅执行合成只读动作。另在客户系统记录上游变更、同步完成、首次拒绝三个时点。应用侧未知结果按[值班与复核](ai-risk-review.md#值班与复核)追踪，避免重复执行。

按[发布演练](release-assurance.md#复跑容量和故障场景)运行 `http_contracts.py --scoped-server` 还会启动独立的资料源程序。该场景在隔离库建立两个工作区，经过目录发布和任务授权，用真实网关和控制端访问合成资料、模拟模型和只读工具。撤销成员、修改版本和中断权限源均须在工具收到请求前停止。工具接收后中断回包时，检查网关是否只调用一次、重放回执是否只保留一条待办、后续不同调用是否独立、源端回执是否通过离线链校验。模拟数据源的测量从本地同步事务提交开始，不含外部身份系统到数据源的同步时间。

## OpenAPI 运行契约

同一来源使用与运行遥测一致的 `SCARLET_OTLP_PRIVACY_KEY`，至少 32 字节且不同于令牌。保留密钥版本。只处理支持的 OpenAPI 3.0 或 3.1 JSON，最大 1 MiB。对引用无法解析、输入含糊或范围不完整的情况先修正客户侧文档，不将缺少的操作推断为已移除。

```sh
result-projector -kind openapi_contract < "$PRIVATE_OPENAPI" > contract-result.json
```

在 API 运行来源的契约面板导入 `contract-result.json`。变更前后各导入一次，核对契约修订、操作引用、规则差异、已新增、移除和变动项。运行证据另按当前修订和近 24 小时观察窗口核对。工作区下 `/api-security/runtime/sources/{source}/contract/history?revision={修订}` 返回历史差异。旧扫描明细、只含计数的 `openapi_scan` 和运行契约用途不同，历史结果不会推断本次流量。原始路径、样例、说明、认证内容和密钥不随操作明细上报。

## 分类、模型和节点

1. 历史资产可查看旧快照。以当前管理器能力、节点授权及来源绑定判断重采入口。无有效绑定时先核对迁移。只读成员不发起任务。
2. 如需对比模型，在授权环境准备 JSON，含 `family`、`version`、`minScore` 和 `examples`。每条样例含 `text`、`category`、`split`。类别使用 `business`、`personal`、`sensitive_personal`。训练与留出评估分别使用 `train` 和 `evaluation`。合计 8 至 500 条，训练至少 6 条且至少两个类别，评估至少两条。去重并检查评估集与训练集没有重叠。正式推广前用具有代表性的独立留出集。
3. 通过机密系统设置独立的 `SCARLET_CLASSIFICATION_MODEL_KEY_HEX`，为 32 字节的 64 位十六进制字符串。预先创建私有目录。投影把模型文件写到本地，标准输出只包含算法、引用、训练数和混淆矩阵。

```sh
result-projector -kind classification_model -model-dir "$PRIVATE_MODELS" \
  < "$PRIVATE_DATASET" > classification-result.json
```

4. 在分类工作台选择已发布且带人工结论的版本，登记结果并由他人复核。用相同评估集摘要比较各类别命中、误报、漏报和未判定数。旧模型记录和人工结论保留。模型和原始样本均不上传。
5. 使用客户批准的分发方式将对应模型文件预置到目标节点的私有目录。只分发模型文件，不复制运行指针或锁。选择同一发布记录已接收的交付目标，并绑定独立随机生成的 64 位小写十六进制节点引用。配置 `SCARLET_CLASSIFICATION_NODE_REF`、`SCARLET_CLASSIFICATION_DELIVERY_TOKEN` 及上述模型密钥。使用目标的 HTTPS 来源和独立运行目录。

```sh
classification-delivery-agent -url "$SCARLET_URL" -model-dir "$PRIVATE_MODELS" -interval 10s
```

6. `results-v2` 节点检查目标版本、代次及文件完整性，暂存后提交 `prepared`。服务端再次核验当前权限并返回短时启用许可。节点启用并读回相同模型、任务与代次后才提交 `adopted`。暂存不计入采用。不同代次、无效许可、文件缺失或回执冲突不会续期。撤销或目标失效后回收指针，断联时本地授权最多两分钟。历史成功和近期核对分开显示，回执不能证明每次业务推理都使用了该模型。
7. 可另用 `result-projector -kind classification_prediction -model-dir "$PRIVATE_MODELS"` 读取标准输入 `{"texts":["合成业务说明"]}`，单批 1 至 128 条。仅返回引用和类别，低置信度可为 `unknown`。回退选择同一节点与目标曾采用且仍获准的版本，再核对新代次、回执及本地预测。


## 资产与 AI 数据路径

在分类工作台确认资产分类和来源。处理活动绑定当前已发布应用，选择对应资料版本，并在本地计算关联依据文件的 SHA-256。由另一位有权限的成员核对关联和时效。角色、分类修订、节点绑定、活动、发布目录或文档版本变化后重新核对。过期或撤销的关联不能作为当前路径依据。

图谱沿资产、知识库、资料、应用、模型和工具展示可达范围。逐项核对主体交集、许可用途、区域、训练约束和期限。分类不匹配会产生核查事项。配置可达、实际命中和终端执行是不同证据，关联审批不会为任何用户新增访问权。活动下的 `/ai-data-links` 支持读取、申请、复核和撤销。

## 组件清单和变更

1. 先按[供应链](ai-supply-chain.md)登记受信发布者并固定制品。选择已发布的模型、工具或技能，复制清单面板提供的 `subject` 对象，不得手动拼接或跨发布版复用。
2. 客户端首先独立核对实际制品，记录实测 SHA-256。准备本地 JSON，字段为 `subject`、`observedDigest`、`observedAt`（RFC 3339）、`coverage` 和 `bom`。`bom` 为扁平 CycloneDX JSON 1.4 至 1.6。最多 512 个组件、2,048 条依赖，本地输入最大 8 MiB。组件需可唯一解析，嵌套清单、无法解析的依赖或歧义应先在来源系统处理。
3. 未做风险评估时使用 `inventory_only`。已评估才使用 `reviewed` 并提供 `vulnerabilities` 数组。明确无发现时提交空数组。该模式只投影已有评估，不查询在线漏洞库。
4. 加载单独的 32 字节十六进制隐私密钥 `SCARLET_COMPONENT_KEY_HEX`。签名工作站通过私有文件读取已登记发布者对应的 Ed25519 种子（64 位十六进制），与隐私密钥分离。

```sh
result-projector -kind component_inventory -component-seed-file "$PRIVATE_SEED" \
  < "$INVENTORY_WRAPPER" > component-result.json
```

5. 导入 `component-result.json`，核验签名、目标、目录、预期和实测摘要、覆盖范围。组件名称与版本以 HMAC 引用比较。使用相同隐私密钥进行跨版本对照，轮换时重新建基线。七天后重新核对，旧清单不证明当前状态。平台保留有界历史，缺失摘要、未评估、过期或高风险需另查原件。登记清单不授予部署权限。

## 跨通道外发核对

仅在已批准且允许关联的事件来源范围内使用。`SCARLET_TRANSFER_KEY_HEX` 为该关联范围独享的 32 字节十六进制密钥。授权源端通过本地机密管理共享，平台只接收引用。

```sh
result-projector -kind transfer_domain
```

工作区负责人将 `td1_` 开头的引用与 1 至 32 个明确来源绑定，设定 1 至 90 天有效期。新尝试由受控应用生成 16 字节不可预测随机数。仅向该次操作的获准通道传递同一尝试标识。不要用用户、文件名、文件摘要或固定编号代替随机数。

本地输入 JSON 含 `attempt`（32 位小写十六进制）、`sha256`（实测文件摘要）和 `event`（带 `dataContext` 的规范化安全事件）。单次输入不超过 64 KiB。先在客户侧生成一条投影，检查后再由已登记来源投递。令牌通过 `SCARLET_OPERATIONS_TOKEN` 注入。

```sh
result-projector -kind transfer_observation < "$PRIVATE_STEP" > step-result.json
event-bridge -url "$SCARLET_URL" -format normalized -file step-result.json
```

核对事件回执和 `transferAttached`。来源不匹配、关联授权到期或已撤销时，独立安全事件可能已接收，而跨通道证据没有挂接。按单次事件编号追查，避免重建重复事件。默认查看近 24 小时，最多分析最近 1,000 条，返回 50 组，每组 64 个步骤。出现截断、时间跨度超过 30 分钟、内容冲突、历史授权、未知结果或单通道时按提示核对。进入值班处理需要当前有效且足够完整的多通道风险证据。即使关联成功也不能据此推断外部接收方已获取文件。
