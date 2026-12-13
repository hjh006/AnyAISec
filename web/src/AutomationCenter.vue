<script setup lang="ts">
import { computed } from 'vue'
import { roleLabels, type Workspace } from './api'
import AutomationOverview from './AutomationOverview.vue'
import AutomationMonitor from './AutomationMonitor.vue'
import AutomationMarkets from './AutomationMarkets.vue'
import AutomationListeners from './AutomationListeners.vue'
import AutomationSchedule from './AutomationSchedule.vue'
import AutomationSetup from './AutomationSetup.vue'
import IntegrationDirectory from './IntegrationDirectory.vue'
import AutomationArtifacts from './AutomationArtifacts.vue'
import NeuralMeshCanvas from './NeuralMeshCanvas.vue'
import Icon from './Icon.vue'
import './automation-center.css'

const props = defineProps<{ workspace: Workspace; tab?: string; section?: string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const tabs = [
  { id: 'overview', title: '运行总览', view: AutomationOverview },
  { id: 'monitor', title: 'AI 巡检', view: AutomationMonitor },
  { id: 'markets', title: '市场复核', view: AutomationMarkets },
  { id: 'setup', title: 'AI 接入', view: AutomationSetup },
  { id: 'listeners', title: '监听策略', view: AutomationListeners },
  { id: 'schedules', title: '采集计划', view: AutomationSchedule },
  { id: 'artifacts', title: '制品检查', view: AutomationArtifacts },
  { id: 'integrations', title: '接入目录', view: IntegrationDirectory },
]
const active = computed(() => tabs.find(item => item.id === props.tab) || tabs[0])
const roleLabel = computed(() => roleLabels[props.workspace.role] || props.workspace.role)
</script>

<template>
  <div class="auto-center">
    <header class="ac-header ac-hero-masthead">
      <NeuralMeshCanvas density="hero" />
      <div class="ac-hero-copy">
        <div class="ac-hero-kicker">
          <span class="ac-live-pill"><i aria-hidden="true"></i>客户侧编排与自动化巡检</span>
          <span class="ac-scope-pill">{{ workspace.name }} · {{ roleLabel }}</span>
        </div>
        <h1>自动化中心</h1>
        <p>实时聚合客户节点运行回执、AI 安全技术控制巡检、全球 249 市场交付预检与监听采集策略。</p>
      </div>
      <div class="ac-actions ac-hero-actions">
        <a class="button button-secondary" :href="home + 'automation'">采集任务</a>
        <a class="button button-primary" :href="home + 'discovery'"><Icon name="integrations" />{{ workspace.role === 'owner' ? '管理来源' : '查看来源' }}</a>
      </div>
    </header>
    <nav aria-label="自动化功能" class="workspace-tabs ac-main-tabs">
      <a v-for="item in tabs" :key="item.id"
        :href="home + 'automation-center' + (item === tabs[0] ? '' : '?tab=' + item.id)"
        :aria-current="active.id === item.id ? 'page' : undefined">{{ item.title }}</a>
    </nav>
    <component :is="active.view" :key="active.id" :workspace="workspace" :section="section"
      @session-expired="emit('sessionExpired')" />
  </div>
</template>
