<script module>
  const adminSections = [
    { group: '成员与注册', items: [
      { id: 'users', label: '账号管理', description: '管理成员的账号信息、角色和登录状态。' },
      { id: 'student-ids', label: '学号导入', description: '从 Excel 名单中匹配成员，核对后批量登记学号。' },
      { id: 'codes', label: '注册码', description: '向新成员发放注册码，审核通过后即可登录。' },
      { id: 'reviews', label: '注册审核', description: '通过申请将创建账号，驳回申请会归还注册码名额。' },
    ] },
    { group: '应用与安全', items: [
      { id: 'apps', label: '应用注册与准入', description: '接入业务应用，配置登录准入名单与应用内权限。' },
      { id: 'login-logs', label: '登录日志', description: '登录时间以北京时间显示，登录地点由 IP 地址估算。' },
      { id: 'settings', label: '控制台设置', description: '设置认证中心标语，管理个人登录密码。' },
    ] },
  ]
  const memberSections = [
    { group: '个人空间', items: [
      { id: 'apps', label: '可访问应用', description: '使用你的统一认证账号登录以下应用。' },
      { id: 'settings', label: '个人安全', description: '管理你的个人登录密码。' },
    ] },
  ]
  export function consoleNavigation(user, route) {
    const sections = user.admin ? adminSections : memberSections
    const active = sections.flatMap(group => group.items).find(item => item.id === route) ?? sections[0].items[0]
    return { sections, active }
  }
</script>

<script>
  import Icon from './Icon.svelte'
  import LoadingMark from './LoadingMark.svelte'
  import './console.css'

  let { user, slogan, sections, active, transition, pending, onLogout, children } = $props()
  let drawer
  let collapsed = $state(false)
  const first = $derived(sections[0].items[0])

  function closeDrawer() {
    if (drawer.open) drawer.close()
  }

  function handleNavigation() {
    closeDrawer()
    window.scrollTo(0, 0)
  }
</script>

<svelte:window onhashchange={handleNavigation} />

{#snippet navigation(mobile)}
  <div class="sidebar">
    <div class="brand-row">
      <a class="brand" href={'#' + first.id} onclick={closeDrawer}>PhotolibIdp</a>
      {#if mobile}
        <button class="icon-button" aria-label="关闭导航" onclick={closeDrawer}><Icon name="close" size={20} /></button>
      {:else}
        <button class="icon-button" aria-label={collapsed ? '展开侧栏' : '收起侧栏'} title={collapsed ? '展开侧栏' : '收起侧栏'}
          aria-expanded={!collapsed} onclick={() => collapsed = !collapsed}><Icon name="sidebar" size={19} /></button>
      {/if}
    </div>
    <p class="slogan" title={slogan}>{slogan}</p>
    <nav aria-label="认证中心导航">
      {#each sections as section (section.group)}
        <div class="nav-group">
          <h2>{section.group}</h2>
          {#each section.items as item (item.id)}
            <a href={'#' + item.id} aria-label={item.label} title={!mobile && collapsed ? item.label : undefined}
              aria-current={active.id === item.id ? 'page' : undefined} onclick={closeDrawer}>
              <Icon name={item.id} size={19} /><span>{item.label}</span>
            </a>
          {/each}
        </div>
      {/each}
    </nav>
    <div class="spacer"></div>
    <div class="landscape" aria-hidden="true"></div>
    <div class="profile">
      <a href="#settings" onclick={closeDrawer} aria-label={'个人设置，' + user.displayName}>
        <span class="avatar" aria-hidden="true">{Array.from(user.displayName)[0]}</span>
        <div>
          <strong>{user.displayName}</strong>
          <span>@{user.username}</span>
        </div>
      </a>
      <button class="icon-button" title="退出登录" aria-label="退出登录" disabled={!!pending} onclick={onLogout}>
        {#if pending === 'logout'}<LoadingMark compact label="正在退出登录…" />{:else}<Icon name="logout" />{/if}
      </button>
    </div>
  </div>
{/snippet}

<div class="console page-content" inert={transition === 'full'}>
  <aside class:collapsed>{@render navigation(false)}</aside>
  <div class="mobile-bar">
    <button aria-label="打开导航" class="icon-button" onclick={() => drawer.showModal()}><Icon name="menu" size={21} /></button>
    <a class="brand" href={'#' + first.id}>PhotolibIdp</a>
  </div>
  <dialog class="drawer" bind:this={drawer} aria-label="控制台导航" closedby="any">
    {@render navigation(true)}
  </dialog>
  <main aria-labelledby="section-title">
    {#if transition === 'content'}
      <div class="loading"><LoadingMark label={'正在加载' + active.label} /></div>
    {/if}
    <div class="page-content" inert={transition === 'content'}>
      <header>
        <h1 id="section-title">{active.label}</h1>
        <p>{active.description}</p>
      </header>
      {@render children(active.id)}
    </div>
  </main>
</div>

<style>
  .console { display: flex; min-height: 100dvh; }
  aside { width: 244px; flex: none; position: sticky; top: 0; height: 100dvh; }
  .sidebar {
    display: flex;
    flex-direction: column;
    height: 100%;
    background: #f2f1eb;
    border-right: 1px solid var(--line);
    overflow-y: auto;
    scrollbar-width: thin;
  }
  .brand-row, .profile, .mobile-bar { display: flex; align-items: center; gap: 10px; }
  .brand-row { padding: 26px 16px 0 26px; justify-content: space-between; }
  .brand { white-space: nowrap; color: var(--ink); font: bold 1.62rem/1.3 Georgia, serif; letter-spacing: -.05em; text-decoration: none; }
  .slogan { margin: 5px 22px 0 26px; color: var(--muted); font-size: .8rem; overflow: hidden; display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; flex: none; }
  nav { display: grid; gap: 30px; padding: 38px 14px 26px; }
  .nav-group { display: grid; gap: 4px; }
  .nav-group h2 { font-size: .8rem; font-weight: 500; color: var(--muted); padding: 0 13px 5px; }
  nav a { display: flex; align-items: center; gap: 13px; padding: 10px 13px; border-radius: 9px; color: #464640; text-decoration: none; font-size: .97rem; }
  nav a:hover, .profile a:hover { background: #23231c0a; }
  nav a[aria-current] { color: #924426; background: #ecdfd4; font-weight: 600; }
  .spacer { flex: 1; }
  .landscape { background: url('./assets/hills.svg?no-inline') center bottom / 100% auto no-repeat; flex: none; aspect-ratio: 260 / 150; }
  .profile { margin: 0 14px; padding: 14px 2px; border-top: 1px solid var(--control-line); }
  .profile a { padding: 6px 8px; flex: 1; display: flex; gap: 10px; align-items: center; border-radius: 9px; color: inherit; text-decoration: none; }
  .profile a, .profile div { min-width: 0; }
  .profile div > * { display: block; white-space: nowrap; text-overflow: ellipsis; overflow: hidden; font-size: .93rem; }
  .profile div span { font-size: .8rem; color: var(--muted); }
  .profile .avatar { background: #ddd8cc; color: #484639; }
  aside.collapsed { width: 72px; }
  .collapsed :is(.brand, .slogan, .nav-group h2, nav a span, .landscape, .profile a) { display: none; }
  .collapsed :is(.brand-row, .profile, nav a) { justify-content: center; padding-inline: 0; }
  .collapsed .nav-group + .nav-group { padding-top: 18px; margin-top: -12px; border-top: 1px solid var(--line); }
  main {
    position: relative;
    flex: 1;
    min-width: 0;
    max-width: 1320px;
    margin: 0 auto;
    padding: clamp(38px, 4.2vw, 68px) clamp(32px, 5vw, 84px) 64px;
    container-type: inline-size;
  }
  .loading {
    position: absolute;
    inset: 0;
    height: 100dvh;
    display: grid;
    place-items: center;
    pointer-events: none;
  }
  header { margin-bottom: 32px; }
  h1 { font: 650 clamp(2rem, 2.7vw, 2.6rem)/1.35 var(--serif); letter-spacing: -.04em; }
  header p { color: var(--muted); margin-top: 8px; font-size: .97rem; }
  .mobile-bar { display: none; }
  .console .drawer { width: min(294px, 87vw); height: 100dvh; max-height: none; padding: 0; margin: 0; border: 0; border-radius: 0 14px 14px 0; }
  @media (max-height: 780px) {
    .brand-row { padding-top: 19px; }
    nav { padding-block: 24px 10px; gap: 20px; }
    nav a { padding-block: 9px; }
    .profile { padding-block: 10px; }
  }
  @media (max-height: 680px) {
    .landscape { display: none; }
  }
  @media (max-width: 1140px) {
    aside { width: 218px; }
    main { padding-inline: 30px; }
    .brand-row { padding-inline: 22px 12px; gap: 4px; }
    .brand { font-size: 1.5rem; }
    .slogan { margin-left: 22px; }
  }
  @media (max-width: 960px) {
    .loading { height: calc(100dvh - 58px); }
    .console { display: block; }
    aside { display: none; }
    .mobile-bar { display: flex; height: 58px; border-bottom: 1px solid var(--line); padding-inline: 14px; }
    .mobile-bar .brand { font-size: 1.4rem; }
    main { padding: 26px clamp(16px, 4vw, 32px) 40px; }
    header { margin-bottom: 22px; }
    header p { font-size: .91rem; margin-top: 5px; }
  }
</style>
