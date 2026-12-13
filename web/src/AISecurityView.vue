<script setup lang="ts">
import { parseResultJSON } from './result-fields'
import PaginationBar from './PaginationBar.vue'
import { computed, nextTick, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { ApiError, describeError, mutationNeedsReadback, downloadFile, formatDate, request, workspacePath, type Workspace } from './api'
import Icon from './Icon.vue'
import AISecurityEntityEditor from './AISecurityEntityEditor.vue'
import AISecurityEvidence from './AISecurityEvidence.vue'
import AISecurityRuntimeChains from './AISecurityRuntimeChains.vue'
import AISecurityRuntimeInvestigation from './AISecurityRuntimeInvestigation.vue'
import AISecurityRegression from './AISecurityRegression.vue'
import AISecurityHistory from './AISecurityHistory.vue'
import CatalogRequest from './CatalogRequest.vue'
import { approvalSelection } from './catalog-approval'
import AISecurityApprovalReview from './AISecurityApprovalReview.vue'
import AISecurityMediaRollout from './AISecurityMediaRollout.vue'
import AIBedrockInventory from './AIBedrockInventory.vue'
import type { BedrockCatalogModel } from './bedrock-inventory'
import {aiHistoryRecordId,type AIHistoryPage} from './ai-security-history'
import { aiApprovalId, type AIApprovalDecision, type AIApprovalReviewIntent } from './ai-security-approvals'
import { aiConfigHasDuplicateIds, aiText, validateAIConfigurationExtensions, validateAIToolProtocol, type AIRecord, type AIRequestDraft } from './ai-security-editor'
import { aiDecision, aiDecisionLabel, aiReason, aiRecords, aiSections, aiString, type AISecurityBundle } from './ai-security'
import { RuntimeEvidenceScopeError, currentRuntimeBinding, isRuntimeDenialReceipt, matchesRuntimeApplicationScope, runtimeApplicationScope, runtimeCheckIntentQuery, runtimeEvidenceQuery, runtimeStageLabels, type RuntimeActivityBinding, type RuntimeApplicationScope, type RuntimeCheckIntent, type RuntimeEvent, type RuntimeEvidencePage, type RuntimeFilters, type RuntimeSource } from './ai-security-runtime'
import { useScenarioContext } from './scenario-context'
import { canManageChecks, checkStatusLabels, type Check, type CheckPage } from './workflow'
import './ai-security.css'
import './workbench-heading.css'

const props=defineProps<{workspace:Workspace;initialTab?:string;initialSection?:string;runtimeScope?:string;businessScope?:boolean}>()
const emit=defineEmits<{sessionExpired:[]}>()
const base=workspacePath(props.workspace.slug)+'/ai-security'
const home='#/'+encodeURIComponent(props.workspace.slug)
const { context, href } = useScenarioContext(props.workspace.slug)
const controller=new AbortController()
const bundle=ref<AISecurityBundle|null>(null)
const draftRevision=ref(0)
const configuration=ref<AIRecord>({})
const savedConfiguration=ref('')
const loading=ref(true),busy=ref(''),error=ref(''),feedback=ref('')
const tabSubtitles: Record<string, string> = {
  configuration: '维护可信资产与授权，验证知识访问、模型外发和 Agent 工具动作。',
  evaluate: '运行目录基线验证，生成客户侧请求模板或发起工具审批。',
  approvals: '对高影响 Agent / MCP 工具动作执行独立复核，批准严格绑定原请求与参数。',
  evaluations: '对比测试包、配置与引擎回归影响，完成独立复核后发布新修订。',
  evidence: '核查控制台决策证据与客户侧独立来源上报的真实运行回执链。',
  deploy: '下载已发布运行配置模板，管理独立来源凭证并核对客户侧执行边界。',
}
const requestedTab=props.initialTab || 'configuration'
const scopedRuntime = requestedTab === 'evidence' && Boolean(props.runtimeScope || props.businessScope)
let evidenceScope: RuntimeApplicationScope | null = null
let evidenceScopeError = ''
if (scopedRuntime && !props.runtimeScope) {
  evidenceScopeError = '请先在 AI 工作流或处理活动核对应用关联，再打开运行回执。'
} else if (scopedRuntime && props.runtimeScope) {
  try { evidenceScope = runtimeApplicationScope(props.runtimeScope) }
  catch (cause) { evidenceScopeError = cause instanceof Error ? cause.message : '应用回执范围不可用。' }
}
const investigationContext = computed(() => {
  const { activityId, assetId } = context.value
  if (!scopedRuntime || !evidenceScope?.catalogDigest || !canManageChecks(props.workspace.role) || !activityId || !assetId) return null
  return { ...evidenceScope, activityId: Number(activityId), assetId: Number(assetId) }
})
const verifiedInvestigation = ref<typeof investigationContext.value>(null)
const investigationScopeError = ref('')
const investigation = ref<RuntimeCheckIntent>()
const investigationHeading = ref<HTMLHeadingElement>()
const investigationChecks = ref<Check[]>([])
const investigationCursor = ref<number | null>(null)
const investigationLoading = ref(false)
const investigationError = ref('')
let bindingRead: AbortController | undefined
let investigationRead: AbortController | undefined
let investigationTrigger: HTMLElement | undefined

async function verifyInvestigationScope(scope: NonNullable<typeof investigationContext.value>, signal: AbortSignal) {
  const binding = currentRuntimeBinding(await request<RuntimeActivityBinding>(
    workspacePath(props.workspace.slug) + '/activities/' + scope.activityId + '/ai-application', { signal },
  ), scope.activityId, scope.assetId)
  if (binding.applicationId !== scope.applicationId || binding.catalogDigest !== scope.catalogDigest) {
    throw new RuntimeEvidenceScopeError('回执采用的应用或发布目录与当前活动关联不一致。')
  }
}

async function readInvestigationScope() {
  bindingRead?.abort()
  const scope = investigationContext.value
  verifiedInvestigation.value = null
  investigationScopeError.value = ''
  if (!scope) return
  const operation = new AbortController()
  bindingRead = operation
  try {
    await verifyInvestigationScope(scope, operation.signal)
    if (operation.signal.aborted || scope !== investigationContext.value) return
    verifiedInvestigation.value = scope
  } catch (cause) {
    if (operation.signal.aborted || scope !== investigationContext.value) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    else investigationScopeError.value = cause instanceof RuntimeEvidenceScopeError ? cause.message : describeError(cause)
  }
}

function canInvestigate(event: RuntimeEvent) {
  const scope = verifiedInvestigation.value
  return scope && !runtimeLoading.value && !runtimeError.value && isRuntimeDenialReceipt(event, scope)
}

async function loadInvestigationChecks(append = false) {
  const intent = investigation.value
  const scope = verifiedInvestigation.value
  if (!intent || !scope || investigationLoading.value) return
  const operation = new AbortController()
  investigationRead = operation
  investigationLoading.value = true
  investigationError.value = ''
  if (!append) investigationChecks.value = []
  try {
    await verifyInvestigationScope(scope, operation.signal)
    if (operation.signal.aborted) return
    const query = new URLSearchParams({ activityId: String(intent.activityId), assetId: String(intent.assetId) })
    if (append && investigationCursor.value !== null) query.set('before', String(investigationCursor.value))
    const page = await request<CheckPage>(workspacePath(props.workspace.slug) + '/checks?' + query, { signal: operation.signal })
    if (operation.signal.aborted) return
    if (!Array.isArray(page?.items) || page.items.some(check => check.assetId !== intent.assetId || check.activity?.id !== intent.activityId || check.activity.kind !== 'ai')) {
      throw new RuntimeEvidenceScopeError('返回的检查与所选活动或资产不一致。')
    }
    const eligible = page.items.filter(check => check.requirement.code === 'X01' && (check.status === 'draft' || check.status === 'needs_work'))
    investigationChecks.value = append ? [...investigationChecks.value, ...eligible] : eligible
    investigationCursor.value = page.nextCursor ?? null
  } catch (cause) {
    if (operation.signal.aborted) return
    if (cause instanceof ApiError && cause.status === 401) emit('sessionExpired')
    else investigationError.value = cause instanceof RuntimeEvidenceScopeError ? cause.message : describeError(cause)
  } finally {
    if (!operation.signal.aborted) investigationLoading.value = false
  }
}

function closeInvestigation() {
  investigationRead?.abort()
  investigationTrigger = undefined
  investigation.value = undefined
  investigationChecks.value = []
  investigationCursor.value = null
  investigationLoading.value = false
  investigationError.value = ''
}

function cancelInvestigation() {
  const trigger = investigationTrigger
  closeInvestigation()
  trigger?.focus()
}

async function startInvestigation(event: RuntimeEvent, trigger?: Event) {
  const scope = verifiedInvestigation.value
  if (!scope || !canInvestigate(event)) return
  closeInvestigation()
  closeRequestChain()
  investigationTrigger = trigger?.currentTarget instanceof HTMLElement ? trigger.currentTarget : undefined
  investigation.value = { ...scope, receiptId: event.id }
  void loadInvestigationChecks()
  await nextTick()
  investigationHeading.value?.focus()
}

function investigationHref(path: string) {
  return investigation.value ? href(path + '?' + runtimeCheckIntentQuery(investigation.value)) : ''
}
function requestKind(page?: string): AIRequestDraft['kind'] {
  return page === 'runtime' ? 'model' : page === 'agent' ? 'tool' : 'rag'
}
const evaluationTabs = {model:'runtime',tool:'agent',rag:'rag'} as const
function currentView(page?: string) {
  if (page && ['rag','runtime','agent'].includes(page)) return 'evaluate'
  return page && Object.hasOwn(tabSubtitles,page) ? page : 'configuration'
}
const requestedSection = () => aiSections.find(item=>item.key===props.initialSection)?.key || 'applications'
const tab = ref(currentView(requestedTab)), section = ref(requestedSection())
const editorValid=ref(true),advanced=ref(''),advancedOpen=ref(false)
const editorVersion=ref(0)
const result=ref<AIRecord|null>(null),selectedEvidence=ref<AIRecord|null>(null)
const templateKind=ref(requestKind(requestedTab))
const templateVersion=ref(0)
const restoreRecord=ref<AIRecord>()
const baselineCases=computed(()=>aiRecords(result.value || {}, 'cases'))
const reviewIntent=ref<AIApprovalReviewIntent|null>(null)
const reviewTrigger=ref<HTMLElement>()
const canWrite=computed(()=>['owner','operator'].includes(props.workspace.role))
const canReview=computed(()=>['owner','reviewer'].includes(props.workspace.role))
const canManageSources=computed(()=>props.workspace.role==='owner')
const currentSection=computed(()=>aiSections.find(item=>item.key===section.value) || aiSections[0]!)
const dirty=computed(()=>JSON.stringify(configuration.value)!==savedConfiguration.value)
const configurationOutdated=computed(()=>bundle.value!==null && draftRevision.value!==bundle.value.revision)
const currentRecords=computed(()=>aiRecords(configuration.value,section.value))
const referenceRecords=computed(()=>Object.fromEntries(aiSections.map(item=>[item.key,aiRecords(configuration.value,item.key)])))
const kindLabels:Record<string,string>={rag:'知识检索授权',model:'模型输入、外发与输出',tool:'Agent 工具动作'}
const requestConfiguration=computed(()=>bundle.value?.configuration || {})
const applications=computed(()=>aiRecords(requestConfiguration.value,'applications'))
const models=computed(()=>aiRecords(requestConfiguration.value,'models'))
const approvalHistory=ref<{refresh:()=>Promise<unknown>}|null>(null)
const runtimeEvidence=ref<RuntimeEvidencePage|null>(null)
const requestChainAnchor=ref<RuntimeEvent>()
let requestChainTrigger:HTMLElement|undefined
function openRequestChain(id:number,trigger:MouseEvent) {
  const anchor=runtimeEvidence.value?.events.find(event=>event.id===id)
  if(!anchor?.record?.requestId || runtimeLoading.value)return
  closeInvestigation()
  requestChainTrigger=trigger.currentTarget instanceof HTMLElement ? trigger.currentTarget : undefined
  requestChainAnchor.value=anchor
}
function closeRequestChain(restoreFocus=false) {
  requestChainAnchor.value=undefined
  if(restoreFocus)requestChainTrigger?.focus()
  requestChainTrigger=undefined
}
watch([()=>context.value.assetId,()=>context.value.activityId],()=>closeRequestChain())
const runtimeReadAt=ref('')
const runtimeLoading=ref(false),runtimeError=ref(''),runtimeBefore=ref(''),runtimeHistory=ref<string[]>([])
const runtimeStages = [
  { id: 'decision', label: '策略决策', icon: 'shield' },
  { id: 'prepared', label: '执行前准备', icon: 'history' },
  { id: 'completed', label: '执行后回执', icon: 'checks' },
] as const
const runtimeStageCounts = computed(() => runtimeStages.map(stage => ({
  ...stage, count: runtimeEvidence.value?.events.filter(event => event.stage === stage.id).length ?? 0,
})))
const runtimeFilters=reactive<RuntimeFilters>({sourceId:'',kind:'',outcome:''})
const appliedRuntimeFilters=ref<RuntimeFilters>({...runtimeFilters})
let runtimeGeneration=0
const sourceDraft=reactive({name:'',applicationId:''})
const issuedToken=ref(''),issuedSource=ref<number|null>(null),showToken=ref(false)
let tokenTimer:ReturnType<typeof setTimeout>|undefined
const sourceRecovery=ref<{applicationId:string;name:string;read:boolean}>(),pendingSources=ref(new Set<number>()),readSources=ref(new Map<number,RuntimeSource>())
const approvalRecoveryItems=ref<AIRecord[]>([])
const approvalRequestRecovery=ref<{requestId:string;read:boolean}>(),sourceHeading=ref<HTMLElement>(),evidenceHeading=ref<HTMLElement>(),configNeedsReadback=ref(false)
const runtimeFilterDraft=computed(()=>runtimeEvidenceQuery(runtimeFilters)!==runtimeEvidenceQuery(appliedRuntimeFilters.value))
const approvalClock=ref(Date.now())
let approvalTimer:ReturnType<typeof setInterval>|undefined
let tokenGeneration=0

function clearToken() {
  issuedToken.value='';issuedSource.value=null;showToken.value=false
  if(tokenTimer) clearTimeout(tokenTimer)
  tokenTimer=undefined
}
// The configuration draft belongs to the workspace, not to a single tab.
watch([() => props.initialTab, () => props.initialSection], ([page]) => {
  if (scopedRuntime) return
  tab.value = currentView(page)
  if (tab.value === 'configuration') section.value = requestedSection()
  if (tab.value === 'evaluate' && templateKind.value !== requestKind(page)) {
    restoreRecord.value = undefined
    templateKind.value = requestKind(page)
    templateVersion.value++
  }
})
watch([tab, section, templateKind], () => {
  if (scopedRuntime) return
  const view = currentView(props.initialTab)
  if (view === tab.value && (view !== 'configuration' || requestedSection() === section.value) &&
      (view !== 'evaluate' || requestKind(props.initialTab) === templateKind.value)) return
  const params = new URLSearchParams()
  if (tab.value === 'configuration') params.set('section',section.value)
  else params.set('tab', tab.value === 'evaluate' ? evaluationTabs[templateKind.value] : tab.value)
  if (tab.value === 'evidence' && (context.value.assetId || context.value.activityId)) params.set('evidenceScope','workspace')
  window.location.hash = href('ai-security?' + params)
})
watch(tab,()=>{tokenGeneration++;clearToken();closeRequestChain();if(tab.value!=='evaluate')restoreRecord.value=undefined})
async function loadRuntimeEvidence(before='',remember=false,filters:RuntimeFilters=appliedRuntimeFilters.value) {
  if (evidenceScopeError) { runtimeError.value = evidenceScopeError; return }
  closeInvestigation()
  closeRequestChain()
  const generation=++runtimeGeneration,pendingAtRead=new Set(pendingSources.value)
    for(const id of pendingAtRead)readSources.value.delete(id)
  runtimeLoading.value=true;runtimeError.value=''
  try {
    const query=runtimeEvidenceQuery(filters,before,evidenceScope)
    const next=await request<RuntimeEvidencePage>(base+'/runtime-evidence?'+query,{signal:controller.signal})
    if(controller.signal.aborted || generation!==runtimeGeneration)return
    if(!next || !Array.isArray(next.sources) || !Array.isArray(next.events))throw new Error('回执响应缺少来源或事件数组，原范围和未核实门禁保持不变。')
    if(evidenceScope && !matchesRuntimeApplicationScope(evidenceScope,next)) {
      runtimeError.value = '响应包含其他应用或目录的回执，请重新核对所选范围。'
      return
    }
    if(remember)runtimeHistory.value.push(runtimeBefore.value)
    else if(!before)runtimeHistory.value=[]
    runtimeEvidence.value=next;runtimeBefore.value=before;appliedRuntimeFilters.value={...filters};runtimeReadAt.value=new Date().toISOString();for(const source of next.sources)if(pendingAtRead.has(source.id) && pendingSources.value.has(source.id))readSources.value.set(source.id,source)
    return true
  } catch(cause) {
    if(controller.signal.aborted || generation!==runtimeGeneration)return
    if(cause instanceof ApiError && cause.status===401)emit('sessionExpired')
    runtimeError.value=describeError(cause)
  } finally { if(generation===runtimeGeneration)runtimeLoading.value=false }
}
async function applyRuntimeFilters() { await loadRuntimeEvidence('',false,{...runtimeFilters}) }
async function resetRuntimeFilters() { Object.assign(runtimeFilters,{sourceId:'',kind:'',outcome:''});await applyRuntimeFilters() }
async function previousRuntimePage() {
  const before=runtimeHistory.value.at(-1)
  if(before!==undefined && await loadRuntimeEvidence(before))runtimeHistory.value.pop()
}
async function reload() { await Promise.all([load(),loadRuntimeEvidence()]) }
async function readSourceRecovery(){if(busy.value)return;if(sourceRecovery.value)sourceRecovery.value.read=false;if(await loadRuntimeEvidence()){if(sourceRecovery.value)sourceRecovery.value.read=true}}
function acknowledgeSource(id:number){if(!readSources.value.has(id) || !pendingSources.value.has(id))return;pendingSources.value.delete(id);readSources.value.delete(id)}
async function restoreSourceFocus(){await nextTick();const active=document.activeElement;if(tab.value==='deploy' && (active===document.body || !(active instanceof HTMLElement) || !active.isConnected || active.matches(':disabled')))sourceHeading.value?.focus({preventScroll:true})}
async function openDecision(item:AIRecord){if(busy.value)return;busy.value='evidence';error.value='';try{const id=aiHistoryRecordId(String(item.id));const out=await request<AIRecord>(base+'/decisions/'+id,{signal:controller.signal});if(controller.signal.aborted)return;if(aiString(out,'id')!==id)throw new Error('返回决策与所选编号不一致，未替换原证据。');selectedEvidence.value=out;await nextTick();evidenceHeading.value?.focus({preventScroll:true})}catch(cause){handleError(cause)}finally{busy.value=''}}
async function readApprovalRecovery(){if(!approvalRequestRecovery.value || busy.value)return;busy.value='approval-readback';error.value='';const original=approvalRequestRecovery.value;original.read=false;approvalRecoveryItems.value=[];try{const page=await request<AIHistoryPage>(base+'/approvals?limit=100',{signal:controller.signal});if(!page || !Array.isArray(page.items))throw new Error('申请列表缺少记录数组，原请求继续保持锁定。');approvalRecoveryItems.value=page.items.filter(item=>aiString(item,'requestId')===original.requestId);if(!controller.signal.aborted && approvalRequestRecovery.value===original){original.read=true;tab.value='approvals';await approvalHistory.value?.refresh()}}catch(cause){handleError(cause)}finally{busy.value=''}}
async function createRuntimeSource() {
  if(!canManageSources.value || busy.value || issuedToken.value || !bundle.value?.publishedDigest || sourceRecovery.value) return
  busy.value='source';error.value='';feedback.value=''
  const generation=tokenGeneration,original={applicationId:sourceDraft.applicationId,name:sourceDraft.name}
  try{
    const issued=await request<{source:RuntimeSource;token:string}>(base+'/runtime-sources',{method:'POST',body:JSON.stringify({...sourceDraft,catalogDigest:bundle.value.publishedDigest}),signal:controller.signal})
    if(controller.signal.aborted) return
    if(generation!==tokenGeneration) {
      issued.token='';sourceRecovery.value={...original,read:false}
      feedback.value='来源已创建，但已离开凭证显示页，令牌未保留；请根据部署需要撤销该来源并重新创建。'
      await loadRuntimeEvidence()
      return
    }
    clearToken();issuedToken.value=issued.token;issuedSource.value=issued.source.id
    tokenTimer=setTimeout(clearToken,60_000)
    sourceDraft.name='';feedback.value='独立运行来源已创建。请在本页清除前将令牌配置到授权客户侧执行服务。'
    await loadRuntimeEvidence();await restoreSourceFocus()
  }catch(cause){if(mutationNeedsReadback(cause))sourceRecovery.value={...original,read:false};handleError(cause)}finally{busy.value=''}
}
async function revokeRuntimeSource(source:RuntimeSource) {
  if(!canManageSources.value || busy.value || pendingSources.value.has(source.id)) return
  readSources.value.delete(source.id)
  busy.value='revoke-source';error.value='';feedback.value=''
  try{
    await request(base+'/runtime-sources/'+source.id+'/revoke',{method:'POST',body:'{}',signal:controller.signal})
    if(issuedSource.value===source.id)clearToken()
    feedback.value='来源已撤销，历史回执保留；后续报告将按撤销状态校验。';await loadRuntimeEvidence();await restoreSourceFocus()
  }catch(cause){if(mutationNeedsReadback(cause,true))pendingSources.value.add(source.id);handleError(cause)}finally{busy.value=''}
}
async function rotateRuntimeSource(source:RuntimeSource) {
  if(!canManageSources.value || busy.value || issuedToken.value || source.revokedAt || pendingSources.value.has(source.id))return
  readSources.value.delete(source.id)
  busy.value='rotate-source-'+source.id;error.value='';feedback.value=''
  const generation=tokenGeneration
  try {
    const issued=await request<{source:RuntimeSource;token:string}>(base+'/runtime-sources/'+source.id+'/rotate-token',{method:'POST',body:JSON.stringify({expectedTokenVersion:source.tokenVersion || 1}),signal:controller.signal})
    if(controller.signal.aborted)return
    if(generation!==tokenGeneration) {
      issued.token='';feedback.value='令牌已轮换，旧令牌已失效；已离开显示页，新令牌未保留。请返回部署页再次轮换并更新执行服务。'
    } else {
      clearToken();issuedToken.value=issued.token;issuedSource.value=issued.source.id
      tokenTimer=setTimeout(clearToken,60_000)
      feedback.value='来源 #'+source.id+' 的令牌已轮换，旧令牌立即失效。请更新客户侧上报凭证，再用真实回执验证接入。'
    }
    await loadRuntimeEvidence()
  } catch(cause) { if(mutationNeedsReadback(cause,true))pendingSources.value.add(source.id);handleError(cause) } finally { busy.value='' }
}
async function copyToken() {
  if(!issuedToken.value) return
  try{await navigator.clipboard.writeText(issuedToken.value);feedback.value='令牌已复制，请存放到客户侧受限凭证配置。'}
  catch{error.value='未能访问剪贴板，请临时显示后手动复制，并及时清除此页令牌。'}
}
function runtimeReason(record?: AIRecord) {
  if (!record) return ''
  const code = aiString(aiDecision(record), 'code')
  return ({
    document_acl_denied: '资料 ACL 拒绝',
    document_source_access_denied: '资料源拒绝授权',
    catalog_changed_output_suppressed: '授权或目录变化，答复已拦截',
  } as Record<string, string>)[code] || code
}
function executionLabel(value:string) {
  return ({not_attempted:'未发起上游动作',blocked_output:'上游已返回，输出被阻止',not_executed:'未执行上游动作',blocked:'已拒绝执行',succeeded:'来源报告执行成功',upstream_succeeded:'来源报告上游成功',failed:'来源报告执行失败',upstream_failed:'来源报告上游失败',unknown:'执行状态未知'} as Record<string,string>)[value] || value
}

function handleError(cause:unknown) {
  if(controller.signal.aborted) return
  if(cause instanceof ApiError && cause.status===401) emit('sessionExpired')
  error.value=cause instanceof ApiError && cause.status===409 ? (cause.message || '配置或批准状态已发生变化。')+' 请核对服务端提示及采用范围；当前草稿已保留。' : describeError(cause)
}
async function load(replaceDraft=true) {
  loading.value=true;error.value=''
  try {
    const next=await request<AISecurityBundle>(base,{signal:controller.signal})
    if(!next || !Number.isSafeInteger(next.revision) || !next.configuration || typeof next.configuration!=='object')throw new Error('配置响应未提供有效修订与目录，未解锁原草稿。')
    bundle.value=next
    if(replaceDraft) {
      configNeedsReadback.value=false
      configuration.value=JSON.parse(JSON.stringify(next.configuration)) as AIRecord
      savedConfiguration.value=JSON.stringify(configuration.value)
      draftRevision.value=next.revision
      advanced.value=JSON.stringify(configuration.value,null,2)
      editorValid.value=true
      editorVersion.value++
      restoreRecord.value=undefined
      result.value=null
    }
  }catch(cause){handleError(cause)}finally{loading.value=false}
}
function updateRecords(records:AIRecord[]) { configuration.value={...configuration.value,[section.value]:section.value==='policy' ? records[0] || {} : records} }
async function stageBedrockModel(model: BedrockCatalogModel) {
  if (!canWrite.value || busy.value || !editorValid.value || configNeedsReadback.value || configurationOutdated.value || section.value !== 'models') return
  if (!crypto.subtle) {
    error.value='请通过 HTTPS 或本机地址打开控制台以生成模型记录。'
    return
  }
  const bytes = new Uint8Array(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(model.arn)))
  if (!canWrite.value || busy.value || !editorValid.value || configNeedsReadback.value || configurationOutdated.value || section.value !== 'models') return
  const records = aiRecords(configuration.value, 'models')
  const id = 'bedrock-' + model.region + '-' + [...bytes.slice(0, 12)].map(value => value.toString(16).padStart(2, '0')).join('')
  if (records.some(item => item.id === id || item.sourceRef === model.arn)) return
  updateRecords([...records, {id,name:model.name,provider:'aws-bedrock',upstreamModel:model.id,region:model.region,
    endpointRef:'bedrock-'+model.region,sourceRef:model.arn,responseFormat:'openai_chat',enabled:false,allowedApplicationIds:[],
    allowedInputCategories:[],allowedOutputCategories:[]}])
  editorVersion.value++
  feedback.value='已加入停用草稿，请核对目录和授权后保存。'
}
function applyAdvanced() {
  try {
    const value:unknown=parseResultJSON(advanced.value)
    if(!value || typeof value!=='object' || Array.isArray(value)) throw new Error('配置应是 JSON 对象。')
    configuration.value=value as AIRecord;editorValid.value=true;editorVersion.value++;feedback.value='配置已载入待保存草稿，请核对后保存。';error.value=''
  }catch(cause){error.value=cause instanceof Error ? cause.message : '配置 JSON 格式无效。'}
}
async function save() {
  if(!canWrite.value || !bundle.value || busy.value || !editorValid.value || configNeedsReadback.value) return
  if(Array.isArray(configuration.value.approvals) && configuration.value.approvals.length) { error.value='动作批准由独立审批生成，不能通过配置导入或编辑写入。请移除该字段中的批准记录。';return }
  const duplicate=aiConfigHasDuplicateIds(configuration.value,aiSections)
  if(duplicate.length){error.value=duplicate.join('；');return}
  try { validateAIConfigurationExtensions(configuration.value) }
  catch(cause) { error.value=cause instanceof Error?cause.message:'请核对工具协议配置。';return }
  busy.value='save';error.value='';feedback.value=''
  try {
    await request(base+'/configuration',{method:'PUT',body:JSON.stringify({expectedRevision:draftRevision.value,configuration:configuration.value}),signal:controller.signal})
    feedback.value='配置版本已保存。客户侧执行服务需要采用该版本后，才能按该配置执行。'
    await load()
  }catch(cause){if(mutationNeedsReadback(cause,true))configNeedsReadback.value=true;handleError(cause)}finally{busy.value=''}
}
async function evaluate() {
  if(!canWrite.value || busy.value || !bundle.value?.revision) return
  busy.value='evaluate';error.value='';feedback.value='';result.value=null
  try {
    result.value=await request<AIRecord>(base+'/evaluate',{
      method:'POST', body:JSON.stringify({fixtureId:'catalog-baseline'}), signal:controller.signal,
    })
    await load(false)
  } catch(cause) { handleError(cause) } finally { busy.value='' }
}
async function requestApproval(payload: AIRecord) {
  if(!canWrite.value || busy.value || !bundle.value?.revision || approvalRequestRecovery.value) return
  busy.value='approval';error.value='';feedback.value=''
  try {
    await request(base+'/approvals',{method:'POST',body:JSON.stringify({request:payload,expectedRevision:bundle.value?.revision}),signal:controller.signal})
    feedback.value='限定工具请求已提交，等待独立批准。参数、请求引用或配置变化后需重新申请。';await load(false);tab.value='approvals'
  }catch(cause){if(mutationNeedsReadback(cause,true))approvalRequestRecovery.value={requestId:aiString(payload,'requestId'),read:false};handleError(cause)}finally{busy.value=''}
}
function review(item:AIRecord,decision:AIApprovalDecision) {
  if(!canReview.value || busy.value) return
  try {
    if (!bundle.value || !approvalSelection(item, bundle.value)) throw new Error('申请未绑定当前目录，无法复核。')
    const id=aiApprovalId(item.id),note=decision==='approved'?'批准当前目录中的限定动作':'拒绝本次申请'
    reviewTrigger.value=document.activeElement instanceof HTMLElement?document.activeElement:undefined
    reviewIntent.value={id,decision,note,selection:{...item,...approvalSelection(item,bundle.value)}};busy.value='review-dialog';error.value='';feedback.value=''
  }catch(cause){error.value=describeError(cause)}
}
async function closeReview() {
  reviewIntent.value=null
  if(busy.value==='review-dialog')busy.value=''
  await nextTick();await approvalHistory.value?.refresh()
  if(document.activeElement===document.body || document.activeElement?.closest('dialog:not([open])'))document.getElementById('ai-approvals-title')?.focus({preventScroll:true})
}
async function reviewed(item:AIRecord) {
  feedback.value='批准 #'+aiString(item,'id')+' 的独立复核结果已记录：'+aiDecisionLabel(item)+'。实际执行仍按原绑定范围核对。'
  reviewIntent.value=null;busy.value=''
  await load(false);await nextTick();await approvalHistory.value?.refresh()
  if(document.activeElement===document.body || document.activeElement?.closest('dialog:not([open])'))document.getElementById('ai-approvals-title')?.focus({preventScroll:true})
}
function approvalExpired(item:AIRecord) {
  return ['proposed','approved'].includes(aiString(item,'status')) && Date.parse(aiString(item,'expiresAt'))<=approvalClock.value
}
function restoreApprovalRequest(item: AIRecord) {
  if (!bundle.value || !approvalSelection(item, bundle.value)) {
    error.value='申请与当前目录已不匹配，请重新发起请求。'
    return
  }
  restoreRecord.value=item
  templateKind.value='tool'
  tab.value='evaluate'
  error.value=''
  feedback.value='已载入绑定的工具请求。生成模板不会执行工具。'
}
function openCatalog(key: string) {
  section.value=key
  tab.value='configuration'
}
async function download(kind:'export'|'runtime-config') {
  if(busy.value) return
  busy.value='download';error.value=''
  try{await downloadFile(base+'/'+kind,kind==='export'?'scarlet-ai-security-evidence.json':'scarlet-ai-runtime-config.json',controller.signal)}catch(cause){handleError(cause)}finally{busy.value=''}
}
function openAdvanced() { advancedOpen.value=!advancedOpen.value;if(advancedOpen.value)advanced.value=JSON.stringify(configuration.value,null,2) }
function timestamp(item:AIRecord) { const value=aiString(item,'createdAt','evaluatedAt','observedAt');return value?formatDate(value):'未提供时点' }
watch(investigationContext, () => {
  closeInvestigation()
  void readInvestigationScope()
}, { immediate: true })
onMounted(()=>{
  if (scopedRuntime) { loading.value = false; void loadRuntimeEvidence(); return }
  approvalTimer=setInterval(()=>approvalClock.value=Date.now(),1000)
  void reload()
})
onUnmounted(()=>{clearInterval(approvalTimer);clearToken();controller.abort();bindingRead?.abort();investigationRead?.abort()})
</script>

<template>
  <section class="ai-security-workspace ai-evidence-workspace" :aria-busy="loading || !!busy">
    <template v-if="!scopedRuntime">
    <header class="workbench-masthead">
      <div>
        <h1>AI 运行时安全</h1>
        <p>{{ tabSubtitles[tab] || tabSubtitles.configuration }}</p>
      </div>
      <div class="page-actions">
        <a class="button button-secondary" :href="home+'/security-platform'">数据风险与证据</a>
        <button class="button button-secondary" :disabled="loading || !!busy" @click="reload">{{ dirty?'重新载入并丢弃配置草稿':'刷新配置与证据' }}</button>
      </div>
    </header>
    <p v-if="configNeedsReadback" class="message message-warning" role="status">上次配置保存需要重新核对服务端修订；草稿保持原值，请明确重载配置后再提交。</p><div v-if="approvalRequestRecovery" class="message message-warning" role="status"><p>请求 {{approvalRequestRecovery.requestId}} 的提交结果尚未确认。请先核对记录，避免重复申请。</p><button class="button button-secondary" :disabled="!!busy" @click="readApprovalRecovery">读取最新批准申请并核对原请求</button><button v-if="approvalRequestRecovery.read" class="button button-secondary" :disabled="!!busy" @click="approvalRequestRecovery=undefined;restoreRecord=undefined;templateVersion++">已核对记录，准备新的请求申请</button><p v-if="approvalRequestRecovery.read">已读取最近一页记录。如果没有找到原请求，请在审批列表中继续核对。</p><ul v-if="approvalRequestRecovery.read && approvalRecoveryItems.length"><li v-for="item in approvalRecoveryItems" :key="aiString(item,'id')">原请求关联申请 #{{aiString(item,'id')}} · {{aiDecisionLabel(item)}}</li></ul></div><p v-if="error" class="message message-error" role="alert">{{ error }}</p><p v-if="feedback" class="message message-success" role="status">{{ feedback }}</p>
    <p v-if="loading && !bundle" class="message" role="status">正在载入 AI 配置与证据…</p><section v-if="!bundle && !loading" class="panel ai-security-empty"><h2>尚未取得 AI 安全配置</h2><p>当前无法确认已保存策略、运行来源或发布版本。可重新读取，或联系工作区负责人核对服务状态。</p><button class="button button-secondary" @click="reload">重新读取配置与证据</button></section>
    <template v-if="bundle">
      <nav class="workspace-tabs ai-security-tabs" aria-label="AI 运行时安全"><button :aria-pressed="tab==='configuration'" @click="tab='configuration'">资产与授权配置</button><button :aria-pressed="tab==='evaluate'" @click="tab='evaluate'">策略验证与模板</button><button :aria-pressed="tab==='approvals'" @click="tab='approvals'">工具动作批准</button><button :aria-pressed="tab==='evaluations'" @click="tab='evaluations'">策略回归</button><button :aria-pressed="tab==='evidence'" @click="tab='evidence'">决策证据</button><button :aria-pressed="tab==='deploy'" @click="tab='deploy'">部署与覆盖</button></nav>
      <dl v-if="tab === 'configuration'" class="panel ai-operation-context">
        <div><dt>服务端配置修订</dt><dd>{{ bundle.revision }}</dd></div>
        <div><dt>已发布修订</dt><dd>{{ bundle.publishedRevision || '尚未发布' }}</dd></div>
        <div><dt>草稿基于修订 {{ draftRevision }}</dt><dd>{{ dirty?'有尚未保存的草稿':configurationOutdated?'当前草稿需要重新载入':'当前草稿与已保存版本一致' }}</dd></div>
        <div><dt>保存时间</dt><dd>{{ bundle.revision>0 && bundle.updatedAt && !bundle.updatedAt.startsWith('0001-')?formatDate(bundle.updatedAt):'尚未保存配置' }}</dd></div>
      </dl>
      <p v-if="configurationOutdated" class="message message-warning">其他成员已更新配置。当前草稿仍保留旧版本，提交时将检查原修订；请重新载入并核对后再修改。</p>
      <p v-else-if="dirty && tab !== 'configuration' && tab !== 'evaluate'" class="message message-warning">有未保存的配置草稿。请在资产与授权配置中查看。</p>
      <template v-if="tab==='configuration'">
        <AIBedrockInventory v-if="section==='models'" :can-stage="canWrite && !busy && editorValid && !configurationOutdated && !configNeedsReadback"
          :known="aiRecords(configuration,'models').map(item=>aiString(item,'sourceRef'))" @stage="stageBedrockModel" />
        <form class="panel" @submit.prevent="save"><div class="ai-security-heading"><div><h2>可信资产与授权配置</h2><p>主体、资料权限和固定执行目标由配置提供；请求自报的权限和类别不会自动成为可信授权。</p></div><button v-if="canWrite" class="button button-primary" :disabled="!!busy || !dirty || !editorValid || configNeedsReadback">{{ busy==='save'?'正在保存…':'保存配置版本' }}</button></div><div class="ai-security-split"><nav class="ai-security-list" aria-label="AI 配置对象"><button v-for="item in aiSections" :key="item.key" type="button" :aria-pressed="section===item.key" @click="section=item.key"><span>{{ item.label }}</span><span>{{ aiRecords(configuration,item.key).length }}</span></button></nav><AISecurityEntityEditor :key="`${editorVersion}/${section}`" :section="currentSection" :records="currentRecords" :references="referenceRecords" :singleton="section==='policy'" :disabled="!canWrite || !!busy" @update="updateRecords" @validation="editorValid=$event"/></div><div v-if="canWrite" class="ai-security-actions ai-security-form-footer"><button class="button button-primary" :disabled="!!busy || !dirty || !editorValid || configNeedsReadback">{{ busy==='save'?'正在保存…':'保存配置版本' }}</button><span class="table-secondary">{{ dirty?'有未保存的配置更改，提交后生成新修订。':'当前配置草稿已与服务端修订同步。' }}</span></div></form>
        <section class="panel"><div class="ai-security-heading"><div><h2>完整配置导入与核对</h2><p>用于保留当前引擎支持的完整策略字段；导入只修改待保存草稿，服务端仍会校验版本、引用与授权。</p></div><button class="button button-secondary" type="button" :aria-expanded="advancedOpen" @click="openAdvanced">{{ advancedOpen?'收起完整配置':'查看完整配置' }}</button></div><div v-if="advancedOpen" class="ai-security-body"><label class="field">配置 JSON<textarea v-model="advanced" class="mono" rows="16" spellcheck="false" :readonly="!canWrite"></textarea></label><div v-if="canWrite" class="ai-security-actions"><button class="button button-secondary" type="button" :disabled="!!busy" @click="applyAdvanced">载入待保存草稿</button></div></div></section>
      </template>
      <template v-else-if="tab==='evaluate'">
        <p v-if="dirty" class="message message-warning">存在未保存的配置。验证和模板都使用已保存的目录。</p>
        <section class="panel">
          <div class="ai-security-heading">
            <div>
              <h2>目录基线验证</h2>
              <p v-if="bundle.revision">在已保存的目录上运行内置用例，验证检索授权、模型外发与工具策略。结果将记入策略回归。</p>
              <p v-else>请先保存应用和访问策略。</p>
            </div>
            <div class="page-actions">
              <button type="button" class="button button-secondary" @click="tab='evaluations'">查看策略回归</button>
              <button v-if="canWrite" type="button" class="button button-primary" :disabled="!!busy || !bundle.revision || loading" @click="evaluate">{{ busy==='evaluate'?'正在验证…':'运行基线验证' }}</button>
            </div>
          </div>
          <div v-if="result" class="ai-security-body" role="status">
            <span class="badge" :class="result.status==='passed'?'status-verified':'status-needs_work'">{{ result.status==='passed'?'基线通过':'需要复核' }}</span>
            第 {{ result.configurationRevision }} 版 · 通过 {{ baselineCases.filter(item=>item.passed).length }} / {{ baselineCases.length }} 项
            <p v-if="result.configurationRevision !== bundle.revision" class="message message-warning">目录已更新。该结果只适用于运行时的版本。</p>
            <details v-if="baselineCases.length" class="ai-security-evidence-json">
              <summary>查看用例明细</summary>
              <div class="table-scroll" tabindex="0" role="region" aria-label="基线验证明细">
                <table class="data-table">
                  <thead><tr><th scope="col">验证用例</th><th scope="col">预期</th><th scope="col">实际</th><th scope="col">结果</th></tr></thead>
                  <tbody><tr v-for="(item, index) in baselineCases" :key="index">
                    <th scope="row">{{ aiString(item,'name','id') || '用例 ' + (index + 1) }}</th>
                    <td>{{ aiDecisionLabel({outcome: item.expected}) }}</td>
                    <td>{{ aiDecisionLabel({outcome: item.actual}) }}</td>
                    <td><span class="badge" :class="item.passed?'status-verified':'status-needs_work'">{{ item.passed ? '通过' : '不符合预期' }}</span></td>
                  </tr></tbody>
                </table>
              </div>
            </details>
          </div>
        </section>
        <div v-if="bundle.revision" class="ai-security-review">
          <CatalogRequest :key="bundle.revision+'-'+templateVersion" :workspace="workspace" :bundle="bundle" :initial-kind="templateKind" @kind="templateKind = $event"
            :restore="restoreRecord" :locked="!!approvalRequestRecovery" :busy="!!busy || loading"
            @approval="requestApproval" @configuration="openCatalog" @session-expired="emit('sessionExpired')" />
          <section class="panel ai-security-assurance">
            <h2>从验证到执行</h2>
            <ol>
              <li>运行基线验证，核对已保存的目录。</li>
              <li>生成本地模板。高影响工具动作需要先申请独立批准。</li>
              <li>由客户侧执行请求，再查看实际决策与执行回执。</li>
            </ol>
            <button type="button" class="ai-link" @click="tab='approvals'">工具动作批准</button>
            <button type="button" class="ai-link" @click="tab='deploy'">部署与覆盖</button>
          </section>
        </div>
      </template>
      <section v-else-if="tab==='approvals'" class="panel"><div class="ai-security-heading"><div><h2 id="ai-approvals-title" tabindex="-1">高影响工具动作的独立批准</h2><p>申请与批准分别留痕。批准绑定请求及版本；参数变化、过期或已消费的批准不能继续采用。</p></div><button class="button button-secondary" @click="templateKind='tool';tab='evaluate'">准备工具请求</button></div><AISecurityHistory ref="approvalHistory" :base="base" collection="approvals" @session-expired="emit('sessionExpired')"><template #default="{items:approvals}"><article v-for="item in approvals" :key="aiString(item,'id')" class="ai-security-body"><h3 :id="'ai-approval-record-'+aiString(item,'id')">批准 #{{ aiString(item,'id') }} <span class="badge" :class="approvalExpired(item) ? 'status-needs_work' : aiString(item,'status')==='approved' ? 'status-verified' : ['rejected','denied','revoked'].includes(aiString(item,'status')) ? 'status-danger' : 'status-in_review'">{{ approvalExpired(item)?'已到期':aiDecisionLabel(item) }}</span></h3><dl class="ai-security-facts"><div><dt>提交时间</dt><dd>{{ timestamp(item) }}</dd></div><div><dt>配置修订</dt><dd>{{ aiString(item,'configurationRevision','revision') || '未记录' }}</dd></div><div><dt>绑定请求</dt><dd class="mono">{{ aiString(item,'requestDigest','digest','requestId') || '未记录' }}</dd></div><div><dt>有效期</dt><dd><time v-if="aiString(item,'expiresAt')" :datetime="aiString(item,'expiresAt')" :title="aiString(item,'expiresAt')">{{ formatDate(aiString(item,'expiresAt'),true) }}</time><span v-else>核对请求范围</span></dd></div></dl><dl class="ai-security-facts"><div><dt>请求应用与主体</dt><dd>{{ [aiString(item,'applicationId'), aiString(item,'principalId')].filter(Boolean).join(' / ') || '未记录' }}</dd></div><div><dt>绑定任务</dt><dd><a v-if="item.taskId" :href="home+'/ai-gateway?tab=tasks&task='+encodeURIComponent(aiString(item,'taskId'))">{{ aiString(item,'taskId') }}</a><span v-else>未绑定任务</span><span class="table-secondary">批准还需与任务的当前用途、来源及剩余执行范围一致。</span></dd></div><div><dt>工具与动作</dt><dd>{{ [aiString(item,'toolId'), aiString(item,'action')].filter(Boolean).join(' / ') || '未记录' }}</dd></div><div><dt>固定目标</dt><dd>{{ item.targetRef ? '目录目标 #' + item.targetRef : '历史记录无目录引用' }}</dd></div><div><dt>限定参数</dt><dd>{{ Array.isArray(item.argumentRefs) ? item.argumentRefs.length : 0 }} 项</dd></div></dl><div v-if="item.requestId && item.issuedAt && item.status==='approved' && !approvalExpired(item) && approvalSelection(item,bundle)" class="ai-security-actions"><button class="button button-secondary" type="button" @click="restoreApprovalRequest(item)">载入已批准的请求模板</button></div><details class="ai-security-evidence-json"><summary>查看完整批准记录</summary><pre class="ai-security-code" data-copy-enhanced="true" tabindex="0" role="region" :aria-label="'批准 #'+aiString(item,'id')+' 的完整保存记录'">{{ JSON.stringify(item,null,2) }}</pre></details><form v-if="canReview && !approvalExpired(item) && approvalSelection(item,bundle) && ['proposed','pending','pending_review'].includes(aiString(item,'status'))" :aria-labelledby="'ai-approval-record-'+aiString(item,'id')" @submit.prevent="review(item,'approved')"><div class="ai-security-actions">
              <button class="button button-primary" :disabled="!!busy">核对并批准</button>
              <button class="button button-secondary" type="button" :disabled="!!busy" @click="review(item,'rejected')">核对并拒绝</button>
            </div></form></article></template></AISecurityHistory></section>
      <AISecurityRegression v-else-if="tab==='evaluations'" :base="base" :bundle="bundle" :can-write="canWrite" :can-review="canReview" :draft-changed="dirty || configurationOutdated" @refresh="load(false)" @session-expired="emit('sessionExpired')" />
      <section v-else-if="tab==='evidence'" class="panel"><div class="ai-security-heading"><div><h2>决策、来源与版本证据</h2><p>保留实际采用配置与决策理由，区分控制台评估和客户侧真实执行。</p></div><button class="button button-secondary" :disabled="!!busy" @click="download('export')">导出有界配置概览</button></div><AISecurityHistory :base="base" collection="decisions" @session-expired="emit('sessionExpired')"><template #default="{items}"><div v-if="items.length" class="table-scroll" role="region" aria-label="AI 安全决策记录" tabindex="0"><table class="data-table ai-decisions-table"><thead><tr><th scope="col" class="table-date">时间与记录</th><th scope="col">采用范围</th><th scope="col">决策与原因</th><th scope="col" class="table-actions">证据</th></tr></thead><tbody><tr v-for="item in items" :key="aiString(item,'id')" :class="{ 'is-selected': selectedEvidence && aiString(selectedEvidence,'id') === aiString(item,'id') }"><th scope="row" class="table-date">{{ timestamp(item) }}<span class="table-secondary mono">#{{ aiString(item,'id') }} · {{ aiString(item,'mode') || '调用模式未记录' }}</span></th><td><span class="mono">{{ aiString(aiDecision(item),'applicationId') || aiString(item,'applicationId') }}</span><span class="table-secondary">{{ aiString(aiDecision(item),'principalId') || aiString(item,'principalId') }} · {{ kindLabels[aiString(aiDecision(item),'kind')] || aiString(aiDecision(item),'kind') }}</span></td><td><span class="badge" :class="aiString(aiDecision(item),'outcome')==='allow' ? 'status-verified' : aiString(aiDecision(item),'outcome')==='deny' ? 'status-danger' : 'status-in_review'">{{ aiDecisionLabel(item) }}</span><span class="table-secondary">{{ aiReason(item) }}</span></td><td class="table-actions"><button class="button button-secondary" :disabled="!!busy" @click="openDecision(item)">展开决策依据</button></td></tr></tbody></table></div></template></AISecurityHistory><div v-if="selectedEvidence" class="ai-security-body"><h3 ref="evidenceHeading" tabindex="-1">已选择决策 #{{aiString(selectedEvidence,'id')}}</h3><AISecurityEvidence :record="selectedEvidence"/></div>
      </section>
      <div v-else-if="tab==='deploy'" class="ai-security-review"><section class="panel"><div class="ai-security-heading"><div><h2>部署客户侧安全执行点</h2><p><template v-if="bundle.publishedRevision">已发布修订 {{ bundle.publishedRevision }}。 </template>凭证由部署人员在客户环境独立配置。实际执行请核对客户侧回执。</p></div></div><ol class="ai-security-flow"><li>确认应用与身份</li><li>授权知识与固定上游</li><li>采用配置版本</li><li>实际允许／拒绝验收</li></ol><div class="ai-security-body"><div class="ai-security-note"><strong>客户侧执行边界</strong><details class="ai-security-manual" open><summary>执行点与身份边界</summary><p>RAG 检索、模型调用和工具动作需要经过对应受控入口。未接入的调用路径、未知格式和未确认来源，应继续保留覆盖缺口。</p></details><details class="ai-security-manual"><summary>模型协议、流式与响应校验</summary><p>应用调用凭证、平台回执上报令牌和上游模型密钥分别配置。客户侧接口拒绝调用者自报的主体、权限、输出及上游地址。模型转发采用固定真实模型／部署映射和受支持的有界 JSON 协议。stream:true 采用 strict_hold：完整接收、检测并重新核对授权后回放 SSE，不承诺首令牌低延迟；未完成、被阻断或授权失效时不释放内容或 DONE。模型正文采用 model、prompt/input/messages 三选一、stream、max_tokens（0—4096）及 temperature（0—2），消息角色仅支持 system/user/assistant。严格 openai_chat 核对实际响应模型、内容与工具边界；默认 JSON 不代表任意响应协议已经验证。</p></details><details class="ai-security-manual"><summary>Agent / MCP 工具协议</summary><p>工具可选择普通 HTTPS JSON，或固定为 MCP HTTP 2026-07-28 的无会话 tools/call 适配。MCP 工具名采用已授权动作，可信目标参数采用已授权请求目标，其余参数仅支持已允许的字符串值。MCP 可显式固定 2026-07-28 协议版本；设置非空定义摘要时，必须覆盖全部允许动作，实际执行前通过单页 tools/list 核对真实工具定义，摘要不符即拒绝。未设置定义摘要时，保留未固定定义的覆盖缺口。MCP 支持有界 JSON 与 SSE 汇聚，只消费匹配请求标识的最终 RPC 响应，通知不作为执行成功，最终内容继续核对输出策略；不提供 SSE 透传、自动重连、自动重试、多轮请求交互（MRTR）、旧版 initialize/session 或任意 MCP 方法。模型流式能力与 MCP 协议分别验收；实际 MCP 服务需单独验证兼容性。</p></details><details class="ai-security-manual"><summary>多模态输入与扫描</summary><p>多模态仅支持模型 media 配置明确允许的 PNG/JPEG 与 PCM16、单声道 16 kHz、最长 30 秒 WAV。图片采用内联 Base64 data URI，音频采用 input_audio wav，不抓取远程媒体 URL。实际 OCR/ASR 扫描成功、摘要绑定与类别策略全部通过后才外发；输出媒体同样检查，流式媒体输出不在当前范围。image、audio 与必要时的 unclassified_media 类别须在模型和共同策略中分别批准。配置和节点声明不证明扫描器已就绪，真实请求失败时拒绝。</p></details><details class="ai-security-manual"><summary>协议版本与授权租约</summary><p>可要求 scarlet-ai-runtime-v2 运行时协议和 datasafety-four-format-v1 检测器版本，实际运行须采用符合要求的执行点。主体与资料的授权租约一旦到期立即拒绝；启用强制租约后，未声明也拒绝。租约由可信管理员维护，不能据此宣称外部身份系统已自动同步撤权。</p></details><details class="ai-security-manual"><summary>模板、可信配置与部署验收</summary><p>请求模板不携带运行时版本声明、授权租约、模型响应格式或工具定义摘要，这些限制来自已采用的可信配置。调用身份仍由客户侧凭证绑定，协议与上游目标不由调用参数选择；配置发布后仍需部署并验收真实允许、拒绝与输出阻断。</p></details><details class="ai-security-manual"><summary>知识来源与数据处理约定</summary><p>知识资料可以采用固定、经认证的 HTTPS 来源连接器，按实际身份与资料范围重新核对源 ACL、短期授权及实际正文摘要；与本地文档快照二选一。正文保留在客户侧来源，调用方不能指定来源地址或自报 ACL。资料用途及留存/训练限制由可信配置与任务用途共同约束，目的端处理约定有期限，声明不独立证明远端行为。</p></details><details class="ai-security-manual"><summary>任务与委托范围</summary><p>任务绑定采用 taskId 或 X-Scarlet-Task-Id。有效任务仍需与应用凭证匹配，并持续核对步数、预算、精确工具动作/目标、来源标签及全部祖先状态；停止任务不会回滚已发生的副作用。</p></details><details class="ai-security-manual"><summary>地域与供应商依据</summary><p>配置中的地域和供应商信息需保留确认依据；网络出口与 IP 信息不单独证明模型后台的数据处理位置。</p></details></div><div class="ai-security-actions"><button class="button button-primary" :disabled="!!busy || !bundle.publishedRevision" @click="download('runtime-config')">下载已发布修订 {{ bundle.publishedRevision }} 的模板</button><button class="button button-secondary" :disabled="!!busy" @click="download('export')">导出当前配置与证据</button></div><h3>接入后需要验证</h3><ul><li>可信凭证与实际主体绑定，不能通过请求字段切换成其他用户。</li><li>未授权知识不会进入模型上下文，被拒绝内容没有发送至上游。资料配置 SHA-256 固定摘要后，需验证版本未变而正文被替换时也会拒绝；未配置摘要时仅核对来源版本与 ACL。</li><li>工具动作遵守明确权限，批准后变更参数、重放或过期请求不能绕过限制。</li><li>审计、网络或上游异常时，执行行为和恢复过程符合约定。</li></ul></div></section><section class="panel ai-security-assurance"><h2>当前覆盖记录</h2><p>以下内容来自服务端采用范围，缺少运行证据时应继续按待接入或待验证处理。</p><pre class="ai-security-code" data-copy-enhanced="true">{{ JSON.stringify(bundle.coverage ?? {},null,2) }}</pre><div class="ai-security-links"><a :href="home+'/discovery'">数据来源</a><a :href="home+'/operations'">实际安全事件</a><a :href="home+'/security-platform'">能力覆盖</a></div></section>
        <AISecurityMediaRollout :models="models" :events="runtimeEvidence?.events || []" :filters="appliedRuntimeFilters" :loading="runtimeLoading" :error="runtimeError" :read-at="runtimeReadAt" @configuration="tab='configuration';section='models'" @evidence="tab='evidence'" @refresh="loadRuntimeEvidence()" />
        <section class="panel ai-security-runtime-sources"><div class="ai-security-heading"><div><h2 ref="sourceHeading" tabindex="-1">独立运行来源与凭证</h2><p>每个来源绑定已发布应用和目录摘要。创建、轮换与撤销仅限负责人；新令牌只在对应响应中返回一次，轮换后旧令牌立即失效。</p></div><button class="button button-secondary" :disabled="runtimeLoading" @click="loadRuntimeEvidence()">刷新来源</button></div>
          <p v-if="runtimeError" class="message message-error" role="alert">{{ runtimeError }}{{ runtimeEvidence?' 下方保留上次读取的来源，本次刷新未更新。':'' }}</p>
          <div v-if="sourceRecovery || pendingSources.size" class="ai-security-body message message-warning" role="status"><p>来源写入结果需要核对；取消显示或切换页签不会解锁。旧令牌不能从来源列表恢复，轮换可能已使旧令牌失效。</p><p v-if="sourceRecovery">原签发：{{sourceRecovery.name}} · 应用 {{sourceRecovery.applicationId}}</p><button class="button button-secondary" :disabled="!!busy || runtimeLoading" @click="readSourceRecovery">重新读取来源元数据</button><button v-if="sourceRecovery?.read" class="button button-secondary" :disabled="!!busy || runtimeLoading" @click="sourceRecovery=undefined">已核对来源，准备另一次新签发</button><div v-for="id in [...pendingSources]" :key="id"><p>原来源 #{{id}}{{readSources.has(id)?' 已重新读取，当前令牌版本 '+(readSources.get(id)!.tokenVersion || 1):' 尚未在本次成功读取的有界来源中找到'}}</p><button v-if="readSources.has(id)" class="button button-secondary" :disabled="!!busy || runtimeLoading" @click="acknowledgeSource(id)">已核对原来源，准备新的操作</button></div></div><form v-if="canManageSources" class="ai-security-body" @submit.prevent="createRuntimeSource"><fieldset class="ai-security-fields" :disabled="!!busy || !!issuedToken || !!sourceRecovery || !bundle.publishedDigest"><label class="field">来源名称<input v-model.trim="sourceDraft.name" required maxlength="160"></label><label class="field">已发布应用标识<input v-model.trim="sourceDraft.applicationId" class="mono" list="ai-runtime-applications" required maxlength="160" spellcheck="false"><datalist id="ai-runtime-applications"><option v-for="item in applications" :key="aiString(item,'id')" :value="aiString(item,'id')">{{ aiString(item,'name','id') }}</option></datalist><small>服务端按已发布版本校验应用，当前未发布草稿不作为运行授权。</small></label></fieldset><p class="table-secondary mono">绑定发布摘要：{{ bundle.publishedDigest || '尚未取得已发布目录摘要' }}</p><div class="ai-security-actions"><button class="button button-primary" :disabled="!!busy || !!issuedToken || !!sourceRecovery || !bundle.publishedRevision || !bundle.publishedDigest">{{ busy==='source'?'正在创建…':'创建独立运行来源' }}</button><p v-if="!bundle.publishedDigest">先完成独立发布，再创建绑定来源。</p></div></form>
          <div v-if="issuedToken" class="ai-security-body"><div class="ai-security-note ai-token-box"><strong>来源 #{{ issuedSource }} 的一次性令牌显示</strong><p>仅用于向平台上报回执，与应用调用凭证和模型供应商密钥分别配置。本页将在 60 秒后清除显示，切换页签也会清除；这不表示凭证自动过期。</p><label class="field">仅本次返回的回执上报令牌<input class="mono" :type="showToken?'text':'password'" :value="issuedToken" readonly autocomplete="new-password" spellcheck="false"></label><div class="ai-security-actions"><button class="button button-secondary" @click="copyToken">复制令牌</button><button class="button button-secondary" @click="showToken=!showToken">{{ showToken?'遮挡令牌':'临时显示' }}</button><button class="button button-secondary" @click="clearToken">已配置，清除此页令牌</button></div></div></div>
          <div v-if="runtimeEvidence?.sources.length" class="table-scroll" role="region" aria-label="客户侧运行来源" tabindex="0"><table class="data-table ai-sources-table"><thead><tr><th scope="col">来源与应用</th><th scope="col">状态与最近回执</th><th scope="col">采用目录摘要</th><th scope="col" class="table-actions">操作</th></tr></thead><tbody><tr v-for="item in runtimeEvidence.sources" :key="item.id"><th scope="row">{{ item.name }}<span class="table-secondary mono">#{{ item.id }} · {{ item.applicationId }}</span></th><td><span class="badge" :class="item.revokedAt ? 'status-danger' : !item.current ? 'status-needs_work' : item.lastSeen ? 'status-verified' : 'status-in_review'">{{ item.revokedAt?'已撤销':!item.current?'历史目录或来源授权已变化':item.lastSeen?'当前绑定，已有来源回执':'当前绑定，等待首次回执' }}</span><span class="table-secondary">{{ item.receiptCount.toLocaleString('zh-CN') }} 条来源回执 · {{ item.lastSeen?formatDate(item.lastSeen):'暂无观察时点' }}</span><span class="table-secondary">凭证版本 {{ item.tokenVersion || 1 }}</span></td><td class="table-mono">{{ item.catalogDigest }}</td><td class="table-actions"><div v-if="canManageSources && !item.revokedAt" class="page-actions"><button class="button button-secondary" :disabled="!!busy || !!issuedToken || pendingSources.has(item.id)" @click="rotateRuntimeSource(item)">{{ busy==='rotate-source-'+item.id?'正在轮换…':'轮换令牌（旧令牌失效）' }}</button><button class="button button-secondary" :disabled="!!busy || pendingSources.has(item.id)" @click="revokeRuntimeSource(item)">撤销来源凭证</button></div><span v-else class="table-secondary">{{ item.revokedAt?'历史记录保留':'只读' }}</span></td></tr></tbody></table></div><p v-else-if="!runtimeLoading && !runtimeError" class="empty-state">尚未创建独立运行来源。</p>
          <p class="ai-security-body table-secondary">当前概览最多列示 100 个来源，不表示完整历史来源清单。撤销本平台来源凭证，不表示客户侧执行服务已经停止或配置已经恢复；实际运行状态需要另行核对。</p>
        </section>
</div>
    </template>
    <AISecurityApprovalReview :base="base" :intent="reviewIntent" :trigger="reviewTrigger" @close="closeReview" @reviewed="reviewed" @session-expired="emit('sessionExpired')" />
    </template>
    <header v-else class="workbench-masthead">
      <div>
        <h1>应用运行回执</h1>
        <p>按应用和发布目录核对 AI 调用、授权执行与来源回执。</p>
      </div>
    </header>
    <p v-if="evidenceScopeError" class="message message-error" role="alert">{{ evidenceScopeError }}</p>
    <section v-else-if="tab === 'evidence' && (scopedRuntime || bundle)" class="panel runtime-receipts-panel">
        <dl v-if="evidenceScope" class="runtime-scope">
          <div><dt>应用</dt><dd class="mono">{{ evidenceScope.applicationId }}</dd></div>
          <div v-if="evidenceScope.catalogDigest"><dt>发布目录</dt><dd class="mono runtime-scope-digest">{{ evidenceScope.catalogDigest }}</dd></div>
        </dl>
        <ol v-if="runtimeEvidence" class="runtime-stage-rail" aria-label="本页回执阶段">
          <li v-for="stage in runtimeStageCounts" :key="stage.id">
            <span class="runtime-stage-icon"><Icon :name="stage.icon" /></span>
            <span><strong>{{ stage.label }}</strong><small>本页 {{ stage.count.toLocaleString('zh-CN') }} 条</small></span>
          </li>
        </ol>
        <div class="ai-security-heading"><div><h2>客户侧报告的实际执行回执</h2><p>通过独立来源凭证接收，按应用、目录摘要和请求摘要定位。来源报告与独立效果复核分别核对。</p></div><button class="button button-secondary" :disabled="runtimeLoading" @click="loadRuntimeEvidence(); readInvestigationScope()">刷新实际回执</button></div>
        <form class="ai-security-filter" :aria-busy="runtimeLoading" @submit.prevent="applyRuntimeFilters">
          <label class="field">来源编号<input v-model.trim="runtimeFilters.sourceId" class="mono" type="text" inputmode="numeric" pattern="[0-9]+" maxlength="20" placeholder="全部来源" :disabled="runtimeLoading"></label>
          <label class="field">回执类型<select v-model="runtimeFilters.kind" :disabled="runtimeLoading"><option value="">全部类型</option><option v-for="(label,key) in kindLabels" :key="key" :value="key">{{ label }}</option><option value="output">模型输出决策</option></select></label>
          <label class="field">决策结果<select v-model="runtimeFilters.outcome" :disabled="runtimeLoading"><option value="">全部决策</option><option value="allow">允许</option><option value="deny">拒绝</option><option value="approval_required">需要批准</option><option value="unknown">未知</option></select></label>
          <div class="filter-actions"><button class="button button-primary" :disabled="runtimeLoading">查询回执</button><button class="button button-secondary" type="button" :disabled="runtimeLoading" @click="resetRuntimeFilters">重置筛选</button></div>
        </form>
        <p v-if="runtimeFilterDraft && runtimeEvidence" class="ai-security-body table-secondary">筛选尚未应用，回执与分页保留上次成功读取的范围。</p><p v-if="runtimeError" class="message message-error" role="alert">{{ runtimeError }}{{ runtimeEvidence?' 下方保留上次成功载入的范围，本次查询未更新。':'' }}</p>
        <p v-if="runtimeLoading" class="ai-security-body" role="status">正在读取客户侧运行回执…</p>
        <p v-if="investigationScopeError" class="ai-security-body field-hint" role="status">{{ investigationScopeError }}</p>
        <section v-if="investigation" class="ai-security-body runtime-investigation" aria-labelledby="runtime-investigation-title" :aria-busy="investigationLoading">
          <div class="page-actions">
            <h3 id="runtime-investigation-title" ref="investigationHeading" tabindex="-1">选择关联检查</h3>
            <button class="button button-secondary" type="button" @click="cancelInvestigation">取消选择</button>
          </div>
          <p class="field-hint">回执 #{{ investigation.receiptId }} · 活动 #{{ investigation.activityId }} · 资产 #{{ investigation.assetId }}。结合策略、调用上下文及实际影响核查拒绝原因。</p>
          <p v-if="investigationLoading" role="status">正在核对当前应用关联并读取检查…</p>
          <template v-if="investigationError">
            <p class="message message-error" role="alert">{{ investigationError }}</p>
            <button class="button button-secondary" type="button" @click="loadInvestigationChecks()">重新核对</button>
          </template>
          <template v-else-if="!investigationLoading">
            <ul v-if="investigationChecks.length">
              <li v-for="check in investigationChecks" :key="check.id">
                <a class="button button-secondary" :href="investigationHref('checks/' + check.id)">#{{ check.id }} {{ check.template?.item.title || check.requirement.title }} · {{ checkStatusLabels[check.status] }}</a>
              </li>
            </ul>
            <p v-else class="field-hint">已读取的检查中暂无可引用回执的 X01 检查。</p>
            <div class="page-actions">
              <button v-if="investigationCursor" class="button button-secondary" type="button" @click="loadInvestigationChecks(true)">加载更多关联检查</button>
              <a class="button button-secondary" :href="investigationHref('checks/new/' + investigation.activityId)">新建关联检查</a>
            </div>
          </template>
        </section>
        <AISecurityRuntimeInvestigation v-if="requestChainAnchor" :key="requestChainAnchor.id" :base="base" :anchor="requestChainAnchor" :workspace="workspace" @close="closeRequestChain(true)" @session-expired="emit('sessionExpired')" />
        <div v-if="runtimeEvidence?.events.length" class="table-scroll ai-runtime-events" role="region" aria-label="客户侧真实运行回执" tabindex="0">
          <table class="data-table ai-runtime-events-table">
            <thead><tr><th scope="col" class="table-date">发生与接收时间</th><th scope="col">来源与应用</th><th scope="col">决策类型</th><th scope="col">来源报告执行阶段</th><th scope="col">绑定证据</th><th scope="col" class="table-actions">操作</th></tr></thead>
            <tbody>
              <tr v-for="item in runtimeEvidence.events" :key="item.id" :class="{ 'is-selected': requestChainAnchor?.id === item.id || investigation?.receiptId === item.id }">
                <th scope="row" class="table-date">
                  {{ formatDate(item.occurredAt) }}
                  <time class="table-secondary table-date" :datetime="item.receivedAt">接收 {{ formatDate(item.receivedAt) }}</time>
                </th>
                <td>来源 #{{ item.sourceId }} · <span class="mono">{{ item.applicationId }}</span><span class="table-secondary mono">回执 #{{ item.id }} · 事件 {{ item.eventId }}</span></td>
                <td>
                  {{ item.kind === 'output' ? '模型输出决策' : kindLabels[item.kind] || item.kind }}
                  <span class="runtime-event-status"><span class="runtime-outcome" :data-outcome="item.outcome">{{ aiDecisionLabel({ outcome: item.outcome }) }}</span>{{ runtimeStageLabels[item.stage] || item.stage }}</span>
                  <span v-if="item.outcome !== 'allow' && runtimeReason(item.record)" class="table-secondary">{{ runtimeReason(item.record) }}</span>
                </td>
                <td>
                  {{ item.stage === 'prepared' ? '执行前准备，不能据此认定成功' : executionLabel(item.executionStatus) }}
                  <span class="table-secondary">{{ item.current ? '当前发布目录的来源记录' : '历史来源或历史目录记录' }}</span>
                </td>
                <td>
                  <details class="runtime-event-evidence">
                    <summary>核对目录与请求</summary>
                    <span class="table-secondary mono">目录 {{ item.catalogDigest }}</span>
                    <span class="table-secondary mono">请求 {{ item.requestDigest }}</span>
                  </details>
                </td>
                <td class="table-actions">
                  <div v-if="canInvestigate(item) || item.record?.requestId" class="page-actions">
                    <button v-if="canInvestigate(item)" class="button button-secondary" type="button" @click="startInvestigation(item, $event)">核查拒绝</button>
                    <button v-if="item.record?.requestId" class="button button-secondary" type="button" @click="openRequestChain(item.id,$event)">核对请求链</button>
                  </div>
                  <span v-else class="table-secondary">—</span>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-else-if="!runtimeLoading && !runtimeError" class="empty-state">当前查询范围没有执行回执。可重置筛选或核对独立来源；控制台策略评估不会自动生成真实运行记录。</p>
        <PaginationBar v-if="runtimeEvidence" label="运行回执分页" previous-label="较新一页" next-label="较早一页"
  :previous-disabled="runtimeLoading || !runtimeHistory.length" :next-disabled="runtimeLoading || !runtimeEvidence.hasMore || !runtimeEvidence.nextCursor"
  @previous="previousRuntimePage" @next="loadRuntimeEvidence(runtimeEvidence.nextCursor,true)"><strong>第 {{ runtimeHistory.length+1 }} 页</strong> · 本页 {{ runtimeEvidence.events.length.toLocaleString('zh-CN') }} 条 · {{ runtimeEvidence.hasMore?'仍有较早回执':'当前查询已到最早记录' }}。执行链只关联本页回执，跨页缺失不等于阶段从未发生。</PaginationBar><p v-if="runtimeEvidence" class="ai-security-body table-secondary">拒绝发生在上游调用前还是输出返回前，应按报告阶段核对；已应用来源 {{ appliedRuntimeFilters.sourceId || '全部' }}、类型 {{ appliedRuntimeFilters.kind || '全部' }}、决策 {{ appliedRuntimeFilters.outcome || '全部' }}。</p><ul v-if="runtimeEvidence?.coverage?.length" class="ai-security-body table-secondary"><li v-for="item in runtimeEvidence.coverage" :key="item">{{ item }}</li></ul>
        <AISecurityRuntimeChains v-if="runtimeEvidence" :requests="runtimeEvidence.requests || []" :limit="runtimeEvidence.limit" :historical="!!runtimeBefore" @investigate="openRequestChain" />
    </section>
  </section>
</template>

<style scoped>
.ai-evidence-workspace .data-table { min-width: 960px; table-layout: fixed; }
.ai-decisions-table thead th:nth-child(1) { width: 20%; }
.ai-decisions-table thead th:nth-child(2) { width: 24%; }
.ai-decisions-table thead th:nth-child(3) { width: 38%; }
.ai-decisions-table thead th:nth-child(4) { width: 18%; }
.ai-sources-table thead th:nth-child(1) { width: 20%; }
.ai-sources-table thead th:nth-child(2) { width: 26%; }
.ai-sources-table thead th:nth-child(3) { width: 30%; }
.ai-sources-table thead th:nth-child(4) { width: 24%; }
.ai-runtime-events-table thead th:nth-child(1) { width: 16%; }
.ai-runtime-events-table thead th:nth-child(2) { width: 18%; }
.ai-runtime-events-table thead th:nth-child(3) { width: 18%; }
.ai-runtime-events-table thead th:nth-child(4) { width: 18%; }
.ai-runtime-events-table thead th:nth-child(5) { width: 16%; }
.ai-runtime-events-table thead th:nth-child(6) { width: 14%; }
.ai-evidence-workspace .table-actions .page-actions { justify-content: flex-end; }
.ai-evidence-workspace .data-table :is(td, th) { vertical-align: top; overflow-wrap: anywhere; }
.ai-evidence-workspace .message p { margin: 0 0 10px; }
.ai-evidence-workspace .message button { margin: 5px 8px 5px 0; }
.ai-evidence-workspace .data-table code { white-space: pre-wrap; }
.ai-evidence-workspace .ai-security-code:focus-visible { outline: 2px solid transparent; box-shadow: 0 0 0 3px var(--focus); }
.ai-security-form-footer { padding: 14px 20px; margin-top: 0; border-top: 1px solid var(--line); background: var(--surface-subtle); border-radius: 0 0 var(--radius) var(--radius); }
.ai-token-box {
  padding: 16px 18px;
  border: 1px solid var(--state-warn-line);
  border-radius: 14px;
  background: color-mix(in srgb, var(--state-warn-bg) 52%, var(--surface-solid));
  box-shadow: var(--card-specular);
}
.runtime-scope-digest { overflow-wrap: anywhere; }
.runtime-investigation {
  display: grid;
  gap: 10px;
  border-block: 1px solid var(--line);
  background:
    linear-gradient(90deg, var(--accent), var(--teal)) top 0 left 20px / calc(100% - 40px) 2px no-repeat,
    color-mix(in srgb, var(--surface-subtle) 64%, var(--surface-solid));
}
.runtime-investigation :is(h3, p, ul) { margin: 0; }
.runtime-investigation ul { display: grid; justify-items: start; gap: 8px; list-style: none; padding: 0; }
.runtime-investigation .button { min-height: 38px; }
.ai-approval-exact { white-space: pre-wrap; overflow-wrap: anywhere; }
.runtime-scope {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 20px;
  padding: 13px 20px;
  margin: 0;
  border-bottom: 1px solid var(--line);
  border-radius: var(--radius) var(--radius) 0 0;
  background: var(--surface-subtle);
}
.runtime-scope div { display: flex; align-items: baseline; gap: 9px; min-width: 0; }
.runtime-scope dt { flex: none; color: var(--secondary); font-size: var(--type-caption); }
.runtime-scope dd { margin: 0; min-width: 0; }
.runtime-stage-rail {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
  padding: 18px 20px;
  margin: 0;
  border-bottom: 1px solid var(--line);
  list-style: none;
}
.runtime-stage-rail li {
  position: relative;
  display: grid;
  justify-items: center;
  align-content: start;
  gap: 7px;
  min-width: 0;
  text-align: center;
}
.runtime-stage-rail li + li::before {
  position: absolute;
  content: "";
  right: calc(50% + 22px);
  top: 17px;
  width: calc(100% - 32px);
  height: 1px;
  background: var(--accent);
  opacity: .64;
}
.runtime-stage-icon {
  display: grid;
  place-items: center;
  flex: none;
  width: 36px;
  height: 36px;
  border: 1px solid color-mix(in srgb, var(--accent) 32%, var(--line));
  border-radius: 50%;
  color: var(--accent);
  background: var(--accent-soft);
  box-shadow: 0 0 0 4px color-mix(in srgb, var(--accent) 10%, transparent);
}
.runtime-stage-icon .icon { width: 18px; height: 18px; }
.runtime-stage-rail strong { font-size: var(--type-meta); }
.runtime-stage-rail small { display: block; color: var(--secondary); font-size: var(--type-caption); }
.runtime-event-status {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 6px;
  margin-top: 6px;
  color: var(--secondary);
  font-size: var(--type-caption);
}
.ai-evidence-workspace .runtime-event-evidence summary {
  padding: 4px 0;
  min-height: 32px;
  color: var(--accent);
}
@media (max-width: 640px) {
  .runtime-scope { padding: 12px 14px; }
  .runtime-stage-rail { gap: 6px; padding: 13px 10px; }
  .runtime-stage-rail li { gap: 5px; }
  .runtime-investigation .button { min-height: 44px; }
  .ai-security-form-footer { padding: 12px 14px; }
}
</style>
