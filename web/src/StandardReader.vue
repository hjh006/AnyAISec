<script setup lang="ts">
import { computed, nextTick, onMounted, ref, shallowRef } from 'vue'
import { documentationUrl } from './api'
import { containDialogTab } from './dialog-keyboard'
import { standardKindLabels, standardStatusLabels, type ClassificationStandard, type ClassificationStandards, type StandardDecision } from './classification-standards'
import { filterDecisions, readerContent, sections, type DecisionRow, type ReaderSection } from './standard-reader'
import StandardDecisionTable from './StandardDecisionTable.vue'
import StandardFieldBrowser from './StandardFieldBrowser.vue'
import StandardImpactMatrix from './StandardImpactMatrix.vue'
import StandardGeneralCheck from './StandardGeneralCheck.vue'
import Icon from './Icon.vue'

const props = defineProps<{ catalog: ClassificationStandards; initial: ClassificationStandard; search: string; fieldKey?: string; decisionKey?: string }>()
const emit = defineEmits<{ close: [] }>()
const dialog = ref<HTMLDialogElement>()
const body = ref<HTMLElement>()
const title = ref<HTMLElement>()
const selected = shallowRef(props.initial)
const guide = computed(() => props.catalog.guides?.[selected.value.id])
const content = computed(() => readerContent(selected.value, guide.value))
const related = computed(() => (guide.value?.related ?? []).flatMap(id => props.catalog.items.filter(s => s.id === id)))
const initial = content.value.locate(props.search)
const fieldSelection = ref(props.fieldKey ?? '')
const decisionKey = ref(props.decisionKey ?? '')
const linked = computed(() => decisionKey.value ? content.value.decisions.find(d => d.key === decisionKey.value && d.fieldCount) : undefined)
const fieldRows = computed(() => content.value.linkedFields.get(decisionKey.value) ?? content.value.fields)
const tab = ref<ReaderSection>((fieldSelection.value || linked.value) && content.value.fields.length ? 'fields' : initial?.tab ?? content.value.tabs[0])
const query = ref(initial?.query ?? '')
const grade = ref('')
const decisionKind = ref<StandardDecision['kind'] | ''>('')
const decisions = computed(() => filterDecisions(content.value.decisions, query.value, decisionKind.value))
const excerpt = computed(() => !selected.value.rules.length && content.value.rules.length > 0)
const stack = ref<{ id: string; tab: ReaderSection; query: string; grade: string; kind: typeof decisionKind.value; field: string; scroll: number }[]>([])
const tabName = (section: ReaderSection) => section === 'rules' && excerpt.value ? '参考节选' : sections[section]
const filter = (section: ReaderSection, index: number) => content.value.matches(section, index, query.value.trim())
const rules = computed(() => content.value.rules.filter((r, i) =>
  filter('rules', i) && (!grade.value || (grade.value === '*' ? !r.levelCodes?.length : r.levelCodes?.includes(grade.value)))))
const levels = computed(() => content.value.levels.filter((_, i) => filter('levels', i)))
const categories = computed(() => content.value.categories.filter((_, i) => filter('categories', i)))
const checks = computed(() => content.value.checks.map((row,i) => ({...row, step: i + 1})).filter((_, i) => filter('checks', i)))
const shown = computed(() => ({ decisions: decisions.value.length, fields: content.value.fields.length, rules: rules.value.length, levels: levels.value.length, checks: checks.value.length, categories: categories.value.length }))
const byGrade = (code: string) => content.value.rules.filter(r => r.levelCodes?.includes(code))
const levelLabel = (code: string) => selected.value.levels.find(l => l.code === code)?.label ?? code
function top() { if (body.value) body.value.scrollTop = 0 }
function switchTab(section: ReaderSection, code = '') {
  tab.value = section
  decisionKey.value = ''
  query.value = ''
  grade.value = code
  decisionKind.value = ''
  top()
}
async function inspectExample(name: string) {
  switchTab('fields')
  fieldSelection.value = ''
  query.value = name
  await nextTick()
  body.value?.querySelector<HTMLInputElement>('input[type=search]')?.focus({ preventScroll: true })
}
function remember() {
  stack.value.push({ id: selected.value.id, tab: tab.value, query: query.value, grade: grade.value, kind: decisionKind.value, field: fieldSelection.value, scroll: body.value?.scrollTop ?? 0 })
}
async function inspectLinked(decision?: DecisionRow) {
  if (decision) remember()
  switchTab('fields')
  fieldSelection.value = ''
  decisionKey.value = decision?.key ?? ''
  await nextTick()
  body.value?.querySelector<HTMLInputElement>('input[type=search]')?.focus({ preventScroll: true })
}
async function follow(target: ClassificationStandard) {
  remember()
  selected.value = target
  fieldSelection.value = ''
  switchTab(content.value.tabs[0])
  await nextTick()
  title.value?.focus({ preventScroll: true })
}
async function back() {
  const previous = stack.value.pop()
  const standard = props.catalog.items.find(s => s.id === previous?.id)
  if (!previous || !standard) return
  selected.value = standard
  decisionKey.value = ''
  tab.value = previous.tab
  grade.value = previous.grade
  fieldSelection.value = previous.field
  decisionKind.value = previous.kind
  query.value = previous.query
  await nextTick()
  if (body.value) body.value.scrollTop = previous.scroll
  title.value?.focus({ preventScroll: true })
}
onMounted(() => {
  dialog.value?.showModal()
  title.value?.focus({ preventScroll: true })
})
</script>

<template>
  <dialog ref="dialog" class="app-dialog standard-reader" aria-labelledby="reader-title"
          @keydown="containDialogTab" @close="emit('close')" @click.self="dialog?.close()">
    <header class="reader-head">
      <div>
        <div class="eyeline">
          <button v-if="stack.length" type="button" class="inline-link" @click="back"><Icon name="back"/>返回上项</button>
          <span>{{ selected.code }}</span><span>{{ selected.industry }}</span>
          <span>{{ standardKindLabels[selected.kind] }}</span><span>{{ standardStatusLabels[selected.status] }}</span>
        </div>
        <h2 id="reader-title" ref="title" tabindex="-1">{{ selected.title }}</h2>
      </div>
      <button type="button" class="close-reader" aria-label="关闭标准详情" @click="dialog?.close()"><Icon name="close"/></button>
    </header>
    <div class="reader-nav" role="group" aria-label="标准详情分类">
      <button v-for="section in content.tabs" :key="section" type="button" :aria-pressed="tab === section" @click="switchTab(section)">
        {{ tabName(section) }}<span v-if="section !== 'sources'">{{ content[section].length }}</span>
      </button>
    </div>
    <div v-if="tab !== 'sources' && tab !== 'fields'" class="reader-filter">
      <input v-model="query" type="search" :aria-label="'搜索' + tabName(tab)" :placeholder="'在' + tabName(tab) + '中搜索'" maxlength="160" autocomplete="off" @input="top">
      <select v-if="tab === 'decisions'" v-model="decisionKind" aria-label="判定类型" @change="top">
        <option value="">全部判定类型</option>
        <option v-for="k in new Set(content.decisions.map(d => d.row.kind))" :key="k">{{ k }}</option>
      </select>
      <select v-else-if="tab === 'rules' && content.levels.length" v-model="grade" aria-label="条款适用等级" @change="top">
        <option value="">全部适用等级</option>
        <option v-for="level in content.levels" :key="level.code" :value="level.code">{{ level.label }}（{{ byGrade(level.code).length }}）</option>
        <option v-if="content.rules.some(r => !r.levelCodes?.length)" value="*">未限定等级</option>
      </select>
      <span role="status">{{ shown[tab] }} / {{ content[tab].length }} 项</span>
    </div>
    <div ref="body" class="reader-body" :class="{ 'field-body': tab === 'fields' }" role="region" :aria-label="tabName(tab)" tabindex="0">
      <div v-if="tab !== 'fields' && (guide?.limitation || !selected.rules.length)" class="scope-warning">
        <strong>{{ selected.status === 'superseded' ? '历史版本，仅供追溯' : excerpt ? '参考节选，不可作为正式定级条款' : '正式条款尚未核实' }}</strong>
        <p v-if="guide?.material">{{ guide.material }}</p>
        <p>{{ guide?.limitation || '请查阅发布机构的正式版本，核实等级和适用条件。' }}</p>
        <div v-if="related.length && tab !== 'sources'" class="related">
          对照查阅
          <button v-for="s in related" :key="s.id" type="button" class="inline-link" :title="s.title" @click="follow(s)">{{ s.code }}</button>
        </div>
      </div>
      <div v-if="tab !== 'sources' && !shown[tab]" class="empty-state" role="status">
        <p>{{ grade && !query ? '此等级没有单独关联的条款，可查看未限定等级的通用规则。' : '当前栏目没有符合条件的内容。' }}</p>
        <button class="button button-secondary" type="button" @click="switchTab(tab)">清除筛选</button>
      </div>
      <template v-else-if="tab === 'fields'">
        <aside v-if="linked" class="linked-scope" aria-label="关联判定">
          <div>
            <b>{{ linked.reference ? '参考判定' : '关联判定' }} · {{ linked.row.object }}</b>
            <button type="button" class="inline-link" @click="inspectLinked()">查看本标准全部数据项</button>
          </div>
          <p>{{ linked.row.condition }}<span> → </span>{{ linked.row.result }}</p>
          <p v-if="linked.row.exception">{{ linked.row.exception }}</p>
          <small>{{ linked.row.clause }} · 关联仅说明需核对该条件，不代表已满足。</small>
        </aside>
        <StandardFieldBrowser :key="selected.id + decisionKey" :rows="fieldRows"
                              v-model:query="query" v-model:selection="fieldSelection"/>
      </template>
      <div v-else-if="tab === 'decisions'" class="decision-area">
        <StandardImpactMatrix v-if="!query && !decisionKind" :key="selected.id" :matrix="content.matrix"/>
        <StandardGeneralCheck v-if="!query && !decisionKind" :key="'subgrades-' + selected.id" :rows="content.decisions"/>
        <StandardDecisionTable :rows="decisions" link-fields @fields="inspectLinked"/>
      </div>
      <template v-else-if="tab === 'rules'">
        <article v-for="rule in rules" :key="rule.clause+rule.title" class="entry">
          <div class="entry-heading"><h3>{{ rule.title }}</h3><span class="clause">{{ rule.clause }}</span></div>
          <dl>
            <div><dt>{{ rule.reference ? '节选概述' : '判定条件' }}</dt><dd>{{ rule.criterion }}</dd></div>
            <div v-if="content.levels.length"><dt>适用等级</dt><dd>
              <template v-if="rule.levelCodes?.length"><span v-for="code in rule.levelCodes" :key="code" class="grade-label">{{ levelLabel(code) }}</span></template>
              <span v-else>未限定等级</span>
            </dd></div>
            <div><dt>取证材料</dt><dd>{{ rule.evidence }}</dd></div>
            <div v-if="rule.example" class="example"><dt>实务示例</dt><dd>{{ rule.example }}</dd></div>
          </dl>
        </article>
      </template>
      <template v-else-if="tab === 'levels'">
        <p class="hint">等级沿用本标准的名称和顺序。法定类别仅显示已登记的对应关系。</p>
        <article v-for="level in levels" :key="level.code" class="entry">
          <div class="entry-heading">
            <h3>{{ level.label }}</h3>
            <button v-if="byGrade(level.code).length" type="button" class="inline-link" @click="switchTab('rules',level.code)">
              查看 {{ byGrade(level.code).length }} 条关联规则 <Icon name="arrow"/>
            </button>
          </div>
          <dl>
            <div v-if="level.note"><dt>复核要点</dt><dd>{{ level.note }}</dd></div>
            <div><dt>法定类别</dt><dd>{{ level.category || '未登记直接映射，需另行核对适用目录和主管部门认定。' }}</dd></div>
            <div v-if="byGrade(level.code).length"><dt>条款定位</dt><dd>{{ byGrade(level.code).map(r => r.clause).join('、') }}</dd></div>
          </dl>
        </article>
      </template>
      <template v-else-if="tab === 'categories'">
        <p class="hint">以下为平台整理的业务分类示例。请结合字段实际用途和关联关系判断归属。</p>
        <article v-for="c in categories" :key="c.name" class="entry">
          <h3>{{ c.name }}</h3>
          <dl>
            <div><dt>数据示例</dt><dd>
              <template v-for="item in c.examples" :key="item">
                <button v-if="content.fields.length" type="button" class="sample" @click="inspectExample(item)">{{ item }} <Icon name="arrow"/></button>
                <span v-else class="sample">{{ item }}</span>
              </template>
            </dd></div>
            <div><dt>归类边界</dt><dd>{{ c.boundary }}</dd></div>
          </dl>
        </article>
      </template>
      <template v-else-if="tab === 'checks'">
        <p class="hint">按业务情形核对以下步骤。证据不足时保留待评定状态。</p>
        <article v-for="check in checks" :key="check.step" class="entry">
          <h3><span class="step">{{ check.step }}</span>{{ check.title }}</h3>
          <dl>
            <div><dt>适用情形</dt><dd>{{ check.condition }}</dd></div>
            <div><dt>判断方法</dt><dd>{{ check.action }}</dd></div>
            <div><dt>取证材料</dt><dd>{{ check.evidence }}</dd></div>
          </dl>
        </article>
      </template>
      <template v-else>
        <section class="entry">
          <h3>适用范围</h3><p>{{ selected.scope }}</p>
          <dl>
            <div><dt>发布机构</dt><dd>{{ selected.authority }}</dd></div>
            <div><dt>发布日期</dt><dd>{{ selected.publishedOn || '未登记' }}</dd></div>
            <div><dt>实施日期</dt><dd>{{ selected.effectiveOn || '未登记' }}</dd></div>
            <div><dt>目录核验</dt><dd>{{ catalog.catalogAsOf || '未登记' }}</dd></div>
            <div v-if="catalog.guidesAsOf"><dt>指引更新</dt><dd>{{ catalog.guidesAsOf }}</dd></div>
            <div v-if="guide?.material && !guide.limitation"><dt>核对材料</dt><dd>{{ guide.material }}</dd></div>
          </dl>
        </section>
        <section class="entry links">
          <h3>公开来源</h3>
          <a v-if="documentationUrl(selected.url)" class="inline-link" :href="documentationUrl(selected.url)" target="_blank" rel="noopener noreferrer">{{ selected.code }} · {{ selected.authority }}<Icon name="external"/></a>
          <template v-for="s in guide?.sources" :key="s.url">
            <a v-if="documentationUrl(s.url)" class="inline-link" :href="documentationUrl(s.url)" target="_blank" rel="noopener noreferrer">{{ s.label }}<Icon name="external"/></a>
          </template>
        </section>
        <section v-if="related.length" class="entry links">
          <h3>相关标准与依据</h3>
          <button v-for="s in related" :key="s.id" type="button" class="inline-link" @click="follow(s)">{{ s.code }} · {{ s.title }}{{ s.status === 'superseded' ? '（已替代）' : '' }}<Icon name="arrow"/></button>
        </section>
      </template>
    </div>
    <footer>
      <span>{{ tab === 'decisions' ? '点击数据对象展开判定依据。' : '' }}示例与核验步骤仅供参考，定级以适用的正式文本为准。</span>
      <a v-if="documentationUrl(selected.url)" :href="documentationUrl(selected.url)" class="inline-link" target="_blank" rel="noopener noreferrer">官方来源<Icon name="external"/></a>
    </footer>
  </dialog>
</template>
<style scoped>
.standard-reader.app-dialog {
  --dialog-width: 1000px;
  --edge: clamp(16px, 3vw, 32px);
  height: min(850px, calc(100dvh - 2 * var(--dialog-gap)));
  margin: auto;
  background: var(--surface-solid);
  font-size: 14px;
  overscroll-behavior: contain;
}
.reader-head, .reader-nav, .reader-filter, footer, .entry-heading, .eyeline, .related, .inline-link { display: flex; align-items: center; gap: 12px; }
.reader-head, footer, .entry-heading { justify-content: space-between; }
.reader-head, .reader-nav, .reader-filter, footer { padding-inline: var(--edge); flex: none; }
.reader-head { padding-block: 23px 14px; align-items: flex-start; }
.eyeline, .related { flex-wrap: wrap; gap: 6px 16px; color: var(--secondary); font-size: 13px; }
.eyeline span:first-of-type { color: var(--accent); font-weight: 650; letter-spacing: .015em; }
.reader-head h2 { font-size: clamp(18px, 2vw, 23px); line-height: 1.45; margin: 6px 0 0; letter-spacing: -.02em; }
.reader-head h2:focus { outline: none; }
.close-reader, .inline-link, .reader-nav button { border: none; background: none; color: inherit; cursor: pointer; font: inherit; }
.close-reader { display: grid; place-items: center; flex: none; width: 34px; height: 34px; border-radius: 50%; background: var(--surface-subtle); }
.close-reader:hover { color: var(--accent); background: var(--accent-soft); }
.reader-nav { gap: 26px; border-bottom: 1px solid var(--line); overflow-x: auto; }
.reader-nav button { padding: 12px 0; color: var(--secondary); font-weight: 550; border-bottom: 3px solid transparent; white-space: nowrap; outline-offset: -3px; }
.reader-nav button span { font-size: 12px; margin-left: 6px; font-variant-numeric: tabular-nums; }
.reader-nav button:hover, .reader-nav button[aria-pressed=true] { color: var(--accent); }
.reader-nav button[aria-pressed=true] { font-weight: 700; border-color: currentColor; }
.reader-filter { padding-block: 12px; background: var(--surface-subtle); border-bottom: 1px solid var(--line); }
.reader-filter input[type=search] { flex: 1 1 auto; max-width: 380px; }
.reader-filter select { flex: 0 1 230px; }
.decision-area { container: decision-area / inline-size; margin-inline: calc(-1 * var(--edge)); }
.scope-warning + .decision-area { margin-top: 16px; }
.reader-filter input[type=search], .reader-filter select { min-width: 0; }
.reader-filter span { margin-left: auto; font-size: 13px; color: var(--secondary); flex: none; font-variant-numeric: tabular-nums; }
.reader-body { padding: 0 var(--edge) 22px; min-height: 0; flex: 1; overflow: auto; overscroll-behavior: contain; line-height: 1.75; overflow-wrap: anywhere; outline-offset: -3px; }
.reader-body.field-body { padding: 0; }
.linked-scope { padding: 12px var(--edge); font-size: 13px; background: var(--surface-subtle); border-bottom: 1px solid var(--line); }
.linked-scope > div { display: flex; align-items: center; flex-wrap: wrap; justify-content: space-between; gap: 3px 12px; }
.linked-scope p { margin: 3px 0; }
.linked-scope span { color: var(--accent); }
.linked-scope small { font-size: 12px; color: var(--secondary); }
.linked-scope button { min-height: 26px; }
.hint, footer { font-size: 13px; color: var(--secondary); }
.hint { margin: 16px 0 0; }
.scope-warning { margin-top: 18px; padding: 12px 16px; border-left: 3px solid #c07a23; background: color-mix(in srgb, #c07a23 8%, var(--surface-solid)); }
.scope-warning p { margin: 4px 0; }
.related { margin-top: 8px; }
.inline-link { display: inline-flex; align-items: center; padding: 0; text-align: left; font-weight: 550; font-size: inherit; gap: 5px; color: var(--accent); text-decoration: none; }
.inline-link:hover { text-decoration: underline; }
.inline-link .icon { flex: none; width: 15px; height: 15px; }
.entry { padding: 22px 0; }
.entry + .entry { border-top: 1px solid var(--line); }
.entry-heading { flex-wrap: wrap; gap: 3px 14px; }
.entry h3 { margin: 0; font-size: 16px; line-height: 1.6; color: var(--ink); }
.entry p, dl { margin: 10px 0 0; }
.clause { color: var(--accent); font-size: 13px; font-weight: 550; }
dl { display: grid; gap: 9px; }
dl > div { display: grid; grid-template-columns: 76px minmax(0,1fr); gap: 8px; align-items: start; }
dd, dt { margin: 0; }
dt { color: var(--secondary); }
.example { padding: 11px 14px; margin-top: 3px; border-radius: 9px; background: color-mix(in srgb, var(--accent) 6%, var(--surface-solid)); }
.example dt { color: var(--accent); font-weight: 600; }
.grade-label, .sample { display: inline-block; margin: 0 6px 3px 0; padding: 1px 9px; font-weight: 550; font-size: 13px; border-radius: 5px; background: var(--accent-soft); color: var(--accent); }
.sample { background: var(--surface-subtle); color: var(--ink); border: 1px solid var(--line); }
button.sample { color: var(--accent); cursor: pointer; display: inline-flex; align-items: center; gap: 5px; min-height: 34px; }
button.sample:hover { background: var(--accent-soft); }
button.sample .icon { width: 14px; height: 14px; }
.step { display: inline-block; margin-right: 10px; color: var(--accent); font-variant-numeric: tabular-nums; }
.links { display: grid; justify-items: start; gap: 12px; }
footer { padding-block: 14px; border-top: 1px solid var(--line); line-height: 1.55; }
footer .inline-link { flex: none; }
@media (max-width: 660px) {
  .linked-scope button { min-height: 44px; }
  .reader-head { padding-block: 14px 5px; }
  .eyeline { font-size: 12px; gap: 4px 10px; }
  .reader-nav { display: grid; grid-template-columns: repeat(3,minmax(0,1fr)); gap: 0 6px; font-size: 12px; }
  .reader-nav button { padding-block: 7px; }
  .reader-nav button span { margin-left: 3px; }
  .reader-filter { flex-wrap: wrap; gap: 6px; padding-block: 8px; }
  .reader-filter select { flex: 1 1 140px; }
  .reader-filter input[type=search] { flex: 1 1 154px; width: 100%; max-width: unset; }
  dl > div { grid-template-columns: minmax(0,1fr); gap: 2px; }
  dt, footer { font-size: 12px; }
  .entry { padding: 16px 0; }
  .reader-head h2 { font-size: 17px; }
  .clause { width: 100%; }
  .entry-heading button { padding: 6px 0; }
  footer { padding-block: 8px; }
}
@media(max-height:520px) {
  .standard-reader.app-dialog { overflow-y: auto; }
  .reader-body { flex: none; min-height: 120px; overflow: visible; }
}
</style>
