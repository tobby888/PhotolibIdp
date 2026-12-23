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

function withNavigator(properties) {
  return { ...environment, navigator: { ...environment.navigator, ...properties } }
}

const GiB = 1024 ** 3

function hardware({
  model = 'Device A', mobile = false, architecture = 'arm', bitness = '64',
  quota = 128 * GiB, usage = 0, vendor = 'Vendor A', gpuArchitecture = 'GPU A',
} = {}) {
  const hints = { model, architecture, bitness }
  return withNavigator({
    userAgentData: {
      platform: 'Test OS', mobile,
      getHighEntropyValues: async keys => Object.fromEntries(keys.map(key => [key, hints[key]])),
    },
    storage: { estimate: async () => ({ quota, usage }) },
    gpu: { requestAdapter: async () => ({ info: { vendor, architecture: gpuArchitecture } }) },
  })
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

test('hardware changes affect only the device digest', async () => {
  const fp = await collectFingerprints(hardware())
  for (const change of [
    { model: 'Device B' }, { mobile: true }, { architecture: 'x86' }, { bitness: '32' },
    { quota: 256 * GiB }, { vendor: 'Vendor B' }, { gpuArchitecture: 'GPU B' },
  ]) {
    const updated = await collectFingerprints(hardware(change))
    assert.equal(updated.browser, fp.browser)
    assert.notEqual(updated.device, fp.device, Object.keys(change)[0])
  }
  assert.deepEqual(await collectFingerprints(hardware({ quota: 127 * GiB, usage: GiB })), fp)
})

test('WebGL fallback uses renderer metadata and releases its context', async () => {
  let renderer = 'GPU A'
  let releases = 0
  const gl = {
    getExtension(name) {
      if (name === 'WEBGL_debug_renderer_info') return { UNMASKED_VENDOR_WEBGL: 1, UNMASKED_RENDERER_WEBGL: 2 }
      if (name === 'WEBGL_lose_context') return { loseContext: () => { releases++ } }
    },
    getParameter: key => key === 1 ? 'Vendor' : renderer,
  }
  const document = { createElement: () => ({ getContext: () => gl }) }
  const first = await collectFingerprints({ ...environment, document })
  renderer = 'GPU B'
  const second = await collectFingerprints({ ...environment, document })
  assert.equal(second.browser, first.browser)
  assert.notEqual(second.device, first.device)
  gl.getParameter = () => { throw new Error('blocked') }
  assert.deepEqual(await collectFingerprints({ ...environment, document }), await collectFingerprints(environment))
  assert.equal(releases, 3)
})

test('unavailable hardware APIs preserve the original fingerprints and other signals', async () => {
  const blocked = {
    ...environment.navigator,
    get userAgentData() { throw new Error('blocked') },
    storage: { estimate: async () => { throw new Error('denied') } },
    gpu: { requestAdapter: async () => null },
  }
  const original = await collectFingerprints(environment)
  assert.deepEqual(await collectFingerprints({ ...environment, navigator: blocked }), original)
  blocked.gpu = hardware().navigator.gpu
  const gpuOnly = await collectFingerprints(withNavigator({ gpu: blocked.gpu }))
  assert.deepEqual(await collectFingerprints({ ...environment, navigator: blocked }), gpuOnly)
  const masked = withNavigator({
    storage: { estimate: async () => ({ quota: NaN }) },
    gpu: { requestAdapter: async () => ({ info: { vendor: '', architecture: '' } }) },
  })
  assert.deepEqual(await collectFingerprints(masked), original)
})

test('stalled APIs preserve other signals and cannot start late WebGL probes', { timeout: 2000 }, async t => {
  const { userAgentData } = hardware().navigator
  const expected = await collectFingerprints(withNavigator({ userAgentData }))
  const storage = { estimate: () => new Promise(() => {}) }
  const adapter = Promise.withResolvers()
  const gpu = { requestAdapter: () => adapter.promise }
  const document = { createElement: t.mock.fn() }
  const env = { ...withNavigator({ userAgentData, gpu, storage }), document }
  assert.deepEqual(await collectFingerprints(env), expected)
  adapter.resolve(null)
  await adapter.promise
  assert.equal(document.createElement.mock.callCount(), 0)
})

test('blocked and missing browser APIs omit fingerprints', async () => {
  assert.deepEqual(await collectFingerprints({}), {})
  assert.deepEqual(await collectFingerprints({
    ...environment, get screen() { throw new Error('blocked') },
  }), {})
})

test('fingerprints are collected once from challenge to submit within the page', async t => {
  globalThis.location = environment.location
  globalThis.screen = environment.screen
  const { navigator } = hardware()
  const estimate = t.mock.method(navigator.storage, 'estimate')
  t.mock.getter(globalThis, 'navigator', () => navigator)
  const [first, concurrent] = await Promise.all([fingerprints(), fingerprints()])
  assert.ok(first.device)
  assert.deepEqual(concurrent, first)
  globalThis.screen = { ...environment.screen, width: 1440 }
  assert.deepEqual(await fingerprints(), first)
  assert.equal(estimate.mock.callCount(), 1)
})
