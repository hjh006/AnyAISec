<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { ApiError, assetCategoryLabels, describeError, formatDate, request, workspacePath, type Workspace } from './api'
import type { ClassificationRecord, ClassificationStandard, ClassificationStandards } from './classification-standards'
import CapabilityAssetPicker from './CapabilityAssetPicker.vue'
interface Doc {id:number;name:string;sourceUrl:string;content:string;enabled:boolean;allowAi:boolean;revision:number;digest:string;updatedAt:string}
interface Reference {id:number;name:string;sourceUrl:string;revision:number;digest:string;excerpt:string;score:number}
interface Profile {baseUrl:string;id:number;name:string;model:string;enabled:boolean;allowMetadata:boolean;revision:number}
const props=defineProps<{workspace:Workspace}>();const emit=defineEmits<{sessionExpired:[]}>();const base=workspacePath(props.workspace.slug)+'/classification',owner=computed(()=>props.workspace.role==='owner'),editor=computed(()=>['owner','operator'].includes(props.workspace.role))
const docs=ref<Doc[]>([]),editing=ref<Doc|null>(null),showForm=ref(false),form=reactive({standardId:'',enabled:true,allowAi:false}),busy=ref(false),error=ref(''),notice=ref(''),asset=ref<ClassificationRecord>(),references=ref<Reference[]>([]),checked=ref<number[]>([]),profileId=ref(''),profiles=ref<Profile[]>([]),hybrid=ref(false),sending=ref(false),authorized=ref(false),suggestion=ref<{category:string;rationale:string;model:string;createdAt:string;assetRevision:number}|null>(null),metadata=ref<unknown>();const active=new AbortController();let searchSequence=0
const selectedProfile=computed(()=>profiles.value.find(p=>String(p.id)===profileId.value)),selectedRefs=computed(()=>references.value.filter(r=>checked.value.includes(r.id)))
function failed(e:unknown){if(active.signal.aborted)return;if(e instanceof ApiError&&e.status===401)emit('sessionExpired');else error.value=e instanceof Error&&!(e instanceof ApiError)&&!(e instanceof TypeError)?e.message:describeError(e)}
const standards = ref<ClassificationStandard[]>([])
const inputDigest = ref('')
const engineRevision = ref(0)
async function load() {
  try {
    const opts = {signal:active.signal}
    const [data, directory] = await Promise.all([
      request<{items:Doc[]}>(base+'/knowledge', opts),
      request<ClassificationStandards>(base+'/standards',opts),
    ])
    docs.value = data.items || []
    standards.value = directory.items || []
    if (editor.value) {
      const engine = await request<{settings:{mode:string;revision:number}; profiles:Profile[]}>(base+'/engine',opts)
      profiles.value = (engine.profiles || []).filter(p=>p.enabled && p.allowMetadata)
      hybrid.value = engine.settings.mode === 'hybrid'
      engineRevision.value = engine.settings.revision
    }
  } catch(e) { failed(e) }
}
function edit(doc?: Doc) {
  editing.value = doc || null
  form.standardId = standards.value.some(s => s.id === doc?.name) ? doc!.name : ''
  form.enabled = doc?.enabled ?? true
  form.allowAi = doc?.allowAi ?? false
  showForm.value = true
  error.value = ''
}
async function save() {
  if (!owner.value || busy.value || !standards.value.some(s => s.id === form.standardId)) return
  busy.value = true
  error.value = ''
  try {
    const doc = editing.value
    await request(base + '/knowledge/references' + (doc ? '/' + doc.id : ''), {
      method: doc ? 'PUT' : 'POST', signal: active.signal,
      body: JSON.stringify({ standardId:form.standardId, enabled:form.enabled, allowAi:form.enabled && form.allowAi, revision:doc?.revision || 0 }),
    })
    showForm.value = false
    notice.value = '标准引用已更新。'
    references.value = []
    checked.value = []
    metadata.value = undefined
    suggestion.value = null
    await load()
  } catch(e) { failed(e) } finally { busy.value = false }
}
async function retrieve() {
  if (!asset.value || !editor.value || sending.value) return
  const seq = ++searchSequence
  const current = {assetId:Number(asset.value.asset.id), revision:asset.value.revision}
  busy.value = true
  error.value = ''
  references.value = []
  checked.value = []
  authorized.value = false
  suggestion.value = null
  metadata.value = undefined
  inputDigest.value = ''
  try {
    const [r,m] = await Promise.all([
      request<{references:Reference[]}>(base+'/knowledge/search', {method:'POST',body:JSON.stringify(current),signal:active.signal}),
      request<{metadata:unknown; inputDigest:string}>(base+'/ai/input?assetId='+current.assetId+'&revision='+current.revision, {signal:active.signal}),
    ])
    if (seq !== searchSequence) return
    references.value = r.references
    metadata.value = m.metadata
    inputDigest.value = m.inputDigest
    notice.value = '本地检索已完成，尚未调用模型。可选择允许发送的摘录。'
  } catch(e) { if (seq === searchSequence) failed(e) }
  finally { if (seq === searchSequence) busy.value = false }
}
async function suggest() {
  const profile = selectedProfile.value
  if (!asset.value || !hybrid.value || !profile || !inputDigest.value || !selectedRefs.value.length || !authorized.value || sending.value) return
  const seq = searchSequence
  sending.value = true
  error.value = ''
  suggestion.value = null
  authorized.value = false
  try {
    const result = await request<typeof suggestion.value>(base+'/knowledge/suggest', {method:'POST',signal:active.signal,body:JSON.stringify({
      assetId:Number(asset.value.asset.id),revision:asset.value.revision,
      profileId:profile.id, profileRevision:profile.revision, engineRevision:engineRevision.value, inputDigest:inputDigest.value,
      allowKnowledge:true, references:selectedRefs.value.map(r=>({id:r.id,revision:r.revision,digest:r.digest})),
    })})
    if (seq === searchSequence) suggestion.value = result
  } catch(e) { if (seq === searchSequence) failed(e) }
  finally { sending.value = false }
}
watch(asset,()=>{searchSequence++;references.value=[];checked.value=[];metadata.value=undefined;suggestion.value=null;authorized.value=false;busy.value=false})
watch([profileId,checked],()=>{authorized.value=false;suggestion.value=null},{deep:true})
onMounted(load);onBeforeUnmount(()=>{active.abort();metadata.value=undefined})
</script>
<template><section class="knowledge-panel"><div class="panel-heading"><div><h2>分类知识与参考建议</h2><p>引用标准库中的公开资料。先在本地检索，再由经办人核对建议。</p></div><button v-if="owner" class="button button-primary" @click="edit()">添加标准引用</button></div><p v-if="error" class="message message-error" role="alert">{{error}}</p><p v-if="notice" class="message message-success" role="status">{{notice}}</p>
<form v-if="showForm" class="panel knowledge-form" @submit.prevent="save">
  <h3>{{ editing ? '调整标准引用' : '添加标准引用' }}</h3>
  <label>已登记的公开标准<select v-model="form.standardId" required @change="form.allowAi = false">
    <option value="">选择标准</option>
    <option v-for="standard in standards" :key="standard.id" :value="standard.id">{{ standard.code }} · {{ standard.title }}</option>
  </select></label>
  <label class="check"><input v-model="form.enabled" type="checkbox" @change="form.allowAi=false">允许检索标准摘要</label>
  <label class="check"><input v-model="form.allowAi" :disabled="!form.enabled" type="checkbox">允许在另行确认后向已授权模型发送所选公开摘录</label>
  <div class="ac-actions">
    <button type="submit" class="button button-primary" :disabled="busy || !form.standardId">保存引用</button>
    <button type="button" class="button button-secondary" :disabled="busy" @click="showForm=false">取消</button>
  </div>
</form>
<section class="panel"><div class="panel-heading"><h3>标准引用 · {{docs.length.toLocaleString('zh-CN')}} 份</h3></div><p v-if="!docs.length" class="message">尚未选择参考标准。负责人可从标准库添加引用。</p><div v-else class="table-wrap table-scroll" role="region" tabindex="0" aria-label="分类知识文档台账"><table class="data-table knowledge-docs-table"><thead><tr><th scope="col">文档 / 修订</th><th scope="col">本地检索</th><th scope="col">AI 摘录权限</th><th scope="col" class="table-date">更新</th><th scope="col" class="table-actions">操作</th></tr></thead><tbody><tr v-for="doc in docs" :key="doc.id"><th scope="row">{{doc.name}}<small>修订{{doc.revision}} · <span class="mono">{{doc.digest.slice(0,12)}}…</span></small></th><td><span class="badge" :class="doc.enabled ? 'status-verified' : 'status-draft'">{{doc.enabled?'已启用':'已暂停'}}</span></td><td><span class="badge" :class="doc.allowAi ? 'status-in_review' : 'status-draft'">{{doc.allowAi?'仍需逐次确认':'仅本地'}}</span></td><td class="table-date">{{formatDate(doc.updatedAt)}}</td><td class="table-actions"><button v-if="owner" class="button button-secondary" @click="edit(doc)">修订</button><details class="knowledge-inline-preview"><summary>查看正文</summary><pre data-copy-enhanced="true">{{doc.content}}</pre></details></td></tr></tbody></table></div></section>
<section class="panel knowledge-form"><h3>为实际资产检索参考</h3><CapabilityAssetPicker :workspace="workspace" @change="asset=$event" @session-expired="emit('sessionExpired')"/><p v-if="asset">当前资产 #{{asset.asset.id}} · {{asset.asset.name}} · 分类修订{{asset.revision}}</p><button class="button button-secondary" :disabled="!asset||!editor||busy||sending" @click="retrieve">{{busy?'本地检索中…':'本地检索知识'}}</button><p v-if="!editor">当前角色可查看配置，知识检索与参考建议需操作员或负责人权限。</p>
<template v-if="metadata!==undefined"><details class="knowledge-disclosure"><summary>预览将发送的匿名特征</summary><pre data-copy-enhanced="true">{{JSON.stringify(metadata,null,2)}}</pre></details><p v-if="!references.length">没有匹配到已启用的知识摘录。该结果不代表不存在适用规定。</p><article v-for="reference in references" :key="reference.id" class="knowledge-ref"><label class="check"><input v-model="checked" type="checkbox" :value="reference.id" :disabled="sending||!docs.find(d=>d.id===reference.id)?.allowAi">{{reference.name}} · 修订{{reference.revision}}</label><p>{{reference.excerpt}}</p><small>摘录摘要 <span class="mono">{{reference.digest}}</span> · {{docs.find(d=>d.id===reference.id)?.allowAi?'可选择发送':'该文档未授权AI发送'}}</small></article><label>选择AI配置<select v-model="profileId" :disabled="sending"><option value="">请选择已授权的模型配置</option><option v-for="p in profiles" :key="p.id" :value="String(p.id)">{{p.name}} · {{p.model}}</option></select></label><p v-if="!hybrid">当前为本地模式。请先在“AI 增强”中启用模型辅助。</p><label class="check"><input v-model="authorized" type="checkbox" :disabled="!selectedRefs.length||!hybrid||!selectedProfile||!inputDigest||sending">允许向 {{ selectedProfile?.baseUrl || "选定的模型" }} 发送预览中的匿名特征及所选{{ selectedRefs.length.toLocaleString('zh-CN') }} 份知识摘录及其标题、来源和版本信息。资产原名、字段原名、原始记录与注释留在本地。</label><button class="button button-primary" :disabled="!editor||!hybrid||!selectedProfile||!selectedRefs.length||!authorized||sending" @click="suggest">{{sending?'生成中…':'生成知识增强参考建议（可能产生模型费用）'}}</button></template>
<article v-if="suggestion" class="knowledge-ref knowledge-suggestion"><h3>AI参考建议 · {{assetCategoryLabels[suggestion.category]||suggestion.category}}</h3><p>{{suggestion.rationale}}</p><small>{{suggestion.model}} · {{formatDate(suggestion.createdAt)}} · 资产修订{{suggestion.assetRevision}}</small><p>只作为人工核对参考，不自动采用，不认定重要数据或核心数据。</p></article></section></section></template>
<style scoped>
.knowledge-panel { display: grid; gap: 18px; min-width: 0; }
.knowledge-panel > .panel-heading { padding: 0; }
.knowledge-panel h2 { font-size: 18px; letter-spacing: -0.02em; }
.knowledge-panel h3 { font-size: 15px; letter-spacing: -0.015em; }
.knowledge-panel p:not(.message):not(.empty-state) { font-size: var(--type-caption); line-height: 1.8; color: var(--secondary); max-width: 68ch; }
.knowledge-form { display: grid; gap: 15px; padding: 20px 22px; }
.knowledge-form label { display: grid; gap: 7px; font-size: var(--type-meta); font-weight: 600; }
.knowledge-form .check { display: flex; align-items: flex-start; gap: 8px; font-weight: 500; cursor: pointer; }
.knowledge-form input:not([type=checkbox]), .knowledge-form textarea, .knowledge-form select { min-width: 0; max-width: 100%; }
.knowledge-form > .button { justify-self: start; }
.knowledge-panel table { width: 100%; min-width: 740px; table-layout: fixed; }
.knowledge-docs-table th:first-child { width: 30%; }
.knowledge-docs-table th:nth-child(2) { width: 14%; }
.knowledge-docs-table th:nth-child(3) { width: 16%; }
.knowledge-docs-table th:nth-child(4) { width: 18%; }
.knowledge-docs-table th:last-child { width: 22%; }
.knowledge-panel th, .knowledge-panel td { font-size: var(--type-caption); vertical-align: top; overflow-wrap: anywhere; }
.knowledge-inline-preview { text-align: left; }
.knowledge-inline-preview summary { text-align: right; }
.knowledge-panel small { display: block; font-size: var(--type-caption); font-weight: 400; color: var(--secondary); margin-top: 5px; overflow-wrap: anywhere; }
.knowledge-panel details { font-size: var(--type-caption); margin-top: 8px; }
.knowledge-panel summary { cursor: pointer; color: var(--accent); min-height: 28px; font-weight: 600; transition: color 160ms var(--ease-apple); }
.knowledge-panel summary:hover { color: var(--ink); }
.knowledge-disclosure {
  padding: 12px 16px;
  border: 1px solid var(--card-border);
  border-radius: 12px;
  background: color-mix(in srgb, var(--surface-subtle) 65%, var(--surface-solid));
  box-shadow: var(--card-specular);
}
.knowledge-disclosure[open] > summary {
  padding-bottom: 10px;
  margin-bottom: 10px;
  border-bottom: 1px solid var(--line);
}
.knowledge-panel pre { white-space: pre-wrap; overflow-wrap: anywhere; font-size: var(--type-caption); max-width: 760px; max-height: 360px; overflow: auto; }
.knowledge-ref {
  border: 1px solid var(--card-border);
  border-radius: 12px;
  padding: 15px 18px;
  background: color-mix(in srgb, var(--surface-subtle) 72%, var(--surface-solid));
  box-shadow: var(--card-specular);
  display: grid;
  gap: 8px;
  transition: border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}
.knowledge-ref:hover {
  border-color: var(--spot-border);
  box-shadow: var(--card-specular), var(--card-shadow);
}
.knowledge-suggestion {
  background:
    linear-gradient(90deg, var(--violet), var(--accent), var(--teal)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    color-mix(in srgb, var(--surface-subtle) 78%, var(--surface-solid));
}
.actions { display: flex; gap: 10px; justify-content: flex-end; }
</style>
