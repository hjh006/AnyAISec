import test from 'node:test'
import assert from 'node:assert/strict'
import { canRecollect, collectionInfo, collectionProgress } from './classification-collection.ts'
import { validResolutions, isDigest, localEvidenceDigest, independentReceipt } from './security-work.ts'
import { targetName, verificationPlan } from './ai-continuous-verification.ts'

test('only current owner with a live discovery binding can queue a new collection', () => {
  const b = { kind:'discovery', sourceId:4, revision:3, state:'ready', latestRun:7 }
  assert.equal(canRecollect('owner',b),true)
  for (const role of ['viewer','reviewer','operator']) assert.equal(canRecollect(role,b),false)
  for (const item of [undefined,{kind:'managed',state:'migration_required'},{kind:'inventory',state:'inventory_only'},{...b,state:'revision_changed'},{...b,sourceId:0},{...b,state:'running'}]) {
    assert.equal(canRecollect('owner',item),false)
    if (item) assert.ok(collectionInfo(item))
  }
  assert.equal(collectionProgress(b,{...b,latestRun:8,latestStatus:'success',latestMode:'test'}),'unconfirmed')
  assert.equal(collectionProgress(b,{...b,revision:4}),'changed')
  assert.equal(collectionProgress(b,{...b,state:'queued'}),'pending')
  assert.equal(collectionProgress(b,{...b,latestRun:8,latestStatus:'success',latestMode:'collect'}),'collected')
})
test('local evidence digest and per-kind review requirements',async () => {
  const digest=await localEvidenceDigest(new Blob(['abc']))
  assert.equal(digest,'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad')
  assert.ok(isDigest(digest))
  assert.equal(isDigest(' '+digest),false)
  await assert.rejects(localEvidenceDigest(new Blob([])))
  assert.deepEqual(validResolutions({ kind:'policy' }),[])
  assert.deepEqual(validResolutions({ kind:'policy',recoveryRunId:45 }),['remediated'])
  assert.equal(validResolutions({ kind:'execution' }).includes('remediated'),false)
})
test('approval is pinned by revision and digest, no extra fields sent', () => {
  const expected={id:7,revision:3,digest:'b'.repeat(64)}
  assert.deepEqual(verificationPlan({revision:4},6,{...expected,approved:true,canReview:true}).pack,expected)
  assert.match(targetName({},{kind:'execution',key:'unknown'}),/结果未知/)
  assert.match(targetName({},{kind:'execution',key:'conflict'}),/冲突/)
})


test('gateway and independent receipts never share an evidence URL even with the same row ID', () => {
  const detail = { item: { kind:'execution', signal:'execution_unknown', sourceId:11 }, receiptAvailable:true }
  assert.equal(independentReceipt(detail),11)
  for (const signal of ['gateway_execution_unknown','future_signal','']) {
    assert.equal(independentReceipt({...detail,item:{...detail.item,signal}}),undefined)
  }
  assert.equal(independentReceipt({...detail,receiptAvailable:false}),undefined)
})
