import type { ClassificationStandard, StandardDecision, StandardFieldGroup, StandardGuide } from './classification-standards'

export const sections = {
  decisions: '判定表', fields: '数据项', rules: '条款规则', levels: '定级依据', categories: '分类示例', checks: '核验步骤', sources: '范围与来源',
} as const
export type ReaderSection = keyof typeof sections
export const gradeLabels: Record<string, string> = { core: '核心数据', important: '重要数据', general: '一般数据' }

export function normalizeStandardQuery(value: string) {
  return value.normalize('NFKC').toLowerCase().replace(/[\s/／‐‑‒–—―－,，-]/gu, '')
}

function normalized(parts: (string | undefined)[]) {
  return parts.filter(Boolean).map(s => normalizeStandardQuery(s!))
}

export function decisionRows(standard: ClassificationStandard, guide?: StandardGuide) {
  const meta = normalized([standard.code, standard.title, standard.industry])
  return (guide?.decisions ?? []).map((row, i) => {
    const rule = standard.rules.find(r => r.id === row.ruleId)
    const label = standard.levels.find(l => l.code === row.level)?.label
    const fields = normalized([row.object, ...row.terms ?? [], row.condition, row.result, row.exception, row.kind, row.clause, label, row.threshold?.metric,
      row.impact?.target, row.impact?.scope, row.impact?.review, ...row.impact?.degrees ?? [],
      ...row.steps?.flatMap(({ question, answer }) => [question, answer]) ?? []])
    return {
      key: standard.id + '/' + i, standard, row, label, fields, meta, rule,
      example: rule ? guide?.ruleNotes[rule.id] : undefined,
      material: guide?.material, limitation: guide?.limitation,
      reference: !standard.rules.length, fieldCount: 0,
    }
  })
}
export type DecisionRow = ReturnType<typeof decisionRows>[number]

// Only compare levels within the same scheme. Missing minima in H.4 do
// not replace the impact assessment or imply a lower level.
export function generalGrades(basis: DecisionRow | undefined, minima: DecisionRow[]) {
  const impact = basis?.row.subgrade
  if (!basis || !impact || impact.minimum || minima.some(d =>
    d.standard.id !== basis.standard.id || !d.row.subgrade?.minimum)) return []
  return (['four', 'three', 'two'] as const).map((key, index) => {
    const fromImpact = impact[key]!
    const floor = Math.max(0, ...minima.map(d => d.row.subgrade?.[key] ?? 0))
    const reasons = minima.filter(d => d.row.subgrade?.[key] === floor).map(d => d.row.object)
    return { scheme: 4 - index, fromImpact, floor, reasons, grade: Math.max(fromImpact, floor) }
  })
}

export function checkPath(rows: DecisionRow[], answers: string[]) {
  const questions: { label: string; options: string[] }[] = []
  let candidates = rows
  for (let i = 0; candidates.length; i++) {
    const steps = candidates.map(d => d.row.steps?.[i])
    const label = steps[0]?.question
    if (!label || steps.some(s => s?.question !== label)) break
    const options = [...new Set(steps.map(s => s!.answer))]
    if (options.length < 2) break
    questions.push({ label, options })
    if (!options.includes(answers[i])) break
    candidates = candidates.filter((_, j) => steps[j]?.answer === answers[i])
  }
  const row = candidates.length === 1 ? candidates[0] : undefined
  const complete = answers.length > 0 && answers.length === questions.length &&
    row?.row.steps?.length === answers.length && row.row.steps.every((s, i) => s.answer === answers[i])
  return { questions, result: complete ? row : undefined }
}

export function impactMatrix(rows: DecisionRow[]) {
  const targets = new Map<string, Map<string, DecisionRow>>()
  const degrees = new Set<string>()
  for (const row of rows) {
    const impact = row.row.impact
    if (!impact) continue
    const target = impact.scope ? impact.target + '（' + impact.scope + '范围）' : impact.target
    if (!targets.has(target)) targets.set(target, new Map())
    for (const degree of impact.degrees) {
      degrees.add(degree)
      targets.get(target)!.set(degree, row)
    }
  }
  // Keep each standard's own wording. E.g. ship safety has a distinct 重要影响 band.
  const order = ['无损害', '无危害', '轻微', '一般', '重要', '严重', '特别严重']
  const rank = (s: string) => order.findIndex(prefix => s.startsWith(prefix))
  const columns = [...degrees].sort((a,b) => rank(a) - rank(b))
  return [...targets].map(([target, conditions]) => ({
    target, cells: columns.map(degree => ({ degree, decision: conditions.get(degree) })),
  }))
}
export type ImpactMatrix = ReturnType<typeof impactMatrix>

export const fieldOrigins: Record<StandardFieldGroup['origin'], string> = {
  practice: '平台实务', example: '附录示例', clause: '条款整理',
  reference: '关联参考', draft: '草案对照', scope: '范围说明',
}

function fieldKey(text: string) {
  return normalizeStandardQuery(text).replace(/_/gu, '')
}

// A qualified column is a search hint. A decimal, clause number or a
// standard's part number (e.g. GB/T 44462.4) is not a column path.
function fieldTerms(query: string) {
  return query.normalize('NFKC').trim().split(/\s+/u).map(part => {
    const segments = part.split('.').map(s => s.replace(/^["`\[](.+)["`\]]$/u, '$1'))
    return fieldKey(segments.every(s => /^[\p{L}_][\p{L}\p{N}_]*$/u.test(s)) ? segments.at(-1)! : part)
  }).filter(Boolean)
}

// Treat short Latin abbreviations as words, including identifier segments
// (vin_code, vehicleVin). "VIN" should not find "driving" or "saving".
function nameMatches(row: FieldRow, term: string) {
  return /^[a-z]{1,3}$/.test(term) ? row.words.includes(term) : row.names.some(n => n.includes(term))
}

function fieldRows(standard: ClassificationStandard, guide: StandardGuide | undefined, decisions: DecisionRow[], matrix: ImpactMatrix) {
  const meta = [standard.code, standard.title, standard.industry, guide?.material ?? ''].map(fieldKey)
  const byObject = new Map<string, DecisionRow[]>()
  for (const decision of decisions) {
    const name = decision.row.object
    if (!byObject.has(name)) byObject.set(name, [])
    byObject.get(name)!.push(decision)
  }
  // Resolve within one standard version only. Several rows may describe
  // complementary ranges or independent exceptions for the same object.
  const resolve = (keys: string[]) => keys.flatMap(name => byObject.get(name) ?? [])
  const nameCounts = new Map<string, number>()
  const subgrades = decisions.filter(d => d.row.subgrade)
  for (const group of guide?.fieldGroups ?? []) {
    for (const item of group.items) nameCounts.set(item.name, (nameCounts.get(item.name) ?? 0) + 1)
  }
  return (guide?.fieldGroups ?? []).flatMap((group, g) => {
    const common = resolve(group.cases ?? [])
    const category = [group.path, group.basis, group.grading, group.evidence, fieldOrigins[group.origin]].map(fieldKey)
    return group.items.map((item, i) => {
      const direct = item.cases?.length ? resolve(item.cases) : common
      const other = direct === common ? [] : common.filter(d => !direct.includes(d))
      const terms = [item.name, ...item.aliases ?? []]
      const names = terms.map(fieldKey)
      const words = terms.flatMap(s => s.normalize('NFKC').replace(/([a-z0-9])([A-Z])/g, '$1 $2').toLowerCase().split(/[^a-z0-9]+/))
      const details = [item.identify, item.grading ?? '', item.exclude, item.scenario ?? ''].map(fieldKey)
      return {
        key: standard.id + '/' + g + '/' + i, standard, guide, group, item, direct, other,
        names, words, details, category, meta, matrix, subgrades, reference: !standard.rules.length, ambiguous: nameCounts.get(item.name)! > 1,
      }
    })
  })
}

export type FieldRow = ReturnType<typeof fieldRows>[number]

function fieldScore(row: FieldRow, terms: string[]) {
  let score = 0
  for (const term of terms) {
    if (row.names[0] === term) score += 12
    else if (row.names.includes(term)) score += 10
    else if (nameMatches(row, term)) score += 8
    else if (row.meta.some(n => n.includes(term)) || row.category[0].includes(term)) score += 4
    else if (row.details.some(n => n.includes(term)) || row.category.some(n => n.includes(term))) score += 2
    else if (row.direct.some(d => d.fields.some(n => n.includes(term)))) score++
    else return -1
  }
  return score
}

export function filterFields(rows: FieldRow[], query: string) {
  const terms = fieldTerms(query)
  if (!terms.length) return rows
  return rows.map(row => ({ row, score: fieldScore(row, terms) }))
    .filter(hit => hit.score >= 0)
    .sort((a, b) => b.score - a.score || Number(a.row.reference) - Number(b.row.reference))
    .map(hit => hit.row)
}

export function fieldResults(rows: FieldRow[], query: string) {
  const all = filterFields(rows, query)
  const terms = fieldTerms(query)
  const named = terms.length ? all.filter(row => terms.some(term =>
    row.names.includes(term) || nameMatches(row, term))) : []
  return { all, named }
}

export function filterDecisions(rows: DecisionRow[], query: string, kind: StandardDecision['kind'] | '') {
  const terms = query.trim().split(/\s+/u).map(normalizeStandardQuery).filter(Boolean)
  return rows.filter(d => (!kind || d.row.kind === kind) &&
    terms.every(term => d.fields.some(part => part.includes(term)) || d.meta.some(part => part.includes(term))))
}

// A database column name often appears only in field guidance. Keep exact
// rule searches intact, then fall back to the named items within this scope.
export function decisionResults(rows: DecisionRow[], fields: FieldRow[], query: string) {
  const matches = filterDecisions(rows, query, '')
  if (matches.length || !query.trim() || !rows.length) return { matches, via: [] }
  const scope = new Set(rows)
  const linked = new Set<DecisionRow>()
  const via = fieldResults(fields, query).named.filter(f => {
    const direct = f.direct.filter(d => scope.has(d) && d.fieldCount)
    for (const d of direct) linked.add(d)
    return direct.length > 0
  })
  return { matches: [...linked], via }
}

export function readerContent(standard: ClassificationStandard, guide?: StandardGuide) {
  // Excerpts get no IDs or grade associations and cannot be selected as rules.
  const rules = standard.rules.length
    ? standard.rules.map(r => ({ ...r, example: guide?.ruleNotes[r.id], reference: false }))
    : (guide?.excerpts ?? []).map(r => ({ ...r, example: undefined, reference: true, levelCodes: undefined }))
  const levels = standard.levels.map(l => ({
    ...l, note: guide?.levelNotes[l.code],
    category: l.statutoryCategory ? gradeLabels[l.statutoryCategory] : '',
  }))
  const categories = guide?.categories ?? []
  const checks = guide?.checks ?? []
  const decisions = decisionRows(standard, guide)
  const matrix = impactMatrix(decisions)
  const fields = fieldRows(standard, guide, decisions, matrix)
  // Keep the reverse lookup within this edition. A sibling's exceptions
  // and the shared impact matrix do not make an item a direct example.
  const linkedFields = new Map<string, FieldRow[]>()
  for (const field of fields) {
    for (const d of field.direct) {
      if (d.row.impact || d.row.subgrade) continue
      const linked = linkedFields.get(d.key) ?? []
      linked.push(field)
      linkedFields.set(d.key, linked)
      d.fieldCount = linked.length
    }
  }
  const search = {
    decisions: decisions.map(d => d.fields),
    fields: fields.map(f => f.names),
    rules: rules.map(r => [r.clause, r.title, r.criterion, r.evidence, r.example, ...levels.filter(l => r.levelCodes?.includes(l.code)).map(l => l.label)]),
    levels: levels.map(l => [l.code, l.label, l.note, l.category]),
    categories: categories.map(c => [c.name, ...c.examples, c.boundary]),
    checks: checks.map(c => [c.title, c.condition, c.action, c.evidence]),
    sources: [[standard.scope, standard.authority, standard.publishedOn, standard.effectiveOn, guide?.material, guide?.limitation, ...guide?.sources?.map(s => s.label) ?? []]],
  }
  const tabs = (Object.keys(sections) as ReaderSection[]).filter(tab => search[tab].length > 0)
  const names = [standard.code, standard.title, standard.industry]
  const titles = normalized(names)
  const indexed = new Map(tabs.map(tab => [tab, search[tab].map(normalized)]))
  const matches = (tab: ReaderSection, i: number, query: string) => {
    if (tab === 'fields') return !!fields[i] && fieldScore(fields[i], fieldTerms(query)) >= 0
    const q = normalizeStandardQuery(query)
    return !q || !!indexed.get(tab)?.[i]?.some(part => part.includes(q))
  }
  function locate(query: string) {
    const q = normalizeStandardQuery(query)
    if (!q || titles.some(t => t.includes(q))) return { tab: tabs[0], query: '' }
    for (const tab of tabs) {
      if (search[tab].some((_, i) => matches(tab, i, query))) return { tab, query: tab === 'sources' ? '' : query }
    }
    return undefined
  }
  return { decisions, matrix, fields, linkedFields, rules, levels, categories, checks, tabs, matches, locate }
}
