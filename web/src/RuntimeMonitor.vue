<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { ApiError, describeError, formatDate, request } from './api'

interface Counts {
  requests: number
  responses4xx: number
  responses5xx: number
}

interface Monitor {
  hours: number
  startAt: string
  endAt: string
  totals: Counts
  points: (Counts & { at: string })[]
  topRoutes: (Counts & { method: string; route: string })[]
  topRoutesPartial?: boolean
}

const props = defineProps<{ apiPath: string; auditHref: string; sources: { id: number; name: string; service: string }[]; refresh: number }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const hours = ref(1)
const sourceId = ref('')
const data = ref<Monitor | null>(null)
const loading = ref(false)
const error = ref('')
let pending: AbortController | undefined
const series = [
  { key: 'requests', label: '观测请求', tone: 'requests' },
  { key: 'responses4xx', label: 'HTTP 4xx', tone: 'client' },
  { key: 'responses5xx', label: 'HTTP 5xx', tone: 'server' },
] as const
const selectedSource = computed(() => props.sources.find(source => String(source.id) === sourceId.value))
const statusMaximum = computed(() => Math.max(1, data.value?.totals.requests ?? 1))
const maximum = computed(() => Math.max(1, ...(data.value?.points.map(point => point.requests) ?? [])))
const lines = computed(() => {
  const points = data.value?.points ?? []
  return series.map(item => ({
    ...item,
    points: points.map((point, index) => {
      const x = points.length === 1 ? 320 : index / (points.length - 1) * 640
      const y = 145 - point[item.key] / maximum.value * 135
      return `${x},${y}`
    }).join(' '),
  }))
})

async function load() {
  pending?.abort()
  const operation = new AbortController()
  pending = operation
  loading.value = true
  error.value = ''
  data.value = null
  const query = new URLSearchParams({ hours: String(hours.value) })
  if (sourceId.value) query.set('sourceId', sourceId.value)
  try {
    const updated = await request<Monitor>(props.apiPath + '/monitor?' + query, { signal: operation.signal })
    if (!operation.signal.aborted) data.value = updated
  } catch (failure) {
    if (operation.signal.aborted) return
    if (failure instanceof ApiError && failure.status === 401) emit('sessionExpired')
    else error.value = describeError(failure)
  } finally {
    if (!operation.signal.aborted) loading.value = false
  }
}

watch([hours, sourceId, () => props.refresh], () => { void load() }, { immediate: true })
onBeforeUnmount(() => pending?.abort())
</script>

<template>
  <section class="panel api-panel runtime-monitor" aria-labelledby="runtime-monitor-title" :aria-busy="loading">
    <div class="api-panel-heading">
      <div>
        <h2 id="runtime-monitor-title">API 流量监测</h2>
        <p>按时间和来源汇总实际观测。多处接入可能重复观测同一次请求。</p>
      </div>
      <div class="page-actions">
        <a class="button button-secondary" :href="auditHref">查看请求审计</a>
        <button type="button" class="button button-secondary" :disabled="loading" @click="load">刷新监测</button>
      </div>
    </div>
    <div class="runtime-monitor-filters">
      <div class="field">
        <label for="runtime-monitor-hours">监测范围</label>
        <select id="runtime-monitor-hours" v-model.number="hours">
          <option :value="1">最近 1 小时</option><option :value="6">最近 6 小时</option><option :value="24">最近 24 小时</option>
        </select>
      </div>
      <div class="field">
        <label for="runtime-monitor-source">监测来源</label>
        <select id="runtime-monitor-source" v-model="sourceId">
          <option value="">全部来源</option>
          <option v-for="source in sources" :key="source.id" :value="String(source.id)">{{ source.name }} · {{ source.service }}</option>
        </select>
      </div>
    </div>
    <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
    <p v-else-if="loading" class="empty-state" role="status">正在读取监测数据…</p>
    <template v-else-if="data">
      <dl class="report-counts runtime-monitor-counts" aria-label="所选时段请求统计">
        <div v-for="item in series" :key="item.key" class="glass-spotlight" :data-tone="item.tone"><dt>{{ item.label }}</dt><dd>{{ data.totals[item.key].toLocaleString('zh-CN') }}</dd></div>
      </dl>
      <p class="runtime-monitor-period">
        <time :datetime="data.startAt">{{ formatDate(data.startAt) }}</time>
        至 <time :datetime="data.endAt">{{ formatDate(data.endAt) }}</time>
      </p>
      <div class="runtime-monitor-workbench"><div class="runtime-monitor-main"><template v-if="data.totals.requests && data.points.length">
        <figure class="runtime-monitor-chart">
          <figcaption>请求趋势</figcaption>
          <ul aria-label="图例">
            <li v-for="item in series" :key="item.key"><span :data-series="item.tone"></span>{{ item.label }}</li>
          </ul>
          <div class="runtime-monitor-plot" aria-hidden="true">
            <div class="runtime-monitor-axis"><span>{{ maximum.toLocaleString('zh-CN') }}</span><span>0</span></div>
            <svg viewBox="0 0 640 155" preserveAspectRatio="none">
              <path d="M0 10h640M0 77.5h640M0 145h640" class="runtime-chart-grid" vector-effect="non-scaling-stroke" />
              <polyline v-for="line in lines" :key="line.key" :points="line.points" :data-series="line.tone" vector-effect="non-scaling-stroke" />
            </svg>
          </div>
        </figure>
        <details class="runtime-monitor-details">
          <summary>查看分时数据</summary>
          <div class="table-scroll" role="region" aria-label="分时请求统计" tabindex="0">
            <table class="data-table runtime-monitor-table">
              <thead><tr><th scope="col">时间区间起点</th><th scope="col" class="table-number">观测请求</th><th scope="col" class="table-number">HTTP 4xx</th><th scope="col" class="table-number">HTTP 5xx</th></tr></thead>
              <tbody>
                <tr v-for="point in data.points" :key="point.at">
                  <th scope="row" class="table-mono"><time :datetime="point.at">{{ formatDate(point.at) }}</time></th>
                  <td class="table-number">{{ point.requests.toLocaleString('zh-CN') }}</td><td class="table-number">{{ point.responses4xx.toLocaleString('zh-CN') }}</td><td class="table-number">{{ point.responses5xx.toLocaleString('zh-CN') }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </details>
      </template>
      <p v-else class="empty-state">所选时段暂无请求观测。</p>
      <template v-if="data.topRoutes.length">
        <h3 id="runtime-monitor-top">请求较多的路由</h3>
        <p v-if="data.topRoutesPartial" class="runtime-monitor-period">按仍在保留范围内的请求记录汇总路由。</p>
        <div class="api-table-frame table-scroll" role="region" aria-labelledby="runtime-monitor-top" tabindex="0">
          <table class="api-table runtime-top-routes-table" role="table">
            <thead role="rowgroup"><tr role="row">
              <th scope="col" role="columnheader">路由模板</th><th scope="col" role="columnheader" class="table-number">观测请求</th>
              <th scope="col" role="columnheader" class="table-number">HTTP 4xx</th><th scope="col" role="columnheader" class="table-number">HTTP 5xx</th>
            </tr></thead>
            <tbody role="rowgroup">
              <tr v-for="route in data.topRoutes" :key="route.method + ' ' + route.route" role="row">
                <th scope="row" role="rowheader"><span class="api-endpoint"><span class="api-method mono" :data-method="route.method.toUpperCase()">{{ route.method.toUpperCase() }}</span><code class="api-path mono">{{ route.route }}</code></span></th>
                <td role="cell" class="table-number"><span class="api-cell-label" aria-hidden="true">观测请求</span>{{ route.requests.toLocaleString('zh-CN') }}</td>
                <td role="cell" class="table-number"><span class="api-cell-label" aria-hidden="true">HTTP 4xx</span>{{ route.responses4xx.toLocaleString('zh-CN') }}</td>
                <td role="cell" class="table-number"><span class="api-cell-label" aria-hidden="true">HTTP 5xx</span>{{ route.responses5xx.toLocaleString('zh-CN') }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </template></div><aside class="runtime-monitor-context"><h3>所选来源与观测范围</h3><dl><div><dt>来源</dt><dd>{{ selectedSource ? selectedSource.name : '全部已接入来源' }}</dd></div><div><dt>服务</dt><dd>{{ selectedSource?.service || '按来源分别采集' }}</dd></div><div><dt>采集窗口</dt><dd>最近 {{ data.hours }} 小时</dd></div><div><dt>截至</dt><dd>{{ formatDate(data.endAt) }}</dd></div></dl><h3>HTTP 状态分布</h3><p class="runtime-status-note">按实际来源内计数，非去重用户请求。</p><div v-for="item in series.slice(1)" :key="item.key" class="runtime-status-bar"><div><span>{{ item.label }}</span><strong>{{ data.totals[item.key].toLocaleString('zh-CN') }}</strong></div><span><i :data-series="item.tone" :style="{width: Math.min(100,data.totals[item.key] / statusMaximum * 100) + '%'}"></i></span></div><p class="runtime-monitor-gap">多处接入可能重复观测。4xx / 5xx 是响应状态，不能单独证明存在漏洞。详细字段与采集缺口请在请求审计中核对。</p><a class="button button-secondary" :href="auditHref">查看调查链路</a></aside></div>
    </template>
  </section>
</template>

<style scoped>
.runtime-monitor-filters { display: grid; grid-template-columns: minmax(140px, 0.7fr) minmax(0, 1fr); gap: 12px; margin: 14px 0 12px; }
.runtime-monitor-filters .field { min-width: 0; margin: 0; }
.runtime-monitor-counts { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 12px; border: 0; background: transparent; margin-top: 16px; }
.runtime-monitor-counts div {
  position: relative;
  overflow: hidden;
  padding: 15px 18px;
  border: 1px solid var(--card-border);
  border-radius: 14px;
  background:
    linear-gradient(90deg, var(--accent), color-mix(in srgb, var(--accent) 26%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    var(--surface-solid);
  box-shadow: var(--card-specular), var(--card-shadow);
  transition: transform 180ms var(--ease-apple), border-color 180ms var(--ease-apple);
}
.runtime-monitor-counts div:hover { transform: translateY(-2px); border-color: var(--spot-border); box-shadow: var(--card-specular), var(--card-shadow-hover); }
.runtime-monitor-counts div[data-tone="client"] { background: linear-gradient(90deg, var(--teal), color-mix(in srgb, var(--teal) 26%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat, var(--surface-solid); }
.runtime-monitor-counts div[data-tone="server"] { background: linear-gradient(90deg, var(--coral), color-mix(in srgb, var(--coral) 26%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat, var(--surface-solid); }
.runtime-monitor-counts dt { font-size: var(--type-caption); font-weight: 560; color: var(--secondary); }
.runtime-monitor-counts dd { font-size: var(--type-metric); font-weight: 700; letter-spacing: -0.025em; margin: 6px 0 0; color: var(--ink); font-variant-numeric: tabular-nums; }
.runtime-monitor-counts div[data-tone="client"] dd { color: var(--teal); }
.runtime-monitor-counts div[data-tone="server"] dd { color: var(--coral); }
.runtime-monitor-period { margin: 10px 0; color: var(--secondary); font-size: var(--type-caption); }
.runtime-monitor-workbench { display: grid; grid-template-columns: minmax(0, 1fr) 296px; gap: 16px; align-items: start; margin-top: 16px; }
.runtime-monitor-main { min-width: 0; }
.runtime-monitor-context { position: sticky; top: var(--sticky-offset, 76px); max-height: calc(100dvh - var(--sticky-offset, 76px) - 16px); overflow-y: auto; padding: 18px; border: 1px solid var(--card-border); border-radius: 14px; background: color-mix(in srgb, var(--surface-subtle) 60%, var(--surface-solid)); box-shadow: var(--card-specular); font-size: var(--type-caption); line-height: 1.7; }
.runtime-monitor-context h3 { font-size: var(--type-card-title); margin: 0 0 14px; }
.runtime-monitor-context dl { display: grid; gap: 12px; margin: 0 0 20px; }
.runtime-monitor-context dl > div { display: grid; grid-template-columns: 64px minmax(0, 1fr); gap: 10px; }
.runtime-monitor-context dt { color: var(--secondary); }
.runtime-monitor-context dd { margin: 0; overflow-wrap: anywhere; }
.runtime-status-note { font-size: var(--type-caption); color: var(--secondary); margin: 0 0 14px; }
.runtime-status-bar { margin: 14px 0; }
.runtime-status-bar > div { display: flex; align-items: center; justify-content: space-between; margin-bottom: 6px; font-variant-numeric: tabular-nums; }
.runtime-status-bar > span { height: 8px; border-radius: 999px; background: color-mix(in srgb, var(--line) 55%, var(--surface-subtle)); display: block; overflow: hidden; }
.runtime-status-bar i { display: block; height: 100%; min-width: 0; background: var(--violet); border-radius: 999px; }
.runtime-status-bar i[data-series="client"] { background: var(--teal); }
.runtime-status-bar i[data-series="server"] { background: var(--coral); }
.runtime-monitor-gap { padding-top: 16px; border-top: 1px solid var(--line); font-size: var(--type-caption); color: var(--secondary); margin-top: 20px; max-width: 65ch; }
.runtime-monitor-context .button { width: 100%; font-size: var(--type-meta); margin-top: 14px; }
.runtime-monitor-chart { margin: 0 0 14px; padding: 18px 20px; border: 1px solid var(--card-border); border-radius: 14px; background: var(--surface-solid); box-shadow: var(--card-specular), var(--card-shadow); }
.runtime-monitor-chart figcaption, .runtime-monitor-details summary { font-weight: 700; }
.runtime-monitor-chart figcaption { font-size: 14px; }
.runtime-monitor-chart ul { display: flex; flex-wrap: wrap; gap: 6px 16px; margin: 8px 0; padding: 0; list-style: none; }
.runtime-monitor-chart li { display: flex; align-items: center; gap: 6px; color: var(--secondary); font-size: var(--type-caption); }
.runtime-monitor-chart li span { width: 12px; height: 3px; border-radius: 2px; background: var(--series-ink); }
.runtime-monitor-chart [data-series="requests"] { --series-ink: var(--accent); }
.runtime-monitor-chart [data-series="client"] { --series-ink: var(--teal); }
.runtime-monitor-chart [data-series="server"] { --series-ink: var(--coral); }
.runtime-monitor-plot { display: grid; grid-template-columns: auto minmax(0, 1fr); align-items: stretch; gap: 8px; }
.runtime-monitor-axis { display: flex; flex-direction: column; justify-content: space-between; color: var(--secondary); font-size: var(--type-caption); font-variant-numeric: tabular-nums; }
.runtime-monitor-chart svg { display: block; width: 100%; height: 200px; overflow: visible; }
.runtime-monitor-chart polyline { fill: none; stroke: var(--series-ink); stroke-width: 2.3; stroke-linejoin: round; stroke-linecap: round; filter: drop-shadow(0 3px 6px color-mix(in srgb, var(--series-ink) 40%, transparent)); }
.runtime-chart-grid { fill: none; stroke: color-mix(in srgb, var(--line) 80%, transparent); stroke-dasharray: 4 4; stroke-width: 1; }
.runtime-monitor-details { margin: 10px 0 16px; padding: 10px 14px; border: 1px solid var(--line); border-radius: 12px; background: color-mix(in srgb, var(--surface-subtle) 48%, var(--surface-solid)); }
.runtime-monitor-details summary { color: var(--accent); font-size: var(--type-meta); cursor: pointer; }
.runtime-monitor-details[open] > summary { margin-bottom: 10px; padding-bottom: 8px; border-bottom: 1px solid var(--line); }
.runtime-monitor-table { min-width: 27rem; table-layout: fixed; }
.runtime-monitor-table thead th:nth-child(1) { width: 40%; }
.runtime-monitor-table thead th:nth-child(2) { width: 20%; }
.runtime-monitor-table thead th:nth-child(3) { width: 20%; }
.runtime-monitor-table thead th:nth-child(4) { width: 20%; }
.runtime-monitor h3 { margin: 14px 0 8px; }
.runtime-monitor .api-table { min-width: 600px; font-size: var(--type-meta); }
.runtime-top-routes-table thead th:nth-child(1) { width: 52%; }
.runtime-top-routes-table thead th:nth-child(2) { width: 16%; }
.runtime-top-routes-table thead th:nth-child(3) { width: 16%; }
.runtime-top-routes-table thead th:nth-child(4) { width: 16%; }
.runtime-monitor .api-table-frame { overflow: auto; }

@media (max-width: 1400px) {
  .runtime-monitor-workbench { grid-template-columns: minmax(0, 1fr) 250px; }
}
@media (max-width: 1099px) {
  .runtime-monitor-workbench { grid-template-columns: minmax(0, 1fr); }
  .runtime-monitor-context { position: static; max-height: none; overflow: visible; }
}
@media (max-width: 43.99rem) {
  .runtime-monitor-filters { grid-template-columns: minmax(0, 1fr); }
  .runtime-monitor-counts { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .runtime-monitor-counts div { padding: 12px 10px; }
  .runtime-monitor .api-table { min-width: 0; }
}
</style>
