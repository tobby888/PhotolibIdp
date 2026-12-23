<script>
  import { onMount, tick } from 'svelte'
  import { api, date } from './api.js'
  import LoadingMark from './LoadingMark.svelte'
  import PendingButton from './PendingButton.svelte'
  import SearchField from './SearchField.svelte'

  let { onExpired } = $props()
  let items = $state([])
  let statusFilter = $state('PENDING')
  let keyword = $state('')
  let loading = $state(true)
  let error = $state('')
  let feedback = $state('')
  let busy = $state(false)
  let approving = $state(null)
  let rejectDialog
  let rejecting = $state(null)
  let rejectError = $state('')

  const statusLabels = { PENDING: '待审核', APPROVED: '已通过', REJECTED: '已驳回' }

  async function reload() {
    loading = true
    error = ''
    feedback = ''
    try {
      const params = new URLSearchParams()
      if (statusFilter) params.set('status', statusFilter)
      if (keyword.trim()) params.set('keyword', keyword.trim())
      const qs = params.toString() ? `?${params.toString()}` : ''
      items = await api('/api/v1/registration-applications' + qs)
    } catch (err) {
      if (err.status === 401) onExpired()
      else error = err.message
    } finally {
      loading = false
    }
  }

  onMount(() => { void reload() })

  async function openReject(item) {
    rejecting = item
    rejectError = ''
    await tick()
    rejectDialog.showModal()
  }

  function reject(event) {
    event.preventDefault()
    const reason = new FormData(event.currentTarget).get('reason')
    void review(rejecting, 'reject', reason)
  }

  async function review(item, action, reason) {
    if (busy) return
    busy = true
    if (action === 'approve') approving = item.id
    error = ''
    feedback = ''
    rejectError = ''
    try {
      const res = await api(`/api/v1/registration-applications/${action}`, {
        method: 'POST',
        body: { ids: [item.id], reason },
      })
      if (action === 'reject') rejectDialog.close()
      await reload()
      if (res.failed?.length) {
        error = res.failed.map(f => f.message).join('；')
      } else if (res.succeeded?.length) {
        feedback = action === 'approve'
          ? `已通过申请并创建账号 @${item.username}。`
          : `已驳回 @${item.username} 的申请并归还注册码名额。`
      }
    } catch (err) {
      if (err.status === 401) onExpired()
      else if (action === 'reject') rejectError = err.message
      else error = err.message
    } finally {
      approving = null
      busy = false
    }
  }
</script>

{#if error}<p class="notice danger" role="alert">{error}</p>{/if}
{#if feedback}<p class="notice success" role="status">{feedback}</p>{/if}

<div class="section-toolbar">
  <SearchField bind:value={keyword} placeholder="搜索姓名、账号或邮箱" onSearch={reload}
    loading={loading || busy} searching={loading && !!items.length} />
  <select class="toolbar-input" aria-label="审核状态" bind:value={statusFilter} onchange={reload} disabled={busy || loading}>
    {#each Object.entries(statusLabels) as [value, label] (value)}
      <option {value}>{label}</option>
    {/each}
    <option value="">全部状态</option>
  </select>
</div>

<section class="panel" aria-busy={loading}>
  {#if loading && !items.length}
    <p class="empty"><LoadingMark>正在读取注册申请…</LoadingMark></p>
  {:else if items.length}
    <table class="data-table" aria-label="注册申请列表">
      <thead>
        <tr>
          <th scope="col">申请人</th>
          <th scope="col">邮箱</th>
          <th scope="col">注册码与申请时间</th>
          <th scope="col">状态</th>
          <th scope="col" class="decision">审核</th>
        </tr>
      </thead>
      <tbody>
        {#each items as item (item.id)}
          <tr>
            <td>
              <div class="applicant">
                <span class="avatar" aria-hidden="true">{Array.from(item.displayName)[0]}</span>
                <div>
                  <strong>{item.displayName}</strong>
                  <small class="muted"><code>@{item.username}</code></small>
                </div>
              </div>
            </td>
            <td class="email">{item.email}</td>
            <td class="request">
              {item.codeName || `#${item.codeId}`}
              <small class="muted">{date(item.createdAt)}</small>
            </td>
            <td class="state">
              <span class="status" class:succeeded={item.status === 'APPROVED'}
                class:failed={item.status === 'REJECTED'} class:running={item.status === 'PENDING'}>
                {statusLabels[item.status] || item.status}
              </span>
            </td>
            <td class="decision">
              {#if item.status === 'PENDING'}
                <div class="login-actions">
                  <button class="button compact destructive" disabled={busy || loading} onclick={() => openReject(item)}>驳回</button>
                  <PendingButton class="button compact primary" disabled={busy || loading}
                    pending={approving === item.id && !loading} onclick={() => review(item, 'approve')}>通过并建号</PendingButton>
                </div>
              {:else if item.reviewedAt}
                {item.reviewerName || '管理员'}
                <small class="muted">审核于 {date(item.reviewedAt)}</small>
              {/if}
              {#if item.rejectReason}
                <details>
                  <summary>驳回原因</summary>
                  <p>{item.rejectReason}</p>
                </details>
              {/if}
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  {:else if !error}
    <p class="empty">{statusFilter === 'PENDING' && !keyword.trim() ? '暂无待审核的注册申请。' : '当前筛选条件下没有注册申请。'}</p>
  {/if}
</section>

<dialog bind:this={rejectDialog} aria-labelledby="reject-title" oncancel={event => { if (busy) event.preventDefault() }}
  onclose={() => { rejecting = null }}>
  {#if rejecting}
    <form onsubmit={reject}>
      <h2 id="reject-title">驳回注册申请</h2>
      <div class="form-stack">
        <p>驳回 {rejecting.displayName}（<code>@{rejecting.username}</code>）的申请后，将归还一个注册码名额。</p>
        <label>驳回原因（可选）<textarea name="reason" maxlength="500" rows="3"></textarea></label>
        {#if rejectError}<p class="notice danger" role="alert">{rejectError}</p>{/if}
      </div>
      <div class="dialog-actions">
        <button type="button" class="button" disabled={busy} onclick={() => rejectDialog.close()}>取消</button>
        <PendingButton type="submit" class="button destructive" pending={busy}>确认驳回</PendingButton>
      </div>
    </form>
  {/if}
</dialog>

<style>
  .toolbar-input { min-width: 120px; }
  td { overflow-wrap: anywhere; }
  .applicant { display: flex; gap: 10px; align-items: center; }
  small { display: block; font-size: .83rem; font-variant-numeric: tabular-nums; }
  .data-table .decision { text-align: right; }
  .decision .login-actions { justify-content: flex-end; }
  details { margin-top: 4px; font-size: .85rem; }
  summary { color: var(--accent); }
  details p { margin: 4px 0 0 auto; max-width: 24em; white-space: pre-wrap; text-align: left; }
  @container (width > 810px) {
    .applicant { min-width: 7.5rem; }
    .request small, .decision small { white-space: nowrap; }
    .decision .login-actions { flex-wrap: nowrap; }
  }
  @container (max-width: 810px) {
    table, tbody { display: block; }
    thead { display: none; }
    tr { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: start; padding: 16px; gap: 8px; }
    tr + tr { border-top: 1px solid var(--line); }
    .data-table td { border: 0; padding: 0; }
    .state { grid-column: 2; grid-row: 1; }
    .email, .request, .data-table .decision { grid-column: 1 / -1; text-align: left; }
    .request::before { content: '注册码 · '; color: var(--muted); }
    .request small::before { content: '提交于 '; }
    details p { margin-left: 0; max-width: none; }
  }
  @container (560px < width <= 810px) {
    tr { grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto; align-items: center; }
    .email { grid-column: 1; grid-row: 2; color: var(--muted); font-size: .85rem; }
    .request { grid-column: 2; grid-row: 1 / 3; }
    .state { grid-column: 3; justify-self: end; }
    .data-table .decision { grid-column: 3; text-align: right; }
    .request::before { content: none; }
  }
</style>
