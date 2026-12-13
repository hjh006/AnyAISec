import assert from 'node:assert/strict'
import test from 'node:test'
import { ApiError } from './api.ts'
import {
  beginAsyncResourceLoad,
  beginEventDelivery,
  classifyRequestFailure,
  completeAsyncResourceLoad,
  completeEventDelivery,
  createAsyncResourceState,
  createEventDeliveryState,
  deliveryStatusLabels,
  deliveryTargetPanelView,
  failAsyncResourceLoad,
  failEventDelivery,
  operationsControlsQuery,
  operationsEventsQuery,
  reconcileEnabledDeliveryTargetId,
  reconcileSelectedRecordId,
  resourceCountTag,
  securityEventCheckNote,
  securityEventEvidenceSummary,
  securityEventReferenceLabel,
  securityEventRuleLabel,
  selectEventDeliveryView,
} from './security-operations.ts'

test('legacy host rule identifiers retain a neutral presentation', () => {
  assert.equal(securityEventRuleLabel('shirudo:status:tampered'), '主机防护状态疑似篡改')
  assert.equal(securityEventRuleLabel('shirudo:status:lsm-off'), '内核安全模块未启用')
  assert.equal(securityEventRuleLabel('shirudo:status:degraded'), '主机防护降级')
  assert.equal(securityEventRuleLabel('shirudo:kernel-obs.priv'), '内核凭据异常')
  assert.equal(securityEventRuleLabel('shirudo:kernel-obs.file'), '监测到文件以写入模式打开')
  assert.equal(securityEventRuleLabel('shirudo:status:future'), '主机防护信号')
  assert.equal(securityEventRuleLabel('wazuh:12345'), 'wazuh:12345')
})

test('presentation keeps unmodified data identifiers and human-entered evidence', () => {
  const digest = 'a'.repeat(64)
  const eventId = 'shirudo:status:' + digest
  assert.equal(securityEventReferenceLabel(eventId), digest)
  assert.equal(securityEventReferenceLabel('partner:event-12'), 'partner:event-12')

  const note = '外部安全信号：shirudo:status:tampered。该结果为已授权来源的声明，需结合范围和证据复核。'
  assert.equal(securityEventCheckNote(note), '外部安全信号：主机防护状态疑似篡改。该结果为已授权来源的声明，需结合范围和证据复核。')
  assert.equal(securityEventCheckNote('用户记录 shirudo:status:tampered'), '用户记录 shirudo:status:tampered')

  const summary = '来源声明 原始来源 · 规则 shirudo:status:tampered · 类别 custom · 1 次 / 1 秒 · observed。原始日志未上传。'
  const stored = { sourceRecord: 'operations-event:9', summary }
  assert.equal(securityEventEvidenceSummary(stored), summary.replace('shirudo:status:tampered', '主机防护状态疑似篡改'))
  assert.equal(stored.summary, summary)
  assert.equal(securityEventEvidenceSummary({ ...stored, sourceRecord: 'customer-case-72' }), summary)
})

test('operations events and controls queries encode server-side pagination and valid filters only', () => {
  assert.equal(
    operationsEventsQuery({ sourceId: 12, category: 'data_leak', severity: 'high', openOnly: true, before: 'cur_abc', limit: 50 }),
    'limit=50&before=cur_abc&sourceId=12&category=data_leak&severity=high&openOnly=true',
  )
  assert.equal(operationsEventsQuery({ sourceId: -1, limit: 500, openOnly: false }), 'limit=25')
  assert.equal(operationsControlsQuery({ status: 'proposed', before: 'cur_9', limit: 25 }), 'limit=25&before=cur_9&status=proposed')
  assert.equal(operationsControlsQuery({}), 'limit=25')
  assert.equal(deliveryStatusLabels.accepted, '接收方已确认接收')
})

function makeDeliveryTarget(id, overrides = {}) {
  return {
    id,
    name: `Target-${id}`,
    endpoint: `https://receiver-${id}.example.test/webhook`,
    enabled: true,
    revision: 1,
    createdAt: '2026-12-13T00:00:00Z',
    hasToken: true,
    ...overrides,
  }
}

function makeDeliveryReceipt(overrides = {}) {
  return {
    id: 901,
    resourceKind: 'security_event',
    resourceId: 101,
    targetId: 1,
    targetName: 'SOC-1',
    status: 'queued',
    attempts: 0,
    payloadDigest: 'sha256:abc123',
    remoteRef: '',
    errorCode: '',
    createdAt: '2026-12-13T08:00:00Z',
    ...overrides,
  }
}

test('event delivery binds receipts and toast messages to the submitted event and target across switches', () => {
  const eventA = 101
  const eventB = 102
  const target1 = 1
  const target2 = 2

  let state = createEventDeliveryState()
  const started = beginEventDelivery(state, { eventId: eventA, targetId: target1 })
  assert.equal(started.started, true)
  state = started.state

  // Duplicate concurrent submission for the same (eventA, target1) is blocked, while (eventB, target1) is not busy.
  assert.equal(beginEventDelivery(state, { eventId: eventA, targetId: target1 }).started, false)
  assert.equal(selectEventDeliveryView(state, { eventId: eventA, targetId: target1 }).busy, true)
  assert.equal(selectEventDeliveryView(state, { eventId: eventB, targetId: target1 }).busy, false)

  // User switched to event B before POST /operations/events/{A}/deliveries returns 201 with resourceId A.
  const receiptA1 = makeDeliveryReceipt({ id: 501, resourceId: eventA, targetId: target1, targetName: 'SOC-1' })
  const completed = completeEventDelivery(state, {
    scope: { eventId: eventA, targetId: target1 },
    targetName: 'SOC-1',
    requestSeq: started.requestSeq,
    receipt: receiptA1,
  })
  assert.equal(completed.applied, true)
  assert.equal(completed.mismatched, false)
  assert.equal(completed.toastTitle, '已提交事件 #101 至「SOC-1」的交付任务')
  assert.ok(!completed.toastTitle.includes('#102'))
  state = completed.state

  // Event B must never display Event A's receipt.
  assert.deepEqual(selectEventDeliveryView(state, { eventId: eventB, targetId: target1 }), {
    busy: false,
    receipt: null,
    error: '',
  })

  // Switching back to Event A + Target 1 shows the exact receipt bound to (A, T1).
  const viewA1 = selectEventDeliveryView(state, { eventId: eventA, targetId: target1 })
  assert.equal(viewA1.busy, false)
  assert.equal(viewA1.receipt?.receipt.id, 501)
  assert.equal(viewA1.receipt?.eventId, eventA)
  assert.equal(viewA1.receipt?.targetId, target1)

  // Path 2: After seeing receipt for Target 1, switching to Target 2 hides Target 1's receipt immediately.
  assert.deepEqual(selectEventDeliveryView(state, { eventId: eventA, targetId: target2 }), {
    busy: false,
    receipt: null,
    error: '',
  })
})

test('event delivery rejects mismatched receipts, scopes errors, and handles 401 and stale completions', () => {
  let state = createEventDeliveryState()
  const startedA = beginEventDelivery(state, { eventId: 101, targetId: 1 })
  state = startedA.state

  // Receipt claiming a different event or target is rejected and never attached as a valid receipt.
  const wrongReceipt = completeEventDelivery(state, {
    scope: { eventId: 101, targetId: 1 },
    targetName: 'SOC-1',
    requestSeq: startedA.requestSeq,
    receipt: makeDeliveryReceipt({ resourceId: 999, targetId: 1 }),
  })
  assert.equal(wrongReceipt.applied, false)
  assert.equal(wrongReceipt.mismatched, true)
  assert.equal(selectEventDeliveryView(wrongReceipt.state, { eventId: 101, targetId: 1 }).receipt, null)
  assert.ok(selectEventDeliveryView(wrongReceipt.state, { eventId: 101, targetId: 1 }).error.length > 0)
  // Unrelated event B stays clean.
  assert.equal(selectEventDeliveryView(wrongReceipt.state, { eventId: 102, targetId: 1 }).error, '')

  // 503 failure scopes error only to submitted (event, target) and does not signal session expiration.
  const startedRetry = beginEventDelivery(wrongReceipt.state, { eventId: 101, targetId: 1 })
  const failed503 = failEventDelivery(startedRetry.state, {
    scope: { eventId: 101, targetId: 1 },
    targetName: 'SOC-1',
    requestSeq: startedRetry.requestSeq,
    failure: classifyRequestFailure(new ApiError(503, 'upstream unavailable')),
  })
  assert.equal(failed503.applied, true)
  assert.equal(failed503.sessionExpired, false)
  assert.equal(selectEventDeliveryView(failed503.state, { eventId: 101, targetId: 1 }).error, '服务暂时无法完成请求，请稍后重试。')
  assert.equal(selectEventDeliveryView(failed503.state, { eventId: 102, targetId: 1 }).error, '')
  assert.equal(selectEventDeliveryView(failed503.state, { eventId: 101, targetId: 2 }).error, '')

  // 401 failure triggers session expiration even if user moved away.
  const started401 = beginEventDelivery(failed503.state, { eventId: 101, targetId: 1 })
  const failed401 = failEventDelivery(started401.state, {
    scope: { eventId: 101, targetId: 1 },
    targetName: 'SOC-1',
    requestSeq: started401.requestSeq,
    failure: classifyRequestFailure(new ApiError(401, 'unauthorized')),
  })
  assert.equal(failed401.applied, true)
  assert.equal(failed401.sessionExpired, true)

  // Stale completion from an older requestSeq is ignored.
  const stale = completeEventDelivery(failed401.state, {
    scope: { eventId: 101, targetId: 1 },
    targetName: 'SOC-1',
    requestSeq: startedA.requestSeq,
    receipt: makeDeliveryReceipt({ resourceId: 101, targetId: 1 }),
  })
  assert.equal(stale.applied, false)
  assert.equal(selectEventDeliveryView(stale.state, { eventId: 101, targetId: 1 }).receipt, null)
})

test('delivery targets distinguish loading, 503 failure, 401 session expiry, empty data, and stale responses', () => {
  let state = createAsyncResourceState()
  assert.equal(deliveryTargetPanelView(state).kind, 'loading')

  // Initial load fails with 503: must report error, NEVER empty ("尚未配置已启用的交付目标").
  state = beginAsyncResourceLoad(state)
  const req1 = state.requestId
  const fail503 = failAsyncResourceLoad(state, req1, classifyRequestFailure(new ApiError(503, 'service unavailable')))
  assert.equal(fail503.applied, true)
  assert.equal(fail503.sessionExpired, false)
  state = fail503.state
  assert.equal(deliveryTargetPanelView(state).kind, 'error')
  assert.equal(resourceCountTag(state), '加载失败')

  // Retry succeeds with genuine empty list (or only disabled targets): only now is kind === 'empty'.
  state = beginAsyncResourceLoad(state)
  const req2 = state.requestId
  const emptyOk = completeAsyncResourceLoad(state, req2, [makeDeliveryTarget(1, { enabled: false })])
  assert.equal(emptyOk.applied, true)
  state = emptyOk.state
  assert.equal(deliveryTargetPanelView(state).kind, 'empty')

  // Load with two enabled targets becomes ready.
  const targets = [makeDeliveryTarget(1), makeDeliveryTarget(2)]
  state = beginAsyncResourceLoad(state)
  const req3 = state.requestId
  state = completeAsyncResourceLoad(state, req3, targets).state
  assert.equal(deliveryTargetPanelView(state).kind, 'ready')
  assert.equal(deliveryTargetPanelView(state).enabledTargets.length, 2)
  assert.equal(reconcileEnabledDeliveryTargetId('', targets), '1')
  assert.equal(reconcileEnabledDeliveryTargetId('2', targets), '2')
  assert.equal(reconcileEnabledDeliveryTargetId('99', targets), '1')

  // Refresh fails with 503 after enabled targets already loaded: preserves targets with staleError, never reports empty.
  state = beginAsyncResourceLoad(state)
  const req4 = state.requestId
  state = failAsyncResourceLoad(state, req4, classifyRequestFailure(new ApiError(503, 'temporary outage'))).state
  const staleView = deliveryTargetPanelView(state)
  assert.equal(staleView.kind, 'ready')
  assert.equal(staleView.enabledTargets.length, 2)
  assert.equal(staleView.staleError, '服务暂时无法完成请求，请稍后重试。')

  // Stale response from req3 or req4 after req5 starts is ignored (neither overwrites data nor triggers 401/503).
  state = beginAsyncResourceLoad(state)
  const req5 = state.requestId
  const staleOk = completeAsyncResourceLoad(state, req4, [])
  assert.equal(staleOk.applied, false)
  const stale401 = failAsyncResourceLoad(state, req4, classifyRequestFailure(new ApiError(401, 'expired')))
  assert.equal(stale401.applied, false)
  assert.equal(stale401.sessionExpired, false)

  // Active 401 on req5 signals session expiration and never masquerades as empty.
  const active401 = failAsyncResourceLoad(state, req5, classifyRequestFailure(new ApiError(401, 'expired')))
  assert.equal(active401.applied, true)
  assert.equal(active401.sessionExpired, true)
  assert.equal(deliveryTargetPanelView(active401.state).kind, 'session_expired')
  assert.equal(resourceCountTag(active401.state), '登录已失效')
})

test('capabilities delivery security events never silently empty on 503 and ignore stale responses', () => {
  let eventsState = createAsyncResourceState()
  assert.equal(resourceCountTag(eventsState), '加载中…')

  // Initial GET /operations/events?limit=50 returns 503: status is error, count tag is 加载失败, not 0.
  eventsState = beginAsyncResourceLoad(eventsState)
  const req1 = eventsState.requestId
  const err1 = failAsyncResourceLoad(eventsState, req1, classifyRequestFailure(new ApiError(503, 'db down')))
  assert.equal(err1.applied, true)
  assert.equal(err1.sessionExpired, false)
  eventsState = err1.state
  assert.equal(eventsState.status, 'error')
  assert.equal(resourceCountTag(eventsState), '加载失败')

  // Retry succeeds with 2 events.
  eventsState = beginAsyncResourceLoad(eventsState)
  const req2 = eventsState.requestId
  eventsState = completeAsyncResourceLoad(eventsState, req2, [{ id: 10 }, { id: 11 }]).state
  assert.equal(eventsState.status, 'ready')
  assert.equal(resourceCountTag(eventsState), '2')
  assert.equal(reconcileSelectedRecordId('11', eventsState.items), '11')
  assert.equal(reconcileSelectedRecordId('99', eventsState.items), '')

  // Subsequent refresh fails with 503: does NOT wipe existing events to [] and surfaces error.
  eventsState = beginAsyncResourceLoad(eventsState)
  const req3 = eventsState.requestId
  eventsState = failAsyncResourceLoad(eventsState, req3, classifyRequestFailure(new ApiError(503, 'overloaded'))).state
  assert.equal(eventsState.status, 'error')
  assert.deepEqual(eventsState.items, [{ id: 10 }, { id: 11 }])
  assert.equal(resourceCountTag(eventsState), '加载失败')

  // Genuine empty 200 response clears items and shows 0.
  eventsState = beginAsyncResourceLoad(eventsState)
  const req4 = eventsState.requestId
  eventsState = completeAsyncResourceLoad(eventsState, req4, []).state
  assert.equal(eventsState.status, 'ready')
  assert.deepEqual(eventsState.items, [])
  assert.equal(resourceCountTag(eventsState), '0')

  // Late response from req3 settling after req4 is ignored.
  assert.equal(completeAsyncResourceLoad(eventsState, req3, [{ id: 10 }]).applied, false)
  assert.deepEqual(eventsState.items, [])
})
