import test from 'node:test'
import assert from 'node:assert/strict'
import { linkedPage, linkActions } from './ai-data-links.ts'
import { validRiskGraph, affectedApplications, riskIndex } from './ai-risk-graph.ts'

test('same document cannot confer a reviewed data link on a second application',()=>{
  const dataScopes=[{ref:'r',asset:'s',document:'d',application:'a',categoryGap:false,truncated:false}]
  const graph={dataScopes,generatedAt:new Date().toISOString(),catalogSource:'published',revision:1,hours:24,scannedSteps:0,verifiedSteps:0,truncated:false,
    nodes:[['s','data_asset'],['a','application'],['b','application'],['d','document']].map(([id,kind])=>({id,kind,status:'active'})),
    edges:[{from:'s',to:'d',basis:'reviewed',relation:'asset_document'},{from:'s',to:'a',basis:'reviewed',relation:'asset_application'},
      {from:'b',to:'d',basis:'catalog',relation:'application_document'}]}
  assert.ok(validRiskGraph(graph,24))
  assert.deepEqual(affectedApplications(riskIndex(graph,''),'s').map(i=>i.application.id),['a'])
  assert.equal(validRiskGraph({...graph,dataScopes:[{...dataScopes[0],application:'b'}]},24),false)
})
test('data link review follows actor separation and selected activity revision',()=>{
  const row={status:'pending',state:'pending',actorId:2,activityId:4,assetId:1,evidenceDigest:'a'.repeat(64)}
  const page={actorId:2,activityId:4,assetId:1,activityRevision:7,current:true,verified:true,documents:[],links:[row]}
  assert.ok(linkedPage(page,{id:4,assetId:1,revision:7}))
  assert.equal(linkedPage(page,{id:4,assetId:1,revision:8}),false)
  assert.deepEqual(linkActions('viewer',1,row),[])
  assert.deepEqual(linkActions('owner',2,row),['revoke'])
  assert.ok(linkActions('reviewer',3,row).includes('approve'))
  assert.deepEqual(linkActions('reviewer',3,{...row,status:'expired'}),['revoke'])
})
