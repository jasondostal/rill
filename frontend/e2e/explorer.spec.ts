import { test, expect } from '@playwright/test';
import { example, serveExample } from './explorer-data.js';

const button = (page, name) => page.getByRole('button', {name, exact: true});
const link = (page, name) => page.getByRole('link', {name, exact: true});
const checkWidth = async page => expect(await page.evaluate(()=>
  document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

test('navigate the graph, aliases, origin filters, complete lists, history and a multi-hop path', async ({ page }) => {
  const calls = [];
  page.on('request', req => { if (req.url().includes('/api/')) calls.push(new URL(req.url()).pathname); });
  await serveExample(page);
  await page.goto('/graph');
  await expect(page.locator('.totals')).toContainText('24 nodes');
  await expect(page.locator('aside h2')).toHaveText('Nightwatch');
  await button(page,'Next neighbors').click();
  await expect(page.locator('.pager')).toContainText('of 15');
  await button(page,'Previous neighbors').click();
  await button(page,'Zoom in').click();
  await expect(button(page,'Fit graph')).toHaveText('130%');
  await button(page,'Fit graph').click();
  await button(page,'Focus on Mira Chen').click();
  await expect(page.locator('aside h2')).toHaveText('Mira Chen');
  await page.goBack();
  await expect(page.locator('aside h2')).toHaveText('Nightwatch');
  await button(page,'Inspect Nightwatch → uses → Sky camera').click();
  await expect(page.locator('aside .original')).toContainText('Nightwatch uses Sky camera.');
  expect(calls.filter(x=>x.startsWith('/api/memory/'))).toEqual(['/api/memory/source2']);
  await button(page,'Nightwatch').first().click();
  await page.keyboard.press('/');
  const search=page.getByRole('combobox',{name:'Find a node or alias'});
  await expect(search).toBeFocused();
  await search.fill('sky moni');
  await search.press('Enter');
  await button(page,'Find a path').click();
  const target=page.getByPlaceholder('Find a destination');
  await target.fill('Tripod');
  await target.press('Enter');
  await expect(page.locator('.path .step')).toHaveCount(2);
  await page.locator('.path .step').last().click();
  await expect(page.locator('aside .original')).toContainText('Sky camera mounted on Tripod.');
  await button(page,'List').click();
  await expect(page.locator('.node-list button')).toHaveCount(24);
  await button(page,'Saved').click();
  await expect(page.locator('.totals')).toContainText('0 dream links');
  await button(page,'Filters').click();
  await page.getByLabel('Include history').check();
  await expect(page.locator('.totals')).toContainText('27 saved links');
  await page.getByRole('combobox',{name:'Relationship',exact:true}).selectOption('runs_at');
  await expect(page.locator('.totals')).toContainText('3 saved links');
  await button(page,'Reset').click();
  await button(page,'Whole graph').click();
  await expect(page.locator('g.dot')).toHaveCount(24);
  await page.locator('g.dot[aria-label="Select Mira Chen"]').click();
  await expect(page.locator('aside h2')).toHaveText('Mira Chen');
  await button(page,'Neighbors').click();
  await expect(button(page,'Focus on Nightwatch')).toBeVisible();
  expect(calls.filter(x=>x==='/api/graph')).toHaveLength(1);
  expect(calls.filter(x=>x==='/api/dreams/activity')).toHaveLength(1);
  await checkWidth(page);
});

test('an entity can open the exact saved link and its original, including closed links', async ({page}) => {
  const data = example();
  const center = data.graph.nodes[0];
  center.mentions = [];
  center.edges = data.graph.edges.filter(e=>e.subject===center.id).map(e=>{
    const other = data.graph.nodes.find(n=>n.id===e.object);
    return {...e, direction:'out', other_id:other.id, other_type:other.type, other_name:other.name};
  });
  await serveExample(page, data);
  await page.route('**/api/docs?*', route=>route.fulfill({json:{documents:[]}}));
  await page.goto('/entities/project/n0');
  await link(page,'Inspect uses link with Sky camera in Graph').click();
  await expect(page.locator('aside .original')).toContainText('Nightwatch uses Sky camera.');
  await page.goBack();
  await link(page,'Inspect runs_at link with West Dome in Graph').click();
  await expect(page.locator('aside .original')).toContainText('Nightwatch runs at West Dome.');
  await expect(page.locator('aside .detail')).toContainText('Historical');
});

test('trace a dream to both quotations, mapped relationship, original and back', async ({ page }) => {
  await serveExample(page);
  await page.goto('/dreams');
  await expect(page.locator('.worker')).toContainText('Paused');
  await page.locator('.worker .bar').click();
  await expect(page.locator('.worker')).toContainText('Lifetime spend');
  await page.locator('.worker .bar').click();
  await page.locator('.facets button').filter({hasText:'Changes'}).click();
  await expect(page.locator('.stream .row')).toHaveCount(1);
  await page.locator('.stream .row').click();
  await expect(page.locator('.reading-pane blockquote')).toHaveCount(2);
  await expect(page.locator('.reading-pane blockquote').first()).toContainText('Tuesday');
  await page.locator('.reading-pane .relation').click();
  await expect(page.locator('aside')).toContainText('Move the weekly sky report to Friday');
  await page.reload();
  await expect(page.locator('aside')).toContainText('Dream finding');
  await link(page,'Open in Dreams').click();
  await expect(page.locator('.reading-pane h2')).toHaveText('Weekly report');
  await page.locator('.passage a').last().click();
  await expect(page.locator('pre.details')).toContainText('Move the weekly sky report');
  await link(page,'Trace in Dreams').click();
  await expect(page.locator('.stream .row')).toHaveCount(1);
  await expect(page.locator('.notice')).toContainText('Used in 1 review');
  await expect(page.locator('.notice')).toContainText('Automatic review covered this revision');
  await button(page,'All memories').click();
  await expect(page.locator('.stream .row')).toHaveCount(5);
  await page.getByLabel('Search dreams').fill('six months');
  await expect(page.locator('.stream .row')).toHaveCount(1);
  await expect(page.locator('.reading-pane')).toContainText('Unresolved conflict');
  await expect(page.locator('.reading-pane')).toContainText('Contrary evidence');
  await button(page,'Inspect review').click();
  await expect(page.locator('.reading-pane')).toContainText('review-fixture');
  await page.getByText('Inputs and revisions',{exact:false}).click();
  await expect(page.locator('.reading-pane .input')).toHaveCount(2);
  await checkWidth(page);
});

test('a trace explains an unreviewed note and separates context from cited evidence', async ({page})=>{
  const data=example();
  data.coverage='local';
  await serveExample(page,data);
  await page.goto('/dreams?source=memory:source1');
  await expect(page.locator('.notice')).toContainText('Local only');
  await expect(page.locator('main')).toContainText('No published review uses this memory');
  await button(page,'All memories').click();
  await expect(page.locator('.stream .row')).toHaveCount(5);
  await page.goBack();
  await expect(page.locator('.notice')).toContainText('Local only');
  data.entries[0].inputs.push({id:'memory:context',revision:data.graph.at});
  data.coverage='reviewed';
  await page.goto('/dreams?source=memory:context');
  await expect(page.locator('.notice')).toContainText('Cited by 0 findings · Used in 1 review');
  await button(page,'See reviews that used it').click();
  await expect(page.locator('.stream .row')).toHaveCount(1);
});

test('move from an original to its connections and expand around the selected node', async ({page})=>{
  await serveExample(page);
  await page.goto('/memories/source2');
  await page.locator('.breadcrumb a[href^="/graph"]').click();
  await expect(page.locator('.totals')).toContainText('1 saved link');
  await expect(page.locator('.totals')).toContainText('2 nodes');
  await page.goto('/graph?source=memory:note1');
  await expect(page.locator('.totals')).toContainText('1 dream link');
  await expect(page.locator('.totals')).toContainText('0 saved links');
  await expect(page.locator('aside h2')).toHaveText('Nightwatch');
  await button(page, 'Focus on Friday').click();
  await button(page,'Expand to full graph').click();
  await expect(page.locator('.totals')).toContainText('24 nodes');
  await expect(page.locator('aside h2')).toHaveText('Friday');
  await page.goBack();
  await expect(page.locator('.totals')).toContainText('2 nodes');
  await page.goto('/graph?source=memory:missing');
  await expect(page.locator('main')).toContainText('No current connections');
});

test('a hidden review can be restored without showing the withdrawn interpretation',async ({page})=>{
  await serveExample(page);
  await page.goto('/dreams');
  await button(page,'Inspect review').click();
  await button(page,'Hide review').click();
  await button(page,'Cancel').click();
  await button(page,'Hide review').click();
  await button(page,'Confirm hide').click();
  await expect(button(page,'Restore review')).toBeVisible();
  await expect(page.locator('main')).not.toContainText('Friday');
  await button(page,'Restore review').click();
  await button(page,'Confirm restore').click();
  await expect(page.locator('.reading-pane')).toContainText('Friday');
  await page.locator('.reading-pane .sibling').click();
  await expect(page.locator('.passage')).toHaveCount(2);
});

test('read-only, empty, partial and retry states remain usable',async ({page})=>{
  const data=example();
  data.status.manage=false;
  await serveExample(page,data);
  await page.route('**/api/dreams/activity',route=>route.fulfill({status:503,json:{}}),{times:1});
  await page.goto('/graph');
  await expect(page.getByRole('alert')).toContainText('Only saved links');
  await expect(page.locator('aside h2')).toHaveText('Nightwatch');
  await button(page,'Retry').click();
  await expect(page.locator('.totals')).toContainText('4 dream links');
  await page.goto('/dreams');
  await button(page,'Inspect review').click();
  await expect(page.locator('.reading-pane .receipt-id')).toBeVisible();
  await expect(button(page,'Hide review')).toHaveCount(0);
  await expect(button(page,'Hidden')).toHaveCount(0);
  await page.route('**/api/graph', route=>route.fulfill({status:500,json:{}}),{times:1});
  data.entries=[];
  data.graph.nodes=[];
  data.graph.edges=[];
  await page.goto('/graph');
  await expect(page.getByRole('alert')).toContainText('Could not load the graph');
  await button(page,'Retry').click();
  await expect(page.locator('main')).toContainText('No graph connections yet');
  await page.goto('/dreams');
  await expect(page.locator('main')).toContainText('No published reviews yet');
});

test('sidebar scopes both views and all projects restores them',async ({page})=>{
  await serveExample(page);
  await page.goto('/graph');
  await page.locator('.selector .trigger').click();
  await page.locator('.selector').getByText('outreach',{exact:true}).click();
  await expect(page.locator('.totals')).toContainText('3 nodes');
  await page.locator('nav.sidebar a[href="/dreams"]').click();
  await expect(page.locator('main')).toContainText('No matches');
  await page.locator('.selector .trigger').click();
  await page.locator('.selector button').filter({hasText:'Clear all'}).first().click();
  await expect(page.locator('.stream .row')).toHaveCount(5);
});

test('explain real ranking fields without turning scores into confidence', async ({page})=>{
  const data=example();
  await serveExample(page,data);
  let request;
  await page.route('**/api/recall', route=>{
    request=route.request().postDataJSON();
    return route.fulfill({json:{
      trace:{candidates:{local:4,graph:1,evidence:1},unavailable:['keyword']},
      memories:[{...data.originals['memory:source2'],score:.031,signals:[
        {channel:'local',rank:2},
        {channel:'graph',rank:1,via:'memory:source1 / project:n0 / assertion:link1 (uses) / tool:n2'},
        {channel:'evidence',rank:1,via:data.entries[0].id+' / source'}
      ]}],entities:[],findings:data.entries[0].findings}
    });
  });
  await page.goto('/search');
  await page.locator('.query').fill('sky camera');
  await button(page,'Search').click();
  await page.locator('details.trace summary').click();
  expect(request.explain).toBe(true);
  await expect(page.locator('.trace')).toContainText('Graph 1');
  await expect(page.locator('.trace')).toContainText('Unavailable during this search');
  await page.locator('.why summary').click();
  await expect(page.locator('.why')).toContainText('Graph · #1');
  await page.locator('.findings summary').click();
  await expect(link(page,'Inspect in Dreams')).toHaveAttribute('href','/dreams?finding=f1');
  await expect(link(page,'See in Graph')).toHaveAttribute('href','/graph?edge=dream%3Af1');
  await page.locator('.steps a[href^="/graph?edge"]').click();
  await expect(page.locator('aside .original')).toContainText('Nightwatch uses Sky camera.');
  expect(page.url()).not.toContain('sky+camera');
});

test.describe('phone interaction',()=>{
  test.use({
    viewport:{width:390,height:844},hasTouch:true,
    // Firefox supports touch and narrow viewports, but has no mobile mode.
    isMobile: async ({browserName}, use) => use(browserName !== 'firefox')
  });
  test('separate unique entity matches from review wording',async ({page})=>{
    const data=example();
    data.entries[3].findings[0].relation.subject='Observatory software';
    await serveExample(page,data);
    await page.goto('/graph?layer=dream');
    const options=page.getByRole('group',{name:'Ends matching saved entities'});
    await expect(options).toContainText('Both 1');
    await expect(options).toContainText('One 2');
    await expect(options).toContainText('Neither 1');
    await options.getByRole('button',{name:'Neither 1'}).tap();
    await expect(page.locator('.totals')).toContainText('1 dream link');
    await page.locator('aside .links button.link').first().tap();
    await expect(page.locator('aside')).toContainText('Neither matched a unique saved name or alias.');
    await options.getByRole('button',{name:'Neither 1'}).tap();
    await expect(page.locator('.totals')).toContainText('4 dream links');
    await options.getByRole('button',{name:'Both 1'}).tap();
    await page.locator('.layers button').filter({hasText:'All'}).tap();
    await expect(page.locator('.totals')).toContainText('26 saved links');
    expect(page.url()).not.toContain('matched=');
    await checkWidth(page);
  });
  test('navigate from a diagram to a decision, its evidence and the review', async ({page})=>{
    await serveExample(page);
    await page.goto('/graph');
    await button(page,'Inspect Nightwatch → reports_on → Friday').tap();
    await expect(page.locator('aside .point')).toBeInViewport();
    await link(page,'Open in Dreams').tap();
    await expect(page.locator('article h2')).toHaveText('Weekly report');
    await expect(page.locator('article .passage').first()).toBeInViewport();
    await button(page,'Inspect review').tap();
    await expect(page.locator('article')).toContainText('Context inputs');
    await button(page,'Reviews').tap();
    await expect(page.locator('.stream')).toBeVisible();
    await checkWidth(page);
    await button(page,'Toggle navigation').tap();
    await page.locator('nav.sidebar a[href="/graph"]').tap();
    await button(page,'Focus on Mira Chen').tap();
    await expect(page.locator('aside h2')).toHaveText('Mira Chen');
    await checkWidth(page);
  });

  test('long phrases stay in their panes on narrow screens', async ({page})=>{
    const data=example();
    const phrase='UnusuallyLongLabel'.repeat(14);
    data.graph.nodes[0].name=phrase;
    data.entries[0].findings[0].relation.subject=phrase;
    data.entries[0].findings[0].text=phrase;
    data.entries[0].findings[0].scope=phrase;
    await serveExample(page,data);
    for (const w of [320,375,768]) {
      await page.setViewportSize({width:w,height:740});
      for(const url of ['/graph','/graph?edge=dream%3Af1','/dreams','/dreams?finding=f1','/dreams?tab=reviews']) {
        await page.goto(url);
        await page.locator('main .workbench, main .panes').waitFor();
        await checkWidth(page);
      }
    }
  });
});

test('a dense graph runs off the UI thread and wide labels fit at multiple widths', async ({page})=>{
  const data=example();
  const {nodes,edges}=data.graph;
  for(let i=0;i<805;i++){
    const id='tool:wide'+i;
    nodes.push({id,type:'tool',name:'Worldwide Wide Field Controller '+i,aliases:[],mentions:[]});
    for(const parent of [nodes[0],nodes[i%19+1]]){
      edges.push({id:'assertion:wide'+edges.length,subject:parent.id,object:id,predicate:'MONITORS_WIDE_ROADWAYS',
        source:'memory:source1',active:true,weight:1,valid_from:data.graph.at,valid_until:undefined});
    }
  }
  nodes[0].name='Worldwide wide region monitoring station';
  data.entries=[];
  await serveExample(page,data);
  await page.goto('/graph');
  const verify=async()=>{
    const problems=await page.locator('.art > svg').evaluate(svg=>{
      const bounds=svg.getBoundingClientRect();
      const text=[...svg.querySelectorAll('text')].map(t=>t.getBoundingClientRect());
      return text.filter((a,i)=>a.left<bounds.left-1 || a.right>bounds.right+1 ||
        a.top<bounds.top-1 || a.bottom>bounds.bottom+1 || text.slice(i+1).some(b=>
          a.left<b.right && a.right>b.left && a.top<b.bottom && a.bottom>b.top)).length;
    });
    expect(problems).toBe(0);
  };
  for (const width of [320,390,768,1280,1440]) {
    await page.setViewportSize({width,height:884});
    await expect(page.locator('.art .vertex').first()).toBeVisible();
    await page.evaluate(()=>new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve))));
    await verify();
    await checkWidth(page);
  }
  const input=page.getByRole('combobox',{name:'Find a node or alias'});
  await input.fill('Controller');
  await expect(page.getByRole('option')).toHaveCount(40);
  await page.getByRole('button',{name:/Show more · 40 of/}).click();
  await expect(page.getByRole('option')).toHaveCount(80);
  await input.press('Escape');
  const worker=page.waitForEvent('worker');
  await button(page,'Whole graph').click();
  await worker;
  await expect(page.locator('g.dot')).toHaveCount(nodes.length,{timeout:15000});
  await expect(page.locator('.art text').first()).toBeVisible();
  await verify();
  await button(page,'Zoom in').click();
  await verify();
  await button(page,'List').click();
  await expect(page.locator('.node-list')).toContainText('Show more nodes');
});

test('recover from an interrupted route download at the same address', async ({page})=>{
  await serveExample(page);
  let offline=true, interrupted=0;
  await page.route('**/*',route=>{
    const path=decodeURIComponent(new URL(route.request().url()).pathname);
    // In a SvelteKit build nodes 0 and 1 are the root layout and error
    // boundary. WebKit can request the same chunk again during startup.
    // Keep the interruption in place until the recovery screen appears.
    if(offline && (/\/_app\/immutable\/nodes\/(?![01]\.)\d+\.[^/]+\.js$/.test(path) ||
        path.endsWith('/routes/dreams/+page.svelte'))){
      interrupted++;
      return route.fulfill({status:503,body:'Test interruption'});
    }
    return route.fallback();
  });
  await page.goto('/dreams?finding=f1');
  const reload=button(page,'Reload view');
  await expect(reload).toBeVisible();
  expect(interrupted).toBeGreaterThan(0);
  offline=false;
  await reload.click();
  await expect(page.locator('article h2')).toHaveText('Weekly report');
  await expect(page).toHaveURL(/\/dreams\?finding=f1$/);
});
