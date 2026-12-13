<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { activityKindLabels } from './activity'
import { ApiError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import { templateKinds, type CheckTemplate } from './template'
import TemplateCriteria from './TemplateCriteria.vue'
import Icon from './Icon.vue'

const props = defineProps<{ workspace: Workspace; revisionId?: string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const pageUrl = `#/${encodeURIComponent(props.workspace.slug)}/templates`
const apiUrl = workspacePath(props.workspace.slug) + '/templates'
const templates = ref<CheckTemplate[]>([])
const revision = ref<CheckTemplate | null>(null)
const kind = ref('')
const loading = ref(true)
const errorMessage = ref('')
const selectedId = ref<number>()
const selected = computed(() => templates.value.find(t => t.id === selectedId.value) ?? templates.value[0])
const selectedItemKey=ref('')
const activeTemplate=computed(()=>revision.value??selected.value)
const selectedItem=computed(()=>activeTemplate.value?.items.find(i=>i.key===selectedItemKey.value)??activeTemplate.value?.items[0])
const selectedItems=computed(()=>selectedItem.value?[selectedItem.value]:[])
function scrollItem(key:string){selectedItemKey.value=key}
function chooseTemplate(id:number){selectedId.value=id;selectedItemKey.value=''}
let active: AbortController | undefined

async function load() {
  active?.abort()
  const operation = new AbortController()
  active = operation
  loading.value = true
  errorMessage.value = ''
  try {
    const options = { signal: operation.signal }
    if (props.revisionId) {
      revision.value = await request<CheckTemplate>(apiUrl + '/' + encodeURIComponent(props.revisionId), options)
    } else {
      const query = kind.value ? '?kind=' + encodeURIComponent(kind.value) : ''
      const result = await request<{ items: CheckTemplate[] }>(apiUrl + query, options)
      if (!operation.signal.aborted) templates.value = result.items
    }
  } catch (error) {
    if (operation.signal.aborted) return
    if (error instanceof ApiError && error.status === 401) emit('sessionExpired')
    else errorMessage.value = describeError(error)
  } finally {
    if (!operation.signal.aborted) loading.value = false
  }
}

onMounted(() => { void load() })
onBeforeUnmount(() => active?.abort())
</script>

<template>
  <a v-if="revisionId" class="back-link" :href="pageUrl"><Icon name="back" />返回检查模板</a>
  <header class="page-header ai-section-masthead">
    <div>
      <h1>{{ revision?.title || '检查模板与采用版本' }}</h1>
      <p v-if="revision">{{ activityKindLabels[revision.kind] }} · 版本 {{ revision.version }} · {{ revision.builtIn ? '内置模板' : '工作区模板' }}</p>
      <p v-else>为对外共享、数据出境和 AI 使用定义可复用的检查项。</p>
    </div>
    <div v-if="workspace.role === 'owner' && (!revisionId || revision)" class="page-actions">
      <a v-if="!revisionId" class="button button-primary" :href="pageUrl + '/new'"><Icon name="plus" />新建模板</a>
      <template v-else-if="revision">
        <a v-if="!revision.builtIn" class="button button-primary" :href="pageUrl + '/revise/' + revision.id"><Icon name="plus" />发布新版本</a>
        <a :class="['button', revision.builtIn ? 'button-primary' : 'button-secondary']" :href="pageUrl + '/new/' + revision.id">
          从此版本创建模板
        </a>
      </template>
    </div>
  </header>
  <div v-if="errorMessage" class="message message-error page-feedback">
    <p role="alert">{{ errorMessage }}</p>
    <button type="button" class="button button-secondary" @click="load">重新读取</button>
  </div>
  <p v-else-if="revisionId && loading" class="message" role="status">正在读取模板版本…</p>
  <div v-else-if="revision" class="template-version-workbench"><nav class="panel template-outline" aria-label="检查项目录"><h2>检查项目录</h2><button v-for="(item,index) in revision.items" :key="item.key" :class="{active:selectedItem?.key===item.key}" :aria-pressed="selectedItem?.key===item.key" @click="scrollItem(item.key)"><span>{{ String(index+1).padStart(2,'0') }}</span>{{ item.title }}</button></nav><section class="panel" aria-labelledby="template-items-title">
    <div class="panel-heading">
      <div><h2 id="template-items-title">检查项</h2><p>选择适用于本次活动的检查项，并在取证时记录实际范围。</p></div>
      <span class="badge status-draft">{{ revision.items.length.toLocaleString('zh-CN') }} 项</span>
    </div>
    <ol class="template-items">
      <li v-for="item in selectedItems" :key="item.key" :id="'template-item-' + item.key">
        <div class="template-item-heading"><h3>{{ item.title }}</h3><span class="badge status-in_review">{{ item.requirementCode }}</span></div>
        <TemplateCriteria :item="item" />
      </li>
    </ol>
  </section><aside class="template-version-rail"><section class="panel"><h2>采用版本</h2><span class="badge status-draft">v{{ revision.version }}</span><dl><div><dt>活动类型</dt><dd>{{ activityKindLabels[revision.kind] }}</dd></div><div><dt>模板来源</dt><dd>{{ revision.builtIn ? '内置模板' : '工作区模板' }}</dd></div><div><dt>发布记录</dt><dd class="mono">#{{ revision.id }}</dd></div><div><dt>发布时间</dt><dd>{{ formatDate(revision.createdAt) }}</dd></div><div><dt>检查项</dt><dd>{{ revision.items.length.toLocaleString('zh-CN') }} 项</dd></div></dl></section><section class="panel"><h2>版本留存</h2><p>检查创建时固定采用的模板版本。适用条件、取证要求和验收标准随检查留存，可在证据和报告中追溯。</p><p>发布新版本后，既有检查继续采用原版本。</p></section></aside></div>
  <div v-else-if="!revisionId && !errorMessage" class="template-catalog-workbench"><section class="panel" aria-labelledby="template-catalog-title" :aria-busy="loading">
    <div class="panel-heading">
      <div><h2 id="template-catalog-title">模板目录</h2><p>在新建关联检查时选择模板项。已创建的检查保留所选版本。</p></div>
    </div>
    <div class="filter-bar">
      <div class="field">
        <label for="template-kind-filter">活动类型</label>
        <select id="template-kind-filter" v-model="kind" @change="load">
          <option value="">全部类型</option>
          <option v-for="entry in templateKinds" :key="entry" :value="entry">{{ activityKindLabels[entry] }}</option>
        </select>
      </div>
    </div>
    <p v-if="loading" class="empty-state" role="status">正在读取模板目录…</p>
    <ul v-else-if="templates.length" class="template-catalog">
      <li v-for="entry in templates" :key="entry.id">
        <button type="button" class="template-catalog-link" :class="{active:selected?.id===entry.id}" :aria-pressed="selected?.id===entry.id" @click="chooseTemplate(entry.id)">
          <div class="template-catalog-copy">
            <strong>{{ entry.title }}</strong>
            <p>{{ activityKindLabels[entry.kind] }} · {{ entry.builtIn ? '内置模板' : '工作区模板' }} · {{ entry.items.length.toLocaleString('zh-CN') }} 项</p>
          </div>
          <div class="template-catalog-meta"><span class="badge status-draft">版本 {{ entry.version }}</span><time class="wide-date" :datetime="entry.createdAt">{{ formatDate(entry.createdAt) }}</time></div>
          <Icon name="chevron" />
        </button><nav v-if="selected?.id===entry.id" class="catalog-item-tree" aria-label="模板内的检查项"><button v-for="item in entry.items" :key="item.key" :class="{active:selectedItem?.key===item.key}" :aria-pressed="selectedItem?.key===item.key" @click="selectedItemKey=item.key">{{item.title}}</button></nav>
      </li>
    </ul>
    <div v-else class="empty-state"><strong>此场景暂无模板</strong><p>可切换活动类型查看其他模板。</p></div>
  </section><section v-if="selectedItem && selected" class="panel template-requirement-sheet"><header><Icon name="reports"/><div><h2>{{selectedItem.title}}</h2><p>{{selected.title}} · 版本 {{selected.version}}</p></div><span class="badge status-in_review">{{selectedItem.requirementCode}}</span></header><TemplateCriteria :item="selectedItem"/><section class="template-evidence-contract"><h3>采用时保留</h3><div><Icon name="templates"/><span>模板版本<strong class="mono">v{{selected.version}} · #{{selected.id}}</strong></span></div><div><Icon name="checks"/><span>检查条目<strong class="mono">{{selectedItem.key}}</strong></span></div><div><Icon name="reports"/><span>取证条件<strong>范围、观察时点与真实来源</strong></span></div></section><a class="button button-secondary" :href="pageUrl+'/'+selected.id">查看完整采用版本</a><p>条目数量不代表法规覆盖率，记录完整也不直接证明措施有效。</p></section><aside class="template-version-rail"><section v-if="selected" class="panel"><p class="eyebrow">当前模板</p><h2>{{ selected.title }}</h2><span class="badge status-draft">版本 {{ selected.version }}</span><dl><div><dt>活动类型</dt><dd>{{ activityKindLabels[selected.kind] }}</dd></div><div><dt>来源</dt><dd>{{ selected.builtIn ? '内置模板' : '工作区模板' }}</dd></div><div><dt>检查项</dt><dd>{{ selected.items.length.toLocaleString('zh-CN') }} 项</dd></div></dl><a class="button button-primary" :href="pageUrl + '/' + selected.id">查看检查项</a></section><section class="panel"><h2>采用流程</h2><ol><li>选择活动场景与模板版本</li><li>按适用条件创建关联检查</li><li>采集证据并提交独立复核</li></ol><p>目录展示 {{ templates.length.toLocaleString('zh-CN') }} 个模板，具体适用条件以模板检查项为准。</p></section></aside></div>
</template>

<style scoped>
.template-version-workbench { display: grid; grid-template-columns: 220px minmax(0, 1fr) 280px; gap: 16px; align-items: start; }
.template-catalog-workbench { display: grid; grid-template-columns: 260px minmax(0, 1fr) 280px; gap: 16px; align-items: start; }
.template-outline { padding: 16px 10px; position: sticky; top: var(--sticky-offset, 76px); max-height: calc(100dvh - var(--sticky-offset, 76px) - 24px); overflow-y: auto; }
.template-outline h2 { font-size: var(--type-card-title); padding: 0 8px; margin: 0 0 10px; }
.template-outline button { display: flex; gap: 8px; text-align: left; font: inherit; font-size: var(--type-caption); line-height: 1.65; color: var(--secondary); width: 100%; padding: 10px; border-radius: 10px; background: none; border: 0; cursor: pointer; transition: background-color 150ms var(--ease-apple), color 150ms var(--ease-apple); }
.template-outline button span { color: var(--accent); font-family: var(--mono); font-size: var(--type-caption); font-weight: 650; }
.template-outline button:hover { background: var(--surface-subtle); color: var(--ink); }
.template-outline button.active { background: var(--accent-soft); color: var(--accent); font-weight: 650; box-shadow: inset 3px 0 var(--accent); }
.template-version-rail { display: grid; gap: 16px; position: sticky; top: var(--sticky-offset, 76px); max-height: calc(100dvh - var(--sticky-offset, 76px) - 16px); overflow-y: auto; }
.template-version-rail .panel { padding: 20px; }
.template-version-rail h2 { font-size: var(--type-card-title); margin: 0 0 12px; }
.template-version-rail p, .template-version-rail li { font-size: var(--type-caption); color: var(--secondary); line-height: 1.8; }
.template-version-rail ol { padding-left: 18px; }
.template-version-rail dl { display: grid; gap: 12px; margin: 16px 0; }
.template-version-rail dl > div { display: grid; grid-template-columns: 75px minmax(0, 1fr); gap: 8px; font-size: var(--type-caption); }
.template-version-rail dt { color: var(--secondary); }
.template-version-rail dd { margin: 0; overflow-wrap: anywhere; font-weight: 560; }
.template-items { list-style: none; padding: 0 22px; margin: 0; }
.template-items > li { scroll-margin-top: 90px; padding: 20px 0; border-bottom: 1px solid var(--line); }
.template-items > li:last-child { border: 0; }
.template-item-heading { display: flex; justify-content: space-between; gap: 12px; align-items: start; }
.template-item-heading h3 { font-size: var(--type-card-title); margin: 0 0 14px; }
.template-catalog { list-style: none; margin: 0; padding: 8px 10px; display: grid; gap: 4px; }
.template-catalog > li { border-bottom: 1px solid var(--line); padding-bottom: 4px; }
.template-catalog > li:last-child { border-bottom: 0; }
.template-catalog-link { display: flex; align-items: center; width: 100%; border: 0; border-radius: 10px; background: none; font: inherit; text-align: left; padding: 12px 10px; gap: 10px; color: inherit; cursor: pointer; transition: background-color 150ms var(--ease-apple); }
.template-catalog-link:hover { background: var(--surface-subtle); }
.template-catalog-link.active { background: var(--accent-soft); box-shadow: inset 3px 0 var(--accent); }
.template-catalog-copy { flex: 1; min-width: 0; }
.template-catalog-copy strong { font-size: var(--type-meta); line-height: 1.55; color: var(--ink); }
.template-catalog-copy p { font-size: var(--type-caption); color: var(--secondary); margin: 4px 0 0; }
.template-catalog-meta { display: grid; gap: 6px; text-align: right; font-size: var(--type-caption); color: var(--secondary); }
.template-catalog-meta .wide-date { display: none; }
.catalog-item-tree { display: grid; gap: 4px; margin: 6px 4px 10px 14px; border-left: 1.5px solid color-mix(in srgb, var(--accent) 26%, var(--line)); padding-left: 10px; }
.catalog-item-tree button { font: inherit; font-size: var(--type-caption); line-height: 1.65; border: 0; border-radius: 8px; background: none; text-align: left; padding: 7px 9px; cursor: pointer; color: var(--secondary); transition: background-color 150ms var(--ease-apple), color 150ms var(--ease-apple); }
.catalog-item-tree button:hover { background: var(--surface-subtle); color: var(--ink); }
.catalog-item-tree button.active { background: var(--accent-soft); color: var(--accent); font-weight: 650; }
.template-requirement-sheet { padding: 22px; min-width: 0; }
.template-requirement-sheet > header { display: flex; gap: 12px; align-items: flex-start; padding-bottom: 16px; border-bottom: 1px solid var(--line); }
.template-requirement-sheet > header > .icon { width: 28px; height: 28px; color: var(--accent); flex: none; }
.template-requirement-sheet h2 { font-size: var(--type-section-title); line-height: 1.45; margin: 0; }
.template-requirement-sheet > header p { font-size: var(--type-caption); color: var(--secondary); margin: 6px 0 0; }
.template-requirement-sheet > p { font-size: var(--type-caption); line-height: 1.8; color: var(--secondary); margin: 16px 0 0; max-width: 65ch; }
.template-requirement-sheet :deep(.template-criteria) > div { grid-template-columns: 90px minmax(0, 1fr); padding: 14px 16px; background: color-mix(in srgb, var(--accent-soft) 52%, var(--surface-solid)); border: 1px solid var(--card-border); border-radius: 12px; }
.template-requirement-sheet :deep(.template-criteria) dt,
.template-requirement-sheet :deep(.template-criteria) dd { font-size: var(--type-meta); }
.template-evidence-contract { margin: 24px 0; }
.template-evidence-contract h3 { font-size: var(--type-card-title); margin: 0 0 12px; }
.template-evidence-contract > div { display: flex; align-items: flex-start; gap: 12px; padding: 12px 0; border-bottom: 1px solid var(--line); font-size: var(--type-caption); color: var(--secondary); }
.template-evidence-contract .icon { color: var(--accent); width: 22px; height: 22px; }
.template-evidence-contract strong { display: block; font-size: var(--type-meta); color: var(--ink); font-weight: 600; margin-top: 4px; overflow-wrap: anywhere; }

@media (max-width: 1350px) {
  .template-catalog-workbench, .template-version-workbench { grid-template-columns: 210px minmax(0, 1fr) 250px; gap: 12px; }
  .template-requirement-sheet { padding: 18px; }
}
@media (max-width: 1099px) {
  .template-catalog-workbench, .template-version-workbench { grid-template-columns: 210px minmax(0, 1fr); }
  .template-version-rail { position: static; max-height: none; overflow: visible; grid-column: 1 / -1; grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 720px) {
  .template-catalog-workbench, .template-version-workbench { grid-template-columns: minmax(0, 1fr); }
  .template-version-rail { grid-template-columns: minmax(0, 1fr); }
  .template-outline { position: static; max-height: none; overflow: visible; }
}
</style>
