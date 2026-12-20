<script>
  import { choose } from '#lib/explore/location.js';
  import { findPath } from '#lib/explore/network.js';
  import { count, nodeColor } from '#lib/explore/shared.js';
  import NodeIcon from '#lib/explore/NodeIcon.svelte';
  import NodeSearch from './NodeSearch.svelte';
  import Crosshair from '@lucide/svelte/icons/crosshair';
  let { view, start, end, edge, focus, inspect } = $props();
  let path = $derived(end && findPath(view, start.id, end.id));
</script>

{#snippet vertex(n)}
  <button class="stop" style:--tone={nodeColor(n.type)} onclick={()=>focus(n)} title={'Focus on ' + n.name}>
    <NodeIcon type={n.type} /><b>{n.name}</b><Crosshair size={14}/>
  </button>
{/snippet}

<div class="path">
  <h2>Find a path</h2>
  <p>From <strong>{start.name}</strong>. Follow links in either direction. Arrows show how each relationship was recorded.</p>
  <NodeSearch nodes={view.ranked} exclude={start.id} placeholder="Find a destination" pick={n=>choose({to:n.id,edge:null})} />
  {#if end && !path}
    <p role="status">No path to <strong>{end.name}</strong> with the current filters. Try another destination or include more links.</p>
  {:else if path}
    <p role="status">Shortest path · {count(path.length,'link')} · {path.filter(step=>step.edge.finding).length} from dreams</p>
    {@render vertex(start)}
    {#each path as step}
      {@const e=step.edge}
      <button class="step" class:active={e===edge} class:dream={e.finding} class:conflict={e.conflict} onclick={()=>inspect(e)}>
        <span>{e.subject === step.prev ? '↓' : '↑'}</span>
        {e.predicate.replaceAll('_',' ')}
        <small>{e.conflict ? 'Conflict' : e.finding ? 'Dream' : 'Saved'}{e.active ? '' : ' · History'}</small>
      </button>
      {@render vertex(view.nodes.get(step.next))}
    {/each}
  {/if}
</div>

<style>
  .path { height:100%; overflow:auto; padding:1rem 1.25rem 2rem; overflow-wrap:anywhere; }
  h2 { color:var(--text); margin-bottom:.25rem; }
  p { margin:0 0 .75rem; color:var(--text-dim); font-size:.84rem; }
  p[role] { margin: 1rem 0; }
  button { display:flex; text-align:left; align-items:center; gap:.7rem; padding:.58rem .8rem; border-radius:var(--radius); cursor:pointer; min-height:44px; width:100%; }
  button :global(svg) { color:var(--tone); flex:none; }
  b { flex:1; font-weight:550; }
  .stop { background:var(--surface-2); border:1px solid var(--border-strong); }
  .step { color:var(--text-dim); font-size:.81rem; }
  .step span { font-size:1.1rem; }
  .step small { margin-left:auto; font-size:.75rem; }
  .dream { color:var(--k-identity); }
  .conflict { color:var(--warning); }
  button:hover,button.active { background:var(--accent-bg); color:var(--text); }
</style>
