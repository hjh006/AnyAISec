<script setup lang="ts">
import { computed, ref } from 'vue'
import { retestLabels, targetName, type VerificationRun } from './ai-continuous-verification'
import { formatDate, workspacePath, type Workspace } from './api'

const props = defineProps<{ workspace: Workspace; run: VerificationRun; runs: VerificationRun[]; canRun: boolean; busy: boolean }>()
const emit = defineEmits<{ open: [id: number]; verify: [] }>()
const base = workspacePath(props.workspace.slug) + '/ai-security/runtime-evidence/'
const review = computed(() => props.run.retest)
const unresolved = ref(false)
const items = computed(() => review.value?.items.filter(item => !unresolved.value || item.status !== 'recovered') ?? [])
const limit = ref(6)
const kindLabels = { probe: '策略探针', coverage: '覆盖缺口', runtime: '运行回执', execution: '执行核查', pack: '固定回归包' }
</script>

<template>
  <section v-if="review" class="panel" aria-labelledby="verification-retest">
    <div class="panel-heading">
      <div>
        <h2 id="verification-retest">整改复测</h2>
        <p>验证 #{{ run.id }} · 未结 {{ review.open }} 项 · 复测通过 {{ review.recovered }} 项</p>
      </div>
      <a class="table-link" :href="'#/' + encodeURIComponent(workspace.slug) + '/ai-defense/run/' + run.id + '?tab=work'">核对关联的值班事项</a>
      <button v-if="canRun && run.id === runs[0]?.id && review.open" type="button" class="button button-secondary"
              :disabled="busy" @click="emit('verify')">重新验证全部未结项</button>
    </div>
    <p v-if="review.truncated" class="message message-warning" role="status">复测范围已达上限，仅核对保留的项目。请结合原始记录检查其他未结项。</p>
    <div v-if="review.items.length" class="assurance-body">
      <p class="field-hint">每轮验证复核未结项。策略整改需发布新配置并通过基线，运行证据需核对新的回执。未知执行与回执冲突需要独立复核，不会重试工具。移除权限范围或停用能力不会自动判定整改通过。</p>
      <div v-if="review.open && review.recovered" class="page-actions">
        <label><input v-model="unresolved" type="checkbox" @change="limit = 6" /> 只看未结项</label>
      </div>
      <article v-for="(item, i) in items.slice(0, limit)" :key="i" class="retest-item">
        <span class="badge" :class="item.status === 'recovered' ? 'status-verified' : item.status === 'failed' ? 'status-critical' : 'status-needs_work'">{{ retestLabels[item.status] }}</span>
        <div>
          <strong>{{ kindLabels[item.kind] }} · {{ targetName(run, item) }}</strong>
          <span v-if="item.applicationRef" class="table-secondary">应用引用 {{ item.applicationRef }}</span>
          <span v-if="item.scopeRef && (item.kind === 'execution' || item.status === 'unverified')" class="table-secondary mono" :title="item.scopeRef">{{ item.kind === 'execution' ? '尝试' : '原范围' }} …{{ item.scopeRef.slice(-12) }}</span>
        </div>
        <div class="page-actions">
          <span v-if="item.receiptUnavailable" class="field-hint">回执 #{{ item.receiptId }} 已不可查</span>
            <a v-else-if="item.receiptId" class="table-link" :href="base + item.receiptId" target="_blank" rel="noopener">回执 #{{ item.receiptId }} · JSON</a>
          <button v-if="item.originRunId && runs.some(r => r.id === item.originRunId)" class="table-link" type="button" @click="emit('open', item.originRunId)">首次发现 #{{ item.originRunId }}</button>
          <span v-else-if="item.originStatus === 'expired'" class="field-hint">首次记录已到期</span>
          <span v-else-if="item.originRunId" class="field-hint">首次发现 #{{ item.originRunId }} · {{ item.firstSeen ? formatDate(item.firstSeen) + ' · 仅保留摘要' : '完整报告已轮换' }}</span>
          <span v-else class="field-hint">本次发现</span>
        </div>
      </article>
      <button v-if="items.length > limit" type="button" class="table-link" @click="limit += 12">查看更多复测项（剩余 {{ items.length - limit }} 项）</button>
    </div>
    <p v-else class="assurance-body field-hint">此轮没有已登记的复测项，请同时核对基线和运行回执覆盖范围。</p>
  </section>
</template>

<style scoped>
.retest-item {
  border-top: 1px solid var(--line);
  padding-top: 10px;
  font-size: var(--type-meta);
  display: grid;
  grid-template-columns: 6.5rem minmax(0, 1fr) auto;
  justify-items: start;
  align-items: center;
  gap: 8px 12px;
}
@media (max-width: 58rem) {
  .retest-item { grid-template-columns: max-content minmax(0, 1fr); }
  .retest-item .page-actions { grid-column: 1 / -1; }
}
</style>
