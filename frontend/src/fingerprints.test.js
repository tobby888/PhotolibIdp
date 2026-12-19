import assert from 'node:assert/strict'
import test from 'node:test'
import { collectFingerprints, fingerprints } from './fingerprints.js'

const environment = {
  location: { origin: 'https://auth.example.test' },
  navigator: {
    userAgent: 'Test Browser', languages: ['zh-CN', 'en'], platform: 'Test Platform',
    hardwareConcurrency: 8, deviceMemory: 8, maxTouchPoints: 5,
  },
  screen: { width: 1024, height: 768, colorDepth: 24 },
}

test('site-specific browser and device digests are stable and independent', async () => {
  const fp = await collectFingerprints(environment)
  assert.deepEqual(Object.keys(fp).sort(), ['browser', 'device'])
  for (const digest of Object.values(fp)) assert.match(digest, /^[\w-]{43}$/)
  const rotated = { ...environment.screen, width: 768, height: 1024 }
  assert.deepEqual(await collectFingerprints({ ...environment, screen: rotated }), fp)
  const updated = await collectFingerprints({
    ...environment, navigator: { ...environment.navigator, userAgent: 'Another Browser' },
  })
  assert.notEqual(updated.browser, fp.browser)
  assert.equal(updated.device, fp.device)
  const resized = await collectFingerprints({
    ...environment, screen: { ...rotated, width: 1440 },
  })
  assert.equal(resized.browser, fp.browser)
  assert.notEqual(resized.device, fp.device)
  const otherSite = await collectFingerprints({ ...environment, location: { origin: 'https://other.test' } })
  assert.notEqual(otherSite.browser, fp.browser)
  assert.notEqual(otherSite.device, fp.device)
})

test('blocked and missing browser APIs omit fingerprints', async () => {
  assert.deepEqual(await collectFingerprints({}), {})
  assert.deepEqual(await collectFingerprints({
    ...environment, get screen() { throw new Error('blocked') },
  }), {})
})

test('fingerprints remain stable from challenge to submit within the page', async () => {
  globalThis.location = environment.location
  globalThis.screen = environment.screen
  const first = await fingerprints()
  assert.ok(first.device)
  globalThis.screen = { ...environment.screen, width: 1440 }
  assert.deepEqual(await fingerprints(), first)
})
