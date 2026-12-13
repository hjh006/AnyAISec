import assert from 'node:assert/strict'
import test from 'node:test'
import { parseResultJSON, randomReference, readFeishuManifest, validTimestamp, valueSearchQuery } from './result-fields.ts'
import { isTeamReference, teamLabel } from './team-reference.ts'
import { assetSourceSummary, catalogAttribute, cmdbRegistration, parseCMDB, parseManifest } from './catalog-results.ts'
import { namespaceRef, parseAgentSnapshot } from './agent-results.ts'
import { decodeAnnotation, parseBrowserAnnotation } from './browser-annotations.ts'
import { canTransfer, currentPlan, transferApproval, transferBlockers } from './inventory-transfer.ts'

const hex = 'a5'.repeat(16)
const batch = {version: 2, batchId: hex, source: 'source-' + hex}
const sourceRef = 'asset-' + hex
const name = sourceRef
const observedAt = '2024-02-29T23:59:59.012345678+08:00'
const encode = input => Buffer.from(typeof input === 'string' ? input : JSON.stringify(input)).toString('base64url')

test('result JSON rejects duplicate keys even if their escape sequences differ', () => {
  const text = '{"outer":[{"key":"} \\"x\\": { "},{"key":"a:b"}]}'
  assert.deepEqual(parseResultJSON(text), JSON.parse(text))
  for (const raw of ['{"id":1,"id":1}', '[{"id":1,"\\u0069d":2}]', '{"x":1,"a":{"x":0},"x" : 1}', '{"x":false,}']) {
    assert.throws(() => parseResultJSON(raw))
  }
})

test('calendar validation rejects silent date rollover, omitted timezones and zero time', () => {
  assert.equal(validTimestamp(observedAt), true)
  assert.equal(validTimestamp('2000-02-29T00:00:00Z'), true)
  for (const value of [null, '1900-02-29T00:00:00Z', '2024-04-31T00:00:01Z', '2024-11-01', '2024-11-01T00:00:00',
    '0001-01-01T00:00:00Z', '2024-11-01T24:00:00Z', '2024-11-01T00:00:00+01:60']) assert.equal(validTimestamp(value), false)
})

test('Feishu observations contain only an opaque target, exact time and direct access result', () => {
  const base = { version: 1, targetDigest: 'ab'.repeat(32), observedAt, present: false }
  assert.deepEqual(JSON.parse(JSON.stringify(readFeishuManifest(base))), base)
  for (const permission of ['view', 'edit', 'full_access']) {
    const present = { ...base, present: true, permission }
    assert.deepEqual(readFeishuManifest(present), present)
  }
  for (const extra of [
    { memberId: 'sample' }, { present: true }, { permission: 'view' }, { present: true, permission: 'admin' },
    { targetDigest: 'sample' }, { observedAt: 'Tue, 01 Dec 2026 08:00:00 GMT (extra text)' },
    { observedAt: '2026-02-30T08:00:00Z' }, { version: 2 },
  ]) assert.equal(readFeishuManifest({ ...base, ...extra }), undefined)
})

test('generated references can be used as stable team codes without a free-form owner', () => {
  const id = randomReference()
  assert.match(id, /^[a-f0-9]{32}$/)
  assert.ok(isTeamReference('team-' + id))
  assert.ok(isTeamReference('security'))
  assert.equal(teamLabel('security'), '安全')
  for (const v of ['team-member','toString','__proto__', 'team-' + id + ' ', '未经处理的名称']) assert.equal(isTeamReference(v),false)
})

test('asset table previews only the last two nonempty path segments or a compact reference', () => {
  assert.equal(assetSourceSummary('["db","sample","","items","count"]'), 'items / count')
  assert.equal(assetSourceSummary('["table",""]'), 'table')
  assert.equal(assetSourceSummary('["items",3]'), '["items",3]')
  assert.equal(assetSourceSummary('[legacy]'), '[legacy]')
  assert.equal(assetSourceSummary('[]'), '[]')
  assert.equal(assetSourceSummary('alias'), 'alias')
  assert.equal(assetSourceSummary(sourceRef), sourceRef.slice(0,10) + '…' + sourceRef.slice(-8))
})

test('manual manifests accept v2 aliases and reject clear text, repeated ids and extra attributes', () => {
  const asset = {sourceRef, name}
  const input = {...batch,provider:'postgresql',assets:[asset]}
  const output = parseManifest(input)
  assert.deepEqual(output,input)
  assert.notEqual(output.assets[0],asset)
  assert.ok(parseManifest({...input,provider:'openmetadata',assets:[]}))
  for(const delta of [{version:1},{source:'db01'},{batchId:'job'},{description:'not a result'}, {provider:'cmdb'},
    {assets:[{...asset,name:'a name'}]},{assets:[{...asset,url:'/api'}]},{assets:[asset,asset]}]) {
    assert.equal(parseManifest({...input,...delta}),undefined)
  }
})

test('CMDB metadata and registration load only supported result fields', () => {
  const row = {sourceRef,name,system:'cmdb',kind:'database',parentRef:'',metadata:{region:'CN',business:'ref-' + hex}}
  const input = {...batch,records:[row]}
  assert.deepEqual(parseCMDB(input),input)
  assert.equal(catalogAttribute('region','US'),true)
  assert.equal(catalogAttribute('business','US'),false)
  for(const change of [{metadata:{ownerTeam:'name'}},{metadata:{detail:'ref-'+hex}},{assetId:1.2},{kind:'person'},
    {parentRef:'directory'}, {system:'origin'}]) assert.equal(parseCMDB({...batch, records:[{...row,...change}]}),undefined)
  const registration = {source:batch.source,provider:'cmdb'}
  assert.equal(cmdbRegistration(JSON.stringify(registration)),batch.source)
  assert.equal(cmdbRegistration(batch.source),batch.source)
  assert.equal(cmdbRegistration(JSON.stringify({...registration,token:'local'})),undefined)
  assert.equal(cmdbRegistration('{"provider":"cmdb","source":"a","source":"'+batch.source+'"}'),undefined)
})

test('manual agent imports bind to known applications and never forward local identity attributes', () => {
  const suffix = 'f'.repeat(40)
  const id = 'agent-' + suffix
  const row = {id,name:id,platform:'langgraph',environment:'staging',owner:'configured',applicationId:'app-1'}
  const fixture = {sourceId:'manual/'+suffix,observedAt,assets:[row]}
  const apps = [{id:'app-1'}]
  assert.deepEqual(parseAgentSnapshot(fixture,apps),fixture)
  assert.equal(parseAgentSnapshot(fixture,[]),undefined)
  assert.equal(namespaceRef('ns-'+suffix),true)
  assert.equal(namespaceRef('namespace'),false)
  assert.equal(parseAgentSnapshot({...fixture,assets:[row,row]},apps),undefined)
  for(const change of [{name:'bot'},{owner:'employee'},{alias:'bot'},{environment:'internal'},{id:'bot'}]) {
    assert.equal(parseAgentSnapshot({...fixture,assets:[{...row,...change}]},apps),undefined)
  }
})

test('browser handoff supports field slots, rejects page URLs, ambiguous keys and unbound API slots', () => {
  const field = {slot:1,category:'email',elementKind:'input',apiFieldSlot:12}
  const input = {assetId:3,pageRef:hex,scanId:4,fields:[field]}
  assert.deepEqual(parseBrowserAnnotation(input),input)
  assert.deepEqual(decodeAnnotation(encode(input)),input)
  for (const extra of [{url:'/form'},{fields:[field,field]},{scanId:undefined},{fields:[{...field,slot:0}]},
    {fields:[{...field,category:'constructor'}]}, {fields:[{...field,elementKind:'password'}]}]) {
    assert.throws(() => parseBrowserAnnotation({...input,...extra}))
    assert.equal(decodeAnnotation(encode({...input,...extra})), undefined)
  }
  assert.equal(decodeAnnotation(encode(JSON.stringify(input).replace('"assetId":','"assetId":2,"assetId":'))),undefined)
  assert.equal(decodeAnnotation('a'.repeat(22001)),undefined)
})

test('inventory transfer requires an eligible job and a confirmed digest for this exact preview', () => {
  const job = {provider:'postgresql',managed:true}
  assert.ok(canTransfer(job))
  assert.equal(canTransfer({...job,checkId:2}),false)
  const plan = {jobId:8,revision:7,source:'pg-inventory-8',intervalMinutes:15,enabled:true,running:false,
    pendingControls:false,controlSources:0,legacyAutoChecks:true,legacyAutoReports:false,applied:false}
  const approval = {apply:true,revision:7,tokenDigest:hex.repeat(2)}
  assert.equal(currentPlan(plan,9),false)
  assert.deepEqual(transferApproval(JSON.stringify(approval),plan),approval)
  for(const delta of [{apply:false},{revision:8},{token:'raw'},{tokenDigest:hex}]) {
    assert.equal(transferApproval(JSON.stringify({...approval,...delta}),plan),undefined)
  }
  for(const delta of [{enabled:false},{pendingControls:true},{running:true}]) {
    assert.equal(transferBlockers({...plan,...delta}).length,1)
    assert.equal(transferApproval(JSON.stringify(approval),{...plan,...delta}),undefined)
  }
})


test('指纹查询只接收本地令牌字段，限定文件来源需合法编号', () => {
  const data = {keyId:'id.1', scope:'source:2', version:'utf8_exact_v1', digest:hex+hex}
  const token = JSON.stringify(data)
  assert.deepEqual(valueSearchQuery(token), data)
  const binary = {...data, version:'bytes_exact_v1'}
  assert.deepEqual(valueSearchQuery(JSON.stringify(binary), '27'), {...binary,sourceId:27})
  for (const extra of [{raw:'private'}, {keyId:'x y'}, {scope:''}, {version:'other'}, {digest:data.digest.toUpperCase()}, {digest:'abcd'}]) {
    assert.throws(() => valueSearchQuery(JSON.stringify({...data, ...extra})))
  }
  for (const bad of ['0','001','1.2',-1,'+1','9007199254740992','2e5']) assert.throws(() => valueSearchQuery(token,bad))
  assert.throws(() => valueSearchQuery(token.replace('{','{"scope":"id",')), /重复字段/)
  assert.throws(() => valueSearchQuery('unique-secret-fixture'), {message:'JSON 格式无效，请检查引号、逗号和括号。'})
})
