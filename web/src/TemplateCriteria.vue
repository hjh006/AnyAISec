<script setup lang="ts">
import type { TemplateItem } from './template'

defineProps<{ item: TemplateItem }>()
</script>

<template>
  <dl class="template-criteria">
    <div><dt>适用条件</dt><dd class="text-block">{{ item.applicability }}</dd></div>
    <div><dt>取证要求</dt><dd class="text-block">{{ item.evidenceRequirements }}</dd></div>
    <div><dt>验收标准</dt><dd class="text-block">{{ item.acceptanceCriteria }}</dd></div>
  </dl>
</template>

<style scoped>
.template-criteria {
  display: grid;
  gap: 12px;
  margin: 14px 0 0;
}
.template-criteria > div {
  display: grid;
  grid-template-columns: 76px minmax(0, 1fr);
  gap: 12px;
  align-items: start;
  padding-bottom: 12px;
  border-bottom: 1px solid color-mix(in srgb, var(--line) 74%, transparent);
}
.template-criteria > div:last-child {
  border-bottom: 0;
  padding-bottom: 0;
}
.template-criteria dt {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  padding: 2px 8px;
  border-radius: 7px;
  background: var(--accent-soft);
  border: 1px solid color-mix(in srgb, var(--accent) 24%, transparent);
  font-size: 12px;
  color: var(--accent);
  line-height: 1.5;
  font-weight: 640;
}
.template-criteria dd {
  margin: 0;
  font-size: 12.5px;
  line-height: 1.72;
  color: var(--ink);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.template-criteria dd:empty::after {
  content: '待填写';
  color: var(--secondary);
}
</style>
