<script setup lang="ts">
import NetworkReference from './NetworkReference.vue'
import ResultReference from './ResultReference.vue'
import { activityFacts } from './activity-declaration'
import { marketName, type MarketCatalog } from './market-review'
import PaginationBar from './PaginationBar.vue'
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { ApiError, describeError, downloadFile, formatDate, request, workspacePath, type Workspace } from './api'
import { networkHistoryQuery, networkRecordId, validNetworkSearch, networkBindingResult, networkChangeResult, type NetworkBinding, type NetworkChange, type NetworkHistoryFilters, type NetworkHistoryKind, type NetworkHistoryPage, type NetworkSnapshot } from './security-network'

const props = defineProps<{ workspace:Workspace; tab:'network'|'changes'|'snapshots' }>()
const emit = defineEmits<{ sessionExpired:[]; changed:[]; selectTab:[tab:'network'|'changes'|'snapshots'] }>()
const base = workspacePath(props.workspace.slug)+'/security-platform'
const home = '#/'+encodeURIComponent(props.workspace.slug)
const lifetime = new AbortController()
const canWrite = computed(()=>['owner','operator'].includes(props.workspace.role))
const canReview = computed(()=>['owner','reviewer'].includes(props.workspace.role))
const kind = computed<NetworkHistoryKind>(()=>props.tab==='network'?'network-bindings':props.tab==='changes'?'network-changes':'snapshots')
type Row = NetworkBinding | NetworkChange | NetworkSnapshot
interface PageState { data?:NetworkHistoryPage<Row>; cursor:string; history:string[]; applied:NetworkHistoryFilters; loading:boolean; error:string; sequence:number }
const emptyFilters = ():NetworkHistoryFilters=>({q:'',status:'',bindingId:'',createdFrom:'',createdTo:''})
const newPage = ():PageState=>({cursor:'',history:[],applied:emptyFilters(),loading:false,error:'',sequence:0})
const pages = reactive<Record<NetworkHistoryKind,PageState>>({'network-bindings':newPage(),'network-changes':newPage(),snapshots:newPage()})
const filters = reactive<Record<NetworkHistoryKind,NetworkHistoryFilters>>({'network-bindings':emptyFilters(),'network-changes':emptyFilters(),snapshots:emptyFilters()})
const current = computed(()=>pages[kind.value])
const bindings = computed(()=>(pages['network-bindings'].data?.items || []) as NetworkBinding[])
const changes = computed(()=>(pages['network-changes'].data?.items || []) as NetworkChange[])
const snapshots = computed(()=>(pages.snapshots.data?.items || []) as NetworkSnapshot[])
const statusLine = ref<HTMLElement>()
const busy = ref(''), error = ref(''), feedback = ref(''), bindingLookup = ref(''), lookupBusy = ref(false)
watch([error,feedback], async ([problem, result]) => {
  if (!problem && !result) return
  await nextTick()
  const top = statusLine.value?.getBoundingClientRect().top
  if (top !== undefined && (top < 68 || top > window.innerHeight - 80)) statusLine.value?.scrollIntoView({block:'center'})
})
const selectedBinding = ref<NetworkBinding>(), bindingForm = ref<HTMLFormElement>()
const blankBinding = ()=>({id:0,revision:0,site:'',circuit:'',vrf:'',applicationRef:'',assetIds:'',activityIds:'',region:'',receiver:'',purpose:'',evidenceRef:''})
const bindingDraft = reactive(blankBinding())
const editing = ref<NetworkBinding>()
const changeDraft = reactive({proposedRegion:'',proposedApplicationRef:''})
const reviewConfirmed = reactive<Record<number,boolean>>({})
const confirmed = ref(false)
const regions = ref<Record<string,string>>({})
const regionsLoading = ref(false)
const regionsError = ref(false)
async function loadRegions() {
  if (regionsLoading.value || Object.keys(regions.value).length || !canWrite.value) return
  regionsLoading.value = true
  regionsError.value = false
  try {
    const result = await request<MarketCatalog>(workspacePath(props.workspace.slug) + '/ai-security/markets', {signal:lifetime.signal})
    const codes = result.markets.map(m => m.code).filter(code => /^[A-Z]{2}$/.test(code))
    regions.value = Object.fromEntries(codes.sort().map(code => [code, code + ' · ' + marketName(code)]))
  } catch (cause) {
    if (!lifetime.signal.aborted) {
      regionsError.value = true
      error.value = message(cause)
    }
  } finally { regionsLoading.value = false }
}
function clearBinding() {
  editing.value = undefined
  Object.assign(bindingDraft, blankBinding())
}
watch([changeDraft, selectedBinding], () => { confirmed.value = false }, {deep:true,flush:'sync'})
watch(kind, value => {
  if (value !== 'snapshots') void loadRegions()
}, {immediate:true})
const changeLabels:Record<string,string> = {pending_review:'待独立复核',accepted:'已接受',rejected:'已拒绝'}
let lookupSequence = 0
function message(cause:unknown):string {
  if (cause instanceof ApiError && cause.status===401) emit('sessionExpired')
  return cause instanceof ApiError && cause.status===409?'记录版本已变化，请刷新并核对最新记录；输入草稿已保留。':describeError(cause)
}
async function load(targetKind=kind.value, cursor='', values={...pages[targetKind].applied}, history:string[]=[]) {
  const state = pages[targetKind], sequence = ++state.sequence
  state.loading=true; state.error=''
  let path:string
  try {
    if (targetKind === 'network-bindings' && !validNetworkSearch(values.q.trim())) {
      throw new Error('请输入两位地域代码或以 ~ 开头的工作区引用，至少包含 5 位引用字符。')
    }
    path=networkHistoryQuery(targetKind,values,cursor)
  }
  catch(cause) { state.error=cause instanceof Error?cause.message:'请核对筛选条件。';state.loading=false;return }
  try {
    const result = await request<NetworkHistoryPage<Row>>(base+path,{signal:lifetime.signal})
    if (lifetime.signal.aborted || state.sequence!==sequence) return
    state.data={...result,items:result.items || []}; state.cursor=cursor; state.history=history; state.applied={...values}
  } catch (cause) { if (!lifetime.signal.aborted && state.sequence===sequence) state.error=message(cause) }
  finally { if (state.sequence===sequence) state.loading=false }
}
function refresh(){void load(kind.value,'',{...current.value.applied})}
function previous(){const state=current.value;void load(kind.value,state.history.at(-1) || '',{...state.applied},state.history.slice(0,-1))}
function next(){const state=current.value;if(state.data?.nextCursor)void load(kind.value,state.data.nextCursor,{...state.applied},[...state.history,state.cursor])}
async function mutate(action:string,path:string,payload:unknown,success:string,targetKind:NetworkHistoryKind) {
  if (busy.value) return false
  busy.value=action; error.value=''; feedback.value=''
  try {
    await request(base+path,{method:'POST',body:JSON.stringify(payload),signal:lifetime.signal})
    feedback.value=success
    await load(targetKind,'',{...pages[targetKind].applied})
    emit('changed')
    return true
  } catch(cause) { if(!lifetime.signal.aborted)error.value=message(cause);return false }
  finally { busy.value='' }
}
async function saveBinding() {
  if (!canWrite.value || busy.value) return
  try {
    const payload = networkBindingResult(bindingDraft,editing.value)
    if (!payload) { error.value = '请核对站点与线路代号、登记用途及依据引用。'; return }
    const success = await mutate('binding','/network-bindings',payload,'网络关联已保存，实际执行情况请结合客户侧证据核对。','network-bindings')
    if (success) {
      if (selectedBinding.value?.id === bindingDraft.id) selectedBinding.value = undefined
      clearBinding()
    }
  } catch(cause) {error.value=cause instanceof Error?cause.message:'请核对资产和活动编号。'}
}
async function editBinding(item:NetworkBinding) {
  if (busy.value) return
  editing.value = item
  Object.assign(bindingDraft,{id:item.id,revision:item.revision,site:item.site,circuit:item.circuit,vrf:item.vrf,applicationRef:item.applicationRef,region:item.region,receiver:item.receiver,purpose:item.purpose,evidenceRef:item.evidenceRef,assetIds:(item.assetIds || []).join(', '),activityIds:(item.activityIds || []).join(', ')})
  await nextTick()
  bindingForm.value?.scrollIntoView({block:'start',behavior:window.matchMedia('(prefers-reduced-motion: reduce)').matches?'auto':'smooth'})
  bindingForm.value?.querySelector<HTMLElement>('select, input')?.focus({preventScroll:true})
}
function selectForChange(item:NetworkBinding) {
  if (busy.value || lookupBusy.value) return
  bindingLookup.value=String(item.id);selectedBinding.value=item
  changeDraft.proposedRegion=item.region;changeDraft.proposedApplicationRef=item.applicationRef
  emit('selectTab','changes')
}
async function lookupBinding() {
  if (lookupBusy.value || busy.value) return
  const sequence=++lookupSequence, value=bindingLookup.value.trim()
  error.value=''; selectedBinding.value=undefined
  let id:number
  try {id=networkRecordId(value)}
  catch(cause) {error.value=cause instanceof Error?cause.message:'请核对关联编号。';return}
  try {
    lookupBusy.value=true
    const result=await request<NetworkBinding>(base+'/network-bindings/'+id,{signal:lifetime.signal})
    if(lifetime.signal.aborted || sequence!==lookupSequence || bindingLookup.value.trim()!==value)return
    if (result.id !== id || !Number.isSafeInteger(result.revision) || result.revision < 1) {
      error.value = '返回的关联编号或版本不一致，请重新读取。'
      return
    }
    selectedBinding.value=result
    changeDraft.proposedRegion=result.region;changeDraft.proposedApplicationRef=result.applicationRef
  } catch(cause) {if(!lifetime.signal.aborted && sequence===lookupSequence)error.value=message(cause)}
  finally {if(sequence===lookupSequence)lookupBusy.value=false}
}
async function createChange() {
  if (!canWrite.value || !selectedBinding.value || lookupBusy.value || busy.value) return
  const payload = networkChangeResult(selectedBinding.value, changeDraft)
  if (!payload || !confirmed.value) { error.value = '请核对拟采用的地域和应用代号，并确认影响范围。'; return }
  confirmed.value = false
  await mutate('change','/network-changes',payload,'变更影响已冻结，等待独立复核。','network-changes')
}
async function review(item:NetworkChange,decision:'accepted'|'rejected') {
  if (!canReview.value || busy.value || item.submittedByCurrentUser || item.status !== 'pending_review' || !reviewConfirmed[item.id]) return
  delete reviewConfirmed[item.id]
  await mutate('review-'+item.id,'/network-changes/'+item.id+'/review',{decision, note:decision},'独立复核已记录。实际执行结果请在客户侧核验。','network-changes')
}
async function download(path:string,name:string) {
  if (busy.value || current.value.loading) return
  busy.value='download';error.value=''
  try {await downloadFile(base+path,name,lifetime.signal)}
  catch(cause) {if(!lifetime.signal.aborted)error.value=message(cause)}
  finally {busy.value=''}
}
watch(bindingLookup,()=>{lookupSequence++;lookupBusy.value=false;selectedBinding.value=undefined},{flush:'sync'})
watch(kind,value=>{error.value='';feedback.value='';if(!pages[value].data && !pages[value].loading)void load(value)},{immediate:true})
onBeforeUnmount(()=>{lifetime.abort();lookupSequence++;for(const state of Object.values(pages))state.sequence++})
</script>

<template>
  <div class="security-network" :aria-busy="current.loading || !!busy">
    <p v-if="error || feedback" ref="statusLine" class="message" :class="error ? 'message-error' : 'message-success'" :role="error ? 'alert' : 'status'">{{ error || feedback }}</p>
    <button v-if="regionsError && tab !== 'snapshots'" type="button" class="button button-secondary" :disabled="regionsLoading" @click="loadRegions">重新读取地域目录</button>
    <section class="panel">
      <div class="ai-security-heading"><div><h2>{{ tab==='network'?'站点、线路与业务关联':tab==='changes'?'变更影响与独立复核记录':'冻结证据与历史导出' }}</h2><p>{{ tab==='network'?'可用两位地域代码或已签发的引用查询站点、线路与应用。':tab==='changes'?'按关联与复核状态追踪历史影响，复核不代表线路配置已执行。':'按冻结时间查询历史快照，导出保留原始范围、发现和覆盖缺口。' }}</p></div><div class="page-actions"><button class="button button-secondary" :disabled="current.loading || !!busy" @click="refresh">刷新当前范围</button><button v-if="tab==='snapshots' && canWrite" class="button button-primary" :disabled="current.loading || !!busy" @click="mutate('snapshot','/snapshots',{},'当前汇总已冻结，快照继续保留原有覆盖范围。','snapshots')">{{ busy==='snapshot'?'正在冻结…':'冻结当前汇总' }}</button></div></div>
      <form class="filter-bar network-filters" @submit.prevent="load(kind,'',{...filters[kind]})">
        <label v-if="tab==='network'" class="field">搜索业务关联<input v-model.trim="filters['network-bindings'].q" maxlength="39" autocomplete="off" placeholder="例如 CN 或 ~ 开头的引用"></label>
        <template v-else-if="tab==='changes'"><label class="field">关联编号<input v-model.trim="filters['network-changes'].bindingId" class="mono" inputmode="numeric" pattern="[1-9][0-9]*" autocomplete="off" placeholder="全部关联"></label><label class="field">复核状态<select v-model="filters['network-changes'].status"><option value="">全部状态</option><option v-for="(label,status) in changeLabels" :key="status" :value="status">{{ label }}</option></select></label></template>
        <template v-else><label class="field">冻结时间自（含）<input v-model="filters.snapshots.createdFrom" type="datetime-local" step="1"></label><label class="field">冻结时间至（不含）<input v-model="filters.snapshots.createdTo" type="datetime-local" step="1"></label></template>
        <button class="button button-primary" :disabled="current.loading || !!busy">{{ current.loading?'正在查询…':'查询历史' }}</button>
      </form>
      <p v-if="tab==='snapshots'" class="network-caption">时间按浏览器本机时区输入，提交时转换为带时区的时间。</p>
      <div v-if="current.error" class="message message-error" role="alert"><p>{{ current.error }}{{ current.data?' 下方保留上次成功读取的结果，筛选条件未替换。':'' }}</p><button type="button" class="button button-secondary" :disabled="current.loading" @click="load(kind,current.cursor,{...current.applied},[...current.history])">重试当前页</button></div>
      <p v-if="current.loading && !current.data" class="empty-state" role="status">正在读取{{ tab==='network'?'业务关联':tab==='changes'?'变更影响':'冻结快照' }}…</p>
      <template v-if="current.data">
        <div class="scope-strip" role="status"><span>第 {{ (current.history.length+1).toLocaleString('zh-CN') }} 页 · 本页 {{ current.data.items.length.toLocaleString('zh-CN') }} 条</span><span>读取于 {{ formatDate(current.data.generatedAt) }}</span><span v-if="current.applied.q">搜索：{{ current.applied.q }}</span><span v-if="current.applied.status">状态：{{ changeLabels[current.applied.status] }}</span><span v-if="current.applied.bindingId">关联 #{{ current.applied.bindingId }}</span><span v-if="current.applied.createdFrom">自 {{ formatDate(current.applied.createdFrom) }}（含）</span><span v-if="current.applied.createdTo">至 {{ formatDate(current.applied.createdTo) }}（不含）</span></div>
        <div v-if="tab==='network' && bindings.length" class="table-scroll" role="region" aria-label="网络业务关联台账" tabindex="0"><table class="data-table network-bindings-table"><thead><tr><th scope="col">站点与线路</th><th scope="col">应用与数据范围</th><th scope="col">地域与接收方</th><th scope="col">登记依据</th><th scope="col" class="table-actions">操作</th></tr></thead><tbody><tr v-for="item in bindings" :key="item.id" :class="{ 'is-selected': bindingDraft.id === item.id || selectedBinding?.id === item.id }"><th scope="row">关联 #{{ item.id }}<span class="table-secondary">站点 <ResultReference label="站点" :value="item.site" /></span><span class="table-secondary">线路 <ResultReference label="线路" :value="item.circuit" /></span><span class="table-secondary" :class="{ mono: Boolean(item.vrf) }"><ResultReference v-if="item.vrf" label="隔离域" :value="item.vrf" /><template v-else>未填 VRF</template></span></th><td><span :class="{ mono: Boolean(item.applicationRef) }"><ResultReference v-if="item.applicationRef" label="应用" :value="item.applicationRef" /><template v-else>未填应用</template></span><span class="table-secondary">资产 {{ (item.assetIds || []).join('、') || '未关联' }} · 活动 {{ (item.activityIds || []).join('、') || '未关联' }}</span></td><td>{{ item.region || '未确认地域' }}<span class="table-secondary"><ResultReference v-if="item.receiver" label="接收方" :value="item.receiver" /><template v-else>未确认接收方</template></span></td><td>人工登记 · 修订 {{ item.revision }}<span class="table-secondary mono"><ResultReference label="登记依据" :value="item.evidenceRef" /></span><span class="table-secondary">{{ formatDate(item.updatedAt) }}</span></td><td class="table-actions"><div v-if="canWrite" class="network-row-actions"><button class="button button-secondary" :disabled="!!busy" @click="editBinding(item)">编辑关联</button><button class="button button-secondary" :disabled="!!busy || lookupBusy" @click="selectForChange(item)">复核此关联变更</button></div><span v-else class="table-secondary">只读</span></td></tr></tbody></table></div>
        <template v-if="tab==='changes'"><article v-for="item in changes" :key="item.id" class="network-change"><header><h3>变更 #{{ item.id }} <span class="badge" :class="item.status==='accepted'?'status-verified':item.status==='rejected'?'status-critical':'status-in_review'">{{ changeLabels[item.status] || item.status }}</span></h3><p class="network-refs">关联 #{{ item.bindingId }}<template v-if="item.binding"> · 站点 <ResultReference label="站点" :value="item.binding.site" /> 线路 <ResultReference label="线路" :value="item.binding.circuit" /></template></p></header><dl class="ai-security-facts"><div><dt>冻结关联</dt><dd>#{{ item.bindingId }} · 修订 {{ item.bindingRevision }}</dd></div><div><dt>地域变更</dt><dd class="network-refs"><ResultReference label="原地域" :value="item.binding?.region || '原地域未填'" /> → <ResultReference label="拟采用地域" :value="item.proposedRegion || '未填写'" /></dd></div><div><dt>应用变更</dt><dd class="network-refs"><ResultReference label="原应用" :value="item.binding?.applicationRef || '原应用未填'" /> → <ResultReference label="拟采用应用" :value="item.proposedApplicationRef || '未填写'" /></dd></div><div><dt>提交人及时间</dt><dd>#{{ item.createdBy }} · {{ formatDate(item.createdAt) }}</dd></div><div><dt>受影响资产</dt><dd>{{ (item.affectedAssetIds || []).join('、') || '未关联' }}</dd></div><div><dt>受影响活动</dt><dd>{{ (item.affectedActivityIds || []).join('、') || '未关联' }}</dd></div></dl><p class="network-reason">{{ item.reason }}</p><ul v-if="item.warnings?.length" class="network-warnings"><li v-for="warning in item.warnings" :key="warning">{{ warning }}</li></ul><form v-if="item.status==='pending_review' && canReview && !item.submittedByCurrentUser" @submit.prevent="review(item,'accepted')"><label class="network-confirm"><input type="checkbox" v-model="reviewConfirmed[item.id]" :disabled="!!busy" required>我已独立核对变更范围和登记依据。</label><div class="ai-security-actions"><button class="button button-primary" :disabled="!!busy || !reviewConfirmed[item.id]">接受并记录复核</button><button class="button button-secondary" type="button" :disabled="!!busy || !reviewConfirmed[item.id]" @click="review(item,'rejected')">拒绝并记录复核</button></div></form><p v-else-if="item.reviewedAt" class="table-secondary">复核人 #{{ item.reviewer }} · {{ formatDate(item.reviewedAt) }}</p><p v-else class="table-secondary">等待独立复核，提交人不能复核自己的变更。</p></article></template>
        <div v-if="tab==='snapshots' && snapshots.length" class="table-scroll" role="region" aria-label="冻结快照历史" tabindex="0"><table class="data-table network-snapshots-table"><thead><tr><th scope="col">快照</th><th scope="col" class="table-date">冻结时间</th><th scope="col" class="table-number">发现数</th><th scope="col">摘要</th><th scope="col" class="table-actions">原始内容</th></tr></thead><tbody><tr v-for="item in snapshots" :key="item.id"><th scope="row" class="mono">#{{ item.id }}</th><td class="table-date">{{ formatDate(item.createdAt) }}</td><td class="table-number">{{ (item.findingsCount ?? 0).toLocaleString('zh-CN') }}</td><td class="mono">{{ item.digest }}</td><td class="table-actions"><button class="button button-secondary" :disabled="!!busy || current.loading" @click="download('/snapshots/'+item.id,'scarlet-security-snapshot-'+item.id+'.json')">下载此快照</button></td></tr></tbody></table></div>
        <div v-if="!current.data.items.length" class="empty-state"><h3>当前范围没有{{ tab==='network'?'业务关联':tab==='changes'?'变更影响记录':'冻结快照' }}</h3><p>{{ tab==='network'?'可调整搜索词，或在下方登记一条有明确依据的关联。':tab==='changes'?'可调整筛选条件，或在下方选择关联生成变更影响。':'可调整时间范围，或冻结当前有界汇总。' }}</p></div>
        <PaginationBar v-if="current.data.items.length || current.history.length" label="网络安全记录分页" previous-label="较新一页" next-label="较早一页"
          :previous-disabled="current.loading || !!busy || !current.history.length"
          :next-disabled="current.loading || !!busy || !current.data.hasMore || !current.data.nextCursor"
          @previous="previous" @next="next">
          <strong>第 {{ (current.history.length+1).toLocaleString('zh-CN') }} 页</strong><template v-if="current.data.coverage"> · {{ current.data.coverage }}</template>
          <span class="table-secondary">{{ current.data.hasMore?'仍有较早记录可继续查询。':'已到当前筛选范围的最早记录。' }} 刷新范围后纳入新增记录，后续页可能反映已更新的登记事实。</span>
          <template #actions><button type="button" class="button button-secondary" :disabled="current.loading || !!busy || !!current.error" @click="download(networkHistoryQuery(kind,current.applied,current.cursor),'scarlet-'+kind+'-page.json')">导出本页</button></template>
        </PaginationBar>
      </template>
    </section>

    <form v-if="tab==='network' && canWrite" ref="bindingForm" class="panel" @submit.prevent="saveBinding"><div class="ai-security-heading"><div><h2>{{ bindingDraft.id?'编辑业务关联 #'+bindingDraft.id:'登记网络业务关联' }}</h2><p>填写客户侧代号或在本机生成。请在客户侧保存代号与实际对象的对应关系，平台仅返回工作区引用。</p></div></div><div class="ai-security-body"><fieldset class="ai-security-fields" :disabled="!!busy">
        <NetworkReference v-model="bindingDraft.site" label="站点" :original="editing?.site" required generate />
        <NetworkReference v-model="bindingDraft.circuit" label="线路" :original="editing?.circuit" required generate />
        <NetworkReference v-model="bindingDraft.vrf" label="VRF / 隔离域" :original="editing?.vrf" generate />
        <NetworkReference v-model="bindingDraft.applicationRef" label="应用" :original="editing?.applicationRef" generate />
        <label class="field">资产编号（可选）<input v-model="bindingDraft.assetIds" class="mono" spellcheck="false" autocomplete="off" placeholder="最多 100 个编号，用逗号分隔"></label>
        <label class="field">处理活动编号（可选）<input v-model="bindingDraft.activityIds" class="mono" spellcheck="false" autocomplete="off" placeholder="最多 100 个编号，用逗号分隔"></label>
        <NetworkReference v-model="bindingDraft.region" label="处理地域" :choices="regions" :original="editing?.region" />
        <NetworkReference v-model="bindingDraft.receiver" label="接收方" :choices="activityFacts.recipient" :original="editing?.receiver" />
        <NetworkReference v-model="bindingDraft.purpose" label="业务用途" :choices="activityFacts.purpose" :original="editing?.purpose" required />
        <NetworkReference v-model="bindingDraft.evidenceRef" label="依据引用" :original="editing?.evidenceRef" required evidence />
        <p class="field-wide field-hint">依据仅填客户侧代号或 64 位小写 SHA-256 摘要。实际处理地域需要业务证据，线路所在地区仅供参考。</p>
      </fieldset><div class="ai-security-actions"><button class="button button-primary" :disabled="!!busy">{{ busy==='binding'?'正在保存…':'保存人工登记' }}</button><button v-if="bindingDraft.id" class="button button-secondary" type="button" :disabled="!!busy" @click="clearBinding">取消编辑</button></div></div></form>
    <section v-if="tab==='changes' && canWrite" class="panel"><div class="ai-security-heading"><div><h2>生成连接变更的数据影响</h2><p>采用当前关联版本，冻结受影响资产、活动和待确认事项。</p></div><button class="button button-secondary" :disabled="!!busy" @click="emit('selectTab','network')">搜索业务关联</button></div><div class="ai-security-body"><form class="network-binding-lookup" @submit.prevent="lookupBinding"><label class="field">业务关联编号<input v-model.trim="bindingLookup" class="mono" required inputmode="numeric" pattern="[1-9][0-9]*" spellcheck="false" autocomplete="off" :disabled="!!busy" placeholder="输入台账中的编号"></label><button class="button button-secondary" :disabled="lookupBusy || !!busy">{{ lookupBusy?'正在核对…':'读取当前关联' }}</button></form><div v-if="selectedBinding" class="network-selected" role="status"><strong>业务关联 #{{ selectedBinding.id }} · 修订 {{ selectedBinding.revision }}</strong>
        <p>{{ (selectedBinding.assetIds || []).length }} 项资产 · {{ (selectedBinding.activityIds || []).length }} 项处理活动</p>
        <p class="network-refs">站点 <ResultReference label="站点" :value="selectedBinding.site" /> 线路 <ResultReference label="线路" :value="selectedBinding.circuit" /></p><p class="network-refs">当前应用 <ResultReference label="当前应用" :value="selectedBinding.applicationRef || '未填应用'" /> 当前地域 <ResultReference label="当前地域" :value="selectedBinding.region || '未确认地域'" /></p><p class="table-secondary network-refs">依据 <ResultReference label="依据" :value="selectedBinding.evidenceRef" /> 更新于 {{ formatDate(selectedBinding.updatedAt) }}</p></div><form @submit.prevent="createChange"><fieldset class="ai-security-fields" :disabled="!!busy || lookupBusy || !selectedBinding">
        <NetworkReference v-model="changeDraft.proposedRegion" label="拟采用地域" :choices="regions" :original="selectedBinding?.region" required />
        <NetworkReference v-model="changeDraft.proposedApplicationRef" label="拟采用应用" :original="selectedBinding?.applicationRef" required />
        <label class="field-wide network-confirm">
          <input v-model="confirmed" type="checkbox" required>
          我已核对资产、活动和拟采用的范围，确认生成影响清单。
        </label>
      </fieldset><div class="ai-security-actions"><button class="button button-primary" :disabled="!!busy || lookupBusy || !selectedBinding || !confirmed">{{ busy==='change'?'正在生成…':'生成影响清单' }}</button><a :href="home+'/ai-security'">核对 AI 数据与工具策略</a></div><p class="table-secondary">本操作不修改设备或选路。关联版本变化时，请重新读取并核对影响范围。</p></form></div></section>
    <section v-if="tab==='snapshots'" class="panel ai-security-body"><h3>导出当前汇总与冻结历史</h3><p>当前汇总保留概览的有界预览。完整网络台账请在对应页逐页查询、导出；完整资产风险请进入“数据风险与证据”。快照下载保留冻结时的覆盖范围。</p><button class="button button-secondary" :disabled="!!busy || current.loading" @click="download('/export','scarlet-security-platform-preview.json')">导出当前有界汇总</button></section>
  </div>
</template>

<style scoped>
.network-confirm, .network-refs { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; line-height: 1.6; }
.network-confirm { flex-wrap: nowrap; cursor: pointer; font-size: 14px; min-height: 40px; }
.network-confirm input { width: 17px; height: 17px; margin: 0; flex: none; accent-color: var(--accent); }
.security-network form.panel { scroll-margin-top: 80px; }
.security-network { display:grid; gap:16px; min-width:0; }
.security-network>.message { margin:0; }
.network-filters { align-items:end; }
.network-filters .field { flex:1 1 220px; min-width:0; margin:0; }
.network-filters input,.network-filters select { width:100%; }
.network-filters .button, .network-binding-lookup .button { min-height:var(--control-height, 38px); }
.network-caption { margin:0; padding:0 20px 12px; color:var(--secondary); font-size:13px; }
.security-network .data-table { min-width:760px; table-layout:fixed; }
.network-bindings-table thead th:nth-child(1) { width:20%; }
.network-bindings-table thead th:nth-child(2) { width:22%; }
.network-bindings-table thead th:nth-child(3) { width:18%; }
.network-bindings-table thead th:nth-child(4) { width:20%; }
.network-bindings-table thead th:nth-child(5) { width:20%; }
.network-snapshots-table thead th:nth-child(1) { width:11%; }
.network-snapshots-table thead th:nth-child(2) { width:21%; }
.network-snapshots-table thead th:nth-child(3) { width:12%; }
.network-snapshots-table thead th:nth-child(4) { width:36%; }
.network-snapshots-table thead th:nth-child(5) { width:20%; }
.security-network :is(th,td) { vertical-align:top; overflow-wrap:anywhere; }
.network-row-actions { display:flex; flex-wrap:wrap; justify-content:flex-end; gap:8px; }
.network-change { padding: 22px 20px; border-top: 1px solid var(--line); overflow-wrap: anywhere; transition: background-color 160ms var(--ease-apple); }
.network-change:hover { background: color-mix(in srgb, var(--surface-subtle) 40%, transparent); }
.network-change header { margin-bottom: 16px; }
.network-change h3 { margin: 0 0 8px; display: flex; flex-wrap: wrap; align-items: center; gap: 10px; }
.network-change header p, .network-reason { margin: 0 0 16px; }
.network-reason { white-space: pre-wrap; }
.network-warnings { padding-inline-start: 20px; color: var(--state-warn); line-height: 1.7; }
.network-binding-lookup { display: flex; flex-wrap: wrap; gap: 12px; align-items: end; margin-bottom: 20px; }
.network-binding-lookup .field { flex: 1 1 220px; margin: 0; }
.network-selected {
  padding: 16px 18px;
  margin-bottom: 20px;
  border: 1px solid var(--card-border);
  border-left: 3px solid var(--accent);
  border-radius: 13px;
  background: color-mix(in srgb, var(--surface-subtle) 70%, var(--surface-solid));
  box-shadow: var(--card-specular);
  overflow-wrap: anywhere;
}
.network-selected p { margin: 8px 0 0; }
@media (max-width: 640px) {
  .network-filters { display: grid; grid-template-columns: minmax(0, 1fr); }
}
</style>
