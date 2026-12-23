<script>
  import AltchaVerification from './AltchaVerification.svelte'
  import PendingButton from './PendingButton.svelte'
  import { passwordRequest } from './passwordRequest.js'

  let { mailEnabled = true } = $props()

  let busy = $state(false)
  let error = $state('')
  let sentMessage = $state('')
  let verification = $state()
  let verified = $state(false)

  async function submit(event) {
    event.preventDefault()
    if (busy || !verified) return
    const data = Object.fromEntries(new FormData(event.currentTarget))
    busy = true
    error = ''
    try {
      const res = await passwordRequest('requestReset', data)
      sentMessage = res.message
    } catch (err) {
      error = err.message
      verification?.reset()
    } finally {
      busy = false
    }
  }
</script>

<h1>找回登录密码</h1>
{#if !mailEnabled}
  <p class="notice danger" role="alert">认证中心尚未接入邮件服务，无法通过邮箱找回密码。请联系管理员为你重置密码（管理员将发放一次性临时密码）。</p>
  <div class="login-actions"><a class="button" href="#login">返回登录</a></div>
{:else if sentMessage}
  <p class="notice success" role="status">{sentMessage}</p>
  <p class="form-hint">没收到邮件？请检查垃圾邮件箱，或稍等一分钟后重新申请。账号未绑定邮箱时请联系管理员重置密码。</p>
  <div class="login-actions">
    <a class="button primary" href="#login">返回登录</a>
    <button type="button" class="button" onclick={() => sentMessage = ''}>重新申请</button>
  </div>
{:else}
  <p>输入你的登录账号或邮箱，我们会向该账号绑定的邮箱发送重置密码链接。</p>
  {#if error}<p class="notice danger" role="alert">{error}</p>{/if}
  <form class="form-stack" onsubmit={submit}>
    <label>账号或邮箱 <input name="identifier" required maxlength="255" autocomplete="username" placeholder="请输入登录账号或邮箱" /></label>
    <AltchaVerification purpose="reset-request" bind:this={verification} bind:verified />
    <div class="login-actions">
      <PendingButton type="submit" class="button primary" pending={busy} disabled={!verified}>发送重置链接</PendingButton>
      <a class="button" href="#login">返回登录</a>
    </div>
  </form>
{/if}
