import { expect, test } from '@himenon/browser-e2e-coverage-reporter/test';

test('renders SSR greeting and increments CSR counter', async ({ page }) => {
  await page.goto('/');
  await expect(page.locator('#greeting')).toContainText('Playwright');
  await expect(page.locator('#counter-val')).toHaveText('0');

  await page.locator('#counter-btn').click();
  await expect(page.locator('#counter-val')).toHaveText('1');
});

test('increments counter multiple times', async ({ page }) => {
  await page.goto('/');
  await page.locator('#counter-btn').click();
  await page.locator('#counter-btn').click();
  await expect(page.locator('#counter-val')).toHaveText('2');
});
