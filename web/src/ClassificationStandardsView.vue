<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, shallowRef, watch } from 'vue'
import { ApiError, describeError, request, workspacePath, type Workspace } from './api'
import { isReferencePublication, standardKindLabels, standardStatusLabels, standardsByIndustry, type ClassificationStandard, type ClassificationStandards, type StandardDecision } from './classification-standards'
import StandardReader from './StandardReader.vue'
import StandardDecisionTable from './StandardDecisionTable.vue'
import StandardFieldBrowser from './StandardFieldBrowser.vue'
import { decisionResults, readerContent, sections, type DecisionRow, type FieldRow } from './standard-reader'
import Icon from './Icon.vue'

const props = defineProps<{ workspace: Workspace }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const home = `#/${encodeURIComponent(props.workspace.slug)}`
const endpoint = workspacePath(props.workspace.slug) + '/classification/standards'
const owner = computed(() => props.workspace.role === 'owner')
const catalog = shallowRef<ClassificationStandards>()
const industry = ref('')
const kind = ref('')
const chosen = ref('')
const opened = shallowRef<ClassificationStandard>()
const selectedId = ref('')
const search = ref('')
const readerQuery = ref('')
const readerField = ref('')
const readerDecision = ref('')
const mode = ref<'fields' | 'rules' | 'reference' | 'catalog'>('fields')
const ruleSearch = ref('')
const ruleKind = ref<StandardDecision['kind'] | ''>('')
const ruleKinds = ['分类', '分级', '复核'] as const
const page = ref(1)
const pageSize = 25
const table = ref<HTMLElement>()
const coverage = ref('')
const loading = ref(true)
const saving = ref(false)
const loadError = ref('')
const saveError = ref('')
const notice = ref('')
const active = new AbortController()
let trigger: HTMLElement | undefined

const groups = computed(() => standardsByIndustry(catalog.value?.items ?? []))
const library = computed(() => catalog.value?.items.map(standard => {
  const guide = catalog.value?.guides?.[standard.id]
  const content = readerContent(standard, guide)
  const mode = standard.rules.length ? 'rules' : guide?.excerpts?.length ? 'excerpt' : 'guide'
  return { standard, guide, content, mode }
}) ?? [])
const industryLibrary = computed(() => library.value.filter(item => !industry.value || item.standard.industry === industry.value))
const fieldRows = computed(() => {
  const rank = (s: ClassificationStandard) => s.id === catalog.value?.defaultStandardId ? 0 : s.rules.length ? 1 : 2
  return [...industryLibrary.value].sort((a,b) => rank(a.standard) - rank(b.standard)).flatMap(item => item.content.fields)
})
const allRows = computed(() => industryLibrary.value.flatMap(item => item.content.decisions))
const registered = computed(() => allRows.value.filter(d => !d.reference))
const reference = computed(() => allRows.value.filter(d => d.reference))
const baseRows = computed(() => mode.value === 'reference' ? reference.value : registered.value)
const ruleResults = computed(() => decisionResults(baseRows.value, fieldRows.value, ruleSearch.value))
const matches = computed(() => ruleResults.value.matches)
const results = computed(() => matches.value.filter(d => !ruleKind.value || d.row.kind === ruleKind.value))
const matchedStandards = computed(() => new Set(results.value.map(d => d.standard.id)).size)
const pageCount = computed(() => Math.ceil(results.value.length / pageSize))
const pageRows = computed(() => results.value.slice((page.value - 1) * pageSize, page.value * pageSize))
watch([industry, catalog], () => {
  if (mode.value === 'catalog' || (mode.value === 'fields' ? fieldRows.value.length : baseRows.value.length)) return
  mode.value = registered.value.length ? 'rules' : reference.value.length ? 'reference' : 'catalog'
})
watch([mode, industry], () => { ruleKind.value = '' })
watch(results, () => { page.value = 1 })
watch([page, results], () => { if (table.value) table.value.scrollTop = 0 }, { flush: 'post' })
const visible = computed(() => industryLibrary.value.flatMap(item => {
  const { standard, content, mode } = item
  if ((kind.value && standard.kind !== kind.value) || (coverage.value && mode !== coverage.value)) return []
  const match = content.locate(search.value.trim())
  if (!match) return []
  const label = match.tab === 'rules' && mode === 'excerpt' ? '参考节选' : sections[match.tab]
  const hit = search.value.trim() && (match.query || match.tab === 'sources') ? label : ''
  return [{ ...item, hit }]
}))
function reset() {
  industry.value = kind.value = coverage.value = search.value = ''
}
function read(standard: ClassificationStandard, event: MouseEvent, query = search.value.trim(), fieldKey = '') {
  trigger = event.currentTarget as HTMLElement
  selectedId.value = standard.id
  readerQuery.value = query
  readerField.value = fieldKey
  readerDecision.value = ''
  opened.value = standard
}
function readLinkedFields(decision: DecisionRow, event: MouseEvent) {
  read(decision.standard, event, '')
  readerDecision.value = decision.key
}
function readField(row: FieldRow, event: MouseEvent) {
  read(row.standard, event, '', row.key)
}
async function closeReader() {
  opened.value = undefined
  await nextTick()
  if (trigger?.isConnected) trigger.focus({ preventScroll: true })
}
const selectable = computed(() => catalog.value?.items.filter(standard => standard.status === 'effective') ?? [])
const selectableGroups = computed(() => standardsByIndustry(selectable.value))
const current = computed(() => catalog.value?.items.find(standard => standard.id === catalog.value?.defaultStandardId))

function errorText(error: unknown) {
  if (active.signal.aborted) return ''
  if (error instanceof ApiError && error.status === 401) {
    emit('sessionExpired')
    return ''
  }
  return describeError(error)
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    catalog.value = await request<ClassificationStandards>(endpoint + '?include=guides', { signal: active.signal })
    chosen.value = selectable.value.some(standard => standard.id === catalog.value?.defaultStandardId)
      ? catalog.value.defaultStandardId
      : ''
  } catch (error) {
    loadError.value = errorText(error)
  } finally {
    loading.value = false
  }
}

async function saveDefault() {
  if (!owner.value || !catalog.value || saving.value || !selectable.value.some(standard => standard.id === chosen.value)) return
  saving.value = true
  saveError.value = ''
  notice.value = ''
  try {
    const updated = await request<{ defaultStandardId: string }>(endpoint + '/default', {
      method: 'PUT',
      body: JSON.stringify({ standardId: chosen.value }),
      signal: active.signal,
    })
    catalog.value = { ...catalog.value, defaultStandardId: updated.defaultStandardId }
    chosen.value = updated.defaultStandardId
    notice.value = '工作区默认标准已更新。'
  } catch (error) {
    saveError.value = errorText(error)
  } finally {
    saving.value = false
  }
}

onMounted(() => { void load() })
onBeforeUnmount(() => active.abort())
</script>

<template>
  <div class="standards-view">
    <a class="back-link" :href="home+'/classification'"><Icon name="back"/>返回分类台账</a>
    <header class="page-header">
      <div><h1>分类分级标准库</h1><p>按字段名或业务含义查找数据项，核对分类路径、鉴别方法和分级条件。</p></div>
      <button class="button button-secondary" type="button" :disabled="loading" @click="load">刷新目录</button>
    </header>
    <p v-if="loading" class="message" role="status">正在读取标准库…</p>
    <div v-else-if="loadError" class="message message-error page-feedback">
      <p role="alert">{{ loadError }}</p><button class="button button-secondary" type="button" @click="load">重新读取</button>
    </div>
    <div v-else-if="catalog" class="standards-workbench">
      <aside class="panel standards-industry" aria-label="行业筛选">
        <div class="panel-heading"><h2>行业筛选</h2></div>
        <nav aria-label="标准行业">
          <button type="button" :class="{active: !industry}" :aria-pressed="!industry" @click="industry=''">全部<span>{{ catalog.items.length }}</span></button>
          <button v-for="[value, items] in groups" :key="value" type="button" :class="{active: industry===value}" :aria-pressed="industry===value" @click="industry=value">{{ value }}<span>{{ items.length }}</span></button>
        </nav>
      </aside>
      <div class="section-stack">
        <details class="panel default-box">
          <summary>
            <span>工作区默认标准</span>
            <strong>{{ current ? current.code + '　' + current.title : '尚未设置默认标准' }}</strong>
            <span class="default-action">{{ owner ? '设置' : '查看' }}</span>
          </summary>
          <form v-if="owner" class="standards-default" @submit.prevent="saveDefault">
          <div class="field">
          <label for="classification-default-standard">选择登记标准</label>
          <select id="classification-default-standard" v-model="chosen" required :disabled="saving||!selectable.length">
          <option value="" disabled>请选择现行标准</option>
          <optgroup v-for="[domain,standards] in selectableGroups" :key="domain" :label="domain">
          <option v-for="standard in standards" :key="standard.id" :value="standard.id">{{standard.code}} · {{standard.title}}</option>
          </optgroup>
          </select>
          <p v-if="current&&current.status!=='effective'" class="field-hint">当前版本为 {{current.code}}，请选择现行版本。</p>
          </div>
          <button type="submit" class="button button-primary" :disabled="saving||!chosen||chosen===catalog.defaultStandardId">{{saving?'正在保存…':'保存默认标准'}}</button>
          <p v-if="notice" class="message message-success" role="status">{{notice}}</p>
          <p v-if="saveError" class="message message-error" role="alert">{{saveError}}</p>
          <p class="field-hint">默认标准用于预选，资产确认时仍需按实际适用条件选择。</p>
          </form>
          <p v-else class="standards-default">{{current?current.code+' · '+current.title:'尚未设置默认标准'}}<span class="field-hint">当前角色只能查看。</span>
          </p>
        </details>
        <div class="library-nav" role="group" aria-label="标准库视图">
          <button v-if="fieldRows.length" type="button" :aria-pressed="mode === 'fields'" @click="mode='fields'">数据项查阅 <span>{{ fieldRows.length }}</span></button>
          <button v-if="registered.length" type="button" :aria-pressed="mode === 'rules'" @click="mode='rules'">规则汇总 <span>{{ registered.length }}</span></button>
          <button v-if="reference.length" type="button" :aria-pressed="mode === 'reference'" @click="mode='reference'">参考摘编 <span>{{ reference.length }}</span></button>
          <button type="button" :aria-pressed="mode === 'catalog'" @click="mode='catalog'">标准目录 <span>{{ industryLibrary.length }}</span></button>
          <select class="mobile-industry" v-model="industry" aria-label="筛选行业"><option value="">全部行业</option><option v-for="[value] in groups" :key="value">{{ value }}</option></select>
        </div>
        <section v-if="fieldRows.length" v-show="mode === 'fields'" class="panel rule-panel" aria-label="逐项鉴别与分级">
          <StandardFieldBrowser :rows="fieldRows" aggregate @open="readField"/>
        </section>
        <section v-if="mode === 'rules' || mode === 'reference'" class="panel rule-panel" aria-label="分类分级规则汇总">
          <div class="rule-search">
            <input v-model="ruleSearch" type="search" aria-label="搜索判定表" placeholder="搜字段、条件或等级，如手机号、交易订单" autocomplete="off" maxlength="160">
            <div class="kind-options" role="group" aria-label="规则类型">
              <button type="button" :aria-pressed="!ruleKind" @click="ruleKind=''">全部 {{ matches.length }}</button>
              <button v-for="k in ruleKinds" :key="k" type="button" :aria-pressed="ruleKind===k" @click="ruleKind=k">{{ k }} {{ matches.filter(d=>d.row.kind===k).length }}</button>
            </div>
          </div>
          <div v-if="mode==='reference'" class="reference-banner">仅供对照，含报批稿、历史版本及公开节选。请展开数据对象查看材料限制，不能据此正式定级。</div>
          <div v-if="ruleResults.via.length" class="field-hits">
            <span>按 {{ ruleResults.via.length }} 个数据项匹配相关判定</span>
            <button v-for="field in ruleResults.via.slice(0,3)" :key="field.key" type="button" aria-haspopup="dialog"
                    @click="readField(field, $event)">{{ field.item.name }} · {{ field.standard.code }}</button>
          </div>
          <div class="rule-info">
            <span role="status">{{ industry || '全部行业' }} · {{ matchedStandards }} 项依据 · {{ results.length }} 条{{ mode==='reference'?'参考摘编':'规则' }}</span>
            <span v-if="!ruleSearch && !ruleKind">点击数据对象展开说明，点击编号查阅整项标准</span>
            <button v-else type="button" @click="ruleSearch='';ruleKind=''">清除条件</button>
          </div>
          <div v-if="results.length" ref="table" class="rule-scroll" tabindex="0" role="region" aria-label="判定结果">
            <StandardDecisionTable :rows="pageRows" aggregate @open="read" @fields="readLinkedFields"/>
          </div>
          <div v-else class="empty-state">
            <p>当前范围没有匹配的判定。可清除条件，或在标准目录中查找相关示例。</p>
            <button class="button button-secondary" type="button" @click="search=ruleSearch;kind=coverage='';mode='catalog'">在标准目录查找</button>
          </div>
          <div v-if="pageCount > 1" class="rule-pages">
            <button class="button button-secondary" type="button" :disabled="page===1" @click="page--">上一页</button>
            <span role="status">第 {{ page }} / {{ pageCount }} 页</span>
            <button class="button button-secondary" type="button" :disabled="page>=pageCount" @click="page++">下一页</button>
          </div>
        </section>
        <section v-else-if="mode === 'catalog'" class="panel standards-catalog" aria-labelledby="standards-catalog-title">
          <div class="panel-heading">
            <div><h2 id="standards-catalog-title">{{ industry || '全部行业' }}的标准与参考依据</h2>
              <p v-if="catalog.catalogAsOf">目录核验 {{ catalog.catalogAsOf }}<template v-if="catalog.guidesAsOf">　指引更新 {{ catalog.guidesAsOf }}</template></p>
            </div>
            <span class="field-hint" role="status">{{ visible.length }} / {{ catalog.items.length }} 项</span>
          </div>
          <div class="filter-bar standards-filters">
            <label class="field" for="standard-kind-filter">标准类型
              <select id="standard-kind-filter" v-model="kind">
                <option value="">全部类型</option><option v-for="(label,value) in standardKindLabels" :key="value" :value="value">{{ label }}</option>
              </select>
            </label>
            <label class="field" for="standard-coverage-filter">规则覆盖
              <select id="standard-coverage-filter" v-model="coverage">
                <option value="">全部范围</option><option value="rules">含条款规则</option>
                <option value="excerpt">含参考节选</option><option v-if="library.some(item => item.mode === 'guide')" value="guide">仅实务指引</option>
              </select>
            </label>
            <label class="field keyword" for="standard-search">搜索标准与规则
              <input id="standard-search" type="search" v-model="search" autocomplete="off" placeholder="编号、名称、条款、字段或判定条件" maxlength="160">
            </label>
          </div>
          <div v-if="visible.length" class="table-scroll standards-table-region" role="region" tabindex="0" aria-label="标准目录明细表">
            <table class="data-table standards-table">
              <thead><tr><th scope="col">标准 / 依据</th><th scope="col">状态与采用</th><th scope="col">可查内容</th><th scope="col" class="table-actions">操作</th></tr></thead>
              <tbody>
                <tr v-for="{standard, guide, mode, content, hit} in visible" :key="standard.id" :class="{selected:selectedId === standard.id}">
                  <th scope="row">
                    <button class="standard-select" type="button" aria-haspopup="dialog" @click="read(standard,$event)">{{ standard.title }}</button>
                    <span class="table-secondary mono">{{ standard.code }}</span>
                    <span class="table-secondary">{{ standard.industry }} · {{ standardKindLabels[standard.kind] }}</span>
                  </th>
                  <td>
                    <span class="badge" :class="standard.status==='effective' ? 'status-verified' : 'status-draft'">{{ standardStatusLabels[standard.status] }}</span>
                    <span v-if="standard.id === catalog.defaultStandardId" class="table-secondary"><span class="badge status-in_review">工作区默认</span></span>
                    <span v-if="isReferencePublication(standard)" class="table-secondary">发布资料，仅供参考</span>
                  </td>
                  <td>
                    <strong v-if="content.decisions.length">{{ content.decisions.length }} 条{{ mode === 'rules' ? '判定' : '参考摘编' }}</strong>
                    <strong v-else-if="mode === 'rules'">{{ standard.rules.length }} 条规则</strong>
                    <strong v-else-if="mode === 'excerpt'">{{ guide?.excerpts?.length }} 条参考节选</strong>
                    <strong v-else>{{ guide ? '实务指引' : '标准题录' }}</strong>
                    <span v-if="standard.levels.length"> · {{ standard.levels.length }} 个等级</span>
                    <span v-if="guide" class="table-secondary"><template v-if="content.fields.length">{{ content.fields.length }} 个数据项 · </template>{{ guide.categories.length }} 类示例 · {{ guide.checks.length }} 项核验</span>
                    <span v-if="mode !== 'rules' && guide?.material" class="table-secondary">{{ guide.material }}</span>
                    <span v-if="hit" class="search-hit">匹配{{ hit }}</span>
                  </td>
                  <td class="table-actions"><button class="button button-secondary" type="button" :aria-label="'查看' + standard.code + '详情'" aria-haspopup="dialog" @click="read(standard,$event)">{{ mode === 'rules' ? '查看规则' : mode === 'excerpt' ? '查看节选' : guide ? '查看指引' : '查看详情' }}</button></td>
                </tr>
              </tbody>
            </table>
          </div>
          <div v-else class="empty-state"><p>没有符合筛选条件的标准。</p><button type="button" class="button button-secondary" @click="reset">清除全部筛选</button></div>
        </section>
      </div>
      <StandardReader v-if="opened" :catalog="catalog" :initial="opened" :search="readerQuery" :field-key="readerField"
                      :decision-key="readerDecision" @close="closeReader"/>
    </div>
  </div>
</template>
<style scoped>
.standards-workbench > * { min-width: 0; }
.standards-workbench { display: grid; grid-template-columns: 196px minmax(0, 1fr); gap: 16px; align-items: start; }
.standards-industry { position: sticky; top: var(--sticky-offset, 76px); max-height: calc(100dvh - var(--sticky-offset, 76px) - 16px); overflow-y: auto; }
.standards-industry nav { display: grid; gap: 4px; padding: 12px; }
.standards-industry nav button { display: flex; justify-content: space-between; align-items: center; padding: 9px 12px; min-height: var(--control-height); border: 1px solid transparent; border-radius: 10px; background: none; color: var(--ink); font: inherit; font-size: 13px; text-align: left; cursor: pointer; transition: background-color 160ms var(--ease-apple), border-color 160ms var(--ease-apple), color 160ms var(--ease-apple); }
.standards-industry nav button:hover { background: var(--surface-subtle); }
.standards-industry nav button span { padding: 1px 7px; border-radius: 999px; background: var(--surface-subtle); font-size: 12px; font-variant-numeric: tabular-nums; color: var(--secondary); }
.standards-industry nav button.active { background: var(--accent-soft); border-color: color-mix(in srgb, var(--accent) 26%, transparent); box-shadow: inset 3px 0 var(--accent); color: var(--accent); font-weight: 650; }
.standards-industry nav button.active span { background: var(--surface-solid); color: var(--accent); }
.standards-industry > .field-hint { padding: 0 18px 18px; font-size: var(--type-caption); }
.standards-table-region { overflow-x: auto; }
.standards-table { min-width: 540px; table-layout: fixed; font-size: 13px; }
.standards-table th:nth-child(2) { width: 18%; }
.standards-table th:nth-child(3) { width: 24%; }
.standards-table th:last-child { width: 118px; }
.standards-table :is(th, td) { padding-inline: 12px; vertical-align: middle; overflow-wrap: anywhere; }
.standards-table .badge { white-space: nowrap; }
.standards-table .table-secondary { font-size: var(--type-caption); }
.standards-table tr.selected { background: var(--accent-soft); }
.standards-table tr.selected th { box-shadow: inset 3px 0 var(--accent); }
.standard-select { border: 0; background: none; padding: 0; text-align: left; font: inherit; font-weight: 700; color: var(--ink); cursor: pointer; overflow-wrap: anywhere; transition: color 150ms var(--ease-apple); }
.standard-select:hover { color: var(--accent); }

.default-box summary { display: flex; gap: 10px 18px; padding: 15px 20px; align-items: center; font-size: 13px; color: var(--secondary); cursor: pointer; list-style: none; }
.default-box summary::-webkit-details-marker { display: none; }
.default-box summary strong { color: var(--ink); font-weight: 600; overflow-wrap: anywhere; }
.default-action { color: var(--accent); margin-left: auto; white-space: nowrap; }
.default-box > summary::after { margin-inline-start: 0 !important; }
.standards-default { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: end; margin: 0; gap: 12px; border-top: 1px solid var(--line); padding: 16px 20px; }
.standards-default p { grid-column: 1/-1; }
.standards-default .field, .standards-default select { min-width: 0; max-width: 100%; margin: 0; }
.standards-default button { justify-self: start; }
.standards-catalog .standards-filters { display: grid; grid-template-columns: minmax(138px, 1fr) minmax(154px, 1fr) minmax(240px, 2fr); gap: 14px; }
.standards-filters .field { min-width: 0; margin: 0; }
.standards-workbench .section-stack { gap: 14px; }
.library-nav, .rule-search, .rule-info, .rule-pages, .kind-options { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.library-nav { gap: 6px 24px; padding-inline: 4px; }
.library-nav button, .kind-options button, .rule-info button { background: none; border: none; color: var(--secondary); padding: 0; font: inherit; font-size: 14px; font-weight: 600; cursor: pointer; }
.library-nav button { padding: 7px 0; border-bottom: 3px solid transparent; }
.library-nav button span { font-variant-numeric: tabular-nums; font-size: 13px; margin-left: 3px; }
.library-nav button[aria-pressed=true] { color: var(--accent); border-color: currentColor; }
.library-nav button:hover, .kind-options button:hover, .rule-info button, .field-hits button { color: var(--accent); }
.field-hits { display: flex; align-items: center; flex-wrap: wrap; gap: 4px 14px; margin: 0 20px 10px; font-size: 13px; color: var(--secondary); }
.field-hits button { border: 0; background: transparent; cursor: pointer; font: inherit; padding: 2px 0; min-height: 26px; text-align: left; overflow-wrap: anywhere; }
.field-hits button:hover { text-decoration: underline; }
.library-nav .mobile-industry { margin-left: auto; width: auto; max-width: 100%; }
.rule-panel { min-width: 0; overflow: hidden; }
.rule-search, .rule-pages, .rule-info { padding: 15px 20px; justify-content: space-between; }
.rule-panel .rule-search input[type=search] { flex: 1 1 290px; min-width: 0; width: 100%; max-width: none; }
.kind-options { gap: 3px; padding: 3px; border-radius: 10px; background: var(--surface-subtle); }
.kind-options button { font-size: 13px; padding: 7px 11px; border-radius: 7px; white-space: nowrap; }
.kind-options button[aria-pressed=true] { color: var(--accent); background: var(--surface-solid); box-shadow: 0 1px 4px #142c5321; }
.rule-info, .rule-pages { color: var(--secondary); font-size: 13px; font-variant-numeric: tabular-nums; }
.rule-info { padding-block: 0 12px; gap: 6px; }
.rule-info button { font-size: 13px; }
.rule-pages { padding-block: 10px; justify-content: flex-end; }
.rule-scroll { overflow: auto; max-height: max(440px, calc(100dvh - 436px)); container: decision-area / inline-size; border-top: 1px solid var(--line); outline-offset: -3px; }
.reference-banner { padding: 10px 15px; margin: 0 20px 12px; background: color-mix(in srgb,#dd8917 10%,transparent); border-left: 3px solid #c48625; font-size: 13px; line-height: 1.6; }
@media (min-width: 1151px) {
  .library-nav select.mobile-industry { display: none; }
}
.standards-table-region { max-height: max(440px, calc(100dvh - 402px)); overflow-y: auto; }
.standards-table thead th { position: sticky; top: 0; z-index: 1; background: var(--surface-subtle); }
.standards-table th:nth-child(3) { min-width: 152px; }
.standards-table td strong { font-weight: 600; }
.search-hit { display: block; margin-top: 4px; color: var(--accent); font-size: 12px; }
@media (max-width: 1150px) {
  .standards-workbench { grid-template-columns: minmax(0, 1fr); }
  .standards-industry { display: none; }
}
@media (max-width: 740px) {
  .standards-view > .page-header { display: grid; grid-template-columns: minmax(0,1fr) auto; align-items: center; column-gap: 8px; }
  .standards-view > .page-header p { display: none; }
  .standards-view > .page-header h1 { font-size: clamp(17px, 5vw, 22px); }
  .standards-view > .page-header button { min-height: 44px; padding-inline: 9px; font-size: 13px; }
  .standards-catalog .standards-filters { grid-template-columns: repeat(2, minmax(0,1fr)); gap: 10px; }
  .standards-filters .keyword { grid-column: 1 / -1; }
  .library-nav { display: grid; grid-template-columns: repeat(2,minmax(0,1fr)); gap: 4px 12px; padding: 0; }
  .library-nav button { font-size: 13px; min-height: 44px; }
  .library-nav button span { font-size: 12px; margin-left: 0; }
  .library-nav select.mobile-industry { grid-column: 1/-1; width: 100%; order: -1; min-height: 44px; font-size: 16px; }
  .rule-search, .rule-info, .rule-pages { padding-inline: 12px; }
  .kind-options { width: 100%; justify-content: space-between; }
  .kind-options button { flex: auto; padding-inline: 4px; font-size: 12px; }
  .rule-scroll { max-height: max(460px, 70dvh); }
  .rule-info { font-size: 12px; }
  .field-hits { margin-inline: 12px; }
  .field-hits button { min-height: 44px; }
  .reference-banner { margin-inline: 12px; }
  .default-box summary { display: grid !important; grid-template-columns: 1fr auto auto; padding: 12px 14px; gap: 7px; }
  .default-box summary::after { grid-column: 3; grid-row: 1; }
  .default-action { grid-column: 2; grid-row: 1; }
  .default-box summary strong { grid-column: 1/-1; }
  .standards-default { grid-template-columns: minmax(0,1fr); padding: 14px; }
  .standards-table-region { max-height: none; }
  .standards-table, .standards-table tbody { display: block; min-width: 0; width: 100%; }
  .standards-table thead { display: none; }
  .standards-table tbody tr { display: grid; grid-template-columns: minmax(0,1fr) auto; gap: 10px; padding: 15px; border-bottom: 1px solid var(--line); }
  .standards-table tbody tr :is(th,td) { display: block; padding: 0; border: 0; width: auto; white-space: normal; }
  .standards-table tbody tr th { grid-column: 1/-1; }
  .standards-table tbody tr td:nth-child(2) { display:flex; flex-wrap: wrap; align-items:center; gap: 5px; grid-column: 1/-1; }
  .standards-table tbody tr td:nth-child(2) .table-secondary { margin: 0; }
  .standards-table tr.selected th { box-shadow: none; }
  .standards-table tbody tr td.table-actions { align-self: center; }
}
</style>
