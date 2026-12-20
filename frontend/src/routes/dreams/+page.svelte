<script>
  import { onMount, tick } from 'svelte';
  import Refresh from '@lucide/svelte/icons/refresh-cw';
  import ArrowLeft from '@lucide/svelte/icons/arrow-left';
  import Waypoints from '@lucide/svelte/icons/waypoints';
  import Search from '@lucide/svelte/icons/search';
  import MoonStar from '@lucide/svelte/icons/moon-star';
  import X from '@lucide/svelte/icons/x';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import History from '@lucide/svelte/icons/history';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import { api } from '#lib/api.js';
  import { prefs } from '#lib/prefs.js';
  import { memoryHref } from '#lib/memory.js';
  import { selection, choose } from '#lib/explore/location.js';
  import { activity, facets, entryNames, isChange, localReason } from '#lib/explore/dreams.js';
  import { count, date, label, shortID, evidence, inScope, normalize } from '#lib/explore/shared.js';
  import PageHeader from '#lib/PageHeader.svelte';
  import DenseToggle from '#lib/DenseToggle.svelte';
  import Worker from './Worker.svelte';
  import EntryDetail from './EntryDetail.svelte';

  let entries = $state.raw([]), withdrawn = $state.raw([]), status = $state.raw(null);
  let busy = $state(true), error = $state(false), unavailable = $state(false);
  let hiddenBusy = $state(false), hiddenError = $state(false);
  let saving = $state(false), failure = $state(''), message = $state('');
  let projects = $state.raw(prefs.projects), dense = $state(prefs.dense);
  let query = $state(''), limit = $state(50), sort = $state('published');
  let coverage = $state(''), reason = $state('');
  const coverageText = {
    reviewed: 'Automatic review covered this revision. Only findings still in use appear here.',
    pending: 'This revision is eligible and awaiting automatic review.',
    local: 'Local only. This revision stays searchable and is excluded from external review.',
    disabled: 'Automatic review is off. Curated briefings can still cite this memory.',
    unavailable: 'This memory is outside the current set of reviewable notes.'
  };
  let detail = $state(), list = $state();
  let sequence = 0, ledgerRequest = 0;

  let params = $derived(selection());
  let term = $derived(params.get('facet') || '');
  let facet = $derived(facets.find(f=>f.id===term) || facets[0]);
  let source = $derived(params.get('source'));
  let run = $derived(params.get('run')), key = $derived(params.get('finding'));
  let hidden = $derived(params.get('tab') === 'hidden' && status?.manage);
  let reviews = $derived(!hidden && (!!run || params.get('tab') === 'reviews'));
  let selected = $derived(!!(run || key));
  let visible = $derived(activity(entries, projects, source, query));
  let hiddenRows = $derived(withdrawn.filter(row=>inScope(row.project,projects) &&
    (!query || normalize(row.project+' '+row.id).includes(normalize(query)))));
  let matches = $derived.by(()=>{
    if (hidden) return hiddenRows.map(entry=>({entry}));
    if (reviews) return visible.reviews.map(entry=>({entry}));
    const items = visible.items.filter(row=>facet.match(row.finding));
    if (sort==='evidence') return items.sort((a,b)=>b.finding.evidence_through.localeCompare(a.finding.evidence_through));
    return items;
  });
  let selectedIndex = $derived(key ? matches.findIndex(m=>m.finding?.id===key) : run ? matches.findIndex(m=>m.entry.id===run) : 0);
  let active = $derived(matches[selectedIndex]);
  let size = $derived(Math.max(limit,selectedIndex+1));
  let tabs = $derived([['','Findings',visible.items.length],['reviews','Reviews',visible.reviews.length],
    ...(status?.manage && !source ? [['hidden','Hidden',hidden ? hiddenRows.length : null]] : [])]);
  let sections = $derived(facets.map(f=>({...f,n:visible.items.filter(row=>f.match(row.finding)).length})));

  async function load() {
    const seq = ++sequence;
    busy = true;
    const [a,b] = await Promise.allSettled([api.dreamActivity(source), api.dreamStatus()]);
    if (seq !== sequence) return;
    error = a.status==='rejected';
    unavailable = b.status==='rejected';
    entries = a.value?.entries || [];
    coverage = a.value?.coverage || '';
    reason = a.value?.local_reason || '';
    status = b.value || null;
    busy = false;
  }
  async function ledger() {
    const seq = ++ledgerRequest;
    hiddenBusy = true;
    hiddenError = false;
    try {
      const rows = await api.reviews();
      if (seq===ledgerRequest) withdrawn=rows.filter(r=>r.hidden);
    } catch {
      if (seq===ledgerRequest) { withdrawn=[]; hiddenError=true; }
    } finally {
      if (seq===ledgerRequest) hiddenBusy=false;
    }
  }
  $effect(()=>{
    if (hidden && !busy) ledger();
    return ()=>{ledgerRequest++;};
  });
  $effect(()=>{ load(); });
  onMount(()=>{
    const scope = e => { projects=e.detail.projects || []; clear(); };
    window.addEventListener('project-changed',scope);
    // Only poll lightweight status. Re-read the evidence if a job completed.
    const timer=setInterval(async()=>{
      if (document.hidden || busy || saving) return;
      const seq=sequence;
      try {
        const next = await api.dreamStatus();
        if (seq!==sequence) return;
        if (['last_published','facts','reviewed','withdrawn_batches','manage'].some(k=>status?.[k]!==next[k])) {
          await load();
        } else status=next;
        unavailable=false;
      } catch { if (seq===sequence) unavailable=true; }
    },30000);
    return ()=>{ sequence++; clearInterval(timer); window.removeEventListener('project-changed',scope); };
  });

  function clear() {
    query=''; limit=50; message=''; failure='';
    return choose({}, {reset:true});
  }
  async function navigate(patch, replace = false) {
    message=''; failure='';
    await choose(patch,{replace});
    await tick();
    if (detail) detail.scrollTop = 0;
    if (!detail || !selected) return;
    if (window.matchMedia('(max-width: 1050px)').matches) {
      window.scrollTo(0,0);
      detail.focus({preventScroll:true});
    } else if (list) {
      const current=list.querySelector('[aria-pressed=true]');
      if (current && (current.offsetTop < list.scrollTop || current.offsetTop + current.clientHeight > list.scrollTop + list.clientHeight)) {
        list.scrollTop = current.offsetTop - list.clientHeight/3;
      }
    }
  }
  function tab(id) {
    limit=50;
    if (hidden || id==='hidden') query='';
    return navigate({tab:id, finding:null, run:null, facet:null});
  }
  function filter(id) {
    limit=50;
    return navigate({facet:id, finding:null, run:null});
  }
  async function showFinding(f) {
    if (reviews) query='';
    await navigate({tab:null, finding:f.id, run:null, facet:reviews ? null : term,
      source:reviews ? null : source});
  }
  function showRun(e) {
    return navigate({tab:hidden?'hidden':'reviews', finding:null, run:e.id, facet:null});
  }
  async function back() {
    const index=selectedIndex;
    await navigate({finding:null,run:null,tab:hidden?'hidden':reviews?'reviews':''});
    if (list && window.matchMedia('(max-width: 1050px)').matches) {
      const previous=list.querySelectorAll('.row')[index];
      previous?.scrollIntoView({block:'nearest'});
      previous?.focus({preventScroll:true});
    }
  }
  async function changeVisibility(entry) {
    if (saving) return;
    failure='';message='';saving=true;
    try {
      await api.setReviewHidden(entry.id,!entry.hidden);
      // Drop any dependent content before exposing another result.
      entries=[]; withdrawn=[]; query='';
      await choose({tab:entry.hidden?'reviews':'hidden',run:entry.id},{reset:true,replace:true});
      await load();
      message=entry.hidden?'Review restored.':'Review hidden. Original memories are unchanged.';
    } catch {
      failure='Could not verify the change. Refresh to check the current review.';
    } finally { saving=false; }
  }
  function search(e) {
    query=e.currentTarget.value;
    limit=50;
    if (selected) navigate({finding:null,run:null,tab:hidden?'hidden':reviews?'reviews':''},true);
  }
</script>

<svelte:head><title>Dreams — Rill</title></svelte:head>
<div class="dreams" class:reading={selected && active && !busy && !error && !hiddenError && !(hidden && hiddenBusy)}>
  <PageHeader title="Dreams" section="dreams">
    <a class="icon" href="/graph?layer=dream" aria-label="Explore dream links" title="Explore dream links"><Waypoints size={16}/><span>Graph</span></a>
    <button class="icon" disabled={busy || saving} aria-label="Refresh dreams" title="Refresh dreams" onclick={load}><Refresh size={16}/></button>
    <DenseToggle {dense} ontoggle={()=>{dense=!dense;prefs.dense=dense;}}/>
  </PageHeader>
  <div class="processing"><Worker {status} failed={unavailable} retry={load}/></div>

  {#if error && !busy}
    <div class="state" role="alert">Could not load published reviews.<button onclick={load}>Retry</button></div>
  {:else if busy}
    <div class="state" role="status"><div class="spinner"></div>Checking published evidence…</div>
  {:else}
    {#if source}
      <div class="notice">
        <a href={memoryHref(source)}>Original · {shortID(source)}</a>
        <a href={'/graph?' + new URLSearchParams({source})}>Related graph</a>
        <span>Cited by {count(visible.items.length,'finding')} · Used in {count(visible.reviews.length,'review')}</span>
        <button onclick={clear}>All memories <X size={14}/></button>
        {#if coverageText[coverage]}
          <p>{coverageText[coverage]}{#if coverage==='local' && reason} {localReason(reason)}.{/if}</p>
        {/if}
      </div>
    {/if}
    <div class="toolbar">
      <div class="tabs" role="group" aria-label="Browse dreams">
        {#each tabs as [id,name,n]}
          <button aria-pressed={hidden?id==='hidden':reviews?id==='reviews':id===''} onclick={()=>tab(id)}>
            {name}{#if n!=null}<span>{n}</span>{/if}
          </button>
        {/each}
      </div>
      <label class="search"><Search size={16}/>
        <input type="search" aria-label="Search dreams" placeholder={hidden?'Find a hidden review':'Search findings and evidence'} autocomplete="off"
          value={query} oninput={search}/>
      </label>
    </div>
    {#if !reviews && !hidden}
      <div class="filters">
        <div role="group" aria-label="Filter findings" class="facets">
          {#each sections as f}
            <button aria-pressed={term===f.id} class:warn={f.id==='conflicts' && f.n} onclick={()=>filter(f.id)}>
              {f.name}{#if f.id}<span>{f.n}</span>{/if}
            </button>
          {/each}
        </div>
        <select aria-label="Sort findings" bind:value={sort}>
          <option value="published">Latest review</option>
          <option value="evidence">Latest evidence</option>
        </select>
      </div>
    {/if}
    {#if failure}<div class="notice warn" role="alert">{failure} <button onclick={load}>Refresh</button></div>{/if}
    {#if message}<div class="notice" role="status">{message}</div>{/if}
    {#if hidden && hiddenBusy}
      <div class="state" role="status">Checking hidden reviews…</div>
    {:else if hidden && hiddenError}
      <div class="state" role="alert">Could not load hidden reviews.<button onclick={ledger}>Retry</button></div>
    {:else if !matches.length}
      <div class="state">
        <MoonStar size={28}/>
        {#if hidden && !query}
          <b>No hidden reviews in this selection.</b>
          <button onclick={()=>tab('reviews')}>Browse reviews</button>
        {:else if source && !query && !term && visible.reviews.length}
          <b>Rill considered this memory.</b>
          <span>None of the visible findings cite it directly.</span>
          <button onclick={()=>tab('reviews')}>See reviews that used it</button>
        {:else if source && !query && !term && !projects.length}
          <b>No published review uses this memory here.</b>
          <span>Reviews disappear when their evidence changes or a review is hidden.</span>
          <a href={memoryHref(source)}>Return to the original</a>
        {:else if selected || query || term || projects.length || source}
          <b>{selected ? 'This finding or review is unavailable here.' : 'No matches in this selection.'}</b>
          <span>{projects.length ? 'Try All projects in the sidebar or clear the current filters.' : 'Only published reviews with current evidence appear here.'}</span>
          <button onclick={clear}>Clear filters</button>
        {:else}
          <b>{entries.length ? 'No findings in use.' : 'No published reviews yet.'}</b>
          <span>Findings appear after a review passes its evidence checks. You can still search the originals.</span>
          {#if entries.length}<button onclick={()=>tab('reviews')}>Inspect reviews</button>{:else}<a href="/memories">Browse memories</a>{/if}
        {/if}
      </div>
    {:else}
      {#if selected && !active}
        <div class="notice">This selection is unavailable here. Check the project or filters. <button onclick={clear}>Clear selection</button></div>
      {/if}
      <div class="panes" class:reading={selected && active}>
        <div class="stream" bind:this={list} class:dense aria-label="Dream results" role="region">
          {#each matches.slice(0,size) as {entry:e,finding:f}, i (f?.id || e.id)}
            <button class="row" class:on={i===selectedIndex} class:conflict={f?.kind==='conflict'} aria-pressed={i===selectedIndex}
              onclick={()=>f?showFinding(f):showRun(e)}>
              <div class="summary">
                {#if f}
                  <div class="meta">
                    {#if f.kind==='conflict'}<b class="warn"><TriangleAlert size={13}/> Conflict</b>
                    {:else if f.historical}<b><History size={13}/> History</b>
                    {:else if isChange(f)}<b class="change">{label(f.kind)}</b>
                    {:else if f.kind!=='report'}<b>{label(f.kind)}</b>{/if}
                    <span>{label(f.section)}</span>
                    <time>{date(sort==='evidence'?f.evidence_through:e.published_at)}</time>
                  </div>
                  <strong>{f.scope}</strong>
                  <p>{f.text}</p>
                  <div class="foot">{e.project || 'Global'} · {count(new Set(evidence(f).map(q=>q.id)).size,'source')}</div>
                {:else}
                  <div class="meta">
                    <span>{e.hidden ? 'Hidden' : entryNames[e.type]}</span>
                    <time>{date(e.published_at,true)}</time>
                  </div>
                  <strong>{e.project || 'Global'}</strong>
                  {#if e.findings?.length}<p>{e.findings.map(f=>f.scope).join(' · ')}</p>{/if}
                  <div class="foot">
                    {count(e.hidden ? e.inputs : e.inputs.length,'input')}
                    {#if !e.hidden} · {count(e.findings.length,'finding')}{/if}
                    {#if e.rejected} · {e.rejected} rejected{/if}
                    {#if e.replacements} · {e.replacements} replaced{/if}
                  </div>
                {/if}
              </div>
              <ChevronRight size={15}/>
            </button>
          {/each}
          {#if size < matches.length}<button class="more" onclick={()=>limit=size+50}>Show more</button>{/if}
        </div>
        {#if active}
          <article class="reading-pane" bind:this={detail} tabindex="-1" aria-label="Dream details">
            <button class="back" onclick={back}><ArrowLeft size={16}/> {hidden?'Hidden reviews':reviews?'Reviews':'Findings'}</button>
            {#key active.finding?.id || active.entry.id}
              <EntryDetail entry={active.entry} finding={active.finding} {showFinding} {showRun} manage={status?.manage} {saving} {changeVisibility}/>
            {/key}
          </article>
        {/if}
      </div>
    {/if}
  {/if}
</div>

<style>
  .dreams { max-width:1550px; margin:0 auto; }
  button { cursor:pointer; }
  .icon,.tabs,.tabs button,.toolbar,.search,.filters,.facets,.facets button,.notice,.notice button,.row,.meta,.meta b,.back { display:flex; align-items:center; gap:.45rem; }
  .icon { border-radius:var(--radius); color:var(--text-dim); min-width:34px; height:34px; justify-content:center; font-size:.82rem; padding:0 .48rem; }
  .icon:hover { background:var(--accent-bg); color:var(--accent-hi); }
  .toolbar { justify-content:space-between; gap:.8rem; padding-bottom:.8rem; }
  .tabs { gap:1.25rem; align-self:stretch; }
  .tabs button { min-height:38px; font-size:.9rem; font-weight:550; color:var(--text-dim); border-bottom:2px solid transparent; }
  .tabs button[aria-pressed=true] { border-color:var(--accent); color:var(--text); }
  .tabs button:hover { color:var(--text); }
  .tabs span,.facets span { font: .72rem var(--font-mono); }
  .tabs span { color:var(--text-dim); background:var(--surface-3); padding:.1rem .35rem; border-radius:var(--radius-sm); }
  .search { min-width:0; flex:1; max-width:350px; height:38px; border:1px solid var(--border-strong); border-radius:var(--radius); background:var(--surface); padding:0 .78rem; color:var(--text-dim); }
  .search:focus-within { border-color:var(--accent); box-shadow:0 0 0 2px var(--accent-bg); }
  input { flex:1; min-width:0; color:var(--text); font-size:.82rem; outline:none; }
  input::placeholder { color:var(--text-dim); }
  .filters { flex-wrap:wrap; justify-content:space-between; gap:.6rem; margin-bottom:.8rem; }
  .facets { flex-wrap:wrap; gap:.42rem; }
  .facets button,.filters select { min-height:31px; padding:0 .68rem; border-radius:var(--radius); color:var(--text-dim); background:var(--surface); border:1px solid var(--border); font-size:.78rem; }
  .facets button { border-radius:20px; }
  .facets button:hover { color:var(--text); border-color:var(--border-strong); }
  .facets button[aria-pressed=true] { color:var(--accent-hi); background:var(--accent-bg); border-color:var(--accent-line); }
  .facets button.warn { color:var(--warning); }
  .facets button.warn[aria-pressed=true] { background:var(--warning-bg); border-color:var(--warning); }
  .facets span { opacity:.93; }
  .filters select { max-width:100%; cursor:pointer; }
  .notice { padding:.75rem 1rem; font-size:.8rem; border-radius:var(--radius); background:var(--surface-2); flex-wrap:wrap; gap:.5rem 1rem; margin:.7rem 0; overflow-wrap:anywhere; }
  .notice button { margin-left:auto; }
  .notice p { flex-basis:100%; color:var(--text-dim); }
  .notice button,.notice a,.state button,.state a,.more { color:var(--accent-hi); font-weight:550; }
  .notice.warn,.warn { color:var(--warning); }
  .panes { display:grid; grid-template-columns:minmax(300px, 42fr) minmax(0, 58fr); gap:1rem; align-items:start; }
  .stream,.reading-pane { border:1px solid var(--border); border-radius:calc(var(--radius) + 3px); background:var(--surface); overflow:auto; max-height:max(500px, calc(100svh - 325px)); scrollbar-width:thin; scroll-margin-top:1rem; }
  .stream { position:relative; }
  .reading-pane:focus { outline:none; }
  .reading-pane { padding:1.25rem 1.35rem; overflow-wrap:anywhere; }
  .row { width:100%; gap:.75rem; text-align:left; font-size:.84rem; padding:1.05rem 1.12rem; border-left:3px solid transparent; overflow-wrap:anywhere; }
  .dense .row { padding:.8rem 1rem; }
  .row+.row { border-top:1px solid var(--border); }
  .row:hover { background:var(--surface-2); }
  .row.on { border-left-color:var(--accent); background:color-mix(in oklab,var(--accent-bg) 61%,transparent); }
  .row.on.conflict { border-left-color:var(--warning); background:color-mix(in oklab,var(--warning-bg) 65%,transparent); }
  .row > :global(svg) { color:var(--text-dim); flex:none; }
  .summary { flex:1; min-width:0; }
  .meta { flex-wrap:wrap; gap:.12rem .65rem; color:var(--text-dim); font-size:.74rem; }
  .meta b { gap:.26rem; font-weight:600; }
  .change { color:var(--accent-hi); }
  time { margin-left:auto; white-space:nowrap; }
  .row strong { display:block; font-size:.93rem; font-weight:600; line-height:1.45; margin:.22rem 0; }
  .row p { color:var(--text-dim); font-size:.83rem; line-height:1.48; }
  .dense .row p { display:-webkit-box; -webkit-box-orient:vertical; -webkit-line-clamp:2; overflow:hidden; }
  .foot { margin-top:.45rem; font-size:.74rem; color:var(--text-dim); }
  .more { width:100%; height:48px; }
  .back { display:none; }
  .state { min-height:35vh; display:flex; align-items:center; justify-content:center; flex-direction:column; text-align:center; gap:.55rem; color:var(--text-dim); font-size:.88rem; }
  .state b { color:var(--text); }
  @media(max-width:1050px) {
    .dreams.reading .processing,.dreams.reading .toolbar,.dreams.reading .filters { display:none; }
    .panes { display:block; }
    .panes:not(.reading) .reading-pane,.panes.reading .stream { display:none; }
    .stream,.reading-pane { max-height:none; overflow:visible; scroll-margin-top:3rem; }
    .row.on,.row.on.conflict { border-left-color:transparent; background:transparent; }
    .back { display:flex; margin:-.55rem 0 .55rem; color:var(--accent-hi); font-size:.83rem; min-height:44px; }
    .toolbar { flex-wrap:wrap; }
    .search { flex-basis:240px; }
  }
  @media(max-width:768px), (pointer:coarse) {
    .icon,.tabs button,.facets button,.filters select,.search,.notice button { min-height:44px; }
    input { font-size:16px; }
    .icon { min-width:44px; }
  }
  @media(max-width:610px) {
    .dreams :global(.ph-actions) { gap:.04rem; }
    .icon span { display:none; }
    .facets { gap:.32rem; }
    .facets button { font-size:.76rem; padding:0 .54rem; min-height:44px; }
    .filters { gap:.55rem; }
    .search { max-width:none; width:100%; flex-basis:100%; }
    .toolbar { gap:.6rem; }
    .tabs { gap:1rem; }
    .tabs button { gap:.32rem; font-size:.85rem; }
    .reading-pane { padding:1rem; }
    .dense .row,.row { padding:.86rem .85rem; }
  }
  @media(max-width:370px) {
    .tabs { gap:.64rem; }
    .tabs button { font-size:.79rem; }
    .dreams :global(.page-header) { gap:.2rem; }
  }
</style>
