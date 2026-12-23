<script>
  import { onMount, tick } from 'svelte'
  import ApplicationEditor from './ApplicationEditor.svelte'
  import Icon from './Icon.svelte'
  import LoadingMark from './LoadingMark.svelte'
  import PendingButton from './PendingButton.svelte'
  import { api, date } from './api.js'
  import { describeClaims } from './claims.js'

  let { onExpired } = $props()
  let apps = $state([])
  let users = $state([])
  let loading = $state(true)
  let error = $state('')
  let feedback = $state('')
  let issuedSecret = $state(null)
  let busy = $state(false)

  let editor
  let secretDialog
  let confirmDialog
  let confirmation = $state(null)
  let actionError = $state('')
  let expandedId = $state(null)

  async function reload() {
    loading = true
    error = ''
    try {
      const [appList, userList] = await Promise.all([api('/api/v1/apps'), api('/api/v1/users')])
      apps = appList
      users = userList
    } catch (err) {
      if (err.status === 401) onExpired()
      else error = err.message
    } finally {
      loading = false
    }
  }

  onMount(() => { void reload() })

  async function saved(app, clientSecret) {
    error = ''
    if (clientSecret) {
      feedback = ''
      issuedSecret = { name: app.name, clientId: app.clientId, clientSecret }
      await tick()
      secretDialog.showModal()
    } else {
      feedback = `已保存应用「${app.name}」的配置`
    }
    await reload()
  }

  async function confirmAction(app, action) {
    confirmation = { app, action }
    actionError = ''
    await tick()
    confirmDialog.showModal()
  }

  async function performAction() {
    if (busy || !confirmation) return
    const { app, action } = confirmation
    busy = true
    actionError = ''
    feedback = ''
    try {
      if (action === 'rotate') {
        const res = await api(`/api/v1/apps/${app.id}/secret`, { method: 'POST' })
        confirmDialog.close()
        await saved(res.app, res.clientSecret)
      } else if (action === 'delete') {
        await api(`/api/v1/apps/${app.id}`, { method: 'DELETE' })
        confirmDialog.close()
        feedback = `已删除应用「${app.name}」`
        await reload()
      }
    } catch (err) {
      if (err.status === 401) onExpired()
      else actionError = err.message
    } finally {
      busy = false
    }
  }
</script>

{#if error}<p class="notice danger" role="alert">{error}</p>{/if}
{#if feedback}<p class="notice success" role="status">{feedback}</p>{/if}

<div class="section-toolbar">
  <h2 id="app-list-title">
    已注册应用
    {#if loading && apps.length}
      <LoadingMark compact label="正在刷新应用列表…" />
    {:else if !loading && !error}
      <span class="muted">{apps.length}</span>
    {/if}
  </h2>
  <button class="button primary" disabled={busy || loading} onclick={() => editor.open()}>
    <Icon name="plus" size={16} />注册新应用
  </button>
</div>

<section class="panel" aria-labelledby="app-list-title" aria-busy={loading}>
  {#if loading && !apps.length}
    <p class="empty"><LoadingMark>正在读取应用列表…</LoadingMark></p>
  {:else if !apps.length}
    {#if error}
      <div class="empty"><button class="button compact" onclick={reload}>重新加载</button></div>
    {:else}
      <p class="empty">暂无应用。注册应用后，即可配置单点登录和成员权限。</p>
    {/if}
  {/if}
  {#each apps as app (app.id)}
    {@const expanded = expandedId === app.id}
    <article class="row app">
      <div class="app-summary">
        <span class="app-icon"><Icon name="apps" size={22} /></span>
        <div class="identity">
          <div class="row-title">
            <strong>{app.name}</strong>
            <span class={'status ' + (app.enabled ? 'succeeded' : 'failed')}>{app.enabled ? '已启用' : '已停用'}</span>
          </div>
          <code class="muted">{app.clientId}</code>
        </div>
        <div class="policy">
          {app.accessPolicy === 'ALL_AUTHENTICATED' ? '全部启用账号' : `指定成员（${app.allowedUserIds?.length || 0}）及管理员`}
          <span class="muted">{app.permissions?.length ? `${app.permissions.length} 项应用权限` : '仅登录准入'}</span>
        </div>
        <div class="login-actions">
          <button class="button compact" disabled={busy || loading} onclick={() => editor.open(app)}>配置与权限</button>
          <button class="button compact ghost" aria-expanded={expanded}
                  aria-controls={'app-details-' + app.id} onclick={() => expandedId = expanded ? null : app.id}>
            详情 <Icon name="chevron-down" size={14} />
          </button>
        </div>
      </div>
      <div id={'app-details-' + app.id} hidden={!expanded}>
        <dl>
          {#if app.description}<dt>应用说明</dt><dd>{app.description}</dd>{/if}
          <dt>Client ID</dt><dd><code>{app.clientId}</code></dd>
          <dt>回调 URL</dt>
          <dd>{#each app.redirectUris as uri}<div><code>{uri}</code></div>{/each}</dd>
          {#if app.homepageUrl}<dt>应用主页</dt><dd><code>{app.homepageUrl}</code></dd>{/if}
          <dt>下发信息</dt><dd>{describeClaims(app.claims)}{app.studentIdFill ? '（可代用户补录学号）' : ''}</dd>
          {#if app.permissions?.length}
            <dt>应用权限</dt>
            <dd>{#each app.permissions as perm}<div>{perm.name} <code class="muted">{perm.code}</code></div>{/each}</dd>
          {/if}
          <dt>最近更新</dt><dd>{date(app.updatedAt)}</dd>
        </dl>
        <div class="login-actions">
          <button class="button compact" disabled={busy || loading} onclick={() => confirmAction(app, 'rotate')}>
            <Icon name="key" size={14} />重置密钥
          </button>
          <button class="button compact destructive" disabled={busy || loading} onclick={() => confirmAction(app, 'delete')}>
            <Icon name="trash" size={14} />删除应用
          </button>
        </div>
      </div>
    </article>
  {/each}
</section>

<ApplicationEditor bind:this={editor} {users} {onExpired} onSaved={saved} />

<dialog bind:this={confirmDialog} aria-labelledby="action-title"
        oncancel={event => { if (busy) event.preventDefault() }} onclose={() => confirmation = null}>
  {#if confirmation}
    {@const { app, action } = confirmation}
    <h2 id="action-title">{action === 'rotate' ? '重置密钥' : '删除应用'}</h2>
    <p>「{app.name}」<code class="muted">{app.clientId}</code></p>
    <p>{action === 'rotate'
      ? '重置后旧密钥立即失效，请及时更新服务配置。'
      : '删除后成员将无法再通过认证中心登录此应用。此操作无法撤销。'}</p>
    {#if actionError}<p class="notice danger" role="alert">{actionError}</p>{/if}
    <div class="dialog-actions">
      <button class="button" disabled={busy} onclick={() => confirmDialog.close()}>取消</button>
      <PendingButton class="button destructive" pending={busy} onclick={performAction}>
        {action === 'rotate' ? '确认重置' : '确认删除'}
      </PendingButton>
    </div>
  {/if}
</dialog>

<dialog bind:this={secretDialog} aria-labelledby="secret-title" oncancel={event => event.preventDefault()}>
  {#if issuedSecret}
    <h2 id="secret-title">保存「{issuedSecret.name}」的应用凭证</h2>
    <p class="muted">Client Secret 仅显示一次，请立即复制到对应服务的配置文件中。</p>
    <div class="secret-box">
      <p>Client ID</p>
      <code>{issuedSecret.clientId}</code>
      <p>Client Secret</p>
      <code>{issuedSecret.clientSecret}</code>
    </div>
    <div class="dialog-actions">
      <button class="button primary" onclick={() => { secretDialog.close(); issuedSecret = null }}>我已保存</button>
    </div>
  {/if}
</dialog>

<style>
  h2 span { margin-left: 9px; font-size: .92em; font-weight: 400; }
  .panel { container-type: inline-size; }
  .row.app { display: block; overflow-wrap: anywhere; }
  .app-summary { display: grid; align-items: center; gap: 14px; grid-template-columns: auto minmax(0, 1fr) minmax(168px, 28%) auto; }
  .app-icon { display: grid; place-items: center; width: 44px; height: 44px; border-radius: 11px; color: var(--accent); background: var(--soft); }
  .identity code, .policy span { display: block; font-size: .85rem; margin-top: 3px; }
  .policy, dl, dialog p { font-size: .91rem; }
  [aria-expanded="true"] :global(svg) { transform: rotate(180deg); }
  dl { display: grid; grid-template-columns: auto minmax(0, 1fr); gap: 9px 24px; margin: 16px 0; padding-top: 16px; border-top: 1px solid var(--line); }
  dt { color: var(--muted); }
  dd { margin: 0; }
  dialog p { margin-top: 8px; }
  .secret-box p:first-child { margin-top: 0; }
  @container (max-width: 690px) {
    .app-summary { grid-template-columns: auto minmax(0, 1fr) auto; gap: 6px 12px; }
    .app-icon { align-self: start; }
    .policy { grid-row: 2; grid-column: 2 / -1; color: var(--muted); font-size: .85rem; }
    .policy span { display: inline; }
    .policy span::before { content: ' · '; }
  }
  @container (max-width: 490px) {
    .app-summary { grid-template-columns: auto minmax(0, 1fr); }
    .app-summary .login-actions { grid-column: 2; margin-top: 5px; }
    dl { grid-template-columns: minmax(0, 1fr); gap: 2px; }
    dd + dt { margin-top: 8px; }
  }
</style>
