import { hasOnly } from './catalog-results.ts'
import { parseResultJSON, validTimestamp } from './result-fields.ts'
import type { EndpointCapabilityScope, EndpointChannel, EndpointDevice } from './endpoint-channels'

export const trialChecks = ['sensitive_paste', 'sensitive_submit', 'sensitive_csv', 'unsupported_pdf',
  'normal_submit', 'changed_action', 'unmanaged_page', 'observe_delivery'] as const
export interface BrowserTrial {
  protocol: 'managed-form-v1'
  deviceRef: string
  os: string
  osVersion: string
  browser: string
  build: string
  checkedAt: string
  checks: readonly string[]
  suiteDigest: string
}
export interface AcceptanceRow {
  channel: EndpointChannel
  scope: EndpointCapabilityScope
  support: 'supported' | 'unsupported' | 'unreported'
  policyId?: number
  revision?: number
  status?: string
  deployment?: string
  current: boolean
  expired: boolean
  receipts: number
  loadReceipts: number
  functional: number
  rollbacks: number
  receiptFailures: number
  observations: number
  blocked: number
  completed: number
  failed: number
  unknown: number
  conflicts: number
  replayed: number
  delayed: number
  historical: number
  afterChange: number
  emailBlocked: number
  plainCompleted: number
  otherBuild: number
  fixturePair: boolean
}
export interface EndpointAcceptance {
  device: EndpointDevice
  asOf: string
  rows: AcceptanceRow[]
  browserSuiteDigest:string
  browser: { id: number; actorId: number; digest: string; report: BrowserTrial; receivedAt: string; matchesBuild: boolean }[]
  truncated: boolean
  otherPolicyEvents: number
}
export function readBrowserTrial(text: string, device: Pick<EndpointDevice, 'deviceRef' | 'os' | 'osVersion'>): BrowserTrial | undefined {
  if (new TextEncoder().encode(text).length > 3072) return
  try {
    const x = parseResultJSON(text)
    if (!hasOnly(x, ['protocol', 'deviceRef', 'os', 'osVersion', 'browser', 'build', 'suiteDigest', 'checkedAt', 'checks']) ||
      x.protocol !== 'managed-form-v1' || x.deviceRef !== device.deviceRef || !/^[a-f0-9]{64}$/.test(x.deviceRef) ||
      x.os !== device.os || !['darwin', 'linux', 'windows'].includes(x.os) ||
      !device.osVersion || x.osVersion !== device.osVersion || !/^[0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,7}$/.test(x.osVersion) ||
      typeof x.browser !== 'string' || !['chrome', 'edge', 'chromium'].includes(x.browser) ||
      typeof x.build !== 'string' || !/^[0-9]{1,6}(\.[0-9]{1,6}){3}$/.test(x.build) ||
      typeof x.suiteDigest !== 'string' || !/^[0-9a-f]{64}$/.test(x.suiteDigest) || !validTimestamp(x.checkedAt) ||
      !Array.isArray(x.checks) || x.checks.length !== trialChecks.length || x.checks.some((c, i) => c !== trialChecks[i])) return
    return {protocol: x.protocol, deviceRef: x.deviceRef, os: x.os, osVersion: x.osVersion, browser: x.browser,
      build: x.build, checkedAt: x.checkedAt, checks: trialChecks, suiteDigest: x.suiteDigest}
  } catch { return }
}

export function fixtureStatus(r: AcceptanceRow, m: Pick<EndpointAcceptance,'truncated' | 'device'>) {
  if (r.scope !== 'controlled_operations') return ''
  if (!m.device.current || !r.current) return '仅供历史核对'
  if (m.truncated || r.unknown + r.conflicts + r.failed > 0) return '存在未确认或异常结果'
  return r.fixturePair && r.emailBlocked > 0 && r.plainCompleted > 0 && r.deployment === 'applied'
    ? '两项样本均符合预期' : '尚无完整样本对'
}
