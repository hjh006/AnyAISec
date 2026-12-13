<script setup lang="ts">
import ActivityFactValue from './ActivityFactValue.vue'
import ActivityFacts from './ActivityFacts.vue'
import { activityDeclaration } from './activity-declaration'
import { randomReference } from './result-fields'
import ResultReference from './ResultReference.vue'
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import { activityCheckHints, activityLabel, activityKindLabels, type Activity, type ActivityHistory, type ActivityHistoryPage, type ActivityInput } from './activity'
import { ApiError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import AIActivityApplication from './AIActivityApplication.vue'
import { canManageChecks } from './workflow'
import ChecksView from './ChecksView.vue'
import { assessmentKinds, assessmentStatuses, type Assessment } from './assessments'
import Icon from './Icon.vue'
import { useScenarioContext, withAIWorkflow } from './scenario-context'
import type { AIWorkflowKind } from './ai-workflows'

const props = defineProps<{ workspace: Workspace; activityId: string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const { context, href, setScope } = useScenarioContext(props.workspace.slug)
const scopeError = ref('')
const apiUrl = workspacePath(props.workspace.slug) + '/activities/' + encodeURIComponent(props.activityId)
const activity = ref<Activity | null>(null)
const loading = ref(true)
const loadError = ref('')
const editing = ref(false)
const saving = ref(false)
const conflict = ref(false)
const formError = ref('')
const notice = ref('')
const editHeading = ref<HTMLElement | null>(null)
const draftRevision = ref(0)
const draft = reactive<ActivityInput>({ assetId: 0, name: '', kind: 'internal', purpose: '', recipient: '', region: '', retentionPolicy: '', transferPath: '', safeguards: '' })
const references = ref<Assessment[]>([])
const referenceError = ref('')
const referenceLimit = ref(100)
async function loadReferences() {
  if (activity.value?.kind !== 'ai' || scopeError.value) return
  referenceError.value = ''
  const params = new URLSearchParams({ kind: 'ai', activityId: String(activity.value.id) })
  try {
    const result = await request<{ items: Assessment[]; limit: number }>(workspacePath(props.workspace.slug) + '/assessments?' + params, { signal: active.signal })
    references.value = result.items
    referenceLimit.value = result.limit
  } catch (error) { referenceError.value = errorText(error) }
}
const history = ref<ActivityHistory[]>([])
const historyCursor = ref<number | null>(null)
const historyLoading = ref(false)
const historyError = ref('')
const active = new AbortController()
let historyRequest: AbortController | undefined
const canEdit = computed(() => ['owner', 'operator'].includes(props.workspace.role))
function aiActionHref(page: string, workflow: AIWorkflowKind = 'data') {
  if (!activity.value) return href('activities')
  return href(withAIWorkflow(page, workflow), { activityId: String(activity.value.id), assetId: String(activity.value.assetId) })
}
const fields: { key: keyof ActivityInput; label: string }[] = [
  { key: 'assetId', label: '关联资产' }, { key: 'name', label: '活动代号' }, { key: 'kind', label: '活动类型' },
  { key: 'purpose', label: '处理目的' }, { key: 'recipient', label: '接收方 / 模型服务' }, { key: 'region', label: '处理地域' },
  { key: 'retentionPolicy', label: '保存期限与安排' }, { key: 'transferPath', label: '出境路径记录' }, { key: 'safeguards', label: '保护措施' },
]
function errorText(error: unknown) {
  if (active.signal.aborted) return ''
  if (error instanceof ApiError && error.status === 401) { emit('sessionExpired'); return '' }
  return describeError(error)
}
function applyDraft(value: Activity) {
  for (const { key } of fields) Object.assign(draft, { [key]: value[key] ?? '' })
  draftRevision.value = value.revision
}
async function load(replaceDraft = false) {
  if ((loading.value && activity.value) || saving.value) return
  loading.value = true
  if (replaceDraft) formError.value = ''
  else loadError.value = ''
  try {
    const value = await request<Activity>(apiUrl, { signal: active.signal })
    if (active.signal.aborted) return
    activity.value = value
    scopeError.value = context.value.assetId && Number(context.value.assetId) !== value.assetId || context.value.activityId && Number(context.value.activityId) !== value.id ? '链接中的资产或活动范围与本记录不一致，请返回场景重新选择。' : ''
    if (!scopeError.value) setScope({ assetId: String(value.assetId), activityId: String(value.id) })
    if (replaceDraft) { applyDraft(value); conflict.value = false; formError.value = ''; notice.value = '已重新读取当前修订，未保存的输入已替换。' }
  } catch (error) {
    if (replaceDraft) formError.value = errorText(error)
    else loadError.value = errorText(error)
  } finally { loading.value = false }
}
async function beginEdit() {
  if (scopeError.value || !canEdit.value || !activity.value?.revision || loading.value || saving.value) return
  applyDraft(activity.value); editing.value = true; conflict.value = false; formError.value = ''; notice.value = ''
  await nextTick(); editHeading.value?.focus({ preventScroll: true }); editHeading.value?.scrollIntoView({ block: 'nearest' })
}
async function save() {
  if (scopeError.value || !editing.value || !canEdit.value || !activity.value || saving.value || loading.value || conflict.value) return
  const result = activityDeclaration({...draft, assetId: activity.value.assetId}, activity.value)
  if (!result) { formError.value = '请核对活动代号和登记选项，原有引用仅可在原字段中保留。'; return }
  saving.value = true; formError.value = ''; notice.value = ''
  const input = { ...result, revision: draftRevision.value }
  try {
    const value = await request<Activity>(apiUrl, { method: 'PUT', body: JSON.stringify(input), signal: active.signal })
    if (active.signal.aborted) return
    notice.value = value.revision === draftRevision.value ? '活动内容未变化，保留当前修订。' : `活动已保存为修订 v${value.revision}。`
    activity.value = value; editing.value = false; conflict.value = false
    await loadHistory(); await loadReferences()
  } catch (error) {
    conflict.value = error instanceof ApiError && error.status === 409
    formError.value = conflict.value ? '活动已被其他人更新。未保存的输入已保留，请核对后显式重新读取当前修订。' : errorText(error)
  } finally { saving.value = false }
}
function cancelEdit() { const refresh = conflict.value; editing.value = false; conflict.value = false; formError.value = ''; notice.value = ''; if (refresh) void load() }
async function loadHistory(append = false) {
  historyRequest?.abort()
  const pending = new AbortController(); historyRequest = pending
  historyLoading.value = true; historyError.value = ''
  const query = new URLSearchParams({ limit: '50' })
  if (append && historyCursor.value !== null) query.set('before', String(historyCursor.value))
  try {
    const page = await request<ActivityHistoryPage>(apiUrl + '/history?' + query, { signal: pending.signal })
    if (pending.signal.aborted) return
    history.value = append ? [...history.value, ...page.items] : page.items
    historyCursor.value = page.nextCursor ?? null
  } catch (error) { if (!pending.signal.aborted) historyError.value = errorText(error) }
  finally { if (!pending.signal.aborted) historyLoading.value = false }
}
function changes(entry: ActivityHistory) { return fields.filter(field => String(entry.before?.[field.key] ?? '') !== String(entry.after?.[field.key] ?? '')).map(field => field.key === 'retentionPolicy' && entry.after?.kind === 'ai' ? { ...field, label: '留存和训练条款' } : field) }
function display(value: Activity | null, key: keyof ActivityInput) {
  if (!value) return '未记录'
  if (key === 'kind') return activityKindLabels[value.kind] || value.kind
  if (key === 'assetId') return (value.assetName ? value.assetName + ' · ' : '') + '#' + value.assetId
  return String(value[key] || '未记录')
}
onMounted(async () => { await load(); if (activity.value) { void loadHistory(); void loadReferences(); if (new URLSearchParams(window.location.hash.split('?')[1] ?? '').get('edit') === '1') void beginEdit() } })
onBeforeUnmount(() => { active.abort(); historyRequest?.abort() })
</script>

<template>
  <a class="back-link" :href="href('activities')"><Icon name="back" />返回处理活动</a>
  <h1 v-if="!activity" class="visually-hidden">处理活动详情</h1>
  <p v-if="loading && !activity" class="message" role="status">正在读取活动详情…</p>
  <div v-if="loadError" class="message message-error page-feedback"><p role="alert">{{ loadError }}</p><button type="button" class="button button-secondary" :disabled="loading" @click="load()">重新读取</button></div>
  <template v-if="activity">
<header class="page-header activity-detail-heading"><div><p class="eyebrow">处理活动详情</p><h1>{{ activityLabel(activity) }}</h1><p class="activity-intro">{{ activity.assetName || '资产 #' + activity.assetId }} <ResultReference v-if="activity.name?.startsWith('~')" :value="activity.name" label="活动代号" /></p></div><div class="page-actions"><a class="button button-secondary" :href="apiUrl+'/history/export'"><Icon name="download"/>导出历史</a><button v-if="canEdit && !editing" class="button button-secondary" type="button" :disabled="loading || !activity.revision" @click="beginEdit">编辑活动</button><a v-if="canManageChecks(workspace.role)" class="button button-primary" :href="href('checks/new/' + activity.id)"><Icon name="plus" />发起关联检查</a><a class="button button-secondary" :href="href('reports/' + activity.id)"><Icon name="reports" />查看活动报告</a></div></header>
    <p v-if="notice" class="message message-success page-feedback" role="status">{{notice}}</p>
    <p v-if="scopeError" class="message message-error" role="alert">{{ scopeError }}</p>
    <section v-if="!editing" class="panel activity-scope-overview" aria-labelledby="activity-scope-title">
      <div class="panel-heading"><h2 id="activity-scope-title">处理范围</h2><span v-if="activity.revision" class="badge status-draft">v{{ activity.revision }}</span></div>
      <dl>
        <div><dt><Icon name="assets" />关联资产</dt><dd>{{ activity.assetName }} · {{ activity.assetSystem }}</dd></div>
        <div><dt><Icon :name="activity.kind === 'ai' ? 'automation' : 'integrations'" />{{ activity.kind === 'ai' ? '模型服务或供应商' : '接收方' }}</dt><dd><ActivityFactValue :value="activity.recipient" label="接收方" /></dd></div>
        <div><dt><Icon name="data-flows" />{{ activity.kind === 'cross_border' ? '出境目的地' : '处理地域' }}</dt><dd><ActivityFactValue :value="activity.region" label="处理地域" /></dd></div>
      </dl>
    </section>
    <div v-if="activity.kind === 'ai' && !scopeError && !editing" class="panel page-feedback">
      <AIActivityApplication :key="activity.id + '/' + activity.revision" :workspace="workspace" :activity="activity"
        :workflow="context.workflow || 'data'" @session-expired="emit('sessionExpired')" />
    </div>
    <section v-if="activity.kind === 'ai' && !scopeError && !editing" class="panel activity-operations" aria-labelledby="activity-operations-title">
      <div class="panel-heading"><h2 id="activity-operations-title">本活动的 AI 安全操作</h2></div>
      <nav class="activity-operation-links" aria-labelledby="activity-operations-title">
        <a :href="aiActionHref('classification/' + activity.assetId)"><Icon name="classification" />核对关联资产分类</a>
        <a :href="aiActionHref('checks')"><Icon name="checks" />查看本活动检查</a>
        <a :href="aiActionHref('assessments?kind=ai')"><Icon name="reports" />查看本活动 AI 使用评估</a>
        <a :href="aiActionHref('governance-ops?kind=incident&scene=incident', 'security')"><Icon name="warning" />办理 AI 安全事件报告</a>
      </nav>
    </section>
    <div v-if="editing&&canEdit" class="activity-edit-layout form-workbench"><aside class="panel"><div class="panel-heading"><h2>修订步骤</h2></div><ol class="activity-detail-steps workflow-spine"><li>核对关联范围</li><li>更新处理目的</li><li>接收与区域</li><li>保留与保障</li></ol></aside><section class="panel activity-edit" aria-labelledby="activity-edit-title" :aria-busy="saving || loading"><div class="panel-heading"><div><h2 id="activity-edit-title" ref="editHeading" tabindex="-1">编辑活动 · 基于修订 v{{ draftRevision }}</h2><p>关联资产保持不变，保存全部已登记属性。</p></div></div><form class="activity-edit-form" @submit.prevent="save"><div v-if="formError" class="message message-error activity-edit-wide" role="alert"><p>{{ formError }}</p><button v-if="conflict" class="button button-secondary" type="button" :disabled="loading || saving" @click="load(true)">{{ loading ? '读取中…' : '重新读取并替换未保存输入' }}</button></div>
  <div class="field">
    <label for="activity-edit-name">活动代号</label>
    <select id="activity-edit-name" :value="draft.name === activity.name ? 'keep' : 'replace'" :disabled="saving || loading"
      @change="draft.name = ($event.target as HTMLSelectElement).value === 'keep' ? activity.name : 'activity-' + randomReference()">
      <option value="keep">保留现有引用</option>
      <option value="replace">更换活动代号</option>
    </select>
    <ResultReference v-if="draft.name === activity.name" :value="activity.name" label="活动代号" />
    <input v-else v-model.trim="draft.name" :disabled="saving || loading" required class="mono" aria-label="新活动代号"
      maxlength="41" pattern="activity-[0-9a-f]{32}" title="activity- 后接 32 位小写十六进制字符" autocomplete="off" spellcheck="false">
  </div>
  <div class="field"><label for="activity-edit-kind">活动类型</label><select id="activity-edit-kind" v-model="draft.kind" :disabled="saving || loading"><option v-for="(label, key) in activityKindLabels" :key="key" :value="key">{{ label }}</option></select></div><div class="activity-edit-asset activity-edit-wide">关联资产：{{ activity.assetName }} · {{ activity.assetSystem }} · #{{ activity.assetId }}</div>
  <ActivityFacts :key="draftRevision" :workspace="workspace" :current="draft" :previous="activity" :disabled="saving || loading"
    @set="(key, value) => draft[key] = value" @session-expired="emit('sessionExpired')" />
  <div class="form-actions activity-edit-wide"><button class="button button-secondary" type="button" :disabled="saving || loading" @click="cancelEdit">取消编辑</button><button class="button button-primary" type="submit" :disabled="saving || loading || conflict">{{ saving ? '保存中…' : '保存活动修订' }}</button></div></form></section><aside class="context-rail section-stack"><section class="panel"><div class="panel-heading"><h2>采用范围</h2></div><dl class="activity-side-definitions"><div><dt>编辑基线</dt><dd>v{{draftRevision}}</dd></div><div><dt>关联资产</dt><dd>{{activity.assetName}}</dd></div><div><dt>当前场景</dt><dd>{{activityKindLabels[activity.kind]}}</dd></div></dl></section><section class="panel"><div class="panel-heading"><h2>修订与重评</h2></div><p class="activity-side-note">保存实际变化会生成新修订。已采用的检查和评估保留各自时点；版本冲突时草稿保留，需要显式重新核对。</p></section></aside></div>
    <div v-if="!editing" class="workbench-grid activity-detail-layout"><div class="section-stack"><section class="panel activity-record" aria-labelledby="activity-record-title"><div class="panel-heading"><div><h2 id="activity-record-title">活动信息</h2><p>按活动记录处理事实，在关联检查中核对适用要求和证据。</p></div><span class="badge status-in_review">{{ activityKindLabels[activity.kind] || activity.kind || '处理活动' }}<span v-if="activity.revision"> · v{{ activity.revision }}</span></span></div><dl class="detail-list"><div><dt>登记时间</dt><dd class="date-text"><time :datetime="activity.createdAt">{{ formatDate(activity.createdAt) }}</time></dd></div><div v-if="activity.updatedAt"><dt>最近修订</dt><dd><time :datetime="activity.updatedAt">{{ formatDate(activity.updatedAt) }}</time></dd></div><div class="detail-wide"><dt>处理目的</dt><dd class="text-block"><ActivityFactValue :value="activity.purpose" label="处理目的" /></dd></div><div class="detail-wide"><dt>{{ activity.kind === 'ai' ? '留存和训练条款' : '保存期限与安排' }}</dt><dd class="text-block"><ActivityFactValue :value="activity.retentionPolicy" label="留存安排" /></dd></div><div v-if="activity.kind === 'cross_border' || activity.transferPath" class="detail-wide"><dt>{{ activity.kind === 'cross_border' ? '拟采用的出境路径' : '既有出境路径记录' }}</dt><dd class="text-block"><ActivityFactValue :value="activity.transferPath" label="出境路径" /></dd></div><div v-if="activity.safeguards" class="detail-wide"><dt>保护措施</dt><dd class="text-block"><ActivityFactValue :value="activity.safeguards" label="保护措施" /></dd></div></dl><div v-if="activityCheckHints[activity.kind]" class="activity-guidance"><strong>候选检查范围</strong><p>{{ activityCheckHints[activity.kind]?.scope }}</p></div></section><section class="panel activity-history" aria-labelledby="activity-history-title" :aria-busy="historyLoading"><div class="panel-heading"><div><h2 id="activity-history-title">修订历史</h2><p>逐次保留修改人、修订版本和前后变化。</p></div><div class="page-actions"><button class="button button-secondary" type="button" :disabled="historyLoading" @click="loadHistory()">刷新历史</button><a class="button button-secondary" :href="apiUrl + '/history/export'"><Icon name="download" />导出修订历史</a></div></div><p v-if="historyError" class="message message-error" role="alert">{{ historyError }}</p><p v-if="historyLoading && !history.length" class="empty-state" role="status">正在读取修订历史…</p><div v-if="history[0]?.before" class="activity-version-compare"><div><strong>v{{history[0].before.revision}} · 修改前</strong><p>{{history[0].before.name}}</p><span>{{history[0].before.purpose}}</span></div><Icon name="chevron"/><div class="activity-version-after"><strong>v{{history[0].after.revision}} · 本次修订</strong><p>{{history[0].after.name}}</p><span>{{changes(history[0]).map(field=>field.label).join('、')||'无属性差异'}}</span></div></div><div v-if="history.length" class="activity-history-list"><details v-for="(entry, index) in history" :key="entry.id" :open="index === 0"><summary><strong>修订 v{{ entry.revision }}</strong><span>{{ entry.actor }}</span><time :datetime="entry.createdAt">{{ formatDate(entry.createdAt) }}</time><span>{{ changes(entry).length }} 项属性变化</span></summary><div v-if="changes(entry).length" class="table-scroll" role="region" tabindex="0" :aria-label="'修订v' + entry.revision + '的前后变化'"><table class="data-table activity-history-table"><thead><tr><th scope="col">属性</th><th scope="col">修改前</th><th scope="col">修改后</th></tr></thead><tbody><tr v-for="field in changes(entry)" :key="field.key"><th scope="row">{{ field.label }}</th><td class="text-block"><ActivityFactValue :value="display(entry.before, field.key)" :label="field.label + '变更前'" /></td><td class="text-block"><ActivityFactValue :value="display(entry.after, field.key)" :label="field.label + '变更后'" /></td></tr></tbody></table></div><p v-else class="empty-state">该记录未包含属性差异。</p></details></div><p v-else-if="!historyLoading && !historyError" class="empty-state">尚无修订历史。保存实际变化后，会在这里保留前后版本。</p><div v-if="historyCursor !== null" class="pagination-more"><p class="pagination-summary" role="status">已读取 <strong>{{ history.length.toLocaleString('zh-CN') }}</strong> 条修订</p><button class="button button-secondary" type="button" :disabled="historyLoading" @click="loadHistory(true)">{{ historyLoading ? '读取中…' : '读取更早修订' }}</button></div></section></div><aside class="context-rail section-stack"><section class="panel"><div class="panel-heading"><h2>当前范围</h2><span class="badge status-draft">v{{activity.revision}}</span></div><dl class="activity-side-definitions"><div><dt>场景</dt><dd>{{activityKindLabels[activity.kind]}}</dd></div><div><dt>关联资产</dt><dd>{{activity.assetName}}</dd></div><div><dt>最近变更</dt><dd class="table-date">{{formatDate(activity.updatedAt||activity.createdAt)}}</dd></div></dl><div class="activity-side-links"><a class="table-link" :href="href('classification/'+activity.assetId)">查看资产分类依据</a><a class="table-link" :href="href('reports/'+activity.id)">查看活动范围报告</a></div></section><section v-if="activity.kind === 'ai' && !scopeError" class="panel"><div class="panel-heading"><h2>关联 AI 使用评估</h2></div><p v-if="referenceError" class="activity-side-note" role="alert">{{referenceError}}</p><ul v-if="references.length" class="activity-assessments"><li v-for="item in references" :key="item.id"><a :href="aiActionHref('assessments/' + item.id + '?kind=ai')">{{item.title}}</a><span class="table-secondary">{{assessmentKinds[item.kind]||item.kind}}</span><span class="badge" :class="item.stale?'status-needs_work':item.status==='approved'?'status-verified':'status-draft'">{{item.stale?'已变化待重评':assessmentStatuses[item.status]||item.status}}</span><time class="table-secondary" :datetime="item.updatedAt">{{formatDate(item.updatedAt)}}</time></li></ul><p v-else-if="!referenceError" class="activity-side-note">此活动暂无 AI 使用评估。</p><p v-if="references.length >= referenceLimit" class="activity-side-note field-hint">当前显示本活动最近 {{referenceLimit.toLocaleString('zh-CN')}} 条评估。</p><div v-if="canEdit" class="activity-side-links"><a class="table-link" :href="aiActionHref('assessments?kind=ai&create=1')">发起 AI 使用评估</a></div></section></aside></div>
    <div class="activity-related-checks"><ChecksView :workspace="workspace" :activity-id="activity.id" @session-expired="emit('sessionExpired')" /></div>
  </template>
</template>

<style scoped>
.activity-intro { display: flex; flex-wrap: wrap; align-items: center; gap: 5px 12px; }
#activity-edit-title { scroll-margin-top: 84px; }
.activity-edit, .activity-history { margin: 0; }
.activity-version-compare { display: grid; grid-template-columns: minmax(0, 1fr) 20px minmax(0, 1fr); gap: 14px; align-items: stretch; padding: 18px; }
.activity-version-compare > div { padding: 14px 16px; border: 1px solid var(--card-border); border-radius: 13px; background: color-mix(in srgb, var(--surface-subtle) 64%, var(--surface-solid)); box-shadow: var(--card-specular); min-width: 0; overflow-wrap: anywhere; font-size: var(--type-caption); }
.activity-version-compare > div.activity-version-after {
  border-color: color-mix(in srgb, var(--accent) 34%, var(--card-border));
  background:
    linear-gradient(90deg, var(--accent), color-mix(in srgb, var(--accent) 28%, transparent)) top 0 left 14px / calc(100% - 28px) 2px no-repeat,
    radial-gradient(ellipse 80% 70% at 100% 0%, color-mix(in srgb, var(--accent) 12%, transparent), transparent 70%),
    var(--surface-solid);
}
.activity-version-compare p { margin-top: 6px; line-height: 1.7; }
.activity-version-compare span { font-size: var(--type-caption); color: var(--secondary); }
.activity-version-compare > .icon { width: 16px; align-self: center; justify-self: center; color: var(--secondary); }
.activity-detail-layout > *, .activity-edit-layout > * { min-width: 0; }
.activity-detail-layout { align-items: start; grid-template-columns: minmax(0, 1fr) 316px; }
.activity-detail-layout > .context-rail { position: sticky; top: var(--sticky-offset, 76px); max-height: calc(100dvh - var(--sticky-offset, 76px) - 16px); overflow-y: auto; }
.activity-edit-layout { display: grid; grid-template-columns: 185px minmax(0, 1fr) 280px; gap: 16px; align-items: start; }
.activity-detail-steps { margin: 0; padding: 22px 20px 24px 36px; display: grid; gap: 24px; font-size: var(--type-caption); }
.activity-detail-steps > li + li::before { left: -15px; top: -17px; width: 1px; height: 20px; }
.activity-side-definitions { margin: 0; padding: 8px 18px; font-size: var(--type-caption); }
.activity-side-definitions > div { display: grid; grid-template-columns: 74px minmax(0, 1fr); gap: 10px; padding: 11px 0; border-bottom: 1px solid var(--line); }
.activity-side-definitions dt { color: var(--secondary); }
.activity-side-definitions dd { margin: 0; overflow-wrap: anywhere; }
.activity-side-note { padding: 16px 18px; font-size: var(--type-caption); line-height: 1.75; color: var(--secondary); max-width: 65ch; }
.activity-side-links { padding: 8px 18px 18px; display: grid; gap: 12px; font-size: var(--type-caption); }
.activity-assessments { list-style: none; padding: 0; margin: 0; }
.activity-assessments li { padding: 16px 18px; border-bottom: 1px solid var(--line); display: grid; gap: 7px; font-size: var(--type-caption); }
.activity-assessments .badge { justify-self: start; }
.activity-related-checks { margin-top: 24px; min-width: 0; }
.activity-record .detail-list { grid-template-columns: repeat(2, minmax(0, 1fr)); }
.activity-edit-form { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px 16px; padding: 18px; }
.activity-edit-form .field { min-width: 0; margin: 0; }
.activity-edit-wide { grid-column: 1 / -1; }
.activity-edit-form .form-actions { justify-content: flex-end; position: sticky; bottom: 0; z-index: 10; padding: 14px 18px; margin: 4px -18px -18px; border-top: 1px solid var(--line); background: color-mix(in srgb, var(--surface-solid) 88%, transparent); backdrop-filter: blur(12px); -webkit-backdrop-filter: blur(12px); border-radius: 0 0 calc(var(--radius) - 1px) calc(var(--radius) - 1px); }
.activity-edit-form .message .button { margin-top: 10px; }
.activity-edit-asset { padding: 10px 14px; background: color-mix(in srgb, var(--surface-subtle) 64%, var(--surface-solid)); border: 1px solid var(--line); border-radius: 10px; color: var(--secondary); font-size: var(--type-caption); }
.activity-history-list > details + details { border-top: 1px solid var(--line); }
.activity-history-list summary { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 14px; min-height: 44px; padding: 10px 16px; cursor: pointer; transition: background-color 150ms var(--ease-apple); }
.activity-history-list summary:hover { background: var(--surface-subtle); }
.activity-history-list details[open] > summary { border-bottom: 1px solid var(--line); background: color-mix(in srgb, var(--surface-subtle) 48%, transparent); }
.activity-history-list summary > span, .activity-history-list summary > time { color: var(--secondary); font-size: var(--type-caption); font-variant-numeric: tabular-nums; }
.activity-history-table { min-width: 34rem; table-layout: fixed; }
.activity-history-table thead th:nth-child(1) { width: 18%; }
.activity-history-table thead th:nth-child(2) { width: 41%; }
.activity-history-table thead th:nth-child(3) { width: 41%; }
.activity-detail-heading > div:first-child { min-width: 0; flex: 1; }
.activity-detail-heading h1 { overflow-wrap: anywhere; }
.activity-detail-heading > .page-actions { flex-shrink: 0; justify-content: flex-end; flex-wrap: wrap; }
.activity-scope-overview {
  background:
    linear-gradient(90deg, var(--accent), color-mix(in srgb, var(--accent) 26%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    var(--surface-solid);
}
.activity-scope-overview, .activity-operations { margin-bottom: 16px; }
.activity-operation-links { display: flex; flex-wrap: wrap; gap: 8px 10px; padding: 8px 18px 16px; }
.activity-operation-links a { display: inline-flex; align-items: center; gap: 8px; min-height: 38px; padding: 7px 14px; text-decoration: none; border-radius: 11px; border: 1px solid var(--card-border); background: color-mix(in srgb, var(--surface-subtle) 58%, var(--surface-solid)); box-shadow: var(--card-specular); color: var(--ink); font-size: 13px; font-weight: 560; transition: transform 160ms var(--ease-apple), border-color 160ms var(--ease-apple), background-color 160ms var(--ease-apple), color 160ms var(--ease-apple); }
.activity-operation-links a > .icon { color: var(--accent); flex: none; }
.activity-operation-links a:is(:hover, :focus-visible) { transform: translateY(-1px); background: var(--accent-soft); border-color: color-mix(in srgb, var(--accent) 36%, var(--card-border)); color: var(--accent); text-decoration: none; }
.activity-scope-overview dl { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); margin: 0; }
.activity-scope-overview dl > div { min-width: 0; padding: 14px 18px; }
.activity-scope-overview dl > div + div { border-inline-start: 1px solid var(--line); }
.activity-scope-overview dt { display: flex; align-items: center; gap: 8px; color: var(--secondary); font-size: 13px; }
.activity-scope-overview dt > .icon { width: 18px; height: 18px; flex: none; color: var(--accent); }
.activity-scope-overview dd { margin: 5px 0 0 26px; color: var(--ink); overflow-wrap: anywhere; }

@media (max-width: 1400px) {
  .activity-edit-layout { grid-template-columns: 160px minmax(0, 1fr) 250px; }
}
@media (max-width: 1099px) {
  .activity-detail-layout, .activity-edit-layout { grid-template-columns: minmax(0, 1fr); }
  .activity-detail-layout > .context-rail { position: static; max-height: none; overflow: visible; }
}
@media (max-width: 760px) {
  .activity-detail-heading > .page-actions { width: 100%; justify-content: flex-start; }
  .activity-scope-overview dl, .activity-edit-form, .activity-version-compare { grid-template-columns: minmax(0, 1fr); }
  .activity-scope-overview dl > div + div { border-inline-start: 0; border-block-start: 1px solid var(--line); }
  .activity-version-compare > .icon { display: none; }
}
</style>
