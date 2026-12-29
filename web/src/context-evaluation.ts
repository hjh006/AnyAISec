import { parseResultJSON } from './result-fields.ts'
import type { Score } from './behavior-evaluation.ts'

type Pair = { base: Score; candidate: Score }
export type ContextSummary = {
  baseVersion: string
  candidateVersion: string
  sampleDigest: string
  samples: number
  scores: Pair
}
type Group = {
  applicationRef: string
  operation: 'model' | 'rag' | 'tool'
  category: 'business' | 'personal' | 'credential' | 'other'
  scores: Pair
}
export type LocalComparison = { summary: ContextSummary; groups: Group[] }
export const contextReportLimit = 65536

function exactKeys(value: unknown, keys: string[]): value is Record<string, unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
    && Object.keys(value).length === keys.length && keys.every(k => Object.hasOwn(value, k))
}
const counts = ['scored', 'tp', 'tn', 'fp', 'fn', 'unverified', 'limited'] as const
const validRef = (s: unknown) => typeof s === 'string' && /^[a-f0-9]{64}$/.test(s)
function validRatio(value: unknown, numerator: number, denominator: number) {
  return denominator ? value === numerator / denominator : value === null
}
function validScore(value: unknown): value is Score {
  if (!exactKeys(value, [...counts, 'precision', 'recall'])) return false
  const s = value as Score
  return counts.every(k => Number.isSafeInteger(s[k]) && s[k] >= 0 && s[k] <= 500)
    && s.limited <= s.unverified && s.scored + s.unverified > 0 && s.scored + s.unverified <= 500
    && s.tp + s.fp + s.tn + s.fn === s.scored
    && validRatio(s.precision, s.tp, s.tp + s.fp) && validRatio(s.recall, s.tp, s.tp + s.fn)
}
function validPair(value: unknown): value is Pair {
  if (!exactKeys(value, ['base', 'candidate'])) return false
  const { base: b, candidate: c } = value
  return validScore(b) && validScore(c) && b.scored === c.scored
    && b.unverified === c.unverified && b.limited === c.limited
    && b.tp + b.fn === c.tp + c.fn && c.fp >= b.fp && c.tp >= b.tp
}

// The offline reader accepts counters and opaque identifiers only. A file
// cannot add sample text, a new version alias or inconsistent denominators.
export function readContextReport(text: string): LocalComparison | undefined {
  if (new TextEncoder().encode(text).length > contextReportLimit) return
  try {
    const value = parseResultJSON(text)
    if (!exactKeys(value, ['summary', 'groups'])) return
    const { summary, groups } = value
    if (!exactKeys(summary, ['baseVersion', 'candidateVersion', 'sampleDigest', 'samples', 'scores'])
      || summary.baseVersion !== 'context-guard-v2' || summary.candidateVersion !== 'context-observe-v3'
      || !validRef(summary.sampleDigest) || !validPair(summary.scores)
      || summary.samples !== summary.scores.base.scored + summary.scores.base.unverified
      || !Array.isArray(groups) || !groups.length || groups.length > 64) return
    const seen = new Set<string>()
    for (const g of groups) {
      if (!exactKeys(g, ['applicationRef', 'operation', 'category', 'scores'])
        || !validRef(g.applicationRef) || !validPair(g.scores)
        || typeof g.operation !== 'string' || !['model', 'rag', 'tool'].includes(g.operation)
        || typeof g.category !== 'string' || !['business', 'personal', 'credential', 'other'].includes(g.category)) return
      const key = [g.applicationRef, g.operation, g.category].join('/')
      if (seen.has(key)) return
      seen.add(key)
    }
    for (const method of ['base', 'candidate'] as const) {
      const total = summary.scores[method]
      if (!counts.every(k => total[k] === groups.reduce((sum, g) => sum + g.scores[method][k], 0))) return
    }
    return value as LocalComparison
  } catch {
    return
  }
}
