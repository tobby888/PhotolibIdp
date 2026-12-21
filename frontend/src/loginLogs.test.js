import assert from 'node:assert/strict'
import test from 'node:test'
import { exportURL, listURL, loginTime, logQuery, verificationLabel } from './loginLogs.js'

test('login log exports use the list filters without the page cursor', () => {
  const query = logQuery({ username: '  admin&test  ', status: 'failure', from: '2026-01-01', to: '2026-01-02' })
  const params = '?username=admin%26test&status=failure&from=2026-01-01&to=2026-01-02'
  assert.equal(listURL(query, '100'), '/api/v1/login-logs' + params + '&before=100')
  assert.equal(exportURL(query), '/api/v1/login-logs/export.csv' + params)
  assert.equal(listURL(logQuery({ username: ' ' })), '/api/v1/login-logs')
  assert.equal(exportURL(''), '/api/v1/login-logs/export.csv')
})

test('login time uses Beijing seconds and exemptions have no cost', () => {
  const date = new Date('2026-06-30T16:00:01Z')
  const parts = Object.fromEntries(loginTime.formatToParts(date).map(({ type, value }) => [type, value]))
  assert.equal(parts.month, '07')
  assert.equal(parts.day, '01')
  assert.equal(parts.hour, '00')
  assert.equal(parts.second, '01')
  assert.equal(verificationLabel({ verification: 'VERIFIED', altchaCost: 15000 }), '已通过 · 15,000')
  assert.equal(verificationLabel({ verification: 'EXEMPT', altchaCost: 0 }), '免验')
  assert.equal(verificationLabel({ verification: 'REJECTED', altchaCost: 5000 }), '未通过 · 5,000')
  assert.equal(verificationLabel({ verification: 'REJECTED', altchaCost: 0 }), '未通过')
})
