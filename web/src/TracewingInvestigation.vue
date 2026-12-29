<script setup lang="ts">
import { investigationModule } from './investigation-module.ts'
import { computed, nextTick, ref, shallowRef } from 'vue'
import { formatDate, InputError, mutationNeedsReadback, type Workspace } from './api'
import { useWorkspaceTask } from './useWorkspaceTask'
import {
  caseActionAllowed, caseReport, caseResolutions, caseStatusLabel, closureHint, closureOptions,
  controlNames, controlTarget, caseTimeline, followUpLabels, eventIndex, eventLabels, investigationModes,
  allSourceLabels, regressionScope, timeline, validCase, verificationResults,
  type AIDREvent, type AIDRWindow, type CaseAction, type CaseResolution, type Finding, type InvestigationCase,
} from './aidr'
import DefenseDialog from './DefenseDialog.vue'
import Icon from './Icon.vue'

const props = defineProps<{
  workspace: Workspace
  finding: Finding
  record?: InvestigationCase
  events: AIDREvent[]
  hours: AIDRWindow
  canOperate: boolean
}>()
const emit = defineEmits<{ close: []; saved: [record: InvestigationCase]; sessionExpired: [] }>()
const { busy, error, notice, run, send } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const base = '/ai-security/tracewing/investigations'
const item = shallowRef(props.record)
const lock = ref(false)
const confirmClose = ref(false)
const resolution = ref<CaseResolution>()
const choices = computed(() => closureOptions(item.value?.verification))
const group = ref<HTMLElement>()
const f = computed(() => item.value?.finding ?? props.finding)
const events = computed(() => item.value ? caseTimeline(item.value) : timeline(f.value, eventIndex(props.events)))
const control = computed(() => events.value[0]?.source === 'control')
const gateway = computed(() => events.value[0]?.source === 'gateway')
const guidance = computed(() => item.value?.investigation)
const actions: Record<CaseAction, string> = { retest: '已记录草稿策略回归与线索复核结果。', close: '调查已结案。', reopen: '调查已重新打开。' }
const actionStatus = { retest: 'review', close: 'closed', reopen: 'open' }

async function chooseResolution() {
  resolution.value = undefined
  confirmClose.value = true
  notice.value = ''
  await nextTick()
  group.value?.querySelector('input')?.focus()
}

function update(action?: CaseAction) {
  if (!props.canOperate || busy.value || lock.value) return
  const current = item.value
  if (current ? !action || !caseActionAllowed(current, action, true) : action) return
  const conclusion = action === 'close' ? resolution.value : undefined
  if (action === 'close' && (!confirmClose.value || !conclusion || !choices.value.includes(conclusion))) return
  void run(async () => {
    try {
      const next = current
        ? await send<InvestigationCase>(base + '/' + current.id, { revision: current.revision, action, resolution: conclusion })
        : await send<InvestigationCase>(base, { key: f.value.key, hours: props.hours })
      if (!validCase(next) || next.finding.key !== f.value.key ||
          (current && (next.id !== current.id || next.revision <= current.revision)) ||
          (action && (next.status !== actionStatus[action] || next.resolution !== conclusion))) {
        throw new InputError('调查版本、结论或证据范围与请求不符。')
      }
      item.value = next
      confirmClose.value = false
      resolution.value = undefined
      emit('saved', next)
    } catch (cause) {
      if (mutationNeedsReadback(cause, true)) lock.value = true
      throw cause
    }
  }, action ? actions[action] : '已读取调查记录。')
}

function download(record: InvestigationCase) {
  const url = URL.createObjectURL(new Blob([caseReport(record)], { type: 'text/plain;charset=utf-8' }))
  const anchor = document.createElement('a')
  anchor.href = url
  anchor.download = investigationModule.name + '-' + record.id + '-v' + record.revision + '.txt'
  document.body.append(anchor)
  anchor.click()
  anchor.remove()
  window.setTimeout(() => URL.revokeObjectURL(url), 1000)
}
</script>

<template>
  <DefenseDialog side :busy="busy" :title="f.title"
    :hint="investigationModule.name + '  ·  ' + (item ? '调查 #' + item.id + '  ·  v' + item.revision : '风险线索')" @close="emit('close')">
    <section class="ad-section">
      <div class="ad-flow">
        <span class="ad-priority" :data-p="f.severity.slice(1)">{{ f.severity }}</span>
        <strong v-if="item">{{ caseStatusLabel(item) }}</strong>
        <small v-if="item">{{ item.automatic ? '自动调查' : '手动调查' }} · {{ investigationModes[item.investigation.mode] }}</small>
        <small v-else>{{ formatDate(f.at, true) }}</small>
      </div>
      <p>{{ f.impact }}</p>
      <div v-if="guidance?.focus" class="ad-note">
        <strong>优先核对</strong>
        <span>{{ guidance.focus }}</span>
      </div>
      <details>
        <summary class="tw-summary">查看完整{{ control ? '核验' : gateway ? '网关' : '设备' }}引用及规则</summary>
        <code>{{ f.entityRef }}</code>
        <small>{{ f.rule }}</small>
      </details>
    </section>
    <section class="ad-block">
      <h3>{{ item ? '调查时的证据' : '事件时间线' }} · {{ events.length }}</h3>
      <ol class="ad-timeline" aria-label="线索的关联事件">
        <li v-for="e in events" :key="e.id" :class="{ 'is-anchor': e.severity === 'P1' }">
          <div class="ad-between"><strong>{{ eventLabels[e.kind] }}</strong>
            <time :datetime="e.observedAt">{{ formatDate(e.observedAt, true) }}</time>
          </div>
          <small>{{ e.control ? controlNames[e.control] : allSourceLabels[e.source] }}{{ e.product ? ' · ' + e.product : '' }} · {{ e.id }}{{ f.evidence.includes(e.id) ? '' : ' · 补充证据' }}</small>
          <small v-if="e.applicationRef">应用引用 {{ e.applicationRef }}</small>
          <a v-if="e.defenseCaseId" class="ad-link" :href="home + 'ai-defense/' + e.defenseCaseId">预警 #{{ e.defenseCaseId }} · 核对处置 <Icon name="arrow"/></a>
        </li>
      </ol>
      <p v-if="!control">按观测时间排列，同一时刻的记录无法确认先后关系。</p>
    </section>
    <section v-if="guidance" class="ad-block">
      <h3>{{ investigationModule.name }} 调查结果</h3>
      <div v-for="(step,index) in guidance.steps" :key="index">
        <strong>{{ step.role }}</strong>
        <p>{{ step.summary }}</p>
        <small v-if="!control && step.evidence?.length">依据 {{ step.evidence.join('、') }}</small>
      </div>
      <div v-if="guidance.gaps?.length" class="ad-banner">
        <strong>待核实</strong>
        <div v-for="(gap,index) in guidance.gaps" :key="index">{{ gap }}</div>
      </div>
    </section>
    <section class="ad-block">
      <template v-if="!guidance">
        <h3>整改建议</h3><p>{{ f.recommendation }}</p>
        <h3>复测建议</h3><p>{{ f.retest }}</p>
      </template>
      <div class="ad-actions">
        <a v-if="control" class="ad-link" :href="home + controlTarget(events[0].kind)">核对相关配置 <Icon name="arrow"/></a>
        <a v-else class="ad-link" :href="home + (gateway ? 'ai-security/agent-behavior' : 'ai-security/inventory?tab=endpoints')">{{ gateway ? '核对网关步骤' : '核对终端资产' }} <Icon name="arrow"/></a>
        <a class="ad-link" :href="home + 'ai-security/risk-graph'">查看风险图谱 <Icon name="arrow"/></a>
      </div>
    </section>
    <section v-if="item" class="ad-block">
      <div class="ad-between">
        <h3>复测与线索复核</h3>
        <a class="ad-link" :href="home + 'ai-security/continuous-verification'">持续安全验证 <Icon name="arrow"/></a>
      </div>
      <div v-if="item.verification" class="ad-between">
        <strong :class="{ 'ad-warn': item.verification.result !== 'passed' }">草稿策略回归 #{{ item.verification.runId }} · {{ verificationResults[item.verification.result] }}</strong>
        <small>{{ formatDate(item.verification.at, true) }}</small>
      </div>
      <p v-else>尚未关联草稿策略回归记录。</p>
      <div v-if="item.verification" class="ad-note">
        <strong :class="{ 'ad-risk': ['recurring','still_present'].includes(item.verification.followUp) }">{{ followUpLabels[item.verification.followUp] }}</strong>
        <span v-if="!control">建档后，同一对象有 {{ item.verification.sampled }} 条活动纳入本次复测。</span>
      </div>
      <p>{{ regressionScope }}复测同时复核{{ control ? '相关防护项' : '同一对象的后续活动' }}，不会重放外部操作。</p>
      <small>创建于 {{ formatDate(item.createdAt, true) }} · 更新于 {{ formatDate(item.updatedAt, true) }}</small>
    </section>
    <template #footer>
      <div v-if="error" class="ad-banner" role="alert">
        {{ error }}<span v-if="lock">请关闭详情并刷新列表，核对调查是否已更新。</span>
      </div>
      <p v-else-if="busy" role="status">正在核对并保存证据…</p>
      <p v-else-if="notice" role="status">{{ notice }}</p>
      <p v-if="!canOperate">当前仅可查看，负责人或经办人可处理调查。</p>
      <template v-if="!item">
        <p v-if="canOperate">发起调查将保留证据快照和研判结果，不会隔离凭据。</p>
        <button v-if="canOperate" class="ad-button ad-primary" :disabled="busy || lock" @click="update()">发起调查</button>
      </template>
      <template v-else-if="confirmClose && !lock && item.verification">
        <div ref="group" role="radiogroup" aria-label="结案结论" aria-describedby="tw-close-hint" class="tw-resolution">
          <strong>结案结论</strong>
          <p id="tw-close-hint" :class="{ 'ad-warn': !choices.includes('verified') }">{{ closureHint(item.verification) }}</p>
          <div class="ad-flow">
            <label v-for="key in choices" :key="key" class="ad-check">
              <input v-model="resolution" type="radio" name="resolution" :value="key" :disabled="busy" required />
              {{ caseResolutions[key] }}
            </label>
          </div>
        </div>
        <button class="ad-button" :disabled="busy" @click="confirmClose = false">返回</button>
        <button class="ad-button ad-primary" :disabled="busy || !canOperate || !resolution" @click="update('close')">确认结案</button>
      </template>
      <template v-else>
        <button class="ad-link" :disabled="busy" @click="download(item)"><Icon name="download"/>导出脱敏报告</button>
        <button v-if="caseActionAllowed(item, 'retest', canOperate)" class="ad-button" :disabled="busy || lock" @click="update('retest')">运行复测</button>
        <button v-if="caseActionAllowed(item, 'close', canOperate)" class="ad-button ad-primary" :disabled="busy || lock" @click="chooseResolution">结案</button>
        <button v-if="caseActionAllowed(item, 'reopen', canOperate)" class="ad-button" :disabled="busy || lock" @click="update('reopen')">重新打开</button>
      </template>
    </template>
  </DefenseDialog>
</template>
