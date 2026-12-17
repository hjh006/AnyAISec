<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { request, workspacePath } from './api'
import { showToast } from './toast'
import type { DefenseCases } from './ai-defense'

const props = defineProps<{ slug: string }>()
const pending = ref<number>()
let previous = 0
let timer = 0
let ctrl: AbortController | undefined
async function update() {
  if (ctrl || document.hidden) return
  ctrl = new AbortController()
  try {
    const result = await request<DefenseCases>(workspacePath(props.slug) + '/ai-defense/cases?state=active&priority=1&page=1&limit=1', { signal:ctrl.signal })
    if (ctrl.signal.aborted) return
    const latest = result.items[0]?.id ?? 0
    if (pending.value != null && result.total && (result.total > pending.value || latest > previous) && !document.querySelector('dialog[open]')) {
      showToast({ tone:'warning', title:'防护中心有新的 P1 预警', detail:'当前有 ' + result.total + ' 条高优先级预警未结案。' })
    }
    pending.value = result.total
    previous = Math.max(previous,latest)
  } catch { pending.value = undefined }
  finally { ctrl = undefined }
}
onMounted(() => {
  void update()
  document.addEventListener('visibilitychange',update)
  timer = window.setInterval(update,60000)
})
onBeforeUnmount(() => {
  ctrl?.abort()
  window.clearInterval(timer)
  document.removeEventListener('visibilitychange',update)
})
</script>
<template>
  <span v-if="pending" class="defense-inbox" :aria-label="pending + ' 条 P1 预警未结案'" :title="pending + ' 条 P1 预警未结案'">
    P1 {{ pending > 99 ? '99+' : pending }}
  </span>
</template>
<style>
.defense-inbox {
  display:inline-flex; flex:none; align-items:center; margin-left:auto; padding:2px 6px; white-space:nowrap;
  border-radius:6px; font-size:12px; line-height:1.45; font-weight:650; color:#b6251d; background:#fee9e7;
  font-variant-numeric:tabular-nums;
}
[data-theme='dark'] .defense-inbox { color:#ffb3ab; background:#532126; }
.workspace-sidebar.is-collapsed .defense-inbox { position:absolute; width:8px; height:8px; top:9px; right:9px; font-size:0; padding:0; background:#ee4238; }
</style>
