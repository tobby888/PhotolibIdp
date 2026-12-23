<script>
  let { label = '正在加载…', compact = false, children } = $props()
</script>

<span class="mark" class:compact role="status" aria-label={children ? undefined : label}>
  <span class="quantum" aria-hidden="true">
    {#each Array(13) as _}
      <i></i>
    {/each}
  </span>
  {#if children}{@render children()}{/if}
</span>

<style>
  /* UI Ball LDRS 1.1.9 – Quantum (MIT, see /assets/ldrs-LICENSE.txt).
     Bundle the CSS locally because our CSP disallows inline shadow styles. */
  .mark {
    display: inline-flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    vertical-align: middle;
    gap: 14px;
    pointer-events: none;
  }
  .compact { flex-direction: row; gap: 9px; }
  .compact .quantum { --size: var(--loader-size, 20px); }

  .quantum {
    --size: var(--loader-size, 45px);
    --speed: 1.4s;
    color: var(--loader-color, #c65e39);
    position: relative;
    flex: none;
    width: var(--size);
    height: var(--size);
    animation: rotate calc(var(--speed) * 4) linear infinite;
  }
  .quantum i {
    position: absolute;
    inset: 0;
    display: grid;
    place-items: center;
  }
  i:nth-child(1)  { --delay: 0;   transform: rotate(8deg); }
  i:nth-child(2)  { --delay: -.4; transform: rotate(36deg); }
  i:nth-child(3)  { --delay: -.9; transform: rotate(72deg); }
  i:nth-child(4)  { --delay: -.5; transform: rotate(90deg); }
  i:nth-child(5)  { --delay: -.3; transform: rotate(144deg); }
  i:nth-child(6)  { --delay: -.2; transform: rotate(180deg); }
  i:nth-child(7)  { --delay: -.6; transform: rotate(216deg); }
  i:nth-child(8)  { --delay: -.7; transform: rotate(252deg); }
  i:nth-child(9)  { --delay: -.1; transform: rotate(300deg); }
  i:nth-child(10) { --delay: -.8; transform: rotate(324deg); }
  i:nth-child(11) { --delay: -1.2; transform: rotate(335deg); }
  i:nth-child(12) { --delay: -.5; transform: rotate(290deg); }
  i:nth-child(13) { --delay: -.2; transform: rotate(240deg); }
  i::before {
    content: "";
    position: absolute;
    width: 17.5%;
    height: 17.5%;
    border-radius: 50%;
    background: currentColor;
    animation: orbit var(--speed) linear calc(var(--delay) * var(--speed)) infinite;
  }

  @keyframes rotate {
    to { transform: rotate(1turn); }
  }
  /* The intermediate 5% stops in the original are linear interpolations. */
  @keyframes orbit {
    0%, 100% { transform: translateX(calc(var(--size) * .5)) scale(.73684); opacity: .65; }
    25% { transform: translateX(0) scale(.47368); opacity: .3; }
    50% { transform: translateX(calc(var(--size) * -.5)) scale(.73684); opacity: .65; }
    75% { transform: translateX(0) scale(1); opacity: 1; }
  }
  @media (prefers-reduced-motion: reduce) {
    .quantum, i::before { animation-play-state: paused; }
  }
</style>
