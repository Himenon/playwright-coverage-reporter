# @himenon/playwright-coverage-reporter

English | [日本語](./README.ja.md)

A lightweight **TypeScript Playwright adapter** for collecting and visualizing both browser (CSR) and server-side (Next.js SSR / ISR / Server Actions / Route Handlers) code coverage during Playwright E2E test runs.

Heavy processing — V8 range merging, SourceMap decoding, source scanning, shard merging, and report generation — is delegated to a native Go binary (`pwcov`) installed automatically via `optionalDependencies`, keeping overhead minimal even in large monorepos.

## Installation

```bash
pnpm add -D @himenon/playwright-coverage-reporter
# or
npm install -D @himenon/playwright-coverage-reporter
```

The platform-specific binary package matching your OS and CPU architecture is installed automatically (no `postinstall` network downloads required):

- `@himenon/playwright-coverage-reporter-darwin-arm64`
- `@himenon/playwright-coverage-reporter-darwin-x64`
- `@himenon/playwright-coverage-reporter-linux-arm64`
- `@himenon/playwright-coverage-reporter-linux-x64`
- `@himenon/playwright-coverage-reporter-win32-arm64`
- `@himenon/playwright-coverage-reporter-win32-x64`

To use a locally built binary instead, set the `PWCOV_BIN=/path/to/pwcov` environment variable or pass the `binaryPath` reporter option.

## Usage

### 1. Add the Reporter to `playwright.config.ts`

```ts
import { defineConfig, devices } from '@playwright/test';
import { withCoverageReporter } from '@himenon/playwright-coverage-reporter';

export default defineConfig({
  projects: [
    { name: 'Desktop Chrome', use: { ...devices['Desktop Chrome'] } },
    { name: 'Mobile Chrome', use: { ...devices['Pixel 7'] } },
  ],
  reporter: [
    ['list'],
    withCoverageReporter({
      rootDir: '../..',
      appRoot: 'apps/web',
      include: ['apps/**/src/**/*.{ts,tsx}', 'packages/**/src/**/*.{ts,tsx}'],
      server: {
        cdp: { host: '127.0.0.1', port: 9230 },
        v8CoverageDir: '.pwcov/v8-server',
        buildDir: 'apps/web/.next',
      },
      outputDir: './coverage',
      reports: ['html', 'markdown', 'json', 'lcov', 'cobertura'],
    }),
  ],
});
```

### 2. Import the Coverage Fixture in Your Tests

```ts
import { expect, test } from '@himenon/playwright-coverage-reporter/test';

test('renders and interacts with home page', async ({ page }) => {
  await page.goto('/');
  await expect(page.getByRole('heading')).toBeVisible();
});
```

### 3. Merge Shards in CI (Playwright Sharding)

When running `playwright test --shard=1/4` through `4/4`, each shard writes `.pwcov/shards/shard-x-of-4.cov.gz`. Merge all shards in a downstream CI job using `pwcov merge`:

```bash
pnpm exec pwcov merge \
  --inputs "./all-shards/*.cov.gz" \
  --root "." \
  --include "apps/**/src/**/*.{ts,tsx}" \
  --output-dir "./coverage-report" \
  --reports "html,markdown,json,lcov,cobertura" \
  --github-summary
```

Create every shard's `.cov.gz` with the same `@himenon/playwright-coverage-reporter` version. `pwcov merge` and `pwcov db build` refuse a `.cov.gz` written by another version, because the way functions and lines are counted can change between versions.

### 4. Per-Test Recording (`perTest`)

With `perTest` set, the fixture records, for each test case, its identity (spec location, title hierarchy, tags, annotations), the paths the main frame navigated to, and the method and path of fetch / XHR requests; the reporter records the final result of each test case. `pwcov db build` builds the coverage map (SQLite) from these records. Without `perTest`, the fixture and the reporter record none of them.

```ts
withCoverageReporter({
  include: ['src/**/*.{ts,tsx}'],
  perTest: true,
  // or with details:
  // perTest: {
  //   routes: ['/items/[id]'],            // screen patterns (Next.js app/ and pages/ are discovered automatically)
  //   apiRoutes: ['/api/items/[id]'],     // API patterns
  //   origins: ['http://localhost:4000'], // also record an origin other than use.baseURL
  // },
});
```

- URL query strings and fragments are not recorded. `pwcov` replaces paths with patterns (`/items/[id]`).
- Recorded origins are the origin of `use.baseURL` plus `perTest.origins`. When neither is set, every http(s) origin is recorded.
- The test case ID is derived from the spec file's relative path, the title hierarchy, and the Playwright project name, so it does not change with sharding.
- When calling `startCoverage` / `stopCoverage` directly, pass `testInfo` (Playwright's `TestInfo`, which has `titlePath` and `file`). Coverage from calls without `titlePath` and `file` is not attributed to any test case.
- `perTest.minMeasuredRatio` (default `0.5`): when the share of executed test cases that have a browser coverage record is below this ratio, `pwcov` prints a warning with likely causes and fixes. `0` turns the warning off.

### 5. One Page Shared by Several Test Cases (Worker-Scoped Fixture / `beforeAll`)

Register the page with `trackSharedPage(page)`. The automatic fixture built into this package's `test` then splits the page's records per test case when each test case ends.

```ts
import { test as base, trackSharedPage } from '@himenon/playwright-coverage-reporter/test';
import type { Page } from '@playwright/test';

export const test = base.extend<{}, { sharedPage: Page }>({
  sharedPage: [
    async ({ browser }, use, workerInfo) => {
      const page = await browser.newPage();
      const tracked = await trackSharedPage(page); // call it before page.goto()
      await login(page);
      await tracked?.mark(workerInfo); // store everything so far (the login) without a test case
      await use(page);
      await page.close();
    },
    { scope: 'worker' },
  ],
});
```

- Without `tracked.mark(workerInfo)`, what runs while the fixture is being set up goes into the record of the first test case executed by that worker.
- When `trackSharedPage(page)` is called inside `beforeAll`, the automatic fixture stores what ran before the first test case as a record without a test case.
- From the second test case on, what runs between the end of one test case and the end of the next (including `afterAll` / `beforeAll`) goes into the record of the next test case.
- A test case that only interacts with the page, without navigating, gets the screen shown when it began recorded as opened once.
- What runs between the end of the last test case and `page.close()` is not recorded. To record it, call `await tracked?.mark(workerInfo)` before `page.close()`.
- The automatic fixture calls `Profiler.takePreciseCoverage` once per test case. From the second record on, only the functions the test case executed, and the functions nested inside them, are written. Scripts loaded again by a navigation or reload are written with all their functions.

You can also split the records yourself, without the automatic fixture.

| API                                                         | Purpose                                                                                                                                                     |
| :---------------------------------------------------------- | :---------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `handle.mark(testInfo)` / `markCoverage(handles, testInfo)` | Write the coverage, opened screens and called APIs since the previous record as a record of `testInfo`'s test case, and keep collecting on the same session |
| `markSharedPages(testInfo)`                                 | Split every page registered with `trackSharedPage`. Call it from `test.afterEach` when you use the `test` of `@playwright/test` as is                       |
| `sharedPageCoverageFixture`                                 | The automatic fixture definition, to add to your own `base.extend(...)`                                                                                     |
| `startCoverage(page)` after `stopCoverage`                  | Start over on the same page with a new session                                                                                                              |

## Package Development Commands

```bash
# Build (tsc)
pnpm --filter @himenon/playwright-coverage-reporter run build

# Unit tests
pnpm --filter @himenon/playwright-coverage-reporter run test
```
