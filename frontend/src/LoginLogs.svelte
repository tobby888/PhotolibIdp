<script>
  import { onMount, tick } from 'svelte'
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
  let loading = $state(true)
  let error = $state('')

  async function load(query, pages = ['']) {
    loading = true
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
      loading = false
    }
  }

  function search(event) {
    event.preventDefault()
    if (!loading) void load(logQuery(filters))
  }

  function reset() {
    filters = { ...empty }
    void load('')
  }

  onMount(() => { void load('') })
</script>

{#if error}<p class="notice danger" role="alert">{error}</p>{/if}
<section class="panel" aria-busy={loading} bind:this={panel}>
  <div class="panel-heading">
    <div>
      <h2>登录记录</h2>
      <p class="muted">按北京时间显示，地点由 IP 估算。CSV 包含筛选后的所有页。</p>
    </div>
    {#if loading || pending || error || !items.length}
      <button class="button" disabled>导出 CSV</button>
    {:else}
      <a class="button" href={exportURL(applied)} download>导出 CSV</a>
    {/if}
  </div>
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
      <button class="button primary" type="submit" disabled={loading}>查询</button>
      <button class="button" type="button" disabled={loading} onclick={reset}>重置</button>
    </div>
  </form>
  {#if pending && !loading}
    <p class="pending muted" role="status">筛选条件已更改，请先查询再导出。</p>
  {/if}
  {#if loading && !items.length}
    <p class="empty" role="status">正在读取登录日志…</p>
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
              <td data-label="登录地点与 IP">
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
      <span class="muted" role="status">{loading ? '正在读取…' : `第 ${cursors.length} 页 · 本页 ${items.length} 条`}</span>
      <div class="login-actions">
        <button class="button compact" disabled={loading || pending || cursors.length === 1}
                onclick={() => load(applied, cursors.slice(0, -1))}>上一页</button>
        <button class="button compact" disabled={loading || pending || !nextBefore}
                onclick={() => load(applied, [...cursors, nextBefore])}>下一页</button>
      </div>
    </div>
  {/if}
</section>

<style>
  .filters {
    display: flex;
    align-items: end;
    flex-wrap: wrap;
    gap: 12px;
    padding: 16px 20px;
  }
  .filters label { display: grid; gap: 5px; flex: 1 1 135px; min-width: 0; font-size: .9rem; font-weight: 600; }
  .filters label:first-child { flex-grow: 1.3; }
  .toolbar-input { width: 100%; min-width: 0; height: 39px; }
  .pending { margin: 0 20px 14px; font-size: .86rem; }
  .pagination { align-items: center; border-top: 1px solid var(--line); font-size: .9rem; }
  td { overflow-wrap: anywhere; }
  time { font-variant-numeric: tabular-nums; }
  small, .ip { display: block; margin-top: 3px; font-size: .8rem; }
  summary { color: var(--accent); white-space: nowrap; }
  .digest { display: block; max-width: 21ch; margin-top: 6px; user-select: all; }
  @media (max-width: 1050px) {
    table, tbody, tr { display: block; }
    thead { display: none; }
    tr { padding: 12px 20px; border-top: 1px solid var(--line); }
    .data-table td { display: block; border: 0; padding: 4px 0 4px 115px; position: relative; }
    td::before { content: attr(data-label); position: absolute; left: 0; color: var(--muted); }
  }
  @media (min-width: 360px) and (max-width: 640px) {
    .panel-heading { display: grid; grid-template-columns: 1fr auto; padding: 12px 14px; }
    .panel-heading div { display: contents; }
    .panel-heading p { grid-column: 1 / -1; grid-row: 2; font-size: .86rem; }
    .filters { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); padding: 12px 14px; gap: 10px; }
    .toolbar-input { padding-inline: 6px; }
    .filters .login-actions { grid-column: 1 / -1; }
    tr { padding-inline: 14px; }
  }
  @media (max-width: 359px) {
    .data-table td { padding-left: 0; }
    td::before { position: static; display: block; font-size: .8rem; }
  }
</style>
