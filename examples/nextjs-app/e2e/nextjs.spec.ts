import { expect, test } from '@himenon/browser-e2e-coverage-reporter/test';

test('renders use-cache, dynamic SSR, use-client counter, and use-server action', async ({
  page,
}) => {
  await page.goto('/');

  await expect(page.locator('#cached-title')).toHaveText('Next.js 16 Cache Components Demo');
  await expect(page.locator('#cached-count')).toHaveText('Items: 3');
  await expect(page.locator('#ssr-device')).toContainText('SSR Device:');

  await page.locator('#csr-btn').click();
  await expect(page.locator('#csr-count')).toHaveText('1');

  await page.locator('#action-submit').click();
  await expect(page.locator('#action-result')).toHaveText('echo:hello-next16');
});

test('responds from Next.js 16 Route Handler', async ({ request }) => {
  const res = await request.get('/api/ping');
  expect(res.ok()).toBeTruthy();
  const body = await res.json();
  expect(body).toEqual({ ok: true, runtime: 'nextjs-16-route-handler' });
});
