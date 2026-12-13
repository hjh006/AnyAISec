import assert from 'node:assert/strict'
import test from 'node:test'
import { catalogArguments, catalogApprovalRequest, approvalSelection } from './catalog-approval.ts'
import { buildAIApprovalReviewPlan, sameAIApprovalBinding } from './ai-security-approvals.ts'
import { parseRecipe, readRecipe, regressionFamily } from './regression-recipes.ts'
import { gatewayBindings, matchesPlan, parseRegistration, slotLabels } from './ai-onboarding.ts'
import { preparationForm, preparationRequest, validatePreparation } from './ai-preparation.ts'

const now=Date.parse('2026-05-01T01:00:00Z')
const iso=seconds=>new Date(now+seconds*1000).toISOString()
const digest='be'.repeat(32)
const tool={id:'t',highImpact:true,actions:['review'],targets:['first','fixed-target'],
  allowedArguments:{'𐀀':['never','confirmed'],'私':['keep','change'],mode:['preview','commit']},requiredArguments:['mode']}
const configuration={tools:[tool],principals:[{id:'p'}],applications:[{id:'app'}]}
const draft={kind:'tool',principalId:'p',applicationId:'app',toolId:'t',requestId:'a'.repeat(32),action:'review',
  target:'fixed-target',argumentsJSON:JSON.stringify({mode:'commit','𐀀':'confirmed'}),issuedAt:iso(-10),expiresAt:iso(250)}

test('tool approval uses Go byte-order keys and one-based indices, never the selected target or value',()=>{
  assert.deepEqual(catalogArguments(tool).map(item=>item.key),['mode','私','𐀀'])
  const projection=catalogApprovalRequest(draft,configuration,now)
  assert.equal(projection.targetRef,2)
  assert.deepEqual(projection.argumentRefs,[{key:1,value:2},{key:3,value:2}])
  assert.doesNotMatch(JSON.stringify(projection),/fixed-target|commit|confirmed|arguments|𐀀/)
  const result={...projection,configurationRevision:14}
  const bundle={configuration,revision:14}
  assert.deepEqual(approvalSelection(result,bundle),{target:draft.target,arguments:JSON.parse(draft.argumentsJSON)})
  for (const delta of [{configurationRevision:13},{toolId:'another'},{action:'unknown'},{targetRef:0},{targetRef:3},
      {argumentRefs:[]},{argumentRefs:[{key:1,value:2,raw:true}]},{argumentRefs:[{key:1,value:1},{key:1,value:1}]}]) {
    assert.equal(approvalSelection({...result,...delta},bundle),undefined)
  }
})
test('tool approval rejects unregistered selections, expired grants and unbounded durations',()=>{
  for(const delta of [{kind:'model'},{approvalId:'123'},{requestId:'local-request'},{applicationId:'new-app'},{principalId:'other'},
    {target:'unregistered'},{expiresAt:iso(0)},{expiresAt:iso(901)},{issuedAt:iso(300)},
    {argumentsJSON:'{}'},{argumentsJSON:'{"mode":"other"}'},{argumentsJSON:'{"mode":"commit","detail":"x"}'}]) {
    assert.throws(()=>catalogApprovalRequest({...draft,...delta},configuration,now))
  }
})
test('approval readback compares projected references as well as the resolved request binding',()=>{
  const row={...catalogApprovalRequest(draft,configuration,now),status:'proposed',configurationRevision:14,
    id:5,catalogDigest:digest,requestDigest:'0'.repeat(64)}
  const resolved={...row,...approvalSelection(row,{configuration,revision:14})}
  const plan=buildAIApprovalReviewPlan(resolved,{id:'5',decision:'approved',note:'evidence_reviewed'},14,now)
  assert.equal(sameAIApprovalBinding(plan.record,{...resolved,status:'approved'}),true)
  assert.equal(sameAIApprovalBinding(plan.record,{...resolved,targetRef:1}),false)
  assert.equal(sameAIApprovalBinding(plan.record,{...resolved,argumentRefs:[{key:1,value:1}]}),false)
})
test('regression files contain only synthetic baseline cases or issued identifiers',()=>{
  const probe={id:'c1',name:'Synthetic',dimension:'input',riskTags:['limit'],probe:'probe1',expectedOutcome:'allow'}
  const baseline={packId:'baseline',version:'1.0.0',riskTags:['limit'],requiredDimensions:['input'],cases:[probe]}
  const issued='~'+'a'.repeat(37)+'g'
  assert.deepEqual(readRecipe(baseline,baseline),baseline)
  assert.ok(readRecipe({...baseline,resultVersion:1,packId:issued,version:issued,digest,cases:[{...probe,id:issued,nameRef:issued}]},baseline))
  assert.ok(parseRecipe(JSON.stringify({...baseline,cases:[{...probe,expectedOutcome:'deny'}]}),baseline))
  for(const change of [{version:'test'},{packId:'other'},{packId:issued},{notes:'raw'},{riskTags:['unknown']},{cases:[probe,probe]},
    {cases:[{...probe,name:'a prompt'}]},{cases:[{...probe,request:{}}]},{cases:[{...probe,probe:'arbitrary'}]}]) {
    assert.equal(readRecipe({...baseline,...change},baseline),undefined)
  }
  assert.equal(parseRecipe(' '.repeat(262145),baseline),undefined)
})
test('setup preserves catalog slots and binds only authorized application and principal pairs',()=>{
  assert.deepEqual(slotLabels({applications:[{id:'app1',enabled:false},{},{id:'app3'}]}).applications,['app1','','app3'])
  const setup={applications:[{application:1,candidates:[2]},{application:3,candidates:[2,4]}]}
  assert.deepEqual(gatewayBindings(setup,{1:4,3:2,5:1}),[{application:3,principal:2}])
})
test('customer receipt registration detects duplicate aliases, duplicate digests, stale versions and plain tokens',()=>{
  const plan={publishedRevision:2,needsBinding:[1,2],remainingSlots:2,assignments:[]}
  const binding={application:1,tokenDigest:digest}
  const input={publishedRevision:2,bindings:[binding]}
  assert.deepEqual(parseRegistration(JSON.stringify(input),plan),input.bindings)
  for(const delta of [{publishedRevision:1},{token:'raw'},{bindings:[]},{bindings:[{...binding,application:3}]},
    {bindings:[{...binding,token:'raw'}]},{bindings:[binding,{...binding,application:2}]},{bindings:[binding,binding]}]){
    assert.equal(parseRegistration(JSON.stringify({...input,...delta}),plan),undefined)
  }
  assert.equal(parseRegistration(JSON.stringify(input),{...plan,remainingSlots:0}),undefined)
  assert.equal(matchesPlan(input.bindings,{...plan,assignments:[{application:2}]},plan),false)
  assert.equal(matchesPlan(input.bindings,{...plan,assignments:[{application:1}]},plan),true)
})
const draftSetup={revision:9,models:[{model:2,needsTerms:true,needsPin:true,openaiChat:false}],
  principalsNeedingLeases:[1],documentsNeedingLeases:[2],documentsNeedingPins:[2],toolsNeedingTerms:[3],scannerCount:0}
test('preparation only emits selected controls and never treats unsigned terms as a grant',()=>{
  const form=preparationForm()
  assert.equal(validatePreparation(form,draftSetup,now),'')
  const empty=preparationRequest(form,draftSetup)
  for (const field of ['leases','terms','scans','trustedScanners','documents','models','openaiChat']) assert.deepEqual(empty[field],[])
  form.models=[2];form.termsDigest=digest;form.termsExpiry=iso(900)
  assert.ok(validatePreparation(form,draftSetup,now))
  form.accepted=true
  form.documents=[2];form.principals=[1];form.leaseExpiry=iso(600)
  form.documentHashes[2]=digest
  assert.equal(validatePreparation(form,draftSetup,now),'')
  assert.deepEqual(preparationRequest(form,draftSetup).terms,[{models:[2],tools:[],zeroRetentionNoTraining:true,evidenceSha256:digest,expiresAt:iso(900)}])
  for (const change of [{principals:[3]},{documents:[2,2]},{leaseExpiry:iso(0)},{termsExpiry:iso(0)},
    {termsDigest:'raw'},{packId:0},{documentHashes:{3:digest}},{models:[1]},{tools:[2]}]) {
    assert.ok(validatePreparation({...form,...change},draftSetup,now))
  }
})
test('model scans require approved trust, a version pin and the signed validity window',()=>{
  const form=preparationForm()
  form.scans[2]={report:digest,outcome:'completed_pass',scannedAt:iso(-30),expiresAt:iso(300),signature:digest+digest}
  assert.ok(validatePreparation(form,draftSetup,now))
  form.pins[2]={version:'1.0',artifact:'artifact-id',digest}
  assert.ok(validatePreparation(form,draftSetup,now))
  form.scanner={id:'scanner',publicKey:digest,profileSha256:digest,trusted:true}
  assert.equal(validatePreparation(form,draftSetup,now),'')
  const body=preparationRequest(form,draftSetup)
  assert.equal(body.models[0].sourceRef,'artifact:artifact-id')
  assert.equal(body.scans[0].reportSha256,digest)
  form.scans[2].expiresAt=iso(8*86400)
  assert.ok(validatePreparation(form,draftSetup,now))
  form.scans[2].expiresAt=iso(300)
  form.scans[2].scannedAt='2026-04-31T00:59:30Z'
  assert.ok(validatePreparation(form,draftSetup,now))
  form.scans[2].scannedAt=iso(-30)
  assert.equal(validatePreparation(form,draftSetup,now),'')
  form.pins[2].artifact='api-key-value'
  assert.ok(validatePreparation(form,draftSetup,now))
})


test('frozen recipes resolve from latest history across pages, using projected digests', async () => {
  const pack = {packId: 'test', version: '1.0.0', resultVersion: 1, digest}
  const newer = {...pack, id: 4, version: '1.1.0'}
  const frozen = {...pack, id: 1, digest: 'cd'.repeat(32), resultDigest: digest}
  const seen = []
  const history = async before => {
    seen.push(before)
    return before ? {items: [frozen], hasMore: false} :
      {items: [{...newer, id: 5, packId: 'other'}, newer], hasMore: true, nextCursor: 'next'}
  }
  assert.deepEqual(await regressionFamily(pack, history), {latest: '1.1.0', frozen, sameContent: true})
  assert.deepEqual(seen, ['', 'next'])
  assert.equal((await regressionFamily({...pack, digest: frozen.digest}, history)).sameContent, false)
  assert.deepEqual(await regressionFamily({...pack, version: '2.0.0'}, history), {latest: '1.1.0', sameContent: false})
  assert.deepEqual(await regressionFamily({...pack, packId: 'new'}, history), {latest: '', sameContent: false})
  assert.equal((await regressionFamily(newer, history)).sameContent, true)
})
test('incomplete history and unsigned recipes cannot authorize import', async () => {
  const pack = {packId: 'test', version: '1.0.0', resultVersion: 1, digest}
  const first = {...pack, id: 2, version: '2.1.0'}
  await assert.rejects(regressionFamily({...pack, digest: undefined}, async () => ({items: [], hasMore: false})))
  for (const page of [
    {items: [first], hasMore: true, nextCursor: ''}, {items: [first], hasMore: true, nextCursor: 'loop'},
    {items: [first, first], hasMore: false}, {items: [null], hasMore: false}, {items: []},
  ]) await assert.rejects(regressionFamily(pack, async () => page))
})
