import assert from 'node:assert/strict'
import test from 'node:test'
import {
  applyEdits, assignmentsFrom, buildImportRows, columnOptions, defaultSelection, statusOf, suggestedColumn, summarize,
} from './studentImport.js'

const headers = [
  { index: 0, column: 'A', label: '序号' },
  { index: 1, column: 'B', label: '学生姓名' },
  { index: 2, column: 'C', label: '学号' },
]
const rows = [
  { rowNumber: 2, cells: ['1', '张三', '2023001'] },
  { rowNumber: 3, cells: ['2', '', ''] },
  { rowNumber: 4, cells: ['3', '李四', ''] },
  { rowNumber: 5, cells: ['4', ' 王五 ', ' 2023003 '] },
]

test('columnOptions labels each column with its letter, header and sample values', () => {
  const options = columnOptions(headers, rows)
  assert.deepEqual(options.map(o => o.value), [0, 1, 2])
  assert.equal(options[1].label, 'B · 学生姓名（例：张三、李四）')
  assert.equal(options[2].label, 'C · 学号（例：2023001、2023003）')
})

test('suggestedColumn maps the server suggestion, -1 meaning none', () => {
  assert.equal(suggestedColumn(2), 2)
  assert.equal(suggestedColumn(0), 0)
  assert.equal(suggestedColumn(-1), '')
  assert.equal(suggestedColumn(undefined), '')
})

test('buildImportRows uses the admin-chosen columns, not fixed header names', () => {
  assert.deepEqual(buildImportRows(rows, 1, 2), [
    { rowNumber: 2, name: '张三', studentId: '2023001' },
    { rowNumber: 4, name: '李四', studentId: '' },
    { rowNumber: 5, name: '王五', studentId: '2023003' },
  ])
  // Swapped mapping is honoured as given.
  assert.equal(buildImportRows(rows, 2, 1)[0].name, '2023001')
  assert.deepEqual(buildImportRows(rows, '', 2), [])
})

test('applyEdits overrides student IDs and pins manually chosen accounts', () => {
  const base = buildImportRows(rows, 1, 2)
  const edited = applyEdits(base, { 4: { studentId: '2023002' }, 5: { userId: '42' } })
  assert.deepEqual(edited[1], { rowNumber: 4, name: '李四', studentId: '2023002' })
  assert.deepEqual(edited[2], { rowNumber: 5, name: '王五', studentId: '2023003', userId: '42' })
  assert.deepEqual(edited[0], base[0])
})

test('only ticked READY rows with an account become commit assignments', () => {
  const preview = [
    { rowNumber: 2, status: 'READY', userId: '7', studentId: '2023001' },
    { rowNumber: 3, status: 'UNCHANGED', userId: '8', studentId: '2023009' },
    { rowNumber: 4, status: 'AMBIGUOUS', studentId: '2023002' },
    { rowNumber: 5, status: 'READY', userId: '9', studentId: '2023003' },
  ]
  const selected = defaultSelection(preview)
  assert.deepEqual(selected, { 2: true, 3: false, 4: false, 5: true })
  selected[5] = false
  selected[4] = true
  assert.deepEqual(assignmentsFrom(preview, selected), [{ rowNumber: 2, userId: '7', studentId: '2023001' }])
  assert.deepEqual(summarize(preview), { READY: 2, UNCHANGED: 1, AMBIGUOUS: 1 })
})

test('statusOf describes known and unknown statuses', () => {
  assert.equal(statusOf('CONFLICT').text, '学号冲突')
  assert.equal(statusOf('SOMETHING').text, 'SOMETHING')
})
