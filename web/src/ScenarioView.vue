<script setup lang="ts">
import { computed, ref } from 'vue'
import type { Workspace } from './api'
import Icon from './Icon.vue'
import ScenarioDataPanel from './ScenarioDataPanel.vue'
import ScenarioChecksPanel from './ScenarioChecksPanel.vue'
import { defaultScenarioTasks, scenarioPresentations } from './scenario-presentation'
import { useScenarioContext } from './scenario-context'
import { productScenarios, scenarioEntryPath, type ScenarioTask } from './scenario-navigation'

const props = defineProps<{ workspace: Workspace; scenarioId: string; taskId?: string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const checksPanel = ref<InstanceType<typeof ScenarioChecksPanel>>()
const editor = computed(() => ['owner', 'operator'].includes(props.workspace.role))
const scenario = computed(() => productScenarios.find(item => item.id === props.scenarioId))
const task = computed(() => scenario.value?.tasks.find(item => item.id === props.taskId))
const workbenchTitle = computed(() => props.scenarioId === 'ai' ? 'AI 数据安全检查' : props.scenarioId === 'incident' ? '风险监测与处置' : '')
const workbenchDescription = computed(() => props.scenarioId === 'ai'
  ? '在同一检查范围内核对 AI 使用、输入与知识库，以及模型和工具权限。'
  : '按检查范围定位发现、追踪整改，并核对复测证据。')
const workbenchEntries = computed(() => {
  const entries = new Map<string, ScenarioTask['entries'][number]>(scenario.value?.views.map(item => [item.page, item]))
  for (const entry of scenario.value?.tasks.flatMap(item => item.entries) ?? []) {
    if (!entries.has(entry.page)) entries.set(entry.page, entry)
  }
  return [...entries.values()]
})
const presentation = computed(() => scenarioPresentations[props.scenarioId + '/' + (task.value?.id ?? defaultScenarioTasks[props.scenarioId])])
const home = computed(() => `#/${encodeURIComponent(props.workspace.slug)}`)
const { href } = useScenarioContext(props.workspace.slug)
const scenarioHref = computed(() => scenarioLink(props.scenarioId))

function scenarioLink(id: string) {
  return href('scenarios/' + encodeURIComponent(id))
}

function taskHref(id: string) {
  return href('scenarios/' + encodeURIComponent(props.scenarioId) + '/' + encodeURIComponent(id))
}

function entryHref(page: string) {
  return href(scenarioEntryPath(props.scenarioId, page), { task: props.taskId ?? '' })
}
</script>

<template>
  <div class="scenario-page">
    <template v-if="!scenarioId">
      <header class="page-header scenario-header"><div><p class="eyebrow">AI 安全运营</p><h1>场景检查</h1><p>选择检查场景与实际数据范围，运行检查、定位发现、追踪整改并核对新来源复测。</p></div><a class="button button-secondary" :href="href('tools')">数据接入与专业工具<Icon name="chevron"/></a></header>
      <section class="panel" aria-labelledby="scenario-directory-title">
        <div class="panel-heading"><h2 id="scenario-directory-title">选择技术检查场景</h2></div>
        <ul class="scenario-directory">
          <li v-for="item in productScenarios" :key="item.id">
            <a class="glass-spotlight" :href="scenarioLink(item.id)">
              <span class="scenario-icon-badge">
                <Icon :name="item.icon" :label="item.id === 'ai' ? 'AI 数据安全检查' : item.label"/>
              </span>
              <div class="scenario-card-copy">
                <h2>{{ item.label }}</h2>
                <p>{{ item.description }}</p>
                <p class="scenario-directory-trigger"><strong>检查触发</strong>{{ item.trigger }}</p>
              </div>
              <span class="scenario-card-arrow"><Icon name="chevron"/></span>
            </a>
          </li>
        </ul>
      </section>
    </template>
    <section v-else-if="!scenario" class="panel scenario-unavailable"><h1>未找到这个检查场景</h1><p>从导航选择已有场景，或返回概览核对已接入数据。</p><a class="button button-primary" :href="href('overview')">返回概览</a></section>
    <template v-else>
      <a v-if="taskId && !workbenchTitle" class="back-link" :href="scenarioHref"><Icon name="back"/>返回{{ scenario.label }}检查</a>
      <header :class="workbenchTitle ? 'scenario-workbench-header' : 'page-header scenario-header'">
        <div>
          <p v-if="!workbenchTitle" class="eyebrow">技术检查 / {{ scenario.label }}</p>
          <h1>{{ workbenchTitle || presentation?.title || task?.label || scenario.label }}</h1>
          <p>{{ workbenchTitle ? workbenchDescription : presentation?.focus || task?.summary || scenario.description }}</p>
        </div>
        <button v-if="editor && (!taskId || task)" class="button button-primary" type="button" :disabled="!checksPanel?.canRun" @click="checksPanel?.run()"><Icon name="checks"/>{{ checksPanel?.running ? '正在运行检查…' : '运行检查' }}</button>
      </header>
      <section v-if="taskId && !task" class="panel scenario-unavailable"><h2>未找到这项技术检查</h2><p>请从当前场景重新选择检查任务。</p><a class="button button-secondary" :href="scenarioHref">查看本场景检查项</a></section>
      <template v-else>
        <nav v-if="!workbenchTitle" class="scenario-task-switcher scenario-check-task-nav" :aria-label="scenario.label + '专项技术检查'"><a :href="scenarioHref" :aria-current="!taskId ? 'page' : undefined">场景综合技术检查</a><a v-for="item in scenario.tasks" :key="item.id" :href="taskHref(item.id)" :aria-current="task?.id === item.id ? 'page' : undefined">{{ item.label }}</a></nav>
        <ScenarioDataPanel :workspace="workspace" :scenario-id="scenarioId" :task-id="workbenchTitle ? '' : taskId" :independent-scope="!!workbenchTitle && checksPanel?.runtimeEnabled" technical @session-expired="emit('sessionExpired')">
          <template #checks="{scope,data,asset,activity}">
            <ScenarioChecksPanel ref="checksPanel" :workspace="workspace" :scenario-id="scenarioId" :task-id="taskId" :asset-id="scope.assetId" :activity-id="scope.activityId" :scope-ready="scope.ready" :task-data="data" :selected-asset="asset" :selected-activity="activity" @session-expired="emit('sessionExpired')"/>
          </template>
        </ScenarioDataPanel>
        <details class="panel scenario-secondary-section">
          <summary>相关技术台账与辅助证据</summary>
          <div class="scenario-secondary-body">
            <p>检查判定以本次采用范围和证据时点为准。</p>
            <p><a class="table-link" :href="href('discovery')">查看数据来源</a> · <a class="table-link" :href="href('capabilities?tab=files')">文件识别证据</a> · <a class="table-link" :href="href('capabilities?tab=value-search')">指纹溯源</a></p>
            <ul class="scenario-result-list"><li v-for="view in workbenchTitle ? workbenchEntries : scenario.views" :key="view.page"><a :href="entryHref(view.page)"><div><h3>{{ view.label }}</h3><p v-if="view.description">{{ view.description }}</p></div><Icon name="chevron"/></a></li></ul>
            <ul v-if="!workbenchTitle && task?.entries.length" class="scenario-entry-list"><li v-for="entry in task.entries" :key="entry.page + entry.label"><a :href="entryHref(entry.page)"><div><strong>{{ entry.label }}</strong><p v-if="entry.description">{{ entry.description }}</p></div><Icon name="chevron"/></a></li></ul>
          </div>
        </details>
        <details v-if="workbenchTitle || task || scenario.sources.length" class="panel scenario-secondary-section">
          <summary>检查依据、适用条件与证据参考</summary>
          <div class="scenario-secondary-body">
            <template v-for="item in workbenchTitle ? scenario.tasks : task ? [task] : []" :key="item.id">
              <h2>{{ workbenchTitle ? item.label : '适用条件与核查要求' }}</h2>
              <ul class="scenario-guidance-list"><li v-for="requirement in item.requirements" :key="requirement">{{ requirement }}</li></ul>
              <h3 v-if="workbenchTitle">证据参考内容</h3><h2 v-else>证据参考内容</h2>
              <ul class="scenario-material-list"><li v-for="material in item.deliverables" :key="material"><Icon name="reports"/><span>{{ material }}</span></li></ul>
              <p v-if="item.gap" class="scenario-secondary-gap">{{ item.gap }}</p>
            </template>
            <template v-if="scenario.sources.length">
              <h2>公开依据与版本</h2>
              <ul class="scenario-source-list"><li v-for="source in scenario.sources" :key="source.url + source.label"><a :href="source.url" target="_blank" rel="noopener noreferrer">{{ source.label }}<span class="visually-hidden">（在新窗口打开）</span></a></li></ul>
            </template>
          </div>
        </details>
      </template>
    </template>
  </div>
</template>

<style scoped>
.scenario-page { display: grid; gap: 18px; min-width: 0; }
.scenario-page > .back-link { justify-self: start; margin: -4px 0 -8px; }
.scenario-header { margin-bottom: 0; }
.scenario-header > div { min-width: 0; }
.scenario-header h1 { overflow-wrap: anywhere; }
.scenario-header .button { flex: none; max-width: 100%; }
.scenario-workbench-header { display: flex; align-items: center; justify-content: space-between; gap: 12px 24px; flex-wrap: wrap; min-width: 0; }
.scenario-workbench-header > div { min-width: 0; }
.scenario-workbench-header .button { flex: none; min-height: var(--control-height, 38px); }
.scenario-brief { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); margin: 0; padding: 22px 24px; gap: 24px; }
.scenario-brief > div + div { padding-left: 24px; border-left: 1px solid var(--line); }
.scenario-brief dt { margin-bottom: 9px; color: var(--secondary); font-size: var(--type-caption); font-weight: 600; }
.scenario-brief dd { margin: 0; font-size: 14px; line-height: 1.8; overflow-wrap: anywhere; }
.scenario-workbench { display: grid; grid-template-columns: minmax(0, 1fr) 290px; align-items: start; gap: 20px; }
.scenario-main, .scenario-context { display: grid; gap: 20px; min-width: 0; }
.scenario-main > .panel, .scenario-context > .panel { min-width: 0; margin: 0; }
.scenario-directory {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px;
  list-style: none;
  margin: 0;
  padding: 18px var(--card-inline) 22px;
}
.scenario-directory li { min-width: 0; display: flex; }
.scenario-directory li + li { border-top: 0; }
.scenario-directory a {
  display: flex;
  align-items: flex-start;
  gap: 16px;
  width: 100%;
  padding: 20px;
  border: 1px solid var(--card-border);
  border-radius: 16px;
  background:
    radial-gradient(ellipse 84% 72% at 100% 0%, color-mix(in srgb, var(--accent) 10%, transparent), transparent 64%),
    color-mix(in srgb, var(--surface-subtle) 48%, var(--surface-solid));
  box-shadow: var(--card-specular);
  color: var(--ink);
  text-decoration: none;
  transition: transform 220ms var(--ease-apple), border-color 220ms var(--ease-apple), box-shadow 220ms var(--ease-apple), background-color 220ms var(--ease-apple);
}
.scenario-directory a:hover {
  transform: translateY(-2px);
  border-color: var(--spot-border);
  box-shadow: var(--card-specular), var(--card-shadow-hover);
}
.scenario-icon-badge {
  flex: none;
  display: inline-grid;
  place-items: center;
  width: 44px;
  height: 44px;
  border-radius: 13px;
  border: 1px solid color-mix(in srgb, var(--accent) 26%, transparent);
  background: linear-gradient(145deg, color-mix(in srgb, var(--accent) 18%, transparent), color-mix(in srgb, var(--violet) 12%, transparent));
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.12);
}
.scenario-icon-badge > .icon { width: 22px; height: 22px; color: var(--accent); }
.scenario-card-arrow {
  flex: none;
  display: inline-grid;
  place-items: center;
  width: 30px;
  height: 30px;
  margin-left: auto;
  border-radius: 999px;
  border: 1px solid var(--line);
  background: color-mix(in srgb, var(--surface-solid) 76%, transparent);
  color: var(--secondary);
  transition: transform 200ms var(--ease-apple), border-color 200ms var(--ease-apple), color 200ms var(--ease-apple), background-color 200ms var(--ease-apple);
}
.scenario-card-arrow > .icon { width: 15px; height: 15px; }
.scenario-directory a:hover .scenario-card-arrow {
  transform: translateX(3px);
  border-color: color-mix(in srgb, var(--accent) 42%, var(--line));
  background: var(--accent-soft);
  color: var(--accent);
}
.scenario-card-copy { min-width: 0; flex: 1; }
.scenario-directory h2 { margin: 0; font-size: 16px; font-weight: 660; letter-spacing: -0.014em; line-height: 1.45; transition: color 160ms var(--ease-apple); }
.scenario-directory a:hover h2 { color: var(--accent); }
.scenario-directory p { margin: 7px 0 0; color: var(--secondary); font-size: var(--type-meta); line-height: 1.72; overflow-wrap: anywhere; }
.scenario-directory .scenario-directory-trigger {
  display: inline-flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  margin-top: 12px;
  padding: 4px 10px;
  border-radius: 999px;
  border: 1px solid var(--line);
  background: color-mix(in srgb, var(--surface-solid) 72%, transparent);
  color: var(--secondary);
  font-size: var(--type-caption);
  line-height: 1.5;
}
.scenario-directory-trigger strong { color: var(--accent); font-weight: 600; }
.scenario-directory-workspace { display: inline-flex; align-items: center; gap: 6px; min-height: 36px; margin-top: 12px; font-size: var(--type-caption); color: var(--accent); }
.scenario-directory-workspace .icon { width: 16px; height: 16px; }
.scenario-task-index, .scenario-guidance-list, .scenario-material-list, .scenario-entry-list, .scenario-source-list { margin: 0; list-style: none; }
.scenario-task-index { padding: 0 22px; }
.scenario-task-index li + li, .scenario-entry-list li + li { border-top: 1px solid var(--line); }
.scenario-task-index a { display: flex; align-items: center; justify-content: space-between; gap: 24px; padding: 20px 2px; color: var(--ink); text-decoration: none; }
.scenario-task-index a > div { min-width: 0; }
.scenario-task-index h3 { margin: 0; font-size: var(--type-card-title); line-height: 1.6; }
.scenario-task-index p { margin: 8px 0 0; max-width: 65ch; color: var(--secondary); font-size: var(--type-meta); line-height: 1.75; overflow-wrap: anywhere; }
.scenario-task-index a:hover h3, .scenario-entry-list a:hover strong { color: var(--accent); text-decoration: underline; text-underline-offset: 4px; }
.scenario-task-open { display: inline-flex; align-items: center; gap: 7px; flex: none; color: var(--accent); font-size: var(--type-caption); }
.scenario-task-open .icon, .scenario-entry-list .icon { flex: none; width: 16px; height: 16px; }
.scenario-result-list { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 0 22px; margin: 0; padding: 0 22px; list-style: none; }
.scenario-result-list li { min-width: 0; border-bottom: 1px solid var(--line); }
.scenario-result-list a { display: flex; justify-content: space-between; align-items: center; gap: 16px; min-height: 84px; height: 100%; padding: 16px 0; color: var(--ink); text-decoration: none; }
.scenario-result-list a > div { min-width: 0; }
.scenario-result-list h3 { margin: 0; color: var(--accent); font-size: var(--type-card-title); line-height: 1.65; }
.scenario-result-list p { margin: 6px 0 0; color: var(--secondary); font-size: var(--type-caption); line-height: 1.75; overflow-wrap: anywhere; }
.scenario-result-list .icon { flex: none; width: 16px; height: 16px; color: var(--accent); }
.scenario-result-list a:hover h3 { text-decoration: underline; text-underline-offset: 4px; }
.scenario-guidance-list { display: grid; gap: 14px; padding: 16px 24px 20px 38px; list-style: disc; font-size: var(--type-meta); line-height: 1.8; max-width: 72ch; }
.scenario-guidance-list li { padding-left: 3px; overflow-wrap: anywhere; }
.scenario-guidance-list li::marker { color: var(--secondary); }
.scenario-material-list { display: grid; gap: 0; padding: 4px 20px; }
.scenario-material-list li { display: flex; align-items: start; gap: 12px; padding: 14px 0; font-size: var(--type-meta); line-height: 1.75; overflow-wrap: anywhere; }
.scenario-material-list li + li { border-top: 1px solid var(--line); }
.scenario-material-list .icon { flex: none; width: 18px; height: 18px; margin-top: 3px; color: var(--secondary); }
.scenario-capability { background: var(--surface-subtle); }
.scenario-capability > p { margin: 0; padding: 20px 24px; font-size: 14px; line-height: 1.85; max-width: 65ch; overflow-wrap: anywhere; }
.scenario-entry-list { padding: 0 24px; }
.scenario-entry-list a { display: flex; justify-content: space-between; align-items: center; gap: 20px; min-height: 60px; padding: 16px 0; color: var(--accent); text-decoration: none; }
.scenario-entry-list strong { font-size: 14px; line-height: 1.65; }
.scenario-entry-list p { margin: 6px 0 0; color: var(--secondary); font-size: var(--type-meta); line-height: 1.75; overflow-wrap: anywhere; }
.scenario-no-entry { margin: 0; padding: 22px 24px; color: var(--secondary); font-size: 14px; line-height: 1.8; }
.scenario-context .panel-heading h2 { font-size: var(--type-section-title); }
.scenario-context-body { margin: 0; padding: 18px 20px; font-size: var(--type-meta); line-height: 1.8; overflow-wrap: anywhere; }
.scenario-context-body > p { margin: 0; max-width: 65ch; }
.scenario-context-body dl { padding-top: 16px; margin: 18px 0 0; border-top: 1px solid var(--line); }
.scenario-context-body dt { margin-bottom: 7px; color: var(--secondary); font-size: var(--type-caption); }
.scenario-context-body dd { margin: 0; }
.scenario-source-list { display: grid; gap: 0; padding: 4px 20px; }
.scenario-source-list li { padding: 14px 0; font-size: var(--type-caption); line-height: 1.8; overflow-wrap: anywhere; }
.scenario-source-list li + li { border-top: 1px solid var(--line); }
.scenario-source-list a { color: var(--accent); text-underline-offset: 4px; }
.scenario-reading-note { padding: 20px; background: var(--surface-subtle); }
.scenario-reading-note h2 { margin: 0 0 12px; font-size: var(--type-card-title); }
.scenario-reading-note p { margin: 10px 0 0; color: var(--secondary); font-size: var(--type-caption); line-height: 1.8; max-width: 65ch; }
.scenario-unavailable { display: grid; justify-items: start; gap: 16px; padding: 28px; }
.scenario-unavailable h1, .scenario-unavailable h2, .scenario-unavailable p { margin: 0; }
.scenario-unavailable p { color: var(--secondary); line-height: 1.8; max-width: 65ch; }
.scenario-secondary-section > summary { min-height: 48px; padding: 14px 20px; color: var(--accent); font-size: var(--type-meta); font-weight: 650; cursor: pointer; transition: background-color 150ms var(--ease-apple); }
.scenario-secondary-section > summary:hover { background: var(--surface-subtle); }
.scenario-secondary-section[open] > summary { border-bottom: 1px solid var(--line); }
.scenario-secondary-body { padding: 4px 20px 20px; font-size: var(--type-caption); line-height: 1.8; }
.scenario-secondary-body > p { color: var(--secondary); margin: 0 0 12px; max-width: 65ch; }
.scenario-secondary-body > h2 { font-size: 14px; margin: 18px 0 10px; }
.scenario-secondary-body > h3 { font-size: var(--type-meta); margin: 14px 0 8px; }
.scenario-secondary-body .scenario-result-list,
.scenario-secondary-body .scenario-entry-list,
.scenario-secondary-body .scenario-source-list,
.scenario-secondary-body .scenario-material-list { padding: 0; }
.scenario-secondary-body .scenario-result-list { grid-template-columns: repeat(2, minmax(0, 1fr)); }
.scenario-secondary-gap { padding: 14px 16px; background: var(--surface-subtle); border: 1px solid var(--line); border-radius: 12px; margin-top: 16px; max-width: 65ch; }
@media (min-width: 1100px) and (max-width: 1399px) {
  .scenario-workbench { grid-template-columns: minmax(0, 1fr) 260px; gap: 16px; }
  .scenario-main, .scenario-context { gap: 16px; }
  .scenario-task-index a { gap: 18px; }
  .scenario-result-list { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 1099px) {
  .scenario-workbench { grid-template-columns: minmax(0, 1fr); }
  .scenario-context { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 900px) {
  .scenario-directory { grid-template-columns: minmax(0, 1fr); }
}
@media (max-width: 767px) {
  .scenario-secondary-body .scenario-result-list { grid-template-columns: minmax(0, 1fr); }
}
@media (max-width: 699px) {
  .scenario-brief, .scenario-context { grid-template-columns: minmax(0, 1fr); }
  .scenario-brief > div + div { padding: 20px 0 0; border-left: 0; border-top: 1px solid var(--line); }
  .scenario-task-index a { align-items: start; gap: 16px; }
  .scenario-task-open { font-size: 0; }
  .scenario-task-open .icon { width: 18px; height: 18px; }
  .scenario-header { flex-wrap: wrap; }
  .scenario-result-list { grid-template-columns: minmax(0, 1fr); }
}
@media (prefers-reduced-motion: reduce) {
  .scenario-directory a:hover,
  .scenario-directory a:hover .scenario-card-arrow {
    transform: none;
  }
}
</style>
