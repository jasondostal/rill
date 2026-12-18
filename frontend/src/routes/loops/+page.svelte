<script>
  // Loops: the "don't let me forget" list. Every open loop in one place, with
  // the three things you do to one: close it (saying how it ended), snooze it
  // to a date, or open the memory behind it. Not a task tracker: no status, no
  // assignee, no priority.
  import { onMount } from 'svelte';
  import { api } from '$lib/api.js';
  import PageHeader from '$lib/PageHeader.svelte';
  import ProjectChip from '$lib/components/ProjectChip.svelte';
  import { toast } from 'svelte-sonner';
  import Check from '@lucide/svelte/icons/check';
  import Clock from '@lucide/svelte/icons/clock';
  import Plus from '@lucide/svelte/icons/plus';
  import RotateCw from '@lucide/svelte/icons/rotate-cw';

  let loops = $state([]);
  let loading = $state(true);
  let error = $state('');
  let busy = $state({});       // memory id -> true while a request is in flight
  let closing = $state(null);  // memory id whose close box is open
  let outcome = $state('');
  let snoozing = $state(null); // memory id whose snooze box is open
  let snoozeDate = $state('');
  let newText = $state('');
  let newDue = $state('');
  let adding = $state(false);
  // Opening is separate from capture. Retry only the state change if it fails.
  let capturedID = $state('');

  async function load() {
    loading = true;
    error = '';
    try {
      const r = await api.listMemories({ open: true, limit: 500 });
      loops = r.memories || [];
    } catch (e) {
      error = e.message || 'Failed to load loops';
    }
    loading = false;
  }
  onMount(load);

  const now = () => Date.now();
  const dueTime = (m) => (m.due_at ? new Date(m.due_at).getTime() : null);
  const openedTime = (m) => new Date(m.opened_at || m.created_at).getTime();

  let due = $derived(loops.filter((m) => dueTime(m) !== null && dueTime(m) <= now())
    .sort((a, b) => dueTime(a) - dueTime(b)));
  let undated = $derived(loops.filter((m) => dueTime(m) === null)
    .sort((a, b) => openedTime(b) - openedTime(a)));
  let snoozed = $derived(loops.filter((m) => dueTime(m) !== null && dueTime(m) > now())
    .sort((a, b) => dueTime(a) - dueTime(b)));

  function shortID(id) { return (id || '').replace(/^memory:`?/, '').replace(/`?$/, ''); }
  function detailHref(m) { return `/memories/${encodeURIComponent(shortID(m.id))}`; }
  function day(iso) { return iso ? new Date(iso).toISOString().slice(0, 10) : ''; }
  function age(m) {
    const days = Math.floor((now() - openedTime(m)) / 86400000);
    if (days < 1) return 'today';
    if (days === 1) return '1 day';
    if (days < 60) return `${days} days`;
    return `${Math.floor(days / 30)} months`;
  }
  function plusDays(n) {
    const d = new Date(now() + n * 86400000);
    return d.toISOString().slice(0, 10);
  }

  async function patch(m, body, doneMsg) {
    busy = { ...busy, [m.id]: true };
    try {
      const updated = await api.editMemory(m.id, body);
      if (updated.open) {
        loops = loops.map((x) => (x.id === m.id ? updated : x));
      } else {
        loops = loops.filter((x) => x.id !== m.id);
      }
      if (doneMsg) toast.success(doneMsg, body.open === false || body.outcome ? {
        action: { label: 'Undo', onClick: () => reopen(m) },
      } : undefined);
    } catch (e) {
      toast.error('That did not save', { description: e?.message || '' });
    }
    busy = { ...busy, [m.id]: false };
  }

  async function reopen(m) {
    try {
      const updated = await api.editMemory(m.id, { open: true, outcome: '' });
      loops = [...loops, updated];
    } catch (e) {
      toast.error('Could not reopen', { description: e?.message || '' });
    }
  }

  function startClose(m) { closing = m.id; snoozing = null; outcome = ''; }
  async function confirmClose(m) {
    const text = outcome.trim();
    closing = null;
    await patch(m, text ? { outcome: text } : { open: false }, 'Closed');
  }
  function startSnooze(m) { snoozing = m.id; closing = null; snoozeDate = plusDays(7); }
  async function snooze(m, date) {
    snoozing = null;
    await patch(m, { due: date }, `Snoozed until ${date}`);
  }
  async function clearDue(m) {
    snoozing = null;
    await patch(m, { due: '' }, 'Due date removed');
  }

  async function add() {
    const text = newText.trim();
    if (!text || adding) return;
    adding = true;
    try {
      if (!capturedID) capturedID = (await api.remember(newText)).memory_id;
      await api.editMemory(capturedID, { open: true, due: newDue || undefined });
      capturedID = '';
      newText = '';
      newDue = '';
      await load();
    } catch (e) {
      toast.error(capturedID ? 'Note saved. Retry to open the loop.' : 'Could not add', { description: e?.message || '' });
    }
    adding = false;
  }
</script>

<svelte:head>
  <title>Loops — Rill</title>
</svelte:head>

<PageHeader section="loops" title="Loops">
  <span class="muted-small mono">{loops.length} open{due.length ? ` · ${due.length} due` : ''}{snoozed.length ? ` · ${snoozed.length} snoozed` : ''}</span>
  <button class="icon-btn" onclick={load} disabled={loading} title="Refresh"><RotateCw size={14} /></button>
</PageHeader>

<p class="lede">Things not to forget. Close one when it's done, snooze it to a date, or leave it. Agents see what's due, then the newest few, when they start a session.</p>

<form class="add" onsubmit={(e) => { e.preventDefault(); add(); }}>
  <input class="add-text" disabled={adding || !!capturedID} bind:value={newText} placeholder="Don't let me forget…" aria-label="New loop" />
  <input class="add-due mono" type="date" bind:value={newDue} disabled={adding} aria-label="Due date (optional)" title="Due date (optional)" />
  <button class="btn primary" type="submit" disabled={adding || !newText.trim()}><Plus size={14} /> {capturedID ? 'Retry' : 'Add'}</button>
  {#if capturedID && !adding}
    <button class="btn" type="button" onclick={() => { capturedID = ''; newText = ''; newDue = ''; }}>Keep as note</button>
  {/if}
</form>

{#snippet row(m, mode)}
  <div class="loop" class:is-due={mode === 'due'}>
    <div class="l-main">
      <a class="l-text" href={detailHref(m)}>{m.memory ?? m.summary}</a>
      <div class="l-meta mono">
        {#if mode === 'due'}<span class="tag due">due {day(m.due_at)}</span>{/if}
        {#if mode === 'snoozed'}<span class="tag">until {day(m.due_at)}</span>{/if}
        <ProjectChip name={m.project} />
        <span>open {age(m)}</span>
        <span>{m.author}</span>
      </div>
      {#if closing === m.id}
        <form class="inline" onsubmit={(e) => { e.preventDefault(); confirmClose(m); }}>
          <!-- svelte-ignore a11y_autofocus -->
          <input bind:value={outcome} placeholder="How did it end? (optional, one line)" autofocus aria-label="Outcome" />
          <button class="btn primary" type="submit">Close it</button>
          <button class="btn" type="button" onclick={() => (closing = null)}>Cancel</button>
        </form>
      {/if}
      {#if snoozing === m.id}
        <div class="inline">
          <button class="btn" onclick={() => snooze(m, plusDays(1))}>Tomorrow</button>
          <button class="btn" onclick={() => snooze(m, plusDays(7))}>1 week</button>
          <button class="btn" onclick={() => snooze(m, plusDays(30))}>1 month</button>
          <input class="mono" type="date" bind:value={snoozeDate} aria-label="Snooze until" />
          <button class="btn primary" onclick={() => snooze(m, snoozeDate)} disabled={!snoozeDate}>Set</button>
          {#if m.due_at}<button class="btn" onclick={() => clearDue(m)}>No date</button>{/if}
          <button class="btn" onclick={() => (snoozing = null)}>Cancel</button>
        </div>
      {/if}
    </div>
    <div class="l-actions">
      <button class="btn" onclick={() => startClose(m)} disabled={busy[m.id]} title="Close this loop"><Check size={14} /> Close</button>
      <button class="btn" onclick={() => startSnooze(m)} disabled={busy[m.id]} title="Hide until a date"><Clock size={14} /> Snooze</button>
    </div>
  </div>
{/snippet}

{#if loading}
  <div class="state"><div class="spinner"></div><p>Loading loops…</p></div>
{:else if error}
  <div class="state error"><h2>Failed to load</h2><p class="mono">{error}</p><button class="btn" onclick={load}>Try again</button></div>
{:else if loops.length === 0}
  <div class="state"><h2>Nothing open</h2><p>Add something above, or ask an agent to open a follow-up on a note.</p></div>
{:else}
  {#if due.length}
    <h2 class="sec mono">Due <span>{due.length}</span></h2>
    <div class="list">{#each due as m (m.id)}{@render row(m, 'due')}{/each}</div>
  {/if}
  {#if undated.length}
    <h2 class="sec mono">Open <span>{undated.length}</span></h2>
    <div class="list">{#each undated as m (m.id)}{@render row(m, 'open')}{/each}</div>
  {/if}
  {#if snoozed.length}
    <h2 class="sec mono">Snoozed <span>{snoozed.length}</span></h2>
    <div class="list">{#each snoozed as m (m.id)}{@render row(m, 'snoozed')}{/each}</div>
  {/if}
{/if}

<style>
  .mono { font-family: var(--font-mono); }
  .muted-small { color: var(--text-faint); font-size: 0.75rem; }
  .lede { color: var(--text-dim); font-size: 13px; margin: 0 0 14px; max-width: 70ch; }

  .add { display: flex; gap: 8px; margin-bottom: 18px; flex-wrap: wrap; }
  .add-text { flex: 1 1 280px; }
  input {
    background: var(--surface); color: var(--text); border: 1px solid var(--border);
    border-radius: var(--radius-sm); padding: 7px 10px; font-size: 13.5px; min-width: 0;
  }
  input:focus { outline: none; border-color: var(--accent); }
  input[type='date'] { font-size: 12px; color-scheme: light dark; }

  .btn, .icon-btn {
    display: inline-flex; align-items: center; gap: 5px; white-space: nowrap;
    background: var(--surface-2); color: var(--text); border: 1px solid var(--border);
    border-radius: var(--radius-sm); padding: 6px 10px; font-size: 12.5px; cursor: pointer;
  }
  .btn:hover:not(:disabled), .icon-btn:hover:not(:disabled) { border-color: var(--border-strong); }
  .btn:disabled, .icon-btn:disabled { opacity: 0.5; cursor: not-allowed; }
  .btn.primary { background: var(--accent); color: var(--bg); border-color: var(--accent); }
  .icon-btn { padding: 5px 7px; }

  .sec {
    display: flex; align-items: center; gap: 8px; font-size: 11px; font-weight: 500;
    color: var(--text-faint); text-transform: uppercase; letter-spacing: 0.07em; margin: 18px 0 6px;
  }
  .sec span { color: var(--text-dim); }
  .list { display: flex; flex-direction: column; gap: 6px; }

  .loop {
    display: flex; gap: 12px; align-items: flex-start; justify-content: space-between;
    padding: 12px 14px; border: 1px solid var(--border); border-radius: var(--radius);
    background: var(--surface);
  }
  .loop.is-due { border-left: 3px solid var(--accent); }
  .l-main { min-width: 0; flex: 1; }
  .l-text {
    display: -webkit-box; -webkit-line-clamp: 3; line-clamp: 3; -webkit-box-orient: vertical; overflow: hidden;
    color: var(--text); text-decoration: none; font-size: 13.5px; line-height: 1.5;
  }
  .l-text:hover { text-decoration: underline; }
  .l-meta { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; margin-top: 6px; font-size: 11px; color: var(--text-faint); }
  .tag { padding: 1px 6px; border-radius: var(--radius-sm); background: var(--surface-2); color: var(--text-dim); }
  .tag.due { background: var(--accent); color: var(--bg); }
  .l-actions { display: flex; gap: 6px; flex: none; }
  .inline { display: flex; flex-wrap: wrap; gap: 6px; margin-top: 10px; align-items: center; }
  .inline input:not([type='date']) { flex: 1 1 220px; }

  .state { padding: 2.5rem 1rem; text-align: center; background: var(--surface); border: 1px dashed var(--border); border-radius: var(--radius); color: var(--text-dim); }
  .state h2 { margin: 0 0 0.4rem; color: var(--text); font-size: 1.1rem; }
  .state.error { border-style: solid; border-color: color-mix(in oklab, var(--destructive) 40%, transparent); }
  .spinner { width: 20px; height: 20px; border: 2px solid var(--border); border-top-color: var(--accent); border-radius: 50%; animation: spin 0.6s linear infinite; margin: 0 auto 0.6rem; }
  @keyframes spin { to { transform: rotate(360deg); } }

  @media (max-width: 720px) {
    .loop { flex-direction: column; }
    .l-actions { width: 100%; }
    .l-actions .btn { flex: 1; justify-content: center; }
  }
</style>
