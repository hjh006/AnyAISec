<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { observerCommand, observerFiles, techLabels, vectorSources, type ObserverMethod, type VectorSource } from './ai-defense'
import Icon from './Icon.vue'
import { showToast } from './toast'

const props = defineProps<{ fixed?: ObserverMethod; engine?: VectorSource }>()
const method = ref<ObserverMethod>(props.fixed || 'listen')
const source = ref<VectorSource>(props.engine || 'qdrant')
const inspect = ref(false)
const matchValues = ref(false)
const fileFormat = ref<keyof typeof observerFiles>('jsonl')
const singleStream = computed(() => method.value === 'import' && fileFormat.value === 'sse')
const ctl = new AbortController()
const releases = ref<Set<string>>(new Set())
const targets = [
  ['linux-amd64', 'Linux · x86-64'], ['linux-arm64', 'Linux · ARM64'],
  ['darwin-arm64', 'macOS · Apple 芯片'], ['darwin-amd64', 'macOS · Intel'],
  ['windows-amd64', 'Windows · x64'], ['windows-arm64', 'Windows · ARM64'],
]
const platform = ref(targets[0][0])
const file = computed(() => 'scarlet-ai-observer-' + platform.value + '.tar.gz')
const manifest = '/downloads/scarlet-ai-observer-sha256.txt'
const base = computed(() => {
  const local = location.protocol === 'http:' && ['127.0.0.1','[::1]'].includes(location.hostname)
  const host = local || location.protocol === 'https:' ? location.origin : 'https://platform.example.org'
  const bin = platform.value.startsWith('windows') ? '.\\scarlet-ai-observer.exe' : './scarlet-ai-observer'
  return bin + ' -url ' + host + (local ? ' -allow-insecure-loopback' : '')
})
const command = computed(() => observerCommand(base.value, method.value, source.value, inspect.value, matchValues.value, fileFormat.value))
async function copy() {
  try { await navigator.clipboard.writeText(command.value); showToast('已复制命令示例，不含密钥') }
  catch { showToast('无法访问剪贴板，请手动复制命令') }
}
onMounted(async () => {
  try {
    const r = await fetch(manifest, { credentials:'omit', redirect:'error', signal:ctl.signal })
    if (!r.ok || r.headers.get('Content-Type')?.includes('text/html')) return
    const files = new Set<string>()
    for (const line of (await r.text()).split('\n')) {
      const name = /^[a-f0-9]{64}\s+\*?(scarlet-ai-observer-(?:darwin|linux|windows)-(?:arm64|amd64)\.tar\.gz)$/.exec(line.trim())?.[1]
      if (name) files.add(name)
    }
    releases.value = files
    const first = targets.find(([v]) => files.has('scarlet-ai-observer-' + v + '.tar.gz'))
    if (first) platform.value = first[0]
  } catch { /* Local builds can omit the optional binary archives. */ }
})
onBeforeUnmount(() => ctl.abort())
</script>
<template>
  <div class="ad-kit">
    <div class="ad-flow">
      <strong>获取采集器</strong>
      <select v-model="platform" aria-label="采集器系统和架构">
        <option v-for="[code,name] in targets" :key="code" :value="code">{{ name }}</option>
      </select>
      <template v-if="releases.has(file)">
        <a class="ad-link" :href="'/downloads/' + file" download><Icon name="download"/>下载</a>
        <a class="ad-link" :href="manifest" download>校验值</a>
        <a class="ad-link" href="/downloads/ai-defense.md" download>接入手册</a>
      </template>
      <small v-else>请从部署包获取 scarlet-ai-observer。</small>
    </div>
    <p>解压并核对校验值。用环境变量 SCARLET_AI_OBSERVER_TOKEN 注入来源密钥，在客户环境验证授权。</p>
    <code>{{ base }} -check-ready</code>
    <div class="ad-flow">
      <strong>{{ fixed ? '启动采集' : '配置示例' }}</strong>
      <select v-if="!fixed" v-model="method" aria-label="查看接入示例">
        <option value="listen">持续监听</option><option value="import">事件文件</option><option value="vector">知识库抽检</option>
      </select>
      <select v-if="method === 'vector'" v-model="source" aria-label="知识库类型">
        <option v-for="id in vectorSources" :key="id" :value="id">{{ techLabels[id] }}</option>
      </select>
      <template v-else>
        <select v-if="method === 'import'" v-model="fileFormat" aria-label="事件文件格式">
          <option v-for="([label],id) in observerFiles" :key="id" :value="id">{{ label }}</option>
        </select>
        <label class="ad-check"><input v-model="inspect" type="checkbox" @change="matchValues = false">本地采样文本</label>
        <label v-if="inspect && !singleStream" class="ad-check"><input v-model="matchValues" type="checkbox">比对链路原值</label>
      </template>
      <button type="button" class="ad-link ad-push" @click="copy">复制命令</button>
    </div>
    <p v-if="method === 'listen'">另设至少 32 位的 SCARLET_AI_INGRESS_TOKEN。应用用此密钥进行 Bearer 认证，HTTP 发往 4318，gRPC 发往 4317。跨主机监听须配置双向 TLS。</p>
    <p v-else-if="singleStream">每个文件只放一条已结束的 SSE 回复，最多 4 MiB。缺少时间时，请改用 JSON 事件，在 time 和 response_sse 中提供采集时间和完整回复。</p>
    <p v-else-if="method === 'import'">将文件名替换为已授权的本地路径。每批最多 512 条、4 MiB，事件应在 24 小时内。</p>
    <p v-else>用 SCARLET_AI_VECTOR_KEY 注入独立的只读凭据。请替换示例地址、{{ source === 'chroma' ? '集合 UUID 和租户参数' : '集合名和文本字段' }}。默认抽检一页，可加 -vector-interval 1h 每小时轮换一页。</p>
    <code>{{ command }}</code>
    <small v-if="matchValues && inspect && method !== 'vector' && !singleStream">在采集器内存中比对 10 分钟内的检索结果和后续模型、工具输入。只上报关联的事件代号和类别，原值与比对指纹均留在本地。</small>
    <small v-if="method === 'vector' || inspect">仅在获得文本读取授权后运行。每条最多 12 个片段，每段最多 256 个字符。原文留在客户侧。</small>
    <small v-else>默认仅解析元数据。接入后可在最近事件中核对格式与检查结果。</small>
  </div>
</template>
