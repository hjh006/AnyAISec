<script setup lang="ts">
import { computed, ref, shallowRef } from 'vue'
import { formatDate, InputError, type Workspace } from './api'
import { useWorkspaceTask } from './useWorkspaceTask'
import { dataChannelLabels, dataEndpointStageLabels, dataEnforcementLabels } from './data-security'
import { transferStates, validTransfers, type TransferPage } from './transfer-review'
const props=defineProps<{workspace:Workspace; event?:number}>()
const emit=defineEmits<{sessionExpired:[]}>()
const {read,send,run,error,notice,busy}=useWorkspaceTask(props.workspace,()=>emit('sessionExpired'))
const path='/data-security/transfers'
const page=shallowRef<TransferPage>()
const keyRef=ref('')
const days=ref(30)
const sources=ref<number[]>([])
const revoke=ref(0)
const filter=ref('')
const cursor=ref('')
const limit=ref(6)
const trails=computed(()=>page.value?.trails.filter(t=>!filter.value || t.status===filter.value)??[])
const canCreate=computed(()=>!busy.value && /^td1_[a-f0-9]{64}$/.test(keyRef.value) && sources.value.length>0 && sources.value.length<=32 &&
  Number.isInteger(days.value) && days.value>=1 && days.value<=90)
function reload(input?:Record<string,unknown>) {
  const id=props.event ?? Number(cursor.value)
  if (!Number.isSafeInteger(id) || id<0) return
  void run(async()=>{
    revoke.value=0
    page.value=undefined
    if(input) {
      await send(path+'/domains',input)
      keyRef.value=''
      sources.value=[]
    }
    const result=await read<TransferPage>(path+(id?'?event='+id:''))
    if (!validTransfers(result,id)) throw new InputError('传输记录不完整或与所选事件不符。')
    page.value=result
    limit.value=6
    filter.value=''
  },input?'登记状态已更新。':'')
}
function toggle(e:Event) {
  if((e.target as HTMLDetailsElement).open&&!page.value) reload()
}
</script>

<template>
  <details class="transfer-review" :class="{panel:!event}" :aria-busy="busy" @toggle="toggle">
    <summary>{{ event ? '核对关联事件 #'+event : '跨通道传输核对与来源登记' }}</summary>
    <p class="field-hint">仅核对登记范围内同一次传输的内容引用。来源报告的阻断和受控提交分别统计，无法据此确认接收方取得数据。</p>
    <form class="page-actions" @submit.prevent="reload()">
      <input v-if="!event" v-model.trim="cursor" inputmode="numeric" pattern="[1-9][0-9]{0,14}" aria-label="按事件编号查询" placeholder="事件编号，留空查看近期" :disabled="busy" />
      <button type="submit" class="table-link" :disabled="busy">重新核对</button>
      <button v-if="!event && cursor" type="button" class="table-link" :disabled="busy" @click="cursor='';reload()">返回近期</button>
    </form>
    <p v-if="error" role="alert" class="message message-error">{{ error }}</p>
    <p v-if="notice" role="status">{{ notice }}</p>
    <template v-if="page">
      <details v-if="!event && !cursor">
        <summary>已登记的来源范围（{{ page.domains.length }}）</summary>
        <p class="field-hint">来源和登记者需持续有效。只登记客户侧生成的密钥引用，请勿输入密钥本身。</p>
        <form v-if="workspace.role==='owner' && page.sources.length" class="enrol" @submit.prevent="canCreate && reload({action:'register',keyRef,sources,days})">
          <label>客户侧 transfer_domain 输出的 keyRef
            <input v-model.trim="keyRef" type="text" required autocomplete="off" maxlength="68" pattern="td1_[a-f0-9]{64}" :disabled="busy" placeholder="td1_ 开头，仅填写登记引用" />
          </label>
          <label>有效天数<input v-model.number="days" type="number" min="1" max="90" required :disabled="busy" /></label>
          <fieldset>
            <legend>授权来源，最多 32 个</legend>
            <label v-for="id in page.sources" :key="id"><input v-model="sources" type="checkbox" :value="id" :disabled="busy || sources.length>=32 && !sources.includes(id)" /> 来源 #{{ id }}</label>
          </fieldset>
          <button class="button button-secondary" type="submit" :disabled="!canCreate">登记关联范围</button>
        </form>
        <p v-else-if="!page.sources.length" class="field-hint">尚无有效安全事件来源。</p>
        <article v-for="d in page.domains" :key="d.id">
          <strong>#{{ d.id }} · {{ d.current ? '登记有效' : d.revokedAt ? '已撤销' : '到期或登记者失效' }}</strong>
          <p>来源 {{ d.sources.join('、') }} · 登记者 #{{ d.actorId }} · 截至 {{ formatDate(d.expiresAt,true) }}</p>
          <p class="field-hint">引用 {{ d.keyRef }}</p>
          <p v-if="d.sources.some(s=> !page?.sources.includes(s))" class="field-hint">部分来源已失效，涉及这些来源的记录仅供历史核查。</p>
          <button v-if="workspace.role==='owner' && !d.revokedAt" class="table-link" type="button" :disabled="busy" @click="revoke===d.id ? reload({action:'revoke',id:d.id,keyRef:d.keyRef}) : revoke=d.id">{{ revoke===d.id ? '确认停止此范围的新关联' : '撤销登记' }}</button>
          <button v-if="revoke===d.id" type="button" class="table-link" @click="revoke=0">取消</button>
        </article>
      </details>
      <p v-if="!event && !cursor" class="field-hint">近 24 小时最多取 1,000 条事件、50 组记录，每组最多核对 64 步。只将时间跨度不超过 30 分钟的完整样本列为关联。</p>
      <p v-if="page.truncated" class="message message-warning">记录达到上限，可按事件编号核对具体传输。</p>
      <select v-if="!event && page.trails.length" v-model="filter" aria-label="按关联状态筛选">
        <option value="">所有状态</option>
        <option v-for="(label,key) in transferStates" :key="key" :value="key">{{ label }}</option>
      </select>
      <p v-if="!trails.length" class="field-hint">当前范围内没有匹配的传输记录。</p>
      <article v-for="t in trails.slice(0,limit)" :key="t.anchor">
        <strong>{{ transferStates[t.status] }} · 登记 #{{ t.domainId }} · 事件 #{{ t.anchor }}</strong>
        <p>{{ t.channels.map(ch => dataChannelLabels[ch]).join('、') }} · 来源报告阻断 {{ t.blocked }} 次 · 受控提交完成 {{ t.reportedCompleted }} 次 · 失败或未知 {{ t.unknown }} 次</p>
        <p v-if="t.status!=='correlated'" class="field-hint">此组只展示来源声明，不能据此确认跨通道关系。</p>
        <details :open="!!event">
          <summary>按观测时间核对 {{ t.steps.length }} 条事件</summary>
          <div v-for="s in t.steps" :key="s.id" class="trace-line">
            <strong>#{{ s.id }} {{ dataChannelLabels[s.channel] }} · {{ dataEnforcementLabels[s.enforcement] }}</strong>
            <span v-if="s.stage"> · {{ dataEndpointStageLabels[s.stage] }}</span>
            <span class="table-secondary">{{ formatDate(s.at,true) }} · 来源 #{{ s.sourceId }} {{ s.current ? '' : '· 已失效' }} · {{ s.capture==='complete' ? '完整' : '证据不全' }} · {{ s.categories.join('、') || '未报告类别' }}</span>
          </div>
        </details>
      </article>
      <button v-if="trails.length>limit" type="button" class="table-link" @click="limit+=8">查看更多</button>
    </template>
  </details>
</template>

<style scoped>
.transfer-review { padding: 14px 18px; overflow-wrap: anywhere; }
.transfer-review summary { cursor: pointer; font-weight: 600; }
.transfer-review :is(details, p, .page-actions) { margin-block: 9px; }
.transfer-review .page-actions, .enrol, .enrol fieldset { display: flex; gap: 8px 14px; flex-wrap: wrap; align-items: center; }
.enrol fieldset { flex-basis: 100%; min-width: 0; max-height: 10rem; overflow: auto; border: 1px solid var(--line); }
.enrol label { font-size: var(--type-meta); min-width: 0; }
.transfer-review input { min-width: 0; max-width: 100%; }
.transfer-review article, .trace-line { border-top: 1px solid var(--line); padding-block: 9px; font-size: var(--type-meta); }
</style>
