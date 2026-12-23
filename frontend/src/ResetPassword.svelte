<script>
  import { onMount } from 'svelte'
  import AltchaVerification from './AltchaVerification.svelte'
  import LoadingMark from './LoadingMark.svelte'
  import PasswordInput from './PasswordInput.svelte'
  import PendingButton from './PendingButton.svelte'
  import { passwordRequest } from './passwordRequest.js'

  let { token = '', onCompleted = () => {} } = $props()

  let loading = $state(true)
  let account = $state(null)
  let busy = $state(false)
  let error = $state('')
  let done = $state('')
  let verification = $state()
  let verified = $state(false)

  onMount(async () => {
    if (!token) {
      error = '重置链接无效或已过期，请重新申请找回密码'
      loading = false
      return
    }
    try {
      account = await passwordRequest('inspectReset', { token })
    } catch (err) {
      error = err.message
    } finally {
      loading = false
    }
  })

  async function submit(event) {
    event.preventDefault()
    if (busy || !verified) return
    const data = Object.fromEntries(new FormData(event.currentTarget))
    error = ''
    if (data.newPassword !== data.confirmPassword) {
      error = '两次输入的新密码不一致'
      return
    }
    busy = true
    try {
      const res = await passwordRequest('reset', { ...data, token })
      done = res.username
      onCompleted()
    } catch (err) {
      error = err.message
      verification?.reset()
      if (err.code === 'INVALID_RESET_TOKEN') account = null
    } finally {
      busy = false
    }
  }
</script>

<h1>重置登录密码</h1>
{#if loading}
  <p><LoadingMark compact>正在核对重置链接…</LoadingMark></p>
{:else if done}
  <p class="notice success" role="status">账号 <code>@{done}</code> 的密码已重置。出于安全考虑，该账号在所有设备和应用上的登录状态均已失效，请使用新密码重新登录。</p>
  <div class="login-actions"><a class="button primary" href="#login">前往登录</a></div>
{:else if !account}
  <p class="notice danger" role="alert">{error || '重置链接无效或已过期，请重新申请找回密码'}</p>
  <div class="login-actions">
    <a class="button primary" href="#forgot-password">重新申请</a>
    <a class="button" href="#login">返回登录</a>
  </div>
{:else}
  <p>正在为 <strong>{account.displayName}</strong>（<code>@{account.username}</code>）设置新密码。新密码至少 10 位，且同时包含字母和数字。</p>
  {#if error}<p class="notice danger" role="alert">{error}</p>{/if}
  <form class="form-stack" onsubmit={submit}>
    <input type="text" name="username" value={account.username} autocomplete="username" hidden readonly />
    <PasswordInput label="新密码" name="newPassword" required minlength="10" maxlength="72" placeholder="至少 10 位，包含字母和数字" autocomplete="new-password" />
    <PasswordInput label="确认新密码" name="confirmPassword" required minlength="10" maxlength="72" placeholder="再次输入新密码" autocomplete="new-password" />
    <AltchaVerification purpose="reset" bind:this={verification} bind:verified />
    <div class="login-actions">
      <PendingButton type="submit" class="button primary" pending={busy} disabled={!verified}>保存新密码</PendingButton>
      <a class="button" href="#login">取消</a>
    </div>
  </form>
{/if}
