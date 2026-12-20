// The disposable fixture supplies its bootstrap token on stdin. Chromium
// can request only this local instance. No test state goes to the live host.
import assert from 'node:assert/strict'
import { createRequire } from 'node:module'
import { readFileSync } from 'node:fs'

const require = createRequire(new URL('../../frontend/package.json', import.meta.url))
const { chromium } = require('playwright')
const host = process.argv[2]
assert.match(host, /^http:\/\/127\.0\.0\.1:\d+$/)
const token = readFileSync(0, 'utf8').trim()
const executablePath = process.env.CHROMIUM_PATH || undefined
const browser = await chromium.launch({ executablePath, headless: true })
const page = await browser.newPage({ baseURL: host })
const errors = []
const captured = []
let failFollowup = false
page.on('pageerror', err => errors.push(err.message))
page.on('response', response => {
  if (response.status() >= 400 && response.url().includes('/api/')) errors.push(response.status() + ' ' + response.url())
})
page.setDefaultTimeout(10000)
await page.route('**/*', route => {
  const req = route.request()
  const url = new URL(req.url())
  if (url.origin !== host) return route.abort()
  if (url.pathname === '/api/remember') captured.push(req.postDataJSON())
  if (failFollowup && req.method() === 'PATCH' && url.pathname.startsWith('/api/memory/')) {
    failFollowup = false
    return route.abort('failed')
  }
  return route.continue({ headers: { ...req.headers(), authorization: 'Bearer ' + token } })
})
const button = name => page.getByRole('button', { name, exact: true })
const labelled = name => page.getByLabel(name, { exact: true })
const visible = (selector, text) => page.locator(selector).filter({ hasText: text }).first().waitFor()
const note = 'Harbor signal at sunrise.\nUse the cobalt lens.'
const update = 'Harbor signal at sunset.\nUse the indigo lens.'
try {
  await page.goto('/memories')
  await visible('.mem-row', 'Emerald kayak')
  await labelled('New note').fill(note)
  await button('Save note').click()
  await visible('.mem-row', 'Harbor signal')
  await button('note').click()
  await page.locator('.mem-row').filter({ hasText: 'Harbor signal' }).first().click()
  await visible('pre.details', 'cobalt lens')
  assert.equal(await page.locator('pre.details').textContent(), note)
  await button('Pin').click()
  await button('Unpin').click()
  await button('Pin').waitFor()
  await button('Edit').click()
  await labelled('Note text').fill(update)
  await button('Save changes').click()
  await visible('pre.details', 'indigo lens')
  await page.goto('/')
  await visible('.recent-list', 'Harbor signal at sunset')
  await page.goto('/search')
  await page.locator('input.query').fill('indigo lens')
  await labelled('Kind').selectOption('note')
  await labelled('Search mode').selectOption('literal')
  await button('Search').click()
  await visible('.hits', 'Harbor signal at sunset')
  await page.locator('details.trace summary').click()
  await visible('.trace', 'Exact phrase')
  await page.locator('.hits .why summary').first().click()
  await visible('.hits .why', 'Exact phrase · #1')
  await page.locator('.hits a').first().click()
  await visible('pre.details', 'indigo lens')
  await page.goto('/orient')
  await page.locator('pre.blob').waitFor()
  await visible('.review', 'Background review · manual')
  await labelled('Task').fill('Which lens should I use for the harbor signal?')
  await button('Find context').click()
  await visible('pre.blob', 'Task evidence')
  await visible('pre.blob', 'indigo lens')
  assert.equal(new URL(page.url()).search, '')
  await page.keyboard.press('Control+k')
  await page.locator('[role=dialog] input').fill('indigo lens')
  await page.locator('[role=dialog] button').filter({ hasText: 'Harbor signal' }).first().click()
  await visible('pre.details', 'indigo lens')
  page.once('dialog', dialog => dialog.accept())
  await button('Forget').click()
  await visible('.mem-row', 'Emerald kayak')
  assert.equal(await page.locator('.mem-row').filter({ hasText: 'Harbor signal' }).count(), 0)

  await page.goto('/loops')
  const task = 'Inspect lighthouse batteries'
  await labelled('New loop').fill(task)
  failFollowup = true
  await button('Add').click()
  await button('Retry').click()
  const row = page.locator('.loop').filter({ hasText: task })
  await row.waitFor()
  await row.getByText('Snooze', { exact: true }).click()
  await row.getByText('Tomorrow', { exact: true }).click()
  await row.getByText(/until /).waitFor()
  await row.getByText('Close', { exact: true }).click()
  await labelled('Outcome').fill('All charged')
  await button('Close it').click()
  await row.waitFor({ state: 'detached' })
  assert.deepEqual(captured, [{ memory: note }, { memory: task }])
  // The embedded SPA must serve deep links under the same content policy
  // as the rest of the app, even before any relationship is published.
  await page.goto('/graph')
  await visible('main', 'No graph connections yet')
  await page.goto('/dreams')
  await visible('.worker', 'Manual')
  await visible('main', 'No published reviews yet')
  // Check both sides of a conflict and the admin withdrawal interaction
  // without sending synthetic notes to an inference provider.
  let hidden = false
  const reviewID = 'dream_page:p' + 'a'.repeat(64)
  const published = '2026-01-01T12:00:00Z'
  const finding = {
    id: 'opening', run_id: reviewID, scope: 'Opening hours', evidence_through: published,
    section: 'decision', kind: 'conflict', text: 'The opening time is disputed.',
    relation: { subject: 'Museum', predicate: 'opens at', object: 'an uncertain time' },
    quotes: [{ id: 'memory:first', role: 'support', text: 'Open at six.' },
      { id: 'memory:second', role: 'contrary', text: 'Open at seven.' }]
  }
  await page.route(host + '/api/dreams/**', route => {
    const req = route.request()
    const path = decodeURIComponent(new URL(req.url()).pathname)
    if (path.endsWith('/status')) return route.fulfill({ json: {
      state: 'ready', reviewed: 2, local_only: 1, pending: 0, conflicts: hidden ? 0 : 1,
      current_sources: 3, daily_cents: 5, spend: {used: 500, total: 500, calls: 1}, manage: true
    } })
    if (path.endsWith('/activity')) return route.fulfill({ json: { entries: hidden ? [] : [{
      id: reviewID, type: 'review', project: '', model: 'fixture', published_at: published,
      inputs: finding.quotes.map(q => ({ id: q.id, revision: published })), targets: 2, findings: [finding]
    }] } })
    if (path.endsWith('/reviews')) return route.fulfill({ json: { reviews: [{
      id: reviewID, published_at: '2026-01-01T12:00:00Z', inputs: 2, hidden, rejected: 0,
      replacements: 0, findings: hidden ? [] : [finding]
    }] } })
    assert.equal(path, '/api/dreams/' + reviewID + '/visibility')
    assert.equal(req.method(), 'POST')
    assert.equal(req.postDataJSON().hidden, !hidden)
    hidden = !hidden
    return route.fulfill({ json: { hidden } })
  })
  await page.goto('/orient')
  await visible('.review', '1 unresolved conflict')
  await page.getByRole('link', { name: '1 unresolved conflict' }).click()
  await visible('article .passage', 'Open at seven.')
  await button('Inspect review').click()
  await button('Hide review').click()
  await button('Confirm hide').click()
  await visible('.reading-pane', 'Hidden')
  await button('Restore review').click()
  await button('Confirm restore').click()
  await visible('.reading-pane', 'opening time is disputed')
  assert.equal(hidden, false)
  await page.route(host + '/api/recall', route => route.fulfill({ json: { findings: [finding], memories: [], entities: [] } }))
  await page.goto('/search')
  await page.locator('input.query').fill('museum hours')
  await button('Search').click()
  await visible('.findings', 'Unresolved conflict')
  await page.locator('.findings summary').click()
  assert.equal(await page.locator('.citation a').last().getAttribute('href'), '/memories/second')
  await visible('.relation', 'Museum')
  await page.route(host + '/api/recall', route => route.fulfill({ json: {
    findings: [{ section: 'state', kind: 'report', text: 'Museum hours were shortened.',
      sources: ['memory:first'], newer_evidence: ['memory:second', 'memory:third'], possible_update: 'memory:third' }],
    memories: [], entities: []
  } }))
  await page.locator('input.query').fill('museum opening time')
  await button('Search').click()
  await visible('.findings .summary', 'Newer evidence available')
  assert.equal(await page.getByText('Compare with the newer note').getAttribute('href'), '/memories/third')
  await page.route(host + '/api/recall', route => route.fulfill({ json: {
    caution: 'Weak matches. Check the originals.',
    memories: [{ id: 'memory:second', kind: 'note', memory: 'Open at seven.' }]
  } }))
  await page.locator('input.query').fill('unfamiliar topic')
  await button('Search').click()
  await visible('.caution', 'Weak matches.')
  await visible('.hits', 'Open at seven.')
  assert.deepEqual(errors, [])
  console.log('Browser passed. Note capture, pin, edit, dashboard, exact search, task, palette, forget, loop retry, snooze, close. UI fixtures for conflicts and review visibility.')
} catch (err) {
  console.error('Page:', new URL(page.url()).pathname, errors, (await page.locator('body').innerText()).slice(0, 460))
  throw err
} finally {
  await browser.close()
}
