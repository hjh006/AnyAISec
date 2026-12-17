<script setup lang="ts">
import { computed, nextTick, onMounted, ref, shallowRef } from 'vue'
import { stamp } from './ai-defense'
import { answer, examples, interpret, metricNames, questionText, type BriefAnswer } from './defense-brief'
import type { DefenseBrief, DefenseQuestion, Intent } from './defense-operations'
import type { EngineState } from './classification-recognition'
import type { Workspace } from './api'
import { useWorkspaceTask } from './useWorkspaceTask'
import { showToast } from './toast'
import DefenseDialog from './DefenseDialog.vue'
import Icon from './Icon.vue'

interface Exchange {
  text:string
  question:DefenseQuestion
  brief:DefenseBrief
  answer:BriefAnswer
  advice?:{summary:string;nextCheck:string;model:string}
}
const props = defineProps<{ workspace:Workspace; initial:DefenseQuestion }>()
const emit = defineEmits<{ close:[]; sessionExpired:[]; inspect:[number]; app:[string] }>()
const root = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const { run, busy, read, send, error } = useWorkspaceTask(props.workspace,()=>emit('sessionExpired'))
const input = ref('')
const reply = ref('')
const current = shallowRef<Exchange>()
const history = shallowRef<Exchange[]>([])
const limit = ref(4)
const headline = ref<HTMLElement>()
const preview = ref(false)
const engine = shallowRef<EngineState>()
const modelId = ref(0)
const profiles = computed(() => engine.value?.settings.mode==='hybrid' ? engine.value.profiles.filter(p => p.enabled && p.allowMetadata) : [])
const profile = computed(() => profiles.value.find(p=>p.id===modelId.value))
const consent = ref(false)
const owner = props.workspace.role==='owner'
const canAssess = ['owner','operator'].includes(props.workspace.role)
const chips:Record<Intent,string> = {overview:'预警概览',sensitive:'敏感数据',permissions:'工具权限',knowledge:'知识库',benign:'误报',impact:'隔离影响',quality:'采集质量',plan:'整改复测'}
const intents = (Object.keys(chips) as Intent[]).filter(k=>k!=='impact' || canAssess)
function ask(q:DefenseQuestion, text=questionText(q)) {
  if (busy.value) return
  if (!canAssess && q.intent==='impact') {reply.value='隔离影响仅工作区负责人和操作员可查。';return}
  reply.value=''
  const params = new URLSearchParams({intent:q.intent})
  if (q.caseId) params.set('caseId',String(q.caseId))
  if (q.credentialId) params.set('credentialId',String(q.credentialId))
  void run(async () => {
    const brief = await read<DefenseBrief>('/ai-defense/briefing?' + params)
    const result = answer(brief,text)
    if (current.value) history.value = [current.value,...history.value].slice(0,8)
    current.value = {text,question:q,brief,answer:result}
    input.value = ''
    limit.value = 4
    await nextTick()
    headline.value?.scrollIntoView({block:'start'})
  })
}
function submit() {
  const text = input.value.trim()
  if (!text || busy.value) return
  const q = interpret(text,current.value?.question)
  if (typeof q === 'string') {reply.value=q; error.value=''; return}
  ask(q,text)
}
function shortcut(key:Intent) {
  if (key==='plan' && current.value?.brief.cases?.length) ask({intent:key,caseId:current.value.brief.cases[0].id})
  else ask({intent:key})
}
function showPreview() {
  engine.value=undefined
  consent.value=false
  modelId.value=0
  preview.value=true
  void run(async () => {
    engine.value = await read<EngineState>('/classification/engine')
    const preferred = engine.value.settings.defaultProfileId
    modelId.value = profiles.value.find(p=>p.id===preferred)?.id || 0
  })
}
function requestAdvice() {
  const p = profile.value
  const item = current.value
  if (!owner || !p || !item || !consent.value || !engine.value || busy.value) return
  const payload = {question:item.question,digest:item.brief.digest,profileId:p.id,revision:p.revision,engineRevision:engine.value.settings.revision,consent:true}
  consent.value=false
  void run(async () => {
    const advice = await send<{summary:string;nextCheck:string}>('/ai-defense/briefing/advice',payload)
    current.value = {...item,advice:{...advice,model:p.model}}
    preview.value = false
    await nextTick()
    headline.value?.scrollIntoView({block:'start'})
  })
}
async function copy(item:Exchange) {
  const a = item.answer
  const lines = [questionText(item.question)+' · '+stamp(item.brief.asOf),a.summary,a.scope,...a.rows.map(r=>r.title+' · '+r.detail),...a.steps.map((step,i)=>(i+1)+'. '+step)]
  if (item.advice) lines.push('模型辅助意见，需人工复核',item.advice.summary,item.advice.nextCheck)
  try {
    await navigator.clipboard.writeText(lines.join('\n'))
    showToast('已复制本次分析')
  } catch {error.value='无法写入剪贴板，请检查浏览器权限。'}
}
onMounted(()=>ask(props.initial))
</script>
<template>
  <DefenseDialog title="运营助手" hint="工作区内查询 · 只读" side class="ops-assistant" @close="emit('close')">
    <section ref="headline" class="ops-qa" :aria-busy="busy">
      <template v-if="current">
        <div class="ops-question">{{ current.text }}</div>
        <div class="ad-between">
          <div class="ad-flow"><Icon name="ai"/><strong>本地分析</strong><small>{{ stamp(current.brief.asOf) }}</small></div>
          <button class="ad-link" @click="copy(current)">复制分析</button>
        </div>
        <div aria-live="polite" class="ops-answer">
          <strong>{{ current.answer.summary }}</strong><p>{{ current.answer.scope }}</p>
        </div>
        <div v-if="current.advice" class="ops-advice">
          <strong>模型辅助 · {{ current.advice.model }}</strong><p>{{ current.advice.summary }}</p><p>{{ current.advice.nextCheck }}</p>
          <small>生成内容需人工核实，未执行任何处置。</small>
        </div>
        <div v-if="current.answer.rows.length" class="ops-findings">
          <div v-for="(row,i) in current.answer.rows.slice(0,limit)" :key="i">
            <span><strong>{{ row.title }}</strong><small>{{ row.detail }}</small></span>
            <div class="ad-actions">
              <button v-if="row.caseId" class="ad-link" @click="emit('inspect',row.caseId)">调查</button>
              <button v-if="row.application" class="ad-link" @click="emit('app',row.application)">画像</button>
              <button v-if="row.caseId && !current.question.caseId" class="ad-link" :disabled="busy" @click="ask({intent:'plan',caseId:row.caseId})">复测计划</button>
              <button v-if="canAssess && row.credentialId && !current.question.credentialId" :disabled="busy" class="ad-link" @click="ask({intent:'impact',credentialId:row.credentialId})">隔离影响</button>
            </div>
          </div>
          <button v-if="limit<current.answer.rows.length" class="ad-link" @click="limit+=10">还有 {{ current.answer.rows.length-limit }} 条，继续查看</button>
        </div>
        <h3>{{ current.question.intent==='plan'?'整改与复测计划':'建议核查' }}</h3>
        <ol class="ops-plan"><li v-for="item in current.answer.steps" :key="item">{{ item }}</li></ol>
        <div class="ad-between">
          <a v-if="current.answer.link" class="ad-link" :href="root+current.answer.link[1]" @click="emit('close')">{{ current.answer.link[0] }} ↗</a>
          <button v-if="owner" class="ad-button" :disabled="busy" @click="showPreview"><Icon name="ai"/>模型复核</button>
        </div>
        <details v-if="history.length" class="ops-history">
          <summary>之前的提问 · {{ history.length }}</summary>
          <div v-for="(item,i) in history" :key="i">
            <button class="ad-link" :disabled="busy" @click="ask(item.question,item.text)">{{ item.text }} ↻</button>
            <p>{{ item.answer.summary }}</p><small>{{ stamp(item.brief.asOf) }}</small>
          </div>
        </details>
      </template>
      <p v-else-if="busy" role="status">正在核对工作区证据…</p>
    </section>
    <template #footer>
      <div class="ops-composer">
        <div v-if="reply || (error && !preview)" role="alert" class="ad-banner">{{ reply || error }}</div>
        <div class="ops-questions" aria-label="常见问题">
          <button v-for="key in intents" :key="key" :title="examples[key]" :disabled="busy" @click="shortcut(key)">{{ chips[key] }}</button>
        </div>
        <form @submit.prevent="submit">
          <input v-model="input" type="text" maxlength="180" autocomplete="off" aria-label="向运营助手提问" placeholder="哪些权限需要复核？" :disabled="busy" />
          <button type="submit" class="ad-button ad-primary" :disabled="busy || !input.trim()">{{ busy&&!preview?'核对中':'提问' }}</button>
        </form>
        <small>提问仅在本页解析，关闭后清空。模型复核需另行确认。</small>
      </div>
    </template>
  </DefenseDialog>
  <DefenseDialog v-if="preview && current" title="确认模型复核范围" :busy="busy" @close="preview=false;error=''">
    <div v-if="error" class="ad-banner" role="alert">{{ error }}</div>
    <div v-if="!engine && busy" role="status">正在核对已授权的模型连接…</div>
    <template v-else-if="engine && profiles.length">
      <label class="ad-form">本次连接
        <select v-model.number="modelId" :disabled="busy" @change="consent=false">
          <option disabled :value="0">请选择本次使用的连接</option>
          <option v-for="p in profiles" :key="p.id" :value="p.id">{{ p.name }} · {{ p.model }}</option>
        </select>
      </label>
      <p>{{ profile?.baseUrl }}</p>
      <strong>将发送「{{ chips[current.question.intent] }}」问题类型和下列统计</strong>
      <dl class="ad-facts">
        <div v-for="(value,key) in current.brief.counts" :key="key"><dt>{{ metricNames[key] || key }}</dt><dd>{{ value }}</dd></div>
      </dl>
      <p>问题原文、应用名、身份、编号和样本留在本地。调用可能产生模型费用。</p>
      <label class="ad-check"><input v-model="consent" type="checkbox" :disabled="busy || !profile"/>仅本次允许发送以上统计</label>
    </template>
    <template v-else-if="engine">
      <p>工作区尚未启用允许传输元数据的模型。负责人可以在分类分级的「AI 增强」中配置连接，当前查询继续使用本地数据。</p>
      <a class="ad-link" :href="root+'classification?tab=engine'">前往 AI 增强 ↗</a>
    </template>
    <template #footer>
      <button class="ad-button" :disabled="busy" @click="preview=false;error=''">返回</button>
      <button v-if="profile" class="ad-button ad-primary" :disabled="busy || !consent" @click="requestAdvice">{{ busy?'复核中…':'发送并复核' }}</button>
    </template>
  </DefenseDialog>
</template>
