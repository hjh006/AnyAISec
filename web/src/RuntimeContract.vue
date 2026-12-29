<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import ContractTimeline from './ContractTimeline.vue'
import ResultReference from './ResultReference.vue'
import { ApiError, describeError, formatDate, request } from './api'
import {
  checkedRevision, compareContracts, contractFile, maxContractBytes, type Contract, type ContractRevision,
} from './runtime-contract'

const props = defineProps<{
  home: string
  base: string
  sources: { id: number; kind: string; name: string; revokedAt?: string }[]
  initialSource?: number
}>()
const emit = defineEmits<{ saved: []; sessionExpired: []; sources: [] }>()
const gateways = computed(() => props.sources.filter(item => item.kind === 'gateway'))
const id = ref(props.initialSource ?? 0)
const activeSource = computed(() => gateways.value.find(item => item.id === id.value))
const current = ref<ContractRevision>()
const preview = ref<Contract>()
const confirmed = ref(false)
const retiring = ref(false)
const ready = ref(false)
const error = ref('')
const notice = ref('')
const busy = ref('')
const diff = computed(() => preview.value && compareContracts(current.value, preview.value))
const rows = computed(() => (preview.value ?? current.value)?.operations ?? [])
const visible = ref(25)
const upload = ref<HTMLInputElement>()
let controller = new AbortController()

function clear() {
  confirmed.value = false
  retiring.value = false
  preview.value = undefined
  visible.value = 25
  if (upload.value) upload.value.value = ''
}

function fail(cause: unknown) {
  if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
  error.value = cause instanceof ApiError && cause.status === 409
    ? '登记版本已变化。请重新读取最新契约，再核对变更。'
    : describeError(cause)
}

async function load() {
  controller.abort()
  controller = new AbortController()
  const signal = controller.signal
  const source = id.value
  clear()
  current.value = undefined
  ready.value = false
  error.value = ''
  notice.value = ''
  busy.value = ''
  if (!activeSource.value) return
  busy.value = 'read'
  try {
    const response = await request<unknown>(props.base + '/sources/' + source + '/contract', {signal})
    if (signal.aborted) return
    current.value = checkedRevision(response, source)
    ready.value = true
  } catch (cause) {
    if (signal.aborted) return
    // The first registration uses revision 0. All other read failures block writes.
    if (cause instanceof ApiError && cause.status === 404) ready.value = true
    else fail(cause)
  } finally { if (!signal.aborted) busy.value = '' }
}

async function checkFile() {
  const file = upload.value?.files?.[0]
  if (!ready.value || busy.value) return
  confirmed.value = false
  retiring.value = false
  preview.value = undefined
  error.value = ''
  notice.value = ''
  visible.value = 25
  if (!file) return
  const signal = controller.signal
  busy.value = 'check'
  try {
    const result = file.size <= maxContractBytes ? contractFile(await file.text()) : undefined
    if (signal.aborted) return
    if (!result) {
      error.value = '未上传文件。请使用完整的客户侧契约结果，最大 128 KiB。不能上传 OpenAPI 原文或包含重复字段的文件。'
      if (upload.value) upload.value.value = ''
      return
    }
    if (current.value?.active && current.value.review && !result.review) {
      error.value = '这个来源已登记逐项扫描结果。请使用 openapi_contract 投影，避免覆盖已有的规则明细。'
      return
    }
    preview.value = result
  } catch {
    if (!signal.aborted) error.value = '读取失败，请重新选择结果文件。'
  } finally { if (!signal.aborted) busy.value = '' }
}

async function save() {
  if (!ready.value || busy.value || !activeSource.value || !confirmed.value) return
  const remove = retiring.value
  if (remove ? !current.value?.active : (!preview.value || activeSource.value.revokedAt)) return
  const revision = current.value?.revision ?? 0
  const expected = remove ? current.value! : preview.value!
  const source = id.value
  const signal = controller.signal
  error.value = ''
  notice.value = ''
  busy.value = 'save'
  try {
    const path = props.base + '/sources/' + source + '/contract?expectedRevision=' + revision
    const result = await request<unknown>(path, remove ? {method: 'DELETE', signal}
      : {method: 'PUT', body: JSON.stringify(preview.value), signal})
    if (signal.aborted) return
    const saved = checkedRevision(result, source)
    const delta = compareContracts(expected, saved)
    if (saved.active === remove || saved.revision < revision || saved.revision > revision + 1 ||
        saved.review?.digest !== expected.review?.digest || saved.review?.versionRef !== expected.review?.versionRef || delta.added || delta.removed || delta.changed || delta.changedKey) throw new Error()
    current.value = saved
    clear()
    notice.value = (remove ? '已停用本来源的契约。' : '已核对契约登记结果。') + '当前版本为 ' + saved.revision + '。'
    emit('saved')
  } catch (cause) {
    if (signal.aborted) return
    ready.value = false
    clear()
    fail(cause)
    if (!(cause instanceof ApiError) || cause.status >= 500) error.value = '登记结果尚未确认，请先读取最新版本，避免重复提交。'
  } finally { if (!signal.aborted) busy.value = '' }
}

watch([id, () => activeSource.value?.revokedAt, () => activeSource.value?.id], load, { immediate: true })
onBeforeUnmount(() => controller.abort())
</script>

<template>
  <section class="panel api-panel contract-panel" :aria-busy="!!busy">
    <div class="api-panel-heading">
      <div>
        <h2>网关契约</h2>
        <p>每个网关来源独立登记。最近 24 小时内的有效观测可与同一密钥生成的路由引用对照。</p>
      </div>
      <button class="button button-secondary" type="button" @click="emit('sources')">查看观测来源</button>
    </div>
    <div class="contract-content">
      <div v-if="!gateways.length" class="empty-state">暂无网关来源。请先新增独立采集 Agent 或网关日志来源。</div>
      <div v-else class="contract-actions">
        <label class="field">网关来源
          <select v-model.number="id" :disabled="!!busy">
            <option :value="0">选择来源以读取当前版本</option>
            <option v-for="source in gateways" :key="source.id" :value="source.id">#{{ source.id }}{{ source.revokedAt ? ' · 已撤销' : '' }} · {{ source.name }}</option>
          </select>
        </label>
        <button type="button" class="button button-secondary" :disabled="!activeSource || !!busy" @click="load">重新读取</button>
        <button v-if="current?.active && !retiring && ready" class="button button-danger" type="button" :disabled="!!busy" @click="clear(); retiring = true; notice = ''; error = ''">停用契约</button>
      </div>
      <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
      <p v-if="notice" class="message message-success" role="status">{{ notice }}</p>
      <p v-if="busy === 'read'" role="status">正在核对契约修订…</p>
      <template v-if="ready && activeSource">
        <div v-if="current" class="contract-counts">
          <span class="badge" :class="current.active ? 'status-verified' : 'status-draft'">{{ current.active ? '已登记' : '已停用' }}</span>
          <strong>第 {{ current.revision }} 版</strong>
          <span>{{ current.operations.length }} 个操作</span>
          <span>密钥代号</span><ResultReference label="当前密钥代号" :value="current.keyRef" />
          <time :datetime="current.updatedAt">更新于 {{ formatDate(current.updatedAt) }}</time>
        </div>
        <p v-else class="table-secondary">此来源尚未登记契约。</p>
        <div v-if="!retiring && !activeSource.revokedAt" class="contract-entry">
          <label class="field">客户侧契约结果
            <input ref="upload" type="file" accept=".json,application/json" :disabled="!!busy" @change="checkFile">
          </label>
          <details>
            <summary>在客户节点生成契约结果</summary>
            <p>使用与采集端一致的 SCARLET_OTLP_PRIVACY_KEY 处理已授权的完整 OpenAPI 3.0 或 3.1 文件。只选择生成的结果，原始路径和密钥留在节点。</p>
            <pre><code>scarlet-result-projector -kind openapi_contract &lt; authorized-openapi.json &gt; contract-result.json</code></pre>
          </details>
        </div>
        <p v-else-if="activeSource.revokedAt && !retiring" class="table-secondary">来源已撤销，不能登记新契约。</p>
        <div v-if="diff && preview" class="contract-counts" role="status">
          <strong>预览 {{ rows.length }} 个操作</strong>
          <span>新增 {{ diff.added }}</span><span>移除 {{ diff.removed }}</span>
          <span>状态变更 {{ diff.changed }}</span><span>已弃用 {{ diff.deprecated }}</span>
          <span v-if="preview.review">逐项规则 · {{ preview.review.engine }}</span>
          <span v-else>仅路由声明</span>
          <span>密钥代号</span><ResultReference label="待登记密钥代号" :value="preview.keyRef" />
        </div>
        <p v-if="diff?.changedKey" class="message message-warning">密钥引用已变化，原有路由无法直接对照。确认采集端已同步使用新密钥。</p>
        <form v-if="preview || retiring" @submit.prevent="save">
          <label class="contract-confirm">
            <input v-model="confirmed" type="checkbox" required :disabled="!!busy">
            {{ retiring ? '确认停用本来源契约，保留历史修订。' : '已核对来源和操作范围，确认登记这份完整结果。' }}
          </label>
          <div class="contract-actions">
            <button type="submit" class="button" :class="retiring ? 'button-danger' : 'button-primary'" :disabled="!confirmed || !!busy">{{ busy === 'save' ? '正在处理…' : retiring ? '确认停用' : '确认登记' }}</button>
            <button type="button" class="button button-secondary" :disabled="!!busy" @click="clear">取消</button>
          </div>
        </form>
      </template>
    </div>
    <ContractTimeline v-if="ready && current && !preview && !retiring" :home="home" :base="base" :source="id" :revision="current.revision" @session-expired="emit('sessionExpired')" />
    <template v-if="ready && rows.length">
      <div class="table-scroll" role="region" tabindex="0" aria-label="契约操作清单">
        <table class="data-table">
          <thead><tr><th scope="col">方法</th><th scope="col">路由引用</th><th scope="col">声明状态</th></tr></thead>
          <tbody><tr v-for="row in rows.slice(0,visible)" :key="row.method + row.routeRef">
            <th scope="row" class="mono">{{ row.method }}</th>
            <td><ResultReference label="路由引用" :value="row.routeRef" /></td>
            <td><span class="badge" :class="row.deprecated ? 'status-needs_work' : 'status-verified'">{{ row.deprecated ? '已弃用' : '当前' }}</span></td>
          </tr></tbody>
        </table>
      </div>
      <button v-if="rows.length > visible" class="button button-secondary runtime-more" type="button" @click="visible+=25">显示更多操作（剩余 {{ rows.length - visible }}）</button>
    </template>
  </section>
</template>

<style scoped>
.contract-content { display: grid; gap: 16px; padding: var(--card-inline); overflow-wrap: anywhere; grid-template-columns: minmax(0,1fr); }
.contract-entry { display: grid; grid-template-columns: minmax(0,1fr); gap: 12px; }
.contract-entry .field { max-width: 32rem; }
.contract-entry pre { white-space: pre-wrap; overflow-wrap: anywhere; }
.contract-actions, .contract-counts { display: flex; flex-wrap: wrap; align-items: end; gap: 10px; }
.contract-counts { align-items: center; column-gap: 18px; color: var(--secondary); }
.contract-counts strong { color: var(--ink); }
.contract-actions > label { flex: 1 1 15rem; max-width: 25rem; }
.contract-confirm { display: flex; gap: 10px; margin-bottom: 14px; align-items: baseline; }
.contract-content .field { min-width: 0; margin: 0; }
.contract-content .field :is(select,input) { width: 100%; min-width: 0; }
.contract-panel table { min-width: 324px; table-layout: fixed; }
.contract-panel thead th:first-child { width: 92px; }
.contract-panel thead th:last-child { width: 100px; }
</style>
