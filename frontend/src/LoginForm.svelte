<script>
  import { onMount } from 'svelte'
  import AltchaVerification from './AltchaVerification.svelte'
  import PasswordInput from './PasswordInput.svelte'
  import { passwordRequest } from './passwordRequest.js'

  let { busy, onSignIn } = $props()
  let verification = $state()
  let verified = $state(false)
  let required = $state(null)
  let ready = $derived(required === false || verified)

  onMount(async () => {
    try {
      const policy = await passwordRequest('policy', {}, AbortSignal.timeout(5000))
      required = policy?.required !== false
    } catch {
      required = true
    }
  })

  async function submit(event) {
    event.preventDefault()
    if (busy || !ready) return
    const data = Object.fromEntries(new FormData(event.currentTarget))
    try {
      await onSignIn(data)
    } finally {
      // A failed attempt consumes either the proof or the one-time exemption.
      required = true
      verification?.reset()
    }
  }
</script>

<form class="form-stack" onsubmit={submit}>
  <label>账号或邮箱 <input name="username" required autocomplete="username" placeholder="请输入登录账号或邮箱" /></label>
  <PasswordInput label="密码" name="password" required autocomplete="current-password" placeholder="请输入密码" />
  <div class="website" inert aria-hidden="true">
    <label>个人网站 <input type="text" name="website" tabindex="-1" autocomplete="off" /></label>
  </div>
  <div class="form-aux"><a href="#forgot-password">忘记密码？</a></div>
  {#if required === null}
    <span class="form-hint" role="status">正在检查登录环境…</span>
  {:else if required}
    <AltchaVerification purpose="login" bind:this={verification} bind:verified />
  {/if}
  <div class="login-actions">
    <button type="submit" class="button primary" disabled={busy || !ready}>登录</button>
    <a class="button" href="#register">有注册码？申请注册账号</a>
  </div>
  <p class="form-hint">为识别常用设备，浏览器会在本地根据设备型号、CPU、内存、显卡、屏幕和本站存储配额等可用信息生成设备指纹，仅加密传输浏览器和设备指纹摘要。登录日志记录时间、IP 及估算地点、浏览器指纹摘要、验证难度和登录结果。</p>
</form>

<style>
  .website {
    position: absolute;
    left: -10000px;
    width: 1px;
    height: 1px;
    overflow: hidden;
  }
</style>
