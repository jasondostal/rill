<script>
  import { onMount, tick } from 'svelte';
  import Refresh from '@lucide/svelte/icons/refresh-cw';
  import Sliders from '@lucide/svelte/icons/sliders-horizontal';
  import MoonStar from '@lucide/svelte/icons/moon-star';
  import Waypoints from '@lucide/svelte/icons/waypoints';
  import Route from '@lucide/svelte/icons/route';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import { api } from '#lib/api.js';
  import { prefs } from '#lib/prefs.js';
  import { ENTITY_TYPES } from '#lib/colors.js';
  import { network, filterNetwork, neighbors } from '#lib/explore/network.js';
  import { count, label, nodeColor, shortID } from '#lib/explore/shared.js';
  import { memoryHref } from '#lib/memory.js';
  import { selection, choose } from '#lib/explore/location.js';
  import PageHeader from '#lib/PageHeader.svelte';
  import DenseToggle from '#lib/DenseToggle.svelte';
  import NodeIcon from '#lib/explore/NodeIcon.svelte';
  import NodeSearch from './NodeSearch.svelte';
  import Neighborhood from './Neighborhood.svelte';
  import Overview from './Overview.svelte';
  import Inspector from './Inspector.svelte';
  import Path from './Path.svelte';

  let projects = $state.raw(prefs.projects);
  let snapshot = $state.raw(null), entries = $state.raw([]);
  let error = $state(false), warning = $state(false), busy = $state(true);
  let dense = $state(prefs.dense), showFilters = $state(false);
  let highlighted = $state(''), pageIndex = $state(0), listLimit = $state(50);
  let inspector = $state(), map = $state(), search = $state();
  let sequence = 0;
  const modes = [['','Neighbors'],['all','Whole graph'],['list','List']];
  const layers = [['','All'],['saved','Saved'],['dream','Dreams']];
  let params = $derived(selection());
  let layer = $derived(params.get('layer') || '');
  let matched = $derived(layer==='dream' ? params.get('matched') || '' : '');
  let type = $derived(params.get('type') || '');
  let predicate = $derived(params.get('predicate') || '');
  let history = $derived(params.has('history'));
  let filters = $derived(Number(!!type) + Number(!!predicate) + Number(history));
  let mode = $derived(params.get('view') || '');
  let source = $derived(params.get('source'));
  let all = $derived(snapshot && network(snapshot,entries,projects,source));
  let predicates = $derived([...new Set(all?.edges.map(e=>e.predicate))].sort((a,b)=>a.localeCompare(b)));
  let view = $derived(all && filterNetwork(all,{layer, type, predicate, history, matched}));
  let edge = $derived(view?.byID.get(params.get('edge')));
  let node = $derived(view?.nodes.get(params.get('node')));
  let center = $derived(edge && !node?.links.includes(edge) ? view.nodes.get(edge.subject) : (node || view?.ranked[0]));
  let missing = $derived((params.has('edge') && !edge) || (params.has('node') && !node));
  let pairs = $derived(center ? neighbors(view,center) : []);
  let saved = $derived(view?.edges.filter(e=>e.origin === 'saved').length || 0);
  let dreams = $derived((view?.edges.length || 0) - saved);
  let pathStart = $derived(view?.nodes.get(params.get('from')));
  let pathEnd = $derived(view?.nodes.get(params.get('to')));

  async function load() {
    const token = ++sequence;
    busy = true;
    const [graph, dreams] = await Promise.allSettled([api.graph(), api.dreamActivity()]);
    if (token !== sequence) return;
    error = graph.status === 'rejected';
    warning = dreams.status === 'rejected';
    snapshot = graph.value || null;
    entries = dreams.value?.entries || [];
    busy = false;
  }
  onMount(() => {
    load();
    const update = e => {
      projects = e.detail.projects || [];
      reset();
    };
    window.addEventListener('project-changed', update);
    return () => { sequence++; window.removeEventListener('project-changed', update); };
  });

  function reset() {
    pageIndex=0;
    highlighted='';
    showFilters=false;
    listLimit=50;
    return choose({}, {reset:true});
  }
  function filter(change) {
    pageIndex=0;
    listLimit=50;
    highlighted='';
    const options = { layer,type,predicate,history,matched, ...change };
    const keep = filterNetwork(all,options).nodes.has(center?.id);
    return choose({ node:keep ? center.id : null, edge:null, from:null, to:null, ...change });
  }
  async function focus(n, next = '') {
    highlighted='';
    pageIndex=0;
    await choose({node:n.id,edge:null,view:next,from:null,to:null});
    await tick();
    if (inspector) inspector.scrollTop = 0;
    if (map?.getBoundingClientRect().top < -30 && !next) map.scrollIntoView({block:'start'});
  }
  async function inspect(e) {
    highlighted='';
    const anchor = e && !center.links.includes(e) ? e.subject : center.id;
    await choose({node:anchor,edge:e?.id});
    await tick();
    if (!inspector) return;
    inspector.scrollTop = 0;
    if (inspector.getBoundingClientRect().top > window.innerHeight * .46) inspector.scrollIntoView({block:'start'});
  }
  async function startPath() {
    await choose({from:center.id, to:null, edge:null, node:center.id, view:null});
    await tick();
    if (map?.getBoundingClientRect().top < 0) map.scrollIntoView({block:'start'});
  }
  function shortcut(event) {
    if (event.key !== '/' || event.metaKey || event.ctrlKey || event.altKey ||
        event.target.matches('input,textarea,select,[contenteditable]') || document.querySelector('[role="dialog"]')) return;
    event.preventDefault();
    search?.start();
  }
</script>

<svelte:head><title>Graph — Rill</title></svelte:head>
<svelte:window onkeydown={shortcut} />

<div class="explorer">
  <PageHeader section="graph" title="Graph">
    <a class="icon dreams" href="/dreams" title="Open Dreams" aria-label="Open Dreams"><MoonStar size={16} /><span>Dreams</span></a>
    <button class="icon" disabled={busy} onclick={load} title="Refresh graph" aria-label="Refresh graph"><Refresh size={16}/></button>
    <DenseToggle {dense} ontoggle={() => { dense = !dense; prefs.dense = dense; }} />
  </PageHeader>
  {#if busy}
    <div class="state" role="status"><div class="spinner"></div>Loading graph…</div>
  {:else if error}
    <div class="state" role="alert">Could not load the graph. <button class="retry" onclick={load}>Retry</button></div>
  {:else}
    <div class="totals" aria-live="polite">
      <b>{count(view.nodes.size,'node')}</b>
      <span><i></i>{count(saved,'saved link')}</span>
      <span><i class="dash"></i>{count(dreams,'dream link')}</span>
      {#if projects.length}<span>in {projects.join(', ')}</span>{/if}
    </div>
    {#if warning}<div role="alert" class="notice">Could not load dream findings. Only saved links are available. <button onclick={load}>Retry</button></div>{/if}
    {#if source}
      <div class="source">
        <a href={memoryHref(source)}>Original · {shortID(source)}</a>
        <span>Only direct mentions, saved links and findings citing this memory.</span>
        <a href={'/dreams?' + new URLSearchParams({source})}>Trace in Dreams</a>
        <button onclick={()=>choose({node:center?.id, history:history?'1':''}, {reset:true})}>Expand to full graph</button>
      </div>
    {/if}
    <div class="tools">
      <NodeSearch bind:this={search} nodes={view.ranked} pick={n=>focus(n)} />
      <div class="segment layers" role="group" aria-label="Link origin">
        {#each layers as [id,name]}
          <button aria-pressed={layer === id} onclick={()=>filter({layer:id,matched:null})}>{name}</button>
        {/each}
      </div>
      <button class="filters" class:active={filters || showFilters} aria-expanded={showFilters} onclick={()=>showFilters=!showFilters}>
        <Sliders size={16}/><span>Filters</span>{#if filters}<b>{filters}</b>{/if}
      </button>
    </div>
    {#if showFilters}
      <div class="filterbar">
        <label>Touches
          <select value={type} onchange={e=>filter({type:e.currentTarget.value})}>
            <option value="">Any type</option>
            {#each [...ENTITY_TYPES,'phrase'] as id}<option value={id}>{id === 'phrase' ? 'Dream phrase' : label(id)}</option>{/each}
          </select>
        </label>
        <label>Relationship
          <select value={predicate} onchange={e=>filter({predicate:e.currentTarget.value})}>
            <option value="">Any relationship</option>
            {#each predicates as p}<option value={p}>{p.replaceAll('_',' ')}</option>{/each}
          </select>
        </label>
        <label class="check"><input type="checkbox" checked={history} onchange={e=>filter({history:e.currentTarget.checked ? '1' : ''})} />Include history</label>
        <button class="retry" onclick={reset}>Reset</button>
      </div>
    {/if}
    {#if layer==='dream' && !warning}
      <div class="matches" role="group" aria-label="Ends matching saved entities">
        <span>Ends matching a saved name or alias</span>
        {#each Object.entries(view.matches) as [id,n]}
          <button aria-pressed={matched===id} disabled={!n && matched!==id}
            onclick={()=>filter({matched:matched===id?'':id})}>{label(id)} <b>{n.toLocaleString()}</b></button>
        {/each}
      </div>
    {/if}
    {#if missing}
      <div class="notice" role="status">That selection is unavailable here. Check the project or filters. <button onclick={reset}>Clear selection</button></div>
    {/if}
    {#if center}
      <div class="workbench">
        <div class="map" bind:this={map}>
          <div class="switcher">
            <div class="segment views" role="group" aria-label="Graph view">
              {#each modes as [id,name]}
                <button aria-pressed={!pathStart && mode===id} onclick={()=>choose({view:id,from:null,to:null})}>{name}</button>
              {/each}
            </div>
            <button class="icon" class:active={pathStart} title="Find a path" aria-label="Find a path" onclick={startPath}><Route size={17} /></button>
          </div>
          <div class="scene" class:plain={mode==='list' || pathStart}>
            {#if pathStart}
              <Path {view} start={pathStart} end={pathEnd} {edge} {focus} {inspect} />
            {:else if mode === 'all'}
              <Overview {view} {center} select={n=>focus(n,'all')} {focus} />
            {:else if mode === 'list'}
              <div class="node-list" class:dense>
                {#each view.ranked.slice(0,listLimit) as n (n.id)}
                  <button style:--tone={nodeColor(n.type)} class:selected={n.id===center.id} onclick={()=>focus(n,'list')}>
                    <NodeIcon type={n.type} />
                    <span class="node-name">{n.name}<small>{n.type === 'phrase' ? 'Dream phrase' : label(n.type)}</small></span>
                    <span>{count(n.degree,'link')}</span>
                    <ChevronRight size={15}/>
                  </button>
                {/each}
                {#if view.ranked.length > listLimit}
                  <button class="retry" onclick={()=>listLimit+=50}>Show more nodes</button>
                {/if}
              </div>
            {:else}
              {#key center.id}
                <Neighborhood {center} {pairs} {edge} {focus} {inspect} {highlighted} bind:pageIndex/>
              {/key}
            {/if}
          </div>
        </div>
        <aside bind:this={inspector} aria-label="Graph inspector">
          {#key center.id}
            <Inspector {view} {center} {pairs} {edge} {inspect} focus={n=>focus(n)} bind:highlighted {dense} findPath={startPath}/>
          {/key}
        </aside>
      </div>
      <div class="legend">
        {#each [...ENTITY_TYPES,'phrase'] as id}
          {#if view.ranked.some(n=>n.type===id)}
            <button class:on={type===id} onclick={()=>filter({type:type===id?'':id})} aria-pressed={type===id}
              style:--tone={nodeColor(id)}><span class:phrase={id==='phrase'}></span>{id==='phrase' ? 'Dream phrase' : label(id)}</button>
          {/if}
        {/each}
      </div>
      <details class="guide">
        <summary>How to read this graph</summary>
        <p>Arrows run from subject to object. Solid links were saved in the graph. Dashed links come from published interpretations. An amber dashed link flags a conflict. Select a link to read its evidence.</p>
        <p>A dream can match a saved name or alias only when it identifies one entity. Other phrases stay separate within each project. In Dreams, choose Both, One or Neither to filter by how many ends matched. A date or preference can be useful even if it has no saved entity. The map never merges records.</p>
        <p>Use the sidebar for projects. Links follow their source memory, and links without a source are global. History includes closed relationships and earlier accounts. Withdrawn findings and forgotten sources are omitted.</p>
        <p>Press / to find a node. Drag the background to pan. Pinch, use Ctrl or ⌘ with the wheel, or use the zoom buttons. The center button resets the view.</p>
      </details>
    {:else}
      <div class="state">
        <Waypoints size={29}/>
        {#if source && !filters && !layer && !projects.length}
          <strong>No current connections for this memory.</strong>
          <span>A searchable note can have no graph links. Try History or check the review trace.</span>
          <button class="retry" onclick={()=>filter({history:'1'})}>Include history</button>
        {:else if filters || layer || projects.length}
          <strong>No nodes in this view.</strong>
          <span>{projects.length ? 'Try All projects in the sidebar or clear the graph filters.' : 'Try a different type or link origin.'}</span>
          {#if filters || layer}<button class="retry" onclick={reset}>Clear filters</button>{/if}
        {:else}
          <strong>No graph connections yet.</strong>
          <span>Saved entities and published dream relationships will appear here.</span>
          <a href="/memories">Browse memories</a>
        {/if}
      </div>
    {/if}
  {/if}
</div>

<style>
  .explorer { max-width:1760px; margin:0 auto; min-width:0; }
  .icon, .tools, .totals, .totals span, .segment, .filters, .filterbar, .switcher, .legend, .legend button { display:flex; align-items:center; }
  button { cursor:pointer; }
  .icon,.filters { color:var(--text-dim); justify-content:center; border-radius:var(--radius); gap:.45rem; }
  .icon { height:34px; min-width:34px; }
  .icon:hover,.icon.active,.filters:hover,.filters.active { background:var(--accent-bg); color:var(--accent-hi); }
  .dreams { font-size:.82rem; font-weight:550; padding:0 .55rem; }
  .totals { font-size:.82rem; gap:.35rem 1.1rem; margin:-.38rem 0 1.15rem; color:var(--text-dim); flex-wrap:wrap; font-variant-numeric:tabular-nums; }
  .totals b { color:var(--text); font-weight:550; }
  .totals span { gap:.42rem; overflow-wrap:anywhere; }
  .totals i { display:inline-block; width:20px; border-top:2px solid var(--accent); }
  .totals i.dash { border-top:2px dashed var(--k-identity); }
  .tools, .filterbar { gap:.7rem; margin-bottom: .9rem; }
  .filters { border:1px solid var(--border-strong); height:40px; padding:0 .85rem; font-size:.82rem; background:var(--surface); }
  .segment { gap:2px; padding:3px; border:1px solid var(--border); background:var(--surface); border-radius:var(--radius); }
  .segment button { font-size:.81rem; font-weight:520; padding:0 .85rem; height:32px; color:var(--text-dim); border-radius:calc(var(--radius) - 3px); }
  .segment button:hover { color:var(--text); }
  .segment button[aria-pressed=true] { background:var(--surface-3); box-shadow:0 1px 3px color-mix(in oklab,var(--bg) 50%,transparent); color:var(--text); }
  .filterbar { flex-wrap:wrap; font-size:.78rem; color:var(--text-dim); gap:.7rem 1rem; }
  .filterbar label { display:flex; align-items:center; gap:.5rem; max-width:100%; }
  select { min-width:0; max-width:230px; background:var(--surface); color:var(--text); border:1px solid var(--border-strong); border-radius:var(--radius); height:36px; padding:0 .5rem; }
  .check { cursor:pointer; }
  .check input { accent-color:var(--accent); width:16px; height:16px; }
  .workbench { display:grid; grid-template-columns:minmax(0,1fr) clamp(310px,28vw,400px); border:1px solid var(--border-strong); border-radius:calc(var(--radius) + 4px); overflow:hidden; background:var(--surface); }
  .map, aside { height:clamp(520px,calc(100svh - 265px),980px); min-width:0; scroll-margin-top:1rem; }
  .map { display:grid; grid-template-rows:auto minmax(0,1fr); background:radial-gradient(ellipse at 50% 51%,color-mix(in oklab,var(--accent-bg) 28%,transparent),transparent 68%),radial-gradient(circle at 1px 1px, color-mix(in oklab,var(--border-strong) 63%,transparent) .8px,transparent 1px) 0 0/20px 20px; }
  .switcher { padding:12px; gap:.4rem; justify-content:space-between; }
  .switcher .icon { background:var(--surface); border:1px solid var(--border); }
  .switcher .icon:hover { border-color:var(--accent-line); color:var(--accent-hi); }
  .views button { font-size:.76rem; height:28px; padding:0 .68rem; }
  .views { background:var(--surface-2); }
  .scene { min-height:0; min-width:0; container-type:inline-size; }
  .plain { background:var(--surface); }
  aside { overflow:auto; border-left:1px solid var(--border-strong); scrollbar-width:thin; }
  .node-list { overflow:auto; height:100%; }
  .node-list button { width:100%; border-top:1px solid var(--border); display:flex; gap:.65rem; align-items:center; padding:.85rem 1rem; color:var(--text-dim); font-size:.8rem; }
  .node-list.dense button { padding:.5rem 1rem; }
  .node-list button:hover { background:var(--surface-2); }
  .node-list button.selected { background:var(--accent-bg); }
  .node-list button :global(svg:first-child) { color:var(--tone); }
  .node-name { color:var(--text); flex:1; text-align:left; min-width:0; overflow-wrap:anywhere; font-size:.88rem; }
  .node-name small { display:block; color:var(--text-dim); }
  .legend { margin:.65rem 0; gap:.15rem .38rem; flex-wrap:wrap; }
  .legend button { gap:.38rem; padding:.25rem .4rem; color:var(--text-dim); font-size:.75rem; border-radius:var(--radius-sm); }
  .legend button:hover,.legend button.on { background:var(--surface-3); color:var(--text); }
  .legend span { background:var(--tone); border-radius:50%; width:9px; height:9px; }
  .legend .phrase { border:1.5px dashed var(--tone); background:transparent; }
  .guide { color:var(--text-dim); font-size:.78rem; max-width:85ch; margin-top:.3rem; }
  .guide summary { cursor:pointer; }
  .guide p { margin:.6rem 0; }
  .matches { display:flex; align-items:center; flex-wrap:wrap; gap:.38rem; color:var(--text-dim); font-size:.77rem; margin:0 0 .85rem; }
  .matches span { margin-right:.4rem; }
  .matches button { border:1px solid var(--border-strong); border-radius:999px; min-height:32px; padding:0 .75rem; }
  .matches b { color:var(--text); font-weight:550; font-variant-numeric:tabular-nums; margin-left:.25rem; }
  .matches button:disabled { opacity:.6; cursor:default; }
  .matches button:enabled:hover, .matches button[aria-pressed=true] { color:var(--accent-hi); background:var(--accent-bg); border-color:var(--accent-line); }
  .state { min-height:40vh; display:flex; flex-direction:column; justify-content:center; align-items:center; gap:.8rem; font-size:.9rem; text-align:center; color:var(--text-dim); }
  .notice { padding:.7rem 1rem; font-size:.82rem; color:var(--warning); border-radius:var(--radius); margin-bottom:.8rem; background:var(--warning-bg); }
  .source { display:flex; align-items:center; gap:.4rem 1rem; flex-wrap:wrap; color:var(--text-dim); padding:.65rem 1rem; margin-bottom:.85rem; background:var(--surface-2); border-radius:var(--radius); font-size:.8rem; overflow-wrap:anywhere; }
  .source a,.source button { display:inline-flex; align-items:center; color:var(--accent-hi); font-weight:550; }
  .source button { margin-left:auto; }
  @media(max-width:768px), (pointer:coarse) { .source a, .source button { min-height:44px; } }
  .retry, .notice button { color:var(--accent-hi); font-weight:550; }
  @media(min-width:769px) and (max-width:1110px) {
    .workbench { grid-template-columns:minmax(0,1fr) 290px; }
    .tools { flex-wrap:wrap; }
  }
  @media(max-width:960px) {
    .workbench { grid-template-columns:1fr; }
    .map { height:clamp(440px,60svh,615px); }
    aside { border-left:none; border-top:1px solid var(--border-strong); height:auto; max-height:68svh; }
  }
  @media(max-width:768px), (pointer:coarse) {
    .icon,.filters, .legend button, .filterbar label, select { min-height:44px; min-width:44px; }
    .segment button,.matches button { min-height:44px; }
    .map,aside { scroll-margin-top:3rem; }
  }
  @media(max-width:650px) {
    .matches span { flex-basis:100%; }
    .matches button { padding:0 .52rem; flex:auto; }
    .tools { display:grid; grid-template-columns:1fr auto; gap:.6rem; margin-bottom:.65rem; }
    .layers { order:3; grid-column:span 2; }
    .layers button { flex:1; }
    .filterbar { gap:.4rem .8rem; }
    .filterbar select { font-size:16px; max-width:100%; }
    .filterbar label:not(.check) { width:100%; }
    .filterbar select { flex:1; }
    .dreams span { display:none; }
    .explorer :global(.ph-actions) { gap:.1rem; }
    .totals { font-size:.76rem; gap:.18rem .72rem; margin-bottom:.9rem; }
    .totals i { width:14px; }
    .map { height:clamp(418px,55svh,530px); }
    .switcher { padding:8px; }
    .views button { padding:0 .56rem; }
    aside { max-height:none; }
  }
  @media(max-width:410px) {
    .filters span { display:none; }
    .filters { padding:0 .6rem; }
    .views button { font-size:.72rem; padding:0 .44rem; }
    .totals { gap:.25rem .56rem; }
    .totals i { width:12px; }
  }
  @media(max-width:365px) {
    .map { height:490px; }
  }
</style>
