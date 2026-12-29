import { test } from 'node:test'
import assert from 'node:assert/strict'
import { projectionFile, sameEvaluation } from './model-release.ts'
const projection={
 algorithm:'multinomial-naive-bayes-v1',familyRef:'0'.repeat(64),versionRef:'1'.repeat(64),modelDigest:'2'.repeat(64),
 evaluationDigest:'3'.repeat(64),trainCount:20,confusion:[[12,0,0,0],[1,5,1,1],[1,0,5,0]],
}
test('classification import rejects samples, unknown classifications and omitted counters before any upload',()=>{
 const read=x=>projectionFile(JSON.stringify(x))
 assert.deepEqual(read(projection),projection)
 for (const invalid of [{samples:[]},{familyRef:'linked name'},{modelDigest:'A'.repeat(64)},
  {trainCount:500},{confusion:[[1,2]]},{confusion:[[1,1,1,-1],...projection.confusion.slice(1)]}]) {
  assert.equal(read({...projection,...invalid}),undefined)
 }
 assert.equal(projectionFile(JSON.stringify(projection).replace('{"algorithm"','{"algorithm":"extra","algorithm"')),undefined)
})
test('comparison requires a stable held-out set and support in each category',()=>{
 assert.equal(sameEvaluation(projection,{...projection,modelDigest:'9'.repeat(64)}),true)
 assert.equal(sameEvaluation(projection,{...projection,evaluationDigest:'f'.repeat(64)}),false)
 assert.equal(sameEvaluation(projection,{...projection,confusion:[[1,0,0,0],...projection.confusion.slice(1)]}),false)
})
