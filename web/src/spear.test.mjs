import assert from 'node:assert/strict'
import test from 'node:test'
import {
  selectedSpearRecord, singleCredentialRules, singleCredentialSnapshot, spearCapabilities,
  spearDecisionNote, spearEndpointLabels, spearLevels, spearRelease, spearRules, spearStateLabel, validSpearSnapshot,
} from './spear.ts'

const at = '2026-12-22T08:15:00Z'
const keys = ['scope', 'identity', 'gateway', 'credential', 'incident', 'fresh', 'volume', 'diversity', 'quiet', 'budget']
const gates = keys.map(key => ({ key, passed: true }))
const watching = {
  id: 11, caseId: 80, credentialId: 88, gatewayRevision: 2, state: 'watching', automatic: true, createdAt: at,
  expiresAt: '2026-12-22T08:17:00Z', canStop: false, hits: 5, injections: 3, toolAbuses: 2, nodes: 2,
  gates: gates.with(6, { key: 'volume', passed: false }),
}
const active = {
  ...watching, id: 12, state: 'active', hits: 6, injections: 4, gates, canStop: true, until: '2026-12-22T08:19:00Z',
}
const released = { ...active, id: 13, state: 'released', canStop: false, releasedAt: '2026-12-22T08:16:01Z' }

test('旧版单凭据判断按序核验十项，缺失、重复或矛盾的执行快照均不可用', () => {
  assert.deepEqual(singleCredentialRules.map(r => r.key), keys)
  assert.ok(validSpearSnapshot({ records: [] }))
  assert.ok(validSpearSnapshot({ records: [watching, active, released] }))
  for (const [i, gate] of gates.entries()) {
    for (const malformed of [
      gates.filter(g => g !== gate), gates.with(i, gates[(i + 1) % 10]), gates.with(i, { ...gate, passed: 'true' }),
      gates.with(i, { ...gate, key: 'unknown' }), [...gates, gate],
    ]) {
      assert.equal(validSpearSnapshot({ records: [{ ...watching, gates: malformed }] }), false)
    }
    const missing = gates.with(i, { ...gate, passed: false })
    assert.equal(validSpearSnapshot({ records: [{ ...active, gates: missing }] }), false)
    assert.equal(validSpearSnapshot({ records: [{ ...watching, gates: missing }] }), true)
  }
})

test('无效时间、重复标识、旧版人工状态和不完整的自动证据无法通过验证', () => {
  for (const bad of [null, {}, { records: null }, { records: [active, active] }]) assert.equal(validSpearSnapshot(bad), false)
  for (const fields of [
    { id: Number.MAX_SAFE_INTEGER + 1 }, { caseId: 0 }, { state: 'constructor' }, { gatewayRevision: -1 },
    { automatic: 1 }, { automatic: undefined }, { nodes: -1 }, { nodes: null }, { hits: -1 }, { canStop: undefined },
    { state: 'pending' }, { state: 'armed' }, { createdAt: '2026-02-30T12:00:00Z' }, { until: 'tomorrow' },
    { expiresAt: 'invalid' }, { state: 'released' }, { state: 'active' },
  ]) assert.equal(validSpearSnapshot({ records: [{ ...watching, ...fields }] }), false)
})

test('只允许已隔离记录提前解除，不能手动发起或终止判定', () => {
  for (const role of ['viewer', 'operator', 'reviewer', 'owner']) {
    assert.deepEqual(spearRelease({ records: [active] }, role, active), ['owner', 'reviewer'].includes(role)
      ? { action: 'stop', id: 12 } : undefined)
    for (const state of ['watching', 'expired', 'cancelled', 'released']) {
      const item = { ...watching, gates, state, canStop: true }
      assert.equal(spearRelease({ records: [item] }, role, item), undefined)
    }
  }
  const denied = { ...active, canStop: false }
  assert.equal(spearRelease({ records: [denied] }, 'owner', denied), undefined)
  assert.equal(spearRelease({ records: [structuredClone(active)] }, 'owner', active), undefined)
})

test('历史隔离仅保留原有状态和解除权限，不按新规则重新解释', () => {
  const legacy = { ...active, automatic: false, gates: [{ key: 'owner', passed: true }], nodes: undefined }
  const list = { records: [legacy, watching] }
  assert.equal(validSpearSnapshot(list), true)
  assert.deepEqual(spearRelease(list, 'reviewer', legacy), { action: 'stop', id: 12 })
  assert.equal(validSpearSnapshot({ records: [{ ...legacy, state: 'watching', until: undefined }] }), false)
})

test('自动刷新能从空记录切换到隔离记录，保留用户指定的历史记录', () => {
  assert.equal(selectedSpearRecord([]), undefined)
  assert.equal(selectedSpearRecord([released, watching]), watching)
  assert.equal(selectedSpearRecord([released, watching, active]), active)
  assert.equal(selectedSpearRecord([released, watching, active], released.id), released)
  assert.equal(selectedSpearRecord([watching, active], released.id), active)
})

const currentKeys = ['scope', 'identity', 'lineage', 'proof', 'severity', 'sustained', 'diversity', 'quiet', 'impact', 'budget']
const all = currentKeys.map(key => ({ key, passed: true }))
const identity = {
  ...active, id: 21, gates: all, level: 3, scopeType: 'dedicated', bindingId: 82,
  credentialCount: 2, mtlsBound: true, previousIncidents: 2, recoveryUntil: '2026-12-22T08:20:00Z',
}
const observing = {
  ...watching, id: 22, gates: all, level: 3, scopeType: 'dedicated', bindingId: 82, credentialCount: 2,
}
const recovering = { ...identity, id: 23, state: 'recovering' }
const snapshot = (...records) => ({ records })

test('十项独立条件按新顺序核对，任何单项否决都不能显示执行或接受解除', () => {
  assert.deepEqual(spearRules.map(item => item.key), currentKeys)
  assert.deepEqual(spearLevels.map(item => item.id), [1, 2, 3, 4, 5])
  assert.equal(new Set(spearCapabilities.map(item => item.name)).size, 12)
  assert.ok(validSpearSnapshot(snapshot(identity, active, observing, recovering, released)))
  assert.equal(singleCredentialSnapshot(active), true)
  assert.equal(singleCredentialSnapshot(identity), false)
  for (const [i, gate] of all.entries()) {
    const veto = all.with(i, { ...gate, passed: false })
    const invalid = { ...identity, gates: veto }
    assert.ok(!validSpearSnapshot(snapshot(invalid)))
    assert.equal(spearRelease(snapshot(invalid), 'owner', invalid), undefined)
    assert.ok(validSpearSnapshot(snapshot({ ...observing, gates: veto })))
    for (const malformed of [all.slice(1), all.with(i, all[(i + 1) % all.length]), all.with(i, null), all.with(i, { ...gate, passed: 1 }), [...all, gate]]) {
      assert.equal(validSpearSnapshot(snapshot({ ...observing, gates: malformed })), false)
    }
  }
})

test('同一绑定轮换时展示服务端建议和已执行等级，凭据数和命中数不能替代决策', () => {
  assert.match(spearDecisionNote(observing), /尚未执行/)
  assert.equal(spearStateLabel({ ...observing, level: 5, hits: 100, credentialCount: 6 }), '观察中')
  assert.match(spearDecisionNote(identity), /新准入、凭据签发和任务续租/)
  assert.match(spearDecisionNote({ ...identity, scopeType: '', level: 2 }), /仅隔离这枚/)
  assert.equal(spearRelease(snapshot(observing), 'owner', observing), undefined)
  for (const level of [1, 2, 3, 4, 5]) {
    const row = { ...identity, level }
    assert.ok(validSpearSnapshot(snapshot(row)))
    assert.ok(spearStateLabel(row).endsWith('中'))
    assert.deepEqual(spearRelease(snapshot(row), 'reviewer', row), { action: 'stop', id: row.id })
  }
  for (const fields of [
    { level: 0 }, { level: 6 }, { level: '3' }, { level: undefined }, { bindingId: 0 },
    { scopeType: 'constructor' }, { scopeType: '' }, { credentialCount: -1 }, { previousIncidents: 1.1 },
    { mtlsBound: 'true' }, { state: 'cancelled' }, { recoveryUntil: at }, { recoveryUntil: 'invalid' },
    { state: 'recovering', recoveryUntil: undefined }, { endpointStatus: 'isolated' },
  ]) assert.equal(validSpearSnapshot(snapshot({ ...identity, ...fields })), false)
})

test('共享身份、关键业务、演练和正常业务排除分别展示否决原因', () => {
  for (const scopeType of ['shared', 'critical', 'exercise']) {
    const row = { ...observing, scopeType, state: 'cancelled', gates: all.with(8, { key: 'impact', passed: false }) }
    assert.ok(validSpearSnapshot(snapshot(row)))
    assert.match(spearDecisionNote(row), /不参与自动处置/)
    assert.ok(!validSpearSnapshot(snapshot({ ...identity, level: 2, scopeType, recoveryUntil: undefined })))
  }
  const normal = { ...observing, state: 'cancelled', gates: all.with(7, { key: 'quiet', passed: false }) }
  assert.ok(validSpearSnapshot(snapshot(normal)))
  assert.equal(spearStateLabel(normal), '未执行')
  assert.match(spearDecisionNote(normal), /正常业务排除未通过/)
})

test('恢复期仅允许事后解除，过期与手动解除不能再次操作', () => {
  assert.equal(selectedSpearRecord([observing, recovering]), recovering)
  assert.equal(selectedSpearRecord([recovering, identity]), identity)
  assert.match(spearDecisionNote(recovering), /恢复期限流/)
  for (const role of ['viewer', 'operator']) assert.equal(spearRelease(snapshot(recovering), role, recovering), undefined)
  assert.deepEqual(spearRelease(snapshot(recovering), 'owner', recovering), { action: 'stop', id: recovering.id })
  for (const state of ['expired', 'released']) {
    const ended = { ...recovering, state, canStop: false, releasedAt: state === 'released' ? '2026-12-22T08:19:15Z' : undefined }
    assert.ok(validSpearSnapshot(snapshot(ended)))
    assert.equal(spearRelease(snapshot(ended), 'owner', ended), undefined)
  }
})

test('EDR 状态必须独立验证，等待、过期和不确定均不代表终端已确认隔离或解除', () => {
  for (const endpointStatus of ['none', 'pending', 'isolated', 'released', 'expired', 'unconfirmed']) {
    const row = { ...identity, level: 4, endpointStatus, endpointUntil: '2026-12-22T08:16:15Z' }
    assert.ok(validSpearSnapshot(snapshot(row)))
    if (!['isolated', 'released'].includes(endpointStatus)) assert.doesNotMatch(spearEndpointLabels[endpointStatus], /已确认/)
  }
  for (const fields of [{ endpointStatus: 'constructor' }, { endpointStatus: 'unknown' }, { endpointUntil: 'invalid' }, { endpointStatus: true }]) {
    assert.ok(!validSpearSnapshot(snapshot({ ...identity, level: 5, ...fields })))
  }
})
