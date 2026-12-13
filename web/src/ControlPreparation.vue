<script setup lang="ts">
import { computed, nextTick, reactive, ref, shallowRef, watch } from 'vue'
import type { Workspace } from './api'
import { useWorkspaceTask } from './useWorkspaceTask'
import { preparationForm, preparationRequest, validatePreparation } from './ai-preparation'
import { digestPattern, idPattern, regressionLabels, signaturePattern, slot, type Setup, type PreparationResult, type SlotLabels } from './ai-onboarding'

const props = defineProps<{workspace: Workspace; setup: Setup; labels: SlotLabels}>()
const emit = defineEmits<{sessionExpired: []; saved: [message: string]}>()
const { busy, error, run, send } = useWorkspaceTask(props.workspace, () => emit('sessionExpired'))
const home = '#/' + encodeURIComponent(props.workspace.slug) + '/'
const draft = computed(() => props.setup.draft)
const form = reactive(preparationForm())
const digestHelp = '64 位小写十六进制 SHA-256'
const preview = shallowRef<PreparationResult>()
const response = ref<HTMLElement>()
const confirm = ref(false)
const timeZone = Intl.DateTimeFormat().resolvedOptions().timeZone
const leases = computed(() => draft.value.principalsNeedingLeases.length + draft.value.documentsNeedingLeases.length)
const terms = computed(() => draft.value.models.filter(m => m.needsTerms))
const pinCount = computed(() => draft.value.models.filter(m => m.needsPin).length)
const review = computed(() => preview.value?.draft)
const asLabel = (kind: string, n: number) => slot(props.labels, kind, n)
const outcomeLabels: Record<string, string> = {
  not_required: '未要求签名扫描', missing: '缺少签名', invalid: '签名无效', expired: '签名过期', failed: '扫描未通过',
  passed: '扫描已通过', verified: '签名已验证', stale: '扫描已过期',
}
function resetPreview() {
  preview.value = undefined
  confirm.value = false
}
watch(form, resetPreview, { flush: 'sync' })
function submit(apply: boolean) {
  const existing = preview.value
  if (props.workspace.role !== 'owner' || busy.value || (apply && (!existing?.changed || !confirm.value ||
    existing.applied || existing.baseRevision !== draft.value.revision))) return
  return run(async () => {
    resetPreview()
    error.value = validatePreparation(form, draft.value)
    if (!error.value) {
      const body = {
        ...preparationRequest(form, draft.value), apply,
        ...(apply && existing?.packId ? { packId: existing.packId } : {}),
        ...(apply && existing?.invalidations ? { confirmInvalidations: existing.invalidations } : {}),
      }
      const value = await send<PreparationResult>('/ai-security/automation/prepare', body)
      if (value.baseRevision !== draft.value.revision || value.applied !== apply) {
        error.value = '草稿状态变化，请刷新接入进度并核对版本。'
      } else if (apply) {
        emit('saved', '已保存草稿 v' + value.draft.revision + '。请完成独立复核后再发布。')
        return
      } else preview.value = value
    }
    await nextTick()
    response.value?.focus()
  })
}
</script>
<template>
  <div class="ac-stack">
    <form v-if="draft.revision" class="ac-sheet ac-form" autocomplete="off" @submit.prevent="submit(false)">
      <header class="ac-bar">
        <div><h2>准备目录证据</h2><p>仅填写已核验的项目，可分批保存。草稿变更需独立复核后才会发布。</p></div>
        <a class="ac-link" :href="home + 'ai-security?section=applications'">打开完整目录</a>
      </header>
      <fieldset :disabled="busy">
        <details class="ac-details">
          <summary>调用主体与文档授权 <span>{{ leases }} 项待补齐</span></summary>
          <div class="ac-stack ac-inset">
            <p v-if="!leases">当前没有缺失或失效的授权。</p>
            <template v-else>
              <p>勾选具有相同到期时间的对象。不同到期时间请分批核对。</p>
              <div class="ac-grid-checks">
                <label v-for="n in draft.principalsNeedingLeases" :key="'p' + n" class="ac-check">
                  <input type="checkbox" v-model="form.principals" :value="n" />{{ asLabel('principals', n) }}
                </label>
                <label v-for="n in draft.documentsNeedingLeases" :key="'d' + n" class="ac-check">
                  <input type="checkbox" v-model="form.documents" :value="n" />{{ asLabel('documents', n) }}
                </label>
              </div>
              <label class="field" v-if="form.principals.length || form.documents.length">授权到期时间（{{ timeZone }}）<input required type="datetime-local" v-model="form.leaseExpiry" /></label>
            </template>
          </div>
        </details>
        <details class="ac-details">
          <summary>模型与工具处理条款 <span>{{ terms.length + draft.toolsNeedingTerms.length }} 项待核对</span></summary>
          <div class="ac-stack ac-inset">
            <p v-if="!terms.length && !draft.toolsNeedingTerms.length">当前没有待补充条款的目的地。</p>
            <template v-else>
              <p>每批只选用同一份条款证明覆盖的模型和工具。</p>
              <div class="ac-grid-checks">
                <label v-for="m in terms" :key="'m' + m.model" class="ac-check"><input type="checkbox" v-model="form.models" :value="m.model" />{{ asLabel('models', m.model) }}</label>
                <label v-for="n in draft.toolsNeedingTerms" :key="'t' + n" class="ac-check"><input type="checkbox" v-model="form.tools" :value="n" />{{ asLabel('tools', n) }}</label>
              </div>
              <template v-if="form.models.length || form.tools.length">
                <div class="ac-fields">
                  <label class="field">证明摘要<input required v-model.trim="form.termsDigest" :pattern="digestPattern" :placeholder="digestHelp" spellcheck="false" /></label>
                  <label class="field">条款到期时间（{{ timeZone }}）<input required type="datetime-local" v-model="form.termsExpiry" /></label>
                </div>
                <label class="ac-check"><input type="checkbox" required v-model="form.accepted" />已核实所选目的地执行零留存并禁止训练。</label>
              </template>
            </template>
          </div>
        </details>
        <details class="ac-details" v-if="draft.documentsNeedingPins.length">
          <summary>固定文档摘要 <span>{{ draft.documentsNeedingPins.length }} 份文档</span></summary>
          <div class="ac-stack ac-inset">
            <div v-for="n in draft.documentsNeedingPins" :key="n" class="ac-stack">
              <div class="ac-row"><h3>{{ asLabel('documents', n) }}</h3>
                <button v-if="form.documentHashes[n] == null" class="ac-link" type="button" @click="form.documentHashes[n] = ''">填写摘要</button>
                <button v-else type="button" class="ac-link" @click="delete form.documentHashes[n]">移除</button>
              </div>
              <label v-if="form.documentHashes[n] != null" class="field">文档 SHA-256<input required v-model.trim="form.documentHashes[n]" :pattern="digestPattern" spellcheck="false" :placeholder="digestHelp" /></label>
            </div>
          </div>
        </details>
        <details class="ac-details">
          <summary>模型制品与扫描签名 <span>{{ pinCount }} 个待固定 · {{ draft.scannerCount }} 个可信扫描器</span></summary>
          <div class="ac-inset ac-stack">
            <p>从已核验的制品清单读取版本与摘要。签名只用于验证扫描结果，报告原文和密钥请留在客户侧。</p>
            <details class="ac-details ac-nested">
              <summary>登记可信扫描器</summary>
              <div class="ac-stack ac-inset">
                <div class="ac-fields">
                  <label class="field">扫描器标识<input v-model.trim="form.scanner.id" :pattern="idPattern" maxlength="80" placeholder="非敏感标识" /></label>
                  <label class="field">Ed25519 公钥<input v-model.trim="form.scanner.publicKey" :pattern="digestPattern" spellcheck="false" placeholder="64 位小写十六进制公钥" /></label>
                  <label class="field">扫描策略摘要<input v-model.trim="form.scanner.profileSha256" :pattern="digestPattern" spellcheck="false" :placeholder="digestHelp" /></label>
                </div>
                <label class="ac-check"><input type="checkbox" v-model="form.scanner.trusted" />已独立核对公钥与策略，批准将该扫描器加入信任列表。</label>
              </div>
            </details>
            <article v-for="m in draft.models" :key="m.model" class="ac-stack ac-subject">
              <div class="ac-row">
                <h3>{{ asLabel('models', m.model) }}</h3>
                <span class="ac-meta">{{ m.needsPin ? '待固定制品' : '已固定制品' }} · {{ outcomeLabels[m.scan] || '签名待核对' }}</span>
              </div>
              <div class="ac-actions">
                <template v-if="m.needsPin">
                  <button type="button" class="ac-link" v-if="!form.pins[m.model]" @click="form.pins[m.model] = {version:'',artifact:'',digest:''}">补充制品信息</button>
                  <button type="button" class="ac-link" v-else @click="delete form.pins[m.model]">移除制品信息</button>
                </template>
                <button type="button" class="ac-link" v-if="!form.scans[m.model]" @click="form.scans[m.model] = {report:'', outcome:'', scannedAt:'', expiresAt:'', signature:''}">登记签名结果</button>
                <button type="button" class="ac-link" v-else @click="delete form.scans[m.model]">移除签名结果</button>
              </div>
              <label v-if="!m.openaiChat" class="ac-check"><input type="checkbox" v-model="form.openaiChat" :value="m.model" />已验证兼容 OpenAI Chat，更新响应格式</label>
              <div class="ac-fields" v-if="form.pins[m.model]">
                <label class="field">模型版本<input required v-model.trim="form.pins[m.model].version" :pattern="idPattern" maxlength="80" /></label>
                <label class="field">制品编号<input required v-model.trim="form.pins[m.model].artifact" :pattern="idPattern" maxlength="71" placeholder="自动添加 artifact: 前缀" /></label>
                <label class="field">制品 SHA-256<input required v-model.trim="form.pins[m.model].digest" :pattern="digestPattern" spellcheck="false" :placeholder="digestHelp" /></label>
              </div>
              <div v-if="form.scans[m.model]" class="ac-stack">
                <div class="ac-fields">
                  <label class="field">扫描结论<select required v-model="form.scans[m.model].outcome"><option value="">选择已签名结论</option><option value="completed_pass">通过</option><option value="completed_fail">未通过</option></select></label>
                  <label class="field">扫描时间<input required v-model.trim="form.scans[m.model].scannedAt" placeholder="带时区的 RFC 3339 时间" /></label>
                  <label class="field">到期时间<input required v-model.trim="form.scans[m.model].expiresAt" placeholder="与签名一致，最长 7 天" /></label>
                </div>
                <div class="ac-fields">
                  <label class="field">报告 SHA-256<input required v-model.trim="form.scans[m.model].report" :pattern="digestPattern" spellcheck="false" :placeholder="digestHelp" /></label>
                  <label class="field">Ed25519 签名<input required v-model.trim="form.scans[m.model].signature" :pattern="signaturePattern" spellcheck="false" placeholder="128 位小写十六进制签名" /></label>
                </div>
              </div>
            </article>
          </div>
        </details>
        <div class="ac-inset ac-stack">
          <label class="ac-check"><input type="checkbox" v-model="form.enforce" />证据齐备时自动启用对应的授权期限、文档摘要与处理条款限制</label>
          <div class="ac-row">
            <label class="field ac-compact">回归测试包编号<input v-model.number="form.packId" type="number" min="1" placeholder="仅有一个时自动选择" /></label>
            <div class="ac-actions">
              <button type="button" class="ac-link" @click="Object.assign(form, preparationForm())">清空填写</button>
              <button class="button button-primary" type="submit">预览草稿与回归</button>
            </div>
          </div>
        </div>
      </fieldset>
    </form>
    <p v-else class="ac-empty ac-sheet">尚无 AI 目录。<a class="ac-link" :href="home + 'ai-security?section=applications'">创建应用配置</a></p>
    <div v-if="preview || error" ref="response" tabindex="-1" class="ac-stack">
      <p class="message message-error" role="alert" v-if="error">{{ error }}</p>
      <section v-if="preview && review" class="ac-sheet ac-pad ac-review">
        <div class="ac-row"><h2>{{ preview.changed ? '预计生成草稿 v' + review.revision : '草稿无变化' }}</h2>
          <span class="ac-chip" :class="preview.gateEligible ? 'is-good' : 'is-warm'">{{ regressionLabels[preview.regression] || '回归待核对' }}{{ preview.packId ? ' · #' + preview.packId : '' }}</span>
        </div>
        <p>{{ preview.gateEligible ? '满足本次技术门槛。' : '尚未满足发布技术门槛。' }}{{ preview.independentReviewRequired ? '发布前需要独立复核。' : '' }}</p>
        <ul class="ac-tags">
          <li>授权期限 · {{ review.requireLeases ? '要求' : '未强制' }}</li>
          <li>固定文档 · {{ review.requirePinnedDocuments ? '要求' : '未强制' }}</li>
          <li>严格条款 · {{ review.strictDestinations ? '要求' : '未强制' }}</li>
        </ul>
        <p v-if="preview.invalidations || preview.intakeBindingsToRenew || preview.gatewayRebindRequired" class="ac-warning">
          保存将使 {{ preview.invalidations }} 项审批失效。发布后需续接 {{ preview.intakeBindingsToRenew }} 个回执来源{{ preview.gatewayRebindRequired ? '，并重新绑定网关' : '' }}。
        </p>
        <label v-if="preview.changed" class="ac-check"><input type="checkbox" v-model="confirm" :disabled="busy" />已确认变更及审批影响，仅保存当前草稿。</label>
        <div class="ac-actions">
          <button v-if="preview.changed" type="button" :disabled="!confirm || busy" class="button button-primary" @click="submit(true)">确认保存草稿</button>
          <a class="ac-link" :href="home + 'ai-security?tab=evaluations'">回归与发布复核</a>
        </div>
      </section>
    </div>
  </div>
</template>
