import assert from 'node:assert/strict'
import test from 'node:test'
import { assetCounts, assetFindings, matchesFinding, matchesTool, scanIncomplete, toolTitle } from './endpoint-discovery.ts'
import { readBaseline, skillRuntimeNames, skillTargets } from './skill-baseline.ts'

const local = { ref: 'model-' + 'a'.repeat(32), source: 'lmstudio', family: 'Qwen', kind: 'code', format: 'gguf',
  parameters: '7B', quantization: 'Q4_K_M' }
const defaults = { ref: 'model-' + 'b'.repeat(32), source: 'settings', family: 'GPT', kind: 'reasoning', format: 'config',
  parameters: 'unknown', quantization: 'unknown', agent: 'codex', provider: 'OpenAI' }
const assets = {
  scans: [
    { source: 'cursor', status: 'complete' }, { source: 'vscode', status: 'partial' },
    { source: 'settings', status: 'complete' }, { source: 'lmstudio', status: 'complete' },
  ],
  agents: ['cursor', 'vscode'].map(source => ({ id: 'cline', name: 'Cline', category: 'coding', source })),
  models: [local, defaults],
}

test('agent evidence stays separate across extension directories and never counts as a process', () => {
  const rows = assetFindings(assets)
  assert.equal(rows.length, 4)
  assert.equal(new Set(rows.map(row => row.key)).size, 4)
  assert.equal(rows.filter(row => matchesFinding(row, 'process', '')).length, 0)
  assert.equal(rows.filter(row => matchesFinding(row, 'agent', '编程助手')).length, 2)
  assert.equal(rows.filter(row => matchesFinding(row, 'agent', 'cline')).length, 2)
  assert.equal(rows.filter(row => matchesFinding(row, 'agent', 'vs code')).length, 1)
  assert.equal(rows.filter(row => matchesFinding(row, 'agent', 'qwen')).length, 0)
})

test('model search distinguishes local artifacts from settings and searches only the evidence fields', () => {
  const rows = assetFindings({ ...assets, models: [{ ...local, path: '/fixture-private' }, defaults] })
  for (const term of ['qwen', 'lm studio', '7b', 'q4_k_m', '代码', 'gguf', local.ref]) {
    assert.deepEqual(rows.filter(row => matchesFinding(row, 'local', term)).map(row => row.reference), [local.ref])
  }
  for (const term of ['openai', 'codex', 'gpt', '默认模型配置', '推理']) {
    assert.deepEqual(rows.filter(row => matchesFinding(row, 'settings', term)).map(row => row.reference), [defaults.ref])
    assert.equal(rows.some(row => matchesFinding(row, 'local', term)), false)
  }
  assert.doesNotMatch(JSON.stringify(rows), /fixture-private|unknown/)
  const unknown = assetFindings({ ...assets, agents: [], models: [{ ...local, family: 'unknown', kind: 'unknown' }] })[0]
  assert.equal(unknown.title, '模型系列未知')
  assert.match(unknown.detail, /类型未知/)
})

test('variants take precedence while family names and legacy models remain searchable', () => {
  const [cached, configured] = assetFindings({ ...assets, agents: [], models: [
    { ...local, variant: 'Qwen 2.5' }, { ...defaults, family: 'OpenAI o-series', variant: 'o3' },
  ] })
  assert.equal(cached.title, 'Qwen 2.5')
  assert.equal(matchesFinding(cached, 'local', '2.5'), true)
  assert.equal(configured.title, 'o3')
  assert.equal(matchesFinding(configured, 'settings', 'o-series'), true)
  for (const variant of [undefined, '', 'unknown']) {
    assert.equal(assetFindings({ ...assets, agents: [], models: [{ ...local, variant }] })[0].title, 'Qwen')
  }
})

test('process and extension labels preserve catalog IDs and search both language aliases', () => {
  const tool = { id: 'codebuddy', name: 'CodeBuddy', cnName: '腾讯云代码助手', aliases: ['腾讯代码助手', 'Tencent CodeBuddy'], category: 'coding' }
  const [extension] = assetFindings({ ...assets, agents: [{ ...tool, source: 'vscode' }], models: [] })
  assert.equal(toolTitle(tool), '腾讯云代码助手 · CodeBuddy')
  assert.equal(extension.title, toolTitle(tool))
  assert.equal(extension.reference, tool.id)
  assert.equal(toolTitle({ id: 'doubao', name: '豆包', cnName: '豆包' }), '豆包')
  for (const term of ['腾讯云代码助手', '腾讯代码助手', 'codebuddy', 'TENCENT', '编程助手']) {
    assert.ok(matchesTool(tool, term, true))
    assert.ok(matchesFinding(extension, 'agent', term, true))
  }
  assert.equal(matchesTool({ id: 'legacy', name: '中文展示名' }, '', true), false)
  assert.equal(matchesTool({ id: 'legacy', name: '中文展示名' }, '中文展示名'), true)
  assert.equal(matchesFinding(extension, 'local', '', true), false)
})

test('read-time Chinese catalog labels preserve variant names without repeating the brand', () => {
  assert.equal(toolTitle({ id: 'qwen', name: '千问', cnName: '通义千问' }), '通义千问')
  assert.equal(toolTitle({ id: 'kimi', name: 'Kimi', cnName: '月之暗面 Kimi' }), '月之暗面 Kimi')
  const tool = { id: 'codebuddy-cn', name: '腾讯 CodeBuddy CN', cnName: '腾讯 CodeBuddy 国内版' }
  assert.equal(toolTitle(tool), tool.cnName)
  assert.ok(matchesTool(tool, 'CodeBuddy CN', true))
  const [extension, model] = assetFindings({ ...assets,
    agents: [{ ...tool, source: 'profile' }],
    models: [{ ...defaults, family: 'Kimi', variant: 'Kimi K2.5', cnName: '月之暗面 Kimi', provider: 'Z.ai', providerCnName: '智谱 Z.ai' }],
  })
  assert.ok(matchesFinding(extension, 'agent', 'CodeBuddy CN', true))
  assert.equal(model.title, '月之暗面 Kimi K2.5')
  assert.ok(matchesFinding(model, 'settings', 'Kimi K2.5', true))
  assert.ok(model.detail.endsWith('配置提供方 智谱 Z.ai'))
})

test('unmarked legacy observations and unknown families do not imply a domestic brand', () => {
  for (const cnName of [undefined, '', '  ', 'unknown']) {
    const tool = { id: 'qwen', name: '千问', cnName }
    assert.equal(toolTitle(tool), '千问')
    assert.ok(matchesTool(tool, '千问'))
    assert.equal(matchesTool(tool, '', true), false)
    const [directory, cached] = assetFindings({ ...assets, agents: [{ ...tool, source: 'profile' }], models: [{ ...local, cnName }] })
    assert.equal(matchesFinding(directory, '', '', true), false)
    assert.equal(matchesFinding(cached, '', '', true), false)
    assert.ok(matchesFinding(cached, 'local', 'Qwen'))
  }
  const [unknown] = assetFindings({ ...assets, agents: [], models: [{ ...defaults,
    family: 'unknown', variant: 'unknown', kind: 'unknown', provider: 'unknown', agent: 'qwen',
  }] })
  assert.equal(unknown.title, '模型系列未知')
  assert.equal(unknown.detail, '类型未知 · 配置提供方未知')
  assert.doesNotMatch(JSON.stringify(unknown), /unknown/)
  assert.equal(matchesFinding(unknown, 'settings', '', true), false)
})

test('model brand is independent of provider, agent and cache source under the domestic filter', () => {
  const cache = { ...local, source: 'modelscope', format: 'cache', cnName: '通义千问', variant: 'Qwen 2.5',
    aliases: ['千问', 'Tongyi'] }
  const hosted = { ...defaults, agent: 'kimi', provider: 'Alibaba Cloud', providerCnName: '阿里云' }
  const scoped = { scans: [{ source: 'modelscope', status: 'complete' }, { source: 'settings', status: 'complete' }],
    agents: [], models: [cache, hosted] }
  assert.deepEqual(assetCounts([{ assets: scoped }]), { agents: undefined, models: 2 })
  const [cached, configured] = assetFindings(scoped)
  assert.equal(cached.title, '通义千问 · Qwen 2.5')
  assert.equal(cached.reference, local.ref)
  for (const term of ['通义千问', 'TongYi', '魔搭', 'modelscope', 'Qwen 2.5']) assert.ok(matchesFinding(cached, 'local', term, true))
  assert.equal(configured.title, 'GPT')
  assert.match(configured.source, /Kimi Code CLI/)
  assert.match(configured.detail, /阿里云 · Alibaba Cloud/)
  for (const term of ['', 'GPT', 'Alibaba Cloud', '阿里云', 'Kimi Code CLI']) {
    assert.ok(matchesFinding(configured, 'settings', term))
    assert.equal(matchesFinding(configured, 'settings', term, true), false)
  }
  const [otherCache, qwenClient] = assetFindings({ ...scoped, models: [
    { ...cache, family: 'Llama', variant: undefined, cnName: undefined, aliases: [] },
    { ...hosted, agent: 'qwen' },
  ] })
  assert.equal(matchesFinding(otherCache, 'local', '魔搭', true), false)
  assert.match(qwenClient.source, /Qwen Code/)
  assert.equal(matchesFinding(qwenClient, 'settings', 'Qwen Code', true), false)
})

test('unreported, unavailable and empty covered inventories have different meanings', () => {
  assert.deepEqual(assetFindings(), [])
  assert.equal(scanIncomplete('complete'), false)
  assert.equal(scanIncomplete('unavailable'), true)
  assert.equal(scanIncomplete('complete', assets), true)
  assert.deepEqual(assetCounts([{}]), { agents: undefined, models: undefined })
  const empty = { scans: [{ source: 'lmstudio', status: 'unavailable' }, { source: 'profile', status: 'complete' }], agents: [], models: [] }
  assert.equal(scanIncomplete('complete', empty), true)
  assert.deepEqual(assetCounts([{ assets: empty }]), { agents: 0, models: undefined })
  assert.deepEqual(assetCounts([{ assets }, { assets }, {}, { assets: empty }]), { agents: 4, models: 4 })
})

test('expanded Skill roots support imports and device-specific baseline selection without accepting arbitrary keys', () => {
  const digest = 'a'.repeat(64)
  const key = { deviceRef: digest, skillRef: 'skill-' + 'a'.repeat(32), expectedMarkerRef: digest, statementRef: digest, catalogDigest: digest }
  for (const runtime of ['openclaw', 'trae-cn', 'mistral-vibe', 'qwen', 'copilot', 'tongyi-lingma', 'deepagents']) {
    assert.ok(skillRuntimeNames[runtime])
    assert.deepEqual(readBaseline(JSON.stringify({ ...key, runtime })), { ...key, runtime })
    const [selected] = skillTargets([{ sourceId: 42, deviceRef: digest, sourceActive: true, fresh: true, resultProtocol: 1,
      observedAt: '2026-12-14T00:00:00Z', skills: [{ runtime, name: key.skillRef }] }])
    assert.equal(selected.runtime, runtime)
  }
  for (const runtime of ['constructor', '__proto__', 'custom-root', 'mcp_local', 'claude_code']) {
    assert.equal(readBaseline(JSON.stringify({ ...key, runtime })), undefined)
  }
})
