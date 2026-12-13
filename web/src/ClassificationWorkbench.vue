<script setup lang="ts">
import PaginationBar from './PaginationBar.vue'
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { ApiError, assetBusinessLevelLabels, assetCategoryLabels, assetStatutoryCategoryLabels, describeError, downloadFile, formatDate, providerLabel, request, workspacePath, type Workspace } from './api'
import { standardsByIndustry, type ClassificationStandards } from './classification-standards'
import { catalogKinds } from './discovery'
import { useScenarioContext } from './scenario-context'
import { productScenarios } from './scenario-navigation'
import { availableClassificationStandards, classificationCandidateMethodLabel, emptyClassificationFilters, publicationStateLabels, publicationStatusLabels, taxonomyParents, taxonomyPath, type ClassificationPublication, type ClassificationTaxonomy, type ClassificationWorkbenchPage, type WorkbenchItem } from './classification-workbench'
import ClassificationEvaluation from './ClassificationEvaluation.vue'
import { postgresSensitivityLabel } from './postgresql'
import Icon from './Icon.vue'
import ClassificationEngineSettings from './ClassificationEngineSettings.vue'
import './governance-workspace.css'

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const base = workspacePath(props.workspace.slug) + '/classification'
const active = new AbortController()
const canEdit = computed(() => ['owner', 'operator'].includes(props.workspace.role))
const canReview = computed(() => ['owner', 'reviewer'].includes(props.workspace.role))
const tab = ref('ledger')
const tabs = [{ key: 'ledger', label: '资产台账' }, { key: 'distribution', label: '分类与分级分布' }, { key: 'publications', label: '发布记录' }, { key: 'taxonomy', label: '业务分类目录' }, { key: 'engine', label: '识别引擎与 AI' }]
const initialKind=new URLSearchParams(location.hash.split('?')[1]||'').get('kind')||''
const filters = reactive({...emptyClassificationFilters(),...(['file','table','field','business','application','database'].includes(initialKind)?{kind:initialKind}:{})})
const page = ref<ClassificationWorkbenchPage>()
const pageSize = ref(50)
const loading = ref(false)
const busy = ref(false)
const error = ref('')
const notice = ref('')
const selectedId = ref('')
const contextDetails = ref<HTMLDetailsElement>()
const contextHeading = ref<HTMLElement>()
const selectedTrigger = ref<HTMLElement>()

async function inspectClassification(item: WorkbenchItem, event: Event) {
  selectedId.value = String(item.asset.id)
  selectedTrigger.value = event.currentTarget as HTMLElement
  if (contextDetails.value) contextDetails.value.open = true
  await nextTick()
  contextHeading.value?.focus({ preventScroll: true })
  contextDetails.value?.scrollIntoView({ block: 'start' })
}
function backToClassification() {
  const trigger = selectedTrigger.value
  if (contextDetails.value) contextDetails.value.open = false
  trigger?.focus({ preventScroll: true })
  trigger?.scrollIntoView({ block: 'center', inline: 'nearest' })
}
const checked = ref<string[]>([])
const selected = computed(() => page.value?.items.find(item => String(item.asset.id) === selectedId.value) ?? page.value?.items[0])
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
const statusLabels: Record<string, string> = { pending: '待确认', reviewed: '人工确认', automatic: '自动识别', changed: '发布后有变化', unpublished: '尚未发布' }
const metrics = [{ key: 'total', label: '登记资产' }, { key: 'pending', label: '待确认' }, { key: 'reviewed', label: '人工确认' }, { key: 'automatic', label: '自动识别' }, { key: 'changed', label: '发布后变化' }, { key: 'unpublished', label: '尚未发布' }] as const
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
watch(filters, clearSelection)
async function load(targetPage = 1) {
  if (loading.value) return
  loading.value = true
  error.value = ''
  clearSelection()
  const query = new URLSearchParams({ page: String(targetPage), pageSize: String(pageSize.value) })
  for (const [key, value] of Object.entries(filters)) if (value.trim()) query.set(key, value.trim())
  try {
    page.value = await request<ClassificationWorkbenchPage>(base + '/workbench?' + query, { signal: active.signal })
    selectedTrigger.value = undefined
    taxonomy.value = page.value.taxonomy ?? []
    if (!(page.value.items ?? []).some(item => String(item.asset.id) === selectedId.value)) selectedId.value = ''
  } catch (cause) { page.value = undefined; failed(cause) }
  finally { loading.value = false }
}
function filterBy(key: 'category' | 'businessLevel' | 'statutoryCategory' | 'taxonomyId', value: string) {
  filters[key] = filters[key] === value ? '' : value
  tab.value = 'ledger'
  void load()
}
function reset() { Object.assign(filters, emptyClassificationFilters()); void load() }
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
const actionHeading = ref<HTMLElement>()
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
  await nextTick()
  actionHeading.value?.focus({ preventScroll: true })
  actionHeading.value?.scrollIntoView({ block: 'start', behavior: 'smooth' })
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
watch(tab, next => { selectedTrigger.value = undefined; error.value = ''; if (next === 'publications' && !publicationsLoaded.value) void loadPublications() })
function applyDeepLinkKind(){const kind=new URLSearchParams(location.hash.split('?')[1]||'').get('kind');if(kind!==null&&['','file','table','field','business','application','database'].includes(kind)&&filters.kind!==kind){filters.kind=kind;clearSelection();void load(1)}}
onMounted(() => { void load();window.addEventListener('hashchange',applyDeepLinkKind) })
onBeforeUnmount(() => {active.abort();window.removeEventListener('hashchange',applyDeepLinkKind)})
</script>

<template>
  <section class="classification-workbench governance-classification" :aria-busy="loading || busy">

    <nav ref="workspaceTabs" class="workspace-tabs workbench-tabs" aria-label="分类分级工作视图"><button v-for="item in tabs" :key="item.key" type="button" :disabled="busy" :aria-pressed="tab === item.key" :class="{ active: tab === item.key }" @click="tab = item.key">{{ item.label }}</button></nav>
    <p v-if="error" class="message message-error workbench-message" role="alert">{{ error }}<button v-if="!busy && !loading" type="button" class="table-link" @click="tab === 'publications' ? loadPublications() : load(page?.page ?? 1)">重新读取</button></p>
    <p v-if="notice" class="message message-success workbench-message" role="status">{{ notice }}</p>

    <template v-if="tab === 'ledger'">
      <form class="panel workbench-filters" @submit.prevent="load()">
        <div class="workbench-search">
          <label for="classification-q">搜索台账<input id="classification-q" v-model="filters.q" type="search" autocomplete="off" :disabled="loading || busy" maxlength="100" placeholder="资产名、来源或库表字段"></label>
          <label for="classification-kind" class="workbench-object-type">对象类型
            <select id="classification-kind" v-model="filters.kind" :disabled="loading || busy">
              <option value="">全部对象</option>
              <option v-for="entry in objectTypes" :key="entry.key" :value="entry.key">{{ objectKindLabels[entry.key] || entry.key }}（{{ entry.count }}）</option>
            </select>
          </label>
          <div class="page-actions"><button class="button button-secondary" :disabled="loading || busy">查询</button><button class="button button-secondary" type="button" :disabled="loading || busy" @click="reset">重置</button></div>
        </div>
        <details class="governance-filter-options"><summary>筛选来源、分类与发布状态</summary>        <fieldset class="workbench-filter-grid" :disabled="loading || busy"><legend class="visually-hidden">分类台账筛选条件</legend>
          <label>来源<select v-model="filters.source"><option value="">全部来源</option><option v-for="entry in facet('source')" :key="entry.key" :value="entry.key">{{ entry.key || '未记录' }}（{{ entry.count }}）</option></select></label>
          <label>系统<select v-model="filters.system"><option value="">全部系统</option><option v-for="entry in facet('system')" :key="entry.key" :value="entry.key">{{ entry.key || '未记录' }}（{{ entry.count }}）</option></select></label>
          <label>数据属性<select v-model="filters.category"><option value="">全部属性</option><option v-for="(label, key) in categoryLabels" :key="key" :value="key">{{ label }}</option></select></label>
          <label>内部敏感级别<select v-model="filters.businessLevel"><option value="">全部级别</option><option v-for="(label, key) in levelLabels" :key="key" :value="key">{{ label }}</option></select></label>
          <label>法定类别<select v-model="filters.statutoryCategory"><option value="">全部类别</option><option v-for="(label, key) in statutoryLabels" :key="key" :value="key">{{ label }}</option></select></label>
          <label>确认与发布<select v-model="filters.status"><option value="">全部状态</option><option v-for="(label, key) in statusLabels" :key="key" :value="key">{{ label }}</option></select></label>
          <label>业务分类<select v-model="filters.taxonomyId"><option value="">全部业务分类</option><option v-for="node in taxonomy" :key="node.id" :value="String(node.id)">{{ taxonomyPath(node) }}{{ node.enabled ? '' : '（已停用）' }}</option></select></label>
        </fieldset></details>
      </form>
      <div class="workbench-body">
        <section class="panel workbench-ledger" aria-labelledby="workbench-ledger-title">
          <div class="panel-heading"><div><h2 id="workbench-ledger-title">分类分级资产台账</h2><p>{{ page ? '本次条件共 ' + page.total.toLocaleString('zh-CN') + ' 项 · 当前页 ' + page.items.length.toLocaleString('zh-CN') + ' 项' : '按来源与对象逐项核对分类结果' }}</p></div><button class="button button-secondary" type="button" :disabled="loading || busy" @click="load(page?.page ?? 1)"><Icon name="automation"/>刷新</button></div>
          <div class="workbench-selection"><span>当前页已选 <strong>{{ checked.length.toLocaleString('zh-CN') }}</strong> 项</span><div v-if="canEdit" class="workbench-inline-actions"><button class="button button-secondary" type="button" :disabled="!checked.length || busy || loading" @click="openAction('review')">批量确认</button><button class="button button-secondary" type="button" :disabled="!checked.length || busy || loading" @click="openAction('publish')">提交发布</button></div><span v-else class="field-hint">当前角色可查看{{ canReview ? '与独立复核' : '' }}</span></div>
          <p v-if="loading && !page" class="empty-state" role="status">正在读取分类台账…</p>
          <div v-else-if="page?.items.length" class="table-scroll workbench-ledger-scroll" role="region" tabindex="0" aria-label="分类台账明细表">
            <table class="data-table workbench-table governance-classification-table"><thead><tr><th scope="col" class="check-cell"><input type="checkbox" :checked="allChecked" aria-label="选择当前页全部资产" :disabled="busy||loading" @change="toggleAll"></th><th scope="col">资产 / 来源</th><th scope="col">识别候选</th><th scope="col">确认属性</th><th scope="col">当前来源</th><th scope="col">发布采用</th><th scope="col" class="table-actions">操作</th></tr></thead><tbody><tr v-for="item in page.items" :key="item.asset.id" :class="{selected:selected?.asset.id===item.asset.id}"><td class="check-cell"><input v-model="checked" type="checkbox" :value="String(item.asset.id)" :aria-label="'选择'+item.asset.name" :disabled="busy||loading"></td><th scope="row"><button class="workbench-select" type="button" :aria-pressed="selected?.asset.id===item.asset.id" aria-controls="classification-context" @click="inspectClassification(item, $event)"><Icon :name="item.catalog?.kind==='application'?'api-security':'assets'"/>{{item.asset.name}}</button><span class="table-secondary">{{kindLabel(item)}} · {{item.catalog?.source||item.asset.source||'来源未记录'}}</span><span class="table-secondary">{{taxonomyPath(item.taxonomy)}}</span></th><td><span class="badge" :class="item.candidateCount?'status-in_review':'status-draft'">{{(item.candidateCount ?? 0).toLocaleString('zh-CN')}} 项识别线索</span><span class="table-secondary">{{(item.candidates ?? []).slice(0,2).map(candidate=>categoryLabels[candidate.category]||postgresSensitivityLabel(candidate.category)).join('、')||'尚无可采用候选'}}</span><span class="table-secondary mono"><template v-for="(segment, index) in (itemPath(item) || item.asset.sourceRef || '对象路径未记录').split(/(?<=[./])/)" :key="index"><wbr v-if="index">{{ segment }}</template></span></td><td><span class="badge" :class="item.revision&&item.origin==='manual'?'status-verified':'status-draft'">{{originLabel(item)}} · v{{item.revision}}</span><span class="table-secondary">{{categoryLabels[item.asset.category||'unknown']||'待判定'}} · {{levelLabels[item.asset.businessLevel||'unknown']||'待分级'}}</span><span class="table-secondary">法定类别：{{statutoryLabels[item.asset.statutoryCategory||'unknown']||'待认定'}}</span></td><td><span class="badge" :class="reviewReasons(item).length?'status-needs_work':'status-draft'">{{reviewReasons(item).length?'来源或采用需复核':item.catalog?.current?'当前批次记录':'当前性待核实'}}</span><span class="table-secondary table-date">{{item.catalog?.observedAt?formatDate(item.catalog.observedAt):'未取得来源观察时间'}}</span><span v-if="item.taxonomyStale" class="table-secondary">业务目录已调整</span></td><td><span class="badge" :class="item.publicationState==='changed'?'status-needs_work':'status-draft'">{{publicationStateLabels[item.publicationState] || item.publicationState || '未发布'}}</span><span class="table-secondary">标准：<span class="workbench-std-code">{{item.standard?.code||'尚未采用'}}</span></span></td><td class="table-actions"><a class="table-link" :href="link('classification/'+item.asset.id)">{{canEdit?'确认 / 依据':'查看依据'}}<Icon name="chevron"/></a></td></tr></tbody></table>
          </div><p v-else-if="!loading" class="empty-state">当前条件下没有分类资产。调整筛选，或先完成来源采集。</p>
          <PaginationBar v-if="page" label="分类资产分页"
            :previous-disabled="page.page <= 1 || loading || busy" :next-disabled="page.page >= pageCount || loading || busy"
            @previous="load(page.page - 1)" @next="load(page.page + 1)">
            <strong>第 {{ (page.page ?? 1).toLocaleString('zh-CN') }} / {{ pageCount.toLocaleString('zh-CN') }} 页</strong> · 共 {{ (page.total ?? 0).toLocaleString('zh-CN') }} 项
            <template #size><label class="pagination-size-label">每页<select v-model.number="pageSize" :disabled="loading || busy" @change="load()"><option :value="25">25</option><option :value="50">50</option><option :value="100">100</option></select>项</label></template>
          </PaginationBar>
        </section>

      </div>

      <section v-if="selected" class="panel governance-adoption-chain"><div class="panel-heading"><div><h2>采用链路 · {{selected.asset.name}}</h2><p>候选、确认与发布是独立记录；此处不以阶段位置表示已完成。</p></div><a class="table-link" :href="link('classification/'+selected.asset.id)">查看真实修订历史</a></div><div class="governance-adoption-cards"><article><h3><Icon name="classification"/>识别候选</h3><strong>{{ (selected.candidateCount ?? 0).toLocaleString('zh-CN') }} 项来源线索</strong><p>{{selected.candidates[0]?.name||'尚无识别候选'}}</p><small>{{selected.candidates[0]?.observedAt?formatDate(selected.candidates[0].observedAt):'来源时点未取得'}}</small></article><Icon name="arrow"/><article><h3><Icon name="checks"/>分类确认</h3><strong>{{originLabel(selected)}} · v{{selected.revision}}</strong><p>{{selected.standard?.title||'采用标准未确认'}}</p><small>{{selected.standard?.ruleClause||'适用规则待核实'}} · {{categoryLabels[selected.asset.category||'unknown']||'待判定'}}</small></article><Icon name="arrow"/><article><h3><Icon name="reports"/>独立发布</h3><strong>{{publicationStateLabels[selected.publicationState]}}</strong><p>分类修订与冻结发布分别保存。</p><button class="table-link" type="button" @click="tab='publications'">核对发布记录与采用快照</button></article></div></section>
    <details class="panel governance-secondary"><summary>工作区分类计数与能力入口</summary>    <dl class="workbench-metrics" aria-label="工作区分类统计"><div v-for="metric in metrics" :key="metric.key" class="glass-spotlight"><dt>{{ metric.label }}</dt><dd>{{ page?.counts[metric.key] != null ? page.counts[metric.key].toLocaleString('zh-CN') : '—' }}</dd></div></dl>
    <p class="workbench-capability-link"><a :href="scopedHref('discovery')">数据来源与识别规则</a> · <a :href="scopedHref('capabilities?tab=files')">文件识别</a> · <a :href="scopedHref('capabilities?tab=delivery')">已发布快照交付</a></p>
</details>
<details id="classification-context" ref="contextDetails" class="panel governance-secondary"><summary>所选资产的完整来源、判定与场景入口</summary>        <aside class="context-rail workbench-context"><section class="panel"><div class="panel-heading"><div><h2 ref="contextHeading" tabindex="-1">判定与来源</h2><p>核对本次采用的依据</p></div>
          <button v-if="selectedTrigger?.isConnected" type="button" class="table-link" @click="backToClassification">返回所选行</button>
        </div><template v-if="selected"><div class="workbench-context-body"><h3>{{ selected.asset.name }}</h3><dl class="workbench-defs"><div><dt>资产身份</dt><dd>#{{ selected.asset.id }} · {{ kindLabel(selected) }}</dd></div><div><dt>来源</dt><dd>{{ selected.catalog?.source || selected.asset.source || '未记录' }}</dd></div><div><dt>对象路径</dt><dd>{{ itemPath(selected) || selected.asset.sourceRef || '未记录' }}</dd></div><div v-if="selected.catalog"><dt>来源批次</dt><dd>{{ selected.catalog.sourceId ? (selected.catalog.current ? '当前来源观察' : '历史 / 未观察') : '业务目录登记，未关联自动采集' }}<span class="table-secondary">{{ formatDate(selected.catalog.observedAt) }}<template v-if="selected.catalog.runId"> · 运行 #{{ selected.catalog.runId }}</template></span></dd></div><div><dt>采用标准</dt><dd>{{ selected.standard?.code || '尚未确认' }}<span v-if="selected.standard" class="table-secondary">{{ selected.standard.title }}</span></dd></div><div v-if="selected.standard?.ruleTitle"><dt>采用规则</dt><dd>{{ selected.standard.ruleClause }} · {{ selected.standard.ruleTitle }}</dd></div><div><dt>业务分类</dt><dd>{{ taxonomyPath(selected.taxonomy) }}<span v-if="selected.taxonomyStale" class="table-secondary workbench-changed">目录已调整，需核对采用版本</span></dd></div><div><dt>发布状态</dt><dd>{{ publicationStateLabels[selected.publicationState] }}</dd></div><div v-if="reviewReasons(selected).length"><dt>需重新核对</dt><dd><ul class="workbench-review-reasons"><li v-for="reason in reviewReasons(selected)" :key="reason">{{ reason }}</li></ul></dd></div></dl><a class="button button-primary" :href="link('classification/' + selected.asset.id)">查看判定与变更历史</a><div class="workbench-scenario-actions"><h4>按所选资产进入场景检查</h4><a v-for="scene in connectedScenarios" :key="scene.id" class="table-link" :href="scopedHref('scenarios/' + scene.id, { assetId: String(selected.asset.id), activityId: scenarioContext.assetId === String(selected.asset.id) ? scenarioContext.activityId : '' })">{{ scene.label }} <Icon name="chevron"/></a></div><details v-if="selected.automatic" class="workbench-evidence"><summary>自动判定、采集事实与缺口</summary><ClassificationEvaluation :automatic="selected.automatic" compact/></details><details v-if="selected.candidates?.length" class="workbench-evidence"><summary>识别线索（{{ selected.candidateCount }}）</summary><ul><li v-for="(candidate, index) in selected.candidates" :key="index"><strong>{{ candidate.name }}</strong><span>{{ categoryLabels[candidate.category] || postgresSensitivityLabel(candidate.category) }} · {{ providerLabel(candidate.source) }}<template v-if="candidate.sourceId != null"> · 来源 #{{ candidate.sourceId }}</template></span><span v-if="candidate.ruleKey">{{ candidate.ruleKey }}<template v-if="candidate.ruleVersion != null"> · v{{ candidate.ruleVersion }}</template></span><span v-if="candidate.method">{{ classificationCandidateMethodLabel(candidate.method) }}</span><span v-if="candidate.matchCount != null || candidate.scannedCount != null">命中 {{ candidate.matchCount ?? '—' }} / 已观察 {{ candidate.scannedCount ?? '—' }}</span><span v-if="candidate.current === false">历史线索，需重新采集</span><span v-if="candidate.runId" class="mono">运行 {{ candidate.runId }}</span><time>{{ formatDate(candidate.observedAt) }}</time></li></ul></details></div></template><p v-else class="empty-state">读取台账后，选择一项资产。</p></section><section class="panel workbench-context-note"><h3>三个独立维度</h3><p>数据属性、内部敏感级别与法定类别分别确认。来源规则命中是判定线索；重要与核心数据需要适用条款和业务事实。</p><a class="table-link" :href="link('discovery')">核对来源与识别规则 <Icon name="chevron"/></a></section></aside></details>
      <section v-if="action" class="panel workbench-action" aria-labelledby="classification-batch-title"><div class="panel-heading"><div><h2 id="classification-batch-title" ref="actionHeading" tabindex="-1">{{ action === 'review' ? '批量确认当前所选资产' : '提交分类发布快照' }}</h2><p>当前页 {{ selectedItems.length.toLocaleString('zh-CN') }} 项：{{ selectedItems.slice(0, 3).map(item => item.asset.name).join('、') }}{{ selectedItems.length > 3 ? '等' : '' }}</p></div><button class="button button-secondary" type="button" :disabled="busy" @click="action = ''">取消</button></div>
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
      </section>
    </template>

    <section v-else-if="tab === 'distribution'" class="panel"><div class="panel-heading"><div><h2>工作区分类与分级分布</h2><p>按全部登记资产统计，点击一项进入对应筛选台账。各维度独立展示。</p></div></div><div class="workbench-distributions"><section v-for="dimension in distributionDimensions" :key="dimension.key"><h3>{{ dimension.title }}</h3><button v-for="entry in facet(dimension.key)" :key="entry.key" class="workbench-distribution-row" type="button" @click="filterBy(dimension.key, entry.key)"><span>{{ dimension.labels[entry.key] || entry.key }}</span><strong>{{ entry.count.toLocaleString('zh-CN') }}</strong><span class="workbench-bar-track"><span :style="{ width: Math.max(1, entry.count / Math.max(1, page?.counts.total ?? 0) * 100) + '%' }"></span></span></button><p v-if="!facet(dimension.key).length" class="empty-state">暂无登记分布。</p></section></div><div class="workbench-distribution-note"><strong>重要与核心数据 {{ page?.counts.importantOrCore != null ? page.counts.importantOrCore.toLocaleString('zh-CN') : '—' }} 项</strong><span>以已登记法定类别为准。格式命中数不作为重要或核心数据的自动认定数量。</span></div></section>

    <div v-else-if="tab === 'publications'" class="workbench-publications"><section class="panel"><div class="panel-heading"><div><h2>发布与独立复核</h2><p>展示最近 50 个不可变分类快照</p></div><button class="button button-secondary" type="button" :disabled="publicationsLoading || busy" @click="loadPublications">刷新</button></div><p v-if="publicationsLoading && !publicationsLoaded" class="empty-state" role="status">正在读取发布记录…</p><div class="workbench-publication-list"><button v-for="entry in publications" :key="entry.id" type="button" :class="{ selected: publication?.id === entry.id }" @click="choosePublication(entry.id)"><span class="workbench-publication-title"><strong>{{ entry.title }}</strong><span class="badge" :class="entry.status === 'published' ? 'status-verified' : entry.status === 'rejected' ? 'status-needs_work' : 'status-in_review'">{{ publicationStatusLabels[entry.status] || entry.status || '待评审' }}</span></span><span>{{ entry.itemCount }} 项 · {{ entry.creator }} · {{ formatDate(entry.createdAt) }}</span><span>快照 #{{ entry.id }}</span></button><p v-if="publicationsLoaded && !publications.length" class="empty-state">暂无发布快照。从资产台账选择已人工确认的资产后提交发布。</p></div></section>
      <section class="panel workbench-publication-detail"><template v-if="publication"><div class="panel-heading"><div><h2>{{ publication.title }}</h2><p>快照 #{{ publication.id }} · {{ publicationStatusLabels[publication.status] }}</p></div><div v-if="publication.status === 'published'" class="workbench-inline-actions"><button class="button button-secondary" type="button" :disabled="busy" @click="exportPublication('csv')">导出 CSV</button><button class="button button-secondary" type="button" :disabled="busy" @click="exportPublication('json')">导出 JSON</button></div></div><div class="workbench-publication-meta"><dl class="workbench-defs"><div><dt>提交人</dt><dd>{{ publication.creator }} · {{ formatDate(publication.createdAt) }}</dd></div><div><dt>发布说明</dt><dd>{{ publication.note || '未填写' }}</dd></div><div><dt>快照摘要</dt><dd class="mono">{{ publication.snapshotDigest }}</dd></div><div v-if="publication.reviewer"><dt>独立复核</dt><dd>{{ publication.reviewer }} · {{ publication.reviewedAt ? formatDate(publication.reviewedAt) : '' }}</dd></div><div v-if="publication.reviewNote"><dt>复核结论</dt><dd>{{ publication.status === 'published' ? '已发布' : publication.status === 'rejected' ? '已退回' : '待复核' }}</dd></div></dl><p class="field-hint">下列内容固定为提交时版本。后续采集或分类变更在资产台账单独显示；导出提供已发布快照，供下游校验和导入。</p></div><div v-if="publication.items?.length" class="table-scroll" role="region" tabindex="0" aria-label="发布快照资产"><table class="data-table workbench-snapshot-table"><thead><tr><th scope="col">资产</th><th scope="col">分类与级别</th><th scope="col">采用标准 / 版本</th><th scope="col">业务分类</th></tr></thead><tbody><tr v-for="item in publication.items" :key="item.asset.id"><th scope="row">{{ item.asset.name }}<span class="table-secondary">#{{ item.asset.id }} · {{ item.asset.system }}</span></th><td>{{ categoryLabels[item.asset.category || 'unknown'] }}<span class="table-secondary">{{ levelLabels[item.asset.businessLevel || 'unknown'] }} · {{ statutoryLabels[item.asset.statutoryCategory || 'unknown'] }}</span></td><td>{{ item.standard?.code || '未记录' }}<span class="table-secondary">分类 v{{ item.revision }}</span></td><td>{{ taxonomyPath(item.taxonomy) }}</td></tr></tbody></table></div><form v-if="publication.status === 'submitted' && canReview" class="workbench-review-form" @submit.prevent="reviewPublication('publish')"><h3>独立复核</h3><p class="field-hint">复核人须独立于提交人及所选资产的人工分类确认人，服务端将核验。</p><label class="decision-confirm"><input v-model="reviewConfirmed" type="checkbox" required :disabled="busy">我已核对冻结快照和适用范围，且未参与本次提交和分类确认。</label><div class="workbench-form-actions"><button class="button button-secondary" type="button" :disabled="busy || !reviewConfirmed" @click="reviewPublication('reject')">退回复核</button><button class="button button-primary" :disabled="busy || !reviewConfirmed">{{ busy ? '处理中…' : '通过复核并发布' }}</button></div></form><p v-else-if="publication.status === 'submitted'" class="workbench-publication-meta field-hint">等待有复核权限且未参与本次分类确认的人员审核。</p></template><p v-else class="empty-state">选择一份快照，查看固定版本与复核记录。</p></section>
    </div>

    <ClassificationEngineSettings v-else-if="tab === 'engine'" :workspace="workspace" :asset="selected" @session-expired="emit('sessionExpired')" @select-asset="tab = 'ledger'" />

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
.workbench-scope { display: flex; justify-content: space-between; align-items: center; flex-wrap: wrap; gap: 10px; padding: 12px 16px; border: 1px solid var(--line); border-radius: 12px; background: var(--surface); font-size: var(--type-caption); color: var(--secondary); }
.workbench-scope strong { margin-left: 10px; color: var(--ink); font-weight: 600; }
.workbench-metrics { display: grid; grid-template-columns: repeat(6, minmax(0, 1fr)); gap: 10px; margin: 0; }
.workbench-metrics > div {
  position: relative;
  overflow: hidden;
  padding: 14px 16px;
  border: 1px solid var(--card-border);
  border-radius: 13px;
  background:
    linear-gradient(90deg, var(--accent), color-mix(in srgb, var(--accent) 24%, transparent)) top 0 left 14px / calc(100% - 28px) 2px no-repeat,
    var(--surface-solid);
  box-shadow: var(--card-specular), var(--card-shadow);
  transition: transform 180ms var(--ease-apple), border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}
.workbench-metrics > div:hover { transform: translateY(-2px); border-color: var(--spot-border); box-shadow: var(--card-specular), var(--card-shadow-hover); }
.workbench-metrics > div:nth-child(2) { background: linear-gradient(90deg, var(--warning), color-mix(in srgb, var(--warning) 24%, transparent)) top 0 left 14px / calc(100% - 28px) 2px no-repeat, var(--surface-solid); }
.workbench-metrics > div:nth-child(3) { background: linear-gradient(90deg, var(--teal), color-mix(in srgb, var(--teal) 24%, transparent)) top 0 left 14px / calc(100% - 28px) 2px no-repeat, var(--surface-solid); }
.workbench-metrics > div:nth-child(4) { background: linear-gradient(90deg, var(--accent), color-mix(in srgb, var(--teal) 36%, transparent)) top 0 left 14px / calc(100% - 28px) 2px no-repeat, var(--surface-solid); }
.workbench-metrics > div:nth-child(5) { background: linear-gradient(90deg, var(--violet), color-mix(in srgb, var(--violet) 24%, transparent)) top 0 left 14px / calc(100% - 28px) 2px no-repeat, var(--surface-solid); }
.workbench-metrics > div:nth-child(6) { background: linear-gradient(90deg, var(--secondary), color-mix(in srgb, var(--secondary) 24%, transparent)) top 0 left 14px / calc(100% - 28px) 2px no-repeat, var(--surface-solid); }
.workbench-metrics dt { font-size: var(--type-caption); font-weight: 560; color: var(--secondary); }
.workbench-metrics dd { margin: 6px 0 0; color: var(--ink); font-size: var(--type-metric); font-weight: 700; letter-spacing: -0.025em; line-height: 1.25; font-variant-numeric: tabular-nums; }
.workbench-metrics > div:nth-child(2) dd { color: var(--warning); }
.workbench-metrics > div:nth-child(3) dd { color: var(--teal); }
.workbench-metrics > div:nth-child(5) dd { color: var(--violet); }
.workbench-message { margin: 0 0 16px; display: flex; justify-content: space-between; gap: 16px; }
.workbench-message .table-link { flex-shrink: 0; }
.workbench-filters { padding: 16px; display: grid; gap: 14px; }
.workbench-search { display: flex; align-items: end; flex-wrap: wrap; gap: var(--filter-gap); }
.workbench-search > label { flex: 1 1 15rem; max-width: 32rem; font-weight: 650; }
.workbench-search > .workbench-object-type { flex-basis: 12rem; max-width: 16rem; }
.workbench-filter-grid { border: 0; padding: 0; margin: 0; min-width: 0; display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 12px; }
.classification-workbench label:not(.workbench-checkbox, .pagination-size-label) { display: grid; gap: 6px; font-size: 12.5px; font-weight: 580; color: var(--secondary); min-width: 0; }
.classification-workbench :is(input:not([type=checkbox]), select, textarea) { min-width: 0; max-width: 100%; }
.classification-workbench textarea { width: 100%; resize: vertical; }
.workbench-body { display: grid; grid-template-columns: minmax(0, 1fr); gap: 16px; align-items: start; }
.workbench-body > * { min-width: 0; }
.workbench-ledger .panel-heading { align-items: center; }
.workbench-selection { display: flex; justify-content: space-between; align-items: center; gap: 12px; padding: 11px var(--card-inline); border-block: 1px solid var(--line); font-size: 13px; background: color-mix(in srgb, var(--surface-subtle) 58%, transparent); }
.workbench-selection strong { color: var(--accent); margin-inline: 4px; }
.workbench-inline-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
.workbench-ledger-scroll { overflow-x: auto; }
.workbench-table { min-width: 940px; table-layout: fixed; }
.workbench-table .check-cell { width: 44px; padding-inline: 12px; }
.workbench-table th:nth-child(2) { width: 21%; }
.workbench-table th:nth-child(3) { width: 18%; }
.workbench-table th:nth-child(4) { width: 17%; }
.workbench-table th:nth-child(5) { width: 16%; }
.workbench-table th:nth-child(6) { width: 17%; }
.workbench-table th:last-child { width: 11%; }
.workbench-std-code { white-space: nowrap; }
.workbench-table :is(th, td) { overflow-wrap: anywhere; vertical-align: top; }
.workbench-table .table-actions > .table-link { display: inline-flex; align-items: center; gap: 4px; white-space: nowrap; }
.workbench-table .table-actions > .table-link .icon { width: 13px; height: 13px; }
.workbench-table tbody th { background: transparent; }
.workbench-table tr.selected { background: var(--accent-soft); }
.workbench-table tr.selected > td:first-child { box-shadow: inset 3px 0 var(--accent); }
.workbench-table input[type=checkbox] { cursor: pointer; }
.workbench-select { border: 0; background: none; text-align: left; padding: 0; font: inherit; font-weight: 650; color: var(--ink); cursor: pointer; overflow-wrap: anywhere; transition: color 150ms var(--ease-apple); }
.workbench-select:hover { color: var(--accent); }
.workbench-path { font-size: var(--type-caption); }
.workbench-changed { color: var(--violet); }
.workbench-review-reasons { margin: 0; padding-left: 15px; color: var(--warning); line-height: 1.8; }
.workbench-pagination { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 10px; padding: 12px 16px; border-top: 1px solid var(--line); font-size: var(--type-caption); color: var(--secondary); }
.workbench-context { display: grid; gap: 16px; min-width: 0; }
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
.workbench-action, #classification-context { scroll-margin-top: calc(var(--sticky-offset, 76px) + 12px); }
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
.workbench-ledger .panel-heading p, .workbench-context .panel-heading p { font-size: var(--type-meta); }
.workbench-action .panel-heading p { overflow-wrap: anywhere; }
.workbench-scenario-actions { margin-top: 16px; padding-top: 14px; border-top: 1px solid var(--line); display: grid; gap: 10px; font-size: var(--type-caption); }
.workbench-scenario-actions h4 { font-size: var(--type-caption); color: var(--secondary); font-weight: 600; }
.workbench-scenario-actions a { display: flex; justify-content: space-between; align-items: center; }
.workbench-scenario-actions .icon { width: 14px; height: 14px; }

@media (max-width: 1399px) {
  .workbench-metrics > div { padding: 13px; }
  .workbench-publications { grid-template-columns: 270px minmax(0, 1fr); }
}
@media (max-width: 1099px) {
  .workbench-context { grid-template-columns: minmax(0, 1fr) 270px; }
  .workbench-filter-grid { grid-template-columns: repeat(3, minmax(0, 1fr)); }
  .workbench-taxonomy { grid-template-columns: minmax(0, 1fr) 280px; }
  .workbench-publications { grid-template-columns: 240px minmax(0, 1fr); }
}
@media (max-width: 767px) {
  .workbench-metrics { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .workbench-taxonomy-editor { position: static; max-height: none; overflow: visible; }
  .editing-taxonomy > .taxonomy-directory { display: none; }
  .workbench-tabs { scroll-margin-block-start: var(--topbar-height, 60px); }
  .classification-workbench:has(.editing-taxonomy) { min-height: calc(100svh - var(--topbar-height, 60px)); }
  .workbench-filter-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .workbench-context, .workbench-publications, .workbench-taxonomy, .workbench-distributions { grid-template-columns: minmax(0, 1fr); }
  .workbench-form-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .workbench-publication-list { max-height: 300px; }
  .workbench-selection { flex-wrap: wrap; }
  .workbench-distributions { gap: 16px; }
  .workbench-pagination { align-items: flex-start; }
}
@media (max-width: 650px) {
  .workbench-search > .workbench-object-type { max-width: none; }
  .workbench-form-grid { grid-template-columns: minmax(0, 1fr); }
  .workbench-action-form { padding: var(--card-inline); }
}
@media (prefers-reduced-motion: reduce) {
  .classification-workbench * { scroll-behavior: auto; transition: none; }
}
</style>
