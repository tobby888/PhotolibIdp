<script>
  import { onMount } from 'svelte'
  import AltchaVerification from './AltchaVerification.svelte'
  import Applications from './Applications.svelte'
  import AuthShell from './AuthShell.svelte'
  import ConsoleShell from './ConsoleShell.svelte'
  import Icon from './Icon.svelte'
  import ForgotPassword from './ForgotPassword.svelte'
  import LoginForm from './LoginForm.svelte'
  import LoginLogs from './LoginLogs.svelte'
  import PasswordInput from './PasswordInput.svelte'
  import Register from './Register.svelte'
  import RegistrationCodes from './RegistrationCodes.svelte'
  import RegistrationReview from './RegistrationReview.svelte'
  import StudentIdImport from './StudentIdImport.svelte'
  import Users from './Users.svelte'
  import { api } from './api.js'
  import { passwordRequest } from './passwordRequest.js'
  import ResetPassword from './ResetPassword.svelte'
  import { hashAfterLogout, parseHash, resetTokenFromQuery } from './routing.js'

  let resetToken = $state('')

  function readLocationRoute() {
    const route = parseHash(location.hash, location.search)
    if (route.route === 'reset-password') {
      const token = resetTokenFromQuery(route.query)
      if (token) {
        // Keep the one-time token in memory only and drop it from the address bar and history.
        resetToken = token
        history.replaceState(null, '', location.pathname + '#reset-password')
        return { route: 'reset-password', query: '' }
      }
    }
    return route
  }

  let parsed = $state(readLocationRoute())
  let user = $state(null)
  let accessibleApps = $state([])
  let slogan = $state('统一身份认证与访问准入中心')
  let sloganInput = $state('统一身份认证与访问准入中心')
  let loading = $state(true)
  let busy = $state(false)
  let initialVerification = $state()
  let initialVerified = $state(false)
  let error = $state('')
  let feedback = $state('')
  let mailEnabled = $state(true)
  let oauthContext = $state(null)
  let oauthLoading = $state(false)

  async function loadSettings() {
    try {
      const s = await api('/api/v1/settings')
      if (s?.slogan) {
        slogan = s.slogan
        sloganInput = s.slogan
      }
      mailEnabled = s?.mailEnabled !== false
    } catch {
      // keep default slogan
    }
  }

  async function loadSession() {
    parsed = readLocationRoute()
    loading = true
    error = ''
    try {
      await loadSettings()
      const me = await api('/api/v1/auth/me')
      user = me.user
      accessibleApps = me.apps || []
      if (me.slogan) {
        slogan = me.slogan
        sloganInput = me.slogan
      }
      if (parsed.route === 'authorize' && !user.mustChangePassword) {
        await inspectOAuth()
      }
    } catch {
      user = null
    } finally {
      loading = false
    }
  }

  async function inspectOAuth() {
    oauthLoading = true
    oauthContext = null
    error = ''
    try {
      oauthContext = await api('/api/v1/oauth/authorize?' + parsed.query)
    } catch (err) {
      if (err.status === 401) expire()
      else error = err.message
    } finally {
      oauthLoading = false
    }
  }

  onMount(() => { void loadSession() })

  function onHashChange() {
    parsed = readLocationRoute()
    error = ''
    feedback = ''
    if (user && !user.mustChangePassword && parsed.route === 'authorize') {
      void inspectOAuth()
    }
  }

  async function signIn(data) {
    if (busy) return
    busy = true
    error = ''
    try {
      await passwordRequest('login', data)
      await loadSession()
    } catch (err) {
      error = err.message
    } finally {
      busy = false
    }
  }

  async function submitInitialPassword(event) {
    event.preventDefault()
    if (busy || !initialVerified) return
    const data = Object.fromEntries(new FormData(event.currentTarget))
    if (data.newPassword !== data.confirmPassword) {
      error = '两次输入的新密码不一致'
      return
    }
    busy = true
    error = ''
    try {
      user = await passwordRequest('initial', data)
      if (parsed.route === 'authorize') {
        await inspectOAuth()
      }
    } catch (err) {
      error = err.message
      initialVerification?.reset()
    } finally {
      busy = false
    }
  }

  async function approveOAuth() {
    if (busy) return
    const q = new URLSearchParams(parsed.query)
    busy = true
    error = ''
    try {
      const res = await api('/api/v1/oauth/authorize', {
        method: 'POST',
        body: {
          clientId: q.get('client_id') || '',
          redirectUri: q.get('redirect_uri') || '',
          state: q.get('state') || '',
          codeChallenge: q.get('code_challenge') || q.get('challenge') || '',
        },
      })
      location.replace(res.callbackUrl)
    } catch (err) {
      if (err.status === 401) expire()
      else error = err.message
      busy = false
    }
  }

  async function saveSlogan(event) {
    event.preventDefault()
    if (busy) return
    busy = true
    error = ''
    feedback = ''
    try {
      const res = await api('/api/v1/settings', {
        method: 'PUT',
        body: { slogan: sloganInput },
      })
      slogan = res.slogan
      sloganInput = res.slogan
      feedback = '已更新认证中心标语'
    } catch (err) {
      error = err.message
    } finally {
      busy = false
    }
  }

  async function changePassword(event) {
    event.preventDefault()
    if (busy) return
    const form = event.currentTarget
    const data = Object.fromEntries(new FormData(form))
    if (data.newPassword !== data.confirmPassword) {
      error = '两次输入的新密码不一致'
      return
    }
    busy = true
    error = ''
    feedback = ''
    try {
      await passwordRequest('change', data)
      form.reset()
      feedback = '密码已更新'
    } catch (err) {
      error = err.message
    } finally {
      busy = false
    }
  }

  function expire() {
    user = null
    accessibleApps = []
    oauthContext = null
    oauthLoading = false
    error = '会话已过期，请重新登录。'
  }

  async function logout({ preserveAuthorize = false } = {}) {
    if (busy) return
    busy = true
    error = ''
    feedback = ''
    try {
      await api('/api/v1/auth/logout', { method: 'POST' })
    } catch {
      // ignore logout network/session errors and clear local session state
    } finally {
      user = null
      accessibleApps = []
      oauthContext = null
      oauthLoading = false
      busy = false
      const nextHash = hashAfterLogout(parsed, { preserveAuthorize })
      if (nextHash) {
        location.hash = nextHash
      }
    }
  }

  function switchAccount() {
    return logout({ preserveAuthorize: true })
  }
</script>

<svelte:window onhashchange={onHashChange} />

{#if loading || !user || user.mustChangePassword || parsed.route === 'reset-password' || parsed.route === 'authorize'}
  <AuthShell>
    {#if loading}
      <p role="status">正在检查登录状态…</p>
    {:else if parsed.route === 'reset-password'}
      {#key resetToken}
        <!-- The server revokes every session of the account on success, including this browser's. -->
        <ResetPassword token={resetToken} onCompleted={() => { user = null; accessibleApps = [] }} />
      {/key}
    {:else if !user && parsed.route === 'register'}
      <Register {mailEnabled} />
    {:else if !user && parsed.route === 'forgot-password'}
      <ForgotPassword {mailEnabled} />
    {:else if !user}
      <h1>登录 PhotolibIdp</h1>
      <p>{parsed.route === 'authorize' ? '登录后将继续完成应用授权。' : slogan}</p>
      {#if error}<p class="notice danger" role="alert">{error}</p>{/if}
      <LoginForm {busy} onSignIn={signIn} />
    {:else if user.mustChangePassword}
      <h1>首次登录请修改初始密码</h1>
      <p>为了账号安全，请先将管理员发放的一次性初始密码修改为你自己的密码。</p>
      {#if error}<p class="notice danger" role="alert">{error}</p>{/if}
      <form class="form-stack" onsubmit={submitInitialPassword}>
        <PasswordInput label="初始密码" name="initialPassword" required autocomplete="current-password" />
        <PasswordInput label="新密码" name="newPassword" required minlength="10" maxlength="72" placeholder="至少 10 位，包含字母和数字" autocomplete="new-password" />
        <PasswordInput label="确认新密码" name="confirmPassword" required minlength="10" maxlength="72" autocomplete="new-password" />
        <AltchaVerification purpose="initial" bind:this={initialVerification} bind:verified={initialVerified} />
        <div class="login-actions">
          <button type="submit" class="button primary" disabled={busy || !initialVerified}>保存新密码并继续</button>
          <button type="button" class="button" disabled={busy} onclick={switchAccount}>退出登录</button>
        </div>
      </form>
    {:else}
      <h1>单点登录授权</h1>
      {#if oauthLoading}
        <p role="status">正在核对应用注册信息与访问权限…</p>
      {:else if error}
        <p class="notice danger" role="alert">{error}</p>
        <div class="login-actions">
          <a class="button" href="#users">进入认证中心控制台</a>
        </div>
      {:else if oauthContext}
        <p>当前登录账号：<strong>{oauthContext.user.displayName}</strong> (<code>@{oauthContext.user.username}</code>)</p>
        {#if !oauthContext.allowed}
          <p class="notice danger" role="alert">
            当前账号未获授权访问应用「{oauthContext.app.name}」，请联系管理员在统一认证中心将该账号加入应用准入名单。
          </p>
          <div class="login-actions">
            <a class="button" href="#apps">返回认证中心</a>
            <button type="button" class="button" disabled={busy} onclick={switchAccount}>切换账号</button>
          </div>
        {:else}
          <p>即将使用你的统一认证账号登录 <strong>{oauthContext.app.name}</strong>。</p>
          <div class="login-actions">
            <button class="button primary" disabled={busy} onclick={approveOAuth}>授权并登录 {oauthContext.app.name}</button>
            <button type="button" class="button" disabled={busy} onclick={switchAccount}>切换账号</button>
          </div>
        {/if}
      {/if}
    {/if}
  </AuthShell>
{:else}
  <ConsoleShell {user} {slogan} {busy} route={parsed.route} onLogout={() => logout()}>
    {#snippet children(page)}
      {#if user.admin && page === 'users'}
        <Users currentUser={user} onExpired={expire} />
      {:else if user.admin && page === 'student-ids'}
        <StudentIdImport onExpired={expire} />
      {:else if user.admin && page === 'apps'}
        <Applications onExpired={expire} />
      {:else if user.admin && page === 'codes'}
        <RegistrationCodes onExpired={expire} />
      {:else if user.admin && page === 'reviews'}
        <RegistrationReview onExpired={expire} />
      {:else if user.admin && page === 'login-logs'}
        <LoginLogs onExpired={expire} />
      {:else if !user.admin && page === 'apps'}
        <section class="panel" aria-label="已授权访问的服务">
          {#each accessibleApps as app (app.id)}
            <div class="row service">
              <span class="service-icon"><Icon name="apps" size={22} /></span>
              <div class="row-content">
                <div class="row-title">
                  <h2>{app.name}</h2>
                  <code class="muted">{app.clientId}</code>
                </div>
                {#if app.description}<p class="muted">{app.description}</p>{/if}
              </div>
              {#if app.homepageUrl}
                <a class="button" href={app.homepageUrl} target="_blank" rel="noreferrer">打开应用 <Icon name="external" size={15} /></a>
              {/if}
            </div>
          {:else}
            <p class="empty">暂无可访问的应用，请联系管理员授权。</p>
          {/each}
        </section>
      {:else}
        {#if error}<p class="notice danger" role="alert">{error}</p>{/if}
        {#if feedback}<p class="notice success" role="status">{feedback}</p>{/if}
        {#if user.admin}
          <section class="panel setting">
            <div>
              <h2>认证中心标语</h2>
              <p class="muted">显示在登录页标题下方和控制台侧栏。</p>
            </div>
            <form class="form-stack" onsubmit={saveSlogan}>
              <label>
                当前标语
                <input bind:value={sloganInput} required maxlength="120" placeholder="请输入认证中心标语" />
              </label>
              <div><button type="submit" class="button primary" disabled={busy}>保存标语</button></div>
            </form>
          </section>
        {/if}
        <section class="panel setting">
          <div>
            <h2>修改登录密码</h2>
            <p class="muted">新密码至少 10 位，且同时包含字母和数字。</p>
          </div>
          <form class="form-stack" onsubmit={changePassword}>
            <PasswordInput label="当前密码" name="oldPassword" required autocomplete="current-password" />
            <PasswordInput label="新密码" name="newPassword" required minlength="10" maxlength="72" autocomplete="new-password" />
            <PasswordInput label="确认新密码" name="confirmPassword" required minlength="10" maxlength="72" autocomplete="new-password" />
            <div><button type="submit" class="button primary" disabled={busy}>更新密码</button></div>
          </form>
        </section>
      {/if}
    {/snippet}
  </ConsoleShell>
{/if}

<style>
  .setting {
    display: grid;
    grid-template-columns: minmax(200px, .85fr) minmax(0, 1fr);
    gap: 24px;
    padding: clamp(18px, 3vw, 36px);
  }
  .setting .form-stack { margin: 0; max-width: 440px; }
  .setting p, .service p { font-size: .92rem; margin-top: 5px; }
  .service-icon { display: grid; place-items: center; border-radius: 11px; width: 44px; height: 44px; color: var(--accent); background: var(--soft); }
  @container (max-width: 620px) {
    .setting { grid-template-columns: minmax(0, 1fr); gap: 16px; }
    .setting .form-stack { max-width: none; }
    .service .row-content { flex-basis: calc(100% - 64px); }
    .service .button { margin-left: 60px; }
  }
</style>
