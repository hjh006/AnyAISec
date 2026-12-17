<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, useId } from 'vue'
import { containDialogTab } from './dialog-keyboard'
import Icon from './Icon.vue'

const props = defineProps<{ title: string; hint?: string; side?: boolean; busy?: boolean }>()
const emit = defineEmits<{ close: [] }>()
const titleId = useId()
const dialog = ref<HTMLDialogElement>()
let trigger: HTMLElement | null
function close() { if (!props.busy) emit('close') }
onMounted(() => {
  trigger = document.activeElement instanceof HTMLElement ? document.activeElement : null
  dialog.value?.showModal()
})
onBeforeUnmount(() => {
  dialog.value?.close()
  if (trigger?.isConnected) trigger.focus({ preventScroll: true })
})
</script>
<template>
  <dialog ref="dialog" class="ad-dialog" :class="{ 'ad-side': side }" :aria-labelledby="titleId" @cancel.prevent="close" @keydown="containDialogTab">
    <header class="ad-dialog-head">
      <div>
        <small v-if="hint">{{ hint }}</small>
        <h2 :id="titleId">{{ title }}</h2>
      </div>
      <button class="ad-button" aria-label="关闭" autofocus :disabled="busy" @click="close"><Icon name="close" /></button>
    </header>
    <div class="ad-dialog-body"><slot/></div>
    <footer v-if="$slots.footer" class="ad-dialog-foot"><slot name="footer"/></footer>
  </dialog>
</template>
