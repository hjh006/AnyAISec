import { request } from './api'
import type { DiscoverySource } from './discovery'

// Both the sampling dialog and run history must be able to select sources
// outside the first page, using the same workspace and server cursor.
export async function fetchDiscoverySources(path: string, signal: AbortSignal) {
  const sources: DiscoverySource[] = []
  let cursor = 0
  while (!signal.aborted) {
    const data = await request<{ items: DiscoverySource[]; hasMore?: boolean; nextAfter?: number }>(
      path + '?after=' + cursor + '&limit=100', { signal })
    if (!Array.isArray(data?.items)) throw new Error('未能读取来源列表')
    sources.push(...data.items)
    if (!data.hasMore) break
    if (!data.nextAfter || data.nextAfter <= cursor) throw new Error('无法读取下一页数据来源')
    cursor = data.nextAfter
  }
  signal.throwIfAborted()
  return sources
}
