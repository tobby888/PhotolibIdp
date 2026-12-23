<script>
  import { onMount } from 'svelte'
  import Icon from './Icon.svelte'
  import LoadingMark from './LoadingMark.svelte'
  import PendingButton from './PendingButton.svelte'
  import { api } from './api.js'
  import {
    applyEdits, assignmentsFrom, buildImportRows, columnOptions, defaultSelection, statusOf, suggestedColumn, summarize,
  } from './studentImport.js'

  let { onExpired } = $props()

  let file = $state(null)
  let parsed = $state(null)
  let sheet = $state('')
  let nameColumn = $state('')
  let studentIdColumn = $state('')
  let baseRows = $state([])
  let preview = $state([])
  let edits = $state({})
  let selected = $state({})
  let dirty = $state(false)
  let users = $state([])
  let filter = $state('ALL')
  let loadingUsers = $state(true)
  let operation = $state('')
  const busy = $derived(!!operation)
  let error = $state('')
  let feedback = $state('')
  let problems = $state([])

  let options = $derived(parsed ? columnOptions(parsed.headers, parsed.rows) : [])
  let counts = $derived(summarize(preview))
  let assignments = $derived(assignmentsFrom(preview, selected))
  let visible = $derived(filter === 'ALL' ? preview : preview.filter(row => row.status === filter))
  let mappingReady = $derived(nameColumn !== '' && studentIdColumn !== '' && Number(nameColumn) !== Number(studentIdColumn))

  onMount(async () => {
    try {
      users = await api('/api/v1/users')
    } catch (err) {
      if (err.status === 401) onExpired()
      else error = err.message
    } finally {
      loadingUsers = false
    }
  })

  function fail(err) {
    if (err.status === 401) onExpired()
    else {
      error = err.message
      problems = err.details ?? []
    }
  }

  function reset() {
    preview = []
    edits = {}
    selected = {}
    dirty = false
    problems = []
    feedback = ''
  }

  async function parse(chosenSheet = '') {
    if (!file || busy) return
    operation = 'parse'
    error = ''
    reset()
    try {
      const form = new FormData()
      form.append('file', file)
      if (chosenSheet) form.append('sheet', chosenSheet)
      parsed = await api('/api/v1/student-id-imports/parse', { method: 'POST', body: form })
      sheet = parsed.sheet
      // The server only suggests a mapping from common headers; the admin confirms or changes it.
      nameColumn = suggestedColumn(parsed.suggestedNameColumn)
      studentIdColumn = suggestedColumn(parsed.suggestedStudentIdColumn)
      baseRows = []
    } catch (err) {
      parsed = null
      fail(err)
    } finally {
      operation = ''
    }
  }

  function selectFile(selectedFile) {
    if (busy || !selectedFile) return
    file = selectedFile
    parsed = null
    reset()
    void parse()
  }

  async function runPreview({ keepSelection = false } = {}) {
    if (busy) return
    operation = keepSelection ? 'recheck' : 'preview'
    error = ''
    problems = []
    try {
      if (!keepSelection) {
        baseRows = buildImportRows(parsed.rows, nameColumn, studentIdColumn)
        edits = {}
      }
      if (!baseRows.length) throw new Error('所选列里没有可导入的数据')
      const result = await api('/api/v1/student-id-imports/preview', {
        method: 'POST',
        body: { rows: applyEdits(baseRows, edits) },
      })
      const previousSelection = selected
      preview = result.rows
      const defaults = defaultSelection(preview)
      selected = keepSelection
        ? Object.fromEntries(preview.map(row => [row.rowNumber,
          row.status === 'READY' && (previousSelection[row.rowNumber] ?? defaults[row.rowNumber])]))
        : defaults
      dirty = false
    } catch (err) {
      fail(err)
    } finally {
      operation = ''
    }
  }

  function editStudentId(row, value) {
    edits = { ...edits, [row.rowNumber]: { ...edits[row.rowNumber], studentId: value } }
    dirty = true
  }

  function chooseUser(row, userId) {
    edits = { ...edits, [row.rowNumber]: { ...edits[row.rowNumber], userId } }
    selected = { ...selected, [row.rowNumber]: true }
    dirty = true
  }

  function toggleAll(value) {
    selected = Object.fromEntries(preview.map(row => [row.rowNumber, value && row.status === 'READY']))
  }

  async function commit() {
    if (busy || dirty || !assignments.length) return
    if (!confirm(`确定把 ${assignments.length} 个账号的学号写入统一认证中心吗？`)) return
    operation = 'commit'
    error = ''
    problems = []
    try {
      const result = await api('/api/v1/student-id-imports/commit', { method: 'POST', body: { assignments } })
      feedback = `已更新 ${result.updated} 个账号的学号${result.unchanged ? `，${result.unchanged} 个账号原本就是该学号` : ''}`
      users = await api('/api/v1/users')
      operation = ''
      await runPreview({ keepSelection: true })
    } catch (err) {
      fail(err)
    } finally {
      operation = ''
    }
  }

  function userLabel(user) {
    return `${user.displayName}（@${user.username}${user.studentId ? ` · ${user.studentId}` : ''}）`
  }
</script>

{#if error}
  <div class="notice danger" role="alert">
    {error}
    {#if problems.length}
      <ul class="problem-list">
        {#each problems as problem, i (i)}
          <li>{problem.rowNumber ? `第 ${problem.rowNumber} 行：` : ''}{problem.message}</li>
        {/each}
      </ul>
    {/if}
  </div>
{/if}
{#if feedback}<p class="notice success" role="status">{feedback}</p>{/if}

<section class="panel" aria-busy={loadingUsers || operation === 'parse'}>
  <div class="panel-heading">
    <div>
      <h2><span>1</span>选择 Excel 名单</h2>
      <p class="muted">第一行非空内容将用作表头，请确保名单中有姓名和学号两列。</p>
    </div>
    {#if loadingUsers && !busy}<LoadingMark compact>正在读取账号列表…</LoadingMark>{/if}
  </div>
  <div class="row">
    <div class="form-stack import-grid">
      <label class="upload">
        {#if operation === 'parse'}
          <LoadingMark compact>正在读取名单…</LoadingMark>
        {:else}
          <Icon name="upload" size={25} />
        {/if}
        <strong>{file ? file.name : '点击选择文件，或拖放文件到这里'}</strong>
        <span class="muted">支持 .xlsx 和 .xls，文件不超过 10 MB</span>
        <input type="file" aria-label="选择 Excel 文件" accept=".xlsx,.xls,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet,application/vnd.ms-excel"
          disabled={busy} onchange={event => selectFile(event.currentTarget.files?.[0])} />
      </label>
      {#if parsed && parsed.sheets.length > 1}
        <label>
          工作表
          <select bind:value={sheet} onchange={() => parse(sheet)} disabled={busy}>
            {#each parsed.sheets as name (name)}<option value={name}>{name}</option>{/each}
          </select>
        </label>
      {/if}
    </div>
    {#if parsed}
      <p class="muted">
        工作表「{parsed.sheet}」· 表头在第 {parsed.headerRow} 行 · {parsed.rows.length} 行数据
        {#if parsed.truncated}<span class="status failed">只读取了前 {parsed.maxRows} 行，请拆分文件后分批导入</span>{/if}
      </p>
    {/if}
  </div>
</section>

{#if parsed}
  <section class="panel">
    <div class="panel-heading">
      <div>
        <h2><span>2</span>指定列</h2>
        <p class="muted">请核对自动选择的列。表格中的姓名将与账号的显示姓名匹配。</p>
      </div>
    </div>
    <div class="row">
      <div class="form-stack import-grid">
        <label>
          姓名所在列
          <select bind:value={nameColumn} disabled={busy}>
            <option value="">请选择</option>
            {#each options as option (option.value)}<option value={option.value}>{option.label}</option>{/each}
          </select>
        </label>
        <label>
          学号所在列
          <select bind:value={studentIdColumn} disabled={busy}>
            <option value="">请选择</option>
            {#each options as option (option.value)}<option value={option.value}>{option.label}</option>{/each}
          </select>
        </label>
      </div>
      <div class="login-actions">
        {#if nameColumn !== '' && Number(nameColumn) === Number(studentIdColumn)}
          <span class="status failed">姓名列和学号列不能是同一列</span>
        {/if}
        <PendingButton class="button primary" pending={operation === 'preview'}
          disabled={busy || !mappingReady} onclick={() => runPreview()}>匹配账号并预览</PendingButton>
      </div>
    </div>
  </section>
{/if}

{#if preview.length}
  <section class="panel">
    <div class="panel-heading">
      <div>
        <h2><span>3</span>核对并导入</h2>
        <p class="muted">
          可修改学号或手动选择账号，修改后请重新校验。仅导入已勾选的「待导入」行。
        </p>
      </div>
      <div class="login-actions">
        <select class="toolbar-input" bind:value={filter} aria-label="按状态筛选">
          <option value="ALL">全部（{preview.length}）</option>
          {#each Object.entries(counts) as [code, count] (code)}
            <option value={code}>{statusOf(code).text}（{count}）</option>
          {/each}
        </select>
        <button class="button" disabled={busy} onclick={() => toggleAll(true)}>全选待导入</button>
        <button class="button" disabled={busy} onclick={() => toggleAll(false)}>全不选</button>
        <PendingButton class={'button' + (dirty ? ' primary' : '')} pending={operation === 'recheck'}
          disabled={busy || !dirty} onclick={() => runPreview({ keepSelection: true })}>重新校验</PendingButton>
        <PendingButton class="button primary" pending={operation === 'commit'} disabled={busy || dirty || !assignments.length} onclick={commit}>
          确认导入 {assignments.length} 条
        </PendingButton>
      </div>
    </div>
    <div class="table-scroll">
      <table class="data-table">
        <thead>
          <tr>
            <th scope="col">导入</th>
            <th scope="col">行</th>
            <th scope="col">表格姓名</th>
            <th scope="col">学号</th>
            <th scope="col">对应账号</th>
            <th scope="col">当前学号</th>
            <th scope="col">状态</th>
          </tr>
        </thead>
        <tbody>
          {#each visible as row (row.rowNumber)}
            {@const status = statusOf(row.status)}
            <tr>
              <td>
                <input type="checkbox" aria-label={`导入第 ${row.rowNumber} 行`}
                  checked={!!selected[row.rowNumber]} disabled={busy || dirty || row.status !== 'READY'}
                  onchange={event => selected = { ...selected, [row.rowNumber]: event.currentTarget.checked }} />
              </td>
              <td>{row.rowNumber}</td>
              <td>{row.name || '—'}</td>
              <td>
                <input class="cell-input" value={edits[row.rowNumber]?.studentId ?? row.studentId}
                  aria-label={`第 ${row.rowNumber} 行学号`} disabled={busy}
                  oninput={event => editStudentId(row, event.currentTarget.value)} />
              </td>
              <td>
                <select class="cell-input" aria-label={`第 ${row.rowNumber} 行对应账号`} disabled={busy}
                  value={edits[row.rowNumber]?.userId ?? row.userId ?? ''}
                  onchange={event => chooseUser(row, event.currentTarget.value)}>
                  <option value="">{row.candidates.length ? '请选择同名账号' : '未匹配，请选择账号'}</option>
                  {#if row.candidates.length}
                    <optgroup label="同名账号">
                      {#each row.candidates as candidate (candidate.id)}
                        <option value={candidate.id}>{userLabel(candidate)}</option>
                      {/each}
                    </optgroup>
                  {/if}
                  <optgroup label="全部账号">
                    {#each users as user (user.id)}<option value={user.id}>{userLabel(user)}</option>{/each}
                  </optgroup>
                </select>
              </td>
              <td>{row.currentStudentId || '—'}</td>
              <td>
                <span class={'status ' + status.tone}>{status.text}</span>
                {#if row.manualMatch}<span class="status">手动指定</span>{/if}
                {#if row.message}<div class="form-hint">{row.message}</div>{/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  </section>
{/if}

<style>
  h2 { display: flex; align-items: center; gap: 10px; }
  h2 span { display: grid; place-items: center; width: 26px; height: 26px; border-radius: 50%; font: 600 .95rem Georgia, serif; color: var(--accent); background: #f3e7dd; }
  .form-stack.import-grid { width: 100%; margin-top: 0; grid-template-columns: repeat(auto-fit, minmax(min(240px, 100%), 1fr)); }
  .import-grid label.upload {
    grid-column: 1 / -1;
    position: relative;
    justify-items: center;
    padding: 36px 16px;
    border: 1px dashed #c5c1b5;
    border-radius: 10px;
    background: var(--soft);
    text-align: center;
  }
  .upload:hover, .upload:focus-within { border-color: var(--accent); background: #f9f1e9; }
  .upload:focus-within { outline: 3px solid var(--focus); }
  .upload :global(svg) { color: var(--accent); margin-bottom: 6px; }
  .upload strong { font-size: 1rem; font-weight: 500; }
  .upload input[type=file] { position: absolute; inset: 0; width: 100%; height: 100%; opacity: 0; cursor: pointer; }
  .upload input::file-selector-button { cursor: pointer; }
  .row p { font-size: .9rem; }
  .data-table { min-width: 840px; }
  .data-table .cell-input { max-width: 240px; }
</style>
