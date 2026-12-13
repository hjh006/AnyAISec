<script setup lang="ts">
import { computed, ref, watch } from 'vue'

const props = defineProps<{ value: string; label: string; plain?: boolean }>()
const compact = computed(() => props.value.length > 22 && /^(?:[A-Z]{3,8} )?\/?(?:~|[a-z]+-|[a-f0-9]{20})[A-Za-z0-9_-]+$/.test(props.value))
const shortValue = computed(() => props.value.slice(0, 7) + '…' + props.value.slice(-5))
const expanded = ref(false)
watch(() => props.value, () => { expanded.value = false })
</script>

<template>
  <span v-if="plain && !compact">{{ value }}</span>
  <span v-else class="result-reference">
    <button v-if="compact" type="button" class="reference-toggle" :aria-expanded="expanded"
      :aria-label="(expanded ? '收起' : '展开') + label + ' ' + shortValue" :title="value" @click="expanded = !expanded">
      {{ expanded ? '收起' : shortValue }}
    </button>
    <code v-if="!compact || expanded" class="mono">{{ value }}</code>
  </span>
</template>

<style scoped>
.result-reference { display: grid; min-width: 0; gap: 4px; justify-items: start; }
.reference-toggle, .result-reference code {
  max-width: 100%; min-width: 0; overflow-wrap: anywhere; white-space: normal;
  line-height: 1.5; font-size: 12.5px; font-family: var(--font-apple-mono, var(--font-mono, monospace)); font-weight: 550;
}
.reference-toggle {
  display: inline-flex; align-items: center; gap: 5px;
  min-height: 26px; cursor: pointer; color: var(--accent); padding: 2px 9px;
  border: 1px solid color-mix(in srgb, var(--accent) 26%, var(--line));
  border-radius: 999px;
  text-align: left;
  background: color-mix(in srgb, var(--accent-soft) 68%, transparent);
  text-decoration: none;
  transition: background-color 150ms var(--ease-apple), border-color 150ms var(--ease-apple), color 150ms var(--ease-apple);
}
.reference-toggle:hover {
  color: var(--accent-hover);
  background: color-mix(in srgb, var(--accent-soft) 96%, transparent);
  border-color: color-mix(in srgb, var(--accent) 48%, var(--line));
}
</style>
