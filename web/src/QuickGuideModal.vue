<script setup lang="ts">
import { investigationModule } from './investigation-module.ts'
import { computed, nextTick, ref, watch } from 'vue'
import Icon from './Icon.vue'
import { highlightSearchTerms } from './navigation'
import { containDialogTab } from './dialog-keyboard'

const props = defineProps<{
  page: string
  recordId?: string
  capabilityTab?: string
  pageLabel: string
  href: (path: string) => string
}>()

const dialog = ref<HTMLDialogElement>()
const guideBody = ref<HTMLDivElement>()
const glossaryInput = ref<HTMLInputElement>()
const activeTab = ref<'context' | 'start' | 'glossary' | 'shortcuts'>('context')
const glossaryQuery = ref('')

interface GuideInfo {
  headline: string
  summary: string
  steps: string[]
  tip: string
  links: { label: string; path: string }[]
}

const pageGuides: Record<string, GuideInfo> = {
  'ai-defense': {
    headline: '从预警找到需要处置的调用',
    summary: '防护中心汇总 AI 安全、AI 数据安全和采集缺口。首次接入时，先验证一条已授权的测试记录。',
    steps: [
      '在「采集接入」创建来源，下载采集器。可接收 OTLP 和事件文件，或在客户侧只读抽检知识库。',
      '收到通知后，输入预警编号或选择 P1。打开「调查」核对来源、调用链、同类数据和阻断结果。关联线索需要在客户侧复核。',
      '负责人可手动隔离已核验的网关凭据，或在「自动处置」先模拟再发布。通过「响应记录」核对结果或提前解除隔离。',
    ],
    tip: '仅监测会保留原有网关策略。第三方来源报告的拒绝与赤翎网关阻断分别计数，外部日志无法直接隔离凭据。',
    links: [
      { label: '采集接入', path: 'ai-defense?tab=collection' },
      { label: '预演自动处置', path: 'ai-defense?tab=policy' },
      { label: '配置告警通知', path: 'ai-defense?tab=alerts' },
    ],
  },
  overview: {
    headline: '一眼掌握全局安全态势与待办重点',
    summary: '工作区概览汇总最近 7/30 天的 AI 运行决策、拒绝拦截、安全事件与应用接入覆盖率。',
    steps: [
      '点击右上角「近 7 天 / 近 30 天」切换统计周期，或在趋势图右上角切换「柱状 / 曲线」视图。',
      '点击任意顶部指标卡或「AI 应用运行覆盖」环形图，可直接下钻到对应的明细台账。',
      '在「自动化中心」查看需要处理的事项，按来源核对异常或过期的证据。',
    ],
    tip: '按下 ⌘K（Windows 按 Ctrl+K）随时全局搜索功能，按下 ⌘B 可收起侧栏进入宽屏看图模式。',
    links: [
      { label: '接入 AI 应用与网关', path: 'ai-gateway?tab=applications' },
      { label: '管理知识资料授权', path: 'ai-security?section=documents' },
      { label: '查看拦截与运行回执', path: 'ai-security?tab=evidence&evidenceScope=workspace' },
    ],
  },
  'ai-security': {
    headline: '管理 AI 知识授权、策略发布与运行回执',
    summary: '集中配置知识资料 ACL、调用主体与租约、安全目录发布，并核对来自客户侧的 AI 运行回执。',
    steps: [
      '先通过顶部标签切换「配置 / 发布接入 / 运行回执」等子视图，所有更改默认先保存为草稿。',
      '确认资料与主体授权关系无误后，在发布视图生成新版本目录，客户侧网关/探针即可按新版本执行。',
      '在「运行回执」按应用或工作区筛选，核验输入输出的判定结果、工具动作和拦截代码。',
    ],
    tip: '点击缩略引用可展开完整编号。核对时请同时检查应用和目录版本。',
    links: [
      { label: 'AI 资产目录', path: 'ai-security/inventory' },
      { label: 'AI 网关控制平面', path: 'ai-gateway' },
      { label: '关联安全检查', path: 'checks' },
    ],
  },
  'continuous-verification': {
    headline: '分别核对已保存配置和已发布应用',
    summary: '平台用合成探针复查策略，并核对已发布版本的近期运行回执。验证不会发出真实业务请求，也不会发布配置。',
    steps: [
      '负责人或经办人可点击「立即验证」。负责人也可选择验证频率并保存计划，交由后台执行。',
      '选择验证记录并查看协同研判，可下载中文报告。按建议核对探针和运行回执，再到对应功能处理问题。',
      '查看整改复测结果。每轮验证都会复核未结项，缺失的运行证据需用新回执核实。',
    ],
    tip: '最多显示保留期内最近 30 次验证。基线通过仅说明所测配置符合预期，仍需在获准的业务环境中验收实际效果。',
    links: [
      { label: '回归评测与发布', path: 'ai-security?tab=evaluations' },
      { label: '运行回执', path: 'ai-security?tab=evidence&evidenceScope=workspace' },
      { label: 'Agent 行为分析', path: 'ai-security/agent-behavior' },
    ],
  },
  aidr: {
    headline: '检测智能体和端侧风险，核对响应效果',
    summary: 'AIDR 汇总工作区内的网关步骤与多源事件。',
    steps: [
      '在「接入来源」查看端侧和安全系统的观测情况。按来源筛选「事件」并用主体引用核对时间线。',
      '选择风险线索，核对关联事件、发生顺序与影响范围，需要进一步调查时可转到 ' + investigationModule.name + '。',
      '在「响应」核对网关隔离与恢复记录。自动隔离策略须由负责人预演后发布。',
    ],
    tip: '外部系统报告的拒绝不计入网关隔离阈值。',
    links: [
      { label: 'Agent 行为分析', path: 'ai-security/agent-behavior' },
      { label: '持续安全验证', path: 'ai-security/continuous-verification' },
      { label: '隔离与恢复记录', path: 'ai-defense?tab=history' },
    ],
  },
  spear: {
    headline: '核对自动处置与恢复',
    summary: 'Spear of Judgment 自动关联受管工作负载的签名拒绝。每次处置或升级，后台都须同时验证十项条件。',
    steps: [
      '查看记录中的绑定用途、目标凭据与持有证明。专用绑定可以跨凭据关联，正常轮换不会单独触发处置。',
      '对照十项判断和五级处置，核对预警、去重阻断次数与关联凭据数量。观察中的建议等级不表示已经执行。',
      '核对主处置和恢复期的截止时间。是否实际拦截请求请查看网关拦截回执，是否隔离设备以终端回执为准。',
    ],
    tip: '共享、关键业务和授权演练不参与自动处置。系统自动恢复，负责人或复核人可紧急提前解除。',
    links: [
      { label: '工作负载身份', path: 'ai-gateway?tab=applications' },
      { label: 'AIDR 风险线索', path: 'aidr' },
      { label: '隔离与恢复记录', path: 'ai-defense?tab=history' },
    ],
  },
  [investigationModule.path]: {
    headline: '核验防护、调查线索并复测',
    summary: investigationModule.name + ' 保存发起调查时的证据，协助分析影响、复核假设和制定整改计划。',
    steps: [
      '在「防护核验」检查当前工作区的防护配置，也可以从「可调查线索」选择一组关联事件。',
      '打开详情，确认依据后发起调查。核实调查结果和待核实项，完成整改后再运行复测。',
      '在「调查记录」查看草稿策略回归和线索复核结果，选择结案结论、导出脱敏报告或重新打开案件。',
    ],
    tip: '草稿策略回归通过不能证明线上策略已生效。请到实际来源复核整改效果后再结案。',
    links: [
      { label: '自动调查', path: investigationModule.path + '?tab=automation' },
      { label: '持续安全验证', path: 'ai-security/continuous-verification' },
    ],
  },
  'agent-behavior': {
    headline: '沿父子任务核对风险线索',
    summary: '平台用网关步骤和匹配回执查找同一任务树中的异常行为。只有已核对的步骤会进入分析。',
    steps: [
      '选择近 24 小时或近 7 天，对照已扫描步骤和已核对回执的步骤数，注意读取上限提示。',
      '选择行为规则，展开线索，核对根任务、各步骤的执行结果与回执编号。',
      '点击任务编号查看授权范围和完整步骤。工具输出被拦截时，还应向目标系统核实操作是否生效。',
    ],
    tip: '系统不会因线索自动停止任务。缺少匹配回执的步骤无法判断，请先核查网关上报情况。',
    links: [
      { label: 'Agent 任务与委托', path: 'ai-gateway?tab=tasks' },
      { label: 'AI 风险图谱', path: 'ai-security/risk-graph' },
      { label: '调用审计', path: 'ai-gateway?tab=audit' },
      { label: '持续安全验证', path: 'ai-security/continuous-verification' },
    ],
  },
  'risk-graph': {
    headline: '从一个节点追踪关联应用',
    summary: '图谱展示当前目录声明、任务绑定和近期回执。节点采用工作区引用，连线表示相应依据中的关系。',
    steps: [
      '选择近 24 小时或 7 天，按节点类型、引用或风险规则定位起点。',
      '点击相邻节点切换视角。查看直接关联明细，核对关系依据和回执结果。',
      '查看两步内有关联的其他应用，再到任务详情或行为分析核对执行记录。',
    ],
    tip: '目录声明无法证明实际访问。关联只用于确定调查范围，确认受影响的应用还需要执行证据。',
    links: [
      { label: 'Agent 行为分析', path: 'ai-security/agent-behavior' },
      { label: '持续安全验证', path: 'ai-security/continuous-verification' },
    ],
  },
  'ai-gateway': {
    headline: '从模型渠道到应用调用',
    summary: '网关按应用核对模型权限、调用上限与拦截策略。上游密钥由客户侧网关读取。',
    steps: [
      '在「渠道管理」选择可用的模型渠道，核对模型路由和网关端的密钥引用。',
      '在「应用授权」限定可用模型与用量，再为已保存的应用签发 API 密钥。',
      '完成「接入验证」后，按请求编号查看调用审计，核对模型、决策和节点状态。',
    ],
    tip: '渠道已登记时，仍需由客户侧节点采用配置。可在「节点健康」查看最近回执。',
    links: [
      { label: '渠道管理', path: 'ai-gateway?tab=providers' },
      { label: '应用授权', path: 'ai-gateway?tab=applications' },
      { label: '接入验证', path: 'ai-gateway?tab=connect' },
    ],
  },
  'gateway-results': {
    headline: '核对客户侧上报的处理结果',
    summary: '查看客户节点上报的结果代码、时间及关联编号。提示词、请求正文和文件内容应留在客户侧。',
    steps: [
      '按结果类型、策略判定或事件编号筛选当前页。',
      '展开记录核对判定和计数。跨页查找时，切换到下一页继续筛选。',
      '工作区负责人可在「结果留存」查看和调整保留天数，提交前请核对影响范围。',
    ],
    tip: '结果按观测时间计算留存期限。审计链和历史快照单独管理。',
    links: [
      { label: '监听策略', path: 'automation-center?tab=listeners' },
      { label: '接入目录', path: 'automation-center?tab=integrations' },
      { label: '操作审计', path: 'audit/actions' },
    ],
  },
  'gateway-usage': {
    headline: '核对模型用量和令牌预留',
    summary: '预留记录显示一次请求占用的令牌额度。这里的上限用于控制调用量。',
    steps: [
      '先按应用核对模型用量及已配置的调用上限。',
      '在「令牌预留」查看请求编号、模型和处理状态，翻页时核对记录范围。',
      '遇到长时间未确认的请求，可结合调用审计和节点状态核对上游回执。',
    ],
    tip: '保留中的预留量和已经确认的实际用量需要分开看。',
    links: [
      { label: '调用审计', path: 'ai-gateway?tab=audit' },
      { label: '节点健康', path: 'ai-gateway?tab=nodes' },
      { label: '应用授权', path: 'ai-gateway?tab=applications' },
    ],
  },
  'automation-center': {
    headline: '先看待办，再核对缺失的证据',
    summary: '运行总览按通道汇总采集、监听和执行状态。右侧队列区分需要人工决定的事项和可自动恢复的任务。',
    steps: [
      '从「运行总览」选择待处理通道，点击对应记录查看需要补充的证据。',
      '进入「AI 巡检」核对缺少的技术控制，按提示前往应用、网关或回执配置。',
      '通过「接入目录」确认来源支持情况，再到「采集计划」预览调整后的运行时间。',
    ],
    tip: '静默监听表示节点在线，近期没有业务结果。请结合业务频率和最近观测时间判断是否需要处理。',
    links: [
      { label: 'AI 巡检', path: 'automation-center?tab=monitor' },
      { label: 'AI 接入', path: 'automation-center?tab=setup' },
      { label: '采集计划', path: 'automation-center?tab=schedules' },
    ],
  },
  'automation-setup': {
    headline: '分步核对客户侧 AI 接入',
    summary: '选择实际应用和发布版本，分别核对技术控制、网关配置和运行回执。',
    steps: [
      '选择需核对的应用。若目录没有对应的应用，先完成运行时应用配置。',
      '查看预览中的已有设置、计划变更和阻塞项。修改选项后重新预览。',
      '确认配置后，在客户侧环境应用相应设置，再回到运行回执核对结果。',
    ],
    tip: '预览不会代替实际部署。只有收到有效的客户侧回执后才能验证运行覆盖。',
    links: [
      { label: '应用配置', path: 'ai-security?section=applications' },
      { label: '网关准备', path: 'automation-center?tab=setup&section=gateway' },
      { label: '运行回执', path: 'ai-security?tab=evidence' },
    ],
  },
  inventory: {
    headline: '对照草稿与已发布版本，盘点全部 AI 资产',
    summary: '统一盘点应用、模型、工具与 MCP 以及端侧发现资产，清晰对比草稿配置与线上生效配置。',
    steps: [
      '使用顶部胶囊标签快速切换「应用 / 模型 / 工具与 MCP」，左侧支持实时关键词检索。',
      '点击左侧任意资产，右侧将并排呈现「草稿」与「已发布配置」，状态圆点直接区分启用/停用/草稿。',
      '点击关联模型或工具芯片，可直接在目录内无刷新跳转核对上下游依赖。',
    ],
    tip: '绿色圆点代表已发布启用，琥珀色代表已停用，灰色代表仅保存草稿尚未发布。',
    links: [
      { label: '端侧 AI 发现', path: 'ai-security/inventory?tab=endpoints' },
      { label: 'AI 运行时配置', path: 'ai-security' },
      { label: 'Linux 主机防护', path: 'ai-security/host-protection' },
    ],
  },
  'host-protection': {
    headline: '核对 Linux 主机节点健康、TPM 证明与临时防护',
    summary: '实时查看客户侧 Linux 节点上报的健康快照、10 分钟新鲜度校验以及针对内核/SBOM 漏洞的临时防护覆盖。',
    steps: [
      '先看顶部 4 张态势卡，重点关注「待更新 / 异常」数量是否为 0。',
      '点击表格中的节点名称，下方会自动展开该节点的 TPM 证明时间、加载集合 SHA-256 摘要及漏洞防护明细。',
      '如需接入新主机，展开「接入工具与校验清单」直接下载对应 AMD64 / ARM64 安装包与校验文件。',
    ],
    tip: '证明快照超过 10 分钟未刷新会标记为「证据待更新」，请优先检查节点探针连通性。',
    links: [
      { label: '查看此来源安全事件', path: 'operations?tab=events' },
      { label: '管理集成来源', path: 'operations?tab=sources' },
    ],
  },
  classification: {
    headline: '从自动识别到人工确认',
    summary: '结合字段名、注释、原始内容和样本分布自动分类定级。法定类别由人工认定。',
    steps: [
      '在“识别策略”中打开“识别演示”，对比不同线索的作用。“抽样识别”可查看授权范围，负责人可立即发起采集。',
      '在台账中筛选“待确认”或“需复核”，点“依据”查看命中的策略、观察范围和来源版本。',
      '选择资产后点“复核所选”，可按各自的建议确认。若所选资产适用完全相同的结果，使用“统一分类”。',
      '负责人可在“AI 增强”接入模型。复核时先预览匿名特征，授权后才请求模型，建议由你逐项选择。',
      '确认完成后可提交发布，需由另一位未参与分类确认的授权成员独立复核。',
    ],
    tip: '未命中不代表没有风险。请核对采集范围和字段用途，尤其是受限采样或仅有元数据的来源。',
    links: [
      { label: '内置识别策略', path: 'classification?tab=policies' },
      { label: '接入 AI 模型', path: 'classification?tab=engine' },
      { label: '多源自动发现', path: 'discovery' },
      { label: '分类分级标准库', path: 'classification/standards' },
      { label: '数据流转图谱', path: 'data-flows' },
    ],
  },
  checks: {
    headline: '以证据为核心完成安全检查、整改与独立复核',
    summary: '每一项安全检查都严格区分「基线要求」「原始观察」「整改记录」「新来源复测」与「独立复核」。',
    steps: [
      '点击顶部的 4 张状态卡（待取证 / 待复核 / 待整改 / 已验证）可一键切换筛选条件，再点一次恢复全部。',
      '点击台账中任意记录的「查看摘要」，顶部会立即呈现「采用要求 VS 实际来源观察」对比与取证流水线。',
      '点击「进入取证与独立复核」登记观察/整改证据，复测后交由独立复核人完成最终验证。',
    ],
    tip: '为满足审计合规要求，登记人与独立复核人需分离，未观察的来源不会被默认视作符合。',
    links: [
      { label: '按场景发起检查', path: 'scenarios' },
      { label: '处理活动台账', path: 'activities' },
      { label: '数据资产', path: 'assets' },
    ],
  },
  'data-flows': {
    headline: '可视化追踪真实数据流向、历史变化与单请求调查',
    summary: '把目录声明、API 契约与运行时实测观测汇总在一张图谱里，支持快照留存、版本差异对比与 Trace 级调查。',
    steps: [
      '点击图谱中任意节点或关系胶囊，右侧吸顶面板会列出全部来源证据、观测窗口与数据类别。',
      '图中带动态流光的实线代表「实际观测到的真实流转」，虚线代表「目录或契约声明关系」。',
      '点击「留存快照」可冻结当前图谱，随时在「快照比较」页并排核对新增/消失的节点与边。',
    ],
    tip: '在「请求调查」标签中输入脱敏主体或 Trace 编号，可直接回溯同一调用链的数据库目标与字段命中。',
    links: [
      { label: 'API 运行时观测', path: 'api-security/runtime' },
      { label: '数据资产分类', path: 'classification' },
      { label: '审计中心', path: 'audit' },
    ],
  },
  audit: {
    headline: '按来源回溯请求审计与平台操作日志，一键导出留证',
    summary: '分别记录运行时来源请求元数据与平台关键操作日志，导出严格沿用最近一次成功查询的条件与上限。',
    steps: [
      '通过顶部「请求审计 / 平台操作」切换查询视角，按时间范围、来源、HTTP 方法、状态码或路由精准过滤。',
      '点击时间线卡片可在右侧实时检视请求详情与审计编号，点击底部「完整记录台账」展开全表核对。',
      '确认范围无误后，点击右上角「导出 JSON」即可下载与当前视图完全一致的留证文件。',
    ],
    tip: '修改筛选项后记得点击「查询」使条件生效；未点击前列表与导出仍保持上一次查询范围，防止误导。',
    links: [
      { label: 'API 运行时观测', path: 'api-security/runtime' },
      { label: '安全运营', path: 'operations' },
    ],
  },
  'api-security': {
    headline: '核对 API 契约历史与客户侧扫描结果',
    summary: '历史记录保留此前扫描的接口统计。新契约在客户侧检查，平台接收处理后的结果。',
    steps: [
      '在「历史契约记录」选择一条扫描记录，核对接口数、扫描时间和发现项。',
      '需要检查新契约时，使用客户侧扫描工具处理文件，在「统一结果」核对上报记录。',
      '在「运行时观测」核对实际路由，并用「网关契约」查看登记范围。',
    ],
    tip: '请将契约文件和请求样本保留在客户侧。网关契约只接受处理后的路由引用。',
    links: [
      { label: '统一结果', path: 'ai-gateway?tab=results' },
      { label: '运行时观测', path: 'api-security/runtime' },
      { label: '运行时检测策略', path: 'runtime-policies' },
    ],
  },
  operations: {
    headline: '集中研判安全事件，审批并追踪临时处置动作',
    summary: '汇聚集成来源上报的安全事件，对高风险行为发起受控处置（限流、封禁、撤销等），全程保留审批与执行回执。',
    steps: [
      '在「安全事件」标签按严重级别或来源筛选异常，点击单条事件即可在右侧核对来源统计窗口与证据引用。',
      '需要干预时发起处置动作，进入审批流并绑定到期时间，避免永久误杀正常业务。',
      '在「集成来源」中核对采集连接健康度，确保无静默断流。',
    ],
    tip: '所有处置动作都支持到期自动恢复与回执核验，操作可追溯、风险可控。',
    links: [
      { label: '安全检查', path: 'checks' },
      { label: 'Linux 主机防护', path: 'ai-security/host-protection' },
      { label: '审计中心', path: 'audit' },
    ],
  },
  assets: {
    headline: '按系统盘点数据资产，快速核对来源与分类状态',
    summary: '汇总自动采集、目录导入和人工登记的数据资产，支持按数据库/API/其他来源一键分组筛选。',
    steps: [
      '在已加载的资产中搜索名称、系统或责任团队，也可以按来源筛选。',
      '点击资产名称核对所属系统、来源引用和分类。关闭详情后可回到原来的位置。',
      'PostgreSQL 资产可直接点击「字段与权限」下钻查看列级敏感命中和 PUBLIC 权限状态。',
    ],
    tip: '登记资产时会自动生成代号。批量登记请导入由客户侧工具生成的清单。',
    links: [
      { label: '业务资产目录', path: 'asset-catalog' },
      { label: '多源自动发现', path: 'discovery' },
      { label: '分类分级工作台', path: 'classification' },
    ],
  },
  'asset-catalog': {
    headline: '从层级结构查看业务资产与来源快照差异',
    summary: '统一组织表、文件、接口等多类型业务资产，保留父子隶属关系与多来源对齐证据。',
    steps: [
      '按文件、数据库、表或字段筛选，在「目录路径」查看上下级关系。',
      '点击条目名称核对来源，选择「变更历史」查看修订记录。点击「返回所选项」即可继续浏览。',
      '如需批量补充业务属性，可在导入或编辑模式下统一维护并保留变更轨迹。',
    ],
    tip: '业务责任层级只展示已加载且有明确父级引用的对象。需要扩大范围时请调整筛选。',
    links: [
      { label: '数据资产台账', path: 'assets' },
      { label: '分类分级工作台', path: 'classification' },
      { label: '数据流转图谱', path: 'data-flows' },
    ],
  },
  discovery: {
    headline: '接入数据库与文件来源，定期自动发现敏感数据',
    summary: '统一管理多源自动发现配置、采集运行记录、识别规则库与凭据轮换，源端仅回传结构与摘要。',
    steps: [
      '先在「发现来源」中登记数据库或受控文件来源，获取一次性接入令牌并部署客户侧采集器。',
      '在「运行记录」查看每次采集的覆盖率、跳过项与告警，未覆盖部分会显式标明。',
      '在「识别规则」登记规则引用和版本。规则定义保留在客户侧，核对版本后再发布。',
    ],
    tip: '采集凭据仅展示一次，建议复制到安全密钥管理工具，定期在平台轮换令牌。',
    links: [
      { label: '数据资产台账', path: 'assets' },
      { label: '分类分级工作台', path: 'classification' },
      { label: '自动采集任务', path: 'automation' },
    ],
  },
  activities: {
    headline: '登记数据处理活动，锁定用途、接收方与留存边界',
    summary: '记录内部处理、对外共享、跨境传输与 AI 调用等处理活动，每次修改独立保存修订版本。',
    steps: [
      '点击右上角「新建处理活动」，关联具体资产并明确处理目的、接收方与处理地域。',
      '在活动详情页对比「处理声明链路」与历史修订差异，确认范围变化后及时触发复测。',
      '直接从活动详情一键发起关联安全检查、AI 使用评估或生成 AI 活动报告。',
    ],
    tip: '修改活动核心范围不会篡改既有历史报告，系统会自动保留每个时点的独立快照。',
    links: [
      { label: '新建处理活动', path: 'activities/new' },
      { label: '安全检查台账', path: 'checks' },
      { label: 'AI 使用评估', path: 'assessments' },
    ],
  },
  assessments: {
    headline: '基于真实来源事实开展 AI 使用专项评估与复核',
    summary: '结合自动采集的来源事实与人工核验答复，按版本化模板完成 AI 场景风险评估与独立审批。',
    steps: [
      '点击「新建评估」选择目标处理活动和已发布模板，系统会自动拉取关联来源事实。',
      '按左侧「评估目录」逐题作答，右侧吸顶面板同步展示本题的原始来源依据与验收标准。',
      '答复完成后提交独立复核；若后续活动或来源发生变化，系统会自动提示「待重新评估」。',
    ],
    tip: '在列表顶部可切换「模板管理」，按企业合规要求定制或发布新版本评估问卷。',
    links: [
      { label: '处理活动台账', path: 'activities' },
      { label: '安全检查台账', path: 'checks' },
      { label: '检查模板目录', path: 'templates' },
    ],
  },
  scenarios: {
    headline: '按业务合规场景串联资产、检查与证据包交付',
    summary: '把 AI 应用、个人信息、对外共享与数据出境等高频合规场景整理为向导式闭环工作台。',
    steps: [
      '在顶部选择当前目标业务场景，并锁定本次要办理的具体资产或处理活动。',
      '按场景检查项逐项核验当前满足度与缺口，缺少证据的项目可直接一键跳转补录。',
      '全部关键检查通过独立复核后，可随时汇总查看对应活动报告与留证材料。',
    ],
    tip: '在场景内点击任意工具入口都会自动携带当前资产/活动上下文，无需重复选择。',
    links: [
      { label: '安全检查台账', path: 'checks' },
      { label: '处理活动台账', path: 'activities' },
      { label: '数据资产台账', path: 'assets' },
    ],
  },
  'runtime-policies': {
    headline: '版本化维护运行时风险检测规则与阈值策略',
    summary: '定义线上 API 与数据访问的异常识别策略（如越权访问、批量拉取、敏感明文暴露），支持历史版本回溯。',
    steps: [
      '勾选或调整需要启用的检测类别与阈值参数，保存后会生成新的不可变策略版本。',
      '在右侧核对历史版本记录与当前生效版本，避免误改线上告警灵敏度。',
      '前往「API 运行时观测」验证新策略命中效果，并对高风险发现一键转入安全检查。',
    ],
    tip: '每次策略更新都会保留独立版本号，历史风险发现始终关联当时采用的策略版本。',
    links: [
      { label: 'API 运行时观测', path: 'api-security/runtime' },
      { label: 'API 契约扫描', path: 'api-security' },
      { label: '审计中心', path: 'audit' },
    ],
  },
  templates: {
    headline: '统一管理可复用的检查模板与验收标准版本',
    summary: '为对外共享、数据出境与 AI 使用维护标准化检查条目，创建检查时自动固化所用模板版本。',
    steps: [
      '按活动类型筛选内置模板或工作区自定义模板，点击左侧目录即可查看逐项取证要求。',
      '右侧面板清晰展示当前版本号、条目数与留存契约，便于统一内审口径。',
      '负责人可基于既有版本发布新修订，既有检查将继续沿用创建时锁定的原版本。',
    ],
    tip: '在「新建安全检查」中选择模板项即可自动带入适用条件与验收标准，省去手工抄写。',
    links: [
      { label: '新建安全检查', path: 'checks/new' },
      { label: '安全检查台账', path: 'checks' },
      { label: 'AI 使用评估', path: 'assessments' },
    ],
  },
  'ai-data-security': {
    headline: '按 01→04 闭环打通 AI 数据资产与知识库安全',
    summary: '把数据发现、分类分级、知识资料 ACL 授权与运行回执核验串成清晰的日常操作路径。',
    steps: [
      '点击顶部阶段快捷卡片可秒速定位到「资产盘点 / 分类分级 / 授权管控 / 核验留证」任一环节。',
      '先在右侧「当前办理范围」锁定目标 AI 活动，随后点击任意蓝青胶囊入口即可带范围直达。',
      '每步相关扩展工具收纳在「相关操作」折叠区，按需展开，保持界面清爽专注。',
    ],
    tip: '想直接找某个子功能？直接按 ⌘K（或 Ctrl+K）输入关键词两秒直达。',
    links: [
      { label: '知识资料与 ACL', path: 'ai-security?section=documents' },
      { label: '分类分级工作台', path: 'classification' },
      { label: 'AI 安全控制工作流', path: 'ai-security/workflows' },
    ],
  },
  'governance-ops': {
    headline: '集中跟进 AI 安全事件报告、整改闭环与到期提醒',
    summary: '登记安全事件、个人权利请求与合规留档，关联实测证据与处置回执，严格执行独立复核。',
    steps: [
      '选择关联处理活动，核对报告依据、判断时间和证据清单。',
      '提交报告时选择判定依据和报告渠道，核对每个渠道的回执编号与证据引用。',
      '需要归档留存时在独立审批通过后冻结快照，随时可用于内审和监管交付。',
    ],
    tip: '右侧吸顶「截止提醒」会优先标出临期任务，方便安全团队每日例会快速过一遍。',
    links: [
      { label: '安全检查台账', path: 'checks' },
      { label: '安全运营', path: 'operations' },
      { label: 'AI 运行回执', path: 'ai-security?tab=evidence&evidenceScope=workspace' },
    ],
  },
  'automation': {
    headline: '核对来源、采集计划和最近一次运行',
    summary: '按已授权的范围登记来源，客户侧采集器负责执行任务。',
    steps: [
      '从接入目录选择支持的来源。初次接入时，在客户侧配置实际连接与凭据。',
      '进入「采集计划」核对自动安排的执行时间。需要调整时，先预览要修改的来源及影响。',
      '在运行记录中查看最近一次完成时间、覆盖范围和跳过项。',
    ],
    tip: '任务已创建时，客户侧仍需完成连接。请根据最近一次成功回执核对采集范围。',
    links: [
      { label: '接入目录', path: 'automation-center?tab=integrations' },
      { label: '采集计划', path: 'automation-center?tab=schedules' },
      { label: '多源自动发现', path: 'discovery' },
    ],
  },
  capabilities: {
    headline: '按需启用文件发现、指纹溯源与运营报告',
    summary: '集中提供受控文件扫描、匿名指纹溯源、页面字段标注、终端通道策略与周期运营报告能力。',
    steps: [
      '通过页签选择文件发现、指纹溯源、外发调查或运营报告。',
      '查询指纹时，只使用客户侧生成的令牌。密钥和待查询的原值留在本地。',
      '选择文件来源后，本次只查该来源。需要核对运行时指纹或转换关系时，请选择全部范围。',
    ],
    tip: '未采集过指纹的记录无法核对。即使命中，也需结合时间、来源和关联证据判断是否发生过传输。',
    links: [
      { label: '多源自动发现', path: 'discovery' },
      { label: '数据流转图谱', path: 'data-flows' },
      { label: '安全运营', path: 'operations' },
    ],
  },
  'classification-tools': {
    headline: '从字段映射到分类建议',
    summary: '辅助工具提供字段映射、参考标准和模型建议。正式分类由经办人在分类台账确认。',
    steps: [
      '在「字段映射」核对客户侧生成的页面代号和字段编号，再选择已登记的契约字段。',
      '通过「标准引用」核对适用标准和采用依据。',
      '进入「模型与评估」查看建议，在分类台账核对资产、规则与等级后再确认。',
    ],
    tip: '分类建议和正式确认分别记录。请在客户侧保管样本、文件和页面内容。',
    links: [
      { label: '标准引用', path: 'classification/tools?tab=knowledge' },
      { label: '模型与评估', path: 'classification/tools?tab=models' },
      { label: '分类台账', path: 'classification' },
    ],
  },
  'security-platform': {
    headline: '核对资产风险、关联变更与证据快照',
    summary: '结合来源、业务关联和复核结果，判断变更影响了哪些资产。',
    steps: [
      '从「资产风险」核对来源和已观察范围，查看需要处置的记录。',
      '在「网络与业务关联」按引用核对关系，在「变更影响与复核」确认受影响的对象和修订版本。',
      '需要保留某个时间点的核对结果时，进入「冻结与导出」查看证据快照。',
    ],
    tip: '导出的快照反映冻结时的状态。需要了解当前变化时请刷新来源，并核对最新修订。',
    links: [
      { label: '网络与业务关联', path: 'security-platform?tab=network' },
      { label: '变更影响与复核', path: 'security-platform?tab=changes' },
      { label: '冻结与导出', path: 'security-platform?tab=snapshots' },
    ],
  },
  'classification-standards': {
    headline: '维护行业与企业级数据分类分级标准库',
    summary: '浏览内置监管/行业标准条目并对照企业自定义分级规则，确保全工作区分类口径统一。',
    steps: [
      '在左侧按行业或标准体系切换查看对应的数据类别、敏感级别与识别说明。',
      '选中具体条目可在右侧核对适用依据、关联字段特征与在用规则映射。',
      '调整完标准映射后，返回「分类分级工作台」即可按新标准复核待确认资产。',
    ],
    tip: '标准库变更后，已人工确认的历史资产会保留原判定版本，方便审计追溯差异。',
    links: [
      { label: '分类分级工作台', path: 'classification' },
      { label: '多源自动发现', path: 'discovery' },
    ],
  },
  'api-runtime': {
    headline: '按来源核对实际路由和网关契约',
    summary: '按观测来源分别查看路由统计、登记范围和检测发现。',
    steps: [
      '在「观测来源」选择实际来源，核对监听和最近的业务观测。',
      '在「网关契约」选择来源。负责人可核对当前修订，预览客户侧生成的路由引用清单。',
      '回到「路由观测」查看路由是否已有登记，再核对对应的检测发现。',
    ],
    tip: '来源与密钥引用变化时，应重新确认采集端的版本和路由范围。',
    links: [
      { label: '监听策略', path: 'automation-center?tab=listeners' },
      { label: '统一结果', path: 'ai-gateway?tab=results' },
      { label: '运行时检测策略', path: 'runtime-policies' },
    ],
  },
}

const currentGuide = computed<GuideInfo>(() => {
  if (props.page === 'automation-center' && props.recordId === 'assessment') return pageGuides.assessments!
  if (props.page === 'automation-center' && props.capabilityTab === 'setup') return pageGuides['automation-setup']!
  if (props.page === 'ai-gateway' && props.capabilityTab === 'results') return pageGuides['gateway-results']!
  if (props.page === 'ai-gateway' && props.capabilityTab === 'usage') return pageGuides['gateway-usage']!
  if (props.page === 'ai-security' && props.recordId === 'inventory') return pageGuides.inventory!
  if (props.page === 'ai-security' && props.recordId === 'continuous-verification') return pageGuides['continuous-verification']!
  if (props.page === 'ai-security' && props.recordId === 'agent-behavior') return pageGuides['agent-behavior']!
  if (props.page === 'ai-security' && props.recordId === 'risk-graph') return pageGuides['risk-graph']!
  if (props.page === 'ai-security' && props.recordId === 'host-protection') return pageGuides['host-protection']!
  if (props.page === 'ai-security' && props.recordId === 'workflows') return pageGuides['ai-data-security']!
  if (props.page === 'classification' && props.recordId === 'tools') return pageGuides['classification-tools']!
  if (props.page === 'classification' && props.recordId === 'standards') return pageGuides['classification-standards']!
  if (props.page === 'api-security' && props.recordId === 'runtime') return pageGuides['api-runtime']!
  if (props.page === 'tools') return pageGuides['ai-data-security']!
  return pageGuides[props.page] ?? {
    headline: `高效使用「${props.pageLabel}」工作台`,
    summary: '本页严格遵循「配置草稿 / 实测证据 / 独立复核」分离原则，所有数据均来自服务端授权范围。',
    steps: [
      '先查看顶部筛选或状态标签，快速定位当前需要关注的资产、活动或记录。',
      '点击列表条目通常会在右侧详情栏展开完整来源证据与快捷跳转入口。',
      '需要跨模块联动时，随时按下 ⌘K（或 Ctrl+K）输入目标名称直达任意工作台。',
    ],
    tip: '界面内所有带复制按钮的代码块或长摘要 ID 均支持一键复制，减少手工核对出错。',
    links: [
      { label: '返回工作区概览', path: 'overview' },
      { label: 'AI 数据安全工作流', path: 'ai-data-security' },
      { label: '安全检查台账', path: 'checks' },
    ],
  }
})

const quickStartSteps = [
  {
    step: '01',
    tone: 'blue',
    title: '接入来源与登记 AI 资产',
    desc: '选择已授权的数据库或文件来源，登记使用中的 AI 应用、模型与工具。',
    actions: [
      { label: '采集接入', path: 'ai-defense?tab=collection' },
      { label: '多源自动发现', path: 'discovery' },
      { label: 'AI 资产目录', path: 'ai-security/inventory' },
      { label: '接入 AI 网关', path: 'ai-gateway?tab=applications' },
    ],
  },
  {
    step: '02',
    tone: 'teal',
    title: '划清分类分级与知识访问权限',
    desc: '确认哪些数据敏感、谁能查哪些知识库资料、应用能调用哪些模型和工具，发布生效目录。',
    actions: [
      { label: '分类分级工作台', path: 'classification' },
      { label: '知识资料与 ACL', path: 'ai-security?section=documents' },
      { label: '运行时检测策略', path: 'runtime-policies' },
    ],
  },
  {
    step: '03',
    tone: 'violet',
    title: '调查预警并验证处置效果',
    desc: '核对策略判定和回执，对发现的风险记录整改结果，再用新的来源观测复测。',
    actions: [
      { label: '核对运行回执', path: 'ai-security?tab=evidence&evidenceScope=workspace' },
      { label: '风险预警', path: 'ai-defense' },
      { label: '模拟处置', path: 'ai-defense?tab=policy' },
    ],
  },
] as const

const glossaryItems = [
  {
    term: 'Strict-Hold（严格阻断缓冲）',
    tag: 'AI 网关',
    plain: '大模型流式输出内容先在缓冲区完成安全策略检查，确认不含敏感泄露或违规内容后再放行给终端用户，防止“边说边漏”。',
  },
  {
    term: 'RAG ACL（知识检索授权）',
    tag: 'AI 数据安全',
    plain: '在 AI 问答检索内部文档前，先核对当前提问人/租户是否有权访问该文档，彻底杜绝跨部门越权问答。',
  },
  {
    term: 'MCP 定义摘要固定',
    tag: '工具安全',
    plain: '把外部 MCP 工具的接口描述与权限清单做哈希锁定，防止工具服务端悄悄篡改说明诱导 AI 执行越权操作。',
  },
  {
    term: 'AI 运行回执',
    tag: '证据链',
    plain: '由客户侧网关或探针在真实执行时上报的签名记录，证明某次调用确实经过了策略判定、放行或拦截。',
  },
  {
    term: '独立复核（四眼原则）',
    tag: '安全检查',
    plain: '整改证据提交后，必须由另一位具备复核权限的成员核验通过才算「已验证」，满足监管与内审独立性要求。',
  },
  {
    term: '实测流转 vs 声明关系',
    tag: '数据流转',
    plain: '图谱中带流光的实线是线上真实抓到的调用/访问记录；虚线仅表示文档或目录里的登记关系，两者严格分开不混为一谈。',
  },
  {
    term: 'SBOM / TPM 证明时效',
    tag: 'Linux 主机防护',
    plain: 'SBOM 是主机软件成分清单，TPM 证明用于验证节点未被篡改；快照超过 10 分钟未更新会自动提示复核。',
  },
  {
    term: 'CAS 并发版本保护',
    tag: '工程安全',
    plain: '多人同时编辑策略或归档时自动校验修订版本号，避免后保存的人无意覆盖同事刚刚提交的改动。',
  },
  {
    term: 'OpenAPI 契约 vs 运行时实测',
    tag: 'API 安全',
    plain: '契约扫描看的是“文档声明了哪些接口”；运行时实测看的是“线上实际跑了哪些流量”，两者交叉比对才能揪出影子接口。',
  },
  {
    term: '分类分级修订快照',
    tag: '数据治理',
    plain: '每次自动识别或人工确认都会留下独立版本号与快照，后续修改不会抹掉当时判定的历史依据。',
  },
  {
    term: '匿名值指纹（HMAC）',
    tag: '隐私溯源',
    plain: '在客户侧用专用密钥计算指纹，平台按密钥标识、作用域、版本和摘要查询匹配记录。命中表示指纹相符，数据流向还需其他证据确认。',
  },
  {
    term: '临时处置租约与到期恢复',
    tag: '安全运营',
    plain: '对需要设置有效期的临时控制，请核对审批范围、到期时间和回滚回执。',
  },
] as const

const glossaryWords = computed(() => [...new Set(glossaryQuery.value.trim().toLowerCase().split(/\s+/).filter(Boolean))])

const filteredGlossary = computed(() => {
  const words = glossaryWords.value
  if (!words.length) return glossaryItems
  return glossaryItems.filter(item => {
    const text = `${item.term} ${item.tag} ${item.plain}`.toLowerCase()
    return words.every(word => text.includes(word))
  })
})

function highlightGlossary(text: string) {
  return highlightSearchTerms(text, glossaryWords.value)
}

watch(activeTab, async tab => {
  if (guideBody.value) guideBody.value.scrollTop = 0
  if (tab === 'glossary' && dialog.value?.open) {
    await nextTick()
    glossaryInput.value?.focus({ preventScroll: true })
  }
})

const shortcuts = [
  { keys: ['⌘', 'K'], alt: 'Ctrl + K', label: '打开全局功能查找与目标直达面板' },
  { keys: ['⌘', 'B'], alt: 'Ctrl + B', label: '一键收起 / 展开左侧导航栏（宽屏看表模式）' },
  { keys: ['?'], alt: 'Shift + /', label: '随时打开当前页使用指南与术语解释' },
  { keys: ['↑', '↓', 'Enter'], alt: '', label: '在查找面板与下拉菜单中纯键盘快速选择' },
  { keys: ['Esc'], alt: '', label: '关闭当前弹窗、下拉菜单或帮助抽屉' },
] as const

async function open(tab: typeof activeTab.value = 'context') {
  activeTab.value = tab
  glossaryQuery.value = ''
  if (!dialog.value?.open) {
    if (document.querySelector('dialog:modal')) return
    dialog.value?.showModal()
  }
  await nextTick()
  if (guideBody.value) guideBody.value.scrollTop = 0
}

function close() {
  dialog.value?.close()
}

watch(() => [props.page, props.recordId, props.capabilityTab], () => {
  if (dialog.value?.open) close()
})

const guideTabs = ['context', 'start', 'glossary', 'shortcuts'] as const

function onTabKeydown(event: KeyboardEvent) {
  const index = guideTabs.indexOf(activeTab.value)
  if (event.key === 'ArrowRight') {
    event.preventDefault()
    activeTab.value = guideTabs[(index + 1) % guideTabs.length]!
    ;(event.currentTarget as HTMLElement)?.querySelectorAll<HTMLButtonElement>('[role="tab"]')[(index + 1) % guideTabs.length]?.focus()
  } else if (event.key === 'ArrowLeft') {
    event.preventDefault()
    const next = (index - 1 + guideTabs.length) % guideTabs.length
    activeTab.value = guideTabs[next]!
    ;(event.currentTarget as HTMLElement)?.querySelectorAll<HTMLButtonElement>('[role="tab"]')[next]?.focus()
  }
}

function onCancel(event: Event) {
  if (activeTab.value === 'glossary' && glossaryQuery.value.trim()) {
    event.preventDefault()
    glossaryQuery.value = ''
    glossaryInput.value?.focus({ preventScroll: true })
  }
}

function onKeydown(event: KeyboardEvent) {
  if (event.isComposing || event.keyCode === 229) return
  if (event.key === 'Tab') containDialogTab(event)
  else if (event.key === 'Escape' && activeTab.value === 'glossary' && glossaryQuery.value.trim()) {
    event.preventDefault()
    glossaryQuery.value = ''
    glossaryInput.value?.focus({ preventScroll: true })
  }
}

defineExpose({ open, close })
</script>

<template>
  <dialog
    ref="dialog"
    class="app-dialog guide-dialog"
    aria-labelledby="guide-dialog-title"
    @keydown="onKeydown"
    @cancel="onCancel"
    @click="event => event.target === dialog && close()"
  >
    <header class="dialog-heading guide-header">
      <div class="guide-title-wrap">
        <span class="guide-badge"><i aria-hidden="true"></i>智能使用助手</span>
        <h2 id="guide-dialog-title">操作指南与快速上手</h2>
      </div>
      <button class="icon-button" type="button" aria-label="关闭操作指南" @click="close">
        <Icon name="close" />
      </button>
    </header>

    <div class="guide-nav-wrap">
      <div class="guide-tabs" role="tablist" aria-label="帮助栏目" @keydown="onTabKeydown">
        <button id="guide-tab-context" type="button" role="tab" aria-controls="guide-tabpanel" :aria-selected="activeTab === 'context'" @click="activeTab = 'context'">当前页指南</button>
        <button id="guide-tab-start" type="button" role="tab" aria-controls="guide-tabpanel" :aria-selected="activeTab === 'start'" @click="activeTab = 'start'">3 步快速上手</button>
        <button id="guide-tab-glossary" type="button" role="tab" aria-controls="guide-tabpanel" :aria-selected="activeTab === 'glossary'" @click="activeTab = 'glossary'">术语解释</button>
        <button id="guide-tab-shortcuts" type="button" role="tab" aria-controls="guide-tabpanel" :aria-selected="activeTab === 'shortcuts'" @click="activeTab = 'shortcuts'">快捷键</button>
      </div>
    </div>

    <div
      id="guide-tabpanel"
      ref="guideBody"
      class="dialog-body guide-body"
      role="tabpanel"
      :aria-labelledby="`guide-tab-${activeTab}`"
      tabindex="0"
    >
      <section v-if="activeTab === 'context'" class="guide-pane">
        <div class="guide-context-hero">
          <span class="guide-page-pill">当前所在：{{ pageLabel }}</span>
          <h3>{{ currentGuide.headline }}</h3>
          <p>{{ currentGuide.summary }}</p>
        </div>
        <ol class="guide-step-list">
          <li v-for="(step, idx) in currentGuide.steps" :key="idx">
            <span class="guide-step-num">0{{ idx + 1 }}</span>
            <p>{{ step }}</p>
          </li>
        </ol>
        <div class="guide-tip-box">
          <Icon name="info" />
          <span><strong>使用提示</strong>　{{ currentGuide.tip }}</span>
        </div>
        <div v-if="currentGuide.links.length" class="guide-next-links">
          <span class="guide-next-label">常用关联页面</span>
          <div class="guide-link-row">
            <a
              v-for="link in currentGuide.links"
              :key="link.path"
              class="guide-jump-pill"
              :href="href(link.path)"
              @click="close"
            >
              <span>{{ link.label }}</span>
              <Icon name="arrow" />
            </a>
          </div>
        </div>
      </section>

      <section v-else-if="activeTab === 'start'" class="guide-pane">
        <p class="guide-intro">初次使用赤翎？不用逐个翻找菜单，按下面 3 步就能跑通 AI 安全与数据治理主流程：</p>
        <div class="guide-start-cards">
          <article v-for="item in quickStartSteps" :key="item.step" class="guide-start-card" :data-tone="item.tone">
            <div class="guide-start-head">
              <span class="guide-start-num">STEP {{ item.step }}</span>
              <h3>{{ item.title }}</h3>
            </div>
            <p>{{ item.desc }}</p>
            <div class="guide-link-row">
              <a
                v-for="action in item.actions"
                :key="action.path"
                class="guide-jump-pill"
                :href="href(action.path)"
                @click="close"
              >
                <span>{{ action.label }}</span>
                <Icon name="arrow" />
              </a>
            </div>
          </article>
        </div>
      </section>

      <section v-else-if="activeTab === 'glossary'" class="guide-pane">
        <div class="guide-glossary-search">
          <label class="visually-hidden" for="guide-glossary-input">搜索术语</label>
          <input
            id="guide-glossary-input"
            ref="glossaryInput"
            v-model="glossaryQuery"
            type="search"
            autocomplete="off"
            placeholder="搜索术语，例如 ACL、MCP、CAS 或回执"
          >
          <span class="guide-glossary-count" role="status">{{ filteredGlossary.length }} / {{ glossaryItems.length.toLocaleString('zh-CN') }} 项</span>
        </div>
        <ul v-if="filteredGlossary.length" class="guide-glossary-list">
          <li v-for="entry in filteredGlossary" :key="entry.term" class="guide-glossary-card">
            <div class="guide-glossary-head">
              <strong>
                <template v-for="(seg, idx) in highlightGlossary(entry.term)" :key="idx">
                  <mark v-if="seg.hit" class="guide-match">{{ seg.text }}</mark>
                  <template v-else>{{ seg.text }}</template>
                </template>
              </strong>
              <span class="guide-term-tag">{{ entry.tag }}</span>
            </div>
            <p>
              <template v-for="(seg, idx) in highlightGlossary(entry.plain)" :key="idx">
                <mark v-if="seg.hit" class="guide-match">{{ seg.text }}</mark>
                <template v-else>{{ seg.text }}</template>
              </template>
            </p>
          </li>
        </ul>
        <p v-else class="empty-state">未找到匹配术语，试试搜索「回执」「ACL」或「复核」。</p>
      </section>

      <section v-else class="guide-pane">
        <p class="guide-intro">善用以下快捷键，大幅减少翻找菜单与鼠标移动：</p>
        <ul class="guide-shortcut-list">
          <li v-for="item in shortcuts" :key="item.label">
            <span class="guide-keycaps">
              <kbd v-for="k in item.keys" :key="k">{{ k }}</kbd>
              <small v-if="item.alt">({{ item.alt }})</small>
            </span>
            <span class="guide-shortcut-desc">{{ item.label }}</span>
          </li>
        </ul>
        <div class="guide-tip-box">
          <Icon name="info" />
          <span><strong>一键复制提示：</strong>页面中所有代码块及超过 16 位的摘要、Trace、节点 ID 都支持直接点击复制到剪贴板。</span>
        </div>
      </section>
    </div>
  </dialog>
</template>

<style scoped>
.guide-dialog {
  --dialog-width: 720px;
  --guide-accent-ink: var(--accent);
  max-height: min(680px, calc(100dvh - 2 * var(--dialog-gap)));
  background:
    linear-gradient(90deg, transparent, var(--accent), var(--violet), var(--teal), transparent) top 0 left 24px / calc(100% - 48px) 2px no-repeat,
    color-mix(in srgb, var(--surface-solid) 88%, transparent);
}
.guide-header {
  align-items: center;
}
.guide-title-wrap {
  display: grid;
  gap: 4px;
}
.guide-badge {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  width: fit-content;
  padding: 2px 9px;
  border-radius: 999px;
  background: var(--accent-soft);
  border: 1px solid color-mix(in srgb, var(--accent) 28%, transparent);
  color: var(--guide-accent-ink);
  font-size: 12px;
  font-weight: 650;
}
.guide-badge i {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: var(--state-good);
  box-shadow: 0 0 8px var(--state-good);
}
.guide-nav-wrap {
  padding: 12px var(--dialog-inset) 0;
  flex: none;
}
.guide-tabs {
  display: flex;
  flex-wrap: wrap;
  gap: 4px;
  padding: 4px;
  border: 1px solid var(--card-border);
  border-radius: 13px;
  background: color-mix(in srgb, var(--surface-subtle) 78%, transparent);
}
.guide-tabs button {
  flex: 1 1 auto;
  min-height: 34px;
  padding: 5px 12px;
  border: 1px solid transparent;
  border-radius: 9px;
  background: transparent;
  color: var(--secondary);
  font: inherit;
  font-size: 12.5px;
  font-weight: 600;
  cursor: pointer;
  transition: background-color 160ms var(--ease-apple), color 160ms var(--ease-apple);
}
.guide-tabs button:hover {
  color: var(--ink);
}
.guide-tabs button[aria-selected="true"] {
  background: var(--surface-elevated);
  color: var(--ink);
  box-shadow: 0 2px 6px rgba(0, 4, 16, 0.24), inset 0 1px 0 rgba(255, 255, 255, 0.14);
}
.guide-body {
  padding: 16px var(--dialog-inset) 22px;
}
.guide-body:focus-visible {
  outline: 2px solid color-mix(in srgb, var(--accent) 88%, transparent);
  outline-offset: -3px;
  border-radius: 0 0 12px 12px;
}
.guide-pane {
  display: grid;
  gap: 14px;
}
.guide-context-hero {
  padding: 16px 18px;
  border: 1px solid var(--card-border);
  border-radius: 14px;
  background:
    radial-gradient(ellipse 80% 90% at 100% 0%, var(--accent-soft), transparent 68%),
    color-mix(in srgb, var(--surface-subtle) 58%, var(--surface-solid));
  box-shadow: var(--card-specular);
}
.guide-page-pill {
  display: inline-flex;
  padding: 2px 9px;
  border-radius: 999px;
  background: var(--surface-solid);
  border: 1px solid var(--line);
  color: var(--guide-accent-ink);
  font-size: 12px;
  font-weight: 620;
  margin-bottom: 8px;
}
.guide-context-hero h3 {
  margin: 0 0 6px;
  font-size: 16.5px;
  font-weight: 680;
}
.guide-context-hero p,
.guide-intro {
  margin: 0;
  color: var(--secondary);
  font-size: 13px;
  line-height: 1.65;
}
.guide-step-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 10px;
}
.guide-step-list li {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  align-items: start;
  gap: 12px;
  padding: 12px 14px;
  border: 1px solid var(--card-border);
  border-radius: 12px;
  background: color-mix(in srgb, var(--surface-subtle) 42%, var(--surface-solid));
  box-shadow: var(--card-specular);
  transition: border-color 160ms var(--ease-apple), transform 160ms var(--ease-apple);
}
.guide-step-list li:hover {
  border-color: var(--spot-border);
  transform: translateY(-1px);
}
.guide-step-num {
  display: inline-grid;
  place-items: center;
  min-width: 28px;
  height: 26px;
  padding: 0 6px;
  border-radius: 8px;
  background: var(--accent-soft);
  border: 1px solid color-mix(in srgb, var(--accent) 30%, transparent);
  color: var(--guide-accent-ink);
  font-family: var(--font-apple-mono);
  font-size: 12px;
  font-weight: 700;
}
.guide-step-list p {
  margin: 2px 0 0;
  font-size: 13px;
  line-height: 1.65;
  color: var(--ink);
}
.guide-tip-box {
  display: flex;
  align-items: flex-start;
  gap: 10px;
  padding: 12px 14px;
  border-radius: 12px;
  border: 1px solid color-mix(in srgb, var(--teal) 32%, var(--card-border));
  background: color-mix(in srgb, var(--teal-soft) 64%, var(--surface-solid));
  font-size: 12.5px;
  line-height: 1.65;
  color: var(--ink);
}
.guide-tip-box :deep(.icon) {
  width: 18px;
  height: 18px;
  color: var(--teal);
  flex: none;
  margin-top: 2px;
}
.guide-next-links {
  display: grid;
  gap: 8px;
}
.guide-next-label {
  font-size: 12px;
  font-weight: 620;
  color: var(--secondary);
}
.guide-link-row {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.guide-jump-pill {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 6px 12px;
  border-radius: 999px;
  border: 1px solid var(--card-border);
  background: var(--surface-solid);
  color: var(--ink);
  font-size: 12.5px;
  font-weight: 580;
  text-decoration: none;
  transition: background-color 160ms var(--ease-apple), border-color 160ms var(--ease-apple), color 160ms var(--ease-apple), transform 160ms var(--ease-apple);
}
.guide-jump-pill:hover {
  background: var(--accent-soft);
  border-color: color-mix(in srgb, var(--accent) 44%, var(--line));
  color: var(--guide-accent-ink);
  transform: translateY(-1px);
}
.guide-jump-pill :deep(.icon) {
  width: 13px;
  height: 13px;
  transition: transform 160ms var(--ease-apple);
}
.guide-jump-pill:hover :deep(.icon) {
  transform: translateX(2px);
}
.guide-start-cards {
  display: grid;
  gap: 12px;
}
.guide-start-card {
  --card-accent: var(--accent);
  --card-accent-ink: #8ccbff;
  display: grid;
  gap: 10px;
  padding: 15px 17px;
  border: 1px solid var(--card-border);
  border-radius: 14px;
  background:
    radial-gradient(ellipse 70% 90% at 0% 0%, color-mix(in srgb, var(--card-accent) 13%, transparent), transparent 68%),
    color-mix(in srgb, var(--surface-subtle) 45%, var(--surface-solid));
  box-shadow: var(--card-specular);
}
.guide-start-card[data-tone="teal"] { --card-accent: var(--teal); --card-accent-ink: #7dd3fc; }
.guide-start-card[data-tone="violet"] { --card-accent: var(--violet); --card-accent-ink: #e2c4ff; }
.guide-start-head {
  display: flex;
  align-items: center;
  gap: 10px;
}
.guide-start-num {
  padding: 2px 8px;
  border-radius: 999px;
  background: color-mix(in srgb, var(--card-accent) 16%, transparent);
  border: 1px solid color-mix(in srgb, var(--card-accent) 34%, transparent);
  color: var(--card-accent-ink);
  font-family: var(--font-apple-mono);
  font-size: 12px;
  font-weight: 700;
}
.guide-start-head h3 {
  margin: 0;
  font-size: 14.5px;
  font-weight: 660;
}
.guide-start-card p {
  margin: 0;
  font-size: 12.5px;
  color: var(--secondary);
  line-height: 1.65;
}
.guide-glossary-search {
  display: flex;
  align-items: center;
  gap: 10px;
}
.guide-glossary-search input {
  flex: 1 1 auto;
  min-width: 0;
  min-height: var(--control-height, 38px);
}
.guide-glossary-count {
  flex: none;
  padding: 4px 10px;
  border-radius: 999px;
  border: 1px solid var(--line);
  background: var(--surface-subtle);
  color: var(--secondary);
  font-size: 12px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}
.guide-match {
  padding: 0 2px;
  border-radius: 4px;
  background: color-mix(in srgb, var(--primary) 26%, transparent);
  color: var(--accent-hover);
  font-weight: 650;
}
.guide-glossary-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 10px;
}
.guide-glossary-card {
  display: grid;
  gap: 6px;
  padding: 13px 14px;
  border: 1px solid var(--card-border);
  border-radius: 13px;
  background: color-mix(in srgb, var(--surface-subtle) 45%, var(--surface-solid));
  box-shadow: var(--card-specular);
  transition: border-color 160ms var(--ease-apple), transform 160ms var(--ease-apple);
}
.guide-glossary-card:hover {
  border-color: var(--spot-border);
  transform: translateY(-1px);
}
.guide-glossary-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.guide-glossary-head strong {
  font-size: 13px;
  font-weight: 650;
  color: var(--ink);
}
.guide-term-tag {
  flex: none;
  padding: 2px 8px;
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--guide-accent-ink);
  font-size: 12px;
  font-weight: 620;
}
.guide-glossary-card p {
  margin: 0;
  font-size: 12.5px;
  color: var(--secondary);
  line-height: 1.62;
}
.guide-shortcut-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: grid;
  gap: 8px;
}
.guide-shortcut-list li {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 14px;
  padding: 11px 14px;
  border: 1px solid var(--card-border);
  border-radius: 12px;
  background: color-mix(in srgb, var(--surface-subtle) 42%, var(--surface-solid));
}
.guide-keycaps {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex: none;
}
.guide-keycaps kbd {
  min-width: 26px;
  padding: 3px 8px;
  border-radius: 7px;
  border: 1px solid var(--line-strong);
  background: var(--surface-solid);
  box-shadow: 0 2px 0 var(--line);
  font-family: var(--font-apple-mono);
  font-size: 12px;
  font-weight: 650;
  text-align: center;
  color: var(--ink);
}
.guide-keycaps small {
  color: var(--secondary);
  font-size: 12px;
}
.guide-shortcut-desc {
  font-size: 13px;
  color: var(--ink);
  text-align: right;
}
@media (max-width: 640px) {
  .guide-tabs { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .guide-tabs button { min-height: 44px; }
  .guide-glossary-search { flex-wrap: wrap; }
  .guide-glossary-list { grid-template-columns: minmax(0, 1fr); }
  .guide-shortcut-list li { flex-direction: column; align-items: flex-start; gap: 6px; }
  .guide-shortcut-desc { text-align: left; }
}
@media (prefers-reduced-motion: reduce) {
  .guide-step-list li:hover,
  .guide-glossary-card:hover {
    transform: none;
  }
}
</style>

<style>
:root[data-theme="light"] .guide-dialog {
  --guide-accent-ink: var(--accent-hover);
  background:
    linear-gradient(90deg, transparent, var(--accent), var(--violet), var(--teal), transparent) top 0 left 24px / calc(100% - 48px) 2px no-repeat,
    rgba(255, 255, 255, 0.97);
}

:root[data-theme="light"] .guide-dialog .guide-tabs button[aria-selected="true"] {
  background: #ffffff;
  color: var(--guide-accent-ink);
  box-shadow: 0 2px 6px rgba(15, 23, 42, 0.1);
}

:root[data-theme="light"] .guide-dialog .guide-start-card {
  --card-accent-ink: #004ea8;
}

:root[data-theme="light"] .guide-dialog .guide-start-card[data-tone="teal"] {
  --card-accent-ink: #03537d;
}

:root[data-theme="light"] .guide-dialog .guide-start-card[data-tone="violet"] {
  --card-accent-ink: #5b21b6;
}

:root[data-theme="light"] .guide-dialog .guide-match {
  background: color-mix(in srgb, var(--primary) 16%, transparent);
  color: var(--accent-hover);
}
</style>
