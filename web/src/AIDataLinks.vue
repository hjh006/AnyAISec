<script setup lang="ts">
import { computed, onUnmounted, ref, shallowRef } from 'vue'
import { ApiError, describeError, formatDate, InputError, request, workspacePath, type Workspace } from './api'
import type { Activity } from './activity'
import { dataStatuses, linkedPage, linkActions, pathReasons, type LinkPage, type DataLink } from './ai-data-links'
import { isDigest, localEvidenceDigest } from './security-work'
const props = defineProps<{ workspace: Workspace; activity: Activity }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const commandLabels = { approve:'通过关联', reject:'驳回关联', revoke:'撤销关联', propose:'提交复核' }
const page = shallowRef<LinkPage>()
const message = ref('')
const warning = ref('')
const doc = ref('')
const proof = ref('')
const days = ref(14)
const busy = ref(false)
const pending = ref('')
const before = ref(0)
const control = new AbortController()
const base = workspacePath(props.workspace.slug) + '/activities/' + props.activity.id + '/ai-data-links'
const canPropose = computed(() => ['owner','operator'].includes(props.workspace.role) && page.value?.current && page.value.verified && !!page.value.documents.length)
const actionPath = computed(() => '#/' + encodeURIComponent(props.workspace.slug) + '/ai-security/risk-graph?node=' + encodeURIComponent(page.value?.assetRef ?? ''))
async function refresh(cursor = 0, body?: Record<string,unknown>) {
  if (busy.value) return
  busy.value = true
  warning.value = message.value = pending.value = ''
  try {
    if (body) {
      await request(base, {method:'POST',body:JSON.stringify(body),signal:control.signal})
      message.value = '已记录本次操作。'
    }
    const next = await request<LinkPage>(base + (cursor ? '?before=' + cursor : ''), { signal:control.signal })
    if (!linkedPage(next,props.activity)) throw new InputError('活动或资料范围已变化，请重新打开处理活动。')
    page.value = next
    before.value = cursor
    proof.value = doc.value = ''
  } catch (e) {
    if (control.signal.aborted) return
    if (e instanceof ApiError && e.status === 401) emit('sessionExpired')
    warning.value = describeError(e) + (body ? ' 请重新读取状态后再操作。' : '')
    page.value = undefined
  } finally { busy.value = false }
}
function toggle(event: Event) {
  if ((event.target as HTMLDetailsElement).open && !page.value) void refresh()
}
function propose() {
  if (!page.value || !canPropose.value || !isDigest(proof.value) || !doc.value) return
  const { bindingRevision, activityRevision, classificationRevision, catalogDigest } = page.value
  void refresh(0,{ action:'propose',bindingRevision,activityRevision,classificationRevision,catalogDigest,
    days:days.value,documentRef:doc.value,evidenceDigest:proof.value })
}
function decide(action: keyof typeof commandLabels, row: DataLink) {
  if (pending.value !== action + row.id) { pending.value = action + row.id; return }
  void refresh(before.value,{action,id:row.id,evidenceDigest:row.evidenceDigest})
}
async function hash(event:Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || busy.value) return
  busy.value = true
  proof.value = warning.value = ''
  try { proof.value = await localEvidenceDigest(file) }
  catch { warning.value = '请用安全连接选择 1 字节至 16 MB 的依据文件，或直接输入摘要。' }
  finally { busy.value = false }
}
onUnmounted(() => control.abort())
</script>

<template>
  <details class="data-links" :aria-busy="busy" @toggle="toggle">
    <summary>核对资产来源、资料版本与权限路径</summary>
    <div class="page-actions">
      <button type="button" class="table-link" :disabled="busy" @click="refresh()">读取最新记录</button>
      <a v-if="page?.links.some(l => l.status === 'approved')" class="table-link" :href="actionPath">在图谱中定位资产</a>
    </div>
    <p v-if="warning" class="message message-error" role="alert">{{ warning }}</p>
    <p v-if="message" role="status">{{ message }}</p>
    <template v-if="page">
      <p v-if="!page.current">请先关联当前已发布的应用。历史关联仍可核对。</p>
      <p v-else-if="!page.verified">资产分类或来源尚未确认，请先在分类工作台核对。</p>
      <p v-else-if="!page.documents.length">此应用未声明启用的资料。</p>
      <form v-else-if="canPropose" @submit.prevent="propose">
        <p>资产 #{{ page.assetId }} · 分类 v{{ page.classificationRevision }} · 活动 v{{ page.activityRevision }}。复核通过后进入图谱，不改变执行授权。</p>
        <label>已发布资料
          <select v-model="doc" required :disabled="busy">
            <option value="">请选择资料和权限版本</option>
            <option v-for="d in page.documents" :key="d.ref" :value="d.ref">{{ d.knowledgeBase }} / {{ d.documentId }} · {{ d.version }} · {{ d.aclVersion }}</option>
          </select>
        </label>
        <label>关联依据 SHA-256
          <input v-model.trim="proof" required maxlength="64" pattern="[a-f0-9]{64}" autocomplete="off" :disabled="busy" placeholder="64 位小写十六进制" />
        </label>
        <label>在本地计算摘要，文件留在本机<input type="file" :disabled="busy" @change="hash" /></label>
        <label>有效天数，最长至工作区留存期限<input v-model.number="days" type="number" min="1" max="30" required :disabled="busy" /></label>
        <button class="button button-secondary" type="submit" :disabled="busy || !doc || !isDigest(proof)">提交独立复核</button>
      </form>
      <p v-if="!page.links.length">本页无关联记录。</p>
      <article v-for="row in page.links" :key="row.id">
        <strong>#{{ row.id }} · {{ dataStatuses[row.status] }}</strong>
        <span> · 分类 v{{ row.classificationRevision }} · 到期 {{ formatDate(row.expiresAt,true) }}</span>
        <p>发起人 #{{ row.actorId }} <span v-if="row.reviewerId"> · 复核人 #{{ row.reviewerId }}</span> <span v-if="row.revokedBy"> · 撤销人 #{{ row.revokedBy }}</span></p>
        <p v-if="row.catalogDigest === page.catalogDigest && ['pending','approved'].includes(row.status)">
          {{ page.documents.filter(d => d.ref === row.documentRef).map(d => [d.knowledgeBase,d.documentId,d.version,d.aclVersion].join(' / ')).join() }}
        </p>
        <p>资料引用 {{ row.documentRef }} · 依据 {{ row.evidenceDigest }}</p>
        <p v-if="row.categoryGap" class="message message-warning">资料声明与资产分类不一致。确认来源后将生成核查事项。</p>
        <details v-if="row.paths?.length || row.truncated">
          <summary>静态路径 {{ row.paths?.length ?? 0 }} 条{{ row.truncated ? ' · 采样受限' : '' }}</summary>
          <p v-for="(p,i) in row.paths" :key="i">主体 {{ p.principal }} → {{ p.kind === 'model' ? '模型' : '工具' }} {{ p.target }} · {{ pathReasons[p.reason] }}</p>
        </details>
        <div class="page-actions">
          <button v-for="act in linkActions(workspace.role,page.actorId,row)" :key="act" type="button" class="table-link" :disabled="busy" @click="decide(act,row)">{{ pending === act+row.id ? '确认' : '' }}{{ commandLabels[act] }}</button>
          <button v-if="pending && pending.replace(/\D/g,'') === String(row.id)" type="button" class="table-link" @click="pending=''">取消</button>
        </div>
      </article>
      <button v-if="page.links.length===30" class="table-link" type="button" :disabled="busy" @click="refresh(page.links.at(-1)!.id)">更早的记录</button>
    </template>
  </details>
</template>

<style scoped>
.data-links { border-top: 1px solid var(--line); padding-top: 12px; overflow-wrap: anywhere; }
.data-links form, .data-links article { display: grid; gap: 8px; padding-block: 12px; border-bottom: 1px solid var(--line); min-width: 0; }
.data-links label { display: grid; gap: 4px; font-size: var(--type-meta); min-width: 0; }
.data-links :is(select,input) { min-width: 0; width: 100%; max-width: 100%; }
.data-links .page-actions { gap: 14px; margin-block: 6px; }
.data-links summary { cursor: pointer; font-weight: 600; }
</style>
