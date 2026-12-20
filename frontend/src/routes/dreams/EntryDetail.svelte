<script>
  import ArrowUpRight from '@lucide/svelte/icons/arrow-up-right';
  import Waypoints from '@lucide/svelte/icons/waypoints';
  import ArrowRight from '@lucide/svelte/icons/arrow-right';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import EyeOff from '@lucide/svelte/icons/eye-off';
  import Eye from '@lucide/svelte/icons/eye';
  import { memoryHref } from '#lib/memory.js';
  import { date, count, label, relationHref, evidence, shortID } from '#lib/explore/shared.js';
  import { entryNames, salience, usd, reviewDescription } from '#lib/explore/dreams.js';
  import Evidence from '#lib/explore/Evidence.svelte';

  let { entry, finding, showFinding, showRun, manage, changeVisibility, saving } = $props();
  let confirm = $state(false);
  let citations = $derived(finding ? evidence(finding) : []);
  let other = $derived((entry.findings || []).filter(f=>f.id!==finding?.id));
  let manual = $derived(entry.type==='briefing');
  let handoff = $derived(entry.type==='handoff' || entry.overview);
  let primary = $derived(handoff ? 'Handoff' : manual ? 'Briefing' : 'Review');
  let rejected = $derived(entry.rejected || 0);
</script>

{#if finding}
  <div class="meta">
    <span>{entry.project || 'Global'}</span>
    <span>{label(finding.section)}</span>
    <span class:warn={finding.kind==='conflict'}>{finding.kind==='conflict' ? 'Unresolved conflict' : label(finding.kind)}</span>
    {#if finding.historical}<b>Earlier account</b>{/if}
  </div>
  <h2>{finding.scope}</h2>
  <p class="claim">{finding.text}</p>
  {#if finding.kind==='conflict'}
    <p class="notice">These sources disagree. Check both accounts before relying on this finding.</p>
  {:else if finding.historical}
    <p class="notice">This describes an earlier state. Check the most recent source before acting on it.</p>
  {/if}
  {#if finding.relation}
    <a class="relation" href={relationHref(finding)} title="Inspect this relationship in Graph">
      <Waypoints size={17} />
      <span class="tuple">
        <strong>{finding.relation.subject}</strong>
        <span><ArrowRight size={13}/>{finding.relation.predicate.replaceAll('_',' ')}<ArrowRight size={13}/></span>
        <strong>{finding.relation.object}</strong>
      </span>
      <span class="open">Graph <ArrowUpRight size={14}/></span>
    </a>
  {/if}
  {#if finding.salience}
    <p class="salience"><strong>{label(finding.salience)}</strong> · {salience[finding.salience]}</p>
  {/if}
  <div class="heading">
    <h3>Evidence</h3>
    <span>{count(new Set(citations.map(q=>q.id)).size,'source')}</span>
  </div>
  <Evidence {finding} {entry}/>
  <div class="footer">
    <span>Published {date(entry.published_at, true)}</span>
    <button class="read-run" onclick={()=>showRun(entry)}>{manual ? 'Inspect briefing' : 'Inspect review'} <ChevronRight size={15}/></button>
  </div>
{:else}
  <div class="meta">
    <span>{entry.project || 'Global'}</span>
    <span>{entry.hidden ? 'Hidden' : 'Published'}</span>
  </div>
  <h2>{entryNames[entry.type] || primary}</h2>
  <p class="sub">{date(entry.published_at,true)}</p>
  {#if entry.hidden}
    <p class="notice">These findings and dependent summaries are withheld. The original memories are still searchable.</p>
  {:else}
    <p class="sub">{reviewDescription(entry)}</p>
    <dl>
      <dt>Model</dt><dd>{entry.model || 'Unreported'}</dd>
      {#if entry.provider}<dt>Provider</dt><dd>{entry.provider}</dd>{/if}
      <dt>Review version</dt><dd>{entry.version}</dd>
      <dt>Cost</dt><dd>{usd(entry.cost_usd)}</dd>
      {#if !manual && !handoff}<dt>New inputs</dt><dd>{entry.targets}</dd><dt>Context inputs</dt><dd>{entry.inputs.length-entry.targets}</dd>{/if}
      {#if !manual}
        <dt>Rejected</dt><dd>{rejected}{entry.invalid ? ' (' + entry.invalid + ' invalid)' : ''}</dd>
        <dt>Replaced earlier findings</dt><dd>{entry.replacements}</dd>
      {/if}
    </dl>
    <div class="heading"><h3>Published findings</h3><span>{other.length}</span></div>
    {#each other as f}
      <button class="sibling" onclick={()=>showFinding(f)}>
        <span><b>{label(f.section)} · {label(f.kind)}</b>{f.text}</span>
        <ChevronRight size={15}/>
      </button>
    {:else}
      <p class="sub">No findings from this review remain in use. A review can abstain, reject proposals or have its findings replaced.</p>
    {/each}
    <details>
      <summary>Inputs and revisions ({entry.inputs?.length || 0})</summary>
      <p class="sub">Each date identifies the revision used during review. An input can provide context without being cited.</p>
      {#each entry.inputs || [] as input,i}
        {@const cited = entry.findings.some(f=>evidence(f).some(q=>q.id===input.id))}
        <a class="input" href={memoryHref(input.id)} title={input.id}>
          <span>{manual || handoff ? 'Source' : i < entry.targets ? 'Target' : 'Context'}{cited ? ' · Cited' : ''}</span>
          <time datetime={input.revision}>{date(input.revision,true)}</time>
          <code>{shortID(input.id)}</code>
          <ArrowUpRight size={14}/>
        </a>
      {/each}
    </details>
  {/if}
  <div class="receipt-id"><span>{primary} ID</span><code>{entry.id}</code></div>
  {#if manage && !manual}
    {#if confirm}
      <div class="confirm">
        <p>{entry.hidden ? 'Restore this review? Findings can return if their evidence is still current.' : 'Hide this entire review? Its findings and dependent summaries will leave recall and the graph. Original memories stay searchable. You can restore it under Hidden.'}</p>
        <button disabled={saving} class="act" onclick={()=>changeVisibility(entry)}>{entry.hidden ? 'Confirm restore' : 'Confirm hide'}</button>
        <button disabled={saving} onclick={()=>confirm=false}>Cancel</button>
      </div>
    {:else}
      <button class="withdraw" disabled={saving} onclick={()=>confirm=true}>
        {#if entry.hidden}<Eye size={15}/> Restore review{:else}<EyeOff size={15}/> Hide review{/if}
      </button>
    {/if}
  {/if}
{/if}

<style>
  .meta,.heading,.footer,.relation,.tuple,.tuple span,.open,.read-run,.input,.sibling,.withdraw { display:flex; align-items:center; gap:.5rem; }
  .meta,.tuple,.input,.footer { flex-wrap:wrap; }
  .meta { font-size:.76rem; color:var(--text-dim); gap:.36rem .65rem; }
  .meta span + span::before { content:'·'; margin-right:.65rem; color:var(--text-faint); }
  .meta .warn,.meta b { color:var(--warning); font-weight:600; }
  h2 { margin:.6rem 0 .4rem; font-size:1.18rem; line-height:1.33; color:var(--text); letter-spacing:-.015em; }
  .claim { font-size:.95rem; color:var(--text); line-height:1.58; }
  .notice { margin:.75rem 0; padding:.72rem .8rem; font-size:.82rem; background:var(--warning-bg); color:var(--text); border-left:2px solid var(--warning); }
  .relation { margin:.9rem 0; padding:.7rem .8rem; background:var(--surface-2); border:1px solid var(--border-strong); border-radius:var(--radius); color:var(--k-identity); font-size:.82rem; gap:.75rem; }
  .relation:hover { border-color:var(--accent); }
  .relation :global(svg), .input :global(svg), .sibling :global(svg) { flex:none; }
  .tuple { color:var(--text); gap:.12rem .45rem; flex:1; min-width:0; }
  .tuple span { color:var(--text-dim); gap:.3rem; }
  .tuple strong { font-weight:550; }
  .open { color:var(--accent-hi); font-size:.76rem; gap:.18rem; }
  .salience,.sub { color:var(--text-dim); font-size:.82rem; margin:.5rem 0; }
  .salience strong { color:var(--text); font-weight:550; }
  .heading,.footer { margin-top:1.15rem; border-top:1px solid var(--border); padding-top:1.05rem; justify-content:space-between; color:var(--text-dim); font-size:.76rem; }
  .heading h3 { margin:0; font-size:.75rem; }
  .footer { padding-top:.75rem; gap:.25rem .8rem; }
  button, summary { cursor:pointer; }
  .read-run { color:var(--accent-hi); font-weight:550; font-size:.8rem; min-height:32px; gap:.2rem; }
  .read-run:hover,.input:hover { text-decoration:underline; }
  dl { display:grid; grid-template-columns:auto minmax(0,1fr); gap:.35rem 1rem; margin:1rem 0; font-size:.8rem; }
  dt { color:var(--text-dim); }
  dd { text-align:right; }
  .sibling { width:100%; justify-content:space-between; font-size:.85rem; text-align:left; padding:.75rem 0; border-bottom:1px solid var(--border); }
  .sibling b { display:block; color:var(--text-dim); font-size:.74rem; font-weight:500; margin-bottom:.14rem; }
  .sibling:hover,.withdraw:hover { color:var(--accent-hi); }
  details { margin: .55rem 0 .9rem; }
  summary { font-weight:550; font-size:.82rem; min-height:36px; padding:.5rem 0; }
  .input { padding:.58rem 0; font-size:.78rem; gap:.15rem .7rem; border-top:1px solid var(--border); color:var(--accent-hi); }
  time { color:var(--text-dim); }
  .input code { margin-left:auto; }
  .receipt-id { font-size:.73rem; color:var(--text-dim); }
  code { display:block; font: .71rem/1.5 var(--font-mono); overflow-wrap:anywhere; }
  .confirm { margin-top:1rem; padding:.85rem; background:var(--surface-2); border-radius:var(--radius); font-size:.82rem; }
  .confirm button, .withdraw { padding:.4rem .6rem; border-radius:var(--radius-sm); background:var(--surface-3); margin:.55rem .35rem 0 0; font-size:.78rem; }
  .withdraw { margin-top:1.05rem; background:transparent; border:1px solid var(--border-strong); color:var(--text-dim); }
  .confirm button.act { color:var(--accent-hi); background:var(--accent-bg); }
  @media(max-width:768px), (pointer:coarse) {
    .read-run,.input,.withdraw,.confirm button,summary { min-height:44px; }
    .relation { flex-wrap:wrap; }
    .tuple { min-width:65%; }
    .open { margin-left:auto; }
  }
</style>
