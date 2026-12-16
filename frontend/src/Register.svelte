<script>
  import { onDestroy } from 'svelte'
  import PasswordInput from './PasswordInput.svelte'
  import { api } from './api.js'

  let { mailEnabled = true } = $props()

  let regCode = $state('')
  let email = $state('')
  let emailCode = $state('')
  let codeSentTo = $state('')
  let verifiedEmail = $state('')
  let emailToken = $state('')
  let cooldown = $state(0)
  let sending = $state(false)
  let verifying = $state(false)
  let busy = $state(false)
  let error = $state('')
  let info = $state('')
  let submitted = $state(null)
  let timer = null

  const normalizeEmail = value => value.trim().toLowerCase()
  let verified = $derived(emailToken !== '' && verifiedEmail === normalizeEmail(email))
  let codeSent = $derived(codeSentTo !== '' && codeSentTo === normalizeEmail(email))

  function startCooldown(seconds) {
    clearInterval(timer)
    cooldown = seconds
    timer = setInterval(() => {
      cooldown -= 1
      if (cooldown <= 0) clearInterval(timer)
    }, 1000)
  }

  onDestroy(() => clearInterval(timer))

  async function sendCode() {
    if (sending || cooldown > 0) return
    error = ''
    info = ''
    if (!regCode.trim()) {
      error = '请先填写注册码'
      return
    }
    if (!email.trim()) {
      error = '请先填写邮箱'
      return
    }
    sending = true
    try {
      const res = await api('/api/v1/public/registrations/email-code', {
        method: 'POST',
        body: { code: regCode, email },
      })
      codeSentTo = res.email
      emailToken = ''
      emailCode = ''
      info = `验证码已发送至 ${res.email}，${Math.round(res.expiresIn / 60)} 分钟内有效。没收到请检查垃圾邮件箱。`
      startCooldown(res.resendAfter || 60)
    } catch (err) {
      error = err.message
      const wait = /(\d+)\s*秒/.exec(err.message)
      if (err.status === 429 && wait) startCooldown(Number(wait[1]))
    } finally {
      sending = false
    }
  }

  async function verifyCode() {
    if (verifying) return
    error = ''
    info = ''
    verifying = true
    try {
      const res = await api('/api/v1/public/registrations/email-code/verify', {
        method: 'POST',
        body: { email, code: emailCode },
      })
      verifiedEmail = res.email
      emailToken = res.emailToken
    } catch (err) {
      error = err.message
    } finally {
      verifying = false
    }
  }

  async function submit(event) {
    event.preventDefault()
    if (busy) return
    const form = event.currentTarget
    const data = Object.fromEntries(new FormData(form))
    error = ''
    info = ''
    if (!verified) {
      error = '请先完成邮箱验证'
      return
    }
    if (data.password !== data.confirmPassword) {
      error = '两次输入的密码不一致'
      return
    }
    busy = true
    try {
      submitted = await api('/api/v1/public/registrations', {
        method: 'POST',
        body: {
          code: regCode,
          username: data.username,
          displayName: data.displayName,
          email,
          password: data.password,
          confirmPassword: data.confirmPassword,
          emailToken,
        },
      })
      form.reset()
      regCode = email = emailCode = codeSentTo = verifiedEmail = emailToken = ''
    } catch (err) {
      error = err.message
      if (err.code === 'EMAIL_NOT_VERIFIED') emailToken = ''
    } finally {
      busy = false
    }
  }
</script>

<h1>使用注册码注册账号</h1>
{#if submitted}
  <p class="notice success" role="status">
    {submitted.displayName}，你的账号 <code>@{submitted.username}</code> 注册申请已提交，正在等待管理员审核。审核通过后即可使用该账号登录。
  </p>
  <div class="login-actions">
    <a class="button primary" href="#login" onclick={() => submitted = null}>返回登录</a>
  </div>
{:else if !mailEnabled}
  <p class="notice danger" role="alert">认证中心尚未接入邮件服务，暂时无法完成邮箱验证与注册，请联系管理员。</p>
  <div class="login-actions"><a class="button" href="#login">返回登录</a></div>
{:else}
  <p>注册码由管理员发放。需先验证邮箱，提交申请后经管理员审核通过方可登录。</p>
  {#if error}<p class="notice danger" role="alert">{error}</p>{/if}
  {#if info}<p class="notice" role="status">{info}</p>{/if}
  <form class="form-stack" onsubmit={submit}>
    <label>注册码 <input name="code" bind:value={regCode} required placeholder="16 位注册码（支持带连字符）" autocomplete="off" /></label>
    <div class="field">
      <label for="register-email">邮箱</label>
      <div class="inline-field">
        <input id="register-email" name="email" type="email" bind:value={email} required maxlength="255" placeholder="name@example.com" autocomplete="email" />
        {#if verified}
          <span class="status succeeded verified-badge">✓ 已验证</span>
        {:else}
          <button type="button" class="button" disabled={sending || cooldown > 0} onclick={sendCode}>
            {sending ? '发送中…' : cooldown > 0 ? `${cooldown} 秒后重发` : codeSent ? '重新发送' : '发送验证码'}
          </button>
        {/if}
      </div>
    </div>
    {#if codeSent && !verified}
      <div class="field">
        <label for="register-email-code">邮箱验证码</label>
        <div class="inline-field">
          <input id="register-email-code" bind:value={emailCode} inputmode="numeric" maxlength="6" placeholder="6 位数字验证码" autocomplete="one-time-code" />
          <button type="button" class="button" disabled={verifying || emailCode.trim().length < 6} onclick={verifyCode}>
            {verifying ? '验证中…' : '验证'}
          </button>
        </div>
      </div>
    {/if}
    <label>
      登录账号
      <input name="username" required pattern="[A-Za-z0-9_.-]{3,64}" placeholder="3-64 位字母、数字或 ._-" autocomplete="username" />
    </label>
    <label>真实姓名 <input name="displayName" required maxlength="50" placeholder="请如实填写真实姓名，用于管理员审核" autocomplete="name" /></label>
    <PasswordInput label="密码" name="password" required minlength="10" maxlength="72" placeholder="至少 10 位，同时包含字母和数字" autocomplete="new-password" />
    <PasswordInput label="确认密码" name="confirmPassword" required minlength="10" maxlength="72" placeholder="再次输入密码" autocomplete="new-password" />
    {#if !verified}<p class="form-hint">完成邮箱验证后才能提交注册申请。</p>{/if}
    <div class="login-actions">
      <button type="submit" class="button primary" disabled={busy || !verified}>提交注册申请</button>
      <a class="button" href="#login">已有账号，返回登录</a>
    </div>
  </form>
{/if}
