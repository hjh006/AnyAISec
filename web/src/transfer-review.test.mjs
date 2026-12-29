import { test } from 'node:test'
import assert from 'node:assert/strict'
import { validTransfers } from './transfer-review.ts'
test('transfer summary cannot promote unknown, repeated or historical observations', () => {
  const one = {id:1, channel:'mail',capture:'complete',enforcement:'blocked',risk:true,categories:['email'],current:true,at:'2026-12-18T00:00:00Z'}
  const two = {...one,id:2,channel:'web_upload',at:'2026-12-18T00:30:00Z'}
  const trail = {steps:[one,two],channels:['mail','web_upload'],status:'correlated',blocked:2,unknown:0,risk:2,reportedCompleted:0,truncated:false}
  const page = {truncated:false,sources:[1],trails:[trail],domains:[{keyRef:'td1_'+'1'.repeat(64),sources:[1]}]}
  assert.ok(validTransfers(page,2))
  assert.ok(!validTransfers(page,3))
  for (const extra of [{channel:'mail'},{id:1},{at:'2026-12-18T00:30:00.001Z'},{at:'unknown'},{current:false},{capture:'partial'},{risk:false}]) {
    assert.ok(!validTransfers({...page,trails:[{...trail,steps:[one,{...two,...extra}]}]}))
  }
  assert.ok(!validTransfers({...page,trails:[{...trail,steps:[one,{...two,enforcement:'unknown'}],blocked:1,unknown:1}]}))
  assert.ok(!validTransfers({...page,domains:[{keyRef:'1'.repeat(64),sources:[1]}]}))
  assert.ok(!validTransfers({...page,trails:[{...trail,reportedCompleted:1}]}))
})
