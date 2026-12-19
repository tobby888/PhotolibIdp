import assert from 'node:assert/strict'
import { pbkdf2, solveChallenge } from 'altcha/lib'
import { compile } from './compile.js'

// Run against Go's loopback HTTPS test server. Node's fetch has no browser
// cookie jar or document origin, so provide both for this one test origin.
const origin = process.argv[2]
globalThis.location = new URL(origin)
globalThis.isSecureContext = true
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

const { passwordRequest, passwordFetchOptions } = await compile()
async function login(password) {
  const response = await fetch('/api/v1/auth/altcha-challenge', { ...passwordFetchOptions, method: 'POST' })
  assert.equal(response.status, 200)
  const challenge = await response.json()
  const solution = await solveChallenge({ challenge, deriveKey: pbkdf2.deriveKey })
  assert.ok(solution)
  const altcha = btoa(JSON.stringify({ challenge, solution }))
  return passwordRequest('login', { username, password, altcha })
}

const username = 'admin'
const password = 'AdminPass123'
const newPassword = '摄影2026Test!'
await assert.rejects(passwordRequest('login', { username, password }), { code: 'INVALID_ALTCHA' })
assert.equal((await login(password)).user.username, username)
await passwordRequest('change', { oldPassword: password, newPassword })
await assert.rejects(login(password), { status: 401 })
assert.equal((await login(newPassword)).user.username, username)
