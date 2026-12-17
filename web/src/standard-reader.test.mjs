import assert from 'node:assert/strict'
import { readdirSync, readFileSync } from 'node:fs'
import test from 'node:test'
import { checkPath, decisionResults, decisionRows, fieldResults, filterDecisions, filterFields, generalGrades, normalizeStandardQuery, readerContent } from './standard-reader.ts'
import { checkThreshold, thresholdText } from './standard-threshold.ts'

function readGroup(group) {
  const root = new URL(`../../backend/internal/classificationstandards/${group}/`, import.meta.url)
  return readdirSync(root).filter(file => file.endsWith('.json')).sort()
    .flatMap(file => JSON.parse(readFileSync(new URL(file, root), 'utf8')))
}

// Match readCatalog in the Go API, which returns empty arrays for omitted fields.
const standards = readGroup('catalog').map(s => ({ ...s, rules: s.rules ?? [], levels: s.levels ?? [] }))
const guides = readGroup('guides')
const byId = new Map(guides.map(g => [g.id, g]))
const lookup = id => standards.find(s => s.id === id)

test('all catalog entries have one guide and index their own evidence and annotations', () => {
  assert.ok(standards.length >= 54)
  assert.equal(new Set(standards.map(s => s.id)).size, standards.length)
  assert.deepEqual(guides.map(g => g.id).sort(), standards.map(s => s.id).sort())
  for (const s of standards) {
    const guide = byId.get(s.id)
    const reader = readerContent(s, guide)
    const matches = (tab, index, fields) => {
      for (const field of fields) {
        assert.ok(field?.trim(), `${s.id} missing ${tab} text at ${index}`)
        assert.ok(reader.matches(tab, index, field), `${s.id} ${tab}[${index}] missing ${field}`)
      }
    }
    assert.equal(reader.rules.length, s.rules.length || guide.excerpts?.length || 0, s.id)
    assert.equal(reader.levels.length, s.levels.length, s.id)
    assert.deepEqual(reader.categories, guide.categories)
    assert.deepEqual(reader.checks, guide.checks)
    for (const tab of ['rules', 'levels', 'categories', 'checks']) {
      assert.equal(reader.tabs.includes(tab), reader[tab].length > 0, s.id + '/' + tab)
    }
    assert.ok(reader.tabs.includes('sources'))
    for (const term of [s.code, s.title, s.industry]) {
      assert.deepEqual(reader.locate(term), { tab: reader.tabs[0], query: '' })
    }
    reader.rules.forEach((rule, i) => {
      matches('rules', i, [rule.clause, rule.title, rule.criterion, rule.evidence])
      if (!s.rules.length) {
        assert.equal(rule.reference, true)
        assert.equal(rule.id, undefined)
        assert.equal(rule.levelCodes, undefined)
        assert.equal(rule.example, undefined)
        return
      }
      assert.equal(rule.reference, false)
      assert.equal(rule.id, s.rules[i].id)
      assert.equal(rule.example, guide.ruleNotes[rule.id])
      matches('rules', i, [rule.example, ...(rule.levelCodes ?? []).map(code => s.levels.find(l => l.code === code)?.label)])
    })
    reader.levels.forEach((level, i) => {
      assert.equal(level.note, guide.levelNotes[s.levels[i].code])
      const category = { core: '核心数据', important: '重要数据', general: '一般数据' }[level.statutoryCategory]
      assert.equal(level.category, category ?? '')
      matches('levels', i, [level.code, level.label, level.note, ...(category ? [category] : [])])
    })
    guide.categories.forEach((category, i) => matches('categories', i, [category.name, ...category.examples, category.boundary]))
    guide.checks.forEach((check, i) => matches('checks', i, [check.title, check.condition, check.action, check.evidence]))
    matches('sources', 0, [s.scope, s.authority, s.publishedOn, s.effectiveOn, guide.limitation,
      ...(guide.sources ?? []).map(source => source.label)].filter(Boolean))
  }
})

const tables = Object.assign({}, ...readGroup('decisions'))
const fieldGroups = Object.assign({}, ...readGroup('fields'))
const withRows = s => ({ ...byId.get(s.id), decisions: tables[s.id], fieldGroups: fieldGroups[s.id] })
const rows = standards.flatMap(s => decisionRows(s, withRows(s)))
const primary = rows.filter(d => !d.reference)
const reference = rows.filter(d => d.reference)
const library = standards.map(s => readerContent(s, withRows(s)))
const fields = library.flatMap(reader => reader.fields)

test('every data item resolves its own edition, evidence, exclusions, scenarios and search terms', () => {
  assert.ok(fields.length >= 2680)
  assert.ok(fields.filter(f => f.item.scenario).length >= 309)
  assert.equal(new Set(fields.map(f => f.key)).size, fields.length)
  for (const reader of library) {
    assert.ok(reader.tabs.includes('fields'))
    assert.ok(reader.fields.filter(f => f.item.scenario).length >= 2)
    reader.fields.forEach((field, index) => {
      const { item, group, standard, direct, other, reference } = field
      const context = [standard.code, group.path, item.name].join('/')
      for (const part of [item.identify, item.exclude, item.grading, group.path, group.grading, group.evidence, group.basis]) {
        assert.ok(part?.trim(), context)
      }
      for (const name of [item.name, ...item.aliases, ...(item.scenario ? [item.scenario] : [])]) {
        assert.ok(reader.matches('fields', index, name), context + ' missing ' + name)
      }
      assert.equal(reference, !standard.rules.length, context)
      if (reference) assert.ok(field.guide.material && field.guide.limitation, context)
      assert.ok(direct.length > 0, context)
      const resolved = [...direct, ...other]
      assert.equal(new Set(resolved).size, resolved.length, context)
      const names = new Set([...item.cases ?? [], ...group.cases ?? []])
      assert.deepEqual(new Set(resolved), new Set(reader.decisions.filter(d => names.has(d.row.object))), context)
      for (const d of resolved) {
        assert.equal(d.standard, standard, context)
        assert.equal(d.reference, reference, context)
        if (reference) assert.equal(d.label, undefined, context)
      }
    })
    for (const category of reader.categories) {
      for (const example of category.examples) {
        assert.ok(filterFields(reader.fields, example).some(f => f.item.name === example || f.item.aliases.includes(example)), example)
      }
    }
  }
})

test('each non-matrix decision links back to its directly related data items in the same version', () => {
  for (const reader of library) {
    for (const d of reader.decisions) {
      const linked = reader.linkedFields.get(d.key)
      if (d.row.impact || d.row.subgrade) {
        assert.equal(linked, undefined)
        assert.equal(d.fieldCount, 0)
        continue
      }
      assert.ok(linked?.length, d.standard.code + ' / ' + d.row.object)
      assert.equal(d.fieldCount, linked.length)
      assert.deepEqual(linked.map(f => f.key), reader.fields.filter(f => f.direct.includes(d)).map(f => f.key))
      assert.ok(linked.every(f => f.standard === d.standard && f.reference === d.reference && !f.other.includes(d)))
    }
  }
  const food = fieldResults(fields, '食品安全追溯汇总').named
  assert.equal(food.length, 2)
  assert.match(food.find(f => f.standard.id === 'gbt-43697-2024').group.basis, /6.5 b\).*附录 G p\)/)
  assert.match(food.find(f => f.standard.id === 'wuhan-public-data-grading-2025').group.basis, /7.4.*附录 D p\)/)
})

test('rule search falls back to column aliases without crossing standard or evidence boundaries', () => {
  const live = library.flatMap(r => r.decisions)
  const registered = live.filter(r => !r.reference)
  const draft = live.filter(r => r.reference)
  const tax = decisionResults(registered, fields, 'invoice.tax_id')
  assert.equal(tax.via.length, 2)
  assert.ok(tax.matches.length && tax.matches.every(d => tax.via.some(f => f.direct.includes(d))))
  assert.equal(new Set(tax.matches).size, tax.matches.length)
  assert.equal(decisionResults(draft, fields, 'invoice.tax_id').matches.length, 0)
  for (const list of [registered, draft]) {
    const { via, matches } = decisionResults(list, fields, 'rack_count')
    assert.equal(via.length, 1)
    assert.ok(matches.length && matches.every(d => d.standard === via[0].standard && list.includes(d)))
  }
  const natural = decisionResults(registered, fields, '交易订单')
  assert.deepEqual(natural.via, [])
  assert.deepEqual(natural.matches, filterDecisions(registered, '交易订单', ''))
})

test('a facility capacity test keeps inclusive limits, units, operator conditions and reference material separate', () => {
  const racks = fieldResults(fields, 'rack_count').named
  const official = racks.find(f => f.standard.id === 'ydt-3867-2024')
  const draft = racks.find(f => f.standard.id === 'ydt-3802-2025')
  assert.equal(official.reference, false)
  assert.equal(draft.reference, true)
  const rackTests = f => f.direct.filter(d => d.row.threshold?.unit === '台').map(d => d.row.threshold)
  const at = (f, value) => rackTests(f).map(t => checkThreshold(t, value).hit)
  assert.deepEqual(at(official, '9999'), [false])
  assert.deepEqual(at(official, '1万'), [true])
  assert.deepEqual(at(draft, '2999'), [false, false])
  assert.deepEqual(at(draft, '3000'), [true, false])
  assert.deepEqual(at(draft, '10000'), [false, true])
  assert.ok(checkThreshold(rackTests(official)[0], '9999.5').error)
  const operator = fieldResults(fields, 'annual_active_users').named
  const flow = id => operator.find(f => f.standard.id === id).direct.filter(d => d.row.steps)
  const a = flow('ydt-3867-2024'), b = flow('ydt-3802-2025')
  assert.equal(checkPath(a, ['三级及以上']).result, undefined)
  assert.match(checkPath(a, ['三级及以上', '不足 100 亿元', '达到 1 亿人']).result.row.result, /满足该组/)
  assert.match(checkPath(a, ['低于三级']).result.row.result, /未满足/)
  assert.match(checkPath(b, ['至少 3 亿人', '三级']).result.row.result, /重要网络设施/)
  assert.match(checkPath(b, ['至少 3 亿人', '四级及以上']).result.row.result, /核心网络设施/)
  assert.ok(b.every(d => d.reference && !d.row.level && !d.row.ruleId))
})

test('field search prioritizes exact names and aliases, distinguishes same-name paths and retains exceptions', () => {
  const vehicle = fieldResults(fields, 'ＶＩＮ')
  assert.ok(vehicle.named.some(f => f.item.name === '车辆识别代号'))
  assert.ok(vehicle.named.some(f => f.item.name === '可还原 VIN'))
  assert.ok(vehicle.named.every(f => !['节水评价','驾驶行为','机动车驾驶证'].includes(f.item.name)))
  const phone = fieldResults(fields, '手机号')
  assert.ok(phone.named.length > 7 && phone.named.length < phone.all.length)
  assert.ok(phone.named.every(f => [f.item.name, ...f.item.aliases].some(a => a.includes('手机号'))))
  assert.equal(fieldResults(fields, '金融信息服务 交易订单').named.filter(f => f.item.name === '交易订单').length, 2)
  for (const q of ['order_id', 'orderId', 'ＯＲＤＥＲ＿ＩＤ', 'biz.orders.order_id', '"orders"."orderId"', '[订单].[订单号]']) {
    assert.equal(filterFields(fields, q)[0].item.name, '订单号')
  }
  const plate = filterFields(fields, 'ＹＤ／Ｔ ６６１７ plateNo')[0]
  assert.equal(plate.item.name, '车牌号')
  assert.equal(plate.reference, true)
  assert.match(plate.guide.material, /报批稿/)
  assert.equal(filterFields(fields, '不存在的字段xyz789').length, 0)
  assert.equal(filterFields(fields, ' ，／—_ '), fields)
  const channels = filterFields(fields, '灌区').filter(f => f.item.name === '灌区')
  assert.equal(channels.length, 2)
  assert.ok(channels.every(f => f.ambiguous))
  assert.match(channels.find(f => f.group.path.includes('水利工程')).item.grading, /最低参考 2 级/)
  assert.match(channels.find(f => f.group.path.includes('其他管理对象')).item.grading, /最低参考 3 级/)
  const orders = filterFields(fields, '金融信息服务 交易订单').filter(f => f.item.name === '交易订单')
  assert.equal(orders.length, 2)
  const people = orders.find(f => f.group.path.includes('个人用户'))
  const org = orders.find(f => f.group.path.includes('机构用户'))
  assert.deepEqual(people.direct.filter(d => d.row.threshold).map(d => d.row.threshold.unit), ['人', '人'])
  assert.deepEqual(org.direct.filter(d => d.row.threshold).map(d => d.row.threshold.unit), ['家', '家'])
  assert.ok(org.direct.some(d => d.row.condition.includes('国家安全') && !d.row.threshold))
  assert.ok(people.direct.every(d => !d.row.condition.includes('国家安全')))
  const stock = filterFields(fields, '金融信息服务 stock_volume')[0]
  assert.match(stock.group.path, /股票数据/)
  assert.ok(stock.direct.every(d => !d.row.object.includes('期货')))
})

test('application fields use business context and distinguish secrets, metadata, people and organizations', () => {
  for (const [key, name] of [
    ['wx.open_id', '微信 OpenID'], ['wx.unionId', '微信 UnionID'], ['device_fingerprint', '设备指纹'],
    ['apiKey', '应用接口密钥'], ['key_id', '密钥标识'], ['usage.total_tokens', '模型调用用量'],
    ['access_token', '用户授权访问令牌'], ['hr.employee_id', '员工编号'], ['users.mobile_phone', '手机号'],
    ['users.password_hash', '口令校验摘要'], ['object.file_hash', '文件校验摘要'],
  ]) {
    const hit = fieldResults(fields, key).named[0]
    assert.equal(hit?.item.name, name, key)
    if (name !== '手机号') assert.equal(hit.group.origin, 'practice')
  }
  const tax = fieldResults(fields, 'invoice.tax_id').named.map(f => f.item.name)
  assert.ok(tax.includes('自然人纳税人识别号') && tax.includes('单位纳税人识别号'))
  assert.ok(fieldResults(fields, 'PM2.5').named.length)
  const part = filterFields(fields, 'GB/T 44462.4')
  assert.ok(part.length && part.every(f => f.standard.code.includes('44462.4')))
})

test('aviation uses all nine domains and separates sales, passenger service and freight', () => {
  const air = fields.filter(f => f.standard.id === 'civil-aviation-mht-3039-2025')
  assert.equal(new Set(air.map(f => f.group.path.split(' › ')[0]).filter(t => t.endsWith('域'))).size, 9)
  assert.deepEqual(new Set(fieldResults(air, 'PNR').named.map(f => f.group.path)), new Set(['市场管理域 › 机票分销', '航空服务域 › 旅客服务']))
  assert.equal(filterFields(air, '货邮主单')[0].group.path, '航空服务域 › 货运服务')
  assert.equal(filterFields(air, '航班执行率')[0].group.path, '市场管理域 › 航线航班')
  assert.equal(air[0].matrix.length, 6)
  assert.deepEqual(air[0].matrix[0].cells.map(c => c.decision.row.level), ['general','important','core','core'])
})

test('weather keeps ambiguous years, durations, frequencies and impact combinations open', () => {
  const forecasts = filterFields(fields, '智能网格数值预报')[0]
  const select = (row, answers) => checkPath(row.direct.filter(d => d.row.steps), answers).result?.row
  const grid = ['可计算的网格数据','≥ 0.05°']
  assert.equal(select(forecasts, [...grid, '< 72 小时','每天少于 4 次']).level, 'l2')
  assert.equal(select(forecasts, [...grid, '< 72 小时','逐时更新']).level, 'l3')
  assert.equal(select(forecasts, [...grid, '恰好 72 小时']).kind, '复核')
  assert.equal(select(forecasts, [...grid, '> 72 小时','其他频率，包括恰好每天 4 次']).level, undefined)
  assert.equal(select(forecasts, [grid[0], '< 0.05°']).level, 'l4')
  const values = filterFields(fields, '地面气温')[0]
  const monthly = ['未开放站的观测要素', '候、旬或月']
  assert.equal(select(values, [...monthly, '连续年数 < 10 年']).level, 'l3')
  assert.equal(select(values, [...monthly, '连续年数 ≥ 10 年']).level, 'l4')
  assert.equal(select(values, ['国内开放站的开放要素', '逐时或日', '涉及 2016 年或跨分界']).kind, '复核')
  const org = values.matrix.find(r => r.target === '组织权益')
  assert.equal(org.cells.find(c => c.degree === '严重危害').decision.row.impact.review, '2 或 3 级待复核')
})

test('matrices preserve version-specific dimensions, special reviews and merged cells', () => {
  assert.ok(library.filter(r => r.matrix.length).length >= 9)
  for (const { matrix, decisions } of library) {
    const cells = matrix.flatMap(t => t.cells.filter(c => c.decision))
    assert.equal(cells.length, decisions.reduce((sum, d) => sum + (d.row.impact?.degrees.length ?? 0), 0))
    for (const { decision, degree } of cells) {
      assert.ok(decision.row.impact.degrees.includes(degree))
      assert.ok(decision.label || decision.row.impact.review)
    }
  }
  const water = filterFields(fields, '灌区')[0].matrix
  const pub = water.find(r => r.target === '公共利益')
  assert.deepEqual(pub.cells.map(c => c.decision.row.level), ['l3', 'l4', 'l4'])
  assert.match(pub.cells[2].decision.row.impact.review, /待复核/)
  assert.match(pub.cells[2].decision.row.exception, /表 2/)
  const fin = filterFields(fields, '金融信息服务 stock_volume')[0].matrix
  assert.equal(fin.length, 6)
  assert.deepEqual(fin.find(r => r.target === '个人权益').cells.map(c => c.decision.row.level),
    ['ordinary-general','sensitive-general','sensitive-general'])
})

test('each combination points to one existing branch, never a result with an incomplete choice', () => {
  const choices = rows.filter(d => d.row.steps?.length)
  assert.ok(choices.length >= 52)
  for (const d of choices) {
    const siblings = choices.filter(c => c.standard === d.standard && c.row.object === d.row.object)
    const match = fields.find(f => f.standard === d.standard && f.direct.some(c => c.row.object === d.row.object))
    assert.ok(match, d.row.object)
    const answers = d.row.steps.map(s => s.answer)
    for (let i = 0; i < answers.length; i++) {
      const { result, questions } = checkPath(siblings, answers.slice(0, i))
      assert.equal(result, undefined)
      assert.equal(questions[i].label, d.row.steps[i].question)
      assert.ok(questions[i].options.includes(answers[i]))
    }
    assert.equal(checkPath(siblings, answers).result, d)
    assert.equal(checkPath(siblings, ['不存在的答案']).result, undefined)
    assert.equal(checkPath(siblings, [...answers, '多选']).result, undefined)
  }
  const water = choices.filter(d => d.row.object === '数字正射影像图')
  const atBoundary = ['≤ 25 km²', '不优于 10 m（含等于）', '不优于 0.5 m（含等于）']
  assert.match(checkPath(water, atBoundary).result.row.result, /最低 3 级/)
  assert.match(checkPath(water, ['≤ 25 km²', '优于 10 m（不含等于）']).result.row.result, /最低 4 级/)
  assert.match(checkPath(water, ['> 25 km²', '优于 10 m（不含等于）', '优于 0.5 m（不含等于）']).result.row.result, /涉及国家秘密/)
  const reports = choices.filter(d => d.row.object === '财经研究报告')
  assert.equal(checkPath(reports, ['两项均符合']).result.row.level, 'important')
  assert.equal(checkPath(reports, ['至少一项不符合', '金融持牌机构公开发布']).result.row.level, 'ordinary-general')
})

test('energy thresholds combine criteria, preserve the exemption and test core data before important data', () => {
  const decide = (name, ...answers) => {
    const field = fields.find(f => f.standard.id === 'energy-grading-2026' && f.item.name === name)
    return checkPath(field.direct.filter(d => d.row.steps), answers).result?.row
  }
  assert.equal(decide('水电站位置资料','抽水蓄能电站').level, undefined)
  const hydro = ['水电站位置资料','非抽水蓄能水电站','是']
  assert.equal(decide(...hydro, '≥ 120 万千瓦').level, 'important')
  assert.equal(decide(...hydro, '< 120 万千瓦'), undefined)
  assert.equal(decide(...hydro, '< 120 万千瓦','≥ 10 亿立方米').level, 'important')
  assert.equal(decide(...hydro, '< 120 万千瓦','< 10 亿立方米').kind, '复核')
  const coal = ['火电站位置资料', '是','≥ 100 万千瓦']
  assert.equal(decide(...coal, '< 300 万千瓦').kind, '复核')
  assert.equal(decide(...coal, '≥ 300 万千瓦').level, 'important')
  const usage = ['电力消费用户数', '≥ 1000 万个且 < 1 亿个']
  assert.equal(decide('电力消费用户数', '≥ 1 亿个').level, 'core')
  assert.equal(decide(...usage, '满足两项').level, 'core')
  assert.equal(decide(...usage, '已核实至少一项不满足').level, 'important')
})

test('the eight additions have conditional guidance, with no native rule or level on unverified decisions', () => {
  const editions = ['water-slt-864-2026','sjt-12043-2025','connected-vehicle-ydt-6617-2025','gat-2369-2026',
    'geospatial-grading-2025','ydt-3802-2025','ydt-7441-2026','ydt-7344-2026']
  for (const id of editions) {
    const options = fields.filter(f => f.standard.id === id).flatMap(f => f.direct.filter(d => d.row.steps))
    assert.ok(options.length, id)
    if (id !== editions[0]) assert.ok(options.every(d => d.reference && !d.row.level && !d.row.ruleId), id)
  }
  const car = rows.filter(r => r.row.object === '平台配置信息的规模及升级业务')
  const mid = '≥ 50 万辆且 < 100 万辆'
  assert.equal(checkPath(car, [mid]).result, undefined)
  assert.equal(checkPath(car, [mid,'两项均已核实']).result.row.kind, '分级')
  assert.equal(checkPath(car, [mid,'至少一项不符合']).result.row.kind, '复核')
  const domain = rows.filter(r => r.row.object === '域名服务适用边界')
  assert.match(checkPath(domain, ['性质尚未查清']).result.row.result, /待核/)
})

test('general data compares each Annex H scheme independently, including overlapping floors', () => {
  const salary = fields.find(f => f.standard.id === 'gbt-43697-2024' && f.item.name === '工资')
  const band = object => salary.subgrades.find(d => d.row.object === object)
  const grades = (impact, ...minima) => generalGrades(band(impact), minima.map(band)).map(v => v.grade)
  const low = '个人或组织权益一般危害'
  assert.equal(salary.subgrades.length, 12)
  assert.equal(salary.matrix.length, 6)
  const byTarget = name => salary.matrix.find(t => t.target === name).cells.map(c => c.decision.row.level)
  assert.deepEqual(byTarget('国家安全'), ['important', 'core', 'core'])
  assert.deepEqual(byTarget('社会秩序'), ['general', 'important', 'core'])
  assert.deepEqual(byTarget('个人权益'), ['general', 'general', 'general'])
  assert.deepEqual(grades('个人或组织权益无危害'), [1, 1, 1])
  assert.deepEqual(grades(low), [2, 1, 1])
  assert.deepEqual(grades('个人或组织权益严重危害', '一般个人信息'), [3, 2, 1])
  assert.deepEqual(grades('经济运行、社会秩序或公共利益一般危害'), [4, 3, 2])
  assert.deepEqual(grades(low, '一般个人信息', '去标识化个人信息'), [2, 2, 1])
  assert.deepEqual(grades(low, '内部员工个人信息', '敏感个人信息'), [4, 3, 2])
  assert.deepEqual(grades(low, '有条件开放或共享的公共数据'), [2, 2, 1])
  assert.deepEqual(grades(low, '禁止开放或共享的公共数据'), [4, 3, 2])
  assert.deepEqual(generalGrades(undefined, [band('敏感个人信息')]), [])
  assert.deepEqual(generalGrades(band('个人标签信息'), []), [])
  assert.deepEqual(generalGrades(band(low), [band(low)]), [])
  assert.deepEqual(generalGrades(band(low), [{ ...band('敏感个人信息'), standard: lookup('gbt-45574-2025') }]), [])
  assert.ok(rows.filter(d => d.row.subgrade).every(d => !d.reference && d.row.level === 'general' && d.standard.id === salary.standard.id))
})

test('similar data is routed by purpose, not merely by its name', () => {
  const find = (id, name) => fields.find(f => f.standard.id === id && f.item.name === name)
  const choose = (item, answers) => checkPath(item.direct.filter(d => d.row.steps), answers).result?.row
  const code = find('jrt-0171-2020', '短信验证码')
  assert.equal(choose(code, ['能直接完成']).level, 'c3')
  assert.equal(choose(code, ['仍需其他独立条件']).level, 'c2')
  const healthy = find('gbt-45574-2025', '血压')
  assert.equal(choose(healthy, ['与疾病或就诊有关']).level, 'sensitive-pi')
  assert.equal(choose(healthy, ['已确认均无关']).level, undefined)
  assert.equal(choose(healthy, ['暂时无法确认']).kind, '复核')
  const ip = find('gbt-45574-2025', 'IP 粗略归属地')
  assert.equal(choose(ip, ['仅网络地址测算的粗略位置']).kind, '复核')
  assert.equal(choose(ip, ['终端精准定位，单点']).level, 'sensitive-pi')
  const cdr = find('ydt-3802-2025', '通话时长')
  assert.ok(cdr.reference)
  assert.match(choose(cdr, ['身份和时间等详单']).exception, /不得沿用内容/)
  const geo = find('geospatial-grading-2025', '正射校正影像')
  const dom = geo.direct.filter(d => d.row.object === '正射影像组合条件')
  const common = ['禁区以外且连续面积 ≤ 25 km²', '≥ 25 km²', '等于或劣于 10 m']
  const check = last => checkPath(dom, [...common, last]).result.row
  assert.equal(check('等于或劣于 0.5 m').kind, '复核')
  assert.equal(check('优于 0.5 m').kind, '分级')
  assert.ok(dom.every(d => d.reference && !d.row.level && !d.row.ruleId))
  assert.equal(find('gbt-43697-2024', '模型标识').group.origin, 'practice')
  assert.equal(find('gbt-43697-2024', '学号').group.path, '个人教育工作信息 / 个人教育信息')
})

test('inclusive, exclusive and ranged numeric comparisons use the original unit and exact decimal scaling', () => {
  const threshold = object => rows.find(d => d.row.object === object && d.row.threshold).row.threshold
  const gt = threshold('汽车个人信息')
  const ge = threshold('个人用户生物特征识别信息')
  assert.equal(thresholdText(gt), '个人信息主体数 > 100,000 人')
  for (const n of ['100000', '１００，０００', '10万', '0.001亿', ' 10.000000万 ']) {
    assert.deepEqual(checkThreshold(gt, n), { hit: false })
    assert.deepEqual(checkThreshold(ge, n), { hit: true })
  }
  assert.deepEqual(checkThreshold(gt, '10.0001万'), { hit: true })
  assert.deepEqual(checkThreshold(ge, '9.9999万'), { hit: false })
  assert.deepEqual(checkThreshold({ ...ge, op: '<=' }, '10万'), { hit: true })
  const age = threshold('未成年人个人信息')
  assert.deepEqual(checkThreshold(age, '１３'), { hit: true })
  assert.deepEqual(checkThreshold(age, '１４'), { hit: false })
  const ranges = rows.filter(d => d.row.object === '教育系统个人信息').map(d => d.row.threshold)
  assert.match(thresholdText(ranges[1]), /100,000 ≤ .* < 1,000,000 人/)
  for (const [i, amount] of ['99,999', '10万', '100万', '1000万', '1亿'].entries()) {
    assert.deepEqual(ranges.map(t => checkThreshold(t, amount).hit), ranges.map((_, k) => i === k))
  }
  assert.deepEqual(checkThreshold(ge, '  '), {})
  for (const n of ['-1', '12,00', '1e9', '.5', '1.01', '0.000001万', '9007199254740992', '12万人', '9.1234567', '00000.1.1']) {
    assert.ok(checkThreshold(ge, n).error, n)
  }
  assert.ok(checkThreshold(threshold('非公开战略与重大决策'), '100亿').error)
  assert.ok(checkThreshold(threshold('总体覆盖率'), '100.001').error)
  assert.deepEqual(checkThreshold(threshold('总体覆盖率'), '84.999999'), { hit: false })
  assert.deepEqual(checkThreshold(threshold('备案规模变化'), '110'), { hit: true })
  assert.deepEqual(checkThreshold(threshold('原油加工能力'), '500'), { hit: false })
  assert.deepEqual(checkThreshold(threshold('原油加工能力'), '500.000001'), { hit: true })
  assert.ok(checkThreshold(threshold('油田集中控制范围'), '9999.9').error)
  assert.ok(checkThreshold(threshold('原油加工能力'), '500万').error)
})

test('decision tables link each branch back to the rule and standard, with distinct reference material', () => {
  assert.equal(new Set(rows.map(d => d.key)).size, rows.length)
  assert.ok(primary.length > standards.flatMap(s => s.rules).length)
  for (const d of primary) {
    assert.equal(d.row.ruleId, d.rule.id)
    assert.ok(d.example)
    if (d.row.level) assert.ok(d.label)
  }
  assert.ok(reference.length > 0)
  for (const d of reference) {
    assert.ok(d.limitation)
    assert.equal(d.rule, undefined)
    assert.equal(d.label, undefined)
  }
  for (const s of standards) {
    const reader = readerContent(s, withRows(s))
    assert.equal(reader.tabs.includes('decisions'), !!tables[s.id]?.length)
    reader.decisions.forEach(({ row }, i) => {
      for (const field of [row.condition, row.result, row.object, row.exception, row.clause, ...row.terms ?? []].filter(Boolean)) {
        assert.ok(reader.matches('decisions', i, field))
      }
    })
  }
})

test('financial thresholds preserve people, institutions and the separate national security condition', () => {
  const hits = filterDecisions(primary, '金融信息服务 交易订单', '分级')
  assert.equal(hits.length, 5)
  const people = hits.filter(d => d.row.object === '个人用户交易数据')
  assert.deepEqual(people.map(d => d.row.level).sort(), ['important', 'sensitive-general'])
  assert.match(people.find(d => d.row.level === 'important').row.condition, /≥ 100 万人/)
  assert.ok(hits.some(d => d.row.condition.includes('≥ 10 万家')))
  assert.ok(hits.some(d => d.row.condition.includes('国家安全') && d.row.level === 'important'))
  assert.ok(filterDecisions(primary, '交易订单', '分类').length)
  assert.equal(filterDecisions(primary, '不可能命中的条款名', '').length, 0)
})

test('querying an item across standards preserves native labels and reference status', () => {
  const hits = filterDecisions(primary, '手机号', '')
  assert.ok(new Set(hits.map(d => d.standard.id)).size >= 3)
  assert.ok(hits.some(d => d.label === 'C2 类'))
  assert.ok(filterDecisions(reference, 'ＹＤ／Ｔ４２５１ 联系电话', '分级').some(d => d.row.result.includes('第3级')))
  assert.ok(filterDecisions(reference, '潮汐', '分类').some(d => d.row.result.includes('潮位')))
  assert.equal(filterDecisions(reference, 'HY/T 0366', '分级').length, 0)
  const guide = lookup('gbt-43697-2024')
  assert.equal(readerContent(guide, withRows(guide)).tabs[0], 'decisions')
})

test('standard numbers tolerate full-width letters, slashes, whitespace and common dash variants', () => {
  const s = lookup('gbt-43697-2024')
  const reader = readerContent(s, byId.get(s.id))
  for (const dash of ['', '-', '‐', '‑', '‒', '–', '—', '―', '－']) {
    const input = ` ＧＢ／Ｔ ４３６９７${dash}２０２４ `
    assert.equal(normalizeStandardQuery(input), 'gbt436972024')
    assert.deepEqual(reader.locate(input), { tab: 'rules', query: '' })
  }
  assert.deepEqual(reader.locate('5.1-5.2'), { tab: 'rules', query: '5.1-5.2' })
  assert.equal(reader.locate('GB/T 43697-9999'), undefined)
})

test('reader locates the matching tab and row, clearing text only for unfiltered sources', () => {
  const s = lookup('education-jyt-0661-2025')
  const g = byId.get(s.id)
  const reader = readerContent(s, g)
  for (const [tab, query] of [
    ['rules', s.rules[0].clause], ['rules', g.ruleNotes[s.rules[0].id]],
    ['levels', g.levelNotes.l5], ['categories', g.categories[0].examples[1]],
    ['checks', g.checks[0].evidence],
  ]) {
    assert.deepEqual(reader.locate(query), { tab, query })
    assert.ok(reader.matches(tab, 0, query))
    assert.equal(reader.matches(tab, 1, query), false)
  }
  assert.deepEqual(reader.locate(g.sources[0].label), { tab: 'sources', query: '' })
  assert.equal(reader.locate('没有匹配的虚构条款'), undefined)
})

test('official listings can supply reference excerpts or only categories without inventing grades', () => {
  const listing = lookup('health-grading-trial-2023')
  const guide = byId.get(listing.id)
  const reader = readerContent(listing, guide)
  assert.equal(listing.rules.length, 0)
  assert.deepEqual(reader.tabs, ['rules', 'categories', 'checks', 'sources'])
  assert.ok(reader.rules.length > 0)
  assert.equal(reader.rules[0].reference, true)
  assert.deepEqual(reader.locate(guide.excerpts[0].clause), { tab: 'rules', query: guide.excerpts[0].clause })
  assert.deepEqual(reader.locate(guide.limitation), { tab: 'sources', query: '' })
  assert.deepEqual(listing.rules, [])
  const categoryOnly = lookup('geospatial-grading-2025')
  const geographic = readerContent(categoryOnly, withRows(categoryOnly))
  assert.ok(geographic.rules.every(rule => rule.reference))
  assert.ok(geographic.fields.some(row => row.group.origin === 'draft' && row.reference))
  const other = readerContent(categoryOnly, { ...byId.get(categoryOnly.id), excerpts: undefined })
  assert.equal(categoryOnly.status, 'published')
  assert.deepEqual(other.tabs, ['categories', 'checks', 'sources'])
  assert.deepEqual(other.rules, [])
  assert.deepEqual(other.levels, [])
  assert.deepEqual(other.locate(''), { tab: 'categories', query: '' })
  const formal = lookup('gbt-43697-2024')
  const withExtras = readerContent(formal, { ...byId.get(formal.id), excerpts: guide.excerpts })
  assert.deepEqual(withExtras.rules.map(rule => rule.id), formal.rules.map(rule => rule.id))
  assert.ok(withExtras.rules.every(rule => !rule.reference))
})

test('older API responses without guides retain catalog fields and source-only listings', () => {
  for (const s of standards) {
    const reader = readerContent(s)
    assert.deepEqual(reader.tabs, [...(s.rules.length ? ['rules'] : []), ...(s.levels.length ? ['levels'] : []), 'sources'])
    assert.equal(reader.rules.length, s.rules.length)
    assert.ok(reader.rules.every(rule => !rule.reference && rule.example === undefined))
    assert.ok(reader.levels.every(level => level.note === undefined))
    assert.equal(reader.matches('sources', 0, s.authority), true)
    for (const term of ['', '   ', '　／—，']) {
      assert.deepEqual(reader.locate(term), { tab: reader.tabs[0], query: '' })
      assert.ok(reader.matches(reader.tabs[0], 0, term))
    }
  }
  const listing = lookup('health-grading-trial-2023')
  const legacy = readerContent(listing)
  assert.deepEqual(legacy.tabs, ['sources'])
  assert.equal(legacy.locate(byId.get(listing.id).excerpts[0].clause), undefined)
})
