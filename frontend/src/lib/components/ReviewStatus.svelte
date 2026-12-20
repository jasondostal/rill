<script>
  import { api } from '#lib/api.js';
  import { count, date } from '#lib/explore/shared.js';
  import { coverageLabel } from '#lib/explore/dreams.js';

  let { refresh } = $props();
  let status = $state.raw(null);
  let failed = $state(false);
  let counter = 0;

  async function loadStatus() {
    const seq = ++counter;
    try {
      const response = await api.dreamStatus();
      if (counter === seq) {
        status = response;
        failed = false;
      }
    } catch {
      if (counter === seq) {
        status = null;
        failed = true;
      }
    }
  }

  $effect(() => {
    refresh;
    loadStatus();
    const interval = setInterval(() => {
      if (!document.hidden) loadStatus();
    }, 30000);
    return () => { clearInterval(interval); counter++; };
  });
</script>

<section class="review" aria-label="Background review">
  {#if failed}
    <span class="warn">Review status unavailable</span>
    <button onclick={loadStatus}>Retry</button>
  {:else if !status}
    <span role="status">Checking background review…</span>
  {:else}
    <strong class:warn={status.state === 'blocked'}>Background review · {status.state}</strong>
    {#if status.daily_cents}
      <span>All projects · {coverageLabel(status)} · {status.pending} queued · {status.local_only} local only</span>
    {/if}
    {#if status.conflicts}
      <a class="warn" href="/dreams?facet=conflicts">{count(status.conflicts,'unresolved conflict')}</a>
    {/if}
    {#if status.issue}
      <span class="warn">Review delayed by {status.issue}.{status.retry_at ? ' Retry after ' + date(status.retry_at,true) + '.' : ''}</span>
    {/if}
    <a class="more" href="/dreams?tab=reviews">Inspect reviews</a>
  {/if}
</section>

<style>
  .review { display:flex; align-items:center; flex-wrap:wrap; gap:.35rem 1rem; padding:.75rem 1rem; border:1px solid var(--border); border-radius:var(--radius); background:var(--surface); color:var(--text-dim); font-size:.8rem; margin:.9rem 0; }
  strong { color:var(--text); }
  .more { margin-left:auto; }
  a,button { display:inline-flex; align-items:center; color:var(--accent-hi); cursor:pointer; }
  a:hover,button:hover { text-decoration:underline; }
  .warn { color:var(--warning); }
  @media(max-width:768px), (pointer:coarse) { a,button { min-height:44px; } }
</style>
