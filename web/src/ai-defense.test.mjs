import test from 'node:test'
import assert from 'node:assert/strict'
import { defenseOutcome, defenseScope, observerCommand, observationUsage, operationNames, scopeDraft,
  signals, stageLabels, techLabels, validateScope, vectorSources } from './ai-defense.ts'

test('a relay or passive report can never be presented as a gateway block', () => {
  const external = { origin:'observer', sourceId:11, hits:3, reportedDenied:3, denied:0 }
  assert.equal(defenseOutcome(external),'来源报告拒绝')
  assert.equal(defenseOutcome({ ...external, origin:'observer_chain', reportedDenied:0 }),'需核对链路')
  assert.equal(defenseOutcome({ ...external, origin:'gateway', reportedDenied:0, denied:3 }),'网关已阻断')
  assert.equal(defenseScope({ ...external, origin:'observer_chain' },[{ id:11, name:'研发环境' }]),'研发环境')
  assert.match(signals.retrieval_then_tool,/工具/)
  assert.match(signals.retrieval_then_model,/模型/)
  assert.notEqual(signals.sensitive_storage,signals.sensitive_retrieval)
  assert.equal(stageLabels.correlated,'链路关联')
})
test('value correlation requires local samples and stays distinct from a category match', () => {
  const cli = (kind,inspect) => observerCommand('observer',kind,'qdrant',inspect,true)
  assert.match(cli('listen',true),/-inspect-content -match-values/)
  assert.match(cli('import',true),/-inspect-content -match-values/)
  assert.doesNotMatch(cli('listen',false),/-match-values/)
  assert.doesNotMatch(cli('vector',true),/-match-values/)
  for (const type of ['model','tool']) {
    const signal = 'retrieval_value_'+type
    assert.notEqual(signals[signal],signals['retrieval_then_'+type])
    assert.equal(defenseOutcome({ origin:'observer_chain', signal }),'本地同值命中')
  }
})
test('turning off automatic responses drops the entire selected scope', () => {
  const live = { mode:'protect', credentials:[2,1,1], isolate:true, repairText:true, holdMinutes:15, threshold:2, windowMinutes:5, hourlyLimit:1 }
  const available = [{ id:1, repairable:true }, { id:2, repairable:false }]
  const draft=scopeDraft(live)
  assert.deepEqual(draft.credentials,[1,2])
  assert.ok(validateScope(draft,available))
  assert.equal(validateScope({ ...draft, repairText:false },available),'')
  assert.ok(validateScope({ ...draft, threshold:1 },available))
  assert.ok(validateScope({ ...draft, holdMinutes:121 },available))
  assert.ok(validateScope({ ...draft, isolate:false, repairText:false },available))
  const monitor=scopeDraft({ ...draft,mode:'monitor' })
  assert.equal(monitor.repairText,false)
  assert.equal(monitor.isolate,false)
  assert.deepEqual(monitor.credentials,[])
  assert.equal(validateScope(monitor,[]),'')
  assert.deepEqual(live.credentials,[2,1,1])
})
test('incomplete isolation edits never prevent disabling automation or enabling repair alone', () => {
  const draft = { mode:'protect', credentials:[7], isolate:true, repairText:true, holdMinutes:'', threshold:0, windowMinutes:-1, hourlyLimit:11 }
  const available = [{ id:7, repairable:true }]
  assert.ok(validateScope(draft,available))
  const restore = { ...draft, mode:'monitor' }
  assert.equal(validateScope(restore,[]),'')
  assert.deepEqual(scopeDraft(restore), { mode:'monitor', credentials:[], isolate:false, repairText:false, holdMinutes:15, threshold:3, windowMinutes:5, hourlyLimit:2 })
  assert.equal(validateScope({...draft, isolate:false},available),'')
  assert.equal(draft.holdMinutes,'')
})
test('collector recipes are explicit about sampling and never embed a secret', () => {
  const base='./scarlet-ai-observer -url https://platform.test'
  const listen=observerCommand(base,'listen','qdrant',false)
  assert.match(listen,/-grpc-listen 127.0.0.1:4317/)
  assert.doesNotMatch(listen,/inspect-content/)
  assert.match(observerCommand(base,'import','chroma',true),/-file events\.jsonl -format jsonl -inspect-content/)
  assert.equal(observerCommand(base,'import','chroma',true,true,'sse'),base+' -file response.sse -format sse -inspect-content')
  assert.match(observerCommand(base,'import','chroma',false,false,'logs'),/-file logs\.pb -format logs$/)
  for (const source of vectorSources) {
    const command=observerCommand(base,'vector',source,false)
    assert.ok(techLabels[source])
    assert.ok(command.includes('-inspect-content -vector-source ' + source))
    assert.ok(command.includes(source==='chroma' ? '-text-fields documents ' : '-text-fields text '))
    assert.doesNotMatch(command,/spr_|spa_|-vector-interval| -file /)
  }
  assert.equal(operationNames.knowledge_scan,'知识库抽检')
  assert.equal(observationUsage({durationMs:27}),'27 ms')
})
