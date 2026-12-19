<script>
  import { api } from '#lib/api.js';
  import Findings from './Findings.svelte';
  import { untrack } from 'svelte';

  let { project, refresh, onChange } = $props();
  let status = $state(null);
  let failed = $state(false);
  let expanded = $state(false);
  let rows = $state(null);
  let error = $state('');
  let busy = $state(false);
  let counter = 0;
  let listCounter = 0;
  let listedProject;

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

  async function list() {
    const seq = ++listCounter;
    if (listedProject !== project) rows = null;
    listedProject = project;
    error = '';
    try {
      const result = await api.reviews(project);
      if (seq === listCounter) rows = result;
    } catch {
      if (seq === listCounter) error = 'Could not read reviews. Check your admin access and retry.';
    }
  }

  async function change(review) {
    busy = true;
    error = '';
    try {
      await api.setReviewHidden(review.id, !review.hidden);
      // Avoid showing a withdrawn interpretation during the next read.
      if (listedProject === project) await list();
      await onChange();
    } catch {
      error = 'Could not change review visibility. Refresh to check its current state.';
    } finally {
      busy = false;
    }
  }

  $effect(() => {
    // Keep capture and briefing usable even if the worker is unavailable.
    refresh;
    loadStatus();
    const interval = setInterval(() => {
      if (!document.hidden) loadStatus();
    }, 30000);
    return () => { clearInterval(interval); counter++; };
  });
  $effect(() => {
    project;
    refresh;
    if (expanded && status?.manage) untrack(list);
    else rows = null;
    return () => { listCounter++; };
  });
</script>

<div class="review" aria-label="Background review" role="region">
  {#if failed}
    <span class="warn">Review status unavailable</span>
    <button onclick={loadStatus}>Retry</button>
  {:else if !status}
    <span role="status">Checking background review…</span>
  {:else if status.state === 'manual'}
    <span>Manual review only. Configure a policy to enable background review.</span>
  {:else}
    <div class="bar">
      <b class:warn={status.state === 'blocked'} class:ok={status.state === 'ready'}>Background review · {status.state}</b>
      <span title="Across all scopes">{status.reviewed} reviewed · {status.pending} pending · {status.local_only} local only</span>
      {#if status.conflicts}<strong class="warn">{status.conflicts} unresolved {status.conflicts === 1 ? 'conflict' : 'conflicts'}</strong>{/if}
      {#if status.daily_cents}
        <span title="Today's spend includes outstanding reservations, reset at midnight UTC">${(status.spend.used / 1e6).toFixed(4)} / ${(status.daily_cents / 100).toFixed(2)} today</span>
      {/if}
      {#if status.manage}
        <button aria-expanded={expanded} onclick={() => expanded = !expanded}>{expanded ? 'Close reviews' : 'Inspect reviews'}</button>
      {/if}
    </div>
    {#if status.issue}
      <p class="warn">Review delayed by {status.issue}. Original notes are still available.
        {#if status.retry_at}Retry after {new Date(status.retry_at).toLocaleString()}.{/if}
      </p>
    {/if}
    {#if expanded && status.manage}
      <p>Reviews for {project || 'all projects'}. Hiding a review removes its interpretations and dependent summaries. Original notes stay searchable.</p>
      {#if status.last_published}<p>Last published {new Date(status.last_published).toLocaleString()} across all projects.</p>{/if}
      {#if error}
        <p class="warn">{error}</p>
        <button onclick={list}>Refresh reviews</button>
      {:else if !rows}
        <span role="status">Loading reviews…</span>
      {:else if !rows.length}
        <p>No current reviews in this scope. Check the policy and pending count after saving a note.</p>
      {:else}
        {#each rows as row (row.id)}
          <details class="review-row">
            <summary>
              <span>{row.project || 'Unscoped'} · {row.overview ? 'Handoff' : 'Review'} · {new Date(row.published_at).toLocaleString()}</span>
              {#if row.hidden}<b class="warn">Hidden</b>
              {:else if row.findings?.some(f => f.kind === 'conflict')}<b class="warn">Conflict</b>
              {:else}<span>{row.findings?.length || 0} findings</span>{/if}
            </summary>
            {#if row.findings?.length}<Findings rows={row.findings} />
            {:else if row.hidden}<p>Restore this review to make supported findings visible again.</p>
            {:else}<p>No active findings. Search the original notes for details.</p>{/if}
            <div class="bar">
              <span>{row.inputs} sources · {row.rejected} rejected · {row.replacements} superseded</span>
              <button disabled={busy} onclick={() => change(row)}>{row.hidden ? 'Restore review' : 'Hide review'}</button>
            </div>
          </details>
        {/each}
      {/if}
    {/if}
  {/if}
</div>

<style>
  .review { margin: .6rem 0 .9rem; padding: .6rem .8rem; background: var(--surface); border: 1px solid var(--border); border-radius: var(--radius); font-size: .78rem; color: var(--text-dim); }
  .bar { display: flex; gap: .4rem .9rem; flex-wrap: wrap; align-items: baseline; }
  button { padding: .2rem .4rem; color: var(--accent-hi); cursor: pointer; border: 1px solid var(--border-strong); border-radius: var(--radius-sm); background: var(--surface-2); }
  button:hover { background: var(--surface-3); }
  .bar button { margin-inline-start: auto; }
  .warn { color: var(--warning); }
  .ok { color: var(--success); }
  .review-row { border-top: 1px solid var(--border); padding: .5rem 0; overflow-wrap: anywhere; color: var(--text); }
  summary { cursor: pointer; }
  summary > * + * { margin-inline-start: .7rem; }
  .review-row[open] summary { color: var(--accent-hi); }
</style>
