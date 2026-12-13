<script setup lang="ts">
import { parseResultJSON } from './result-fields'
import { computed, onMounted, ref, shallowRef } from 'vue'
import { providerLabel, type ImportManifest, type ImportRun, type Workspace } from './api'
import { catalogKinds } from './discovery'
import { parseCMDB, parseManifest } from './catalog-results'
import { useWorkspaceTask } from './useWorkspaceTask'
import './automation-center.css'

const props = defineProps<{ workspace: Workspace; cmdb?: boolean }>()
const emit = defineEmits<{ sessionExpired: []; imported: []; close: []; working: [value: boolean] }>()
const { send, run, busy, error, notice } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const result = shallowRef<ImportManifest | ReturnType<typeof parseCMDB>>()
const heading = ref<HTMLElement>()
const file = ref<HTMLInputElement>()
const validating = ref(false)
const canEdit = computed(() => ['owner', 'operator'].includes(props.workspace.role))
const display = computed(() => {
  const data = result.value
  if (!data) return
  const inventory = 'assets' in data
  const records = inventory ? data.assets : data.records
  return {
    provider: inventory ? providerLabel(data.provider) : 'CMDB',
    count: records.length,
    rows: records.slice(0, 5).map(item => ({
      ref: item.sourceRef, kind: 'kind' in item && typeof item.kind === 'string' ? catalogKinds[item.kind] : '表',
    })),
  }
})
const maxBytes = 512 * 1024
const help = '请选择客户侧工具生成的第 2 版结果。原始名称、重复引用或未识别字段会被拒绝。'
const start = '#/' + encodeURIComponent(props.workspace.slug) + '/automation' + (props.cmdb ? '?kind=cmdb' : '')

onMounted(() => heading.value?.focus())
async function validate() {
  result.value = undefined
  notice.value = error.value = ''
  const input = file.value
  const selected = input?.files?.[0]
  if (!input || !selected) return
  validating.value = true
  try {
    if (!selected.size || selected.size > maxBytes) {
      error.value = '文件为空或超过 512 KB，请在客户节点拆分后重试。'
      return
    }
    const parsed: unknown = parseResultJSON(await selected.text())
    result.value = props.cmdb ? parseCMDB(parsed) : parseManifest(parsed)
    if (!result.value) error.value = help
  } catch {
    error.value = help
  } finally {
    input.value = ''
    validating.value = false
  }
}

async function submit() {
  const data = result.value
  if (!canEdit.value || busy.value || !data || validating.value) return
  emit('working', true)
  try {
    await run(async () => {
      if ('records' in data) {
        const saved = await send<{imported: number; replayed: boolean; conflicts: number}>('/catalog/cmdb', data)
        notice.value = saved.replayed ? '这个批次已经导入，未重复写入。' : '已导入 ' + saved.imported + ' 项，属性冲突 ' + saved.conflicts + ' 项。'
      } else {
        const saved = await send<ImportRun>('/imports', data)
        notice.value = saved.replayed ? '这个批次已经导入，未重复写入。' : '新增 ' + saved.created + ' 项，已有 ' + saved.existing + ' 项。'
      }
      result.value = undefined
      emit('imported')
    })
  } finally { emit('working', false) }
}
</script>

<template>
  <section v-if="canEdit" class="ac-workbench ac-sheet import-results" :aria-busy="validating || busy" aria-labelledby="import-title">
    <div class="ac-bar">
      <div>
        <h2 id="import-title" ref="heading" tabindex="-1">{{ cmdb ? '导入 CMDB 结果' : '导入资产清单' }}</h2>
        <p>文件在浏览器中校验。确认后仅提交通过校验的引用和分类信息。</p>
      </div>
      <button type="button" class="button button-secondary" :disabled="busy" @click="emit('close')">关闭导入</button>
    </div>
    <div class="ac-pad import-grid">
      <div class="ac-stack">
        <div class="field">
          <label for="manifest-file">第 2 版结果文件</label>
          <input id="manifest-file" ref="file" type="file" accept=".json,application/json" aria-describedby="manifest-hint"
            :disabled="busy || validating" @change="validate" />
          <p id="manifest-hint" class="ac-note">支持{{ cmdb ? ' CMDB' : ' PostgreSQL 或 OpenMetadata' }}。单批最多 1,000 项、512 KB。</p>
        </div>
        <details>
          <summary>如何在客户侧生成结果</summary>
          <p class="ac-note">在客户节点配置目录密钥 SCARLET_CATALOG_KEY_HEX 和只读凭据。将示例中的代号替换为已授权范围。</p>
          <pre v-if="cmdb"><code>scarlet-collector -provider cmdb -source site-a &lt; cmdb.json &gt; result.json</code></pre>
          <pre v-else><code>scarlet-collector -provider postgresql -source site-a -schema inventory &gt; result.json
scarlet-collector -provider openmetadata -source site-b -service sample &gt; result.json</code></pre>
        </details>
        <p class="ac-note">需要持续更新时，可配置<a class="ac-link" :href="start">定时采集</a>。</p>
      </div>
      <div class="ac-stack">
        <p v-if="validating" role="status">正在校验文件…</p>
        <p v-else-if="error" class="ac-warning" role="alert">{{ error }}</p>
        <p v-else-if="notice" class="message message-success" role="status">{{ notice }}</p>
        <template v-if="result && display">
          <div class="ac-row"><strong>{{ display.provider }} · {{ display.count }} 项</strong><span class="ac-chip is-good">已通过本地校验</span></div>
          <p class="ac-note">来源 {{ result.source }}<br>批次 {{ result.batchId }}</p>
          <ul v-if="display.count">
            <li v-for="row in display.rows" :key="row.ref"><span>{{ row.kind }}</span><code>{{ row.ref }}</code></li>
          </ul>
          <div class="ac-row">
            <small>{{ display.count > 5 ? '预览前 5 项，将提交完整批次。' : '将提交当前批次。' }}</small>
            <button type="button" class="button button-primary" :disabled="busy" @click="submit">{{ busy ? '正在导入…' : '确认导入' }}</button>
          </div>
        </template>
        <p v-else-if="!validating && !error && !notice" class="ac-note">选择结果文件后，在此核对来源、批次和资产引用。</p>
      </div>
    </div>
  </section>
</template>

<style scoped>
.import-results { margin-bottom: var(--section-gap); }
.import-grid { display: grid; gap: var(--ac-gap); grid-template-columns: repeat(auto-fit,minmax(min(340px,100%),1fr)); padding-top: 0; }
.import-grid > div { overflow-wrap: anywhere; }
.import-grid > div + div { padding: 18px; border-radius: 12px; background: var(--ac-wash); }
.import-grid pre { white-space: pre-wrap; overflow-wrap: anywhere; font-size: 13px; }
.import-grid summary { color: var(--accent); font-size: 14px; }
.import-grid ul { list-style: none; padding: 0; }
.import-grid li { display: flex; align-items: baseline; gap: 14px; padding-block: 8px; }
.import-grid li + li { border-top: 1px solid var(--line); }
.import-grid li span { flex: none; min-width: 38px; }
</style>
