<script>
  import ArrowUpRight from '@lucide/svelte/icons/arrow-up-right';
  import { api } from '#lib/api.js';
  import { memoryHref } from '#lib/memory.js';
  import { date, shortID, label } from './shared.js';

  let { id } = $props();
  let retry = $state(0);
  let request = $derived.by(() => {
    retry;
    return api.getMemory(id);
  });
</script>

<div class="original">
  {#await request}
    <span role="status">Loading original…</span>
  {:then row}
    <div>{row.project || 'Global'} · {label(row.kind)} · {date(row.created_at)}</div>
    <p>{row.memory || [row.summary, row.details].filter(Boolean).join('\n')}</p>
    <a href={memoryHref(id)}>Open original <span>{shortID(id)}</span> <ArrowUpRight size={14} /></a>
  {:catch}
    <span role="alert">Could not load the original. It may have been removed.</span>
    <button onclick={() => retry++}>Retry</button>
  {/await}
</div>

<style>
  .original { border-left: 2px solid var(--accent-line); padding-left: .8rem; font-size: .76rem; color: var(--text-dim); overflow-wrap: anywhere; }
  p { color: var(--text); font-size:.85rem; line-height: 1.55; white-space: pre-wrap; margin: .4rem 0; max-height: 17em; overflow: auto; }
  a, button { display: inline-flex; gap:.3rem; align-items: center; color: var(--accent-hi); cursor: pointer; min-height: 30px; }
  a:hover, button:hover { text-decoration: underline; }
  a span { color: var(--text-dim); font: .68rem var(--font-mono); }
  @media(max-width:768px), (pointer:coarse) { a, button { min-height: 44px; } }
</style>
