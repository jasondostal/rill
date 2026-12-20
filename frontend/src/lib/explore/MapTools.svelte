<script>
  import Scan from '@lucide/svelte/icons/scan';
  import Plus from '@lucide/svelte/icons/plus';
  import Minus from '@lucide/svelte/icons/minus';
  let { control, scale } = $props();
</script>

<div class="map-tools" role="group" aria-label="Zoom controls">
  <button aria-label="Zoom out" title="Zoom out" disabled={scale <= .5} onclick={() => control?.change(1/1.3)}><Minus size={16} /></button>
  <button aria-label="Fit graph" title="Reset zoom and position" onclick={() => control?.change(1)}>
    {#if Math.abs(scale - 1) < .001}<Scan size={16} />{:else}<span>{Math.round(scale*100)}%</span>{/if}
  </button>
  <button aria-label="Zoom in" title="Zoom in" disabled={scale >= 10} onclick={() => control?.change(1.3)}><Plus size={16} /></button>
</div>

<style>
  .map-tools { display: flex; background: var(--surface); color: var(--text-dim); border-radius: var(--radius); border: 1px solid var(--border-strong); box-shadow: 0 2px 6px color-mix(in oklab, var(--bg) 40%,transparent); }
  button { min-width: 34px; padding: 0 .3rem; height: 34px; border-radius: var(--radius); display: grid; place-content: center; cursor: pointer; }
  button:hover { color: var(--accent-hi); background: var(--accent-bg); }
  button:disabled { opacity: .45; cursor: default; }
  span { font: .68rem var(--font-mono); }
  @media(max-width:768px), (pointer:coarse) { button { min-width: 44px; height: 44px; } }
</style>
