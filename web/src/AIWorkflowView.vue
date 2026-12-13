<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Workspace } from './api'
import AIActivityScope from './AIActivityScope.vue'
import { aiWorkflows, workflowEvidenceScope, type AIWorkflowEvidenceScope, type AIWorkflowKind } from './ai-workflows'
import Icon from './Icon.vue'
import { useScenarioContext, withAIWorkflow } from './scenario-context'

const props = defineProps<{ workspace: Workspace; kind: AIWorkflowKind }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const workflow = computed(() => aiWorkflows[props.kind])
const { context, href } = useScenarioContext(props.workspace.slug)
const activityEvidence = ref<AIWorkflowEvidenceScope | null>(null)
const evidence = computed(() => workflowEvidenceScope(context.value, activityEvidence.value))
const evidenceHint = computed(() => {
  if (evidence.value.status === 'checking') return '正在核对应用关联'
  if (evidence.value.status === 'historical') return '应用关联已转为历史，请重新确认'
  return '需要已确认的 AI 活动和应用关联'
})

function actionHref(path: string) {
  if (path === 'ai-security?tab=evidence' && evidence.value.status !== 'workspace') {
    return evidence.value.status === 'current' ? evidence.value.href : ''
  }
  return href(withAIWorkflow(path, props.kind))
}

function jumpToStage(id: string) {
  document.getElementById('workflow-' + id)?.scrollIntoView({ behavior: 'smooth', block: 'center' })
}
</script>

<template>
  <div class="section-stack ai-workflow" :class="`ai-workflow--${kind}`">
    <header class="page-header workflow-header">
      <div class="workflow-header-copy">
        <span class="workflow-live-pill">
          <i aria-hidden="true"></i>{{ kind === 'data' ? 'AI 数据安全治理闭环' : 'AI 运行时安全控制平面' }}
        </span>
        <h1>{{ workflow.title }}</h1>
        <p>{{ workflow.description }}</p>
      </div>
      <nav class="workflow-stage-nav" aria-label="阶段快速定位">
        <button
          v-for="(section, index) in workflow.sections"
          :key="section.id"
          type="button"
          class="workflow-stage-chip glass-spotlight"
          @click="jumpToStage(section.id)"
        >
          <span class="workflow-stage-num">0{{ index + 1 }}</span>
          <span class="workflow-stage-name">{{ section.title }}</span>
        </button>
      </nav>
    </header>

    <div class="workflow-body">
      <div class="workflow-sections">
        <section v-for="(section, index) in workflow.sections" :key="section.id" class="panel workflow-section glass-spotlight" :aria-labelledby="'workflow-' + section.id">
          <div class="workflow-section-content">
            <span class="workflow-section-icon"><Icon :name="section.icon" :label="section.title" /></span>
            <div class="workflow-section-head">
              <div class="workflow-title-row">
                <h2 :id="'workflow-' + section.id">{{ section.title }}</h2>
                <span class="workflow-step-tag" aria-hidden="true">STEP 0{{ index + 1 }}</span>
              </div>
              <p>{{ section.description }}</p>
            </div>
            <ul class="workflow-actions">
              <li v-for="action in section.actions" :key="action.path">
                <a v-if="actionHref(action.path)" :href="actionHref(action.path)">{{ action.label }}<Icon name="chevron" /></a>
                <span v-else class="workflow-action-unavailable" role="link" aria-disabled="true">
                  {{ action.label }}<small>{{ evidenceHint }}</small>
                </span>
              </li>
            </ul>
            <details v-if="section.related?.length" class="workflow-related">
              <summary>相关操作</summary>
              <ul>
                <li v-for="action in section.related" :key="action.path">
                  <a v-if="actionHref(action.path)" :href="actionHref(action.path)">{{ action.label }}<Icon name="chevron" /></a>
                  <span v-else class="workflow-action-unavailable" role="link" aria-disabled="true">
                    {{ action.label }}<small>{{ evidenceHint }}</small>
                  </span>
                </li>
              </ul>
            </details>
          </div>
        </section>
      </div>
      <AIActivityScope :workspace="workspace" :workflow="kind" @evidence-scope="activityEvidence = $event" @session-expired="emit('sessionExpired')" />
    </div>
  </div>
</template>

<style scoped>
.ai-workflow { min-width: 0; container-type: inline-size; }
.workflow-header {
  display: grid !important;
  grid-template-columns: minmax(0, 1.25fr) minmax(260px, 0.95fr);
  align-items: center;
  gap: 16px 24px;
}
.workflow-header-copy { min-width: 0; }
.workflow-stage-nav {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 8px;
  min-width: 0;
}
.workflow-stage-chip {
  position: relative;
  overflow: hidden;
  display: flex;
  align-items: center;
  gap: 9px;
  min-height: 42px;
  padding: 8px 12px;
  border: 1px solid var(--card-border);
  border-radius: 12px;
  background: color-mix(in srgb, var(--surface-solid) 84%, transparent);
  box-shadow: var(--card-specular);
  color: var(--ink);
  font: inherit;
  font-size: 12.5px;
  font-weight: 600;
  text-align: start;
  cursor: pointer;
  transition: transform 170ms var(--ease-apple), border-color 170ms var(--ease-apple), background-color 170ms var(--ease-apple);
}
.workflow-stage-chip:hover {
  transform: translateY(-1.5px);
  border-color: var(--spot-border);
  background: color-mix(in srgb, var(--accent-soft) 58%, var(--surface-solid));
}
.workflow-stage-num {
  flex: none;
  display: inline-grid;
  place-items: center;
  width: 24px;
  height: 24px;
  border-radius: 7px;
  background: color-mix(in srgb, var(--accent) 16%, transparent);
  color: var(--accent);
  font-family: var(--mono);
  font-size: 12px;
  font-weight: 700;
}
.ai-workflow--data .workflow-stage-num {
  background: color-mix(in srgb, var(--teal) 12%, transparent);
  color: color-mix(in srgb, var(--teal) 70%, var(--ink));
}
.workflow-stage-name {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.workflow-live-pill {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
  padding: 4px 12px;
  border: 1px solid var(--card-border);
  border-radius: 999px;
  background: color-mix(in srgb, var(--surface-elevated) 78%, transparent);
  color: var(--accent);
  font-size: 12px;
  font-weight: 600;
  letter-spacing: 0.02em;
  box-shadow: var(--card-specular);
}
.workflow-live-pill i {
  width: 7px;
  height: 7px;
  border-radius: 50%;
  background: var(--teal);
  box-shadow: 0 0 10px var(--teal);
}
.ai-workflow--security .workflow-live-pill i {
  background: var(--primary);
  box-shadow: 0 0 10px var(--primary);
}
.workflow-body { display: grid; grid-template-columns: minmax(0, 1.75fr) minmax(285px, 1fr); gap: 18px; align-items: start; }
.workflow-body > :last-child { position: sticky; top: var(--sticky-offset, 76px); max-height: calc(100dvh - var(--sticky-offset, 76px) - 16px); overflow-y: auto; }
.workflow-sections {
  position: relative;
  display: grid;
  gap: 15px;
}
.workflow-sections::before {
  content: '';
  position: absolute;
  top: 28px;
  bottom: 28px;
  left: 44px;
  width: 2px;
  border-radius: 999px;
  background: linear-gradient(180deg, var(--primary), var(--teal) 52%, var(--violet));
  opacity: 0.28;
  pointer-events: none;
}
.workflow-section {
  min-width: 0;
  padding: 20px 22px;
  background:
    radial-gradient(ellipse 75% 65% at 100% 0%, color-mix(in srgb, var(--accent) 8%, transparent), transparent 65%),
    var(--surface-solid);
  transition: transform 220ms var(--ease-apple), border-color 200ms var(--ease-apple), box-shadow 220ms var(--ease-apple);
}
.workflow-section:hover {
  transform: translateY(-2px);
  border-color: var(--spot-border);
  box-shadow: var(--card-specular), var(--card-shadow-hover);
}
.workflow-section-content { display: grid; grid-template-columns: 46px minmax(0, 1fr); align-items: start; column-gap: 16px; }
.workflow-section-icon {
  position: relative;
  z-index: 1;
  display: grid;
  place-items: center;
  width: 46px;
  height: 46px;
  border: 1px solid color-mix(in srgb, var(--nav-marker) 34%, var(--line));
  background: linear-gradient(145deg, var(--surface-elevated), var(--accent-soft));
  border-radius: 13px;
  box-shadow: var(--card-specular), var(--card-shadow);
  transition: transform 220ms var(--ease-apple);
}
.workflow-section:hover .workflow-section-icon { transform: scale(1.05); }
.workflow-section-icon .icon { width: 26px; height: 26px; }
.workflow-title-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 10px;
  margin-bottom: 5px;
}
.workflow-section h2 { margin: 0; font-size: var(--type-section-title); font-weight: 660; letter-spacing: -0.018em; }
.workflow-step-tag {
  flex: none;
  padding: 2px 9px;
  border: 1px solid var(--line);
  border-radius: 999px;
  background: color-mix(in srgb, var(--surface-subtle) 78%, transparent);
  color: var(--secondary);
  font-family: var(--font-apple-mono);
  font-size: 12px;
  font-weight: 650;
  letter-spacing: 0.04em;
}
.workflow-section p { margin: 0; color: var(--secondary); line-height: 1.65; }
.workflow-actions, .workflow-related ul { list-style: none; padding: 0; margin: 0; }
.workflow-actions, .workflow-related { grid-column: 2; }
.workflow-actions { display: flex; align-items: center; flex-wrap: wrap; gap: 8px 10px; margin-top: 12px; }
.workflow-actions a {
  display: inline-flex;
  gap: 6px;
  align-items: center;
  min-height: 36px;
  padding: 6px 13px;
  border: 1px solid color-mix(in srgb, var(--accent) 26%, var(--line));
  border-radius: 999px;
  background: var(--accent-soft);
  color: var(--accent);
  font-size: var(--type-meta);
  font-weight: 600;
  text-decoration: none;
  transition: background-color 160ms var(--ease-apple), border-color 160ms var(--ease-apple), transform 160ms var(--ease-apple);
}
.workflow-actions a:hover {
  background: color-mix(in srgb, var(--accent) 24%, transparent);
  border-color: color-mix(in srgb, var(--accent) 48%, var(--line));
  transform: translateY(-1px);
  text-decoration: none;
}
.workflow-action-unavailable { display: grid; min-height: 36px; align-content: center; color: var(--secondary); overflow-wrap: anywhere; }
.workflow-action-unavailable small { font-size: 12px; }
.workflow-actions .icon { width: 13px; height: 13px; flex-shrink: 0; transition: transform 160ms var(--ease-apple); }
.workflow-actions a:hover .icon { transform: translateX(2px); }
.workflow-related { margin-top: 8px; }
.workflow-related summary { display: inline-flex; align-items: center; gap: 6px; min-height: 38px; color: var(--secondary); font-size: var(--type-meta); font-weight: 560; cursor: pointer; }
.workflow-related summary .icon { width: 14px; height: 14px; transition: transform 180ms var(--ease-apple); }
.workflow-related[open] summary .icon { transform: rotate(90deg); }
.workflow-related ul { display: flex; gap: 4px 16px; flex-wrap: wrap; border-top: 1px solid var(--line); padding-top: 6px; }
.workflow-related a { display: inline-flex; align-items: center; gap: 4px; min-height: 38px; font-size: var(--type-meta); text-underline-offset: 3px; }
.workflow-related a:hover { text-decoration: underline; }
.workflow-related a .icon { width: 13px; height: 13px; }

@container (max-width: 900px) {
  .workflow-header { grid-template-columns: minmax(0, 1fr) !important; }
}
@container (max-width: 760px) {
  .workflow-body { grid-template-columns: minmax(0, 1fr); }
  .workflow-body > :last-child { position: static; max-height: none; overflow: visible; }
  .workflow-sections::before { display: none; }
}
@container (max-width: 480px) {
  .workflow-stage-nav { grid-template-columns: minmax(0, 1fr); }
}
@container (max-width: 340px) {
  .workflow-section { padding: 14px; }
}
</style>
