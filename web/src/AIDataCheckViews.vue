<script setup lang="ts">
import { computed } from 'vue'
import type { AssessmentFact } from './assessments'
import { useScenarioContext } from './scenario-context'
import Icon from './Icon.vue'
import ScenarioFactCard from './ScenarioFactCard.vue'

const props = defineProps<{ slug: string; topic: 'assessment' | 'data' | 'suppliers-tools'; facts?: AssessmentFact[]; runtime: boolean; hasScope: boolean }>()
const { href } = useScenarioContext(props.slug)
const topics = {
  assessment: {
    title: 'AI 使用范围与适用条件',
    description: '核对服务对象、业务用途与处理的数据，确认本次使用范围。',
    groups: [
      { title: '服务对象与角色', icon: 'user', keys: ['application_service_audience', 'public_ai_service'] },
      { title: '业务用途与数据', icon: 'activities', keys: ['activity_purpose', 'application_data_categories', 'activity_safeguards'] },
    ],
    links: [{ label: '核对 AI 使用评估', page: 'assessments?kind=ai' }],
  },
  data: {
    title: '输入、知识库与输出配置',
    description: '按数据进入、检索和返回的环节核对当前配置。',
    groups: [
      { title: '输入与训练', icon: 'assets', keys: ['application_data_categories', 'application_training_use'] },
      { title: '知识库与检索', icon: 'classification', keys: ['application_knowledge_bases'] },
      { title: '输出与留存', icon: 'reports', keys: ['application_retention', 'application_region'] },
    ],
    links: [
      { label: '核对知识检索授权', page: 'ai-security?tab=rag' },
      { label: '核对运行时策略', page: 'runtime-policies' },
    ],
  },
  'suppliers-tools': {
    title: '模型服务与工具权限',
    description: '核对配置的供应商、处理地域和工具，沿实际接入的链路验证授权。',
    groups: [
      { title: '供应商与模型', icon: 'ai', keys: ['application_vendor', 'application_model', 'application_region'] },
      { title: '工具与数据用途', icon: 'integrations', keys: ['application_tools', 'application_training_use', 'application_retention'] },
    ],
    links: [
      { label: '核对渠道与提供方', page: 'ai-gateway?tab=providers' },
      { label: '核对 Agent 与 MCP 策略', page: 'ai-security?tab=agent' },
    ],
  },
}
const current = computed(() => topics[props.topic])
</script>

<template>
  <section class="ai-check-topic" aria-labelledby="ai-check-topic-title">
    <div class="ai-check-topic-heading">
      <div><h2 id="ai-check-topic-title">{{ current.title }}</h2><p>{{ current.description }}</p></div>
      <div class="ai-check-topic-tools">
        <a v-for="link in current.links" :key="link.page" class="table-link" :href="href(link.page, { task: topic })">{{ link.label }}<Icon name="external"/></a>
      </div>
    </div>
    <p v-if="runtime" class="ai-check-topic-empty">当前范围采用独立运行时来源。请在检查发现与证据清单核对当次观测。</p>
    <p v-else-if="!hasScope" class="ai-check-topic-empty">选择资产或处理活动后，可以核对该范围的来源事实。</p>
    <template v-else-if="facts">
      <p class="ai-check-topic-note">这里显示当前登记与来源事实。检查发现和证据清单保留运行时采用的快照。</p>
      <div class="ai-check-topic-facts">
        <ScenarioFactCard v-for="group in current.groups" :key="group.title" :title="group.title" :fact-keys="group.keys" :facts="facts" :icon="group.icon"/>
      </div>
    </template>
  </section>
</template>

<style scoped>
.ai-check-topic { min-width: 0; display: grid; gap: 12px; }
.ai-check-topic-heading { display: flex; justify-content: space-between; align-items: center; gap: 8px 20px; flex-wrap: wrap; }
.ai-check-topic h2 { margin: 0 0 4px; font-size: var(--type-section-title); }
.ai-check-topic p { margin: 0; color: var(--secondary); font-size: var(--type-meta); line-height: 1.65; }
.ai-check-topic-tools { display: flex; align-items: center; flex-wrap: wrap; gap: 4px 14px; }
.ai-check-topic-tools a { display: inline-flex; align-items: center; gap: 4px; min-height: 40px; }
.ai-check-topic-facts { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(190px, 100%), 1fr)); gap: 12px; }
.ai-check-topic-empty { padding: 8px 0; }
</style>
