import { inScope, normalize, evidence, matchesSource } from './shared.js';
import { recordKey } from '#lib/memory.js';

// Derive a graph for display only. A phrase can attach to a stored entity
// through an exact, unambiguous name or alias, even across project filters.
// Preserve original wording on the edge so that the link can be inspected.
export function network(snapshot, entries, projects, source = '') {
  const nodes = new Map(), names = new Map(), phrases = new Map();
  const edges = [];
  const sources = snapshot.sources;
  const sourceInScope = id => sources[id] && inScope(sources[id].project, projects) &&
    (!source || recordKey(id) === recordKey(source));
  for (const row of snapshot.nodes) {
    const mentions = (row.mentions || []).filter(sourceInScope);
    nodes.set(row.id, { ...row, mentions, saved: (!source && !projects.length) || mentions.length > 0 });
    for (const term of [row.name, ...(row.aliases || [])]) {
      const key = normalize(term);
      if (!key) continue;
      if (!names.has(key)) names.set(key, row.id);
      else if (names.get(key) !== row.id) names.set(key, null);
    }
  }
  for (const row of snapshot.edges) {
    if (row.source ? !sourceInScope(row.source) : source || !inScope('', projects)) continue;
    if (!nodes.has(row.subject) || !nodes.has(row.object)) continue;
    nodes.get(row.subject).saved = nodes.get(row.object).saved = true;
    edges.push({ ...row, project: sources[row.source]?.project, origin: 'saved' });
  }

  function endpoint(name, entry, locator) {
    const key = normalize(name);
    const match = names.get(key);
    if (match) return match;
    // Keep phrases project-local and opaque in browser history. The same
    // spelling in two projects is insufficient evidence for a shared identity.
    const phrase = JSON.stringify([entry.project, key]);
    if (!phrases.has(phrase)) {
      const id = 'phrase:' + locator;
      nodes.set(id, { id, name, type: 'phrase', project: entry.project, mentions: [], ambiguous: match === null });
      phrases.set(phrase, id);
    }
    return phrases.get(phrase);
  }

  for (const entry of entries) {
    if (!inScope(entry.project, projects)) continue;
    for (const f of entry.findings) {
      if (!f.relation) continue;
      const { subject, predicate, object } = f.relation;
      if (!subject || !object || !predicate) continue;
      // Assign phrase IDs before tracing citations so expanding a source
      // back into the full graph can retain the same selected node.
      const a = endpoint(subject, entry, f.id + ':s');
      const b = endpoint(object, entry, f.id + ':o');
      if (source && !matchesSource(f,source)) continue;
      edges.push({
        id: 'dream:' + f.id, origin: 'dream', finding: f, entry, predicate,
        subject: a, object: b,
        project: entry.project, active: !f.historical, conflict: f.kind === 'conflict'
      });
    }
  }
  return { nodes, edges, sources };
}

export function otherEnd(edge, id) {
  return edge.subject === id ? edge.object : edge.subject;
}

export function filterNetwork(all, { layer = '', type = '', predicate = '', history = false, matched = '' } = {}) {
  const incident = new Map(), byID = new Map();
  const matches = { both:0, one:0, neither:0 };
  function add(id, edge) {
    if (!incident.has(id)) incident.set(id, []);
    incident.get(id).push(edge);
  }
  for (const e of all.edges) {
    if (!e.active && !history) continue;
    if (layer && e.origin !== layer) continue;
    if (predicate && e.predicate !== predicate) continue;
    if (type && all.nodes.get(e.subject).type !== type && all.nodes.get(e.object).type !== type) continue;
    if (e.origin === 'dream') {
      const a = all.nodes.get(e.subject).type !== 'phrase';
      const b = all.nodes.get(e.object).type !== 'phrase';
      const group = a && b ? 'both' : a || b ? 'one' : 'neither';
      matches[group]++;
      if (layer === 'dream' && matched && group !== matched) continue;
    }
    add(e.subject, e);
    if (e.object !== e.subject) add(e.object, e);
    byID.set(e.id, e);
  }
  const nodes = new Map();
  for (const n of all.nodes.values()) {
    const links = incident.get(n.id) || [];
    if (!links.length && (!n.saved || predicate || (type && type !== n.type) || layer === 'dream')) continue;
    nodes.set(n.id, { ...n, links, degree: links.length });
  }
  const ranked = [...nodes.values()].sort((a, b) => b.degree - a.degree ||
    b.mentions.length - a.mentions.length || Number(a.type === 'phrase') - Number(b.type === 'phrase') ||
    a.name.localeCompare(b.name) || a.id.localeCompare(b.id));
  return { nodes, ranked, edges: [...byID.values()], byID, matches, sources: all.sources };
}

export function searchNodes(ranked, query, type = '') {
  const term = normalize(query);
  const results = [];
  for (const node of ranked) {
    if (type && node.type !== type) continue;
    const terms = [node.name, ...(node.aliases || [])].map(normalize);
    const score = !term || terms.includes(term) ? 0 : terms.some(t => t.startsWith(term)) ? 1 :
      terms.some(t => t.includes(term)) ? 2 : -1;
    if (score !== -1) results.push({ node, score });
  }
  return results.sort((a, b) => a.score - b.score).map(r => r.node);
}

function priority(edge) {
  return Number(edge.active) * 8 + Number(!!edge.conflict) * 4 +
    Number(['change', 'correction'].includes(edge.finding?.kind)) * 2 + Number(edge.origin === 'dream');
}

// One spot per neighbor, even for parallel or reciprocal relationships. The
// inspector lists every individual edge. Show a mix of origins on page one.
export function neighbors(view, center) {
  if (!center) return [];
  const pairs = new Map();
  for (const e of center.links) {
    const id = otherEnd(e, center.id);
    if (!pairs.has(id)) pairs.set(id, { node: view.nodes.get(id), edges: [] });
    pairs.get(id).edges.push(e);
  }
  const saved = [], dreams = [];
  for (const pair of pairs.values()) {
    pair.edges.sort((a, b) => priority(b) - priority(a) || (b.weight || 0) - (a.weight || 0));
    (pair.edges[0].origin === 'dream' ? dreams : saved).push(pair);
  }
  for (const group of [saved, dreams]) {
    group.sort((a, b) => priority(b.edges[0]) - priority(a.edges[0]) ||
      b.edges.length - a.edges.length || b.node.degree - a.node.degree || a.node.name.localeCompare(b.node.name));
  }
  const result = [];
  for (let i = 0; i < Math.max(saved.length, dreams.length); i++) {
    if (i < saved.length) result.push(saved[i]);
    if (i < dreams.length) result.push(dreams[i]);
  }
  return result;
}

export function citationIDs(node) {
  const ids = new Set(node.mentions);
  for (const edge of node.links) {
    if (edge.source) ids.add(edge.source);
    if (edge.finding) for (const q of evidence(edge.finding)) ids.add(q.id);
  }
  return [...ids];
}

// Shortest connection in the visible graph. Both directions are traversable;
// each step keeps its actual predicate, direction and evidence for inspection.
export function findPath(view, start, end) {
  if (!view.nodes.has(start) || !view.nodes.has(end)) return null;
  const from = new Map([[start, null]]);
  const queue = [start];
  for (const id of queue) {
    if (id === end) break;
    for (const e of view.nodes.get(id).links) {
      const other = otherEnd(e, id);
      if (from.has(other)) continue;
      from.set(other, { prev: id, edge: e, next: other });
      queue.push(other);
    }
  }
  if (!from.has(end)) return null;
  const path = [];
  for (let step = from.get(end); step; step = from.get(step.prev)) path.push(step);
  return path.reverse();
}
