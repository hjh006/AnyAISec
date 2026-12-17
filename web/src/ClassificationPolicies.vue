<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { ApiError, assetBusinessLevelLabels, assetCategoryLabels, describeError, request } from './api'
import { policyMatches, type RecognitionCatalog } from './classification-recognition'
import ClassificationExamples from './ClassificationExamples.vue'
import Icon from './Icon.vue'
import PaginationBar from './PaginationBar.vue'

const props = defineProps<{ base: string; discoveryUrl: string; initialKey?: string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const controller = new AbortController()
const page = ref(1)
const pageSize = 12
const compact = ref(false)
const container = ref<HTMLElement>()
const resize = new ResizeObserver(entries => {
  compact.value = entries[0].contentRect.width <= 754
})
const catalog = ref<RecognitionCatalog>()
const exploring = ref(false)
const error = ref('')
const family = ref('')
const query = ref(props.initialKey ?? '')
const target = ref('')
const expanded = ref(props.initialKey ?? '')
const results = ref<HTMLElement>()
const policies = computed(() => catalog.value?.items ?? [])
const targets = computed(() => [
  { key: '', name: '全部策略', count: policies.value.length },
  { key: 'metadata', name: '名称与注释', count: policies.value.filter(p => p.target === 'metadata').length },
  { key: 'content', name: '原值匹配', count: policies.value.filter(p => policyMatches(p, '', 'content')).length },
  { key: 'distribution', name: '样本分布', count: policies.value.filter(p => policyMatches(p, '', 'distribution')).length },
  { key: 'automatic', name: '可自动写入', count: policies.value.filter(p => p.automatic || p.pairedField).length },
])
const matched = computed(() => policies.value.filter(p => policyMatches(p, query.value, target.value)))
const groups = computed(() => ['', ...new Set(policies.value.map(p => p.family))].map(name => ({
  name, count: matched.value.filter(p => !name || name === p.family).length,
})))
const filtered = computed(() => matched.value.filter(p => !family.value || family.value === p.family))
const visible = computed(() => compact.value ? filtered.value.slice((page.value-1)*pageSize, page.value*pageSize) : filtered.value)
function turnPage(n: number) {
  page.value = n
  expanded.value = ''
  results.value?.focus({ preventScroll: true })
  results.value?.scrollIntoView({ block: 'start' })
}
function reset() { query.value = ''; family.value = ''; target.value = ''; expanded.value = '' }
watch(compact, isCompact => {
  const index = filtered.value.findIndex(p => p.key === expanded.value)
  page.value = isCompact && index > 0 ? Math.floor(index / pageSize) + 1 : 1
})
watch([query, target, family], () => {
  page.value = 1
  expanded.value = ''
  if (results.value) results.value.scrollTop = 0
})
async function revealPolicy(key: string) {
  exploring.value = false
  reset()
  query.value = key
  await nextTick()
  expanded.value = key
  await nextTick()
  const entry = results.value?.querySelector<HTMLButtonElement>('[aria-expanded=true]')
  entry?.focus({ preventScroll: true })
  entry?.scrollIntoView({ block: 'nearest' })
}
async function load() {
  error.value = ''
  try {
    catalog.value = await request<RecognitionCatalog>(props.base + '/policies', { signal: controller.signal })
  } catch (cause) {
    if (controller.signal.aborted) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    else error.value = describeError(cause)
  }
}
onMounted(() => {
  if (container.value) resize.observe(container.value)
  void load()
})
onBeforeUnmount(() => { controller.abort(); resize.disconnect() })
</script>

<template>
  <section ref="container" class="cl-surface cl-policies" aria-label="内置识别策略">
    <div v-if="error" class="message message-error" role="alert">{{ error }} <button class="cl-link" @click="load">重新读取</button></div>
    <p v-else-if="!catalog" class="empty-state" role="status">正在读取内置策略…</p>
    <template v-else>
      <div class="cl-section-heading">
        <div>
          <h2>内置识别策略</h2>
          <p>覆盖 {{ groups.length - 1 }} 个领域。按授权抽取原值，在采集端核对格式、正文片段和跨行分布。</p>
        </div>
        <div class="cl-actions cl-policy-actions">
          <button v-if="catalog.examples?.length" class="button button-primary" type="button" @click="exploring = true"><Icon name="automation"/>识别演示</button>
          <a class="button button-secondary" :href="discoveryUrl"><Icon name="plus"/>自定义规则</a>
        </div>
      </div>
      <ClassificationExamples v-if="exploring && catalog.examples?.length" :examples="catalog.examples" :policies="policies"
        @close="exploring = false" @inspect="revealPolicy"/>
      <div class="cl-policy-tools">
        <div class="cl-status-tabs" role="group" aria-label="策略类型">
          <button v-for="entry in targets" :key="entry.key" type="button" :aria-pressed="entry.key === target"
                  @click="target = entry.key">{{ entry.name }} <b>{{ entry.count }}</b></button>
        </div>
        <input v-model="query" type="search" aria-label="搜索策略" placeholder="搜索策略、字段别名或规则编号" autocomplete="off"/>
      </div>
      <div class="cl-policy-layout">
        <div class="cl-families" role="group" aria-label="业务领域">
          <button v-for="group in groups" :key="group.name" type="button" :aria-pressed="group.name === family"
                  @click="family = group.name">{{ group.name || '全部领域' }}<span>{{ group.count }}</span></button>
        </div>
        <select v-model="family" aria-label="业务领域" class="cl-family-select">
          <option v-for="group in groups" :key="group.name" :value="group.name">{{ group.name || '全部领域' }}（{{ group.count }}）</option>
        </select>
        <div ref="results" class="cl-policy-results" tabindex="0" role="region" aria-label="策略列表">
          <div class="cl-policy-head"><span aria-live="polite">识别项 · {{ filtered.length }}</span><span>识别依据</span><span>建议属性与级别</span><span>处理方式</span></div>
          <div v-for="p in visible" :key="p.key" class="cl-policy-item">
            <button type="button" class="cl-policy-row" :aria-expanded="p.key === expanded"
                    @click="expanded = expanded === p.key ? '' : p.key">
              <span><strong>{{ p.name }}</strong><small>{{ p.family }}</small></span>
              <span>{{ p.key.startsWith('builtin.profile.') ? '样本分布' : p.key.startsWith('builtin.format.inline_') ? '正文标签与值' : p.target === 'content' ? '原值匹配' : '名称与注释' }}</span>
              <span>{{ assetCategoryLabels[p.dataCategory] }}<small>{{ assetBusinessLevelLabels[p.businessLevel] }}</small></span>
              <span :class="{ 'cl-auto': p.automatic || p.pairedField }">{{ p.automatic ? '可自动写入' : p.pairedField ? '交叉验证后写入' : '仅提供线索' }}</span>
              <Icon name="chevron"/>
            </button>
            <div v-if="expanded === p.key" class="cl-policy-detail">
              <p>{{ p.criterion }}</p>
              <div v-if="p.aliases?.length" class="cl-aliases"><code v-for="alias in p.aliases" :key="alias">{{ alias }}</code></div>
              <p v-if="p.pairedField">同一列的字段名、注释、表头或 JSON 键还需命中“{{ p.pairedField }}”。内容至少命中 3 条且占比不低于 60%，才可自动写入。</p>
              <p v-else>{{ p.automatic ? '仅在本次授权采集命中、证据有效且满足写入条件时更新，保留人工结论，不自动降级。' : '用于辅助判断，需要人工核对实际用途和范围。' }}</p>
              <small>{{ p.key }} · v{{ p.version }} · {{ catalog.version }}</small>
            </div>
          </div>
          <PaginationBar v-if="compact && filtered.length > pageSize" label="策略分页"
             :previous-disabled="page === 1" :next-disabled="page * pageSize >= filtered.length"
             @previous="turnPage(page-1)" @next="turnPage(page+1)">
             第 {{ page }} / {{ Math.ceil(filtered.length / pageSize) }} 页 · 共 {{ filtered.length }} 条
          </PaginationBar>
          <p v-if="!filtered.length" class="empty-state">未找到符合条件的策略。<button class="cl-link" @click="reset">清空筛选</button></p>
        </div>
      </div>
    </template>
  </section>
</template>
