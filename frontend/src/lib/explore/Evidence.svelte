<script>
  import ArrowUpRight from '@lucide/svelte/icons/arrow-up-right';
  import { memoryHref } from '#lib/memory.js';
  import { evidence, date, shortID } from './shared.js';

  let { finding, entry } = $props();
  const titles = { earlier: 'Earlier', support: 'Support', contrary: 'Contrary evidence', exception: 'Exception' };
  const order = ['earlier','support','exception','contrary'];
  let items = $derived([...evidence(finding)].sort((a,b) => order.indexOf(a.role) - order.indexOf(b.role)));
</script>

<div class="evidence">
  {#each items as point}
    {@const revision = entry?.inputs?.find(input => input.id === point.id)?.revision}
    <div class="passage" class:earlier={point.role === 'earlier'} class:warn={point.role === 'contrary' || point.role === 'exception'}>
      <div class="line">
        <b>{point.role === 'support' && finding.earlier?.length ? 'Updated' : titles[point.role]}</b>
        {#if revision}<time datetime={revision} title={'Source revision · ' + date(revision,true)}>{date(revision)}</time>{/if}
      </div>
      {#if point.text}<blockquote>{point.text}</blockquote>{/if}
      <a href={memoryHref(point.id)} title={point.id}>Open original <span>{shortID(point.id)}</span> <ArrowUpRight size={14} /></a>
    </div>
  {/each}
</div>

<style>
  .evidence { display: grid; gap: .8rem; margin-top: .65rem; }
  .passage { --side: var(--success); border-left: 2px solid var(--side); padding: .05rem 0 0 .8rem; font-size: .84rem; line-height: 1.52; }
  .earlier { --side: var(--text-dim); }
  .warn { --side: var(--warning); }
  .line { display: flex; flex-wrap: wrap; align-items: baseline; gap:.15rem .55rem; font-size: .74rem; color: var(--text-dim); }
  .line b { color: color-mix(in oklab,var(--side) 82%, var(--text)); font-weight: 650; }
  blockquote { white-space: pre-wrap; overflow-wrap: anywhere; margin: .28rem 0 .1rem; }
  a { display: inline-flex; align-items: center; gap: .32rem; font-size: .78rem; font-weight: 550; min-height: 28px; color: var(--accent-hi); }
  a:hover { text-decoration: underline; }
  span { color: var(--text-dim); font: .69rem var(--font-mono); }
  @media(max-width:768px), (pointer:coarse) { a { min-height: 44px; } }
</style>
