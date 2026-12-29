import assert from 'node:assert/strict'
import test from 'node:test'
import {
  aidrTabs, tracewingTabs, validSnapshot, validTracewing, eventIndex, caseActionAllowed, timeline, filteredEvents,
  caseReport, resolveInvestigation, sourceSummary, tracewingHref, validAutomation, validCase, controlTarget,
  closureOptions, closureHint, caseStatusLabel,
} from './aidr.ts'
import { activeWorkspaceNavigation, workspaceProductPath, workspaceNavigationEntries, navigationRank } from './navigation.ts'

const at = '2026-12-22T03:14:15Z'
const later = '2026-12-22T03:14:17Z'
const entityRef = '4'.repeat(64)
const e = { id: 'external:1', source: 'identity', kind: 'identity_risk', severity: 'P1', observedAt: at, entityRef, sourceId: 2 }
const activity = { ...e, id: 'external:2', source: 'coding', kind: 'process_start', severity: 'P3', observedAt: later, sourceId: 3 }
const f = {
  key: 'f'.repeat(64), rule: 'device_risk_with_ai', title: '相邻告警', impact: '有待核实', recommendation: '核对来源',
  retest: '跟踪回执', evidence: [activity.id, e.id], severity: 'P1', at: later, entityRef,
}
const base = {
  hours: 24, generatedAt: later, truncated: false, canConfigure: false, canOperate: false, scannedSteps: 0, verifiedSteps: 0,
  events: [activity, e], findings: [f],
}
const aidr = { ...base, policy: { current: true, settings: { mode: 'monitor' } }, proofs: [] }
const investigation = { mode: 'rules', steps: [{role: '证据核验', summary: '两项事件', evidence: [e.id, activity.id]}], focus: '核对活动时间', gaps: null }
const record = {
  id: 5, revision: 1, createdAt: later, updatedAt: later, automatic: false, status: 'open', events: [...base.events],
  finding: f, investigation,
}
const followUp = { result: 'passed', runId: 3, at: later, sampled: 2, followUp: 'recurring' }
const tw = { ...base, cases: [record], casesLimited: false, automation: { revision: 0, enabled: false } }
const control = {
  id: 'control:1', source: 'control', kind: 'identity_gap', control: 'identity_gap', severity: 'P2', observedAt: at,
  entityRef: 'b'.repeat(64), applicationRef: 'app-1',
}
const checked = { ...f, key: 'a'.repeat(64), severity: 'P2', entityRef: control.entityRef, evidence: [control.id], rule: control.control }

test('AIDR 与 Osiris 可独立进入，工作台之间只传递线索引用和观测范围', () => {
  assert.deepEqual(Object.keys(aidrTabs), ['findings', 'events', 'response', 'sources'])
  assert.deepEqual(Object.keys(tracewingTabs), ['cases', 'checks', 'findings', 'automation'])
  for (const [path, label, tabs] of [['aidr','AIDR',aidrTabs], ['osiris','Osiris',tracewingTabs]]) {
    const group = activeWorkspaceNavigation(path, 'viewer').group
    assert.equal(group.id, path)
    assert.equal(group.label, label)
    const entries = workspaceNavigationEntries(group)
    assert.deepEqual(entries.map(item => item.label), Object.values(tabs))
    assert.equal(navigationRank(entries[0], label.toLowerCase()), 0)
    const aliases = path === 'aidr' ? ['ai-security/aidr'] : ['tracewing', 'ai-security/tracewing', 'spear-of-judgment']
    for (const [index, tab] of Object.keys(tabs).entries()) {
      const canonical = path + '?tab=' + tab + '&key=' + f.key + '&hours=168&workflow=security'
      const bookmarks = aliases.map(alias => alias + canonical.slice(path.length))
      for (const old of bookmarks) assert.equal(workspaceProductPath(old), canonical)
      assert.equal(workspaceProductPath(canonical), canonical)
      for (const role of ['owner', 'operator', 'reviewer', 'viewer']) {
        for (const route of [canonical, ...bookmarks]) {
          const link = activeWorkspaceNavigation(route, role)
          assert.equal(link.item.path, index ? path + '?tab=' + tab : path)
          assert.equal(link.group.id, path)
          assert.equal(link.item.label, tabs[tab])
        }
      }
    }
    for (const alias of aliases) {
      assert.equal(workspaceProductPath(alias), path)
      assert.equal(workspaceProductPath(alias + '-other'), alias + '-other')
    }
  }
  const link = tracewingHref('#/demo/', f, 168)
  assert.equal(link, '#/demo/osiris?tab=findings&key=' + f.key + '&hours=168')
  assert.equal(link.includes(entityRef), false)
  assert.equal(resolveInvestigation(tw, f.key).record.id, record.id)
  assert.equal(resolveInvestigation(tw, 'missing'), undefined)
  assert.equal(resolveInvestigation({...tw, cases: []}, f.key).record, undefined)
})

test('调查模块的英文全名与中文搜索词都能找到同一入口', () => {
  const entry = activeWorkspaceNavigation('osiris', 'owner').item
  assert.equal(entry.group, 'Osiris')
  assert.equal(navigationRank(entry, '审判之矛'), -1)
  assert.equal(navigationRank(entry, 'Spear of Judgment'), -1)
  for (const q of ['Osiris', '奥西里斯', 'tracewing']) {
    assert.ok(navigationRank(entry, q) >= 0)
  }
})

test('正确区分 AIDR 响应和 Osiris 调查接口，拒绝时段错位、缺失来源或不完整回执', () => {
  assert.equal(validSnapshot(aidr,24), true)
  assert.equal(validTracewing(tw,24), true)
  assert.equal(validSnapshot(tw,24), false)
  assert.equal(validTracewing(aidr,24), false)
  assert.equal(validSnapshot(aidr,168), false)
  assert.equal(validTracewing(tw,168), false)
  assert.equal(validSnapshot({...aidr, events: [], findings: []},24), true)
  assert.equal(validTracewing({...tw, events: [], findings: []},24), true)
  for (const changes of [
    { verifiedSteps: 1 }, { generatedAt: 'invalid' }, { events: [e, e] }, { events: [e] }, { events: [{...activity, entityRef: 'other'}, e] },
    { findings: [f, f] }, { findings: [{...f, key: 'invalid'}] }, { findings: [{...f, evidence: ['other']}] },
    { events: [{...e, defenseCaseId: 1}, activity] }, { events: [e, {...activity, source: 'gateway', kind: 'allowed'}] },
    { events: [e, {...activity, source: 'constructor'}] }, { events: [e, {...activity, observedAt: '2026-02-30T12:00:00Z'}] },
  ]) {
    assert.equal(validSnapshot({...aidr,...changes},24), false, JSON.stringify(changes))
    assert.equal(validTracewing({...tw,...changes},24), false, JSON.stringify(changes))
  }
})

test('防护核验独立工作，不会混入终端与网关事实', () => {
  const onlyControl = { events: [control], findings: [checked] }
  assert.equal(validTracewing({...tw, ...onlyControl, cases: []},24), true)
  assert.equal(validSnapshot({...aidr, ...onlyControl},24), false)
  assert.equal(validTracewing({...tw, events: [{...control, kind: 'control_verified', severity: 'P3'}], findings: []},24), true)
  assert.equal(validTracewing({...tw, events: [{...control, source: 'browser'}], findings: [checked]},24), false)
  assert.equal(validTracewing({...tw, events: [{...control, kind: 'process_stop'}], findings: [checked]},24), false)
  assert.equal(controlTarget('identity_gap'),'ai-security?section=principals')
  assert.equal(controlTarget('tool_gap'),'ai-security?section=tools')
  assert.equal(controlTarget('gateway_drift'),'ai-gateway')
  assert.equal(controlTarget('receipt_gap'),'ai-security/continuous-verification')
})

test('来源统计保留零观测项，筛选与证据时间线顺序相互独立', () => {
  assert.deepEqual(timeline(f,eventIndex(base.events)), [e, activity])
  assert.deepEqual(base.events,[activity,e])
  assert.equal(sourceSummary(base.events).length, 8)
  assert.equal(sourceSummary(base.events).find(row => row.source === 'browser').latest, '')
  assert.equal(sourceSummary(base.events).find(row => row.source === 'coding').latest, later)
  assert.deepEqual(filteredEvents(base.events,'coding','',''),[activity])
  assert.deepEqual(filteredEvents(base.events,'','P1','#2'),[e])
  assert.deepEqual(filteredEvents(base.events,'identity','P3',''),[])
  assert.deepEqual(filteredEvents(base.events,'','','发现进程'),[activity])
  assert.deepEqual(filteredEvents(base.events,'','', entityRef),base.events)
})

test('调查快照须有匹配证据，自动调查版本不可倒退为负数', () => {
  assert.equal(validCase(record),true)
  assert.equal(validCase({...record, status:'review', verification: followUp}),true)
  assert.equal(validCase({...record, investigation:{...investigation, steps:[{role:'核验',summary:'不足',evidence:null}]}}),true)
  assert.equal(validCase({...record, investigation:{...investigation, steps:[{role:'核验',summary:'引用错误',evidence:['other']}]}}),false)
  for (const changes of [{events:[]},{id:0},{revision:0},{status:'missing'}, {verification:{...followUp,followUp:'false_positive'}},{verification:{...followUp, sampled:-1}}]) {
    assert.equal(validCase({...record,...changes}),false)
  }
  assert.equal(validAutomation({revision:0,enabled:false}),true)
  assert.equal(validAutomation({revision:1,enabled:true,workerRetryAt:later,nextRunAt:at}),true)
  assert.equal(validAutomation({revision:-1,enabled:true}),false)
  assert.equal(validAutomation({revision:1,enabled:'false'}),false)
  assert.equal(validAutomation({revision:1,enabled:true,lastRunAt:'yesterday'}),false)
})

test('仅已复测的待复核记录可结案，结案记录必须先重开', () => {
  const reviewed = {...record, status:'review',verification:followUp}
  const closed = {...reviewed,status:'closed',resolution:'accepted_risk'}
  for (const c of [record,reviewed,closed]) {
    for (const action of ['retest','close','reopen']) assert.equal(caseActionAllowed(c, action, false),false)
  }
  assert.equal(caseActionAllowed(record,'close',true),false)
  assert.equal(caseActionAllowed({...record,status:'review'},'close',true),false)
  assert.equal(caseActionAllowed(reviewed,'close',true),true)
  assert.equal(caseActionAllowed(closed,'retest',true),false)
  assert.equal(caseActionAllowed(closed,'reopen',true),true)
  assert.equal(caseActionAllowed(record,'retest',true),true)
})

test('草稿策略回归通过且复核未再命中才能确认已核验修复，证据不足时提示结案限制', () => {
  assert.deepEqual(closureOptions(undefined), [])
  for (const result of ['passed','failed','incomplete']) {
    for (const state of ['no_longer_detected','still_present','observed','insufficient','recurring']) {
      const verification = {...followUp, result, followUp:state}
      const verified = result === 'passed' && state === 'no_longer_detected'
      const options = closureOptions(verification)
      assert.equal(options.includes('verified'), verified)
      assert.match(closureHint(verification), /^草稿策略回归/)
      assert.equal(closureHint(verification).includes('尚不能确认修复'), !verified)
      const c = {...record,status:'closed', verification}
      assert.equal(validCase({...c,resolution:'verified'}), verified)
      for (const resolution of ['accepted_risk','false_positive']) {
        assert.ok(options.includes(resolution))
        assert.ok(validCase({...c, resolution}))
      }
    }
  }
})

test('调查结论在快照、列表和导出中一致，重新打开后不再展示旧结论', () => {
  const closed = {...record,status:'closed',verification:{...followUp, followUp:'no_longer_detected'}}
  for (const [resolution, label] of [['accepted_risk','接受风险'],['false_positive','误报'],['verified','已核验修复']]) {
    const c = {...closed,resolution}
    assert.ok(validTracewing({...tw,cases:[c]},24))
    assert.equal(caseStatusLabel(c),'已结案 · ' + label)
    assert.ok(caseReport(c).includes('已结案 · ' + label))
    assert.equal(validCase({...c,status:'review'}),false)
    assert.equal(validCase({...c,status:'open'}),false)
    assert.equal(validCase({...c,verification:undefined}),false)
    const reopened = {...c,status:'open',resolution:undefined}
    assert.ok(validCase(reopened))
    assert.equal(caseStatusLabel(reopened),'调查中')
    assert.ok(!caseReport(reopened).includes(label))
  }
  for (const resolution of [undefined,'',null,'unknown','constructor']) {
    assert.equal(validTracewing({...tw,cases:[{...closed,resolution}]},24),false)
  }
})

test('脱敏文本只选择可见字段，策略通过不掩盖事件再次出现', () => {
  const output = caseReport({...record, verification:followUp, token:'secret_value', investigation:{...investigation, prompt:'secret_prompt'}})
  assert.match(output, /^Osiris +· +安全调查记录 #/)
  assert.doesNotMatch(output, /tracewing|spear of judgment/i)
  assert.ok(output.indexOf(e.id) < output.indexOf(activity.id))
  assert.ok(!output.includes(entityRef))
  assert.doesNotMatch(output,/secret_/)
  assert.match(output,/草稿策略回归 #3 +通过/)
  assert.match(output,/再次出现同类线索/)
  assert.match(output,/不能证明线上策略已生效或本次事件已修复/)
  assert.match(caseReport(record),/尚未关联草稿策略回归记录/)
  assert.doesNotMatch(output,/工作区验证|工作区复测/)
})
