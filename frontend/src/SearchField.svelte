<script>
  import Icon from './Icon.svelte'
  import LoadingMark from './LoadingMark.svelte'

  let { value = $bindable(''), placeholder, onSearch, loading, searching = false } = $props()
  let input

  function search(event) {
    event.preventDefault()
    if (!loading) onSearch()
  }

  function clear() {
    value = ''
    input.focus()
    onSearch()
  }
</script>

<form role="search" onsubmit={search}>
  <button type="submit" aria-label="查询" title="查询" disabled={loading} aria-busy={searching}>
    {#if searching}<LoadingMark compact label="正在查询…" />{:else}<Icon name="search" />{/if}
  </button>
  <input bind:this={input} bind:value {placeholder} aria-label={placeholder} enterkeyhint="search" />
  {#if value}
    <button type="button" onclick={clear} aria-label="清空搜索" disabled={loading}><Icon name="close" size={16} /></button>
  {/if}
</form>

<style>
  form {
    display: flex;
    align-items: center;
    width: 310px;
    max-width: 100%;
    min-width: 0;
    min-height: 40px;
    border: 1px solid var(--control-line);
    border-radius: 9px;
    background: var(--surface);
  }
  form:focus-within { border-color: var(--accent); box-shadow: 0 0 0 3px var(--focus); }
  input { flex: 1; min-width: 0; padding: 7px 6px 7px 0; outline: none; font: inherit; font-size: .92rem; color: inherit; background: transparent; border: 0; }
  button { display: grid; place-items: center; width: 36px; height: 34px; padding: 0; border: none; border-radius: 7px; color: var(--muted); background: transparent; }
  button:hover { color: var(--ink); }
  @media (max-width: 640px) {
    form { width: 100%; }
    input { font-size: 16px; }
  }
</style>
