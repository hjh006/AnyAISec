<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, shallowRef, watch } from 'vue'
import { formatDate, type Workspace } from './api'
import type { AssessmentDetail } from './assessments'
import { completionGroups, refreshChanges, type CompletionPlan } from './assessment-completion'
import { useWorkspaceTask } from './useWorkspaceTask'
import './automation-center.css'

const props = defineProps<{ workspace: Workspace; detail: AssessmentDetail; locked: boolean; dirty: boolean; checkHref: string }>()
const emit = defineEmits<{
  sessionExpired: []; saved: [value: AssessmentDetail, message: string]; active: [busy: boolean]; question: [key: string]
}>()
const { busy, error, read, send, run } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const base = '/assessments/' + props.detail.id
const current = shallowRef<CompletionPlan>()
const preview = shallowRef<CompletionPlan>()
const editing = ref(false)
const owner = computed(() => props.workspace.role === 'owner')
const eligible = computed(() => props.detail.canEdit && !props.detail.stale && ['owner','operator'].includes(props.workspace.role))
const blocked = computed(() => props.locked || props.dirty || busy.value)
const decision = ref('')
const choices = ref<Record<number, number[]>>({})
const candidates = computed(() => current.value?.missing || [])
const evidence = computed(() => completionGroups(candidates.value, choices.value))
const applicable = computed(() => decision.value === '' ? undefined : decision.value === 'yes')
const disabled = computed(() => blocked.value || !evidence.value || (!evidence.value.length && applicable.value !== true) ||
  (applicable.value === false && props.detail.automaticApplicability?.state === 'applicable'))
function settings() {
  const { refreshMode, refreshMinutes, reassessmentDays, autoReassessment } = props.detail
  return { refreshMode, refreshMinutes, reassessmentDays, autoReassessment }
}
const policy = reactive(settings())
const changes = computed(() => refreshChanges(props.detail, policy))
const question = (n: number) => props.detail.template.questions[n-1]
watch([decision, choices], () => { preview.value = undefined }, { deep: true, flush: 'sync' })
watch(busy, (value) => emit('active',value), { flush: 'sync' })
onBeforeUnmount(() => emit('active',false))
function load() {
  if (!eligible.value || props.locked) return
  return run(async () => {
    preview.value = undefined
    const value = await read<CompletionPlan>(base + '/completion')
    if (value.revision !== props.detail.revision || value.missing.some(gap => !question(gap.question))) {
      current.value = undefined
      error.value = '问卷已更新，请刷新评估后再补充证据。'
      return
    }
    current.value = value
    decision.value = ''
    choices.value = Object.fromEntries(value.missing.map(gap => [gap.question, []]))
  })
}
function savePolicy() {
  if (!owner.value || blocked.value || Object.keys(changes.value).length <= 1) return
  return run(async () => {
    const updated = await send<AssessmentDetail>(base + '/refresh-policy', changes.value, 'PUT')
    emit('saved', updated, '已更新事实刷新与复评设置。')
  })
}
function submit(apply: boolean) {
  const record = current.value
  if (!eligible.value || disabled.value || !record || record.revision !== props.detail.revision || (apply && !preview.value?.updated.length)) return
  return run(async () => {
    preview.value = undefined
    const result = await send<CompletionPlan>(base + '/completion', {
      revision: record.revision, applicable: applicable.value, evidence: evidence.value, apply,
    })
    if (result.applied !== apply || result.revision !== record.revision + Number(apply)) {
      current.value = undefined
      error.value = '评估状态已变化，请先刷新核对。'
      return
    }
    if (!apply) {
      preview.value = result
      return
    }
    current.value = undefined
    const detail = await read<AssessmentDetail>(base)
    emit('saved', detail, '已补充 ' + result.updated.length + ' 题，请继续核对答复并提交独立复核。')
  })
}
onMounted(load)
</script>
<template>
  <section class="assessment-assist ac-sheet" :aria-busy="busy">
    <header class="ac-bar">
      <div><h2>{{ detail.reassessesId ? '复评草稿与补证' : '事实刷新与补证' }}</h2>
        <p>{{ detail.refreshMode === 'automatic' ? '自动刷新' : '定时刷新' }} · 每 {{ detail.refreshMinutes }} 分钟 · {{ detail.autoReassessment ? '满足条件时自动创建 ' + detail.reassessmentDays + ' 天复评草稿' : '手动创建复评' }}</p>
        <p v-if="detail.reassessesId">原评估 #{{ detail.reassessesId }} 的报告与审核记录保持不变。</p>
      </div>
      <div class="ac-actions">
        <button type="button" v-if="eligible" class="ac-link" :disabled="blocked" @click="load">刷新候选证据</button>
        <button v-if="owner" type="button" class="button button-secondary" :disabled="blocked" :aria-expanded="editing" @click="editing = !editing; Object.assign(policy, settings())">{{ editing ? '收起设置' : '复评设置' }}</button>
      </div>
    </header>
    <p v-if="dirty" class="ac-warning">问卷有未保存的修改。请先保存答复，再调整设置或批量补证。</p>
    <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
    <form v-if="editing && owner" class="ac-form ac-inset ac-panel-divider" @submit.prevent="savePolicy">
      <fieldset :disabled="blocked">
        <div class="ac-fields">
          <label class="field">事实刷新<select v-model="policy.refreshMode"><option value="automatic">事实变化后提前刷新</option><option value="interval">固定间隔</option></select></label>
          <label class="field">刷新间隔（分钟）<input type="number" v-model.number="policy.refreshMinutes" min="5" max="43200" required /></label>
          <label class="field">复评期限（天）<input type="number" v-model.number="policy.reassessmentDays" min="1" max="365" required /></label>
        </div>
        <label class="ac-check"><input type="checkbox" v-model="policy.autoReassessment" />事实变化后自动准备复评草稿，已批准的报告保持冻结</label>
        <div class="ac-actions"><button class="button button-primary" type="submit" :disabled="Object.keys(changes).length <= 1">保存复评设置</button>
          <span class="ac-meta" v-if="detail.nextRefreshAt">当前下次刷新 {{ formatDate(detail.nextRefreshAt) }}</span></div>
      </fieldset>
    </form>
    <template v-if="current && eligible">
      <div class="ac-foot"><span>仅推荐 {{ formatDate(current.evidenceSince) }} 后与本次范围匹配且已核验的证据。{{ current.moreEvidence ? '只展示最近 200 条。' : '' }}</span>
        <a class="ac-link" :href="checkHref">前往安全检查取证</a></div>
      <div v-if="candidates.length" class="ac-scroll" tabindex="0" role="region" aria-label="待补充的评估项目">
        <table class="ac-table">
          <thead><tr><th>题号与核验事项</th><th>补充内容</th><th>问卷</th></tr></thead>
          <tbody><tr v-for="item in candidates" :key="item.question">
            <th scope="row">第 {{ item.question }} 题 · {{ question(item.question)?.title }}<small>{{ question(item.question)?.requirementCode }}</small></th>
            <td>
              <label v-if="item.kind === 'applicability'" class="field">
                <select v-model="decision" aria-label="评估适用范围" :disabled="blocked">
                  <option value="">暂不判断</option><option value="yes">已核实适用</option>
                  <option value="no" :disabled="detail.automaticApplicability?.state === 'applicable'">有证据支持不适用</option>
                </select>
                <small v-if="decision === 'no'">需同时选取范围依据对应的已核验证据。</small>
              </label>
              <template v-else-if="item.kind === 'evidence'">
                <span v-if="!item.candidateEvidenceIds?.length" class="ac-faint">暂无匹配证据，请先取证</span>
                <div v-else class="ac-grid-checks">
                  <label v-for="id in item.candidateEvidenceIds" :key="id" class="ac-check">
                    <input type="checkbox" v-model="choices[item.question]" :value="id" :disabled="blocked || (choices[item.question].length >= 25 && !choices[item.question].includes(id))" />
                    证据 #{{ id }}
                  </label>
                </div>
              </template>
              <span v-else>请在问卷中填写</span>
            </td>
            <td><button type="button" class="ac-link" :aria-label="'查看第 ' + item.question + ' 题'" @click="emit('question',question(item.question).key)">查看题目</button></td>
          </tr></tbody>
        </table>
      </div>
      <div class="ac-foot">
        <span v-if="preview" role="status">将补充 {{ preview.updated.length }} 题，剩余 {{ preview.missing.length }} 项缺口、{{ preview.risks }} 项风险。仅更新草稿。</span>
        <span v-else>{{ candidates.length ? '相同证据的引用将自动合并。' : '问卷当前无待补充项目。' }}</span>
        <div class="ac-actions" v-if="candidates.length">
          <button v-if="preview" class="ac-link" type="button" :disabled="blocked" @click="preview = undefined">取消预览</button>
          <button class="button button-primary" type="button" :disabled="disabled || (preview && !preview.updated.length)" @click="submit(Boolean(preview))">{{ preview ? '确认补入草稿' : '预览补充结果' }}</button>
        </div>
      </div>
    </template>
  </section>
</template>
