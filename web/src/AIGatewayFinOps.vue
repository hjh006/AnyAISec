<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import GatewayReservations from './GatewayReservations.vue'
import { isRequestReference } from './gateway-usage'
import ResultReference from './ResultReference.vue'
import PaginationBar from './PaginationBar.vue'
import { ApiError, describeError, formatDate, request, workspacePath } from './api'

const props = defineProps<{ workspaceSlug: string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const base = workspacePath(props.workspaceSlug) + '/ai-gateway/usage'
const abort = new AbortController()

interface ProviderUsage {
  source: string
  inputTokens: number
  outputTokens: number
  totalTokens: number
}
interface Call {
  reservationId: string
  requestId: string
  parentRequestId?: string
  attempt: number
  applicationId: string
  modelId: string
  provider: string
  state: string
  createdAt: string
  attempted: boolean | null
  providerUsage: ProviderUsage | null
}
interface Page { items: Call[]; nextCursor?: string }

const page = ref<Page>()
const heading = ref<HTMLElement>()
const query = ref('')
const appliedQuery = ref('')
const cursor = ref('')
const history = ref<string[]>([])
const loading = ref(false)
const pageError = ref('')
const tokenCount = new Intl.NumberFormat('zh-CN')
const usageSources: Record<string, string> = {
  fixed_bifrost_openai_chat: '固定 Bifrost 路由',
  configured_openai_chat: '已配置模型路由',
}

function receiptStatus(call: Call) {
  if (call.attempted === false) return '未派发'
  if (call.state === 'settled') return '回执已核对'
  if (call.state === 'unknown') return '结果待核对'
  return '等待终态回执'
}
async function load(before = cursor.value, requestID = appliedQuery.value) {
  if (loading.value) return false
  if (!isRequestReference(requestID)) {
    pageError.value = '请使用网关生成的请求编号或分组代号，也可使用 32 或 64 位小写十六进制引用。'
    return false
  }
  loading.value = true
  pageError.value = ''
  try {
    const params = new URLSearchParams()
    if (before) params.set('before', before)
    if (requestID) params.set('requestId', requestID)
    const latest = await request<Page>(base + (params.size ? '?' + params : ''), { signal: abort.signal })
    page.value = latest
    cursor.value = before
    appliedQuery.value = requestID
    return true
  } catch (cause) {
    if (!abort.signal.aborted) {
      if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
      pageError.value = describeError(cause)
    }
    return false
  } finally {
    loading.value = false
  }
}
async function search() {
  if (await load('', query.value)) history.value = []
}
async function inspect(id: string) {
  if (loading.value) return
  query.value = id
  heading.value?.focus({preventScroll: true})
  heading.value?.scrollIntoView({block: 'start'})
  await search()
}
async function resetSearch() {
  query.value = ''
  await search()
}
async function next() {
  const target = page.value?.nextCursor
  const current = cursor.value
  if (target && await load(target)) history.value.push(current)
}
async function previous() {
  const target = history.value.at(-1)
  if (target !== undefined && await load(target)) history.value.pop()
}

onMounted(() => void load())
onUnmounted(() => abort.abort())
</script>

<template>
  <section class="panel">
    <div class="ai-security-heading">
      <div>
        <h2 ref="heading" tabindex="-1">模型用量</h2>
        <p>按调用尝试查看上游返回的输入、输出和总 Token。可按请求 ID 核对原调用和回退尝试。</p>
      </div>
      <button type="button" class="button button-secondary" :disabled="loading" @click="load()">刷新当前页</button>
    </div>
    <form class="ai-security-filter" @submit.prevent="search">
      <label class="field">请求 ID<input v-model.trim="query" type="search" autocomplete="off" maxlength="64" placeholder="请求编号或分组代号" spellcheck="false"></label>
      <div class="filter-actions">
        <button class="button button-primary" :disabled="loading">查询</button>
        <button v-if="query || appliedQuery" type="button" class="button button-secondary" :disabled="loading" @click="resetSearch">重置筛选</button>
      </div>
    </form>
    <p v-if="pageError" class="message message-error" role="alert">{{ pageError }}</p>
    <p v-if="loading" class="ai-security-body" role="status">正在读取模型用量…</p>
    <p v-if="page && appliedQuery" class="ai-security-body table-secondary">当前查询 {{ appliedQuery }}</p>
    <div v-if="page?.items.length" class="table-scroll" role="region" aria-label="模型调用与用量" tabindex="0">
      <table class="data-table gateway-usage-table">
        <thead>
          <tr>
            <th scope="col">请求</th>
            <th scope="col">模型与渠道</th>
            <th scope="col" class="table-number">上游用量</th>
            <th scope="col">回执状态</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="item in page.items" :key="item.reservationId">
            <th scope="row">
              <ResultReference label="请求编号" :value="item.requestId" />
              <span v-if="item.parentRequestId && item.parentRequestId !== item.requestId" class="table-secondary mono">原请求 {{ item.parentRequestId }} · 第 {{ item.attempt + 1 }} 次尝试</span>
              <time class="table-secondary table-date" :datetime="item.createdAt" :title="item.createdAt">{{ formatDate(item.createdAt) }}</time>
            </th>
            <td><span class="mono">{{ item.modelId }}</span><span class="table-secondary">{{ item.applicationId }} · {{ item.provider }}</span></td>
            <td v-if="item.providerUsage" class="table-number">
              <strong>{{ tokenCount.format(item.providerUsage.totalTokens) }} Token</strong>
              <span class="table-secondary">输入 {{ tokenCount.format(item.providerUsage.inputTokens) }} · 输出 {{ tokenCount.format(item.providerUsage.outputTokens) }}</span>
              <span v-if="usageSources[item.providerUsage.source]" class="table-secondary">{{ usageSources[item.providerUsage.source] }}</span>
            </td>
            <td v-else class="table-number">{{ item.attempted === false ? '—' : '用量未知' }}</td>
            <td>
              <span class="badge" :class="item.attempted === false ? 'status-draft' : item.state === 'settled' ? 'status-verified' : item.state === 'unknown' ? 'status-needs_work' : 'status-in_review'">{{ receiptStatus(item) }}</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-else-if="page && !loading" class="empty-state">当前范围没有模型调用记录。</p>
    <PaginationBar v-if="page" label="模型用量分页" previous-label="较新一页" next-label="较早一页"
      :previous-disabled="loading || history.length === 0"
      :next-disabled="loading || !page.nextCursor" @previous="previous" @next="next">
      本页 {{ page.items.length.toLocaleString('zh-CN') }} 条调用尝试
    </PaginationBar>
  </section>
  <GatewayReservations :workspace-slug="workspaceSlug" can-inspect :inspecting="loading" @inspect="inspect" @session-expired="emit('sessionExpired')" />
</template>

<style scoped>
h2 { scroll-margin-top: 112px; }
.gateway-usage-table { min-width: 780px; table-layout: fixed; }
.gateway-usage-table th:first-child { width: 31%; }
.gateway-usage-table th:nth-child(2) { width: 25%; }
.gateway-usage-table th:nth-child(3) { width: 27%; }
.gateway-usage-table th:last-child { width: 17%; }
.gateway-usage-table :is(th, td) { overflow-wrap: anywhere; }
</style>
