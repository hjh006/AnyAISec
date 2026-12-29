import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readBrowserTrial, fixtureStatus, trialChecks } from './endpoint-acceptance.ts'
const device = {deviceRef:'a'.repeat(64), os:'windows', osVersion:'10.0.26100', current:true}
const report = {protocol:'managed-form-v1', deviceRef:device.deviceRef, os:device.os, osVersion:device.osVersion,
  browser:'edge',build:'150.0.1500.3',suiteDigest:'b'.repeat(64),checkedAt:'2026-12-18T02:07:04.000Z',checks:trialChecks}
test('browser import binds the device, build and exact checks before upload', () => {
  const body = JSON.stringify(report)
  assert.deepEqual(readBrowserTrial(body,device),report)
  for (const extra of [{cookie:'synthetic'}, {build:'a.b.c.d'}, {os:'linux'}, {osVersion:'10.0.26099'},
    {deviceRef:'c'.repeat(64)}, {browser:'other'}, {suiteDigest:'x'.repeat(64)}, {checks:trialChecks.slice(1)},
    {checks:[...trialChecks].reverse()}, {checkedAt:'2026-02-31T00:00:00Z'}]) {
    assert.equal(readBrowserTrial(JSON.stringify({...report,...extra}),device),undefined)
  }
  assert.equal(readBrowserTrial(body.replace('{"protocol"', '{"protocol":"one","protocol"'),device),undefined)
  assert.equal(readBrowserTrial(body + ' '.repeat(3072), device),undefined)
})
test('a loaded policy or historical success is insufficient for a current fixture result', () => {
  const row = {scope:'controlled_operations',deployment:'applied',emailBlocked:1,plainCompleted:1,fixturePair:true,
    current:true,unknown:0,conflicts:0,failed:0}
  const passed = fixtureStatus(row,{device})
  assert.equal(passed,'两项样本均符合预期')
  for (const extra of [{emailBlocked:0},{plainCompleted:0},{failed:1},{conflicts:1},{unknown:1},{fixturePair:false},
    {deployment:'expired'},{scope:'observation'},{current:false}]) assert.notEqual(fixtureStatus({...row,...extra},{device}),passed)
  assert.notEqual(fixtureStatus(row,{device,truncated:true}),passed)
  assert.notEqual(fixtureStatus(row,{device:{...device,current:false}}),passed)
})
