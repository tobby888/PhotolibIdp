<script>
  import { onMount } from 'svelte'
  import PasswordInput from './PasswordInput.svelte'
  import { api } from './api.js'

  let { token = '', onCompleted = () => {} } = $props()

  let loading = $state(true)
  let account = $state(null)
  let busy = $state(false)
  let error = $state('')
  let done = $state('')

  onMount(async () => {
    if (!token) {
      error = '重置链接无效或已过期，请重新申请找回密码'
      loading = false
      return
    }
    try {
      account = await api('/api/v1/public/password-resets/inspect', { method: 'POST', body: { token } })
    } catch (err) {
      error = err.message
    } finally {
      loading = false
    }
  })

  async function submit(event) {
    event.preventDefault()
    if (busy) return
    const data = Object.fromEntries(new FormData(event.currentTarget))
    error = ''
    if (data.newPassword !== data.confirmPassword) {
      error = '两次输入的新密码不一致'
      return
    }
    busy = true
    try {
      const res = await api('/api/v1/public/password-resets/confirm', {
        method: 'POST',
        body: { token, newPassword: data.newPassword, confirmPassword: data.confirmPassword },
      })
      done = res.username
      onCompleted()
    } catch (err) {
      error = err.message
      if (err.code === 'INVALID_RESET_TOKEN') account = null
    } finally {
      busy = false
    }
  }
</script>

<h1>重置登录密码</h1>
{#if loading}
  <p role="status">正在核对重置链接…</p>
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
    <div class="login-actions">
      <button type="submit" class="button primary" disabled={busy}>{busy ? '保存中…' : '保存新密码'}</button>
      <a class="button" href="#login">取消</a>
    </div>
  </form>
{/if}
