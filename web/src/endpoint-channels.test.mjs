import test from 'node:test'
import assert from 'node:assert/strict'
import {
  endpointEnforcementScopes,
  endpointPoliciesPath,
  endpointPolicyMatchesIdentity,
  endpointPolicyRevision,
  latestEndpointPolicy,
} from './endpoint-channels.ts'

function makePolicy(overrides = {}) {
  return {
    id: 1,
    sourceId: 12,
    sourceName: 'Win-Endpoint-01',
    deviceRef: 'a'.repeat(64),
    os: 'windows',
    channel: 'clipboard',
    scope: 'controlled_operations',
    mode: 'monitor',
    categories: [],
    revision: 1,
    reason: 'endpoint_policy_request',
    durationMinutes: 60,
    createdAt: '2026-12-13T00:00:00Z',
    expiresAt: '2026-12-13T01:00:00Z',
    creator: 'alice',
    status: 'approved',
    digest: 'b'.repeat(64),
    capabilityDigest: 'c'.repeat(64),
    executor: 'windows_agent',
    current: true,
    deploymentState: 'applied',
    canReview: false,
    ...overrides,
  }
}

test('endpointPoliciesPath includes optional scope alongside sourceId and channel while staying compatible without scope', () => {
  const base = '/api/v1/workspaces/demo/endpoint'
  assert.equal(endpointPoliciesPath(base), `${base}/policies`)
  assert.equal(
    endpointPoliciesPath(base, { sourceId: 0, channel: '', scope: '' }),
    `${base}/policies`,
  )
  assert.equal(
    endpointPoliciesPath(base, { sourceId: 12, channel: 'usb' }),
    `${base}/policies?sourceId=12&channel=usb`,
  )
  for (const scope of endpointEnforcementScopes) {
    assert.equal(
      endpointPoliciesPath(base, { sourceId: 12, channel: 'clipboard', scope }),
      `${base}/policies?sourceId=12&channel=clipboard&scope=${scope}`,
    )
  }
  assert.equal(
    endpointPoliciesPath(base, { scope: 'native_control' }),
    `${base}/policies?scope=native_control`,
  )
  assert.equal(
    endpointPoliciesPath(base, { sourceId: -3, channel: 'print', scope: 'invalid_scope' }),
    `${base}/policies?channel=print`,
  )
})

test('endpointPolicyRevision and latestEndpointPolicy match exact sourceId, channel, and scope', () => {
  const target = { sourceId: 12, channel: 'clipboard', scope: 'session_response' }
  const otherScopeFlood = Array.from({ length: 105 }, (_, index) =>
    makePolicy({
      id: 200 + index,
      sourceId: 12,
      channel: 'clipboard',
      scope: 'controlled_operations',
      revision: index + 1,
    }),
  )
  const items = [
    ...otherScopeFlood,
    makePolicy({ id: 50, sourceId: 12, channel: 'clipboard', scope: 'session_response', revision: 4, status: 'superseded' }),
    makePolicy({ id: 55, sourceId: 12, channel: 'clipboard', scope: 'session_response', revision: 7, status: 'approved' }),
    makePolicy({ id: 52, sourceId: 12, channel: 'clipboard', scope: 'session_response', revision: 6, status: 'revoked' }),
    makePolicy({ id: 90, sourceId: 99, channel: 'clipboard', scope: 'session_response', revision: 42 }),
    makePolicy({ id: 91, sourceId: 12, channel: 'usb', scope: 'session_response', revision: 50 }),
  ]

  const latest = latestEndpointPolicy(items, target)
  assert.equal(latest?.id, 55)
  assert.equal(latest?.revision, 7)
  assert.equal(endpointPolicyRevision(items, target), 7)
  assert.equal(endpointPolicyRevision(items, { sourceId: 12, channel: 'clipboard', scope: 'native_control' }), 0)
  assert.equal(latestEndpointPolicy(items, { sourceId: 12, channel: 'clipboard', scope: 'native_control' }), undefined)
})

test('endpointPolicyRevision handles empty, invalid revisions, and tie-breaks deterministically', () => {
  const target = { sourceId: 8, channel: 'usb', scope: 'native_control' }
  assert.equal(endpointPolicyRevision([], target), 0)
  assert.equal(endpointPolicyRevision(undefined, target), 0)
  assert.equal(endpointPolicyMatchesIdentity(null, target), false)

  const items = [
    makePolicy({ id: 10, sourceId: 8, channel: 'usb', scope: 'native_control', revision: -2 }),
    makePolicy({ id: 11, sourceId: 8, channel: 'usb', scope: 'native_control', revision: 1.5 }),
    makePolicy({ id: 12, sourceId: 8, channel: 'usb', scope: 'native_control', revision: 3 }),
    makePolicy({ id: 15, sourceId: 8, channel: 'usb', scope: 'native_control', revision: 3 }),
  ]
  const latest = latestEndpointPolicy(items, target)
  assert.equal(latest?.id, 15)
  assert.equal(endpointPolicyRevision(items, target), 3)
})
