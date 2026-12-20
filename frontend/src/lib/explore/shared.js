import { GLOBAL_PROJECT, entityColor } from '#lib/colors.js';
import { recordKey } from '#lib/memory.js';

export function inScope(project, projects) {
  return !projects.length || projects.includes(project || GLOBAL_PROJECT);
}

export function nodeColor(type) {
  return type === 'phrase' ? 'var(--k-identity)' : entityColor(type);
}

export function label(key) {
  if (!key) return '';
  const value = key.replaceAll('_', ' ');
  return value[0].toUpperCase() + value.slice(1);
}

export function date(value, full = false) {
  if (!value || value.startsWith('0001-')) return 'Unknown';
  const time = new Date(value);
  if (Number.isNaN(+time)) return 'Unknown';
  return time.toLocaleString(undefined, {
    month: 'short', day: 'numeric', year: 'numeric',
    ...(full ? { hour: 'numeric', minute: '2-digit' } : {})
  });
}

export function count(n, name, plural = name + 's') {
  return n.toLocaleString() + ' ' + (n === 1 ? name : plural);
}

export function shortID(id) {
  const key = recordKey(id);
  return key.length > 13 ? key.slice(0,5) + '…' + key.slice(-6) : key;
}

export const roles = [
  ['sources', 'support'], ['earlier', 'earlier'],
  ['exceptions', 'exception'], ['contrary', 'contrary']
];

export function evidence(f) {
  if (f.quotes?.length) return f.quotes;
  return roles.flatMap(([key, role]) => (f[key] || []).map(id => ({ id, role })));
}

export function matchesSource(f, id) {
  return evidence(f).some(q => recordKey(q.id) === recordKey(id));
}

export function detailsHref(finding) {
  return '/dreams?' + new URLSearchParams(finding.id ? { finding: finding.id } : { run: finding.run_id });
}

export function graphHref(node) {
  return '/graph?' + new URLSearchParams({ node: node.id });
}

export function relationHref(finding) {
  return '/graph?' + new URLSearchParams({ edge: 'dream:' + finding.id, ...(finding.historical ? { history: '1' } : {}) });
}

export function normalize(value) {
  return (value || '').normalize('NFC').trim().toLowerCase().replace(/\s+/g, ' ');
}
