<script setup lang="ts">
import { computed } from 'vue'
import type { Workspace } from './api'
import { useScenarioContext } from './scenario-context'
import ClassificationKnowledgePanel from './ClassificationKnowledgePanel.vue'
import ClassificationTrainingPanel from './ClassificationTrainingPanel.vue'
import BrowserAnnotationsPanel from './BrowserAnnotationsPanel.vue'
import './automation-center.css'

const props = defineProps<{workspace: Workspace; tab: string}>()
const emit = defineEmits<{sessionExpired: []}>()
const {href} = useScenarioContext(props.workspace.slug)
const tabs = [
  { id: 'fields', title: '字段映射', view: BrowserAnnotationsPanel },
  { id: 'knowledge', title: '标准引用', view: ClassificationKnowledgePanel },
  { id: 'models', title: '模型与评估', view: ClassificationTrainingPanel },
]
const active = computed(() => tabs.find(tab => tab.id === props.tab) || tabs[0])
</script>
<template>
  <div class="ac-workbench ac-stack">
    <header class="ac-header"><div><h1>分类辅助工具</h1><p>核对字段映射、参考标准和模型建议，由经办人确认最终分类。</p></div>
      <a class="button button-secondary" :href="href('classification')">返回分类分级</a>
    </header>
    <nav class="workspace-tabs" aria-label="分类辅助工具">
      <a v-for="item in tabs" :key="item.id" :aria-current="item.id === active.id ? 'page' : undefined" :href="href('classification/tools?tab=' + item.id)">{{ item.title }}</a>
    </nav>
    <component :is="active.view" :workspace="workspace" @session-expired="emit('sessionExpired')" />
  </div>
</template>
