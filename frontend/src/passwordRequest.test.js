import assert from 'node:assert/strict'
import { randomBytes } from 'node:crypto'
import test from 'node:test'
import { Aes256Gcm, CipherSuite, DhkemP384HkdfSha384, HkdfSha384 } from '@hpke/core'
import { compile } from '../test/compile.js'
import { collectFingerprints } from './fingerprints.js'

const origin = 'https://auth.example.test'
globalThis.location = new URL(origin)
globalThis.isSecureContext = true
globalThis.screen = { width: 1280, height: 720, colorDepth: 24 }
const suite = new CipherSuite({
  kem: new DhkemP384HkdfSha384(), kdf: new HkdfSha384(), aead: new Aes256Gcm(),
})
const { passwordRequest } = await compile()

test('each build produces distinct password programs', async () => {
  assert.notEqual((await compile()).passwordRequest, passwordRequest)
})

test('the VM encrypts only the selected fields, bound to origin, method, path and challenge', async t => {
  const password = '摄影会员 12345!'
  const username = 'member@example.test'
  const model = 'Test Device 123'
  const quota = 128 * 1024 ** 3
  const nav = { userAgent: 'Test Browser', languages: ['zh-CN'], platform: 'Test OS', hardwareConcurrency: 8 }
  t.mock.getter(globalThis, 'navigator', () => nav)
  const basic = await collectFingerprints(globalThis)
  nav.userAgentData = { getHighEntropyValues: async () => ({ model, architecture: 'arm', bitness: '64' }) }
  nav.storage = { estimate: async () => ({ quota }) }
  const fingerprints = await collectFingerprints(globalThis)
  assert.deepEqual(Object.keys(fingerprints).sort(), ['browser', 'device'])
  assert.equal(fingerprints.browser, basic.browser)
  assert.notEqual(fingerprints.device, basic.device)
  for (const digest of Object.values(fingerprints)) assert.match(digest, /^[\w-]{43}$/)
  const cases = [
    ['policy', 'POST', '/api/v1/auth/login-policy', { fingerprints }],
    ['altcha', 'POST', '/api/v1/auth/altcha-challenge', { purpose: 'login', fingerprints }],
    ['login', 'POST', '/api/v1/auth/login', { username, password, altcha: 'login-proof', website: 'trap', fingerprints }],
    ['initial', 'PUT', '/api/v1/auth/initial-password', {
      initialPassword: 'temporary', newPassword: password, altcha: 'initial-proof', fingerprints,
    }],
    ['change', 'PUT', '/api/v1/auth/password', { oldPassword: 'original', newPassword: password }],
    ['register', 'POST', '/api/v1/public/registrations', {
      code: 'invite', username: 'member', email: username, displayName: '小明',
      password, confirmPassword: password, emailToken: 'email-ticket',
    }],
    ['requestReset', 'POST', '/api/v1/public/password-resets', { identifier: username, altcha: 'mail-proof', fingerprints }],
    ['inspectReset', 'POST', '/api/v1/public/password-resets/inspect', { token: 'reset-ticket' }],
    ['reset', 'POST', '/api/v1/public/password-resets/confirm', {
      token: 'reset-ticket', newPassword: password, confirmPassword: password, altcha: 'reset-proof', fingerprints,
    }],
    ['createUser', 'POST', '/api/v1/users', { username, displayName: '会员', admin: false }],
    ['adminReset', 'PUT', '/api/v1/users/42/password', { altcha: 'admin-proof', fingerprints }],
  ]
  const keys = await suite.kem.generateKeyPair()
  const publicKey = Buffer.from(await suite.kem.serializePublicKey(keys.publicKey)).toString('base64')
  for (const [action, method, path, data] of cases) {
    await t.test(action, async t => {
      const id = randomBytes(32).toString('base64url')
      const receivesPassword = action === 'createUser' || action === 'adminReset'
      const requests = t.mock.method(globalThis, 'fetch', async (url, options) => {
        assert.equal(options.redirect, 'error')
        assert.equal(options.mode, 'same-origin')
        assert.equal(options.referrerPolicy, 'strict-origin')
        assert.notEqual(options.referrer, '') // An empty referrer also makes WebKit send Origin: null.
        assert.equal(options.cache, 'no-store')
        for (const secret of [password, fingerprints.browser, fingerprints.device, model, quota]) {
          assert.ok(!JSON.stringify([url, options.headers, options.body]).includes(secret))
        }
        if (url === '/api/v1/auth/password-challenge') {
          assert.equal(options.method, 'POST')
          assert.equal(options.body, undefined)
          return Response.json({ data: { id, publicKey } })
        }
        assert.equal(url, path)
        assert.equal(options.method, method)
        assert.deepEqual(options.headers, { 'Content-Type': 'application/json' })
        const envelope = JSON.parse(options.body)
        assert.deepEqual(Object.keys(envelope).sort(), ['challengeId', 'ciphertext'])
        assert.equal(envelope.challengeId, id)
        const sealed = Buffer.from(envelope.ciphertext, 'base64')
        const info = new TextEncoder().encode('PhotolibIdp/v1\n' + origin + '\n' + method + ' ' + path + '\n' + id)
        const plain = await suite.open({
          recipientKey: keys.privateKey, enc: sealed.subarray(0, 97), info,
        }, sealed.subarray(97))
        assert.equal(plain.byteLength, 1024)
        const { replyKey, ...fields } = JSON.parse(new TextDecoder().decode(plain))
        assert.deepEqual(fields, data)
        if (receivesPassword) {
          const recipientPublicKey = await suite.kem.deserializePublicKey(Buffer.from(replyKey, 'base64'))
          const info = new TextEncoder().encode(`PhotolibIdp/initial-password/v1\n${origin}\n${method} ${path}`)
          const { enc, ct } = await suite.seal({ recipientPublicKey, info }, new TextEncoder().encode(password))
          const encryptedInitialPassword = Buffer.concat([Buffer.from(enc), Buffer.from(ct)]).toString('base64')
          return Response.json({ data: { encryptedInitialPassword } })
        }
        assert.equal(replyKey, undefined)
        return Response.json({ data: { success: true } })
      })
      const res = await passwordRequest(action, {
        ...data, id: '42', unrelated: 'omit', fingerprints: 'ignored', replyKey: 'ignored',
      })
      if (receivesPassword) assert.equal(res.initialPassword, password)
      else assert.deepEqual(res, { success: true })
      assert.equal(requests.mock.callCount(), 2)
    })
  }
})

test('an insecure context or a malformed challenge never triggers a plaintext fallback', async t => {
  const fetch = t.mock.method(globalThis, 'fetch', async () => Response.json({ data: {
    id: randomBytes(32).toString('base64url'), publicKey: 'AAAA',
  } }))
  globalThis.isSecureContext = false
  try {
    for (const action of ['login', 'policy', 'altcha', 'initial', 'requestReset', 'reset', 'adminReset', 'createUser']) {
      await assert.rejects(passwordRequest(action), /HTTPS/)
    }
    assert.equal(fetch.mock.callCount(), 0)
  } finally {
    globalThis.isSecureContext = true
  }
  await assert.rejects(passwordRequest('login', { username: 'test', password: 'never-send' }))
  assert.equal(fetch.mock.callCount(), 1)
  assert.equal(fetch.mock.calls[0].arguments[1].body, undefined)
})
