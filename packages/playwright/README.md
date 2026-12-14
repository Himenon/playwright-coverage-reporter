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

## Package Development Commands

```bash
# Build (tsc)
pnpm --filter @himenon/playwright-coverage-reporter run build

# Unit tests
pnpm --filter @himenon/playwright-coverage-reporter run test
```
