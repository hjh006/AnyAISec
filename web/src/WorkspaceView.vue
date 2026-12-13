<script setup lang="ts">
import DeclarationAlias from './DeclarationAlias.vue'
import { assetDeclaration, assetSourceSummary, assetSystems } from './catalog-results'
import { randomReference } from './result-fields'
import { containDialogTab } from './dialog-keyboard'
import { teamLabel } from './team-reference'
import TeamReference from './TeamReference.vue'
import ResultReference from './ResultReference.vue'
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref } from 'vue'
import {
  ApiError, assetBusinessLevelLabels as businessLevels, assetCategoryLabels as assetCategories,
  describeError, formatDate, providerLabel, request, workspacePath,
  type Asset, type AssetDraft, type AssetPage, type Workspace,
} from './api'
import Icon from './Icon.vue'
import ImportPanel from './ImportPanel.vue'
import './governance-workspace.css'

const showImport = ref(false)
const importing = ref(false)
const importButton = ref<HTMLButtonElement>()
async function toggleImport() {
  if (importing.value) return
  showImport.value = !showImport.value
  await nextTick()
  if (!showImport.value) importButton.value?.focus()
}
const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const workspaceUrl = workspacePath(props.workspace.slug)
const home = `#/${encodeURIComponent(props.workspace.slug)}`
const canEdit = computed(() => ['owner', 'operator'].includes(props.workspace.role))
const assets = ref<Asset[]>([])
const assetQuery = ref('')
const assetScope = ref('')
const selectedAssetId = ref<string>('')
const providerScopes = [ { id: '', label: '全部资产' }, { id: 'database', label: '数据库' }, { id: 'api', label: 'API' }, { id: 'other', label: '其他来源' } ]
function assetScopeOf(asset: Asset) {
  if (['postgresql','mysql','mariadb','mongodb','sqlserver','oracle','clickhouse','db2','redis'].includes(asset.sourceProvider || '')) return 'database'
  if (['openapi', 'runtime-api'].includes(asset.sourceProvider || '')) return 'api'
  return 'other'
}
const sourceSummaries = computed(() => new Map(assets.value.map(asset =>
  [asset.id, asset.sourceRef ? assetSourceSummary(asset.sourceRef) : ''] as const
)))
const visibleAssets = computed(() => {
  const query = assetQuery.value.trim().toLocaleLowerCase()
  return assets.value.filter(asset => {
    if (assetScope.value && assetScopeOf(asset) !== assetScope.value) return false
    if (!query) return true
    return [
      asset.name, asset.system, systemLabel(asset.system), asset.ownerTeam, teamLabel(asset.ownerTeam),
      sourceLabel(asset), asset.sourceRef, sourceSummaries.value.get(asset.id),
    ].some(value => value?.toLocaleLowerCase().includes(query))
  })
})
const selectedAsset = computed(() => visibleAssets.value.find(asset => String(asset.id) === selectedAssetId.value) || visibleAssets.value[0])
const assetGroups = computed(() => [...new Set(visibleAssets.value.map(asset=>asset.system||'未登记系统'))].map(name=>({name,items:visibleAssets.value.filter(asset=>(asset.system||'未登记系统')===name)})))
const cursor = ref<number | null>(null)
const loading = ref(true)
const loadError = ref('')
const loaded = ref(false)
let active: AbortController | null = null

const showAssetForm = ref(false)
const openFormButton = ref<HTMLButtonElement | null>(null)
const systemInput = ref<HTMLSelectElement>()
const customSystem = ref(false)
function selectSystem(value: string) {
  customSystem.value = value === 'custom'
  draft.system = customSystem.value ? 'system-' + randomReference() : value
}
function sourceLabel(asset: Asset) {
  return !asset.source || asset.source === 'manual' ? '人工登记' : asset.source
}
function systemLabel(value: string) {
  return Object.hasOwn(assetSystems,value) ? assetSystems[value] : value
}
const draft = reactive<AssetDraft>({ name: '', system: '', ownerTeam: '' })
const saving = ref(false)
const formError = ref('')
const createdAsset = ref<Asset>()
const inspectedAsset = ref<Asset>()
const assetDialog = ref<HTMLDialogElement>()
const treeOpen = ref(false)

async function inspectAsset(asset: Asset) {
  selectedAssetId.value = String(asset.id)
  inspectedAsset.value = asset
  await nextTick()
  assetDialog.value?.showModal()
}
const statutoryCategories: Record<string, string> = { general: '一般数据', important: '重要数据', core: '核心数据' }

function reportError(error: unknown, output: { value: string }) {
  if (error instanceof ApiError && error.status === 401) emit('sessionExpired')
  else output.value = describeError(error)
}

async function load(append = false) {
  active?.abort()
  const operation = new AbortController()
  active = operation
  const options = { signal: operation.signal }
  loading.value = true
  loadError.value = ''
  try {
    const query = append && cursor.value !== null ? `?after=${encodeURIComponent(cursor.value)}` : ''
    const result = await request<AssetPage>(workspaceUrl + '/assets' + query, options)
    const current = append ? assets.value : createdAsset.value ? [createdAsset.value] : []
    const combined = new Map(current.map(asset => [String(asset.id), asset]))
    for (const asset of result.items) combined.set(String(asset.id), asset)
    assets.value = [...combined.values()]
    cursor.value = result.nextCursor
    loaded.value = true
  } catch (error) {
    if (!operation.signal.aborted) reportError(error, loadError)
  } finally {
    if (!operation.signal.aborted) loading.value = false
  }
}

async function openAssetForm() {
  draft.name = 'asset-' + randomReference()
  showAssetForm.value = true
  await nextTick()
  systemInput.value?.focus()
}

async function closeAssetForm() {
  Object.assign(draft, { name: '', system: '', ownerTeam: '' })
  formError.value = ''
  customSystem.value = false
  showAssetForm.value = false
  await nextTick()
  openFormButton.value?.focus()
}

async function createAsset() {
  if (saving.value || !canEdit.value) return
  const declaration = assetDeclaration(draft)
  if (!declaration) { formError.value = '请检查资产、系统和团队代号。仅支持已登记的类型或客户侧生成的同格式代号。'; return }
  saving.value = true
  formError.value = ''
  createdAsset.value = undefined
  try {
    const asset = await request<Asset>(workspaceUrl + '/assets', {
      method: 'POST',
      body: JSON.stringify(declaration),
    })
    await closeAssetForm()
    createdAsset.value = asset
    selectedAssetId.value = String(asset.id)
    assets.value = [asset, ...assets.value.filter(item => String(item.id) !== selectedAssetId.value)]
    if (!loaded.value) await load()
  } catch (error) {
    reportError(error, formError)
  } finally {
    saving.value = false
  }
}

onMounted(() => { void load() })
onBeforeUnmount(() => active?.abort())
</script>

<template>
  <header class="page-header">
    <div>
      <p class="eyebrow">AI 数据安全</p>
      <h1>数据资产</h1>
      <p>核对数据资产的来源、责任和字段证据。</p>
    </div>
    <div v-if="canEdit && !showAssetForm" class="page-actions">
      <button class="button button-secondary" type="button" ref="importButton" :aria-expanded="showImport" :disabled="importing"
        aria-controls="asset-import-panel" @click="toggleImport">{{ showImport ? '收起导入' : '导入清单' }}</button>
      <button v-if="!showImport" ref="openFormButton" type="button" class="button button-primary"
            aria-controls="asset-create-form" :aria-expanded="showAssetForm" @click="openAssetForm">
        <Icon name="plus" />登记资产
      </button>
    </div>
  </header>

  <ImportPanel v-if="canEdit && showImport" id="asset-import-panel" :workspace="workspace"
    @working="importing = $event" @close="toggleImport" @imported="load()" @session-expired="emit('sessionExpired')" />

  <div v-if="loadError" class="message message-error page-feedback" role="alert">
    <p>{{ loadError }}</p>
    <button class="button button-secondary" type="button" @click="load()">重新加载</button>
  </div>
  <p v-if="loading && !loaded" class="message page-feedback" role="status">正在加载工作区数据…</p>

    <div v-if="createdAsset" class="message message-success page-feedback asset-saved" role="status">
      <span>已登记资产 #{{ createdAsset.id }}</span>
      <button v-if="!visibleAssets.some(item => String(item.id) === String(createdAsset?.id))" type="button" class="table-link"
              @click="assetQuery=''; assetScope=''; selectedAssetId=String(createdAsset.id)">清除筛选并定位</button>
      <button type="button" class="table-link" aria-haspopup="dialog" @click="inspectAsset(createdAsset)">资产详情</button>
      <a class="table-link" :href="home + '/classification/' + createdAsset.id">核对分类与依据</a>
    </div>
    <section v-if="canEdit" v-show="showAssetForm" id="asset-create-form" class="panel form-panel asset-form" aria-labelledby="asset-form-title">
      <h2 id="asset-form-title">登记新资产</h2>
      <p class="field-hint">选择系统类型即可登记。多项资产可通过客户侧清单批量导入。</p>
      <p v-if="formError" class="message message-error page-feedback" role="alert">{{ formError }}</p>
      <form v-if="showAssetForm" @submit.prevent="createAsset">
        <div class="field">
          <label for="asset-system">所属系统</label>
          <select id="asset-system" ref="systemInput" :value="customSystem ? 'custom' : draft.system" required :disabled="saving"
            @change="selectSystem(($event.target as HTMLSelectElement).value)">
            <option value="" disabled>选择系统类型</option>
            <option v-for="(name, key) in assetSystems" :key="key" :value="key">{{ name }}</option>
            <option value="custom">自定义系统代号</option>
          </select>
          <label v-if="customSystem" class="system-alias">系统代号
            <input v-model.trim="draft.system" type="text" :disabled="saving" required maxlength="39" pattern="system-[0-9a-f]{32}"
              title="system- 后接 32 位小写十六进制字符" autocomplete="off" spellcheck="false">
          </label>
        </div>
        <TeamReference id="asset-owner" v-model="draft.ownerTeam" optional :disabled="saving" label="责任团队（可选）" />
        <DeclarationAlias id="asset-name" v-model="draft.name" prefix="asset" label="资产代号" :disabled="saving" />
        <div class="form-actions">
          <button class="button button-secondary" type="button" :disabled="saving" @click="closeAssetForm">取消</button>
          <button class="button button-primary" type="submit" :disabled="saving">{{ saving ? '保存中…' : '保存资产' }}</button>
        </div>
      </form>
    </section>
    <div v-if="loaded" class="governance-adoption-band"><Icon name="classification"/><strong>当前对象：{{selectedAsset?.name||'尚未选择资产'}}</strong><span>资产 #{{selectedAsset?.id||'—'}}</span><span>已加载 {{assets.length.toLocaleString('zh-CN')}} 项 · 当前条件 {{visibleAssets.length.toLocaleString('zh-CN')}} 项</span><span v-if="cursor!==null" class="badge status-draft">仍有未加载记录</span></div>
    <div v-if="loaded" class="asset-workbench governance-assets"><button class="button button-secondary asset-tree-toggle" type="button" :aria-expanded="treeOpen" aria-controls="asset-tree" @click="treeOpen = !treeOpen">
        <Icon name="assets"/>{{ treeOpen ? '收起目录' : '按系统浏览资产' }}<Icon name="chevron"/>
      </button>
      <aside class="panel governance-asset-tree" id="asset-tree" :class="{ 'is-open': treeOpen }" aria-label="资产目录"><div class="panel-heading"><h2>资产目录</h2></div><details v-for="group in assetGroups" :key="group.name" open><summary><Icon name="workspace"/>{{systemLabel(group.name)}}</summary><button v-for="asset in group.items" :key="asset.id" type="button" :class="{selected:selectedAsset?.id===asset.id}" :aria-pressed="selectedAsset?.id===asset.id" aria-haspopup="dialog" @click="inspectAsset(asset)"><Icon :name="assetScopeOf(asset)==='api'?'api-security':'assets'"/><span>{{asset.name}}</span></button></details><p v-if="!assetGroups.length" class="empty-state">当前条件没有已加载对象。</p><p class="governance-inline-note">按已登记系统分组，不表示运行时流向。</p></aside><section class="panel" aria-labelledby="assets-title" :aria-busy="loading">
      <div class="panel-heading"><div><h2 id="assets-title"><Icon name="assets"/>资产台账</h2><p>包含自动采集、目录导入和人工登记的资产。</p></div><span class="badge status-draft">已加载 {{ assets.length.toLocaleString('zh-CN') }} 项</span></div>
      <div class="asset-scope-tabs" role="group" aria-label="筛选已加载资产的来源"><button v-for="scope in providerScopes" :key="scope.id" class="asset-scope-tab" :class="{ active: assetScope === scope.id }" type="button" :aria-pressed="assetScope === scope.id" @click="assetScope = scope.id">{{ scope.label }}</button></div>
      <div class="filter-bar asset-search"><label class="field" for="asset-search">搜索已加载资产<input id="asset-search" v-model="assetQuery" type="search" autocomplete="off" placeholder="资产名称 / 系统 / 来源 / 团队"></label><a class="table-link" :href="home + '/asset-catalog'">业务资产目录</a><button type="button" class="button button-secondary" :disabled="loading" @click="load()">刷新台账</button></div>
      <p v-if="cursor !== null" class="table-hint">筛选作用于已加载记录，继续加载可扩大查看范围。</p>
      <div v-if="visibleAssets.length" class="table-scroll asset-table-scroll" role="region" tabindex="0" aria-label="已登记资产明细表">
        <table class="data-table asset-table"><colgroup><col class="asset-col-name"><col class="asset-col-system"><col class="asset-col-source"><col class="asset-col-owner"><col class="asset-col-date"></colgroup>
          <thead>
            <tr><th scope="col">资产名称</th><th scope="col">所属系统</th><th scope="col">来源与引用</th><th scope="col">责任团队</th><th scope="col" class="table-date">登记时间</th></tr>
          </thead>
          <tbody>
            <tr v-for="asset in visibleAssets" :key="asset.id" :class="{ 'asset-selected': asset.id === selectedAsset?.id }">
              <th scope="row">
                <button class="asset-name" type="button" :title="asset.name" :aria-pressed="asset.id === selectedAsset?.id" aria-haspopup="dialog" @click="inspectAsset(asset)">{{ asset.name }}</button>
                <a v-if="asset.sourceProvider === 'postgresql'"
                   class="table-link postgres-inspection-link" :href="home + '/assets/' + asset.id"
                   :aria-label="'查看 ' + asset.name + ' 的字段与权限'">字段与权限</a>

              </th>
              <td class="asset-system-cell" :title="asset.system">{{ systemLabel(asset.system) }}</td>
              <td>
                <span class="asset-source-name" :title="sourceLabel(asset)">{{ sourceLabel(asset) }}</span>
                <span v-if="asset.sourceProvider === 'openapi'" class="table-secondary">OpenAPI 契约</span>
                <span v-else-if="asset.sourceProvider === 'runtime-api'" class="table-secondary">API 运行时</span>
                <button v-if="asset.sourceRef" type="button" class="asset-source-ref" aria-haspopup="dialog"
                  title="查看完整来源引用" @click="inspectAsset(asset)">{{ sourceSummaries.get(asset.id) }}</button>
              </td>
              <td><ResultReference v-if="asset.ownerTeam?.startsWith('team-')" :value="asset.ownerTeam" label="责任团队" /><template v-else>{{ teamLabel(asset.ownerTeam) || '—' }}</template></td>
              <td class="date-text table-date"><time :datetime="asset.createdAt">{{ formatDate(asset.createdAt) }}</time></td>
            </tr>
          </tbody>
        </table>
      </div>
      <div v-else class="empty-state">
        <strong>{{ assets.length ? '没有匹配的资产' : '暂无资产' }}</strong>
        <p>{{ assets.length ? '调整搜索条件或来源筛选后重试。' : canEdit ? '可登记首个资产，或导入客户侧采集清单。' : '工作区登记资产后将在此显示。' }}</p>
      </div>
      <div v-if="assets.length || cursor !== null" class="pagination-more">
        <p class="pagination-summary" role="status">显示 <strong>{{ visibleAssets.length.toLocaleString('zh-CN') }}</strong> / 已加载 {{ assets.length.toLocaleString('zh-CN') }} 项</p>
        <button v-if="cursor !== null" type="button" class="button button-secondary" :disabled="loading" @click="load(true)">
          {{ loading ? '正在加载…' : '加载更多' }}
        </button>
      </div>
    </section>
  </div>
  <dialog ref="assetDialog" class="app-dialog asset-details" aria-labelledby="asset-summary-title"
          @keydown="containDialogTab" @click.self="assetDialog?.close()" @close="!assetDialog?.open && (inspectedAsset = undefined)">
    <template v-if="inspectedAsset">
      <header class="dialog-heading">
        <div>
          <p class="eyebrow">资产详情 · #{{ inspectedAsset.id }}</p>
          <h2 id="asset-summary-title">{{ inspectedAsset.name }}</h2>
        </div>
        <button type="button" class="icon-button" aria-label="关闭资产详情" @click="assetDialog?.close()"><Icon name="close"/></button>
      </header>
      <div class="dialog-body">
        <dl class="asset-facts">
          <div v-if="inspectedAsset.name.length > 22" class="asset-fact-wide"><dt>完整资产名称</dt><dd>{{ inspectedAsset.name }}</dd></div>
          <div><dt>所属系统</dt><dd>{{ systemLabel(inspectedAsset.system) || '未记录' }}</dd></div>
          <div><dt>责任团队</dt><dd>{{ teamLabel(inspectedAsset.ownerTeam) || '未记录' }}</dd></div>
          <div><dt>来源类型</dt><dd>{{ providerLabel(inspectedAsset.sourceProvider || '') || sourceLabel(inspectedAsset) }}</dd></div>
          <div><dt>登记时间</dt><dd><time :datetime="inspectedAsset.createdAt">{{ formatDate(inspectedAsset.createdAt) }}</time></dd></div>
          <div v-if="inspectedAsset.sourceRef" class="asset-fact-wide"><dt>来源引用</dt><dd><code class="mono">{{ inspectedAsset.sourceRef }}</code></dd></div>
          <div><dt>数据属性</dt><dd>{{ assetCategories[inspectedAsset.category || ''] || '待判定' }}</dd></div>
          <div><dt>内部敏感级别</dt><dd>{{ businessLevels[inspectedAsset.businessLevel || ''] || '待判定' }}</dd></div>
          <div><dt>法定类别</dt><dd>{{ statutoryCategories[inspectedAsset.statutoryCategory || ''] || '待认定' }}</dd></div>
          <div v-if="inspectedAsset.classificationBasis" class="asset-fact-wide"><dt>判定依据</dt><dd>{{ inspectedAsset.classificationBasis }}</dd></div>
          <div v-if="inspectedAsset.description" class="asset-fact-wide"><dt>说明</dt><dd>{{ inspectedAsset.description }}</dd></div>
        </dl>
        <div class="asset-more">
          <a class="table-link" :href="home + '/activities'">查看处理活动</a>
          <a class="table-link" :href="home + '/automation'">查看自动采集</a>
        </div>
      </div>
      <footer class="dialog-actions">
        <a v-if="inspectedAsset.sourceProvider === 'postgresql'" class="button button-secondary" :href="home + '/assets/' + inspectedAsset.id">字段与权限</a>
        <a class="button button-primary" :href="home + '/classification/' + inspectedAsset.id">查看分类与依据</a>
      </footer>
    </template>
  </dialog>
</template>

<style scoped>
.asset-source-ref {
  display: block;
  margin-top: 4px;
  padding: 0;
  border: 0;
  min-height: 24px;
  max-width: 100%;
  text-align: start;
  color: var(--secondary);
  background: transparent;
  font: 500 12.5px/1.6 var(--font-mono, monospace);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  cursor: pointer;
  text-decoration: underline dotted;
  text-underline-offset: 3px;
}
.asset-source-ref:hover { color: var(--accent); text-decoration-style: solid; }
.asset-fact-wide code { white-space: normal; overflow-wrap: anywhere; }
.asset-workbench { display: grid; grid-template-columns: minmax(0, 1fr) 310px; align-items: start; gap: 16px; }
.asset-workbench > * { min-width: 0; }
.asset-scope-tabs { margin: 12px 20px 0; }
.asset-search > .table-link { display: inline-flex; align-items: center; min-height: var(--control-height, 38px); white-space: nowrap; }
.asset-scope-tab { transition: background-color 160ms var(--ease-apple), color 160ms var(--ease-apple), border-color 160ms var(--ease-apple); }
.asset-table { min-width: 660px; table-layout: fixed; }
.asset-col-system { width: 15%; }
.asset-col-owner { width: 15%; }
.asset-col-date { width: 172px; }
.asset-table .asset-name { display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; white-space: normal; overflow-wrap: anywhere; max-width: 100%; }
.asset-system-cell { white-space: normal; overflow-wrap: anywhere; }
.asset-source-name { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; overflow-wrap: normal; word-break: normal; max-width: 100%; }
.asset-source-name { display: block; }
.asset-table-scroll { overflow-x: auto; }
.asset-name {
  display: block;
  border: 0;
  padding: 0;
  background: none;
  font: inherit;
  font-weight: 650;
  text-align: left;
  color: var(--accent);
  cursor: pointer;
  overflow-wrap: anywhere;
  transition: color 150ms var(--ease-apple);
}
.asset-name:hover { text-decoration: underline; }
.asset-selected { background: var(--accent-soft); }
.asset-selected > th { box-shadow: inset 3px 0 var(--accent); }
.asset-tree-toggle { display: none; }
.asset-saved, .asset-more {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 8px 18px;
}
.asset-details .dialog-heading > div { min-width: 0; }
.asset-details .dialog-heading h2 {
  display: -webkit-box;
  overflow: hidden;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
}
.asset-facts {
  display: grid;
  margin: 0;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 0 24px;
}
.asset-facts > div { padding-block: 11px; border-bottom: 1px solid var(--line); }
.asset-facts dt { font-size: var(--type-meta); color: var(--secondary); }
.asset-facts dd { margin: 5px 0 0; font-weight: 550; line-height: 1.6; overflow-wrap: anywhere; }
.asset-fact-wide { grid-column: 1 / -1; }
.asset-more { margin-top: 16px; }
@media (max-width: 650px) {
  .asset-tree-toggle { display: flex; justify-content: flex-start; min-height: 44px; }
  .asset-tree-toggle .icon:last-child { margin-left: auto; }
  .asset-tree-toggle[aria-expanded="true"] .icon:last-child { transform: rotate(90deg); }
  .asset-workbench.governance-assets > #asset-tree { position: static; max-height: min(45dvh, 320px); }
  .asset-workbench.governance-assets > #asset-tree:not(.is-open) { display: none; }
  .asset-facts { grid-template-columns: minmax(0, 1fr); }
  .asset-details .dialog-actions .button { flex: 1 1 auto; }
}
.asset-form.panel {
  width: 100%;
  max-width: none;
  padding: clamp(18px, 1.8vw, 28px);
  background:
    linear-gradient(90deg, var(--accent), color-mix(in srgb, var(--accent) 24%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    var(--surface-solid);
}
.asset-form > .field-hint { margin: 8px 0 20px; }
.asset-form form { display: grid; align-items: start; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 20px; }
.asset-form .field { margin: 0; min-width: 0; }
.asset-form :is(input,select) { width: 100%; min-width: 0; }
.asset-form .system-alias { display: grid; gap: 7px; margin-top: 10px; }
.asset-form .form-actions { grid-column: 1 / -1; margin: 0; padding: 16px 0 0; border-top: 1px solid var(--line); justify-content: flex-end; }

@media (max-width: 1399px) {
  .asset-workbench { grid-template-columns: minmax(0, 1fr) 280px; }
}
@media (max-width: 1099px) {
  .asset-workbench { grid-template-columns: minmax(0, 1fr); }

}
@media (max-width: 740px) {
  .asset-form form { grid-template-columns: minmax(0, 1fr); gap: 16px; }
}
@media (max-width: 640px) {

  .asset-scope-tabs { margin: 10px 14px 0; }
}
</style>
