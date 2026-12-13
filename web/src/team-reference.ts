export const teamLabels: Record<string,string> = {
  security: '安全', operations: '运维', governance: '治理',
  privacy: '隐私', legal: '法务', compliance: '合规', 自动采集: '自动采集',
}

export function isTeamReference(value: unknown): value is string {
  return typeof value === 'string' && (Object.hasOwn(teamLabels, value) || /^team-[a-f0-9]{32}$/.test(value))
}

export function teamLabel(value: string) {
  return Object.hasOwn(teamLabels, value) ? teamLabels[value] : value
}
