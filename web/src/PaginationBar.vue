<script setup lang="ts">
import Icon from './Icon.vue'

withDefaults(defineProps<{
  label: string
  previousDisabled: boolean
  nextDisabled: boolean
  previousLabel?: string
  nextLabel?: string
}>(), {
  previousLabel: '上一页',
  nextLabel: '下一页',
})

defineEmits<{ previous: []; next: [] }>()
</script>

<template>
  <nav class="pagination" :aria-label="label">
    <p class="pagination-summary" role="status" aria-atomic="true"><slot /></p>
    <div v-if="$slots.size" class="pagination-size"><slot name="size" /></div>
    <div class="pagination-actions">
      <button class="button button-secondary" type="button" :disabled="previousDisabled" @click="$emit('previous')">
        <Icon class="pagination-previous" name="chevron" />{{ previousLabel }}
      </button>
      <button class="button button-secondary" type="button" :disabled="nextDisabled" @click="$emit('next')">
        {{ nextLabel }}<Icon name="chevron" />
      </button>
    </div>
    <div v-if="$slots.actions" class="pagination-actions"><slot name="actions" /></div>
  </nav>
</template>

<style>
.pagination,.pagination-more {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px 16px;
  padding: 12px var(--card-inline, 20px);
  border-block-start: 1px solid color-mix(in srgb, var(--line) 78%, transparent);
  background: color-mix(in srgb, var(--surface-subtle) 54%, transparent);
}
.pagination:last-child,.pagination-more:last-child {
  border-radius: 0 0 calc(var(--radius, 16px) - 1px) calc(var(--radius, 16px) - 1px);
}
.pagination-summary {
  flex: 1 1 15rem;
  min-width: 0;
  margin: 0;
  color: var(--secondary);
  font-size: 12.5px;
  line-height: 1.55;
  font-variant-numeric: tabular-nums;
  overflow-wrap: anywhere;
}
.pagination-summary strong { color: var(--ink); font-weight: 650; }
.pagination-actions,.pagination-size label { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.pagination-size label { color: var(--secondary); font-size: 12.5px; font-weight: 560; }
.pagination-size select { min-height: 36px; padding: 4px 36px 4px 12px; font-size: 12.5px; }
.pagination-actions { max-width: 100%; }
.pagination-actions .button {
  min-height: 36px;
  padding: 5px 13px;
  border-radius: 999px;
  font-size: 12.5px;
}
.pagination-actions .button .icon {
  transition: transform 160ms var(--ease-apple, ease);
}
.pagination-actions .button:hover:not(:disabled) .icon:not(.pagination-previous) {
  transform: translateX(2px);
}
.pagination-actions .button:hover:not(:disabled) .pagination-previous {
  transform: translateX(-2px);
}
.pagination-previous { rotate: 180deg; }
.pagination-actions .button:disabled .icon { opacity: .48; }
@media (max-width: 600px) {
  .pagination,.pagination-more { padding: 12px 14px; gap: 8px 12px; }
  .pagination-summary { flex-basis: 100%; }
  .pagination-actions .button,
  .pagination-size select { min-height: 44px; }
}
@media (prefers-reduced-motion: reduce) {
  .pagination-actions .button:hover:not(:disabled) .icon:not(.pagination-previous),
  .pagination-actions .button:hover:not(:disabled) .pagination-previous {
    transform: none;
  }
}
</style>
