<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError, assetCategoryLabels, assetBusinessLevelLabels, describeError, formatDate, request } from './api'
import { standardsByIndustry, type ClassificationStandards } from './classification-standards'
import { assetDisplayName, availableClassificationStandards, evidenceLabel, sampleRatio, type WorkbenchItem } from './classification-workbench'
import {
  activeProfile, allowedProfiles, applicableRules, blockLabels, hasGrade, hasInput, preferredRule, suggestionIssue,
  type EngineState, type AIInput, type AISuggestion,
} from './classification-recognition'
import ClassificationDialog from './ClassificationDialog.vue'
import Icon from './Icon.vue'

const props = defineProps<{
  items: WorkbenchItem[]
  engine?: EngineState
  base: string
  link: (path: string) => string
}>()
const emit = defineEmits<{ close: []; configure: []; saved: [count: number]; sessionExpired: [] }>()
interface ReviewRow {
  item: WorkbenchItem
  selected: boolean
  send: boolean
  choice: 'local' | 'ai'
  input?: AIInput
  suggestion?: AISuggestion
  generatedIn?: number
  issue?: string
}

const controller = new AbortController()
const signal = controller.signal
const rows = ref<ReviewRow[]>(props.items.map(item => ({
  item, selected: !!item.recommendation && !item.recommendation.blocked && hasGrade(item.recommendation),
  send: false, choice: 'local',
})))
const eligible = computed(() => rows.value.filter(row => row.item.recommendation && !row.item.recommendation.blocked))
const missing = computed(() => eligible.value.filter(row => !hasGrade(row.item.recommendation)))
const profileId = ref(activeProfile(props.engine)?.id)
const profiles = computed(() => allowedProfiles(props.engine))
const profile = computed(() => profiles.value.find(p => p.id === profileId.value))
const scope = ref(missing.value.length ? 'missing' : 'all')
const aiRows = computed(() => scope.value === 'missing' ? missing.value : eligible.value)
const preview = ref(false)
const preparing = ref(false)
const generating = ref(false)
const stopped = ref(false)
const completed = ref(0)
const round = ref(0)
const ready = computed(() => aiRows.value.filter(row => row.input && hasInput(row.input)))
const queue = computed(() => ready.value.filter(row => row.send))
function toggleQueue() {
  const value = queue.value.length !== ready.value.length
  for (const row of ready.value) row.send = value
}
const history = ref<AISuggestion[]>([])
const error = ref('')
const feedback = ref('')
const confirmed = ref(false)
const basis = ref<HTMLElement>()
function jumpToBasis() {
  basis.value?.focus({ preventScroll: true })
  basis.value?.scrollIntoView({ block: 'start' })
}
const saving = ref(false)
const conflict = ref(false)
const busy = computed(() => preparing.value || generating.value || saving.value)

const catalog = ref<ClassificationStandards>()
const standards = computed(() => availableClassificationStandards(catalog.value).filter(s => !s.rules.length || applicableRules(s).length))
const groups = computed(() => standardsByIndustry(standards.value))
const standardId = ref('')
const ruleId = ref('')
const standard = computed(() => standards.value.find(s => s.id === standardId.value))
const rules = computed(() => applicableRules(standard.value))
const rule = computed(() => rules.value.find(r => r.id === ruleId.value))

function grade(category?: string, level?: string) {
  return [assetCategoryLabels[category ?? ''] ?? '待判定', assetBusinessLevelLabels[level ?? ''] ?? '待判定'].join(' · ')
}
function modelLabel(suggestion: AISuggestion) {
  const found = props.engine?.profiles.find(p => p.id === suggestion.profileId && p.revision === suggestion.profileRevision)
  return (found?.name || '模型 #' + suggestion.profileId) + ' v' + suggestion.profileRevision
}
function aiIssue(row: ReviewRow) {
  return row.suggestion ? suggestionIssue(row.item, row.suggestion, props.engine, row.input) : '未生成建议'
}
function usable(row: ReviewRow) {
  return !!row.item.recommendation && !row.item.recommendation.blocked &&
    (row.choice === 'ai' ? !aiIssue(row) : hasGrade(row.item.recommendation))
}
const selectable = computed(() => rows.value.filter(usable))
const selected = computed(() => selectable.value.filter(row => row.selected))
const canSave = computed(() => !busy.value && !conflict.value && !!standard.value && (!rules.value.length || !!rule.value) && selected.value.length && confirmed.value)
function toggleAll() {
  const check = selected.value.length !== selectable.value.length
  for (const row of selectable.value) row.selected = check
}
function choose(row: ReviewRow, choice: 'local' | 'ai') {
  row.choice = choice
  row.selected = usable(row)
}
function failed(cause: unknown) {
  if (signal.aborted) return
  if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
  else error.value = describeError(cause)
}
// Invalidate confirmation once per render. A deep synchronous watch also
// traversed every candidate and profile on each individual checkbox change.
const decisions = computed(() => selected.value.map(row =>
  [row.item.asset.id, row.choice, row.choice === 'ai' ? row.suggestion?.id : ''].join('/'),
).join(','))
watch(profileId, () => { feedback.value = '' })
watch([standardId, ruleId, decisions, preview, profileId], () => { confirmed.value = false })
watch(standardId, () => { ruleId.value = preferredRule(standard.value)?.id ?? '' }, { flush: 'sync' })
async function loadStandards() {
  error.value = ''
  try {
    catalog.value = await request<ClassificationStandards>(props.base + '/standards', { signal })
    standardId.value = standards.value.find(s => s.id === catalog.value?.defaultStandardId)?.id ?? ''
  } catch (cause) { failed(cause) }
}

function inputFor(item: WorkbenchItem) {
  const params = new URLSearchParams({ assetId: String(item.asset.id), revision: String(item.revision) })
  return request<AIInput>(props.base + '/ai/input?' + params, { signal })
}
async function loadSingleHistory(row: ReviewRow) {
  try {
    const { items } = await request<{items: AISuggestion[]}>(props.base + '/ai/suggestions?assetId=' + row.item.asset.id, { signal })
    history.value = items ?? []
    if (history.value.length && activeProfile(props.engine) && !row.suggestion && !preview.value && !saving.value) {
      const input = await inputFor(row.item)
      if (!row.suggestion && !preview.value && !saving.value) {
        row.input = input
        row.suggestion = history.value.find(s => !suggestionIssue(row.item, s, props.engine, input))
      }
    }
  } catch (cause) { failed(cause) }
}
async function prepare() {
  if (!profile.value || busy.value || !aiRows.value.length) return
  preview.value = true
  error.value = ''; feedback.value = ''
  preparing.value = true
  const todo = [...aiRows.value]
  async function worker() {
    while (todo.length && !signal.aborted) {
      const row = todo.shift()!
      row.issue = ''; row.send = false
      try {
        row.input = await inputFor(row.item)
        row.send = hasInput(row.input)
        if (!row.send) row.issue = '缺少可用特征，已跳过'
      } catch (cause) {
        if (cause instanceof ApiError && cause.status === 401) { emit('sessionExpired'); return }
        row.input = undefined
        row.issue = describeError(cause)
      }
    }
  }
  try { await Promise.all(Array.from({ length: Math.min(3, todo.length) }, worker)) }
  finally { preparing.value = false }
}
async function generate() {
  const provider = profile.value
  if (!provider || busy.value || !queue.value.length || !preview.value || props.engine?.settings.mode !== 'hybrid') return
  const targets = [...queue.value]
  round.value++
  stopped.value = false; completed.value = 0
  generating.value = true
  let success = 0
  try {
    for (const row of targets) {
      if (signal.aborted || stopped.value) break
      // Keep earlier results in the history only. A failed request cannot
      // make a previous result look like it came from the selected model.
      if (row.choice === 'ai') { row.choice = 'local'; row.selected = false }
      row.suggestion = undefined
      try {
        const suggestion = await request<AISuggestion>(props.base + '/ai/suggestions', {
          method: 'POST', signal, body: JSON.stringify({
            assetId: Number(row.item.asset.id), revision: row.item.revision, inputDigest: row.input!.inputDigest,
            profileId: provider.id, profileRevision: provider.revision, engineRevision: props.engine.settings.revision,
          }),
        })
        row.issue = ''
        row.suggestion = suggestion
        row.generatedIn = round.value
        if (rows.value.length === 1) history.value = [suggestion, ...history.value].slice(0, 20)
        success++
      } catch (cause) {
        row.issue = '本次生成失败。' + describeError(cause)
        if (cause instanceof ApiError && [401, 403, 409, 429, 503].includes(cause.status)) {
          if (cause.status === 401) emit('sessionExpired')
          stopped.value = true
        }
      } finally { completed.value++ }
    }
    feedback.value = '收到 ' + success + ' 项建议，失败 ' + (completed.value - success) + ' 项，未调用 ' + (targets.length - completed.value) + ' 项。请逐项选择是否采用。'
  } finally {
    generating.value = false
    preview.value = false
  }
}

async function save() {
  if (!canSave.value) return
  const items = selected.value.map(row => {
    const source = row.choice === 'ai' ? row.suggestion! : row.item.recommendation!
    return {
      assetId: Number(row.item.asset.id), revision: row.item.revision, digest: row.item.recommendation!.digest,
      category: source.category, businessLevel: source.businessLevel,
      suggestionId: row.choice === 'ai' ? row.suggestion!.id : undefined,
    }
  })
  saving.value = true; confirmed.value = false; error.value = ''
  try {
    await request(props.base + '/assets/review-recommendations', {
      method: 'POST', signal, body: JSON.stringify({ items, standardId: standardId.value, ruleId: ruleId.value }),
    })
    emit('saved', items.length)
  } catch (cause) {
    conflict.value = cause instanceof ApiError && cause.status === 409
    if (conflict.value) error.value = '资产、识别依据或模型配置已变化，本批未写入。请关闭并刷新台账后重新复核。'
    else failed(cause)
  } finally { saving.value = false }
}
onMounted(() => {
  if (eligible.value.length) void loadStandards()
  if (rows.value.length === 1) void loadSingleHistory(rows.value[0])
})
onBeforeUnmount(() => controller.abort())
</script>
<template>
  <ClassificationDialog :title="preview ? '预览发送内容' : '复核识别建议'" wide
    :subtitle="preview ? '勾选需要发送的资产。每项单独调用一次，服务商可能收取费用。' : '逐项选择数据属性和内部级别。已确认的记录、已有依据和失效的来源受到保护。'"
    :busy="generating || saving" @close="emit('close')">
    <section v-if="preview && profile" class="cl-review">
      <div class="cl-ai-intro">
        <strong>{{ profile.name }} · {{ profile.model }}</strong>
        <p>{{ profile.baseUrl }} · {{ profile.protocol === 'responses' ? 'Responses' : 'Chat Completions' }}</p>
        <p>仅发送下方匿名特征及固定分类指令。抽样只提供命中类型、频率区间和同列验证结果。原始样本与资产名称不发送。</p>
      </div>
      <p v-if="preparing" class="empty-state" role="status">正在本地整理匿名特征…</p>
      <template v-else>
        <label v-if="aiRows.length > 1" class="cl-check cl-queue-check">
          <input type="checkbox" :checked="!!ready.length && queue.length === ready.length" :indeterminate="!!queue.length && queue.length < ready.length"
                 :disabled="generating || !ready.length" @change="toggleQueue"/>
          全选可发送项（{{ queue.length }} / {{ ready.length }}），跳过 {{ aiRows.length - ready.length }} 项
        </label>
        <div v-for="row in aiRows" :key="row.item.asset.id" class="cl-input-row">
          <label class="cl-check"><input v-model="row.send" type="checkbox" :disabled="generating || !row.input || !hasInput(row.input)"/><span :title="row.item.asset.name">{{ assetDisplayName(row.item) }}</span></label>
          <p v-if="row.issue">{{ row.issue }}</p>
          <details v-else-if="row.input" :open="aiRows.length === 1">
            <summary>查看发送内容 · {{ row.input.metadata.signals?.length ?? 0 }} 个识别标签，{{ row.input.metadata.evidence?.length ?? 0 }} 项抽样特征，{{ row.input.metadata.topics?.length ?? 0 }} 个主题，{{ row.input.metadata.fields?.length ?? 0 }} 个匿名字段</summary>
            <pre>{{ JSON.stringify(row.input.metadata, null, 2) }}</pre>
          </details>
        </div>
      </template>
    </section>
    <section v-else class="cl-review">
      <div v-if="eligible.length" class="cl-ai-bar">
        <strong><Icon name="ai"/>AI 增强</strong>
        <template v-if="activeProfile(engine)">
          <select v-model="profileId" aria-label="使用模型" :disabled="busy">
            <option v-for="p in profiles" :key="p.id" :value="p.id">{{ p.name }} · {{ p.model }}</option>
          </select>
          <select v-model="scope" aria-label="模型辅助范围" :disabled="busy">
            <option value="missing" :disabled="!missing.length">仅未识别项（{{ missing.length }}）</option>
            <option value="all">全部可复核项（{{ eligible.length }}）</option>
          </select>
          <button type="button" class="button button-secondary" :disabled="!profile || busy || !aiRows.length" @click="prepare">预览发送内容</button>
        </template>
        <template v-else>
          <p>本次使用内置策略。可接入模型补充判断。</p>
          <button type="button" class="cl-link" :disabled="busy" @click="emit('configure')">查看模型设置 <Icon name="chevron"/></button>
        </template>
      </div>
      <p v-if="feedback" role="status" class="cl-feedback">{{ feedback }}</p>
      <div class="cl-choices">
        <div class="cl-choice-head">
          <label class="cl-check">
            <input type="checkbox" :checked="!!selectable.length && selected.length === selectable.length" :indeterminate="!!selected.length && selected.length < selectable.length" :disabled="!selectable.length || busy" @change="toggleAll"/>
            选择可确认项（{{ selected.length }} / {{ rows.length }}）
          </label>
          <span>本地建议</span><span>AI 建议</span>
        </div>
        <div v-for="row in rows" :key="row.item.asset.id" class="cl-choice-row" :class="{ 'is-checked': usable(row) && row.selected }">
          <div>
            <label class="cl-check"><input v-model="row.selected" type="checkbox" :disabled="busy || !usable(row)"/><span :title="row.item.asset.name">{{ assetDisplayName(row.item) }}</span></label>
            <p v-if="row.item.recommendation?.blocked">{{ blockLabels[row.item.recommendation.blocked] }}</p>
            <details v-if="row.item.candidates?.length" class="cl-detail">
              <summary>{{ row.item.candidates[0].policyName || row.item.candidates[0].name }} · {{ row.item.candidateCount }} 条线索</summary>
              <ul><li v-for="(c, i) in row.item.candidates" :key="i">
                {{ c.policyName || c.name }} · {{ evidenceLabel(c) || c.source }}
                <template v-if="sampleRatio(c)"> · 命中 {{ sampleRatio(c) }}</template>
                <span v-if="c.corroborated && c.current !== false" class="cl-auto"> · 同列印证</span>
                <span v-if="c.current === false"> · 历史线索</span>
              </li></ul>
              <small v-if="row.item.candidates.length < row.item.candidateCount">仅列出前 {{ row.item.candidates.length }} 条，判定已计入全部有效线索。</small>
            </details>
            <a class="cl-link" :href="link('classification/' + row.item.asset.id)">单独复核</a>
          </div>
          <div>
            <label v-if="hasGrade(row.item.recommendation)" class="cl-check">
              <input type="radio" :name="'decision-' + row.item.asset.id" :checked="row.choice === 'local'" :disabled="busy || !!row.item.recommendation?.blocked" @change="choose(row, 'local')"/>
              <span><small>本地建议</small>{{ grade(row.item.recommendation?.category, row.item.recommendation?.businessLevel) }}</span>
            </label>
            <span v-else class="cl-muted">本地证据不足</span>
          </div>
          <div>
            <label v-if="row.suggestion" class="cl-check">
              <input type="radio" :name="'decision-' + row.item.asset.id" :checked="row.choice === 'ai'" :disabled="busy || !!aiIssue(row)" @change="choose(row, 'ai')"/>
              <span><small>AI 建议</small>{{ grade(row.suggestion.category, row.suggestion.businessLevel) }}</span>
            </label>
            <small v-if="row.suggestion">
              <span v-if="row.generatedIn !== round" class="cl-warn">历史建议 · </span>{{ modelLabel(row.suggestion) }} · {{ formatDate(row.suggestion.createdAt) }}
            </small>
            <small v-if="row.suggestion && aiIssue(row)" class="cl-warn">{{ aiIssue(row) }}</small>
            <small v-if="row.issue" class="cl-warn">{{ row.issue }}</small>
            <span v-else-if="!row.suggestion" class="cl-muted">{{ row.item.recommendation?.blocked ? '已保护' : '未生成' }}</span>
          </div>
        </div>
      </div>
      <details v-if="history.length" class="cl-detail cl-history">
        <summary>历史 AI 建议（{{ history.length }}）</summary>
        <ul><li v-for="entry in history" :key="entry.id">{{ grade(entry.category, entry.businessLevel) }} · {{ modelLabel(entry) }} · 资产 v{{ entry.assetRevision }} · {{ formatDate(entry.createdAt) }}</li></ul>
      </details>
      <div v-if="selectable.length" ref="basis" class="cl-review-standard" tabindex="-1" role="group" aria-label="确认采用标准">
        <div class="cl-fields">
          <label>采用标准<select v-model="standardId" :disabled="!catalog || busy">
            <option value="" disabled>{{ catalog ? '请选择适用标准' : '读取标准中…' }}</option>
            <optgroup v-for="[industry, entries] in groups" :key="industry" :label="industry">
              <option v-for="s in entries" :key="s.id" :value="s.id">{{ s.code }} · {{ s.title }}</option>
            </optgroup>
          </select></label>
          <label>适用条款<select v-model="ruleId" :disabled="!standard || !rules.length || busy">
            <option value="">{{ rules.length ? '请选择适用条款' : '无需指定条款' }}</option>
            <option v-for="r in rules" :key="r.id" :value="r.id">{{ r.clause }} · {{ r.title }}</option>
          </select></label>
        </div>
        <div v-if="rule" class="cl-rule"><p>{{ rule.criterion }}</p><p>取证要求　{{ rule.evidence }}</p></div>
        <p>此处只列出无需指定标准等级的条款。需要认定法定类别、修改级别或业务目录时，请单独复核。</p>
        <label class="cl-check"><input v-model="confirmed" type="checkbox" :disabled="!selected.length || !standard || !!(rules.length && !rule) || busy || conflict"/>我已核对所选 {{ selected.length }} 项的依据和建议，确认采用以上标准，法定类别保持待认定。</label>
      </div>
      <p v-else class="cl-feedback">当前没有可直接确认的建议。可单独复核，或补充采集依据。</p>
    </section>
    <template #footer>
      <p v-if="error" role="alert" class="cl-error">{{ error }} <button v-if="!catalog && eligible.length" class="cl-link" @click="loadStandards">重新读取标准</button></p>
      <template v-if="preview">
        <span role="status">{{ generating ? '已处理 ' + completed + ' / ' + queue.length : '将调用 ' + queue.length + ' 次' }}</span>
        <button v-if="generating" type="button" class="button button-secondary" :disabled="stopped" @click="stopped = true">{{ stopped ? '即将停止' : '完成当前项后停止' }}</button>
        <template v-else>
          <button type="button" class="button button-secondary" :disabled="preparing" @click="preview = false">返回复核</button>
          <button type="button" class="button button-primary" :disabled="preparing || !queue.length" @click="generate">授权并生成建议</button>
        </template>
      </template>
      <template v-else>
        <button v-if="rows.length > 1 && selectable.length && !confirmed && !error" type="button" class="cl-link cl-jump" :disabled="busy" @click="jumpToBasis">核对标准</button>
        <button type="button" class="button button-secondary" :disabled="busy" @click="emit('close')">关闭</button>
        <button type="button" class="button button-primary" :disabled="!canSave" @click="save">{{ saving ? '写入中…' : '确认 ' + selected.length + ' 项' }}</button>
      </template>
    </template>
  </ClassificationDialog>
</template>
