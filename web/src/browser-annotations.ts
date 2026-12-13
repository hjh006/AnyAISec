import { parseResultJSON } from './result-fields.ts'
export interface BrowserAnnotationField {
  slot: number
  category: string
  elementKind: string
  apiFieldSlot?: number
}
export interface BrowserAnnotationInput {
  assetId: number
  pageRef: string
  scanId?: number
  fields: BrowserAnnotationField[]
}
export interface BrowserAnnotation {
  id: number
  assetId: number
  createdAt: string
  legacy?: boolean
  replayed?: boolean
  page: { pageRef?: string; scanId?: number }
  fields: BrowserAnnotationField[]
}
export interface BrowserAnnotationCandidate { slot: number; apiFieldSlot: number; scanId: number; category: string; status: string }
export const categoryNames: Record<string, string> = {
  email: '电子邮箱', phone: '电话', national_id: '身份标识', financial_account: '金融账户', credential: '凭证',
  personal_name: '姓名', address: '地址', ip_address: 'IP 地址', business: '业务信息', confidential: '机密', other: '其他', unknown: '未知',
}
export const fieldTypes: Record<string, string> = {
  input: '输入框', select: '选择框', textarea: '文本框', label: '标签', th: '表头', columnheader: '列标题',
}
function record(value: unknown, keys: string[]): value is Record<string,unknown> {
  return value !== null && typeof value === 'object' && !Array.isArray(value) && Object.keys(value).every(key => keys.includes(key))
}
function positive(value: unknown, max = Number.MAX_SAFE_INTEGER): value is number {
  return typeof value === 'number' && Number.isSafeInteger(value) && value > 0 && value <= max
}
export function parseBrowserAnnotation(input: unknown): BrowserAnnotationInput {
  const invalid = new Error('仅支持客户侧生成的字段结果。请检查资产编号、页面代号和字段槽号。')
  if (!record(input,['assetId','pageRef','scanId','fields']) || !positive(input.assetId) ||
    typeof input.pageRef !== 'string' || !/^[0-9a-f]{32}$/.test(input.pageRef) ||
    (input.scanId !== undefined && !positive(input.scanId)) || !Array.isArray(input.fields) ||
    !input.fields.length || input.fields.length > 100) throw invalid
  const used = new Set<number>()
  const fields = input.fields.map(field => {
    if (!record(field, ['slot','category','elementKind','apiFieldSlot']) || !positive(field.slot,65535) ||
      used.has(field.slot) || typeof field.category !== 'string' || !Object.hasOwn(categoryNames,field.category) ||
      typeof field.elementKind !== 'string' || !Object.hasOwn(fieldTypes,field.elementKind) ||
      (field.apiFieldSlot !== undefined && (!positive(field.apiFieldSlot,65535) || !input.scanId))) throw invalid
    used.add(field.slot)
    return { slot: field.slot, category: field.category, elementKind: field.elementKind, apiFieldSlot: field.apiFieldSlot }
  })
  return { assetId: input.assetId, pageRef: input.pageRef, scanId: input.scanId, fields }
}

export function decodeAnnotation(value: string) {
  if (value.length > 22000 || !/^[A-Za-z0-9_-]+$/.test(value)) return
  try {
    const data = atob(value.replace(/-/g, '+').replace(/_/g, '/'))
    if (data.length > 16384) return
    const text = new TextDecoder('utf-8', { fatal: true }).decode(Uint8Array.from(data, c => c.charCodeAt(0)))
    return parseBrowserAnnotation(parseResultJSON(text))
  } catch {
    return
  }
}
