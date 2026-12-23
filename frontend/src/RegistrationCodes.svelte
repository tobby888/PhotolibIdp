<script>
  import { onMount, tick } from 'svelte'
  import { api, date } from './api.js'
  import Icon from './Icon.svelte'
  import LoadingMark from './LoadingMark.svelte'
  import PendingButton from './PendingButton.svelte'
  import SearchField from './SearchField.svelte'

  let { onExpired } = $props()
  let codes = $state([])
  let apps = $state([])
  let keyword = $state('')
  let loading = $state(true)
  let error = $state('')
  let feedback = $state('')
  let operation = $state('')
  const busy = $derived(!!operation)

  let createDialog
  let deleteDialog
  let deleting = $state(null)
  let formError = $state('')
  let selectedApps = $state([])

  const statusLabels = {
    ACTIVE: '生效中',
    NOT_STARTED: '未开始',
    EXPIRED: '已过期',
    EXHAUSTED: '已满额',
    DISABLED: '已停用',
  }

  function defaultUntil() {
    const d = new Date(Date.now() + 7 * 86400_000)
    return d.toISOString().slice(0, 16)
  }

  async function reload() {
    loading = true
    error = ''
    feedback = ''
    try {
      const q = keyword.trim() ? `?keyword=${encodeURIComponent(keyword.trim())}` : ''
      const [codeList, appList] = await Promise.all([api('/api/v1/registration-codes' + q), api('/api/v1/apps')])
      codes = codeList
      apps = appList
    } catch (err) {
      if (err.status === 401) onExpired()
      else error = err.message
    } finally {
      loading = false
    }
  }

  onMount(() => { void reload() })

  async function copyCode(item) {
    error = ''
    feedback = ''
    try {
      await navigator.clipboard.writeText(item.code)
      feedback = `已复制「${item.name}」的注册码。`
    } catch {
      error = '无法访问剪贴板，请点选注册码并手动复制。'
    }
  }

  async function createCode(event) {
    event.preventDefault()
    if (busy) return
    const form = event.currentTarget
    const data = Object.fromEntries(new FormData(form))
    operation = 'create'
    formError = ''
    try {
      const res = await api('/api/v1/registration-codes', {
        method: 'POST',
        body: {
          name: data.name,
          maxUses: Number(data.maxUses),
          validUntil: new Date(data.validUntil).toISOString(),
          allowedAppIds: selectedApps,
        },
      })
      form.reset()
      selectedApps = []
      createDialog.close()
      await reload()
      feedback = `已生成注册码 ${res.code}（${res.name}）`
    } catch (err) {
      if (err.status === 401) onExpired()
      else formError = err.message
    } finally {
      operation = ''
    }
  }

  async function toggleCode(code) {
    if (busy) return
    operation = 'toggle/' + code.id
    error = ''
    feedback = ''
    try {
      await api(`/api/v1/registration-codes/${code.id}`, {
        method: 'PUT',
        body: {
          name: code.name,
          maxUses: code.maxUses,
          validFrom: code.validFrom,
          validUntil: code.validUntil,
          allowedAppIds: code.allowedAppIds,
          enabled: !code.enabled,
          version: code.version,
        },
      })
      await reload()
      feedback = `已${code.enabled ? '停用' : '启用'}注册码 ${code.code}`
    } catch (err) {
      if (err.status === 401) onExpired()
      else error = err.message
    } finally {
      operation = ''
    }
  }

  async function confirmDelete(code) {
    deleting = code
    formError = ''
    await tick()
    deleteDialog.showModal()
  }

  async function removeCode(code) {
    if (busy) return
    operation = 'delete'
    formError = ''
    try {
      await api(`/api/v1/registration-codes/${code.id}`, { method: 'DELETE' })
      deleteDialog.close()
      await reload()
      feedback = `已删除注册码 ${code.code}`
    } catch (err) {
      if (err.status === 401) onExpired()
      else formError = err.message
    } finally {
      operation = ''
    }
  }
</script>

{#if error}<p class="notice danger" role="alert">{error}</p>{/if}
{#if feedback}<p class="notice success" role="status">{feedback}</p>{/if}

<div class="section-toolbar">
  <SearchField bind:value={keyword} placeholder="搜索名称或注册码" onSearch={reload}
    loading={loading || busy} searching={loading && !!codes.length} />
  <button class="button primary" disabled={busy || loading} onclick={() => { formError = ''; createDialog.showModal() }}>
    <Icon name="plus" size={16} /> 新建注册码
  </button>
</div>

<section class="panel" aria-busy={loading}>
  {#if loading && !codes.length}
    <p class="empty"><LoadingMark>正在读取注册码…</LoadingMark></p>
  {:else if codes.length}
    <table class="data-table" aria-label="注册码列表">
      <thead>
        <tr>
          <th scope="col">名称与注册码</th>
          <th scope="col">已用名额</th>
          <th scope="col">有效期</th>
          <th scope="col">状态</th>
          <th scope="col" class="actions">操作</th>
        </tr>
      </thead>
      <tbody>
        {#each codes as item (item.id)}
          <tr>
            <td>
              <strong>{item.name}</strong>
              <div class="code-line muted">
                <code>{item.code}</code>
                <button class="button compact ghost" title="复制注册码" aria-label={`复制「${item.name}」的注册码`} onclick={() => copyCode(item)}>
                  <Icon name="copy" size={15} />
                </button>
              </div>
            </td>
            <td class="quota">
              <span>{item.usedCount} <span class="muted">/ {item.maxUses}</span></span>
              <small class="muted">待审核 {item.pendingCount} 人</small>
            </td>
            <td class="validity">
              <small class="muted">从 {date(item.validFrom)}</small>
              <small>至 {date(item.validUntil)}</small>
            </td>
            <td class="state">
              <span class="status" class:succeeded={item.status === 'ACTIVE'} class:running={item.status === 'NOT_STARTED'}>
                {statusLabels[item.status] || item.status}
              </span>
            </td>
            <td class="actions">
              <div class="login-actions">
                <PendingButton class="button compact" disabled={busy || loading}
                  pending={operation === 'toggle/' + item.id && !loading} onclick={() => toggleCode(item)}>{item.enabled ? '停用' : '启用'}</PendingButton>
                {#if item.usedCount === 0}
                  <button class="button compact destructive" disabled={busy || loading} onclick={() => confirmDelete(item)}>删除</button>
                {/if}
              </div>
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  {:else if !error}
    <p class="empty">{keyword.trim() ? '没有找到匹配的注册码。' : '暂无注册码。'}</p>
  {/if}
</section>

<dialog bind:this={createDialog} aria-labelledby="create-code" oncancel={event => { if (busy) event.preventDefault() }}>
  <form onsubmit={createCode}>
    <h2 id="create-code">新建注册码</h2>
    <div class="form-stack">
      <label>名称 <input name="name" required maxlength="100" placeholder="例如 2026 秋季招新" /></label>
      <div class="limits">
        <label>可注册人数上限 <input name="maxUses" type="number" min="1" max="1000" value="30" required /></label>
        <label>截止时间 <input name="validUntil" type="datetime-local" value={defaultUntil()} required /></label>
      </div>
      {#if apps.length}
        <fieldset>
          <legend>审核通过后可访问的应用（可选）</legend>
          <div class="user-checklist">
            {#each apps as app (app.id)}
              <label class="checkbox-inline">
                <input type="checkbox" value={app.id} bind:group={selectedApps} />
                <span>{app.name} <code class="muted">{app.clientId}</code></span>
              </label>
            {/each}
          </div>
        </fieldset>
      {/if}
      {#if formError}<p class="notice danger" role="alert">{formError}</p>{/if}
    </div>
    <div class="dialog-actions">
      <button type="button" class="button" disabled={busy} onclick={() => createDialog.close()}>取消</button>
      <PendingButton type="submit" class="button primary" disabled={busy} pending={operation === 'create' && !loading}>生成注册码</PendingButton>
    </div>
  </form>
</dialog>

<dialog bind:this={deleteDialog} aria-labelledby="delete-code" oncancel={event => { if (busy) event.preventDefault() }}
  onclose={() => { deleting = null }}>
  {#if deleting}
    <h2 id="delete-code">删除注册码</h2>
    <div class="form-stack">
      <p>确定删除「{deleting.name}」的注册码 <code>{deleting.code}</code> 吗？删除后无法恢复。</p>
      {#if formError}<p class="notice danger" role="alert">{formError}</p>{/if}
    </div>
    <div class="dialog-actions">
      <button class="button" disabled={busy} onclick={() => deleteDialog.close()}>取消</button>
      <PendingButton class="button destructive" pending={busy} onclick={() => removeCode(deleting)}>确认删除</PendingButton>
    </div>
  {/if}
</dialog>

<style>
  td { overflow-wrap: anywhere; font-variant-numeric: tabular-nums; }
  small { display: block; font-size: .83rem; }
  .code-line { display: flex; align-items: center; gap: 4px; }
  .code-line code { user-select: all; }
  .code-line .button.ghost { padding: 4px; min-height: 26px; color: var(--muted); }
  .data-table .actions { text-align: right; }
  .actions .login-actions { justify-content: flex-end; }
  .limits { display: grid; grid-template-columns: minmax(0, 1fr) minmax(215px, 1.4fr); gap: 14px; }
  fieldset { padding: 0; margin: 0; border: none; min-width: 0; }
  legend { margin-bottom: 6px; font-size: .9rem; font-weight: 600; }
  @media (max-width: 520px) {
    .limits { grid-template-columns: minmax(0, 1fr); }
  }
  @container (width > 665px) {
    .code-line, small { white-space: nowrap; }
    .actions .login-actions { flex-wrap: nowrap; }
  }
  @container (max-width: 665px) {
    table, tbody { display: block; }
    thead { display: none; }
    tr { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: start; padding: 16px; gap: 8px; }
    tr + tr { border-top: 1px solid var(--line); }
    .data-table td { border: 0; padding: 0; }
    .state { grid-column: 2; grid-row: 1; }
    .quota, .validity { grid-column: 1 / -1; display: flex; flex-wrap: wrap; gap: 4px 12px; align-items: baseline; }
    .quota::before { content: '已用名额'; color: var(--muted); font-size: .83rem; }
    .actions { grid-column: 1 / -1; }
  }
</style>
