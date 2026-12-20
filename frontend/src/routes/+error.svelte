<script>
  import { page } from '$app/state';
  import Refresh from '@lucide/svelte/icons/refresh-cw';
</script>

<svelte:head><title>View unavailable — Rill</title></svelte:head>
<section role="alert">
  <h1>{page.status === 404 ? 'View not found' : 'This view couldn’t open'}</h1>
  {#if page.status === 404}
    <p>Check the address or choose a view from the menu.</p>
  {:else}
    <p>Reload to get the current app and retry this address. If it keeps failing, check the connection to Rill.</p>
    <button onclick={() => window.location.reload()}><Refresh size={15}/> Reload view</button>
  {/if}
  <a href="/" data-sveltekit-reload>Open dashboard</a>
</section>

<style>
  section { display:grid; place-content:center; justify-items:center; min-height:52vh; text-align:center; }
  h1 { font-size:1.25rem; font-weight:600; color:var(--text); }
  p { max-width:44ch; font-size:.9rem; color:var(--text-dim); margin:.7rem 0 1rem; }
  button,a { display:inline-flex; align-items:center; gap:.5rem; min-height:44px; padding:0 1rem; color:var(--accent-hi); font-size:.85rem; }
  button { background:var(--accent-bg); border:1px solid var(--accent-line); border-radius:var(--radius); cursor:pointer; }
</style>
