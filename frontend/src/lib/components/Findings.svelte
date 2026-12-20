<script>
  import { memoryHref } from '#lib/memory.js';
  import { evidence, detailsHref, relationHref } from '#lib/explore/shared.js';

  let { rows } = $props();
</script>

<ul class="findings">
  {#each rows as finding}
    {@const newer = finding.possible_update || finding.direct_match || finding.newer_evidence?.[0]}
    <li class:conflict={finding.kind === 'conflict'}>
      <div class="summary">
        {#if finding.kind === 'conflict'}<strong>Unresolved conflict</strong>
        {:else if newer}<strong>Newer evidence available</strong>
        {:else if finding.historical}<strong>Earlier account</strong>
        {:else if finding.kind !== 'report'}<strong>{finding.kind}</strong>{/if}
        <span>{finding.section.replaceAll('_', ' ')}</span>
        {#if finding.project}<span>{finding.project}</span>{/if}
        {#if finding.evidence_through}
          <time datetime={finding.evidence_through}>{finding.evidence_through.slice(0, 10)}</time>
        {/if}
      </div>
      <p>{finding.text}</p>
      {#if newer}
        <a href={memoryHref(newer)}>Compare with the newer note</a>
      {/if}
      <details>
        <summary>Evidence ({evidence(finding).length})</summary>
        {#if finding.run_id}<a href={detailsHref(finding)}>Inspect in Dreams</a>{/if}
        {#if finding.relation}
          <div class="relation">
            {finding.relation.subject} → {finding.relation.predicate.replaceAll('_',' ')} → {finding.relation.object}
            {#if finding.id}<a href={relationHref(finding)}>See in Graph</a>{/if}
          </div>
        {/if}
        {#each evidence(finding) as ref}
          <div class="citation">
            <a href={memoryHref(ref.id)}>{ref.role} · {ref.id.replaceAll('`', '')}</a>
            {#if ref.text}<blockquote>{ref.text}</blockquote>{/if}
          </div>
        {/each}
      </details>
    </li>
  {/each}
</ul>

<style>
  .findings { padding: 0; margin: .45rem 0; display: grid; gap: .4rem; list-style: none; font-size: .88rem; }
  li { overflow-wrap: anywhere; min-width: 0; padding: .65rem .9rem; border-left: 2px solid var(--accent-line); background: var(--surface); }
  li.conflict { border-color: var(--warning); }
  .summary { display: flex; flex-wrap: wrap; gap: .25rem .8rem; color: var(--text-dim); font-size: .75rem; }
  .summary strong { color: var(--accent-hi); }
  .conflict strong { color: var(--warning); }
  p { margin: .28rem 0; line-height: 1.45; }
  summary { cursor: pointer; width: fit-content; color: var(--accent-hi); font-size: .78rem; }
  blockquote { margin: .2rem 0 .4rem; white-space: pre-wrap; font-size: .82rem; line-height: 1.45; color: var(--text-dim); }
  .citation, .relation { margin: .5rem 0 0; font-size: .8rem; }
  .relation { color: var(--text-dim); }
</style>
