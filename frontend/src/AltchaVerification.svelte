<script module>
  import 'altcha/external'
  import 'altcha/altcha.css'
  import 'altcha/i18n/zh-cn'
  import Pbkdf2Worker from 'altcha/workers/pbkdf2?worker'
  import { passwordRequest } from './passwordRequest.js'

  // Serve both the stylesheet and worker from this origin under the site's CSP.
  globalThis.$altcha.algorithms.set('PBKDF2/SHA-256', () => new Pbkdf2Worker())
  globalThis.$altcha.defaults.set({
    // Only the widget sees this URL. Send the purpose and fingerprints
    // together through the same encrypted client used for passwords.
    fetch: async url => {
      const purpose = new URL(url, location.origin).searchParams.get('purpose')
      const challenge = await passwordRequest('altcha', { purpose }, AbortSignal.timeout(15_000))
      return Response.json(challenge)
    },
    formatError: () => null, // Use the widget's translated error instead of network details.
    hideFooter: true,
    humanInteractionSignature: false,
    workers: Math.min(navigator.hardwareConcurrency || 2, 4),
  })
</script>

<script>
  import { onDestroy } from 'svelte'

  let { purpose, verified = $bindable(false) } = $props()
  let widget

  export function reset() {
    verified = false
    widget?.reset()
  }

  onDestroy(() => { verified = false })
</script>

<altcha-widget
  bind:this={widget}
  challenge={`/api/v1/auth/altcha-challenge?purpose=${purpose}`}
  language="zh-cn"
  onstatechange={event => { verified = event.detail.state === 'verified' }}
  onexpired={() => { verified = false }}
></altcha-widget>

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
