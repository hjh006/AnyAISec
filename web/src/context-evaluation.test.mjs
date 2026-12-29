import assert from 'node:assert/strict'
import test from 'node:test'
import { readContextReport } from './context-evaluation.ts'
import { scoreRows } from './behavior-evaluation.ts'

function fixture() {
  const base = {scored:3,tp:1,tn:1,fp:0,fn:1,precision:1,recall:0.5,unverified:2,limited:1}
  const candidate = {...base,tp:2,fn:0,recall:1}
  const summary = {baseVersion:'context-guard-v2',candidateVersion:'context-observe-v3',
    sampleDigest:'1'.repeat(64),samples:5,scores:{base,candidate}}
  const group = {applicationRef:'2'.repeat(64),operation:'tool',category:'business',scores:structuredClone(summary.scores)}
  return {summary,groups:[group]}
}
test('context files contain aggregate counts with matched populations and independently checked groups',()=>{
  const good=fixture()
  assert.deepEqual(readContextReport(JSON.stringify(good)),good)
  for(const change of [
    v=>v.groups[0].text='private',
    v=>v.groups[0].category='private',
    v=>v.groups[0].applicationRef='raw',
    v=>v.groups[0].scores.base.precision=0.2,
    v=>v.groups[0].scores.base.limited=3,
    v=>v.groups[0].scores.candidate.tn=0,
    v=>v.summary.samples=6,
    v=>v.summary.baseVersion='newer',
    v=>v.groups.push(v.groups[0]),
    v=>v.groups=[],
  ]){
    const v=fixture()
    change(v)
    assert.equal(readContextReport(JSON.stringify(v)), undefined)
  }
  const raw=JSON.stringify(good)
  assert.equal(readContextReport(raw.replace('"samples"', '"samples":4,"samples"')),undefined)
  assert.equal(readContextReport(' '.repeat(65536)+raw),undefined)
  const card = {fixed:good.summary.scores,reviewed:good.summary.scores}
  assert.equal(scoreRows(card).length,4)
  assert.equal(scoreRows({...card,context:good.summary}).length,6)
})
test('zero reviewed samples do not imply perfect precision or recall',()=>{
  const f=fixture()
  for(const s of [f.summary, f.groups[0]]) {
    for(const key of ['base','candidate']) {
      s.scores[key]={tp:0,tn:0,fp:0,fn:0,scored:0,unverified:5,limited:3,precision:null,recall:null}
    }
  }
  assert.deepEqual(readContextReport(JSON.stringify(f)),f)
  f.groups[0].scores.base.precision=1
  assert.equal(readContextReport(JSON.stringify(f)),undefined)
})
