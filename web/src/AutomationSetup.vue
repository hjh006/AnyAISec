<script setup lang="ts">
import { computed, onMounted, ref, shallowRef } from 'vue'
import type { Workspace } from './api'
import { useWorkspaceTask } from './useWorkspaceTask'
import type { AISecurityBundle } from './ai-security'
import { slotLabels, type Setup, type SlotLabels } from './ai-onboarding'
import { resultKinds, type Readiness } from './market-review'
import GatewayBootstrap from './GatewayBootstrap.vue'
import ReceiptRegistration from './ReceiptRegistration.vue'
import ControlPreparation from './ControlPreparation.vue'
import RadialGauge from './RadialGauge.vue'
import Icon from './Icon.vue'

const props = defineProps<{ workspace: Workspace; section?: string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const { busy, run, read, error, notice } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const owner = computed(() => props.workspace.role === 'owner')
const setup = shallowRef<Setup>()
const live = shallowRef<Readiness>()
const labels = shallowRef<SlotLabels>({})
const generation = ref(0)
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const steps = [
  { id: 'prepare', title: '目录与证据', view: ControlPreparation },
  { id: 'intake', title: '回执登记', view: ReceiptRegistration },
  { id: 'gateway', title: '网关接入', view: GatewayBootstrap },
]
const step = computed(() => steps.find(item => item.id === props.section) || steps[0])
const slots = computed(() => step.value.id === 'prepare' || (setup.value?.publishedRevision && setup.value.publishedRevision === setup.value.draft.revision) ? labels.value : {})
function load(message = '') {
  return run(async () => {
    generation.value++
    setup.value = undefined
    labels.value = {}
    live.value = undefined
    notice.value = message
    live.value = await read<Readiness>('/ai-security/market-readiness?markets=auto')
    if (!owner.value) return
    const settings = await read<Setup>('/ai-security/automation/setup')
    if (settings.draft.revision > 0) {
      const bundle = await read<AISecurityBundle>('/ai-security')
      if (bundle.revision !== settings.draft.revision || bundle.publishedRevision !== settings.publishedRevision) {
        error.value = '读取时目录版本发生变化，请刷新后重新核对。'
        return
      }
      labels.value = slotLabels(bundle.configuration)
    }
    setup.value = settings
  })
}
onMounted(() => load())
</script>
<template>
  <div class="ac-stack">
    <section class="ac-sheet">
      <header class="ac-bar">
        <div><h2>AI 接入进度</h2><p v-if="setup">草稿 v{{ setup.draft.revision }} · {{ setup.publishedRevision ? '已发布 v' + setup.publishedRevision : '暂未发布' }} · {{ setup.gatewayRevision ? '网关 v' + setup.gatewayRevision : '网关待接入' }}</p>
          <p v-else-if="busy" role="status">正在核对已发布的目录…</p></div>
        <div class="ac-actions"><a class="ac-link" :href="home + 'ai-security/inventory'">AI 资产目录 <Icon name="arrow" /></a>
          <button class="button button-secondary" type="button" :disabled="busy" @click="load()">刷新进度</button>
        </div>
      </header>
      <div v-if="live" class="ac-monitor-hero">
        <div class="ac-market-kpi glass-spotlight" data-tone="blue">
          <div>
            <span>已发布启用应用</span>
            <strong>{{ live.coverage.publishedApps.toLocaleString('zh-CN') }}</strong>
            <small>当前发布目录覆盖范围</small>
          </div>
        </div>
        <div class="ac-market-kpi glass-spotlight" :data-tone="live.coverage.publishedApps && live.coverage.intakeReadyApps === live.coverage.publishedApps ? 'good' : 'warn'">
          <RadialGauge v-if="live.coverage.publishedApps > 0" :value="live.coverage.intakeReadyApps" :total="live.coverage.publishedApps" :size="48" :stroke="4.5" tone="blue" />
          <div>
            <span>回执接收容量可用</span>
            <strong>{{ live.coverage.intakeReadyApps }} <em>/ {{ live.coverage.publishedApps }}</em></strong>
            <small>客户侧已登记且留有名额</small>
          </div>
        </div>
        <div class="ac-market-kpi glass-spotlight" data-tone="teal">
          <RadialGauge v-if="live.coverage.publishedApps > 0" :value="live.coverage.reportingApps" :total="live.coverage.publishedApps" :size="48" :stroke="4.5" tone="teal" />
          <div>
            <span>近 {{ live.coverage.windowDays }} 天上报</span>
            <strong>{{ live.coverage.reportingApps }} <em>/ {{ live.coverage.publishedApps }}</em></strong>
            <small>已观测到客户侧来源信号</small>
          </div>
        </div>
        <div class="ac-market-kpi glass-spotlight" :data-tone="live.coverage.publishedApps && live.coverage.executionApps === live.coverage.publishedApps ? 'good' : 'violet'">
          <RadialGauge v-if="live.coverage.publishedApps > 0" :value="live.coverage.executionApps" :total="live.coverage.publishedApps" :size="48" :stroke="4.5" tone="good" />
          <div>
            <span>有真实执行回执</span>
            <strong>{{ live.coverage.executionApps }} <em>/ {{ live.coverage.publishedApps }}</em></strong>
            <small>观测时间与接收时间双重校验</small>
          </div>
        </div>
      </div>
      <div class="ac-foot" v-if="!owner">
        <span>目录准备、回执登记和初次配置网关由负责人操作。</span>
        <div class="ac-actions"><a class="ac-link" :href="home + 'ai-security?tab=evidence'">核对运行回执</a><a class="ac-link" :href="home + 'ai-gateway'">查看网关</a></div>
      </div>
    </section>
    <p v-if="error" role="alert" class="message message-error">{{ error }}</p>
    <p v-if="notice" role="status" class="message message-success">{{ notice }}</p>
    <template v-if="setup && owner">
      <nav class="ac-steps" aria-label="接入步骤">
        <a v-for="(item,index) in steps" :key="item.id" class="glass-spotlight" :aria-current="item.id === step.id ? 'step' : undefined"
          :href="home + 'automation-center?tab=setup&section=' + item.id"><span>0{{ index + 1 }}</span>{{ item.title }}</a>
      </nav>
      <component :is="step.view" :key="generation" :setup="setup" :workspace="workspace" :labels="slots"
        @session-expired="emit('sessionExpired')" @saved="load" />
    </template>
    <details class="ac-sheet ac-details" v-if="live">
      <summary>统一结果上报 · 近 {{ live.intake.windowDays }} 天</summary>
      <a class="ac-link ac-inset" :href="home + 'ai-gateway?tab=results'">查看结果明细与留存设置</a>
      <div class="ac-inset"><p class="ac-note">结果保留 {{ live.intake.retentionDays }} 天。{{ live.intake.truncated ? '仅显示最近一批，统计未覆盖全部记录。' : '' }}{{ live.intake.expiredPending ? '存在到期等待清理的结果。' : '' }}</p></div>
      <div class="ac-scroll" tabindex="0" role="region" aria-label="统一结果上报情况">
        <table class="ac-table"><thead><tr><th>结果类型</th><th>已接收</th><th>不完整</th></tr></thead>
          <tbody><tr v-for="group in live.intake.groups" :key="group.kind"><th scope="row">{{ resultKinds[group.kind] || group.kind }}</th><td>{{ group.received }}</td><td>{{ group.incomplete }}</td></tr></tbody>
        </table>
      </div>
    </details>
  </div>
</template>
