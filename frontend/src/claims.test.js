import assert from 'node:assert/strict'
import test from 'node:test'
import { DEFAULT_CLAIMS, describeClaims, effectiveStudentIdFill, toggleClaim } from './claims.js'

test('new applications default to the legacy claim set without the student ID', () => {
  assert.deepEqual(DEFAULT_CLAIMS, ['email', 'phone', 'wecomUserid'])
  assert.ok(!DEFAULT_CLAIMS.includes('studentId'))
})

test('toggleClaim adds and removes claims in canonical order', () => {
  assert.deepEqual(toggleClaim(['studentId'], 'email'), ['email', 'studentId'])
  assert.deepEqual(toggleClaim(['email', 'studentId'], 'studentId'), ['email'])
  assert.deepEqual(toggleClaim(undefined, 'phone'), ['phone'])
})

test('student ID write-back requires the studentId claim', () => {
  assert.equal(effectiveStudentIdFill(['studentId'], true), true)
  assert.equal(effectiveStudentIdFill(['email'], true), false)
  assert.equal(effectiveStudentIdFill(['studentId'], false), false)
})

test('describeClaims lists granted claims or the base identity', () => {
  assert.equal(describeClaims(['email', 'studentId']), '邮箱、学号')
  assert.equal(describeClaims([]), '仅基础身份（账号、姓名、管理员标记）')
})
