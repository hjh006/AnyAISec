import test from 'node:test'
import assert from 'node:assert/strict'
import { submitted, rejectedEvents, qualityTotals, ratio, scopedTrace, executionPath } from './defense-operations.ts'
import { interpret, examples, answer } from './defense-brief.ts'

test('collection counts do not double-count limited inspections, failed envelopes or duplicate retries',()=>{
  const row={accepted:10,duplicates:7,rejected:2,invalid:1,unsupported:3,outsideWindow:4,failed:5,unreadable:3,checked:8,limited:2,batches:8}
  const q=qualityTotals([row,row])
  assert.equal(rejectedEvents(q),20)
  assert.equal(submitted(q),54)
  assert.equal(ratio(q.checked,q.accepted),'80%')
  assert.equal(ratio(0,0),'—')
  assert.equal(ratio(1,99999),'<0.1%')
  assert.equal(ratio(99998,99999),'>99.9%')
})

test('later arrivals cannot support an earlier value match even if their business time sorts first',()=>{
  const a={from:12,to:15,category:'email'}
  const b={from:17,to:15,category:'phone'}
  const view={trace:[{id:17},{id:12},{id:15}],traceAnchor:15,later:[17],valueMatches:[a,b]}
  const atHit=scopedTrace(view,false)
  assert.deepEqual(atHit.links,[a])
  assert.equal(atHit.steps.get(15),2)
  assert.deepEqual(scopedTrace(view,true).links,[a,b])
  assert.equal(view.trace.length,3)
})

test('independent reports do not attest to gateway enforcement or output delivery',()=>{
  const denial={stage:'decision',decision:'deny',attempted:false,outcome:'not_attempted'}
  assert.equal(executionPath(denial,false)[2].label,'报告拒绝')
  assert.equal(executionPath(denial,true)[2].label,'调用前阻断')
  const blocked=executionPath({...denial,stage:'completed',outcome:'blocked_output',attempted:true},true)
  assert.equal(blocked[1].label,'已尝试')
  assert.equal(blocked[2].label,'输出被拦截')
  assert.equal(executionPath({...denial,decision:'allow'},true)[1].label,'缺少回执')
})

test('operational questions are closed, scoped and read-only',()=>{
  for(const [key,value] of Object.entries(examples)) assert.deepEqual(interpret(value),{intent:key},value)
  assert.deepEqual(interpret('隔离凭据 ＃５ 影响哪些任务？'),{intent:'impact',credentialId:5})
  assert.deepEqual(interpret('预警 #9 怎么处理？'),{intent:'plan',caseId:9})
  assert.deepEqual(interpret('下一步呢？',{intent:'plan',caseId:4}),{intent:'plan',caseId:4})
  assert.deepEqual(interpret('评估所有凭据',{intent:'impact',credentialId:7}),{intent:'impact'})
  for(const q of ['直接隔离凭据 #8','发邮件给负责人','上月敏感数据','近 90 天的预警','隔离 #8','凭据 #0 影响','预警 #7 和凭据 #9 如何处理','提供密钥']) assert.equal(typeof interpret(q),'string',q)
})

test('no samples, declared permissions and manual conclusions stay distinct from confirmed incidents',()=>{
  assert.match(answer({intent:'sensitive',counts:{attempted:0}}).steps[0],/证据不足/)
  assert.match(answer({intent:'permissions',counts:{highImpactTools:1}}).scope,/不等于已越权/)
  assert.match(answer({intent:'quality',counts:{accepted:0,checked:0}}).scope,/只统计已到达/)
  const brief=answer({intent:'benign',counts:{reviewedCases:7,benign:2},decisions:[{caseId:8,signal:'acl',reviewed:4,benign:2}]})
  assert.match(brief.rows[0].detail,/50%/)
  assert.equal(brief.rows[0].caseId,8)
})

test('an ambiguous identifier or unsupported period never silently narrows an investigation',()=>{
  for(const q of ['隔离凭据 #5 和 #6 的影响','凭据5和凭据6影响','预警#6、7如何处理','预警5.1复测','凭据-5影响','凭据 # 影响','立即放行','隔离凭据#5','解除隔离凭据5','24小时和7天采集质量','今天的误报']) assert.equal(typeof interpret(q),'string',q)
  assert.deepEqual(interpret('凭据24h有多少任务受影响'),{intent:'impact'})
  assert.deepEqual(interpret('过去一天哪些应用用到了机密数据'),{intent:'sensitive'})
  assert.deepEqual(interpret('预警近一周的误报'),{intent:'benign'})
  assert.deepEqual(interpret('评估凭据#5近24h影响'),{intent:'impact',credentialId:5})
})

test('confidential-only questions, stale gateway evidence and per-application ACL gaps remain explicit',()=>{
  const b={intent:'sensitive',counts:{attempted:4,confidential:1,classified:3,flaggedApplications:2,unmatchedExecutions:1,unmatchedSensitive:1},
    apps:[{id:'ordinary',sensitive:2,confidential:0,executions:2},{id:'secret',sensitive:1,confidential:1,executions:2}]}
  const a=answer(b,'哪些应用处理了机密数据')
  assert.deepEqual(a.rows.map(r=>r.application),['secret'])
  assert.match(a.scope,/无法匹配/)
  assert.deepEqual(answer(b).rows.map(r=>r.application),['secret','ordinary'])
  assert.equal(b.apps[0].id,'ordinary')
  const r=answer({intent:'knowledge',counts:{documents:2,documentGaps:1},documents:[{id:'shared',application:'b',base:'kb',reason:'no_principal'}]})
  assert.equal(r.rows[0].application,'b')
  assert.match(r.rows[0].detail,/双向授权/)
})

test('the assistant states missing evidence and ties an action plan to a specific case',()=>{
  assert.match(answer({intent:'sensitive',counts:{}}).summary,/暂时无法判断/)
  assert.match(answer({intent:'benign',counts:{}}).summary,/无法计算/)
  assert.match(answer({intent:'quality',counts:{}}).scope,/无法计算采样覆盖/)
  const summary=answer({intent:'overview',counts:{activeCases:1,criticalCases:1,activeHolds:0},cases:[{id:33,signal:'acl',origin:'gateway'}]})
  assert.match(summary.scope,/#33/)
  assert.match(summary.summary,/没有凭据被隔离/)
  const active=answer({intent:'overview',counts:{activeCases:3,criticalCases:3,activeHolds:2,unverifiedHolds:1}})
  assert.match(active.summary,/其中 1 个尚未见实际拒绝回执/)
})
