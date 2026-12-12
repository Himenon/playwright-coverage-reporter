import { expect, test } from '@playwright/test';

test('returns alpha for mode=a from tsx API server', async ({ request }) => {
  const res = await request.get('/api/mode?mode=a');
  expect(res.ok()).toBeTruthy();
  expect(await res.json()).toEqual({ mode: 'a', label: 'alpha' });
});
