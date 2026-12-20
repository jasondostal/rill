<script>
  import ArrowLeft from '@lucide/svelte/icons/arrow-left';
  import ArrowRight from '@lucide/svelte/icons/arrow-right';
  import ArrowUpRight from '@lucide/svelte/icons/arrow-up-right';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import Crosshair from '@lucide/svelte/icons/crosshair';
  import MoonStar from '@lucide/svelte/icons/moon-star';
  import FileText from '@lucide/svelte/icons/file-text';
  import Search from '@lucide/svelte/icons/search';
  import NodeIcon from '#lib/explore/NodeIcon.svelte';
  import Evidence from '#lib/explore/Evidence.svelte';
  import Original from '#lib/explore/Original.svelte';
  import { entityHref, memoryHref } from '#lib/memory.js';
  import { count, date, detailsHref, label, nodeColor, normalize, shortID } from '#lib/explore/shared.js';
  import { citationIDs } from '#lib/explore/network.js';

  let { view, center, pairs, edge, inspect, focus, highlighted = $bindable(''), dense, findPath } = $props();
  let query = $state(''), limit = $state(30), sources = $state(false);
  let ids = $derived(citationIDs(center).sort((a,b) =>
    (view.sources[b]?.created_at || '').localeCompare(view.sources[a]?.created_at || '')));
  let links = $derived.by(() => {
    const term = normalize(query);
    return pairs.flatMap(({node, edges}) => edges
      .filter(e => !term || normalize([node.name, ...(node.aliases || []), e.predicate.replaceAll('_',' '), e.project, e.finding?.text].join(' ')).includes(term))
      .map(e => ({ node, e })));
  });
  function choose(e) {
    highlighted = '';
    inspect(e);
  }
</script>

{#snippet nodeButton(node)}
  <button class="endpoint" onclick={() => focus(node)} style:--tone={nodeColor(node.type)} title={'Focus on ' + node.name}>
    <span class="symbol"><NodeIcon type={node.type} /></span><strong>{node.name}</strong><Crosshair size={14} />
  </button>
{/snippet}

{#if edge}
  <div class="back">
    <button onclick={() => choose(null)}><ArrowLeft size={15} /> <span>{center.name}</span></button>
  </div>
  <div class="block detail">
    <div class="meta">
      {#if edge.finding}<b class="dream"><MoonStar size={14} /> Dream finding</b>{:else}<b>Saved link</b>{/if}
      <span>{edge.project || 'Global'}</span>
      {#if !edge.active}<b class="warn">{edge.valid_from && Date.parse(edge.valid_from) > Date.now() ? 'Upcoming' : 'Historical'}</b>{/if}
    </div>
    <div class="triple">
      {@render nodeButton(view.nodes.get(edge.subject))}
      <div class="verb"><span>↓</span>{edge.predicate.replaceAll('_',' ')}</div>
      {@render nodeButton(view.nodes.get(edge.object))}
    </div>
    {#if edge.finding}
      {@const f = edge.finding}
      <div class="meta"><span>{label(f.section)}</span><b class:warn={edge.conflict}>{edge.conflict ? 'Unresolved conflict' : label(f.kind)}</b></div>
      <p class="point">{f.text}</p>
      {@const a = view.nodes.get(edge.subject)}
      {@const b = view.nodes.get(edge.object)}
      {#if a.type==='phrase' && b.type==='phrase'}
        <p>Both ends use wording from the review. Neither matched a unique saved name or alias.</p>
      {:else if a.type==='phrase' || b.type==='phrase'}
        <p>{a.type==='phrase'?b.name:a.name} matched a saved entity. The other end is a phrase from the review.</p>
      {/if}
      {#if f.relation.subject !== a.name || f.relation.object !== b.name}
        <p>The review used “{f.relation.subject}” and “{f.relation.object}”.</p>
      {/if}
      <a href={detailsHref(f)} class="follow">Open in Dreams <ArrowUpRight size={15} /></a>
      <h3>Evidence</h3>
      <Evidence finding={f} entry={edge.entry} />
    {:else}
      <dl>
        <dt>Valid from</dt><dd>{date(edge.valid_from,true)}</dd>
        {#if edge.valid_until}<dt>Until</dt><dd>{date(edge.valid_until,true)}</dd>{/if}
        {#if edge.valence}<dt>Valence</dt><dd>{label(edge.valence)}</dd>{/if}
        {#if edge.role_title}<dt>Role</dt><dd>{edge.role_title}</dd>{/if}
        <dt>Link weight</dt><dd>{+edge.weight.toFixed(3)}</dd>
      </dl>
      <h3>Source</h3>
      {#if edge.source}
        <Original id={edge.source} />
        <a class="follow" href={'/dreams?' + new URLSearchParams({source:edge.source})}>Find reviews of this memory <ArrowUpRight size={14}/></a>
      {:else}
        <p>This relationship was saved without a source memory.</p>
      {/if}
    {/if}
  </div>
{:else}
  <div class="block head" style:--tone={nodeColor(center.type)}>
    <div class="meta">
      <b class="type"><NodeIcon type={center.type} size={15} /> {center.type === 'phrase' ? 'Dream phrase' : label(center.type)}</b>
      {#if center.promoted}<span>Promoted</span>{/if}
      {#if center.type !== 'phrase'}<a class="open" href={entityHref(center)}>Open entity <ArrowUpRight size={14} /></a>{/if}
    </div>
    <h2>{center.name}</h2>
    {#if center.aliases?.length}<p>Also known as {center.aliases.join(' · ')}</p>{/if}
    {#if center.type === 'phrase'}
      <p>{center.ambiguous ? 'This name matches several entities.' : 'No unique saved entity matches this wording.'} Shown as a phrase in {center.project || 'global reviews'}.</p>
    {/if}
    <div class="summary">{count(pairs.length, 'neighbor')} · {count(center.degree,'link')} · {count(ids.length,'source')}</div>
    {#if findPath && center.degree > 0}<button class="path" onclick={findPath}>Find a path from here <ArrowRight size={14} /></button>{/if}
  </div>
  <div class="tabs">
    <button aria-pressed={!sources} onclick={()=>{sources=false;limit=30;}}>Links <span>{center.degree}</span></button>
    <button aria-pressed={sources} onclick={()=>{sources=true;limit=30;}}>Sources <span>{ids.length}</span></button>
  </div>
  {#if sources}
    {#each ids.slice(0,limit) as id}
      {@const source = view.sources[id]}
      <a class="source" href={memoryHref(id)}>
        <FileText size={16} />
        <span>{source ? (source.project || 'Global') + ' · ' + label(source.kind) : 'Dream citation'}
          <small>{source ? date(source.created_at) + ' · ' : ''}{shortID(id)}</small>
        </span>
        <ArrowUpRight size={14} />
      </a>
    {:else}
      <p class="block">This node has no linked source memories.</p>
    {/each}
  {:else}
    {#if center.degree > 8}
      <label class="field"><Search size={15} /><input type="search" bind:value={query} oninput={()=>limit=30} placeholder="Filter links" aria-label="Filter links" /></label>
    {/if}
    <div class="links" class:dense>
      {#each links.slice(0,limit) as {node,e} (e.id)}
        {@const outgoing = e.subject === center.id}
        <div class="row" class:highlight={highlighted === e.id} style:--tone={nodeColor(node.type)}>
          <button class="link" onclick={() => choose(e)}
            onmouseenter={()=>highlighted=e.id} onmouseleave={()=>highlighted=''}
            onfocus={()=>highlighted=e.id} onblur={()=>highlighted=''}
            aria-label={'Inspect link ' + (outgoing ? center.name : node.name) + ' ' + e.predicate + ' ' + (outgoing ? node.name : center.name)}>
            <span class="symbol"><NodeIcon type={node.type} size={15} /></span>
            <span class="name">
              <strong>{node.name}</strong>
              <small class:warn={e.conflict}>
                {#if outgoing}<ArrowRight size={13} />{:else}<ArrowLeft size={13} />{/if}
                {e.predicate.replaceAll('_',' ')}{!e.active ? ' · History' : ''}{e.conflict ? ' · Conflict' : ''}
              </small>
            </span>
            {#if e.finding}<span class="dream" title="Dream finding"><MoonStar size={14} /></span>{/if}
          </button>
          <button class="jump" title={'Focus on ' + node.name} aria-label={'Go to ' + node.name} onclick={()=>focus(node)}><ChevronRight size={16} /></button>
        </div>
      {:else}
        <p class="block">{query ? 'No links match. Clear this filter to see them all.' : 'No links in this view. Check sources or try another node.'}</p>
      {/each}
    </div>
  {/if}
  {#if (sources ? ids : links).length > limit}
    <button class="more" onclick={()=>limit+=30}>Show more</button>
  {/if}
{/if}

<style>
  .block { padding: 1.1rem 1.15rem; font-size:.83rem; overflow-wrap:anywhere; }
  button, a { cursor:pointer; }
  button, .meta, .meta b, a, .symbol, .row, small, .tabs, .verb, .field { display:flex; align-items:center; gap:.42rem; min-width:0; }
  .block :global(svg), .row :global(svg), .source :global(svg), .symbol { flex-shrink:0; }
  .meta { gap:.5rem; flex-wrap:wrap; color:var(--text-dim); font-size:.75rem; }
  .meta b { font-weight:600; }
  .meta b.type { color:var(--tone); }
  .meta a { margin-left:auto; font-size:.76rem; }
  .open, .follow, .path { color:var(--accent-hi); }
  .follow, .path { margin-top:.45rem; min-height:30px; font-size:.8rem; font-weight:550; }
  .open:hover,.follow:hover, .path:hover { text-decoration:underline; }
  .head h2 { font-size:1.32rem; color:var(--text); margin:.45rem 0 .3rem; line-height:1.25; }
  h3 { margin:1.2rem 0 .5rem; font-size:.74rem; }
  .block p { color:var(--text-dim); line-height:1.5; margin:.3rem 0; }
  .summary { color:var(--text-dim); font-size:.77rem; margin-top:.38rem; font-variant-numeric:tabular-nums; }
  .tabs { gap:1.1rem; padding:0 1.1rem; border-bottom:1px solid var(--border); }
  .tabs button { min-height:36px; font-weight:550; padding:0 .12rem; font-size:.81rem; border-bottom:2px solid transparent; color:var(--text-dim); }
  .tabs button[aria-pressed=true] { color:var(--text); border-color:var(--accent); }
  .tabs span { color:var(--text-dim); font: .7rem var(--font-mono); }
  .field { color:var(--text-dim); gap:.5rem; padding:.42rem .65rem; margin:.85rem 1rem .4rem; border:1px solid var(--border); border-radius:var(--radius); background:var(--bg); }
  .field:focus-within { border-color:var(--accent); }
  input { width:100%; outline:0; font-size:.8rem; min-width:0; color:var(--text); }
  .row, .source { gap:0; border-bottom:1px solid var(--border); padding:0 .25rem 0 1rem; }
  .source { gap:.7rem; padding:.75rem 1rem; color:var(--text); }
  .source span { flex:1; font-size:.83rem; overflow-wrap:anywhere; }
  .row:hover,.row.highlight,.source:hover { background:var(--surface-2); }
  .link, .endpoint { flex:1; gap:.7rem; color:var(--text); font-size:.84rem; text-align:left; padding:.78rem 0; }
  .dense .link { padding:.48rem 0; }
  .name, .endpoint strong { flex:1; min-width:0; overflow-wrap:anywhere; }
  strong { font-weight:550; line-height:1.3; }
  .jump { padding:.5rem .72rem; align-self:stretch; color:var(--text-dim); }
  .jump:hover, .endpoint:hover { background:var(--accent-bg); color:var(--accent-hi); }
  .symbol { display:grid; place-items:center; background:color-mix(in oklab,var(--tone) 13%,transparent); color:var(--tone); border-radius:var(--radius); width:30px; height:30px; }
  small { font-size:.74rem; line-height:1.4; color:var(--text-dim); gap:.3rem; margin-top:.12rem; overflow-wrap:anywhere; }
  .more { justify-content:center; color:var(--accent-hi); width:100%; height:46px; }
  .warn { color:var(--warning); }
  .dream { color:var(--k-identity); }
  .back { padding:.32rem 1rem; border-bottom:1px solid var(--border); }
  .back button { color:var(--text-dim); max-width:100%; height:36px; font-size:.8rem; }
  .back button:hover { color:var(--text); }
  .back span { white-space:nowrap; overflow:hidden; text-overflow:ellipsis; }
  .triple { margin:.85rem 0 1rem; }
  .verb { padding:.15rem .5rem; gap:.82rem; color:var(--text-dim); font-size:.78rem; }
  .verb span { font-size:1rem; }
  .endpoint { padding:.5rem; border:1px solid var(--border); width:100%; border-radius:var(--radius); background:var(--surface-2); }
  .block p.point { color:var(--text); font-size:.92rem; margin:.55rem 0; }
  dl { display:grid; grid-template-columns:auto 1fr; gap:.4rem 1rem; font-size:.8rem; }
  dt { color:var(--text-dim); }
  dd { text-align:right; }
  @media(max-width:768px), (pointer:coarse) {
    .tabs button,.jump,.path,.follow,.back button,.open { min-height:44px; }
    .jump { min-width:44px; justify-content:center; }
    input { font-size:16px; }
  }
</style>
