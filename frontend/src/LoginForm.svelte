<script>
  import { onMount } from 'svelte'
  import AltchaVerification from './AltchaVerification.svelte'
  import LoadingMark from './LoadingMark.svelte'
  import PasswordInput from './PasswordInput.svelte'
  import PendingButton from './PendingButton.svelte'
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
  <label>账号或邮箱 <input name="username" required autocomplete="username" placeholder="请输入账号或邮箱" /></label>
  <div class="password">
    <PasswordInput label="密码" name="password" required autocomplete="current-password" placeholder="请输入密码" />
    <a href="#forgot-password">忘记密码？</a>
  </div>
  <div class="website" inert aria-hidden="true">
    <label>个人网站 <input type="text" name="website" tabindex="-1" autocomplete="off" /></label>
  </div>
  {#if required === null}
    <span class="checking"><LoadingMark compact>正在检查登录环境…</LoadingMark></span>
  {:else if required}
    <AltchaVerification purpose="login" bind:this={verification} bind:verified />
  {/if}
  <PendingButton type="submit" class="button primary" pending={busy} disabled={!ready}>登录</PendingButton>
  <p class="register">有注册码？<a href="#register">申请注册账号</a></p>
</form>

<details>
  <summary>设备识别与登录日志说明</summary>
  <p>为识别常用设备，浏览器会在本地根据设备型号、CPU、内存、显卡、屏幕和本站存储配额等可用信息生成设备指纹，仅加密传输浏览器和设备指纹摘要。登录日志记录时间、IP 及估算地点、浏览器指纹摘要、验证难度和登录结果。</p>
</details>

<style>
  .password { position: relative; }
  .password a { position: absolute; top: 0; right: 0; font-size: .86rem; }
  a { text-decoration: none; }
  a:hover { text-decoration: underline; }
  .checking { line-height: 48px; font-size: .9rem; color: var(--muted); }
  .register { text-align: center; font-size: .92rem; color: var(--muted); }
  .register a { margin-left: 4px; font-weight: 600; }
  details {
    margin-top: 22px;
    padding-top: 16px;
    border-top: 1px solid var(--line);
    font-size: .82rem;
    color: var(--muted);
  }
  summary { width: fit-content; margin: auto; }
  summary:hover { color: var(--ink); }
  details p { margin-top: 10px; line-height: 1.75; }

  .website {
    position: absolute;
    left: -10000px;
    width: 1px;
    height: 1px;
    overflow: hidden;
  }
</style>
