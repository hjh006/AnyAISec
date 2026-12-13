<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, watch } from 'vue'
import { formatDate, type Workspace } from './api'
import { decisions, kinds, outcomes, reasonNames, resultCategories, resultSummary, stages, validPage, type StructuredPage } from './structured-results'
import { resultKinds } from './market-review'
import { useWorkspaceTask } from './useWorkspaceTask'
import './automation-center.css'

const props = defineProps<{workspace: Workspace; kind?: string}>()
const emit = defineEmits<{sessionExpired: []}>()
const { busy, error, notice, run, read, send } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const owner = computed(() => props.workspace.role === 'owner')
const endpoint = '/ai-gateway/results'
const filter = ref('')
const decision = ref('')
const search = ref('')
const page = shallowRef<StructuredPage>()
const cursor = ref(0)
const history = ref<number[]>([])
const retention = ref(0)
const editing = ref(false)
const days = ref(0)
const confirmed = ref(false)
const selected = ref(0)
const visible = computed(() => page.value?.items.filter(({result}) =>
  (!filter.value || result.kind === filter.value) && (!decision.value || result.decision === decision.value) &&
  result.eventId.toLowerCase().includes(search.value.trim().toLowerCase())) || [])
const pageSummary = computed(() => {
  const rows = visible.value
  let allowed = 0
  let deniedOrOther = 0
  let tokens = 0
  for (const { result } of rows) {
    if (result.decision === 'allow' || result.code === 'processed') allowed += 1
    else deniedOrOther += 1
    if (result.usage) tokens += (result.usage.inputTokens || 0) + (result.usage.outputTokens || 0)
  }
  return { total: rows.length, allowed, deniedOrOther, tokens }
})
const current = computed(() => visible.value.find(row => row.id === selected.value))
watch(() => props.kind, (value) => { filter.value = value && Object.hasOwn(kinds,value) ? value : '' }, { immediate: true })
watch([filter,decision,search], () => selected.value = 0)
watch(days, () => confirmed.value = false)
async function loadPage(after: number, direction: 'prev'|'next'|'stay') {
  const result = await read<StructuredPage>(endpoint + '?after=' + after + '&limit=100')
  if (!validPage(result, after)) {
    error.value = '结果数据或分页编号不完整，已停止翻页。请刷新后核对。'
    return
  }
  if (direction === 'prev') history.value.pop()
  else if (direction === 'next') history.value.push(cursor.value)
  selected.value = 0
  page.value = result
  cursor.value = after
}
function load() {
  return run(async () => {
    await loadPage(cursor.value, 'stay')
    retention.value = (await read<{days:number}>(endpoint + '/retention')).days
    days.value = retention.value
    editing.value = false
  })
}
function save() {
  if (!owner.value || !confirmed.value || days.value === retention.value || !Number.isInteger(days.value) || days.value < 7 || days.value > 365) return
  return run(async () => {
    const latest = await read<{days:number}>(endpoint + '/retention')
    confirmed.value = false
    if (latest.days !== retention.value) {
      retention.value = latest.days
      error.value = '留存设置已被更新。请重新核对当前期限和变更影响。'
      return
    }
    const updated = await send<{days:number}>(endpoint + '/retention', {days:days.value}, 'PUT')
    retention.value = updated.days
    editing.value = false
    notice.value = '已将工作区结果留存设为 ' + updated.days + ' 天。'
    page.value = undefined
    cursor.value = 0
    history.value = []
    await loadPage(0, 'stay')
  })
}
onMounted(load)
</script>
<template>
  <section class="ac-workbench ac-stack" :aria-busy="busy">
    <div class="ac-sheet">
      <header class="ac-bar"><div><h2>结果留存</h2><p>按观测时间保留结果和对应的运行事件。审计链与历史快照单独管理。</p></div>
        <div class="ac-actions">
          <span v-if="retention" class="ac-chip is-blue">当前保留 {{ retention }} 天</span>
          <button v-if="owner && retention" type="button" class="button button-secondary" :disabled="busy" :aria-expanded="editing" @click="editing=!editing; days=retention; confirmed=false">{{ editing ? '取消' : '调整期限' }}</button>
        </div>
      </header>
      <div v-if="page" class="ac-monitor-hero">
        <div class="ac-market-kpi glass-spotlight" data-tone="blue">
          <div>
            <span>本页筛选结果</span>
            <strong>{{ pageSummary.total.toLocaleString('zh-CN') }} <em>/ {{ page.items.length }}</em></strong>
            <small>第 {{ history.length + 1 }} 页 · 按接收编号升序</small>
          </div>
        </div>
        <div class="ac-market-kpi glass-spotlight" data-tone="good">
          <div>
            <span>放行 / 已处理</span>
            <strong>{{ pageSummary.allowed.toLocaleString('zh-CN') }}</strong>
            <small>本页正常放行或完成上报</small>
          </div>
        </div>
        <div class="ac-market-kpi glass-spotlight" :data-tone="pageSummary.deniedOrOther ? 'warn' : 'teal'">
          <div>
            <span>拒绝 / 需核对</span>
            <strong :class="{ 'ac-warn': pageSummary.deniedOrOther }">{{ pageSummary.deniedOrOther.toLocaleString('zh-CN') }}</strong>
            <small>含策略阻断、审批要求及未完成</small>
          </div>
        </div>
        <div class="ac-market-kpi glass-spotlight" data-tone="violet">
          <div>
            <span>本页汇总 Token</span>
            <strong>{{ pageSummary.tokens.toLocaleString('zh-CN') }}</strong>
            <small>留存窗口 {{ retention || '—' }} 天</small>
          </div>
        </div>
      </div>
      <form v-if="editing && owner" class="ac-inset ac-form ac-panel-divider" @submit.prevent="save">
        <fieldset :disabled="busy">
          <label class="field ac-compact">保留天数（7 – 365）<input type="number" min="7" max="365" required v-model.number="days" /></label>
          <p v-if="days < retention" class="ac-warning">缩短期限后，超期结果将进入清理队列。清理后即使延长期限也无法恢复。</p>
          <p v-else-if="days > retention" class="ac-warning">延长留存期限会扩大结果保存范围，请核对工作区的数据保留要求。</p>
          <label class="ac-check"><input type="checkbox" required v-model="confirmed" />我已核对当前工作区和留存影响。</label>
          <button type="submit" class="button button-primary" :disabled="!confirmed || days === retention">确认调整期限</button>
        </fieldset>
      </form>
    </div>
    <p v-if="notice" class="message message-success" role="status">{{ notice }}</p>
    <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
    <section class="ac-sheet">
      <header class="ac-bar"><div><h2>客户侧上报结果</h2><p>按接收编号升序，每页最多 100 条。筛选只作用于当前页。</p></div>
        <button type="button" class="button button-secondary" :disabled="busy || editing" @click="load">刷新本页</button>
      </header>
      <div class="ac-inset ac-fields">
        <label class="field">结果类型<select v-model="filter"><option value="">全部类型</option>
          <option v-for="(label, code) in kinds" :key="code" :value="code">{{ label }}</option>
        </select></label>
        <label class="field">策略判定<select v-model="decision"><option value="">全部判定</option><option v-for="(label, code) in decisions" :key="code" :value="code">{{ label }}</option></select></label>
        <label class="field">事件编号<input type="search" v-model="search" placeholder="输入编号的一部分" autocomplete="off" maxlength="32" /></label>
      </div>
      <div v-if="visible.length" class="ac-scroll ac-expandable" tabindex="0" role="region" aria-label="已接收的结果明细">
        <table class="ac-table">
          <thead><tr><th>编号 / 类型</th><th>观测时间</th><th>判定 / 阶段</th><th>执行结果</th><th>计数或分类</th><th>核对</th></tr></thead>
          <tbody>
            <template v-for="{id,result} in visible" :key="id">
              <tr>
                <th scope="row">{{ kinds[result.kind] || '其他' }}<small>#{{ id }}</small></th>
                <td class="ac-time">{{ formatDate(result.observedAt,true) }}</td>
                <td><span class="ac-chip" :class="result.decision === 'allow' ? 'is-good' : 'is-warm'">{{ result.kind in resultKinds ? (result.code === 'processed' ? '已处理' : '未完成') : decisions[result.decision] }}</span><small>{{ stages[result.stage] }}</small></td>
                <td>{{ outcomes[result.execution.outcome] || '待确认' }}<small>{{ reasonNames[result.code] || result.code }}</small></td>
                <td>{{ resultSummary(result) }}</td>
                <td><button type="button" class="ac-link" :aria-label="(selected === id ? '收起' : '查看') + '结果 #' + id + ' 详情'" :aria-expanded="selected === id" @click="selected = selected === id ? 0 : id">{{ selected === id ? '收起' : '详情' }}</button></td>
              </tr>
              <tr v-if="current?.id === id"><td colspan="6">
                <div class="ac-stack ac-row-detail">
                  <p>事件编号 <code>{{ result.eventId }}</code></p>
                  <p v-if="result.attemptId">尝试编号 <code>{{ result.attemptId }}</code></p>
                  <p>判定代码 <code>{{ result.code }}</code></p>
                  <p v-if="result.categories?.length">命中分类 {{ resultCategories(result.categories) }}</p>
                  <p v-if="result.runtimeVersion">运行时协议 <code>{{ result.runtimeVersion }}</code></p>
                  <p v-if="result.inspectionVersion">检查版本 <code>{{ result.inspectionVersion }}</code></p>
                  <p v-if="result.mediaVersion">媒体检查 <code>{{ result.mediaVersion }}</code></p>
                  <p v-if="result.usage">输入 {{ result.usage.inputTokens }} · 输出 {{ result.usage.outputTokens }} Token
                    <code v-if="result.usage.source">{{ result.usage.source }}</code></p>
                  <p v-if="result.mediaCount">媒体对象 {{ result.mediaCount }} 个</p>
                  <p v-if="result.execution.httpStatus">响应状态 {{ result.execution.httpStatus }}</p>
                  <p v-if="result.execution.outputReleased">已确认输出交付。</p>
                </div>
              </td></tr>
            </template>
          </tbody>
        </table>
      </div>
      <div v-else-if="!error" class="ac-empty" role="status"><h3>{{ busy ? '正在读取结果…' : page?.items.length ? '本页没有符合条件的结果' : '本页暂无已保留的结果' }}</h3>
        <p>请核对客户节点的授权、结果投递和留存时间。</p>
        <a class="ac-link" :href="'#/' + encodeURIComponent(workspace.slug) + '/automation-center?tab=setup&section=intake'">查看回执接入</a>
      </div>
      <footer class="ac-foot"><span>第 {{ history.length+1 }} 页 · {{ visible.length }} / {{ page?.items.length || 0 }} 条</span>
        <div class="ac-actions">
          <button type="button" class="button button-secondary" :disabled="busy || !history.length" @click="run(() => loadPage(history.at(-1)!, 'prev'))">上一页</button>
          <button type="button" class="button button-secondary" :disabled="busy || !page?.hasMore" @click="run(() => loadPage(page!.nextCursor, 'next'))">下一页</button>
        </div>
      </footer>
    </section>
  </section>
</template>
