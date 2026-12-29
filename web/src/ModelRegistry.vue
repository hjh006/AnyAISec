<script setup lang="ts">
import { computed, onMounted, ref, shallowRef, watch } from 'vue'
import { assetCategoryLabels, formatDate, type Workspace } from './api'
import { useWorkspaceTask } from './useWorkspaceTask'
import { isModelRef, modelStatus, projectionFile, sameEvaluation, type Projection, type Registry } from './model-release'
import ResultReference from './ResultReference.vue'

const props=defineProps<{workspace:Workspace}>()
const emit=defineEmits<{sessionExpired:[]}>()
const {run,read,send,busy,error,notice,conflict}=useWorkspaceTask(props.workspace,()=>emit('sessionExpired'))
const owner=props.workspace.role==='owner'
const editor=owner||props.workspace.role==='operator'
const reviewer=owner||props.workspace.role==='reviewer'
const path='/classification/model-releases'
type Publication={id:number;status:string;itemCount:number}
type Delivery={id:number;targetId:number;resourceKind:string;resourceId:number;status:string;targetRevision:number}
const state=shallowRef<Registry>()
const publications=ref<Publication[]>([])
const deliveries=ref<Delivery[]>([])
const chosen=ref(0),compareId=ref(0),publicationId=ref(0),deliveryId=ref(0),nodeRef=ref(''),decision=ref('')
const upload=ref<HTMLInputElement>()
const draft=ref<Projection>()
const selected=computed(()=>state.value?.releases.find(r=>r.id===chosen.value))
const compared=computed(()=>state.value?.releases.find(r=>r.id===compareId.value))
const comparable=computed(()=>selected.value&&compared.value&&sameEvaluation(selected.value.projection,compared.value.projection))
const accepted=computed(()=>deliveries.value.filter(d=>d.resourceKind==='classification_publication'&&d.status==='accepted'&&d.resourceId===selected.value?.publicationId))
const delivery=computed(()=>accepted.value.find(d=>d.id===deliveryId.value))
const latest=computed(()=>state.value?.rollouts.find(r=>r.latest&&r.targetId===delivery.value?.targetId))
const canRollback=computed(()=>latest.value && latest.value.releaseId!==chosen.value && state.value?.rollouts.some(r=>
  r.targetId===delivery.value?.targetId && r.releaseId===chosen.value && r.nodeRef===nodeRef.value && r.status==='adopted'))
const stage=ref<'adopt'|'rollback'>('adopt')
const cursor=ref(0),rolloutCursor=ref(0)
async function load(before=0,rolloutBefore=0) {
  const q=new URLSearchParams()
  if(before)q.set('before',String(before))
  if(rolloutBefore)q.set('beforeRollout',String(rolloutBefore))
  const [versions,pubs,targets]=await Promise.all([read<Registry>(path+(q.size?'?'+q.toString():'')),
    editor?read<{items:Publication[]}>('/classification/publications'):Promise.resolve({items:[]}),
    owner?read<{items:Delivery[]}>('/classification/deliveries'):Promise.resolve({items:[]})])
  state.value=versions
  cursor.value=before
  rolloutCursor.value=rolloutBefore
  publications.value=pubs.items.filter(p=>p.status==='published')
  deliveries.value=targets.items
  if(!selected.value)chosen.value=versions.releases[0]?.id??0
  decision.value=''
  if(!delivery.value)deliveryId.value=0
}
watch(chosen,()=>{compareId.value=0;deliveryId.value=0;decision.value='';nodeRef.value='';stage.value='adopt'})
watch(deliveryId,()=>{nodeRef.value=latest.value?.nodeRef??'';stage.value='adopt'})
function preview(){
  draft.value=undefined
  const file=upload.value?.files?.[0]
  if(!file)return
  void run(async()=>{
    const p=file.size<=4096?projectionFile(await file.text()):undefined
    if(!p)throw new Error('仅接受客户侧生成的分类模型统计结果，文件上限 4 KiB。文件未上传。')
    draft.value=p
  })
}
function register(){
  if(!draft.value||!publicationId.value)return
  const input={publicationId:publicationId.value,projection:draft.value}
  void run(async()=>{
    const saved=await send<{id:number}>(path,input)
    draft.value=undefined
    if(upload.value)upload.value.value=''
    chosen.value=saved.id
    await load()
  },'版本已登记，等待独立复核。')
}
function review(){
  const r=selected.value
  if(!r||!decision.value)return
  const input={decision:decision.value,revision:r.revision,modelDigest:r.projection.modelDigest}
  void run(async()=>{await send(path+'/'+r.id+'/review',input);await load(cursor.value,rolloutCursor.value)},'复核决定已记录。')
}
function rollout(){
  const r=selected.value
  if(!r||!delivery.value||!isModelRef(nodeRef.value))return
  const input={action:stage.value,modelDigest:r.projection.modelDigest,expectedGeneration:latest.value?.generation??0,
    deliveryId:delivery.value.id,nodeRef:nodeRef.value}
  void run(async()=>{await send(path+'/'+r.id+'/rollouts',input);await load(cursor.value)},'计划已登记，实际采用状态以节点回执为准。')
}
onMounted(()=>run(()=>load()))
</script>
<template>
  <section class="panel registry" :aria-busy="busy">
    <header class="registry-row">
      <div><h2>客户侧模型版本</h2><p>独立评估结果仅适用于指定样本。采用模型不会覆盖已确认的资产分类。</p></div>
      <button class="button button-secondary" :disabled="busy" @click="run(()=>load())">读取最新状态</button>
    </header>
    <p v-if="error" class="message message-error" role="alert">{{error}}</p>
    <p v-if="notice" class="message message-success" role="status">{{notice}}</p>
    <details v-if="editor">
      <summary>登记客户节点的模型结果</summary>
      <p>在客户节点配置专用密钥 SCARLET_CLASSIFICATION_MODEL_KEY_HEX。私有目录只保存模型，控制台只读投影文件。</p>
      <pre>scarlet-result-projector -kind classification_model -model-dir ./private-models &lt; training.json &gt; release.json</pre>
      <form class="registry-row" @submit.prevent="register">
        <label class="field">已复核发布的人工分类
          <select v-model.number="publicationId" :disabled="busy"><option :value="0">选择发布记录</option>
            <option v-for="p in publications" :key="p.id" :value="p.id">发布 #{{p.id}} · {{p.itemCount}} 项</option>
          </select>
        </label>
        <label class="field">结果文件<input ref="upload" type="file" accept=".json,application/json" :disabled="busy" @change="preview"></label>
        <button class="button button-primary" :disabled="busy||conflict||!draft||!publicationId">登记并提交复核</button>
      </form>
      <p v-if="draft">训练 {{draft.trainCount}} 条 · 版本引用 <ResultReference label="待登记模型版本" :value="draft.versionRef"/></p>
      <p v-if="!publications.length">请先在分类工作台完成人工确认和独立发布。</p>
    </details>
    <div v-if="state?.releases.length" class="registry-row">
      <label class="field">当前版本
        <select v-model.number="chosen" :disabled="busy"><option v-for="r in state.releases" :key="r.id" :value="r.id">#{{r.id}} · 发布 #{{r.publicationId}} · {{modelStatus[r.status]}}</option></select>
      </label>
      <label class="field">比较版本
        <select v-model.number="compareId" :disabled="busy">
          <option :value="0">不比较</option>
          <option v-for="r in state.releases.filter(v=>v.id!==chosen)" :key="r.id" :value="r.id">#{{r.id}} · {{formatDate(r.createdAt)}}</option>
        </select>
      </label>
      <button v-if="state.truncated" class="button button-secondary" :disabled="busy" @click="run(()=>load(state?.releases.at(-1)?.id))">更早版本</button>
    </div>
    <p v-else-if="!busy&&!error" class="empty-state">尚未登记客户侧模型版本。</p>
    <template v-if="selected">
      <div class="registry-row">
        <span>版本</span><ResultReference label="模型版本" :value="selected.projection.versionRef"/>
        <span>模型</span><ResultReference label="模型摘要" :value="selected.projection.modelDigest"/>
        <span>评估集</span><ResultReference label="评估集摘要" :value="selected.projection.evaluationDigest"/>
        <span>训练 {{selected.projection.trainCount}} 条 · 登记人 #{{selected.creator}}</span>
      </div>
      <p v-if="compared&&!comparable" class="message" role="status">模型系列、评估集或类别样本数不同，不直接比较。</p>
      <p v-if="comparable">括号内为 #{{compared?.id}} 的对应计数。漏报包含模型未判定的样本。</p>
      <div class="table-scroll" role="region" aria-label="分类模型评估" tabindex="0">
        <table class="data-table">
          <thead><tr><th>类别</th><th>真实样本数</th><th>正确识别</th><th>误报</th><th>漏报</th><th>未判定</th></tr></thead>
          <tbody><tr v-for="(m,i) in selected.metrics" :key="m.category">
            <th scope="row">{{assetCategoryLabels[m.category]||m.category}}</th><td>{{m.tp+m.fn}}</td>
            <td v-for="k in (['tp','fp','fn','abstained'] as const)" :key="k">{{m[k]}} <span v-if="comparable">({{compared?.metrics[i]?.[k]}})</span></td>
          </tr></tbody>
        </table>
      </div>
      <p v-for="reviewed in selected.reviews" :key="reviewed.at">复核人 #{{reviewed.reviewer}} · {{modelStatus[reviewed.decision]}} · {{formatDate(reviewed.at,true)}}</p>
      <form v-if="reviewer&&((selected.status==='pending'&&!selected.own)||selected.status==='approved')" class="registry-row" @submit.prevent="review">
        <label class="field">复核决定
          <select v-model="decision" :disabled="busy"><option value="">选择决定</option>
            <template v-if="selected.status==='pending'"><option value="approved">批准指定版本</option><option value="rejected">退回</option></template>
            <option v-else value="revoked">撤销授权并停止续期</option>
          </select>
        </label>
        <button class="button button-secondary" :disabled="busy||!decision||conflict">确认决定</button>
      </form>
      <form v-if="owner&&selected.status==='approved'&&!rolloutCursor" class="registry-row" @submit.prevent="rollout">
        <label class="field">已接收的分类交付
          <select v-model.number="deliveryId" :disabled="busy"><option :value="0">{{accepted.length?'选择交付记录':'请先完成对应发布记录的交付'}}</option>
            <option v-for="d in accepted" :key="d.id" :value="d.id">#{{d.id}} · 目标 #{{d.targetId}} · 修订 {{d.targetRevision}}</option>
          </select>
        </label>
        <label class="field">节点引用<input v-model.trim="nodeRef" maxlength="64" :disabled="busy" placeholder="64 位十六进制节点引用" autocomplete="off"></label>
        <label class="field">计划<select v-model="stage" :disabled="busy"><option value="adopt">采用该版本</option><option value="rollback" :disabled="!canRollback">回退到该版本</option></select></label>
        <button class="button button-primary" :disabled="busy||conflict||!delivery||!isModelRef(nodeRef)||(stage==='rollback'&&!canRollback)">下发计划</button>
      </form>
    </template>
    <template v-if="state?.rollouts.length">
      <h3>节点采用记录</h3>
      <p>展示读取时的回执状态。授权最长两分钟，离线后须重新核对。历史采用记录只证明当时的节点报告。</p>
      <div class="table-scroll" role="region" aria-label="模型采用记录" tabindex="0">
        <table class="data-table">
          <thead><tr><th>目标 / 代次</th><th>节点引用</th><th>计划</th><th>交付</th><th>首次结果</th><th>当前核对</th><th>核对时间</th></tr></thead>
          <tbody><tr v-for="r in state.rollouts" :key="r.id">
            <th scope="row">#{{r.targetId}} / {{r.generation}}</th>
            <td><ResultReference label="节点" :value="r.nodeRef"/></td>
            <td>{{r.action==='rollback'?'回退':'采用'}} #{{r.releaseId}}</td><td>#{{r.deliveryId}}</td>
            <td>{{modelStatus[r.status]}}</td>
            <td>{{!r.latest?'已被替代':!r.authorized?'授权已失效':r.confirmed?'近期已确认':r.lastOutcome==='failed'?'节点失败':'待核实'}}</td>
            <td>{{r.lastCheckAt?formatDate(r.lastCheckAt,true):'—'}}</td>
          </tr></tbody>
        </table>
      </div>
      <button v-if="state.rolloutsTruncated" class="button button-secondary" :disabled="busy" @click="run(()=>load(cursor,state?.rollouts.at(-1)?.id))">更早采用记录</button>
    </template>
  </section>
</template>
<style scoped>
.registry{display:grid;gap:16px;padding:var(--card-inline);min-width:0;grid-template-columns:minmax(0,1fr)}
.registry-row{display:flex;gap:12px;align-items:end;flex-wrap:wrap}
.registry-row .field{min-width:0;max-width:100%}
.registry p,.registry pre{overflow-wrap:anywhere;white-space:pre-wrap}
.registry p{color:var(--secondary)}
.registry table{min-width:540px}
.registry summary{cursor:pointer}
</style>
