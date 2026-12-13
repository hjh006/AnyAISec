import assert from 'node:assert/strict'
import test from 'node:test'
import { taxonomyParents } from './classification-workbench.ts'

const node = (id, parentId = null) => ({ id, parentId, name: String(id), revision: 1, enabled: true })
const tree = [node(1), node('2', 1), node(3, 2), node(4, 3), node(5, 4), node(6), node(7, 6)]
const parents = editing => taxonomyParents(tree, editing).map(n => Number(n.id))

test('new categories accept level four as a parent and exclude level five', () => {
  assert.deepEqual(parents(), [1, 2, 3, 4, 6, 7])
})

test('a proposed move preserves room for all descendants and cannot form a cycle', () => {
  assert.deepEqual(parents(tree[0]), [])
  assert.deepEqual(parents(tree[1]), [1, 6])
  assert.deepEqual(parents(tree[5]), [1, 2, 3])
  assert.deepEqual(parents(tree[6]), [1, 2, 3, 4, 6])
})

test('incomplete or circular parent paths are never offered', () => {
  const root = node(4)
  assert.deepEqual(taxonomyParents([node(1,2), node(2,1), node(3,42), root]), [root])
})
