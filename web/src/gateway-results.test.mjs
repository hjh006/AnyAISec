import assert from 'node:assert/strict'
import test from 'node:test'
import { contractFile, checkedRevision, compareContracts, maxContractBytes } from './runtime-contract.ts'
import { readBaseline, checkedBaseline, matchesSkill, skillTargets, targetPath } from './skill-baseline.ts'
import { isRequestReference, reservationCount, reservationPage } from './gateway-usage.ts'
import { validPage, resultSummary, resultCategories, reasonNames } from './structured-results.ts'

const hex = 'f0'.repeat(16)
const digest = hex + hex
const observedAt = '2026-01-01T02:03:04Z'
const operation = {method:'GET',routeRef:hex,deprecated:false}
const current = {keyRef:hex,complete:true,operations:[operation]}
const baseline = {deviceRef:digest,runtime:'codex',skillRef:'skill-'+hex,expectedMarkerRef:'e'.repeat(64),statementRef:digest,catalogDigest:digest}

test('runtime contract files must contain a complete result with no OpenAPI paths or repeated operations', () => {
  assert.deepEqual(contractFile(JSON.stringify(current)),current)
  for (const change of [{complete:false},{keyRef:'raw-key'},{paths:{}},{operations:[]},{operations:[operation,operation]},
    {operations:[{...operation,deprecated:undefined}]},{operations:[{...operation,path:'/docs'}]},
    {operations:[{...operation,routeRef:'/docs'}]},{operations:[{...operation,method:'CUSTOM'}]}]) {
    assert.equal(contractFile(JSON.stringify({...current,...change})),undefined)
  }
  assert.equal(contractFile(' '.repeat(maxContractBytes)+JSON.stringify(current)),undefined)
  assert.equal(contractFile(JSON.stringify(current).replace('"complete":','"complete":false,"complete":')),undefined)
})

test('a rotated route key makes otherwise identical route references incomparable', () => {
  const next = {...current, operations:[{...operation,deprecated:true},{...operation,method:'HEAD'}]}
  assert.deepEqual(compareContracts(current,next),{added:1,removed:0,changed:1,deprecated:1,changedKey:false})
  assert.deepEqual(compareContracts(current,{...next,keyRef:'0'.repeat(32)}),{added:2,removed:1,changed:0,deprecated:1,changedKey:true})
  assert.deepEqual(compareContracts(next,current),{added:0,removed:1,changed:1,deprecated:0,changedKey:false})
})

test('a retired contract retains its projection and revision, but a record for another source must be refused', () => {
  const result = {...current,sourceId:21,revision:13,active:false,updatedAt:observedAt}
  assert.deepEqual(checkedRevision(result,21),result)
  assert.throws(() => checkedRevision(result,22))
  for (const change of [{revision:0},{revision:1.2},{sourceId:'21'},{updatedAt:'yesterday'},{active:'true'},{notes:[]}]){
    assert.throws(() => checkedRevision({...result,...change},21))
  }
})

test('skill baselines accept only the six result fields and lowercase HMAC references', () => {
  assert.deepEqual(readBaseline(JSON.stringify(baseline)),baseline)
  for (const change of [{runtime:'other'},{statementRef:hex},{skillRef:'skill-name'},{deviceRef:digest.toUpperCase()},
    {file:'package.zip'},{markerDigest:digest},{catalogDigest:undefined}]){
    assert.equal(readBaseline(JSON.stringify({...baseline,...change})),undefined)
  }
  assert.equal(readBaseline(' '.repeat(4096)+JSON.stringify(baseline)),undefined)
})

test('skill selection excludes pre-result observations, preserves source identity and separates expected and observed markers', () => {
  const observation = {sourceId:2,deviceRef:digest,resultProtocol:1,observedAt,fresh:true,sourceActive:true,
    skills:[{name:baseline.skillRef,runtime:'codex',markerDigest:digest},{name:'legacy',runtime:'codex'}]}
  const rows = skillTargets([observation,{...observation,sourceId:3,fresh:false},
    {...observation,sourceId:4,sourceActive:false},{...observation,sourceId:5,resultProtocol:0}])
  assert.equal(rows.length,3)
  assert.deepEqual(rows.map(t=>t.current),[true,false,false])
  assert.equal(targetPath(rows[0]),'2/'+digest+'/codex/'+baseline.skillRef)
  assert.ok(matchesSkill(rows[0],baseline))
  assert.notEqual(rows[0].markerDigest,baseline.expectedMarkerRef)
  assert.equal(matchesSkill(rows[0],{...baseline,runtime:'claude'}),false)
  const saved = {...baseline,revision:3,sourceId:2,publishedRevision:10,active:true,updatedAt:observedAt}
  assert.deepEqual(checkedBaseline(saved,rows[0]),saved)
  assert.equal(checkedBaseline(saved,rows[1]),undefined)
  const retired = {...saved,active:false,publishedRevision:0,statementRef:'',expectedMarkerRef:'',catalogDigest:''}
  assert.deepEqual(checkedBaseline(retired,rows[0]),retired)
  assert.equal(checkedBaseline({...retired,active:true},rows[0]),undefined)
  assert.equal(checkedBaseline({...saved,active:false},rows[0]),undefined)
})

test('usage accepts supported request IDs and query aliases only', () => {
  for (const v of ['',hex,digest,'call-'+hex,'group-'+hex]) assert.ok(isRequestReference(v))
  for (const v of ['test-id','call-'+digest,hex.toUpperCase(),'group-'+hex+' ','https://example.invalid']) assert.equal(isRequestReference(v),false)
})

test('reservation look-ahead keeps the last record available without inventing an extra page', () => {
  const input = Array.from({length:reservationCount+1},(_,i) => {
    const id = (i+1).toString(16).padStart(32,'0')
    return {id,requestId:'call-'+id,state:'reserved',reservedTokens:0,chargedBoundTokens:null}
  })
  const first = reservationPage(input,'')
  assert.equal(first.next,input.at(-2).id)
  assert.equal(first.rows.length,reservationCount)
  const last = reservationPage(input.slice(-1),first.next)
  assert.equal(last.next,'')
  assert.deepEqual([...first.rows,...last.rows],input)
  assert.equal(reservationPage(first.rows,'').next,'')
  assert.throws(()=>reservationPage([input[0],input[0]],''))
  assert.throws(()=>reservationPage([input[0]],first.next))
  assert.throws(()=>reservationPage([{...input[1],requestId:input[0].requestId}],''))
})

test('structured results preserve zero usage and classify operational checks separately from calls', () => {
  const result = {eventId:hex,observedAt,decision:'allow',kind:'model',stage:'completed',code:'allowed',execution:{attempted:true,outcome:'succeeded'},
    usage:{inputTokens:0,outputTokens:0,totalTokens:0}}
  const page = {items:[{id:4,result}],nextCursor:4,hasMore:false}
  assert.equal(validPage(page,0),true)
  assert.equal(resultSummary(result),'0 Token')
  assert.equal(resultSummary({kind:'openapi_scan',checkedCount:6,failedCount:1}),'检查 6 · 命中 0 · 失败 1')
  assert.equal(resultCategories(['email','phone']),'电子邮箱、电话')
  assert.equal(reasonNames.tool_argument_denied,'工具参数受限')
  assert.equal(validPage({...page,items:[],nextCursor:4},4),true)
  assert.equal(validPage({...page,items:[],nextCursor:4,hasMore:true},4),false)
  assert.equal(validPage(page,4),false)
  assert.equal(validPage({...page,nextCursor:5},0),false)
  assert.equal(validPage({...page,items:[null]},0),false)
  assert.equal(validPage({...page,items:[{id:4,result:{...result,eventId:undefined}}]},0),false)
})

test('versioned contracts reject unrelated rule data and compare changed declarations',()=>{
 const id='GET:'+hex
 const review={engine:'openapi-review-v1',versionRef:digest,digest,operations:{[id]:{auth:'anonymous',sensitive:2,rules:['sensitive_response_auth'],digest}}}
 const result={...current,review}
 assert.deepEqual(contractFile(JSON.stringify(result)),result)
 const changed=structuredClone(result)
 changed.review.operations[id].digest='1'.repeat(64)
 assert.equal(compareContracts(result,changed).changed,1)
 for(const op of [{path:'/private'},{digest:'private'},{rules:['freeform']},{rules:[]},{auth:'required'},{sensitive:0}]){
   const bad=structuredClone(result)
   Object.assign(bad.review.operations[id],op)
   assert.equal(contractFile(JSON.stringify(bad)),undefined)
 }
 assert.equal(contractFile(JSON.stringify({...current,review:{...review,operations:{}}})),undefined)
})
