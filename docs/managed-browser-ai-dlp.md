# 受管浏览器 AI 数据保护试点

试点使用独立的 Chrome 和 Edge Manifest V3 扩展，为一个获准来源和路径的内部 AI 页面检查提示词粘贴、表单提交及单文件附件。企业管理员按获准页面生成扩展包，按浏览器既有分发流程安装。仓库的未打包示例只配置了 `http://127.0.0.1:4179/managed-chat`。

## 接入受管页面

页面采用同源、同路径的原生 POST 表单，并明确使用 `multipart/form-data` 和 `target="_self"`。页面仅包含名为 `prompt` 的一个 `textarea`、名为 `attachment` 的一个单文件输入及无名称的提交按钮。通过下列属性标记表单及字段。

```html
<form action="/managed-chat" method="post" enctype="multipart/form-data" target="_self" data-scarlet-ai-dlp>
  <label>提示词 <textarea name="prompt" data-scarlet-ai-prompt></textarea></label>
  <label>附件 <input type="file" name="attachment" data-scarlet-ai-attachment></label>
  <button type="submit">发送</button>
</form>
```

采用扩展的应用须使用原生表单提交。小部件、自动上传、独立的 JavaScript 请求、iframe、其他 URL 和站点需要各自接入。服务端继续验证权限、目标和数据策略。浏览器扩展覆盖正常页面交互，接入方负责确保用户流量使用指定的表单和执行路径。

## 构建范围和策略

```sh
cd extension/browser-ai-dlp
python3 pack.py --origin https://ai.example.com --page /managed-chat \
  --mode block --version pilot-v1 --category email --category phone \
  --category national_id --category financial_account --output /tmp/scarlet-ai-dlp.zip
```

扩展包只在配置的来源和路径启用，运行时逐一核对协议、主机、端口和路径。`--mode` 支持 `observe` 或 `block`，`--category` 选择当前受保护类别。安装后以 `data-scarlet-ai-dlp-ready` 标记核对预期策略已作用于指定表单。生产包使用 HTTPS。ZIP 提供给客户 IT 按获准扩展渠道签名和分发，更新策略重新构建同一受管范围的版本。Chrome 和 Edge 的客户实机及企业分发各自验收。

- 提示词支持 64 KiB 的 UTF-8 纯文本，粘贴时检查含前后已有文本的实际合成值，提交前再扫描整个提示词。
- 附件支持单个 256 KiB 的 UTF-8 TXT 或逗号分隔 CSV。CSV 验证字段及行列结构，并支持引号、转义引号及引号内换行。超长字段、结构或编码异常和其他格式标为不可检查。
- 支持电子邮箱、中国大陆手机号码、18 位居民身份证格式及校验位、16–19 位银行卡格式及 Luhn 校验。检测结果反映项目列明的格式，不用于核实账户身份，也无法覆盖任意编码和任意业务机密。
- `observe` 显示类别与不可检查状态，受支持的附件表单经本地检查后提交。`block` 阻止匹配或不可检查的粘贴和表单提交。附件检查期间若表单变化，提示用户按当前内容重新提交。
- 扩展在页面显示类别和状态，文件名仅在本机用于选择支持的解析方式。默认包无事件上报、后台通信和正文保留。加上 `--aidr` 构建时，[AIDR 本机消息桥](aidr-signals.md)仅转发提交尝试和本地阻断的类型码，不包含正文，未获平台确认时页面防护仍然生效。放行之后，上传由受管应用自己的原生表单发给其配置的业务端。

## 隔离验收

`npm test` 验证四种识别格式、两个校验位检查和文件格式边界。`npm run fixture` 启动独立本地表单，只统计是否接收请求，正文由 HTTP 处理器丢弃。

浏览器测试使用 `npm ci` 安装锁定的测试依赖。可以通过 `npm exec -- playwright-core install chromium --no-shell` 准备 Playwright Chromium，或将 `SCARLET_DLP_CHROME_EXECUTABLE` 设为支持通过 DevTools 加载扩展的本机 Chrome 可执行文件。`npm run test:browser` 每次在临时目录构建策略包，在隔离的新浏览器用户资料实际加载 MV3 扩展。测试用合成粘贴事件保护操作系统剪贴板，使用 Chromium 的实际文件输入和表单 POST 验证转发。浏览器执行不会使用客户账号或现有浏览器配置。 [Playwright 扩展测试说明](https://playwright.dev/docs/chrome-extensions) · [Chrome DevTools 扩展调试](https://developer.chrome.com/docs/devtools/agents/extensions)

## 登记本机验收结果

从终端验收页复制当前登记设备的完整引用。不要使用来源令牌、主机名或设备密钥。仅在该设备上运行与平台版本配套的测试套件，选择新的私有输出文件路径。准备 Python 3（Windows 上为 `python`，其他系统为 `python3`）和锁定版本的 Node 依赖。示例工作目录为 `extension/browser-ai-dlp`。

```sh
npm ci --ignore-scripts
npm test
SCARLET_DLP_CHROME_EXECUTABLE="$CHROME" \
SCARLET_DLP_TEST_DEVICE_REF="$REGISTERED_DEVICE_REF" \
SCARLET_DLP_TEST_REPORT="$NEW_PRIVATE_PATH" npm run test:browser
```

Windows PowerShell 可分别设置上述三个同名 `$env:` 进程变量，然后运行 `npm run test:browser`。不提供设备引用和报告路径时只运行测试。报告必须为新文件。测试用临时浏览器配置、回环服务与合成页面，不借用日常登录会话，不自动上传。

通过的记录含设备引用、系统和浏览器构建版本、时间、套件摘要和 8 项枚举。覆盖敏感粘贴、敏感提交、敏感 CSV、不支持的 PDF、普通提交、目标变化、非受管页面和观察模式。测试未完整通过时不得自行补写结果。

在 24 小时内由负责人或经办人从当前设备验收页选择并登记报告。平台核对活动来源、设备引用、系统版本、8 项顺序和发布套件摘要。每设备每浏览器保留最近 10 份并受工作区留存期约束。旧套件或旧系统结果只供历史对照。摘要用于核对代码版本，同一摘要不能证明某台远端设备执行过测试。生产部署另需核对扩展签名、强制安装、版本、运行页面和实际生效的策略。
