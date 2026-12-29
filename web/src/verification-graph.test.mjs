import assert from 'node:assert/strict'
import test from 'node:test'
import { graphRows, matchesGraph } from './verification-graph.ts'
import { recommendationLinks } from './ai-verification-report.ts'
const report = { runId: 41, digest:'a'.repeat(64),graphDigest:'b'.repeat(64),graphNodes:2,graphEdges:1 }
const doc={ id:'d',kind:'document',status:'active',policyRef:'~'+'a'.repeat(38) }
const edge={from:'a',to:'d',relation:'application_document',basis:'catalog'}
const time='2026-12-18T02:00:00Z'
const view={digest:report.graphDigest,reportDigest:report.digest,snapshot:{
  runId:41,version:'v1',inspection:'i',engine:'e',behavior:'b',observation:'o',
  stepLimit:2000,taskLimit:96,receiptLimit:256,nodeLimit:512,edgeLimit:1536,
  graph:{hours:24,generatedAt:time,revision:2,catalogSource:'published',truncated:false,scannedSteps:0,verifiedSteps:0,
    nodes:[doc,{id:'a',kind:'application',status:'active'}],edges:[edge]}},
  diff:{against:0,asOf:time,revision:3,catalog:'published',truncated:false,rulesChanged:false,onlyOriginal:['a'],
    onlyCompared:[],changed:[{...doc,policyRef:'~'+'b'.repeat(38)}],originalEdges:[edge],comparedEdges:[]}}
test('frozen graph distinguishes ACL changes from membership in a different sample',()=>{
  assert.ok(matchesGraph(view,report,0))
  assert.equal(matchesGraph(view,report,4),false)
  assert.equal(matchesGraph(view,report,-1),false)
  assert.ok(matchesGraph({...view,diff:undefined},report,-1))
  assert.equal(graphRows(view,true).length,3)
  assert.match(graphRows(view,true)[0].detail,/配置引用变化/)
  assert.match(graphRows(view,false)[2].detail,/目录声明/)
})
test('misbound and dangling graph changes are rejected before rendering',()=>{
  for(const change of [{against:41},{originalEdges:[]},{onlyOriginal:['z']},{changed:[{...doc,id:'z'}]},{changed:[{...doc,policyRef:'raw'}]}]){
    assert.equal(matchesGraph({...view,diff:{...view.diff,...change}},report,0),false)
  }
  assert.equal(matchesGraph(view,{...report,digest:'c'.repeat(64)},0),false)
  assert.equal(matchesGraph(view,{...report,graphNodes:3},0),false)
})
test('task links honor current evidence availability',()=>{
  const missing = recommendationLinks({role:'behavior',taskId:'a'},{tasks:[]})
  assert.ok(!missing.some(item=>item.path.includes('task=')))
  assert.ok(recommendationLinks({role:'behavior',taskId:'a'},{tasks:['a']}).some(item=>item.path.includes('task=a')))
})
