import type { StandardThreshold } from './classification-standards'

const countUnits = new Set(['人', '家', '条', '辆', '个', '张', '次', '口', '台', '像素', '周岁'])
const operators = { '>': '>', '>=': '≥', '<': '<', '<=': '≤' }
const display = new Intl.NumberFormat('zh-CN', { maximumFractionDigits: 6 })

export function thresholdText(t: StandardThreshold) {
  if (t.upperExclusive !== undefined) {
    return `${display.format(t.value)} ≤ ${t.metric} < ${display.format(t.upperExclusive)} ${t.unit}`
  }
  return `${t.metric} ${operators[t.op]} ${display.format(t.value)} ${t.unit}`
}

// Compare only a non-negative aggregate, never a sample field value. Keep
// decimal scaling exact at the inclusive/exclusive boundary of a range.
export function checkThreshold(t: StandardThreshold, raw: string) {
  const input = raw.normalize('NFKC').trim()
  if (!input) return {}
  const match = /^(\d{1,3}(?:,\d{3})+|\d+)(?:\.(\d{1,6}))?([万亿]?)$/u.exec(input)
  if (!match || input.length > 30 || (match[3] && /^[万亿]/u.test(t.unit))) return { error: '请按标注单位输入非负数，最多保留六位小数。' }
  const [, whole, fraction = '', scale] = match
  const denominator = 10n ** BigInt(fraction.length)
  const quantity = BigInt(whole.replaceAll(',', '') + fraction) * (scale === '亿' ? 100000000n : scale === '万' ? 10000n : 1n)
  if (quantity > 9007199254740991n * denominator) return { error: '数值过大，请核对单位。' }
  if (countUnits.has(t.unit) && quantity % denominator !== 0n) return { error: '计数需为整数，请核对输入值。' }
  if (t.unit === '%' && !t.metric.includes('变动') && quantity > 100n * denominator) return { error: '比例应介于 0 和 100 之间。' }
  const boundary = BigInt(t.value) * denominator
  const lower = { '>': quantity > boundary, '>=': quantity >= boundary, '<': quantity < boundary, '<=': quantity <= boundary }[t.op]
  const hit = lower && (t.upperExclusive === undefined || quantity < BigInt(t.upperExclusive) * denominator)
  return { hit }
}
