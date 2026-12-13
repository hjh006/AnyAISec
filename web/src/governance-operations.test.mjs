import test from 'node:test'
import assert from 'node:assert/strict'
import { governanceActions, governanceCanEdit, governanceDraft, governanceIDs, governanceIncidentSource, governancePayload, governanceSourceURL, verifyGovernanceIncidentSource } from './governance-operations.ts'

function vendorDraft(){const draft=governanceDraft('vendor');Object.assign(draft,{title:'供应商范围复核',owner:'运营团队',checkIds:'12',evidenceIds:'23',regulationIds:['cn-network-data-2025'],applicability:'unknown',applicabilityReason:'实际处理关系待核定'});Object.assign(draft.details,{name:'供应商引用',processingScope:'已确认处理范围'});return draft}
test('governance draft preserves unknown applicability and never fabricates evidence or receipt',()=>{
  const draft=governanceDraft('rights_request')
  assert.equal(draft.applicability,'unknown')
  assert.equal(draft.details.subjectRef,'')
  assert.equal(draft.details.receivedAt,'')
  assert.deepEqual(draft.regulationIds,[])
  assert.deepEqual(draft.receipts,[])
  assert.equal(draft.evidenceIds,'')
})
test('governance payload binds receipts to selected real evidence and strips another kind fields',()=>{
  const draft=vendorDraft()
  draft.details.subjectRef='must-not-cross-kind'
  draft.receipts=[{purpose:'contract',evidenceId:23,system:'  vendor-system '}]
  const payload=governancePayload(draft)
  assert.equal('subjectRef' in payload.details,false)
  assert.equal(payload.receipts[0].system,'vendor-system')
  draft.receipts[0].evidenceId=24
  assert.throws(()=>governancePayload(draft),/已关联的真实证据/)
  draft.receipts=[{purpose:'initial_report',evidenceId:23}]
  assert.throws(()=>governancePayload(draft),/已关联的真实证据/)
})
test('rights records reject raw identity and timezone-free or impossible timestamps',()=>{
  const draft=governanceDraft('rights_request')
  Object.assign(draft.details,{subjectRef:'a'.repeat(64),receivedAt:'2026-11-16T09:30:00+08:00'})
  assert.equal(governancePayload(draft).details.receivedAt,'2026-11-16T09:30:00+08:00')
  draft.details.subjectRef='person@example.com'
  assert.throws(()=>governancePayload(draft),/SHA-256/)
  draft.details.subjectRef='a'.repeat(64)
  for(const value of ['2026-11-16T09:30','2026-02-30T09:30:00+08:00']){draft.details.receivedAt=value;assert.throws(()=>governancePayload(draft))}
})
test('numeric scale zero stays explicit while absent scale remains absent',()=>{
  const draft=governanceDraft('audit');draft.details.scope='实际审计范围'
  assert.equal('processorPeople' in governancePayload(draft).details,false)
  draft.details.processorPeople='0'
  assert.equal(governancePayload(draft).details.processorPeople,0)
  assert.equal(governancePayload(draft).details.minorData,false)
})
test('role affordances preserve independent review and immutable terminal states',()=>{
  const record={kind:'consent',status:'in_review',canReview:true}
  assert.deepEqual(governanceActions(record,'operator'),[])
  assert.deepEqual(governanceActions(record,'reviewer'),['approve','request_changes'])
  assert.deepEqual(governanceActions({...record,canReview:false},'owner'),[])
  assert.equal(governanceCanEdit(record,'owner'),false)
  record.status='completed'
  assert.deepEqual(governanceActions(record,'operator'),['withdraw'])
  assert.equal(governanceCanEdit(record,'owner'),false)
  record.status='withdrawal_pending'
  assert.equal(governanceCanEdit(record,'operator'),true)
  assert.deepEqual(governanceActions(record,'viewer'),[])
})
test('reference parsing is bounded and external sources must use HTTPS',()=>{
  assert.deepEqual(governanceIDs('12, 12，13\n14'),[12,13,14])
  for(const value of ['0','-1','1.5','9007199254740993',Array.from({length:51},(_,index)=>index+1).join(',')])assert.throws(()=>governanceIDs(value))
  assert.equal(governanceSourceURL('javascript:alert(1)'),undefined)
  assert.equal(governanceSourceURL('http://example.com'),undefined)
  assert.equal(governanceSourceURL('https://example.com/rule'),'https://example.com/rule')
})
test('incident entry accepts one check and optional exact evidence ID',()=>{
  const read=value=>governanceIncidentSource(new URLSearchParams(value))
  assert.deepEqual(read('create=1&checkId=7'),{checkId:7,evidenceId:undefined})
  assert.deepEqual(read('create=1&checkId=7&evidenceId=17'),{checkId:7,evidenceId:17})
  for(const query of ['create=1','create=0&checkId=7','create=1&create=1&checkId=7','create=1&checkId=7&checkId=8','create=1&checkId=0','create=1&checkId=7&evidenceId=','create=1&checkId=7&evidenceId=9007199254740993']) {
    assert.throws(()=>read(query),/入口无效|编号无效/)
  }
})
test('incident source requires the checked ID, its exact activity and asset, and evidence owned by that check',()=>{
  const scope={id:3,assetId:4}
  const check={id:7,assetId:4,activity:{id:3},evidence:[{id:17}]}
  const verify=(source,detail=check)=>verifyGovernanceIncidentSource(source,scope,detail)
  verify({checkId:7,evidenceId:17})
  verify({checkId:7},{...check,evidence:[]})
  assert.throws(()=>verify({checkId:99}),/当前处理活动及资产/)
  assert.throws(()=>verify({checkId:7},{...check,assetId:9}),/当前处理活动及资产/)
  assert.throws(()=>verify({checkId:7},{...check,activity:{id:9}}),/当前处理活动及资产/)
  assert.throws(()=>verify({checkId:7},{...check,activity:undefined}),/当前处理活动及资产/)
  assert.throws(()=>verify({checkId:7,evidenceId:18}),/不属于来源检查/)
})

test('incident submissions only accept the backend result codes and scoped references', () => {
  const draft = governanceDraft('incident')
  Object.assign(draft,{activityId:'3',owner:'operations',applicabilityReason:'pending_evidence',evidenceIds:'8'})
  Object.assign(draft.details,{detectedAt:'2025-06-01T13:30:15+08:00',channels:'cac\nindustry',industryRule:'not_applicable'})
  draft.receipts=[{purpose:'initial_report',evidenceId:8,system:'cac'}]
  const record=governancePayload(draft)
  assert.equal(record.title,'incident')
  assert.deepEqual(record.details.channels,['cac','industry'])
  const ref='ref:'+'c1'.repeat(16)
  assert.equal(governancePayload({...draft,owner:ref,title:ref}).owner,ref)
  for (const change of [{title:'details'}, {owner:'person'}, {owner:'__proto__'}, {applicabilityReason:'explanation'},
    {receipts:[{...draft.receipts[0],system:'police'}]}, {receipts:[...draft.receipts,...draft.receipts]}]) {
    assert.throws(()=>governancePayload({...draft,...change}))
  }
  for (const details of [{industryRule:'text'}, {channels:'raw'}, {operatorType:'toString'}, {level:'unexpected'},
    {detectedAt:'2025-02-30T03:03:03Z'}, {responseEndedAt:'2024-05-01T04:00:00Z'}, {detectedAt:'2201-11-01T00:10:00Z'}]) {
    assert.throws(()=>governancePayload({...draft,details:{...draft.details,...details}}))
  }
})
test('incident editor preserves Beijing instants across midnight and offset input', async () => {
  const {incidentInstant,incidentTime}=await import('./incident-fields.ts')
  assert.equal(incidentTime('2025-04-30T17:02:33.221Z'),'2025-05-01T01:02:33')
  assert.equal(incidentInstant('2025-05-01T01:02'),'2025-05-01T01:02:00+08:00')
  assert.equal(incidentInstant('2025-05-01T01:02:33'),'2025-05-01T01:02:33+08:00')
  assert.equal(incidentInstant(''),'')
  assert.equal(incidentTime('2026-02-30T01:02:33+08:00'),'')
})
