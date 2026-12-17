import { skillRuntimeNames } from './skill-baseline.ts'

export type ScanStatus = 'complete' | 'partial' | 'unavailable'
export type Evidence = 'process' | 'agent' | 'local' | 'settings'
interface CatalogNames { cnName?: string; aliases?: string[] }
export interface EndpointTool extends CatalogNames { id: string; name?: string; category?: string }
export interface EndpointAssets {
  scans: { source: string; status: ScanStatus }[]
  agents: (EndpointTool & { source: string })[]
  models: (CatalogNames & {
    ref: string; source: string; family: string; variant?: string; kind: string; format: string
    parameters: string; quantization: string; provider?: string; providerCnName?: string; agent?: string
  })[]
}

export const evidenceLabels: Record<Evidence, string> = {
  process: '进程名称', agent: '应用与扩展目录', local: '本地模型线索', settings: '默认模型配置',
}
export const sourceLabels: Record<string, string> = {
  profile: '应用目录', vscode: 'VS Code 扩展', cursor: 'Cursor 扩展', windsurf: 'Windsurf 扩展',
  trae: 'TRAE 扩展', 'vscode-insiders': 'VS Code Insiders 扩展', ollama: 'Ollama 清单',
  lmstudio: 'LM Studio 模型文件', huggingface: 'Hugging Face 缓存', modelscope: '魔搭 ModelScope 缓存', settings: '默认模型配置',
}
export const categoryLabels: Record<string, string> = {
  coding: '编程助手', assistant: 'AI 助手', agent: 'Agent', runtime: '推理服务', workflow: '工作流',
}
const kinds: Record<string, string> = {
  text: '文本', code: '代码', reasoning: '推理', embedding: '向量嵌入', rerank: '重排序',
  vision: '视觉', audio: '音频', image: '图像', video: '视频', multimodal: '多模态',
}
const formats: Record<string, string> = {
  manifest: '清单', gguf: 'GGUF', safetensors: 'SafeTensors', cache: '缓存目录', config: '配置',
}

interface AssetFinding {
  evidence: Exclude<Evidence, 'process'>
  key: string
  title: string
  source: string
  reference: string
  detail: string
  domestic: boolean
  terms: string[]
}

function catalogName(label?: string) {
  const value = label?.trim()
  return value && value !== 'unknown' ? value : ''
}

function bilingualName(standard: string, chinese: string, family?: string) {
  if (!chinese || standard.includes(chinese)) return standard
  if (chinese.includes(standard) || chinese.includes(standard.replace(/ CN$/, ' 国内版'))) return chinese
  // Some catalog names already include their family, e.g. 月之暗面 Kimi.
  if (family && chinese.endsWith(' ' + family) && standard.startsWith(family + ' ')) {
    return chinese + standard.slice(family.length)
  }
  return chinese + ' · ' + standard
}

export function toolTitle(tool: EndpointTool) {
  return bilingualName(catalogName(tool.name) || tool.id, catalogName(tool.cnName))
}

function includesTerm(fields: string[], search: string) {
  const term = search.toLowerCase()
  return fields.some(field => field.toLowerCase().includes(term))
}

export function matchesTool(tool: EndpointTool, search: string, domesticOnly = false) {
  if (domesticOnly && !catalogName(tool.cnName)) return false
  const category = tool.category ?? ''
  return !search || includesTerm([tool.id, catalogName(tool.name), toolTitle(tool), category, categoryLabels[category] ?? '',
    evidenceLabels.process, ...(tool.aliases ?? [])], search)
}

export function scanIncomplete(process: ScanStatus, assets?: EndpointAssets) {
  return process !== 'complete' || !!assets?.scans?.some(scan => scan.status !== 'complete')
}

const modelSources = new Set(['ollama', 'lmstudio', 'huggingface', 'modelscope', 'settings'])
const settingsAgents: Record<string, string> = { ...skillRuntimeNames, kimi: 'Kimi Code CLI' }

export function assetCounts(items: { assets?: EndpointAssets }[]) {
  // Missing consent or an unavailable scan must not become a zero finding count.
  let agents: number | undefined, models: number | undefined
  for (const { assets } of items) {
    if (!assets) continue
    const scanned = assets.scans.filter(scan => scan.status !== 'unavailable')
    if (scanned.some(scan => !modelSources.has(scan.source))) agents = (agents ?? 0) + assets.agents.length
    if (scanned.some(scan => modelSources.has(scan.source))) models = (models ?? 0) + assets.models.length
  }
  return { agents, models }
}

export function assetFindings(assets?: EndpointAssets): AssetFinding[] {
  if (!assets) return []
  const findings: AssetFinding[] = []
  for (const agent of assets.agents ?? []) {
    const { id, source, category = '', cnName, aliases } = agent
    findings.push({
      evidence: 'agent', key: source + '/' + id, reference: id, title: toolTitle(agent),
      source: sourceLabels[source] || '其他目录', detail: categoryLabels[category] || '类型未知',
      domestic: !!catalogName(cnName), terms: [source, category, catalogName(agent.name), ...(aliases ?? [])],
    })
  }
  for (const model of assets.models ?? []) {
    const { source, ref, kind, format, agent, provider, parameters, quantization, family, variant } = model
    const familyName = catalogName(family)
    const chinese = familyName && catalogName(model.cnName)
    const modelName = familyName ? catalogName(variant) || familyName : '模型系列未知'
    const settings = source === 'settings'
    const detail = [kinds[kind] || '类型未知']
    if (!settings) detail.push(formats[format])
    if (parameters && parameters !== 'unknown') detail.push(parameters + ' 参数')
    if (quantization && quantization !== 'unknown') detail.push(quantization)
    if (provider && provider !== 'unknown') detail.push('配置提供方 ' + bilingualName(provider, catalogName(model.providerCnName)))
    else if (settings) detail.push('配置提供方未知')
    findings.push({
      evidence: settings ? 'settings' : 'local', key: source + '/' + ref, reference: ref,
      title: bilingualName(modelName, chinese, familyName),
      source: settings && agent ? (settingsAgents[agent] || agent) + ' 默认模型' : sourceLabels[source] || '其他来源',
      // Provider, client and cache location are separate from the model's brand.
      domestic: !!chinese, detail: detail.filter(Boolean).join(' · '),
      terms: [source, catalogName(kind), format, agent ?? '', familyName, ...(model.aliases ?? [])],
    })
  }
  return findings
}

export function matchesFinding(row: AssetFinding, scope: Evidence | '', search: string, domesticOnly = false) {
  if ((scope && scope !== row.evidence) || (domesticOnly && !row.domestic)) return false
  return !search || includesTerm([row.title, row.reference, row.detail, row.source, evidenceLabels[row.evidence], ...row.terms], search)
}
