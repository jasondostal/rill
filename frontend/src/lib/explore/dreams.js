import { inScope, normalize, matchesSource, evidence } from './shared.js';
import { recordKey } from '#lib/memory.js';

const reasons = new Map(Object.entries({
  before_cutoff: 'Predates automatic review and lacks individual approval',
  structured: 'Structured memory or outcome needs individual approval',
  edited: 'Edited revision needs individual approval',
  sender: 'Capture source is unknown or unapproved',
  project: 'No automatic review rule for this project',
  wording: 'Text falls outside the approved topics',
  hold: 'Flagged for individual review',
  excluded: 'Matched an exclusion or sensitive content check',
  invalid: 'Invalid or unsupported input',
  redacted: 'No text remains after removing private values',
  size: 'Exceeds the review size limit',
  disabled: 'Automatic review is unavailable'
}));

export function localReason(code) {
  return reasons.get(code) || 'Outside the review policy';
}

export function coverageLabel(status) {
  return status.reviewed.toLocaleString() + ' of ' + status.current_sources.toLocaleString() + ' reviewed';
}

export const entryNames = { review: 'Review', handoff: 'Handoff', briefing: 'Curated briefing' };
export const salience = {
  standing: 'Expected to matter across sessions',
  handoff: 'Useful for continuing the work',
  reference: 'Useful when the topic comes up'
};

export function usd(value) {
  if (!Number.isFinite(value)) return 'Unreported';
  return '$' + value.toFixed(value > 0 && value < .0001 ? 6 : value < 1 ? 4 : 2);
}

export function isChange(f) {
  return f.kind === 'change' || f.kind === 'correction';
}

export const facets = [
  { id: '', name: 'All', match: () => true },
  { id: 'changes', name: 'Changes', match: isChange },
  { id: 'preferences', name: 'Preferences', match: f=>['preferences','preference'].includes(f.section) },
  { id: 'decisions', name: 'Decisions', match: f=>['decisions','decision'].includes(f.section) },
  { id: 'conflicts', name: 'Conflicts', match: f=>f.kind === 'conflict' },
  { id: 'history', name: 'History', match: f=>f.historical }
];

function matchEntry(e, term) {
  return normalize([e.project, e.model, e.provider, entryNames[e.type], e.id].join(' ')).includes(term);
}

function matchFinding(f, term) {
  return normalize([f.text, f.scope, f.kind, f.section, f.salience,
    f.relation?.subject, f.relation?.predicate?.replaceAll('_',' '), f.relation?.object,
    ...evidence(f).map(q=>q.text || '')].join(' ')).includes(term);
}

// Filter before counting. When tracing a source, reviews that saw the input
// remain inspectable even if no published finding cites it directly.
export function activity(entries, projects, source, search) {
  const term = normalize(search);
  const reviews = [], items = [];
  for (const entry of entries) {
    if (!inScope(entry.project, projects)) continue;
    if (source && !entry.inputs.some(input => recordKey(input.id) === recordKey(source))) continue;
    const all = !term || matchEntry(entry, term);
    const matches = entry.findings.filter(f=>all || matchFinding(f,term));
    if (!all && !matches.length) continue;
    reviews.push(entry);
    for (const f of matches) {
      if (!source || matchesSource(f,source)) items.push({ entry, finding:f });
    }
  }
  return { reviews, items };
}

export function reviewDescription(entry) {
  if (entry.type === 'briefing') return 'Published by an administrator. Evidence links open the selected memories.';
  if (entry.type === 'handoff') return 'A summary of the recent project window. Changes to its evidence can withdraw the summary.';
  return 'The reviewer checked new memories alongside related material. The findings below reflect subsequent updates.';
}
