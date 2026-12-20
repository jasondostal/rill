<script>
  import { onMount } from 'svelte';
  import { zoomIdentity } from 'd3';
  import LayoutWorker from './layout.worker.js?worker';
  import { nodeColor, count } from '#lib/explore/shared.js';
  import { otherEnd } from '#lib/explore/network.js';
  import { viewport } from '#lib/explore/zoom.js';
  import { mapLabels } from '#lib/explore/labels.js';
  import MapTools from '#lib/explore/MapTools.svelte';
  import Crosshair from '@lucide/svelte/icons/crosshair';

  let { view, center, select, focus } = $props();
  let svg, control = $state.raw(), fit = $state.raw();
  let transform = $state.raw(zoomIdentity);
  let width = $state(0), height = $state(0), hover = $state('');
  let positions = $state.raw(null), failed = $state(false);
  let radii = $derived(view.ranked.map(n=> 3.6 + Math.min(12,Math.sqrt(n.degree)*1.2)));
  let selected = $derived(view.nodes.get(hover) || center);
  let adjacent = $derived(new Set(selected.links.map(e => otherEnd(e, selected.id))));

  $effect(() => {
    control?.change(1);
    positions = null;
    failed = false;
    const index = new Map(view.ranked.map((n,i)=>[n.id,i]));
    const links = view.edges.map(e=>({source:index.get(e.subject),target:index.get(e.object)}));
    const worker = new LayoutWorker();
    worker.onmessage = ({data}) => { positions = data; worker.terminate(); };
    worker.onerror = () => { failed = true; worker.terminate(); };
    worker.postMessage({radii,links});
    return () => worker.terminate();
  });

  let points = $derived.by(() => {
    if (!positions?.length || !width || !height) return [];
    let x0=Infinity,y0=Infinity,x1=-Infinity,y1=-Infinity;
    for (const [x,y] of positions) {
      x0=Math.min(x0,x); y0=Math.min(y0,y); x1=Math.max(x1,x); y1=Math.max(y1,y);
    }
    const scale=Math.min((width-55)/Math.max(1,x1-x0),(height-55)/Math.max(1,y1-y0));
    return positions.map(([x,y],i)=>({
      node:view.ranked[i],
      x:width/2 + (x-(x0+x1)/2)*scale, y:height/2 + (y-(y0+y1)/2)*scale,
      r: Math.max(1.9, radii[i]*Math.min(1.25,scale))
    }));
  });
  let byID = $derived(new Map(points.map(p=>[p.node.id,p])));
  let names = $derived(new Map(points.map(p=>[p.node.id,fit?.(p.node.name,133,11,500)])));
  let bundles = $derived.by(() => {
    const paths = {saved:'',dream:'',conflict:'',past:''};
    if (points.length) {
      for (const e of view.edges) {
        const a = byID.get(e.subject), b = byID.get(e.object);
        const k = !e.active ? 'past' : e.conflict ? 'conflict' : e.origin;
        paths[k] += 'M'+a.x.toFixed(2)+' '+a.y.toFixed(2)+'L'+b.x.toFixed(2)+' '+b.y.toFixed(2);
      }
    }
    return paths;
  });
  // Place text in screen space so zooming reveals labels at a readable size.
  let labels = $derived.by(() => {
    const chosen=[];
    if (!fit) return chosen;
    const queue = [byID.get(selected.id), ...points.filter(p=>adjacent.has(p.node.id)), ...points];
    for (const p of queue) {
      if (!p) continue;
      const active = p.node.id===selected.id;
      const name = active ? fit(p.node.name,156,13,650) : names.get(p.node.id);
      const w = name.w + 10, h = 19;
      const x0 = transform.applyX(p.x), y=transform.applyY(p.y)-p.r*transform.k-12;
      const x = active ? Math.max(w/2, Math.min(width-w/2,x0)) : x0;
      if (x0<0 || x0>width || x<w/2 || x>width-w/2 || y<10 || y>height-7 ||
          chosen.some(a=>Math.abs(a.x-x)<(a.w+w)/2+8 && Math.abs(a.y-y)<h+8)) continue;
      chosen.push({ name:name.text,x,y,w,id:p.node.id });
      if (chosen.length>=Math.max(5,Math.floor(width*height/14300))) break;
    }
    return chosen;
  });

  onMount(() => {
    fit = mapLabels(svg);
    control = viewport(svg, t => transform = t);
    return () => control.destroy();
  });
</script>

<div class="overview">
  <div class="art" bind:clientWidth={width} bind:clientHeight={height}>
    <svg bind:this={svg} width="100%" height="100%" role="group" aria-label="Whole graph. Use List or search for keyboard selection.">
      <g transform={transform.toString()}>
        {#each Object.entries(bundles) as [kind, d]}
          <path {d} class={kind} />
        {/each}
        {#if points.length}
          {@const root = byID.get(selected.id)}
          {#each selected.links as edge}
            {@const other = byID.get(otherEnd(edge, selected.id))}
            <line x1={root.x} y1={root.y} x2={other.x} y2={other.y} class:dream={edge.finding} class:conflict={edge.conflict} />
          {/each}
        {/if}
        {#each points as p (p.node.id)}
          {@const active=selected.id===p.node.id}
          <g role="button" data-node tabindex={center.id===p.node.id ? 0 : -1}
            aria-label={'Select ' + p.node.name} class="dot" class:active class:dim={hover && !active && !adjacent.has(p.node.id)}
            style:--tone={nodeColor(p.node.type)}
            transform={'translate('+p.x+' '+p.y+')'} onmouseenter={()=>hover=p.node.id} onmouseleave={()=>hover=''}
            onclick={()=>select(p.node)} onkeydown={e=>{if(e.key==='Enter'||e.key===' '){ e.preventDefault(); select(p.node); }}}>
            <title>{p.node.name} · {count(p.node.degree,'link')}</title>
            {#if active || p.node.id===center.id}<circle class="ring" r={p.r+4}/>{/if}
            <circle class:phrase={p.node.type==='phrase'} r={p.r}/>
          </g>
        {/each}
      </g>
      {#each labels as item}
        <text x={item.x} y={item.y+4} class:selected={item.id===selected.id}
          data-node role="button" tabindex="-1" aria-hidden="true"
          onclick={()=>select(view.nodes.get(item.id))}
          onkeydown={e=>{if(e.key==='Enter'||e.key===' '){ e.preventDefault(); select(view.nodes.get(item.id)); }}}>{item.name}</text>
      {/each}
    </svg>
    {#if failed}<div class="status" role="alert">Layout unavailable. Try List or Neighbors.</div>
    {:else if !positions}<div class="status" role="status">Arranging {count(view.nodes.size,'node')}…</div>{/if}
  </div>
  <div class="controls">
    <button onclick={()=>focus(center)} title={'Explore neighbors of ' + center.name}>
      <Crosshair size={15} /><span>{center.name}</span>
    </button>
    <MapTools {control} scale={transform.k} />
  </div>
</div>

<style>
  .overview { height:100%; display:grid; grid-template-rows:minmax(0,1fr) auto; }
  .art { min-height:0; position:relative; }
  .art > svg { position:absolute; inset:0; touch-action:pan-y; cursor:grab; }
  .status { position:absolute; inset:0; display:grid; place-content:center; font-size:.82rem; color:var(--text-dim); }
  path, line { stroke:var(--text-faint); fill:none; stroke-opacity:.34; stroke-width:.9; vector-effect:non-scaling-stroke; }
  .dream,.conflict { stroke:var(--k-identity); stroke-dasharray:4 3; }
  .conflict { stroke:var(--warning); }
  .past { stroke-opacity:.18; }
  line { stroke:var(--accent); stroke-width:1.55; stroke-opacity:.93; }
  .dot { cursor:pointer; }
  circle { fill:var(--tone); stroke:var(--surface); stroke-width:.75; }
  .phrase { fill:var(--surface); stroke:var(--tone); stroke-width:1.5; }
  .ring { stroke:var(--tone); fill:var(--tone); fill-opacity:.12; stroke-width:1.4; }
  .active .ring { stroke:var(--text); }
  .dim { opacity:.4; }
  text { cursor:pointer; user-select:none; font-weight:500; font-size:11px; text-anchor:middle; fill:var(--text); paint-order:stroke; stroke:var(--surface); stroke-linejoin:round; stroke-width:5px; }
  text:hover { fill:var(--accent-hi); }
  text.selected { font-size:13px; font-weight:650; }
  .controls,button { display:flex; align-items:center; gap:.45rem; }
  .controls { justify-content:space-between; padding:0 .7rem .7rem; min-width:0; }
  button { min-height:36px; min-width:0; padding:0 .65rem; border-radius:var(--radius); background:var(--surface); color:var(--accent-hi); font-size:.8rem; cursor:pointer; border:1px solid var(--border-strong); }
  button:hover { background:var(--accent-bg); }
  button span { overflow:hidden; white-space:nowrap; text-overflow:ellipsis; }
  button :global(svg) { flex:none; }
  @media(max-width:768px), (pointer:coarse) { button { min-height:44px; } }
</style>
