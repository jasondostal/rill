<script>
  import { onMount } from 'svelte';
  import { zoomIdentity } from 'd3';
  import ChevronLeft from '@lucide/svelte/icons/chevron-left';
  import ChevronRight from '@lucide/svelte/icons/chevron-right';
  import NodeIcon from '#lib/explore/NodeIcon.svelte';
  import MapTools from '#lib/explore/MapTools.svelte';
  import { viewport } from '#lib/explore/zoom.js';
  import { mapLabels, neighborhoodLabels } from '#lib/explore/labels.js';
  import { nodeColor, label } from '#lib/explore/shared.js';

  let { center, pairs, edge, focus, inspect, highlighted = '', pageIndex = $bindable(0) } = $props();
  let svg, control = $state.raw(), fit = $state.raw();
  let width = $state(0), height = $state(0);
  let transform = $state.raw(zoomIdentity);
  let hovered = $state('');
  let compact = $derived(width < 510);
  let size = $derived(width < 330 ? 4 : compact ? 6 : width < 705 || height < 440 ? 8 : width < 920 ? 10 : 12);
  let pages = $derived(Math.max(1, Math.ceil(pairs.length / size)));
  let selected = $derived(edge ? pairs.findIndex(pair => pair.edges.includes(edge)) : -1);
  let offset = $derived((selected >= 0 ? Math.floor(selected / size) : Math.min(pageIndex, pages - 1)) * size);
  let cx = $derived(width / 2), cy = $derived(height / 2 - 7);
  let radius = $derived(compact ? 22 : 29);
  let leaf = $derived(compact ? 14 : 17);
  let hot = $derived(hovered || highlighted || edge?.id);
  let points = $derived.by(() => {
    const show = pairs.slice(offset, offset + size);
    const rx = Math.max(1, cx - (compact ? 49 : 70));
    // The top label sits 10px above the disc. Leave room for its full
    // ascent and outline, including the taller SVG text box in Firefox.
    const ry = Math.max(1, cy - leaf - 31);
    return show.map((pair, i) => {
      const angle = show.length <= 2 ? i * Math.PI : 2 * Math.PI * i / show.length - Math.PI / 2;
      const x = rx * Math.cos(angle), y = ry * Math.sin(angle);
      const length = Math.max(1, Math.hypot(x, y));
      const unit = [x/length,y/length];
      const e = pair.edges.find(item => item.id === hot) || pair.edges[0];
      const outward = e.subject === center.id;
      const head = outward ? length - leaf - 6 : radius + 7;
      const tone = e.conflict ? 'var(--warning)' : e.origin === 'dream' ? 'var(--k-identity)' : nodeColor(pair.node.type);
      const t = y > 0 && Math.abs(x) < 120 ? .64 : .54;
      return { ...pair, x, y, e, outward, tone, length, t, unit, head,
        angle: Math.atan2(y,x)*180/Math.PI + (outward ? 0 : 180) };
    });
  });

  let layout = $derived(neighborhoodLabels(points,center,width,height,radius,leaf,compact,fit));
  function key(event, activate) {
    if (event.key === 'Enter' || event.key === ' ') {
      event.preventDefault();
      activate();
    }
  }
  function step(by) {
    pageIndex = (Math.floor(offset / size) + by + pages) % pages;
    inspect(null);
    control?.change(1);
  }

  onMount(() => {
    fit = mapLabels(svg);
    control = viewport(svg, t => transform = t);
    return () => control.destroy();
  });
</script>

<div class="orbit">
  <div class="art" bind:clientWidth={width} bind:clientHeight={height}>
    <svg bind:this={svg} aria-label={'Relationships of ' + center.name} role="group" width="100%" height="100%">
      <g transform={transform.toString()}>
        <g transform={'translate(' + cx + ' ' + cy + ')'}>
          {#each layout.points as p (p.node.id)}
            {@const active = p.edges.some(e => e.id === hot)}
            {@const title = (p.outward ? center.name : p.node.name) + ' → ' + p.e.predicate + ' → ' + (p.outward ? p.node.name : center.name)}
            <g role="button" tabindex="0" aria-label={'Inspect ' + title}
              class="link" class:active class:past={!p.e.active} class:muted={hot && !active}
              class:dream={p.e.origin === 'dream'} style:--tone={p.tone}
              onmouseenter={() => hovered = p.e.id} onmouseleave={() => hovered = ''}
              onfocus={() => hovered = p.e.id} onblur={() => hovered = ''}
              onclick={() => inspect(p.e)} onkeydown={event => key(event,()=>inspect(p.e))}>
              <title>{title}</title>
              <line x1="0" y1="0" x2={p.x} y2={p.y} stroke="transparent" stroke-width={compact ? 36 : 24} />
              <line class="stroke" x1="0" y1="0" x2={p.x} y2={p.y} />
              <path class="arrow" transform={'translate('+p.unit[0]*p.head+' '+p.unit[1]*p.head+') rotate('+p.angle+')'} d="M-5 -3.5L3 0L-5 3.5Z" />
              {#if p.tag}
                <g transform={'translate('+p.tag.x+' '+p.tag.y+')'}>
                  <rect x={-p.tag.w/2} y="-10" rx="5" width={p.tag.w} height="20" />
                  <text y="4">{p.tag.text}</text>
                </g>
              {:else}
                <circle cx={p.x * p.t} cy={p.y * p.t} r="3" fill={p.tone} />
              {/if}
            </g>
          {/each}

          {#each layout.points as p (p.node.id)}
            {@const active = p.edges.some(e => e.id === hot)}
            <g transform={'translate('+p.x+' '+p.y+')'} data-node role="button" tabindex="0"
              aria-label={'Focus on ' + p.node.name} class="vertex" class:active
              class:phrase={p.node.type === 'phrase'} style:--tone={nodeColor(p.node.type)}
              onmouseenter={() => hovered = p.e.id} onmouseleave={() => hovered = ''}
              onfocus={() => hovered = p.e.id} onblur={() => hovered = ''}
              onclick={() => focus(p.node)} onkeydown={event => key(event,()=>focus(p.node))}>
              <title>{p.node.name} · {label(p.node.type)}</title>
              <circle r={leaf+8} fill="transparent" />
              <circle class="glow" r={leaf+5} />
              <circle class="disc" r={leaf} />
              <NodeIcon type={p.node.type} size={leaf} x={-leaf/2} y={-leaf/2} />
              <text y={p.dy}>{p.name}</text>
            </g>
          {/each}

          <g class="vertex hub" data-node role="button" tabindex="0" aria-label={'Inspect ' + center.name}
            style:--tone={nodeColor(center.type)} class:phrase={center.type === 'phrase'}
            onclick={() => inspect(null)} onkeydown={event => key(event,()=>inspect(null))}>
            <title>{center.name}</title>
            <circle class="glow" r={radius+12} />
            <circle class="ring" r={radius+5} />
            <circle class="disc" r={radius} />
            <NodeIcon type={center.type} size={radius} x={-radius/2} y={-radius/2} />
            <text y={radius + 23}>{layout.hub}</text>
          </g>
        </g>
      </g>
    </svg>
  </div>
  <div class="controls">
    {#if pages > 1}
      <div class="pager">
        <button aria-label="Previous neighbors" onclick={() => step(-1)}><ChevronLeft size={16} /></button>
        <span aria-live="polite">{offset+1}–{Math.min(offset + size, pairs.length)} of {pairs.length}</span>
        <button aria-label="Next neighbors" onclick={() => step(1)}><ChevronRight size={16} /></button>
      </div>
    {:else}<span class="hint">{pairs.length ? 'Select a node or link' : 'No matching links'}</span>{/if}
    <MapTools {control} scale={transform.k} />
  </div>
</div>

<style>
  .orbit { height: 100%; display: grid; grid-template-rows: minmax(0, 1fr) auto; min-height: 0; }
  .art { min-height: 0; position: relative; }
  .art > svg { position: absolute; inset: 0; touch-action: pan-y; cursor: grab; }
  .art > svg:active { cursor: grabbing; }
  .vertex, .link { cursor: pointer; outline: none; color: var(--tone); }
  .vertex .disc { fill: color-mix(in oklab, var(--tone) 17%, var(--surface)); stroke: var(--tone); stroke-width: 1.4; }
  .vertex.phrase .disc { stroke-dasharray: 3.5 2.5; }
  .glow { fill: var(--tone); opacity: .08; }
  .hub .glow { opacity: .095; }
  .ring { fill: var(--surface); stroke: var(--tone); stroke-opacity: .44; }
  .vertex.active .glow, .vertex:focus-visible .glow, .vertex:hover .glow { opacity: .3; }
  .vertex.active .disc, .vertex:hover .disc, .vertex:focus-visible .disc { stroke-width: 2.5; }
  .vertex:focus-visible .disc { stroke: var(--text); }
  text { font-family: inherit; text-anchor: middle; font-size: 12px; font-weight: 550; user-select: none; }
  .vertex text { fill: var(--text); paint-order: stroke; stroke: var(--surface); stroke-width: 5; stroke-linejoin: round; }
  .hub text { font-size: 15px; font-weight: 680; }
  .link .stroke { stroke: var(--tone); stroke-opacity: .58; stroke-width: 1.35; }
  .link.dream .stroke { stroke-dasharray: 5 4; stroke-width: 1.7; }
  .link .arrow { fill: var(--tone); }
  .link rect { fill: var(--surface); stroke: var(--border); }
  .link text { font-size: 11px; font-weight: 450; fill: var(--text-dim); }
  .link.past, .link.muted { opacity: .52; }
  .link.active, .link:focus-visible { opacity: 1; }
  .link.active .stroke, .link:focus-visible .stroke { stroke-width: 2.6; stroke-opacity: 1; }
  .link.active rect, .link:focus-visible rect { stroke: var(--tone); }
  .link.active text, .link:focus-visible text { fill: var(--text); }
  .controls, .pager { display: flex; align-items: center; }
  .controls { justify-content: space-between; padding: 0 12px 12px; gap: .5rem; }
  .pager { background: var(--surface); border: 1px solid var(--border-strong); border-radius: var(--radius); }
  .pager, .hint { font-size: .76rem; color: var(--text-dim); font-variant-numeric: tabular-nums; }
  button { display: grid; place-content: center; width: 34px; height: 34px; color: var(--text-dim); cursor: pointer; }
  button:hover { color: var(--accent-hi); }
  @media (pointer:coarse), (max-width:768px) { button { width: 44px; height: 44px; } }
  @container (width < 510px) {
    .controls { padding: 0 8px 8px; }
    .pager, .hint { font-size: .71rem; }
    .hub text { font-size: 13px; }
    .vertex:not(.hub) text { font-size: 11px; }
  }
  @container (width < 330px) {
    .controls { flex-wrap: wrap; justify-content: center; }
    .hint { display: none; }
  }
</style>
