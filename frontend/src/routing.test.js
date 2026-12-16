import assert from 'node:assert/strict'
import test from 'node:test'
import { hashAfterLogout, parseHash, resetTokenFromQuery } from './routing.js'

test('parseHash preserves full OAuth authorize query string', () => {
  const hash = '#authorize?client_id=photolib&redirect_uri=https%3A%2F%2Fphotolib.example.com%2Fauth%2Fcallback%3Fnext%3D%2F&state=abc&code_challenge=xyz'
  assert.deepEqual(parseHash(hash, ''), {
    route: 'authorize',
    query: 'client_id=photolib&redirect_uri=https%3A%2F%2Fphotolib.example.com%2Fauth%2Fcallback%3Fnext%3D%2F&state=abc&code_challenge=xyz',
  })
})

test('parseHash keeps literal question marks inside query string', () => {
  const hash = '#authorize?client_id=photolib&redirect_uri=https://photolib.example.com/callback?foo=bar'
  assert.deepEqual(parseHash(hash, ''), {
    route: 'authorize',
    query: 'client_id=photolib&redirect_uri=https://photolib.example.com/callback?foo=bar',
  })
})

test('parseHash falls back to location.search and default users route', () => {
  assert.deepEqual(parseHash('', '?client_id=photolib'), {
    route: 'users',
    query: 'client_id=photolib',
  })
})

test('hashAfterLogout preserves authorize hash when switching account', () => {
  const authorize = parseHash('#authorize?client_id=photolib&state=abc&code_challenge=xyz')
  assert.equal(hashAfterLogout(authorize, { preserveAuthorize: true }), null)
  assert.equal(hashAfterLogout(authorize, { preserveAuthorize: false }), '#login')
})

test('hashAfterLogout returns #login for non-authorize console routes', () => {
  const usersRoute = parseHash('#users')
  assert.equal(hashAfterLogout(usersRoute, { preserveAuthorize: true }), '#login')
  assert.equal(hashAfterLogout(usersRoute), '#login')
})

test('resetTokenFromQuery extracts a well-formed reset token from the hash query', () => {
  const token = 'abcdefghijklmnopqrstuvwxyzABCDEFGHIJ_-01234'
  const parsed = parseHash('#reset-password?token=' + token)
  assert.equal(parsed.route, 'reset-password')
  assert.equal(resetTokenFromQuery(parsed.query), token)
})

test('resetTokenFromQuery rejects missing or malformed tokens', () => {
  assert.equal(resetTokenFromQuery(''), '')
  assert.equal(resetTokenFromQuery('token=short'), '')
  assert.equal(resetTokenFromQuery('token=' + 'a'.repeat(42) + '!'), '')
})
