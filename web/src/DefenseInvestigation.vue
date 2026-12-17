<script setup lang="ts">
import { computed, nextTick, ref, watch } from 'vue'
import { labels, modes, observationDetails, observationTitle, observationUsage, operationNames, signals, stageLabels, stamp, type DefenseCaseView } from './ai-defense'
import { executionPath, scopedTrace, traceState } from './defense-operations'
import DefenseProofSteps from './DefenseProofSteps.vue'

const props = defineProps<{ view:DefenseCaseView }>()
const emit = defineEmits<{ inspect:[number,number] }>()
const full = ref(false)
const timeline = ref(false)
const selected = ref(0)
const rail = ref<HTMLElement>()
const snapshot = computed(() => props.view.evidence.find(e => e.refId === props.view.traceAnchor))
const path = computed(() => scopedTrace(props.view,full.value))
const node = computed(() => path.value.trace.find(n => n.id === selected.value) ?? path.value.trace[0])
const receipt = computed(() => props.view.receipt)
const linkedProof = computed(() => props.view.proofs?.find(p => p.triggerRef && p.triggerRef === props.view.traceAnchor))
const matches = computed(() => {
  const pairs = new Map<string,{ from:number;to:number;classes:string[] }>()
  for (const link of path.value.links) {
    const key = link.from + '/' + link.to
    const pair = pairs.get(key) || {from:link.from,to:link.to,classes:[]}
    if (!pair.classes.includes(link.category)) pair.classes.push(link.category)
    pairs.set(key,pair)
  }
  return Array.from(pairs.values())
})
function arc(from:number,to:number) {
  const x = (path.value.steps.get(from)! - 0.5)*124
  const end = (path.value.steps.get(to)! - 0.5)*124
  return 'M'+x+' 30 C'+x+' 0 '+end+' 0 '+end+' 30'
}
function follow(id:number,focus=false) {
  selected.value = id
  nextTick(() => {
    const active = rail.value?.querySelector<HTMLElement>('[aria-pressed="true"]')
    if (!active || !rail.value) return
    const viewport = rail.value
    const offset = active.getBoundingClientRect().left - viewport.getBoundingClientRect().left
    if (offset<0 || offset+active.offsetWidth>viewport.clientWidth) {
      viewport.scrollLeft += offset - (viewport.clientWidth - active.offsetWidth)/2
    }
    if (focus) active.focus({preventScroll:true})
  })
}
function move(delta:number) {
  const index = (path.value.steps.get(selected.value) || 1) - 1
  const target = path.value.trace[index+delta]
  if (target) follow(target.id,true)
}
watch(() => props.view, () => {
  full.value = false
  follow(props.view.traceAnchor || 0)
}, {immediate:true})
watch([timeline,full],() => follow(path.value.steps.has(selected.value) ? selected.value : props.view.traceAnchor || 0))
</script>
<template>
  <section v-if="snapshot" class="ad-section ops-investigation" aria-label="回执调查">
    <div class="ad-between">
      <h3>{{ view.trace.length > 1 ? '关联调用链' : view.trace.length ? '观测详情' : '执行路径' }} · #{{ view.traceAnchor }}</h3>
      <div v-if="view.trace.length > 1" class="ops-switch" aria-label="证据视图">
        <button :aria-pressed="!timeline" @click="timeline=false">关系图</button>
        <button :aria-pressed="timeline" @click="timeline=true">时间线</button>
      </div>
    </div>
    <div class="ad-between">
      <small>命中快照 · {{ stamp(view.snapshotAt) }} 接收</small>
      <label v-if="view.later?.length" class="ad-check"><input type="checkbox" v-model="full" />包括后到的 {{ view.later.length }} 条记录</label>
    </div>
    <p v-if="view.traceLimited" class="ad-warn">链路超过 64 步，只展示起始片段和命中节点，中间可能存在缺口。</p>
    <template v-if="node">
      <div v-if="!timeline" class="ops-graph">
        <div class="ops-rail" ref="rail" @keydown.left.prevent="move(-1)" @keydown.right.prevent="move(1)">
          <div class="ops-track">
            <svg v-if="matches.length" class="ops-edges" :width="path.trace.length * 124" height="32" aria-hidden="true">
              <path v-for="p in matches" :key="p.from + '-' + p.to" :d="arc(p.from,p.to)" :class="{hot:p.from===node.id || p.to===node.id}"/>
            </svg>
            <ol class="ad-trace ops-rail-steps" aria-label="按观测时间排序的调用节点">
              <li v-for="(span,i) in path.trace" :key="span.id" :class="{ 'is-anchor':span.id === view.traceAnchor }">
                <button :aria-pressed="span.id===node.id" :data-state="traceState(span)" @click="follow(span.id)">
                  <small>{{ String(i+1).padStart(2,'0') }} · {{ span.id === view.traceAnchor ? '命中' : view.later?.includes(span.id) ? '后到' : '观测' }}</small>
                  <strong>{{ operationNames[span.operation] || span.operation }}</strong>
                  <small>{{ stamp(span.observedAt).slice(-8) }}</small>
                </button>
              </li>
            </ol>
          </div>
        </div>
        <div class="ops-inspector" aria-live="polite">
          <div class="ad-between">
            <strong>第 {{ path.steps.get(node.id) }} 步 · {{ observationTitle(node) }} · #{{ node.id }}</strong>
            <button v-if="node.caseId && node.caseId !== view.item.id" class="ad-link" @click="emit('inspect',node.caseId,node.id)">关联预警 #{{ node.caseId }} ↗</button>
          </div>
          <p>{{ observationDetails(node) }} · {{ stamp(node.observedAt) }}</p>
          <p v-if="node.signal !== 'none' || node.categories.length" class="ad-warn">{{ signals[node.signal] }} {{ labels(node.categories) }}</p>
          <p v-if="node.contextRisk && node.signal !== 'injection'" class="ad-warn">本地识别到可疑指令</p>
          <small v-if="observationUsage(node)">{{ observationUsage(node) }}</small>
          <div v-for="p in matches.filter(m => m.from === node.id || m.to === node.id)" :key="p.from + '/' + p.to" class="ad-flow">
            <span class="ad-same-value">本地原值比对 · {{ labels(p.classes) }}相同</span>
            <button class="ad-link" @click="follow(p.from === node.id ? p.to : p.from,true)">定位第 {{ path.steps.get(p.from === node.id ? p.to : p.from) }} 步</button>
          </div>
        </div>
      </div>
      <ol v-else class="ad-timeline ad-trace">
        <li v-for="(span,index) in path.trace" :key="span.id" :class="{ 'is-anchor':span.id === view.traceAnchor }">
          <div class="ad-between">
            <button class="ad-link" @click="timeline=false; follow(span.id,true)">{{ index + 1 }}. {{ operationNames[span.operation] || span.operation }} · {{ observationTitle(span) }}</button>
            <time>{{ stamp(span.observedAt) }}</time>
          </div>
          <p>{{ observationDetails(span) }}{{ view.later?.includes(span.id) ? ' · 后到' : '' }}</p>
          <p v-if="span.signal !== 'none' || span.categories.length" class="ad-warn">{{ signals[span.signal] }} {{ labels(span.categories) }}</p>
          <p v-for="p in matches.filter(m => m.to===span.id)" :key="p.from" class="ad-same-value">本地原值比对 · 与第 {{ path.steps.get(p.from) }} 步的{{ labels(p.classes) }}相同</p>
          <p v-if="span.contextRisk && span.signal !== 'injection'" class="ad-warn">本地识别到可疑指令</p>
          <small v-if="observationUsage(span)">{{ observationUsage(span) }}</small>
        </li>
      </ol>
      <small>{{ path.trace.length }} 个可见节点{{ path.trace.length > 1 ? ' · 同源时间顺序不代表调用因果' : ' · 未见其他同链节点' }}{{ matches.length ? ' · 弧线表示本地原值相同' : '' }}</small>
    </template>
    <template v-else-if="receipt">
      <ol class="ops-execution">
        <li v-for="step in executionPath(receipt,view.item.origin==='gateway' && snapshot.outcome==='blocked')" :key="step.title">
          <small>{{ step.title }}</small><strong :class="{ 'ad-risk':step.risk }">{{ step.label }}</strong>
        </li>
      </ol>
      <div class="ops-inspector">
        <strong>{{ operationNames[receipt.kind] || receipt.kind }} · {{ stageLabels[snapshot.outcome] || snapshot.outcome }}</strong>
        <small>判定码 {{ receipt.code }}<template v-if="snapshot.gatewayRevision"> · 网关 v{{ snapshot.gatewayRevision }}</template></small>
        <small v-if="snapshot.policyRevision">响应策略 v{{ snapshot.policyRevision }} · {{ view.snapshotPolicy ? modes[view.snapshotPolicy.mode] : '无留存配置' }}<template v-if="view.snapshotPolicy?.isolate"> · {{ view.snapshotPolicy.windowMinutes }} 分钟内 {{ view.snapshotPolicy.threshold }} 次，隔离 {{ view.snapshotPolicy.holdMinutes }} 分钟</template></small>
        <p v-if="receipt.repair">文本修复回执 · {{ receipt.repair }}</p>
        <p v-if="receipt.outcome === 'blocked_output'">上游已经执行。输出阶段的拒绝无法撤回已发送的输入。</p>
        <p v-else-if="receipt.stage !== 'completed' && receipt.decision !== 'deny'">只收到策略判断，尚无执行结果。</p>
      </div>
      <template v-if="linkedProof">
        <h3>这条回执触发了隔离 #{{ linkedProof.id }}</h3>
        <DefenseProofSteps :proof="linkedProof" />
      </template>
    </template>
    <p v-else>命中记录仍在，暂无可查的执行明细。</p>
  </section>
</template>
