<script module>
  import 'altcha/external'
  import 'altcha/altcha.css'
  import 'altcha/i18n/zh-cn'
  import Pbkdf2Worker from 'altcha/workers/pbkdf2?worker'
  import { passwordFetchOptions } from './passwordRequest.js'

  // Serve both the stylesheet and worker from this origin under the site's CSP.
  globalThis.$altcha.algorithms.set('PBKDF2/SHA-256', () => new Pbkdf2Worker())
  globalThis.$altcha.defaults.set({
    fetch: url => fetch(url, {
      ...passwordFetchOptions,
      method: 'POST',
      signal: AbortSignal.timeout(15_000),
    }),
    formatError: () => null, // Use the widget's translated error instead of network details.
    hideFooter: true,
    humanInteractionSignature: false,
    workers: Math.min(navigator.hardwareConcurrency || 2, 4),
  })
</script>

<script>
  import PasswordInput from './PasswordInput.svelte'

  let { busy, onSignIn } = $props()
  let widget
  let verified = $state(false)

  async function submit(event) {
    event.preventDefault()
    if (busy || !verified) return
    const data = Object.fromEntries(new FormData(event.currentTarget))
    try {
      if (data.altcha) await onSignIn(data)
    } finally {
      // A failed password attempt also consumes the proof.
      widget?.reset()
    }
  }
</script>

<form class="form-stack" onsubmit={submit}>
  <label>账号或邮箱 <input name="username" required autocomplete="username" placeholder="请输入登录账号或邮箱" /></label>
  <PasswordInput label="密码" name="password" required autocomplete="current-password" placeholder="请输入密码" />
  <div class="form-aux"><a href="#forgot-password">忘记密码？</a></div>
  <altcha-widget
    bind:this={widget}
    challenge="/api/v1/auth/altcha-challenge"
    language="zh-cn"
    onstatechange={event => { verified = event.detail.state === 'verified' }}
  ></altcha-widget>
  <div class="login-actions">
    <button type="submit" class="button primary" disabled={busy || !verified}>登录</button>
    <a class="button" href="#register">有注册码？申请注册账号</a>
  </div>
</form>

<style>
  altcha-widget {
    --altcha-max-width: 100%;
    --altcha-border-color: #cbd1de;
    --altcha-border-radius: 8px;
    --altcha-color-base: white;
    --altcha-color-base-content: var(--ink);
    --altcha-color-success: #1e6440;
    --altcha-checkbox-border-color: var(--muted);
    --altcha-checkbox-outline-color: var(--accent);
  }
</style>
