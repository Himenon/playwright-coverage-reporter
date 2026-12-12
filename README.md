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

If you create custom `BrowserContext` / `Page` instances in your own fixtures (e.g., authenticated user contexts), call `await startCoverage(page)` immediately after `newPage()` (or use `await handle.newPage()` from `startContextCoverage(context)`) **before** `page.goto()`, and call `stopCoverage` / `handle.stop(testInfo)` **before** closing the context:

```ts
import { test as base, type Page } from '@playwright/test';
import { startCoverage, stopCoverage } from '@himenon/playwright-coverage-reporter';

export const test = base.extend<{ authedPage: Page }>({
  authedPage: async ({ browser }, use, testInfo) => {
    const context = await browser.newContext({ storageState: 'auth.json' });
    const page = await context.newPage();
    const handle = await startCoverage(page); // Await BEFORE page.goto()
    await use(page);
    await stopCoverage(handle, testInfo); // Must run BEFORE context.close()
    await context.close();
  },
});
```

> **Migration note (`startContextCoverage` from v0.2.0):** If you previously wrote `const handle = await startContextCoverage(context); const page = await context.newPage();`, migrate to `const page = await handle.newPage();` (or `await handle.track(page)` / `await startCoverage(page)` before `page.goto()`). Calling `context.newPage()` directly races with `context.on('page')` CDP attachment and can miss initial scripts; `[pwcov]` now logs a warning when attachment completes after navigation or collects 0 scripts.

- **Default Excludes**: `*.test.*`, `*.spec.*`, `*.stories.*` (plus `node_modules`, `.next`, `.git`, `.pwcov`, `playwright-report`, `test-results`, and package-root `dist`/`build`/`coverage`) are excluded by default even when custom `exclude` patterns are set. Pass `useDefaultExcludes: false` to disable default test/story exclusions.
- **External SourceMaps (non-Next.js / Vite / Static Servers)**: External `.map` files referenced via `//# sourceMappingURL=...` are fetched automatically during CSR collection (deduplicated once per chunk), or can be mapped to local disk via `staticDirs: { '/assets/': 'dist/assets' }`.
- **Empty Coverage Diagnostics**: `pwcov finalize` and `pwcov merge` print diagnostic summaries (`scripts`, `chunks`, `hits`, `files=X (hit=Y)`, and overall percentages on `merge`) to stderr, warn if zero hits or zero `v8CoverageDir` server hits were recorded, and show unmapped reason breakdowns + top URLs with `verbose: true`. Set `failOnEmpty: true` to fail CI on empty coverage.

### Stopping Server Processes Cleanly for `NODE_V8_COVERAGE`

Node.js only flushes `NODE_V8_COVERAGE` JSON files when a process exits cleanly (`process.exit()` or natural end). Common pitfalls:

- **`SIGKILL` (`kill -9`)** never flushes `NODE_V8_COVERAGE`.
- **Unhandled `SIGTERM`** in a Node.js process with no signal listener terminates without flushing `NODE_V8_COVERAGE`.
- **`nodemon` sends `SIGUSR2`**, and wrappers like **`tsx` / `pnpm`** forward signals: if a second signal arrives while V8 is flushing several MB of coverage JSON, the write can be aborted mid-way.

Preload the built-in graceful-exit helper on your server process (see [`examples/tsx-api-app`](./examples/tsx-api-app)):

```bash
NODE_V8_COVERAGE=.pwcov/v8-server \
  node --require @himenon/playwright-coverage-reporter/register server.js

# With tsx / pnpm / nodemon:
NODE_V8_COVERAGE=.pwcov/v8-server \
  NODE_OPTIONS="--require @himenon/playwright-coverage-reporter/register" \
  tsx src/server.ts
```

The register preload listens on `SIGTERM`, `SIGINT`, `SIGHUP`, and `SIGUSR2`, defers to any application-owned signal handlers, calls `process.exit(0)` once, and ignores duplicate signals while V8 finishes flushing. If you manage your server outside Playwright's `webServer`, send `SIGTERM` and wait for the process to exit inside Playwright's `globalTeardown` (which runs before the reporter's `onEnd`).

### Multiple Server Processes (e.g. Next.js + `tsx` API Server)

You can collect coverage from multiple Node.js servers in two ways:

1. **Shared `NODE_V8_COVERAGE` directory**: point all server processes to the same `NODE_V8_COVERAGE` directory — `pwcov finalize` ingests every `coverage-<pid>-*.json` file automatically.
2. **`server` array (per-server breakdown in reports)**: pass an array to `server` with distinct `projectLabel` / `v8CoverageDir` / `buildDir`:

```ts
withCoverageReporter({
  rootDir: '../..',
  include: ['apps/**/src/**/*.{ts,tsx}'],
  server: [
    { v8CoverageDir: '.pwcov/v8-web', buildDir: 'apps/web/.next', projectLabel: '[Server: Web]' },
    { v8CoverageDir: '.pwcov/v8-api', projectLabel: '[Server: API]' },
  ],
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
