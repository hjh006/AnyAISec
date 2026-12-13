<script setup lang="ts">
import { parseResultJSON } from './result-fields'
import { computed, onMounted, ref, shallowRef } from 'vue'
import { formatDate, type Workspace } from './api'
import { useWorkspaceTask } from './useWorkspaceTask'
import { readScenarioContext } from './scenario-context'
import { categoryNames, fieldTypes, parseBrowserAnnotation, type BrowserAnnotation, type BrowserAnnotationCandidate, type BrowserAnnotationInput } from './browser-annotations'
import './automation-center.css'

const props = defineProps<{workspace: Workspace; initial?: BrowserAnnotationInput}>()
const emit = defineEmits<{sessionExpired: []}>()
const { read, send, run, error, notice, busy } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const canEdit = computed(() => ['owner','operator'].includes(props.workspace.role))
const scope = readScenarioContext(props.workspace.slug).assetId
const asset = ref(scope || '')
const endpoint = '/browser-annotations'
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const draft = ref<BrowserAnnotationInput>()
const candidates = shallowRef<BrowserAnnotationCandidate[]>([])
const after = ref(0)
const accepted = ref(false)
const next = ref<number | null>(null)
const items = shallowRef<BrowserAnnotation[]>([])
const selected = ref<number>()
const record = computed(() => items.value.find(item => item.id === selected.value))

async function load(append = false) {
  const query = new URLSearchParams()
  if (asset.value) query.set('assetId',String(asset.value))
  if (append && next.value) query.set('before',String(next.value))
  const result = await read<{ items: BrowserAnnotation[]; nextCursor: number | null }>(endpoint + '?' + query)
  items.value = [...(append ? items.value : []), ...(result.items || [])]
  next.value = result.nextCursor
  if (!append) selected.value = undefined
}
function clear() {
  draft.value = undefined
  candidates.value = []
  after.value = 0
  accepted.value = false
}
function receive(value: unknown) {
  const data = parseBrowserAnnotation(value)
  if (asset.value && data.assetId !== Number(asset.value)) {
    error.value = '登记结果与当前资产不一致。请核对资产范围。'
    return
  }
  draft.value = data
  notice.value = '已在本地校验结果，请核对资产和字段槽号。'
}
function fileChanged(event: Event) {
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  input.value = ''
  if (!file || !canEdit.value) return
  return run(async () => {
    clear()
    try {
      if (file.size > 16384 || !/\.json$/i.test(file.name)) throw new Error()
      receive(parseResultJSON(await file.text()))
    } catch {
      error.value = '文件未发送。请使用不超过 16 KB 的字段结果 JSON，文件中不能包含页面内容、网址或标签文本。'
    }
  })
}
function match(append = false) {
  if (!draft.value?.scanId || !canEdit.value) return
  const data = parseBrowserAnnotation(draft.value)
  const cursor = append ? after.value : 0
  return run(async () => {
    const result = await send<{ candidates: BrowserAnnotationCandidate[]; nextCursor: number; hasMore: boolean }>(
      endpoint + '/results/match?after=' + cursor + '&limit=200',
      { ...data, fields: data.fields.map(({slot, elementKind, category}) => ({slot, elementKind, category})) })
    candidates.value = [...(append ? candidates.value : []), ...(result.candidates || [])]
    after.value = result.hasMore && result.nextCursor > cursor ? result.nextCursor : 0
    accepted.value = false
    notice.value = '已读取 ' + candidates.value.length + ' 个类别匹配候选。请逐项确认实际对应关系。'
  })
}
function save() {
  if (!draft.value || !canEdit.value || !accepted.value) return
  return run(async () => {
    const data = parseBrowserAnnotation(draft.value)
    const result = await send<BrowserAnnotation>(endpoint + '/results', data)
    clear()
    notice.value = result.replayed ? '该结果已登记，沿用原快照。' : '字段结果已登记。'
    await load()
    selected.value = result.id
  })
}
onMounted(() => run(async () => {
  if (canEdit.value && props.initial) receive(props.initial)
  await load()
}))
</script>

<template>
  <div class="ac-workbench ac-stack" :aria-busy="busy">
    <section class="ac-sheet ac-pad ac-stack" v-if="canEdit">
      <div class="ac-row"><h2>导入字段结果</h2><a class="ac-link" :href="home + 'assets'">查看资产编号</a></div>
      <p>在客户侧将页面映射为随机代号和字段槽号。保留类别，网址、字段值和页面标签留在本地。</p>
      <details>
        <summary>查看客户侧转换命令</summary>
        <pre class="ac-code"><code>scarlet-result-projector -kind browser_annotation -asset-id &lt;资产编号&gt; -scan-id &lt;契约扫描编号&gt; &lt; fields.json &gt; result.json</code></pre>
        <p class="ac-note">无需匹配 API 时可省略扫描编号。请先在客户节点替换两个编号参数。</p>
      </details>
      <label class="field">字段结果文件<input type="file" accept=".json,application/json" :disabled="busy" @change="fileChanged" /></label>
    </section>
    <p v-if="notice" class="message message-success" role="status">{{ notice }}</p>
    <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
    <section v-if="draft && canEdit" class="ac-sheet">
      <header class="ac-bar">
        <div><h2>资产 #{{ draft.assetId }} · {{ draft.fields.length }} 个字段</h2><p>页面代号 {{ draft.pageRef }} · {{ draft.scanId ? '扫描 #' + draft.scanId : '未关联扫描' }}</p></div>
        <div class="ac-actions">
          <button type="button" class="ac-link" :disabled="busy" @click="clear">移除</button>
          <button type="button" v-if="draft.scanId" class="button button-secondary" :disabled="busy" @click="match(Boolean(after))">{{ after ? '加载更多候选' : '匹配 API 字段' }}</button>
        </div>
      </header>
      <div class="ac-scroll" role="region" tabindex="0" aria-label="字段结果预览">
        <table class="ac-table"><thead><tr><th>字段槽号</th><th>控件类型</th><th>类别</th><th>API 字段槽号</th></tr></thead>
          <tbody><tr v-for="f in draft.fields" :key="f.slot">
            <th scope="row">#{{ f.slot }}</th><td>{{ fieldTypes[f.elementKind] }}</td><td>{{ categoryNames[f.category] }}</td>
            <td><select v-if="draft.scanId" :aria-label="'字段 #' + f.slot + ' 的候选'" v-model="f.apiFieldSlot" :disabled="busy" @change="accepted=false">
              <option :value="undefined">暂不关联</option>
              <option v-for="id in new Set([...(f.apiFieldSlot ? [f.apiFieldSlot] : []), ...candidates.filter(c => c.slot === f.slot && c.category === f.category).map(c => c.apiFieldSlot)])" :key="id" :value="id">接口字段 #{{ id }}</option>
            </select><span v-else>无关联</span></td>
          </tr></tbody>
        </table>
      </div>
      <footer class="ac-foot">
        <label class="ac-check"><input type="checkbox" v-model="accepted" :disabled="busy" />已核对资产、字段类别及选定的关系。</label>
        <button type="button" class="button button-primary" :disabled="!accepted || busy" @click="save">登记字段结果</button>
      </footer>
    </section>
    <section class="ac-sheet">
      <header class="ac-bar"><h2>已登记的字段映射</h2>
        <form class="ac-actions" @submit.prevent="run(() => load())">
          <label class="field ac-compact">资产编号<input v-model="asset" type="text" inputmode="numeric" maxlength="16" pattern="[1-9][0-9]*" :disabled="!!scope || busy || !!draft" placeholder="全部资产" /></label>
          <button class="button button-secondary" :disabled="busy" type="submit">查询</button>
        </form>
      </header>
      <div v-if="items.length" class="ac-scroll ac-expandable" role="region" aria-label="已登记的字段映射" tabindex="0">
        <table class="ac-table">
          <thead><tr><th>记录 / 资产</th><th>页面代号</th><th>字段数</th><th>登记时间</th><th>操作</th></tr></thead>
          <tbody><template v-for="item in items" :key="item.id">
            <tr>
              <th scope="row">#{{ item.id }}<small>资产 #{{ item.assetId }}</small></th>
              <td>{{ item.page.pageRef || '历史记录' }}</td><td>{{ item.fields?.length || 0 }}</td><td class="ac-time">{{ formatDate(item.createdAt) }}</td>
              <td><button type="button" class="ac-link" :aria-expanded="selected === item.id" @click="selected = selected === item.id ? undefined : item.id">{{ selected === item.id ? '收起' : '详情' }}</button></td>
            </tr>
            <tr v-if="record?.id === item.id"><td colspan="5">
              <div class="ac-stack ac-row-detail">
                <p v-if="!record.fields?.length">仅保留历史关联信息。</p>
                <p v-for="f in record.fields" :key="f.slot">字段 #{{ f.slot }} · {{ fieldTypes[f.elementKind] }} · {{ categoryNames[f.category] }}{{ f.apiFieldSlot ? ' · 扫描 #' + record.page.scanId + ' 的字段 #' + f.apiFieldSlot : '' }}</p>
              </div>
            </td></tr>
          </template></tbody>
        </table>
      </div>
      <p v-else-if="!error" class="ac-empty" role="status">{{ busy ? '正在读取结果…' : '当前范围没有标注记录。' }}</p>
      <div v-if="next" class="ac-foot"><button class="ac-link" type="button" :disabled="busy" @click="run(() => load(true))">加载更多记录</button></div>
    </section>
  </div>
</template>
