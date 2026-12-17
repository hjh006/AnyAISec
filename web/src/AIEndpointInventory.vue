<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import Icon from './Icon.vue'
import SkillBaseline from './SkillBaseline.vue'
import { skillRuntimeNames, skillTargets, targetPath } from './skill-baseline'
import {
  assetCounts, assetFindings, categoryLabels, evidenceLabels, matchesFinding, matchesTool, scanIncomplete, sourceLabels, toolTitle,
  type EndpointAssets, type EndpointTool, type Evidence, type ScanStatus,
} from './endpoint-discovery'
import AIArtifactProvenance from './AIArtifactProvenance.vue'
import { useScenarioContext, withAIWorkflow } from './scenario-context'
import './workbench-heading.css'

type Management = 'registered' | 'unmanaged' | 'unverified'
type ReviewStatus = 'approved' | 'risk' | 'exception'
interface EndpointReview {
  revision: number
  status: ReviewStatus
  reason: string
  owner: string
  reviewedAt: string
  exceptionUntil?: string
  staleReason?: 'marker_changed' | 'exception_expired'
}
interface ToolObservation extends EndpointTool { management: Management; review?: EndpointReview }
interface SkillObservation {
  runtime: string
  name: string
  markerDigest?: string
  change?: { previousDigest: string; changedAt: string }
  review?: EndpointReview
}
interface EndpointObservation {
  resultProtocol: number
  sourceId: number
  sourceName: string
  deviceRef: string
  os: string
  observedAt: string
  receivedAt: string
  sourceActive: boolean
  fresh: boolean
  processScan: ScanStatus
  skillScans: { runtime: string; status: ScanStatus }[]
  tools: ToolObservation[]
  skills: SkillObservation[]
  assets?: EndpointAssets
}
interface EndpointInventory {
  items: EndpointObservation[]
  publishedCatalog: boolean
  canReview?: boolean
  hasMore: boolean
  limit: number
}

const props = defineProps<{ workspace: Workspace; view: 'tools' | 'skills' }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const { href } = useScenarioContext(props.workspace.slug)
const toolsHref = computed(() => href(withAIWorkflow('ai-security/inventory?tab=endpoints', 'security')))
const skillsHref = computed(() => href(withAIWorkflow('ai-security/inventory?tab=endpoints&section=skills', 'security')))
const sourcesHref = computed(() => href(withAIWorkflow('operations?tab=sources', 'security')))
const inventoryPath = workspacePath(props.workspace.slug) + '/ai-security/endpoint-inventory'
const isSkills = computed(() => props.view === 'skills')
const macApp = ref(false)
const macInstaller = ref(false)
const controller = new AbortController()
const data = ref<EndpointInventory>()
const loading = ref(true)
const error = ref('')
const management = ref<Management | ''>('')
const evidence = ref<Evidence | ''>('')
const domesticOnly = ref(false)
const showProcesses = computed(() => !evidence.value || evidence.value === 'process')
const expandedDevices = ref(new Set<string>())
const devicePageSize = 8
const runtime = ref('')
const reviewFilter = ref<'' | 'pending' | ReviewStatus | 'changed' | 'changes_pending'>('')
const reviewForm = ref<HTMLFormElement>()
const reviewDraft = ref<{
  item: EndpointObservation
  kind: 'tool' | 'skill'
  key: string
  label: string
  markerDigest?: string
  expectedRevision: number
  status: ReviewStatus
  confirmed: boolean
  expiry: string
}>()
const savingReview = ref(false)
const reviewError = ref('')
const reviewNotice = ref('')
const query = ref('')
const includeHistory = ref(false)
const skillPageSize = 24
const skillLimit = ref(skillPageSize)
const endpointDownloads = [
  { platform: 'Windows', target: 'windows', suffix: '.exe', builds: [['amd64', 'x64'], ['arm64', 'ARM64']] },
  { platform: 'macOS', target: 'darwin', suffix: '.tar.gz', builds: [['arm64', 'Apple 芯片'], ['amd64', 'Intel']] },
  { platform: 'Linux', target: 'linux', suffix: '.tar.gz', builds: [['amd64', 'x64'], ['arm64', 'ARM64']] },
]
const managementLabels: Record<Management, string> = {
  registered: '目录已登记', unmanaged: '未纳管线索', unverified: '待核对目录',
}
const managementStyles: Record<Management, string> = {
  registered: 'status-verified', unmanaged: 'status-needs_work', unverified: 'status-draft',
}
const reviewReasons = { approved: '已审核通过', risk: '已标记风险', exception: '已登记限期例外' }
const reviewLabels: Record<ReviewStatus, string> = { approved: '已批准', risk: '存在风险', exception: '临时例外' }
const reviewStyles: Record<ReviewStatus, string> = { approved: 'status-verified', risk: 'status-critical', exception: 'status-needs_work' }
const scanLabels: Record<ScanStatus, string> = { complete: '完成', partial: '部分完成', unavailable: '无法采集' }
const runtimes: Record<string, string> = {
  ...skillRuntimeNames, claude_code: 'Claude Code', mcp_local: '本地 MCP',
}
function shortRef(value: string) {
  return value.length > 16 ? value.slice(0, 14) + '…' : value
}
const osLabels: Record<string, string> = { darwin: 'macOS', linux: 'Linux', windows: 'Windows', other: '其他系统' }
const items = computed(() => data.value?.items ?? [])
const baseline = ref<InstanceType<typeof SkillBaseline>>()
const baselineVersion = ref(0)
const targets = computed(() => skillTargets(items.value))
const targetsByKey = computed(() => new Map(targets.value.map(item => [targetPath(item), item])))
function inspectSkill(item: EndpointObservation, skill: SkillObservation) {
  const key = [item.sourceId, item.deviceRef, skill.runtime, skill.name].join('/')
  const target = targetsByKey.value.get(key)
  if (target) void baseline.value?.inspect(target)
}
const current = computed(() => items.value.filter(item => item.sourceActive && item.fresh))
const considered = computed(() => includeHistory.value ? items.value : current.value)
const search = computed(() => query.value.trim().toLowerCase())
const hasFilter = computed(() => Boolean(search.value || reviewFilter.value ||
  (isSkills.value ? runtime.value : management.value || evidence.value || domesticOnly.value)))

function matches(item: EndpointObservation, ...fields: string[]) {
  return !search.value || [item.sourceName, item.deviceRef, ...fields].some(field => field.toLowerCase().includes(search.value))
}
function reportKey(item: EndpointObservation) { return item.sourceId + '/' + item.deviceRef }
function isCurrent(item: EndpointObservation) { return item.sourceActive && item.fresh }
function sourceStatus(item: EndpointObservation) {
  if (!item.sourceActive) return '来源已失效'
  return item.fresh ? '近期扫描' : '历史扫描'
}
function skillKey(skill: EndpointObservation['skills'][number]) { return skill.runtime + '/' + skill.name }
function reviewLabel(review?: EndpointReview) {
  if (review?.staleReason === 'marker_changed') return '版本待复核'
  if (review?.staleReason === 'exception_expired') return '例外已到期'
  return review ? reviewLabels[review.status] : '待复核'
}
function reviewClass(review?: EndpointReview) {
  return review && !review.staleReason ? reviewStyles[review.status] : 'status-draft'
}
function matchesReview(review?: EndpointReview, changed = false) {
  if (!reviewFilter.value) return true
  if (reviewFilter.value === 'changed') return changed
  if (reviewFilter.value === 'changes_pending') return changed && (!review || !!review.staleReason)
  if (reviewFilter.value === 'pending') return !review || !!review.staleReason
  return !review?.staleReason && review?.status === reviewFilter.value
}

const toolCount = computed(() => current.value.reduce((total, item) => total + item.tools.length, 0))
const clueCount = computed(() => current.value.reduce((total, item) =>
  total + item.tools.filter(tool => tool.management === 'unmanaged').length, 0))
const processScanCount = computed(() => current.value.filter(item => item.processScan !== 'unavailable').length)
const hasAssets = computed(() => current.value.some(item => item.assets))
const counts = computed(() => assetCounts(current.value))
const incompleteCount = computed(() => considered.value.filter(item => scanIncomplete(item.processScan, item.assets)).length)
const deviceFindings = computed(() => considered.value.map(item => ({ item, findings: assetFindings(item.assets) })))
const toolRows = computed(() => deviceFindings.value.map(({ item, findings }) => {
  const term = matches(item) ? '' : search.value
  const tools = !showProcesses.value ? [] : item.tools.filter(tool =>
    (!management.value || tool.management === management.value) && matchesReview(tool.review) &&
    matchesTool(tool, term, domesticOnly.value))
  // Only process observations have a catalog match and can be reviewed.
  const assets = management.value || reviewFilter.value ? [] : findings.filter(row => matchesFinding(row, evidence.value, term, domesticOnly.value))
  return { item, tools, assets }
}).filter(row => row.tools.length || row.assets.length))
function changeEvidence() {
  if (!showProcesses.value) {
    management.value = ''
    reviewFilter.value = ''
  }
}
function resetFilters() {
  query.value = ''
  runtime.value = ''
  management.value = ''
  evidence.value = ''
  domesticOnly.value = false
  reviewFilter.value = ''
  skillLimit.value = skillPageSize
}
watch([search, evidence, domesticOnly, management, reviewFilter, includeHistory, data], () => expandedDevices.value.clear())

const currentSkills = computed(() => current.value.flatMap(item => item.skills ?? []))
const pendingSkillChanges = computed(() =>
  currentSkills.value.filter(skill => skill.change && (!skill.review || !!skill.review.staleReason)).length)
function focusSkillChanges() {
  query.value = ''
  runtime.value = ''
  includeHistory.value = false
  reviewFilter.value = 'changes_pending'
  skillLimit.value = skillPageSize
}
const uniqueSkillCount = computed(() => new Set(currentSkills.value.map(skillKey)).size)
const recognizedRuntimes = computed(() => new Set(currentSkills.value.map(skill => skill.runtime)).size)
const skillScanCount = computed(() => current.value.filter(item =>
  item.skillScans?.some(scan => scan.status !== 'unavailable')).length)
const runtimeOptions = computed(() => [...new Set(considered.value.flatMap(item =>
  [...(item.skillScans ?? []), ...(item.skills ?? [])].map(entry => entry.runtime)))].sort())
const skillCoverage = computed(() => considered.value.map(item => ({
  item, scans: (item.skillScans ?? []).filter(scan => !runtime.value || scan.runtime === runtime.value),
})).filter(row => row.scans.length))

const skillRows = computed(() => {
  const bySkill = new Map<string, { key: string; name: string; runtime: string; observations: { item: EndpointObservation; skill: SkillObservation }[] }>()
  for (const item of considered.value) {
    for (const skill of item.skills ?? []) {
      if (runtime.value && runtime.value !== skill.runtime) continue
      if (!matches(item, skill.name, skill.runtime, runtimes[skill.runtime] ?? '')) continue
      if (!matchesReview(skill.review, Boolean(skill.change))) continue
      const key = skillKey(skill)
      const row = bySkill.get(key)
      const observation = { item, skill }
      if (row) row.observations.push(observation)
      else bySkill.set(key, { key, runtime: skill.runtime, name: skill.name, observations: [observation] })
    }
  }
  return [...bySkill.values()].sort((a, b) => a.name.localeCompare(b.name) || a.runtime.localeCompare(b.runtime))
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    data.value = await request<EndpointInventory>(inventoryPath, { signal: controller.signal })
    if (runtime.value && !runtimeOptions.value.includes(runtime.value)) runtime.value = ''
  } catch (cause) {
    if (controller.signal.aborted) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    else error.value = describeError(cause)
  } finally { loading.value = false }
}

async function startReview(item: EndpointObservation, kind: 'tool' | 'skill', key: string, label: string, review?: EndpointReview, markerDigest?: string) {
  if (savingReview.value) return
  reviewError.value = ''
  reviewNotice.value = ''
  reviewDraft.value = {
    item, kind, key, label, markerDigest, expectedRevision: review?.revision ?? 0,
    status: kind === 'skill' && !markerDigest ? 'risk' : 'approved', confirmed: false, expiry: '',
  }
  await nextTick()
  reviewForm.value?.scrollIntoView({ block: 'nearest' })
  reviewForm.value?.querySelector('select')?.focus({ preventScroll: true })
}
async function saveReview() {
  const draft = reviewDraft.value
  if (!draft?.confirmed || savingReview.value) return
  savingReview.value = true
  reviewError.value = ''
  try {
    await request<void>(inventoryPath + '/review', {
      method: 'PUT',
      signal: controller.signal,
      body: JSON.stringify({
        sourceId: draft.item.sourceId, deviceRef: draft.item.deviceRef, observedAt: draft.item.observedAt,
        kind: draft.kind, itemKey: draft.key, markerDigest: draft.markerDigest, expectedRevision: draft.expectedRevision,
        status: draft.status, reason: reviewReasons[draft.status],
        exceptionUntil: draft.status === 'exception' ? new Date(draft.expiry).toISOString() : undefined,
      }),
    })
    reviewDraft.value = undefined
    reviewNotice.value = '复核结果已保存。'
    await load()
  } catch (cause) {
    if (controller.signal.aborted) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    else if (cause instanceof ApiError && cause.status === 409) {
      reviewDraft.value = undefined
      reviewError.value = '观测或复核结果已更新，请核对最新记录后重新提交。'
      await load()
    } else reviewError.value = describeError(cause)
  } finally { savingReview.value = false }
}

function changeSkillScope() {
  if (runtime.value && !runtimeOptions.value.includes(runtime.value)) runtime.value = ''
  skillLimit.value = skillPageSize
}

watch(() => props.view, () => {
  resetFilters()
  reviewDraft.value = undefined
  reviewError.value = ''
  reviewNotice.value = ''
})

onMounted(() => { void load() })
const checkingMac = ref(false)
const checkedMac = ref(false)
const downloadError = ref(false)
async function checkMacPackages() {
  if (checkingMac.value) return
  checkingMac.value = true
  downloadError.value = false
  const checks = [['zip', macApp], ['pkg', macInstaller]] as const
  await Promise.all(checks.map(async ([artifact, available]) => {
    available.value = false
    try {
      const response = await fetch('/downloads/scarlet-macos-discovery.' + artifact, {
        method: 'HEAD', signal: controller.signal, redirect: 'error', cache: 'no-store',
      })
      available.value = response.ok && !response.headers.get('Content-Type')?.includes('text/html')
      if (!available.value && response.status !== 404) downloadError.value = true
    } catch { downloadError.value = true }
  }))
  checkingMac.value = false
  checkedMac.value = true
}
onBeforeUnmount(() => controller.abort())
</script>

<template>
  <div class="endpoint-discovery" :data-view="view">
    <header class="workbench-masthead">
      <div>
        <h1>端侧 AI 发现</h1>
        <p>核对设备上的 AI 工具、Agent 扩展、模型线索和本地 Skills 变更。</p>
      </div>
      <button type="button" class="button button-secondary" :disabled="loading || savingReview" @click="load">刷新结果</button>
    </header>

    <nav class="workspace-tabs inventory-tabs endpoint-views" aria-label="端侧发现视图">
      <a :href="toolsHref" :aria-current="!isSkills ? 'page' : undefined">影子 AI 识别</a>
      <a :href="skillsHref" :aria-current="isSkills ? 'page' : undefined">Skills 自动发现</a>
    </nav>
    <details class="panel endpoint-setup">
      <summary>下载端侧采集器</summary>
      <div class="endpoint-setup-content">
        <p>按设备系统和架构下载，在获准的用户会话中采集。云端或客户内网部署都使用工作区的安全事件来源。</p>
        <p>命令行使用 <code>-ai-discovery</code> 扫描进程名和基础 Skills 目录。经授权加上 <code>-ai-discovery-assets</code> 可检查应用、扩展、更多 Skills 目录及本地模型线索。读取默认模型配置还需另行授权并加上 <code>-ai-discovery-model-settings</code>。</p>
        <p>登记前可加上 <code>-ai-discovery-preview</code> 离线预览。资产扫描不上传本机路径、配置文件或对话原文。模型显示已识别的系列、型号和设备专属代号。</p>
        <dl class="endpoint-downloads">
          <div v-for="{platform, target, suffix, builds} in endpointDownloads" :key="target">
            <dt>{{ platform }}</dt>
            <dd v-for="[arch, label] in builds" :key="arch">
              <a class="table-link" :href="'/downloads/scarlet-endpoint-agent-' + target + '-' + arch + suffix" download :aria-label="'下载 ' + platform + ' ' + label + ' 采集器'">{{ label }}</a>
            </dd>
          </div>
        </dl>
        <div class="endpoint-setup-links">
          <button type="button" class="button button-secondary" :disabled="checkingMac" @click="checkMacPackages">
            {{ checkingMac ? '核对中…' : '检查 Mac 员工端安装包' }}
          </button>
          <span v-if="checkedMac && !checkingMac && downloadError" role="status">有安装包状态未能确认，请稍后重试。</span>
          <span v-else-if="checkedMac && !checkingMac && !macApp && !macInstaller" role="status">当前环境仅提供上方的 macOS 命令行采集器。</span>
          <a v-if="macApp" class="table-link" href="/downloads/scarlet-macos-discovery.zip" download>下载 Mac 员工端</a>
          <a v-if="macInstaller" class="table-link" href="/downloads/scarlet-macos-discovery.pkg" download>下载 Mac 部署包（PKG）</a>
          <a class="table-link" href="/downloads/scarlet-windows-ai-discovery.zip" download>下载 Windows 员工端与 AD 部署包</a>
          <a class="table-link" :href="sourcesHref">查看安全事件来源</a>
          <a class="table-link" href="/downloads/endpoint-channel-enforcement.md" download>采集接入说明</a>
          <a class="table-link" href="/downloads/endpoint-ai-discovery.md" download>采集范围与离线验收</a>
          <a class="table-link" href="/downloads/endpoint-agent-sha256.txt" download>下载 SHA-256 校验清单</a>
        </div>
      </div>
    </details>
    <p v-if="loading" class="message" role="status">{{ isSkills ? '正在读取 Skills 扫描…' : '正在读取端侧 AI 观测…' }}</p>
    <p v-if="error" class="message message-error" role="alert">{{ error }}<span v-if="data"> 下方保留上次读取结果。</span></p>
    <SkillBaseline v-if="isSkills && data && workspace.role === 'owner'" ref="baseline" :targets="targets"
      :path="inventoryPath" :published="data.publishedCatalog" @session-expired="emit('sessionExpired')" @saved="baselineVersion++" />
    <section v-if="data" class="panel endpoint-inventory" :aria-busy="loading" aria-labelledby="endpoint-inventory-title">
      <div class="panel-heading">
        <div>
          <h2 id="endpoint-inventory-title">{{ isSkills ? '已发现的 Skills' : 'AI 工具与模型观测' }}</h2>
          <p v-if="isSkills">按运行环境和名称汇总。同一记录可追溯至多个采集来源。</p>
          <p v-else>进程名、目录、缓存和配置仅提供识别线索。品牌及配置提供方无法证明模型已加载、实际调用了哪家服务或数据是否留在境内。<template v-if="!data.publishedCatalog">应用目录尚未发布，进程匹配结果待核对。</template></p>
        </div>
      </div>
      <div v-if="!items.length" class="endpoint-empty">
        <span class="endpoint-empty-icon"><Icon :name="isSkills ? 'ai' : 'search'" /></span>
        <div v-if="isSkills">
          <strong>暂无 Skills 目录扫描</strong>
          <p>端点代理向已启用的安全事件来源上报 Skill 标记和运行环境后，此处会显示技能清单与扫描覆盖。</p>
        </div>
        <div v-else>
          <strong>暂无端侧 AI 观测</strong>
          <p>采集器向已启用的安全事件来源上报后，此处会显示进程和已授权的资产线索。</p>
        </div>
        <a class="table-link" :href="sourcesHref">查看安全事件来源</a>
      </div>
      <template v-else>
        <div v-if="isSkills && pendingSkillChanges" class="message message-warning endpoint-review-message" role="status">
          <span>{{ pendingSkillChanges }} 条近期 Skills 版本变化等待复核。</span>
          <button class="button button-secondary" type="button" @click="focusSkillChanges">查看待复核变更</button>
        </div>
        <dl v-if="isSkills" class="endpoint-metrics" aria-label="近期 Skills 发现统计">
          <div class="glass-spotlight"><dt>已识别 Skills</dt><dd>{{ uniqueSkillCount.toLocaleString('zh-CN') }}</dd></div>
          <div class="glass-spotlight"><dt>识别运行环境</dt><dd>{{ recognizedRuntimes.toLocaleString('zh-CN') }}</dd></div>
          <div class="glass-spotlight"><dt>近期目录扫描</dt><dd>{{ skillScanCount.toLocaleString('zh-CN') }}</dd></div>
        </dl>
        <dl v-else class="endpoint-metrics" :class="{ 'has-assets': hasAssets }" aria-label="近期影子 AI 识别统计">
          <div class="glass-spotlight"><dt>AI 进程观测</dt><dd>{{ toolCount.toLocaleString('zh-CN') }}</dd></div>
          <div class="glass-spotlight"><dt>未纳管线索</dt><dd>{{ clueCount.toLocaleString('zh-CN') }}</dd></div>
          <div class="glass-spotlight"><dt>近期进程扫描</dt><dd>{{ processScanCount.toLocaleString('zh-CN') }}</dd></div>
          <div v-if="hasAssets" class="glass-spotlight"><dt>应用与扩展线索</dt><dd>{{ counts.agents?.toLocaleString('zh-CN') ?? '未采集' }}</dd></div>
          <div v-if="hasAssets" class="glass-spotlight"><dt>模型线索</dt><dd>{{ counts.models?.toLocaleString('zh-CN') ?? '未采集' }}</dd></div>
        </dl>
        <div class="filter-bar endpoint-controls">
          <label class="field endpoint-search">{{ isSkills ? '搜索 Skills' : '搜索工具与模型' }}
            <input v-model="query" type="search" autocomplete="off" :placeholder="isSkills ? '名称、运行环境、来源或设备' : '名称、别名或提供方'"
              :title="isSkills ? undefined : '可搜索中英文名称、别名、型号、提供方、来源或设备'" @input="skillLimit = skillPageSize">
          </label>
          <label v-if="isSkills" class="field">运行环境
            <select v-model="runtime" @change="skillLimit = skillPageSize">
              <option value="">全部环境</option>
              <option v-for="key in runtimeOptions" :key="key" :value="key">{{ runtimes[key] || key }}</option>
            </select>
          </label>
          <label v-else class="field">观测依据
            <select v-model="evidence" @change="changeEvidence">
              <option value="">全部依据</option>
              <option v-for="(label, key) in evidenceLabels" :key="key" :value="key">{{ label }}</option>
            </select>
          </label>
          <label v-if="!isSkills && showProcesses" class="field">进程目录匹配
            <select v-model="management"><option value="">全部状态</option><option v-for="(label, state) in managementLabels" :key="state" :value="state">{{ label }}</option></select>
          </label>
          <label v-if="isSkills || showProcesses" class="field">{{ isSkills ? '复核与变更' : '进程复核' }}
            <select v-model="reviewFilter" @change="skillLimit = skillPageSize">
              <option value="">全部记录</option>
              <option value="pending">待复核</option>
              <option v-if="isSkills" value="changed">标记内容已变化</option>
              <option v-if="isSkills" value="changes_pending">变更待复核</option>
              <option v-for="(label, state) in reviewLabels" :key="state" :value="state">{{ label }}</option>
            </select>
          </label>
          <label v-if="!isSkills" class="filter-check"><input v-model="domesticOnly" type="checkbox">仅国产工具与模型</label>
          <label class="filter-check endpoint-history"><input v-model="includeHistory" type="checkbox" @change="changeSkillScope">包含历史和失效来源</label>
          <button v-if="hasFilter" type="button" class="button button-secondary" @click="resetFilters">重置筛选</button>
        </div>
        <p class="endpoint-note">
          {{ isSkills ? '结果来自已扫描目录中的 Skill 标记。统计按近期有效来源中的名称与运行环境去重。' : '统计来自近期有效的扫描，同一工具或模型在不同设备、来源和目录中分别计数。' }}
          <template v-if="!isSkills && (management || reviewFilter)">当前目录或复核筛选仅显示进程记录。</template>
          <template v-if="!isSkills && domesticOnly">仅显示目录已标注的国产品牌。旧版服务端可能缺少标记，可取消勾选后按名称或提供方查找。</template>
        </p>
        <p v-if="reviewError" class="message message-error endpoint-review-message" role="alert">{{ reviewError }}</p>
        <p v-if="reviewNotice" class="message message-success endpoint-review-message" role="status">{{ reviewNotice }}</p>
        <form v-if="reviewDraft" ref="reviewForm" class="endpoint-review-form" @submit.prevent="saveReview">
          <div class="endpoint-review-meta"><strong>复核 {{ reviewDraft.label }}</strong><span>{{ reviewDraft.item.sourceName }} · 当前办理人负责</span></div>
          <fieldset :disabled="savingReview">
            <label class="field">复核决定
              <select v-model="reviewDraft.status" @change="reviewDraft.confirmed = false">
                <option v-for="(label, status) in reviewLabels" :key="status" :value="status"
                  :disabled="reviewDraft.kind === 'skill' && !reviewDraft.markerDigest && status !== 'risk'">{{ label }}</option>
              </select>
            </label>
            <label v-if="reviewDraft.status === 'exception'" class="field">例外截止时间
              <input v-model="reviewDraft.expiry" type="datetime-local" required @input="reviewDraft.confirmed = false">
            </label>
            <label class="filter-check endpoint-review-reason">
              <input v-model="reviewDraft.confirmed" type="checkbox" required>
              已核对本次观测，确认记录为「{{ reviewLabels[reviewDraft.status] }}」
            </label>
          </fieldset>
          <p v-if="reviewDraft.kind === 'skill' && !reviewDraft.markerDigest" class="table-secondary">此观测没有标记指纹。请重新采集指纹后批准或设置例外。</p>
          <p v-else-if="reviewDraft.status === 'exception'" class="table-secondary">临时例外最长 90 天，仅记录该次观测的复核决定。</p>
          <div class="endpoint-review-actions">
            <button type="button" class="button button-secondary" :disabled="savingReview" @click="reviewDraft = undefined">取消</button>
            <button type="submit" class="button button-primary" :disabled="savingReview || !reviewDraft.confirmed">{{ savingReview ? '正在保存…' : '保存复核' }}</button>
          </div>
        </form>

        <template v-if="isSkills">
          <ul v-if="skillRows.length" id="endpoint-skills-results" class="endpoint-results skill-results">
            <li v-for="row in skillRows.slice(0, skillLimit)" :key="row.key" class="skill-card">
              <details>
                <summary>
                  <span class="skill-symbol"><Icon name="ai" /></span>
                  <span class="skill-card-name"><strong>{{ row.name }}</strong><small>{{ row.observations.length.toLocaleString('zh-CN') }} 条来源观测 · {{ formatDate(row.observations[0]!.item.observedAt) }}{{ row.observations.some(({ skill }) => skill.change) ? ' · 标记有变化' : '' }}</small></span>
                  <span class="badge status-draft">{{ runtimes[row.runtime] || row.runtime }}</span>
                </summary>
                <ul class="endpoint-scan-list skill-observations">
                  <li v-for="{ item, skill } in row.observations" :key="reportKey(item)">
                    <strong>{{ item.sourceName }} <span class="table-secondary">#{{ item.sourceId }}</span></strong>
                    <span>{{ osLabels[item.os] || item.os }} · <code :title="item.deviceRef">{{ shortRef(item.deviceRef) }}</code></span>
                    <span class="table-secondary">{{ sourceStatus(item) }} · {{ formatDate(item.observedAt) }}</span>
                    <div class="endpoint-coverage-tags">
                      <span class="badge" :class="reviewClass(skill.review)">{{ reviewLabel(skill.review) }}</span>
                      <span v-if="skill.markerDigest" class="table-secondary">版本标记 <code :title="skill.markerDigest">{{ skill.markerDigest.slice(0, 12) }}</code></span>
                      <span v-else class="table-secondary">未采集标记指纹</span>
                    </div>
                    <span v-if="skill.change" class="table-secondary">上次标记 <code :title="skill.change.previousDigest">{{ skill.change.previousDigest.slice(0, 12) }}</code> · 观测到变化 {{ formatDate(skill.change.changedAt) }}</span>
                    <span v-if="skill.review" class="endpoint-review-fact table-secondary">{{ skill.review.owner || '原办理账号' }} · {{ skill.review.reason }}<template v-if="skill.review.exceptionUntil"> · 截止 {{ formatDate(skill.review.exceptionUntil) }}</template></span>
                    <button v-if="workspace.role === 'owner' && item.resultProtocol === 1" type="button" class="button button-secondary" @click="inspectSkill(item, skill)">版本基线</button>
                    <button v-if="data.canReview && isCurrent(item)" type="button" class="button button-secondary" @click="startReview(item, 'skill', row.key, row.name, skill.review, skill.markerDigest)">复核观测</button>
                  </li>
                </ul>
              </details>
            </li>
          </ul>
          <button v-if="skillRows.length > skillLimit" class="button button-secondary endpoint-more" type="button" @click="skillLimit += skillPageSize">显示更多 Skills（已显示 {{ skillLimit.toLocaleString('zh-CN') }} / {{ skillRows.length.toLocaleString('zh-CN') }}）</button>
          <p v-if="!skillRows.length" class="empty-state">
            <template v-if="hasFilter">没有符合当前筛选条件的 Skills。</template>
            <template v-else-if="!considered.length">没有近期有效的 Skills 扫描。可勾选历史和失效来源查看已留存的记录。</template>
            <template v-else-if="skillCoverage.length">当前范围暂无 Skill 标记。可展开扫描覆盖核对已上报的目录。</template>
            <template v-else>当前范围的记录尚未上报 Skills 目录扫描。</template>
          </p>

          <details v-if="skillCoverage.length" class="endpoint-coverage">
            <summary>Skills 扫描覆盖</summary>
            <ul class="endpoint-scan-list">
              <li v-for="{item, scans} in skillCoverage" :key="reportKey(item)">
                <strong>{{ item.sourceName }} · <code :title="item.deviceRef">{{ shortRef(item.deviceRef) }}</code></strong>
                <span class="table-secondary">{{ sourceStatus(item) }} · 上报 {{ formatDate(item.receivedAt) }}</span>
                <div class="endpoint-coverage-tags"><span v-for="scan in scans" :key="scan.runtime" class="badge status-draft">{{ runtimes[scan.runtime] || scan.runtime }} · {{ scanLabels[scan.status] }}</span></div>
              </li>
            </ul>
          </details>
        </template>
        <template v-else>
          <ul v-if="toolRows.length" id="endpoint-tools-results" class="endpoint-results">
            <li v-for="{item, tools, assets} in toolRows" :key="reportKey(item)" class="endpoint-device-observations">
              <header class="endpoint-device-heading">
                <strong>{{ item.sourceName }} <span class="table-secondary">#{{ item.sourceId }}</span></strong>
                <span v-if="scanIncomplete(item.processScan, item.assets)" class="badge status-needs_work">扫描不完整</span>
                <span class="badge" :class="isCurrent(item) ? 'status-verified' : 'status-draft'">{{ sourceStatus(item) }}</span>
                <p>{{ osLabels[item.os] || item.os }} · 设备 <code :title="item.deviceRef">{{ shortRef(item.deviceRef) }}</code> · {{ formatDate(item.observedAt) }}</p>
              </header>
              <ul class="endpoint-findings">
                <li v-for="tool in tools" :key="tool.id">
                  <span><strong>{{ toolTitle(tool) }}</strong><code v-if="toolTitle(tool) !== tool.id">{{ tool.id }}</code></span>
                  <span>进程名称<template v-if="tool.category && categoryLabels[tool.category]"> · {{ categoryLabels[tool.category] }}</template></span>
                  <span class="finding-review">
                    <span class="badge" :class="managementStyles[tool.management]">{{ managementLabels[tool.management] || tool.management || '待核对' }}</span>
                    <span class="badge" :class="reviewClass(tool.review)">{{ reviewLabel(tool.review) }}</span>
                    <button v-if="data.canReview && isCurrent(item)" type="button" class="button button-secondary" @click="startReview(item, 'tool', tool.id, toolTitle(tool), tool.review)">复核观测</button>
                  </span>
                  <span v-if="tool.review" class="endpoint-review-fact table-secondary">{{ tool.review.owner || '原办理账号' }} · {{ tool.review.reason }}<template v-if="tool.review.exceptionUntil"> · 截止 {{ formatDate(tool.review.exceptionUntil) }}</template></span>
                </li>
                <li v-for="row in expandedDevices.has(reportKey(item)) ? assets : assets.slice(0, devicePageSize)" :key="row.key" class="asset-finding">
                  <span><strong>{{ row.title }}</strong><code :title="row.reference" :aria-label="row.reference">{{ shortRef(row.reference) }}</code></span>
                  <span>{{ row.source }}</span>
                  <span class="table-secondary">{{ row.detail }}</span>
                </li>
              </ul>
              <button v-if="assets.length > devicePageSize" type="button" class="button button-secondary endpoint-more"
                :aria-expanded="expandedDevices.has(reportKey(item))"
                @click="expandedDevices.has(reportKey(item)) ? expandedDevices.delete(reportKey(item)) : expandedDevices.add(reportKey(item))">
                {{ expandedDevices.has(reportKey(item)) ? '收起资产线索' : '显示全部 ' + assets.length + ' 条资产线索' }}
              </button>
            </li>
          </ul>
          <p v-else class="empty-state">
            <template v-if="!considered.length">没有近期有效的 AI 观测。可勾选历史和失效来源查看已留存的记录。</template>
            <template v-else-if="hasFilter">没有符合当前筛选条件的记录。可展开扫描覆盖，核对相关来源是否已上报。</template>
            <template v-else>当前范围暂无工具或模型线索。可展开扫描覆盖核对采集结果。</template>
          </p>
          <details v-if="considered.length" class="endpoint-coverage">
            <summary>进程与资产扫描覆盖 · {{ considered.length }} 份报告<template v-if="incompleteCount">，{{ incompleteCount }} 份扫描不完整</template></summary>
            <ul class="endpoint-scan-list">
              <li v-for="item in considered" :key="reportKey(item)">
                <strong>{{ item.sourceName }} · {{ osLabels[item.os] || item.os }} · <code :title="item.deviceRef">{{ shortRef(item.deviceRef) }}</code></strong>
                <span class="table-secondary">{{ sourceStatus(item) }} · 上报 {{ formatDate(item.receivedAt) }}</span>
                <div class="endpoint-coverage-tags">
                  <span class="badge" :class="item.processScan === 'complete' ? 'status-draft' : 'status-needs_work'">进程扫描 · {{ scanLabels[item.processScan] }}</span>
                  <span v-if="!item.assets" class="table-secondary">未上报资产扫描</span>
                  <template v-else>
                    <span v-for="scan in item.assets.scans" :key="scan.source" class="badge" :class="scan.status === 'complete' ? 'status-draft' : 'status-needs_work'">
                      {{ sourceLabels[scan.source] || '其他来源' }} · {{ scanLabels[scan.status] }}
                    </span>
                    <span v-if="!item.assets.scans.some(scan => scan.source === 'settings')" class="table-secondary">未上报默认模型配置扫描</span>
                  </template>
                </div>
              </li>
            </ul>
          </details>
        </template>
        <p v-if="data.hasMore" class="endpoint-note">当前读取最近 {{ data.limit }} 条设备扫描。统计和搜索范围以这些记录为准。</p>
      </template>
    </section>
    <AIArtifactProvenance v-if="isSkills" :key="baselineVersion" :workspace="workspace" kind="skill" @session-expired="emit('sessionExpired')" />
  </div>
</template>

<style scoped>
.endpoint-discovery { min-width: 0; }
.endpoint-discovery .baseline, .endpoint-discovery[data-view='skills'] .endpoint-inventory { margin-block-end: var(--section-gap); }
.endpoint-inventory { min-width: 0; overflow-wrap: anywhere; }
.endpoint-views { margin-block-end: var(--section-gap); }
.endpoint-setup { margin-block-end: var(--section-gap); }
.endpoint-setup summary { padding: 14px 18px; min-height: 46px; cursor: pointer; font-weight: 640; transition: color 150ms var(--ease-apple); }
.endpoint-setup summary:hover { color: var(--accent); }
.endpoint-setup[open] > summary { border-bottom: 1px solid var(--line); margin-bottom: 12px; }
.endpoint-setup-content { padding: 0 18px 16px; }
.endpoint-setup-content p { color: var(--secondary); margin: 0; }
.endpoint-setup-content p + p { margin-top: 8px; overflow-wrap: anywhere; }
.endpoint-downloads { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 190px),1fr)); gap: 10px; margin-block: 14px; }
.endpoint-downloads > div {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0 12px;
  padding: 6px 14px;
  background: color-mix(in srgb, var(--surface-subtle) 70%, transparent);
  border: 1px solid var(--card-border);
  border-radius: 12px;
  transition: border-color 180ms var(--ease-apple), transform 180ms var(--ease-apple);
}
.endpoint-downloads > div:hover {
  transform: translateY(-1px);
  border-color: var(--spot-border);
}
.endpoint-downloads dt { margin-inline-end: auto; font-weight: 650; }
.endpoint-downloads dd { margin: 0; }
.endpoint-setup-links { display: flex; flex-wrap: wrap; column-gap: 16px; }
.endpoint-setup-content a { display: inline-flex; align-items: center; min-height: 40px; }
.endpoint-empty { display: flex; flex-wrap: wrap; align-items: center; gap: 14px 18px; padding: clamp(18px, 3vw, 30px); }
.endpoint-empty-icon, .skill-symbol {
  display: inline-grid;
  flex: none;
  place-items: center;
  background: linear-gradient(145deg, var(--surface-elevated), var(--accent-soft));
  color: var(--accent);
  border: 1px solid color-mix(in srgb, var(--accent) 26%, var(--line));
  border-radius: 11px;
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.14);
}
.endpoint-empty-icon { width: 46px; height: 46px; }
.endpoint-empty-icon > .icon { width: 24px; height: 24px; }
.endpoint-empty > div { flex: 1 1 240px; }
.endpoint-empty p { margin: 5px 0 0; color: var(--secondary); }
.endpoint-empty a { min-height: 40px; display: inline-flex; align-items: center; }
.endpoint-note { margin: 0; padding: 12px 18px; max-width: 65ch; }
.endpoint-note, .endpoint-device-heading p, .endpoint-metrics dt, .skill-card-name small { color: var(--secondary); font-size: var(--type-meta); }
.endpoint-metrics { display: grid; grid-template-columns: repeat(3,minmax(0,1fr)); gap: 12px; margin: 0; padding: 16px 18px; }
.endpoint-metrics.has-assets { grid-template-columns: repeat(auto-fit, minmax(min(100%, 140px), 1fr)); }
.endpoint-metrics > div {
  --metric-accent: var(--accent);
  position: relative;
  overflow: hidden;
  display: flex;
  flex-direction: column;
  padding: 15px 18px;
  background:
    linear-gradient(90deg, color-mix(in srgb, var(--metric-accent) 78%, transparent), transparent 76%) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    radial-gradient(ellipse 80% 70% at 0% 0%, color-mix(in srgb, var(--metric-accent) 13%, transparent), transparent 65%),
    color-mix(in srgb, var(--surface-subtle) 64%, var(--surface-solid));
  border: 1px solid var(--card-border);
  border-radius: 14px;
  box-shadow: var(--card-specular);
  transition: transform 200ms var(--ease-apple), border-color 200ms var(--ease-apple);
}
.endpoint-metrics > div:nth-child(2) { --metric-accent: var(--violet); }
.endpoint-metrics > div:nth-child(3) { --metric-accent: var(--teal); }
.endpoint-metrics > div:hover {
  transform: translateY(-2px);
  border-color: var(--spot-border);
}
.endpoint-metrics dd { margin: auto 0 0; padding-block-start: 6px; font-size: clamp(24px, 2vw, 30px); font-weight: 700; letter-spacing: -0.025em; font-variant-numeric: tabular-nums; }
.endpoint-controls { display: flex; flex-wrap: wrap; align-items: flex-end; gap: 12px; }
.endpoint-controls .field { flex: 1 1 11rem; margin: 0; min-width: 0; }
.endpoint-controls .endpoint-history { min-height: var(--control-height, 38px); align-items: center; }
.endpoint-search { flex: 1.4 1 230px; }
.endpoint-results, .endpoint-findings, .endpoint-scan-list { display: grid; gap: 12px; list-style: none; margin: 0; padding: 0; }
.endpoint-results { padding: 0 18px 18px; }
.endpoint-device-observations, .skill-card {
  border: 1px solid var(--card-border);
  border-radius: 14px;
  background: color-mix(in srgb, var(--surface-subtle) 36%, transparent);
  min-width: 0;
  transition: border-color 180ms var(--ease-apple), transform 180ms var(--ease-apple);
}
.skill-card:hover {
  border-color: var(--spot-border);
  transform: translateY(-1px);
}
.endpoint-device-heading { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 4px 8px; padding: 13px 15px; background: color-mix(in srgb, var(--surface-subtle) 70%, transparent); border-bottom: 1px solid var(--line); border-radius: 13px 13px 0 0; }
.endpoint-device-heading > strong { margin-inline-end: auto; }
.endpoint-device-heading p { flex-basis: 100%; margin: 0; }
.endpoint-findings { gap: 0; }
.endpoint-findings > li { min-width: 0; display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) minmax(0, 1.4fr); align-items: center; gap: 8px; padding: 11px 12px; }
.endpoint-findings > li + li { border-top: 1px solid var(--line); }
.endpoint-findings li code { display: block; width: fit-content; max-width: 100%; margin-top: 3px; color: var(--secondary); }
.endpoint-findings .endpoint-review-fact { grid-column: 1 / -1; }
.finding-review { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.skill-results { grid-template-columns: repeat(auto-fit, minmax(min(100%, 400px), 1fr)); align-items: start; }
.skill-card summary { display: grid; grid-template-columns: 32px minmax(0, 1fr) auto 24px; gap: 10px; align-items: center; padding: 12px 14px; min-height: 64px; cursor: pointer; }
.skill-card summary > .badge { white-space: nowrap; flex-shrink: 0; overflow-wrap: normal; }
.skill-card summary::-webkit-details-marker { display: none; }
.skill-symbol { width: 32px; height: 32px; }
.skill-card-name { display: grid; gap: 2px; min-width: 0; }
.skill-card-name strong { overflow-wrap: anywhere; }
.skill-observations { padding: 0 12px 8px; }
.endpoint-more { margin: 0 16px 16px; }
.endpoint-coverage {
  margin: 0 18px 18px;
  border: 1px solid var(--card-border);
  padding: 0 16px;
  border-radius: 14px;
  background: color-mix(in srgb, var(--surface-subtle) 56%, var(--surface-solid));
  box-shadow: var(--card-specular);
}
.endpoint-coverage summary { padding: 12px 0; min-height: 44px; cursor: pointer; font-weight: 620; color: var(--accent); transition: color 150ms var(--ease-apple); }
.endpoint-coverage summary:hover { color: var(--primary); }
.endpoint-coverage[open] > summary { border-bottom: 1px solid var(--line); }
.endpoint-scan-list > li { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 12px; padding: 9px 0; border-top: 1px solid color-mix(in srgb, var(--line) 74%, transparent); }
.endpoint-coverage-tags { display: flex; flex-wrap: wrap; gap: 6px; flex-basis: 100%; }
.endpoint-review-message, .endpoint-review-form { margin: 0 18px 18px; }
.endpoint-review-form {
  display: grid;
  gap: 14px;
  padding: 18px 20px;
  background:
    linear-gradient(90deg, var(--accent), color-mix(in srgb, var(--accent) 24%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    color-mix(in srgb, var(--surface-subtle) 66%, var(--surface-solid));
  border: 1px solid var(--card-border);
  border-radius: 14px;
  box-shadow: var(--card-specular);
}
.endpoint-review-meta { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 6px 12px; }
.endpoint-review-meta > span { color: var(--secondary); font-size: var(--type-meta); }
.endpoint-review-form fieldset { display: flex; flex-wrap: wrap; align-items: flex-end; gap: 12px; padding: 0; margin: 0; border: 0; min-width: 0; }
.endpoint-review-form .field, .endpoint-review-form p { margin: 0; }
.endpoint-review-form .field { flex: 0 1 196px; min-width: min(100%, 168px); }
.endpoint-review-reason { flex: 1 1 264px; min-height: 40px; }
.endpoint-review-actions { display: flex; justify-content: flex-end; flex-wrap: wrap; gap: 8px; }
.endpoint-review-fact { flex-basis: 100%; }
@media (max-width: 760px) {
  .endpoint-findings > li { grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); }
  .finding-review, .asset-finding .table-secondary { grid-column: 1 / -1; }
}
@media (max-width: 560px) {
  .endpoint-controls .field { flex: 1 1 100%; }
  .endpoint-metrics { grid-template-columns: minmax(0, 1fr); gap: 10px; }
  .endpoint-metrics.has-assets { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .endpoint-metrics.has-assets > div:last-child { grid-column: 1 / -1; }
  .endpoint-metrics > div { padding: 12px 14px; }
}
@media (max-width: 360px) {
  .skill-card summary { grid-template-columns: 32px minmax(0, 1fr) 24px; row-gap: 4px; }
  .skill-symbol { grid-area: 1 / 1 / span 2 / 2; }
  .skill-card summary > .badge { grid-area: 2 / 2; justify-self: start; }
}
</style>
