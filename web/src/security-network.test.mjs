import test from 'node:test'
import assert from 'node:assert/strict'
import {networkHistoryQuery,networkRecordId,networkScopeIds,networkBindingResult,networkChangeResult,validNetworkSearch} from './security-network.ts'

test('network scope accepts only exact positive safe record identifiers',()=>{
  assert.deepEqual(networkScopeIds('12, 34，12\n56'),[12,34,56])
  assert.deepEqual(networkScopeIds(''),[])
  for (const value of ['0','-1','1e2','1.2','9007199254740992','1&bindingId=2','01']) assert.throws(()=>networkRecordId(value))
})
test('network history keeps filter scopes separate and encodes opaque cursors',()=>{
  const filters={q:'区域 A / 核对 &确认',status:'pending_review',bindingId:'272'}
  const bindings=new URL(networkHistoryQuery('network-bindings',filters,'a+b/='),'https://example.test')
  assert.equal(bindings.searchParams.get('q'),filters.q)
  assert.equal(bindings.searchParams.get('cursor'),'a+b/=')
  assert.equal(bindings.searchParams.has('bindingId'),false)
  const changes=new URL(networkHistoryQuery('network-changes',filters),'https://example.test')
  assert.equal(changes.searchParams.get('bindingId'),'272')
  assert.equal(changes.searchParams.get('status'),'pending_review')
  assert.equal(changes.searchParams.has('q'),false)
  assert.equal(changes.searchParams.has('cursor'),false)
  assert.equal(networkHistoryQuery('snapshots',filters),'/snapshots?limit=50')
  assert.throws(()=>networkHistoryQuery('network-changes',{...filters,status:'all'}))
  assert.throws(()=>networkHistoryQuery('network-changes',{...filters,bindingId:'1e2'}))
})
test('snapshot time windows retain instants and reject reversed or invalid ranges',()=>{
  const query = new URL(networkHistoryQuery('snapshots',{q:'',status:'',bindingId:'',createdFrom:'2026-11-16T08:00:00+08:00',createdTo:'2026-11-17T08:00:00+08:00'}),'https://example.test')
  assert.equal(query.searchParams.get('createdFrom'),'2026-11-16T00:00:00.000Z')
  assert.equal(query.searchParams.get('createdTo'),'2026-11-17T00:00:00.000Z')
  assert.throws(()=>networkHistoryQuery('snapshots',{q:'',status:'',bindingId:'',createdFrom:'invalid'}))
  assert.throws(()=>networkHistoryQuery('snapshots',{q:'',status:'',bindingId:'',createdFrom:'2026-11-17T00:00:00Z',createdTo:'2026-11-16T00:00:00Z'}))
})

const alias = 'ref-' + 'ab'.repeat(16)
const approved = n => '~' + n.repeat(37) + 'A'
const record = {
  id:14, revision:3, site:approved('a'), circuit:approved('b'), vrf:'', region:'CN', receiver:approved('c'),
  purpose:approved('d'), applicationRef:approved('e'), evidenceRef:approved('f'), assetIds:[4], activityIds:[7,8],
}
const edit = {...record,assetIds:'4',activityIds:'7, 8'}

test('binding updates preserve only signed references for the original field and revision', () => {
  const {revision, ...unchanged} = record
  assert.deepEqual(networkBindingResult({...edit,extra:'text'},record),{...unchanged,expectedRevision:3})
  assert.equal(networkBindingResult(edit),undefined)
  for (const patch of [{id:2},{revision:4},{receiver:edit.circuit},{site:'internal-site'},{region:'region description'},
    {purpose:'raw text'},{purpose:'__proto__'},{applicationRef:'host.example'},{vrf:'raw'},{evidenceRef:'url'}]) {
    assert.equal(networkBindingResult({...edit,...patch},record),undefined)
  }
  assert.throws(()=>networkScopeIds(Array.from({length:101},(_,i)=>i+1).join(',')))
})
test('network entries accept controlled categories, evidence digests and pseudonymous identifiers', () => {
  const input = {...edit,id:0,revision:0,site:alias,circuit:alias,receiver:'processor',purpose:'inference',applicationRef:'',evidenceRef:'ab'.repeat(32)}
  const payload = networkBindingResult(input)
  assert.deepEqual(payload.assetIds,[4])
  assert.equal(Object.hasOwn(payload,'id'),false)
  assert.equal(payload.receiver,'processor')
  assert.equal(payload.evidenceRef,input.evidenceRef)
  assert.equal(networkBindingResult({...input,evidenceRef:'abc'}),undefined)
})
test('network changes bind to the current row and history search excludes free text before transport', () => {
  const change = {proposedRegion:'DE',proposedApplicationRef:record.applicationRef}
  assert.deepEqual(networkChangeResult(record,{...change,reason:'extra'}),{
    ...change,reason:'network_binding_change',bindingId:record.id,expectedRevision:record.revision,
  })
  assert.equal(networkChangeResult(record,{...change,proposedApplicationRef:record.site}),undefined)
  assert.equal(networkChangeResult(record,{...change,proposedRegion:'site example'}),undefined)
  for (const value of ['CN','de','',record.site,record.circuit.slice(0,8)]) assert.equal(validNetworkSearch(value),true)
  for (const value of ['city name','https://example.org','~a','name@example.org']) assert.equal(validNetworkSearch(value),false)
})
