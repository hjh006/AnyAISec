import test from 'node:test'
import assert from 'node:assert/strict'
import { inventoryFile } from './component-inventory.ts'
const hash='b'.repeat(64)
const subject={targetRef:'~'+'b'.repeat(38),kind:'model',expectedDigest:hash,catalogDigest:hash}
const component={ref:hash,family:hash,kind:'library',findings:0,severity:'unknown',dependencies:[]}
const data={version:'scarlet-components-v1',observedAt:'2026-12-18T01:21:00Z',subject,coverage:'inventory_only',observedDigest:hash,
  keyRef:hash,components:[component],signature:'c'.repeat(128)}
test('only projected component references from the selected target may leave the browser',()=>{
  assert.deepEqual(inventoryFile(JSON.stringify(data),subject),data)
  for (const v of [{...data,bom:{}},{...data,coverage:'reviewed'},{...data,subject:{...subject,kind:'tool'}},
    ...[{name:'customer-name'},{ref:'private-url'},{dependencies:[hash]},{dependencies:['a'.repeat(64)]},{findings:1}].map(fields=>({...data,components:[{...component,...fields}]}))]){
    assert.equal(inventoryFile(JSON.stringify(v),subject),undefined)
  }
  assert.equal(inventoryFile(JSON.stringify(data).replace('"kind":','"kind":"tool","kind":'),subject),undefined)
})
