# @himenon/browser-e2e-coverage-reporter

High-speed Playwright E2E coverage reporter powered by a native Go core engine (`pwcov`), supporting:

- **CSR + Next.js SSR / ISR / Route Handlers**: Browser V8 coverage via Playwright CDP + Server-side CDP (`--inspect`) and `NODE_V8_COVERAGE` (with PID deduplication)
- **Two-axis Project Aggregation**: Monorepo Workspace Projects (`apps/web`, `packages/ui`, ...) × Playwright `projects` (`Desktop Chrome`, `Mobile Chrome`, ...)
- **Untouched 0% Files**: Canonical TS/TSX/JS scanning includes never-loaded source files in `Lines`, `Functions`, and `Branches`
- **Playwright Sharding**: Lightweight `.cov.gz` shard IRs merged in `< 1s` via `npx pwcov merge` without needing `.next/` build artifacts
- **Zero-dependency Prebuilt Go Binaries**: Automatically installed via npm `optionalDependencies` (`darwin`, `linux`, `win32` × `arm64`, `x64`)

## Installation

```bash
npm install -D @himenon/browser-e2e-coverage-reporter
# or
pnpm add -D @himenon/browser-e2e-coverage-reporter
```

## Quick Start

### 1. Configure `playwright.config.ts`

```ts
import { defineConfig, devices } from '@playwright/test';
import { withCoverageReporter } from '@himenon/browser-e2e-coverage-reporter';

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

### 2. Import `test` from `@himenon/browser-e2e-coverage-reporter/test`

```ts
import { test, expect } from '@himenon/browser-e2e-coverage-reporter/test';

test('homepage renders and interacts', async ({ page }) => {
  await page.goto('/');
  await expect(page.getByRole('heading')).toBeVisible();
});
```

### 3. Merge Playwright Shards in CI

```bash
npx pwcov merge \
  --inputs "./all-shards/*.cov.gz" \
  --root "." \
  --output-dir "./coverage-report" \
  --reports "html,markdown,json,lcov,cobertura" \
  --github-summary
```
