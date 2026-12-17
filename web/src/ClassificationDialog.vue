<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, useId } from 'vue'
import { containDialogTab } from './dialog-keyboard'
import Icon from './Icon.vue'

const props = defineProps<{ title: string; subtitle?: string; busy?: boolean; wide?: boolean }>()
const emit = defineEmits<{ close: [] }>()
const modal = ref<HTMLDialogElement>()
const titleId = useId()
let trigger: HTMLElement | null
function dismiss() {
  if (!props.busy) emit('close')
}
onMounted(() => {
  trigger = document.activeElement instanceof HTMLElement ? document.activeElement : null
  modal.value?.showModal()
})
onBeforeUnmount(() => {
  modal.value?.close()
  if (trigger?.isConnected) trigger.focus({ preventScroll: true })
})
</script>

<template>
  <dialog ref="modal" class="cl-dialog" :class="{ 'is-wide': wide }" :aria-labelledby="titleId"
          @cancel.prevent="dismiss" @keydown="containDialogTab">
    <header class="cl-dialog-head">
      <div>
        <h2 :id="titleId">{{ title }}</h2>
        <p v-if="subtitle">{{ subtitle }}</p>
      </div>
      <button type="button" class="cl-icon-button" aria-label="关闭" :disabled="busy" autofocus @click="dismiss"><Icon name="close"/></button>
    </header>
    <div class="cl-dialog-body"><slot/></div>
    <footer v-if="$slots.footer" class="cl-dialog-foot"><slot name="footer"/></footer>
  </dialog>
</template>
