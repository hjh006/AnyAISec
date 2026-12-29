<script setup lang="ts">
import { investigationModule } from './investigation-module.ts'
import { computed, ref } from 'vue'
import { InputError, formatDate, type Workspace } from './api'
import { validAutomation, type AIDRAutomation, type TracewingSnapshot } from './aidr'
import { useWorkspaceTask } from './useWorkspaceTask'
import DefenseDialog from './DefenseDialog.vue'
import Icon from './Icon.vue'

const props = defineProps<{ workspace: Workspace; snapshot: TracewingSnapshot; disabled: boolean }>()
const emit = defineEmits<{ reload: []; sessionExpired: [] }>()
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const { busy, error, notice, run, send } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const plan = computed(() => props.snapshot.automation)
const proposed = ref<{revision: number; enabled: boolean}>()
function confirm() {
  error.value = notice.value = ''
  proposed.value = { revision: plan.value.revision, enabled: !plan.value.enabled }
}
function save() {
  const input = proposed.value
  if (busy.value || !input || !props.snapshot.canConfigure || props.disabled || input.revision !== plan.value.revision) return
  void run(async () => {
    const next = await send<AIDRAutomation>('/ai-security/tracewing/automation', input, 'PUT')
    if (!validAutomation(next) || next.enabled !== input.enabled || next.revision <= input.revision)
      throw new InputError('设置版本待核实，请刷新后核对。')
    proposed.value = undefined
    emit('reload')
  }, input.enabled ? '自动调查已开启。' : '自动调查已关闭。')
}
</script>

<template>
  <div class="tw-plans">
    <section class="ad-panel ad-padded">
      <div class="ad-between">
        <h2>P1 自动调查</h2>
        <span class="ad-dot" :data-tone="plan.enabled ? 'good' : 'normal'">{{ plan.enabled ? '已开启' : '未开启' }}</span>
      </div>
      <p>后台按分钟核验当前防护配置和近 24 小时的运行证据，对未建档的 P1 线索发起调查，每轮最多调查 10 条。自动调查使用离线规则生成记录，不执行工具或隔离操作。</p>
      <dl class="ad-list ad-block">
        <div><dt>上次执行</dt><dd>{{ plan.lastRunAt ? formatDate(plan.lastRunAt,true) : '尚无记录' }}</dd></div>
        <div><dt>下次计划</dt><dd>{{ plan.nextRunAt ? formatDate(plan.nextRunAt,true) : '未安排' }}</dd></div>
      </dl>
      <div v-if="plan.workerFailures" class="ad-banner">
        连续失败 {{ plan.workerFailures }} 次<span v-if="plan.workerRetryAt">{{ formatDate(plan.workerRetryAt,true) }} 后重试</span>
      </div>
      <div class="ad-between">
        <button v-if="snapshot.canConfigure" class="ad-button ad-primary" :disabled="busy || disabled" @click="confirm">{{ plan.enabled ? '关闭自动调查' : '开启自动调查' }}</button>
        <small v-else>由工作区负责人设置。</small>
        <a class="ad-link" :href="home + investigationModule.path">调查记录 <Icon name="arrow"/></a>
      </div>
    </section>
    <aside class="ad-panel ad-padded">
      <h2>调查与复核</h2>
      <p>每条调查保留建档时的依据和研判结果。同一组线索只建档一次，后续新的命中可分别调查。</p>
      <div class="ad-block">
        <h3>记录与处置分开核对</h3>
        <p>计划只新增调查记录。草稿策略回归、线索复核和结案由有权限的成员发起，工具审批与凭据隔离仍由各自的策略控制。</p>
        <a class="ad-link" :href="home + 'ai-security/continuous-verification'">查看持续安全验证 <Icon name="arrow"/></a>
      </div>
    </aside>
  </div>
  <p v-if="notice" class="ad-note" role="status">{{ notice }}</p>
  <DefenseDialog v-if="proposed" :busy="busy" :title="proposed.enabled ? '开启 P1 自动调查' : '关闭 P1 自动调查'" @close="proposed = undefined">
    <p v-if="proposed.enabled">启动后，后台可对防护核验和近 24 小时运行证据中的 P1 线索自动建档，包括外部来源上报的高优先级告警。记录遵循工作区保留期限。</p>
    <p v-else>后续线索改为手动调查。已保存的调查记录将按原有保留期限保留。</p>
    <p>此操作不改变现有网关策略或已生效的隔离。</p>
    <div v-if="error" role="alert" class="ad-banner">{{ error }} 请关闭对话框并刷新，核对配置。</div>
    <div v-else-if="plan.revision !== proposed.revision" class="ad-banner" role="alert">设置版本已变化，请关闭并重新核对。</div>
    <template #footer>
      <button class="ad-button" :disabled="busy" @click="proposed = undefined">取消</button>
      <button class="ad-button ad-primary" :disabled="busy || disabled || !!error || plan.revision !== proposed.revision" @click="save">{{ proposed.enabled ? '确认开启' : '确认关闭' }}</button>
    </template>
  </DefenseDialog>
</template>
