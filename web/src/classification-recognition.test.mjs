import test from 'node:test'
import assert from 'node:assert/strict'
import { activeProfile, hasGrade, hasInput, policyMatches, preferredRule, suggestionIssue } from './classification-recognition.ts'
import { assetDisplayName, evidenceLabel, sampleRatio, sampleScope } from './classification-workbench.ts'

const engine = { settings: { mode: 'hybrid', defaultProfileId: 10 }, profiles: [
  { id: 10, enabled: true, allowMetadata: true, revision: 1 },
  { id: 11, enabled: true, allowMetadata: false, revision: 2 },
] }
const item = { asset: { id: '9' }, revision: 2, recommendation: { category: 'personal', businessLevel: 'internal' } }
const input = { assetId: 9, revision: 2, inputDigest: 'before', metadata: { kind: 'field', fields: [{name:'field-1'}] } }
const candidate = { assetId: 9, assetRevision: 2, inputDigest: 'before', profileId: 10, profileRevision: 1, category: 'personal', businessLevel: 'internal' }

test('only an active opt-in profile and useful projected features qualify for sending', () => {
  assert.equal(activeProfile(engine).id, 10)
  assert.equal(activeProfile({ ...engine, settings: { mode: 'local', defaultProfileId: 10 } }), undefined)
  assert.equal(activeProfile({ ...engine, settings: { mode: 'hybrid', defaultProfileId: 11 } }), undefined)
  assert.equal(hasInput(input), false)
  for (const metadata of [{topics:['patient_care']}, {signals:['phone']}, {fields:[{categories:['email']}]}]) {
    assert.equal(hasInput({ ...input, metadata }), true)
  }
})

test('quick adoption rejects model changes, downgrades, missing previews and stale evidence', () => {
  assert.equal(suggestionIssue(item, candidate, engine, input), '')
  for (const change of [
    {inputDigest:'after'}, {inputDigest:undefined}, {assetId:10}, {assetRevision:3}, {profileRevision:2},
    {profileId:11}, {knowledgeContext:[{}]}, {category:'business'}, {businessLevel:'unknown'}, {category:'sensitive_personal'},
  ]) assert.ok(suggestionIssue(item, {...candidate,...change}, engine, input))
  assert.ok(suggestionIssue(item, candidate, engine))
  assert.ok(suggestionIssue({...item, recommendation:{blocked:'manual'}}, candidate, engine, input))
  assert.equal(suggestionIssue(item, {...candidate, category:'sensitive_personal',businessLevel:'confidential'},engine,input), '')
  assert.equal(hasGrade({category:'sensitive_personal',businessLevel:'internal'}), false)
  assert.equal(hasGrade({category:'personal',businessLevel:'confidential'}), true)
})

test('a quick review cannot infer a legal grade or select an arbitrary clause', () => {
  const legal={id:'legal',levelCodes:['L4']}
  const common={id:'industry-business-classification'}
  assert.equal(preferredRule({rules:[legal]}), undefined)
  assert.equal(preferredRule({rules:[legal,{id:'a'},{id:'b'}]}), undefined)
  assert.equal(preferredRule({rules:[legal,common,{id:'c'}]}), common)
})

test('policies support alias normalization, distribution, paired automation and family filters', () => {
  const p = {key:'builtin.field.telephone',family:'联系',name:'联系电话',category:'telephone',target:'metadata',criterion:'精确',aliases:['mobile_phone']}
  assert.ok(policyMatches(p, 'MobilePhone', 'metadata', '联系'))
  assert.ok(policyMatches(p, 'ｍｏｂｉｌｅ－ｐｈｏｎｅ', ''))
  assert.equal(policyMatches(p, '', 'automatic'), false)
  assert.equal(policyMatches(p, '手机', '', '其他'), false)
  const profile = {...p, key:'builtin.profile.cn_person', target:'content', pairedField:'自然人姓名'}
  assert.ok(policyMatches(profile,'自然人姓名','distribution'))
  assert.ok(policyMatches(profile,'','automatic'))
  assert.equal(policyMatches(profile,'','content'), false)
})

test('sample ratios and source coverage distinguish unknown scope, zero and stale evidence', () => {
  const c = {method:'bounded_customer_sample', basis:'distribution',matchCount:3,scannedCount:4}
  assert.equal(sampleRatio(c), '3 / 4 · 75%')
  assert.equal(evidenceLabel(c), '样本分布')
  assert.equal(evidenceLabel({...c,basis:'cell',ruleKey:'builtin.format.inline_birthdate'}),'正文标签与值')
  assert.equal(sampleRatio({...c,current:false}), '')
  assert.equal(sampleRatio({...c,method:'metadata'}), '')
  assert.equal(sampleRatio({...c,scannedCount:0}), '')
  const catalog={kind:'field',current:true,sourceId:3}
  assert.match(sampleScope({...item,catalog}), /没有可核验/)
  assert.match(sampleScope({...item,catalog:{...catalog,sampled:0}}),/0 个非空/)
  assert.match(sampleScope({...item,catalog:{...catalog,kind:'table',sampled:0}}),/未取得/)
  assert.match(sampleScope({...item,catalog:{...catalog,kind:'table',sampleStatus:'metadata_only'}}),/仅检查目录/)
  assert.match(sampleScope({...item,catalog:{...catalog,kind:'file',sampleStatus:'unknown',sampled:0}}),/未取得/)
  assert.match(sampleScope({...item,catalog:{...catalog,kind:'file',sampleStatus:'partial',sampled:2}}),/部分内容/)
  assert.equal(sampleScope({...item,catalog:{...catalog,current:false}}), '')
})

test('ledger shortens only collector aliases and preserves customer-defined asset names', () => {
  const field = { asset:{id:9,name:'field_1234567890abcdef'},catalog:{kind:'field',sourceId:2} }
  assert.equal(assetDisplayName(field),'字段 #9 · 12345…cdef')
  assert.equal(assetDisplayName({...field,catalog:null}),field.asset.name)
  assert.equal(assetDisplayName({...field,asset:{name:'姓名'}}),'姓名')
})
