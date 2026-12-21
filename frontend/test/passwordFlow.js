import assert from 'node:assert/strict'
import { pbkdf2, solveChallenge } from 'altcha/lib'
import { compile } from './compile.js'

// Run against Go's loopback HTTPS test server. Node's fetch has no browser
// cookie jar or document origin, so provide both for this one test origin.
const origin = process.argv[2]
globalThis.location = new URL(origin)
globalThis.isSecureContext = true
globalThis.screen = { width: 1280, height: 720, colorDepth: 24 }
const cookies = new Map()
const request = globalThis.fetch
globalThis.fetch = async (path, options) => {
  const headers = new Headers(options.headers)
  headers.set('Origin', origin)
  headers.set('Cookie', [...cookies.values()].join('; '))
  const res = await request(origin + path, { ...options, headers })
  for (const cookie of res.headers.getSetCookie()) {
    cookies.set(cookie.split('=')[0], cookie.split(';')[0])
  }
  return res
}

const { passwordRequest } = await compile()
async function proof(purpose, cost = 10000) {
  const challenge = await passwordRequest('altcha', { purpose })
  assert.equal(challenge.parameters.data.purpose, purpose)
  assert.equal(challenge.parameters.cost, cost)
  const solution = await solveChallenge({ challenge, deriveKey: pbkdf2.deriveKey })
  assert.ok(solution)
  return btoa(JSON.stringify({ challenge, solution }))
}
async function login(password) {
  return passwordRequest('login', { username, password, altcha: await proof('login') })
}

const username = 'admin'
const password = 'AdminPass123'
const newPassword = '摄影2026Test!'
assert.equal((await passwordRequest('policy')).required, true)
await assert.rejects(passwordRequest('login', { username, password }), { code: 'INVALID_ALTCHA' })
assert.equal((await login(password)).user.username, username)
assert.ok(cookies.has('__Host-photolib-idp-device'))
const member = await passwordRequest('createUser', { username: 'test-member', displayName: '测试成员' })
assert.ok(member.initialPassword)
const reset = await passwordRequest('adminReset', { id: member.user.id, altcha: await proof('admin-reset') })
assert.ok(reset.initialPassword && reset.initialPassword !== member.initialPassword)
await passwordRequest('change', { oldPassword: password, newPassword })
await assert.rejects(login(password), { status: 401 })
assert.equal((await login(newPassword)).user.username, username)
const history = await (await fetch('/api/v1/login-logs?username=admin', {})).json()
assert.deepEqual(history.data.items.map(e => e.result), ['SUCCESS', 'INVALID_CREDENTIALS', 'SUCCESS'])
const digest = history.data.items[0].browserFingerprint
assert.match(digest, /^[\w-]{43}$/)
assert.ok(history.data.items.every(e => e.browserFingerprint === digest && e.altchaCost === 10000))
const csv = await (await fetch('/api/v1/login-logs/export.csv?status=success', {})).text()
assert.equal(csv.trim().split('\r\n').length, 3)
assert.ok(csv.includes(digest) && !csv.includes(password) && !csv.includes(newPassword))
const temporary = await passwordRequest('login', {
  username: member.user.username, password: reset.initialPassword, altcha: await proof('login', 5000),
})
assert.equal(temporary.mustChangePassword, true)
const changed = await passwordRequest('initial', {
  initialPassword: reset.initialPassword, newPassword, altcha: await proof('initial'),
})
assert.equal(changed.mustChangePassword, false)
assert.equal((await fetch('/api/v1/login-logs/export.csv', {})).status, 403)
