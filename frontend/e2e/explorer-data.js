// Synthetic, deterministic data for interaction and small-screen tests.
export function example() {
  const project = 'observatory', when = '2026-09-18T20:40:00Z', earlier = '2026-09-05T12:14:00Z';
  const names = [
    ['project','Nightwatch'], ['person','Mira Chen'], ['tool','Sky camera'], ['tool','PostgreSQL'],
    ['place','North Ridge'], ['concept','Telemetry'], ['person','Emil Park'], ['organization','Astro Club'],
    ['project','Star atlas'], ['preference','Quiet alerts'], ['tool','Grafana'], ['place','West Dome'],
    ['tool','Archive'], ['project','Field notes'], ['concept','Light curves'], ['tool','Tripod'],
    ['tool','Focuser'], ['place','Summit'], ['person','Lee'], ['project','Stargazer'], ['person','Noor'],
  ];
  const nodes = names.map(([type,name], i)=>({id:type+':n'+i,type,name,mentions:[],aliases:i===0?['Sky monitor']:[]}));
  const saved = [
    [1,'works_on',0], [0,'uses',2], [0,'uses',3], [0,'runs_at',4], [0,'collects',5],
    [6,'maintains',0], [7,'funds',0], [8,'depends_on',0], [0,'uses',10], [0,'observes',14],
    [0,'uses',12], [13,'documents',0], [2,'mounted_on',15], [6,'uses',2], [2,'uses',16], [10,'displays',5],
    [1,'works_at',7], [1,'prefers',9], [18,'works_on',13], [6,'works_at',7], [19,'runs_at',17], [20,'works_on',19],
    [0,'runs_at',11], [2,'installed_at',4], [12,'stores',14], [1,'works_on',8], [2,'depends_on',3]
  ];
  const sources={}, originals={};
  const edges=saved.map(([a,predicate,b],i)=>{
    const active=i!==22;
    const source='memory:source'+(i+1);
    const info={kind:'fact',project:i===20||i===21?'outreach':project,created_at:earlier};
    sources[source]=info;
    originals[source]={...info,id:source,author:'observer',memory:[nodes[a].name,predicate.replaceAll('_',' '),nodes[b].name].join(' ')+'.'};
    nodes[a].mentions.push(source);
    nodes[b].mentions.push(source);
    return {id:'assertion:link'+i,subject:nodes[a].id,object:nodes[b].id,predicate,source,active,weight:1,valid_from:earlier,valid_until:active?undefined:when};
  });
  const graph={nodes,edges,sources,at:when};
  const quote=(n,role,text)=>{
    const id='memory:note'+n;
    originals[id]={id,kind:'note',project,created_at:role==='earlier'?earlier:when,memory:text,author:'observer'};
    return {id,role,text};
  };
  function review(index,scope,section,kind,text,relation,quotes,extra={}) {
    const run_id='dream_page:p'+String(index).padStart(64,'a');
    const published_at='2026-09-'+(19-index)+'T21:00:00Z';
    const finding={id:'f'+index,project,run_id,scope,section,kind,text,salience:kind==='change'?'handoff':'standing',
      relation:{subject:relation[0],predicate:relation[1],object:relation[2]},quotes,evidence_through:when,
      sources:quotes.filter(q=>q.role==='support').map(q=>q.id),earlier:quotes.filter(q=>q.role==='earlier').map(q=>q.id),...extra};
    const inputs=quotes.map(q=>({id:q.id,revision:originals[q.id].created_at}));
    return {id:run_id,project,published_at,type:'review',model:'review-fixture',provider:'fixture',version:'test-v1',
      inputs,targets:1,rejected:index===1?2:0,invalid:0,replacements:index===1?1:0,cost_usd:.00084,findings:[finding]};
  }
  const entries=[
    review(1,'Weekly report','decision','change','Nightwatch now sends the sky report on Fridays instead of Tuesdays.',
      ['Nightwatch','reports_on','Friday'],[quote(1,'support','Move the weekly sky report to Friday. That gives us another night of observations.'),quote(2,'earlier','Nightwatch should send the sky report every Tuesday.')]),
    review(2,'Notification preferences','preference','pattern','Mira prefers quiet alerts during observing sessions.',
      ['Mira Chen','prefers','Quiet alerts'],[quote(3,'support','Mira asked to silence alerts at the telescope.'),quote(4,'support','Mira wants a quiet mode when we start observing.')]),
    review(3,'Storage policy','constraint','conflict','Two different retention periods are recorded for raw images.',
      ['Nightwatch','retains','Raw images'],[quote(5,'support','Raw frames should be kept for thirty days.'),quote(6,'contrary','We have to keep all raw images for six months.')]),
    review(4,'Chart display','preference','report','Nightwatch defaults to low brightness during night sessions.',
      ['Nightwatch','prefers','Dim charts'],[quote(7,'support','The Nightwatch chart should start dimmed after dark.')]),
    review(5,'Camera focus','decision','report','The camera was refocused before the first observing run.',
      ['Sky camera','calibrated_by','Emil Park'],[quote(8,'support','Emil Park refocused the sky camera before the first run.')],{historical:true})
  ];
  const status={state:'paused',checked:when,last_published:entries[0].published_at,current_sources:42,
    local_only:19,pending:3,reviewed:20,rejected:2,withdrawn_batches:0,facts:5,conflicts:1,daily_cents:10,
    manage:true,spend:{day:'2026-09-18',used:4125,total:8232,calls:10}};
  return {graph,originals,entries,status};
}

export async function serveExample(page, data=example()) {
  const hidden=new Set();
  await page.route('**/api/**', route=>{
    const req=route.request();
    const path=decodeURIComponent(new URL(req.url()).pathname);
    const ok=json=>route.fulfill({json});
    if(path==='/api/auth/me') return ok({username:'observer',scopes:['read','write','admin']});
    if(path==='/api/settings') return ok({settings:[]});
    if(path==='/api/stats') return ok({project_breakdown:[{id:'observatory'},{id:'outreach'}]});
    if(path==='/api/graph') return ok(data.graph);
    if(path==='/api/dreams/status') return ok({...data.status,withdrawn_batches:hidden.size});
    if(path==='/api/dreams/activity') {
      const source=new URL(req.url()).searchParams.get('source');
      return ok({entries:data.entries.filter(e=>!hidden.has(e.id)), coverage:source ? data.coverage || 'reviewed' : undefined});
    }
    if(path==='/api/dreams/reviews') return ok({reviews:data.entries.map(e=>({...e,hidden:hidden.has(e.id),inputs:e.inputs.length,findings:hidden.has(e.id)?[]:e.findings}))});
    if(path.endsWith('/visibility')) {
      const id=path.split('/').at(-2);
      if(req.postDataJSON().hidden) hidden.add(id); else hidden.delete(id);
      return ok({id,hidden:hidden.has(id)});
    }
    if(path.startsWith('/api/memory/')) return ok(data.originals['memory:'+path.split('/').at(-1)]);
    if(path.startsWith('/api/entity/')) return ok(data.graph.nodes.find(n=>n.id.endsWith(':'+path.split('/').at(-1))));
    return route.fulfill({status:404,json:{}});
  });
}
