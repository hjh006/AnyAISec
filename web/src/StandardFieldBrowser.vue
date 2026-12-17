<script setup lang="ts">
import { computed, nextTick, onMounted, ref, useId, watch } from 'vue'
import { documentationUrl } from './api'
import type { ClassificationStandard } from './classification-standards'
import { fieldOrigins, fieldResults, type FieldRow } from './standard-reader'
import StandardThresholdCheck from './StandardThresholdCheck.vue'
import StandardCaseCheck from './StandardCaseCheck.vue'
import StandardImpactMatrix from './StandardImpactMatrix.vue'
import StandardGeneralCheck from './StandardGeneralCheck.vue'
import StandardDecisionTable from './StandardDecisionTable.vue'
import Icon from './Icon.vue'

const props = defineProps<{ rows: FieldRow[]; aggregate?: boolean }>()
defineEmits<{ open: [row: FieldRow, event: MouseEvent] }>()
const query = defineModel<string>('query', { default: '' })
const selection = defineModel<string>('selection', { default: '' })
const source = ref('')
const standardId = ref('')
const path = ref('')
const extended = ref(false)
const compare = ref(false)
const panelId = useId()
const list = ref<HTMLElement>()
const detail = ref<HTMLElement>()
const pageSize = 30
const standards = computed(() => {
  const items = new Map<string, ClassificationStandard>()
  for (const row of props.rows) {
    if (!source.value || (source.value === 'reference') === row.reference) items.set(row.standard.id, row.standard)
  }
  return [...items.values()]
})
const scope = computed(() => {
  const ids = new Set(standards.value.map(s => s.id))
  return props.rows.filter(row => ids.has(row.standard.id) && (!standardId.value || row.standard.id === standardId.value))
})
const paths = computed(() => [...new Set(scope.value.map(r => r.group.path))])
const results = computed(() => fieldResults(path.value ? scope.value.filter(r => r.group.path === path.value) : scope.value, query.value))
const matches = computed(() => !extended.value && results.value.named.length ? results.value.named : results.value.all)
const index = computed(() => Math.max(0, matches.value.findIndex(row => row.key === selection.value)))
const selected = computed(() => matches.value[index.value])
const pathsToCheck = computed(() => {
  const groups = new Map<string, FieldRow['direct']>()
  for (const row of selected.value?.direct ?? []) {
    if (!row.row.steps?.length) continue
    const name = row.row.object
    if (!groups.has(name)) groups.set(name, [])
    groups.get(name)!.push(row)
  }
  return groups
})
const start = computed(() => Math.floor(index.value / pageSize) * pageSize)
const page = computed(() => matches.value.slice(start.value, start.value + pageSize))
const hasFilters = computed(() => !!(query.value || source.value || standardId.value || path.value))
const links = computed(() => {
  const row = selected.value
  if (!row) return []
  const urls = [{ label: row.standard.authority + ' · 发布信息', url: row.standard.url }, ...row.guide?.sources ?? []]
  return urls.flatMap(({ label, url }) => {
    const href = documentationUrl(url)
    return href ? [{ label, href }] : []
  })
})
const examples = computed(() => ['手机号', '身份证号', 'VIN', '实时水位', '域名']
  .filter(name => scope.value.some(row => row.item.name === name || row.item.aliases?.includes(name))))

function reset() {
  query.value = source.value = standardId.value = path.value = selection.value = ''
}

watch(() => props.rows, () => {
  standardId.value = path.value = source.value = ''
  extended.value = compare.value = false
})
watch(source, () => { standardId.value = '' })
watch([source, standardId], () => { path.value = '' })
watch([query, source, standardId, path], () => {
  selection.value = ''
  extended.value = compare.value = false
})
watch([page, start], () => {
  if (list.value) list.value.scrollTop = 0
}, { flush: 'post' })
onMounted(async () => {
  // The reader opens a native dialog on mount. Wait for its layout before
  // positioning a field selected from the full catalog.
  await nextTick()
  const box = list.value
  const choice = box?.querySelector<HTMLElement>('[aria-pressed=true]')
  if (!box || !choice) return
  box.scrollTop = choice.getBoundingClientRect().top - box.getBoundingClientRect().top - (box.clientHeight - choice.offsetHeight) / 2
})
watch(selected, () => {
  if (detail.value) detail.value.scrollTop = 0
}, { flush: 'post' })

async function moveTo(i: number, focus = false) {
  const row = matches.value[i]
  if (!row) return
  selection.value = row.key
  if (!focus) return
  await nextTick()
  const button = list.value?.querySelector<HTMLButtonElement>('[aria-pressed=true]')
  button?.focus({ preventScroll: true })
  button?.scrollIntoView({ block: 'nearest' })
}

async function inspect(i: number) {
  const fromComparison = compare.value
  compare.value = false
  await moveTo(i)
  await nextTick()
  const panel = detail.value
  if (!panel) return
  if (fromComparison) {
    const choice = list.value?.querySelector<HTMLElement>('[aria-pressed=true]')
    if (list.value && choice) list.value.scrollTop = choice.getBoundingClientRect().top - list.value.getBoundingClientRect().top
  }
  if (fromComparison || getComputedStyle(panel).overflowY === 'visible') {
    panel.focus({ preventScroll: true })
    panel.scrollIntoView({ block: 'start' })
  }
}
</script>

<template>
  <div class="field-browser" :class="{ embedded: !aggregate }">
    <div class="field-search">
      <input v-model="query" type="search" placeholder="搜索数据项、字段名或标准号" aria-label="搜索数据项" autocomplete="off" maxlength="160">
      <template v-if="aggregate">
        <select v-model="source" aria-label="数据项依据范围">
          <option value="">全部依据</option>
          <option value="registered">有登记规则</option>
          <option value="reference">仅供参考</option>
        </select>
        <select v-model="standardId" aria-label="数据项所属标准">
          <option value="">全部标准（{{ standards.length }}）</option>
          <option v-for="s in standards" :key="s.id" :value="s.id">{{ s.code }} · {{ s.title }}</option>
        </select>
      </template>
      <select v-if="!aggregate || standardId || standards.length === 1" v-model="path" aria-label="筛选分类路径">
        <option value="">全部分类（{{ paths.length }}）</option>
        <option v-for="p in paths" :key="p">{{ p }}</option>
      </select>
    </div>
    <div class="field-tools">
      <span role="status">{{ results.named.length && !extended ? '名称或别名匹配' : '找到' }} <b>{{ matches.length }}</b> 个数据项</span>
      <div v-if="(query.trim() || !aggregate) && results.all.length" class="result-actions">
        <button v-if="results.named.length && results.all.length > results.named.length" type="button"
                :aria-pressed="extended" @click="extended=!extended; selection=''; compare=false">
          {{ extended ? '只看名称与别名' : '含说明与条件（' + results.all.length + '）' }}
        </button>
        <button v-if="matches.length > 1 || compare" type="button" :aria-pressed="compare" @click="compare=!compare">
          {{ compare ? '返回逐项查看' : '对照结果' }}
        </button>
      </div>
      <div v-if="aggregate && !hasFilters && examples.length" class="try-search">
        <span>常查</span>
        <button v-for="example in examples" :key="example" type="button" @click="query=example">{{ example }}</button>
      </div>
      <button v-if="hasFilters" type="button" @click="reset">清除筛选</button>
    </div>
    <div v-if="!selected" class="empty-state">
      <p>没有匹配的数据项。可缩短关键词，或检查行业和标准范围。</p>
      <button type="button" class="button button-secondary" @click="reset">重置查询</button>
    </div>
    <div v-else-if="compare" class="field-comparison">
      <div class="comparison-list" role="region" aria-label="数据项对照" tabindex="0" :key="start">
        <div v-for="(row,i) in page" :key="row.key" class="comparison-row">
          <div>
            <button type="button" class="comparison-name" @click="inspect(start+i)">{{ row.item.name }} <Icon name="arrow"/></button>
            <p>{{ row.standard.code }} · {{ row.standard.industry }}</p>
            <span class="origin" :class="{ caution: row.reference }">{{ row.reference ? '仅供参考' : fieldOrigins[row.group.origin] }}</span>
            <p class="path">{{ row.group.path.replaceAll(' / ', ' › ') }}</p>
          </div>
          <div>
            <p v-if="row.reference" class="comparison-ref">{{ row.guide?.material }} · 不可用于正式定级</p>
            <p><b>鉴别</b> {{ row.item.identify }}</p>
            <p><b>区分</b> {{ row.item.exclude }}</p>
            <p><b>分级</b> {{ row.item.grading }} {{ row.group.grading }}</p>
            <p class="subtitle">{{ row.group.basis }}</p>
          </div>
        </div>
      </div>
      <div class="pager" v-if="matches.length > pageSize">
        <button :disabled="!start" type="button" aria-label="上一页对照" @click="moveTo(start-pageSize)"><Icon name="back"/></button>
        <span>{{ start+1 }}–{{ start+page.length }} / {{ matches.length }}</span>
        <button :disabled="start+pageSize>=matches.length" type="button" aria-label="下一页对照" @click="moveTo(start+pageSize)"><Icon name="arrow"/></button>
      </div>
    </div>
    <div v-else class="field-columns">
      <div class="field-index">
        <div ref="list" role="group" aria-label="数据项列表" class="choices">
          <button v-for="(row, i) in page" :key="row.key" type="button" :tabindex="row === selected ? 0 : -1"
                  :aria-pressed="row === selected" :aria-controls="panelId"
                  @click="inspect(start + i)"
                  @keydown.down.prevent="moveTo(index+1, true)" @keydown.up.prevent="moveTo(index-1, true)"
                  @keydown.home.prevent="moveTo(0, true)" @keydown.end.prevent="moveTo(matches.length-1, true)">
            <span class="item-name">{{ row.item.name }}<span v-if="row.reference && aggregate" class="ref-label">参考</span></span>
            <span v-if="aggregate && !standardId" class="subtitle">{{ row.standard.industry }} · {{ row.standard.code }}</span>
            <span v-if="!aggregate || standardId || row.ambiguous" class="subtitle">{{ row.group.path }}</span>
          </button>
        </div>
        <div class="pager" v-if="matches.length > pageSize">
          <button :disabled="!start" type="button" aria-label="上一页数据项" @click="moveTo(start-pageSize, true)"><Icon name="back"/></button>
          <span>{{ start+1 }}–{{ start+page.length }} / {{ matches.length }}</span>
          <button :disabled="start + pageSize >= matches.length" type="button" aria-label="下一页数据项" @click="moveTo(start+pageSize, true)"><Icon name="arrow"/></button>
        </div>
      </div>
      <article :id="panelId" ref="detail" class="field-detail" tabindex="0" :aria-label="selected.item.name + '鉴别与分级'">
        <button class="return-to-list" type="button" @click="moveTo(index, true)"><Icon name="back"/>返回数据项列表</button>
        <div :key="selected.key">
          <div class="detail-heading">
            <div aria-live="polite">
              <div class="standard-line">
                <span class="origin" :class="{ caution: selected.reference }">{{ selected.reference ? '仅供参考' : fieldOrigins[selected.group.origin] }}</span>
                <span v-if="aggregate">{{ selected.standard.code }}</span>
                <span v-if="selected.reference">{{ fieldOrigins[selected.group.origin] }}</span>
              </div>
              <h3>{{ selected.item.name }}</h3>
            </div>
            <button v-if="aggregate" type="button" class="read-all" aria-haspopup="dialog" @click="$emit('open', selected, $event)">
              查看标准<Icon name="arrow"/>
            </button>
          </div>
          <p class="path">{{ selected.group.path.replaceAll(' / ', ' › ') }}</p>
          <p v-if="selected.item.aliases?.length" class="aliases">
            <span>检索线索</span>
            <code v-for="alias in selected.item.aliases" :key="alias">{{ alias }}</code>
          </p>
          <aside v-if="selected.reference" class="material-note">
            <strong>{{ selected.guide?.material || '参考资料' }}</strong>
            <p>{{ selected.guide?.limitation || '尚未核实正式规则，不能据此作出定级结论。' }}</p>
          </aside>
          <dl class="instructions">
            <div><dt>如何鉴别</dt><dd>{{ selected.item.identify }}</dd></div>
            <div><dt>容易混淆</dt><dd>{{ selected.item.exclude }}</dd></div>
            <div class="grade">
              <dt>如何分级</dt>
              <dd>
                <strong v-if="selected.item.grading">{{ selected.item.grading }}</strong>
                {{ selected.group.grading }}
              </dd>
            </div>
            <div v-if="selected.item.scenario"><dt>判断示例</dt><dd>{{ selected.item.scenario }}</dd></div>
            <div><dt>核验材料</dt><dd>{{ selected.group.evidence }}</dd></div>
            <div><dt>依据定位</dt><dd>
              <span v-if="aggregate">{{ selected.standard.title }}<br></span>
              {{ selected.group.basis }}
            </dd></div>
          </dl>
          <StandardThresholdCheck :rows="selected.direct"/>
          <StandardCaseCheck v-for="[name, entries] in pathsToCheck" :key="name" :rows="entries"/>
          <StandardImpactMatrix :matrix="selected.matrix"/>
          <StandardGeneralCheck v-if="selected.subgrades.length" :rows="selected.subgrades"/>
          <div class="branches" v-if="selected.direct.length">
            <details :open="selected.direct.length <= 4">
              <summary>相关判定条件与例外 <span>{{ selected.direct.length }}</span></summary>
              <StandardDecisionTable :rows="selected.direct" hide-threshold/>
            </details>
            <details v-if="selected.other.length">
              <summary>同类数据的其他条件 <span>{{ selected.other.length }}</span></summary>
              <StandardDecisionTable :rows="selected.other"/>
            </details>
          </div>
          <details v-if="links.length" class="evidence-links">
            <summary>查阅来源 <span>{{ links.length }}</span></summary>
            <a v-for="s in links" :key="s.href" :href="s.href" target="_blank" rel="noopener noreferrer">{{ s.label }} <Icon name="external"/></a>
          </details>
          <p class="disclaimer">字段写法和鉴别提示由平台整理，列名相同也需核对业务语义。定级以适用的正式文本和主管部门认定为准。</p>
        </div>
      </article>
    </div>
  </div>
</template>

<style scoped>
.field-browser { min-width: 0; container: fields / inline-size; color: var(--ink); font-size: 14px; --inset: clamp(14px, 2cqi, 22px); }
.field-search, .field-tools, .try-search, .pager, .detail-heading, .standard-line, .aliases, .read-all { display: flex; align-items: center; }
.field-search { gap: 10px; flex-wrap: wrap; padding: 16px var(--inset) 0; }
.field-search input[type=search] { min-width: 180px; max-width: 100%; width: auto; flex: 2 1 238px; }
.field-search select { min-width: 0; flex: 1 1 170px; max-width: 100%; text-overflow: ellipsis; }
.field-search select:first-of-type:not(:only-of-type) { flex: 0 1 146px; }
.field-tools { padding: 7px var(--inset) 10px; gap: 8px 24px; flex-wrap: wrap; justify-content: space-between; color: var(--secondary); font-size: 13px; min-height: 48px; }
.field-tools b { font-weight: 650; font-variant-numeric: tabular-nums; }
.result-actions { display: flex; gap: 4px 16px; margin-left: auto; flex-wrap: wrap; }
.field-comparison { border-top: 1px solid var(--line); }
.comparison-list { max-height: clamp(400px, calc(100dvh - 400px), 830px); overflow: auto; outline-offset: -3px; }
.embedded .comparison-list { max-height: clamp(315px, calc(100dvh - 400px), 540px); }
.comparison-row { display: grid; grid-template-columns: minmax(180px, 27%) minmax(0, 1fr); gap: 6px 18px; padding: 16px var(--inset); font-size: 13px; line-height: 1.7; overflow-wrap: anywhere; }
.comparison-row + .comparison-row { border-top: 1px solid var(--line); }
.comparison-row b { color: var(--secondary); font-weight: 600; margin-right: 4px; }
.comparison-row p { margin: 0 0 6px; }
.comparison-row .path { margin: 8px 0 0; }
.comparison-ref { color: light-dark(#915305,#ffc680); }
.field-browser .comparison-name, .field-browser .return-to-list { color: var(--accent); background: none; font-weight: 650; padding: 0; margin-bottom: 6px; border: 0; text-align: left; min-height: 30px; }
.field-browser .comparison-name { font-size: 15px; }
.comparison-name:hover { text-decoration: underline; }
.field-browser .return-to-list { display: none; }
.field-browser .field-detail { scroll-margin-top: var(--sticky-offset, 76px); }
.try-search { gap: 4px 14px; flex-wrap: wrap; }
.field-browser button { font: inherit; cursor: pointer; }
.field-tools button, .pager button, button.read-all { border: none; color: var(--accent); background: transparent; padding: 2px; min-height: 30px; font-weight: 550; }
.field-tools button:hover, button.read-all:hover, .evidence-links a:hover { text-decoration: underline; }
.field-columns { display: grid; grid-template-columns: clamp(214px, 28%, 306px) minmax(0, 1fr); height: clamp(480px, calc(100dvh - 368px), 830px); border-top: 1px solid var(--line); }
.embedded .field-columns { height: clamp(330px, calc(100dvh - 346px), 557px); }
.field-index { display: flex; flex-direction: column; min-height: 0; background: var(--surface-subtle); border-right: 1px solid var(--line); }
.choices { flex: 1; overflow: auto; scroll-padding: 4px; }
.choices button { display: grid; width: 100%; align-content: center; gap: 4px; text-align: left; padding: 13px var(--inset); background: transparent; color: inherit; border: 0; border-bottom: 1px solid var(--line); outline-offset: -3px; line-height: 1.5; overflow-wrap: anywhere; }
.choices button:hover { background-color: color-mix(in srgb, var(--accent) 5%, transparent); }
.choices button[aria-pressed=true] { background: var(--accent-soft); box-shadow: inset 3px 0 var(--accent); }
.choices button[aria-pressed=true] .item-name { color: var(--accent); }
.item-name { font-weight: 650; }
.subtitle, .aliases, .standard-line, .disclaimer { font-size: 12px; color: var(--secondary); }
.ref-label, .origin { background: var(--accent-soft); color: var(--accent); font-size: 12px; font-weight: 600; padding: 2px 7px; border-radius: 5px; }
.ref-label { margin-left: 6px; }
.pager { border-top: 1px solid var(--line); background: var(--surface-solid); padding: 4px 8px; justify-content: space-between; font-size: 12px; font-variant-numeric: tabular-nums; color: var(--secondary); }
.pager button { min-height: 36px; min-width: 36px; border-radius: 8px; }
.pager button:hover:enabled { background: var(--accent-soft); }
.pager button:disabled { color: var(--secondary); opacity: .5; cursor: default; }
.pager .icon, .read-all .icon, .evidence-links .icon { height: 15px; width: 15px; }
.field-detail { min-width: 0; overflow: auto; padding: 20px clamp(16px, 3cqi, 32px) 22px; line-height: 1.72; overflow-wrap: anywhere; outline-offset: -3px; }
.detail-heading { justify-content: space-between; align-items: flex-start; gap: 12px; }
.standard-line { flex-wrap: wrap; gap: 4px 9px; }
.field-detail h3 { font-size: 21px; letter-spacing: -.02em; margin: 7px 0 0; line-height: 1.45; }
button.read-all { flex: none; gap: 5px; font-size: 13px; }
.path { margin: 3px 0; color: var(--accent); font-size: 13px; font-weight: 550; }
.aliases { flex-wrap: wrap; gap: 6px; margin: 10px 0 0; }
.aliases code { padding: 2px 7px; border-radius: 5px; background: var(--surface-subtle); font: inherit; }
.caution, .ref-label { color: light-dark(#8b4c00, #ffc779); background: color-mix(in srgb, #e59725 12%, transparent); }
.material-note { padding: 10px 13px; font-size: 13px; background: color-mix(in srgb, #e59725 8%, var(--surface-solid)); border-left: 3px solid #bc7816; margin-top: 16px; }
.material-note p { margin: 3px 0 0; }
.instructions { margin: 17px 0 0; border-top: 1px solid var(--line); }
.instructions > div { display: grid; grid-template-columns: 66px minmax(0, 1fr); gap: 14px; margin-top: 13px; }
.instructions dt { font-size: 13px; font-weight: 600; color: var(--secondary); line-height: 1.85; }
.instructions dd { margin: 0; }
.grade strong { display: block; font-weight: 650; margin-bottom: 4px; }
.instructions .grade { --tint: color-mix(in srgb, var(--accent) 6%, var(--surface-solid)); margin-block: 23px; background: var(--tint); box-shadow: 0 0 0 10px var(--tint); }
.grade dt { color: var(--accent); }
.branches { container: decision-area / inline-size; }
.field-detail details { border-top: 1px solid var(--line); }
.field-detail details:first-child { margin-top: 18px; }
.field-detail summary { padding-block: 11px; font-weight: 600; cursor: pointer; font-size: 13px; }
.field-detail summary span { color: var(--secondary); margin-left: 4px; font-variant-numeric: tabular-nums; }
.evidence-links a { color: var(--accent); margin: 0 0 9px; display: block; font-size: 13px; }
.disclaimer { margin: 12px 0 0; }
@container fields (max-width: 670px) {
  .field-browser .return-to-list { display: inline-flex; gap: 5px; align-items: center; min-height: 44px; font-weight: 500; }
  .field-browser .comparison-name { min-height: 44px; }
  .comparison-row { grid-template-columns: minmax(0,1fr); }
  .result-actions { margin: 0; }
  .field-search { padding-top: 12px; gap: 8px; display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1.3fr); }
  .field-search input[type=search], .field-search select:only-of-type, .field-search select:nth-of-type(3) { grid-column: 1/-1; }
  .field-search :is(input[type=search],select) { width: 100%; min-width: 0; min-height: 44px; font-size: 16px; }
  .field-tools { gap: 4px 10px; }
  .field-tools button, .read-all, .pager button { min-width: 44px; min-height: 44px; }
  .try-search { display: none; }
  .field-columns, .embedded .field-columns { display: flex; flex-direction: column; height: auto; }
  .field-index { border: none; border-bottom: 1px solid var(--line); }
  .choices { max-height: 190px; flex: none; }
  .choices button { padding-block: 9px; }
  .field-detail { overflow: visible; }
  .field-detail h3 { font-size: 19px; }
  .instructions > div { grid-template-columns: 1fr; gap: 2px; }
  .field-detail summary { min-height: 44px; }
}
@media (forced-colors: active) {
  .choices button[aria-pressed=true] { border-inline-start: 4px solid Highlight; }
}
</style>
