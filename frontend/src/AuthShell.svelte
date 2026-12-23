<script>
  import { tick } from 'svelte'
  import { prefersReducedMotion } from 'svelte/motion'
  import Butterfly from './Butterfly.svelte'
  import LoadingMark from './LoadingMark.svelte'

  let { children, transition } = $props()
  let formArea

  // Ease the height change between short and long forms while the loader is visible.
  $effect.pre(() => {
    if (transition !== 'content' || !formArea?.animate || prefersReducedMotion.current) return
    const before = formArea.offsetHeight
    let animation
    tick().then(() => {
      if (!formArea) return
      const after = formArea.offsetHeight
      if (before !== after) {
        animation = formArea.animate({ height: [before + 'px', after + 'px'] }, { duration: 300, easing: 'ease-out' })
      }
    })
    return () => animation?.cancel()
  })
</script>

<main class="page-content" inert={transition === 'full'}>
  <div class="sheet">
    <div class="illustration" aria-hidden="true"><Butterfly /></div>
    <div class="form-area" bind:this={formArea}>
      {#if transition === 'content'}
        <div class="loading"><LoadingMark /></div>
      {/if}
      <section class="page-content" inert={transition === 'content'}>
        {@render children()}
      </section>
    </div>
  </div>
</main>

<style>
  main {
    --ink: #22221f;
    --muted: #686963;
    --line: #e8e6df;
    --accent: #53663a;
    position: relative;
    isolation: isolate;
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    place-items: center;
    padding: clamp(16px, 4vh, 56px) 4vw;
    min-height: 100dvh;
    background: #faf9f5;
    color: var(--ink);
    font-family: "PingFang SC", "Microsoft YaHei", system-ui, sans-serif;
  }
  main::before {
    content: "";
    position: absolute;
    z-index: -1;
    inset: 0;
    background: url('./assets/autumn.webp') center / cover;
  }
  .sheet {
    display: grid;
    grid-template-columns: 48% minmax(0, 1fr);
    width: min(100%, 1080px);
    min-height: clamp(596px, min(61vw, 91dvh), 676px);
    padding: 18px;
    background: #fffefc;
    border-radius: 28px;
    box-shadow: 0 18px 56px #34271826, 0 2px 6px #3427180d;
    overflow-wrap: anywhere;
  }
  .illustration {
    position: relative;
    isolation: isolate;
    overflow: hidden;
    border-radius: 16px;
    background: #f4f5e9;
  }
  .illustration::before {
    content: "";
    position: absolute;
    inset: 0;
    z-index: -1;
    background: url('./assets/autumn.webp') center / cover;
    filter: grayscale(1);
    mix-blend-mode: multiply;
    opacity: .13;
  }
  .form-area {
    position: relative;
    width: min(342px, 84%);
    min-width: 0;
    margin: auto;
    padding: 36px 0;
  }
  .form-area:has(section[inert]) { overflow: clip; }
  .loading {
    position: absolute;
    inset: 0;
    max-height: 88dvh;
    display: grid;
    place-items: center;
  }
  section :global(h1) {
    font-family: Georgia, "Songti SC", "Noto Serif SC", SimSun, serif;
    font-size: clamp(1.8rem, 2.5vw, 2.2rem);
    font-weight: 650;
    letter-spacing: -.025em;
    line-height: 1.35;
    margin-bottom: 8px;
  }
  section > :global(p:not(.notice)) { color: var(--muted); margin-bottom: 22px; font-size: .94rem; }
  section :global(.form-stack) { gap: 18px; margin-top: 24px; grid-template-columns: minmax(0, 1fr); }
  section :global(.form-stack label:not(:where(altcha-widget *))),
  section :global(.field) { gap: 7px; }
  section :global(.form-stack input:not(:where(altcha-widget *))) {
    min-width: 0;
    min-height: 44px;
    padding-inline-start: 13px;
    border-color: #d6d5cd;
    background: #fff;
    color: var(--ink);
    font-size: 1rem;
  }
  section :global(.password-field input) { padding-right: 46px; }
  section :global(.password-toggle) { width: 36px; height: 36px; right: 4px; }
  section :global(.password-toggle:hover) { background: #f4f3ee; }
  section :global(input::placeholder) { color: #70716a; }
  section :global(input:focus:not(:where(altcha-widget *))) {
    outline: 2px solid #73895042;
    border-color: var(--accent);
  }
  section :global(:is(a, button, summary):focus-visible) { outline-color: var(--accent); }
  section :global(altcha-widget) {
    --altcha-border-color: #dadbd1;
    --altcha-color-base: #fafaf6;
    --altcha-color-primary: var(--accent);
    --altcha-checkbox-size: 20px;
    --altcha-padding: 12px;
    font-size: .92rem;
  }
  section :global(.button) {
    min-height: 44px;
    white-space: normal;
    color: var(--ink);
    border-color: #d6d5cd;
  }
  section :global(.button:hover:not(:disabled)) { background: #f4f3ee; border-color: #b0aea5; }
  section :global(.button.primary) {
    border-color: var(--ink);
    background: linear-gradient(#373832, #22231f);
    color: white;
    font-size: 1rem;
    box-shadow: 0 2px 4px #1818111a;
  }
  section :global(.button.primary:disabled) { opacity: .78; }
  section :global(.button.primary:hover:not(:disabled)) { background: #141413; border-color: #141413; }
  section :global(.login-actions > *) { flex: 1 0 auto; max-width: 100%; }

  @media (max-width: 760px) {
    main { padding: 14px; }
    .sheet { grid-template-columns: minmax(0, 1fr); width: min(100%, 460px); min-height: 0; padding: 10px; border-radius: 22px; }
    .illustration { height: clamp(100px, 18svh, 160px); border-radius: 14px; }
    .form-area { width: min(100% - 28px, 356px); padding: 26px 0 16px; }
    .loading { max-height: calc(100dvh - clamp(100px, 18svh, 160px) - 48px); }
    section :global(.form-stack) { gap: 15px; margin-top: 18px; }
    section :global(.form-stack input:not(:where(altcha-widget *))) { font-size: 16px; }
    section :global(.inline-field) { flex-wrap: wrap; }
    section :global(.inline-field input) { flex-basis: 120px; }
  }
</style>
