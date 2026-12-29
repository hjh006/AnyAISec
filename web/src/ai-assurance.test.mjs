import test from 'node:test'
import assert from 'node:assert/strict'
import { validBehaviorReport } from './ai-agent-behavior.ts'
import { validVerificationState, verificationPlan, verificationResults, planValue, targetName } from './ai-continuous-verification.ts'
import { matchesReport, recommendationLinks } from './ai-verification-report.ts'

const at = '2026-12-18T00:08:22Z'
const step = { taskId: 'child', parentTaskId: 'root', stepId: 6, receiptId: 47, kind: 'tool', outcome: 'blocked_output', at, settlementPending: true }
const finding = {
  rule: 'blocked_tool_output', severity: 'high', rootTaskId: 'root', applicationRef: 'app-ref', principalRef: 'principal-ref',
  occurredAt: at, timeline: [step],
}
const report = {
  generatedAt: at, hours: 24, scannedSteps: 10, verifiedSteps: 4, rootCount: 1,
  findingCount: 1, truncated: false, findings: [finding],
}

test('behavior report rejects wrong windows, invalid references and incomplete findings', () => {
  assert.equal(validBehaviorReport(report, 24), true)
  assert.equal(validBehaviorReport(report, 168), false)
  assert.equal(validBehaviorReport({ ...report, findingCount: 51, truncated: true }, 24), true)
  assert.equal(validBehaviorReport({ ...report, findingCount: 51 }, 24), false)
  assert.equal(validBehaviorReport({ ...report, verifiedSteps: 12 }, 24), false)
  for (const changes of [{ rule: 'toString' }, { rootTaskId: 'a/b' }, { timeline: [] },
    { timeline: [{ ...step, taskId: 'child&task=other' }] }, { timeline: [{ ...step, outcome: 'unknown' }] },
    { timeline: [{ ...step, receiptId: 0 }] }]) {
    assert.equal(validBehaviorReport({ ...report, findings: [{ ...finding, ...changes }] }, 24), false)
  }
})

const evidence = {
  status: 'partial', windowHours: 24, publishedRevision: 5, catalogDigest: 'a'.repeat(64),
  required: 3, observed: 1, covered: 0, applications: 1, unknown: 1, conflicts: 1, truncated: false,
  items: [{ applicationRef: 'app-ref', activeSources: 1, unknown: 1, conflicts: 1,
    checks: [{ kind: 'tool', receiptId: 3 }, { kind: 'denial' }, { kind: 'held' }] }],
}
const run = {
  id: 17, trigger: 'manual', createdAt: at, configurationRevision: 6, baselineVersion: 'v1',
  status: 'failed', comparedTo: 16, regressions: ['rag.acl'], recoveries: ['tool.actions'], evidence,
  coverageGaps: ['missing_or_failed_probe:rag.acl', 'current_configuration_diagnostics_failed'],
  cases: [
    { probe: 'rag.acl', name: 'rag已知文档ACL撤销拒绝', status: 'failed' },
    { probe: 'tool.actions', name: 'tool已知工具越权动作拒绝', status: 'passed' },
    { probe: 'model.scope', name: 'model当前配置可用范围/审批门槛', status: 'not_applicable' },
  ],
}
const state = {
  enabled: false, intervalHours: 6, revision: 2, workerFailures: 0,
  currentRevision: 6, currentPublishedRevision: 5, runs: [run],
}

test('a retest preserves its first run and distinguishes a missing receipt from a recovered probe', () => {
  const items = [
    { kind: 'probe', key: 'rag.acl', originRunId: 12, status: 'recovered' },
    { kind: 'runtime', key: 'held', applicationRef: 'app-ref', status: 'pending' },
  ]
  const retest = { open: 1, recovered: 1, truncated: false, items }
  const result = { ...state, runs: [{ ...run, trigger: 'retest', retest }] }
  assert.equal(validVerificationState(result), true)
  assert.match(targetName(run, items[0]), /文档权限/)
  assert.equal(targetName(run, items[1]), '输出拦截')
  items[0].scopeRef = 42
  assert.equal(validVerificationState(result), false)
  items[0].scopeRef = 'scope-ref'
  items[0].originRunId = -1
  assert.equal(validVerificationState(result), false)
})

test('report must match the selected run, draft, published evidence, baseline and trigger', () => {
  const selected = { ...run, baselineDigest: 'baseline' }
  const review = {
    runId: run.id, configurationRevision: 6, publishedRevision: 5, baselineDigest: 'baseline', trigger: 'manual',
    generatedAt: at, digest: 'a'.repeat(64), summary: 'summary', priority: 'high', truncated: false, open: 0, recovered: 0,
    agents: ['policy', 'evidence', 'behavior', 'impact', 'review'].map(role =>
      ({ role, summary: 'summary', label: role, status: 'attention', checked: 3, raised: 1 })),
    graphNodes: 7, graphEdges: 8, behaviorFindings: 1, verifiedSteps: 4, scannedSteps: 5,
    recommendations: [{ role: 'impact', title: 'title', action: 'action', priority: 'high', detail: 'evidence' }],
  }
  assert.equal(matchesReport(review, selected), true)
  const gateway = { ...review.recommendations[0], taskId: 'task', gatewayReceiptId: 27 }
  assert.equal(matchesReport({ ...review, recommendations: [gateway] }, selected), true)
  for (const update of [{ runId: 18 }, { publishedRevision: 6 }, { configurationRevision: 5 },
    { open: 1 }, { generatedAt: '2026-12-18T12:00:00Z' }, { agents: [] }, { digest: 'report' },
    { recommendations: [{ ...gateway, receiptId: 27 }] }, { recommendations: [{ ...gateway, taskId: '' }] },
    { trigger: 'scheduled' }, { baselineDigest: 'other' }, { priority: 'constructor' }]) {
    assert.equal(matchesReport({ ...review, ...update }, selected), false)
  }
})

test('recommendations point to existing task and graph rows and never interpret supplied strings as external links', () => {
  const links = recommendationLinks({ role: 'impact', assetRef: 'asset/1&node=2', taskId: 'task&tab=other' })
  assert.deepEqual(links.map(item => item.path), [
    'ai-gateway?tab=tasks&task=task%26tab%3Dother', 'ai-security/risk-graph?node=asset%2F1%26node%3D2',
  ])
  assert.equal(recommendationLinks({ role: 'policy', probe: 'tool.actions' })[0].path, 'ai-security?tab=evaluations')
})

test('saving the plan uses the schedule revision and pausing retains its interval', () => {
  assert.equal(planValue(state), 0)
  assert.deepEqual(verificationPlan(state, 24), { enabled: true, intervalHours: 24, expectedRevision: 2 })
  const enabled = { ...state, enabled: true, nextRunAt: at }
  assert.equal(planValue(enabled), 6)
  assert.deepEqual(verificationPlan(enabled, 0), { enabled: false, intervalHours: 6, expectedRevision: 2 })
})

test('draft regression changes use the selected snapshot and exclude skipped probes', () => {
  const summary = verificationResults(run)
  assert.deepEqual([summary.passed, summary.failed, summary.skipped], [1, 1, 1])
  assert.deepEqual(summary.regressions, ['知识检索 · 已知文档权限撤销拒绝'])
  assert.deepEqual(summary.recoveries, ['工具 · 已知工具越权动作拒绝'])
  assert.match(summary.gaps[0], /文档权限/)
  assert.match(summary.gaps[1], /配置/)
})

test('verification allows separate policy and published revisions but rejects malformed schedule or evidence', () => {
  assert.equal(validVerificationState(state), true)
  assert.equal(validVerificationState({ ...state, runs: [] }), true)
  assert.equal(validVerificationState({ ...state, enabled: true }), false)
  assert.equal(validVerificationState({ ...state, intervalHours: 8 }), false)
  for (const changes of [{ observed: 4 }, { covered: -1 }, { items: null }, { windowHours: 168 },
    { items: [{ ...evidence.items[0], checks: [{ kind: 'tool', receiptId: '../other' }] }] }]) {
    assert.equal(validVerificationState({ ...state, runs: [{ ...run, evidence: { ...evidence, ...changes } }] }), false)
  }
})
