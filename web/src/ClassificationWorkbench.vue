<script setup lang="ts">
import PaginationBar from './PaginationBar.vue'
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { ApiError, assetBusinessLevelLabels, assetCategoryLabels, assetStatutoryCategoryLabels, describeError, downloadFile, formatDate, providerLabel, request, workspacePath, type Workspace } from './api'
import { standardsByIndustry, type ClassificationStandards } from './classification-standards'
import { catalogKinds } from './discovery'
import { useScenarioContext } from './scenario-context'
import { productScenarios } from './scenario-navigation'
import { assetDisplayName, availableClassificationStandards, evidenceLabel, sampleRatio, sampleScope, emptyClassificationFilters, publicationStateLabels, publicationStatusLabels, taxonomyParents, taxonomyPath, type ClassificationPublication, type ClassificationTaxonomy, type ClassificationWorkbenchPage, type WorkbenchItem } from './classification-workbench'
import ClassificationEvaluation from './ClassificationEvaluation.vue'
import { postgresSensitivityLabel } from './postgresql'
import Icon from './Icon.vue'
import ClassificationEngineSettings from './ClassificationEngineSettings.vue'
import ClassificationDialog from './ClassificationDialog.vue'
import ClassificationPolicies from './ClassificationPolicies.vue'
import ClassificationReview from './ClassificationReview.vue'
import ClassificationSampling from './ClassificationSampling.vue'
import { activeProfile, hasGrade, type AISuggestion, type EngineState } from './classification-recognition'
import './governance-workspace.css'
import './classification-console.css'

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const base = workspacePath(props.workspace.slug) + '/classification'
const active = new AbortController()
const canEdit = computed(() => ['owner', 'operator'].includes(props.workspace.role))
const canReview = computed(() => ['owner', 'reviewer'].includes(props.workspace.role))
const tabs = [
  { key: 'ledger', label: '资产台账' }, { key: 'policies', label: '识别策略' },
  { key: 'engine', label: 'AI 增强' }, { key: 'distribution', label: '分类分布' },
  { key: 'taxonomy', label: '业务目录' }, { key: 'publications', label: '发布记录' },
]
const tab = ref('ledger')
const policyKey = ref('')
const engine = ref<EngineState>()
const engineError = ref('')
const moreFilters = ref(false)
const phone = window.matchMedia('(max-width: 566px)')
const smallDisplay = ref(phone.matches)
function adaptSearch() { smallDisplay.value = phone.matches }
const sampling = ref(false)
const samplingPending = ref(false)
const pendingSearch = ref(false)
const results = ref<HTMLElement>()
const filters = reactive(emptyClassificationFilters())
const extraCount = computed(() => [filters.source, filters.system, filters.category, filters.businessLevel,
  filters.statutoryCategory, filters.taxonomyId, ['changed','unpublished'].includes(filters.status) && filters.status].filter(Boolean).length)
const filtered = computed(() => Object.values(filters).some(value => value !== ''))
const toReview = ref<WorkbenchItem[]>([])
const reviewScope = computed(() => checked.value.length ? selectedItems.value : (page.value?.items ?? []))
const aiHistory = ref<AISuggestion[]>([])
let pageRequest: AbortController | undefined
let searchTimer: number | undefined
let engineRequest = 0
const page = ref<ClassificationWorkbenchPage>()
const pageSize = ref(50)
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const notice = ref('')
const selectedId = ref('')
async function inspectClassification(item: WorkbenchItem) {
  const id = String(item.asset.id)
  selectedId.value = id
  aiHistory.value = []
  try {
    const history = await request<{items: AISuggestion[]}>(base + '/ai/suggestions?assetId=' + id, { signal: active.signal })
    if (selectedId.value === id) aiHistory.value = history.items ?? []
  } catch (cause) { if (selectedId.value === id) failed(cause) }
}
function viewPolicy(key: string) {
  selectedId.value = ''
  policyKey.value = key
  tab.value = 'policies'
}
function review(items: WorkbenchItem[]) {
  if (!canEdit.value || !items.length || busy.value || loading.value || pendingSearch.value) return
  selectedId.value = ''; notice.value = ''
  toReview.value = [...items]
}
async function saved(count: number) {
  toReview.value = []
  await load(page.value?.page ?? 1)
  notice.value = '已按各自的建议确认 ' + count + ' 项，分类历史中可查看采用依据。'
}
const checked = ref<string[]>([])
const selected = computed(() => page.value?.items.find(item => String(item.asset.id) === selectedId.value))
const selectedItems = computed(() => page.value?.items.filter(item => checked.value.includes(String(item.asset.id))) ?? [])
const allChecked = computed(() => !!page.value?.items.length && checked.value.length === page.value.items.length)
const pageCount = computed(() => Math.max(1, Math.ceil((page.value?.total ?? 0) / pageSize.value)))
const taxonomy = ref<ClassificationTaxonomy[]>([])
const activeTaxonomy = computed(() => taxonomy.value.filter(node => {
  let current: ClassificationTaxonomy | undefined = node
  const seen = new Set<string>()
  while (current) {
    if (!current.enabled || seen.has(String(current.id))) return false
    seen.add(String(current.id))
    current = current.parentId ? taxonomy.value.find(parent => parent.id === current?.parentId) : undefined
  }
  return true
}))
const objectKindLabels: Record<string, string> = { asset: '登记资产', ...catalogKinds }
const categoryLabels: Record<string, string> = { unknown: '待判定', ...assetCategoryLabels }
const levelLabels: Record<string, string> = { unknown: '待判定', ...assetBusinessLevelLabels }
const statutoryLabels: Record<string, string> = { ...assetStatutoryCategoryLabels }
const statusLabels: Record<string, string> = { needs_review: '需复核', pending: '待确认', reviewed: '人工确认', automatic: '自动识别', changed: '发布后有变化', unpublished: '尚未发布' }
const metrics = [
  { key: 'total', value: '', label: '全部资产' }, { key: 'pending', value: 'pending', label: '待确认' },
  { key: 'automatic', value: 'automatic', label: '自动识别' }, { key: 'reviewed', value: 'reviewed', label: '人工确认' },
  { key: 'needsReview', value: 'needs_review', label: '需复核' },
] as const
const distributionDimensions = [
  { key: 'category', title: '数据属性', labels: categoryLabels },
  { key: 'businessLevel', title: '企业内部敏感级别', labels: levelLabels },
  { key: 'statutoryCategory', title: '法定数据类别', labels: statutoryLabels },
] as const

const { context: scenarioContext, href: scopedHref } = useScenarioContext(props.workspace.slug)
const connectedScenarios = productScenarios
function link(path: string) {
  const assetId = path.match(/^classification\/(\d+)$/)?.[1]
  return scopedHref(path, assetId ? { assetId, activityId: scenarioContext.value.assetId === assetId ? scenarioContext.value.activityId : '' } : {})
}

function failed(cause: unknown) {
  if (active.signal.aborted) return
  if (cause instanceof ApiError && cause.status === 401) { emit('sessionExpired'); return }
  error.value = describeError(cause)
}
function clearSelection() { checked.value = []; action.value = '' }
function search() {
  clearSelection()
  pendingSearch.value = true
  window.clearTimeout(searchTimer)
  searchTimer = window.setTimeout(() => void load(), 320)
}
async function loadEngine() {
  const seq = ++engineRequest
  try {
    const state = await request<EngineState>(base + '/engine', { signal: active.signal })
    if (seq === engineRequest) { engine.value = state; engineError.value = '' }
  } catch (cause) {
    if (active.signal.aborted || seq !== engineRequest) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    else engineError.value = '模型设置读取失败'
  }
}
function updateEngine(state: EngineState) {
  engineRequest++
  engine.value = state
  engineError.value = ''
}
async function load(targetPage = 1) {
  window.clearTimeout(searchTimer)
  pendingSearch.value = false
  pageRequest?.abort()
  const operation = new AbortController()
  pageRequest = operation
  loading.value = true
  error.value = ''
  clearSelection()
  const query = new URLSearchParams({ page: String(targetPage), pageSize: String(pageSize.value) })
  for (const [key, value] of Object.entries(filters)) if (value.trim()) query.set(key, value.trim())
  try {
    const next = await request<ClassificationWorkbenchPage>(base + '/workbench?' + query, { signal: operation.signal })
    if (operation.signal.aborted) return
    if (!next.items.length && next.page > 1) {
      await load(Math.min(next.page - 1, Math.max(1, Math.ceil(next.total / pageSize.value))))
      return
    }
    page.value = next
    taxonomy.value = next.taxonomy ?? []
    selectedId.value = ''
    if (results.value) results.value.scrollTop = 0
  } catch (cause) {
    if (!operation.signal.aborted) { page.value = undefined; failed(cause) }
  } finally { if (!operation.signal.aborted) loading.value = false }
}
async function afterSampling() {
  if (busy.value || checked.value.length || action.value || toReview.value.length || selectedId.value || pendingSearch.value || tab.value !== 'ledger') {
    notice.value = '采集状态已更新。当前操作已保留，完成后请刷新台账。'
    return
  }
  await load(page.value?.page)
  if (!error.value && !sampling.value) notice.value = '采集状态已更新，已刷新台账。'
}
function filterStatus(value: string) {
  if (filters.status !== value) { filters.status = value; void load() }
}
function filterBy(key: 'category' | 'businessLevel' | 'statutoryCategory' | 'taxonomyId', value: string) {
  filters[key] = filters[key] === value ? '' : value
  tab.value = 'ledger'
  void load()
}
function reset() { moreFilters.value = false; Object.assign(filters, emptyClassificationFilters()); void load() }
function toggleAll() { checked.value = allChecked.value ? [] : (page.value?.items.map(item => String(item.asset.id)) ?? []) }
function itemPath(item: WorkbenchItem) { return [item.catalog?.database, item.catalog?.schema, item.catalog?.table, item.catalog?.field].filter(Boolean).join(' / ') }
function kindLabel(item: WorkbenchItem) { return objectKindLabels[item.catalog?.kind ?? ''] || '登记资产' }
function originLabel(item: WorkbenchItem) { return item.revision ? item.origin === 'automatic' ? '自动识别' : '已人工确认' : '待确认' }
function reviewReasons(item: WorkbenchItem) {
  const reasons: string[] = []
  if (item.catalog && !item.catalog.current) reasons.push('当前来源授权或采集批次需要更新')
  if (item.automatic?.stale) reasons.push('自动判定快照需要更新')
  if (item.automatic?.comparison === 'conflict') reasons.push('自动判定与当前分类存在差异')
  if (item.taxonomyStale) reasons.push('采用业务分类的目录版本已变化')
  if (item.needsReview && !reasons.length) reasons.push('分类后的当前来源事实需重新核对')
  return reasons
}
function facet(key: 'category' | 'businessLevel' | 'statutoryCategory' | 'source' | 'system' | 'kind') { return page.value?.facets?.[key] ?? [] }
const objectTypes = computed(() => {
  const entries = new Map(facet('kind').map(item => [item.key, item]))
  for (const kind of ['file', filters.kind]) {
    if (kind && !entries.has(kind)) entries.set(kind, { key: kind, count: 0 })
  }
  return [...entries.values()]
})

const action = ref('')
const standards = ref<ClassificationStandards>()
const standardsLoading = ref(false)
const draft = reactive({ category: 'unknown', businessLevel: 'unknown', statutoryCategory: 'unknown', standardId: '', levelCode: '', ruleId: '', taxonomyId: '' })
const standardOptions = computed(() => availableClassificationStandards(standards.value))
const standardGroups = computed(() => standardsByIndustry(standardOptions.value))
const selectedStandard = computed(() => standardOptions.value.find(item => item.id === draft.standardId))
const selectedLevel = computed(() => selectedStandard.value?.levels?.find(item => item.code === draft.levelCode))
const statutorySelection = computed({
  get: () => selectedLevel.value?.statutoryCategory ?? draft.statutoryCategory,
  set: (value: string) => { draft.statutoryCategory = value },
})
const rules = computed(() => selectedStandard.value?.rules?.filter(rule => !rule.levelCodes?.length || rule.levelCodes.includes(draft.levelCode)) ?? [])
const selectedRule = computed(() => rules.value.find(rule => rule.id === draft.ruleId))
const validStandard = computed(() => !!selectedStandard.value && (!selectedStandard.value.levels?.length || selectedLevel.value || !draft.levelCode && draft.statutoryCategory === 'unknown') && (!selectedStandard.value.rules?.length || selectedRule.value))
const confirmed = ref(false)
watch([draft, action, selectedItems], () => { confirmed.value = false }, {flush:'sync'})
const publicationIssues = computed(() => selectedItems.value.filter(item => item.needsReview || item.taxonomyStale || item.catalog && !item.catalog.current || item.automatic && (item.automatic.stale || item.automatic.comparison === 'conflict')).map(item => item.asset.name))
const publicationEligible = computed(() => !publicationIssues.value.length && selectedItems.value.length > 0 && selectedItems.value.every(item => item.revision > 0 && item.origin === 'manual' && item.asset.category && item.asset.category !== 'unknown' && item.asset.businessLevel && item.asset.businessLevel !== 'unknown' && item.standard))
async function openAction(next: string) {
  if (!selectedItems.value.length || busy.value) return
  error.value = ''; notice.value = ''; action.value = next
  if (next === 'review' && !standards.value) {
    standardsLoading.value = true
    try {
      standards.value = await request<ClassificationStandards>(base + '/standards', { signal: active.signal })
      draft.standardId = standards.value.defaultStandardId
    } catch (cause) { failed(cause) }
    finally { standardsLoading.value = false }
  }
}
async function batchReview() {
  if (!canEdit.value || !validStandard.value || busy.value || !selectedItems.value.length || !confirmed.value) return
  confirmed.value = false
  busy.value = true; error.value = ''; notice.value = ''
  try {
    await request(base + '/assets/batch-review', { method: 'POST', signal: active.signal, body: JSON.stringify({
      items: selectedItems.value.map(item => ({ assetId: Number(item.asset.id), revision: item.revision })),
      category: draft.category, businessLevel: draft.businessLevel, statutoryCategory: statutorySelection.value,
      basis: '人工确认分类分级', standardId: draft.standardId, levelCode: draft.levelCode || undefined, ruleId: draft.ruleId || undefined,
      taxonomyId: draft.taxonomyId ? Number(draft.taxonomyId) : undefined,
    }) })
    action.value = ''; await load(page.value?.page ?? 1); notice.value = '所选资产已统一确认，采用标准、经办人与分类版本已留存。'
  } catch (cause) { failed(cause) }
  finally { busy.value = false }
}
async function submitPublication() {
  if (!canEdit.value || !publicationEligible.value || busy.value || !confirmed.value) return
  confirmed.value = false
  busy.value = true; error.value = ''; notice.value = ''
  try {
    const result = await request<ClassificationPublication>(base + '/publications', { method: 'POST', signal: active.signal, body: JSON.stringify({ title: '分类分级结果', note: '', items: selectedItems.value.map(item => ({ assetId: Number(item.asset.id), revision: item.revision })) }) })
    action.value = ''; clearSelection(); tab.value = 'publications'; await loadPublications(); await choosePublication(result.id)
    notice.value = '分类快照已提交，等待未参与分类确认的人员独立复核。'
  } catch (cause) { failed(cause) }
  finally { busy.value = false }
}

const publications = ref<ClassificationPublication[]>([])
const publication = ref<ClassificationPublication>()
const publicationsLoading = ref(false)
const publicationsLoaded = ref(false)
const reviewConfirmed = ref(false)
let publicationChoice = 0
async function loadPublications() {
  publicationsLoading.value = true
  try {
    const result = await request<{ items: ClassificationPublication[] }>(base + '/publications', { signal: active.signal })
    publications.value = result.items; publicationsLoaded.value = true
    const current = result.items.find(item => item.id === publication.value?.id) ?? result.items[0]
    if (current) await choosePublication(current.id)
  } catch (cause) { failed(cause) }
  finally { publicationsLoading.value = false }
}
async function choosePublication(id: number | string) {
  const choice = ++publicationChoice
  try {
    const result = await request<ClassificationPublication>(base + '/publications/' + encodeURIComponent(id), { signal: active.signal })
    if (choice === publicationChoice) { publication.value = result; reviewConfirmed.value = false }
  } catch (cause) { failed(cause) }
}
async function reviewPublication(action: 'publish' | 'reject') {
  if (!publication.value || publication.value.status !== 'submitted' || !canReview.value || busy.value || !reviewConfirmed.value) return
  reviewConfirmed.value = false
  busy.value = true; error.value = ''; notice.value = ''
  try {
    await request(base + '/publications/' + encodeURIComponent(publication.value.id) + '/review', { method: 'POST', signal: active.signal, body: JSON.stringify({ action, note: action }) })
    await choosePublication(publication.value.id); await loadPublications(); await load(page.value?.page ?? 1)
    notice.value = action === 'publish' ? '独立复核已通过，冻结版本可供下载与下游使用。' : '该快照已退回，复核结论已保存。'
  } catch (cause) { failed(cause) }
  finally { busy.value = false }
}
async function exportPublication(format: 'csv' | 'json') {
  if (!publication.value || publication.value.status !== 'published' || busy.value) return
  busy.value = true; error.value = ''
  try { await downloadFile(base + '/publications/' + encodeURIComponent(publication.value.id) + '/export.' + format, `classification-v${publication.value.id}.${format}`, active.signal) }
  catch (cause) { failed(cause) }
  finally { busy.value = false }
}

const taxonomyForm = ref(false)
const taxonomyConflict = ref(false)
const taxonomyEditing = ref<ClassificationTaxonomy>()
const workspaceTabs = ref<HTMLElement>()
const taxonomyInput = ref<HTMLInputElement>()
const taxonomyWarning = ref<HTMLElement>()
const taxonomyTrigger = ref<HTMLElement>()
const parentOptions = computed(() => taxonomyParents(taxonomy.value, taxonomyEditing.value))
const taxonomyDraft = reactive({ name: '', description: '', parentId: '', enabled: true })
const validDescription = computed(() => {
  const reference = taxonomyDraft.description.trim()
  return !reference || /^ref-[a-f0-9]{32}$/.test(reference) ||
    (reference === taxonomyEditing.value?.description && /^~[A-Za-z0-9_-]{38}$/.test(reference))
})
const canSaveTaxonomy = computed(() =>
  canEdit.value && page.value && !loading.value && !busy.value && !taxonomyConflict.value &&
  (taxonomyEditing.value || taxonomy.value.length < 200) && taxonomyDraft.name.trim() &&
  validDescription.value && (!taxonomyDraft.parentId || parentOptions.value.some(item => String(item.id) === taxonomyDraft.parentId))
)
async function editTaxonomy(node?: ClassificationTaxonomy, event?: Event) {
  if (event) taxonomyTrigger.value = event.currentTarget as HTMLElement
  taxonomyEditing.value = node
  Object.assign(taxonomyDraft, { name: node?.name ?? '', description: node?.description ?? '', parentId: node?.parentId ? String(node.parentId) : '', enabled: node?.enabled ?? true })
  taxonomyForm.value = true; taxonomyConflict.value = false; error.value = ''; notice.value = ''
  await nextTick()
  taxonomyInput.value?.focus()
  if (window.matchMedia('(max-width: 767px)').matches) workspaceTabs.value?.scrollIntoView({ block: 'start' })
}
async function closeTaxonomy() {
  taxonomyConflict.value = false
  taxonomyForm.value = false
  const trigger = taxonomyTrigger.value
  taxonomyTrigger.value = undefined
  await nextTick()
  trigger?.focus({ preventScroll: true })
  const row = trigger?.closest('tr')
  if (row) row.scrollIntoView({ block: 'center', inline: 'nearest' })
  else trigger?.scrollIntoView({ block: 'center', inline: 'nearest' })
}
async function saveTaxonomy() {
  if (!canSaveTaxonomy.value) return
  busy.value = true; error.value = ''; notice.value = ''
  try {
    const node = taxonomyEditing.value
    await request(base + '/taxonomy' + (node ? '/' + encodeURIComponent(node.id) : ''), { method: node ? 'PUT' : 'POST', signal: active.signal, body: JSON.stringify({ name: taxonomyDraft.name.trim(), description: taxonomyDraft.description.trim(), parentId: taxonomyDraft.parentId ? Number(taxonomyDraft.parentId) : null, enabled: taxonomyDraft.enabled, ...(node ? { revision: node.revision } : {}) }) })
    await load(page.value?.page ?? 1)
    notice.value = '业务分类目录已保存。已有分类保留采用时的目录版本。'
  } catch (cause) {
    taxonomyConflict.value = cause instanceof ApiError && cause.status === 409
    if (taxonomyConflict.value) {
      await nextTick()
      taxonomyWarning.value?.focus()
    } else failed(cause)
    return
  } finally { busy.value = false }
  await closeTaxonomy()
}
async function reloadTaxonomy() {
  if (loading.value || busy.value) return
  const id = taxonomyEditing.value?.id
  await load(page.value?.page ?? 1)
  if (!page.value || !taxonomyForm.value || taxonomyEditing.value?.id !== id) return
  if (id == null) {
    taxonomyConflict.value = false
    taxonomyInput.value?.focus()
    return
  }
  const current = taxonomy.value.find(node => node.id === id)
  if (current) await editTaxonomy(current)
  else error.value = '当前分类已不可用，请取消编辑并重新选择。'
}
watch(tab, next => {
  selectedId.value = ''; error.value = ''; action.value = ''; toReview.value = []
  if (next !== 'policies') policyKey.value = ''
  if (next === 'publications' && !publicationsLoaded.value) void loadPublications()
})
watch([tab, () => filters.kind], ([next]) => {
  const url = new URL(location.href)
  const [path, raw] = url.hash.split('?')
  const query = new URLSearchParams(raw)
  if (filters.kind) query.set('kind', filters.kind)
  else query.delete('kind')
  if (next === 'ledger') query.delete('tab')
  else query.set('tab', next)
  url.hash = path + (query.size ? '?' + query : '')
  history.replaceState(history.state, '', url)
})
function readLocation() {
  const query = new URLSearchParams(location.hash.split('?')[1] ?? '')
  const kind = query.get('kind') ?? ''
  const view = query.get('tab') ?? 'ledger'
  tab.value = tabs.some(item => item.key === view) ? view : 'ledger'
  if (!kind || kind === 'asset' || Object.hasOwn(catalogKinds, kind)) filters.kind = kind
}
function applyLocation() {
  const before = filters.kind
  readLocation()
  if (before !== filters.kind) void load()
}
onMounted(() => {
  readLocation()
  void load(); void loadEngine()
  phone.addEventListener('change', adaptSearch)
  window.addEventListener('hashchange', applyLocation)
})
onBeforeUnmount(() => {
  active.abort(); pageRequest?.abort(); window.clearTimeout(searchTimer)
  phone.removeEventListener('change', adaptSearch)
  window.removeEventListener('hashchange', applyLocation)
})
</script>

<template>
  <section class="classification-workbench governance-classification cl-console" :aria-busy="loading || busy">
    <header class="cl-mast">
      <div class="cl-mark" aria-hidden="true">
        <svg viewBox="0 0 56 56" fill="none">
          <path class="cl-plane cl-plane-base" d="M5 35 28 23 51 35 28 48Z"/>
          <path class="cl-plane cl-plane-mid" d="M5 27 28 15 51 27 28 40Z"/>
          <path class="cl-plane cl-plane-top" d="M5 19 28 7 51 19 28 32Z"/>
          <path d="m17 20 7 4 14-8" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round"/>
        </svg>
      </div>
      <div class="cl-title">
        <h1>分类分级</h1>
        <p>结合名称、注释和原值抽样自动分类定级，法定类别由人工认定。</p>
      </div>
      <div class="cl-actions">
        <a class="button button-secondary" :href="link('classification/standards')"><Icon name="templates"/>标准库</a>
        <a class="button button-secondary" :href="link('classification/tools')">辅助工具</a>
        <button class="button button-secondary" type="button" :disabled="busy" @click="sampling = true"><Icon name="automation"/>{{ samplingPending ? '采集中…' : '抽样识别' }}</button>
      </div>
    </header>
    <ClassificationSampling v-if="sampling || samplingPending" :visible="sampling" :workspace="workspace" :source-url="link('discovery')" :runs-url="link('discovery?tab=runs')"
      @session-expired="emit('sessionExpired')" @close="sampling = false" @refresh="afterSampling" @pending="samplingPending = $event" @interrupted="error = $event"/>
    <nav ref="workspaceTabs" class="workspace-tabs workbench-tabs cl-tabs" aria-label="分类分级工作视图">
      <button v-for="item in tabs" :key="item.key" type="button" :disabled="busy" :aria-pressed="tab === item.key"
              :class="{ active: tab === item.key }" @click="tab = item.key">
        {{ item.label }}
        <span v-if="item.key === 'policies' && engine" class="cl-tab-count">{{ engine.local.policyCount }}</span>
        <span v-if="item.key === 'engine' && activeProfile(engine)" class="cl-ai-dot" aria-label="已开启"/>
      </button>
    </nav>
    <p v-if="error && !action && !selected" class="message message-error workbench-message" role="alert">
      {{ error }}<button v-if="!busy && !loading" type="button" class="cl-link" @click="tab === 'publications' ? loadPublications() : load(page?.page ?? 1)">重新读取</button>
    </p>
    <p v-if="notice" class="message message-success workbench-message" role="status">
      {{ notice }}<button type="button" class="cl-icon-button" aria-label="关闭提示" @click="notice = ''"><Icon name="close"/></button>
    </p>
    <template v-if="tab === 'ledger'">
      <section class="cl-surface cl-ledger" aria-label="分类资产台账">
        <div class="cl-summary">
          <div class="cl-status-tabs" role="group" aria-label="按状态筛选，数字为工作区总数">
            <button v-for="metric in metrics" :key="metric.key" type="button" :disabled="busy" :aria-pressed="filters.status === metric.value"
                    @click="filterStatus(metric.value)">{{ metric.label }} <b :title="page?.counts[metric.key]?.toLocaleString('zh-CN')">{{ page?.counts[metric.key]?.toLocaleString('zh-CN') ?? '–' }}</b></button>
          </div>
          <button class="cl-mode" type="button" @click="tab = 'engine'">
            <i :class="{ 'is-on': activeProfile(engine) }"/>{{ engineError || (activeProfile(engine) ? '本地 + AI' : '本地识别') }}<Icon name="chevron"/>
          </button>
        </div>

        <form class="cl-filters" @submit.prevent="load()">
          <div class="cl-toolbar">
            <input id="classification-q" v-model="filters.q" type="search" autocomplete="off"
                   :placeholder="smallDisplay ? '搜索资产' : '搜索资产、来源或库表字段'" title="搜索资产、来源或库表字段"
                   aria-label="搜索资产、来源或库表字段" maxlength="100" :disabled="busy" @input="search"/>
            <select id="classification-kind" v-model="filters.kind" aria-label="对象类型" :disabled="busy" @change="load()">
              <option value="">{{ smallDisplay ? '全部' : '全部对象' }}</option>
              <option v-for="entry in objectTypes" :key="entry.key" :value="entry.key">{{ objectKindLabels[entry.key] || entry.key }}（{{ entry.count }}）</option>
            </select>
            <button type="button" class="button button-secondary" :aria-expanded="moreFilters" aria-controls="cl-filter-options" @click="moreFilters = !moreFilters">
              <Icon name="filter"/>筛选{{ extraCount ? ' ' + extraCount : '' }}
            </button>
            <button v-if="filtered" type="button" class="cl-link" :disabled="busy" @click="reset">重置</button>
            <button type="button" class="cl-icon-button" aria-label="刷新台账" title="刷新台账" :disabled="loading || busy" @click="load(page?.page ?? 1); loadEngine()">
              <svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20 11a8 8 0 1 0-2 6.4M20 5v6h-6"/></svg>
            </button>
            <button v-if="canEdit" type="button" class="button button-primary cl-launch" :disabled="busy || loading || pendingSearch || !reviewScope.length" @click="review(reviewScope)">
              <Icon name="checks"/>{{ checked.length ? '复核所选 ' + checked.length + ' 项' : '复核本页建议' }}
            </button>
          </div>
          <fieldset v-show="moreFilters" id="cl-filter-options" class="workbench-filter-grid" :disabled="busy" aria-label="更多筛选条件" @change="load()">
            <label>来源<select v-model="filters.source"><option value="">全部来源</option><option v-for="entry in facet('source')" :key="entry.key" :value="entry.key">{{ entry.key || '未记录' }}（{{ entry.count }}）</option></select></label>
          <label>系统<select v-model="filters.system"><option value="">全部系统</option><option v-for="entry in facet('system')" :key="entry.key" :value="entry.key">{{ entry.key || '未记录' }}（{{ entry.count }}）</option></select></label>
          <label>数据属性<select v-model="filters.category"><option value="">全部属性</option><option v-for="(label, key) in categoryLabels" :key="key" :value="key">{{ label }}</option></select></label>
          <label>内部敏感级别<select v-model="filters.businessLevel"><option value="">全部级别</option><option v-for="(label, key) in levelLabels" :key="key" :value="key">{{ label }}</option></select></label>
          <label>法定类别<select v-model="filters.statutoryCategory"><option value="">全部类别</option><option v-for="(label, key) in statutoryLabels" :key="key" :value="key">{{ label }}</option></select></label>
          <label>确认与发布<select v-model="filters.status"><option value="">全部状态</option><option v-for="(label, key) in statusLabels" :key="key" :value="key">{{ label }}</option></select></label>
          <label>业务分类<select v-model="filters.taxonomyId"><option value="">全部业务分类</option><option v-for="node in taxonomy" :key="node.id" :value="String(node.id)">{{ taxonomyPath(node) }}{{ node.enabled ? '' : '（已停用）' }}</option></select></label>
          </fieldset>
        </form>
        <div v-if="canEdit && checked.length" class="cl-selection">
          <span role="status">已选 <strong>{{ checked.length }}</strong> 项</span>
          <button type="button" class="cl-link" @click="clearSelection">取消选择</button>
          <div class="cl-actions">
            <button class="button button-primary cl-review-shortcut" type="button" :disabled="busy || loading" @click="review(reviewScope)">复核建议</button>
            <button class="button button-secondary" type="button" :disabled="busy || loading" @click="openAction('review')">统一分类</button>
            <button class="button button-secondary" type="button" :disabled="busy || loading" @click="openAction('publish')">提交发布</button>
          </div>
        </div>
        <p v-if="loading && !page" class="empty-state" role="status">正在读取分类台账…</p>
        <div v-else-if="page?.items.length" ref="results" :inert="loading || pendingSearch" class="cl-scroll" role="region" tabindex="0" aria-label="分类台账结果">
          <table class="cl-table" role="table">
            <thead role="rowgroup">
              <tr role="row">
                <th v-if="canEdit" scope="col" class="cl-select" role="columnheader"><input type="checkbox" aria-label="选择本页全部资产"
                  :checked="allChecked" :indeterminate="!!checked.length && !allChecked" :disabled="busy || loading || pendingSearch" @change="toggleAll"/></th>
                <th scope="col" role="columnheader">资产与来源</th>
                <th scope="col" role="columnheader" class="cl-col-signal">本地识别</th>
                <th scope="col" role="columnheader" class="cl-col-grade">当前分类与级别</th>
                <th scope="col" role="columnheader" class="cl-col-status">确认与发布</th>
                <th scope="col" role="columnheader" class="cl-col-action">操作</th>
              </tr>
            </thead>
            <tbody role="rowgroup">
              <tr v-for="item in page.items" :key="item.asset.id" role="row" :class="{ 'is-checked': checked.includes(String(item.asset.id)) }">
                <td v-if="canEdit" class="cl-select" role="cell"><input v-model="checked" type="checkbox" :value="String(item.asset.id)"
                  :aria-label="'选择 ' + item.asset.name" :disabled="busy || loading || pendingSearch"/></td>
                <th role="rowheader" scope="row" class="cl-name">
                  <button type="button" class="cl-asset" :title="item.asset.name" @click="inspectClassification(item)">{{ assetDisplayName(item) }}</button>
                  <small :title="itemPath(item) || item.asset.sourceRef">{{ assetDisplayName(item) === item.asset.name ? kindLabel(item) + ' · ' : '' }}{{ item.catalog?.source || item.asset.source || item.asset.system || '未记录来源' }}</small>
                </th>
                <td role="cell" class="cl-signal">
                  <button v-if="item.candidates?.length" type="button" class="cl-signal-name" @click="inspectClassification(item)">
                    <span>{{ item.candidates[0].policyName || item.candidates[0].name }}</span>
                    <b v-if="item.candidateCount > 1">+{{ item.candidateCount - 1 }}</b>
                  </button>
                  <span v-else-if="item.automatic?.evaluation.autoApplicable">采集格式命中</span>
                  <span v-else class="cl-muted">未命中</span>
                  <small v-if="item.recommendation?.blocked === 'stale'" class="cl-warn">需更新依据</small>
                  <small v-else-if="item.origin === 'automatic' && item.revision && sampleRatio(item.candidates?.[0]) && item.recommendation?.category === item.asset.category && item.recommendation?.businessLevel === item.asset.businessLevel"
                    :class="{ 'cl-auto': item.candidates[0].corroborated }">{{ item.candidates[0].corroborated ? '同列印证' : evidenceLabel(item.candidates[0]) }} · {{ sampleRatio(item.candidates[0]) }}</small>
                  <small v-else-if="hasGrade(item.recommendation)" class="cl-proposal">建议 {{ categoryLabels[item.recommendation?.category || ''] }} · {{ levelLabels[item.recommendation?.businessLevel || ''] }}</small>
                  <small v-else>{{ item.candidateCount ? '待核对线索' : sampleScope(item) || '待补充依据' }}</small>
                </td>
                <td role="cell" class="cl-grade">
                  <span v-if="item.asset.category && item.asset.category !== 'unknown'">{{ categoryLabels[item.asset.category] }} <em v-if="item.asset.businessLevel && item.asset.businessLevel !== 'unknown'" :class="{ 'cl-warn': item.asset.businessLevel === 'confidential' }">{{ levelLabels[item.asset.businessLevel] }}</em></span>
                  <span v-else class="cl-muted">{{ item.asset.businessLevel && item.asset.businessLevel !== 'unknown' ? '待判定 · ' + levelLabels[item.asset.businessLevel] : '待判定' }}</span>
                  <small v-if="item.asset.statutoryCategory && item.asset.statutoryCategory !== 'unknown'">{{ statutoryLabels[item.asset.statutoryCategory] }}</small>
                  <small v-else-if="item.taxonomy">{{ taxonomyPath(item.taxonomy) }}</small>
                  <small v-else-if="item.standard">{{ item.standard.code }}</small>
                </td>
                <td role="cell" class="cl-status">
                  <span :class="['cl-state', item.needsReview ? 'is-alert' : item.revision ? item.origin : 'pending']">
                    {{ item.needsReview ? '需复核' : originLabel(item) }}
                  </span>
                  <small>{{ item.revision ? 'v' + item.revision + ' · ' : '' }}{{ item.publicationState === 'published' ? '已发布' : publicationStateLabels[item.publicationState] }}</small>
                </td>
                <td role="cell" class="cl-row-actions">
                  <button class="cl-link" type="button" @click="inspectClassification(item)">依据</button>
                  <button v-if="canEdit && item.recommendation && !item.recommendation.blocked" type="button" class="cl-link" :disabled="busy || loading || pendingSearch" @click="review([item])">复核</button>
                  <a v-else class="cl-link" :href="link('classification/' + item.asset.id)">{{ canEdit ? '调整' : '详情' }}</a>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div v-else-if="!loading && page" class="cl-empty">
          <Icon name="assets"/>
          <h2>{{ filtered ? '没有符合条件的资产' : '先接入需要识别的数据' }}</h2>
          <p>{{ filtered ? '换个关键词，或清空当前筛选。' : '登记资产后可按名称识别。接入数据源后，按授权范围抽样检查原值、正文片段和跨行分布。' }}</p>
          <button v-if="filtered" class="button button-secondary" @click="reset">清空筛选</button>
          <a v-else class="button button-primary" :href="link('discovery')">前往数据发现</a>
        </div>
        <PaginationBar v-if="page && page.total > 0" label="分类资产分页"
            :previous-disabled="page.page <= 1 || loading || busy" :next-disabled="page.page >= pageCount || loading || busy"
            @previous="load(page.page - 1)" @next="load(page.page + 1)">
            <strong>第 {{ (page.page ?? 1).toLocaleString('zh-CN') }} / {{ pageCount.toLocaleString('zh-CN') }} 页</strong> · 共 {{ (page.total ?? 0).toLocaleString('zh-CN') }} 项
            <template #size><label class="pagination-size-label">每页<select v-model.number="pageSize" :disabled="loading || busy" @change="load()"><option :value="25">25</option><option :value="50">50</option><option :value="100">100</option></select>项</label></template>
          </PaginationBar>
      </section>
      <div class="cl-related">
        <a :href="link('assets')">数据资产</a>
        <a :href="scopedHref('discovery?tab=rules')">数据来源与自定义规则</a>
        <a :href="scopedHref('capabilities?tab=files')">文件识别</a>
        <a :href="scopedHref('capabilities?tab=delivery')">快照交付</a>
      </div>
      <ClassificationReview v-if="toReview.length" :base="base" :engine="engine" :items="toReview" :link="link"
         @session-expired="emit('sessionExpired')" @saved="saved" @close="toReview = []" @configure="toReview = []; tab = 'engine'"/>
      <ClassificationDialog v-if="selected" :title="assetDisplayName(selected)" :subtitle="(assetDisplayName(selected) === selected.asset.name ? '资产 #' + selected.asset.id + ' · ' + kindLabel(selected) : selected.catalog?.source) + ' · ' + originLabel(selected)"
         @close="selectedId = ''">
        <div class="workbench-context-body">
          <p v-if="error" role="alert" class="message message-error">{{ error }}</p>
          <div v-if="reviewReasons(selected).length" class="cl-warning">{{ reviewReasons(selected).join('，') }}</div>
          <h3>识别依据</h3>
          <p v-if="hasGrade(selected.recommendation) && selected.recommendation?.blocked !== 'stale'" class="cl-proposal">
            本地建议为{{ categoryLabels[selected.recommendation?.category || ''] }} · {{ levelLabels[selected.recommendation?.businessLevel || ''] }}
          </p>
          <p v-if="sampleScope(selected)" class="cl-scope-note">{{ sampleScope(selected) }}。<template v-if="selected.catalog?.sampled">命中比例按每条策略的检查范围计算，同一样本可命中多条策略。</template></p>
          <details v-if="selected.catalog?.sourceId" class="cl-detail cl-provenance">
            <summary>来源 #{{ selected.catalog.sourceId }} · {{ formatDate(selected.catalog.observedAt) }}</summary>
            <p>资产别名　{{ selected.asset.name }}</p>
            <p v-if="selected.candidates?.[0]?.runId">采集批次　{{ selected.candidates[0].runId }}</p>
          </details>
          <p v-if="!selected.candidates?.length && !selected.automatic" class="cl-muted">尚无命中线索，可核对采集范围或手动补充判断。</p>
          <ul v-else-if="selected.candidates?.length" class="cl-sources">
            <li v-for="(c, index) in selected.candidates" :key="index">
              <strong>{{ c.policyName || c.name }}</strong>
              <span>{{ c.family || categoryLabels[c.category] || postgresSensitivityLabel(c.category) }} · {{ evidenceLabel(c) || providerLabel(c.source) }}</span>
              <small v-if="c.policyName && c.name !== c.policyName && c.name !== selected.asset.name && c.name !== 'text'">{{ c.name }}</small>
              <div v-if="sampleRatio(c)" class="cl-ratio">
                <meter min="0" :max="c.scannedCount" :value="c.matchCount" aria-label="样本命中比例"/>
                <span>命中 {{ sampleRatio(c) }}</span>
                <strong v-if="c.corroborated" class="cl-auto">{{ selected.catalog?.kind === 'file' ? '有表头或键名印证' : '与同列名称或注释一致' }}</strong>
              </div>
              <small v-if="c.sourceId && (!selected.catalog?.sourceId || c.current === false)">来源 #{{ c.sourceId }}<template v-if="c.runId"> · 运行 {{ c.runId }}</template></small>
              <small v-if="c.current === false" class="cl-warn">历史线索，需重新采集</small>
              <small v-if="c.observedAt && !selected.catalog?.sourceId">{{ formatDate(c.observedAt) }}</small>
              <button v-if="c.ruleKey && c.policyName" type="button" class="cl-link" @click="viewPolicy(c.ruleKey)">查看策略 · {{ c.ruleKey }} v{{ c.ruleVersion }}</button>
              <small v-else-if="c.ruleKey">{{ c.ruleKey }} v{{ c.ruleVersion }}</small>
            </li>
          </ul>
          <p v-if="selected.candidateCount > selected.candidates?.length" class="cl-muted">显示 {{ selected.candidates.length }} / {{ selected.candidateCount }} 条，判定已计入全部有效线索。</p>
          <details v-if="selected.automatic" class="workbench-evidence"><summary>自动判定与采集事实</summary><ClassificationEvaluation :automatic="selected.automatic" compact/></details>
          <details v-if="aiHistory.length" class="workbench-evidence">
            <summary>历史 AI 建议（{{ aiHistory.length }}）</summary>
            <ul><li v-for="entry in aiHistory" :key="entry.id">
              <strong>{{ categoryLabels[entry.category] }} · {{ levelLabels[entry.businessLevel] }}</strong>
              <small>模型 #{{ entry.profileId }} v{{ entry.profileRevision }} · 资产 v{{ entry.assetRevision }} · {{ formatDate(entry.createdAt) }}</small>
            </li></ul>
          </details>
          <h3>当前结论与来源</h3>
          <dl class="workbench-defs">
            <div><dt>当前分类</dt><dd>{{ categoryLabels[selected.asset.category || 'unknown'] }} · {{ levelLabels[selected.asset.businessLevel || 'unknown'] }} · 法定类别{{ statutoryLabels[selected.asset.statutoryCategory || 'unknown'] }}</dd></div>
            <div><dt>业务系统</dt><dd>{{ selected.catalog?.system || selected.asset.system || '未记录' }}</dd></div>
            <div><dt>来源</dt><dd>{{ selected.catalog?.source || selected.asset.source || (selected.asset.sourceProvider ? providerLabel(selected.asset.sourceProvider) : '资产登记') }}</dd></div>
            <div v-if="itemPath(selected) || selected.asset.sourceRef"><dt>对象路径</dt><dd>{{ itemPath(selected) || selected.asset.sourceRef || '未记录' }}</dd></div>
            <div v-if="selected.catalog"><dt>来源批次</dt><dd>{{ selected.catalog.sourceId ? (selected.catalog.current ? '当前来源观察' : '历史 / 未观察') : '业务目录登记，未关联自动采集' }}<span class="table-secondary">{{ formatDate(selected.catalog.observedAt) }}<template v-if="selected.catalog.runId"> · 运行 #{{ selected.catalog.runId }}</template></span></dd></div>
            <div><dt>采用标准</dt><dd>{{ selected.standard?.code || '尚未确认' }}<span v-if="selected.standard" class="table-secondary">{{ selected.standard.title }}</span></dd></div>
            <div v-if="selected.standard?.ruleTitle"><dt>采用规则</dt><dd>{{ selected.standard.ruleClause }} · {{ selected.standard.ruleTitle }}</dd></div>
            <div><dt>业务分类</dt><dd>{{ taxonomyPath(selected.taxonomy) }}<span v-if="selected.taxonomyStale" class="table-secondary workbench-changed">目录已调整，需核对采用版本</span></dd></div>
            <div><dt>发布状态</dt><dd>{{ publicationStateLabels[selected.publicationState] }}</dd></div>
          </dl>
          <button type="button" class="cl-link" @click="tab = 'publications'">核对发布记录与采用快照 <Icon name="chevron"/></button>
          <details class="workbench-evidence">
            <summary>按此资产进入场景检查</summary>
            <div class="workbench-scenario-actions">
              <a v-for="scene in connectedScenarios" :key="scene.id" class="cl-link" :href="scopedHref('scenarios/' + scene.id, { assetId: String(selected.asset.id), activityId: scenarioContext.assetId === String(selected.asset.id) ? scenarioContext.activityId : '' })">{{ scene.label }} <Icon name="chevron"/></a>
            </div>
          </details>
        </div>
        <template #footer>
          <a class="button button-secondary" :href="link('classification/' + selected.asset.id)">判定与变更历史</a>
          <button v-if="canEdit && selected.recommendation && !selected.recommendation.blocked" type="button" class="button button-primary" @click="review([selected])">复核建议</button>
          <a v-else-if="canEdit" class="button button-primary" :href="link('classification/' + selected.asset.id)">单独复核</a>
        </template>
      </ClassificationDialog>
      <ClassificationDialog v-if="action" :title="action === 'review' ? '统一分类' : '提交分类发布快照'" :busy="busy" wide
        :subtitle="'已选 ' + selectedItems.length + ' 项 · ' + selectedItems.slice(0, 3).map(item => item.asset.name).join('、') + (selectedItems.length > 3 ? '等' : '')"
        @close="action = ''; error = ''">
        <p v-if="error" role="alert" class="message message-error">{{ error }}</p>
        <form v-if="action === 'review'" class="workbench-action-form" @submit.prevent="batchReview"><p class="workbench-form-note">所选资产将采用相同的分类和标准。若其中一项资产的版本已变化，整批修改均不会保存。</p><p v-if="standardsLoading" role="status">正在读取可采用标准…</p><div class="workbench-form-grid"><label>采用标准<select v-model="draft.standardId" required :disabled="standardsLoading || busy" @change="draft.levelCode = ''; draft.ruleId = ''"><option value="" disabled>请选择</option><optgroup v-for="[industry, entries] in standardGroups" :key="industry" :label="industry"><option v-for="standard in entries" :key="standard.id" :value="standard.id">{{ standard.code }} · {{ standard.title }}</option></optgroup></select></label><label>标准等级<select v-model="draft.levelCode" :disabled="busy || !selectedStandard?.levels.length" @change="draft.ruleId = ''"><option value="">未选择 / 不适用</option><option v-for="level in selectedStandard?.levels" :key="level.code" :value="level.code">{{ level.label }}</option></select></label><label>采用规则<select v-model="draft.ruleId" :required="!!rules.length" :disabled="busy || !rules.length"><option value="">请选择 / 不适用</option><option v-for="rule in rules" :key="rule.id" :value="rule.id">{{ rule.clause }} · {{ rule.title }}</option></select></label><label>数据属性<select v-model="draft.category" :disabled="busy"><option v-for="(label, key) in categoryLabels" :key="key" :value="key">{{ label }}</option></select></label><label>企业内部敏感级别<select v-model="draft.businessLevel" :disabled="busy"><option v-for="(label, key) in levelLabels" :key="key" :value="key">{{ label }}</option></select></label><label>法定类别<select v-model="statutorySelection" :disabled="busy || !!selectedLevel?.statutoryCategory"><option v-for="(label, key) in statutoryLabels" :key="key" :value="key">{{ label }}</option></select><span v-if="selectedLevel?.statutoryCategory" class="field-hint">随标准等级自动选择</span></label><label class="workbench-form-wide">业务分类<select v-model="draft.taxonomyId" :disabled="busy"><option value="">保留各资产当前业务分类</option><option value="0">清除所选资产业务分类</option><option v-for="node in activeTaxonomy" :key="node.id" :value="String(node.id)">{{ taxonomyPath(node) }}</option></select></label></div>
          <div v-if="selectedStandard" class="workbench-form-note">
            <strong>{{ selectedStandard.code }} · {{ selectedStandard.title }}</strong>
            <template v-if="selectedRule">
              <p>{{ selectedRule.clause }} · {{ selectedRule.title }}</p>
              <p>{{ selectedRule.criterion }}</p>
              <p><strong>取证要求</strong>　{{ selectedRule.evidence }}</p>
            </template>
            <p v-else-if="selectedStandard.rules?.length">请先选择适用的标准等级和规则。</p>
          </div>
          <label class="decision-confirm">
            <input v-model="confirmed" required type="checkbox" :disabled="busy || standardsLoading || !validStandard">
            我已核对 {{ selectedItems.length }} 项资产的范围、采用标准和等级，确认这些资产适用同一分类结果。
          </label>
          <div class="workbench-form-actions"><button class="button button-primary" :disabled="busy || standardsLoading || !validStandard || !confirmed">{{ busy ? '正在保存…' : '确认所选 ' + selectedItems.length + ' 项资产' }}</button></div></form>
        <form v-else class="workbench-action-form" @submit.prevent="submitPublication"><p class="workbench-form-note">冻结所选资产的分类值、标准、业务分类与来源快照，提交给独立人员复核。发布通过后可导出 CSV 或 JSON 交付下游。</p><p v-if="!publicationEligible" class="message message-warning">所选资产须全部完成人工确认，并具有已知数据属性、内部级别和采用标准，来源与采用目录须仍有效。请先核对分类。</p><p v-if="publicationIssues.length" class="field-hint">来源、自动判定或业务目录需更新：{{ publicationIssues.join('、') }}</p><label v-if="publicationEligible" class="decision-confirm"><input v-model="confirmed" type="checkbox" required :disabled="busy">已核对本次 {{ selectedItems.length }} 项资产及其修订，确认冻结分类结果并提交独立复核。</label><div class="workbench-form-actions"><button class="button button-primary" :disabled="busy || !publicationEligible || !confirmed">{{ busy ? '正在提交…' : '提交独立复核' }}</button></div></form>
      </ClassificationDialog>
    </template>
    <ClassificationPolicies v-else-if="tab === 'policies'" :base="base" :discovery-url="link('discovery?tab=rules')" :initial-key="policyKey" @session-expired="emit('sessionExpired')"/>
    <ClassificationEngineSettings v-else-if="tab === 'engine'" :workspace="workspace" :initial="engine" @updated="updateEngine" @session-expired="emit('sessionExpired')" @select-asset="tab = 'ledger'"/>

    <section v-else-if="tab === 'distribution'" class="panel"><div class="panel-heading"><div><h2>工作区分类与分级分布</h2><p>按全部登记资产统计，点击一项进入对应筛选台账。各维度独立展示。</p></div></div><div class="workbench-distributions"><section v-for="dimension in distributionDimensions" :key="dimension.key"><h3>{{ dimension.title }}</h3><button v-for="entry in facet(dimension.key)" :key="entry.key" class="workbench-distribution-row" type="button" @click="filterBy(dimension.key, entry.key)"><span>{{ dimension.labels[entry.key] || entry.key }}</span><strong>{{ entry.count.toLocaleString('zh-CN') }}</strong><span class="workbench-bar-track"><span :style="{ width: Math.max(1, entry.count / Math.max(1, page?.counts.total ?? 0) * 100) + '%' }"></span></span></button><p v-if="!facet(dimension.key).length" class="empty-state">暂无登记分布。</p></section></div><div class="workbench-distribution-note"><strong>重要与核心数据 {{ page?.counts.importantOrCore != null ? page.counts.importantOrCore.toLocaleString('zh-CN') : '—' }} 项</strong><span>以已登记法定类别为准。格式命中数不作为重要或核心数据的自动认定数量。</span></div></section>

    <div v-else-if="tab === 'publications'" class="workbench-publications"><section class="panel"><div class="panel-heading"><div><h2>发布与独立复核</h2><p>展示最近 50 个不可变分类快照</p></div><button class="button button-secondary" type="button" :disabled="publicationsLoading || busy" @click="loadPublications">刷新</button></div><p v-if="publicationsLoading && !publicationsLoaded" class="empty-state" role="status">正在读取发布记录…</p><div class="workbench-publication-list"><button v-for="entry in publications" :key="entry.id" type="button" :class="{ selected: publication?.id === entry.id }" @click="choosePublication(entry.id)"><span class="workbench-publication-title"><strong>{{ entry.title }}</strong><span class="badge" :class="entry.status === 'published' ? 'status-verified' : entry.status === 'rejected' ? 'status-needs_work' : 'status-in_review'">{{ publicationStatusLabels[entry.status] || entry.status || '待评审' }}</span></span><span>{{ entry.itemCount }} 项 · {{ entry.creator }} · {{ formatDate(entry.createdAt) }}</span><span>快照 #{{ entry.id }}</span></button><p v-if="publicationsLoaded && !publications.length" class="empty-state">暂无发布快照。从资产台账选择已人工确认的资产后提交发布。</p></div></section>
      <section class="panel workbench-publication-detail"><template v-if="publication"><div class="panel-heading"><div><h2>{{ publication.title }}</h2><p>快照 #{{ publication.id }} · {{ publicationStatusLabels[publication.status] }}</p></div><div v-if="publication.status === 'published'" class="workbench-inline-actions"><button class="button button-secondary" type="button" :disabled="busy" @click="exportPublication('csv')">导出 CSV</button><button class="button button-secondary" type="button" :disabled="busy" @click="exportPublication('json')">导出 JSON</button></div></div><div class="workbench-publication-meta"><dl class="workbench-defs"><div><dt>提交人</dt><dd>{{ publication.creator }} · {{ formatDate(publication.createdAt) }}</dd></div><div><dt>发布说明</dt><dd>{{ publication.note || '未填写' }}</dd></div><div><dt>快照摘要</dt><dd class="mono">{{ publication.snapshotDigest }}</dd></div><div v-if="publication.reviewer"><dt>独立复核</dt><dd>{{ publication.reviewer }} · {{ publication.reviewedAt ? formatDate(publication.reviewedAt) : '' }}</dd></div><div v-if="publication.reviewNote"><dt>复核结论</dt><dd>{{ publication.status === 'published' ? '已发布' : publication.status === 'rejected' ? '已退回' : '待复核' }}</dd></div></dl><p class="field-hint">下列内容固定为提交时版本。后续采集或分类变更在资产台账单独显示；导出提供已发布快照，供下游校验和导入。</p></div><div v-if="publication.items?.length" class="table-scroll" role="region" tabindex="0" aria-label="发布快照资产"><table class="data-table workbench-snapshot-table"><thead><tr><th scope="col">资产</th><th scope="col">分类与级别</th><th scope="col">采用标准 / 版本</th><th scope="col">业务分类</th></tr></thead><tbody><tr v-for="item in publication.items" :key="item.asset.id"><th scope="row">{{ item.asset.name }}<span class="table-secondary">#{{ item.asset.id }} · {{ item.asset.system }}</span></th><td>{{ categoryLabels[item.asset.category || 'unknown'] }}<span class="table-secondary">{{ levelLabels[item.asset.businessLevel || 'unknown'] }} · {{ statutoryLabels[item.asset.statutoryCategory || 'unknown'] }}</span></td><td>{{ item.standard?.code || '未记录' }}<span class="table-secondary">分类 v{{ item.revision }}</span></td><td>{{ taxonomyPath(item.taxonomy) }}</td></tr></tbody></table></div><form v-if="publication.status === 'submitted' && canReview" class="workbench-review-form" @submit.prevent="reviewPublication('publish')"><h3>独立复核</h3><p class="field-hint">复核人须独立于提交人及所选资产的人工分类确认人，服务端将核验。</p><label class="decision-confirm"><input v-model="reviewConfirmed" type="checkbox" required :disabled="busy">我已核对冻结快照和适用范围，且未参与本次提交和分类确认。</label><div class="workbench-form-actions"><button class="button button-secondary" type="button" :disabled="busy || !reviewConfirmed" @click="reviewPublication('reject')">退回复核</button><button class="button button-primary" :disabled="busy || !reviewConfirmed">{{ busy ? '处理中…' : '通过复核并发布' }}</button></div></form><p v-else-if="publication.status === 'submitted'" class="workbench-publication-meta field-hint">等待有复核权限且未参与本次分类确认的人员审核。</p></template><p v-else class="empty-state">选择一份快照，查看固定版本与复核记录。</p></section>
    </div>


    <div v-else-if="tab === 'taxonomy'" class="workbench-taxonomy" :class="{ 'editing-taxonomy': taxonomyForm }">
      <section class="panel taxonomy-directory">
        <div class="panel-heading">
          <div>
            <h2>业务分类目录</h2>
            <p>{{ taxonomy.length >= 200 ? '已达到 200 个分类的上限，可编辑已有分类。' : '按业务层级组织资产，最多 200 个分类、5 层。' }}</p>
          </div>
          <button v-if="canEdit" class="button button-primary" type="button"
                  :disabled="busy || loading || !page || taxonomy.length >= 200" @click="editTaxonomy(undefined, $event)">新增分类</button>
        </div>
        <div v-if="taxonomy.length" class="table-scroll taxonomy-scroll" role="region" tabindex="0" aria-label="业务分类目录">
          <table class="data-table workbench-taxonomy-table" role="table">
            <thead role="rowgroup"><tr role="row"><th role="columnheader" scope="col">分类路径</th><th role="columnheader" scope="col">状态与版本</th><th role="columnheader" scope="col" class="table-actions">操作</th></tr></thead>
            <tbody role="rowgroup">
              <tr v-for="node in taxonomy" :key="node.id" role="row" :class="{ selected: taxonomyForm && taxonomyEditing?.id === node.id }">
                <th role="rowheader" scope="row">{{ taxonomyPath(node) }}<span class="table-secondary">节点 #{{ node.id }}</span></th>
                <td role="cell">
                  <span class="badge" :class="node.enabled ? 'status-verified' : 'status-draft'">{{ node.enabled ? '启用' : '已停用' }}</span>
                  <span class="table-secondary">目录 v{{ node.revision }}</span>
                </td>
                <td role="cell" class="table-actions">
                  <button class="table-link" type="button" :disabled="loading || busy" @click="filterBy('taxonomyId', String(node.id))">查看资产</button>
                  <button v-if="canEdit" class="table-link" type="button" :disabled="loading || busy || !page" @click="editTaxonomy(node, $event)">编辑</button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-else-if="loading" class="empty-state" role="status">正在读取分类目录…</p>
        <p v-else-if="page" class="empty-state">{{ canEdit ? '暂无分类。新增分类后，可在确认资产分类时选择。' : '暂无分类。负责人或经办人可创建业务分类。' }}</p>
      </section>

      <section class="panel workbench-taxonomy-editor">
        <template v-if="taxonomyForm">
          <div class="panel-heading">
            <div>
              <h2>{{ taxonomyEditing ? '编辑业务分类' : '新增业务分类' }}</h2>
              <p v-if="taxonomyEditing">节点 #{{ taxonomyEditing.id }} · 目录 v{{ taxonomyEditing.revision }}</p>
            </div>
          </div>
          <form class="workbench-action-form" @submit.prevent="saveTaxonomy">
            <div>
              <label>分类名称
                <input ref="taxonomyInput" v-model="taxonomyDraft.name" required maxlength="80" :disabled="busy || loading"
                       placeholder="例如 交易数据" aria-describedby="taxonomy-name-help" autocomplete="off">
              </label>
              <p class="field-hint" id="taxonomy-name-help">使用通用业务名称，省略客户名、账号及样本内容。</p>
            </div>
            <div>
              <label>上级分类
                <select v-model="taxonomyDraft.parentId" :disabled="busy || loading" aria-describedby="taxonomy-parent-help">
                  <option value="">顶层分类</option>
                  <option v-for="node in parentOptions" :key="node.id" :value="String(node.id)">{{ taxonomyPath(node) }}</option>
                </select>
              </label>
              <p id="taxonomy-parent-help" class="field-hint">已排除会导致循环或超过 5 层的选项。</p>
            </div>
            <div>
              <label>说明引用（选填）
                <input v-model="taxonomyDraft.description" :disabled="busy || loading" autocomplete="off" spellcheck="false"
                       :aria-invalid="!validDescription" aria-describedby="taxonomy-ref-help">
              </label>
              <p id="taxonomy-ref-help" class="field-hint" :class="{ 'message-error': !validDescription }">保留已有引用，或输入 ref- 加 32 位小写十六进制编号。说明原文留在本地。</p>
            </div>
            <div>
              <label class="workbench-checkbox"><input v-model="taxonomyDraft.enabled" type="checkbox" :disabled="busy || loading">启用此分类</label>
              <p class="field-hint">停用后保留历史记录，新确认的资产无法选择此分类。</p>
            </div>
            <div v-if="taxonomyConflict" class="taxonomy-conflict">
              <p ref="taxonomyWarning" tabindex="-1" class="field-hint" role="alert">目录已更新，重新读取后再保存。</p>
              <button class="button button-secondary" type="button" :disabled="busy || loading" @click="reloadTaxonomy">
                {{ taxonomyEditing ? '重新读取并替换草稿' : '重新读取目录' }}
              </button>
            </div>
            <div class="workbench-form-actions">
              <button class="button button-secondary" type="button" :disabled="busy || loading" @click="closeTaxonomy">取消</button>
              <button class="button button-primary" :disabled="!canSaveTaxonomy">{{ busy ? '保存中…' : '保存分类' }}</button>
            </div>
          </form>
        </template>
        <div v-else class="workbench-context-note">
          <h3>业务分类与法定类别分别管理</h3>
          <p>业务目录用于组织资产。确认分类时会记录目录版本。个人信息属性、保护级别和法定类别需单独判定。</p>
        </div>
      </section>
    </div>
  </section>
</template>

<style scoped>
.classification-workbench { display: grid; gap: 16px; min-width: 0; }
.workbench-message { margin: 0 0 16px; display: flex; justify-content: space-between; gap: 16px; }
.workbench-message .table-link { flex-shrink: 0; }
.workbench-filter-grid { border: 0; padding: 0; margin: 0; min-width: 0; display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 12px; }
.classification-workbench :is(.workbench-filter-grid,.workbench-action-form) label:not(.workbench-checkbox, .decision-confirm) { display: grid; gap: 6px; font-size: 12.5px; font-weight: 580; color: var(--secondary); min-width: 0; }
.classification-workbench :is(input:not([type=checkbox]), select, textarea) { min-width: 0; max-width: 100%; }
.classification-workbench textarea { width: 100%; resize: vertical; }
.workbench-changed { color: var(--violet); }
.workbench-context-body { padding: 16px; min-width: 0; }
.workbench-context-body h3 { font-size: var(--type-card-title); overflow-wrap: anywhere; }
.workbench-defs { display: grid; margin: 10px 0 16px; font-size: var(--type-caption); }
.workbench-defs > div { display: grid; grid-template-columns: 74px minmax(0, 1fr); gap: 8px; padding: 10px 0; border-bottom: 1px solid var(--line); }
.workbench-defs dt { color: var(--secondary); }
.workbench-defs dd { margin: 0; overflow-wrap: anywhere; white-space: pre-wrap; }
.workbench-context-body > .button { width: 100%; font-size: var(--type-meta); }
.workbench-context-note { padding: 18px; font-size: var(--type-meta); line-height: 1.75; }
.workbench-context-note h3 { font-size: var(--type-card-title); }
.workbench-context-note p { color: var(--secondary); margin: 8px 0 12px; max-width: 65ch; }
.workbench-context-note .table-link { display: inline-flex; align-items: center; gap: 6px; }
.workbench-evidence { margin-top: 12px; padding: 10px 14px; border: 1px solid var(--line); border-radius: 11px; background: color-mix(in srgb, var(--surface-subtle) 48%, var(--surface-solid)); font-size: var(--type-caption); }
.workbench-evidence summary { cursor: pointer; color: var(--accent); font-weight: 600; line-height: 1.7; }
.workbench-evidence[open] > summary { margin-bottom: 10px; padding-bottom: 8px; border-bottom: 1px solid var(--line); }
.workbench-evidence ul { margin: 10px 0; padding: 0; list-style: none; display: grid; gap: 10px; }
.workbench-evidence li { display: grid; gap: 3px; overflow-wrap: anywhere; }
.workbench-evidence li span, .workbench-evidence time { color: var(--secondary); }
.workbench-action-form { display: grid; gap: 16px; padding: 20px; }
.workbench-form-grid { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 16px; }
.workbench-form-grid > label { min-width: 0; align-content: start; align-self: start; }
.workbench-form-wide { grid-column: 1 / -1; }
.workbench-form-note { font-size: var(--type-caption); line-height: 1.75; color: var(--secondary); background: var(--surface-subtle); padding: 12px 14px; border-radius: 12px; border: 1px solid var(--line); margin: 0; }
.workbench-form-note p { margin: 6px 0 0; max-width: 65ch; }
.workbench-form-actions { display: flex; justify-content: flex-end; gap: 10px; flex-wrap: wrap; }
.workbench-distributions { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 22px; padding: 22px; }
.workbench-distributions > section {
  padding: 18px;
  border: 1px solid var(--card-border);
  border-radius: 14px;
  background:
    linear-gradient(90deg, var(--accent), color-mix(in srgb, var(--accent) 24%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    color-mix(in srgb, var(--surface-subtle) 42%, var(--surface-solid));
  box-shadow: var(--card-specular);
}
.workbench-distributions > section:nth-child(2) {
  background:
    linear-gradient(90deg, var(--teal), color-mix(in srgb, var(--teal) 24%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    color-mix(in srgb, var(--surface-subtle) 42%, var(--surface-solid));
}
.workbench-distributions > section:nth-child(3) {
  background:
    linear-gradient(90deg, var(--violet), color-mix(in srgb, var(--violet) 24%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    color-mix(in srgb, var(--surface-subtle) 42%, var(--surface-solid));
}
.workbench-distributions h3 { font-size: var(--type-card-title); font-weight: 660; margin-bottom: 16px; }
.workbench-distribution-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 8px 12px;
  width: 100%;
  margin: 0 0 10px;
  padding: 9px 11px;
  border: 1px solid transparent;
  border-radius: 11px;
  background: transparent;
  text-align: left;
  font: inherit;
  font-size: var(--type-meta);
  color: var(--ink);
  cursor: pointer;
  transition: background-color 160ms var(--ease-apple), border-color 160ms var(--ease-apple), transform 160ms var(--ease-apple);
}
.workbench-distribution-row:hover {
  background: color-mix(in srgb, var(--accent-soft) 56%, var(--surface-solid));
  border-color: color-mix(in srgb, var(--accent) 28%, transparent);
  transform: translateX(2px);
}
.workbench-distribution-row strong {
  font-variant-numeric: tabular-nums;
  font-weight: 680;
  padding: 1px 8px;
  border-radius: 999px;
  background: var(--surface-solid);
  border: 1px solid var(--line);
  font-size: 12px;
}
.workbench-bar-track { grid-column: 1 / -1; height: 9px; overflow: hidden; background: color-mix(in srgb, var(--line) 55%, var(--surface-subtle)); border-radius: 999px; }
.workbench-bar-track > span {
  display: block;
  height: 100%;
  background: linear-gradient(90deg, var(--accent), color-mix(in srgb, var(--accent) 72%, #7dd3fc));
  border-radius: 999px;
  box-shadow: 0 0 10px -2px color-mix(in srgb, var(--accent) 55%, transparent);
  transition: width 360ms var(--ease-apple);
}
.workbench-distributions > section:nth-child(2) .workbench-bar-track > span {
  background: linear-gradient(90deg, var(--teal), color-mix(in srgb, var(--teal) 72%, #5eead4));
  box-shadow: 0 0 10px -2px color-mix(in srgb, var(--teal) 55%, transparent);
}
.workbench-distributions > section:nth-child(3) .workbench-bar-track > span {
  background: linear-gradient(90deg, var(--violet), color-mix(in srgb, var(--violet) 72%, #c4b5fd));
  box-shadow: 0 0 10px -2px color-mix(in srgb, var(--violet) 55%, transparent);
}
.workbench-distribution-note {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 14px;
  padding: 15px 22px;
  border-top: 1px solid var(--line);
  background: radial-gradient(ellipse 45% 130% at 0% 50%, color-mix(in srgb, var(--violet) 10%, transparent), transparent 72%), color-mix(in srgb, var(--surface-subtle) 50%, transparent);
  font-size: var(--type-caption);
  color: var(--secondary);
}
.workbench-distribution-note strong {
  color: var(--ink);
  padding: 3px 10px;
  border-radius: 999px;
  background: var(--violet-soft);
  border: 1px solid color-mix(in srgb, var(--violet) 26%, transparent);
}
.workbench-publications { display: grid; grid-template-columns: 310px minmax(0, 1fr); gap: 16px; align-items: start; }
.workbench-publications > * { min-width: 0; }
.workbench-publication-list { max-height: calc(100dvh - var(--sticky-offset, 76px) - 140px); overflow-y: auto; }
.workbench-publication-list > button { display: grid; gap: 6px; width: 100%; padding: 15px 16px; border: 0; border-bottom: 1px solid var(--line); background: none; text-align: left; color: var(--secondary); font: inherit; font-size: var(--type-caption); cursor: pointer; transition: background-color 150ms var(--ease-apple); }
.workbench-publication-list > button:hover { background: var(--surface-subtle); }
.workbench-publication-list > button.selected { background: var(--accent-soft); box-shadow: inset 3px 0 var(--accent); }
.workbench-publication-title { display: flex; gap: 8px; justify-content: space-between; align-items: start; flex-wrap: wrap; }
.workbench-publication-title strong { color: var(--ink); font-size: 13px; overflow-wrap: anywhere; }
.workbench-publication-meta { padding: 2px 20px 16px; font-size: var(--type-caption); }
.workbench-publication-meta .workbench-defs > div { grid-template-columns: 85px minmax(0, 1fr); }
.workbench-snapshot-table { min-width: 620px; table-layout: fixed; }
.workbench-snapshot-table th:first-child { width: 28%; }
.workbench-snapshot-table th:nth-child(2) { width: 26%; }
.workbench-snapshot-table th:nth-child(3) { width: 22%; }
.workbench-snapshot-table th:last-child { width: 24%; }
.workbench-snapshot-table :is(th, td) { overflow-wrap: anywhere; vertical-align: top; }
.workbench-review-form { padding: 20px; border-top: 1px solid var(--line); display: grid; gap: 12px; }
.workbench-review-form h3 { font-size: var(--type-card-title); }
.workbench-taxonomy { display: grid; grid-template-columns: minmax(0, 1fr) 330px; gap: 16px; align-items: start; }
.workbench-taxonomy > * { min-width: 0; }
.workbench-taxonomy-editor { position: sticky; top: var(--sticky-offset, 76px); max-height: calc(100dvh - var(--sticky-offset, 76px) - 16px); overflow-y: auto; }
.workbench-taxonomy-editor .field-hint { margin-block: 6px 0; }
.taxonomy-conflict { display: grid; justify-items: start; gap: 10px; padding: 12px; background: var(--state-warn-bg); border-radius: 10px; }
.taxonomy-conflict [role="alert"] { margin: 0; color: var(--ink); scroll-margin-block: var(--sticky-offset, 76px); }
.taxonomy-scroll { container-type: inline-size; }
.workbench-taxonomy-table { min-width: 560px; table-layout: fixed; }
.workbench-taxonomy-table th:first-child { width: 52%; }
.workbench-taxonomy-table th:nth-child(2) { width: 22%; }
.workbench-taxonomy-table th:last-child { width: 26%; }
.workbench-taxonomy-table :is(th, td) { overflow-wrap: anywhere; vertical-align: top; }
.workbench-taxonomy-table td.table-actions button + button { margin-inline-start: 12px; }
@container (max-width: 559px) {
  .workbench-taxonomy-table thead {
    position: absolute;
    width: 1px;
    height: 1px;
    clip-path: inset(50%);
    overflow: hidden;
  }
  .workbench-taxonomy-table, .workbench-taxonomy-table tbody { display: block; min-width: 0; }
  .workbench-taxonomy-table tbody tr {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto;
    align-items: start;
    padding-block: 14px 6px;
    border-top: 1px solid var(--line);
  }
  #main-content .workbench-taxonomy-table tbody tr > :is(th,td) {
    border: 0;
    width: auto;
    padding-block: 0;
    padding-inline: var(--card-inline);
  }
  #main-content .workbench-taxonomy-table tbody tr > td:nth-child(2) { text-align: end; padding-inline-start: 0; }
  .workbench-taxonomy-table td.table-actions { grid-column: 1 / -1; }
  .workbench-taxonomy-table td.table-actions .table-link { min-height: 44px; min-width: 44px; }
}
.workbench-checkbox { display: flex; align-items: center; gap: 8px; font-size: var(--type-meta); }
.classification-workbench button.table-link { border: 0; background: none; padding: 0; font: inherit; color: var(--accent); cursor: pointer; font-size: var(--type-meta); }
.classification-workbench .table-secondary { font-size: var(--type-caption); }
.workbench-scenario-actions { margin-top: 16px; padding-top: 14px; border-top: 1px solid var(--line); display: grid; gap: 10px; font-size: var(--type-caption); }
.workbench-scenario-actions h4 { font-size: var(--type-caption); color: var(--secondary); font-weight: 600; }
.workbench-scenario-actions a { display: flex; justify-content: space-between; align-items: center; }
.workbench-scenario-actions .icon { width: 14px; height: 14px; }

@media (max-width: 1399px) {
  .workbench-publications { grid-template-columns: 270px minmax(0, 1fr); }
}
@media (max-width: 1099px) {
  .workbench-filter-grid { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .workbench-taxonomy { grid-template-columns: minmax(0, 1fr) 280px; }
  .workbench-publications { grid-template-columns: 240px minmax(0, 1fr); }
}
@media (max-width: 767px) {
  .workbench-taxonomy-editor { position: static; max-height: none; overflow: visible; }
  .editing-taxonomy > .taxonomy-directory { display: none; }
  .workbench-tabs { scroll-margin-block-start: var(--topbar-height, 60px); }
  .classification-workbench:has(.editing-taxonomy) { min-height: calc(100svh - var(--topbar-height, 60px)); }
  .workbench-filter-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .workbench-publications, .workbench-taxonomy, .workbench-distributions { grid-template-columns: minmax(0, 1fr); }
  .workbench-form-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .workbench-publication-list { max-height: 300px; }
  .workbench-distributions { gap: 16px; }
}
@media (max-width: 650px) {
  .workbench-form-grid { grid-template-columns: minmax(0, 1fr); }
  .workbench-action-form { padding: var(--card-inline); }
}
@media (prefers-reduced-motion: reduce) {
  .classification-workbench * { scroll-behavior: auto; transition: none; }
}
</style>
