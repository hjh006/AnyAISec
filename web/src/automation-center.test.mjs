import test from 'node:test'
import assert from 'node:assert/strict'
import {
  applyListenerPolicy,
  channelPath,
  controlPath,
  distribution,
  listenerPolicyLabel,
  listenerPolicyMode,
  listenerPolicyPath,
  listenerRows,
  listenerSummary,
  parseListenerPolicy,
} from './automation-center.ts'
import { completionGroups, refreshChanges } from './assessment-completion.ts'
import { batchMatches, scheduleChanges, scheduleForm } from './discovery-schedule.ts'
import {
  marketName,
  marketSummaryCounts,
  publicationReviewLabels,
  publicReference,
  selectedMarkets,
  sourceKindLabels,
  sourceLevelLabels,
  trackerStatusLabels,
} from './market-review.ts'
import { activityLabel, activityOption } from './activity.ts'

test('listener identity includes channel, ignores revoked and non-listener sources', () => {
  const status = {
    channels: [{kind:'runtime', listeningTargetIds:[5]}, {kind:'operations', listeningTargetIds:[]}],
    actions: [{kind:'operations', targetIds:[5], reason:'missing'}]
  }
  const rows = listenerRows(status, [
    {kind:'gateway', id:5, requireActivity:false}, {kind:'otlp', id:6, revokedAt:'2026-01-01', requireActivity:true}, {kind:'misc', id:9, requireActivity:true},
  ], [{kind:'security_events', id:5, requireActivity:true}, {kind:'gateway', id:5, requireActivity:false}, {id:-1, kind:'security_events', requireActivity:true}])
  assert.deepEqual(rows.map(row => [row.key, row.listening, row.reason, row.requireActivity]), [
    ['gateway/5', true, undefined, false], ['security_events/5', false, 'missing', true]
  ])
})
test('listener policy readback preserves tri-state values, validates identity, and updates by channel+sourceId', () => {
  const status = {
    channels: [{kind:'runtime', listeningTargetIds:[10]}, {kind:'operations', listeningTargetIds:[]}],
    actions: [{kind:'runtime', targetIds:[11], reason:'runtime_idle'}],
  }
  const rows = listenerRows(status, [
    {kind:'otlp', id:10, name:'OTLP A', requireActivity:false},
    {kind:'gateway', id:11, name:'GW B', requireActivity:true},
    {kind:'otlp', id:12, name:'OTLP C'},
  ], [
    {kind:'security_events', id:10, name:'SIEM A', requireActivity:null},
  ])
  assert.deepEqual(rows.map(r => [r.key, r.requireActivity, r.lastSeen]), [
    ['otlp/10', false, undefined],
    ['gateway/11', true, undefined],
    ['otlp/12', undefined, undefined],
    ['security_events/10', undefined, undefined],
  ])
  assert.deepEqual(listenerSummary(rows), { total: 4, required: 1, optional: 1, unknown: 2, listening: 1, attention: 1 })
  assert.equal(listenerPolicyPath('otlp', 123), '/automation/listeners/policy?channel=otlp&sourceId=123')
  assert.equal(listenerPolicyPath('security_events', 10), '/automation/listeners/policy?channel=security_events&sourceId=10')
  assert.equal(listenerPolicyMode(true), 'required')
  assert.equal(listenerPolicyMode(false), 'optional')
  assert.equal(listenerPolicyMode(undefined), '')
  assert.equal(listenerPolicyLabel(true), '每天需有业务活动')
  assert.equal(listenerPolicyLabel(false), '允许静默监听')
  assert.equal(listenerPolicyLabel(undefined), '暂未读取')

  assert.equal(parseListenerPolicy({channel:'otlp', sourceId:10, requireActivity:false}, 'otlp', 10), false)
  assert.equal(parseListenerPolicy({channel:'security_events', sourceId:10, requireActivity:true}, 'security_events', 10), true)
  for (const bad of [
    null, {}, {channel:'gateway', sourceId:10, requireActivity:false},
    {channel:'otlp', sourceId:11, requireActivity:false},
    {channel:'otlp', sourceId:10, requireActivity:'false'},
    {channel:'otlp', sourceId:10},
  ]) {
    assert.equal(parseListenerPolicy(bad, 'otlp', 10), undefined)
  }

  const updated = applyListenerPolicy(rows, 'security_events', 10, true)
  assert.deepEqual(updated.map(r => [r.key, r.requireActivity]), [
    ['otlp/10', false],
    ['gateway/11', true],
    ['otlp/12', undefined],
    ['security_events/10', true],
  ])
  assert.equal(rows[3].requireActivity, undefined)
})
test('channel totals keep silent listeners separate from observed healthy and paused targets', () => {
  const result = distribution([
    {total:6, healthy:2, listening:1, pending:0, attention:1, paused:2},
    {total:2, healthy:1, listening:0, pending:1, attention:0, paused:0},
  ])
  assert.equal(result.total, 8)
  assert.deepEqual(result.parts.map(item => item.count), [3,1,1,1,2])
  assert.equal(distribution([]).total, 0)
})
test('manual tasks direct to a valid resource and only owners get setup actions', () => {
  assert.equal(channelPath('assessment',9), 'automation-center/assessment/9')
  assert.equal(channelPath('assessment',0), 'assessments?kind=ai')
  assert.equal(channelPath('operations',5,'artifact_outdated'), 'automation-center?tab=artifacts')
  assert.equal(channelPath('operations',5), 'operations?tab=sources&sourceId=5')
  assert.equal(channelPath('operations',5.5), 'operations?tab=sources')
  assert.equal(controlPath('gateway_application_identity',true), 'automation-center?tab=setup&section=gateway')
  assert.equal(controlPath('gateway_application_identity',false), 'ai-gateway?tab=applications')
  assert.equal(controlPath('intake_capacity',false), 'ai-security?tab=deploy')
  assert.equal(controlPath('recent_execution_receipt',true), 'ai-security?tab=evidence')
})
test('reassessment groups only matching authorized evidence and rejects stale references', () => {
  const missing = [1,2,3].map(question => ({kind:'evidence',question,candidateEvidenceIds:[2,1,3]}))
  const selected = {1:[2,1],2:[1,2],3:[3]}
  assert.deepEqual(completionGroups(missing,selected),[
    {questions:[1,2], evidenceIds:[1,2]}, {questions:[3], evidenceIds:[3]},
  ])
  assert.deepEqual(selected[1],[2,1])
  for (const ids of [[2,2],[4],[-1],[0]]) assert.equal(completionGroups(missing,{1:ids}),undefined)
  assert.equal(completionGroups([...missing,missing[0]],selected),undefined)
  assert.deepEqual(completionGroups([{kind:'manual',question:1}],selected),[])
})
test('saving reassessment cadence carries the revision and only changed fields', () => {
  const old = {revision:4,autoReassessment:true,reassessmentDays:30,refreshMode:'automatic',refreshMinutes:120}
  assert.deepEqual(refreshChanges(old,old),{revision:4})
  assert.deepEqual(refreshChanges(old,{...old,autoReassessment:false}),{revision:4,autoReassessment:false})
  assert.deepEqual(refreshChanges(old,{...old,refreshMinutes:60}),{revision:4,refreshMode:'automatic',refreshMinutes:60})
})
test('batch schedule keeps defaults, never sends file options to mixed sources, supports overnight windows', () => {
  const form = scheduleForm()
  assert.deepEqual(scheduleChanges(form,true),{})
  Object.assign(form,{windowMode:'set',start:'22:00',end:'06:00',enabled:'off',fileScan:'deep'})
  const common = {enabled:false,window:{timeZone:'Asia/Shanghai',start:'22:00',end:'06:00'}}
  assert.deepEqual(scheduleChanges(form,false),common)
  assert.deepEqual(scheduleChanges(form,true),{...common,fileScan:'deep'})
  assert.deepEqual(scheduleChanges({...form,windowMode:'clear'},false),{enabled:false,clearWindow:true})
})
test('only an unapplied schedule preview bound to every unique source and revision can be applied', () => {
  const sources = [{id:3,revision:4},{id:5,revision:1}]
  const preview = {applied:false, changed:1, items:sources.map((row,i)=>({...row,changed:i===1})).reverse()}
  assert.equal(batchMatches(preview,sources),true)
  for (const change of [{applied:true},{applied:undefined},{changed:0},{items:[]},{items:[preview.items[0],preview.items[0]]}])
    assert.equal(batchMatches({...preview,...change},sources),false)
  for (const invalid of [[],[sources[0],sources[0]],[sources[0],{id:5,revision:2}]])
    assert.equal(batchMatches(preview,invalid),false)
})
test('jurisdictions belong to the published catalog and references use credential-free HTTPS', () => {
  const catalog = ['US','CN','DE'].map(code=>({code}))
  assert.deepEqual(selectedMarkets(['US','CN','US','XX','de'],catalog),['CN','US'])
  assert.match(marketName('CN'), /中国/)
  assert.equal(publicReference('https://example.org/policy'), 'https://example.org/policy')
  for (const input of ['javascript:void(0)','http://example.org','https://user@example.org','/external'])
    assert.equal(publicReference(input),undefined)
})
test('projected activity records have readable, distinguishable labels without raw names', () => {
  assert.equal(activityLabel({id:2,name:'',kind:'ai'}),'AI 使用 #2')
  assert.equal(activityOption({id:3,name:' ',kind:'other'}),'处理活动 #3')
  assert.equal(activityOption({id:4,name:'A',kind:'internal'}),'A · 内部处理 #4')
})
test('market readiness catalog summarizes source levels and keeps provenance enums readable', () => {
  const counts = marketSummaryCounts([
    { code: 'CN', name: 'China', privacyDocuments: 2, cybercrimeDocuments: 1, sourceLevel: 'scoped_instrument', sources: [{ title: 't', sourceUrl: 'https://example.org', review: 'r' }], developments: [{ title: 'd', sourceUrl: 'https://example.org', review: 'r' }] },
    { code: 'JP', name: 'Japan', privacyDocuments: 1, cybercrimeDocuments: 1, sourceLevel: 'local_reference', sources: [{ title: 't', sourceUrl: 'https://example.org', review: 'r' }] },
    { code: 'ER', name: 'Eritrea', privacyDocuments: 0, cybercrimeDocuments: 0, sourceLevel: 'regional_guidance', sources: [] },
    { code: 'AQ', name: 'Antarctica', privacyDocuments: 0, cybercrimeDocuments: 0, sourceLevel: 'local_sources_required', sources: [] },
  ])
  assert.deepEqual(counts, { total: 4, scopedInstrument: 1, localReference: 1, regionalOnly: 1, missingLocal: 1, withDevelopments: 1 })
  assert.equal(sourceLevelLabels.scoped_instrument, '当地法规 / 指令')
  assert.equal(sourceLevelLabels.local_sources_required, '缺当地专项资料')
  assert.equal(sourceKindLabels.law, '法规')
  assert.equal(trackerStatusLabels.listed, '已收录立法')
  assert.equal(publicationReviewLabels.recorded, '已记录独立复核')
})
