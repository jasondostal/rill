<script>
  import { ENTITY_TYPES } from '#lib/colors.js';
  import { memoryHref, recordKey } from '#lib/memory.js';
  import { graphHref, label, shortID } from '#lib/explore/shared.js';
  let { trace, strategy, hit, filtered = false } = $props();
  const names = {
    graph:'Graph', local:'Local passages', semantic:'Similarity', keyword:'Keywords',
    evidence:'Reviewed evidence', literal:'Exact phrase', consolidation:'Review lookup'
  };
  function title(key) { return names[key] || label(key); }

  // The server's trace is display text. Make recognized record references
  // navigable and preserve unfamiliar steps verbatim.
  function steps(signal) {
    return signal.via.split(' / ').map(part=>{
      const table=part.split(':',1)[0];
      if (table==='memory') return {name:'Source '+shortID(part), href:memoryHref(part)};
      if (table==='dream_page'||table==='dream_run') {
        return {name:'Review '+shortID(part), href:'/dreams?' + new URLSearchParams({run:part})};
      }
      if (ENTITY_TYPES.includes(table)) return {name:recordKey(part), href:graphHref({id:part})};
      if (signal.channel==='graph' && part.includes(':')) {
        const edge = part.split(' (')[0];
        return {name:part.replace(edge,table.replaceAll('_',' ')), href:'/graph?' + new URLSearchParams({edge})};
      }
      return {name:part};
    });
  }
</script>

{#if trace}
  <details class="trace">
    <summary>How Rill searched</summary>
    <div class="signals">
      {#each Object.entries(trace.candidates || {}) as [k,total]}
        <span>{title(k)} <strong>{total}</strong></span>
      {/each}
    </div>
    {#if trace.unavailable?.length}
      <p class="warn">Unavailable during this search · {trace.unavailable.map(title).join(', ')}</p>
    {/if}
    {#if strategy==='auto'}
      <p>Counts show candidates from each route before combining duplicates. Reciprocal rank fusion gives more weight to higher ranks. Validity, direct matches and supporting evidence can change the final order.</p>
      {#if filtered}<p>Filtering by kind or author skips interpretations that may combine different kinds or authors.</p>{/if}
      {#if trace.included_source}<a href={memoryHref(trace.included_source)}>View the source included to support the leading finding</a>{/if}
    {:else}
      <p>This search uses only the stored wording. Use Automatic to follow graph links and reviewed evidence.</p>
    {/if}
  </details>
{:else if hit?.signals?.length}
  <details class="why">
    <summary>Why this result? <span>{hit.signals.map(s=>title(s.channel)).join(' · ')}</span></summary>
    {#each hit.signals as signal}
      <div class="signal">
        <strong>{title(signal.channel)} · #{signal.rank}</strong>
        {#if signal.via}
          <div class="steps">
            {#each steps(signal) as part,i}
              {#if i} → {/if}
              {#if part.href}<a href={part.href}>{part.name}</a>{:else}{part.name}{/if}
            {/each}
          </div>
        {/if}
      </div>
    {/each}
    {#if hit.score && strategy==='auto'}
      <p>Fusion score {hit.score.toFixed(5)} · Higher scores reflect stronger ranking votes. Scores do not measure truth.</p>
    {/if}
  </details>
{/if}

<style>
  details { font-size:.8rem; color:var(--text-dim); overflow-wrap:anywhere; }
  summary { cursor:pointer; font-weight:550; color:var(--text); }
  summary span { padding-left:.38rem; color:var(--text-dim); font-weight:400; }
  .trace { border:1px solid var(--border); background:var(--surface); border-radius:var(--radius); padding:.65rem .8rem; margin:.65rem 0; }
  .signals,.signal { display:flex; gap:.4rem 1rem; flex-wrap:wrap; margin-top:.5rem; }
  .signals span { background:var(--surface-3); border-radius:var(--radius-sm); padding:.2rem .5rem; }
  strong { color:var(--text); font-weight:550; }
  .signals strong { margin-left:.3rem; }
  p { margin-top:.45rem; max-width:90ch; }
  .warn { color:var(--warning); }
  .why { padding:.38rem .7rem .6rem; }
  .why[open] { background:var(--surface-2); }
  .why summary { font-size:.77rem; }
  a { color:var(--accent-hi); }
  a:hover { text-decoration:underline; }
  @media(max-width:768px), (pointer:coarse) { summary { min-height:44px; padding:.55rem 0; } }
</style>
