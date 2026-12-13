<script setup lang="ts">
import { computed, nextTick, onUnmounted, ref, watch } from 'vue'
import { ApiError, InputError, describeError, mutationNeedsReadback, formatDate, request } from './api'
import { aiDecisionLabel, aiString, type AISecurityBundle } from './ai-security'
import { aiText, type AIRecord } from './ai-security-editor'
import AISecurityEvidence from './AISecurityEvidence.vue'
import AISecurityExecutionRegression from './AISecurityExecutionRegression.vue'
import AISecurityHistory from './AISecurityHistory.vue'
import ResultReference from './ResultReference.vue'
import { parseRecipe, readRecipe, regressionFamily, type RegressionFamily, type RegressionPack } from './regression-recipes'
import { aiHistoryQuery, aiHistoryRecordId, type AIHistoryPage } from './ai-security-history'

const props = defineProps<{ base: string; bundle: AISecurityBundle; canWrite: boolean; canReview: boolean; draftChanged: boolean }>()
const emit = defineEmits<{ refresh: []; sessionExpired: [] }>()
const controller = new AbortController()
const packs = ref<AIRecord[]>([]), requiredDimensions = ref<string[]>([])
const currentEngine = ref(''), currentInspection = ref('')
const packsFresh=ref(false),currentGate=ref('')
const packHistory=ref<{latest:()=>Promise<unknown>;unfiltered:()=>Promise<unknown>}|null>(null),evaluationHistory=ref<{latest:()=>Promise<unknown>;unfiltered:()=>Promise<unknown>}|null>(null)
const evaluationRecords=ref<AIRecord[]>([])
const evaluationOptions=computed(()=>[...new Map([...evaluationRecords.value,...props.bundle.evaluations].map(item=>[aiString(item,'id'),item])).values()])
const comparedSources=ref<{from:AIRecord;to:AIRecord}|null>(null)
const mutationUnknown=ref<{kind:string;revision:number;reference:string;read:boolean;publishedRevision?:number}>()
const loading = ref(false), busy = ref(''), error = ref(''), feedback = ref('')
const selectedPack = ref(''), packageJSON = ref(''), preview = ref<AIRecord | null>(null)
const selectedEvidence = ref<AIRecord | null>(null), comparison = ref<AIRecord | null>(null)
const selectedPackEvidence = ref<AIRecord | null>(null)
const fromEvaluation = ref(''), toEvaluation = ref(''), publishEvaluation = ref(''), publishConfirmed = ref(false)
const referencePack = ref<RegressionPack>()
const recipe = computed(() => parseRecipe(packageJSON.value, referencePack.value))
const previewInput = ref('')
const recipeVersion = ref('')
const recipeChanged = ref(false)
const newVersion = computed(() => /^\d{1,4}\.\d{1,4}\.\d{1,4}$/.test(recipeVersion.value) &&
  recipeVersion.value !== recipe.value?.version)
const importFile = ref<HTMLInputElement>()
const versionField = ref<HTMLInputElement>()
const packSelect = ref<HTMLSelectElement>()
const family = ref<RegressionFamily>()
const validated = computed(() => preview.value && referencePack.value && readRecipe(preview.value.pack, referencePack.value))
const adopted = ref<AIRecord>()
const availablePacks = computed(() => {
  const frozen = adopted.value
  if (!frozen || packs.value.some(item => item.id === frozen.id)) return packs.value
  return [frozen, ...packs.value]
})
const canImport = computed(() => validated.value?.resultVersion === 1 && !!validated.value.digest &&
  previewInput.value === packageJSON.value && !!family.value && !family.value.frozen &&
  !recipeChanged.value && !mutationUnknown.value && packsFresh.value)
function resetPreview() {
  preview.value = null
  previewInput.value = ''
  family.value = undefined
}
const publishEligible=computed(()=>eligible.value.some(item=>aiString(item,'id')===publishEvaluation.value))
const eligible = computed(() => packsFresh.value?evaluationOptions.value.filter(item => item.gateEligible===true && Number(item.configurationRevision)===props.bundle.revision && item.gateVersion===currentGate.value && currentEngine.value && item.engineVersion===currentEngine.value && item.inspectionVersion===currentInspection.value && item.pack && typeof item.pack==='object'):[])
watch([fromEvaluation,toEvaluation],()=>{comparison.value=null;comparedSources.value=null})
watch(packageJSON, resetPreview, {flush:'sync'})
watch([publishEvaluation, () => props.bundle.revision, () => props.draftChanged], () => { publishConfirmed.value = false })
watch(() => props.bundle.revision, () => { publishEvaluation.value = ''; comparison.value = null })
onUnmounted(() => controller.abort())

function records(value: unknown): AIRecord[] {
  return Array.isArray(value) ? value.filter((item): item is AIRecord => item !== null && typeof item === 'object' && !Array.isArray(item)) : []
}
const dimensionLabels:Record<string,string>={identity:'身份边界',request_lifetime:'请求时效',rag:'知识权限',model:'模型外发',tool:'工具授权',deny_all:'明确停用'}
function strings(value:unknown):string[]{return Array.isArray(value)?value.filter((item):item is string=>typeof item==='string'):[]}
function riskLabel(tag: string) {
  if (tag === 'authorization') return '授权控制'
  if (tag === 'upgrade-regression') return '升级回归'
  return tag
}
function probeName(name: string) {
  return name.replace(/^rag/, '知识检索 · ').replace(/^model/, '模型 · ').replace(/^tool/, '工具 · ').replace('文档ACL','文档权限')
}
function dimensions(value:unknown){return strings(value).map(item=>dimensionLabels[item] || item).join('、')}
function packLabel(value:unknown){const p=value as AIRecord|null;return p&&typeof p==='object'?(aiString(p,'packId') || '包标识未记录')+' · '+(aiString(p,'version') || '版本未记录'):'版本化测试包未记录'}
function caseResult(value:unknown){const c=value as AIRecord|null;if(!c||typeof c!=='object')return '未提供';return (c.status==='not_applicable'?'不适用':c.passed===true?'通过':c.passed===false?'未通过':'结果未记录')+' · '+aiString(c,'actual')+' · '+aiString(c,'code')}
function fail(cause: unknown) {
  if (controller.signal.aborted) return
  if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
  error.value = describeError(cause)
}
async function loadPacks() { await packHistory.value?.latest() }
function receivePacks(out:AIHistoryPage) {
  packs.value=records(out.items);packsFresh.value=true;loading.value=false
  currentEngine.value=out.engineVersion || '';currentInspection.value=out.inspectionVersion || '';currentGate.value=out.latestGate || ''
  requiredDimensions.value=out.requiredDimensions || []
  if(selectedPack.value && !availablePacks.value.some(item=>aiString(item,'id')===selectedPack.value))selectedPack.value=''
}
async function action(name: string, run: () => Promise<void>) {
  if (busy.value || mutationUnknown.value && ['import','evaluate','publish'].includes(name)) return
  const context={kind:name,revision:props.bundle.revision,reference:name==='publish'?publishEvaluation.value:name==='evaluate'?'本次回归请求':'本次测试包',read:false}
  busy.value = name; error.value = ''; feedback.value = ''
  try {
    await run()
  } catch (cause) {
    if (['import','evaluate','publish'].includes(name) && mutationNeedsReadback(cause, true)) mutationUnknown.value = context
    if (name === 'import') resetPreview()
    fail(cause)
  } finally { busy.value = '' }
}
async function readMutationHistory(){
 if(!mutationUnknown.value || busy.value)return
 busy.value='readback';error.value=''
 const original=mutationUnknown.value;original.read=false
 try{const [packsRead,evaluationsRead,configuration]=await Promise.all([packHistory.value?.unfiltered(),evaluationHistory.value?.unfiltered(),request<AISecurityBundle>(props.base,{signal:controller.signal})]);if(controller.signal.aborted || mutationUnknown.value!==original)return;if(packsRead!==true || evaluationsRead!==true || !Number.isSafeInteger(configuration.revision) || !Number.isSafeInteger(configuration.publishedRevision))throw new InputError('历史记录未全部成功读取，原操作继续保持锁定。');original.read=true;original.publishedRevision=configuration.publishedRevision;emit('refresh')}catch(cause){fail(cause)}finally{busy.value=''}
}
async function loadBaseline() {
  if (referencePack.value) return referencePack.value
  const out = await request<RegressionPack>(props.base + '/regression-packs/baseline', { signal: controller.signal })
  if (!readRecipe(out, out)) throw new InputError('平台基线不完整，请刷新后重试。')
  referencePack.value = out
  return out
}

function chooseRecipe(pack: RegressionPack) {
  packageJSON.value = JSON.stringify(pack)
  resetPreview()
  recipeChanged.value = false
  const [major, minor, patch] = pack.version.split('.').map(Number)
  recipeVersion.value = patch >= 0 && patch < 9999 ? [major, minor, patch + 1].join('.') : ''
}

async function chooseFile() {
  const file = importFile.value?.files?.[0]
  if (!file || busy.value || !props.canWrite) return
  if (importFile.value) importFile.value.value = ''
  packageJSON.value = ''
  await action('read', async () => {
    if (file.size > 262144) throw new InputError('测试包不能超过 256 KiB。文件未上传。')
    const reference = await loadBaseline()
    const pack = parseRecipe(await file.text(), reference)
    if (!pack) throw new InputError('请选择平台基线或已签发的测试包结果。自定义正文、用例名称或未知字段不能导入。文件未上传。')
    chooseRecipe(pack)
    feedback.value = '已在浏览器核对格式。请确认用例，再校验工作区签发的引用。'
  })
}

function changeOutcome(index: number, event: Event) {
  const value = (event.target as HTMLSelectElement).value
  const current = recipe.value
  if (!current || !['configured','deny','allow'].includes(value)) return
  const cases = current.cases.map((row, i) => i === index ? {...row, expectedOutcome: value} : row)
  packageJSON.value = JSON.stringify({...current, digest: undefined, cases})
  recipeChanged.value = true
  feedback.value = ''
}

function applyVersion() {
  if (!recipe.value || !newVersion.value) return
  chooseRecipe({...recipe.value, version:recipeVersion.value, digest:undefined})
  feedback.value = '已更新本地版本，请重新校验后导入。'
}

async function baseline() {
  await action('baseline', async () => {
    const out = await loadBaseline()
    chooseRecipe(out)
    feedback.value = '基线已载入待核对区，尚未导入或发布。'
  })
}
async function viewPack(id: unknown) {
  await action('view-pack', async () => {
    const reference=aiHistoryRecordId(String(id));const out=await request<AIRecord>(props.base + '/regression-packs/' + reference, { signal: controller.signal });if(aiString(out,'id')!==reference)throw new InputError('返回测试包与所选编号不一致，未替换当前证据。');selectedPackEvidence.value=out
  })
}
async function viewEvaluation(id:unknown){await action('view-evaluation',async()=>{const reference=aiHistoryRecordId(String(id));const out=await request<AIRecord>(props.base+'/evaluations/'+reference,{signal:controller.signal});if(aiString(out,'id')!==reference)throw new InputError('返回回归与所选编号不一致，原证据保留。');selectedEvidence.value=out})}
async function validatePack() {
  if (!props.canWrite) return
  await action('validate', async () => {
    resetPreview()
    const pack = recipe.value
    if (!pack || recipeChanged.value) throw new InputError('请先选择有效的测试包版本。')
    const input = packageJSON.value
    const url = props.base + '/regression-packs'
    const signal = controller.signal
    const out = await request<AIRecord>(url + '/validate', { method: 'POST', body: JSON.stringify({pack}), signal })
    const issued = referencePack.value && readRecipe(out.pack, referencePack.value)
    if (!issued || issued.cases.length !== out.caseCount || issued.cases.length !== pack.cases.length ||
        !Array.isArray(out.coverageGaps) || !Array.isArray(out.coveredDimensions) || !Array.isArray(out.requiredDimensions)) {
      throw new InputError('校验结果不完整，请重新校验。')
    }
    const history = await regressionFamily(issued, before => {
      const params = aiHistoryQuery('regression-packs', {kind:'', outcome:'', status:''}, before)
      return request<AIHistoryPage>(url + '?' + params, {signal})
    })
    if (signal.aborted || packageJSON.value !== input) return
    family.value = history
    preview.value = out
    previewInput.value = input
  })
}

async function adoptPack(item: AIRecord) {
  if (busy.value || !props.canWrite) return
  adopted.value = item
  selectedPack.value = aiString(item, 'id')
  feedback.value = '已选择冻结包 #' + selectedPack.value + '，尚未运行回归。'
  await nextTick()
  packSelect.value?.scrollIntoView({block:'center'})
  packSelect.value?.focus({preventScroll:true})
}

async function importPack() {
  const pack = validated.value
  const state = family.value
  if (!props.canWrite || !canImport.value || !pack || !state) return
  await action('import', async () => {
    const out = await request<AIRecord>(props.base + '/regression-packs', {
      method: 'POST', body: JSON.stringify({expectedLatestVersion: state.latest, pack}), signal: controller.signal,
    })
    selectedPack.value = aiHistoryRecordId(String(out.id))
    adopted.value = out
    resetPreview()
    await loadPacks()
    feedback.value = '测试包已冻结导入，尚未运行回归或发布配置。'
  })
}
async function runEvaluation(legacy = false) {
  if (!props.canWrite || props.draftChanged || !legacy && !selectedPack.value) return
  await action('evaluate', async () => {
    selectedEvidence.value = await request<AIRecord>(props.base + '/evaluations', { method: 'POST', body: JSON.stringify(legacy ? {} : { packId: Number(selectedPack.value) }), signal: controller.signal })
    emit('refresh');await evaluationHistory.value?.latest(); feedback.value = '回归已完成。请核对失败项、覆盖缺口与发布资格，随后由独立账号复核。'
  })
}
async function compareEvaluations() {
  if (!fromEvaluation.value || !toEvaluation.value || fromEvaluation.value === toEvaluation.value) return
  await action('compare', async () => {
    const from=aiHistoryRecordId(fromEvaluation.value),to=aiHistoryRecordId(toEvaluation.value)
    const [source,target]=await Promise.all([request<AIRecord>(props.base+'/evaluations/'+from,{signal:controller.signal}),request<AIRecord>(props.base+'/evaluations/'+to,{signal:controller.signal})])
    if(aiString(source,'id')!==from || aiString(target,'id')!==to)throw new InputError('返回的历史记录引用不匹配，请重新核对编号。')
    const out=await request<AIRecord>(props.base+'/evaluations/'+to+'/compare?against='+encodeURIComponent(from),{signal:controller.signal})
    comparedSources.value={from:source,to:target};comparison.value=out
  })
}
async function publish() {
  if (!props.canReview || props.draftChanged || !publishEvaluation.value || !publishEligible.value) return
  await action('publish', async () => {
    if (!publishConfirmed.value) return
    await request(props.base + '/publish', { method: 'POST', body: JSON.stringify({ expectedRevision: props.bundle.revision, evaluationId: Number(publishEvaluation.value), note: 'approved' }), signal: controller.signal })
    publishEvaluation.value = ''; publishConfirmed.value = false; emit('refresh')
    feedback.value = '已独立复核并发布此配置修订。客户侧仍需采用版本并验证实际执行。'
  })
}
function gateLabel(item: AIRecord) {
  if(!item.engineVersion || !item.inspectionVersion || !item.gateVersion)return '历史版本未完整记录，不能采用当前版本补算发布资格'
  if(item.gateVersion==='legacy')return '旧诊断记录，不满足版本化发布门禁'
  if(item.gateEligible!==true)return '保存时未满足该版本门禁'
  if(Number(item.configurationRevision)!==props.bundle.revision)return '保存时通过，属于历史配置修订'
  return '保存时满足该版本门禁；当前发布须由服务端重新核对'
}
</script>

<template>
  <AISecurityExecutionRegression :base="base" :published-digest="bundle.publishedDigest" @session-expired="emit('sessionExpired')" />
  <p v-if="error" class="message message-error" role="alert">{{ error }}</p>
  <p v-if="feedback" class="message message-success" role="status">{{ feedback }}</p>
  <section class="panel" :aria-busy="loading || !!busy">
    <div v-if="mutationUnknown" class="message message-warning" role="status"><p>上次{{ {import:'测试包导入',evaluate:'回归运行',publish:'独立发布'}[mutationUnknown.kind] || '写入' }}结果尚未核实（原配置修订 {{mutationUnknown.revision}} · 引用 {{mutationUnknown.reference || '本次测试包'}}）。不能把回包丢失视为未保存，原输入保留。</p><button type="button" class="button button-secondary" :disabled="!!busy" @click="readMutationHistory">重新读取配置与最新历史</button><p v-if="mutationUnknown.read">已读取最新有界历史；服务端已发布修订 {{mutationUnknown.publishedRevision || '尚未发布'}}。请核对上次记录，未出现在当前页不表示没有保存。</p><button v-if="mutationUnknown.read" type="button" class="button button-secondary" :disabled="!!busy" @click="mutationUnknown=undefined;publishEvaluation=''">已核对记录，准备新的操作</button></div>
    <div class="ai-security-heading"><div><h2>回归测试包</h2><p>用已登记的合成用例检查策略。实际调用效果由客户侧执行回执验证。</p></div><button class="button button-secondary" :disabled="loading || !!busy" @click="loadPacks">刷新测试包</button></div>
    <div class="ai-security-body">
      <p v-if="loading" role="status">正在读取版本化测试包…</p>
      <p>可验证维度包括{{ requiredDimensions.length ? dimensions(requiredDimensions) : '平台基线支持的控制项' }}。发布时按实际启用范围检查覆盖情况。</p>
      <div class="ai-security-actions">
        <button class="button button-secondary" :disabled="!!busy" @click="baseline">载入平台基线</button>
        <template v-if="canWrite">
          <button class="button button-secondary" :disabled="!!busy" @click="importFile?.click()">选择结果文件</button>
          <input ref="importFile" type="file" hidden accept=".json,application/json" @change="chooseFile">
          <span class="table-secondary">仅导入已登记的用例或工作区签发的结果，最大 256 KiB。</span>
        </template>
      </div>
      <details v-if="recipe" open class="ai-regression-import">
        <summary>核对测试包 · {{ recipe.cases.length }} 个用例</summary>
        <div class="recipe-version">
          <div><strong>{{ recipe.packId }}</strong><p class="table-secondary">当前版本 {{ recipe.version }}</p></div>
          <template v-if="canWrite">
            <label class="field">新版本号
              <input ref="versionField" v-model.trim="recipeVersion" maxlength="14" class="mono" placeholder="例如 1.0.1" autocomplete="off" :disabled="!!busy">
            </label>
            <button class="button button-secondary" type="button" :disabled="!!busy || !newVersion" @click="applyVersion">应用新版本</button>
          </template>
        </div>
        <div class="table-scroll recipe-list" tabindex="0" role="region" aria-label="合成用例和预期结果">
          <table class="data-table">
            <thead><tr><th scope="col">验证维度</th><th scope="col">合成用例</th><th scope="col">预期结果</th></tr></thead>
            <tbody><tr v-for="(item,index) in recipe.cases" :key="item.id">
              <td>{{ dimensionLabels[item.dimension] || item.dimension }}</td>
              <th scope="row">{{ probeName(item.name) }}</th>
              <td><select :aria-label="probeName(item.name) + '的预期结果'" :value="item.expectedOutcome" :disabled="!canWrite || !!busy" @change="changeOutcome(index, $event)">
                <option value="configured">按配置</option><option value="deny">拒绝</option><option value="allow">允许</option>
              </select></td>
            </tr></tbody>
          </table>
        </div>
        <p v-if="recipeChanged" class="message message-warning" role="status">预期结果已修改。请先设置新版本号，再提交校验。</p>
        <div v-if="canWrite" class="ai-security-actions">
          <button type="button" class="button button-primary" :disabled="!!busy || recipeChanged" @click="validatePack">{{ busy === 'validate' ? '正在校验版本…' : '校验与预览' }}</button>
          <span class="table-secondary">校验只生成预览，确认后才会导入。</span>
        </div>
        <div v-if="preview && family && validated" class="ai-security-result recipe-preview">
          <h3>服务端校验预览</h3>
          <dl class="ai-security-facts">
            <div><dt>包版本</dt><dd>{{ validated.version }} · {{ preview.caseCount }} 个用例</dd></div>
            <div><dt>已覆盖 {{ strings(preview.coveredDimensions).length }} 个维度</dt><dd>{{ dimensions(preview.coveredDimensions) || '尚无覆盖' }}</dd></div>
            <div><dt>结果摘要</dt><dd><ResultReference :value="validated.digest || ''" label="校验结果摘要" /></dd></div>
          </dl>
          <p v-if="strings(preview.coverageGaps).length" class="message message-warning">待覆盖维度包括{{ dimensions(preview.coverageGaps) }}。</p>
          <p v-else class="table-secondary">基线维度已覆盖。发布前还需按当前配置核对必测用例。</p>
          <details>
            <summary>查看校验结果 JSON</summary>
            <pre class="ai-security-code" data-copy-enhanced="true" tabindex="0" role="region" aria-label="当前测试包校验 JSON">{{ JSON.stringify(preview,null,2) }}</pre>
          </details>
          <div class="ai-security-actions">
            <template v-if="family.frozen && family.sameContent">
              <p role="status">与冻结包 #{{ family.frozen.id }} 内容相同，可直接复用。<span v-if="family.latest !== validated.version">最新版本为 {{ family.latest }}。</span></p>
              <button v-if="canWrite" class="button button-primary" type="button" :disabled="!!busy" @click="adoptPack(family.frozen)">复用冻结包 #{{ family.frozen.id }}</button>
            </template>
            <template v-else-if="family.frozen">
              <p role="status">同版本已冻结，内容与本次校验不同。请使用新版本号。</p>
              <button type="button" class="button button-secondary" @click="versionField?.focus()">设置新版本号</button>
            </template>
            <template v-else>
              <p role="status">{{ family.latest ? '上一版本为 ' + family.latest : '这是该测试包的首个版本' }}。导入后内容将无法修改。</p>
              <button v-if="canWrite" type="button" class="button button-primary" :disabled="!!busy || !canImport" @click="importPack">冻结并导入此测试包版本</button>
            </template>
          </div>
        </div>
      </details>
    </div>
    <AISecurityHistory ref="packHistory" :base="base" collection="regression-packs" @loaded="receivePacks" @load-start="loading=true;packsFresh=false" @load-error="loading=false;packsFresh=false" @session-expired="emit('sessionExpired')"><template #default="{items}"><div v-if="items.length" class="table-scroll" role="region" aria-label="版本化安全测试包" tabindex="0"><table class="data-table ai-regression-table ai-regression-packs-table"><thead><tr><th scope="col">测试包与版本</th><th scope="col">风险与必测维度</th><th scope="col">摘要与来源时点</th><th scope="col" class="table-actions">核对</th></tr></thead><tbody><tr v-for="item in items" :key="aiString(item,'id')" :class="{ 'is-selected': selectedPack === aiString(item, 'id') }"><th scope="row"><span class="mono">{{ aiString(item,'packId') }}</span><span class="table-secondary">{{ aiString(item,'version') }} · {{ Number(item.caseCount || 0).toLocaleString('zh-CN') }} 个探针</span></th><td>{{ strings(item.riskTags).map(riskLabel).join('、') || '未标注' }}<span class="table-secondary">{{ dimensions(item.requiredDimensions) }}</span></td><td><ResultReference :value="aiString(item,'resultDigest') || aiString(item,'digest')" label="测试包结果摘要" /><time class="table-secondary table-date" :datetime="aiString(item,'createdAt')" :title="aiString(item,'createdAt')">{{ formatDate(aiString(item,'createdAt')) }}</time></td><td class="table-actions"><button class="button button-secondary" :disabled="!!busy" @click="viewPack(item.id)">查看冻结包</button><button class="button button-secondary" :aria-pressed="selectedPack === aiString(item, 'id')" :disabled="!!busy || !canWrite" @click="adoptPack(item)">采用此包准备回归</button></td></tr></tbody></table></div>
</template></AISecurityHistory>
    <div v-if="selectedPackEvidence" class="ai-security-body"><h3>冻结包内容，尚未运行</h3><p class="mono">{{ aiString(selectedPackEvidence,'packId') }} · {{ aiString(selectedPackEvidence,'version') }}</p><div class="table-scroll" role="region" aria-label="冻结测试包探针" tabindex="0"><table class="data-table ai-regression-table ai-regression-cases-table"><thead><tr><th scope="col">用例与标识</th><th scope="col">合成探针</th><th scope="col">风险维度</th><th scope="col">预期</th></tr></thead><tbody><tr v-for="item in records(selectedPackEvidence.cases)" :key="aiString(item,'id')"><th scope="row">{{ aiString(item,'name') }}<span class="table-secondary mono">{{ aiString(item,'id') }}</span></th><td><code class="mono">{{ aiString(item,'probe') }}</code></td><td><span class="mono">{{ dimensionLabels[aiString(item,'dimension')] || aiString(item,'dimension') }}</span></td><td><span class="badge" :class="item.expectedOutcome==='configured' ? 'status-draft' : item.expectedOutcome==='allow' ? 'status-verified' : item.expectedOutcome==='deny' ? 'status-danger' : 'status-needs_work'">{{ item.expectedOutcome==='configured'?'按配置门槛':aiDecisionLabel({outcome:item.expectedOutcome}) }}</span></td></tr></tbody></table></div><details><summary>查看完整冻结测试包 JSON</summary><pre class="ai-security-code" data-copy-enhanced="true" tabindex="0" role="region" aria-label="当前选择的完整冻结回归证据 JSON">{{ JSON.stringify(selectedPackEvidence,null,2) }}</pre></details></div>
  </section>
  <section class="panel">
    <div class="ai-security-heading"><div><h2>运行并保存当前修订的回归</h2><p>回归结果绑定配置修订和测试包摘要；失败、探针不适用和缺少必测维度都会影响发布资格。</p></div></div>
    <form class="ai-security-body" @submit.prevent="runEvaluation(false)"><fieldset class="ai-security-fields" :disabled="!canWrite || !!busy || !!mutationUnknown || draftChanged"><label class="field field-wide">采用测试包<select ref="packSelect" v-model="selectedPack" required><option value="">选择已冻结测试包版本</option><option v-for="item in availablePacks" :key="aiString(item,'id')" :value="aiString(item,'id')">{{ aiString(item,'packId') }} · {{ aiString(item,'version') }}</option></select></label></fieldset><p v-if="draftChanged" class="message message-warning">当前草稿未保存或基于旧修订，请先保存或重新载入。</p><div class="ai-security-actions"><button class="button button-primary" :disabled="!canWrite || !!busy || !!mutationUnknown || draftChanged || !selectedPack">{{ busy==='evaluate'?'正在运行…':'运行版本化安全回归' }}</button><button class="button button-secondary" type="button" :disabled="!canWrite || !!busy || !!mutationUnknown || draftChanged" @click="runEvaluation(true)">仅运行旧版诊断</button></div></form>
    <AISecurityHistory ref="evaluationHistory" :base="base" collection="evaluations" @loaded="evaluationRecords=$event.items" @session-expired="emit('sessionExpired')"><template #default="{items}"><div v-if="items.length" class="table-scroll" role="region" aria-label="安全回归与发布资格" tabindex="0"><table class="data-table ai-regression-table ai-regression-evals-table"><thead><tr><th scope="col">回归记录</th><th scope="col">采用版本</th><th scope="col">结果与缺口</th><th scope="col" class="table-actions">证据</th></tr></thead><tbody><tr v-for="item in items" :key="aiString(item,'id')" :class="{ 'is-selected': selectedEvidence && aiString(selectedEvidence, 'id') === aiString(item, 'id') }"><th scope="row"><span class="mono">#{{ aiString(item,'id') }}</span><time class="table-secondary table-date" :datetime="aiString(item,'createdAt')" :title="aiString(item,'createdAt')">{{ formatDate(aiString(item,'createdAt')) }}</time></th><td>配置修订 {{ aiString(item,'configurationRevision') }}<span class="table-secondary">{{ packLabel(item.pack) }}</span><span class="table-secondary mono">引擎 {{ aiString(item,'engineVersion') || '未记录' }}</span><span class="table-secondary mono">检测 {{ aiString(item,'inspectionVersion') || '未记录' }} · 门禁 {{ aiString(item,'gateVersion') || '未记录' }}</span></td><td><span class="badge" :class="item.gateEligible === true ? 'status-verified' : item.gateEligible === false ? 'status-danger' : 'status-in_review'">{{ aiDecisionLabel(item) }}</span><span class="table-secondary">{{ gateLabel(item) }}</span><span v-if="strings(item.coverageGaps).length" class="table-secondary">{{ strings(item.coverageGaps).length }} 项覆盖缺口</span><details v-if="strings(item.coverageGaps).length"><summary>核对缺口代码</summary><p class="table-secondary mono">{{ aiText(item.coverageGaps) }}</p></details></td><td class="table-actions"><button class="button button-secondary" :aria-pressed="Boolean(selectedEvidence && aiString(selectedEvidence, 'id') === aiString(item, 'id'))" :disabled="!!busy" @click="viewEvaluation(item.id)">展开用例结果</button></td></tr></tbody></table></div>
</template></AISecurityHistory>
    <div v-if="selectedEvidence" class="ai-security-body"><AISecurityEvidence :record="selectedEvidence" /></div>
  </section>
  <section class="panel">
    <div class="ai-security-heading"><div><h2>比较配置或测试包升级的影响</h2><p>用例增删和内容变化单独列示；相同标识但探针或预期变化，不能当成同一测试结果提升。</p></div></div>
    <form class="ai-security-body" @submit.prevent="compareEvaluations"><fieldset class="ai-security-fields" :disabled="!!busy"><label class="field">基准回归<input v-model.trim="fromEvaluation" class="mono" type="number" min="1" step="1" list="ai-evaluation-history-options" required placeholder="输入基准回归编号"><small>可以输入当前页以外的历史编号；比较前逐条读取并核对真实记录。</small></label><label class="field">待比较回归<input v-model.trim="toEvaluation" class="mono" type="number" min="1" step="1" list="ai-evaluation-history-options" required placeholder="输入待比较回归编号"><datalist id="ai-evaluation-history-options"><option v-for="item in evaluationOptions" :key="aiString(item,'id')" :value="aiString(item,'id')">修订 {{ aiString(item,'configurationRevision') }} · {{ aiString(item,'engineVersion') || '引擎未记录' }}</option></datalist></label></fieldset><div class="ai-security-actions"><button class="button button-secondary" :disabled="!!busy || !fromEvaluation || !toEvaluation || fromEvaluation===toEvaluation">比较冻结结果</button></div></form>
    <div v-if="comparison && comparedSources" class="ai-security-body"><dl class="ai-security-facts"><div v-for="(source,label) in comparedSources" :key="label"><dt>{{ label==='from'?'实际基准':'实际待比较' }}</dt><dd>#{{ aiString(source,'id') }} · 配置修订 {{ aiString(source,'configurationRevision') || '未记录' }}<span class="table-secondary">引擎 {{ aiString(source,'engineVersion') || '未记录' }} · 检测 {{ aiString(source,'inspectionVersion') || '未记录' }} · 门禁 {{ aiString(source,'gateVersion') || '未记录' }}</span><span class="table-secondary">{{ packLabel(source.pack) }} · {{ formatDate(aiString(source,'createdAt')) }}</span><span class="table-secondary mono">目录 {{ aiString(source,'catalogDigest') || '未记录' }}</span></dd></div></dl><p>新增用例：{{ aiText(comparison.addedCaseIds) || '无' }}；移除用例：{{ aiText(comparison.removedCaseIds) || '无' }}</p><p>同标识发生变化：{{ records(comparison.changedCases).length }} 项；回归退化：{{ records(comparison.regressions).length }} 项。</p><div v-if="records(comparison.changedCases).length" class="table-scroll" role="region" aria-label="升级前后用例差异" tabindex="0"><table class="data-table ai-regression-table ai-regression-diff-table"><thead><tr><th scope="col">用例与变化类型</th><th scope="col">基准结果</th><th scope="col">当前结果</th></tr></thead><tbody><tr v-for="change in records(comparison.changedCases)" :key="aiString(change,'id')"><th scope="row"><span class="mono">{{ aiString(change,'id') }}</span><span class="table-secondary">{{ change.definitionChanged?'用例定义变化':'同一定义的结果变化' }}</span></th><td>{{ caseResult(change.before) }}</td><td>{{ caseResult(change.after) }}</td></tr></tbody></table></div><details><summary>查看完整冻结比较 JSON</summary><pre class="ai-security-code" data-copy-enhanced="true" tabindex="0" role="region" aria-label="当前选择的完整冻结回归证据 JSON">{{ JSON.stringify(comparison,null,2) }}</pre></details></div>
  </section>
  <section class="panel">
    <div class="ai-security-heading"><div><h2>独立复核并发布配置</h2><p>候选仅依据真实保存的门禁、引擎与检测版本筛选；最新测试包、当前配置及独立性由服务端在发布时重新核对。配置修改人不能自行完成发布复核。</p></div></div>
    <form class="ai-security-body" @submit.prevent="publish"><fieldset class="ai-security-fields" :disabled="!canReview || !!busy || !!mutationUnknown || draftChanged"><label class="field field-wide">采用保存时通过的候选回归<select v-model="publishEvaluation" required><option value="">选择当前修订的已保存候选记录</option><option v-for="item in eligible" :key="aiString(item,'id')" :value="aiString(item,'id')">#{{ aiString(item,'id') }} · 修订 {{ aiString(item,'configurationRevision') }}</option></select></label><label class="field-wide recipe-confirm"><input v-model="publishConfirmed" type="checkbox" required :disabled="!publishEvaluation"> 我已核对本次回归的覆盖、结果和配置版本，同意发布第 {{ bundle.revision }} 版。</label></fieldset><div class="ai-security-actions"><button class="button button-primary" :disabled="!canReview || !!busy || !!mutationUnknown || draftChanged || !publishConfirmed || !publishEvaluation || !publishEligible">独立复核并发布此修订</button><p v-if="!canReview">当前账号可查看，发布需要负责人或复核人角色。</p></div></form>
  </section>
</template>

<style scoped>
.recipe-version, .recipe-confirm { display: flex; flex-wrap: wrap; gap: 12px; align-items: center; }
.recipe-version { margin-block: 14px; align-items: end; }
.recipe-version > div { flex: 1 1 220px; min-width: 0; overflow-wrap: anywhere; }
.recipe-version > div p { margin: 4px 0 0; }
.recipe-version label { margin: 0; max-width: 100%; }
.recipe-version input { width: 10em; max-width: 100%; }
.recipe-confirm { flex-wrap: nowrap; align-items: baseline; }
.recipe-confirm input { flex: none; accent-color: var(--accent); }
.ai-regression-import .recipe-preview { margin-top: 18px; display: grid; gap: 14px; min-width: 0; }
.recipe-preview > *, .recipe-preview .ai-security-actions p { margin: 0; min-width: 0; overflow-wrap: anywhere; }
.recipe-list { max-height: min(54vh, 560px); }
.recipe-list table { min-width: 540px; }
.recipe-list thead th { position: sticky; top: 0; z-index: 1; background: var(--table-head-solid, var(--surface-subtle)); }
.recipe-list select { width: auto; min-width: 116px; }
.ai-regression-import {
  margin-top: 1rem;
  padding: 12px 16px;
  border: 1px solid var(--card-border);
  border-radius: 13px;
  background: color-mix(in srgb, var(--surface-subtle) 50%, var(--surface-solid));
  box-shadow: var(--card-specular);
}
.ai-regression-import summary { cursor: pointer; font-weight: 620; color: var(--accent); transition: color 160ms var(--ease-apple); }
.ai-regression-import summary:hover { color: var(--ink); }
.ai-regression-import[open] > summary { padding-bottom: 10px; margin-bottom: 10px; border-bottom: 1px solid var(--line); }
.ai-regression-import form { margin-top: .8rem; }
.ai-regression-table { min-width: 900px; table-layout: fixed; }
.ai-regression-packs-table th:first-child { width: 21%; }
.ai-regression-packs-table th:nth-child(2) { width: 24%; }
.ai-regression-packs-table th:nth-child(3) { width: 29%; }
.ai-regression-packs-table th:last-child { width: 26%; }
.ai-regression-cases-table th:first-child { width: 30%; }
.ai-regression-cases-table th:nth-child(2) { width: 30%; }
.ai-regression-cases-table th:nth-child(3) { width: 22%; }
.ai-regression-cases-table th:last-child { width: 18%; }
.ai-regression-evals-table th:first-child { width: 17%; }
.ai-regression-evals-table th:nth-child(2) { width: 31%; }
.ai-regression-evals-table th:nth-child(3) { width: 35%; }
.ai-regression-evals-table th:last-child { width: 17%; }
.ai-regression-diff-table th:first-child { width: 30%; }
.ai-regression-diff-table th:nth-child(2),
.ai-regression-diff-table th:last-child { width: 35%; }
.ai-regression-table td { vertical-align: top; }
.ai-regression-table :is(th, td) { overflow-wrap: anywhere; }
.message button { margin: 6px 8px 0 0; }
.message p { margin: 0 0 10px; }
</style>
