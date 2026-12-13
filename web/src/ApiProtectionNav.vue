<script setup lang="ts">
import { useScenarioContext } from './scenario-context'

const props = defineProps<{ slug: string; current: 'contract' | 'runtime' | 'policies' }>()
const { href } = useScenarioContext(props.slug)
const sections = [
  { id: 'contract', label: '契约扫描', path: 'api-security' },
  { id: 'runtime', label: '运行时观测', path: 'api-security/runtime' },
  { id: 'policies', label: '检测策略', path: 'runtime-policies' },
] as const
</script>

<template>
  <nav class="workspace-tabs api-context-tabs api-protection-nav" aria-label="应用 API 防护">
    <a v-for="section in sections" :key="section.id" :href="href(section.path)" :aria-current="current === section.id ? 'page' : undefined">{{ section.label }}</a>
  </nav>
</template>

<style scoped>
.api-protection-nav { margin-block-end: var(--section-gap); }
</style>
