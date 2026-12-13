# 手动导入 Agent 盘点结果

在客户环境准备一把随机生成的 32 字节专用密钥，用本地密钥管理工具把 64 位十六进制密钥注入环境变量 `SCARLET_AGENT_INVENTORY_PRIVACY_KEY`。同一工作区后续盘点使用同一把密钥，以便识别同一资产。更换密钥会产生新的来源和资产引用。

在已有清单产生的位置运行客户侧采集器。以包含已发布应用 `support` 的清单为例，以下命令读取现有清单，只将处理后的结果写入新文件。

```sh
scarlet-ai-agent-inventory -manual -application-id support < approved-local-manifest.json > agent-results.json
```

如果清单由本地工具实时生成，可把它的标准输出直接通过管道接入采集器。原始输入包含 `sourceId`、`observedAt` 和 `assets` 数组，每项使用稳定的本地 `id`。允许额外提供原清单中的 `name`、`owner`、`platform`、`environment` 和 `applicationId`。输入上限为 1 MiB、100 项资产，观察时间为 RFC 3339 时间戳。

工具为来源和资产生成 HMAC 引用，用资产引用充当显示名称。负责人只保留是否已配置，环境和平台转为固定分类，其他值归为 `other`。应用关联可省略，用一个或多个 `-application-id` 指定允许输出的已发布目录 ID。平台会再次检查新快照中每项关联是否属于该工作区的已发布目录。

在「AI 安全 → AI 资产盘点 → Agent 资产与授权」选择 `agent-results.json` 进行手动导入。相同结果可重试，每个工作区可保留十个手动结果来源。早期版本存储的手动快照不会显示或占用新结果的名额。如需继续盘点某个旧来源，使用客户侧原始清单重新投影并导入。

可使用配套镜像中的 `/usr/local/bin/scarlet-ai-agent-inventory`。如需在客户侧编译，在仓库的 `backend` 目录运行 `go build -o scarlet-ai-agent-inventory ./cmd/ai-agent-inventory`。
