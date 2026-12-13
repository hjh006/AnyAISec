<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { activityKindLabels } from './activity'
import { ApiError, describeError, request, workspacePath, type Workspace } from './api'
import { templateKinds, type CheckTemplate, type TemplateItem, type TemplateKind } from './template'
import type { Requirement } from './workflow'
import Icon from './Icon.vue'
import TemplateCriteria from './TemplateCriteria.vue'

const props = defineProps<{ workspace: Workspace; sourceId?: string; revise: boolean }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const apiUrl = workspacePath(props.workspace.slug)
const pageUrl = `#/${encodeURIComponent(props.workspace.slug)}/templates`
const backUrl = props.sourceId ? pageUrl + '/' + encodeURIComponent(props.sourceId) : pageUrl
const source = ref<CheckTemplate | null>(null)
const kind = ref<TemplateKind>('sharing')
const templateKey = ref('')
const title = ref('')
const items = ref<(TemplateItem & { rowId: number })[]>([])
const requirements = ref<Requirement[]>([])
const loading = ref(true)
const saving = ref(false)
const loadError = ref('')
const formError = ref('')
const latestRevisionHref = ref('')
const active = new AbortController()
const selectedItemId = ref<number>()
const selectedItem = computed(() => items.value.find(i => i.rowId === selectedItemId.value) ?? items.value[0])
function focusItem(rowId: number) {
  selectedItemId.value = rowId
  const row = document.getElementById('template-row-' + rowId)
  row?.focus({ preventScroll: true })
  row?.scrollIntoView({
    block: 'start',
    behavior: window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 'instant' : 'smooth',
  })
}
let nextRowId = 0

function errorText(error: unknown) {
  if (active.signal.aborted) return ''
  if (error instanceof ApiError && error.status === 401) {
    emit('sessionExpired')
    return ''
  }
  return describeError(error)
}

function addItem(focus = false) {
  if (items.value.length >= 25) return
  const rowId = ++nextRowId
  let number = rowId
  while (items.value.some(item => item.key === 'item-' + number)) number++
  items.value.push({ rowId, key: 'item-' + number, title: '', requirementCode: '', applicability: '', evidenceRequirements: '', acceptanceCriteria: '' })
  if (focus) void nextTick(() => document.getElementById('item-title-' + rowId)?.focus())
}

function removeItem(index: number) {
  if (items.value.length <= 1) return
  items.value.splice(index, 1)
  const row = items.value[Math.min(index, items.value.length - 1)]
  void nextTick(() => document.getElementById('item-title-' + row.rowId)?.focus())
}

async function load() {
  if (props.workspace.role !== 'owner') return
  loading.value = true
  loadError.value = ''
  try {
    const options = { signal: active.signal }
    const [rules, existing] = await Promise.all([
      request<{ items: Requirement[] }>(apiUrl + '/requirements', options),
      props.sourceId
        ? request<CheckTemplate>(apiUrl + '/templates/' + encodeURIComponent(props.sourceId), options)
        : undefined,
    ])
    if (active.signal.aborted) return
    if (props.revise && (!existing || existing.builtIn)) {
      loadError.value = '只有工作区模板可以发布新版本。'
      return
    }
    requirements.value = rules.items
    if (existing) {
      source.value = existing
      kind.value = existing.kind
      templateKey.value = props.revise ? existing.key : ''
      title.value = existing.title
      items.value = existing.items.map(item => ({ ...item, rowId: ++nextRowId }))
    } else if (!items.value.length) addItem()
  } catch (error) {
    loadError.value = errorText(error)
  } finally {
    loading.value = false
  }
}

async function publish() {
  if (saving.value || loading.value || props.workspace.role !== 'owner') return
  formError.value = ''
  latestRevisionHref.value = ''
  const keys = items.value.map(item => item.key.trim())
  if (new Set(keys).size !== keys.length) {
    formError.value = '同一版本内，每个检查项的标识必须唯一。'
    return
  }
  saving.value = true
  try {
    const result = await request<CheckTemplate>(apiUrl + '/templates', {
      method: 'POST',
      body: JSON.stringify({
        key: templateKey.value.trim(), title: title.value.trim(), kind: kind.value,
        baseRevisionId: props.revise ? source.value?.id : undefined,
        items: items.value.map(item => ({
          key: item.key.trim(), title: item.title.trim(), requirementCode: item.requirementCode,
          applicability: item.applicability.trim(), evidenceRequirements: item.evidenceRequirements.trim(),
          acceptanceCriteria: item.acceptanceCriteria.trim(),
        })),
      }),
    })
    if (!active.signal.aborted) window.location.hash = pageUrl + '/' + result.id
  } catch (error) {
    formError.value = errorText(error)
    if (props.revise && source.value && error instanceof ApiError && error.status === 409 && !active.signal.aborted) {
      formError.value = '模板已有更新版本，本页保留当前编辑。请先核对最新版本。'
      latestRevisionHref.value = pageUrl
      try {
        const { items } = await request<{ items: CheckTemplate[] }>(apiUrl + '/templates?kind=' + kind.value, { signal: active.signal })
        const latest = items.find(template => !template.builtIn && template.key === templateKey.value)
        if (latest) latestRevisionHref.value = pageUrl + '/' + latest.id
      } catch {
        // The catalog link is a fallback when the latest revision cannot be read.
      }
    }
  } finally {
    saving.value = false
  }
}

onMounted(() => { void load() })
onBeforeUnmount(() => active.abort())
</script>

<template>
  <a class="back-link" :href="backUrl"><Icon name="back" />返回检查模板</a>
  <header class="page-header ai-section-masthead">
    <div>
      <h1>{{ revise ? '发布模板新版本' : '新建检查模板' }}</h1>
      <p v-if="revise && source">基于{{ source.title }}的版本 {{ source.version }}。既有检查继续保留原版本。</p>
      <p v-else>按活动类型配置检查项，明确适用条件、取证要求和验收标准。</p>
    </div>
  </header>
  <p v-if="workspace.role !== 'owner'" class="message message-warning" role="alert">仅工作区负责人可以发布模板。</p>
  <p v-else-if="loading" class="message" role="status">正在读取模板和监管要求…</p>
  <div v-else-if="loadError" class="message message-error page-feedback">
    <p role="alert">{{ loadError }}</p>
    <button type="button" class="button button-secondary" @click="load">重新读取</button>
  </div>
  <div v-else class="template-form-workbench">
    <nav class="panel template-form-outline" aria-label="模板编辑目录">
      <h2>模板结构</h2>
      <p>{{ items.length }} / 25 个检查项</p>
      <button v-for="(item, index) in items" :key="item.rowId" type="button"
        :aria-pressed="selectedItem?.rowId === item.rowId" @click="focusItem(item.rowId)">
        <span>{{ String(index + 1).padStart(2, '0') }}</span>{{ item.title || '未命名检查项' }}
      </button>
    </nav>
    <form class="panel form-panel template-form" @submit.prevent="publish">
    <section class="template-metadata" aria-labelledby="template-metadata-title">
      <h2 id="template-metadata-title">模板信息</h2>
      <div class="field">
        <label for="template-title">模板名称</label>
        <input id="template-title" v-model="title" maxlength="100" required>
      </div>
      <div class="template-field-pair">
        <div class="field">
          <label for="template-kind">活动类型</label>
          <select id="template-kind" v-model="kind" :disabled="revise || saving">
            <option v-for="entry in templateKinds" :key="entry" :value="entry">{{ activityKindLabels[entry] }}</option>
          </select>
        </div>
        <div class="field">
          <label for="template-key">模板标识</label>
          <input id="template-key" v-model="templateKey" class="mono" pattern="[a-z0-9][a-z0-9_\-]{0,59}" maxlength="60" spellcheck="false" autocomplete="off"
                :readonly="revise" required placeholder="例如：ai-data-guard-v1" aria-describedby="template-key-hint">
          <p id="template-key-hint" class="field-hint">{{ revise ? '沿用原版本的模板标识。' : '使用小写字母、数字、连字符或下划线，最多 60 个字符。' }}</p>
        </div>
      </div>
    </section>
    <fieldset v-for="(item, index) in items" :key="item.rowId" :id="'template-row-' + item.rowId" class="template-fieldset" tabindex="-1" @focusin="selectedItemId = item.rowId">
      <legend>检查项 {{ index + 1 }}</legend>
      <div class="field">
        <label :for="'item-title-' + item.rowId">检查项名称</label>
        <input :id="'item-title-' + item.rowId" v-model="item.title" maxlength="100" required autocomplete="off" placeholder="例如：核对外部模型输出拦截策略">
      </div>
      <div class="template-field-pair">
        <div class="field">
          <label :for="'item-key-' + item.rowId">检查项标识</label>
          <input :id="'item-key-' + item.rowId" v-model="item.key" class="mono" pattern="[a-z0-9][a-z0-9_\-]{0,59}"
                 maxlength="60" spellcheck="false" autocomplete="off" required>
        </div>
        <div class="field">
          <label :for="'item-rule-' + item.rowId">关联监管要求</label>
          <select :id="'item-rule-' + item.rowId" v-model="item.requirementCode" required>
            <option value="" disabled>选择监管要求</option>
            <option v-for="rule in requirements" :key="rule.code" :value="rule.code">{{ rule.code }} · {{ rule.title }}</option>
          </select>
        </div>
      </div>
      <div class="field">
        <label :for="'item-applicability-' + item.rowId">适用条件</label>
        <textarea :id="'item-applicability-' + item.rowId" v-model="item.applicability" maxlength="1000" required></textarea>
      </div>
      <div class="field">
        <label :for="'item-evidence-' + item.rowId">取证要求</label>
        <textarea :id="'item-evidence-' + item.rowId" v-model="item.evidenceRequirements" maxlength="1000" required></textarea>
      </div>
      <div class="field">
        <label :for="'item-acceptance-' + item.rowId">验收标准</label>
        <textarea :id="'item-acceptance-' + item.rowId" v-model="item.acceptanceCriteria" maxlength="1000" required></textarea>
      </div>
      <button v-if="items.length > 1" class="button button-secondary" type="button" :disabled="saving"
              :aria-label="'移除检查项 ' + (index + 1)" @click="removeItem(index)">移除此项</button>
    </fieldset>
    <button class="button button-secondary" type="button" :disabled="saving || items.length >= 25" @click="addItem(true)">
      <Icon name="plus" />添加检查项
    </button>
    <p v-if="items.length >= 25" class="field-hint">每个版本最多包含 25 个检查项。</p>
    <div v-if="formError" class="message message-error form-feedback">
      <p role="alert">{{ formError }}</p>
      <a v-if="latestRevisionHref" class="button button-secondary" :href="latestRevisionHref"
        target="_blank" rel="noopener" title="在新标签页打开，保留本页编辑">核对最新版本</a>
    </div>
    <div class="form-actions">
      <button class="button button-primary" type="submit" :disabled="saving">{{ saving ? '正在发布…' : '发布模板版本' }}</button>
      <a class="button button-secondary" :href="backUrl">取消</a>
    </div>
  </form><aside class="template-preview"><section class="panel"><p class="eyebrow">发布范围</p><h2>{{ title || '未命名模板' }}</h2><dl><div><dt>活动场景</dt><dd>{{ activityKindLabels[kind] }}</dd></div><div><dt>模板标识</dt><dd :class="{ mono: Boolean(templateKey) }">{{ templateKey || '待填写' }}</dd></div><div><dt>版本依据</dt><dd>{{ source ? source.title + ' · v' + source.version : '新建模板' }}</dd></div></dl><p>发布后保留版本内容，既有检查继续采用原版本。</p></section><section v-if="selectedItem" class="panel"><p class="eyebrow">当前检查项预览</p><h2>{{ selectedItem.title || '待填写名称' }}</h2><span class="badge status-in_review">{{ selectedItem.requirementCode || '待关联要求' }}</span><TemplateCriteria :item="selectedItem" /></section></aside></div>
</template>

<style scoped>
.template-form-workbench {
  display: grid;
  grid-template-columns: 184px minmax(0, 1fr) 292px;
  gap: 18px;
  align-items: start;
}
.template-form { max-width: none; padding: 24px; min-width: 0; }
.template-form-outline {
  padding: 16px 10px;
  position: sticky;
  top: var(--sticky-offset, 76px);
  max-height: calc(100dvh - var(--sticky-offset, 76px) - 24px);
  overflow-y: auto;
}
.template-form-outline h2, .template-form-outline p { margin: 0 8px 10px; }
.template-form-outline h2 { font-size: var(--type-card-title); letter-spacing: -0.015em; }
.template-form-outline p { font-size: 12px; color: var(--secondary); font-variant-numeric: tabular-nums; margin-bottom: 12px; }
.template-form-outline button {
  display: flex;
  align-items: start;
  gap: 8px;
  width: 100%;
  min-height: 40px;
  padding: 9px 10px;
  border: 1px solid transparent;
  border-radius: 10px;
  background: transparent;
  color: var(--secondary);
  cursor: pointer;
  font: inherit;
  font-size: 13px;
  font-weight: 540;
  line-height: 1.5;
  text-align: left;
  overflow-wrap: anywhere;
  transition: background-color 160ms var(--ease-apple), border-color 160ms var(--ease-apple), color 160ms var(--ease-apple), box-shadow 160ms var(--ease-apple);
}
.template-form-outline button span {
  color: var(--accent);
  font-family: var(--font-apple-mono);
  font-size: 12px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
}
.template-form-outline button:hover {
  background: var(--surface-subtle);
  color: var(--ink);
}
.template-form-outline button[aria-pressed="true"] {
  background: var(--accent-soft);
  border-color: color-mix(in srgb, var(--accent) 30%, transparent);
  box-shadow: inset 3px 0 var(--accent);
  color: var(--accent);
  font-weight: 650;
}
.template-metadata { display: grid; gap: 14px; }
.template-metadata h2 {
  padding-bottom: 10px;
  border-bottom: 1px solid color-mix(in srgb, var(--line) 76%, transparent);
  font-size: var(--type-section-title);
  letter-spacing: -0.015em;
}
.template-fieldset {
  padding: 18px 20px;
  margin: 20px 0;
  min-width: 0;
  border: 1px solid var(--card-border);
  border-radius: 14px;
  background: color-mix(in srgb, var(--surface-subtle) 64%, var(--surface-solid));
  box-shadow: var(--card-specular);
  scroll-margin-top: 90px;
  transition: border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}
.template-fieldset:focus-within {
  border-color: color-mix(in srgb, var(--accent) 44%, var(--card-border));
  box-shadow: 0 0 0 3px color-mix(in srgb, var(--accent) 12%, transparent), var(--card-specular);
}
.template-fieldset legend {
  font-size: 12.5px;
  font-weight: 680;
  color: var(--accent);
  padding: 3px 11px;
  border-radius: 999px;
  background: var(--accent-soft);
  border: 1px solid color-mix(in srgb, var(--accent) 28%, transparent);
}
.template-fieldset .template-field-pair { margin-top: 1rem; }
.template-field-pair { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px; }
.template-field-pair .field { margin: 0; }
.template-field-pair + .field { margin-top: 1rem; }
.template-preview {
  display: grid;
  gap: 16px;
  position: sticky;
  top: var(--sticky-offset, 76px);
  max-height: calc(100dvh - var(--sticky-offset, 76px) - 24px);
  overflow-y: auto;
}
.template-preview > .panel {
  padding: 20px;
  background:
    linear-gradient(90deg, var(--accent), color-mix(in srgb, var(--accent) 24%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    var(--surface-solid);
}
.template-preview h2 { font-size: var(--type-card-title); letter-spacing: -0.015em; margin: 0 0 14px; overflow-wrap: anywhere; }
.template-preview p { font-size: 12.5px; color: var(--secondary); line-height: 1.72; }
.template-preview dl { display: grid; gap: 10px; margin: 12px 0; }
.template-preview dl > div {
  font-size: 12.5px;
  display: grid;
  grid-template-columns: 70px minmax(0, 1fr);
  gap: 8px;
  padding-bottom: 10px;
  border-bottom: 1px solid color-mix(in srgb, var(--line) 74%, transparent);
}
.template-preview dl > div:last-child { border-bottom: 0; padding-bottom: 0; }
.template-preview dt { color: var(--secondary); font-weight: 560; }
.template-preview dd { margin: 0; overflow-wrap: anywhere; font-weight: 520; }
.form-actions {
  position: sticky;
  bottom: 0;
  z-index: 2;
  border-top: 1px solid color-mix(in srgb, var(--line) 80%, transparent);
  padding: 16px 0 4px;
  margin-top: 20px;
  background: color-mix(in srgb, var(--surface-solid) 92%, transparent);
  backdrop-filter: blur(12px);
  -webkit-backdrop-filter: blur(12px);
}
@media (max-width: 1400px) {
  .template-form-workbench { grid-template-columns: 160px minmax(0, 1fr) 260px; gap: 14px; }
  .template-form { padding: 20px; }
}
@media (max-width: 1099px) {
  .template-form-workbench { grid-template-columns: minmax(0, 1fr); }
  .template-form-outline,
  .template-preview { position: static; max-height: none; overflow: visible; }
}
@media (max-width: 700px) {
  .template-field-pair { grid-template-columns: minmax(0, 1fr); }
  .form-actions { position: static; }
}
</style>
