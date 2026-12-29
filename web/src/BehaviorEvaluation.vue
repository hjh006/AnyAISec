<script setup lang="ts">
import ContextEvaluation from './ContextEvaluation.vue'
import {computed,ref} from 'vue'
import {formatDate,type Workspace} from './api'
import {useWorkspaceTask} from './useWorkspaceTask'
import {observationNames,sampleNames,categories,ruleKeys,ruleName,type Evaluation,type Observation,type Rule} from './behavior-evaluation'
import {behaviorOperations} from './ai-agent-behavior'
import BehaviorScores from './BehaviorScores.vue'
import ResultReference from './ResultReference.vue'
const props=defineProps<{workspace:Workspace;observation:Observation;evaluation:Evaluation;disabled:boolean}>()
const emit=defineEmits<{reload:[];sessionExpired:[]}>()
const {error,notice,send,busy,run}=useWorkspaceTask(props.workspace,()=>emit('sessionExpired'))
const base='/ai-security/agent-behavior/labels'
const canEdit=['owner','operator'].includes(props.workspace.role)
const receipt=ref(0),rule=ref<Rule>('repeated_denials'),expect=ref('')
const selected=computed(()=>props.evaluation.candidates.find(c=>c.receiptId===receipt.value))
const tasks='#/'+encodeURIComponent(props.workspace.slug)+'/ai-gateway?tab=tasks&task='
const labels:Record<string,string>={pending:'待复核',approved:'通过',rejected:'退回'}
const kind=(s:string)=>behaviorOperations[s as keyof typeof behaviorOperations]||s
function label(){
  if(!selected.value||!expect.value)return
  const input={receiptId:receipt.value,rule:rule.value,expected:expect.value==='yes'}
  void run(async()=>{await send(base,input);expect.value='';emit('reload')},'标注已提交。')
}
function review(id:number,approve:boolean){
  void run(async()=>{await send(base+'/'+id+'/review',{approve});emit('reload')},'已记录独立复核。')
}
</script>
<template>
  <section class="panel" aria-label="观察规则与有效性">
    <div class="panel-heading"><div><h2>观察规则 · {{observation.count}} 条线索</h2>
      <p>按应用、主体和目录版本分组，不参与自动拦截或任务停用。</p></div></div>
    <div class="assurance-body">
      <p>对照期 {{formatDate(observation.baselineStart)}} 至 {{formatDate(observation.baselineEnd)}} · 已核验 {{observation.baselineVerified}} / {{observation.baselineScanned}} 步 · 可比较 {{observation.eligibleProfiles}} / {{observation.profiles}} 组</p>
      <p v-if="observation.baselineIncomplete" class="message message-warning">对照期证据不完整，已跳过频率偏离判断。</p>
      <details>
        <summary>查看判定条件</summary>
        <p>一分钟内工具成功调用至少 8 次，或十分钟内至少 3 棵任务树出现合计 5 次拒绝。频率偏离要求前七天至少三个活跃日，当前滚动一小时成功次数至少 6 次且达到上周小时峰值的三倍。</p>
        <p>另核对独立批准的凭据重绑或同一任务树上下文指令被拒后十分钟内的工具尝试。合法授权变更也可能产生线索。</p>
      </details>
      <p v-if="observation.limited" role="status">仅列出最近 50 条观察线索。</p>
      <div v-if="observation.items.length" class="table-scroll" tabindex="0" role="region" aria-label="额外观察线索">
        <table class="data-table">
          <thead><tr><th>规则</th><th>关联依据</th><th>网关回执</th><th>任务</th></tr></thead>
          <tbody><tr v-for="s in observation.items" :key="s.rule+s.receiptId">
            <th scope="row">{{observationNames[s.rule]}}</th>
            <td>{{s.count}} 步 · {{categories[s.category]}} <span v-if="s.roots">{{s.roots}} 棵任务树</span>
              <span v-if="s.changeId">审批变更 #{{s.changeId}}</span>
              <span v-if="s.baselinePeak">基线峰值 {{s.baselinePeak}}</span>
            </td>
            <td>{{s.evidence.join('、')}}</td>
            <td><a class="table-link" :href="tasks+encodeURIComponent(s.rootTaskId)">{{formatDate(s.occurredAt,true)}}</a></td>
          </tr></tbody>
        </table>
      </div>
    </div>
    <details class="assurance-details">
      <summary><strong>规则有效性与样例回放</strong></summary>
      <BehaviorScores :card="evaluation.scorecard"/>
      <div class="assurance-body table-scroll" role="region" aria-label="固定样例明细" tabindex="0">
        <table class="data-table">
          <thead><tr><th>样例</th><th>规则</th><th>预期</th><th>基准</th><th>观察</th></tr></thead>
          <tbody><tr v-for="s in evaluation.fixtures" :key="s.case"><th scope="row">{{sampleNames[s.case]}}</th><td>{{ruleName(s.rule)}}</td>
            <td>{{s.expected?'应命中':'应排除'}}</td><td>{{s.verified?(s.base?'命中':'未命中'):'未核验'}}</td>
            <td>{{s.limited?'已截断':!s.verified?'未核验':s.candidate?'命中':'未命中'}}</td></tr></tbody>
        </table>
      </div>
      <div v-if="evaluation.groups.length" class="assurance-body table-scroll" role="region" aria-label="复核样例分组" tabindex="0">
        <table class="data-table">
          <thead><tr><th>应用</th><th>类别与操作</th><th>规则</th><th>误报变化</th><th>漏报变化</th><th>计分</th></tr></thead>
          <tbody><tr v-for="(s,i) in evaluation.groups" :key="i"><td><ResultReference label="应用" :value="s.applicationRef"/></td>
            <td>{{categories[s.category]}} · {{kind(s.kind)}}</td><td>{{ruleName(s.rule)}}</td>
            <td>{{s.scores.base.fp}} → {{s.scores.candidate.fp}}</td><td>{{s.scores.base.fn}} → {{s.scores.candidate.fn}}</td><td>{{s.scores.candidate.scored}}</td></tr></tbody>
        </table>
      </div>
    </details>
    <ContextEvaluation :key="workspace.slug"/>
    <details class="assurance-details">
      <summary><strong>人工标注与复核 · {{evaluation.labels.length}} 条</strong></summary>
      <div class="assurance-body">
        <p>选择已核验的网关回执并登记预期。复核通过后用于评估，保留原判定和告警。最多展示最近 50 条可标注回执和 100 条标注，评估使用最近 500 条标注。</p>
        <p v-if="error" class="message message-error" role="alert">{{error}}</p>
        <p v-if="notice" role="status">{{notice}}</p>
        <form v-if="canEdit&&evaluation.candidates.length" @submit.prevent="label">
          <label class="field">回执<select v-model.number="receipt"><option :value="0">选择回执</option>
            <option v-for="s in evaluation.candidates" :key="s.receiptId" :value="s.receiptId">#{{s.receiptId}} · {{kind(s.kind)}} · {{categories[s.category]}}</option>
          </select></label>
          <label class="field">规则<select v-model="rule"><option v-for="r in ruleKeys" :key="r" :value="r">{{ruleName(r)}}</option></select></label>
          <label class="field">预期<select v-model="expect"><option value="">选择预期</option><option value="yes">应命中</option><option value="no">应排除</option></select></label>
          <button class="button button-primary" :disabled="!selected||!expect||busy||disabled">提交独立复核</button>
          <p v-if="selected">当前 {{selected.hits.includes(rule)?'命中':'未命中'}} · 应用 <ResultReference label="应用" :value="selected.applicationRef"/></p>
        </form>
        <div class="label-row" v-for="item in evaluation.labels" :key="item.id">
          <span>回执 #{{item.receiptId}} · {{ruleName(item.rule)}} · {{item.expected?'应命中':'应排除'}}</span>
          <span>登记人 #{{item.actorId}} · {{labels[item.status]}} <span v-if="item.reviewerId">#{{item.reviewerId}}</span></span>
          <template v-if="item.canReview">
            <button class="button button-secondary" :disabled="busy||disabled" @click="review(item.id,true)">批准标注</button>
            <button class="button button-secondary" :disabled="busy||disabled" @click="review(item.id,false)">退回</button>
          </template>
        </div>
      </div>
    </details>
  </section>
</template>
<style scoped>
form,.label-row{display:flex;gap:12px;align-items:end;flex-wrap:wrap;padding-block:10px}
.label-row{align-items:center}
.assurance-body{min-width:0;overflow-wrap:anywhere}
table{min-width:580px}
.field,select{max-width:100%}
</style>
