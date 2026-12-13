<script setup lang="ts">
import { computed, onBeforeUnmount, ref } from 'vue'
import { ApiError, describeError, mutationNeedsReadback, request } from './api'
import { parseResultJSON, readFeishuManifest } from './result-fields'
import { evidenceKindLabels } from './workflow'

const props = defineProps<{
  apiUrl: string
  retest: boolean
  disabled?: boolean
  automaticRetest?: boolean
  targetDigest?: string
}>()
const emit = defineEmits<{ saved: [message: string]; pending: [value: boolean]; uncertain: [cause: unknown]; sessionExpired: [] }>()
const active = new AbortController()
onBeforeUnmount(() => active.abort())
const selected = ref<'manual' | 'feishu'>('manual')
const kind = ref<keyof typeof evidenceKindLabels>(
  props.retest ? (props.targetDigest || props.automaticRetest ? 'remediation' : 'retest') : 'observation',
)
const evidenceOptions = computed(() => props.automaticRetest
  ? { observation: evidenceKindLabels.observation, remediation: evidenceKindLabels.remediation }
  : evidenceKindLabels)
const ticketRef = ref('')
const ticketPattern = '[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}'
const observedAt = ref(new Date(Date.now() + 8 * 60 * 60 * 1000).toISOString().slice(0, 19))
const file = ref<File | null>(null)
const errorMessage = ref('')
const saving = ref(false)
const locked = computed(() => saving.value || props.disabled)
const maxFileBytes = 8 * 1024

function changeMode() {
  errorMessage.value = ''
  file.value = null
}

function selectFile(event: Event) {
  file.value = (event.target as HTMLInputElement).files?.[0] ?? null
  errorMessage.value = file.value && file.value.size > maxFileBytes ? '清单不能超过 8 KiB。' : ''
}

async function save() {
  if (locked.value) return
  saving.value = true
  emit('pending', true)
  errorMessage.value = ''
  let payload: unknown
  try {
    if (selected.value === 'feishu') {
      if (!file.value || file.value.size > maxFileBytes) {
        errorMessage.value = '请选择不超过 8 KiB 的飞书权限清单。'
        return
      }
      let raw: unknown
      try {
        raw = parseResultJSON(await file.value.text())
      } catch {
        errorMessage.value = '无法读取清单，请选择采集器生成的 JSON 文件。'
        return
      }
      const manifest = readFeishuManifest(raw)
      if (!manifest) {
        errorMessage.value = '清单字段无效，请重新导出飞书权限清单。'
        return
      }
      if (manifest.targetDigest !== props.targetDigest) {
        errorMessage.value = '此清单的核验目标与检查绑定的摘要不一致。'
        return
      }
      payload = manifest
    } else {
      if (props.automaticRetest && kind.value === 'retest') {
        errorMessage.value = '运行时复测由原观测来源自动登记。'
        return
      }
      const time = new Date(observedAt.value + '+08:00')
      if (Number.isNaN(time.valueOf())) {
        errorMessage.value = '请输入有效的北京时间。'
        return
      }
      if (ticketRef.value && !(new RegExp('^' + ticketPattern + '$')).test(ticketRef.value)) {
        errorMessage.value = '请填写客户工单系统生成的随机 UUID v4，或将该项留空。'
        return
      }
      payload = { kind: kind.value, observedAt: time.toISOString(), ticketRef: ticketRef.value || undefined }
    }
    if (active.signal.aborted) return
    await request(props.apiUrl + (selected.value === 'feishu' ? '/feishu' : '/evidence/results'), {
      method: 'POST', signal: active.signal,
      body: JSON.stringify(payload),
    })
    emit('saved', selected.value === 'feishu' ? '已登记飞书权限采集清单。' : '已登记证据。')
  } catch (error) {
    if (active.signal.aborted) return
    if (error instanceof ApiError && error.status === 401) emit('sessionExpired')
    else if (mutationNeedsReadback(error, true)) emit('uncertain', error)
    else errorMessage.value = describeError(error)
  } finally {
    saving.value = false
    emit('pending', false)
  }
}
</script>

<template>
  <details class="evidence-forms">
    <summary>{{ targetDigest ? '登记证据或导入飞书清单' : '登记证据' }}</summary>
    <form class="evidence-form source-evidence-editor" @submit.prevent="save">
      <div v-if="targetDigest" class="field">
        <label for="check-evidence-method">证据来源</label>
        <select id="check-evidence-method" v-model="selected" :disabled="locked" @change="changeMode">
          <option value="manual">手工登记</option>
          <option value="feishu">飞书权限清单</option>
        </select>
      </div>
      <p class="evidence-editor-intro">登记证据类型和观测时间。检查、整改与复测分别留痕。</p>
      <template v-if="selected === 'manual'">
        <div class="field">
          <label for="check-evidence-kind">证据类型</label>
          <select id="check-evidence-kind" v-model="kind" :disabled="locked" required>
            <option v-for="(label, value) in evidenceOptions" :key="value" :value="value">{{ label }}</option>
          </select>
        </div>
        <div class="field">
          <label for="check-evidence-ref">工单代号（可选）</label>
          <input id="check-evidence-ref" v-model.trim="ticketRef" :disabled="locked" :pattern="ticketPattern" spellcheck="false" autocomplete="off" placeholder="小写 UUID v4" aria-describedby="evidence-ref-hint">
          <p id="evidence-ref-hint" class="field-hint">仅填写客户系统生成的随机工单代号。证据原文留在客户侧。</p>
        </div>
        <div class="field">
          <label for="check-evidence-time">证据发生时间（北京时间）</label>
          <input id="check-evidence-time" v-model="observedAt" :disabled="locked" type="datetime-local" step="1" required>
          <p v-if="targetDigest && kind === 'remediation'" class="field-hint">填写实际撤权时间。保存整改记录后，再重新采集飞书权限清单。</p>
          <p v-else-if="automaticRetest && kind === 'remediation'" class="field-hint">填写实际整改生效时间。保存后再使用原观测来源复测。</p>
        </div>
      </template>
      <template v-else>
        <div class="field">
          <label for="check-feishu-file">客户侧采集清单</label>
          <input id="check-feishu-file" type="file" accept=".json,application/json" aria-describedby="feishu-file-hint" :disabled="locked" required @change="selectFile">
          <p id="feishu-file-hint" class="field-hint">采集范围为指定协作者的文档直接授权。链接、继承和群组授权等访问路径需单独核验。</p>
        </div>
      </template>
      <p v-if="errorMessage" class="message message-error form-feedback" role="alert">{{ errorMessage }}</p>
      <div class="form-actions">
        <button type="submit" class="button button-primary" :disabled="locked || (selected === 'feishu' && (!file || file.size > maxFileBytes))">
          {{ saving ? '正在保存…' : selected === 'feishu' ? '导入飞书权限清单' : '保存证据' }}
        </button>
      </div>
    </form>
  </details>
</template>

<style scoped>
.evidence-forms {
  margin: 16px;
  border: 1px solid var(--card-border);
  border-radius: 14px;
  background: color-mix(in srgb, var(--surface-subtle) 68%, var(--surface-solid));
  box-shadow: var(--card-specular);
  overflow: hidden;
  transition: border-color 180ms var(--ease-apple), box-shadow 180ms var(--ease-apple);
}
.evidence-forms[open] {
  border-color: color-mix(in srgb, var(--accent) 34%, var(--card-border));
  background:
    linear-gradient(90deg, var(--accent), color-mix(in srgb, var(--accent) 24%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    color-mix(in srgb, var(--surface-subtle) 68%, var(--surface-solid));
}
.evidence-forms > summary {
  padding: 14px 18px;
  color: var(--accent);
  font-size: var(--type-meta);
  font-weight: 660;
  cursor: pointer;
  transition: background-color 160ms var(--ease-apple);
}
.evidence-forms > summary:hover {
  background: color-mix(in srgb, var(--accent-soft) 52%, transparent);
}
.source-evidence-editor {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px;
  padding: 18px;
  border-top: 1px solid color-mix(in srgb, var(--line) 76%, transparent);
  background: var(--surface-solid);
  border-radius: 0 0 13px 13px;
}
.source-evidence-editor .field { margin: 0; min-width: 0; }
.source-evidence-editor .field:has(textarea), .source-evidence-editor .form-actions, .source-evidence-editor .form-feedback, .evidence-editor-intro { grid-column: 1 / -1; }
.evidence-editor-intro { font-size: var(--type-caption); color: var(--secondary); margin: 0; max-width: 65ch; line-height: 1.65; }
.source-evidence-editor .form-actions { justify-content: flex-end; }
.source-evidence-editor textarea { min-height: 100px; }
.source-evidence-editor input { max-width: 100%; min-width: 0; }

@media (max-width: 640px) {
  .source-evidence-editor { grid-template-columns: minmax(0, 1fr); }
}
</style>
