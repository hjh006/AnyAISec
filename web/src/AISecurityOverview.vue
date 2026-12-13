<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ApiError, describeError, formatDate, request, workspacePath } from './api'
import MetricSparkline from './MetricSparkline.vue'
import OverviewTrend from './OverviewTrend.vue'
import RadialGauge from './RadialGauge.vue'
import { useAnimatedNumber } from './useVisualEffects'

export interface SecuritySnapshot {
  generatedAt: string
  windowDays: number
  timezone: string
  counts: {
    checks: number
    verifiedChecks: number
    pendingClassification: number
    openRuntimeFindings: number
    pendingApprovals: number
    appliedControls: number
    overdueRisks: number
    aiApplications: number
    aiModels: number
    aiTools: number
    aiDocuments: number
    publishedRevision: number
    activeRuntimeSources: number
    endpointReports: number
    freshEndpointReports?: number
    allowed: number
    denied: number
    otherDecisions: number
    events: number
  }
  aiCoverage?: {
    windowDays: number
    publishedApps: number
    authorizedApps: number
    reportingApps: number
    executionApps: number
    outputHeldApps: number
  }
  trend: { day: string; allowed: number; denied: number; otherDecisions: number; events: number }[]
}

const props = defineProps<{ workspaceSlug: string }>()
const emit = defineEmits<{ sessionExpired: []; snapshot: [SecuritySnapshot | undefined] }>()
const periods = [7, 30] as const
const days = ref<(typeof periods)[number]>(7)
const result = ref<SecuritySnapshot>()
const pending = ref(false)
const error = ref('')
let controller: AbortController | undefined

const counts = computed(() => result.value?.counts)
const coverage = computed(() => result.value?.aiCoverage)
const totalDecisions = computed(() => counts.value ? counts.value.allowed + counts.value.denied + counts.value.otherDecisions : 0)
const animatedDecisions = useAnimatedNumber(totalDecisions)
const animatedDenied = useAnimatedNumber(computed(() => counts.value?.denied ?? 0))
const animatedEvents = useAnimatedNumber(computed(() => counts.value?.events ?? 0))
const animatedApps = useAnimatedNumber(computed(() => counts.value?.aiApplications ?? 0))
const runtimeTrend = computed(() => result.value?.trend.map(({ day, allowed, denied, otherDecisions }) => ({ day, primary: allowed, secondary: denied, remaining: otherDecisions })) ?? [])
const eventTrend = computed(() => result.value?.trend.map(({ day, events }) => ({ day, primary: events })) ?? [])
const decisionsSeries = computed(() => result.value?.trend.map(row => row.allowed + row.denied + row.otherDecisions) ?? [])
const deniedSeries = computed(() => result.value?.trend.map(row => row.denied) ?? [])
const eventsSeries = computed(() => result.value?.trend.map(row => row.events) ?? [])
const rangeLabel = computed(() => {
  const first = result.value?.trend[0]?.day
  const last = result.value?.trend.at(-1)?.day
  return first && last ? `${first} 至 ${last} · ${result.value?.timezone}` : ''
})
const verifiedShare = computed(() => counts.value?.checks ? counts.value.verifiedChecks / counts.value.checks * 100 : 0)
const formatNumber = new Intl.NumberFormat('zh-CN')

const workItems = [
  { field: 'openRuntimeFindings', label: '待处置 API 运行发现', path: 'api-security/runtime' },
  { field: 'pendingApprovals', label: '待审批处置动作', path: 'operations?tab=controls' },
  { field: 'overdueRisks', label: '逾期运行风险', path: 'api-security/runtime' },
  { field: 'pendingClassification', label: '待确认分类', path: 'classification' },
] as const
const assets = [
  { field: 'aiApplications', label: '应用', path: 'ai-security/inventory' },
  { field: 'aiModels', label: '模型', path: 'ai-security/inventory?section=models' },
  { field: 'aiTools', label: '工具与 MCP', path: 'ai-security/inventory?section=tools' },
  { field: 'aiDocuments', label: '知识资料', path: 'ai-security?section=documents' },
] as const

const evidence = 'ai-security?tab=evidence&evidenceScope=workspace'
const events = 'operations?tab=events'
const coverageMetrics = [
  { field: 'authorizedApps', label: '已有授权来源', path: 'ai-security?tab=deploy', tone: 'blue' },
  { field: 'reportingApps', label: '收到近期上报', path: 'ai-security/inventory', tone: 'teal' },
  { field: 'executionApps', label: '有执行结果回执', path: evidence, tone: 'good' },
  { field: 'outputHeldApps', label: '有输出拦截回执', path: evidence, tone: 'violet' },
] as const
function workspaceHref(page: string) {
  const [path, query] = page.split('?')
  const scope = new URLSearchParams(query)
  scope.set('assetId', '')
  scope.set('activityId', '')
  return `#/${encodeURIComponent(props.workspaceSlug)}/${path}?${scope}`
}

async function load() {
  controller?.abort()
  const current = new AbortController()
  controller = current
  const requestedDays = days.value
  if (result.value?.windowDays !== requestedDays) result.value = undefined
  error.value = ''
  pending.value = true
  try {
    const data = await request<SecuritySnapshot>(`${workspacePath(props.workspaceSlug)}/security-overview?days=${requestedDays}`, { signal: current.signal })
    if (!current.signal.aborted) result.value = data
  } catch (cause) {
    if (current.signal.aborted) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    error.value = cause instanceof DOMException && cause.name === 'TimeoutError'
      ? '读取安全统计超时，请刷新后重试。'
      : describeError(cause)
  } finally {
    if (!current.signal.aborted) pending.value = false
  }
}

watch(result, value => emit('snapshot', value), { immediate: true })
watch(days, load, { immediate: true })
onBeforeUnmount(() => controller?.abort())
</script>

<template>
  <section class="security-posture" aria-labelledby="security-posture-title">
    <header class="posture-heading">
      <div class="posture-heading-copy">
        <div class="posture-title-line">
          <h2 id="security-posture-title">安全现状</h2>
          <span v-if="pending" class="posture-status-chip" role="status">正在读取安全统计…</span>
          <span v-else-if="result" class="posture-status-chip" role="status">
            <span>{{ rangeLabel }}</span>
            <span class="posture-updated-stamp">{{ error ? '上次成功更新' : '更新于' }} <time :datetime="result.generatedAt">{{ formatDate(result.generatedAt, true) }}</time></span>
          </span>
        </div>
      </div>
      <div class="posture-actions">
        <div role="group" aria-label="统计周期" class="posture-period">
          <button v-for="period in periods" :key="period" type="button" :aria-pressed="period === days" @click="days = period">近 {{ period }} 天</button>
        </div>
        <button class="button button-secondary posture-refresh" type="button" :disabled="pending" @click="load">刷新</button>
      </div>
    </header>

    <p v-if="error" class="message message-error posture-error" role="alert">安全统计加载失败。{{ error }}</p>

    <div v-if="pending && !result" class="posture-skeleton" aria-hidden="true">
      <div class="posture-kpis">
        <div v-for="n in 4" :key="n" class="skeleton-card skeleton-kpi">
          <span class="skeleton-bar skeleton-sm"></span>
          <span class="skeleton-bar skeleton-lg"></span>
          <span class="skeleton-bar skeleton-wave"></span>
        </div>
      </div>
      <div class="posture-trends">
        <div class="skeleton-card skeleton-chart"></div>
        <div class="skeleton-card skeleton-chart"></div>
      </div>
    </div>

    <template v-if="counts && result">
      <div class="posture-kpis">
        <a class="posture-kpi glass-spotlight" :href="workspaceHref(evidence)">
          <span class="kpi-label"><i class="kpi-dot" aria-hidden="true"></i>AI 运行决策<em class="kpi-jump" aria-hidden="true">↗</em></span>
          <div class="kpi-value-row">
            <strong>{{ formatNumber.format(animatedDecisions) }}</strong>
            <span v-if="decisionsSeries.some(Boolean)" class="kpi-spark"><MetricSparkline :values="decisionsSeries" tone="blue" /></span>
          </div>
          <small>同一次请求仅计一次</small>
        </a>
        <a class="posture-kpi posture-kpi-denied glass-spotlight" :href="workspaceHref(evidence)">
          <span class="kpi-label"><i class="kpi-dot" aria-hidden="true"></i>拒绝决策<em class="kpi-jump" aria-hidden="true">↗</em></span>
          <div class="kpi-value-row">
            <strong>{{ formatNumber.format(animatedDenied) }}</strong>
            <span v-if="deniedSeries.some(Boolean)" class="kpi-spark"><MetricSparkline :values="deniedSeries" tone="coral" /></span>
          </div>
          <small>按被拦截的请求计数</small>
        </a>
        <a class="posture-kpi posture-kpi-event glass-spotlight" :href="workspaceHref(events)">
          <span class="kpi-label"><i class="kpi-dot" aria-hidden="true"></i>安全事件<em class="kpi-jump" aria-hidden="true">↗</em></span>
          <div class="kpi-value-row">
            <strong>{{ formatNumber.format(animatedEvents) }}</strong>
            <span v-if="eventsSeries.some(Boolean)" class="kpi-spark"><MetricSparkline :values="eventsSeries" tone="teal" /></span>
          </div>
          <small>来自已接入的事件源</small>
        </a>
        <a class="posture-kpi posture-kpi-assets glass-spotlight" :href="workspaceHref('ai-security/inventory')">
          <span class="kpi-label"><i class="kpi-dot" aria-hidden="true"></i>已登记 AI 应用<em class="kpi-jump" aria-hidden="true">↗</em></span>
          <div class="kpi-value-row">
            <strong>{{ formatNumber.format(animatedApps) }}</strong>
            <RadialGauge v-if="coverage && counts.aiApplications > 0" :value="coverage.publishedApps" :total="counts.aiApplications" :size="44" :stroke="4" tone="violet" />
          </div>
          <small>{{ coverage ? `已发布并启用 ${formatNumber.format(coverage.publishedApps)} 个` : '来自 AI 安全目录' }}</small>
        </a>
      </div>

      <section v-if="coverage" class="posture-panel posture-coverage" aria-labelledby="posture-app-coverage-title">
        <header class="panel-heading">
          <div>
            <h3 id="posture-app-coverage-title">AI 应用运行覆盖</h3>
            <p v-if="coverage.publishedApps">范围为已发布且启用的 {{ formatNumber.format(coverage.publishedApps) }} 个应用。上报与回执按平台近 {{ coverage.windowDays }} 天的接收时间统计。</p>
            <p v-else>暂无已发布且启用的应用。发布后可核对接入、上报与执行结果。</p>
          </div>
          <a :href="workspaceHref('ai-security/inventory')">核对应用 <span aria-hidden="true">↗</span></a>
        </header>
        <ul v-if="coverage.publishedApps" class="coverage-metrics">
          <li v-for="metric in coverageMetrics" :key="metric.field">
            <a class="glass-spotlight" :href="workspaceHref(metric.path)">
              <RadialGauge :value="coverage[metric.field]" :total="coverage.publishedApps" :size="48" :stroke="4.5" :tone="metric.tone" />
              <div class="coverage-copy">
                <span>{{ metric.label }}</span>
                <strong>{{ formatNumber.format(coverage[metric.field]) }} <em>/ {{ formatNumber.format(coverage.publishedApps) }}</em></strong>
              </div>
            </a>
          </li>
        </ul>
        <p v-if="coverage.publishedApps" class="coverage-note">一次回执仅覆盖该次执行。各项可能重叠，未上报的流量覆盖仍待核对。</p>
      </section>

      <div class="posture-trends">
        <section class="posture-panel" aria-labelledby="runtime-trend-title">
          <header class="panel-heading">
            <div>
              <h3 id="runtime-trend-title">AI 运行决策趋势</h3>
              <p>按决策回执接收日统计，同次尝试去重</p>
            </div>
            <a :href="workspaceHref(evidence)">查看回执 <span aria-hidden="true">↗</span></a>
          </header>
          <div class="plot-legend">
            <span><i class="allow-swatch"></i>放行 <b>{{ formatNumber.format(counts.allowed) }}</b></span>
            <span><i class="deny-swatch"></i>拒绝 <b>{{ formatNumber.format(counts.denied) }}</b></span>
            <span title="包括需审批及无法归入放行或拒绝的决策"><i class="other-swatch"></i>其他 <b>{{ formatNumber.format(counts.otherDecisions) }}</b></span>
          </div>
          <OverviewTrend :values="runtimeTrend" empty="所选周期内暂无已上报的决策" />
        </section>

        <section class="posture-panel" aria-labelledby="event-trend-title">
          <header class="panel-heading">
            <div>
              <h3 id="event-trend-title">安全事件趋势</h3>
              <p>按事件入库日统计</p>
            </div>
            <a :href="workspaceHref(events)">查看事件 <span aria-hidden="true">↗</span></a>
          </header>
          <div class="plot-legend">
            <span><i class="event-swatch"></i>已上报 <b>{{ formatNumber.format(counts.events) }}</b></span>
          </div>
          <OverviewTrend :values="eventTrend" empty="所选周期内暂无已上报的事件" events />
        </section>
      </div>

      <details class="posture-daily">
        <summary>查看每日统计</summary>
        <div class="table-scroll" role="region" aria-label="每日安全统计表" tabindex="0">
          <table class="data-table posture-daily-table" :aria-label="`每日安全统计 · ${rangeLabel}`">
          <thead><tr><th scope="col" class="table-date">日期</th><th scope="col" class="table-number">放行</th><th scope="col" class="table-number">拒绝</th><th scope="col" class="table-number">其他</th><th scope="col" class="table-number">事件</th></tr></thead>
          <tbody>
            <tr v-for="row in result.trend" :key="row.day">
              <th scope="row" class="table-date"><time :datetime="row.day">{{ row.day }}</time></th>
              <td class="table-number">{{ formatNumber.format(row.allowed) }}</td>
              <td class="table-number">{{ formatNumber.format(row.denied) }}</td>
              <td class="table-number">{{ formatNumber.format(row.otherDecisions) }}</td>
              <td class="table-number">{{ formatNumber.format(row.events) }}</td>
            </tr>
          </tbody>
          </table>
        </div>
      </details>

      <div class="posture-summary">
        <section class="posture-panel" aria-labelledby="posture-work-title">
          <header class="panel-heading">
            <div>
              <h3 id="posture-work-title" tabindex="-1">治理待办</h3>
              <p>按类型分别统计，选择一项查看明细。</p>
            </div>
          </header>
          <ul class="posture-worklist">
            <li v-for="item in workItems" :key="item.field">
              <a :href="workspaceHref(item.path)"><span>{{ item.label }}</span><strong :class="{ 'work-attention': counts[item.field] > 0 }">{{ formatNumber.format(counts[item.field]) }}</strong></a>
            </li>
          </ul>
          <a class="check-progress" :href="workspaceHref('checks')">
            <span>检查已核验</span>
            <strong>{{ formatNumber.format(counts.verifiedChecks) }} / {{ formatNumber.format(counts.checks) }}</strong>
            <span class="check-track" aria-hidden="true"><i :style="{ width: `${verifiedShare}%` }"></i></span>
          </a>
          <div class="coverage-links">
            <a :href="workspaceHref('operations?tab=controls')">已应用处置 <strong>{{ formatNumber.format(counts.appliedControls) }}</strong></a>
          </div>
        </section>

        <section class="posture-panel" aria-labelledby="posture-assets-title">
          <header class="panel-heading">
            <div>
              <h3 id="posture-assets-title">已登记的 AI 资产</h3>
              <p>当前安全目录与已接入来源</p>
            </div>
            <a :href="workspaceHref('ai-security/inventory')">查看资产 <span aria-hidden="true">↗</span></a>
          </header>
          <ul class="posture-assets">
            <li v-for="item in assets" :key="item.field">
              <a :href="workspaceHref(item.path)"><span>{{ item.label }}</span><strong>{{ formatNumber.format(counts[item.field]) }}</strong></a>
            </li>
          </ul>
          <div class="coverage-links">
            <a :href="workspaceHref('ai-security?tab=deploy')">发布目录版本 <strong>{{ counts.publishedRevision ? `v${counts.publishedRevision}` : '未发布' }}</strong></a>
            <a :href="workspaceHref('ai-security?tab=deploy')">启用的回执来源 <strong>{{ formatNumber.format(counts.activeRuntimeSources) }}</strong></a>
            <a v-if="counts.freshEndpointReports !== undefined" :href="workspaceHref('ai-security/inventory?tab=endpoints')">近 24 小时有效端侧报告 <strong>{{ formatNumber.format(counts.freshEndpointReports) }}</strong></a>
            <a v-else :href="workspaceHref('ai-security/inventory?tab=endpoints')">近 30 天端侧报告 <strong>{{ formatNumber.format(counts.endpointReports) }}</strong></a>
          </div>
        </section>
      </div>
    </template>
  </section>
</template>

<style scoped>
.security-posture {
  --posture-allow: var(--primary);
  --posture-deny: var(--coral);
  --posture-deny-pattern: color-mix(in srgb, var(--coral) 68%, var(--surface-solid));
  --posture-events: var(--teal);
  --posture-other: var(--violet);
  display: grid;
  gap: 16px;
  min-width: 0;
}
.posture-heading, .panel-heading {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 10px 16px;
}
.posture-heading { align-items: center; flex-wrap: wrap; }
.posture-heading-copy { min-width: 0; }
.posture-title-line { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 12px; }
.posture-status-chip {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 2px 8px;
  padding: 4px 12px;
  border: 1px solid var(--card-border);
  border-radius: 999px;
  background: color-mix(in srgb, var(--surface-subtle) 72%, var(--surface-solid));
  box-shadow: var(--card-specular);
  color: var(--secondary);
  font-size: 12.5px;
  font-variant-numeric: tabular-nums;
}
.posture-updated-stamp { white-space: nowrap; }
@container (min-width: 581px) {
  .posture-updated-stamp::before { content: "·"; margin-inline-end: 8px; }
}
.posture-heading h2, .panel-heading h3, .posture-heading p, .panel-heading p { margin: 0; }
#posture-work-title { scroll-margin-block: 120px; }
.posture-heading h2 { font-size: 20px; font-weight: 680; letter-spacing: -0.02em; line-height: 1.3; }
.posture-heading p, .panel-heading p { color: var(--secondary); font-size: var(--type-meta); margin-top: 4px; }
.posture-actions { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
.posture-period {
  display: inline-flex;
  gap: 3px;
  padding: 4px;
  border: 1px solid var(--card-border);
  border-radius: 999px;
  background: color-mix(in srgb, var(--surface-subtle) 80%, var(--surface));
  backdrop-filter: blur(14px);
}
.posture-period button {
  border: 0;
  border-radius: 999px;
  min-height: 32px;
  padding: 4px 14px;
  color: var(--secondary);
  background: transparent;
  font: inherit;
  font-size: var(--type-meta);
  font-weight: 600;
  white-space: nowrap;
  cursor: pointer;
  transition: background-color 180ms var(--ease-apple), color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}
.posture-period button:hover {
  color: var(--ink);
}
.posture-period [aria-pressed="true"] {
  color: var(--ink);
  background: var(--surface-elevated);
  box-shadow: 0 2px 6px rgba(0, 0, 0, 0.2), inset 0 1px 0 rgba(255, 255, 255, 0.14);
}
.posture-refresh { min-height: 38px; padding-inline: 16px; border-radius: 999px; font-size: var(--type-meta); }
.posture-error { margin: 0; }
.posture-kpis {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 14px;
}
.posture-kpi {
  --metric-accent: var(--posture-allow);
  position: relative;
  overflow: hidden;
  display: grid;
  align-content: start;
  gap: 8px;
  min-width: 0;
  padding: 18px 20px;
  border: 1px solid var(--card-border);
  border-radius: var(--radius);
  color: var(--ink);
  background:
    linear-gradient(90deg, color-mix(in srgb, var(--metric-accent) 82%, transparent), transparent 78%) top 0 left 18px / calc(100% - 36px) 2px no-repeat,
    radial-gradient(ellipse 85% 75% at 0% 0%, color-mix(in srgb, var(--metric-accent) 16%, transparent), transparent 68%),
    var(--surface-solid);
  text-decoration: none;
  line-height: 1.4;
  box-shadow: var(--card-specular), var(--card-shadow);
  transition: transform 220ms var(--ease-apple), border-color 220ms var(--ease-apple), box-shadow 220ms var(--ease-apple);
}
.posture-kpi:hover {
  transform: translateY(-3px);
  border-color: color-mix(in srgb, var(--metric-accent) 52%, var(--line));
  box-shadow: var(--card-specular), var(--card-shadow-hover);
}
.posture-kpi-denied { --metric-accent: var(--posture-deny); }
.posture-kpi-event { --metric-accent: var(--posture-events); }
.posture-kpi-assets { --metric-accent: var(--violet); }
.kpi-label {
  display: flex;
  align-items: center;
  gap: 8px;
  color: var(--secondary);
  font-size: var(--type-meta);
  font-weight: 600;
}
.kpi-jump {
  margin-inline-start: auto;
  font-style: normal;
  font-size: 12px;
  color: var(--secondary);
  opacity: 0.45;
  transition: transform 180ms var(--ease-apple), opacity 180ms var(--ease-apple), color 180ms var(--ease-apple);
}
.posture-kpi:hover .kpi-jump {
  opacity: 1;
  color: var(--metric-accent);
  transform: translate(2px, -2px);
}
.kpi-dot {
  width: 7.5px;
  height: 7.5px;
  border-radius: 50%;
  background: var(--metric-accent);
  box-shadow: 0 0 10px var(--metric-accent);
}
.kpi-value-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  min-height: 44px;
}
.kpi-spark {
  flex: 0 1 92px;
  min-width: 56px;
}
.posture-kpi strong {
  flex: none;
  font-size: clamp(22px, 1.85vw, 29px);
  font-weight: 700;
  line-height: 1.15;
  letter-spacing: -0.03em;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}
.posture-kpi small { color: var(--secondary); font-size: 13px; line-height: 1.5; }

/* Bento Metallic Shimmer Skeleton Loader */
@keyframes apple-shimmer {
  from { background-position: -200% 0; }
  to { background-position: 200% 0; }
}
.posture-skeleton {
  display: grid;
  gap: 16px;
}
.skeleton-card {
  border: 1px solid var(--card-border);
  border-radius: var(--radius);
  background: var(--surface-solid);
  padding: 18px 20px;
  box-shadow: var(--card-specular);
}
.skeleton-kpi {
  display: grid;
  gap: 12px;
  min-height: 124px;
}
.skeleton-chart {
  min-height: 228px;
  background: linear-gradient(105deg, var(--surface-solid) 32%, color-mix(in srgb, var(--surface-subtle) 92%, var(--accent-soft)) 50%, var(--surface-solid) 68%);
  background-size: 220% 100%;
  animation: apple-shimmer 1.6s ease-in-out infinite;
}
.skeleton-bar {
  display: block;
  border-radius: 999px;
  background: linear-gradient(105deg, color-mix(in srgb, var(--surface-subtle) 84%, transparent) 28%, color-mix(in srgb, var(--accent-soft) 90%, var(--surface-elevated)) 50%, color-mix(in srgb, var(--surface-subtle) 84%, transparent) 72%);
  background-size: 220% 100%;
  animation: apple-shimmer 1.6s ease-in-out infinite;
}
.skeleton-sm { width: 48%; height: 12px; }
.skeleton-lg { width: 38%; height: 28px; border-radius: 8px; }
.skeleton-wave { width: 100%; height: 20px; border-radius: 8px; opacity: 0.7; }
@media (prefers-reduced-motion: reduce) {
  .skeleton-chart, .skeleton-bar { animation: none; }
}
.posture-trends, .posture-summary { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; }
.posture-trends { grid-template-columns: minmax(0, 1.35fr) minmax(0, 1fr); }
.posture-panel {
  min-width: 0;
  padding: 18px 20px;
  border: 1px solid var(--card-border);
  border-radius: var(--radius);
  background: var(--surface-solid);
  box-shadow: var(--card-specular), var(--card-shadow);
}
.security-posture .posture-panel > .panel-heading { min-height: 0; padding: 0 0 12px; }
.panel-heading h3 { color: var(--ink); font-size: var(--type-card-title); font-weight: 650; letter-spacing: -0.015em; }
.panel-heading a {
  display: inline-flex;
  align-items: center;
  min-height: 30px;
  flex: 0 0 auto;
  padding: 4px 11px;
  border-radius: 999px;
  color: var(--accent);
  background: var(--accent-soft);
  font-size: var(--type-caption);
  font-weight: 600;
  text-decoration: none;
  transition: background-color 160ms var(--ease-apple), transform 160ms var(--ease-apple);
}
.panel-heading a:hover {
  background: color-mix(in srgb, var(--accent) 24%, transparent);
  transform: translateY(-1px);
}
.coverage-metrics {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
  margin: 0;
  padding: 0;
  list-style: none;
}
.coverage-metrics a {
  display: flex;
  align-items: center;
  gap: 13px;
  padding: 13px 15px;
  border: 1px solid var(--card-border);
  border-radius: 14px;
  color: var(--secondary);
  background: color-mix(in srgb, var(--surface-subtle) 64%, var(--surface-solid));
  box-shadow: var(--card-specular);
  font-size: var(--type-caption);
  text-decoration: none;
  transition: transform 180ms var(--ease-apple), border-color 180ms var(--ease-apple), background-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}
.coverage-metrics a:hover {
  transform: translateY(-2px);
  border-color: var(--spot-border);
  background: color-mix(in srgb, var(--accent-soft) 64%, var(--surface-solid));
  box-shadow: var(--card-specular), var(--card-shadow);
  color: var(--ink);
}
.coverage-copy {
  display: grid;
  gap: 3px;
  min-width: 0;
}
.coverage-copy span {
  font-size: 12.5px;
  font-weight: 560;
  color: var(--secondary);
}
.coverage-metrics strong {
  color: var(--ink);
  font-size: 18px;
  line-height: 1.2;
  letter-spacing: -0.02em;
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
  font-weight: 700;
}
.coverage-metrics strong em {
  font-style: normal;
  font-size: 12.5px;
  font-weight: 500;
  color: var(--secondary);
}
.coverage-note { margin: 10px 0 0; color: var(--secondary); font-size: var(--type-caption); }
.plot-legend { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 18px; padding-top: 8px; color: var(--secondary); font-size: var(--type-caption); }
.plot-legend span { display: inline-flex; align-items: center; gap: 6px; }
.plot-legend i { width: 10px; height: 10px; border-radius: 3px; }
.plot-legend b { color: var(--ink); font-variant-numeric: tabular-nums; font-weight: 650; }
.allow-swatch { background: linear-gradient(180deg, var(--teal), var(--primary)); }
.deny-swatch { background: linear-gradient(180deg, #ff8a80, var(--posture-deny)); }
.event-swatch { background: linear-gradient(180deg, #7ee8fa, var(--posture-events)); }
.other-swatch { background: linear-gradient(180deg, #d8c8ff, var(--posture-other)); }
.posture-daily {
  min-width: 0;
  border: 1px solid var(--card-border);
  border-radius: var(--radius);
  background: var(--surface-solid);
  box-shadow: var(--card-specular), var(--card-shadow);
  overflow: hidden;
}
.posture-daily summary { display: flex; align-items: center; min-height: 44px; padding: 10px var(--card-inline, 18px); color: var(--accent); cursor: pointer; font-weight: 600; transition: color 160ms var(--ease-apple), background-color 160ms var(--ease-apple); }
.posture-daily summary:hover { color: var(--ink); background: color-mix(in srgb, var(--surface-subtle) 55%, transparent); }
.posture-daily[open] > summary { border-bottom: 1px solid var(--line); }
.posture-daily table { width: 100%; min-width: 420px; table-layout: fixed; margin: 0; font-size: var(--type-caption); font-variant-numeric: tabular-nums; }
.posture-daily-table th:first-child { width: 28%; }
.posture-daily-table th:not(:first-child) { width: 18%; }
.posture-daily tbody th { font-weight: 560; }
.posture-daily time { white-space: nowrap; }
.posture-worklist, .posture-assets { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 9px; list-style: none; padding: 0; margin: 12px 0; }
.posture-worklist a, .posture-assets a, .coverage-links a, .check-progress { min-width: 0; color: var(--ink); text-decoration: none; }
.posture-worklist a, .posture-assets a {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  min-height: 44px;
  padding: 9px 12px;
  border: 1px solid var(--line);
  border-radius: 11px;
  color: var(--secondary);
  background: color-mix(in srgb, var(--surface-subtle) 65%, transparent);
  font-size: var(--type-caption);
  transition: transform 180ms var(--ease-apple), border-color 180ms var(--ease-apple), background-color 180ms var(--ease-apple), color 180ms var(--ease-apple);
}
.posture-worklist strong, .posture-assets strong, .coverage-links strong, .check-progress strong { color: var(--ink); font-variant-numeric: tabular-nums; font-weight: 680; overflow-wrap: anywhere; }
.posture-worklist strong.work-attention {
  color: var(--warning);
  padding: 1px 8px;
  border-radius: 999px;
  background: var(--warning-soft);
}
.posture-worklist a:hover, .posture-assets a:hover {
  transform: translateY(-1px);
  border-color: var(--spot-border);
  background: var(--accent-soft);
  color: var(--ink);
}
.coverage-links a:hover, .check-progress:hover { color: var(--accent); text-decoration: underline; text-underline-offset: 3px; }
.coverage-links { display: flex; flex-wrap: wrap; gap: 6px 16px; padding-top: 10px; border-top: 1px solid var(--line); }
.coverage-links a { display: inline-flex; align-items: center; min-height: 32px; gap: 6px; font-size: var(--type-caption); color: var(--secondary); }
.check-progress + .coverage-links { margin-top: 10px; }
.check-progress { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: center; gap: 6px 10px; min-height: 42px; font-size: var(--type-caption); color: var(--secondary); }
.check-track { display: block; grid-column: 1 / -1; height: 6px; overflow: hidden; border-radius: 999px; background: var(--line); }
.check-track i {
  display: block;
  height: 100%;
  border-radius: inherit;
  background: linear-gradient(90deg, var(--primary), var(--teal));
  transition: width 600ms var(--ease-apple);
}
@container (max-width: 960px) {
  .posture-kpis, .coverage-metrics { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@container (max-width: 720px) {
  .posture-trends, .posture-summary { grid-template-columns: minmax(0, 1fr); }
}
@container (max-width: 580px) {
  .posture-title-line { display: grid; gap: 5px; }
  .posture-status-chip { font-size: 12px; }
  .posture-updated-stamp { display: block; }
  .posture-kpis { gap: 10px; }
  .posture-kpi { padding: 14px; gap: 6px; }
  .kpi-label { gap: 5px; font-size: 13px; }
  .kpi-jump { display: none; }
  .posture-kpi small { font-size: 12px; }
  .kpi-spark { min-width: 0; max-width: 65%; }
  .posture-actions { width: 100%; justify-content: space-between; }
}
@container (max-width: 360px) {
  .posture-worklist, .coverage-metrics { grid-template-columns: minmax(0, 1fr); }
}
</style>

<style>
:root[data-theme="light"] .security-posture .posture-period [aria-pressed="true"] {
  color: var(--accent);
  background: #ffffff;
  box-shadow: 0 2px 6px rgba(15, 23, 42, 0.1);
}
</style>
