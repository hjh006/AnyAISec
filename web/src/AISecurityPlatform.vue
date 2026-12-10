<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { ApiError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import Icon from './Icon.vue'
import SecurityPostureExplorer from './SecurityPostureExplorer.vue'
import SecurityNetworkOperations from './SecurityNetworkOperations.vue'
import './ai-security.css'

const props = defineProps<{ workspace: Workspace; initialTab?:string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
interface Platform { generatedAt:string; counts:Record<string,number>; truncated:boolean; coverage?:string[] }
const base = workspacePath(props.workspace.slug) + '/security-platform'
const home = '#/' + encodeURIComponent(props.workspace.slug)
const data = ref<Platform | null>(null)
const loading = ref(true), error = ref('')
const views = [
  { id: 'risks', label: '资产风险' },
  { id: 'network', label: '网络与业务关联' },
  { id: 'changes', label: '变更影响与复核' },
  { id: 'snapshots', label: '冻结与导出' },
] as const
const tab = ref(views.find(view => view.id === props.initialTab)?.id ?? 'risks')
const controller = new AbortController()
let generation = 0
const coverageMetrics = [
  { key: 'assets', label: '资产', icon: 'assets' },
  { key: 'classifiedAssets', label: '已分类', icon: 'classification' },
  { key: 'activities', label: '处理活动', icon: 'activities' },
  { key: 'activeSources', label: '有效来源', icon: 'integrations' },
  { key: 'openFindings', label: '未关闭发现', icon: 'shield' },
] as const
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
onMounted(load)
onUnmounted(() => controller.abort())
</script>

<template>
  <section class="ai-security-workspace security-platform-workspace">
    <header class="security-platform-header">
      <h1>数据风险与证据</h1>
      <a class="button button-secondary" :href="home + '/ai-security'"><Icon name="shield"/>AI 运行时安全</a>
    </header>
    <nav class="security-platform-nav" aria-label="数据风险与证据">
      <button
        v-for="view in views"
        :key="view.id"
        type="button"
        :aria-pressed="tab === view.id"
        aria-controls="security-platform-view"
        @click="tab = view.id"
      >{{ view.label }}</button>
    </nav>
    <details v-if="tab === 'risks'" class="panel security-platform-summary" :aria-busy="loading">
      <summary>
        <strong>工作区风险与覆盖汇总</strong>
        <span v-if="data">汇总时间 <time :datetime="data.generatedAt">{{ formatDate(data.generatedAt) }}</time></span>
      </summary>
      <div class="security-platform-summary-body">
        <p v-if="error" class="message message-error" role="alert">{{ error }}{{ data ? ' 当前显示上次成功读取的汇总。' : '' }}</p>
        <p v-if="loading && !data" class="message" role="status">正在读取数据风险与来源汇总…</p>
        <p v-else-if="!data && !error" class="message">尚未取得来源汇总。</p>
        <dl v-if="data" class="security-platform-metrics" aria-label="工作区安全能力汇总">
          <div v-for="metric in coverageMetrics" :key="metric.key" class="panel">
            <dt><Icon :name="metric.icon" /> {{ metric.label }}</dt>
            <dd>{{ data.counts[metric.key] ?? '未汇总' }}</dd>
          </div>
        </dl>
        <ul v-if="data?.coverage?.length" class="security-platform-coverage" aria-label="本次汇总的来源与覆盖说明">
          <li v-for="item in data.coverage" :key="item">{{ item }}</li>
        </ul>
        <button class="button button-secondary" type="button" :disabled="loading" @click="load">{{ loading ? '正在刷新汇总…' : '刷新汇总' }}</button>
      </div>
    </details>
    <div id="security-platform-view" class="security-platform-view">
      <KeepAlive>
        <SecurityPostureExplorer v-if="tab === 'risks'" :workspace="workspace" @session-expired="emit('sessionExpired')" />
        <SecurityNetworkOperations v-else :workspace="workspace" :tab="tab" @session-expired="emit('sessionExpired')" @select-tab="tab = $event" @changed="load" />
      </KeepAlive>
    </div>
  </section>
</template>

<style scoped>
.security-platform-workspace { gap: 16px; min-width: 0; }
.security-platform-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  flex-wrap: wrap;
  gap: 10px 20px;
  padding: 4px 0;
}
.security-platform-header h1 { margin: 0; font-size: clamp(24px, 2.2vw, 34px); line-height: 1.3; }
.security-platform-header .button { min-height: 44px; }
.security-platform-nav { display: flex; flex-wrap: wrap; gap: 0 20px; border-bottom: 1px solid var(--line); }
.security-platform-nav button {
  min-height: 44px;
  padding: 8px 0;
  border: 0;
  border-bottom: 2px solid transparent;
  background: transparent;
  color: var(--secondary);
  font: inherit;
  font-weight: 600;
  cursor: pointer;
}
.security-platform-nav button:hover, .security-platform-nav button[aria-pressed="true"] { color: var(--accent); }
.security-platform-nav button[aria-pressed="true"] { border-bottom-color: var(--accent); }
.security-platform-summary > summary { min-height: 44px; padding: 10px 16px; cursor: pointer; }
.security-platform-summary > summary > span { flex: 1; color: var(--secondary); font-size: var(--type-meta); }
.security-platform-summary-body { display: grid; gap: 12px; padding: 4px 16px 16px; min-width: 0; }
.security-platform-summary-body > .button { justify-self: start; }
.security-platform-coverage { margin: 0; padding-inline-start: 1.5em; color: var(--secondary); }
.security-platform-view { min-width: 0; }
.security-platform-metrics { display: grid; grid-template-columns: repeat(5, minmax(0, 1fr)); gap: 12px; margin: 0; }
.security-platform-metrics > div { min-width: 0; margin: 0; padding: 14px 16px; }
.security-platform-metrics dt { display: flex; align-items: center; gap: 8px; color: var(--secondary); font-size: 13px; }
.security-platform-metrics dt > .icon { flex: none; width: 18px; height: 18px; color: var(--accent); }
.security-platform-metrics dd { margin: 3px 0 0; font-size: 24px; font-weight: 650; font-variant-numeric: tabular-nums; }
@media (max-width: 980px) { .security-platform-metrics { grid-template-columns: repeat(3, minmax(0, 1fr)); } }
@media (max-width: 560px) {
  .security-platform-nav { column-gap: 12px; }
  .security-platform-nav button { font-size: var(--type-meta); }
  .security-platform-metrics { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; }
  .security-platform-metrics > div { padding: 12px; }
  .security-platform-summary > summary { flex-wrap: wrap; }
  .security-platform-summary > summary > span:not(.icon) { flex: 1 1 120px; }
}
</style>
