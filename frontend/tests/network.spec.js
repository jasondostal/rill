import { test } from 'node:test';
import assert from 'node:assert/strict';
import { filterNetwork, network, neighbors, searchNodes, citationIDs, findPath } from '#lib/explore/network.js';
import { evidence, matchesSource, graphHref, relationHref } from '#lib/explore/shared.js';
import { memoryHref, entityHref } from '#lib/memory.js';

const snapshot = {
  nodes: [
    { id: 'project:x', type: 'project', name: 'Tide pool', aliases: ['Tidal', 'Waves'], mentions: ['m1', 'm2'] },
    { id: 'place:y', type: 'place', name: 'Waves', mentions: ['m2'] },
    { id: 'person:z', type: 'person', name: 'Alex', aliases: ['A', 'A'] },
    { id: 'tool:w', type: 'tool', name: 'Camera' }
  ],
  edges: [
    { id: 'a', subject: 'person:z', object: 'project:x', source: 'm1', predicate: 'works_on', active: true },
    { id: 'b', subject: 'project:x', object: 'place:y', source: 'm2', predicate: 'in', active: true },
    { id: 'c', subject: 'place:y', object: 'project:x', source: 'm2', predicate: 'near', active: false },
    { id: 'd', subject: 'person:z', object: 'tool:w', predicate: 'uses', active: true }
  ],
  sources: { m1: { project: 'dive' }, m2: { project: 'sea' } }
};
const entry = (id, project, subject, object, historical = false) => ({
  id, project, findings: [{
    id, project, historical, quotes: [{ id: 'n1', role: 'support', text: 'Passage' }],
    relation: { subject, predicate: 'uses', object }
  }]
});
const receipts = [
  entry('f', 'dive', ' tidal ', 'Waves'),
  entry('g', 'dive', 'A', 'waves'),
  entry('h', 'sea', 'Tide  pool', 'Waves'),
  entry('i', 'dive', 'Alex', 'Old lens', true)
];

test('attach exact aliases once, leave collisions as labeled phrases in their own project', () => {
  const all = network(snapshot, receipts, []);
  const view = filterNetwork(all);
  const first = view.byID.get('dream:f');
  assert.equal(first.subject, 'project:x');
  assert.equal(view.nodes.get(first.object).ambiguous, true);
  assert.equal(view.byID.get('dream:g').object, first.object);
  assert.notEqual(view.byID.get('dream:h').object, first.object);
  assert.equal(view.byID.get('dream:g').subject, 'person:z');
  assert.equal(view.byID.get('dream:h').subject, 'project:x');
  assert.equal(view.byID.has('dream:i'), false);
  assert.equal(view.byID.has('c'), false);
  assert(!view.ranked.some(n => n.name === 'Old lens'));
  const history = filterNetwork(all, { history: true });
  assert.equal(history.edges.length, 8);
  assert.equal(filterNetwork(all,{layer:'saved'}).nodes.size, 4);
  assert.equal(filterNetwork(all,{layer:'dream'}).nodes.has('place:y'), false);
  assert.equal(filterNetwork(all,{predicate:'in'}).nodes.size, 2);
  assert.equal(searchNodes(view.ranked, 'TiDAL')[0].id, 'project:x');
  assert.equal(searchNodes(view.ranked, '', 'tool')[0].name, 'Camera');
  assert.equal(snapshot.nodes[0].degree, undefined);
});

test('project filters follow original evidence, including mentions and direct unsourced links', () => {
  const a = filterNetwork(network(snapshot, receipts, ['dive']));
  assert.deepEqual([...a.byID.keys()], ['a','dream:f','dream:g']);
  assert(!a.nodes.has('place:y'));
  assert.deepEqual(citationIDs(a.nodes.get('project:x')), ['m1','n1']);
  const both = filterNetwork(network(snapshot, receipts, ['dive','sea']));
  assert.equal(both.edges.length, 5);
  const global = filterNetwork(network(snapshot, receipts, ['__global__']));
  assert.deepEqual([...global.byID.keys()], ['d']);
  assert.equal(filterNetwork(network(snapshot, receipts, ['missing'])).nodes.size, 0);
});

test('parallel links share a neighbor and keep both directions', () => {
  const v = filterNetwork(network(snapshot, receipts, []), { history: true });
  const pairs = neighbors(v, v.nodes.get('project:x'));
  assert.deepEqual(pairs.find(x => x.node.id === 'place:y').edges.map(x => x.id), ['b','c']);
  assert.equal(pairs.reduce((n,p) => n+p.edges.length,0), v.nodes.get('project:x').degree);
  assert.equal(pairs[1].edges[0].origin, 'dream');
});

test('evidence and deep links preserve identifiers, not query text', () => {
  assert.equal(memoryHref('memory:⟨one & two⟩'), '/memories/one%20%26%20two');
  assert.equal(entityHref({type:'project',id:'project:⟨1-abc⟩'}), '/entities/project/1-abc');
  assert.equal(graphHref({id:'tool:a&b'}), '/graph?node=tool%3Aa%26b');
  assert.equal(relationHref({id:'k',historical:true}), '/graph?edge=dream%3Ak&history=1');
  const f = { sources:['memory:abc'], earlier:['memory:def'], contrary:['memory:xyz'] };
  assert.deepEqual(evidence(f).map(x=>x.role), ['support','earlier','contrary']);
  assert.equal(matchesSource(f,'memory:⟨xyz⟩'),true);
  assert.equal(matchesSource(f,'other'),false);
});

test('paths preserve direction, use the visible links, and respect disconnected nodes', () => {
  const saved = filterNetwork(network(snapshot, receipts, []), { layer: 'saved' });
  const route = findPath(saved,'tool:w','place:y');
  assert.deepEqual(route.map(h=>h.edge.id), ['d','a','b']);
  assert.equal(route[0].edge.subject,'person:z');
  assert.equal(route[0].prev,'tool:w');
  assert.equal(findPath(saved,'tool:w','tool:w').length,0);
  assert.equal(findPath(saved,'tool:w','missing'),null);
  const split = filterNetwork(network({...snapshot,edges:snapshot.edges.slice(1)},[],[]));
  assert.equal(findPath(split,'tool:w','place:y'),null);
});

test('source tracing restricts saved links and citations while retaining stable phrase IDs', () => {
  const saved = filterNetwork(network(snapshot,receipts,[],'memory:m1'));
  assert.deepEqual([...saved.byID.keys()], ['a']);
  assert.deepEqual(saved.nodes.get('project:x').mentions,['m1']);
  assert.equal(saved.nodes.size,2);
  assert.equal(filterNetwork(network(snapshot,receipts,[],'absent')).nodes.size,0);
  const subset = structuredClone(receipts);
  subset[1].findings[0].quotes[0].id='other';
  const narrow = filterNetwork(network(snapshot,subset,[],'memory:other'));
  const full = filterNetwork(network(snapshot,subset,[]));
  assert.deepEqual([...narrow.byID.keys()],['dream:g']);
  assert.equal(narrow.byID.get('dream:g').object,full.byID.get('dream:g').object);
});
