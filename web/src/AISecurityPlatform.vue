<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { ApiError, describeError, downloadFile, formatDate, request, workspacePath, type Workspace } from './api'
import Icon from './Icon.vue'
import SecurityPostureExplorer from './SecurityPostureExplorer.vue'
import SecurityNetworkOperations from './SecurityNetworkOperations.vue'
import { showToast } from './toast'
import { useAnimatedNumber } from './useVisualEffects'
import { scenarioContextHref } from './scenario-context'
import './workbench-heading.css'
import './ai-security.css'

const props = defineProps<{ workspace: Workspace; initialTab?:string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
interface Platform { generatedAt:string; counts:Record<string,number>; truncated:boolean; coverage?:string[] }
const base = workspacePath(props.workspace.slug) + '/security-platform'
const home = '#/' + encodeURIComponent(props.workspace.slug)
const data = ref<Platform | null>(null)
const loading = ref(true), exporting = ref(false), error = ref('')
const views = [
  { id: 'risks', label: '资产风险' },
  { id: 'network', label: '网络与业务关联' },
  { id: 'changes', label: '变更影响与复核' },
  { id: 'snapshots', label: '冻结与导出' },
] as const
const tab = computed(() => views.find(view => view.id === props.initialTab)?.id ?? 'risks')
function selectTab(id: typeof views[number]['id']) {
  if (id !== tab.value) window.location.hash = scenarioContextHref(props.workspace.slug, 'security-platform?tab=' + id)
}
const controller = new AbortController()
let generation = 0
const coverageMetrics = [
  { key: 'assets', label: '资产', icon: 'assets', tone: 'blue' },
  { key: 'classifiedAssets', label: '已分类', icon: 'classification', tone: 'violet' },
  { key: 'activities', label: '处理活动', icon: 'activities', tone: 'teal' },
  { key: 'activeSources', label: '有效来源', icon: 'integrations', tone: 'emerald' },
  { key: 'openFindings', label: '未关闭发现', icon: 'shield', tone: 'alert' },
] as const

const animAssets = useAnimatedNumber(computed(() => data.value?.counts.assets ?? 0))
const animClassified = useAnimatedNumber(computed(() => data.value?.counts.classifiedAssets ?? 0))
const animActivities = useAnimatedNumber(computed(() => data.value?.counts.activities ?? 0))
const animSources = useAnimatedNumber(computed(() => data.value?.counts.activeSources ?? 0))
const animFindings = useAnimatedNumber(computed(() => data.value?.counts.openFindings ?? 0))

const animatedCounts = computed<Record<string, number>>(() => ({
  assets: animAssets.value,
  classifiedAssets: animClassified.value,
  activities: animActivities.value,
  activeSources: animSources.value,
  openFindings: animFindings.value,
}))
const coverageLabels: Record<string, string> = {
  postgresql: 'PostgreSQL',
  mysql: 'MySQL',
  mongodb: 'MongoDB',
  clickhouse: 'ClickHouse',
  api_runtime: 'API 运行时',
  files: '文件采集',
  endpoints: '端侧采集',
}
function coverageLabel(item: string) {
  return coverageLabels[item] ?? item
}
function handleError(cause:unknown) {
  if (controller.signal.aborted) return
  if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
  error.value = cause instanceof ApiError && cause.status === 409 ? '记录已被其他成员更新，请刷新后核对最新版本再提交。' : describeError(cause)
}
async function load() {
  const current = ++generation
  loading.value = true; error.value = ''
  try { const result=await request<Platform>(base,{signal:controller.signal});if(current===generation)data.value=result }
  catch(cause) { if(current===generation)handleError(cause) }
  finally { if(current===generation)loading.value = false }
}
async function exportPlatform() {
  if (exporting.value) return
  exporting.value = true
  error.value = ''
  try {
    await downloadFile(base + '/export', 'scarlet-security-platform.json', controller.signal)
    showToast({ title: '已导出当前数据风险态势汇总 JSON', tone: 'success' })
  } catch (cause) {
    handleError(cause)
  } finally {
    exporting.value = false
  }
}
onMounted(load)
onUnmounted(() => controller.abort())
</script>

<template>
  <section class="ai-security-workspace security-platform-workspace">
    <header class="workbench-masthead">
      <div>
        <h1>数据风险与证据</h1>
        <p>集中核对资产风险暴露、网络与业务关联、变更影响及冻结证据快照。</p>
      </div>
      <div class="page-actions">
        <button class="button button-secondary" type="button" :disabled="exporting || loading" @click="exportPlatform">
          <Icon name="download"/>{{ exporting ? '正在导出…' : '导出实时态势' }}
        </button>
        <a class="button button-secondary" :href="home + '/ai-security'"><Icon name="shield"/>AI 运行时安全</a>
      </div>
    </header>
    <nav class="workspace-tabs ai-security-tabs security-platform-nav" aria-label="数据风险与证据">
      <button
        v-for="view in views"
        :key="view.id"
        type="button"
        :aria-pressed="tab === view.id"
        aria-controls="security-platform-view"
        @click="selectTab(view.id)"
      >{{ view.label }}</button>
    </nav>
    <details v-if="tab === 'risks'" class="panel security-platform-summary" open :aria-busy="loading">
      <summary>
        <strong>工作区风险与覆盖汇总</strong>
        <span v-if="data">汇总时间 <time :datetime="data.generatedAt">{{ formatDate(data.generatedAt) }}</time></span>
      </summary>
      <div class="security-platform-summary-body">
        <p v-if="error" class="message message-error" role="alert">{{ error }}{{ data ? ' 当前显示上次成功读取的汇总。' : '' }}</p>
        <p v-if="loading && !data" class="message" role="status">正在读取数据风险与来源汇总…</p>
        <p v-else-if="!data && !error" class="message">尚未取得来源汇总。</p>
        <dl v-if="data" class="security-platform-metrics" aria-label="工作区安全能力汇总">
          <div
            v-for="metric in coverageMetrics"
            :key="metric.key"
            class="panel glass-spotlight"
            :data-tone="metric.tone"
            :data-elevated="metric.key === 'openFindings' && (data.counts.openFindings ?? 0) > 0 ? 'true' : undefined"
          >
            <dt>
              <span class="platform-metric-icon"><Icon :name="metric.icon" /></span>
              <span class="platform-metric-label">{{ metric.label }}</span>
            </dt>
            <dd>{{ data.counts[metric.key] !== undefined ? (animatedCounts[metric.key] ?? 0).toLocaleString('zh-CN') : '未汇总' }}</dd>
          </div>
        </dl>
        <div class="security-platform-summary-footer">
          <ul v-if="data?.coverage?.length" class="security-platform-coverage" aria-label="本次汇总的来源与覆盖说明">
            <li v-for="item in data.coverage" :key="item">{{ coverageLabel(item) }}</li>
          </ul>
          <button class="button button-secondary" type="button" :disabled="loading" @click="load">{{ loading ? '正在刷新汇总…' : '刷新汇总' }}</button>
        </div>
      </div>
    </details>
    <div id="security-platform-view" class="security-platform-view">
      <KeepAlive>
        <SecurityPostureExplorer v-if="tab === 'risks'" :workspace="workspace" @session-expired="emit('sessionExpired')" />
        <SecurityNetworkOperations v-else :workspace="workspace" :tab="tab" @session-expired="emit('sessionExpired')" @select-tab="selectTab" @changed="load" />
      </KeepAlive>
    </div>
  </section>
</template>

<style scoped>
.security-platform-workspace { gap: 16px; min-width: 0; }
.security-platform-summary > summary {
  display: flex;
  align-items: center;
  gap: 10px;
  min-height: 44px;
  padding: 12px 18px;
  cursor: pointer;
  transition: color 150ms var(--ease-apple), background-color 150ms var(--ease-apple);
}
.security-platform-summary > summary:hover {
  background: color-mix(in srgb, var(--surface-subtle) 58%, transparent);
}
.security-platform-summary[open] > summary {
  border-bottom: 1px solid color-mix(in srgb, var(--line) 72%, transparent);
}
.security-platform-summary > summary > span { flex: 1; color: var(--secondary); font-size: var(--type-meta); font-variant-numeric: tabular-nums; }
.security-platform-summary-body { display: grid; gap: 14px; padding: 14px 18px 18px; min-width: 0; }
.security-platform-summary-footer {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 10px 14px;
}
.security-platform-coverage {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin: 0;
  padding: 0;
  list-style: none;
  color: var(--secondary);
}
.security-platform-coverage > li {
  display: inline-flex;
  align-items: center;
  min-height: 28px;
  padding: 3px 11px;
  border-radius: 999px;
  border: 1px solid var(--card-border);
  background: color-mix(in srgb, var(--surface-subtle) 78%, var(--surface-solid));
  font-size: var(--type-caption);
  font-weight: 560;
  color: var(--secondary);
}
.security-platform-view { min-width: 0; }
.security-platform-metrics { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 172px), 1fr)); gap: 14px; margin: 0; }
.security-platform-metrics > div {
  --metric-tone: var(--accent);
  position: relative;
  overflow: hidden;
  min-width: 0;
  margin: 0;
  padding: 16px 18px;
  background:
    linear-gradient(90deg, color-mix(in srgb, var(--metric-tone) 80%, transparent), transparent 76%) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    radial-gradient(ellipse 88% 72% at 100% 0%, color-mix(in srgb, var(--metric-tone) 12%, transparent), transparent 64%),
    var(--surface-solid);
  transition: transform 200ms var(--ease-apple), border-color 200ms var(--ease-apple), box-shadow 200ms var(--ease-apple);
}
.security-platform-metrics > div:hover {
  transform: translateY(-2px);
  border-color: color-mix(in srgb, var(--metric-tone) 38%, var(--card-border));
  box-shadow: var(--card-specular), var(--card-shadow-hover);
}
.security-platform-metrics > div[data-tone="violet"] { --metric-tone: var(--violet); }
.security-platform-metrics > div[data-tone="teal"] { --metric-tone: var(--teal); }
.security-platform-metrics > div[data-tone="emerald"] { --metric-tone: var(--state-good); }
.security-platform-metrics > div[data-tone="alert"] { --metric-tone: var(--secondary); }
.security-platform-metrics > div[data-elevated="true"] {
  --metric-tone: var(--coral);
  border-color: color-mix(in srgb, var(--coral) 34%, var(--card-border));
}
.security-platform-metrics dt { display: flex; align-items: center; gap: 10px; color: var(--secondary); font-size: 13px; font-weight: 560; }
.platform-metric-icon {
  flex: none;
  display: inline-grid;
  place-items: center;
  width: 34px;
  height: 34px;
  border-radius: 10px;
  border: 1px solid color-mix(in srgb, var(--metric-tone) 26%, transparent);
  background: color-mix(in srgb, var(--metric-tone) 14%, transparent);
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.08);
}
.platform-metric-icon > .icon { flex: none; width: 17px; height: 17px; color: var(--metric-tone); }
.security-platform-metrics dd {
  margin: 10px 0 0;
  font-size: 28px;
  font-weight: 700;
  letter-spacing: -0.025em;
  line-height: 1.18;
  font-variant-numeric: tabular-nums;
  color: var(--ink);
}
.security-platform-metrics > div[data-elevated="true"] dd { color: var(--state-bad); }
@media (max-width: 560px) {
  .security-platform-metrics { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; }
  .security-platform-metrics > div:last-child { grid-column: 1 / -1; }
  .security-platform-metrics > div { padding: 12px; }
  .security-platform-summary > summary { flex-wrap: wrap; }
  .security-platform-summary > summary > span { flex: 1 1 120px; }
}
@media (prefers-reduced-motion: reduce) { .security-platform-metrics > div:hover { transform: none; } }
</style>
