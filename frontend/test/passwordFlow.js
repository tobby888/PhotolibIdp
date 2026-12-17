import assert from 'node:assert/strict'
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

const { passwordRequest } = await compile()
const username = 'admin'
const password = 'AdminPass123'
const newPassword = '摄影2026Test!'
const login = await passwordRequest('login', { username, password })
assert.equal(login.user.username, username)
await passwordRequest('change', { oldPassword: password, newPassword })
await assert.rejects(passwordRequest('login', { username, password }), { status: 401 })
const updated = await passwordRequest('login', { username, password: newPassword })
assert.equal(updated.user.username, username)
