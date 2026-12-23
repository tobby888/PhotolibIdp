<script>
  import { onMount, tick } from 'svelte'
  import Icon from './Icon.svelte'
  import LoadingMark from './LoadingMark.svelte'
  import PendingButton from './PendingButton.svelte'
  import SearchField from './SearchField.svelte'
  import AltchaVerification from './AltchaVerification.svelte'
  import { api, date } from './api.js'
  import { passwordRequest } from './passwordRequest.js'

  let { currentUser, onExpired } = $props()
  let users = $state([])
  let keyword = $state('')
  let loading = $state(true)
  let error = $state('')
  let feedback = $state('')
  let createdPassword = $state(null)
  let busy = $state(false)
  let toggling = $state(null)

  const pageSize = 10
  let page = $state(1)
  let role = $state('')
  let status = $state('')
  let filtered = $derived(users.filter(item =>
    (!role || item.admin === (role === 'admin')) &&
    (!status || (status === 'password' ? item.mustChangePassword : item.enabled === (status === 'enabled')))
  ))
  let pageCount = $derived(Math.max(1, Math.ceil(filtered.length / pageSize)))
  let visible = $derived(filtered.slice((page - 1) * pageSize, page * pageSize))
  let directory
  let passwordDialog
  let editor
  let editing = $state(null)
  let formError = $state('')
  let deleteDialog
  let deleting = $state(null)
  let resetDialog
  let resetTarget = $state(null)
  let resetError = $state('')
  let verification = $state()
  let verified = $state(false)

  async function reload() {
    loading = true
    error = ''
    try {
      const q = keyword.trim() ? `?keyword=${encodeURIComponent(keyword.trim())}` : ''
      users = await api('/api/v1/users' + q)
      page = Math.min(page, pageCount)
    } catch (err) {
      if (err.status === 401) onExpired()
      else error = err.message
    } finally {
      loading = false
    }
  }

  onMount(() => { void reload() })

  async function showPassword(user, password) {
    createdPassword = { user, password }
    await tick()
    passwordDialog.showModal()
  }

  function acknowledgePassword() {
    const ownAccount = createdPassword.user.id === currentUser.id
    passwordDialog.close()
    createdPassword = null
    // Resetting our own password already revoked the session. A reload
    // before the administrator saves the password would lose it.
    if (ownAccount) onExpired()
    else void reload()
  }

  function search() {
    page = 1
    feedback = ''
    void reload()
  }

  function changePage(number) {
    page = number
    directory.scrollIntoView({ block: 'start' })
  }

  async function openEditor(user = {}) {
    editing = { ...user }
    formError = ''
    await tick()
    editor.showModal()
  }

  async function saveUser(event) {
    event.preventDefault()
    if (busy || !editing) return
    busy = true
    formError = ''
    error = ''
    feedback = ''
    const data = Object.fromEntries(new FormData(event.currentTarget))
    data.admin = data.admin === 'on'
    try {
      if (editing.id) {
        await api(`/api/v1/users/${editing.id}`, {
          method: 'PUT',
          body: { ...data, enabled: data.enabled === 'on', version: editing.version },
        })
        editor.close()
        feedback = `已更新账号 @${data.username}`
        await reload()
      } else {
        const result = await passwordRequest('createUser', data)
        editor.close()
        await showPassword(result.user, result.initialPassword)
      }
    } catch (err) {
      if (err.status === 401) onExpired()
      else formError = err.message
    } finally {
      busy = false
    }
  }

  async function toggleEnabled(user) {
    if (busy) return
    busy = true
    toggling = user.id
    error = ''
    try {
      const action = user.enabled ? 'disable' : 'enable'
      await api(`/api/v1/users/${user.id}/${action}`, { method: 'POST' })
      feedback = `已${user.enabled ? '停用' : '启用'}账号 @${user.username}`
      await reload()
    } catch (err) {
      if (err.status === 401) onExpired()
      else error = err.message
    } finally {
      toggling = null
      busy = false
    }
  }

  async function openReset(user) {
    resetTarget = user
    resetError = ''
    await tick()
    resetDialog.showModal()
  }

  async function resetPassword(event) {
    event.preventDefault()
    if (busy || !resetTarget || !verified) return
    const user = resetTarget
    const altcha = new FormData(event.currentTarget).get('altcha')
    busy = true
    resetError = ''
    try {
      const res = await passwordRequest('adminReset', { id: user.id, altcha })
      resetDialog.close()
      await showPassword(user, res.initialPassword)
    } catch (err) {
      if (err.status === 401) onExpired()
      else resetError = err.message
      verification?.reset()
    } finally {
      busy = false
    }
  }

  async function confirmDelete(user) {
    deleting = user
    formError = ''
    await tick()
    deleteDialog.showModal()
  }

  async function removeUser() {
    if (busy || !deleting || deleting.id === currentUser.id) return
    busy = true
    formError = ''
    try {
      await api(`/api/v1/users/${deleting.id}`, { method: 'DELETE' })
      feedback = `已删除账号 @${deleting.username}`
      deleteDialog.close()
      await reload()
    } catch (err) {
      if (err.status === 401) onExpired()
      else formError = err.message
    } finally {
      busy = false
    }
  }
</script>

{#if error}<p class="notice danger" role="alert">{error}</p>{/if}
{#if feedback}<p class="notice success" role="status">{feedback}</p>{/if}
<dialog bind:this={passwordDialog} aria-labelledby="password-title" oncancel={event => event.preventDefault()}>
  {#if createdPassword}
    <h2 id="password-title">{createdPassword.user.displayName}（@{createdPassword.user.username}）的一次性初始密码</h2>
    <div class="secret-box">
      <p><code>{createdPassword.password}</code></p>
      {#if createdPassword.user.id === currentUser.id}
        <p>你的会话已失效。请保存此密码，重新登录后设置新密码。</p>
      {:else}
        <p>请通过安全渠道交给用户，首次登录后须修改密码。</p>
      {/if}
    </div>
    <div class="dialog-actions">
      <button class="button primary" onclick={acknowledgePassword}>我已保存</button>
    </div>
  {/if}
</dialog>

<div class="section-toolbar user-filters" bind:this={directory}>
  <SearchField bind:value={keyword} placeholder="搜索姓名、账号、邮箱或学号" onSearch={search}
    loading={loading || busy} searching={loading && !!users.length} />
  <select class="toolbar-input" aria-label="按角色筛选" bind:value={role} onchange={() => page = 1}>
    <option value="">全部角色</option>
    <option value="admin">管理员</option>
    <option value="member">普通成员</option>
  </select>
  <select class="toolbar-input" aria-label="按状态筛选" bind:value={status} onchange={() => page = 1}>
    <option value="">全部状态</option>
    <option value="enabled">已启用</option>
    <option value="disabled">已停用</option>
    <option value="password">待改密</option>
  </select>
  <button class="button primary" disabled={busy || loading} onclick={() => openEditor()}>
    <Icon name="plus" size={17} /> 创建账号
  </button>
</div>

<section class="panel" aria-busy={loading}>
  {#if loading && !users.length}
    <p class="empty"><LoadingMark>正在读取账号列表…</LoadingMark></p>
  {:else if visible.length}
    <table class="data-table" aria-label="成员账号目录">
      <thead>
        <tr>
          <th scope="col">成员</th>
          <th scope="col">邮箱</th>
          <th scope="col">学号</th>
          <th scope="col">角色</th>
          <th scope="col">状态</th>
          <th scope="col" class="actions">操作</th>
        </tr>
      </thead>
      <tbody>
        {#each visible as item (item.id)}
          {@const menu = 'actions-' + item.id}
          <tr>
            <td>
              <button class="member" disabled={busy} onclick={() => openEditor(item)} title="查看和编辑账号">
                <span class="avatar" data-tone={Number(item.id) % 5} aria-hidden="true">{Array.from(item.displayName)[0]}</span>
                <span>
                  <strong>{item.displayName}</strong>
                  <small class="muted">@{item.username}</small>
                </span>
              </button>
            </td>
            <td class="email">{item.email || '—'}</td>
            <td class="student-id">{item.studentId || '—'}</td>
            <td class="role">{item.admin ? '管理员' : '普通成员'}</td>
            <td class="state">
              <span class="status" class:succeeded={item.enabled} class:failed={!item.enabled}>{item.enabled ? '正常' : '已停用'}</span>
              {#if item.mustChangePassword}<small>待改初始密码</small>{/if}
            </td>
            <td class="actions">
              <button class="icon-button" title="编辑账号" aria-label={'编辑账号 ' + item.username}
                disabled={busy} onclick={() => openEditor(item)}><Icon name="edit" size={16} /></button>
              <button class="icon-button" title="更多操作" aria-label={'更多操作 ' + item.username}
                disabled={busy || loading} popovertarget={menu}>
                {#if toggling === item.id && !loading}
                  <LoadingMark compact label="正在更新账号状态…" />
                {:else}
                  <Icon name="more" size={19} />
                {/if}
              </button>
              <div class="actions-list" id={menu} popover="auto">
                <button popovertarget={menu} popovertargetaction="hide" onclick={() => openReset(item)}>
                  <Icon name="key" size={16} />重置密码
                </button>
                <button popovertarget={menu} popovertargetaction="hide" onclick={() => toggleEnabled(item)}>
                  <Icon name={item.enabled ? 'ban' : 'check'} size={16} />{item.enabled ? '停用账号' : '启用账号'}
                </button>
                {#if item.id !== currentUser.id}
                  <button class="remove" popovertarget={menu} popovertargetaction="hide" onclick={() => confirmDelete(item)}>
                    <Icon name="trash" size={16} />删除账号
                  </button>
                {/if}
              </div>
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
    <footer>
      <span role="status">共 {filtered.length} 个账号</span>
      {#if pageCount > 1}
        <div class="login-actions">
          <button class="icon-button" aria-label="上一页" disabled={page === 1} onclick={() => changePage(page - 1)}><Icon name="chevron-left" size={16} /></button>
          {page} / {pageCount}
          <button class="icon-button" aria-label="下一页" disabled={page === pageCount} onclick={() => changePage(page + 1)}><Icon name="chevron-right" size={16} /></button>
        </div>
      {/if}
    </footer>
  {:else if !error}
    <p class="empty" role="status">没有匹配的成员账号。</p>
  {/if}
</section>

<dialog bind:this={resetDialog} aria-labelledby="reset-title"
  oncancel={event => { if (busy) event.preventDefault() }}
  onclose={() => { resetTarget = null }}>
  {#if resetTarget}
    <h2 id="reset-title">重置登录密码</h2>
    <form class="form-stack" onsubmit={resetPassword}>
      <p>将为 <strong>{resetTarget.displayName}</strong>（@{resetTarget.username}）生成一次性初始密码，当前密码和所有登录会话将失效。</p>
      {#if resetError}<p class="notice danger" role="alert">{resetError}</p>{/if}
      <AltchaVerification purpose="admin-reset" bind:this={verification} bind:verified />
      <div class="dialog-actions">
        <button type="button" class="button" disabled={busy} onclick={() => resetDialog.close()}>取消</button>
        <PendingButton type="submit" class="button primary" pending={busy} disabled={!verified}>确认重置</PendingButton>
      </div>
    </form>
  {/if}
</dialog>

<dialog class="editor" bind:this={editor} aria-labelledby="edit-title"
        oncancel={event => { if (busy) event.preventDefault() }} onclose={() => editing = null}>
  {#if editing}
    <form onsubmit={saveUser}>
      <h2 id="edit-title">{editing.id ? '编辑账号' : '创建账号'}</h2>
      {#if editing.id}
        <p class="metadata">ID {editing.id} · 创建于 {date(editing.createdAt)}</p>
      {/if}
      <div class="form-stack fields">
        <label>登录账号
          <input name="username" required value={editing.username} pattern={String.raw`[A-Za-z0-9_.\-]{3,64}`} placeholder="3–64 位字母、数字或 ._-" />
        </label>
        <label>显示姓名 <input name="displayName" value={editing.displayName} required maxlength="100" placeholder="成员真实姓名" /></label>
        <label>邮箱（可用于登录） <input name="email" value={editing.email} type="email" maxlength="255" placeholder="name@example.com" /></label>
        <label>学号
          <input name="studentId" value={editing.studentId} maxlength="64" pattern={editing.id ? undefined : String.raw`\s*[A-Za-z0-9_\- ]{2,80}\s*`} placeholder="例如 20230001" />
        </label>
        <label>手机号 <input name="phone" value={editing.phone} maxlength="32" placeholder="可选" /></label>
        <label>企业微信 UserID <input name="wecomUserid" value={editing.wecomUserid} maxlength="64" placeholder="可选" /></label>
        <label class="checkbox-inline"><input type="checkbox" name="admin" checked={editing.admin} /> 系统管理员</label>
        {#if editing.id}
          <label class="checkbox-inline"><input type="checkbox" name="enabled" checked={editing.enabled} /> 账号启用</label>
        {/if}
      </div>
      {#if formError}<p class="notice danger" role="alert">{formError}</p>{/if}
      <div class="dialog-actions">
        <button type="button" class="button" disabled={busy} onclick={() => editor.close()}>取消</button>
        <PendingButton type="submit" class="button primary" pending={busy}>{editing.id ? '保存' : '创建账号'}</PendingButton>
      </div>
    </form>
  {/if}
</dialog>

<dialog bind:this={deleteDialog} aria-labelledby="delete-title"
        oncancel={event => { if (busy) event.preventDefault() }} onclose={() => deleting = null}>
  {#if deleting}
    <h2 id="delete-title">删除账号</h2>
    <p>确定删除 {deleting.displayName}（@{deleting.username}）的账号吗？</p>
    {#if formError}<p class="notice danger" role="alert">{formError}</p>{/if}
    <div class="dialog-actions">
      <button class="button" disabled={busy} onclick={() => deleteDialog.close()}>取消</button>
      <PendingButton class="button destructive" pending={busy} onclick={removeUser}>确认删除</PendingButton>
    </div>
  {/if}
</dialog>

<style>
  .section-toolbar.user-filters {
    display: grid;
    grid-template-columns: minmax(0, 310px) auto auto 1fr;
    justify-content: start;
    scroll-margin-top: 20px;
  }
  .user-filters .primary { justify-self: end; }
  .member { display: flex; gap: 11px; align-items: center; padding: 0; border: 0; background: none; color: inherit; font: inherit; text-align: left; }
  .member strong { font-size: .97rem; color: var(--ink); font-weight: 600; }
  .member:hover strong { text-decoration: underline; text-underline-offset: 3px; }
  small { display: block; margin-top: 2px; font-size: .82rem; }
  .state small { color: #90501f; }
  .avatar[data-tone="2"] { background: #e3e9da; color: #4d6141; }
  .avatar[data-tone="3"] { background: #e2e9ec; color: #445b67; }
  .avatar[data-tone="4"] { background: #f3e8ce; color: #775c31; }
  .avatar[data-tone="0"] { background: #eae4ec; color: #69546b; }
  .data-table .actions { white-space: nowrap; text-align: right; }
  .data-table .role, .state { white-space: nowrap; }
  .email, .student-id { font-variant-numeric: tabular-nums; }
  .actions-list {
    padding: 5px;
    width: 144px;
    border-radius: 11px;
    border: 1px solid var(--line);
    background: var(--surface);
    box-shadow: 0 6px 26px #25221917, 0 1px 4px #24231f0a;
    color: var(--ink);
  }
  @supports (position-area: bottom span-left) {
    .actions-list { inset: auto; margin: 4px 0; position-area: bottom span-left; justify-self: end; position-try-fallbacks: flip-block; }
  }
  .actions-list button { width: 100%; padding: 9px 12px; display: flex; align-items: center; gap: 10px; border: 0; border-radius: 7px; color: inherit; background: none; font: inherit; }
  .actions-list button:hover { background: var(--soft); }
  .actions-list .remove { color: #a73526; }
  footer { display: flex; align-items: center; justify-content: space-between; min-height: 56px; border-top: 1px solid var(--line); color: var(--muted); font-size: .86rem; padding: 9px 18px 9px 22px; }
  .editor { width: min(600px, 100% - 28px); }
  .editor .fields { grid-template-columns: repeat(2, minmax(0, 1fr)); }
  h2 + p, .notice { margin-top: 12px; }
  @media (max-width: 560px) {
    .editor .fields { grid-template-columns: minmax(0, 1fr); }
  }
  @container (max-width: 665px) {
    table, tbody { display: block; }
    thead { display: none; }
    tr { display: grid; grid-template-columns: minmax(0, 1fr) auto; gap: 7px; align-items: center; padding: 16px; }
    tr + tr { border-top: 1px solid var(--line); }
    .data-table td { border: 0; padding: 0; }
    .data-table .actions { grid-row: 1; grid-column: 2; }
    .email, .student-id { grid-column: 1 / -1; color: var(--muted); }
    .student-id::before { content: '学号　'; }
    .role { font-size: .86rem; }
    .data-table .state { text-align: right; }
  }
  @container (max-width: 680px) {
    .section-toolbar.user-filters { grid-template-columns: 1fr 1.1fr auto; gap: 8px; }
    .user-filters :global(form) { grid-column: 1 / -1; width: 100%; }
    .user-filters select.toolbar-input { width: 100%; font-size: .88rem; padding-inline: 9px 23px; background-position: right 6px center; }
    .user-filters .button.primary { padding-inline: 11px; }
  }
  @container (max-width: 305px) {
    .section-toolbar.user-filters { grid-template-columns: repeat(2, minmax(0, 1fr)); }
    .user-filters .button.primary { grid-column: 1 / -1; width: 100%; }
  }
</style>
