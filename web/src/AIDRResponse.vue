<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import type { Workspace } from './api'
import { modes } from './ai-defense'
import type { AIDRSnapshot } from './aidr'
import { useWorkspaceTask } from './useWorkspaceTask'
import DefenseProofSteps from './DefenseProofSteps.vue'
import Icon from './Icon.vue'

const props = defineProps<{ workspace: Workspace; snapshot: AIDRSnapshot; disabled: boolean }>()
const emit = defineEmits<{ reload: []; sessionExpired: [] }>()
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const { busy, error, notice, run, send } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const policy = computed(() => props.snapshot.policy)
const settings = computed(() => policy.value.settings)
const verifying = ref(0)
function verify(id: number) {
  if (busy.value || props.disabled || !props.snapshot.canOperate) return
  verifying.value = id
  void run(async () => {
    await send('/ai-defense/holds/' + id + '/review', {})
    emit('reload')
  }, '已核对隔离配置，未发起模型调用。')
}
watch(() => props.snapshot.generatedAt, () => {
  if (!busy.value) { error.value = notice.value = ''; verifying.value = 0 }
})
</script>

<template>
  <div class="tw-plans">
    <section class="ad-panel ad-padded">
      <div class="ad-between">
        <h2>网关响应策略</h2>
        <span class="ad-dot" :data-tone="!policy.current ? 'warn' : 'normal'">{{ policy.current ? modes[settings.mode] : '策略待复核' }}</span>
      </div>
      <p>只有受管网关核实的拒绝可以计入自动隔离。外部告警和调查建议不会直接停用凭据。隔离期间仅限制新准入和身份复核。</p>
      <dl class="ad-list ad-block">
        <div><dt>适用凭据</dt><dd>{{ settings.credentials?.length ?? 0 }} 个</dd></div>
        <div><dt>隔离条件</dt><dd>{{ settings.isolate ? settings.windowMinutes + ' 分钟内 ' + settings.threshold + ' 次 P1 拒绝' : '未配置' }}</dd></div>
        <div v-if="settings.isolate"><dt>时长与限额</dt><dd>{{ settings.holdMinutes }} 分钟 · 每小时最多 {{ settings.hourlyLimit }} 次</dd></div>
        <div><dt>文本脱敏复检</dt><dd>{{ settings.repairText ? modes[settings.mode] : '未配置' }}</dd></div>
      </dl>
      <div class="ad-actions">
        <a class="ad-button" :href="home + 'ai-defense?tab=policy'">{{ snapshot.canConfigure ? '预演与配置策略' : '查看策略' }}</a>
        <a class="ad-link" :href="home + 'ai-security/continuous-verification'">持续安全验证 <Icon name="arrow"/></a>
      </div>
    </section>
    <aside class="ad-panel ad-padded">
      <h2>预警与应急处置</h2>
      <p>打开已核验的网关预警，检查共同使用该凭据的客户端和最近的拒绝记录。负责人可在预警详情中临时隔离凭据。</p>
      <div class="ad-block">
        <a class="ad-link" :href="home + 'ai-defense'">核对网关预警 <Icon name="arrow"/></a>
        <a class="ad-link" :href="home + 'ai-gateway?tab=tasks'">核对或停止 Agent 任务 <Icon name="arrow"/></a>
        <a class="ad-link" :href="home + 'ai-defense?tab=work'">查看值班事项 <Icon name="arrow"/></a>
      </div>
    </aside>
  </div>
  <p v-if="notice" class="ad-note" role="status">{{ notice }}</p>
  <section class="ad-panel">
    <div class="ad-panel-head">
      <div><h2>隔离与恢复</h2><p>展示近 90 天最近 20 条隔离记录。解除后需要新的成功调用回执才能确认恢复。</p></div>
      <a class="ad-link" :href="home + 'ai-defense?tab=history'">全部响应记录 <Icon name="arrow"/></a>
    </div>
    <div v-if="!snapshot.proofs.length" class="ad-empty">
      <strong>尚无隔离记录</strong>
      <a class="ad-link" :href="home + 'ai-defense'">核对预警和人工处置 <Icon name="arrow"/></a>
    </div>
    <article v-for="p in snapshot.proofs" :key="p.id" class="ops-proof">
      <div class="ad-between">
        <div class="ad-flow"><strong>凭据 #{{ p.credentialId }}</strong><small>隔离 #{{ p.id }}</small></div>
        <div class="ad-actions">
          <button v-if="snapshot.canOperate && p.latest" class="ad-button" :disabled="disabled || busy" @click="verify(p.id)">核对配置</button>
          <a class="ad-link" :href="home + 'ai-defense/' + p.caseId">预警 #{{ p.caseId }} {{ p.active && snapshot.canConfigure ? '· 管理隔离' : '' }} <Icon name="arrow"/></a>
        </div>
      </div>
      <DefenseProofSteps :proof="p"/>
      <p v-if="verifying === p.id && error" class="ad-banner" role="alert">{{ error }}</p>
    </article>
  </section>
</template>
