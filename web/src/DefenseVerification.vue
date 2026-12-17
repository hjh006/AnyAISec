<script setup lang="ts">
import { ref } from 'vue'
import type { Workspace } from './api'
import type { DefenseProof } from './ai-defense'
import type { DefenseQuestion } from './defense-operations'
import { useDefensePage } from './useDefensePage'
import { useWorkspaceTask } from './useWorkspaceTask'
import DefensePager from './DefensePager.vue'
import DefenseProofSteps from './DefenseProofSteps.vue'
const props = defineProps<{ workspace:Workspace; asOf:string }>()
const emit = defineEmits<{ inspect:[number,number?]; consult:[DefenseQuestion]; sessionExpired:[] }>()
const { rows, page, next, move, load, loading, error } = useDefensePage<DefenseProof>(
  props.workspace.slug,'proofs',() => props.asOf,() => emit('sessionExpired'))
const { run, send, busy, error:reviewError, notice } = useWorkspaceTask(props.workspace,() => emit('sessionExpired'))
const active = ref(0)
const editable = ['owner','operator'].includes(props.workspace.role)
function review(p:DefenseProof) {
  active.value = p.id
  void run(async () => {
    await send('/ai-defense/holds/' + p.id + '/review',{})
    await load()
  }, '已核对隔离配置，未向模型发送请求。')
}
function anchor(p:DefenseProof) {
  return Date.parse(p.startedAt) > Date.parse(props.asOf) - 7*86400000 ? p.triggerRef : undefined
}
</script>
<template>
  <section v-if="rows.length || error || loading || page > 1" class="ad-panel">
    <div class="ad-panel-head">
      <div><h2>处置验证</h2><p>核对配置只读取隔离状态。恢复验证需要解除后新发起、成功执行且未命中缓存的网关调用。</p></div>
    </div>
    <article v-for="proof in rows" :key="proof.id" class="ops-proof">
      <div class="ad-between">
        <div class="ad-flow">
          <strong>凭据 #{{ proof.credentialId }}</strong>
          <small>隔离 #{{ proof.id }}</small>
          <button class="ad-link" @click="emit('inspect',proof.caseId,anchor(proof))">预警 #{{ proof.caseId }} ↗</button>
        </div>
        <div v-if="editable && proof.latest" class="ad-actions">
          <button class="ad-link" @click="emit('consult',{intent:'impact',credentialId:proof.credentialId})">评估影响</button>
          <button class="ad-button" :disabled="busy || loading" @click="review(proof)">{{ active === proof.id && busy ? '核对中…' : '核对配置' }}</button>
        </div>
      </div>
      <DefenseProofSteps :proof="proof" />
      <p v-if="active === proof.id && reviewError" role="alert">{{ reviewError }}</p>
      <p v-if="active === proof.id && notice" role="status">{{ notice }}</p>
    </article>
    <DefensePager :page="page" :days="90" :size="5" :next="next" :loading="loading || busy" :error="error" @move="move" @reload="load()" />
  </section>
</template>
