<script>
  import { onMount } from 'svelte';
  import { api } from '#lib/api.js';
  import { prefs } from '#lib/prefs.js';
  import PageHeader from '#lib/PageHeader.svelte';
  import { entityHref, memoryHref } from '#lib/memory.js';
  import { graphHref } from '#lib/explore/shared.js';
  import Trace from './Trace.svelte';
  import Waypoints from '@lucide/svelte/icons/waypoints';
  import Findings from '#lib/components/Findings.svelte';
  import Star from '@lucide/svelte/icons/star';

  import { KINDS } from '#lib/colors.js';

  let strategy = $state('auto');
  let query = $state('');
  let kind = $state('');
  let author = $state('');
  let k = $state(10);
  let project = $state(prefs.projects?.[0] || '');

  let result = $state(null);
  let loading = $state(false);
  let error = $state('');
  let lastQuery = $state('');
  let used = $state.raw({});

  let searchSeq = 0;
  async function runSearch() {
    if (!query.trim()) return;
    const mySeq = ++searchSeq;
    loading = true;
    error = '';
    try {
      const args = { k, strategy, explain:true };
      if (kind) args.kind = kind;
      if (author) args.author = author;
      if (project) args.project = project;
      const submitted = strategy === 'literal' ? query : query.trim();
      const r = await api.recall(submitted, args);
      if (mySeq !== searchSeq) return;
      result = r;
      lastQuery = submitted;
      used = args;
    } catch (e) {
      if (mySeq !== searchSeq) return;
      error = e.message || 'Search failed';
      result = null;
    } finally {
      if (mySeq === searchSeq) loading = false;
    }
  }

  function onSubmit(e) {
    e.preventDefault();
    runSearch();
  }

  onMount(() => {
    const handler = (e) => {
      const sel = e.detail?.projects || [];
      project = sel.length === 1 ? sel[0] : '';
      if (query.trim()) runSearch();
    };
    window.addEventListener('project-changed', handler);
    return () => window.removeEventListener('project-changed', handler);
  });

</script>

<svelte:head>
  <title>Search — Rill</title>
</svelte:head>

<div class="page">
  <PageHeader section="search" title="Search">
    <span class="muted-small">Memories and linked entities</span>
  </PageHeader>

  <form class="filters" onsubmit={onSubmit}>
    <input
      type="text"
      bind:value={query}
      placeholder="Ask a question or search for a phrase…"
      aria-label="Search memories"
      class="query"
    />
    <select aria-label="Search mode" bind:value={strategy}>
      <option value="auto">Automatic</option>
      <option value="literal">Exact phrase</option>
      <option value="text">Keywords</option>
    </select>
    <select aria-label="Kind" bind:value={kind}>
      <option value="">All kinds</option>
      {#each KINDS as id}<option value={id}>{id[0].toUpperCase() + id.slice(1)}</option>{/each}
    </select>
    <select bind:value={author}>
      <option value="">All authors</option>
      <option value="claude">Claude</option>
    </select>
    <label class="k-label">
      k
      <input type="number" bind:value={k} min="1" max="50" class="k-input" />
    </label>
    <button type="submit" class="primary" disabled={loading || !query.trim()}>
      {loading ? 'Searching…' : 'Search'}
    </button>
  </form>

  {#if !loading && result?.trace}
    {#key result}
      <Trace trace={result.trace} strategy={used.strategy} filtered={used.kind || used.author}/>
    {/key}
  {/if}
  {#if loading}
    <div class="state loading" role="status">Searching memories…</div>
  {:else if error}
    <div class="state error">
      <h2>Search failed</h2>
      <p>{error}</p>
      <button class="retry" onclick={runSearch}>Retry</button>
    </div>
  {:else if !result}
    <div class="state empty">
      <p>Use Automatic for questions. Exact phrase finds the same wording, ignoring case. Keywords searches the stored text.</p>
      <p class="muted-small">Recall returns memories <em>plus</em> the entities they mention, so you can hop into related cards.</p>
    </div>
  {:else if (!result.memories || result.memories.length === 0) && (!result.entities || result.entities.length === 0) && !result.findings?.length}
    <div class="state empty">
      <h2>No hits for "{lastQuery}"</h2>
      <p>Try a broader query, or clear the filters above.</p>
    </div>
  {:else}
    {#if result.caution}
      <p class="caution" role="status">{result.caution}</p>
    {/if}
    {#if result.findings?.length}
      <section aria-label="Interpretations">
        <h2>Interpretations <span class="count">({result.findings.length})</span></h2>
        <Findings rows={result.findings} />
      </section>
    {/if}
    {#if result.memories?.length}
      <section>
        <h2>Memories <span class="count">({result.memories.length})</span></h2>
        <ol class="hits">
          {#each result.memories as m}
            <li>
              <a href={memoryHref(m.id)}>
                <span class="kind kind-{m.kind}">{m.kind}</span>
                <span class="summary">{m.memory ?? m.summary}</span>
                {#if m.outcome}<span class="summary"><strong>Outcome</strong> {m.outcome}</span>{/if}
                <span class="meta">
                  {#if m.historical}<span>Historical</span>{/if}
                  {#if m.project}<span class="project">{m.project}</span>{/if}
                  {#if m.author}<span class="author">by {m.author}</span>{/if}
                  {#if m.created_at}<time datetime={m.created_at}>{new Date(m.created_at).toLocaleDateString()}</time>{/if}
                  {#if m.distance != null}<span class="dist">cosine {m.distance.toFixed(3)}</span>{/if}
                </span>
              </a>
              <Trace hit={m} strategy={used.strategy}/>
            </li>
          {/each}
        </ol>
      </section>
    {/if}

    {#if result.entities?.length}
      <section>
        <h2>Linked entities <span class="count">({result.entities.length})</span></h2>
        <ul class="entities">
          {#each result.entities as e}
            <li>
              <a href={entityHref(e)}>
                <span class="type-pill">{e.type}</span>
                <span class="name">
                  {e.name}
                  {#if e.promoted}<span class="promoted" title="Promoted"><Star size={13} fill="currentColor" /></span>{/if}
                </span>
                <span class="meta">{e.mention_count} mentions</span>
              </a>
              <a class="explore" href={graphHref(e)} aria-label={'Explore ' + e.name + ' in Graph'}><Waypoints size={16}/> Graph</a>
            </li>
          {/each}
        </ul>
      </section>
    {/if}
  {/if}
</div>

<style>
  .caution { color: var(--text-dim); line-height: 1.5; margin-block: .8rem; }
  .page { padding: 1rem 1.5rem; max-width: 1100px; }
  .muted-small { color: var(--text-faint); font-size: 0.75rem; font-family: var(--font-mono); }

  .filters {
    display: flex; flex-wrap: wrap; gap: 0.5rem; align-items: center;
    padding: 0.5rem 0.6rem; margin-bottom: 0.8rem;
    background: var(--surface); border: 1px solid var(--border);
    border-radius: var(--radius-sm);
  }
  .query {
    flex: 1 1 200px; min-width: 0; background: var(--surface-2); color: var(--text);
    border: 1px solid var(--border); border-radius: var(--radius-sm);
    padding: 0.4rem 0.6rem; font-size: 0.9rem;
  }
  .query:focus { outline: none; border-color: var(--accent); }
  .filters select, .filters .k-input {
    background: var(--surface-2); color: var(--text);
    border: 1px solid var(--border); border-radius: var(--radius-sm);
    padding: 0.3rem 0.5rem; font-size: 0.85rem;
  }
  .filters .k-label { color: var(--text-dim); font-size: 0.78rem; display: flex; align-items: center; gap: 0.3rem; }
  .filters .k-input { width: 3rem; }
  .filters .primary {
    background: var(--accent); color: white; border: none;
    border-radius: var(--radius-sm); padding: 0.4rem 1rem;
    cursor: pointer; font-size: 0.9rem;
  }
  .filters .primary:hover:not(:disabled) { background: var(--accent-hi); }
  .filters .primary:disabled { opacity: 0.5; cursor: not-allowed; }

  section { margin-bottom: 1.5rem; }
  section h2 {
    margin: 0 0 0.5rem 0; font-size: 1rem; color: var(--text);
    border-bottom: 1px solid var(--border); padding-bottom: 0.3rem;
  }
  section h2 .count { color: var(--text-faint); font-weight: normal; font-size: 0.85rem; margin-left: 0.4rem; }

  .hits, .entities { list-style: none; padding: 0; margin: 0; display: flex; flex-direction: column; gap: 0.25rem; }
  .hits a, .entities a {
    display: grid; align-items: baseline; gap: 0.6rem;
    padding: 0.4rem 0.6rem;
    background: var(--surface); border: 1px solid var(--border);
    border-radius: var(--radius-sm);
    color: var(--text); text-decoration: none;
    font-size: 0.88rem;
  }
  .hits a { grid-template-columns: 5rem minmax(0, 1fr) minmax(9rem, 30%); }
  .summary { overflow-wrap: anywhere; display: -webkit-box; -webkit-line-clamp: 4; -webkit-box-orient: vertical; overflow: hidden; }
  @media (max-width: 650px) {
    .hits a { grid-template-columns: 1fr; }
    .kind { justify-self: start; }
  }
  .entities a { grid-template-columns: 8rem 1fr auto; }
  .entities li { display:grid; grid-template-columns:minmax(0,1fr) auto; gap:.4rem; }
  .entities .name { overflow-wrap:anywhere; }
  .entities .explore { display:flex; align-items:center; justify-content:center; gap:.35rem; color:var(--accent-hi); font-size:.79rem; }
  .retry { color:var(--accent-hi); cursor:pointer; }
  @media(max-width:768px) {
    .page { padding:0; }
    .muted-small { display:none; }
    .filters input, .filters select, .filters .primary { min-height:44px; font-size:16px; }
    .filters select { max-width:100%; }
    .entities a { grid-template-columns:1fr; gap:.2rem; }
    .type-pill { justify-self:start; }
  }
  .hits a:hover, .entities a:hover { border-color: var(--accent); }

  .kind {
    font-family: var(--font-mono); font-size: 0.7rem;
    padding: 0.1rem 0.4rem; border-radius: var(--radius-sm);
    background: var(--surface-2); color: var(--text-dim);
    text-transform: uppercase; letter-spacing: 0.05em;
    text-align: center;
  }
  .kind-identity   { background: oklch(0.30 0.10 280); color: oklch(0.85 0.05 280); }
  .kind-fact       { background: oklch(0.28 0.06 200); color: oklch(0.85 0.04 200); }
  .kind-preference { background: oklch(0.28 0.08 145); color: oklch(0.85 0.05 145); }
  .kind-decision   { background: oklch(0.30 0.10 85);  color: oklch(0.85 0.05 85); }
  .kind-rule       { background: oklch(0.30 0.10 20);  color: oklch(0.85 0.05 20); }
  .kind-insight    { background: oklch(0.30 0.08 320); color: oklch(0.85 0.05 320); }
  .kind-procedure  { background: oklch(0.28 0.06 240); color: oklch(0.85 0.04 240); }

  .meta {
    flex-wrap: wrap; overflow-wrap: anywhere;
    display: flex; gap: 0.6rem; align-items: baseline;
    color: var(--text-faint); font-size: 0.75rem; font-family: var(--font-mono);
  }
  .meta .project { color: var(--accent); }
  .meta .dist { white-space: nowrap; }

  .type-pill {
    font-family: var(--font-mono); font-size: 0.7rem;
    padding: 0.1rem 0.4rem; border-radius: var(--radius-sm);
    background: var(--surface-2); color: var(--text-dim);
    text-transform: uppercase; letter-spacing: 0.05em;
    text-align: center;
  }
  .promoted { color: var(--warning); margin-left: 0.3rem; }

  .state {
    padding: 1.5rem 1rem; text-align: center;
    background: var(--surface); border: 1px solid var(--border);
    border-radius: var(--radius); color: var(--text-dim);
  }
  .state h2 { margin: 0 0 0.4rem 0; color: var(--text); font-size: 1rem; }
  .state.error { border-color: var(--destructive); background: var(--destructive-bg); }
  .state.error h2 { color: var(--destructive); }
  .state p { margin: 0.3rem 0; }
</style>
