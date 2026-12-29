<script setup lang="ts">
import { computed, onUnmounted, ref, shallowRef } from 'vue'
import { ApiError, describeError, formatDate, InputError, request, workspacePath, type Workspace } from './api'
import { changeLabels, inventoryFile, severityLabels, supplyStatus, type ComponentPage, type Subject, type Inventory } from './component-inventory'
const props = defineProps<{ workspace:Workspace; kind:Subject['kind']; assetId?:string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const api = workspacePath(props.workspace.slug) + '/ai-security/component-inventory'
const controller = new AbortController()
const page = shallowRef<ComponentPage>()
const selected = ref('')
const draft = shallowRef<Inventory>()
const busy = ref(false)
const warning = ref('')
const notice = ref('')
const limit = ref(12)
const match = ref('')
const high = ref(false)
const revision = ref(0)
const input = ref<HTMLInputElement>()
const options = computed(() => page.value?.targets.filter(v => v.subject.kind === props.kind && (!props.assetId || props.assetId === v.assetId)) ?? [])
const target = computed(() => options.value.find(t => t.subject.targetRef === selected.value))
const details = computed(() => page.value?.versions.find(v => v.id === revision.value))
const components = computed(() => details.value?.result.components.filter(c =>
  (!high.value || ['high','critical'].includes(c.severity)) && [c.ref,c.family,c.kind].some(v => v.includes(match.value))) ?? [])
const short = (s:string) => '…' + s.slice(-12)

async function load(refId = '', before = 0, submitting = false) {
  if (busy.value) return
  busy.value = true
  warning.value = notice.value = ''
  try {
    if (submitting) {
      if (!draft.value || !target.value?.trusted || draft.value.subject.targetRef !== refId) return
      const receipt = await request<{id:number;replayed:boolean}>(api, { method:'POST',body:JSON.stringify(draft.value),signal:controller.signal })
      notice.value = (receipt.replayed ? '已核对原有记录 #' : '已登记签名清单 #') + receipt.id
    }
    draft.value = undefined
    if (input.value) input.value.value = ''
    const read = (id:string) => request<ComponentPage>(api + (id ? '?target=' + encodeURIComponent(id) + (before ? '&before=' + before : '') : ''), {signal:controller.signal})
    if (!refId) {
      page.value = await read('')
      refId = options.value[0]?.subject.targetRef ?? ''
    }
    selected.value = refId
    if (refId) {
      const next = await read(refId)
      if (next.selected !== refId || !Array.isArray(next.versions) ||
          next.versions.some(v => v.result.subject.targetRef !== refId || v.result.subject.kind !== props.kind)) {
        throw new InputError('清单与选定制品不一致，请重新读取。')
      }
      page.value = next
      revision.value = next.versions[0]?.id ?? 0
      match.value = ''
      high.value = false
      limit.value = 12
    }
  } catch (e) {
    if (controller.signal.aborted) return
    if (e instanceof ApiError && e.status === 401) emit('sessionExpired')
    warning.value = describeError(e) + (submitting ? ' 请先刷新清单，确认是否已登记。' : '')
    page.value = draft.value = undefined
    selected.value = ''
  } finally { busy.value = false }
}
function open(event:Event) {
  if ((event.target as HTMLDetailsElement).open && !page.value) void load()
}
async function preview() {
  const file = input.value?.files?.[0]
  const current = target.value
  warning.value = notice.value = ''
  draft.value = undefined
  if (!file || !current || busy.value) return
  busy.value = true
  try {
    if (file.size<=524288) draft.value = inventoryFile(await file.text(), current.subject)
    if (!draft.value) warning.value = '仅支持选定制品的签名投影结果，最大 512 KiB。请勿提交原始清单。'
  } catch { warning.value='读取本地文件失败。' }
  finally { busy.value = false }
}
onUnmounted(() => controller.abort())
</script>

<template>
  <details class="panel ai-security-body component-inventory" :aria-busy="busy" @toggle="open">
    <summary>组件清单、风险与版本变化</summary>
    <p class="field-hint">签名清单反映客户侧检查结果。实际部署、制品准入与处置均需独立核对。</p>
    <div class="page-actions">
      <select v-if="options.length" v-model="selected" :disabled="busy" aria-label="选择发布制品" @change="load(selected)">
        <option v-for="o in options" :key="o.subject.targetRef" :value="o.subject.targetRef">{{ o.assetId }} · {{ supplyStatus[o.status] }}</option>
      </select>
      <button type="button" class="table-link" :disabled="busy" @click="load(selected)">刷新清单</button>
    </div>
    <p v-if="notice" role="status">{{ notice }}</p>
    <p v-if="warning" class="message message-error" role="alert">{{ warning }}</p>
    <p v-if="page && !options.length">当前发布目录没有对应的制品声明。</p>
    <template v-if="target && page">
      <p>发布者 {{ target.publisher }} · 关联 {{ target.applications.length }} 个应用 · {{ supplyStatus[target.status] }}</p>
      <details v-if="target.trusted && ['owner','operator'].includes(workspace.role)">
        <summary>登记客户侧签名清单</summary>
        <p class="field-hint">将下方 subject 用于客户侧 component_inventory 投影。密钥、组件名称及原始清单留在本地。</p>
        <code>{{ JSON.stringify(target.subject) }}</code>
        <div class="page-actions">
          <label>签名结果文件 <input ref="input" type="file" accept=".json,application/json" :disabled="busy" @change="preview" /></label>
          <button type="button" class="button button-secondary" :disabled="busy || !draft" @click="load(selected,0,true)">核验签名并登记</button>
        </div>
        <p v-if="draft">待核验 · {{ draft.components.length }} 个组件 · {{ formatDate(draft.observedAt,true) }} · {{ draft.coverage === 'reviewed' ? '含风险评估' : '仅盘点' }}</p>
      </details>
      <div v-if="page.versions.length" class="page-actions">
        <select v-model.number="revision" :disabled="busy" aria-label="选择历史清单" @change="limit=12">
          <option v-for="v in page.versions" :key="v.id" :value="v.id">#{{ v.id }} · {{ formatDate(v.result.observedAt,true) }} · {{ supplyStatus[v.status] }}</option>
        </select>
        <button v-if="page.more" class="table-link" type="button" :disabled="busy" @click="load(selected,page.versions.at(-1)?.id)">更早版本</button>
      </div>
      <template v-if="details">
        <strong>{{ details.summary.components }} 个组件 · {{ details.summary.edges }} 条依赖 · 高危 {{ details.summary.high }} 个 · 严重 {{ details.summary.critical }} 个</strong>
        <p>未固定完整性摘要 {{ details.summary.unpinned }} 个 · 未评估或等级未知 {{ details.summary.unassessed }} 个</p>
        <p v-if="!details.summary.matched" class="message message-warning">实测制品与目标摘要不一致，该清单不会绑定到当前图谱。</p>
        <p class="field-hint">登记人 #{{ details.actorId }} · 清单摘要 {{ details.digest }}</p>
        <details v-if="details.comparison.status==='compared'">
          <summary>与 #{{ details.comparison.previous }} 对比 · {{ details.comparison.changedVersions }} 个组件系列版本变化 · 共 {{ details.comparison.changes.length }} 项差异</summary>
          <p v-for="(v,i) in details.comparison.changes.slice(0,limit)" :key="i"><b>{{ changeLabels[v.change] }}</b> · 系列 {{ short(v.family) }} · {{ v.ref }}</p>
          <button v-if="details.comparison.changes.length>limit" type="button" class="table-link" @click="limit+=24">更多变化</button>
        </details>
        <p v-else class="field-hint">{{ details.comparison.status === 'initial' ? '没有更早的留存版本。' : '组件引用密钥已变化，无法比较。' }}</p>
        <div class="page-actions">
          <input v-model.trim="match" type="search" placeholder="搜索组件类型或引用" aria-label="筛选组件" />
          <label><input v-model="high" type="checkbox" /> 仅看高危和严重风险</label>
        </div>
        <p v-if="!components.length">当前筛选无匹配项。</p>
        <details v-for="v in components.slice(0,limit)" :key="v.ref">
          <summary>{{ v.kind }} · {{ short(v.ref) }} · {{ severityLabels[v.severity] }} · {{ v.findings }} 项风险 · {{ v.dependencies.length }} 条依赖</summary>
          <p>组件引用 {{ v.ref }} · 系列 {{ v.family }}</p>
          <p>完整性引用 {{ v.integrity || '未登记' }}</p>
          <p v-for="dep in v.dependencies" :key="dep">依赖 <button class="table-link" type="button" @click="match=dep; high=false">{{ dep }}</button></p>
        </details>
        <button v-if="components.length>limit" type="button" class="table-link" @click="limit+=24">更多组件（剩余 {{ components.length-limit }} 个）</button>
      </template>
    </template>
  </details>
</template>

<style scoped>
.component-inventory { overflow-wrap: anywhere; }
.component-inventory :is(details, p, .page-actions) { margin-block: 10px; }
.component-inventory .page-actions { gap: 8px 14px; flex-wrap: wrap; }
.component-inventory :is(select, input, label) { min-width: 0; max-width: 100%; }
.component-inventory summary { color: var(--accent); cursor: pointer; font-weight: 600; }
.component-inventory code { white-space: pre-wrap; overflow-wrap: anywhere; }
</style>
