import { validTimestamp } from './result-fields.ts'
import { digestPattern, idPattern, signaturePattern, type DraftSetup } from './ai-onboarding.ts'

export function preparationForm() {
  return {
    principals: [] as number[], documents: [] as number[], leaseExpiry: '',
    models: [] as number[], tools: [] as number[], termsExpiry: '', termsDigest: '', accepted: false,
    openaiChat: [] as number[], documentHashes: {} as Record<number, string>,
    pins: {} as Record<number, { version: string; artifact: string; digest: string }>,
    scans: {} as Record<number, { report: string; outcome: string; scannedAt: string; expiresAt: string; signature: string }>,
    scanner: { id: '', publicKey: '', profileSha256: '', trusted: false },
    packId: '' as number | '', enforce: true,
  }
}
export type Preparation = ReturnType<typeof preparationForm>
const digest = new RegExp('^' + digestPattern + '$')
const id = new RegExp('^' + idPattern + '$')
const signature = new RegExp('^' + signaturePattern + '$')
function validReference(value: string) {
  return id.test(value) && !/^(sk-|pk-|eyJ|ghp_|AKIA)|(?:password|secret|bearer|api[-_]?key|token)[._:-]/i.test(value) && !/1[3-9]\d{9}/.test(value)
}
function selection(values: number[], allowed: number[]) {
  return new Set(values).size === values.length && values.every(n => allowed.includes(n))
}
export function validatePreparation(form: Preparation, draft: DraftSetup, now = Date.now()) {
  const modelIds = draft.models.map(m => m.model)
  if (!selection(form.principals, draft.principalsNeedingLeases) || !selection(form.documents, draft.documentsNeedingLeases) ||
    !selection(form.models, draft.models.filter(m => m.needsTerms).map(m => m.model)) || !selection(form.tools, draft.toolsNeedingTerms) ||
    !selection(form.openaiChat, draft.models.filter(m => !m.openaiChat).map(m => m.model))) return '所选对象与当前草稿不符，请刷新接入进度。'
  if ((form.principals.length || form.documents.length) && !(Date.parse(form.leaseExpiry) > now)) return '请填写有效的授权到期时间。'
  if (form.models.length || form.tools.length) {
    if (!form.accepted) return '请先确认所选目的地的零留存和禁止训练条款。'
    if (!digest.test(form.termsDigest)) return '请填写条款证明的 64 位小写 SHA-256 摘要。'
    if (!(Date.parse(form.termsExpiry) > now)) return '请填写有效的条款到期时间。'
  }
  for (const [key, value] of Object.entries(form.documentHashes)) {
    if (!draft.documentsNeedingPins.includes(+key) || !digest.test(value)) return '请核对文档摘要和文档序号。'
  }
  const scanner = form.scanner
  if (scanner.id || scanner.publicKey || scanner.profileSha256 || scanner.trusted) {
    if (!scanner.trusted || !validReference(scanner.id) || !digest.test(scanner.publicKey) || !digest.test(scanner.profileSha256))
      return '请核实扫描器标识、公钥和策略摘要，并确认信任该扫描器。'
  }
  for (const [key, pin] of Object.entries(form.pins)) {
    if (!draft.models.some(m => m.model === +key && m.needsPin) || !validReference(pin.version) ||
      pin.artifact.length > 71 || !validReference(pin.artifact) || !digest.test(pin.digest)) return '请核对模型版本、非敏感制品编号与制品摘要。'
  }
  for (const [key, scan] of Object.entries(form.scans)) {
    if (!modelIds.includes(+key) || !digest.test(scan.report) || !signature.test(scan.signature) ||
      !['completed_pass', 'completed_fail'].includes(scan.outcome)) return '请核对扫描结果、报告摘要和签名。'
    if (draft.models.find(m => m.model === +key)?.needsPin && !form.pins[+key]) return '请先补齐对应模型的制品信息。'
    if (!draft.scannerCount && !scanner.trusted) return '请先核准可信扫描器。'
    const start = Date.parse(scan.scannedAt), end = Date.parse(scan.expiresAt)
    if (![scan.scannedAt, scan.expiresAt].every(validTimestamp) || !(start <= now && end > start && end - start <= 7 * 86400000))
      return '请按签名填写带时区的扫描时间与到期时间，有效期最长 7 天。'
  }
  if (form.packId !== '' && (!Number.isSafeInteger(form.packId) || form.packId < 1)) return '测试包编号应为正整数。'
  return ''
}
export function preparationRequest(form: Preparation, draft: DraftSetup) {
  const { scanner } = form
  return {
    revision: draft.revision,
    ...(form.packId !== '' ? { packId: form.packId } : {}),
    enforceCompletePolicies: form.enforce,
    leases: form.principals.length || form.documents.length ? [{
      principals: form.principals, documents: form.documents, expiresAt: new Date(form.leaseExpiry).toISOString(),
    }] : [],
    terms: form.models.length || form.tools.length ? [{
      models: form.models, tools: form.tools, evidenceSha256: form.termsDigest, zeroRetentionNoTraining: form.accepted,
      expiresAt: new Date(form.termsExpiry).toISOString(),
    }] : [],
    documents: Object.entries(form.documentHashes).map(([key, sha256]) => ({ document: +key, sha256 })),
    models: Object.entries(form.pins).map(([key, pin]) => ({ model: +key, version: pin.version, sourceRef: 'artifact:' + pin.artifact, artifactSha256: pin.digest })),
    openaiChat: form.openaiChat,
    trustedScanners: scanner.trusted ? [{ id: scanner.id, publicKey: scanner.publicKey, profileSha256: scanner.profileSha256 }] : [],
    scans: Object.entries(form.scans).map(([key, v]) => ({ model: +key, reportSha256: v.report, outcome: v.outcome, scannedAt: v.scannedAt, expiresAt: v.expiresAt, signature: v.signature })),
  }
}
