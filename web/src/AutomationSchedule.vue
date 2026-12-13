<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, shallowRef, watch } from 'vue'
import { formatDate, type Workspace } from './api'
import { discoveryProviders } from './discovery'
import { batchMatches, planSummary, scheduleChanges, scheduleForm, scheduleStates, type BatchResult, type Plan, type ScheduledSource } from './discovery-schedule'
import { reasonLabels } from './automation-center'
import { useWorkspaceTask } from './useWorkspaceTask'

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const { read, send, run, error, notice, busy } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const owner = computed(() => props.workspace.role === 'owner')
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const endpoint = '/discovery/automation/'
const sources = shallowRef<ScheduledSource[]>([])
const after = ref<number>()
const selected = ref<number[]>([])
const sourceFilter = ref('')
const visible = computed(() => sources.value.filter(s => !sourceFilter.value || s.source.toLowerCase().includes(sourceFilter.value.toLowerCase().trim())))
const targets = computed(() => sources.value.filter(s => selected.value.includes(s.id)))
const single = computed(() => targets.value.length === 1 ? targets.value[0] : undefined)
const simulation = computed(() => !targets.value.length)
const files = computed(() => targets.value.every(item => item.provider === 'local_files'))
const form = reactive(scheduleForm())
const changes = computed(() => scheduleChanges(form, files.value))
const zones = [...new Set(['Asia/Shanghai', 'UTC', ...(Intl.supportedValuesOf?.('timeZone') || [])])]
const preview = shallowRef<BatchResult>()
const demo = shallowRef<Plan>()
const results = ref<HTMLElement>()
const confirm = ref(false)
const cancel = computed(() => preview.value?.items.some(item => item.cancelsPending) === true)
const risky = computed(() => cancel.value || form.enabled === 'off' || form.windowMode !== 'keep')
const invalidTime = computed(() => form.windowMode === 'set' && form.start === form.end)
const scheduleFields = [
  { key: 'retry', label: '失败重试', auto: '自动退避重试' },
  { key: 'ruleChanges', label: '规则更新', auto: '自动复采' },
  { key: 'fileBatches', label: '后续文件批次', auto: '自动续扫' },
] as const
const pending = computed(() => ({ targets: targets.value.map(({id, revision}) => ({ id, revision })), changes: changes.value }))
function reset() {
  preview.value = undefined
  confirm.value = false
  demo.value = undefined
}
watch([pending, form], reset, { deep: true, flush: 'sync' })
watch(selected, () => { Object.assign(form, scheduleForm()) }, { deep: true })
function selectVisible() {
  selected.value = visible.value.slice(0,50).map(s => s.id)
}
async function sourcesPage(append = false) {
  const page = await read<{items: ScheduledSource[]; hasMore: boolean; nextAfter?: number}>('/discovery/sources?limit=100' + (append && after.value ? '&after=' + after.value : ''))
  sources.value = [...(append ? sources.value : []), ...(page.items || [])]
  after.value = page.hasMore ? page.nextAfter : undefined
  if (!append) selected.value = []
}
function preset() {
  Object.assign(form, { intervalMinutes: 15, retry: 'automatic', ruleChanges: 'automatic' })
  if (files.value) Object.assign(form, { fileScan: 'incremental', fileBatches: 'automatic' })
}
function plan() {
  if (invalidTime.value) return
  return run(async () => {
    reset()
    if (simulation.value) {
      const { intervalMinutes = 15, ...schedule } = changes.value
      delete schedule.enabled
      delete schedule.clearWindow
      demo.value = await send<Plan>(endpoint + 'preview', { intervalMinutes, schedule })
    } else if (owner.value && Object.keys(changes.value).length) {
      const batch = await send<BatchResult>(endpoint + 'batch', { ...pending.value, apply: false })
      if (!batchMatches(batch, targets.value)) {
        error.value = '预览与所选来源不符，请刷新来源并重新核对。'
        return
      }
      preview.value = batch
    }
    await nextTick()
    results.value?.focus()
  })
}
function apply() {
  const batch = preview.value
  if (!owner.value || !batch?.changed || !batchMatches(batch, targets.value) || (risky.value && !confirm.value)) return
  return run(async () => {
    const request = { ...pending.value, apply: true, cancelPending: cancel.value && confirm.value }
    reset()
    const result = await send<BatchResult>(endpoint + 'batch', request)
    if (!result.applied) {
      error.value = '未确认保存结果，请刷新核对。'
      return
    }
    notice.value = '已更新 ' + result.changed + ' 个来源的采集计划。'
    await sourcesPage()
  })
}
onMounted(() => run(sourcesPage))
</script>
<template>
  <div class="ac-stack" :aria-busy="busy">
    <section class="ac-sheet">
      <header class="ac-bar">
        <div><h2>采集计划</h2><p>选择来源可批量调整。未选来源时仅模拟运行时间。</p></div>
        <div class="ac-actions">
          <input type="search" v-model="sourceFilter" aria-label="筛选已读取来源" placeholder="筛选来源名称" />
          <button type="button" class="button button-secondary" :disabled="busy" @click="run(sourcesPage)">刷新</button>
        </div>
      </header>
      <div v-if="visible.length" class="ac-scroll" tabindex="0" role="region" aria-label="采集来源与计划">
        <table class="ac-table ac-sources">
          <thead><tr><th>采集来源</th><th>任务状态</th><th>频率与允许时段</th><th>自动策略</th><th>下次启动</th></tr></thead>
          <tbody>
            <tr v-for="s in visible" :key="s.id" :class="{ 'ac-selected': selected.includes(s.id) }">
              <th scope="row"><label class="ac-check"><input v-if="owner" type="checkbox" v-model="selected" :value="s.id" :disabled="busy || (!selected.includes(s.id) && selected.length >= 50)" />
                <span>{{ s.source }}<small>{{ discoveryProviders[s.provider] || s.provider }} · v{{ s.revision }}</small></span></label>
              </th>
              <td><span class="ac-chip" :class="s.automation?.attention ? 'is-warm' : s.enabled ? 'is-good' : ''">{{ s.automation ? scheduleStates[s.automation.state] || reasonLabels[s.automation.state] || '待核对' : '未读取' }}</span>
                <small v-if="s.automation?.attention">{{ s.automation.action }}</small>
              </td>
              <td>每 {{ s.intervalMinutes }} 分钟<small>{{ planSummary(s.schedule) }}</small></td>
              <td v-if="s.schedule">{{ s.schedule.retry === 'automatic' ? '自动重试' : '定期重试' }}<small>{{ s.schedule.ruleChanges === 'automatic' ? '规则更新后复采' : '按原周期复采' }}</small>
                <small v-if="s.provider === 'local_files'">{{ s.schedule.fileScan === 'incremental' ? '增量' : '全量' }} · {{ s.schedule.fileBatches === 'automatic' ? '自动续扫' : '按周期续扫' }}</small>
              </td><td v-else>—</td>
              <td class="ac-time">{{ s.enabled && (s.automation?.nextStart || s.nextRunAt) ? formatDate(s.automation?.nextStart || s.nextRunAt) : '—' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p v-else-if="!error" class="ac-empty" role="status">{{ busy ? '正在读取来源…' : '当前范围没有可用来源。' }}</p>
      <footer class="ac-foot">
        <div class="ac-actions" v-if="owner">
          <span>已选 {{ selected.length }} / 50</span>
          <button type="button" class="ac-link" :disabled="busy || !visible.length" @click="selectVisible">{{ visible.length > 50 ? '选择前 50 项' : '选择当前列表' }}</button>
          <button type="button" class="ac-link" :disabled="busy || simulation" @click="selected = []">清空选择</button>
        </div>
        <span v-else>可模拟计划，实际变更请联系负责人。</span>
        <button type="button" v-if="after" class="ac-link" :disabled="busy" @click="run(() => sourcesPage(true))">加载更多来源</button>
        <a class="ac-link" :href="home + 'discovery'">管理来源与规则</a>
      </footer>
    </section>
    <p v-if="notice" role="status" class="message message-success">{{ notice }}</p>
    <form class="ac-sheet ac-form ac-pad" @submit.prevent="plan">
      <fieldset :disabled="busy">
        <div class="ac-row">
          <h2>{{ simulation ? '模拟采集时间' : single ? '调整 ' + single.source : '调整 ' + selected.length + ' 个来源' }}</h2>
          <div class="ac-actions"><button type="button" class="ac-link" @click="preset">填入推荐值</button>
            <button type="button" class="ac-link" @click="Object.assign(form, scheduleForm())">重置</button>
          </div>
        </div>
        <div class="ac-fields">
          <label v-if="!simulation" class="field">任务状态<select v-model="form.enabled">
            <option value="">保持原状态</option><option value="on">启用</option><option value="off">暂停</option>
          </select></label>
          <label class="field">采集间隔（分钟）<input type="number" v-model.number="form.intervalMinutes" min="1" max="1440" :placeholder="simulation ? '默认 15' : '保持原间隔'" /></label>
          <label class="field">允许启动时段<select v-model="form.windowMode">
            <option value="keep">{{ simulation ? '全天' : '保持原时段' }}</option><option value="set">指定时段</option><option v-if="!simulation" value="clear">清除限制，改为全天</option>
          </select></label>
        </div>
        <div v-if="form.windowMode === 'set'" class="ac-fields">
          <label class="field">时区<select v-model="form.timeZone"><option v-for="zone in zones" :key="zone" :value="zone">{{ zone }}</option></select></label>
          <label class="field">开始<input type="time" v-model="form.start" required /></label>
          <label class="field">结束（不含）<input type="time" v-model="form.end" required :aria-invalid="invalidTime" /></label>
        </div>
        <p v-if="invalidTime" role="alert" class="ac-warning">起止时间不能相同。如需全天采集，请清除时段限制。</p>
        <div class="ac-fields">
          <label v-for="field in scheduleFields.filter(field => files || field.key !== 'fileBatches')" :key="field.key" class="field">{{ field.label }}
            <select v-model="form[field.key]"><option value="">{{ simulation ? '默认自动' : '保持原设置' }}</option><option value="automatic">{{ field.auto }}</option><option value="interval">按原周期</option></select>
          </label>
          <label v-if="files" class="field">文件扫描方式<select v-model="form.fileScan"><option value="">{{ simulation ? '默认增量' : '保持原设置' }}</option><option value="incremental">仅扫描变化</option><option value="full">全量扫描</option></select></label>
        </div>
        <p class="ac-note">推荐每 15 分钟采集，按需自动重试并在规则更新后复采。{{ !files ? '仅选中文件来源时可调整文件批次与扫描方式。' : '' }}</p>
        <div class="ac-actions">
          <button type="submit" class="button button-primary" :disabled="invalidTime || (!simulation && !Object.keys(changes).length)">{{ simulation ? '模拟运行' : '预览变更' }}</button>
          <span class="ac-meta">{{ simulation ? '不会创建任务' : '仅修改指定的选项' }}</span>
        </div>
      </fieldset>
    </form>
    <p v-if="error" role="alert" class="message message-error">{{ error }}</p>
    <section v-if="demo || preview" class="ac-sheet ac-pad ac-review" tabindex="-1" ref="results" aria-label="采集计划预览">
      <template v-if="demo">
        <h2>未来 {{ demo.starts.length }} 次启动 · 北京时间</h2>
        <ol class="ac-timeline"><li v-for="start in demo.starts" :key="start">{{ formatDate(start) }}</li></ol>
        <p>新鲜度要求为 {{ demo.freshnessMinutes }} 分钟，首次重试预计在 {{ formatDate(demo.firstRetryAt) }}。</p>
        <p v-if="demo.windowMayExceedFreshness" class="ac-warning">允许时段可能导致结果过期，请扩大时段或调整采集频率。</p>
      </template>
      <template v-else-if="preview">
        <h2>将修改 {{ preview.changed }} 个来源</h2>
        <div class="ac-scroll" tabindex="0" role="region" aria-label="分来源变更影响">
          <table class="ac-table">
            <thead><tr><th>采集来源</th><th>变更后计划</th><th>预计下次启动</th><th>影响</th></tr></thead>
            <tbody><tr v-for="row in preview.items" :key="row.id">
              <th scope="row">{{ targets.find(item => item.id === row.id)?.source }}</th>
              <td>{{ row.enabled ? '每 ' + row.plan.intervalMinutes + ' 分钟' : '暂停' }}<small>{{ planSummary(row.plan.schedule) }}</small></td>
              <td class="ac-time">{{ row.plan.starts[0] ? formatDate(row.plan.starts[0]) : '—' }}</td>
              <td>{{ row.restartsCycle ? '重排计划' : row.changed ? '更新计划' : '无变化' }}<small v-if="row.cancelsPending" class="ac-warn">取消未完成批次</small><small v-if="row.plan.windowMayExceedFreshness" class="ac-warn">结果可能过期</small></td>
            </tr></tbody>
          </table>
        </div>
        <label v-if="risky && preview.changed" class="ac-check"><input type="checkbox" v-model="confirm" />我已核对授权范围和时段，确认本次变更{{ cancel ? '将取消未完成的批次' : '' }}。</label>
        <div class="ac-actions">
          <button type="button" class="button button-primary" :disabled="busy || !preview.changed || (risky && !confirm)" @click="apply">确认更新计划</button>
          <button type="button" class="ac-link" :disabled="busy" @click="reset">取消</button>
        </div>
      </template>
    </section>
  </div>
</template>
