import { hasOnly } from './catalog-results.ts'
import { validTimestamp } from './result-fields.ts'

const platforms = ['dify', 'coze', 'kubernetes', 'langchain', 'langgraph', 'crewai', 'autogen', 'other']
const environments = ['production', 'staging', 'development', 'test', 'other']

export function namespaceRef(value: string) {
  return /^ns-[a-f0-9]{40}$/.test(value)
}

export function parseAgentSnapshot(input: unknown, applications: readonly {id: string}[]) {
  if (!hasOnly(input, ['sourceId', 'observedAt', 'assets']) || typeof input.sourceId !== 'string' ||
      !/^manual\/[a-f0-9]{40}$/.test(input.sourceId) || !validTimestamp(input.observedAt) ||
      !Array.isArray(input.assets) || input.assets.length > 100) return
  const assets = []
  const seen = new Set<string>()
  for (const asset of input.assets) {
    if (!hasOnly(asset, ['id', 'name', 'platform', 'environment', 'owner', 'applicationId'])) return
    const { id, name, platform, environment, owner, applicationId } = asset
    if (typeof id !== 'string' || !/^agent-[a-f0-9]{40}$/.test(id) || name !== id || seen.has(id) ||
        typeof platform !== 'string' || !platforms.includes(platform) ||
        typeof environment !== 'string' || !environments.includes(environment) ||
        (owner !== undefined && owner !== '' && owner !== 'configured')) return
    if (applicationId !== undefined && applicationId !== '' &&
        (typeof applicationId !== 'string' || !/^[A-Za-z0-9][A-Za-z0-9_.:-]{0,79}$/.test(applicationId) ||
         !applications.some(app => app.id === applicationId))) return
    seen.add(id)
    assets.push({ id, name: id, platform, environment, ...(owner ? {owner: 'configured'} : {}),
      ...(applicationId ? { applicationId } : {}) })
  }
  return { sourceId: input.sourceId, observedAt: input.observedAt, assets }
}
