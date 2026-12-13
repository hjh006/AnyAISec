<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { ApiError, describeError, formatDate, request, workspacePath } from './api'
import { reservationCount, reservationPage, type Reservation } from './gateway-usage'
import ResultReference from './ResultReference.vue'
import PaginationBar from './PaginationBar.vue'

const props = defineProps<{ workspaceSlug: string; canInspect?: boolean; inspecting?: boolean }>()
const emit = defineEmits<{ sessionExpired: []; inspect: [id: string] }>()
const base = workspacePath(props.workspaceSlug) + '/ai-gateway/reservations'
const active = new AbortController()
const status = {reserved:'已预留', settled:'已结算', unknown:'待核对'}
const tokens = new Intl.NumberFormat('zh-CN')
const page = ref<ReturnType<typeof reservationPage>>()
const cursor = ref('')
const history = ref<string[]>([])
const error = ref('')
const loading = ref(false)

async function load(direction: 'next'|'previous'|'refresh' = 'refresh') {
  if (loading.value) return
  const after = direction === 'next' ? page.value?.next : direction === 'previous' ? history.value.at(-1) : cursor.value
  if (after === undefined || (direction === 'next' && !after)) return
  const params = new URLSearchParams({limit: String(reservationCount + 1)})
  if (after) params.set('after', after)
  error.value = ''
  loading.value = true
  try {
    const result = await request<{items: Reservation[]}>(base + '?' + params, { signal: active.signal })
    page.value = reservationPage(result.items, after)
    if (direction === 'next') history.value.push(cursor.value)
    if (direction === 'previous') history.value.pop()
    cursor.value = after
  } catch (cause) {
    if (active.signal.aborted) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    else error.value = describeError(cause) + (page.value ? ' 已保留上次读取的记录。' : '')
  } finally { loading.value = false }
}
onMounted(() => void load())
onBeforeUnmount(() => active.abort())
</script>

<template>
  <section class="panel" aria-labelledby="reservation-title" :aria-busy="loading">
    <div class="ai-security-heading">
      <div>
        <h2 id="reservation-title">令牌预留</h2>
        <p>按预留编号排序。预留和核定上限用于调用限流，实际 Token 消耗以上游回执为准。</p>
      </div>
      <button class="button button-secondary" type="button" :disabled="loading" @click="load()">刷新预留</button>
    </div>
    <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
    <p v-if="!page && loading" class="ai-security-body" role="status">正在读取令牌预留…</p>
    <div v-if="page?.rows.length" class="table-scroll" role="region" aria-label="令牌预留记录" tabindex="0">
      <table class="data-table reservation-table">
        <thead><tr>
          <th scope="col">请求与时间</th><th scope="col">模型与应用</th>
          <th scope="col" class="table-number">预留 Token</th><th scope="col" class="table-number">核定上限</th>
          <th scope="col">状态</th><th v-if="canInspect" scope="col">回执</th>
        </tr></thead>
        <tbody>
          <tr v-for="row in page.rows" :key="row.id">
            <th scope="row">
              <ResultReference label="请求编号" :value="row.requestId" />
              <time class="table-secondary table-date" :datetime="row.createdAt">{{ formatDate(row.createdAt) }}</time>
            </th>
            <td><ResultReference label="模型" :value="row.modelId" /><span class="table-secondary">{{ row.applicationId }}</span></td>
            <td class="table-number">{{ tokens.format(row.reservedTokens) }}</td>
            <td class="table-number">{{ row.chargedBoundTokens == null ? '—' : tokens.format(row.chargedBoundTokens) }}</td>
            <td><span class="badge" :class="row.state === 'settled' ? 'status-verified' : row.state === 'unknown' ? 'status-needs_work' : 'status-in_review'">{{ status[row.state] }}</span>
              <time v-if="row.settledAt" class="table-secondary table-date" :datetime="row.settledAt">{{ formatDate(row.settledAt) }}</time></td>
            <td v-if="canInspect"><button class="button button-secondary" type="button" :disabled="inspecting" @click="emit('inspect',row.requestId)">查用量</button></td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-else-if="page && !loading" class="empty-state">暂无令牌预留记录。网关准入调用后会在此显示预留和核定结果。</p>
    <PaginationBar v-if="page && (page.rows.length || history.length)" label="令牌预留分页"
      :previous-disabled="!history.length || loading" :next-disabled="!page.next || loading"
      @previous="load('previous')" @next="load('next')">
      第 {{ history.length + 1 }} 页 · 本页 {{ page.rows.length }} 条预留
    </PaginationBar>
  </section>
</template>

<style scoped>
.reservation-table { min-width: 870px; }
.reservation-table :is(th,td) { overflow-wrap: anywhere; }
.reservation-table thead th { white-space: nowrap; }
.reservation-table th[scope=row] { min-width: 182px; }
.reservation-table td:nth-child(2) { max-width: 250px; }
.reservation-table td:nth-child(5) { min-width: 172px; }
.reservation-table td:last-child .button { white-space: nowrap; }
</style>
