<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { assetCategoryLabels, assetBusinessLevelLabels, assetStatutoryCategoryLabels, ApiError, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import { catalogKinds, catalogMetadataFields, type CatalogEntry } from './discovery'
import { catalogAttribute, catalogAttributes } from './catalog-results'
import ImportPanel from './ImportPanel.vue'
import Icon from './Icon.vue'
import CatalogHierarchy from './CatalogHierarchy.vue'
import './governance-workspace.css'
const props=defineProps<{workspace:Workspace}>();const emit=defineEmits<{sessionExpired:[]}>()
const base=workspacePath(props.workspace.slug)+'/catalog', home=`#/${encodeURIComponent(props.workspace.slug)}`
const entries=ref<CatalogEntry[]>([]), kind=ref(''), search=ref(''), error=ref(''), notice=ref(''), busy=ref(false), truncated=ref(false)
const selected=ref<CatalogEntry|null>(null), metadata=ref<Record<string,string>>({}), history=ref<{revision:number;origin:string;metadata:unknown;createdAt:string}[]>([])
const showImport=ref(false), detailTab=ref('observed'), editingMetadata=ref(false), conflict=ref(false), loaded=ref(false)
const loadingList=ref(false), listError=ref(''), loadingHistory=ref(false), historyError=ref('')
const applied=ref({kind:'',q:''}), readAt=ref('')
const filtersChanged=computed(()=>applied.value.kind!==kind.value||applied.value.q!==search.value.trim())
const importTrigger=ref<HTMLButtonElement|null>(null), editTrigger=ref<HTMLButtonElement|null>(null)
const editor=ref<HTMLElement|null>(null), editable=computed(()=>['owner','operator'].includes(props.workspace.role)), summary=ref<Record<string,number>>({})
const active=new AbortController();let choice=0
const path=computed(()=>selected.value?[selected.value.database,selected.value.schema,selected.value.table,selected.value.field].filter(Boolean):[])
const conflictKeys=computed(()=>Object.keys(selected.value?.conflicts??{}))
const comparedFields=computed(()=>Object.entries(catalogMetadataFields).filter(([key])=>selected.value&&(key in selected.value.metadata||key in selected.value.confirmedMetadata||key in selected.value.conflicts)))
function failed(e:unknown){if(active.signal.aborted)return;if(e instanceof ApiError&&e.status===401){emit('sessionExpired');return}error.value=describeError(e)}
function conflictObservation(key:string){const raw=selected.value?.conflicts[key];return raw&&typeof raw==='object'&&!Array.isArray(raw)&&'incoming' in raw?value(raw.incoming):value(raw)}
function conflictSource(key:string){const raw=selected.value?.conflicts[key];return raw&&typeof raw==='object'&&!Array.isArray(raw)&&'source' in raw?value(raw.source):''}
function value(v:unknown){if(v===null||v===undefined||v==='')return '未记录';return typeof v==='object'?JSON.stringify(v):String(v)}
async function load(query={kind:kind.value,q:search.value.trim()}){
  if(loadingList.value)return false
  loadingList.value=true;listError.value=''
  try{
    const [result,totals]=await Promise.all([
      request<{items:CatalogEntry[];truncated:boolean}>(base+'?'+new URLSearchParams(query),{signal:active.signal}),
      request<Record<string,number>>(base+'/summary',{signal:active.signal}),
    ])
    if(active.signal.aborted)return false
    if(!Array.isArray(result?.items)||typeof result.truncated!=='boolean'||!totals||!['entries','tables','fields','currentSources','sources','ruleHits'].every(k=>Number.isFinite(totals[k])))throw new Error('目录响应缺少记录或统计，请重试。')
    entries.value=result.items;truncated.value=result.truncated;summary.value=totals;loaded.value=true;applied.value=query;readAt.value=new Date().toISOString()
    if(!editingMetadata.value){
      const entry=entries.value.find(e=>e.id===selected.value?.id)??entries.value[0]
      selectedTrigger.value = undefined
      if(entry)void choose(entry)
      else{choice++;selected.value=null;history.value=[];loadingHistory.value=false;historyError.value=''}
    }
    return true
  }catch(e){
    if(!active.signal.aborted){
      if(e instanceof ApiError&&e.status===401)emit('sessionExpired')
      else listError.value=describeError(e)
    }
    return false
  }finally{loadingList.value=false}
}
const selectedTrigger = ref<HTMLElement>()
const summaryHeading = ref<HTMLElement>()
const historyTabs = ref<HTMLElement>()
async function inspectEntry(entry: CatalogEntry, event?: Event, history = false) {
  if (editingMetadata.value) return
  const trigger = event?.currentTarget || document.activeElement
  selectedTrigger.value = trigger instanceof HTMLButtonElement ? trigger : undefined
  detailTab.value = history ? 'history' : 'observed'
  void choose(entry)
  await nextTick()
  const target = history ? historyTabs.value?.querySelector<HTMLElement>('[aria-pressed="true"]') : summaryHeading.value
  target?.focus({ preventScroll: true })
  if (target) {
    const bounds = target.getBoundingClientRect()
    const outside = bounds.top < 76 || bounds.bottom > window.innerHeight - 220
    target.scrollIntoView({ block: outside ? 'start' : 'nearest', inline: 'nearest' })
  }
}
function entryPath(entry: CatalogEntry) {
  return [entry.database, entry.schema, entry.table, entry.field].filter(Boolean).join(' / ') || entry.parentRef
}
function historyOrigin(origin: string) {
  if (origin === 'manual') return '人工确认'
  if (origin === 'discovery') return '自动采集'
  return origin.startsWith('cmdb:') ? 'CMDB 导入 · ' + origin.slice(5) : origin
}
function backToCatalog() {
  selectedTrigger.value?.focus({preventScroll:true})
  selectedTrigger.value?.scrollIntoView({block:'center',inline:'nearest'})
}
async function choose(entry:CatalogEntry){
  if(editingMetadata.value)return
  selected.value=entry;metadata.value={};conflict.value=false
  for (const key of catalogAttributes) {
    const current = entry.confirmedMetadata[key] ?? entry.metadata[key]
    metadata.value[key] = catalogAttribute(key, current) ? current : ''
  }
  history.value=[];historyError.value='';loadingHistory.value=true
  const current=++choice
  try{
    const result=await request<{items:typeof history.value}>(base+'/'+entry.id+'/history',{signal:active.signal})
    if(current!==choice||active.signal.aborted)return
    if(!Array.isArray(result?.items))throw new Error('目录修订响应缺少记录，请重试。')
    history.value=result.items
  }catch(e){
    if(current!==choice||active.signal.aborted)return
    if(e instanceof ApiError&&e.status===401)emit('sessionExpired')
    else historyError.value=describeError(e)
  }finally{if(current===choice)loadingHistory.value=false}
}
async function cancelMetadata(){
  editingMetadata.value=false;conflict.value=false;error.value=''
  if(selected.value)void choose(selected.value)
  await nextTick();editTrigger.value?.focus({preventScroll:true})
}
async function edit(){if(!selected.value||busy.value)return;showImport.value=false;editingMetadata.value=true;detailTab.value='confirmed';await nextTick();editor.value?.focus({preventScroll:true});editor.value?.scrollIntoView({block:'start',behavior:'smooth'})}
async function save() {
  if (!selected.value || !editable.value || conflict.value || busy.value || loadingList.value) return
  const values = Object.fromEntries(Object.entries(metadata.value).filter(([,v]) => v !== ''))
  if (!Object.keys(values).length || !Object.entries(values).every(([k,v]) => catalogAttribute(k,v))) {
    error.value = '请至少确认一项有效属性。仅接受客户侧生成的 ref- 引用或两位大写地域代码。'
    return
  }
  busy.value = true
  error.value = ''
  try {
    await request(base + '/' + selected.value.id + '/metadata', {
      method: 'PUT', body: JSON.stringify({revision: selected.value.revision, metadata: values}), signal: active.signal,
    })
    notice.value = '业务属性已确认，后续来源冲突将单独显示。'
    editingMetadata.value = false
    await load(applied.value)
    await nextTick()
    if (document.activeElement === document.body) editTrigger.value?.focus({preventScroll:true})
  } catch (e) {
    conflict.value = e instanceof ApiError && e.status === 409
    if (conflict.value) error.value = '目录版本已变化。草稿已保留，请重新读取同一对象后核对。'
    else failed(e)
  } finally { busy.value = false }
}
async function reloadMetadata(){
  const id=selected.value?.id
  if(!id||!(await load(applied.value)))return
  const current=entries.value.find(e=>e.id===id)
  if(!current){error.value='本次未读到原对象，草稿已保留。请核对对象是否仍在目录中。';return}
  editingMetadata.value=false;error.value='';void choose(current);await edit()
}
async function toggleImport(){
  if(busy.value)return
  showImport.value=!showImport.value
  await nextTick()
  if(!showImport.value)importTrigger.value?.focus({preventScroll:true})
}
function count(k:string){return entries.value.filter(e=>e.kind===k).length}
onMounted(()=>void load());onBeforeUnmount(()=>active.abort())
</script>
<template>
<section class="catalog-page governance-catalog" :aria-busy="busy">
  <header class="page-header"><div><p class="eyebrow">AI 数据安全</p><h1>业务资产目录</h1><p>业务、应用、库表和字段共用明确身份，来源观察与人工确认分别留存。</p></div><div class="page-actions"><button v-if="editable && !editingMetadata" class="button button-secondary" ref="importTrigger" type="button" :aria-expanded="showImport" aria-controls="catalog-import-panel" :disabled="busy" @click="toggleImport">导入 CMDB</button><button v-if="editable&&selected&&!editingMetadata&&!showImport" ref="editTrigger" class="button button-primary" type="button" @click="edit">确认属性</button></div></header>
  <p v-if="error" role="alert" class="message message-error">{{error}}</p><p v-if="notice" role="status" class="message message-success">{{notice}}</p>
  <div v-if="listError" class="message message-error" role="alert">{{listError}} {{loaded?'保留上次成功读取的目录。':'目录尚未读取成功。'}} <button class="button button-secondary" type="button" :disabled="loadingList||busy" @click="load(editingMetadata?applied:undefined)">重试读取</button></div>
  <div class="catalog-stats scope-strip" aria-label="工作区目录统计"><span class="glass-spotlight">目录资产 <strong>{{loaded?(summary.entries ?? 0).toLocaleString('zh-CN'):'—'}}</strong></span><span class="glass-spotlight">表 / 集合 <strong>{{loaded?(summary.tables ?? 0).toLocaleString('zh-CN'):'—'}}</strong></span><span class="glass-spotlight">字段 / 路径 <strong>{{loaded?(summary.fields ?? 0).toLocaleString('zh-CN'):'—'}}</strong></span><span class="glass-spotlight">当前来源 <strong>{{loaded?(summary.currentSources ?? 0).toLocaleString('zh-CN'):'—'}} / {{loaded?(summary.sources ?? 0).toLocaleString('zh-CN'):'—'}}</strong></span><span class="glass-spotlight">规则证据 <strong>{{loaded?(summary.ruleHits ?? 0).toLocaleString('zh-CN'):'—'}}</strong></span></div>
  <nav v-if="selected" class="catalog-path" aria-label="当前目录层次"><span class="badge status-in_review">{{catalogKinds[selected.kind]||selected.kind}}</span><template v-for="(segment,index) in path" :key="index"><Icon name="chevron"/><span>{{segment}}</span></template><span v-if="!path.length">{{selected.name}}</span></nav>
  <ImportPanel v-if="showImport && editable" cmdb id="catalog-import-panel" :workspace="workspace"
    @working="busy = $event" @imported="load(applied)" @close="toggleImport" @session-expired="emit('sessionExpired')" />
  <div v-if="!editingMetadata" class="catalog-explorer">
    <div class="panel catalog-tree"><div class="panel-heading"><h2>业务目录</h2></div><nav aria-label="目录对象类型"><button type="button" :class="{active:loaded&&!applied.kind}" :aria-pressed="loaded&&!applied.kind" :disabled="loadingList||busy" @click="kind='';load()"><Icon name="assets"/>全部对象</button><button v-for="(label,k) in catalogKinds" :key="k" type="button" :class="{active:loaded&&applied.kind===k}" :aria-pressed="loaded&&applied.kind===k" :disabled="loadingList||busy" @click="kind=String(k);load()"><Icon :name="k==='business'||k==='application'?'workspace':'assets'"/>{{label}}<span v-if="loaded&&!applied.kind">{{count(String(k))}}</span></button></nav><p class="field-hint">按已登记层次浏览。名称相同不表示同一对象，也不自动建立血缘。</p></div>
    <div class="governance-catalog-main"><CatalogHierarchy :entries="entries" :selected="selected" @select="inspectEntry"/><section class="panel governance-catalog-differences"><div class="panel-heading"><div><h2><Icon name="reports"/>观察与确认差异</h2><p>以所选对象逐项对照来源和人工采用；缺少任一侧仍待核实。</p></div></div><div v-if="selected&&comparedFields.length" class="table-scroll" role="region" tabindex="0" aria-label="来源与确认差异"><table class="data-table catalog-diff-table"><thead><tr><th scope="col">需核对属性</th><th scope="col">来源记录</th><th scope="col">人工采用</th><th scope="col">当前状态</th></tr></thead><tbody><tr v-for="[key,label] in comparedFields" :key="key"><th scope="row">{{label}}</th><td>{{selected.conflicts[key]?conflictObservation(key):value(selected.metadata[key])}}<span v-if="conflictSource(key)" class="table-secondary">{{conflictSource(key)}}</span></td><td>{{value(selected.confirmedMetadata[key])}}</td><td><span class="badge" :class="selected.conflicts[key]?'status-needs_work':'status-draft'">{{selected.conflicts[key]?'来源变化 · 保留旧确认':key in selected.confirmedMetadata?'已有采用记录':'待人工确认'}}</span></td></tr></tbody></table></div><p v-else class="empty-state">{{!loaded?'目录读取成功后才能核对业务属性。':'未取得可对照的业务属性，需补充来源或人工登记。'}}</p><div v-if="editable&&selected" class="panel-footer"><button class="button button-secondary" type="button" @click="edit">核对属性与采用版本</button></div></section></div>
    <section class="panel catalog-register"><div class="panel-heading"><div><h2>数据目录</h2><p v-if="loaded">已读取 {{entries.length.toLocaleString('zh-CN')}} 项{{truncated?' · 达到展示上限':''}} · {{formatDate(readAt)}}</p><p v-else>尚未取得目录数据。</p></div><button class="button button-secondary" type="button" :disabled="loadingList||busy" @click="load(loaded?applied:undefined)">刷新结果</button></div><form class="filter-bar catalog-filters" @submit.prevent="load()"><label class="field" for="catalog-kind">对象类型<select id="catalog-kind" v-model="kind"><option value="">全部</option><option v-for="(label,k) in catalogKinds" :key="k" :value="k">{{label}}</option></select></label><label class="field" for="catalog-search">搜索目录<input id="catalog-search" type="search" v-model="search" autocomplete="off" maxlength="160" placeholder="搜索名称、来源或库表字段"></label><button class="button button-secondary" :disabled="loadingList||busy">{{loadingList?'正在查询…':'查询'}}</button></form>
      <p v-if="loaded" class="catalog-scope field-hint">已应用：{{catalogKinds[applied.kind]||'全部类型'}} · {{applied.q?`搜索“${applied.q}”`:'无搜索词'}}<template v-if="filtersChanged">。输入已变更，查询后生效。</template></p><p v-if="loadingList&&!loaded" role="status" class="empty-state">正在读取目录…</p><div v-if="loaded" class="table-scroll" role="region" tabindex="0" aria-label="目录资产"><table class="data-table"><thead><tr><th scope="col">名称 / 身份</th><th scope="col">类型</th><th scope="col">责任团队</th><th scope="col">来源 / 状态</th><th scope="col" class="table-actions">操作</th></tr></thead><tbody><tr v-for="entry in entries" :key="entry.id" :class="{selected:selected?.id===entry.id}"><th scope="row"><button class="catalog-select" type="button" :aria-pressed="selected?.id===entry.id" @click="inspectEntry(entry, $event)">{{entry.name}}</button><span class="table-secondary">资产 #{{entry.assetId}}</span>
          <details v-if="entryPath(entry)" class="catalog-row-path">
            <summary :aria-label="'目录路径 · 资产 #' + entry.assetId">目录路径</summary>
            <span class="mono">{{ entryPath(entry) }}</span>
          </details></th><td>{{catalogKinds[entry.kind]}}</td><td>{{entry.confirmedMetadata.ownerTeam||entry.metadata.ownerTeam||'待确认'}}<span class="table-secondary">{{entry.confirmedMetadata.business||entry.metadata.business||'业务待补充'}}</span></td><td>{{entry.source}}<span class="table-secondary"><span class="badge" :class="entry.current?'status-verified':'status-draft'">{{entry.current?'当前批次':'过期 / 未观察'}}</span><span v-if="Object.keys(entry.conflicts).length" class="badge status-needs_work">属性冲突</span></span></td><td class="table-actions"><button class="button button-secondary" type="button" @click="inspectEntry(entry, $event, true)">变更历史</button></td></tr></tbody></table><p v-if="loaded&&!entries.length" class="empty-state">当前条件下暂无目录资产。可调整筛选，或完成采集与 CMDB 导入。</p></div>
    </section>
    <div class="context-rail section-stack governance-catalog-aside"><section class="panel catalog-summary"><div class="panel-heading"><h2 ref="summaryHeading" tabindex="-1"><Icon name="filter"/>采用条件与来源</h2>
          <button v-if="selectedTrigger?.isConnected" type="button" class="table-link" @click="backToCatalog">返回所选项</button>
        </div><template v-if="selected"><div class="catalog-summary-body"><h3>{{selected.name}}</h3><p class="field-hint"><template v-if="selected.revision != null">目录修订 v{{selected.revision}} · </template>资产 #{{selected.assetId}}</p><dl class="catalog-definitions"><div><dt>来源</dt><dd>{{selected.source}}</dd></div><div><dt>观察时间</dt><dd>{{formatDate(selected.observedAt)}}</dd></div><div><dt>数据属性</dt><dd>{{assetCategoryLabels[selected.category]||'待分类'}}</dd></div><div><dt>业务级别</dt><dd>{{assetBusinessLevelLabels[selected.businessLevel]||'待分级'}}</dd></div><div><dt>法定类别</dt><dd>{{assetStatutoryCategoryLabels[selected.statutoryCategory]||'待认定'}}</dd></div></dl><button v-if="editable" class="button button-primary" type="button" @click="edit">确认属性与冲突</button><a class="table-link" :href="home+'/classification/'+selected.assetId">查看分类依据</a></div><div ref="historyTabs" class="catalog-tabs" role="group" aria-label="目录详情"><button v-for="tab in [{id:'observed',name:'来源观察'},{id:'confirmed',name:'人工确认'},{id:'history',name:'变更历史'}]" :key="tab.id" type="button" :class="{active:detailTab===tab.id}" :aria-pressed="detailTab===tab.id" @click="detailTab=tab.id">{{tab.name}}</button></div><div class="catalog-tab-content"><template v-if="detailTab==='observed'"><p class="field-hint">来源内容与人工采用值分别保存。</p><details><summary>自动元数据与规则命中</summary><pre data-copy-enhanced="true">{{JSON.stringify(selected.metadata,null,2)}}</pre></details></template><dl v-else-if="detailTab==='confirmed'" class="catalog-definitions"><div v-for="(label,key) in catalogMetadataFields" :key="key"><dt>{{label}}</dt><dd>{{value(selected.confirmedMetadata[key])}}</dd></div></dl><template v-else><details v-for="h in history" :key="h.revision"><summary>v{{h.revision}} · {{historyOrigin(h.origin)}}<time>{{formatDate(h.createdAt)}}</time></summary><pre data-copy-enhanced="true">{{JSON.stringify(h.metadata,null,2)}}</pre></details><p v-if="loadingHistory" class="field-hint" role="status">正在读取所选对象的修订…</p><p v-else-if="historyError" class="field-hint" role="alert">{{historyError}} <button type="button" class="button button-secondary" @click="choose(selected)">重试修订记录</button></p><p v-else-if="!history.length" class="field-hint">暂无修订记录。</p></template></div></template><p v-else class="empty-state">选择一个目录对象，查看来源、人工属性和修订历史。</p></section><section class="panel"><div class="panel-heading"><h2>范围说明</h2></div><p class="catalog-summary-body field-hint">元数据、内容识别、数据库授权与流转关系分别取证。OpenMetadata 标签或所有者不能作为数据库 ACL 证明。</p></section></div>
  </div>
  <div v-else-if="selected" class="form-workbench catalog-editor"><div class="panel"><div class="panel-heading"><h2>确认步骤</h2></div><ol class="workflow-spine catalog-editor-steps"><li>来源观察</li><li>人工确认</li><li>冲突与历史</li></ol></div><div class="section-stack form-main"><section class="panel"><div class="panel-heading"><div><h2 ref="editor" tabindex="-1">业务属性确认与来源冲突</h2><p>{{selected.name}} · 资产 #{{selected.assetId}} · v{{selected.revision}}</p></div></div><form class="metadata-form" @submit.prevent="save">
        <p class="field-hint metadata-wide">仅确认客户侧生成的属性引用。地域可使用两位大写代码，留空的属性保持原值。</p>
        <div v-for="key in catalogAttributes" :key="key" class="field">
          <label :for="'metadata-'+key">{{ catalogMetadataFields[key] }}</label>
          <input :id="'metadata-'+key" v-model.trim="metadata[key]" :readonly="!editable||busy||loadingList||conflict"
            autocomplete="off" spellcheck="false" maxlength="36" :placeholder="key === 'region' ? '例如 CN' : 'ref- 开头的属性引用'"
            :pattern="key === 'region' ? '[A-Z]{2}|ref-[0-9a-f]{32}' : 'ref-[0-9a-f]{32}'">
        </div>
        <div class="form-actions metadata-wide"><button class="button button-secondary" type="button" :disabled="busy||loadingList" @click="cancelMetadata">取消</button><button v-if="conflict" class="button button-secondary" type="button" :disabled="busy||loadingList" @click="reloadMetadata">重新读取并替换草稿</button><button v-if="editable" class="button button-primary" :disabled="busy||loadingList||conflict">{{busy?'保存中…':'确认业务属性'}}</button></div></form></section><section class="panel"><div class="panel-heading"><h2>来源冲突与人工采用</h2><span class="badge" :class="conflictKeys.length?'status-needs_work':'status-draft'">{{ conflictKeys.length.toLocaleString('zh-CN') }} 项冲突</span></div><div v-if="conflictKeys.length" class="table-scroll" role="region" tabindex="0" aria-label="来源冲突与人工采用"><table class="data-table"><thead><tr><th scope="col">属性</th><th scope="col">来源观察</th><th scope="col">人工采用</th></tr></thead><tbody><tr v-for="key in conflictKeys" :key="key"><th scope="row">{{catalogMetadataFields[key]||key}}</th><td>{{conflictObservation(key)}}<span v-if="conflictSource(key)" class="table-secondary">来源：{{conflictSource(key)}}</span></td><td>{{value(selected.confirmedMetadata[key])}}</td></tr></tbody></table></div><p v-else class="empty-state">当前没有来源属性冲突。</p></section></div><div class="form-aside context-rail section-stack"><section class="panel"><div class="panel-heading"><h2>采用范围</h2></div><dl class="catalog-definitions catalog-summary-body"><div><dt>当前修订</dt><dd>v{{selected.revision}}</dd></div><div><dt>来源</dt><dd>{{selected.source}}</dd></div><div><dt>对象</dt><dd>{{catalogKinds[selected.kind]}}</dd></div></dl></section><section class="panel"><div class="panel-heading"><h2>确认提示</h2></div><p class="catalog-summary-body field-hint">确认值优先保留。后续采集出现不同属性时单独记入冲突，保存版本变化须重新核对；草稿不会自动覆盖。</p></section></div></div>
</section>
</template>
<style scoped>
.catalog-summary h2, .catalog-tabs button { scroll-margin-block: calc(var(--sticky-offset, 76px) + 12px) 16px; }
.catalog-summary .panel-heading { flex-wrap: wrap; gap: 8px; }
.catalog-row-path { max-width: 100%; margin-top: 4px; }
.catalog-row-path summary {
  min-height: 26px; display: inline-flex; align-items: center;
  color: var(--accent); font-size: var(--type-meta); font-weight: 550; cursor: pointer;
}
.catalog-row-path .mono { display: block; margin-top: 5px; font-size: var(--type-meta); overflow-wrap: anywhere; }
.catalog-page { display: grid; gap: 16px; }
.catalog-page > .page-header { margin-bottom: 4px; }
.catalog-stats { display: grid; grid-template-columns: repeat(5, minmax(0, 1fr)); gap: 10px; padding: 0; border: 0; background: transparent; }
.catalog-stats span {
  position: relative;
  overflow: hidden;
  display: grid;
  gap: 5px;
  padding: 13px 16px;
  border: 1px solid var(--card-border);
  border-radius: 13px;
  background:
    linear-gradient(90deg, var(--accent), color-mix(in srgb, var(--accent) 24%, transparent)) top 0 left 14px / calc(100% - 28px) 2px no-repeat,
    var(--surface-solid);
  box-shadow: var(--card-specular), var(--card-shadow);
  font-size: var(--type-caption);
  font-weight: 560;
  color: var(--secondary);
  transition: transform 180ms var(--ease-apple), border-color 180ms var(--ease-apple);
}
.catalog-stats span:hover { transform: translateY(-1.5px); border-color: var(--spot-border); }
.catalog-stats span:nth-child(2) { background: linear-gradient(90deg, var(--teal), color-mix(in srgb, var(--teal) 24%, transparent)) top 0 left 14px / calc(100% - 28px) 2px no-repeat, var(--surface-solid); }
.catalog-stats span:nth-child(3) { background: linear-gradient(90deg, var(--violet), color-mix(in srgb, var(--violet) 24%, transparent)) top 0 left 14px / calc(100% - 28px) 2px no-repeat, var(--surface-solid); }
.catalog-stats span:nth-child(4) { background: linear-gradient(90deg, var(--success), color-mix(in srgb, var(--success) 24%, transparent)) top 0 left 14px / calc(100% - 28px) 2px no-repeat, var(--surface-solid); }
.catalog-stats span:nth-child(5) { background: linear-gradient(90deg, var(--warning), color-mix(in srgb, var(--warning) 24%, transparent)) top 0 left 14px / calc(100% - 28px) 2px no-repeat, var(--surface-solid); }
.catalog-stats strong { margin-left: 0; font-size: var(--type-metric); font-weight: 700; letter-spacing: -0.025em; color: var(--ink); font-variant-numeric: tabular-nums; }
.catalog-stats span:nth-child(2) strong { color: var(--teal); }
.catalog-stats span:nth-child(3) strong { color: var(--violet); }
.catalog-path { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; padding: 12px 16px; border: 1px solid var(--card-border); border-radius: 13px; background: radial-gradient(ellipse 45% 130% at 0% 50%, var(--accent-soft), transparent 72%), var(--surface-solid); box-shadow: var(--card-specular); font-size: var(--type-caption); overflow-wrap: anywhere; }
.catalog-path .icon { width: 14px; height: 14px; color: var(--secondary); }
.catalog-explorer > * { min-width: 0; }
.catalog-explorer { display: grid; grid-template-columns: 190px minmax(0, 1fr) 290px; gap: 16px; align-items: start; }
.catalog-tree nav { padding: 12px 10px; display: grid; gap: 4px; }
.catalog-tree nav button { display: flex; align-items: center; gap: 9px; text-align: left; padding: 10px; border: 0; border-radius: 10px; background: transparent; color: var(--ink); font-size: var(--type-meta); cursor: pointer; transition: background-color 160ms var(--ease-apple), color 160ms var(--ease-apple); }
.catalog-tree nav button:hover { background: var(--surface-subtle); }
.catalog-tree nav button .icon { width: 15px; height: 15px; flex: none; }
.catalog-tree nav button span { margin-left: auto; color: var(--secondary); font-variant-numeric: tabular-nums; }
.catalog-tree nav button.active { background: var(--accent-soft); color: var(--accent); font-weight: 600; box-shadow: inset 3px 0 var(--accent); }
.catalog-tree > .field-hint { padding: 0 14px 16px; font-size: var(--type-caption); }
.catalog-register table { font-size: 13px; table-layout: fixed; }
.catalog-page .catalog-register .data-table { min-width: 700px; }
.catalog-page .data-table tbody th { background: transparent; color: var(--ink); font-size: 13.5px; font-weight: 600; }
.catalog-register th:first-child { width: 30%; }
.catalog-register th:nth-child(2) { width: 13%; }
.catalog-register th:nth-child(3) { width: 17%; }
.catalog-register th:nth-child(4) { width: 22%; }
.catalog-register th:last-child { width: 18%; min-width: 124px; white-space: nowrap; }
.catalog-register :is(th, td) { overflow-wrap: anywhere; vertical-align: top; }
.catalog-register .table-secondary { font-size: var(--type-caption); }
.catalog-register tr.selected { background: var(--accent-soft); }
.catalog-register tr.selected th { box-shadow: inset 3px 0 var(--accent); }
.catalog-select { font: inherit; border: 0; background: none; color: var(--ink); font-weight: 700; text-align: left; cursor: pointer; padding: 0; overflow-wrap: anywhere; transition: color 150ms var(--ease-apple); }
.catalog-select:hover { color: var(--accent); }
.catalog-summary-body { padding: 18px; display: grid; gap: 12px; overflow-wrap: anywhere; }
.catalog-summary-body h3 { font-size: var(--type-card-title); }
.catalog-definitions { margin: 0; display: grid; font-size: var(--type-caption); }
.catalog-definitions > div { display: grid; grid-template-columns: 78px minmax(0, 1fr); gap: 10px; padding: 10px 0; border-bottom: 1px solid var(--line); }
.catalog-definitions dt { color: var(--secondary); }
.catalog-definitions dd { margin: 0; overflow-wrap: anywhere; }
.catalog-tabs { margin: 12px 14px 0; }
.catalog-tab-content { padding: 14px; font-size: var(--type-caption); }
.catalog-tab-content time { display: block; color: var(--secondary); font-size: var(--type-caption); }
.catalog-page pre { font-size: var(--type-caption); white-space: pre-wrap; overflow-wrap: anywhere; max-height: 380px; overflow: auto; }
.catalog-page details { margin: 10px 0; }
.catalog-page summary { cursor: pointer; overflow-wrap: anywhere; }
.catalog-import-body { padding: 18px; display: grid; gap: 14px; }
.catalog-import-body textarea { font-family: var(--mono); }
.catalog-diff-table { min-width: 600px; table-layout: fixed; }
.catalog-diff-table th:first-child { width: 22%; }
.catalog-diff-table th:nth-child(2) { width: 30%; }
.catalog-diff-table th:nth-child(3) { width: 28%; }
.catalog-diff-table th:last-child { width: 20%; }
.catalog-diff-table :is(th, td) { vertical-align: top; overflow-wrap: anywhere; }
.catalog-import-body .form-actions { margin-top: 0; justify-content: flex-end; }
.catalog-editor { grid-template-columns: 190px minmax(0, 1fr) 290px; }
.catalog-editor-steps { padding: 22px 22px 22px 35px; font-size: var(--type-caption); display: grid; gap: 22px; line-height: 1.8; }
.catalog-editor .catalog-editor-steps > li + li::before { left: -15px; top: -17px; width: 1px; height: 20px; }
.metadata-form { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 18px; padding: 20px; }
.metadata-form .field { margin: 0; min-width: 0; }
.metadata-wide { grid-column: 1 / -1; }
.catalog-import textarea, .metadata-form :is(input, textarea) { width: 100%; min-width: 0; }
.catalog-editor .form-actions {
  justify-content: flex-end;
  margin: 0 -20px -20px;
  padding: 14px 20px;
  border-top: 1px solid color-mix(in srgb, var(--line) 80%, transparent);
  position: sticky;
  bottom: 0;
  z-index: 10;
  background: color-mix(in srgb, var(--surface-solid) 92%, transparent);
  backdrop-filter: blur(12px);
  -webkit-backdrop-filter: blur(12px);
  border-radius: 0 0 calc(var(--radius) - 1px) calc(var(--radius) - 1px);
}
.catalog-page .catalog-editor .data-table { min-width: 0; table-layout: fixed; }
.catalog-editor .data-table :is(th, td) { overflow-wrap: anywhere; }
.catalog-editor .data-table th:first-child { width: 24%; }
.catalog-editor .data-table td { width: 38%; }
.catalog-scope { margin: 0; padding: 10px var(--card-inline); border-bottom: 1px solid var(--line); background: color-mix(in srgb, var(--surface-subtle) 36%, transparent); overflow-wrap: anywhere; }
.governance-catalog-differences td, .catalog-editor td, .catalog-register th { overflow-wrap: anywhere; }

@media (max-width: 1400px) {
  .catalog-explorer, .catalog-editor { grid-template-columns: 165px minmax(0, 1fr) 260px; }
  .catalog-register .button { padding: 6px 10px; font-size: var(--type-caption); white-space: nowrap; }
}
@media (max-width: 1200px) {
  .catalog-explorer, .catalog-editor { grid-template-columns: 165px minmax(0, 1fr); }
  .catalog-explorer > .context-rail, .catalog-editor > .context-rail { grid-column: 2; }
}
@media (max-width: 900px) {
  .catalog-stats { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .catalog-explorer, .catalog-editor { grid-template-columns: minmax(0, 1fr); }
  .catalog-explorer > .context-rail, .catalog-editor > .context-rail { grid-column: auto; }
  .catalog-tree nav { display: flex; flex-wrap: wrap; gap: 6px; }
  .metadata-form { grid-template-columns: minmax(0, 1fr); }
  .catalog-editor .form-actions { position: static; }
}
</style>
