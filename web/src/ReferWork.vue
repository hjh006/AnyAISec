<script setup lang="ts">
import { ref } from 'vue'
import type { Workspace } from './api'
import { useWorkspaceTask } from './useWorkspaceTask'
import { type SecurityWork, workStates } from './security-work'
const props = defineProps<{ workspace: Workspace; kind:'event'|'data_case'|'finding'; id:number }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const { send,run,busy,error } = useWorkspaceTask(props.workspace,() => emit('sessionExpired'))
const saved = ref<SecurityWork>()
function refer() {
  const id=props.id
  void run(async () => {
    const result = await send<SecurityWork>('/ai-defense/work',{kind:props.kind,id})
    if (result.kind === props.kind && result.sourceId === props.id && result.caseId) saved.value=result
  })
}
</script>

<template>
  <div v-if="['owner','operator'].includes(workspace.role)" class="refer-work">
    <a v-if="saved && saved.sourceId === id" class="table-link" :href="'#/'+encodeURIComponent(workspace.slug)+'/ai-defense/case/'+saved.caseId+'?tab=work'">
      待办 #{{ saved.id }} · {{ workStates[saved.state] }} · 查看处理记录
    </a>
    <button v-else class="button button-secondary" type="button" :disabled="busy" @click="refer">{{ busy ? '正在核对…' : '转入值班待办' }}</button>
    <span v-if="error" role="alert" class="message message-error">{{ error }}</span>
  </div>
</template>
<style scoped>.refer-work { margin-block: 8px; overflow-wrap: anywhere; }</style>
