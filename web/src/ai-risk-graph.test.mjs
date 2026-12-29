import test from 'node:test'
import assert from 'node:assert/strict'
import { affectedApplications, matchRiskNode, riskIndex, riskLayout, startNode, validRiskGraph } from './ai-risk-graph.ts'

const node = (kind, id, changes = {}) => ({ id, kind, status: 'active', ...changes })
const graph = {
  generatedAt: '2026-12-18T00:00:00Z', catalogSource: 'published', revision: 7,
  scannedSteps: 5, verifiedSteps: 4, hours: 168, truncated: false,
  nodes: [
    node('application', 'app-1'), node('application', 'app-2'), node('application', 'app-3'),
    node('tool', 'tool-1', { highImpact: true }), node('task', 'job'), node('task', 'other'),
    node('finding', 'risk', { rule: 'repeated_denials', status: 'observed', severity: 'medium' }),
  ],
  edges: [
    { from: 'app-1', to: 'tool-1', basis: 'catalog', relation: 'application_tool' },
    { from: 'app-2', to: 'tool-1', basis: 'catalog', relation: 'application_tool' },
    { from: 'app-1', to: 'job', basis: 'task', relation: 'application_task' },
    { from: 'app-3', to: 'other', basis: 'task', relation: 'application_task' },
    { from: 'job', to: 'other', basis: 'task', relation: 'task_delegation' },
    { from: 'job', to: 'tool-1', basis: 'observed', relation: 'task_tool', outcome: 'failed', receiptId: 99 },
    ...[100, 101, 102].map(receiptId => ({ from: 'job', to: 'risk', basis: 'observed', relation: 'task_finding', outcome: 'denied', receiptId })),
  ],
}

test('graph requires a matched time window and unambiguous endpoints', () => {
  assert.equal(validRiskGraph(graph, 168), true)
  assert.equal(validRiskGraph(graph, 24), false)
  assert.equal(validRiskGraph({ ...graph, nodes: graph.nodes.slice(1) }, 168), false)
  assert.equal(validRiskGraph({ ...graph, nodes: [...graph.nodes, graph.nodes[0]] }, 168), false)
  assert.equal(validRiskGraph({ ...graph, edges: [{ ...graph.edges[0], relation: 'constructor' }] }, 168), false)
})

test('graph filtering, rule search and starting node use actual relationships', () => {
  assert.equal(matchRiskNode(graph.nodes[3], 'tool', '高影响'), true)
  assert.equal(matchRiskNode(graph.nodes[3], 'model', 'tool'), false)
  assert.equal(matchRiskNode(graph.nodes[6], '', '多次拒绝'), true)
  assert.equal(startNode(graph.nodes, riskIndex(graph, '')).id, 'job')
  assert.equal(startNode(graph.nodes, riskIndex(graph, 'catalog')).id, 'app-1')
})

test('cross-application impact is bounded, excludes the origin and respects evidence filters', () => {
  const index = riskIndex(graph, '')
  const related = affectedApplications(index, 'app-1')
  assert.deepEqual(related.map(r => r.application.id), ['app-2'])
  assert.equal(related[0].via.id, 'tool-1')
  assert.deepEqual(related[0].basis, ['catalog', 'catalog'])
  assert.deepEqual(affectedApplications(riskIndex(graph, 'task'), 'app-1'), [])
  const task = affectedApplications(index, 'job')
  assert.equal(task.filter(r => r.application.id === 'app-1').length, 1)
  assert.equal(task.find(r => r.application.id === 'app-1').via, undefined)
  assert.equal(affectedApplications(index, 'risk').length, 1)
})

test('layout combines parallel edges without losing receipts and fits phone and desktop widths', () => {
  const links = riskIndex(graph, '').get('job')
  assert.equal(links.filter(l => l.neighbor.id === 'risk').length, 3)
  for (const w of [294, 360, 650, 1100, 1440]) {
    const layout = riskLayout(graph.nodes[4], links, w)
    assert.equal(layout.others.length, 4)
    const points = [{ x: layout.centerX, y: layout.centerY }, ...layout.others]
    for (const p of points) {
      assert.ok(p.x >= layout.card / 2 && p.x <= w - layout.card / 2)
      assert.ok(p.y >= 42 && p.y <= layout.height - 42)
      for (const q of points) {
        if (p !== q) assert.ok(Math.abs(p.x - q.x) >= layout.card || Math.abs(p.y - q.y) >= 90)
      }
    }
  }
})
