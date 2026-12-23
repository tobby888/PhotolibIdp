<script>
  import LoadingMark from './LoadingMark.svelte'

  let { pending, disabled = false, children, ...props } = $props()
</script>

<button {...props} disabled={disabled || pending} aria-busy={pending}>
  <span class:pending>{@render children()}</span>
  {#if pending}
    <span class="indicator" aria-hidden="true"><LoadingMark compact /></span>
  {/if}
</button>

<style>
  button { position: relative; }
  button[aria-busy="true"]:disabled { opacity: 1; }
  /* Keep the button's size and accessible name while the label is covered. */
  .pending { opacity: 0; }
  .indicator {
    position: absolute;
    inset: 0;
    display: grid;
    place-items: center;
  }
  .primary .indicator, .destructive .indicator { --loader-color: currentColor; }
</style>
