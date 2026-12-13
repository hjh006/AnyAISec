// Opaque source aliases and AI request references must contain 32 lowercase hex digits.
export function randomReference() {
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), byte => byte.toString(16).padStart(2, '0')).join('')
}

export function validTimestamp(value: unknown): value is string {
  if (typeof value !== 'string') return false
  const parts = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.(\d{1,9}))?(Z|[+-](\d{2}):(\d{2}))$/.exec(value)
  if (!parts) return false
  const [, y, m, d, hh, mm, ss, fraction, , offsetH, offsetM] = parts
  const year = Number(y), month = Number(m), day = Number(d)
  const leap = year % 4 === 0 && (year % 100 !== 0 || year % 400 === 0)
  const days = [31, leap ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31]
  const time = Date.parse(value)
  return month >= 1 && month <= 12 && day >= 1 && day <= days[month - 1] && Number(hh) <= 23 &&
    Number(mm) <= 59 && Number(ss) <= 59 && Number(offsetH || 0) <= 23 && Number(offsetM || 0) <= 59 &&
    Number.isFinite(time) && (time !== -62135596800000 || /[1-9]/.test(fraction || ''))
}

// JSON.parse silently takes the last occurrence of a key. Never let two
// decisions for the same field collapse to one before a user confirms them.
export function parseResultJSON(text: string): unknown {
  let value: unknown
  try { value = JSON.parse(text) }
  catch { throw new Error('JSON 格式无效，请检查引号、逗号和括号。') }
  const objects: Set<string>[] = []
  for (const match of text.matchAll(/"(?:[^"\\]|\\.)*"(\s*:)?|[{}]/g)) {
    if (match[0] === '{') objects.push(new Set())
    else if (match[0] === '}') objects.pop()
    else if (match[1]) {
      const key: string = JSON.parse(match[0].slice(0, -match[1].length))
      const keys = objects.at(-1)
      if (!keys || keys.has(key)) throw new Error('结果中存在重复字段。')
      keys.add(key)
    }
  }
  return value
}

export function readFeishuManifest(value: unknown) {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined
  const fields = ['version', 'targetDigest', 'observedAt', 'present', 'permission']
  const entry = value as Record<string, unknown>
  if (Object.keys(entry).some(key => !fields.includes(key)) || entry.version !== 1
      || typeof entry.targetDigest !== 'string' || !/^[a-f0-9]{64}$/.test(entry.targetDigest)
      || !validTimestamp(entry.observedAt)
      || typeof entry.present !== 'boolean') return undefined
  const allowedPermission = entry.permission === 'view' || entry.permission === 'edit' || entry.permission === 'full_access'
  if (entry.present ? !allowedPermission : entry.permission !== undefined) return undefined
  return {
    version: 1, targetDigest: entry.targetDigest, observedAt: entry.observedAt,
    present: entry.present, permission: entry.permission,
  }
}

const fingerprintLabel = /^[A-Za-z0-9][A-Za-z0-9_.:-]{0,79}$/

export function valueSearchQuery(text: string, source: string | number = '') {
  if (text.length > 4096) throw new Error('查询令牌不能超过 4096 个字符。')
  const token = parseResultJSON(text)
  if (!token || typeof token !== 'object' || Array.isArray(token) ||
    Object.keys(token).some(key => !['keyId', 'scope', 'version', 'digest'].includes(key))) {
    throw new Error('请仅粘贴包含 keyId、scope、version、digest 的查询令牌。')
  }
  const { keyId, scope, version, digest } = token as Record<string, unknown>
  if (typeof keyId !== 'string' || !fingerprintLabel.test(keyId) || typeof scope !== 'string' || !fingerprintLabel.test(scope)) {
    throw new Error('请检查令牌中的密钥标识和作用域，均应为 1 至 80 位有效标识。')
  }
  if (version !== 'utf8_exact_v1' && version !== 'bytes_exact_v1') throw new Error('令牌版本无效，请在本地重新生成。')
  if (typeof digest !== 'string' || !/^[0-9a-f]{64}$/.test(digest)) throw new Error('指纹应为 64 位小写十六进制字符。')
  if (source !== '' && (!/^[1-9][0-9]*$/.test(String(source)) || !Number.isSafeInteger(Number(source)))) {
    throw new Error('请输入有效的文件来源编号。')
  }
  return {keyId, scope, version, digest, ...(source === '' ? {} : {sourceId: Number(source)})}
}
