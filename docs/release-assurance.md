# 升级校验与恢复演练

适用范围为当前 Go 服务、控制台及 PostgreSQL 18。命令从本发布包对应的仓库根目录执行。使用与部署机器同架构的交付二进制，校验机需要 Python 3.11 以上和本机 Docker。先准备可信、已落地的 PostgreSQL 镜像。示例从 Compose 取版本，工具不会自行拉取镜像。

## 变更前

1. 按[组织与部署](saas-tenants.md)分别保存数据库完整自定义格式备份、配置、证书、角色定义和密钥。备份文件限运维账号读取。记录冻结时点、工作区数、迁移表最后一个文件名、关键对象计数和审计摘要。先从独立受信渠道取得备份 SHA-256 和批准的软件摘要。备份时间以备份系统记录为准，文件修改时间只做附加检查。
2. 只在具备相应数据处理权限的隔离校验机上恢复可信备份。恢复会执行归档内容。使用专用加密临时存储、限制 Docker 管理权限、选用本机 Docker 上下文并核对磁盘余量。校验器新建不发布端口、禁用网络、无主机目录挂载的容器，结束时清理容器和匿名卷。请勿把客户备份发送到公共 CI。
3. 由机密管理和发布系统设置下列变量。`BACKUP` 为可信归档路径，`BACKUP_SHA256` 为单独保存的摘要，`WORKSPACES` 和 `BEFORE_SQL` 取自备份时点。例如从 126 版升级时，后者是 `126_node_registrations.sql`。

```sh
set -eu
pg_image="$(awk '/^  db:$/ {getline; print $2; exit}' compose.yaml)"
docker image inspect "$pg_image" >/dev/null
python3 backend/tools/release_gate.py --restore-only \
  --postgres-image "$pg_image" --backup "$BACKUP" --backup-sha256 "$BACKUP_SHA256" \
  --expected-workspaces "$WORKSPACES" --expected-latest "$BEFORE_SQL" \
  --max-backup-age-hours 24 --restore-limit-seconds 600
```

通过条件包含一次真实的 `pg_restore`、每个工作区至少一个有效的负责人关联、迁移文件名集合与本发布历史前缀一致。允许编号间隙。恢复使用 `--no-owner --no-privileges`，数据库角色和授权需单独验证。历史迁移表只存文件名，无法据此证明当时运行过的 SQL 字节与今天完全相同。另在受控副本上实测锁等待、业务计数、目标恢复点和恢复耗时。任何差异先排查，停止切流。

## 发布和验收

[AIDR](aidr.md)、[Osiris](tracewing.md) 和 [Spear of Judgment](spear.md) 的迁移从 `146_aidr_signals.sql` 至 `154_spear_endpoint.sql`。按顺序迁移并重新应用本版运行角色授权。停用旧版值守工作进程，先更新 API、采集、后台和控制台，再更新受管网关。旧申请不会授权自动执行，已生效的隔离保留原期限及紧急解除能力。确认新工作区的 Osiris 自动调查初始关闭，Spear 无需申请或审批。使用独立测试工作区核对双节点签名、跨凭据重试去重、正常业务否决、五级响应、紧急解除、到期和恢复。现有绑定保留单凭据模式。仅对核准的专用身份设置 `dedicated`。启用证书绑定前验证[双向 TLS](ai-gateway-enterprise.md)，启用[终端联动](spear-edr.md)前验证独占映射、原生租约、失联到期和回执。原有网关响应配置保持原值。独立构建控制台时按 AIDR 文档生成下载包。

从同一源码构建前后端。`web` 下的 `npm ci` 与 `npm run build` 会生成 `dist/release.json`。`-mode release-info -web` 复算控制台入口、资源及内嵌迁移的 SHA-256。客户端安装包、下载区和说明文件另按制品清单校验。`SCARLET_SERVER_SHA256` 和 `SCARLET_WEB_SHA256` 支持绑定已批准的摘要。校验器会在执行程序前复算已配置的服务摘要，传递运行凭据前再核对一次。请用部署账号专有的只读制品目录，核对来源与签名。仅比较同批产物的一致性无法独立验证发布者。

停写并保留旧实例和备份。先在恢复副本试跑，变更窗口再操作目标库。下列命令中 `API`、`WORKER`、`INGEST` 为实际二进制路径，`WEB` 为控制台目录。使用迁移账号的 `SCARLET_DB_DSN` 和指向同一数据库的 `psql` 连接。角色名可换为本次部署的独立受限登录。已有工作区无需重新初始化。

```sh
"$API" -mode release-info -web "$WEB"
"$API" -mode migrate
psql -X -v runtime_role=scarlet_api -v service_role=api -f docs/saas-runtime-grants.sql
psql -X -v runtime_role=scarlet_worker -v service_role=worker -f docs/saas-runtime-grants.sql
psql -X -v runtime_role=scarlet_ingest -v service_role=ingest -f docs/saas-runtime-grants.sql
```

改用运行账号。通过进程环境分别注入 `SCARLET_GATE_API_DSN`、`SCARLET_GATE_WORKER_DSN` 和 `SCARLET_GATE_INGEST_DSN`。生产配置要求可信证书和 `sslmode=verify-full`。核对三个连接指向同一目标库。机密不出现在命令行或报告。

```sh
python3 backend/tools/release_gate.py --api "$API" --worker "$WORKER" \
  --ingest "$INGEST" --web "$WEB" --postgres-image "$pg_image" \
  --backup "$BACKUP" --backup-sha256 "$BACKUP_SHA256" \
  --expected-workspaces "$WORKSPACES" --expected-latest "$BEFORE_SQL"
```

- 校验器按角色做只读检查，比较可执行文件、控制台、迁移版本及摘要，再次在新容器验证升级前的归档。没有独立接入进程时可省略 `--ingest`。合并部署使用 `service_role=all` 及相同路径和账号，另做 `SCARLET_SERVICE_ROLE=all` 下的 `-mode check-runtime-role`。
- 变更窗口内的 `check-release-database` 还要求迁移记录与目标版本完全匹配。日常就绪检查仍允许滚动升级所需的后续迁移。每个服务在同一只读快照核对授权、主库状态和工作区。校验器使用一次性随机数对比数据库名、对象编号和主库启动时间，拒绝只读连接、备用库、错接的副本以及检查中途重启或切换的主库。切换后重新执行检查。
- 完整检查要求工作区编号、短名、成员、登录名及角色与恢复副本逐项一致。即使工作区总数相同，负责人变化也会阻止通过。核对期间冻结有关变更，发现合法变化时重新取得可信的最新备份。输出中 `samePrimary` 和 `membershipPreserved` 只记录比较结果。临时指纹不进入报告。业务数据仍需单独核对。
- 127 至 145 版新增资源按[角色矩阵](../backend/internal/store/runtime_resources.sql)检查。旧业务表沿用共同授权。检查会拒绝危险的管理权限并报告新增表、列、序列缺少的权限。它无法排除每一项继承授权。请同时复核角色成员关系和对象所有权。
- 启动各角色，检查就绪状态、旧工作区登录、手动验证、计划读写、后台执行、行为分析、实时和冻结图谱以及两种下载的文件摘要。核对历史租户隔离和回执。验收通过后逐步恢复流量，观察积压、超时、配额与错误率。
- 校验失败时保持停写，保存故障时点和增量记录。先区分是否只需重新授权或重新部署同版产物。涉及数据回退时，向独立空库恢复已验证的备份，恢复原授权及配套程序、密钥和证书，核对新增写入和已发生的外部动作后再切回。严禁盲目删除迁移记录、覆盖原库或自动重发未确认的业务动作。

## 复跑容量和故障场景

只使用合成数据。演练新建临时 PostgreSQL 并仅在回环地址开放随机端口，不读取客户备份。先完成控制台构建，在 `extension/browser-ai-dlp` 下运行 `npm ci --ignore-scripts`，用 `CHROME` 指定本机测试浏览器可执行文件。用 `PROJECTOR` 指定同版 `result-projector` 的绝对路径，用 `API`、`WEB` 指定服务和控制台绝对路径。`--scoped-server` 使用临时库的迁移登录准备样例，再由受限 API 和接入登录分别验证实际路由。同次运行构建结果投影、分类交付、事件投递和知识库服务，使用合成数据检查跨进程结果。`--projector` 核对本地读取、错误文件拒绝和清除时没有样本上传或额外接口请求。仅允许加载随包交付且不带查询参数和请求体的同源图标。移除 `--browser` 和 `--projector` 会跳过真实浏览器验收。压测结果包含每类操作及各租户的 P50、P95、P99、最大值和重试次数。连接池等待和通道峰值按接入进程统计。

浏览器验收使用全新的桌面和手机尺寸浏览器会话。两个租户分别上报合成事件，检查各自的自动登记资产、转办、优先级筛选、认领和本地证据摘要。经办人不能复核自己的事项，另开复核人会话核对摘要并确认关闭。恢复后再查原始来源编号、经办人、复核人、四步操作顺序、各自租户可见范围及文件摘要。演练还会检查图谱与报告文件的 SHA-256。省略浏览器时不执行上述交互，报告不会包含 `console`，`reviewedEvents` 为 0。

```sh
(
  cd backend
  python3 -m unittest discover -s tools -p 'test_release*.py'
  python3 tools/http_contracts.py --scoped-server "$API" --postgres-image "$pg_image"
  python3 tools/release_drill.py --server "$API" --web "$WEB" --projector "$PROJECTOR" \
    --postgres-image "$pg_image" --browser "$CHROME" \
    --requests 200 --steady 4 --burst 24 --backlog 64 \
    --critical-conns 4 --gateway-slots 24 --receipt-slots 24 --ingest-slots 24 \
    --steady-p99-ms 500 --burst-p99-ms 1000 --drain-ms 20000 --restore-ms 15000 \
    --min-steady-rps 100 --min-burst-rps 100 --max-retries 0
)
```

以下为一次本机回环、PostgreSQL 18.6、两租户、每阶段 835 次请求的合成结果，单位为毫秒。每阶段含接入、授权、回执和报告各 200 次及 35 次重复请求。下表展示每种操作两个租户合计的 P99，验收时仍需逐租户核对。并发通道参数和门槛仅用于本次对照。

| 场景 | 接入 P99 | 授权 P99 | 回执 P99 | 报告 P99 | 客户端重试 |
| --- | ---: | ---: | ---: | ---: | ---: |
| 4 并发 | 22.83 | 20.64 | 21.65 | 4.86 | 0 |
| 24 并发 | 90.69 | 136.22 | 150.18 | 26.50 | 0 |

- 两阶段平均每秒确认 496.20 和 501.87 次响应。重复请求的 P99 分别为 16.62 和 107.15 毫秒。共享主机负载会影响实测值。
- 在本轮网关优化之前，默认通道配置在另一次同规模突增下出现 14 次重试，回执 P99 约 2.07 秒。增大通道后仍有数据库连接等待。请按连接预算和真实业务分布复测，避免把本机参数直接推广到生产。
- 强制中止接入进程后，118 毫秒内完成恢复检查。配额耗尽的租户返回 429，另一租户返回 200。重复提交只计费一次。
- 后台在提交前中断，没有部分写入。注入一次事务错误后，另一租户约 2.13 秒完成，故障任务约 30.27 秒后自动重试。恢复后 64 个工作区的积压用时 3.35 秒清空，无重复完成。
- 约 1.20 MB 的小样本备份恢复、服务启动和证据核对合计 2.36 秒。11 张表的摘要一致，核对 402 条预留记录、403 个事件、两份独立复核记录和 4 份报告，未丢失回执。

### 大样本复核

将上例规模改为 `--requests 2000 --backlog 200`，其余参数与门槛不变。每阶段 8,336 次请求，含 336 次有意重放。首次测试中，一个租户的突增回执 P99 达到 1,035.07 毫秒，超出 1,000 毫秒门槛，该轮判为失败。

后续改动把分钟额度检查和扣减放在同一条 SQL 中，按原锁顺序批量提交同一事务内的写入，并核对关键语句的影响行数。独立测试在追加审计时注入失败，核对预留、扣费、回执与调用记录一起回滚，故障解除后并发投递 12 份相同回执仅结算一次。

以下三轮使用同一优化后的构建，每轮重新建库。确认速率单位为次每秒，P99 单位为毫秒。最高 P99 取突增阶段各操作总体及分租户 P99 的最大值。恢复列包含恢复数据库、启动服务和核对证据，不含生成备份的时间。

| 轮次 | 常态确认速率 | 突增确认速率 | 突增回执 P99 | 最高 P99 | 积压清空秒数 | 恢复秒数 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| 1 | 413.94 | 375.76 | 304.42 | 336.26 | 6.62 | 1.64 |
| 2 | 464.24 | 446.76 | 250.76 | 253.91 | 6.65 | 1.84 |
| 3 | 443.46 | 526.57 | 133.38 | 143.15 | 6.52 | 1.42 |

三轮合计确认 50,016 次请求，客户端重试为 0。每轮核对 4,002 条预留、4,003 个事件和 4 份报告，恢复前后 11 张表的摘要逐一相符，未发现丢失回执或重复完成。数据库连接等待仍存在。单机采样只能说明这些场景通过给定门槛，不能据此推算生产吞吐量或承诺服务等级。

### 调整验收门槛

上线前与业务方约定并显式设置 `--steady-p99-ms`、`--burst-p99-ms`、`--drain-ms`、`--recovery-ms`、`--retry-ms`、`--restore-ms`。P99 按每种操作的总体和两个租户分别判定，重复请求也单独核算。任一目标未达标，演练返回非零状态，报告的 `missedP99` 列出对应操作、租户与实测值。

可用 `--min-steady-rps`、`--min-burst-rps` 分别设置两阶段每秒最少确认响应数，`--max-retries` 限制每一阶段客户端总重试次数，设为 0 要求全程无需重试。这三项默认只记录。吞吐量包含有意重放且成功确认的请求，每次逻辑请求只算一次，耗时包含 429 后的等待与重试。两个租户按 4 比 1 分配原始负载。分组样本数较少时 P99 接近最大值，正式验收需扩大样本并复跑。

示例只覆盖单机进程故障、临时库和受控数据量。跨区故障切换、大库恢复、持续峰值和客户侧网络需另行测量。
