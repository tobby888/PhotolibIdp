// Pure helpers for the student-ID roster import page (StudentIdImport.svelte).
// The server parses the workbook and matches names; these functions only turn the
// administrator's column mapping and table edits into request payloads.

export const IMPORT_STATUS = {
  READY: { text: '待导入', tone: 'running' },
  UNCHANGED: { text: '无需变更', tone: 'succeeded' },
  UNMATCHED: { text: '未匹配', tone: 'failed' },
  AMBIGUOUS: { text: '同名待选', tone: 'failed' },
  DUPLICATE: { text: '重复', tone: 'failed' },
  CONFLICT: { text: '学号冲突', tone: 'failed' },
  INVALID: { text: '无效', tone: 'failed' },
}

export function statusOf(code) {
  return IMPORT_STATUS[code] ?? { text: code || '—', tone: '' }
}

/** Dropdown options for a column: "B · 学号（例：2023001、2023002）". */
export function columnOptions(headers, rows, sampleCount = 2) {
  return (headers ?? []).map(header => {
    const samples = []
    for (const row of rows ?? []) {
      const value = String(row.cells?.[header.index] ?? '').trim()
      if (value) samples.push(value)
      if (samples.length >= sampleCount) break
    }
    const sample = samples.length ? `（例：${samples.join('、')}）` : ''
    return { value: header.index, label: `${header.column} · ${header.label}${sample}` }
  })
}

/** Column index suggested by the server, or the empty choice when there is none. */
export function suggestedColumn(index) {
  return Number.isInteger(index) && index >= 0 ? index : ''
}

/**
 * Rows to send to the preview endpoint, built from the chosen columns. Rows where both the
 * name and the student ID are blank are skipped (spacer rows, totals); a row with only one of
 * them is kept so the review table can flag it instead of dropping it silently.
 */
export function buildImportRows(rows, nameColumn, studentIdColumn) {
  if (nameColumn === '' || studentIdColumn === '' || nameColumn == null || studentIdColumn == null) return []
  const nameIndex = Number(nameColumn)
  const idIndex = Number(studentIdColumn)
  return (rows ?? []).flatMap(row => {
    const name = String(row.cells?.[nameIndex] ?? '').trim()
    const studentId = String(row.cells?.[idIndex] ?? '').trim()
    return name || studentId ? [{ rowNumber: row.rowNumber, name, studentId }] : []
  })
}

/**
 * Apply the administrator's edits (keyed by row number) to the base rows before re-running
 * the preview: an edited student ID replaces the spreadsheet value and a chosen account
 * replaces name matching.
 */
export function applyEdits(baseRows, edits) {
  return baseRows.map(row => {
    const edit = edits?.[row.rowNumber]
    if (!edit) return row
    const next = { ...row }
    if (edit.studentId !== undefined) next.studentId = edit.studentId
    if (edit.userId) next.userId = edit.userId
    return next
  })
}

/** Rows that are ticked by default after a preview: only those that would change something. */
export function defaultSelection(previewRows) {
  const selected = {}
  for (const row of previewRows ?? []) selected[row.rowNumber] = row.status === 'READY'
  return selected
}

/** Rows a commit can carry: ticked, matched to an account and actually changing it. */
export function assignmentsFrom(previewRows, selected) {
  return (previewRows ?? [])
    .filter(row => selected?.[row.rowNumber] && row.status === 'READY' && row.userId && row.studentId)
    .map(row => ({ rowNumber: row.rowNumber, userId: row.userId, studentId: row.studentId }))
}

export function summarize(previewRows) {
  const counts = {}
  for (const row of previewRows ?? []) counts[row.status] = (counts[row.status] ?? 0) + 1
  return counts
}
