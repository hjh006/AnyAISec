# Kubernetes Agent 盘点

每个获准的集群与命名空间使用独立来源。客户侧为每个集群单独保管 32 字节随机盘点密钥，通过任务的秘密管理机制注入为十六进制环境变量 `SCARLET_AGENT_INVENTORY_PRIVACY_KEY`。先在客户环境计算登记用的命名空间引用。

```sh
scarlet-ai-agent-inventory -namespace ai-pilot -namespace-ref
```

在「AI 安全 → AI 资产盘点 → Agent 资产与授权」创建来源，来源名称填写运维代号，命名空间填写上一步输出的 `ns-…`。工作区负责人将一次性显示的来源令牌配置到对应任务中。旧版本升级时先停止旧采集任务，用新来源代号登记引用和签发凭据，再启动新采集器。原入口返回 HTTP 410。旧来源只显示历史状态和数量，已有旧快照和审计链按原有数据处置流程管理。更换盘点密钥后需要重新登记。

采集账号只需在该命名空间对 `apps` API 组的 `deployments` 拥有 `list` 权限。仅采集带有 `scarletplume.io/ai-agent: "true"` 标签的 Deployment。平台收到观察时间、检查总数，以及下列逐项结果。

| 数据 | 客户侧上报值 |
| --- | --- |
| Deployment UID 与名称 | 由 UID 派生的带密钥引用，同一集群密钥和命名空间中可跨次关联 |
| `scarletplume.io/environment` | 必填，归为 production、staging、development、test 或 other |
| `scarletplume.io/owner` | 是否配置责任方 |
| `scarletplume.io/application-id` | 默认省略。只有与本地 `-application-id` 明确列出的目录 ID 匹配才发送，接收端验证该工作区的已发布目录。可重复指定 |

客户侧在内存中处理部署清单。盘点密钥、命名空间、部署名称、UID、人员姓名、自由注解和工作负载配置均留在现场。接收端在写入完成后回传对应结果摘要，采集器核对摘要才报告成功。

在 `backend` 目录构建采集器，分发至受管任务主机。

```sh
go build -o scarlet-ai-agent-inventory ./cmd/ai-agent-inventory
```

通过任务运行环境注入 `SCARLET_AGENT_INVENTORY_TOKEN`。下例使用 Bash，确保 `kubectl` 失败时任务报错。按现场约定把上下文、命名空间、采集器路径和平台 HTTPS 地址替换成获准值。

```bash
#!/usr/bin/env bash
set -euo pipefail

kubectl --context customer-agent-pilot --request-timeout=30s \
  get --raw /apis/apps/v1/namespaces/ai-pilot/deployments |
  /opt/scarlet/scarlet-ai-agent-inventory -namespace ai-pilot -origin https://security.example.com
```

先在获准环境执行一次，再按现场调度器配置每日执行与失败告警。界面中核对来源时间、范围内 Deployment 数和标记条目数。撤销时在控制台撤销该来源，从调度器移除任务和令牌。无上报、过期或撤销保留不同的来源状态。

采集器拒绝分页未结束、超过 16 MiB、超过 1000 个 Deployment、超过 100 个标记 Agent、跨命名空间及错误类型的输入。失败时保留此前的快照与观察时点。仓库使用隔离 PostgreSQL 和 Kubernetes 格式样本验收采集、命名空间绑定、重放、权限隔离与撤销。现场需要额外核对实际 kubeconfig 权限、标签覆盖和调度状态。

## 默认自动盘点

客户侧准备能返回完整、单个命名空间 `apps/v1 DeploymentList` 的只读 HTTPS 地址。通过 `SCARLET_AGENT_INVENTORY_API_URL` 和独立只读令牌 `SCARLET_AGENT_INVENTORY_API_TOKEN` 提供该地址和凭据。平台源站和来源令牌 `SCARLET_AGENT_INVENTORY_TOKEN` 必须与客户接口隔离。仍需注入 `SCARLET_AGENT_INVENTORY_PRIVACY_KEY`，使用相同密钥计算命名空间引用。

```sh
scarlet-ai-agent-inventory -namespace ai-pilot -origin https://scarlet.example -check-config
scarlet-ai-agent-inventory -namespace ai-pilot -origin https://scarlet.example -check-ready
scarlet-ai-agent-inventory -namespace ai-pilot -origin https://scarlet.example
```

`-check-config` 仅核对配置。`-check-ready` 用来源令牌和客户侧生成的命名空间引用核对负责人及授权，无需请求集群。应先升级平台。持续模式下每轮读取前都先检查，未获确认时跳过本轮。启动并获准后立即拉取，之后默认每 15 分钟一次。可选 `-interval 30m` 或 `-once`。如需关联应用，逐个传入已批准的 `-application-id`。固定地址不接受账号、查询参数或片段，不跟随重定向。接口需返回未压缩 JSON。分页未完成、过大的清单、混入其他命名空间或无效结果均不会替代完整快照。未配置接口时仍可从标准输入读取。生产环境如需按页汇总，应在客户环境先合并并校验限定命名空间的完整列表。
