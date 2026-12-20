<script>
  import { tick } from 'svelte';
  import Search from '@lucide/svelte/icons/search';
  import X from '@lucide/svelte/icons/x';
  import { searchNodes } from '#lib/explore/network.js';
  import { nodeColor, label, count } from '#lib/explore/shared.js';
  import NodeIcon from '#lib/explore/NodeIcon.svelte';

  let { nodes, pick, placeholder = 'Find a node or alias', exclude = '' } = $props();
  let query = $state('');
  let open = $state(false), index = $state(0), limit = $state(40);
  let input, container;
  const uid = $props.id();
  let hits = $derived(searchNodes(nodes,query).filter(n=>n.id!==exclude));
  function select(node) {
    if (!node) return;
    query = '';
    hide();
    input.blur();
    pick(node);
  }
  function hide() { open=false; index=0; limit=40; }
  function more() {
    index=limit;
    limit+=40;
    input.focus({preventScroll:true});
    reveal();
  }
  function reveal() {
    tick().then(()=>document.getElementById(uid+'-'+index)?.scrollIntoView({block:'nearest'}));
  }
  function key(e) {
    if (e.key === 'Escape') { hide(); input.blur(); }
    else if (e.key === 'Enter') { e.preventDefault(); select(hits[index]); }
    else if (e.key === 'ArrowUp' || e.key === 'ArrowDown') {
      e.preventDefault();
      open = true;
      const len = hits.length || 1;
      index = (index + (e.key === 'ArrowUp' ? -1 : 1) + len) % len;
      if (index >= limit) limit = index+40;
      reveal();
    }
  }
  export function start() {
    input.focus();
    input.select();
    open = true;
  }
</script>

<svelte:window onpointerdown={e=>{if(!container?.contains(e.target))hide()}} />

<div class="find" bind:this={container} onfocusout={e=>{if(e.relatedTarget && !container.contains(e.relatedTarget))hide()}}>
  <Search size={16} />
  <input bind:this={input} type="text" autocomplete="off" autocapitalize="none" spellcheck="false"
    role="combobox" aria-controls={uid} aria-expanded={open} aria-autocomplete="list" aria-label={placeholder}
    aria-activedescendant={open && hits[index] ? uid+'-'+index : undefined}
    bind:value={query} {placeholder} oninput={()=>{index=0;limit=40;open=true;reveal();}} onkeydown={key} onfocus={()=>open=true} onclick={()=>open=true} />
  {#if query}<button class="clear" aria-label="Clear node search" onclick={()=>{query=''; index=0;limit=40;start();reveal();}}><X size={16} /></button>{/if}
  {#if open}
    <div class="picks">
      <div id={uid} role="listbox" aria-label="Nodes">
      {#each hits.slice(0,limit) as n,i (n.id)}
        <button class="pick" role="option" tabindex="-1" id={uid+'-'+i} aria-selected={index===i} style:--tone={nodeColor(n.type)}
          onclick={()=>select(n)}>
          <NodeIcon type={n.type} />
          <span>{n.name}<small>{n.type === 'phrase' ? 'Dream phrase · ' + (n.project || 'Global') : label(n.type)}
            {#if n.aliases?.length} · {n.aliases.join(' · ')}{/if}
          </small></span>
          <small>{count(n.degree,'link')}</small>
        </button>
      {:else}
        <div class="none">No matches here. Try a shorter name or clear filters.</div>
      {/each}
      </div>
      {#if hits.length>limit}<button class="more" onclick={more}>Show more · {limit} of {hits.length}</button>{/if}
    </div>
  {/if}
</div>

<style>
  .find { position:relative; min-width:0; flex:1; display:flex; gap:.5rem; align-items:center; height:40px; border:1px solid var(--border-strong); border-radius:var(--radius); background:var(--surface); color:var(--text-dim); padding:0 .75rem; }
  .find:focus-within { border-color:var(--accent); box-shadow:0 0 0 2px var(--accent-bg); }
  .find :global(svg) { flex:none; }
  input { width:100%; min-width:0; outline:0; font-size:.85rem; color:var(--text); }
  input::placeholder { color:var(--text-dim); }
  button { display:flex; align-items:center; cursor:pointer; }
  .picks { position:absolute; top:calc(100% + .38rem); left:0; z-index:12; width:100%; min-width:min(310px,calc(100vw - 4.5rem)); border-radius:var(--radius); border:1px solid var(--border-strong); background:var(--surface); box-shadow:var(--shadow); padding:.35rem; max-height:min(45svh,370px); overflow:auto; overscroll-behavior:contain; }
  .pick { width:100%; text-align:left; color:var(--tone); border-radius:var(--radius-sm); padding:.52rem .68rem; gap:.68rem; }
  .pick[aria-selected=true] { background:var(--accent-bg); }
  .pick:hover { background:var(--surface-3); }
  .more { color:var(--accent-hi); justify-content:center; width:100%; font-size:.8rem; min-height:40px; }
  .pick span { color:var(--text); font-weight:550; font-size:.86rem; overflow-wrap:anywhere; flex:1; min-width:0; }
  .pick small { display:block; font-size:.74rem; color:var(--text-dim); font-weight:400; }
  .none { padding:.7rem; font-size:.82rem; }
  @media(max-width:768px), (pointer:coarse) {
    .find, .clear, .more { height:44px; }
    .clear { width:44px; justify-content:center; margin-right:-.75rem; }
    input { font-size:16px; }
  }
</style>
