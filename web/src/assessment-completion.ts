export interface MissingAnswer {
  question: number
  kind: 'evidence' | 'applicability' | 'manual'
  candidateEvidenceIds?: number[]
}
export interface CompletionPlan {
  revision: number
  applied: boolean
  updated: number[]
  missing: MissingAnswer[]
  risks: number
  evidenceSince: string
  moreEvidence: boolean
}
export const notes: Record<string,string> = {
  scope_verified: '适用范围已核实', scope_excluded: '有证据支持不适用', activity_scope: '依据活动范围',
  evidence_reviewed: '证据已核对', missing_evidence: '缺少证据', scope_changed: '范围发生变化', remediation_required: '需要整改',
}

export function completionGroups(missing: MissingAnswer[], choices: Record<number, number[]>) {
  const questions = new Set<number>()
  const groups = new Map<string, { questions: number[]; evidenceIds: number[] }>()
  for (const item of missing) {
    if (!Number.isSafeInteger(item.question) || item.question <= 0 || questions.has(item.question)) return
    questions.add(item.question)
    const ids = choices[item.question]
    if (item.kind !== 'evidence' || !ids?.length) continue
    if (ids.length > 25 || new Set(ids).size !== ids.length || !ids.every(id => Number.isSafeInteger(id) && id > 0 && item.candidateEvidenceIds?.includes(id))) return
    const evidenceIds = [...ids].sort((a, b) => a - b)
    const key = evidenceIds.join(',')
    const group = groups.get(key) || { questions: [], evidenceIds }
    group.questions.push(item.question)
    groups.set(key, group)
  }
  return [...groups.values()]
}
export function refreshChanges(previous: {
  revision: number; refreshMode: string; refreshMinutes: number; reassessmentDays: number; autoReassessment: boolean
}, form: { refreshMode: string; refreshMinutes: number; reassessmentDays: number; autoReassessment: boolean }) {
  return {
    revision: previous.revision,
    ...(form.refreshMode !== previous.refreshMode || form.refreshMinutes !== previous.refreshMinutes ?
      { refreshMode: form.refreshMode, refreshMinutes: form.refreshMinutes } : {}),
    ...(form.autoReassessment !== previous.autoReassessment ? { autoReassessment: form.autoReassessment } : {}),
    ...(form.reassessmentDays !== previous.reassessmentDays ? { reassessmentDays: form.reassessmentDays } : {}),
  }
}
