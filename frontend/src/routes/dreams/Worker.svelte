<script>
  import Activity from '@lucide/svelte/icons/activity';
  import ChevronDown from '@lucide/svelte/icons/chevron-down';
  import { date, label, count } from '#lib/explore/shared.js';
  import { coverageLabel, usd, localReason } from '#lib/explore/dreams.js';

  let { status: s, failed, retry } = $props();
  let expanded = $state(false);
  const messages = {
    manual:'Automatic review is off. Published briefings can still appear here.',
    paused:'Automatic review is paused. Existing findings remain available.',
    blocked:'Automatic review cannot proceed. Original memories remain searchable.',
    ready:'The worker is ready for new memories.',
    processing:'The worker is reviewing new material and checking its evidence.',
    summarizing:'The worker is combining recent material into a handoff.',
    starting:'The worker is starting up.', waiting:'Waiting for the current worker to finish.'
  };
  let data = $derived(s && s.state !== 'manual' && s.daily_cents > 0);
  let live = $derived(['ready','processing','summarizing'].includes(s?.state));
  let held = $derived(Object.entries(s?.local_reasons || {}).sort((a,b)=>b[1]-a[1]));
  let eligible = $derived(data ? s.reviewed + s.pending : 0);
  let counts = $derived(!data ? [] : [
    { label: coverageLabel(s), value: s.reviewed, color:'var(--success)' },
    { label: s.pending.toLocaleString() + ' queued', value: s.pending, color:'var(--warning)' },
    { label: s.local_only.toLocaleString() + ' local only', value: s.local_only, color:'var(--text-faint)' }
  ]);
</script>

<section class="worker" aria-label="Automatic review">
  {#if failed}
    <div class="fallback" role="alert">Review status unavailable. <button onclick={retry}>Retry</button></div>
  {:else if !s}
    <div class="fallback" role="status">Checking background review…</div>
  {:else}
    <button class="bar" aria-expanded={expanded} onclick={()=>expanded=!expanded}>
      <div class="state" class:live class:blocked={s.state==='blocked'}>
        <span class="icon"><Activity size={18} /></span>
        <div><strong>Background review</strong><span class="status">{label(s.state)}</span></div>
      </div>
      {#if data}
        <div class="coverage">
          <div class="track">
            {#each counts as part}
              <span style:background={part.color} style:width={100*part.value/Math.max(1,s.current_sources)+'%'}></span>
            {/each}
          </div>
          <div class="labels">
            {#each counts as part}
              <span><i style:background={part.color}></i>{part.label}</span>
            {/each}
          </div>
        </div>
        <div class="cost">
          <strong>{usd(s.spend.used/1e6)} <span>/ ${(s.daily_cents/100).toFixed(2)}</span></strong>
          <span>Routine today · UTC</span>
        </div>
      {:else}
        <span class="description">{messages[s.state]}</span>
      {/if}
      <span class="expand" class:expanded><ChevronDown size={16} /></span>
    </button>
    {#if data && s.local_only && !expanded}
      <button class="scope" aria-expanded="false" onclick={()=>expanded=true}>
        {held.length ? 'Why ' + count(s.local_only, 'memory', 'memories') + ' stayed local' : 'How review works'}
        <ChevronDown size={14}/>
      </button>
    {/if}
    {#if s.issue}
      <p class="issue">{label(s.issue)} delayed review.{s.retry_at ? ' Retry after ' + date(s.retry_at,true) + '.' : ''}</p>
    {/if}
    {#if expanded}
      <div class="explanation">
        <div>
          {#if data}<p>{messages[s.state]}</p>{/if}
          {#if s.all_sources}
            <p>Automatic review covers all projects and capture sources, including edited memories and outcomes.</p>
          {:else if eligible && Number.isInteger(s.individually_approved)}
            <h3>How memories qualified</h3>
            <dl class="reasons approved">
              <dt>Approved individually for this revision</dt><dd>{s.individually_approved.toLocaleString()}</dd>
              <dt>Matched automatic review rules</dt><dd>{(eligible - s.individually_approved).toLocaleString()}</dd>
            </dl>
          {/if}
          {#if held.length}
            <h3>Why memories stayed local</h3>
            <dl class="reasons">
              {#each held as [reason, n]}
                <dt>{localReason(reason)}</dt><dd>{n.toLocaleString()}</dd>
              {/each}
            </dl>
            <p>Each memory counts once, under the first rule that stopped it. Local memories stay searchable and do not enter the external review queue.</p>
          {:else if !s.all_sources}
            <p>Local memories stay searchable. The review policy determines which notes may go to the model.</p>
          {/if}
          <p>Totals cover <strong>all projects</strong> at the last check. Each current memory counts once. A review can finish without a finding. Context alone earns no review credit.</p>
          <p>Reviews compare sources, check quotations and flag disagreements. A changed input can retire an entire review, even if the edited note was background context.</p>
          {#if data}<p>Spend includes reservations for calls with unconfirmed charges. The daily limit resets at midnight UTC.</p>{/if}
        </div>
        {#if data}
          <dl>
            <dt>Current sources</dt><dd>{s.current_sources.toLocaleString()}</dd>
            <dt>Unreviewed</dt><dd>{(s.current_sources - s.reviewed).toLocaleString()}</dd>
            <dt>Published findings</dt><dd>{count(s.facts,'automatic finding')}</dd>
            <dt>Rejected proposals</dt><dd>{s.rejected}</dd>
            {#if s.withheld_findings > 0}
              <dt>Findings withheld</dt><dd>{s.withheld_findings.toLocaleString()}</dd>
            {/if}
            <dt>Hidden reviews</dt><dd>{s.withdrawn_batches}</dd>
            {#if s.deferred_batches}<dt>Deferred reviews</dt><dd>{s.deferred_batches}</dd>{/if}
            <dt>Lifetime spend · routine</dt><dd>{usd(s.spend.total/1e6)} · {count(s.spend.calls,'call')}</dd>
            {#if s.backfill_spend}
              <dt>Separate backfill</dt><dd>{usd(s.backfill_spend.total/1e6)} · {count(s.backfill_spend.calls,'call')}</dd>
            {/if}
            {#if s.lifetime_cents}<dt>Lifetime limit</dt><dd>{usd(s.lifetime_cents/100)}</dd>{/if}
            <dt>Latest review</dt><dd>{s.last_published ? date(s.last_published,true) : 'None'}</dd>
            <dt>Last checked</dt><dd>{date(s.checked,true)}</dd>
          </dl>
        {/if}
      </div>
    {/if}
  {/if}
</section>

<style>
  .worker { background:var(--surface); border:1px solid var(--border); border-radius:calc(var(--radius) + 2px); margin:.6rem 0 1.25rem; }
  button { cursor:pointer; }
  .bar { display:flex; width:100%; gap:clamp(1rem,3vw,3.75rem); align-items:center; text-align:left; padding:.95rem 1.1rem; font-size:.82rem; border-radius:var(--radius); }
  .bar:hover { background:var(--surface-2); }
  .scope { display:flex; align-items:center; gap:.32rem; color:var(--accent-hi); font-size:.78rem; padding:.3rem 1.1rem .8rem; }
  .scope:hover { text-decoration:underline; }
  h3 { font-size:.9rem; color:var(--text); margin-top:.9rem; }
  .reasons { margin:.5rem 0 .8rem; grid-template-columns:1fr auto; gap:.4rem 1rem; }
  .reasons dd { font-weight:600; font-family:var(--font-mono); }
  .state { --tone:var(--text-dim); display:flex; align-items:center; gap:.7rem; }
  .live { --tone:var(--success); }
  .blocked { --tone:var(--warning); }
  .icon { display:grid; place-content:center; width:34px; height:34px; background:color-mix(in oklab,var(--tone) 12%, transparent); color:var(--tone); border-radius:var(--radius); }
  strong { display:block; font-weight:600; }
  .status { color:var(--tone); font-size:.76rem; font-weight:550; }
  .coverage, .description { flex:1; }
  .track { display:flex; height:6px; gap:2px; overflow:hidden; border-radius:4px; background:var(--surface-3); }
  .track span { flex-shrink:1; }
  .labels { display:flex; align-items:center; gap:.1rem 1.1rem; flex-wrap:wrap; margin-top:.48rem; }
  .labels span { display:flex; align-items:center; gap:.38rem; }
  .labels,.cost span,.expand,.description { color:var(--text-dim); font-size:.76rem; }
  i { width:7px; height:7px; border-radius:50%; }
  .cost { text-align:right; font-variant-numeric:tabular-nums; }
  .cost strong { font-family:var(--font-mono); font-weight:550; }
  .cost strong span { font-weight:400; }
  .expand { display:flex; }
  .expand.expanded { transform:rotate(180deg); }
  .fallback,.issue { padding:.75rem 1rem; font-size:.8rem; color:var(--text-dim); }
  .fallback button { color:var(--accent-hi); }
  .issue { color:var(--warning); }
  .explanation { border-top:1px solid var(--border); display:flex; gap:1.8rem; font-size:.8rem; color:var(--text-dim); padding:1.05rem 1.1rem; }
  .explanation > div { flex:1; }
  .explanation p + p { margin-top:.55rem; }
  .explanation strong { display:inline; color:var(--text); }
  dl { display:grid; grid-template-columns:auto 1fr; gap:.24rem .9rem; align-content:start; }
  dd { text-align:right; color:var(--text); font-variant-numeric:tabular-nums; }
  @media(max-width:1050px) {
    .bar { display:grid; grid-template-columns:1fr auto auto; gap:.65rem .85rem; }
    .coverage,.description { grid-row:2; grid-column:1/-1; }
    .expand { grid-column:3; }
    .explanation { display:grid; gap:1rem; }
  }
  @media(max-width:560px) {
    .worker { margin:.45rem 0 .85rem; }
    .bar { padding:.9rem; gap:.62rem; }
    .state { gap:.48rem; font-size:.8rem; }
    .icon { display:none; }
    .cost strong { font-size:.74rem; }
    .cost span,.labels { font-size:.71rem; }
    .labels { gap:.14rem .64rem; }
    .labels span { gap:.28rem; }
    .explanation { padding:.9rem; }
    dl { font-size:.76rem; }
  }
</style>
