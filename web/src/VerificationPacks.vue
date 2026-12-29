<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, watch } from 'vue'
import { formatDate, workspacePath, type Workspace } from './api'
import { type VerificationOption, type VerificationPin } from './ai-continuous-verification'
import { useWorkspaceTask } from './useWorkspaceTask'

const props = defineProps<{ workspace: Workspace; active?: VerificationPin; disabled: boolean; selection?: VerificationPin }>()
const emit = defineEmits<{ choose:[pin:VerificationPin]; reload:[]; sessionExpired:[] }>()
const { read, send, run, busy, error, notice } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const path = '/ai-security/continuous-verification/packs'
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/ai-security?tab=evaluations'
const fileBase = workspacePath(props.workspace.slug) + '/ai-security/regression-packs/'
const rows = shallowRef<VerificationOption[]>([])
const confirming = ref(0)
const hasMore = ref(false)
const canSelect = computed(() => props.workspace.role === 'owner')
const selectedId = computed(() => (props.selection ?? props.active)?.id || 0)
async function page(before = 0) {
  const data = await read<VerificationOption[]>(path + (before ? '?before=' + before : ''))
  rows.value = before ? rows.value.concat(data) : data
  hasMore.value = data.length === 50
}
function load(before = 0) {
  confirming.value = 0
  void run(() => page(before))
}
function decide(row:VerificationOption) {
  if (confirming.value !== row.id) {
    confirming.value = row.id
    return
  }
  void run(async () => {
    await send(path + '/' + row.id + '/review', { digest:row.digest, revision:row.revision, approved:!row.approved })
    confirming.value = 0
    if (row.approved && selectedId.value === row.id) emit('choose',{ id:0,revision:0,digest:'' })
    emit('reload')
    await page()
  }, row.approved ? '批准已撤销。关联定时计划已停止。' : '已批准该冻结版本用于持续验证。')
}
watch(() => props.active?.id, () => load())
onMounted(() => load())
</script>

<template>
  <details class="assurance-details">
    <summary>补充用例 · {{ active ? '已固定回归包 #' + active.id + '，审批修订 ' + active.revision : '当前仅执行内置基线' }}
      <span v-if="selectedId !== (active?.id || 0)" class="badge status-needs_work">待保存 {{ selectedId ? '#' + selectedId : '仅内置基线' }}</span>
    </summary>
    <div class="assurance-body">
      <p class="field-hint">导入后由其他复核人或工作区所有者批准，再由所有者选定并保存计划。立即验证与复测也使用已保存版本。审批仅用于持续验证，发布仍需独立评测。</p>
      <div class="page-actions">
        <a class="table-link" :href="home">管理回归包</a>
        <button class="table-link" type="button" :disabled="busy || disabled" @click="load()">刷新可用版本</button>
        <button v-if="canSelect && selectedId" class="table-link" type="button" :disabled="busy || disabled" @click="emit('choose',{id:0,revision:0,digest:''})">改为仅内置基线</button>
      </div>
      <p v-if="error" role="alert" class="message message-error">{{ error }}</p>
      <p v-else-if="notice" role="status" class="message">{{ notice }}</p>
      <p v-if="!busy && !rows.length && !error" class="field-hint">尚未导入回归包。</p>
      <article v-for="row in rows" :key="row.id" class="pack-option">
        <div>
          <strong>#{{ row.id }} · {{ row.version }} · {{ row.count }} 个用例</strong>
          <p class="table-secondary">{{ row.approved ? '已批准' : row.reviewerId ? '已撤销' : '待独立审批' }}
            <span v-if="row.reviewerId && row.reviewedAt"> · 成员 #{{ row.reviewerId }} · {{ formatDate(row.reviewedAt,true) }}</span>
          </p>
          <code>{{ row.digest }}</code>
        </div>
        <div class="page-actions">
          <a class="table-link" :href="fileBase + row.id" target="_blank" rel="noopener">查看用例 ↗</a>
          <button v-if="canSelect && row.approved" type="button" class="button button-secondary" :disabled="disabled || busy || row.id === selectedId"
            @click="emit('choose',row)">{{ row.id === selectedId ? '已选' : '选择此版本' }}</button>
          <button v-if="row.canReview && confirming !== row.id" class="table-link" type="button" :disabled="disabled || busy" @click="decide(row)">{{ row.approved ? '撤销批准' : '独立审批' }}</button>
        </div>
        <div v-if="confirming === row.id" class="page-actions confirm-pack">
          <span>{{ row.approved ? '撤销会停止使用此版本的定时计划，并解除版本绑定。' : '请确认已核对冻结包的用例、期望结果与摘要。' }}</span>
          <button type="button" class="button button-secondary" :disabled="busy" @click="confirming = 0">取消</button>
          <button type="button" class="button button-primary" :disabled="busy || disabled" @click="decide(row)">{{ row.approved ? '确认撤销' : '批准此版本' }}</button>
        </div>
      </article>
      <button v-if="hasMore" class="table-link" type="button" :disabled="busy || disabled" @click="load(rows.at(-1)?.id)">读取更多版本</button>
    </div>
  </details>
</template>

<style scoped>
.pack-option { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 12px; padding: 12px 0; border-top: 1px solid var(--line); }
.pack-option > div { min-width: 0; overflow-wrap: anywhere; }
.pack-option code { font-size: 12px; }
.confirm-pack { width: 100%; }
</style>
