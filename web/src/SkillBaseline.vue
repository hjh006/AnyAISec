<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { ApiError, describeError, formatDate, request } from './api'
import ResultReference from './ResultReference.vue'
import {
  baselineLimit, checkedBaseline, matchesSkill, readBaseline, targetPath,
  type Baseline, type BaselineVersion, type SkillTarget,
} from './skill-baseline'
import './automation-center.css'

const props = defineProps<{ path: string; targets: SkillTarget[]; published: boolean }>()
const emit = defineEmits<{ saved: []; sessionExpired: [] }>()
const opened = ref(false)
const panel = ref<HTMLDivElement>()
const upload = ref<HTMLInputElement>()
const selected = ref('')
const source = ref('')
const preview = ref<Baseline>()
const active = ref<BaselineVersion>()
const error = ref('')
const notice = ref('')
const busy = ref('')
const loaded = ref(false)
const confirmed = ref(false)
const removing = ref(false)
const controller = new AbortController()
onBeforeUnmount(() => controller.abort())

const options = computed(() => props.targets.filter(t => !preview.value || matchesSkill(t, preview.value)))
const target = computed<SkillTarget | undefined>(() => {
  if (!options.value.length && preview.value && /^[1-9][0-9]{0,14}$/.test(source.value)) {
    const {deviceRef, runtime, skillRef} = preview.value
    return {sourceId: Number(source.value), deviceRef, runtime, skillRef, current: false, observedAt: ''}
  }
  return options.value.find(t => targetPath(t) === selected.value)
})
const expected = computed(() => preview.value || (active.value?.active ? active.value : undefined))
const register = computed(() => preview.value && target.value?.current && props.published)
const same = computed(() => preview.value && active.value?.active &&
  preview.value.expectedMarkerRef === active.value.expectedMarkerRef &&
  preview.value.statementRef === active.value.statementRef && preview.value.catalogDigest === active.value.catalogDigest)
const command = 'umask 077\n./scarlet-endpoint-agent -mode skill-baseline -catalog current-catalog.json -catalog-digest "$PUBLISHED_CATALOG_DIGEST" -application approved-assistant -skill codex:sample-skill -skill-version v1 -package approved-skill.zip -skill-alias-stdin > baseline.json'

function resetVersion() {
  active.value = undefined
  loaded.value = false
  removing.value = false
  confirmed.value = false
  error.value = ''
  notice.value = ''
}
watch(target, resetVersion, {flush: 'sync'})
function clearFile() {
  preview.value = undefined
  if (upload.value) upload.value.value = ''
  source.value = ''
  resetVersion()
}
async function inspect(value: SkillTarget) {
  if (busy.value) return
  clearFile()
  opened.value = true
  selected.value = targetPath(value)
  await nextTick()
  panel.value?.focus({preventScroll: true})
  panel.value?.scrollIntoView({block: 'start'})
  await refresh()
}
defineExpose({inspect})

async function chooseFile() {
  const file = upload.value?.files?.[0]
  if (busy.value || !file) return
  const previous = selected.value
  resetVersion()
  source.value = ''
  preview.value = undefined
  busy.value = 'file'
  try {
    const result = file.size <= baselineLimit ? readBaseline(await file.text()) : undefined
    if (!result) {
      clearFile()
      error.value = '文件未发送。请选择采集器生成的基线结果，最多 4 KiB，不能包含其他字段、重复字段或原文。'
      return
    }
    preview.value = result
    const match = options.value.find(t => targetPath(t) === previous)
    selected.value = match ? previous : options.value.length === 1 ? targetPath(options.value[0]!) : ''
  } catch {
    clearFile()
    error.value = '无法读取文件，请重新选择。'
  } finally { busy.value = '' }
  if (target.value) await refresh()
}

async function sync(method: 'GET' | 'PUT' | 'DELETE') {
  const item = target.value
  if (!item || busy.value) return
  const reading = method === 'GET'
  const revision = active.value?.revision ?? 0
  const result = preview.value
  if (!reading && (!loaded.value || !confirmed.value ||
      (method === 'DELETE' ? !active.value?.active || !removing.value : !register.value || removing.value))) return
  busy.value = method
  resetVersion()
  try {
    const response = await request<unknown>(props.path + '/baselines/' + targetPath(item), {
      signal: controller.signal, method,
      body: reading ? undefined : JSON.stringify({expectedRevision: revision, baseline: method === 'PUT' ? result : undefined}),
    })
    const record = checkedBaseline(response, item)
    if (!record || (!reading && (record.revision !== revision + 1 || record.active !== (method === 'PUT') ||
        record.active && (record.expectedMarkerRef !== result?.expectedMarkerRef ||
        record.statementRef !== result.statementRef || record.catalogDigest !== result.catalogDigest)))) {
      error.value = '返回的版本或指纹与本次操作不符，请重新读取并核对。'
      return
    }
    if (!reading) {
      clearFile()
      notice.value = record.active ? '基线已登记，签名制品比对已刷新。' : '基线已撤销，历史复核结果仍保留。'
      emit('saved')
    }
    if (target.value && targetPath(target.value) === targetPath(item)) {
      active.value = record
      loaded.value = true
    }
  } catch (cause) {
    if (controller.signal.aborted) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    else if (reading && cause instanceof ApiError && cause.status === 404) loaded.value = true
    else if (cause instanceof ApiError && cause.status === 409) error.value = '基线版本、发布目录或签名声明已变化。请重新读取，必要时在客户侧重新生成结果。'
    else error.value = reading ? describeError(cause) : describeError(cause) + ' 请重新读取基线，确认当前状态再操作。'
  } finally { busy.value = '' }
}
function refresh() { return sync('GET') }
</script>


<template>
  <div ref="panel" class="ac-workbench baseline" tabindex="-1">
    <section class="ac-sheet" aria-labelledby="skill-baseline-title" :aria-busy="!!busy">
      <div class="ac-bar">
        <div><h2 id="skill-baseline-title">Skill 版本基线</h2>
          <p>与客户侧从签名包生成的预期指纹比对。当前可匹配 {{ targets.filter(t => t.current).length }} 条有效观测。</p></div>
        <button type="button" class="button button-secondary" :aria-expanded="opened" aria-controls="skill-baseline-form"
          @click="opened = !opened">{{ opened ? '收起配置' : '管理基线' }}</button>
      </div>
      <div v-show="opened" id="skill-baseline-form" class="baseline-body">
        <details class="ac-details">
          <summary>如何在客户侧生成结果</summary>
          <p>在目标设备上用采集器的密钥和设备身份，核对已发布的目录摘要并替换示例参数。安装别名从标准输入提供。密钥、软件包和目录都留在本地。</p>
          <pre><code>{{ command }}</code></pre>
        </details>
        <div class="ac-fields">
          <label class="field">基线结果 · JSON
            <input ref="upload" type="file" accept=".json,application/json" :disabled="!!busy" @change="chooseFile">
          </label>
          <label v-if="options.length" class="field">来源、设备与技能
            <select v-model="selected" :disabled="!!busy" @change="refresh">
              <option value="">选择观测</option>
              <option v-for="t in options" :key="targetPath(t)" :value="targetPath(t)">
                #{{ t.sourceId }} · {{ t.deviceRef.slice(0, 8) }} · {{ t.runtime }} · {{ t.skillRef.slice(-8) }}{{ t.current ? '' : ' · 历史' }}
              </option>
            </select>
          </label>
          <label v-else-if="preview" class="field">历史来源编号
            <input v-model.trim="source" type="text" inputmode="numeric" pattern="[1-9][0-9]{0,14}" maxlength="15"
              placeholder="仅供查询或撤销" :disabled="!!busy" @keydown.enter.prevent="refresh">
          </label>
        </div>
        <div class="ac-actions">
          <button class="button button-secondary" type="button" :disabled="!!busy || !target" @click="refresh">
            {{ busy === 'GET' ? '读取中…' : '读取当前基线' }}</button>
          <button v-if="preview" type="button" class="button button-secondary" :disabled="!!busy" @click="clearFile">移除结果</button>
          <span v-if="preview" class="ac-meta">本地校验通过 · {{ options.length }} 条观测匹配</span>
        </div>
        <p v-if="!options.length" class="ac-note">当前清单没有{{ preview ? '与此结果匹配的' : '' }}有效协议观测。请检查采集来源与设备上报。已有基线可按原结果和来源编号查询或撤销。</p>
        <p v-if="!published" class="ac-note">发布含有效签名声明的应用目录后可登记基线。</p>
        <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
        <p v-if="notice" class="message message-success" role="status">{{ notice }}</p>
        <template v-if="target && loaded">
          <div class="ac-row">
            <strong>{{ active ? (active.active ? '已登记' : '已撤销') + ' · v' + active.revision : '未登记基线' }}</strong>
            <span v-if="active" class="ac-meta">{{ active.active ? '发布版 v' + active.publishedRevision + ' · ' : '' }}{{ formatDate(active.updatedAt) }}</span>
          </div>
          <div class="ac-facts">
            <div><span>设备 · 来源 #{{ target.sourceId }}</span><ResultReference label="设备代号" :value="target.deviceRef" /></div>
            <div><span>{{ target.runtime }} · Skill</span><ResultReference label="技能代号" :value="target.skillRef" /></div>
            <div><span>{{ target.current ? '当前观测' : '历史观测' }}</span>
              <ResultReference v-if="target.markerDigest" label="观测指纹" :value="target.markerDigest" /><strong v-else>无可用指纹</strong>
              <small v-if="target.observedAt">{{ formatDate(target.observedAt) }}</small></div>
            <div v-if="active?.active"><span>已登记的预期指纹</span><ResultReference label="已登记指纹" :value="active.expectedMarkerRef" /></div>
            <div v-if="preview"><span>待登记的预期指纹</span><ResultReference label="待登记指纹" :value="preview.expectedMarkerRef" /></div>
            <template v-if="expected">
              <div><span>{{ preview ? '待登记' : '已登记' }} · 目录摘要</span><ResultReference label="目录摘要" :value="expected.catalogDigest" /></div>
              <div><span>{{ preview ? '待登记' : '已登记' }} · 签名声明</span><ResultReference label="签名声明引用" :value="expected.statementRef" /></div>
            </template>
          </div>
          <p v-if="expected && target.current && target.markerDigest" role="status"
            :class="target.markerDigest === expected.expectedMarkerRef ? 'message message-success' : 'message message-warning'">
            {{ target.markerDigest === expected.expectedMarkerRef ? '观测指纹与' : '观测指纹偏离' }}{{ preview ? '待登记' : '已登记' }}的预期值{{ target.markerDigest === expected.expectedMarkerRef ? '一致。' : '，请核对设备上的安装版本。' }}
          </p>
          <p v-if="preview && !target.current" class="ac-note">请先更新此设备的有效观测，再登记基线。</p>
          <p v-if="same" class="ac-note">文件与已登记的基线相同。仅在需要关联新的发布版本时重新登记。</p>
          <div v-if="register || active?.active" class="ac-actions">
            <button v-if="active?.active && !preview" type="button" class="button button-secondary" :aria-pressed="removing"
              @click="removing = !removing; confirmed = false">{{ removing ? '取消撤销' : '撤销基线' }}</button>
            <label v-if="register || removing" class="ac-check">
              <input v-model="confirmed" type="checkbox">
              {{ removing ? '确认停止此设备上该技能的版本比对' : '已核对来源、设备与批准的签名制品' }}
            </label>
            <button v-if="register || removing" type="button" class="button button-primary"
              :disabled="!confirmed || !!busy" @click="sync(removing ? 'DELETE' : 'PUT')">
              {{ removing ? '确认撤销' : active?.active ? '更新基线' : '登记基线' }}</button>
          </div>
        </template>
        <p v-else-if="busy === 'PUT' || busy === 'DELETE'" role="status">正在提交基线变更…</p>
      </div>
    </section>
  </div>
</template>

<style scoped>
.baseline { scroll-margin-top: 88px; }
.baseline-body { border-top: 1px solid var(--ac-edge); padding: 18px var(--ac-inset) 22px; display: grid; gap: 16px; }
.baseline-body .message { margin: 0; }
.baseline-body summary { cursor: pointer; font-weight: 600; color: var(--accent); }
.baseline-body details p { margin-block: 12px; }
.baseline-body pre { white-space: pre-wrap; overflow-wrap: anywhere; background: var(--ac-wash); padding: 14px; border-radius: 10px; }
.baseline-body .ac-facts { padding: 16px; border: 1px solid var(--ac-edge); border-radius: 12px; }
</style>
