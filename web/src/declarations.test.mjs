import test from 'node:test'
import assert from 'node:assert/strict'
import { activityDeclaration, isIssuedReference } from './activity-declaration.ts'
import { activityLabel } from './activity.ts'
import { assetDeclaration } from './catalog-results.ts'

const hash = 'c1'.repeat(16)
const ref = '~' + 'a'.repeat(37) + 'Q'
const draft = {
  assetId: 3, kind: 'ai', name: 'activity-' + hash, purpose: 'retrieval', recipient: 'local_model',
  region: 'CN', transferPath: '', safeguards: 'isolation', retentionPolicy: 'unknown',
}
test('activity registration projects known classifications and client references only', () => {
  assert.deepEqual(activityDeclaration({...draft,extra:'omit'}),draft)
  const declaration = {...draft, purpose:'ref-'+hash, retentionPolicy:'no_retention_training'}
  assert.deepEqual(activityDeclaration(declaration),declaration)
  for (const change of [
    {assetId:0}, {assetId:1.2}, {kind:'other'}, {name:'text'}, {name:ref}, {purpose:''}, {purpose:'description'},
    {purpose:'toString'}, {recipient:'email@example.org'}, {region:'city'}, {recipient:ref}, {safeguards:'detail'},
    {retentionPolicy:'free text'}, {kind:'cross_border',recipient:''}, {kind:'cross_border',region:''},
  ]) assert.equal(activityDeclaration({...draft,...change}),undefined)
})
test('activity edits retain original references only in the field and asset they came from', () => {
  const previous = {...draft,name:ref,purpose:'~'+'b'.repeat(37)+'g'}
  assert.ok(isIssuedReference(ref))
  assert.equal(activityLabel({id:91,name:ref,kind:'ai'}),'AI 使用 #91')
  assert.deepEqual(activityDeclaration(previous,previous),previous)
  const change = {...previous,region:'unknown'}
  assert.deepEqual(activityDeclaration(change,previous),change)
  assert.equal(activityDeclaration({...previous,assetId:8},previous),undefined)
  assert.equal(activityDeclaration({...previous,purpose:ref},previous),undefined)
  assert.equal(activityDeclaration({...previous,recipient:previous.purpose},previous),undefined)
})
test('hidden fields are omitted on creation but preserved for existing activities', () => {
  const before = {...draft,kind:'cross_border',transferPath:'contract'}
  const internal = {...before,kind:'internal'}
  assert.deepEqual(activityDeclaration(internal),{...internal,transferPath:'',safeguards:''})
  assert.deepEqual(activityDeclaration(internal,before),internal)
})
test('asset input projects standard systems or pseudonymous references, with optional team', () => {
  const asset = {name:'asset-'+hash,system:'postgresql',ownerTeam:''}
  assert.deepEqual(assetDeclaration({...asset, other:'ignored'}),asset)
  for (const change of [{system:'system-'+hash},{ownerTeam:'security'},{ownerTeam:'team-'+hash}]) {
    const expected = {...asset,...change}
    assert.deepEqual(assetDeclaration(expected),expected)
  }
  for (const change of [{name:'description'},{ownerTeam:'person'},{system:'host.example.com'},{system:'__proto__'}]) {
    assert.equal(assetDeclaration({...asset,...change}),undefined)
  }
})
