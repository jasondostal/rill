import { expect, test } from '@playwright/test';
import { example, serveExample } from './explorer-data.js';

test('an empty queue still shows unreviewed originals', async ({ page }) => {
  const data = example();
  Object.assign(data.status, {
    state: 'ready', reviewed: 6, pending: 0, local_only: 36, individually_approved: 2,
    local_reasons: { before_cutoff: 28, sender: 8 }
  });
  await serveExample(page, data);
  await page.goto('/dreams');
  const worker = page.locator('.worker');
  await expect(worker).toContainText('6 of 42 reviewed');
  await expect(worker).toContainText('0 queued');
  await worker.getByText('Why 36 memories stayed local').click();
  await expect(worker).toContainText('Predates automatic review');
  await expect(worker).toContainText('Capture source is unknown');
  await expect(worker).toContainText('Matched automatic review rules');
  await expect(worker).not.toContainText('Separate backfill');
});

test('archive mode distinguishes the backfill from routine spending on a phone', async ({ page }) => {
  const data = example();
  Object.assign(data.status, {
    state: 'ready', reviewed: 42, pending: 0, local_only: 0, individually_approved: 0,
    all_sources: true, withheld_findings: 3, backfill_spend: { total: 550000, calls: 2103 }
  });
  await serveExample(page, data);
  await page.setViewportSize({ width: 375, height: 800 });
  await page.goto('/dreams');
  const worker = page.locator('.worker');
  await expect(worker).toContainText('42 of 42 reviewed');
  await worker.locator('.bar').click();
  await expect(worker).toContainText('all projects and capture sources');
  await expect(worker).not.toContainText('Matched automatic review rules');
  await expect(worker).toContainText('Separate backfill');
  await expect(worker.locator('dt').filter({ hasText: 'Findings withheld' }).locator('+ dd')).toHaveText('3');
  await expect(worker).toContainText('$0.5500');
  await expect(worker).toContainText('$0.0082');
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
});
