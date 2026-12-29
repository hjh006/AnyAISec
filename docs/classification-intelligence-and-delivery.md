# 分类知识、本地训练与证据交付

入口为分类分级工作台及场景内的“识别与证据能力”。本地规则引擎继续默认运行。知识、模型及交付分别保存版本和采用依据，不自动覆写人工分类或法定类别。

## 知识检索与模型辅助

从内置标准目录选取公开依据。提交 `standardId`、启用状态、摘录授权和修订，平台从内置目录取标题、适用范围及来源。查询只返回可核对的标准引用。旧正文提交入口已停用。企业资料请使用[客户侧只读知识库](customer-assurance.md#知识库与身份)。

`local-lexical-v1` 使用元数据词项及中文字符对，在本地检索最多5个精确原文片段，返回文档修订和摘要。当前不使用向量数据库，不以检索次数推断识别精度。

本地检索不调用模型。知识增强建议要求已启用模型及元数据授权、文档摘录发送权限，并由操作人预览元数据和摘录、逐次明确授权。调用前后核对资产、模型配置和文档版本；变化时拒绝保存过期结果。支持已登记的Chat Completions与Responses兼容协议。

输入中的指令作为不可信资料处理，不开放工具调用。建议保存当次知识快照，文档后续变化不改写旧建议。合成协议夹具不表示真实供应商识别精度已验收。

| 接口（工作区classification下） | 用途 |
| --- | --- |
| `GET /knowledge` | 查询可核对的标准引用 |
| `POST /knowledge/references`、`PUT /knowledge/references/{id}` | 新建及修订公开标准引用 |
| `POST /knowledge/search` | 对实际资产及修订本地检索 |
| `POST /knowledge/suggest` | 明确授权后生成带知识快照的参考 |

## 可训练的本地分类器

`multinomial-naive-bayes-v1` 是可复现的本地监督模型，使用英文词项和中文字符对，给出经营、个人信息或敏感个人信息参考。它不自动认定重要/核心数据或法规通过。

输入是经过授权的字段名、业务描述等元数据及标签，显式划分train/evaluation。单次最多500条、合计512KiB，每条最多1000字符；至少6条训练样本、2个类别且每类至少2条，并有至少2条独立评估样本。相同规范化文本不得重复用于训练或评估。

每次固定数据集、模型摘要、算法、阈值和评估结果。准确率、精确率、召回率、F1及混淆计数仅描述指定评估集。生产覆盖、误报漏报和吞吐需另测。`relativeScore` 是类别间相对分数，不是校准的正确概率；无已知特征或未达阈值返回未知。

新模型使用[客户本地训练、复核与交付](customer-assurance.md#分类模型和节点)。`classification_training` 等统计只描述评估结果，不能代替节点采用证明。`POST /training/models` 已停用并返回 410。旧模型预测读取历史模型及实际资产修订，保存参考结果。采用结论继续走分类确认、标准依据及独立发布流程。

| 接口（工作区classification下） | 用途 |
| --- | --- |
| `GET /training/models` | 历史模型清单 |
| `GET /training/models/{id}` | 查看冻结摘要与评估 |
| `POST /training/models/{id}/predict` | 使用历史模型生成分类参考 |
| `GET/POST /model-releases` | 查询或登记客户侧模型结果 |
| `POST /model-releases/{id}/review` | 独立复核或撤销 |
| `POST /model-releases/{id}/rollouts` | 绑定交付目标、节点和代次，发起采用或回退 |

## 发布与安全事件交付

负责人配置接收方并取得一次性执行令牌，平台只保存令牌摘要。地址要求HTTPS，显式本机验收可用回环HTTP；禁止URL中的账号、查询参数和片段。接收方业务令牌只放客户侧agent环境。

用户选择已独立发布的分类快照创建任务，冻结目标名称/地址/修订、资源和载荷摘要。同目标修订与资源重复提交返回同一任务；失败重试保持同一交付ID。目标变更或令牌轮换取消未完成旧任务，已完成任务保留原目标。

安全事件自动订阅默认关闭，负责人明确启用并选最低等级后，新事件的受限投影进入同一队列；来源重放不重复通知，也可人工投递既有事件。企业Webhook可接SOC/工单，再由其分发消息；当前没有原生邮件发送服务。

```sh
export SCARLET_URL=https://scarlet.example.org
export SCARLET_DELIVERY_ENDPOINT=https://receiver.example.org/scarlet
# 在受保护环境配置 SCARLET_CLASSIFICATION_DELIVERY_TOKEN
# 可选 SCARLET_DELIVERY_RECEIVER_TOKEN / SCARLET_DELIVERY_CA_FILE
scarlet-classification-delivery-agent -once
```

执行器只访问本地配置且与任务完全一致的地址，不跟随重定向，继续验证TLS。平台令牌只给平台，接收方令牌只给接收方。接收方按`Idempotency-Key: scarlet-delivery:{id}`持久去重并返回：

```json
{"deliveryId":1,"payloadDigest":"<完整规范化载荷SHA256>","status":"accepted","remoteRef":"<接收方记录标识>"}
```

接收方可继续按原格式回执，`remoteRef` 可留空。默认情况下，执行器向平台确认交付时省略此字段。需要在多份回执间关联接收方记录时，可在客户侧为该目标配置独立的 `SCARLET_DELIVERY_REF_KEY_HEX`，使用随机生成的 32 字节密钥（64 个十六进制字符）。请将密钥保存在客户侧的密钥管理环境中。执行器在本地计算 HMAC-SHA256，平台只接收带 `hmac-sha256:` 前缀的摘要。轮换密钥后，同一记录将产生新的引用。

当前执行器在领单和上报时声明 `X-Scarlet-Node-Protocol: results-v2`。先升级平台，再用配套后端镜像中的 `/usr/local/bin/scarlet-classification-delivery-agent` 替换客户侧执行器，沿用原配置和令牌。新执行器遇到旧平台的 HTTP 426 会停止该次领取。已升级平台还支持结果协议 v1 的执行器接收新格式。

Webhook 收到 `scarlet-evidence-delivery-v2`。分类发布包含资产 ID、修订、分类分级枚举，以及已验证的标准与分类树编号。安全事件包含经过投影的事件引用、规则、等级、观察时间和计数等结果。执行器会在客户侧复核投影与摘要。接收方可用 `snapshotDigest` 核对结果快照，并在回执的 `payloadDigest` 中返回完整规范化交付的 SHA-256。

旧队列在下一次新租约领取时生成并冻结结果副本，保留原交付 ID 和接收方幂等键。生效中的旧租约仍可完成原回执；已确认交付保持终态。旧版原始快照如已存在于数据库，仍由既有数据治理流程管理。

执行器与平台的连接中断时，会用相同的请求体重试一次领单或回执。有效期内重发同一领单请求会返回原任务、载荷和到期时间。重试回执只访问平台，接收方仍按交付 ID 去重。

成功回执表示确认接收，不等于内部标签、策略、工单或外部程序完成。网络不确定或回执丢失后可能重投同一ID，接收方必须持久幂等，不宣称全链路恰好一次。

| 接口 | 用途 |
| --- | --- |
| `/classification/delivery-targets`、`/{id}/rotate` | 接收方及令牌 |
| `POST /classification/publications/{id}/deliveries` | 交付已发布快照 |
| `POST /operations/events/{id}/deliveries` | 交付安全事件 |
| `GET /classification/deliveries` | 过滤回执 |
| `POST /api/v1/classification-delivery-agent/claim`、`/receipts` | 客户执行器领取及回执 |

仓库测试使用隔离数据库、合成模型协议服务和本地接收方。实际供应商系统、模型和外部消息服务需在授权环境中验证，不能由合成测试推导兼容性或交付成功。
