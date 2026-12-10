# playwright-coverage-reporter

English | [日本語](./README.ja.md)

A fast, accurate code coverage measurement and visualization tool for Playwright E2E tests.

Only the lightweight Playwright integration is implemented in TypeScript (`@himenon/playwright-coverage-reporter`). All CPU- and I/O-heavy workloads — V8 coverage range merging, parallel SourceMap v3 decoding (including Indexed Source Maps), TS/TSX source scanning, shard merging, and report generation — are offloaded to a native Go binary (`pwcov`).

## Key Features

- **Overall & Per-File Coverage Visualization**: Computes `Lines` / `Functions` / `Branches` coverage and includes files that were never loaded during tests as **0% (Untouched Files)**.
- **Two-Dimensional Project Aggregation**:
  - **Workspace Project**: Per-package / per-app aggregation in monorepos (auto-detected from `pnpm-workspace.yaml` or `package.json` `workspaces`).
  - **Playwright Project**: Per-profile aggregation based on `playwright.config.ts` `projects` (e.g., `Desktop Chrome`, `Mobile Chrome`).
- **Next.js (SSR / ISR / Cache Components / CSR) Support**:
  - Collects browser CSR coverage via Playwright `CDPSession` and server-side Node.js coverage via CDP (`--inspect`) and `NODE_V8_COVERAGE` (with PID deduplication).
  - Normalizes Webpack and Turbopack virtual paths (including Indexed Source Map `sections`) and properly handles `"use client"`, `"use server"`, and `"use cache"` directives.
- **High Performance**: Pre-merges nested V8 byte ranges per unique script chunk so each SourceMap is decoded only once per chunk.
- **Playwright Sharding Support**: Outputs lightweight compressed intermediate artifacts (`.cov.gz`) per shard and merges them rapidly with `pwcov merge` without requiring build artifacts such as `.next/`.
- **Multiple Report Formats**: Interactive static HTML, GitHub Actions Markdown summary, JSON, LCOV, and Cobertura.

## Installation

```bash
pnpm add -D @himenon/playwright-coverage-reporter
# or
npm install -D @himenon/playwright-coverage-reporter
```

The matching prebuilt Go binary package for your OS / CPU (`darwin` / `linux` / `win32` × `arm64` / `x64`) is installed automatically via `optionalDependencies`.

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
      rootDir: '.',
      include: ['src/**/*.{ts,tsx}'],
      outputDir: './coverage',
      reports: ['html', 'markdown', 'json', 'lcov', 'cobertura'],
    }),
  ],
});
```

### 2. Import the Coverage Fixture in Your Tests

```ts
import { expect, test } from '@himenon/playwright-coverage-reporter/test';

test('renders home page', async ({ page }) => {
  await page.goto('/');
  await expect(page.getByRole('heading')).toBeVisible();
});
```

### 3. Merge Shards in CI (Playwright Sharding)

After running `playwright test --shard=x/y`, merge the `.cov.gz` files produced by each shard with `pwcov merge`:

```bash
pnpm exec pwcov merge \
  --inputs "./all-shards/*.cov.gz" \
  --root "." \
  --include "src/**/*.{ts,tsx}" \
  --output-dir "./coverage-report" \
  --reports "html,markdown,json,lcov,cobertura" \
  --github-summary
```

---

For contributing guidelines, local builds, and test instructions, see [CONTRIBUTING.md](./CONTRIBUTING.md).
