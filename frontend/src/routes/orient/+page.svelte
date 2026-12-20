<script>
  import { onMount } from 'svelte';
  import { api } from '#lib/api.js';
  import { prefs } from '#lib/prefs.js';
  import { toast } from 'svelte-sonner';
  import PageHeader from '#lib/PageHeader.svelte';
  import Copy from '@lucide/svelte/icons/copy';
  import MoonStar from '@lucide/svelte/icons/moon-star';
  import ReviewStatus from '#lib/components/ReviewStatus.svelte';
  import RotateCw from '@lucide/svelte/icons/rotate-cw';

  let project = $state(prefs.projects?.[0] || '');
  let result = $state(null);
  let loading = $state(true);
  let error = $state('');
  let task = $state('');
  let request = 0;

  async function load() {
    const current = ++request;
    loading = true;
    error = '';
    try {
      const briefing = await api.orient({ project: project || undefined, task: task.trim() });
      if (current === request) result = briefing;
    } catch (e) {
      if (current === request) {
        error = e.message || 'Could not load the briefing';
        result = null;
      }
    } finally {
      if (current === request) loading = false;
    }
  }

  async function copyBlob() {
    if (!result?.rendered) return;
    try {
      await navigator.clipboard.writeText(result.rendered);
      toast.success('Copied to clipboard');
    } catch (e) {
      toast.error('Clipboard not available');
    }
  }

  onMount(() => {
    load();
    const handler = (e) => {
      const sel = e.detail?.projects || [];
      project = sel.length === 1 ? sel[0] : '';
      load();
    };
    window.addEventListener('project-changed', handler);
    return () => window.removeEventListener('project-changed', handler);
  });

  function fmtTime(iso) {
    if (!iso) return '';
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return '';
    return d.toISOString().replace('T', ' ').slice(0, 19) + 'Z';
  }
</script>

<svelte:head>
  <title>Orient — Rill</title>
</svelte:head>

<div class="page">
  <PageHeader section="orient" title="Orient">
    <div class="actions">
      <a class="ghost" href="/dreams" aria-label="Open Dreams" title="Open Dreams"><MoonStar size={15} /> <span>Dreams</span></a>
      <button class="ghost" onclick={copyBlob} disabled={loading || !result?.rendered}><Copy size={15} /> Copy</button>
    </div>
  </PageHeader>
  <p class="muted-small intro">
    Start with shared context. Select a project to resume it, or describe a task to see supporting notes.
  </p>
  <form class="actions task" onsubmit={(e) => { e.preventDefault(); load(); }}>
    <input aria-label="Task" placeholder="What are you working on?" maxlength="2000" bind:value={task} />
    <button class="primary" type="submit" disabled={loading}>
      <RotateCw size={15} /> {task.trim() ? 'Find context' : 'Refresh'}
    </button>
  </form>

  <ReviewStatus refresh={result?.rendered_at} />

  {#if loading}
    <div class="state loading">
      <div class="spinner"></div>
      <p>Loading briefing…</p>
    </div>
  {:else if error}
    <div class="state error">
      <h2>Failed to load</h2>
      <p>{error}</p>
      <button onclick={load}>Try again</button>
    </div>
  {:else if !result || !result.rendered}
    <div class="state empty">
      <h2>No briefing yet</h2>
      <p>
        Add a note in Memories to get started.
      </p>
    </div>
  {:else}
    <div class="meta-bar">
      <span class="scope">scope: <strong>{result.scope}</strong></span>
      <span class="when">rendered {fmtTime(result.rendered_at)}</span>
      <span class="chars muted-small">{result.rendered.length} chars</span>
    </div>
    <pre class="blob">{result.rendered}</pre>
  {/if}
</div>

<style>
  .page { padding: 1rem 1.5rem; max-width: 1100px; }
  .muted-small { color: var(--text-faint); font-size: 0.78rem; max-width: 60ch; margin: 0; line-height: 1.5; }
  .intro { margin: -0.2rem 0 0.8rem 0; }

  .actions { display: flex; gap: 0.5rem; flex-shrink: 0; }
  .actions button, .actions a {
    display:inline-flex; align-items:center; justify-content:center; gap:.35rem;
    border: 1px solid var(--border); border-radius: var(--radius-sm);
    padding: 0.4rem 0.8rem; cursor: pointer; font-size: 0.85rem;
  }
  .actions button.primary { background: var(--accent); color: white; border-color: var(--accent); }
  .actions button.primary:hover:not(:disabled) { background: var(--accent-hi); border-color: var(--accent-hi); }
  .actions .ghost { background: var(--surface-2); color: var(--text-dim); }
  .actions a:hover { border-color:var(--accent); color:var(--accent-hi); }
  .actions button.ghost:hover:not(:disabled) { color: var(--text); border-color: var(--text-faint); }
  .actions button:disabled { opacity: 0.5; cursor: not-allowed; }

  .meta-bar {
    display: flex; gap: 1rem; align-items: baseline; flex-wrap: wrap;
    padding: 0.4rem 0.6rem; margin-bottom: 0.6rem;
    background: var(--surface); border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    color: var(--text-dim); font-size: 0.78rem; font-family: var(--font-mono);
  }
  .task { margin-bottom: 1rem; }
  .task input { flex: 1; min-width: 0; background: var(--surface); color: var(--text); border: 1px solid var(--border); border-radius: var(--radius-sm); padding: 0.5rem; }
  .task button { display: flex; gap: 0.4rem; align-items: center; }
  .chars { margin-left: auto; }

  .blob {
    background: var(--surface); border: 1px solid var(--border);
    border-left: 3px solid var(--accent);
    border-radius: var(--radius-sm); padding: 1rem 1.2rem;
    font-family: var(--font-mono); font-size: 0.88rem; line-height: 1.5;
    color: var(--text); white-space: pre-wrap; word-wrap: break-word;
    margin: 0;
    max-height: 75vh; overflow-y: auto;
  }

  .state {
    padding: 2rem 1rem; text-align: center;
    background: var(--surface); border: 1px solid var(--border);
    border-radius: var(--radius); color: var(--text-dim);
  }
  .state h2 { margin: 0 0 0.4rem 0; color: var(--text); font-size: 1.1rem; }
  .state.error { border-color: var(--destructive); background: var(--destructive-bg); }
  .state.error h2 { color: var(--destructive); }
  .state button {
    margin-top: 0.6rem; padding: 0.3rem 0.8rem;
    background: var(--surface-2); color: var(--text);
    border: 1px solid var(--border); border-radius: var(--radius-sm);
    cursor: pointer;
  }
  .spinner {
    width: 20px; height: 20px; border: 2px solid var(--border);
    border-top-color: var(--accent); border-radius: 50%;
    animation: spin 0.6s linear infinite; margin: 0 auto 0.6rem;
  }
  @keyframes spin { to { transform: rotate(360deg); } }
  @media(max-width:768px) {
    .page { padding:0; }
    .actions button,.actions a { min-width:44px; min-height:44px; }
    .task input { font-size:16px; }
    .blob { padding:.9rem; }
    .meta-bar { gap:.3rem .8rem; overflow-wrap:anywhere; }
  }
  @media(max-width:424px) { .actions a span { display:none; } }
</style>
