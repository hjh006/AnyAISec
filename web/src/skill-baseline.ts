import { hasOnly } from './catalog-results.ts'
import { parseResultJSON, validTimestamp } from './result-fields.ts'

type SkillKey = { deviceRef: string; runtime: string; skillRef: string }
export type Baseline = SkillKey & { expectedMarkerRef: string; statementRef: string; catalogDigest: string }
export type BaselineVersion = Baseline & {
  sourceId: number; revision: number; active: boolean; publishedRevision: number; updatedAt: string
}
export type SkillTarget = SkillKey & {
  sourceId: number; current: boolean; markerDigest?: string; observedAt: string
}
type Observation = Omit<SkillTarget, 'current'|'runtime'|'skillRef'|'markerDigest'> & {
  sourceActive: boolean; fresh: boolean; resultProtocol: number
  skills: { runtime: string; name: string; markerDigest?: string }[]
}

export const baselineLimit = 4096
const fields = ['deviceRef', 'runtime', 'skillRef', 'expectedMarkerRef', 'statementRef', 'catalogDigest']
// The same result protocol allowlist is used for display, selection and baseline imports.
export const skillRuntimeNames: Record<string, string> = {
  agents: '共享 Skills', claude: 'Claude Code', codex: 'Codex', cursor: 'Cursor', gemini: 'Gemini CLI',
  opencode: 'OpenCode', openclaw: 'OpenClaw', copilot: 'GitHub Copilot', windsurf: 'Windsurf',
  antigravity: 'Antigravity', kiro: 'Kiro', qwen: 'Qwen Code', qoder: 'Qoder', 'qoder-cn': 'Qoder CN',
  trae: 'TRAE', 'trae-cn': 'TRAE CN', codebuddy: 'CodeBuddy', 'tongyi-lingma': '通义灵码', continue: 'Continue',
  'roo-code': 'Roo Code', kilocode: 'Kilo Code', augment: 'Augment', tabnine: 'Tabnine', factory: 'Factory Droid',
  goose: 'Goose', hermes: 'Hermes Agent', openhands: 'OpenHands', deepagents: 'Deep Agents',
  'mistral-vibe': 'Mistral Vibe', iflow: 'iFlow CLI', junie: 'Junie', minimax: 'MiniMax Code',
}
const digest = (value: unknown): value is string => typeof value === 'string' && /^[0-9a-f]{64}$/.test(value)
function validKey(item: Record<string, unknown>) {
  return digest(item.deviceRef) && typeof item.skillRef === 'string' && /^skill-[0-9a-f]{32}$/.test(item.skillRef)
    && typeof item.runtime === 'string' && Object.hasOwn(skillRuntimeNames, item.runtime)
}

export function readBaseline(text: string): Baseline | undefined {
  if (new TextEncoder().encode(text).length > baselineLimit) return
  try {
    const input = parseResultJSON(text)
    if (hasOnly(input, fields) && validKey(input) && digest(input.expectedMarkerRef) &&
        digest(input.statementRef) && digest(input.catalogDigest)) return input as Baseline
  } catch { return }
}

export function skillTargets(items: Observation[]): SkillTarget[] {
  return items.flatMap(item => {
    if (!Number.isSafeInteger(item.sourceId) || item.sourceId < 1 || item.resultProtocol !== 1) return []
    return (item.skills ?? []).flatMap(skill => {
      const key = { deviceRef: item.deviceRef, runtime: skill.runtime, skillRef: skill.name }
      if (!validKey(key)) return []
      return [{ ...key, sourceId: item.sourceId, current: item.sourceActive && item.fresh,
        markerDigest: digest(skill.markerDigest) ? skill.markerDigest : undefined, observedAt: item.observedAt }]
    })
  })
}

export function matchesSkill(a: SkillKey, b: SkillKey) {
  return a.deviceRef === b.deviceRef && a.runtime === b.runtime && a.skillRef === b.skillRef
}
export function targetPath(item: SkillTarget) {
  return [item.sourceId, item.deviceRef, item.runtime, item.skillRef].join('/')
}

export function checkedBaseline(value: unknown, target: SkillTarget) {
  if (!hasOnly(value, [...fields, 'sourceId', 'active', 'revision', 'publishedRevision', 'updatedAt']) ||
      value.sourceId !== target.sourceId || !validKey(value) || !matchesSkill(value as SkillKey, target) ||
      typeof value.active !== 'boolean' || !validTimestamp(value.updatedAt) ||
      typeof value.revision !== 'number' || !Number.isSafeInteger(value.revision) || value.revision <= 0 ||
      typeof value.publishedRevision !== 'number' || !Number.isSafeInteger(value.publishedRevision)) return
  const refs = [value.expectedMarkerRef, value.statementRef, value.catalogDigest]
  if (value.active ? value.publishedRevision > 0 && refs.every(digest)
    : value.publishedRevision === 0 && refs.every(ref => ref === '')) return value as BaselineVersion
}
