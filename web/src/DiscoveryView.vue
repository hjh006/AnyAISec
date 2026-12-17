<script setup lang="ts">
import { computed, nextTick, onMounted, onBeforeUnmount, ref, watch } from 'vue'
import { ApiError, describeError, mutationNeedsReadback, request, workspacePath, formatDate, type Workspace } from './api'
import { fetchDiscoverySources } from './discovery-sources'
import { discoveryProviders, type DiscoverySource, type DiscoveryRule, type DiscoveryRun } from './discovery'
import { containDialogTab } from './dialog-keyboard'
import Icon from './Icon.vue'
import EvidencePath from './EvidencePath.vue'
import LocalProjection from './LocalProjection.vue'
const props=defineProps<{workspace:Workspace}>(); const emit=defineEmits<{sessionExpired:[]}>()
const openMetadataSystems = ['Postgres', 'Mysql', 'MariaDB', 'MongoDB', 'Mssql', 'AzureSQL', 'Oracle', 'Db2', 'SQLite', 'DynamoDB', 'Cassandra', 'Couchbase', 'Cockroach', 'Clickhouse', 'Doris', 'StarRocks', 'Databend', 'Clickzetta', 'Druid', 'PinotDB', 'Greenplum', 'Snowflake', 'BigQuery', 'Redshift', 'Athena', 'Hive', 'Trino', 'Presto', 'Spark', 'Databricks']
function initialTab() {
  const view = new URLSearchParams(location.hash.split('?')[1] || '').get('tab')
  return view === 'rules' || view === 'runs' ? view : 'sources'
}
const tab = ref<'sources' | 'rules' | 'runs'>(initialTab())
const requestedSourceId = Number(new URLSearchParams(location.hash.split('?')[1]).get('sourceId'))
const ruleSearch = ref('')
const ruleSource = ref('')
const visibleRules = computed(() => {
  const term = ruleSearch.value.trim().toLocaleLowerCase()
  return rules.value.filter(r =>
    (!ruleSource.value || (r.key.startsWith('builtin.') ? 'builtin' : 'custom') === ruleSource.value) &&
    (!term || [r.name, r.category, r.key].some(label => label?.toLocaleLowerCase().includes(term))))
})
const ruleList = ref<HTMLElement>()
watch([ruleSearch, ruleSource], () => { if (ruleList.value) ruleList.value.scrollTop = 0 })
const search=ref('');const sourceFilter=ref('');const showToken=ref(false);const selected=computed(()=>sources.value.find(s=>s.source===selectedSource.value)??sources.value[0]);const visibleSources=computed(()=>sources.value.filter(s=>(!sourceFilter.value||s.provider===sourceFilter.value)&&(!search.value.trim()||[s.source,s.database,s.provider,s.scopes.join(',')].some(v=>v.toLowerCase().includes(search.value.trim().toLowerCase())))));const coverageLabels:Record<string,string>={projected:'已匿名映射',unknown:'未知',not_collected:'未采集',bounded_sample:'有界采样',observed:'已观察',per_table_api:'一跳目录接口',current_account_visible_grants:'当前账号可见授权',declared_validator_and_sample_inference:'声明与采样推断',openmetadata_declared_columns_comments_tags_constraints:'目录字段、标签及约束'};const coverageText=(value:string)=>coverageLabels[value]??value;
async function copyToken(){try{await navigator.clipboard.writeText(token.value);notice.value='令牌已复制，请保存在客户侧受控环境。'}catch{notice.value='复制不可用，请临时显示并保存令牌。'}}
const ruleStatusLabels:Record<string,string>={draft:'草稿',published:'已发布',retired:'已停用'}
const base=workspacePath(props.workspace.slug)+'/discovery';const sources=ref<DiscoverySource[]>([]);const rules=ref<DiscoveryRule[]>([]);const runs=ref<DiscoveryRun[]>([]);const error=ref('');const notice=ref('');const busy=ref(false);const token=ref('');const editing=ref<number|undefined>();const scopeText=ref('');const selectedSource=ref('');const owner=computed(()=>props.workspace.role==='owner');const canEdit=computed(()=>owner.value||props.workspace.role==='operator');let timer:ReturnType<typeof setInterval>|undefined
const blank=()=>({source:'',provider:'mysql',system:'mysql',database:'',scopes:[] as string[],service:'',intervalMinutes:15,enabled:true,revision:0});const form=ref(blank());const rule=ref<DiscoveryRule>({key:'',version:1,name:'',kind:'keyword',target:'metadata',category:'business',expression:'',dictionary:[],status:'draft'});const ruleForm=ref(false);const sourceForm=ref(false)
function currentCollection(s:DiscoverySource){const run=s.latestRun;return run?.status==='success'&&run.mode!=='test'&&run.revision===s.revision?run:undefined}
function cell(s:DiscoverySource,key:'metadata'|'content'|'permissions'|'lineage'){const run=currentCollection(s);return run?coverageText(run.coverage[key]):'尚无当前采集依据'}
const sourceStages=computed(()=>{const s=selected.value,r=s?currentCollection(s):undefined;return [
 {label:'授权范围',value:s?(s.revision!=null?s.source+' · v'+s.revision:s.source):'尚未选择来源',tone:s?'known':'pending'},
 {label:'连接诊断',value:s?.latestRun?.mode==='test'?(s.latestRun.status==='success'?'最近连接诊断成功':'最近连接诊断失败'):'未单列当前连接诊断',tone:s?.latestRun?.mode==='test'&&s.latestRun.status==='success'?'known':'pending'},
 {label:'采集运行',value:s?.running?'来源正在采集':s?.queued?'已排队，等待采集器':s?.latestRun?s.latestRun.status==='error'?'最近运行失败':s.latestRun.mode==='test'?'当前是连接诊断':'已有来源运行':'尚未采集',tone:s?.latestRun?.status==='error'?'error':r?'known':'pending'},
 {label:'有效证据',value:r?'当前修订的来源观察':'尚未取得当前修订采集',note:'仍需逐项核对覆盖缺口',tone:r?'known':'pending'},
] as {label:string;value:string;note?:string;tone:'known'|'pending'|'error'}[]})
const selectedRuleKey=ref('');const selectedRule=computed(()=>visibleRules.value.find(r=>r.key+':'+r.version===selectedRuleKey.value)??visibleRules.value[0]);const displayedRule=computed(()=>ruleForm.value?rule.value:selectedRule.value);const ruleKindLabels:Record<string,string>={keyword:'关键词',regexp:'RE2 正则',dictionary:'精确词典'};function scrollField(id:string){document.getElementById(id)?.scrollIntoView({block:'center',behavior:'smooth'})}


const active=new AbortController();const loading=ref(false),loaded=ref(false),loadError=ref(''),historyLoading=ref(false),historyError=ref('');let loadSequence=0,historySequence=0;let tokenTimer:ReturnType<typeof setTimeout>|undefined;let tokenGeneration=0
const rotationDialog=ref<HTMLDialogElement|null>(null),rotationCancel=ref<HTMLButtonElement|null>(null)
const rotation=ref<Pick<DiscoverySource,'id'|'source'|'revision'>|null>(null),rotationError=ref(''),rotationNeedsRefresh=ref(false)
function clearToken(){tokenGeneration++;token.value='';showToken.value=false;if(tokenTimer)clearTimeout(tokenTimer);tokenTimer=undefined}
function setToken(value:string,generation:number){if(generation!==tokenGeneration)return false;if(tokenTimer)clearTimeout(tokenTimer);showToken.value=false;token.value=value;if(value)tokenTimer=setTimeout(clearToken,60000);return true}
watch(tab,clearToken)
function failed(e:unknown){if(active.signal.aborted)return;if(e instanceof ApiError&&e.status===401){emit('sessionExpired');return}error.value=describeError(e)}
async function load(){
 if(loading.value)return
 const sequence=++loadSequence;loading.value=true;loadError.value=''
 try {
   const [list, catalog] = await Promise.all([
     fetchDiscoverySources(base + '/sources', active.signal),
     request<{items: DiscoveryRule[]}>(base + '/rules', { signal: active.signal }),
   ])
   if (sequence !== loadSequence || active.signal.aborted) return
   if (!Array.isArray(catalog?.items)) throw new Error('识别规则列表缺失。')
   sources.value = list
   rules.value = catalog.items
   loaded.value = true
   if (tab.value === 'runs' && !selectedSource.value) {
     const item = requestedSourceId > 0 ? list.find(s => s.id === requestedSourceId) : selected.value
     if (item) void history(item)
     else if (requestedSourceId > 0) historyError.value = '该来源已不可用，请改选其他来源。'
   }
 }
 catch(e){if(sequence===loadSequence&&!active.signal.aborted){loadError.value=describeError(e);if(e instanceof ApiError&&e.status===401)emit('sessionExpired')}}
 finally{if(sequence===loadSequence)loading.value=false}
}
function edit(s?:DiscoverySource){if(busy.value)return;form.value=s?{source:s.source,provider:s.provider,system:s.system,database:s.database,scopes:[...s.scopes],service:s.service,intervalMinutes:s.intervalMinutes,enabled:s.enabled,revision:s.revision}:blank();editing.value=s?.id;scopeText.value=s?.scopes.join(',')||'';sourceForm.value=true;clearToken()}
function changeProvider(){form.value.system=form.value.provider==='openmetadata'?'':form.value.provider}
async function save(){if(busy.value)return;busy.value=true;error.value='';clearToken();const tokenRequest=tokenGeneration;try{form.value.scopes=scopeText.value.split(',').map(v=>v.trim()).filter(Boolean);if(form.value.provider!=='openmetadata'&&!(form.value.provider==='mysql'&&form.value.system==='tidb'))form.value.system=form.value.provider;if(form.value.provider==='local_files')form.value.service='';const result=await request<{source:DiscoverySource;token:string}>(base+'/sources'+(editing.value?'/'+editing.value:''),{method:editing.value?'PUT':'POST',body:JSON.stringify(form.value),signal:active.signal});const visible=setToken(result.token,tokenRequest);sourceForm.value=false;notice.value=result.token&&!visible?'任务已保存；本次已离开相关视图，未保留新令牌。请返回来源后重新轮换并更新采集器。':'任务已保存。客户侧采集器在线时会领取计划和立即任务。';await load()}catch(e){failed(e)}finally{busy.value=false}}
async function queue(s:DiscoverySource,mode:string){
 if(busy.value)return;busy.value=true;error.value='';notice.value=''
 try{await request(base+'/sources/'+s.id+'/run',{method:'POST',body:JSON.stringify({revision:s.revision,mode}),signal:active.signal});notice.value=mode==='test'?'已排队测试连接。请保持客户侧采集器在线，并查看运行记录。':'已排队立即采集。';await load();await history(s)}catch(e){failed(e)}finally{busy.value=false}
}
async function history(s:DiscoverySource){
 const sequence=++historySequence;if(selectedSource.value!==s.source)runs.value=[];selectedSource.value=s.source;historyLoading.value=true;historyError.value=''
 try{const r=await request<{items:DiscoveryRun[]}>(base+'/sources/'+s.id+'/runs',{signal:active.signal});if(sequence!==historySequence||active.signal.aborted)return;if(!Array.isArray(r?.items)||r.items.some(item=>item.sourceId!==s.id))throw new Error('运行记录与所选来源不匹配。');runs.value=r.items}
 catch(e){if(sequence===historySequence&&!active.signal.aborted){historyError.value=describeError(e);if(e instanceof ApiError&&e.status===401)emit('sessionExpired')}}
 finally{if(sequence===historySequence)historyLoading.value=false}
}
function showRuns(source=selected.value){
 tab.value='runs'
 if(source)void history(source)
}
async function confirmRotation(source:DiscoverySource){
 if(busy.value||!owner.value)return
 rotation.value={id:source.id,source:source.source,revision:source.revision}
 rotationError.value='';rotationNeedsRefresh.value=false
 await nextTick()
 if(active.signal.aborted||!rotationDialog.value)return
 rotationDialog.value.showModal();rotationCancel.value?.focus()
}
async function rotate(){
 const target=rotation.value
 if(!target||busy.value||!owner.value||rotationNeedsRefresh.value)return
 if(!sources.value.some(s=>s.id===target.id&&s.revision===target.revision)){
  rotationError.value='来源修订已变化。请返回后核对当前配置。';rotationNeedsRefresh.value=true;return
 }
 busy.value=true;error.value='';notice.value='';clearToken();const tokenRequest=tokenGeneration
 let rotated=false
 try{
  const r=await request<{token:string}>(base+'/sources/'+target.id+'/token',{method:'POST',body:JSON.stringify({revision:target.revision}),signal:active.signal})
  if(active.signal.aborted)return
  if(typeof r?.token!=='string'||!r.token){rotationError.value='未取得新令牌，旧令牌可能已失效。请先核对采集器状态。';rotationNeedsRefresh.value=true;return}
  const visible=setToken(r.token,tokenRequest)
  notice.value=visible?'旧令牌已失效，请更新客户侧采集器。':'旧令牌已失效，本页未保留新令牌。请核对来源后更新采集器。'
  rotated=true
 }catch(e){
  if(active.signal.aborted)return
  if(e instanceof ApiError&&e.status===401){emit('sessionExpired');return}
  rotationNeedsRefresh.value=mutationNeedsReadback(e)||(e instanceof ApiError&&e.status===409)
  rotationError.value=mutationNeedsReadback(e)?'未收到更换结果。旧令牌可能已失效，请先核对采集器状态。':describeError(e)
 }finally{busy.value=false}
 if(rotated){rotationDialog.value?.close();await load()}
}
async function saveRule() {
  if (busy.value || !canEdit.value) return
  const { key, version, kind, target, category, status } = rule.value
  if (![key, category].every(value => /^[a-z][a-z0-9._-]{0,79}$/.test(value)) || key.startsWith('builtin.') ||
    !Number.isSafeInteger(version) || version < 1) {
    error.value = '请使用小写字母开头的非敏感规则代号、分类代号与正整数版本。内置规则不能覆盖。'
    return
  }
  busy.value = true
  error.value = ''
  try {
    await request(base + '/rules/references', {
      method: 'POST', body: JSON.stringify({ key, version, kind, target, category, status }), signal: active.signal,
    })
    ruleForm.value = false
    ruleSource.value = 'custom'
    ruleSearch.value = ''
    selectedRuleKey.value = key + ':' + version
    notice.value = '已登记规则版本。请在客户侧配置对应版本的定义并核验后发布。'
    await load()
  } catch (e) { failed(e) } finally { busy.value = false }
}
async function publish(r:DiscoveryRule){if(busy.value)return;busy.value=true;error.value='';try{await request(base+'/rules/publish',{method:'POST',body:JSON.stringify({key:r.key,version:r.version}),signal:active.signal});await load()}catch(e){failed(e)}finally{busy.value=false}}
function newVersion(r?: DiscoveryRule) {
  if (busy.value) return
  const existing = r && !r.key.startsWith('builtin.')
  rule.value = {
    key: existing ? r.key : '',
    version: existing ? Math.max(...rules.value.filter(v => v.key === r.key).map(v=>v.version)) + 1 : 1,
    name: '', kind: r?.kind || 'keyword', target: r?.target || 'metadata', category: r?.category || 'business',
    expression: '', dictionary: [], status: 'draft',
  }
  ruleForm.value = true
}
onMounted(()=>{void load();timer=setInterval(async()=>{if(document.hidden||busy.value||loading.value)return;await load();const s=sources.value.find(v=>v.source===selectedSource.value);if(s&&!historyLoading.value)await history(s)},15000)});onBeforeUnmount(()=>{clearInterval(timer);clearToken();active.abort();loadSequence++;historySequence++})
</script>
<template>
<section class="discovery-page">
 <header class="page-header"><div><p class="eyebrow">配置接入 / 数据发现</p><h1>多源自动发现</h1><p>采用实际来源、版本和工作区范围，保留每一步操作与证据。</p></div><div class="page-actions"><a class="button button-secondary" :href="'#/' + encodeURIComponent(workspace.slug) + '/automation-center?tab=schedules'">采集计划</a><button type="button" class="button button-secondary" :disabled="loading||busy" @click="load()">{{loading?'正在读取…':'刷新来源与规则'}}</button><button class="button button-secondary" @click="tab='rules';sourceForm=false">识别规则</button><button v-if="owner" class="button button-primary" @click="edit()">新增来源</button></div></header>
 <div v-if="loadError" class="message message-error" role="alert"><p>{{loadError}} {{loaded?'保留上次成功读取的来源与规则。':'来源与规则尚未读取成功。'}}</p><button type="button" class="button button-secondary" :disabled="loading" @click="load()">重试来源与规则</button></div><p v-if="loading&&!loaded" class="message" role="status">正在读取发现来源与规则…</p><p v-if="tab==='runs'&&historyError" class="message message-error" role="alert">{{historyError}} {{runs.length?'保留所选来源的上次记录。':'尚未取得运行记录。'}} <button v-if="selected" type="button" class="button button-secondary" :disabled="historyLoading" @click="history(selected)">重试所选来源的运行记录</button></p><p v-if="historyLoading" role="status" class="message">正在读取所选来源的运行记录…</p>
 <p v-if="error" role="alert" class="message message-error">{{error}}</p><p v-if="notice" role="status" class="message message-success">{{notice}}</p>
 <aside v-if="token" class="discovery-card discovery-token"><div><h2>客户侧任务令牌</h2><span class="badge status-needs_work">仅此时显示</span></div><input class="mono" :type="showToken?'text':'password'" :value="token" readonly spellcheck="false" aria-label="客户侧任务令牌"><p>本页将在 60 秒后清除令牌显示，不表示凭据自动过期。令牌仅配置于客户侧 SCARLET_DISCOVERY_TOKEN。数据库连接及 OpenMetadata 凭据继续留在客户环境。</p><div class="actions"><button class="button button-primary" @click="copyToken">复制令牌</button><button class="button button-secondary" @click="showToken=!showToken">{{showToken?'隐藏':'临时显示'}}</button><button class="button button-secondary" @click="clearToken">我已保存</button></div></aside>
 <div v-if="sourceForm" class="discovery-form-workbench">
  <nav class="panel discovery-steps" aria-label="配置步骤"><h2>配置步骤</h2><button type="button" @click="scrollField('discovery-source-name')">1. 来源与接入方式</button><button type="button" @click="scrollField('discovery-source-scope')">2. 授权范围</button><button type="button" @click="scrollField('discovery-source-frequency')">3. 频率与自动化</button></nav>
  <form class="panel discovery-form" @submit.prevent="save"><div class="panel-heading"><h2>{{editing?'编辑':'新增'}}发现来源</h2><span v-if="editing" class="badge status-in_review">修订 v{{form.revision}}</span></div><div class="discovery-fields"><label id="discovery-source-name">来源名称<input v-model="form.source" class="mono" required maxlength="80" spellcheck="false"></label><label>接入方式<select v-model="form.provider" :disabled="Boolean(editing)" @change="changeProvider"><option v-for="(label,key) in discoveryProviders" :key="key" :value="key">{{label}}</option></select></label><label v-if="form.provider==='mysql'">数据库产品<select v-model="form.system"><option value="mysql">MySQL</option><option value="tidb">TiDB</option></select></label><label>{{form.provider==='local_files'?'逻辑文件集别名':'数据库名称'}}<input v-model="form.database" class="mono" required maxlength="128" spellcheck="false"></label><label id="discovery-source-scope">授权范围（逗号分隔）<input v-model="scopeText" class="mono" :required="form.provider==='local_files'" spellcheck="false" :placeholder="form.provider==='local_files'?'. 或相对目录，以逗号分隔；不得包含绝对路径或..':form.provider==='mysql'&&form.system==='tidb'?'TiDB：按表名限定范围':'PG: schema；Mongo: collection'"></label><template v-if="form.provider==='openmetadata'"><label>OpenMetadata 服务名<input v-model="form.service" class="mono" spellcheck="false" required></label><label>源数据库类型<input v-model.trim="form.system" class="mono" list="openmetadata-service-types" required maxlength="40" pattern="[A-Za-z][A-Za-z0-9]{0,39}" spellcheck="false" autocomplete="off" aria-describedby="openmetadata-service-type-help"><small id="openmetadata-service-type-help">填写 OpenMetadata 的 serviceType。列式和国产分析库可选 ClickHouse、Doris、StarRocks、Databend 或 ClickZetta。</small></label><datalist id="openmetadata-service-types"><option v-for="system in openMetadataSystems" :key="system" :value="system" /></datalist></template><label id="discovery-source-frequency">周期（分钟）<input v-model.number="form.intervalMinutes" type="number" min="1" max="1440" required></label><label class="discovery-check"><input v-model="form.enabled" type="checkbox">启用定期任务</label></div><div class="discovery-form-footer"><button class="button button-secondary" type="button" :disabled="busy" @click="sourceForm=false">取消</button><button class="button button-primary" :disabled="busy">{{busy?'正在保存…':'保存配置'}}</button></div></form>
  <aside class="section-stack"><section class="panel"><div class="panel-heading"><h2>采用范围</h2></div><dl class="discovery-defs"><div><dt>工作区</dt><dd>{{workspace.name}}</dd></div><div><dt>来源</dt><dd>{{form.source||'待填写'}}</dd></div><div><dt>{{form.provider==='local_files'?'逻辑文件集':'实际数据库'}}</dt><dd>{{form.database||'待填写'}}</dd></div><div><dt>凭据</dt><dd>仅客户侧环境保存</dd></div></dl></section><section class="panel"><div class="panel-heading"><h2>核验提示</h2></div><p class="discovery-callout">配置修订会使旧批次失效。连接诊断与目录采集分别记录，下一次成功采集后才恢复当前目录关联。</p></section></aside>
 </div>
 <EvidencePath v-if="!sourceForm && tab!=='rules'" :items="sourceStages" label="所选来源的真实阶段" />
 <div v-if="!sourceForm" class="discovery-workbench">
  <section class="panel discovery-main"><div class="panel-heading"><h2>{{tab==='rules'?'识别规则':tab==='runs'?'采集运行记录':'来源任务'}}</h2><span class="badge status-draft">{{loaded?(tab==='rules'?rules.length:sources.length):'—'}} {{tab==='rules'?'项规则':'个来源'}}</span></div><div class="discovery-tabs" role="group" aria-label="数据发现内容"><button :class="{active:tab==='sources'}" type="button" :aria-pressed="tab==='sources'" @click="tab='sources'">来源任务</button><button :class="{active:tab==='rules'}" type="button" :aria-pressed="tab==='rules'" @click="tab='rules'">识别规则</button><button :class="{active:tab==='runs'}" type="button" :aria-pressed="tab==='runs'" @click="showRuns()">运行记录</button></div>
  <template v-if="tab==='sources'"><div class="filter-bar"><label class="field">接入方式<select v-model="sourceFilter"><option value="">全部来源</option><option v-for="(label,key) in discoveryProviders" :key="key" :value="key">{{label}}</option></select></label><label class="field">检索<input v-model="search" type="search" autocomplete="off" placeholder="来源、数据库或范围"></label></div><div class="table-scroll" tabindex="0" role="region" aria-label="来源与能力覆盖矩阵"><table class="data-table discovery-matrix"><thead><tr><th scope="col">来源与授权范围</th><th scope="col">运行状态</th><th scope="col">元数据</th><th scope="col">内容识别</th><th scope="col">来源权限</th><th scope="col">来源关系</th></tr></thead><tbody><tr v-for="s in visibleSources" :key="s.id" :class="{selected:selected?.id===s.id}"><th scope="row"><button class="source-select" type="button" :aria-pressed="selected?.id===s.id" @click="history(s)"><Icon :name="s.provider==='local_files'?'reports':'assets'"/>{{s.source}}</button><small>{{[s.provider==='mysql'&&s.system==='tidb'?'TiDB':discoveryProviders[s.provider],s.database,s.revision!=null?'v'+s.revision:''].filter(Boolean).join(' · ')}}</small><small>{{[s.scopes.join(', ')||'来源配置范围',s.intervalMinutes?'每 '+s.intervalMinutes+' 分钟':''].filter(Boolean).join(' · ')}}</small></th><td><span class="badge" :class="!s.enabled?'status-draft':s.running?'status-in_progress':s.queued?'status-in_review':s.latestRun?.status==='error'?'status-critical':s.latestRun?.status==='success'?'status-verified':'status-draft'">{{!s.enabled?'已暂停':s.running?'采集中':s.queued?'等待采集器':s.latestRun?.status==='error'?'运行失败':s.latestRun?'已有运行':'尚未运行'}}</span><small v-if="s.latestRun">{{formatDate(s.latestRun.observedAt)}}</small><small v-if="s.latestRun&&s.latestRun.revision!=null&&s.revision!=null&&s.latestRun.revision!==s.revision">历史配置 v{{s.latestRun.revision}}</small></td><td v-for="key in (['metadata','content','permissions','lineage'] as const)" :key="key"><span class="coverage-cell" :class="{unknown:!currentCollection(s)||['unknown','not_collected'].includes(currentCollection(s)!.coverage[key])}">{{cell(s,key)}}</span></td></tr><tr v-if="!visibleSources.length"><td colspan="6" class="empty-state">{{!loaded?(loading?'正在读取来源…':'尚未取得来源列表。'):search||sourceFilter?'没有符合筛选条件的来源。':'尚无多源采集任务。托管 PostgreSQL 可在自动采集中配置。'}}</td></tr></tbody></table></div><p class="discovery-callout">连接诊断、历史修订与当前采集分别保留；未知权限不视为无授权，目录关系不等于完整流向。</p></template>
  <template v-else-if="tab==='runs'"><div class="filter-bar"><label class="field">来源<select :value="selectedSource" @change="history(sources.find(s=>s.source===($event.target as HTMLSelectElement).value)!)"><option value="" disabled>选择来源</option><option v-for="s in sources" :key="s.id" :value="s.source">{{s.source}}</option></select></label><span>最近 30 次运行 · 观察时间与入库批次分别保留</span></div><p v-if="!runs.length&&!historyLoading&&!historyError" class="empty-state">{{selectedSource?'此来源暂无运行记录。排队任务需要客户侧采集器在线。':'选择来源后查看最近运行。'}}</p><article v-for="r in runs" :key="r.id" class="discovery-run"><div><strong>{{r.mode==='test'?'连接诊断':'目录采集'}} #{{r.id}}</strong><span class="badge" :class="r.status==='success'?'status-verified':'status-critical'">{{r.status==='success'?'成功':'失败'}}</span></div><p>{{formatDate(r.observedAt)}}<template v-if="r.revision!=null"> · 配置 v{{r.revision}}</template></p><p v-if="r.status==='error'" class="message message-error">采集失败，请在客户侧检查连接、TLS、账号权限与范围。</p><dl v-else class="run-coverage"><div v-for="key in (['metadata','content','permissions','lineage'] as const)" :key="key"><dt>{{ {metadata:'元数据',content:'内容',permissions:'权限',lineage:'血缘'}[key] }}</dt><dd>{{coverageText(r.coverage[key])}}</dd></div></dl><details><summary>范围与限制</summary><pre data-copy-enhanced="true">{{JSON.stringify(r.coverage,null,2)}}</pre></details></article></template>
  <template v-else><div class="filter-bar discovery-rule-filters">
    <input v-model="ruleSearch" type="search" aria-label="搜索识别规则" placeholder="搜索规则名称、代号或类别"/>
    <select v-model="ruleSource" aria-label="规则来源"><option value="">全部规则</option><option value="builtin">内置规则</option><option value="custom">自定义规则</option></select>
    <span role="status">共 {{ visibleRules.length }} 条</span><button v-if="canEdit" class="button button-secondary" @click="newVersion()">新增规则</button></div><div class="discovery-rule-layout"><nav ref="ruleList" class="discovery-rule-list" aria-label="识别规则版本"><article v-for="r in visibleRules" :key="r.key+':'+r.version" :class="{active:selectedRule?.key===r.key && selectedRule?.version===r.version}"><button class="rule-select" @click="selectedRuleKey=r.key+':'+r.version;ruleForm=false"><strong>{{r.name}}</strong><small class="mono">{{r.key}}</small><span>v{{r.version}} · {{r.status?ruleStatusLabels[r.status]||'状态待确认':'内置'}}</span></button><div v-if="canEdit&&!r.key.startsWith('builtin.')" class="actions"><button class="button button-secondary" @click="newVersion(r)">新版本</button><button v-if="r.status==='draft'" class="button button-secondary" @click="publish(r)">发布</button></div></article><p v-if="rules.length && !visibleRules.length" class="empty-state">未匹配到规则。<button class="table-link" type="button" @click="ruleSource='';ruleSearch=''">重置筛选</button></p><p v-else-if="!rules.length" class="empty-state">{{!loaded?(loading?'正在读取规则…':'尚未取得规则列表。'):'尚无识别规则。'}}</p></nav><div class="discovery-rule-main"><form v-if="ruleForm" class="discovery-rule-editor" @submit.prevent="saveRule"><h3>登记识别规则草稿</h3><div class="discovery-fields"><label>规则标识<input v-model="rule.key" class="mono" required maxlength="80" spellcheck="false"></label><label>版本<input v-model.number="rule.version" type="number" min="1" required></label><label>类型<select v-model="rule.kind"><option value="keyword">关键词</option><option value="regexp">RE2 正则</option><option value="dictionary">精确词典</option></select></label><label>识别范围<select v-model="rule.target"><option value="metadata">字段名 / 注释 / 类型</option><option value="content">客户侧受限内容样本</option></select></label><label>候选类别<input v-model="rule.category" class="mono" required maxlength="80" spellcheck="false"></label><p class="field-wide">只登记规则代号和版本。表达式、词典与校准样本保留在客户侧。请先在节点配置 <code>{{ rule.key || 'rule' }}@{{ rule.version }}</code>，再发布规则。</p></div><div class="actions"><button type="button" class="button button-secondary" @click="ruleForm=false">取消</button><button class="button button-primary" :disabled="busy">保存版本</button></div></form><section v-if="!ruleForm && selectedRule" class="discovery-rule-read"><p class="eyebrow">规则版本</p><h3>{{selectedRule.name}}</h3><span class="badge" :class="selectedRule.status==='published'?'status-verified':selectedRule.status==='retired'?'status-needs_work':'status-draft'">v{{selectedRule.version}} · {{selectedRule.status?ruleStatusLabels[selectedRule.status]:'内置'}}</span><dl><div><dt>规则类型</dt><dd>{{ruleKindLabels[selectedRule.kind]}}</dd></div><div><dt>识别范围</dt><dd>{{selectedRule.target==='metadata'?'字段名、注释与类型':'客户侧受限内容样本'}}</dd></div><div><dt>候选类别</dt><dd class="mono">{{selectedRule.category}}</dd></div><div><dt>客户节点版本键</dt><dd class="mono">{{ selectedRule.key }}@{{ selectedRule.version }}</dd></div></dl><p>规则定义保留在客户节点。后续采集批次记录实际采用的版本、命中数与已观察数。</p></section><LocalProjection :slug="workspace.slug" kind="rule_calibration" /></div></div></template>
  </section>
  <div role="group" class="context-rail section-stack" aria-label="发现任务与规则说明"><section v-if="tab==='rules'" class="panel"><div class="panel-heading"><h2>规则采用依据</h2></div><dl class="discovery-defs"><template v-if="displayedRule"><div><dt>当前规则</dt><dd>{{displayedRule.key||'待填写'}}</dd></div><div><dt>版本</dt><dd>v{{displayedRule.version}}</dd></div><div><dt>识别方法</dt><dd>{{ruleKindLabels[displayedRule.kind]}}</dd></div><div><dt>识别范围</dt><dd>{{displayedRule.target==='metadata'?'元数据':'客户侧受限内容'}}</dd></div><div><dt>候选类别</dt><dd>{{displayedRule.category}}</dd></div></template></dl><p class="discovery-callout">规则命中形成候选线索。分类确认、采用标准和来源覆盖共同决定能否进入检查复核。</p></section><section v-else class="panel"><div class="panel-heading"><h2>当前范围与缺口</h2></div><dl class="discovery-defs"><div><dt>来源</dt><dd>{{selected?.source||'尚未选择'}}</dd></div><div><dt>实际类型</dt><dd>{{selected?.system||'未知'}}</dd></div><div><dt>授权范围</dt><dd>{{selected?.scopes.join(', ')||'按来源配置'}}</dd></div><template v-if="selected && currentCollection(selected)"><div v-for="key in (['metadata','content','permissions','lineage'] as const)" :key="key"><dt>{{ {metadata:'元数据',content:'内容',permissions:'来源权限',lineage:'血缘'}[key] }}</dt><dd>{{cell(selected,key)}}</dd></div></template><div v-else><dt>覆盖结果</dt><dd>尚未取得</dd></div></dl><div class="discovery-rail-actions"><template v-if="selected&&owner"><button class="button button-secondary" @click="edit(selected)">编辑配置</button><button class="button button-secondary" :disabled="selected.running||!selected.enabled" @click="queue(selected,'test')">测试连接</button><button class="button button-primary" :disabled="selected.running||!selected.enabled" @click="queue(selected,'collect')">立即采集</button><button class="button button-secondary" :disabled="busy" @click="confirmRotation(selected)">更换令牌</button></template><button v-if="selected" class="button" :class="owner ? 'button-secondary' : 'button-primary'" @click="showRuns(selected)">查看运行依据</button></div></section><section class="panel"><div class="panel-heading"><h2>取证路径</h2></div><ol class="discovery-spine"><li>授权来源与范围</li><li>字段与候选规则</li><li>采用标准与 G02 证据</li></ol><p class="discovery-callout">未知权限不视为无授权。OpenMetadata 标签和所有者不能替代源数据库 ACL 证据。</p></section></div>
 </div>
  <dialog ref="rotationDialog" class="app-dialog" aria-labelledby="discovery-rotation-title" aria-describedby="discovery-rotation-description" @keydown="containDialogTab" @cancel="event=>busy&&event.preventDefault()" @close="!rotationDialog?.open && (rotation = null)">
    <form v-if="rotation" class="dialog-content" @submit.prevent="rotate">
      <header class="dialog-heading"><h2 id="discovery-rotation-title">更换采集器令牌</h2><button class="icon-button" type="button" aria-label="关闭更换令牌" :disabled="busy" @click="rotationDialog?.close()"><Icon name="close"/></button></header>
      <div class="dialog-body discovery-rotation-body">
        <p id="discovery-rotation-description">更换后旧令牌立即失效。请准备好更新客户侧采集器，新令牌只在本页短暂显示。</p>
        <dl><dt>来源</dt><dd>{{rotation.source}} · #{{rotation.id}}</dd><dt>配置修订</dt><dd>{{rotation.revision!=null?'v'+rotation.revision:'初始修订'}}</dd></dl>
        <p v-if="rotationError" class="message message-error" role="alert">{{rotationError}}</p>
      </div>
      <footer class="dialog-actions"><button ref="rotationCancel" type="button" class="button button-secondary" :disabled="busy" @click="rotationDialog?.close()">返回核对</button><button type="submit" class="button button-danger" :disabled="busy||rotationNeedsRefresh">{{busy?'正在更换…':'确认更换令牌'}}</button></footer>
    </form>
  </dialog>
</section>
</template>
<style scoped>
.discovery-page { display: grid; gap: 16px; }
.discovery-page > .evidence-path { margin-top: 8px; }
.discovery-workbench { display: grid; grid-template-columns: minmax(0, 1fr) 320px; gap: 16px; align-items: start; }
.discovery-workbench > * { min-width: 0; }
.discovery-workbench > .context-rail { position: sticky; top: var(--sticky-offset, 76px); max-height: calc(100dvh - var(--sticky-offset, 76px) - 16px); overflow-y: auto; }
.discovery-main { min-width: 0; }
.discovery-tabs { margin: 12px 18px 0; }
.discovery-form-workbench { display: grid; grid-template-columns: 196px minmax(0, 1fr) 280px; gap: 16px; align-items: start; }
.discovery-form-workbench > * { min-width: 0; }
.discovery-steps { padding: 16px; display: grid; gap: 6px; font-size: var(--type-meta); position: sticky; top: var(--sticky-offset, 76px); max-height: calc(100dvh - var(--sticky-offset, 76px) - 16px); overflow-y: auto; }
.discovery-steps h2 { font-size: var(--type-card-title); margin-bottom: 6px; }
.discovery-steps button { border: 1px solid transparent; background: none; color: var(--secondary); text-align: left; font: inherit; padding: 9px 11px; border-radius: 10px; cursor: pointer; transition: background-color 150ms var(--ease-apple), color 150ms var(--ease-apple); }
.discovery-steps button:hover { color: var(--accent); background: var(--accent-soft); }
.discovery-form { padding: 0; }
.discovery-fields { padding: 20px; display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 18px; }
.discovery-fields label { display: grid; gap: 6px; color: var(--secondary); font-size: 12.5px; font-weight: 580; min-width: 0; }
.discovery-fields .field-wide { grid-column: 1 / -1; }
.discovery-fields textarea { min-height: 100px; }
.discovery-fields .discovery-check { display: flex; align-items: center; gap: 10px; align-self: center; color: var(--ink); font-size: 13.5px; font-weight: 560; cursor: pointer; }
.discovery-fields input[type=checkbox] { flex: none; }
.discovery-form-footer { display: flex; justify-content: flex-end; gap: 8px; position: sticky; bottom: 0; z-index: 10; padding: 14px 20px; background: color-mix(in srgb, var(--surface-solid) 88%, transparent); backdrop-filter: blur(12px); -webkit-backdrop-filter: blur(12px); border-top: 1px solid var(--line); border-radius: 0 0 calc(var(--radius) - 1px) calc(var(--radius) - 1px); }
.discovery-matrix { min-width: 820px; width: 100%; table-layout: fixed; }
.discovery-matrix th:first-child { width: 28%; }
.discovery-matrix th:nth-child(2) { width: 18%; }
.discovery-matrix th:nth-child(n+3) { width: 13.5%; }
.discovery-matrix th, .discovery-matrix td { vertical-align: top; overflow-wrap: anywhere; }
.discovery-matrix small { display: block; max-width: 240px; font-size: var(--type-caption); line-height: 1.65; margin-top: 4px; color: var(--secondary); font-weight: 400; overflow-wrap: anywhere; }
.discovery-matrix tr.selected { background: var(--accent-soft); }
.discovery-matrix tr.selected > th { box-shadow: inset 3px 0 var(--accent); }
.source-select { display: flex; align-items: center; gap: 9px; border: 0; background: none; padding: 0; text-align: left; color: var(--ink); font-weight: 700; font-size: 14px; cursor: pointer; overflow-wrap: anywhere; transition: color 150ms var(--ease-apple); }
.source-select:hover { color: var(--accent); }
.source-select .icon { width: 22px; height: 22px; color: var(--accent); flex: none; }
.coverage-cell { display: inline-block; max-width: 155px; padding: 4px 9px; background: var(--accent-soft); color: var(--accent); border-radius: 8px; font-size: var(--type-caption); line-height: 1.6; }
.coverage-cell.unknown { background: var(--surface-subtle); color: var(--secondary); }
.discovery-defs { margin: 0; padding: 9px 18px; font-size: var(--type-caption); }
.discovery-defs > div { display: grid; grid-template-columns: 75px minmax(0, 1fr); gap: 10px; padding: 12px 0; border-bottom: 1px solid var(--line); }
.discovery-defs > div:last-child { border: 0; }
.discovery-defs dt { color: var(--secondary); }
.discovery-defs dd { margin: 0; overflow-wrap: anywhere; font-variant-numeric: tabular-nums; }
.discovery-rail-actions { display: flex; gap: 8px; flex-wrap: wrap; padding: 4px 18px 18px; }
.discovery-rail-actions .button { font-size: var(--type-caption); }
.discovery-callout { margin: 16px; padding: 12px 14px; color: var(--secondary); background: color-mix(in srgb, var(--surface-subtle) 64%, var(--surface-solid)); border: 1px solid var(--line); border-radius: 12px; font-size: var(--type-caption); line-height: 1.7; max-width: 65ch; }
.discovery-spine { list-style: none; display: grid; gap: 18px; padding: 18px 20px; margin: 0; font-size: var(--type-caption); }
.discovery-spine li { padding-left: 22px; position: relative; }
.discovery-spine li::before { content: ""; width: 9px; height: 9px; background: var(--teal); border-radius: 50%; position: absolute; left: 0; top: 5px; box-shadow: 0 0 0 3px var(--teal-soft), 0 0 10px color-mix(in srgb, var(--teal) 50%, transparent); }
.discovery-spine li + li::after { content: ""; position: absolute; width: 1.5px; height: 28px; left: 3.75px; top: -23px; background: color-mix(in srgb, var(--teal) 35%, var(--line)); }
.discovery-run { padding: 18px; border-bottom: 1px solid var(--line); font-size: var(--type-caption); }
.discovery-run > div { display: flex; justify-content: space-between; gap: 15px; align-items: center; }
.discovery-run p { margin: 6px 0; color: var(--secondary); }
.run-coverage { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); margin: 15px 0; gap: 10px; }
.run-coverage > div { padding: 10px 12px; border: 1px solid var(--card-border); border-radius: 11px; background: color-mix(in srgb, var(--surface-subtle) 58%, var(--surface-solid)); box-shadow: var(--card-specular); transition: border-color 160ms var(--ease-apple); }
.run-coverage > div:hover { border-color: var(--spot-border); }
.run-coverage dt { color: var(--secondary); font-size: var(--type-caption); }
.run-coverage dd { margin: 4px 0 0; font-weight: 600; overflow-wrap: anywhere; }
.discovery-run details { margin-top: 10px; padding: 10px 14px; border: 1px solid var(--card-border); border-radius: 12px; background: color-mix(in srgb, var(--surface-subtle) 50%, var(--surface-solid)); box-shadow: var(--card-specular); transition: border-color 160ms var(--ease-apple); }
.discovery-run details:hover { border-color: var(--spot-border); }
.discovery-run details > summary { cursor: pointer; font-weight: 600; color: var(--accent); transition: color 150ms var(--ease-apple); }
.discovery-run details > summary:hover { color: var(--accent-hover); }
.discovery-run details[open] > summary { margin-bottom: 10px; padding-bottom: 8px; border-bottom: 1px solid var(--line); }
.discovery-run pre { white-space: pre-wrap; overflow-wrap: anywhere; }
.discovery-rule-layout { display: grid; grid-template-columns: 226px minmax(0, 1fr); min-height: 420px; }
#main-content .discovery-rule-filters { display: flex; flex-wrap: wrap; align-items: center; gap: 10px; }
#main-content .discovery-rule-filters input { width: auto; flex: 1 1 185px; min-width: 0; }
#main-content .discovery-rule-filters select { width: auto; max-width: 145px; }
.discovery-rule-list { max-height: clamp(360px, 56dvh, 770px); overflow-y: auto; scrollbar-width: thin; border-right: 1px solid var(--line); padding: 12px; display: grid; gap: 4px; align-content: start; }
.discovery-rule-list article { padding: 11px 12px; border: 1px solid transparent; border-radius: 11px; transition: background-color 150ms var(--ease-apple), border-color 150ms var(--ease-apple); }
.discovery-rule-list article:hover { background: var(--surface-subtle); }
.discovery-rule-list article.active { background: var(--accent-soft); border-color: color-mix(in srgb, var(--accent) 26%, transparent); box-shadow: inset 3px 0 var(--accent); }
.rule-select { display: grid; gap: 6px; text-align: left; font: inherit; border: 0; background: none; width: 100%; padding: 0; color: var(--ink); cursor: pointer; line-height: 1.65; }
.rule-select strong { font-size: 13px; }
.rule-select small, .rule-select span { font-size: var(--type-caption); color: var(--secondary); overflow-wrap: anywhere; }
.discovery-rule-list .actions { margin-top: 10px; gap: 6px; }
.discovery-rule-list .button { font-size: var(--type-caption); min-height: 32px; padding: 6px 10px; }
.discovery-rule-main { min-width: 0; }
.discovery-rule-editor { border: 0; background: transparent; padding: 22px; }
.discovery-rule-editor .discovery-fields { padding: 16px 0; }
.discovery-rule-editor h3, .discovery-rule-read h3 { font-size: var(--type-card-title); margin-bottom: 14px; }
.discovery-rule-read { padding: 22px; }
.discovery-rule-read dl { display: grid; gap: 16px; margin: 20px 0; }
.discovery-rule-read dt { font-size: var(--type-caption); color: var(--secondary); margin-bottom: 4px; }
.discovery-rule-read dd { margin: 0; font-size: var(--type-meta); line-height: 1.75; overflow-wrap: anywhere; white-space: pre-wrap; }
.discovery-rule-read p { font-size: var(--type-meta); line-height: 1.75; color: var(--secondary); max-width: 65ch; }
.discovery-token {
  background:
    linear-gradient(90deg, var(--warning), color-mix(in srgb, var(--accent) 40%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    radial-gradient(ellipse 65% 110% at 0% 0%, color-mix(in srgb, var(--warning) 10%, transparent), transparent 72%),
    var(--surface-solid);
  border: 1px solid color-mix(in srgb, var(--warning) 36%, var(--card-border));
  border-radius: 14px;
  box-shadow: var(--card-specular), var(--card-shadow);
  padding: 20px;
  display: grid;
  gap: 12px;
}
.discovery-token > div { display: flex; gap: 12px; align-items: center; }
.discovery-token input { max-width: 700px; }
.discovery-token p { font-size: var(--type-caption); color: var(--secondary); max-width: 65ch; }
.section-stack { display: grid; gap: 16px; }
.discovery-rotation-body dl { display: grid; grid-template-columns: max-content minmax(0, 1fr); gap: 8px 16px; margin: 16px 0; }
.discovery-rotation-body dt { color: var(--secondary); }
.discovery-rotation-body dd { margin: 0; overflow-wrap: anywhere; }

@media (max-width: 1400px) {
  .discovery-rule-layout { grid-template-columns: 185px minmax(0, 1fr); }
  .discovery-rule-editor { padding: 18px; }
  .discovery-rule-editor .discovery-fields { grid-template-columns: minmax(0, 1fr); }
}
@media (max-width: 1320px) {
  .discovery-workbench { grid-template-columns: minmax(0, 1fr) 280px; }
  .discovery-form-workbench { grid-template-columns: 160px minmax(0, 1fr) 250px; }
  .discovery-fields { gap: 14px; padding: 16px; }
}
@media (max-width: 1099px) {
  .discovery-workbench, .discovery-form-workbench { grid-template-columns: minmax(0, 1fr); }
  .discovery-workbench > .context-rail, .discovery-steps { position: static; max-height: none; overflow: visible; }
}
@media (max-width: 767px) {
  .discovery-fields, .discovery-rule-layout, .run-coverage { grid-template-columns: minmax(0, 1fr); }
  .discovery-rule-list { max-height: 250px; border-right: 0; border-bottom: 1px solid var(--line); }
  .discovery-tabs { margin: 10px 14px 0; }
}
</style>
