# 接入兼容清单

接入清单位于 `backend/internal/httpapi/testdata/contracts`。`lifecycle.json` 维护旧入口，`clients.json` 维护节点及身份接入，`sessions.txt` 登记工作区会话路由。更新后执行 `python3 backend/tools/client_contracts.py --write-guide`。CI 会对照实际注册的路由、服务范围和 HTTP 响应。

当前登记 447 条标准入口，其中 380 条使用工作区会话。另有 24 条旧入口或可选能力。控制台操作还受具体角色、资源范围和审批要求限制。清单只用于接入预检，不授予访问权。

旧路径列的状态码以具备相应权限的标准部署为准。认证或授权不足时可能先返回 401 或 403。角色和协议适用于迁移后的入口。控制台会话需要可信 Origin，节点只携带对应的凭据。机器接口的版本协商和信封格式见[结果协议](result-only-backend.md)。

回归清单维护在 `backend/internal/httpapi/testdata/contracts/required.txt`。运行 `python3 backend/tools/http_contracts.py` 前请配置专用测试库 `PLUME_STORE_TEST_DSN`。逐条检查成功、无效凭据、工作区隔离和适用的角色或输入边界。可选 `--report` 只记录路由模板、所属服务、源文件位置和状态次数。

离线自检可执行 `python3 backend/tools/client_contracts.py --check 'POST /api/v1/runtime/otlp/results'`。可重复传入 `--check`，只填写方法和精确路由模板。遇到旧入口、未知模板或错误协议时返回非零。自检不发送网络请求。`--service ingest` 限定独立接入进程，`api` 与 `all` 也能接收节点请求。`--protocol` 使用下表中的单个版本标签。`v1` 表示现行路径或结果信封，只有要求协议协商的接口才设置对应请求头。

`--list` 列出全部标准入口，可按服务和协议过滤。例如核对分类模型采用节点可执行下列命令。

```sh
python3 backend/tools/client_contracts.py --service ingest --protocol results-v2 --check 'POST /api/v1/classification-delivery-agent/models/receipts'
```

## 旧路径与迁移

| 旧路径 | 标准响应 | 迁移入口 | 授权主体 | 组件 | 最低协议 | 说明 |
|---|---|---|---|---|---|---|
| `POST /api/v1/ai-security/agent-inventory/kubernetes` | 410 已停用 | `POST /api/v1/ai-security/agent-inventory/kubernetes/results` | Kubernetes 来源 | 命名空间引用采集器 | v1 结果路径 | 原始观测留在客户侧 |
| `POST /api/v1/application-agent/observations` | 410 已停用 | `POST /api/v1/application-agent/results` | 应用节点 | 应用配置采集器 | v1 结果路径 | 原始观测留在客户侧 |
| `POST /api/v1/endpoint/ai-discovery` | 410 已停用 | `POST /api/v1/endpoint/ai-discovery/results` | 终端节点 | 终端盘点代理 | v1 结果路径 | 原始观测留在客户侧 |
| `POST /api/v1/internal/ai-gateway/cache/get` | 410 已停用 | 无 | 无 | 网关 | 停用 | 完整回答禁止上传，存量失效入口仍可用 |
| `POST /api/v1/internal/ai-gateway/cache/put` | 410 已停用 | 无 | 无 | 网关 | 停用 | 完整回答禁止上传，存量失效入口仍可用 |
| `POST /api/v1/internal/ai-gateway/events` | 410 已停用 | `POST /api/v1/internal/ai-gateway/results` | 网关节点 | 网关 | results-v1 | 仅提交结构化结果 |
| `POST /api/v1/internal/ai-gateway/settle` | 410 已停用 | `POST /api/v1/internal/ai-gateway/results` | 网关节点 | 网关 | results-v1 | 仅提交结构化结果 |
| `POST /api/v1/runtime/crypto-transforms` | 410 已停用 | `POST /api/v1/runtime/crypto-transforms/results` | 转换证据来源 | 链路引用 SDK | v1 结果路径 | 原始观测留在客户侧 |
| `POST /api/v1/runtime/gateway` | 410 已停用 | `POST /api/v1/runtime/gateway/results` | 运行来源 | 日志采集器 | v1 结果路径 | 原始观测留在客户侧 |
| `POST /api/v1/runtime/otlp/v1/traces` | 410 已停用 | `POST /api/v1/runtime/otlp/results` | 运行来源 | OTLP 本地接收器 | v1 结果路径 | 原始观测留在客户侧 |
| `POST /api/v1/workspaces/{slug}/api-security/scans` | 410 已停用 | `POST /api/v1/internal/ai-gateway/results` | 网关节点 | 本地投影器 | results-v1 | 统计种类 openapi_scan，历史记录只读 |
| `POST /api/v1/workspaces/{slug}/automation/managed/jobs` | 503 未挂载 | `POST /api/v1/workspaces/{slug}/discovery/sources` | owner | 发现节点 | v1 结果路径 | 标准服务关闭托管执行，先完成来源迁移 |
| `POST /api/v1/workspaces/{slug}/automation/managed/jobs/{job}/run` | 503 未挂载 | `POST /api/v1/workspaces/{slug}/discovery/sources/{id}/run` | owner | 发现节点 | v1 结果路径 | 标准服务关闭托管执行，先完成来源迁移 |
| `POST /api/v1/workspaces/{slug}/automation/managed/test` | 503 未挂载 | `POST /api/v1/discovery-agent/results/preflight` | 发现节点 | 发现节点 | v1 结果路径 | 标准服务关闭托管执行，先完成来源迁移 |
| `POST /api/v1/workspaces/{slug}/browser-annotations` | 410 已停用 | `POST /api/v1/workspaces/{slug}/browser-annotations/results` | owner / operator | 浏览器投影器 | v1 结果路径 | 页面代号与字段槽号 |
| `POST /api/v1/workspaces/{slug}/browser-annotations/match` | 410 已停用 | `POST /api/v1/workspaces/{slug}/browser-annotations/results/match` | owner / operator | 浏览器投影器 | v1 结果路径 | 页面代号与字段槽号 |
| `POST /api/v1/workspaces/{slug}/checks/{check}/evidence` | 410 已停用 | `POST /api/v1/workspaces/{slug}/checks/{check}/evidence/results` | owner / operator | 证据采集器 | v1 结果路径 | 仅限结果 |
| `POST /api/v1/workspaces/{slug}/classification/knowledge` | 410 已停用 | `POST /api/v1/workspaces/{slug}/classification/knowledge/references` | owner / operator | 控制面 | v1 引用路径 | 提交引用和版本 |
| `POST /api/v1/workspaces/{slug}/classification/training/models` | 410 已停用 | `POST /api/v1/internal/ai-gateway/results` | 网关节点 | 本地投影器 | results-v1 | 统计种类 classification_training，历史记录只读 |
| `POST /api/v1/workspaces/{slug}/discovery/rules` | 410 已停用 | `POST /api/v1/workspaces/{slug}/discovery/rules/references` | owner / operator | 控制面 | v1 引用路径 | 提交引用和版本 |
| `POST /api/v1/workspaces/{slug}/discovery/rules/test` | 410 已停用 | `POST /api/v1/internal/ai-gateway/results` | 网关节点 | 本地投影器 | results-v1 | 统计种类 rule_calibration，历史记录只读 |
| `PUT /api/v1/workspaces/{slug}/ai-gateway/finops/{reservationId}/invoice` | 410 已停用 | 无 | owner | 控制面 | 停用 | 只读历史财务记录，新账单在供应商侧核对 |
| `PUT /api/v1/workspaces/{slug}/automation/managed/jobs/{job}` | 503 未挂载 | `PUT /api/v1/workspaces/{slug}/discovery/sources/{id}` | owner | 发现节点 | v1 结果路径 | 标准服务关闭托管执行，先完成来源迁移 |
| `PUT /api/v1/workspaces/{slug}/classification/knowledge/{id}` | 410 已停用 | `PUT /api/v1/workspaces/{slug}/classification/knowledge/references/{id}` | owner / operator | 控制面 | v1 引用路径 | 提交引用和版本 |

## 节点及身份接入

| 路由模板 | 授权主体 | 组件 | 可用服务 | 支持协议 |
|---|---|---|---|---|
| `DELETE /api/v1/session` | 会话用户 | 控制台 | api、all | v1 |
| `DELETE /scim/v2/{slug}/Groups/{identity}` | SCIM 预配令牌 | 企业目录同步 | api、all | SCIM 2.0 |
| `DELETE /scim/v2/{slug}/Users/{identity}` | SCIM 预配令牌 | 企业目录同步 | api、all | SCIM 2.0 |
| `GET /api/v1/ai-alerts` | 告警读取方 | 值班接收端 | api、ingest、all | v1 |
| `GET /api/v1/endpoint/policy` | 终端节点 | 通道策略与回执 | api、ingest、all | v1 |
| `GET /api/v1/identity/{slug}/oidc/callback` | OIDC 登录流程 | 企业单点登录 | api、all | OIDC |
| `GET /api/v1/identity/{slug}/oidc/start` | OIDC 登录流程 | 企业单点登录 | api、all | OIDC |
| `GET /api/v1/internal/ai-gateway/audit/export` | 网关审计节点 | 网关审计导出 | api、ingest、all | v1 |
| `GET /api/v1/internal/capacity` | 容量读取令牌 | 运维监测 | api、ingest、all | v1 |
| `GET /api/v1/runtime/controls` | 运行控制节点 | 运行处置代理 | api、ingest、all | v1 |
| `GET /api/v1/session` | 会话用户 | 控制台 | api、all | v1 |
| `GET /api/v1/workspaces/{slug}/ai-gateway/tasks/{task}/credential-renewal` | 网关应用凭据 | 任务凭据预检 | api、all | v1 |
| `GET /scim/v2/{slug}/Groups` | SCIM 预配令牌 | 企业目录同步 | api、all | SCIM 2.0 |
| `GET /scim/v2/{slug}/Groups/{identity}` | SCIM 预配令牌 | 企业目录同步 | api、all | SCIM 2.0 |
| `GET /scim/v2/{slug}/ServiceProviderConfig` | SCIM 预配令牌 | 企业目录同步 | api、all | SCIM 2.0 |
| `GET /scim/v2/{slug}/Users` | SCIM 预配令牌 | 企业目录同步 | api、all | SCIM 2.0 |
| `GET /scim/v2/{slug}/Users/{identity}` | SCIM 预配令牌 | 企业目录同步 | api、all | SCIM 2.0 |
| `PATCH /scim/v2/{slug}/Groups/{identity}` | SCIM 预配令牌 | 企业目录同步 | api、all | SCIM 2.0 |
| `PATCH /scim/v2/{slug}/Users/{identity}` | SCIM 预配令牌 | 企业目录同步 | api、all | SCIM 2.0 |
| `POST /api/v1/ai-alerts/ack` | 告警读取方 | 值班接收端 | api、ingest、all | v1 |
| `POST /api/v1/ai-observations` | 旁路观测节点 | AI 观测器 | api、ingest、all | v1 |
| `POST /api/v1/ai-security/agent-inventory/kubernetes/results` | Kubernetes 来源 | 命名空间引用采集器 | api、ingest、all | v1 |
| `POST /api/v1/ai-security/runtime-events` | 独立运行来源 | AI 运行时回执 | api、ingest、all | v1 |
| `POST /api/v1/aidr/signals` | 绑定信号通道的 AIDR 来源令牌 | AIDR 端侧采集与安全事件适配器 | api、ingest、all | v1 |
| `POST /api/v1/api-validation/claim` | 安全事件来源 | API 验证节点 | api、ingest、all | v1 |
| `POST /api/v1/api-validation/result` | 安全事件来源 | API 验证节点 | api、ingest、all | v1 |
| `POST /api/v1/application-agent/results` | 应用节点 | 应用配置采集器 | api、ingest、all | v1 |
| `POST /api/v1/automation/artifacts/results` | 安全事件来源 | 制品检查节点 | api、ingest、all | v1 |
| `POST /api/v1/automation/feeds/heartbeat` | 对应通道的来源令牌 | 数据接收节点 | api、ingest、all | v1 |
| `POST /api/v1/automation/feeds/preflight` | 对应通道的来源令牌 | 数据接收节点 | api、ingest、all | v1 |
| `POST /api/v1/automation/runs` | 自动化任务令牌 | 自动化采集节点 | api、ingest、all | v1 |
| `POST /api/v1/automation/runs/preflight` | 自动化任务令牌 | 自动化采集节点 | api、ingest、all | v1 |
| `POST /api/v1/classification-delivery-agent/claim` | 分类交付节点 | 分类交付代理 | api、ingest、all | results-v1、results-v2 |
| `POST /api/v1/classification-delivery-agent/models/desired` | 分类交付节点 | 分类模型交付代理 | api、ingest、all | results-v2 |
| `POST /api/v1/classification-delivery-agent/models/receipts` | 分类交付节点 | 分类模型交付代理 | api、ingest、all | results-v2 |
| `POST /api/v1/classification-delivery-agent/receipts` | 分类交付节点 | 分类交付代理 | api、ingest、all | results-v1、results-v2 |
| `POST /api/v1/discovery-agent/results` | 发现节点 | 发现节点 | api、ingest、all | v1 |
| `POST /api/v1/discovery-agent/results/claim` | 发现节点 | 发现节点 | api、ingest、all | v1 |
| `POST /api/v1/discovery-agent/results/preflight` | 发现节点 | 发现节点 | api、ingest、all | v1 |
| `POST /api/v1/endpoint/ai-discovery/results` | 终端节点 | 终端盘点代理 | api、ingest、all | v1 |
| `POST /api/v1/endpoint/heartbeat` | 终端节点 | 通道策略与回执 | api、ingest、all | v1 |
| `POST /api/v1/endpoint/receipts` | 终端节点 | 通道策略与回执 | api、ingest、all | v1 |
| `POST /api/v1/endpoint/session-events` | 终端节点 | 通道策略与回执 | api、ingest、all | v1 |
| `POST /api/v1/internal/ai-gateway/authorize` | 网关节点 | 网关 | api、ingest、all | results-v1 |
| `POST /api/v1/internal/ai-gateway/heartbeat` | 网关节点 | 网关 | api、ingest、all | results-v1 |
| `POST /api/v1/internal/ai-gateway/resolve` | 网关节点 | 网关 | api、ingest、all | results-v1 |
| `POST /api/v1/internal/ai-gateway/results` | 网关节点 | 网关 | api、ingest、all | results-v1 |
| `POST /api/v1/internal/ai-gateway/task/check` | 网关节点 | 网关 | api、ingest、all | results-v1 |
| `POST /api/v1/internal/ai-gateway/task/steps/admit` | 网关节点 | 网关 | api、ingest、all | results-v1 |
| `POST /api/v1/internal/ai-gateway/task/steps/complete` | 网关节点 | 网关 | api、ingest、all | results-v1 |
| `POST /api/v1/operations/control/claim` | 数据库控制节点 | 数据库处置代理 | api、ingest、all | v1 |
| `POST /api/v1/operations/control/receipts` | 数据库控制节点 | 数据库处置代理 | api、ingest、all | v1 |
| `POST /api/v1/operations/host-protection/node-snapshots` | 安全事件来源 | 主机保护节点 | api、ingest、all | v1 |
| `POST /api/v1/operations/security-events` | 安全事件来源 | 安全事件投递 | api、ingest、all | v1 |
| `POST /api/v1/operations/shirudo/node-snapshots` | 安全事件来源 | 主机保护节点 | api、ingest、all | v1 |
| `POST /api/v1/runtime/controls/receipts` | 运行控制节点 | 运行处置代理 | api、ingest、all | v1 |
| `POST /api/v1/runtime/crypto-transforms/results` | 转换证据来源 | 链路引用 SDK | api、ingest、all | v1 |
| `POST /api/v1/runtime/gateway/results` | 运行来源 | 日志采集器 | api、ingest、all | v1 |
| `POST /api/v1/runtime/otlp/results` | 运行来源 | OTLP 本地接收器 | api、ingest、all | v1 |
| `POST /api/v1/session` | 登录用户 | 控制台 | api、all | v1 |
| `POST /api/v1/workspaces/{slug}/ai-gateway/tasks/{task}/credential-renewal` | 网关应用凭据 | 任务凭据续期 | api、ingest、all | v1 |
| `POST /api/v1/workspaces/{slug}/ai-gateway/tasks/{task}/credential-renewal/complete-step` | 网关应用凭据 | 任务凭据续期 | api、ingest、all | v1 |
| `POST /api/v1/workspaces/{slug}/ai-gateway/workload-token` | 工作负载身份断言 | 工作负载凭据 | api、ingest、all | v1 |
| `POST /scim/v2/{slug}/Groups` | SCIM 预配令牌 | 企业目录同步 | api、all | SCIM 2.0 |
| `POST /scim/v2/{slug}/Users` | SCIM 预配令牌 | 企业目录同步 | api、all | SCIM 2.0 |
| `PUT /scim/v2/{slug}/Groups/{identity}` | SCIM 预配令牌 | 企业目录同步 | api、all | SCIM 2.0 |
| `PUT /scim/v2/{slug}/Users/{identity}` | SCIM 预配令牌 | 企业目录同步 | api、all | SCIM 2.0 |
