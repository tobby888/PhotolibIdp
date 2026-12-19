import assert from 'node:assert/strict'
import { randomBytes } from 'node:crypto'
import test from 'node:test'
import { Aes256Gcm, CipherSuite, DhkemP384HkdfSha384, HkdfSha384 } from '@hpke/core'
import { compile } from '../test/compile.js'

const origin = 'https://auth.example.test'
globalThis.location = new URL(origin)
globalThis.isSecureContext = true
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
  const cases = [
    ['login', 'POST', '/api/v1/auth/login', { username, password, altcha: 'login-proof' }],
    ['initial', 'PUT', '/api/v1/auth/initial-password', { initialPassword: 'temporary', newPassword: password }],
    ['change', 'PUT', '/api/v1/auth/password', { oldPassword: 'original', newPassword: password }],
    ['register', 'POST', '/api/v1/public/registrations', {
      code: 'invite', username: 'member', email: username, displayName: '小明',
      password, confirmPassword: password, emailToken: 'email-ticket',
    }],
    ['reset', 'POST', '/api/v1/public/password-resets/confirm', {
      token: 'reset-ticket', newPassword: password, confirmPassword: password,
    }],
  ]
  const keys = await suite.kem.generateKeyPair()
  const publicKey = Buffer.from(await suite.kem.serializePublicKey(keys.publicKey)).toString('base64')
  for (const [action, method, path, data] of cases) {
    await t.test(action, async t => {
      const id = randomBytes(32).toString('base64url')
      const requests = t.mock.method(globalThis, 'fetch', async (url, options) => {
        assert.equal(options.redirect, 'error')
        assert.equal(options.mode, 'same-origin')
        assert.equal(options.referrerPolicy, 'strict-origin')
        assert.notEqual(options.referrer, '') // An empty referrer also makes WebKit send Origin: null.
        assert.equal(options.cache, 'no-store')
        if (url === '/api/v1/auth/password-challenge') {
          assert.equal(options.method, 'POST')
          assert.equal(options.body, undefined)
          return Response.json({ data: { id, publicKey } })
        }
        assert.equal(url, path)
        assert.equal(options.method, method)
        assert.ok(!options.body.includes(password))
        const envelope = JSON.parse(options.body)
        assert.deepEqual(Object.keys(envelope).sort(), ['challengeId', 'ciphertext'])
        assert.equal(envelope.challengeId, id)
        const sealed = Buffer.from(envelope.ciphertext, 'base64')
        const info = new TextEncoder().encode('PhotolibIdp/v1\n' + origin + '\n' + method + ' ' + path + '\n' + id)
        const plain = await suite.open({
          recipientKey: keys.privateKey, enc: sealed.subarray(0, 97), info,
        }, sealed.subarray(97))
        assert.equal(plain.byteLength, 1024)
        assert.deepEqual(JSON.parse(new TextDecoder().decode(plain)), data)
        return Response.json({ data: { success: true } })
      })
      assert.deepEqual(await passwordRequest(action, { ...data, unrelated: 'omit' }), { success: true })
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
    await assert.rejects(passwordRequest('login', {}), /HTTPS/)
    assert.equal(fetch.mock.callCount(), 0)
  } finally {
    globalThis.isSecureContext = true
  }
  await assert.rejects(passwordRequest('login', { username: 'test', password: 'never-send' }))
  assert.equal(fetch.mock.callCount(), 1)
  assert.equal(fetch.mock.calls[0].arguments[1].body, undefined)
})
