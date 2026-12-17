<script setup lang="ts">
import { computed } from 'vue'
import { modes, stamp, type DefenseProof } from './ai-defense'
const props = defineProps<{ proof: DefenseProof }>()
const reviewNames = { held:'隔离有效', clear:'当前未隔离', unavailable:'凭据或应用不可用' }
const steps = computed(() => {
  const p = props.proof
  return [
    { title: p.actorId ? '人工隔离' : '自动隔离', at:p.startedAt, hint:'' },
    { title: p.enforcedAt ? '实际请求被拒' : '未见拒绝回执', at:p.enforcedAt, hint: p.active ? '等待同一凭据的新请求' : '未采到隔离期内的请求' },
    { title: p.active ? '隔离中' : '隔离结束', at:p.releasedAt, hint:'预计 ' + stamp(p.until) + ' 解除' },
    { title: p.restoredAt ? '恢复已验证' : '未验证恢复', at:p.restoredAt, hint: p.active ? '解除后验证' : p.latest ? '等待新的成功调用' : '已有后续隔离' },
  ]
})
</script>

<template>
  <ol class="ops-proof-line" aria-label="隔离与恢复证据">
    <li v-for="step in steps" :key="step.title" :class="{ 'has-time': step.at }">
      <strong>{{ step.title }}</strong><small>{{ step.at ? stamp(step.at) : step.hint }}</small>
    </li>
  </ol>
  <div class="ops-proof-foot">
    <span v-if="proof.triggerRef">触发回执 #{{ proof.triggerRef }}</span>
    <span v-if="proof.receiptId">恢复回执 #{{ proof.receiptId }}</span>
    <span v-if="proof.revision">策略 v{{ proof.revision }}<template v-if="proof.policy"> · {{ modes[proof.policy.mode] }} · {{ proof.policy.windowMinutes }} 分钟内 {{ proof.policy.threshold }} 次</template><template v-else> · 无留存快照</template></span>
    <span v-if="proof.reviewAt && proof.reviewResult">上次配置核对 · {{ reviewNames[proof.reviewResult] }} · {{ stamp(proof.reviewAt) }}</span>
  </div>
</template>
