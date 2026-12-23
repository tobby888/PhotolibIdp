<script>
  import { onMount, tick } from 'svelte'
  import Icon from './Icon.svelte'
  import LoadingMark from './LoadingMark.svelte'
  import PendingButton from './PendingButton.svelte'
  import { api } from './api.js'
  import { exportURL, listURL, loginTime, logQuery, verificationLabel } from './loginLogs.js'

  let { onExpired } = $props()
  const resultLabels = {
    SUCCESS: '成功', INVALID_CREDENTIALS: '账号或密码错误', DISABLED: '账号已停用',
    INVALID_ALTCHA: '人机验证失败', HONEYPOT: '触发隐藏字段', INVALID_INPUT: '输入不完整',
    RATE_LIMITED: '登录限流', ACCOUNT_CHANGED: '账号状态已变更',
  }
  const empty = { username: '', status: '', from: '', to: '' }
  let filters = $state({ ...empty })
  let applied = $state('')
  let pending = $derived(logQuery(filters) !== applied)
  let items = $state([])
  let cursors = $state([''])
  let nextBefore = $state('')
  let panel
  let request = $state('initial')
  const loading = $derived(!!request)
  let error = $state('')

  async function load(query, source, pages = ['']) {
    request = source
    error = ''
    try {
      const data = await api(listURL(query, pages.at(-1)))
      const changedPage = pages.length !== cursors.length
      items = data.items
      nextBefore = data.nextBefore
      applied = query
      cursors = pages
      if (changedPage) {
        await tick()
        panel?.scrollIntoView({ block: 'start' })
      }
    } catch (err) {
      if (err.status === 401) onExpired()
      else error = err.message
    } finally {
      request = ''
    }
  }

  function search(event) {
    event.preventDefault()
    if (!loading) void load(logQuery(filters), 'query')
  }

  function reset() {
    filters = { ...empty }
    void load('', 'reset')
  }

  onMount(() => { void load('', 'initial') })
</script>

{#if error}<p class="notice danger" role="alert">{error}</p>{/if}
<form class="filters" onsubmit={search}>
  <label>账号
    <input class="toolbar-input" placeholder="完整登录账号" maxlength="64" bind:value={filters.username} />
  </label>
  <label>登录结果
    <select class="toolbar-input" bind:value={filters.status}>
      <option value="">全部结果</option>
      <option value="success">成功</option>
      <option value="failure">失败</option>
    </select>
  </label>
  <label>开始日期
    <input class="toolbar-input" type="date" max={filters.to || undefined} bind:value={filters.from} />
  </label>
  <label>结束日期
    <input class="toolbar-input" type="date" min={filters.from || undefined} bind:value={filters.to} />
  </label>
  <div class="login-actions">
    <PendingButton class="button primary" type="submit" disabled={loading} pending={request === 'query' && !!items.length}>查询</PendingButton>
    <PendingButton class="button" type="button" disabled={loading} pending={request === 'reset' && !!items.length} onclick={reset}>重置</PendingButton>
    {#if loading || pending || error || !items.length}
      <button class="button" type="button" disabled><Icon name="download" size={16} />导出 CSV</button>
    {:else}
      <a class="button" href={exportURL(applied)} title="导出筛选后的所有页" download><Icon name="download" size={16} />导出 CSV</a>
    {/if}
  </div>
</form>
{#if pending && !loading}
  <p class="pending muted" role="status">筛选条件已更改，请先查询再导出。</p>
{/if}
<section class="panel" aria-busy={loading} bind:this={panel}>
  {#if loading && !items.length}
    <p class="empty"><LoadingMark>正在读取登录日志…</LoadingMark></p>
  {:else if !items.length && !error}
    <p class="empty">当前条件下没有登录记录。</p>
  {:else if items.length}
    <div class="table-scroll">
      <table class="data-table">
        <thead><tr>
          <th>登录时间</th><th>账号</th><th>登录结果</th><th>登录地点与 IP</th>
          <th>人机验证与难度</th><th>浏览器指纹摘要</th>
        </tr></thead>
        <tbody>
          {#each items as item (item.id)}
            <tr>
              <td data-label="登录时间"><time datetime={item.occurredAt}>{loginTime.format(new Date(item.occurredAt))}</time></td>
              <td data-label="账号">
                {#if item.username}
                  <strong>{item.username}</strong>
                  <small class="muted">ID {item.userId}</small>
                {:else}
                  <span class="muted">未识别</span>
                {/if}
              </td>
              <td data-label="登录结果">
                <span class={'status ' + (item.result === 'SUCCESS' ? 'succeeded' : 'failed')}>
                  {resultLabels[item.result] || item.result}
                </span>
              </td>
              <td class="location" data-label="登录地点与 IP">
                {item.location}
                <code class="muted ip">{item.ip || '—'}</code>
              </td>
              <td data-label="人机验证与难度">{verificationLabel(item)}</td>
              <td data-label="浏览器指纹摘要">
                {#if item.browserFingerprint}
                  <details>
                    <summary aria-label="查看完整浏览器指纹摘要"><code>{item.browserFingerprint.slice(0, 10)}…</code></summary>
                    <code class="digest">{item.browserFingerprint}</code>
                  </details>
                {:else}
                  <span class="muted">未提供</span>
                {/if}
              </td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
  {#if items.length || cursors.length > 1}
    <div class="row pagination">
      {#if request === 'page' && items.length}
        <LoadingMark compact>正在读取…</LoadingMark>
      {:else}
        <span class="muted" role="status">第 {cursors.length} 页 · 本页 {items.length} 条</span>
      {/if}
      <div class="login-actions">
        <button class="button compact" disabled={loading || pending || cursors.length === 1}
                onclick={() => load(applied, 'page', cursors.slice(0, -1))}>上一页</button>
        <button class="button compact" disabled={loading || pending || !nextBefore}
                onclick={() => load(applied, 'page', [...cursors, nextBefore])}>下一页</button>
      </div>
    </div>
  {/if}
</section>

<style>
  .filters {
    display: grid;
    grid-template-columns: minmax(120px, 1.2fr) minmax(106px, .85fr) repeat(2, minmax(148px, 1fr)) auto;
    align-items: end;
    gap: 12px;
    margin-bottom: 18px;
  }
  .filters label { display: grid; gap: 6px; min-width: 0; font-size: .9rem; font-weight: 500; }
  .toolbar-input { width: 100%; min-width: 0; height: 40px; }
  .pending { margin-bottom: 14px; font-size: .87rem; }
  .panel { scroll-margin-top: 20px; }
  .pagination { align-items: center; border-top: 1px solid var(--line); font-size: .9rem; }
  td { overflow-wrap: anywhere; }
  time { font-variant-numeric: tabular-nums; }
  .location { min-width: 8.5rem; }
  small, .ip { display: block; margin-top: 3px; font-size: .8rem; }
  summary { color: var(--accent); white-space: nowrap; }
  .digest { display: block; max-width: 21ch; margin-top: 6px; user-select: all; }
  @container (max-width: 870px) {
    .filters { grid-template-columns: repeat(4, minmax(0, 1fr)); }
    .filters .login-actions { grid-column: 1 / -1; }
  }
  @container (max-width: 755px) {
    table, tbody, tr { display: block; }
    thead { display: none; }
    tr { padding: 12px 20px; border-top: 1px solid var(--line); }
    .data-table td { display: block; border: 0; padding: 4px 0 4px 115px; position: relative; }
    td::before { content: attr(data-label); position: absolute; left: 0; color: var(--muted); }
  }
  @container (580px < width <= 755px) {
    tr { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px 14px; }
  }
  @container (max-width: 640px) {
    .filters { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 10px; }
    .filters .toolbar-input { padding-inline-start: 8px; font-size: .92rem; }
    .filters .login-actions > :last-child { margin-left: auto; }
    tr { padding-inline: 14px; }
  }
  @container (max-width: 308px) {
    .filters { grid-template-columns: minmax(0, 1fr); }
    .data-table td { padding-left: 0; }
    td::before { position: static; display: block; font-size: .8rem; }
  }
</style>
