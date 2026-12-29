<script setup lang="ts">
import ReferWork from './ReferWork.vue'
import './runtime-workspaces.css'
import TeamReference from './TeamReference.vue'
import ResultReference from './ResultReference.vue'
import { isTeamReference, teamLabel } from './team-reference'
import { isSource } from './catalog-results'
import { randomReference } from './result-fields'
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { ApiError, describeError, formatDate, request, sessionPath, workspacePath, type Asset, type AssetPage, type Session, type Workspace } from './api'
import { type AutomationJob } from './automation'
import { type PostgresInspection } from './postgresql'
import { checkStatusLabels } from './workflow'
import {
  beginAsyncResourceLoad,
  beginEventDelivery,
  classifyRequestFailure,
  completeAsyncResourceLoad,
  completeEventDelivery,
  controlEventLabels,
  controlEventNote,
  controlKindLabels,
  controlResultLabel,
  controlStatusLabels,
  createAsyncResourceState,
  createEventDeliveryState,
  deliveryStatusLabels,
  deliveryTargetPanelView,
  failAsyncResourceLoad,
  failEventDelivery,
  operationsControlsQuery,
  operationsEventsQuery,
  operationsSeverityLabels,
  operationsSourceKinds,
  generalSourceKinds,
  reconcileEnabledDeliveryTargetId,
  securityEventCategoryLabels,
  securityEventOutcomeLabels,
  securityEventReferenceLabel,
  securityEventRuleLabel,
  selectEventDeliveryView,
  type AsyncResourceState,
  type ControlAction,
  type ControlActionInput,
  type EventDeliveryState,
  type EvidenceDeliveryRecord,
  type EvidenceDeliveryTarget,
  type OperationsOverview,
  type OperationsPage,
  type OperationsRuntimeRoute,
  type OperationsRuntimeSource,
  type OperationsSecurityEvent,
  type OperationsSource,
} from './security-operations'
import Icon from './Icon.vue'
import PaginationBar from './PaginationBar.vue'
import EndpointBulkDeployment from './EndpointBulkDeployment.vue'
import { showToast } from './toast'
import { useScenarioContext } from './scenario-context'
import { useAnimatedNumber } from './useVisualEffects'

const props = defineProps<{ workspace: Workspace; controlId?: string; initialTab?: string; eventSource?: string }>()
const emit = defineEmits<{ sessionExpired: [] }>()
const home = `#/${encodeURIComponent(props.workspace.slug)}`
const workspaceUrl = workspacePath(props.workspace.slug)
const base = workspaceUrl + '/operations'
const owner = computed(() => props.workspace.role === 'owner')
const editor = computed(() => ['owner', 'operator'].includes(props.workspace.role))
const reviewer = computed(() => ['owner', 'reviewer'].includes(props.workspace.role))
const username = ref('')
const overview = ref<OperationsOverview | null>(null)
const sources = ref<OperationsSource[]>([])
const events = ref<OperationsSecurityEvent[]>([])
const controls = ref<ControlAction[]>([])
const loading = ref(false)
const errors = reactive<Record<string, string>>({})
const notice = ref('')
type OperationsTab = 'overview' | 'events' | 'controls' | 'sources'
const operationViews = [
  { id: 'overview', label: '运营概览' },
  { id: 'events', label: '告警与安全事件' },
  { id: 'controls', label: '受控处置' },
  { id: 'sources', label: '集成来源' },
] as const
function routeTab(value?: string): OperationsTab {
  if (value === 'events' || value === 'controls' || value === 'sources' || value === 'overview') return value
  return props.controlId ? 'controls' : 'overview'
}
const tab = computed(() => routeTab(props.initialTab))
const { href: modeHref } = useScenarioContext(props.workspace.slug)

function tabHref(value: OperationsTab) {
  const path = props.controlId ? 'operations/' + props.controlId : 'operations'
  const useDefault = value === routeTab()
  return modeHref(path + (useDefault ? '' : '?tab=' + value))
}
function selectTab(value: OperationsTab) { window.location.hash = tabHref(value) }
const eventLimit = ref(25)
const eventCursor = ref('')
const eventTrail = ref<string[]>([])
const eventHasMore = ref(false)
const eventNextCursor = ref('')
const eventsLoading = ref(false)
const eventsSessionExpired = ref(false)
let eventsRequest: AbortController | undefined

const selectedEventId = ref<number | null>(null)
const selectedEvent = computed(() => events.value.find(event => event.id === selectedEventId.value) ?? events.value[0])

const controlLimit = ref(25)
const controlCursor = ref('')
const controlTrail = ref<string[]>([])
const controlHasMore = ref(false)
const controlNextCursor = ref('')
const controlsLoading = ref(false)
let controlsRequest: AbortController | undefined

const eventCategory = ref('')
const eventSeverity = ref('')
const eventOpen = ref(false)
const sourceFilter = computed(() => {
  const id = Number(props.eventSource)
  return /^[1-9]\d*$/.test(props.eventSource || '') && Number.isSafeInteger(id) ? id : 0
})

const deliveryTargetsState = ref<AsyncResourceState<EvidenceDeliveryTarget>>(createAsyncResourceState())
let deliveryTargetsRequest: AbortController | undefined
const deliveryTargetsView = computed(() => deliveryTargetPanelView(deliveryTargetsState.value))
const enabledDeliveryTargets = computed(() => deliveryTargetsView.value.enabledTargets)
const deliveryTargetId = ref('')
const selectedEnabledDeliveryTarget = computed(() =>
  enabledDeliveryTargets.value.find(target => String(target.id) === deliveryTargetId.value) ?? null,
)
const eventDeliveryState = ref<EventDeliveryState>(createEventDeliveryState())
const currentDeliveryView = computed(() =>
  selectEventDeliveryView(eventDeliveryState.value, {
    eventId: selectedEvent.value?.id,
    targetId: selectedEnabledDeliveryTarget.value?.id,
  }),
)

const controlStatus = ref('')
const lifetime = new AbortController()
const sourceForm = ref(false)
const sourceDraft = reactive({ name: '', kind: 'security_events' as OperationsSource['kind'], ownerTeam: '', jobId: '' })
const sourceSaving = ref(false)
const sourceError = ref('')
const issued = ref<{ source: OperationsSource; token: string } | null>(null)
const showToken = ref(false)
const tokenInput = ref<HTMLInputElement | null>(null)
watch(tokenInput, input => input?.focus(), { flush: 'post' })
const copyNotice = ref('')
const revokeTarget = ref<OperationsSource | null>(null)
const revoking = ref(false)
const revokeError = ref('')
const actionForm = ref(false)
const actionTrigger = ref<HTMLButtonElement | null>(null)
const actionHeading = ref<HTMLElement | null>(null)
const controlReasons = {
  policy_violation: '检测到策略违规', risk_containment: '限制已观察到的风险',
  risk_resolved: '风险已解除', scope_changed: '作用范围已变化',
  expired: '限定有效期已结束', configuration_mismatch: '执行配置与目标不符',
}
const actionDraft = reactive({ kind: 'block_api' as ControlActionInput['kind'], runtimeSourceId: '', route: '', operationsSourceId: '', assetId: '', role: 'PUBLIC', checkId: '', reason: '', durationMinutes: 60 })
const actionSaving = ref(false)
const actionError = ref('')
const choicesLoading = ref(false)
const choicesError = ref('')
const runtimeSources = ref<OperationsRuntimeSource[]>([])
const runtimeRoutes = ref<OperationsRuntimeRoute[]>([])
const jobs = ref<AutomationJob[]>([])
const assets = ref<Asset[]>([])
const assetCursor = ref<number | null>(null)
const inspection = ref<PostgresInspection | null>(null)
const inspecting = ref(false)
const inspectionError = ref('')
let inspectionRequest: AbortController | undefined
const selected = ref<ControlAction | null>(null)
const detailLoading = ref(false)
const detailError = ref('')
const detailBusy = ref(false)
const detailConflict = ref(false)
const detailTabs = [
  { id: 'scope', label: '申请范围' },
  { id: 'approval', label: '审批' },
  { id: 'execution', label: '执行与回滚' },
] as const
const detailTab = ref<typeof detailTabs[number]['id']>('scope')
const rollbackForm = ref(false)
const rollbackReason = ref('')
const detailHeading = ref<HTMLElement | null>(null)
let detailRequest: AbortController | undefined

function eventStatusLabel(event:OperationsSecurityEvent){return event.checkStatus ? checkStatusLabels[event.checkStatus] : '活动审计'}
const pgJobs = computed(() => jobs.value.filter(job => job.provider === 'postgresql' && job.managed && !job.revokedAt))
const gatewaySources = computed(() => runtimeSources.value.filter(source => source.kind === 'gateway' && !source.revokedAt))
const selectableRoutes = computed(() => runtimeRoutes.value.filter(route => route.sourceId === Number(actionDraft.runtimeSourceId)))
const pgSources = computed(() => sources.value.filter(source => source.kind === 'postgres_control' && !source.revokedAt))
const selectedPgSource = computed(() => pgSources.value.find(source => source.id === Number(actionDraft.operationsSourceId)))
const pgAssets = computed(() => assets.value.filter(asset => asset.sourceProvider === 'postgresql' && asset.source === selectedPgSource.value?.scope.source))
const selectedPgJob = computed(() => pgJobs.value.find(job => job.id === Number(sourceDraft.jobId)))
const eligibleGrants = computed(() => inspection.value?.table.grants.filter(grant => grant.privilege === 'SELECT' && !grant.column && !grant.grantable) ?? [])
const roleOptions = computed(() => [...new Set(['PUBLIC', ...eligibleGrants.value.map(grant => grant.public ? 'PUBLIC' : grant.grantee)])])
const validInspection = computed(() => inspection.value?.assetId === Number(actionDraft.assetId) && inspection.value?.jobId === selectedPgSource.value?.scope.jobId && Boolean(selectedPgSource.value?.scope.schemas?.includes(inspection.value?.table.schema ?? '')))
const validRevokeRole = computed(() => eligibleGrants.value.some(grant => actionDraft.role === 'PUBLIC' ? grant.public : !grant.public && grant.grantee === actionDraft.role))
const canApprove = computed(() => Boolean(selected.value && reviewer.value && username.value && selected.value.actor !== username.value && selected.value.status === 'proposed' && !detailConflict.value))
const canRollback = computed(() => Boolean(editor.value && selected.value && ['approved', 'applied', 'failed'].includes(selected.value.status) && !detailConflict.value))
function openUnresolvedEvents() {
  eventOpen.value = true
  eventCategory.value = ''
  eventSeverity.value = ''
  selectedEventId.value = null
  void loadEvents('', 'reset')
  selectTab('events')
}
function openPendingApprovals() {
  controlStatus.value = 'proposed'
  void loadControls('', 'reset')
  selectTab('controls')
}
const recentTrend = computed(() => [...(overview.value?.trend ?? [])].sort((a, b) => a.day.localeCompare(b.day)).slice(-7))
const trendMax = computed(() => Math.max(1, ...recentTrend.value.flatMap(point => [point.events, point.verified])))
const animEvents = useAnimatedNumber(computed(() => overview.value?.counts.events ?? 0))
const animOpenEvents = useAnimatedNumber(computed(() => overview.value?.counts.openEvents ?? 0))
const animPendingApprovals = useAnimatedNumber(computed(() => overview.value?.counts.pendingApprovals ?? 0))
const animOverdueRisks = useAnimatedNumber(computed(() => overview.value?.counts.overdueRisks ?? 0))
const sourceEndpoint = window.location.origin + '/api/v1/operations/security-events'
const bridgeCommand = `scarlet-event-bridge -format wazuh -url '${sourceEndpoint}'${/^http:\/\/(127\.0\.0\.1|localhost)(:\d+)?$/.test(window.location.origin) ? ' -local' : ''}`

function failure(caught: unknown) {
  if (caught instanceof ApiError && caught.status === 401) { emit('sessionExpired'); return '' }
  return describeError(caught)
}
async function loadPart<T>(key: string, path: string, save: (value: T) => void) {
  errors[key] = ''
  try { const result = await request<T>(path, { signal: lifetime.signal }); if (!lifetime.signal.aborted) save(result) }
  catch (caught) { if (!lifetime.signal.aborted) errors[key] = failure(caught) }
}
async function loadEvents(before = eventCursor.value, direction: 'reset' | 'next' | 'prev' | 'stay' = 'stay') {
  eventsRequest?.abort()
  const pending = new AbortController()
  eventsRequest = pending
  eventsLoading.value = true
  eventsSessionExpired.value = false
  errors.events = ''
  const targetBefore = direction === 'reset' ? '' : before
  const query = operationsEventsQuery({
    sourceId: sourceFilter.value || undefined,
    category: eventCategory.value || undefined,
    severity: eventSeverity.value || undefined,
    openOnly: eventOpen.value || undefined,
    before: targetBefore || undefined,
    limit: eventLimit.value,
  })
  try {
    const page = await request<OperationsPage<OperationsSecurityEvent>>(base + '/events?' + query, { signal: pending.signal })
    if (pending.signal.aborted) return
    if (direction === 'reset') eventTrail.value = []
    else if (direction === 'next') eventTrail.value = [...eventTrail.value, eventCursor.value]
    else if (direction === 'prev') eventTrail.value = eventTrail.value.slice(0, -1)
    eventCursor.value = targetBefore
    events.value = page.items ?? []
    eventHasMore.value = Boolean(page.hasMore && page.nextCursor)
    eventNextCursor.value = page.nextCursor || ''
    if (selectedEventId.value && !events.value.some(item => item.id === selectedEventId.value)) selectedEventId.value = null
  } catch (caught) {
    if (!pending.signal.aborted) {
      if (caught instanceof ApiError && caught.status === 401) {
        eventsSessionExpired.value = true
        emit('sessionExpired')
      } else {
        errors.events = failure(caught)
      }
    }
  } finally {
    if (!pending.signal.aborted) eventsLoading.value = false
  }
}

async function loadControls(before = controlCursor.value, direction: 'reset' | 'next' | 'prev' | 'stay' = 'stay') {
  controlsRequest?.abort()
  const pending = new AbortController()
  controlsRequest = pending
  controlsLoading.value = true
  errors.controls = ''
  const targetBefore = direction === 'reset' ? '' : before
  const query = operationsControlsQuery({
    status: controlStatus.value || undefined,
    before: targetBefore || undefined,
    limit: controlLimit.value,
  })
  try {
    const page = await request<OperationsPage<ControlAction>>(base + '/controls?' + query, { signal: pending.signal })
    if (pending.signal.aborted) return
    if (direction === 'reset') controlTrail.value = []
    else if (direction === 'next') controlTrail.value = [...controlTrail.value, controlCursor.value]
    else if (direction === 'prev') controlTrail.value = controlTrail.value.slice(0, -1)
    controlCursor.value = targetBefore
    controls.value = page.items ?? []
    controlHasMore.value = Boolean(page.hasMore && page.nextCursor)
    controlNextCursor.value = page.nextCursor || ''
  } catch (caught) {
    if (!pending.signal.aborted) errors.controls = failure(caught)
  } finally {
    if (!pending.signal.aborted) controlsLoading.value = false
  }
}

async function loadDeliveryTargets() {
  if (!editor.value) return
  deliveryTargetsRequest?.abort()
  const pending = new AbortController()
  deliveryTargetsRequest = pending
  deliveryTargetsState.value = beginAsyncResourceLoad(deliveryTargetsState.value)
  const requestId = deliveryTargetsState.value.requestId
  try {
    const result = await request<{ items: EvidenceDeliveryTarget[] }>(
      workspaceUrl + '/classification/delivery-targets',
      { signal: AbortSignal.any([lifetime.signal, pending.signal]) },
    )
    if (lifetime.signal.aborted || pending.signal.aborted) return
    const items = result.items ?? []
    const completed = completeAsyncResourceLoad(deliveryTargetsState.value, requestId, items)
    deliveryTargetsState.value = completed.state
    if (completed.applied) {
      deliveryTargetId.value = reconcileEnabledDeliveryTargetId(deliveryTargetId.value, items)
    }
  } catch (caught) {
    if (lifetime.signal.aborted || pending.signal.aborted) return
    const failed = failAsyncResourceLoad(deliveryTargetsState.value, requestId, classifyRequestFailure(caught))
    deliveryTargetsState.value = failed.state
    if (failed.sessionExpired) emit('sessionExpired')
  }
}

async function dispatchSelectedEvent() {
  const event = selectedEvent.value
  const target = selectedEnabledDeliveryTarget.value
  if (!editor.value || !event || !target) return
  const scope = { eventId: event.id, targetId: target.id }
  const started = beginEventDelivery(eventDeliveryState.value, scope)
  if (!started.started) return
  eventDeliveryState.value = started.state
  const requestSeq = started.requestSeq
  const targetName = target.name
  try {
    const receipt = await request<EvidenceDeliveryRecord>(base + '/events/' + scope.eventId + '/deliveries', {
      method: 'POST',
      body: JSON.stringify({ targetId: scope.targetId }),
      signal: lifetime.signal,
    })
    if (lifetime.signal.aborted) return
    const completed = completeEventDelivery(eventDeliveryState.value, {
      scope,
      targetName,
      requestSeq,
      receipt,
    })
    eventDeliveryState.value = completed.state
    if (completed.applied && completed.toastTitle) {
      showToast({ title: completed.toastTitle, tone: 'success' })
    } else if (completed.mismatched) {
      const viewingSame = selectedEvent.value?.id === scope.eventId && selectedEnabledDeliveryTarget.value?.id === scope.targetId
      if (!viewingSame) {
        showToast({
          title: `事件 #${scope.eventId} 的交付回执校验异常`,
          detail: '返回回执与提交对象不一致，请前往全部回执核对。',
          tone: 'warning',
        })
      }
    }
  } catch (caught) {
    if (lifetime.signal.aborted) return
    const failed = failEventDelivery(eventDeliveryState.value, {
      scope,
      targetName,
      requestSeq,
      failure: classifyRequestFailure(caught),
    })
    eventDeliveryState.value = failed.state
    if (failed.sessionExpired) {
      emit('sessionExpired')
      return
    }
    const viewingSame = selectedEvent.value?.id === scope.eventId && selectedEnabledDeliveryTarget.value?.id === scope.targetId
    if (failed.applied && !viewingSame && failed.toastTitle) {
      showToast({
        title: failed.toastTitle,
        detail: failed.errorMessage,
        tone: 'error',
      })
    }
  }
}

watch(sourceFilter, () => { selectedEventId.value = null; void loadEvents('', 'reset') })

async function load() {
  if (loading.value) return
  loading.value = true
  await Promise.all([
    loadPart<OperationsOverview>('overview', base + '/overview', value => overview.value = value),
    loadPart<{items: OperationsSource[]}>('sources', base + '/sources', value => sources.value = value.items ?? []),
    loadEvents(eventCursor.value, 'stay'),
    loadControls(controlCursor.value, 'stay'),
    loadPart<Session>('session', sessionPath, value => username.value = value.username),
    loadDeliveryTargets(),
  ])
  loading.value = false
}
async function loadChoices() {
  if (choicesLoading.value) return
  choicesLoading.value = true; choicesError.value = ''
  const results = await Promise.allSettled([
    request<{items: OperationsRuntimeSource[]}>(workspaceUrl + '/api-security/runtime/sources', { signal: lifetime.signal }),
    request<{items: OperationsRuntimeRoute[]}>(workspaceUrl + '/api-security/runtime/routes', { signal: lifetime.signal }),
    request<{items: AutomationJob[]}>(workspaceUrl + '/automation/jobs', { signal: lifetime.signal }),
    request<AssetPage>(workspaceUrl + '/assets', { signal: lifetime.signal }),
  ])
  if (!lifetime.signal.aborted) {
    if (results[0].status === 'fulfilled') runtimeSources.value = results[0].value.items ?? []
    if (results[1].status === 'fulfilled') runtimeRoutes.value = results[1].value.items ?? []
    if (results[2].status === 'fulfilled') jobs.value = results[2].value.items ?? []
    if (results[3].status === 'fulfilled') { assets.value = results[3].value.items; assetCursor.value = results[3].value.nextCursor }
    for (const result of results) if (result.status === 'rejected') choicesError.value = failure(result.reason)
  }
  choicesLoading.value = false
}
async function moreAssets() {
  if (assetCursor.value === null || choicesLoading.value) return
  choicesLoading.value = true; choicesError.value = ''
  try { const page = await request<AssetPage>(workspaceUrl + '/assets?after=' + assetCursor.value, { signal: lifetime.signal }); assets.value.push(...page.items); assetCursor.value = page.nextCursor }
  catch (caught) { choicesError.value = failure(caught) }
  finally { choicesLoading.value = false }
}
async function inspectAsset() {
  inspectionRequest?.abort(); inspection.value = null; inspectionError.value = ''; actionDraft.role = 'PUBLIC'
  if (!actionDraft.assetId) return
  const pending = new AbortController(); inspectionRequest = pending; inspecting.value = true
  try { const value = await request<PostgresInspection>(workspaceUrl + '/assets/' + actionDraft.assetId + '/postgresql', { signal: pending.signal }); if (!pending.signal.aborted) inspection.value = value }
  catch (caught) { if (!pending.signal.aborted) inspectionError.value = failure(caught) }
  finally { if (!pending.signal.aborted) inspecting.value = false }
}
function changePgSource() { actionDraft.assetId = ''; inspection.value = null; inspectionError.value = ''; inspectionRequest?.abort(); inspecting.value = false }
async function openSourceForm() {
  if (!sourceDraft.name) sourceDraft.name = 'source-' + randomReference()
  issued.value = null; copyNotice.value = ''; sourceForm.value = true; sourceError.value = ''; await loadChoices() }
async function createSource() {
  if (!owner.value || sourceSaving.value || !isSource(sourceDraft.name) || !isTeamReference(sourceDraft.ownerTeam)) return
  sourceSaving.value = true; sourceError.value = ''; issued.value = null
  try {
    const result = await request<{source: OperationsSource; token: string}>(base + '/sources', { method: 'POST', body: JSON.stringify({ name: sourceDraft.name.trim(), kind: sourceDraft.kind, ownerTeam: sourceDraft.ownerTeam.trim(), ...(sourceDraft.kind === 'postgres_control' ? { jobId: Number(sourceDraft.jobId) } : {}) }) })
    issued.value = result; sourceForm.value = false; sourceDraft.name = ''; sourceDraft.ownerTeam = ''; sourceDraft.jobId = ''
    await load(); selectTab('sources')
  } catch (caught) { sourceError.value = failure(caught) }
  finally { sourceSaving.value = false }
}
async function copyToken() {
  if (!issued.value) return
  try { await navigator.clipboard.writeText(issued.value.token); copyNotice.value = '令牌已复制。请存入来源侧的秘密管理工具。' }
  catch { tokenInput.value?.select(); copyNotice.value = '令牌已选中，可使用系统复制快捷键。' }
}
async function revokeSource() {
  if (!owner.value || !revokeTarget.value || revoking.value) return
  revoking.value = true; revokeError.value = ''
  try { await request(base + '/sources/' + revokeTarget.value.id, { method: 'DELETE' }); issued.value = null; revokeTarget.value = null; notice.value = '来源令牌已撤销。'; await load() }
  catch (caught) { revokeError.value = failure(caught) }
  finally { revoking.value = false }
}
async function openActionForm() {
  actionForm.value = true
  actionError.value = ''
  await nextTick()
  actionHeading.value?.focus()
  await loadChoices()
}
async function closeActionForm() {
  actionForm.value = false
  await nextTick()
  actionTrigger.value?.focus()
}
async function createAction() {
  if (!editor.value || actionSaving.value || !Object.hasOwn(controlReasons,actionDraft.reason)) return
  actionError.value = ''
  const input: ControlActionInput = { kind: actionDraft.kind, reason: actionDraft.reason.trim(), durationMinutes: actionDraft.durationMinutes }
  if (actionDraft.checkId) input.checkId = Number(actionDraft.checkId)
  if (input.kind === 'block_api') {
    const route = selectableRoutes.value.find(item => JSON.stringify([item.method, item.route]) === actionDraft.route)
    if (!route) { actionError.value = '请选择该来源实际观测到的方法和路由。'; return }
    Object.assign(input, { runtimeSourceId: Number(actionDraft.runtimeSourceId), method: route.method, route: route.route })
  } else {
    if (!validInspection.value || !validRevokeRole.value) { actionError.value = '请选择范围内已采集到的直接表级 SELECT 授权。'; return }
    Object.assign(input, { operationsSourceId: Number(actionDraft.operationsSourceId), assetId: Number(actionDraft.assetId), role: actionDraft.role })
  }
  actionSaving.value = true
  try { const result = await request<ControlAction>(base + '/controls', { method: 'POST', body: JSON.stringify(input) }); actionForm.value = false; actionDraft.reason = ''; notice.value = `处置申请 #${result.id} 已创建，等待符合独立性要求的账号审批。`; await load(); selectTab('controls'); await loadDetail(result.id) }
  catch (caught) { actionError.value = failure(caught) }
  finally { actionSaving.value = false }
}
async function loadDetail(id: number, focus = true) {
  detailRequest?.abort(); const pending = new AbortController(); detailRequest = pending
  if (selected.value?.id !== id) selected.value = null
  detailLoading.value = true; detailError.value = ''; rollbackForm.value = false; rollbackReason.value = ''
  try { const value = await request<ControlAction>(base + '/controls/' + id, { signal: pending.signal }); if (!pending.signal.aborted) { selected.value = value; detailConflict.value = false; if (focus) { await nextTick(); detailHeading.value?.focus({ preventScroll: true }); detailHeading.value?.scrollIntoView({ block: 'nearest' }) } } }
  catch (caught) { if (!pending.signal.aborted) detailError.value = failure(caught) }
  finally { if (!pending.signal.aborted) detailLoading.value = false }
}
async function act(kind: 'approve' | 'rollback') {
  if (kind === 'rollback' && !Object.hasOwn(controlReasons,rollbackReason.value)) return
  if (!selected.value || detailBusy.value || detailConflict.value || (kind === 'approve' ? !canApprove.value : !canRollback.value)) return
  detailBusy.value = true; detailError.value = ''
  try {
    const id = selected.value.id
    await request(base + '/controls/' + id + '/' + kind, { method: 'POST', body: JSON.stringify({ revision: selected.value.revision, ...(kind === 'rollback' ? { reason: rollbackReason.value.trim() } : {}) }) })
    notice.value = kind === 'approve' ? '审批已登记，等待来源执行与回执。' : '回滚申请已登记，等待来源执行与回执。'
    await Promise.all([load(), loadDetail(id, false)])
  } catch (caught) { detailConflict.value = caught instanceof ApiError && caught.status === 409; detailError.value = detailConflict.value ? '处置版本已变化，请刷新详情后重试。' : failure(caught) }
  finally { detailBusy.value = false }
}
onMounted(() => { void load(); if (props.controlId && /^\d+$/.test(props.controlId)) void loadDetail(Number(props.controlId), false) })
onBeforeUnmount(() => { lifetime.abort(); inspectionRequest?.abort(); detailRequest?.abort(); eventsRequest?.abort(); controlsRequest?.abort(); deliveryTargetsRequest?.abort(); issued.value = null })
</script>

<template>
  <div class="operations-view">
    <header class="operations-header">
      <div>
        <h1>事件与处置</h1>
        <p>追踪来源告警、处置审批与实际执行回执。</p>
      </div>
      <div class="operations-header-actions">
        <button class="button button-secondary" type="button" :disabled="loading" @click="load">
          <Icon name="automation"/>{{ loading ? '刷新中…' : '刷新数据' }}
        </button>
        <button v-if="editor && tab === 'controls'" ref="actionTrigger" class="button button-primary" type="button"
                :aria-expanded="actionForm" :aria-controls="actionForm ? 'operations-control-form' : undefined" @click="openActionForm">
          <Icon name="plus"/>申请处置
        </button>
      </div>
    </header>
    <nav class="workspace-tabs operations-view-nav" aria-label="事件与处置视图">
      <a v-for="item in operationViews" :key="item.id" :href="tabHref(item.id)" :aria-current="tab === item.id ? 'page' : undefined">{{ item.label }}</a>
    </nav>
    <p v-if="notice" class="message message-success" role="status">{{ notice }}</p>
    <template v-for="(message, key) in errors" :key="key"><p v-if="message" class="message message-error" role="alert">{{ message }} 可刷新数据重试。</p></template>

    <div v-if="tab === 'controls' && actionForm && editor" class="operations-form-workbench"><section id="operations-control-form" class="panel" aria-labelledby="operations-control-title"><div class="panel-heading"><div><h2 id="operations-control-title" ref="actionHeading" tabindex="-1">申请受控处置</h2><p>目标从已采集范围推导；审批与执行分离，执行成功不代表检查复核通过。</p></div><button class="button button-secondary" type="button" :disabled="actionSaving" @click="closeActionForm">收起</button></div><form class="operations-form" @submit.prevent="createAction"><p v-if="choicesError || actionError" class="message message-error operations-full" role="alert">{{ actionError || choicesError }}</p><div class="field"><label for="operations-kind">处置类型</label><select id="operations-kind" v-model="actionDraft.kind"><option v-for="(label, key) in controlKindLabels" :key="key" :value="key">{{ label }}</option></select></div>
      <template v-if="actionDraft.kind === 'block_api'"><div class="field"><label for="operations-runtime-source">独立 Agent / 网关来源</label><select id="operations-runtime-source" v-model="actionDraft.runtimeSourceId" required :disabled="choicesLoading" @change="actionDraft.route = ''"><option value="">请选择未撤销的来源</option><option v-for="source in gatewaySources" :key="source.id" :value="String(source.id)">{{ source.name }} · {{ source.service }}</option></select></div><div class="field operations-full"><label for="operations-route">已观测接口</label><select id="operations-route" v-model="actionDraft.route" required :disabled="!actionDraft.runtimeSourceId"><option value="">请选择实际方法与路由</option><option v-for="route in selectableRoutes" :key="JSON.stringify([route.method, route.route])" :value="JSON.stringify([route.method, route.route])">{{ route.method }} {{ route.route }}</option></select><p class="field-hint">仅具备处置指令领取能力的独立 Agent 会执行阻断并回执；仅上报网关日志不代表能执行。</p><a class="table-link" :href="home + '/api-security/runtime'">管理运行时来源</a></div></template>
      <template v-else><div class="field"><label for="operations-pg-source">PostgreSQL 执行来源</label><select id="operations-pg-source" v-model="actionDraft.operationsSourceId" required @change="changePgSource"><option value="">请选择已绑定采集任务的来源</option><option v-for="source in pgSources" :key="source.id" :value="String(source.id)">{{ source.name }} · {{ source.scope.database }}</option></select></div><div class="field"><label for="operations-pg-asset">范围内数据库表</label><select id="operations-pg-asset" v-model="actionDraft.assetId" required :disabled="!selectedPgSource" @change="inspectAsset"><option value="">请选择已采集资产</option><option v-for="asset in pgAssets" :key="asset.id" :value="String(asset.id)">{{ asset.name }}</option></select><button v-if="assetCursor !== null" type="button" class="button button-secondary" :disabled="choicesLoading" @click="moreAssets">加载更多资产</button></div><div class="field"><label for="operations-pg-role">授权角色</label><select id="operations-pg-role" v-model="actionDraft.role" required><option v-for="role in roleOptions" :key="role" :value="role">{{ role }}</option></select><p class="field-hint">仅支持已直接授予且不含 GRANT OPTION 的表级 SELECT；列级或间接授权需另行核对。</p></div><p v-if="inspecting" class="field-hint operations-full" role="status">正在读取当前范围与授权快照…</p><p v-if="inspectionError" class="message message-error operations-full" role="alert">{{ inspectionError }}</p><p v-if="inspection" class="operations-scope operations-full">后端依据来源范围及当前采集结果定位目标：{{ selectedPgSource?.scope.host }}:{{ selectedPgSource?.scope.port }} / {{ selectedPgSource?.scope.database }} / {{ inspection.table.schema }}.{{ inspection.table.name }}。浏览器不提交自定义主机、库名、schema 或表名。</p></template>
      <div class="field"><label for="operations-duration">有效期（分钟）</label><input id="operations-duration" v-model.number="actionDraft.durationMinutes" type="number" min="1" max="1440" step="1" required><p class="field-hint">1–1440 分钟。到期后请核对来源的回滚回执。</p></div><div class="field"><label for="operations-check">关联安全检查编号（可选）</label><input id="operations-check" v-model="actionDraft.checkId" type="number" min="1" step="1"></div><div class="field operations-full"><label for="operations-reason">处置原因</label><select id="operations-reason" v-model="actionDraft.reason" required>
        <option value="" disabled>选择处置原因</option>
        <option v-for="(description,key) in controlReasons" :key="key" :value="key">{{ description }}</option>
      </select></div><div class="form-actions operations-full"><button class="button button-primary" type="submit" :disabled="actionSaving || choicesLoading || inspecting || (actionDraft.kind === 'revoke_select' && (!validInspection || !validRevokeRole))">{{ actionSaving ? '提交中…' : '提交独立审批' }}</button><button type="button" class="button button-secondary" :disabled="actionSaving" @click="closeActionForm">取消</button></div></form></section>

    <aside class="context-rail"><section class="panel"><div class="panel-heading"><h2>审批范围</h2></div><div class="operations-body"><ol class="operations-steps"><li>选择动作</li><li>限定实际目标</li><li>独立审批</li></ol><dl class="operations-scope-summary"><div><dt>动作</dt><dd>{{ controlKindLabels[actionDraft.kind] }}</dd></div><div><dt>来源</dt><dd>{{ actionDraft.kind === 'block_api' ? (gatewaySources.find(source => String(source.id) === actionDraft.runtimeSourceId)?.name || '待选择') : (selectedPgSource?.name || '待选择') }}</dd></div><div><dt>目标依据</dt><dd>{{ actionDraft.kind === 'block_api' ? '已观测方法与路由模板' : '当前采集的直接表级授权' }}</dd></div><div><dt>执行授权窗口</dt><dd>{{ actionDraft.durationMinutes }} 分钟</dd></div></dl><p>申请人及证据贡献者须回避审批。来源执行回执、新来源复测与独立通过分别留档。</p><p v-if="actionDraft.kind === 'revoke_select'">执行窗口到期不会自动恢复已撤销的 SELECT，恢复须显式申请回滚。</p></div></section></aside></div>
    <template v-if="tab === 'overview'">
      <section class="panel" aria-labelledby="operations-overview-title">
        <div class="panel-heading">
          <div>
            <h2 id="operations-overview-title">运营概况</h2>
            <p v-if="overview">最近 {{ overview.windowDays }} 天 · 更新于 {{ formatDate(overview.generatedAt) }}</p>
          </div>
        </div>
        <p v-if="!overview" class="empty-state" role="status">{{ loading ? '正在汇总安全事件与处置记录…' : '暂未取得运营概况，可刷新重试。' }}</p>
        <template v-else>
          <dl class="operations-metrics">
            <div class="glass-spotlight" data-tone="blue">
              <dt><span class="ops-metric-icon"><Icon name="shield"/></span><span>安全事件</span></dt>
              <dd>{{ animEvents }}</dd>
            </div>
            <div class="glass-spotlight" data-tone="teal">
              <dt>
                <span class="ops-metric-icon"><Icon name="checks"/></span>
                <button class="operations-metric-link" type="button" @click="openUnresolvedEvents">未闭环事件<Icon name="chevron"/></button>
              </dt>
              <dd>{{ animOpenEvents }}</dd>
            </div>
            <div class="glass-spotlight" data-tone="amber" :data-elevated="overview.counts.pendingApprovals > 0 ? 'warn' : undefined">
              <dt>
                <span class="ops-metric-icon"><Icon name="audit"/></span>
                <button class="operations-metric-link" type="button" @click="openPendingApprovals">待独立审批<Icon name="chevron"/></button>
              </dt>
              <dd>{{ animPendingApprovals }}</dd>
            </div>
            <div class="glass-spotlight" data-tone="alert" :data-elevated="overview.counts.overdueRisks > 0 ? 'bad' : undefined">
              <dt><span class="ops-metric-icon"><Icon name="warning"/></span><span>逾期风险</span></dt>
              <dd>{{ animOverdueRisks }}</dd>
            </div>
          </dl>
          <p class="operations-summary-line">{{ (overview.counts?.sources ?? 0).toLocaleString('zh-CN') }} 个配置来源 · {{ (overview.counts?.controls ?? 0).toLocaleString('zh-CN') }} 项处置动作 · {{ (overview.counts?.appliedControls ?? 0).toLocaleString('zh-CN') }} 项来源执行成功回执</p>
        </template>
      </section>
      <div v-if="overview" class="operations-columns">
        <section class="panel" aria-labelledby="operations-trend-title">
          <div class="panel-heading"><h2 id="operations-trend-title">近 7 日事件与复核</h2></div>
          <div class="operations-trend-legend"><span>安全事件</span><span>复核完成</span></div>
          <ul v-if="recentTrend.length" class="operations-trend">
            <li v-for="(point, idx) in recentTrend" :key="point.day" :style="{ '--bar-delay': `${idx * 34}ms` }">
              <time :datetime="point.day">{{ point.day.slice(5) }}</time>
              <span><span class="operations-trend-bar" :style="{ height: point.events / trendMax * 100 + '%' }" aria-hidden="true"/><b>{{ (point.events ?? 0).toLocaleString('zh-CN') }}<span class="visually-hidden"> 个安全事件</span></b></span>
              <span><span class="operations-trend-bar operations-trend-bar-verified" :style="{ height: point.verified / trendMax * 100 + '%' }" aria-hidden="true"/><b>{{ (point.verified ?? 0).toLocaleString('zh-CN') }}<span class="visually-hidden"> 项复核完成</span></b></span>
            </li>
          </ul>
          <p v-else class="empty-state">当前窗口暂无趋势记录。</p>
        </section>
        <section class="panel" aria-labelledby="operations-team-title">
          <div class="panel-heading"><h2 id="operations-team-title">责任团队</h2></div>
          <div v-if="overview.teams?.length" class="table-scroll" tabindex="0" role="region" aria-label="处置团队明细表">
            <table class="data-table operations-team-table">
              <thead><tr><th scope="col">团队</th><th scope="col" class="table-number">资产</th><th scope="col" class="table-number">检查</th><th scope="col" class="table-number">未闭环</th><th scope="col" class="table-number">逾期</th></tr></thead>
              <tbody>
                <tr v-for="team in overview.teams" :key="team.name">
                  <th scope="row">
                    <ResultReference v-if="team.name?.startsWith('team-')" :value="team.name" label="责任团队" />
                    <template v-else>{{ teamLabel(team.name) || '责任团队待确认' }}</template>
                  </th>
                  <td class="table-number">{{ (team.assets ?? 0).toLocaleString('zh-CN') }}</td>
                  <td class="table-number">{{ (team.checks ?? 0).toLocaleString('zh-CN') }}</td>
                  <td class="table-number">{{ (team.openChecks ?? 0).toLocaleString('zh-CN') }}</td>
                  <td class="table-number">{{ (team.overdue ?? 0).toLocaleString('zh-CN') }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <p v-else class="empty-state">暂无责任团队汇总。</p>
        </section>
      </div>
    </template>

    <div v-if="tab === 'events'" class="operations-master-detail">
      <section class="panel" aria-labelledby="operations-events-title" :aria-busy="eventsLoading">
        <div class="panel-heading">
          <div>
            <h2 id="operations-events-title">安全事件</h2>
            <p>按服务端游标实时筛选与分页检索。勾选「仅未闭环」时，后端按未复核检查逐项去重取最新代表信号。</p>
          </div>
          <span class="operations-list-count">第 {{ (eventTrail.length + 1).toLocaleString('zh-CN') }} 页 · 本页 {{ events.length.toLocaleString('zh-CN') }} 条</span>
        </div>
        <div class="filter-bar">
          <div v-if="sourceFilter" class="operations-source-chip">
            <span class="badge status-draft">筛选来源 #{{ sourceFilter }}</span>
            <a class="table-link" :href="modeHref('operations?tab=events')">查看全部来源</a>
          </div>
          <div class="field">
            <label for="operations-event-category">类别</label>
            <select id="operations-event-category" v-model="eventCategory" :disabled="eventsLoading" @change="loadEvents('', 'reset')">
              <option value="">全部类别</option>
              <option v-for="(label, key) in securityEventCategoryLabels" :key="key" :value="key">{{ label }}</option>
            </select>
          </div>
          <div class="field">
            <label for="operations-event-severity">风险等级</label>
            <select id="operations-event-severity" v-model="eventSeverity" :disabled="eventsLoading" @change="loadEvents('', 'reset')">
              <option value="">全部等级</option>
              <option v-for="(label, key) in operationsSeverityLabels" :key="key" :value="key">{{ label }}</option>
            </select>
          </div>
          <label class="operations-checkbox">
            <input v-model="eventOpen" type="checkbox" :disabled="eventsLoading" @change="loadEvents('', 'reset')">仅未闭环
          </label>
        </div>
        <div v-if="events.length" class="table-scroll" tabindex="0" role="region" aria-label="安全事件明细表">
          <table class="data-table operations-events-table">
            <thead>
              <tr>
                <th scope="col">信号与来源</th>
                <th scope="col">类别与等级</th>
                <th scope="col">关联对象</th>
                <th scope="col" class="table-number">计数与窗口</th>
                <th scope="col">检查状态</th>
                <th scope="col" class="table-date">观测时间</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="event in events" :key="event.id" :class="{ 'operations-row-selected': selectedEvent?.id === event.id }">
                <th scope="row">
                  <button class="operations-record-select" type="button" :aria-pressed="selectedEvent?.id === event.id" @click="selectedEventId = event.id">{{ securityEventRuleLabel(event.rule || (event as any).title) }}</button>
                  <span class="table-secondary">{{ event.source || '集成来源' }} · {{ securityEventOutcomeLabels[event.outcome] || '来源声明' }}</span>
                  <span class="table-secondary mono">事件 #{{ event.id }} · {{ securityEventReferenceLabel(event.eventId) }}</span>
                </th>
                <td>
                  {{ securityEventCategoryLabels[event.category] || event.category || '安全信号' }}
                  <span class="table-secondary">{{ event.outcome === 'activity' ? '活动审计' : (operationsSeverityLabels[event.severity] || event.severity || '一般') + '风险' }}</span>
                </td>
                <td>
                  {{ event.service || '—' }}
                  <span v-if="event.method" class="table-secondary mono">{{ event.method }} {{ event.route }}</span>
                  <a v-if="event.assetId" class="table-link" :href="home + '/classification/' + event.assetId">资产 #{{ event.assetId }}</a>
                </td>
                <td class="table-number">{{ (event.count ?? 0).toLocaleString('zh-CN') }} 次 / {{ (event.windowSeconds ?? 0).toLocaleString('zh-CN') }} 秒</td>
                <td>
                  <a v-if="event.checkId" class="table-link" :href="home + '/checks/' + event.checkId">检查 #{{ event.checkId }}</a>
                  <span class="table-secondary">{{ eventStatusLabel(event) }}</span>
                </td>
                <td class="table-date">{{ formatDate(event.observedAt) }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-else class="empty-state" :role="errors.events || eventsSessionExpired ? 'alert' : 'status'">{{ eventsLoading ? '正在读取安全事件…' : eventsSessionExpired ? '登录已失效，请重新登录。' : errors.events ? '安全事件加载失败，暂无法确认当前筛选范围是否存在记录。可刷新数据重试。' : '当前筛选范围暂无安全事件。使用集成来源对接现有安全系统，上报规则、窗口计数与范围元数据。' }}</p>
        <PaginationBar
          v-if="events.length || eventTrail.length"
          label="安全事件分页"
          :previous-disabled="eventsLoading || !eventTrail.length"
          :next-disabled="eventsLoading || !eventHasMore"
          @previous="loadEvents(eventTrail.at(-1) || '', 'prev')"
          @next="loadEvents(eventNextCursor, 'next')"
        >
          <strong>第 {{ (eventTrail.length + 1).toLocaleString('zh-CN') }} 页</strong> · 本页 {{ events.length.toLocaleString('zh-CN') }} 条
          <template #size>
            <label class="pagination-size-label">每页
              <select v-model.number="eventLimit" :disabled="eventsLoading" @change="loadEvents('', 'reset')">
                <option :value="25">25</option>
                <option :value="50">50</option>
              </select>条
            </label>
          </template>
        </PaginationBar>
      </section>

      <aside class="context-rail">
        <section class="panel">
          <div class="panel-heading"><h2>来源事件依据</h2></div>
          <div v-if="selectedEvent" class="operations-body">
            <h3>{{ securityEventRuleLabel(selectedEvent.rule || (selectedEvent as any).title) }}</h3>
            <span class="badge" :class="selectedEvent.outcome === 'blocked' ? 'status-danger' : selectedEvent.outcome === 'activity' ? 'status-draft' : 'status-needs_work'">{{ securityEventOutcomeLabels[selectedEvent.outcome] || '来源声明' }}</span>
            <dl class="operations-scope-summary">
              <div><dt>来源</dt><dd>{{ selectedEvent.source || '集成来源' }}<template v-if="selectedEvent.sourceId"> · #{{ selectedEvent.sourceId }}</template></dd></div>
              <div><dt>来源引用</dt><dd class="mono">{{ securityEventReferenceLabel(selectedEvent.eventId) }}</dd></div>
              <div><dt>观测范围</dt><dd class="mono">{{ selectedEvent.method || '—' }} {{ selectedEvent.route || selectedEvent.service || '来源规则范围' }}</dd></div>
              <div><dt>窗口计数</dt><dd>{{ (selectedEvent.count ?? 0).toLocaleString('zh-CN') }} 次 / {{ (selectedEvent.windowSeconds ?? 0).toLocaleString('zh-CN') }} 秒</dd></div>
              <div><dt>实际观测</dt><dd>{{ formatDate(selectedEvent.observedAt) }}</dd></div>
            </dl>
            <p>{{ selectedEvent.checkId ? '这里保留当时来源声明；当前检查状态另行核验。完整安全日志留在来源侧。' : '本条为来源活动审计，未生成风险检查。完整安全日志留在来源侧。' }}</p>
            <ReferWork :key="selectedEvent.id" :workspace="workspace" kind="event" :id="selectedEvent.id" @session-expired="emit('sessionExpired')" />
            <a v-if="selectedEvent.checkId" class="button button-primary" :href="home + '/checks/' + selectedEvent.checkId">查看检查 #{{ selectedEvent.checkId }}</a>

            <section v-if="editor" class="ops-delivery-card glass-spotlight" aria-label="推送安全事件至下游接收方">
              <div class="ops-delivery-head">
                <strong>推送至下游接收方</strong>
                <a class="table-link" :href="modeHref('capabilities?tab=delivery')">全部回执</a>
              </div>
              <div v-if="deliveryTargetsView.kind === 'error'" class="ops-delivery-alert" role="alert">
                <p class="message message-error">交付目标加载失败：{{ deliveryTargetsState.error }}</p>
                <button class="button button-secondary" type="button" @click="loadDeliveryTargets">重试加载</button>
              </div>
              <p v-else-if="deliveryTargetsView.kind === 'session_expired'" class="message message-error" role="alert">登录已失效，请重新登录。</p>
              <p v-else-if="deliveryTargetsView.kind === 'loading'" class="field-hint" role="status">正在读取已启用的交付目标…</p>
              <template v-else-if="deliveryTargetsView.kind === 'ready'">
                <div v-if="deliveryTargetsView.staleError" class="ops-delivery-alert" role="alert">
                  <p class="message message-error">刷新交付目标失败：{{ deliveryTargetsView.staleError }} 当前显示上次加载结果。</p>
                  <button class="button button-secondary" type="button" @click="loadDeliveryTargets">重试加载</button>
                </div>
                <div class="field">
                  <label for="ops-event-delivery-target">目标接收方</label>
                  <select id="ops-event-delivery-target" v-model="deliveryTargetId">
                    <option value="">请选择已启用接收目标</option>
                    <option v-for="target in enabledDeliveryTargets" :key="target.id" :value="String(target.id)">{{ target.name }}</option>
                  </select>
                </div>
                <button class="button button-secondary" type="button" :disabled="currentDeliveryView.busy || !selectedEnabledDeliveryTarget" @click="dispatchSelectedEvent">
                  <Icon name="integrations" />{{ currentDeliveryView.busy ? '提交交付中…' : '推送此事件 / 重试' }}
                </button>
                <p v-if="currentDeliveryView.error" class="message message-error" role="alert">{{ currentDeliveryView.error }}</p>
                <div v-if="currentDeliveryView.receipt" class="ops-delivery-receipt" role="status">
                  <div class="ops-delivery-head">
                    <span class="mono">任务 #{{ currentDeliveryView.receipt.receipt.id }}</span>
                    <span class="badge" :class="currentDeliveryView.receipt.receipt.status === 'accepted' ? 'status-verified' : currentDeliveryView.receipt.receipt.status === 'failed' ? 'status-critical' : 'status-in_review'">
                      {{ deliveryStatusLabels[currentDeliveryView.receipt.receipt.status] || currentDeliveryView.receipt.receipt.status }}
                    </span>
                  </div>
                  <small>事件 #{{ currentDeliveryView.receipt.eventId }} · {{ currentDeliveryView.receipt.targetName }}</small>
                  <small class="mono">摘要 {{ currentDeliveryView.receipt.receipt.payloadDigest }}</small>
                </div>
              </template>
              <p v-else class="field-hint">尚未配置已启用的交付目标。<a class="table-link" :href="modeHref('capabilities?tab=delivery')">前往配置 Webhook / SIEM 目标</a></p>
            </section>
          </div>
          <p v-else class="empty-state">选择事件查看来源、范围与记录引用。</p>
        </section>
      </aside>
    </div>

    <div v-if="tab === 'controls' && !actionForm" class="operations-master-detail operations-controls-workspace" :class="{ 'has-detail': selected || detailLoading || detailError }">
      <section class="panel" aria-labelledby="operations-actions-title" :aria-busy="controlsLoading">
        <div class="panel-heading">
          <div>
            <h2 id="operations-actions-title">处置动作</h2>
            <p>审批、执行回执和复核记录均可按处置追踪，支持服务端游标分页。</p>
          </div>
          <a class="table-link" :href="modeHref('checks')">复测与独立复核<Icon name="chevron"/></a>
        </div>
        <div class="filter-bar">
          <label class="field" for="operations-status">动作状态
            <select id="operations-status" v-model="controlStatus" :disabled="controlsLoading" @change="loadControls('', 'reset')">
              <option value="">全部状态</option>
              <option v-for="(label, key) in controlStatusLabels" :key="key" :value="key">{{ label }}</option>
            </select>
          </label>
          <span class="operations-list-count">第 {{ (controlTrail.length + 1).toLocaleString('zh-CN') }} 页 · 本页 {{ controls.length.toLocaleString('zh-CN') }} 项</span>
        </div>
        <div v-if="controls.length" class="table-scroll" tabindex="0" role="region" aria-label="处置操作明细表">
          <table class="data-table operations-controls-table">
            <thead>
              <tr>
                <th scope="col">动作与目标</th>
                <th scope="col">申请与审批</th>
                <th scope="col">状态</th>
                <th scope="col" class="table-date">有效期</th>
                <th scope="col" class="table-actions">操作</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="action in controls" :key="action.id" :class="{ 'is-selected': selected?.id === action.id }">
                <th scope="row">
                  <span class="mono">#{{ action.id }}</span> · {{ controlKindLabels[action.kind] || action.kind || '受控处置' }}
                  <span class="table-secondary mono">{{ action.kind === 'block_api' ? [action.spec?.method, action.spec?.route].filter(Boolean).join(' ') : [action.spec?.database, action.spec?.schema, action.spec?.table].filter(Boolean).join('.') }}</span>
                </th>
                <td>
                  {{ action.actor || '—' }}
                  <span class="table-secondary">{{ action.approvedBy ? '独立审批：' + action.approvedBy : '尚未审批' }}</span>
                </td>
                <td>
                  <span class="badge" :class="action.status === 'failed' ? 'status-critical' : ['applied', 'rolled_back'].includes(action.status) ? 'status-verified' : ['proposed', 'approved', 'rollback_requested'].includes(action.status) ? 'status-in_review' : 'status-draft'">{{ controlStatusLabels[action.status] || action.status || '待核对' }}</span>
                </td>
                <td class="table-date">{{ formatDate(action.expiresAt) }}</td>
                <td class="table-actions"><button type="button" class="button button-secondary" :disabled="detailBusy" @click="loadDetail(action.id)">详情与回执</button></td>
              </tr>
            </tbody>
          </table>
        </div>
        <p v-else class="empty-state">{{ controlsLoading ? '正在读取处置动作…' : '当前筛选范围暂无处置动作。申请后，由符合独立性要求的账号审批，再等待来源领取并回执。' }}</p>
        <PaginationBar
          v-if="controls.length || controlTrail.length"
          label="处置动作分页"
          :previous-disabled="controlsLoading || !controlTrail.length"
          :next-disabled="controlsLoading || !controlHasMore"
          @previous="loadControls(controlTrail.at(-1) || '', 'prev')"
          @next="loadControls(controlNextCursor, 'next')"
        >
          <strong>第 {{ (controlTrail.length + 1).toLocaleString('zh-CN') }} 页</strong> · 本页 {{ controls.length.toLocaleString('zh-CN') }} 项
          <template #size>
            <label class="pagination-size-label">每页
              <select v-model.number="controlLimit" :disabled="controlsLoading" @change="loadControls('', 'reset')">
                <option :value="25">25</option>
                <option :value="50">50</option>
              </select>项
            </label>
          </template>
        </PaginationBar>
      </section>
      <aside v-if="selected || detailLoading || detailError" class="operations-control-context">
        <p v-if="detailError" class="message message-error" role="alert">
          {{ detailError }}
          <button v-if="selected" type="button" class="button button-secondary" @click="loadDetail(selected.id, false)">刷新详情</button>
        </p>
        <p v-if="detailLoading && !selected" class="message" role="status">正在读取处置详情…</p>
        <section v-if="selected" class="panel operations-control-detail" aria-labelledby="operations-detail-title" :aria-busy="detailLoading">
          <div class="panel-heading">
            <div>
              <h2 id="operations-detail-title" ref="detailHeading" tabindex="-1">处置 #{{ selected.id }} · {{ controlKindLabels[selected.kind] || selected.kind || '受控处置' }}</h2>
              <p>{{ controlStatusLabels[selected.status] || selected.status || '待核对' }} · 版本 {{ selected.revision }}</p>
            </div>
            <button type="button" class="button button-secondary" :disabled="detailBusy || detailLoading" @click="loadDetail(selected.id, false)">刷新详情</button>
          </div>
          <nav class="operations-control-detail-tabs" aria-label="处置详情">
            <button v-for="item in detailTabs" :key="item.id" type="button" :aria-pressed="detailTab === item.id" @click="detailTab = item.id">{{ item.label }}</button>
          </nav>
          <dl v-if="detailTab === 'scope'" class="detail-list">
            <div><dt>处置目标</dt><dd class="mono">{{ selected.kind === 'block_api' ? (selected.spec?.service || '—') + ' / ' + [selected.spec?.method, selected.spec?.route].filter(Boolean).join(' ') : (selected.spec?.host || '—') + ':' + (selected.spec?.port ?? '') + ' / ' + [selected.spec?.database, selected.spec?.schema, selected.spec?.table].filter(Boolean).join('.') }}</dd></div>
            <div><dt>作用范围</dt><dd>{{ selected.kind === 'block_api' ? '运行时来源 #' + selected.runtimeSourceId : '执行来源 #' + selected.operationsSourceId + ' · 角色 ' + (selected.spec?.role || '—') }}</dd></div>
            <div><dt>申请原因</dt><dd>{{ selected.reason }}</dd></div>
            <div><dt>有效期至</dt><dd>{{ formatDate(selected.expiresAt) }}</dd></div>
            <div v-if="selected.assetId"><dt>关联资产</dt><dd><a :href="home + '/classification/' + selected.assetId">资产 #{{ selected.assetId }}</a></dd></div>
            <div v-if="selected.checkId"><dt>关联安全检查</dt><dd><a :href="home + '/checks/' + selected.checkId">检查 #{{ selected.checkId }}</a></dd></div>
          </dl>
          <template v-else-if="detailTab === 'approval'">
            <dl class="detail-list">
              <div><dt>申请人</dt><dd>{{ selected.actor }}</dd></div>
              <div><dt>独立审批人</dt><dd>{{ selected.approvedBy || '待审批' }}</dd></div>
            </dl>
            <div v-if="selected.status === 'proposed'" class="operations-detail-actions">
              <p>审批须由具备相应权限且未参与申请与取证的账号完成。</p>
              <button v-if="canApprove" class="button button-primary" type="button" :disabled="detailBusy || detailLoading" @click="act('approve')">{{ detailBusy ? '登记中…' : '独立审批此动作' }}</button>
              <p v-else-if="selected.actor === username">当前账号是申请人，请由符合独立性要求的账号审批。</p>
            </div>
          </template>
          <template v-else>
            <div class="operations-receipt">
              <h3>来源执行回执</h3>
              <template v-if="selected.result">
                <p>{{ selected.result.phase === 'rollback' ? '回滚阶段' : '执行阶段' }} · {{ selected.result.success ? '来源报告成功' : '来源报告失败' }} · {{ controlResultLabel(selected.result.code) }}</p>
                <p v-if="selected.result.hadSelect !== undefined">执行前直接 SELECT：{{ selected.result.hadSelect ? '有' : '无' }}；执行后直接 SELECT：{{ selected.result.hasSelect === undefined ? '未返回' : selected.result.hasSelect ? '有' : '无' }}</p>
                <time :datetime="selected.result.observedAt">{{ formatDate(selected.result.observedAt) }}</time>
              </template>
              <p v-else>尚未收到来源回执。</p>
              <a v-if="selected.checkId" class="table-link" :href="home + '/checks/' + selected.checkId">核对关联检查的复测与复核</a>
            </div>
            <div v-if="canRollback" class="operations-detail-actions">
              <button v-if="!rollbackForm" class="button button-secondary" type="button" :disabled="detailBusy || detailLoading" @click="rollbackForm = true">申请回滚</button>
              <form v-else @submit.prevent="act('rollback')">
                <div class="field"><label for="operations-rollback-reason">回滚原因</label><select id="operations-rollback-reason" v-model="rollbackReason" required>
                  <option value="" disabled>选择回滚原因</option>
                  <option v-for="(description,key) in controlReasons" :key="key" :value="key">{{ description }}</option>
                </select></div>
                <div class="form-actions">
                  <button class="button button-secondary" type="button" :disabled="detailBusy" @click="rollbackForm = false">取消</button>
                  <button class="button button-primary" type="submit" :disabled="detailBusy">{{ detailBusy ? '登记中…' : '提交回滚申请' }}</button>
                </div>
              </form>
            </div>
          </template>
          <details class="operations-record-history">
            <summary>来源回执（{{ selected.receipts?.length ?? 0 }}）</summary>
            <ol v-if="selected.receipts?.length" class="timeline">
              <li v-for="entry in selected.receipts" :key="entry.revision">
                <b>v{{ entry.revision }} · {{ entry.result.phase === 'rollback' ? '回滚' : '执行' }} · {{ controlResultLabel(entry.result.code) }}</b>
                <p>来源发生于 {{ formatDate(entry.result.observedAt) }}，平台接收于 {{ formatDate(entry.receivedAt) }}</p>
                <code style="overflow-wrap:anywhere">{{ entry.digest }}</code>
              </li>
            </ol>
            <p v-else>暂无逐次回执。旧版本只保留最近结果，无法据此确认更早阶段。</p>
          </details>
          <details>
            <summary>审批与执行记录<template v-if="selected.events?.length">（{{ selected.events.length.toLocaleString('zh-CN') }}）</template></summary>
            <ol v-if="selected.events?.length" class="timeline">
              <li v-for="(entry, index) in selected.events" :key="index">
                <strong>{{ controlEventLabels[entry.action] || entry.action }}</strong>
                <span class="table-secondary">{{ entry.actor }}{{ entry.automated ? ' · 自动记录' : '' }} · {{ formatDate(entry.createdAt) }}</span>
                <p v-if="entry.note">{{ controlEventNote(entry.note, entry.automated) }}</p>
              </li>
            </ol>
            <p v-else class="empty-state">暂无附加执行记录。</p>
          </details>
        </section>
      </aside>
    </div>

    <template v-if="tab === 'sources'">
      <div class="operations-source-layout"><section class="panel" aria-labelledby="operations-sources-title"><div class="panel-heading"><div><h2 id="operations-sources-title">集成来源</h2><p>令牌仅在创建时显示一次；执行器的数据库凭据保留在来源侧。</p></div><button v-if="owner" type="button" class="button button-primary" :aria-expanded="sourceForm" aria-controls="operations-source-form" @click="openSourceForm">新增来源</button></div><div v-if="sources.length" class="table-scroll" tabindex="0" role="region" aria-label="事件来源明细表"><table class="data-table operations-sources-table"><thead><tr><th scope="col">来源与团队</th><th scope="col">用途与范围</th><th scope="col" class="table-date">最近接收</th><th scope="col">状态</th><th scope="col" class="table-actions">操作</th></tr></thead><tbody><tr v-for="source in sources" :key="source.id"><th scope="row">
          <ResultReference v-if="isSource(source.name)" :value="source.name" label="来源代号" />
          <template v-else>{{ source.name }}</template>
          <span class="table-secondary">
            <ResultReference v-if="source.ownerTeam?.startsWith('team-')" :value="source.ownerTeam" label="责任团队" />
            <template v-else>{{ teamLabel(source.ownerTeam) }}</template>
          </span>
        </th><td>{{ operationsSourceKinds[source.kind] || source.kind }}<a v-if="source.kind === 'aidr'" class="table-link table-secondary" :href="home + '/aidr?tab=sources'">查看 AIDR 来源</a><span v-if="source.scope?.jobId" class="table-secondary mono">采集任务 #{{ source.scope.jobId }} · {{ source.scope.database }} / {{ source.scope.schemas?.join('、') }}</span></td><td class="table-date">{{ source.lastSeen ? formatDate(source.lastSeen) : '尚无记录' }}</td><td><span class="badge" :class="source.revokedAt ? 'status-draft' : 'status-verified'">{{ source.revokedAt ? '已撤销' : '已配置' }}</span></td><td class="table-actions"><button v-if="owner && !source.revokedAt" class="button button-secondary" type="button" @click="revokeTarget = source; revokeError = ''">撤销令牌</button><span v-else class="table-secondary">—</span></td></tr></tbody></table></div><p v-else class="empty-state">尚未接入安全事件或 PostgreSQL 权限执行来源。</p></section>
      <aside class="context-rail">      <section v-if="sourceForm && owner" id="operations-source-form" class="panel" aria-labelledby="operations-source-title"><div class="panel-heading"><h2 id="operations-source-title">新增集成来源</h2></div><form class="operations-form" @submit.prevent="createSource"><p v-if="sourceError || choicesError" class="message message-error operations-full" role="alert">{{ sourceError || choicesError }}</p><div class="field"><label for="operations-source-name">来源代号</label>
        <input id="operations-source-name" v-model.trim="sourceDraft.name" class="mono" maxlength="39" required autocomplete="off"
          spellcheck="false" pattern="source-[a-f0-9]{32}" aria-describedby="operations-name-hint">
        <p id="operations-name-hint" class="field-hint">已生成随机代号。可替换为客户侧的 source- 加 32 位小写十六进制字符。</p></div><div class="field"><label for="operations-source-kind">用途</label><select id="operations-source-kind" v-model="sourceDraft.kind" @change="sourceDraft.jobId = ''"><option v-for="(label, key) in generalSourceKinds" :key="key" :value="key">{{ label }}</option></select></div><TeamReference id="operations-source-team" v-model="sourceDraft.ownerTeam" /><div v-if="sourceDraft.kind === 'postgres_control'" class="field"><label for="operations-source-job">绑定 PostgreSQL 采集任务</label><select id="operations-source-job" v-model="sourceDraft.jobId" required :disabled="choicesLoading"><option value="">请选择已有托管任务</option><option v-for="job in pgJobs" :key="job.id" :value="String(job.id)">#{{ job.id }} · {{ job.source }}</option></select></div><p v-if="selectedPgJob && sourceDraft.kind === 'postgres_control'" class="operations-scope operations-full">绑定范围只读：{{ selectedPgJob.managed?.host }}:{{ selectedPgJob.managed?.port }} / {{ selectedPgJob.managed?.database }} / {{ selectedPgJob.managed?.schemas.join('、') }}。执行器在客户侧提供数据库凭据。</p><div class="form-actions operations-full"><button class="button button-secondary" type="button" :disabled="sourceSaving" @click="sourceForm = false">取消</button><button class="button button-primary" type="submit" :disabled="sourceSaving || choicesLoading">{{ sourceSaving ? '创建中…' : '创建并签发令牌' }}</button></div></form></section>
      <section v-if="issued" class="panel operations-token-panel" aria-labelledby="operations-token-title"><div class="panel-heading"><h2 id="operations-token-title">来源令牌 · 仅显示这一次</h2></div><div class="operations-body"><p>请将令牌存入来源侧的秘密管理工具，再关闭此区域。</p><div class="field"><label for="operations-token">{{ issued.source.name }} 的访问令牌</label><input id="operations-token" ref="tokenInput" class="mono" :value="issued.token" :type="showToken ? 'text' : 'password'" readonly autocomplete="off" spellcheck="false" @focus="tokenInput?.select()"></div><div class="form-actions"><button type="button" class="button button-secondary" @click="showToken = !showToken">{{ showToken ? '遮挡令牌' : '临时显示' }}</button><button type="button" class="button button-secondary" @click="showToken = false; issued = null; copyNotice = ''">我已保存，关闭显示</button><button type="button" class="button button-primary" @click="copyToken">复制令牌</button></div><p v-if="copyNotice" role="status">{{ copyNotice }}</p></div></section>
      <section v-if="revokeTarget" class="panel" aria-labelledby="operations-revoke-title"><div class="panel-heading"><h2 id="operations-revoke-title">撤销 {{ revokeTarget.name }} 的令牌</h2></div><div class="operations-body"><p>撤销后，该来源不能继续上报或领取新的处置指令。已有处置的实际回滚结果仍须核对来源回执。</p><p v-if="revokeError" class="message message-error" role="alert">{{ revokeError }}</p><div class="form-actions"><button type="button" class="button button-secondary" :disabled="revoking" @click="revokeTarget = null">取消</button><button type="button" class="button button-danger" :disabled="revoking" @click="revokeSource">{{ revoking ? '撤销中…' : '确认撤销令牌' }}</button></div></div></section>
      <details class="panel operations-protocol"><summary>接入协议与执行边界</summary><div class="operations-body"><p>安全事件由已授权的来源上报，页面不提供手工构造事件的入口。仅发送规则、范围、窗口计数与观测时间，原始安全日志保留在来源侧。</p><p>接收地址：<code>{{ sourceEndpoint }}</code>。使用 <code>Authorization: Bearer</code> 认证，事件标识用于幂等去重。</p><p>Wazuh / 规范化事件可通过 <code>scarlet-event-bridge</code> 转发，将令牌放在环境变量 <code>SCARLET_OPERATIONS_TOKEN</code>。示例命令从标准输入读取来源数据：</p><pre data-copy-enhanced="true"><code>{{ bridgeCommand }}</code></pre><p>来源上报 <code>observed</code> 表示发现信号；<code>cleared</code> 表示在同一来源的后续窗口未再检出，仍按证据时序完成整改复测与独立复核。</p><p>PostgreSQL 执行来源绑定已配置的采集任务，平台只下发范围内的表级权限动作；执行器在客户侧使用数据库凭据，审批后的指令与回执分别留档。</p></div></details>
      </aside></div>
      <EndpointBulkDeployment v-if="owner" :workspace-slug="workspace.slug" @issued="load" @session-expired="emit('sessionExpired')" />
    </template>
  </div>
</template>

<style scoped>
.operations-view { display: grid; gap: 16px; min-width: 0; }
.operations-header { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 12px 24px; min-width: 0; }
.operations-header > div:first-child { min-width: 0; }
.operations-header-actions, .operations-checkbox { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; flex: none; }
.filter-bar .operations-checkbox { min-height: var(--control-height, 38px); font-size: var(--type-meta); font-weight: 560; color: var(--ink); cursor: pointer; }
.operations-list-count { color: var(--secondary); font-size: var(--type-meta); font-variant-numeric: tabular-nums; }
.operations-source-chip { display: inline-flex; align-items: center; gap: 8px; padding-block: 6px; }
.operations-metric-link { display: inline-flex; align-items: center; gap: 4px; min-height: 36px; padding: 0; border: 0; background: none; color: var(--accent); font: inherit; cursor: pointer; text-align: start; }
.operations-metric-link:hover { text-decoration: underline; }
.operations-controls-workspace:not(.has-detail) { grid-template-columns: minmax(0, 1fr); }
.operations-list-count { color: var(--secondary); font-size: var(--type-meta); }
.operations-control-context { display: grid; gap: 12px; min-width: 0; position: sticky; top: var(--sticky-offset, 76px); max-height: calc(100dvh - var(--sticky-offset, 76px) - 16px); overflow-y: auto; }
.operations-record-history { border-top: 1px solid var(--line); }
.operations-record-history > summary { cursor: pointer; padding: 13px 18px; color: var(--accent); font-size: var(--type-meta); font-weight: 600; transition: background-color 150ms var(--ease-apple); }
.operations-record-history > summary:hover { background: var(--surface-subtle); }
.operations-record-history[open] > summary { border-bottom: 1px solid var(--line); }
.operations-token-panel {
  border-color: color-mix(in srgb, var(--warning) 36%, var(--card-border));
  background:
    linear-gradient(90deg, var(--warning), color-mix(in srgb, var(--accent) 40%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    radial-gradient(ellipse 65% 110% at 0% 0%, color-mix(in srgb, var(--warning) 10%, transparent), transparent 72%),
    var(--surface-solid);
}
.operations-receipt .table-link { display: inline-flex; min-height: 36px; align-items: center; margin-top: 4px; }
.operations-form { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px 18px; padding: 20px; }
.operations-form .field { margin: 0; min-width: 0; }
.operations-form .field label { font-size: var(--type-meta); }
.operations-form .field-hint { font-size: var(--type-caption); }
.operations-full { grid-column: 1 / -1; }
.operations-form .form-actions { margin-top: 4px; justify-content: flex-end; }
.operations-scope { padding: 10px 14px; border-radius: 12px; background: var(--surface-subtle); color: var(--secondary); font-size: var(--type-caption); overflow-wrap: anywhere; }
.operations-summary-line { border-top: 1px solid var(--line); padding: 11px 18px; color: var(--secondary); font-size: var(--type-caption); }
.operations-columns { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 16px; }
.operations-trend-legend { display: flex; flex-wrap: wrap; gap: 14px; padding: 16px 18px 0; color: var(--secondary); font-size: var(--type-caption); }
.operations-trend-legend > span { display: inline-flex; align-items: center; gap: 6px; }
.operations-trend-legend > span::before { content: ''; width: 8px; height: 8px; border-radius: 50%; background: var(--accent); }
.operations-trend-legend > span:last-child::before { background: var(--teal); }
.operations-trend { height: 210px; display: flex; align-items: end; gap: 12px; margin: 0; padding: 30px 18px 54px; list-style: none; }
.operations-trend > li { position: relative; display: flex; align-items: end; gap: 3px; flex: 1; height: 100%; font-size: var(--type-caption); }
.operations-trend > li > time { position: absolute; top: calc(100% + 26px); left: 0; right: 0; text-align: center; line-height: 1.4; color: var(--secondary); }
.operations-trend > li > span { position: relative; min-width: 0; height: 100%; width: 50%; min-height: 0; background: transparent; overflow: visible; }
.operations-trend b { position: absolute; left: 0; right: 0; top: calc(100% + 4px); display: block; padding: 0; font-weight: 500; font-size: var(--type-caption); line-height: 1.4; color: var(--secondary); white-space: nowrap; }
.operations-team-table { min-width: 400px; table-layout: auto; }
.operations-team-table thead th:first-child { width: 36%; min-width: 150px; }
.operations-events-table { min-width: 786px; table-layout: fixed; }
.operations-events-table thead th:nth-child(1) { width: 21%; }
.operations-events-table thead th:nth-child(2) { width: 13%; }
.operations-events-table thead th:nth-child(3) { width: 19%; }
.operations-events-table thead th:nth-child(4) { width: 14%; }
.operations-events-table thead th:nth-child(5) { width: 11%; }
.operations-events-table thead th:nth-child(6) { width: 22%; }
.operations-controls-table { min-width: 720px; table-layout: fixed; }
.operations-controls-table thead th:nth-child(1) { width: 23%; }
.operations-controls-table thead th:nth-child(2) { width: 21%; }
.operations-controls-table thead th:nth-child(3) { width: 20%; }
.operations-controls-table thead th:nth-child(4) { width: 19%; }
.operations-controls-table thead th:nth-child(5) { width: 17%; }
.operations-sources-table { min-width: 720px; table-layout: fixed; }
.operations-sources-table thead th:nth-child(2) { width: 24%; }
.operations-sources-table thead th:nth-child(3) { width: 24%; }
.operations-sources-table thead th:nth-child(4) { width: 13%; }
.operations-sources-table thead th:nth-child(5) { width: 128px; }
.operations-view .data-table :is(th, td) { overflow-wrap: anywhere; vertical-align: top; }
.operations-receipt { padding: 16px 18px; border-top: 1px solid var(--line); background: var(--surface-subtle); }
.operations-receipt h3 { font-size: 13.5px; }
.operations-receipt p, .operations-receipt time { display: block; margin-top: 6px; font-size: var(--type-caption); color: var(--secondary); }
.operations-detail-actions { display: grid; justify-items: start; gap: 12px; padding: 16px 18px; border-top: 1px solid var(--line); }
.operations-detail-actions > p { max-width: 65ch; font-size: var(--type-caption); color: var(--secondary); }
.operations-detail-actions > form { width: min(100%, 40rem); }
.operations-body { display: grid; gap: 12px; padding: 18px; font-size: var(--type-meta); line-height: 1.7; }
.operations-body h3 { font-size: var(--type-card-title); }
.operations-body .button { justify-self: start; }
.operations-body .form-actions { margin-top: 0; }
.operations-body pre { max-width: 100%; overflow: auto; margin: 0; padding: 12px; border: 1px solid var(--line); border-radius: 12px; background: var(--surface-subtle); font-size: var(--type-caption); }
.operations-protocol > summary { cursor: pointer; padding: 14px 18px; color: var(--accent); font-weight: 650; font-size: var(--type-meta); transition: background-color 150ms var(--ease-apple); }
.operations-protocol > summary:hover { background: var(--surface-subtle); }
.operations-protocol[open] > summary { border-bottom: 1px solid var(--line); }
.operations-protocol code { white-space: pre-wrap; overflow-wrap: anywhere; }
.operations-master-detail { display: grid; grid-template-columns: minmax(0, 1fr) 310px; gap: 16px; align-items: start; min-width: 0; }
.operations-master-detail > section, .operations-master-detail > aside { min-width: 0; }
.operations-master-detail > .context-rail, .operations-source-layout > .context-rail, .operations-form-workbench > .context-rail { position: sticky; top: var(--sticky-offset, 76px); max-height: calc(100dvh - var(--sticky-offset, 76px) - 16px); overflow-y: auto; }
.operations-master-detail:not(.has-detail):has(.operations-controls-table) { grid-template-columns: minmax(0, 1fr); }
.operations-record-select { padding: 0; border: 0; background: none; color: var(--ink); font-size: var(--type-meta); font-weight: 650; cursor: pointer; text-align: left; transition: color 150ms var(--ease-apple); }
.operations-record-select:hover { color: var(--accent); text-decoration: underline; }
.operations-row-selected { background: var(--accent-soft); }
.operations-row-selected > th { box-shadow: inset 3px 0 var(--accent); }
.operations-scope-summary { margin: 0; }
.operations-scope-summary > div { display: grid; grid-template-columns: 80px minmax(0, 1fr); gap: 10px; padding: 10px 0; border-bottom: 1px solid var(--line); font-size: var(--type-caption); }
.operations-scope-summary > div:last-child { border-bottom: 0; }
.operations-scope-summary dt { color: var(--secondary); }
.operations-scope-summary dd { margin: 0; overflow-wrap: anywhere; }
.operations-control-detail > .panel-heading { align-items: flex-start; flex-wrap: wrap; }
.operations-control-detail-tabs { margin: 12px 16px 0; }
.operations-control-detail .detail-list { display: grid; grid-template-columns: minmax(0, 1fr); gap: 0; padding: 6px 18px; }
.operations-control-detail .detail-list > div { padding: 10px 0; border-bottom: 1px solid var(--line); }
.operations-control-detail .detail-list dt { font-size: var(--type-caption); }
.operations-control-detail .detail-list dd { font-size: var(--type-meta); margin-top: 4px; }
.operations-control-detail .timeline { font-size: var(--type-caption); padding: 18px; }
.operations-control-detail .timeline li { font-size: var(--type-caption); }
.operations-form-workbench, .operations-source-layout { display: grid; grid-template-columns: minmax(0, 1fr) 310px; gap: 16px; align-items: start; }
.operations-form-workbench > *, .operations-source-layout > * { min-width: 0; }
.operations-source-layout > aside { display: grid; gap: 16px; min-width: 0; }
.operations-source-layout > aside .operations-form { grid-template-columns: minmax(0, 1fr); padding: 18px; gap: 14px; }
.operations-source-layout > aside .operations-form .operations-full { grid-column: 1; }
.operations-steps { padding: 0; list-style: none; display: grid; gap: 14px; counter-reset: control-steps; }
.operations-steps li { position: relative; counter-increment: control-steps; padding-left: 29px; font-size: var(--type-caption); }
.operations-steps li::before { content: counter(control-steps); position: absolute; left: 0; width: 20px; height: 20px; display: grid; place-content: center; background: var(--accent-soft); color: var(--accent); border-radius: 50%; font-size: var(--type-caption); }
.operations-workflow ol { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 14px; margin: 0; padding: 24px 20px; list-style: none; }
.operations-workflow li { position: relative; display: grid; gap: 6px; padding-top: 17px; text-align: center; font-size: var(--type-caption); }
.operations-workflow li::before { content: ''; position: absolute; top: 1px; left: 0; right: -14px; border-top: 1px solid var(--line); }
.operations-workflow li:first-child::before { left: 50%; }
.operations-workflow li:last-child::before { right: 50%; }
.operations-workflow li span::before { content: ''; position: absolute; width: 10px; height: 10px; border-radius: 50%; border: 2px solid var(--teal); background: var(--surface); top: -4px; left: calc(50% - 5px); box-shadow: 0 0 0 3px var(--surface); }
.operations-workflow li small { font-size: var(--type-caption); color: var(--secondary); }

/* Apple Bento Telemetry Upgrade for Security Operations */
@keyframes ops-bar-rise {
  from { transform: scaleY(0); opacity: 0.4; }
  to { transform: scaleY(1); opacity: 1; }
}
.operations-metrics {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 14px;
  padding: 16px var(--card-inline);
  margin: 0;
}
.operations-metrics > div {
  --ops-tone: var(--accent);
  padding: 15px 16px;
  border: 1px solid var(--card-border);
  border-radius: 14px;
  background:
    linear-gradient(90deg, var(--ops-tone), color-mix(in srgb, var(--ops-tone) 24%, transparent)) top 0 left 16px / calc(100% - 32px) 2px no-repeat,
    radial-gradient(ellipse 88% 72% at 100% 0%, color-mix(in srgb, var(--ops-tone) 13%, transparent), transparent 64%),
    color-mix(in srgb, var(--surface-subtle) 54%, var(--surface-solid));
  box-shadow: var(--card-specular);
  transition: transform 200ms var(--ease-apple), border-color 200ms var(--ease-apple), box-shadow 200ms var(--ease-apple);
}
.operations-metrics > div:hover {
  transform: translateY(-2px);
  border-color: color-mix(in srgb, var(--ops-tone) 38%, var(--card-border));
  box-shadow: var(--card-specular), var(--card-shadow);
}
.operations-metrics > div[data-tone="teal"] { --ops-tone: var(--teal); }
.operations-metrics > div[data-tone="amber"] { --ops-tone: var(--violet); }
.operations-metrics > div[data-tone="alert"] { --ops-tone: var(--secondary); }
.operations-metrics > div[data-elevated="warn"] { --ops-tone: var(--state-warn); border-color: var(--state-warn-line); }
.operations-metrics > div[data-elevated="bad"] { --ops-tone: var(--coral); border-color: var(--state-bad-line); }
.operations-metrics dt { display: flex; align-items: center; gap: 9px; color: var(--secondary); font-size: 12.5px; font-weight: 560; }
.ops-metric-icon {
  flex: none; display: inline-grid; place-items: center; width: 32px; height: 32px; border-radius: 9px;
  border: 1px solid color-mix(in srgb, var(--ops-tone) 26%, transparent);
  background: color-mix(in srgb, var(--ops-tone) 14%, transparent);
}
.ops-metric-icon > .icon { width: 16px; height: 16px; color: var(--ops-tone); }
.operations-metrics dd { margin: 10px 0 0; font-size: 28px; font-weight: 700; letter-spacing: -0.025em; line-height: 1.18; color: var(--ink); font-variant-numeric: tabular-nums; }
.operations-metrics > div[data-elevated="bad"] dd { color: var(--state-bad); }
.operations-trend-bar {
  position: absolute; inset: auto 0 0 0; width: 100%; min-height: 2px;
  border-radius: 6px 6px 2px 2px;
  background: linear-gradient(180deg, var(--primary), color-mix(in srgb, var(--primary) 54%, transparent));
  box-shadow: inset 0 1px 0 rgba(255, 255, 255, 0.25);
  opacity: 0.92;
  transform-origin: bottom;
  animation: ops-bar-rise 460ms var(--ease-apple) var(--bar-delay, 0ms) backwards;
}
.operations-trend-bar-verified {
  background: linear-gradient(180deg, var(--teal), color-mix(in srgb, var(--teal) 52%, transparent));
}

.ops-delivery-card {
  display: grid;
  gap: 10px;
  margin-top: 6px;
  padding: 14px;
  border-radius: 13px;
  border: 1px solid color-mix(in srgb, var(--accent) 24%, var(--card-border));
  background:
    linear-gradient(90deg, var(--accent), var(--teal), transparent) top 0 left 14px / calc(100% - 28px) 2px no-repeat,
    color-mix(in srgb, var(--surface-subtle) 58%, var(--surface-solid));
  box-shadow: var(--card-specular);
}
.ops-delivery-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.ops-delivery-head strong {
  font-size: 13px;
  font-weight: 660;
  color: var(--ink);
}
.ops-delivery-card .field {
  margin: 0;
  gap: 5px;
}
.ops-delivery-card .field label {
  font-size: 12px;
}
.ops-delivery-receipt {
  display: grid;
  gap: 6px;
  padding: 10px 11px;
  border-radius: 10px;
  border: 1px solid var(--line);
  background: var(--surface-solid);
}
.ops-delivery-receipt small {
  font-size: 11.5px;
  color: var(--secondary);
  overflow-wrap: anywhere;
}
.ops-delivery-alert {
  display: grid;
  gap: 8px;
  justify-items: start;
}
.ops-delivery-alert .message {
  margin: 0;
  width: 100%;
}

@media (max-width: 1400px) {
  .operations-master-detail, .operations-form-workbench, .operations-source-layout { grid-template-columns: minmax(0, 1fr) 280px; }
}
@media (max-width: 1099px) {
  .operations-master-detail, .operations-form-workbench, .operations-source-layout, .operations-columns { grid-template-columns: minmax(0, 1fr); }
  .operations-control-context, .operations-master-detail > .context-rail, .operations-source-layout > .context-rail, .operations-form-workbench > .context-rail { position: static; max-height: none; overflow: visible; }
}
@media (max-width: 52rem) {
  .operations-metrics { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  .operations-workflow ol { grid-template-columns: repeat(2, minmax(0, 1fr)); }
}
@media (max-width: 43.99rem) {
  .operations-form { grid-template-columns: minmax(0, 1fr); }
}
@media (prefers-reduced-motion: reduce) {
  .operations-metrics > div:hover { transform: none; }
  .operations-trend-bar { animation: none; }
}
</style>
