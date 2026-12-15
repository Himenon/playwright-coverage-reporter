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

For **worker-scoped fixtures** (`scope: 'worker'`), Playwright provides `workerInfo` instead of `testInfo`. Pass `title` and `file` alongside `workerInfo.project` so any `[pwcov]` diagnostic warning (such as 0 collected scripts) can display which fixture or test triggered it (if `title` is omitted, `[pwcov]` appends a one-time hint):

```ts
import { fileURLToPath } from 'node:url';
import { test as base, type Page } from '@playwright/test';
import { startCoverage, stopCoverage } from '@himenon/playwright-coverage-reporter';

export const test = base.extend<Record<string, never>, { sharedPage: Page }>({
  sharedPage: [
    async ({ browser }, use, workerInfo) => {
      const context = await browser.newContext();
      const page = await context.newPage();
      const handle = await startCoverage(page);
      await use(page);
      await stopCoverage(handle, {
        project: workerInfo.project,
        title: 'sharedPage (worker fixture)',
        file: fileURLToPath(import.meta.url),
      });
      await context.close();
    },
    { scope: 'worker' },
  ],
});
```

> **Migration note (`startContextCoverage` from v0.2.0):** If you previously wrote `const handle = await startContextCoverage(context); const page = await context.newPage();`, migrate to `const page = await handle.newPage();` (or `await handle.track(page)` / `await startCoverage(page)` before `page.goto()`). Calling `context.newPage()` directly races with `context.on('page')` CDP attachment and can miss initial scripts; `[pwcov]` now logs a warning when attachment completes after navigation or collects 0 scripts.

- **Default Excludes**: `*.test.*`, `*.spec.*`, `*.stories.*` (plus `node_modules`, `.next`, `.git`, `.pwcov`, `playwright-report`, `test-results`, and package-root `dist`/`build`/`coverage`) are excluded by default even when custom `exclude` patterns are set. Pass `useDefaultExcludes: false` to disable default test/story exclusions.
- **External SourceMaps (non-Next.js / Vite / Static Servers)**: External `.map` files referenced via `//# sourceMappingURL=...` are fetched automatically during CSR collection (deduplicated once per chunk), or can be mapped to local disk via `staticDirs: { '/assets/': 'dist/assets' }`.
- **Empty Coverage Diagnostics**: `pwcov finalize` and `pwcov merge` print diagnostic summaries (`scripts`, `chunks`, `hits`, `files=X (hit=Y)`, and overall percentages on `merge`) to stderr, warn if zero hits or zero `v8CoverageDir` server hits were recorded, and show unmapped reason breakdowns + top URLs with `verbose: true`. Set `failOnEmpty: true` to fail CI on empty coverage.
- **Files the scanner stopped on**: When the source scanner stops on a file because of a bug, `pwcov` prints the file path and where the scanner stopped as `pwcov error: pwcov could not scan N source file(s) ...` and fails. Please report it as a scanner bug; until it is fixed, adding the file to `exclude` measures without that file.
- **How functions are counted**: The Functions population is the set of functions found by scanning the source. Each function V8 reports is matched to a scanned function by the source positions of its start and end, so a function renamed by the bundler (`bulkAddLabels` → `l`) is still counted as the same function. Module wrappers added by the bundler and export getters are not counted; the number of V8 functions that matched no scanned function is printed as `[pwcov] finalize: functions not matched to the source=N (executed=M)`. In a declaration whose parameters span lines, the lines after the first one that hold only parameter names and type annotations, and the `): Type => {` line, are not counted as Lines.
- **Zero Executed Tests (`playwright test --list`)**: `CoverageReporter` counts executed tests via `onTestBegin` and automatically skips `pwcov finalize` when 0 tests ran (such as `playwright test --list` or filtered runs matching no tests), so listing tests never fails in environments without `rootDir` or build artifacts.

### Browser Coverage Performance & Tuning

By default, browser CSR collection enables CDP `Debugger.enable` and block-level `Profiler.startPreciseCoverage({ callCount: true, detailed: true })` per page.

- **Expected Runtime Overhead & Timeouts**: Typical E2E suites see ~10–30% extra browser execution time, while DOM-heavy pages (e.g., lists/tables rendering hundreds of interactive elements) can slow down by ~1.5x–2x under V8 debugging/block instrumentation. For CI jobs with coverage enabled, consider relaxing tight per-action timeouts (e.g., increasing 3s click/expect timeouts to 5s–10s via `use.actionTimeout` or `expect.timeout`).
- **Skip `Debugger.enable` (`sourceMode: 'fetch'` or `'disk'`)**: Disables V8's debugger hook (`Profiler`-only) and resolves script sources from the URLs in `Profiler.takePreciseCoverage` (`'fetch'` fetches each unique script URL once in Node.js; `'disk'` lets `pwcov` read local files via `server.buildDir` / `staticDirs`). Note that inline `<script>` tags inside HTML documents are not captured without `'debugger'`.
- **Function-Level Coverage (`detailed: false`)**: Switches V8 from block-level to function-level counters for minimum runtime overhead (lines and branches inside a called function are reported at function granularity).

```ts
withCoverageReporter({
  rootDir: '.',
  include: ['src/**/*.{ts,tsx}'],
  browser: {
    sourceMode: 'fetch', // 'debugger' (default) | 'fetch' | 'disk'
    detailed: false, // true (default, block-level) | false (function-level)
  },
});
```

You can also pass `{ sourceMode: 'fetch', detailed: false }` directly to `startCoverage(page, options)` or `startContextCoverage(context, options)`.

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

The register preload listens on `SIGTERM`, `SIGINT`, `SIGHUP`, and `SIGUSR2`, defers to any application-owned signal handlers by default, calls `process.exit(0)` once, and ignores duplicate signals while V8 finishes flushing.

- **`PWCOV_REGISTER_FORCE_EXIT=1`**: Calls `process.exit(0)` immediately on the first signal even when other listeners are registered (for example, `tsx --inspect=<port>` or framework signal handlers), prioritizing `NODE_V8_COVERAGE` flushing over custom shutdown hooks in test environments.
- **`PWCOV_REGISTER_DEBUG=1`**: Logs preload startup, received signals (including signal listener count and whether `process.exit(0)` was called or deferred to existing listeners), and exit codes to stderr for CI troubleshooting.

If you manage your server outside Playwright's `webServer`, send `SIGTERM` and wait for the process to exit inside Playwright's `globalTeardown` (which runs before the reporter's `onEnd`).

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

Create every shard's `.cov.gz` with the same `@himenon/playwright-coverage-reporter` version. `pwcov merge` and `pwcov db build` refuse a `.cov.gz` written by another version, because the way functions and lines are counted can change between versions.

### 4. Coverage Map (Query Which Test Cases Reach Which Code)

With `perTest` enabled, each test case records the functions it executed, the screens it opened, the APIs it called, and its result into `.cov.gz`. `pwcov db build` turns the `.cov.gz` files into a single SQLite file (the coverage map), which you query with `pwcov query` or SQL.

```ts
withCoverageReporter({
  include: ['src/**/*.{ts,tsx}'],
  perTest: true, // Off by default. Without it, the output is identical to the output before perTest existed
});
```

```bash
# 1. Run Playwright with perTest enabled (a non-sharded run also writes .pwcov/shards/local.cov.gz)
pnpm exec playwright test

# 2. Build the coverage map
pnpm exec pwcov db build --inputs ".pwcov/shards/*.cov.gz" --out coverage-map.db

# 3. Query it
pnpm exec pwcov query covers --db coverage-map.db --route "/items/[id]"            # test cases that open a screen
pnpm exec pwcov query covers --db coverage-map.db --file src/lib/items.ts --symbol formatPrice
pnpm exec pwcov query test   --db coverage-map.db --test "shows item details"      # functions / screens / APIs of a test case
pnpm exec pwcov query symbol --db coverage-map.db --symbol formatPrice             # test cases that execute a function
pnpm exec pwcov db query --db coverage-map.db --sql "SELECT file, function_name FROM v_uncovered_functions" --format csv
pnpm exec pwcov db schema --db coverage-map.db                                     # columns of every table and view
```

- **Output formats**: `--format json|markdown|text`. JSON carries `schemaVersion` and returns `snapshot` (which commit was measured and when) and `freshness` before the results.
- **Exit codes**: `0` results found / `1` runtime failure / `2` no match / `3` the snapshot is further behind than `--max-commits-behind`, so the result cannot be relied on.
- **Confidence**: browser-side function execution is `exact` (captured per test case). Server-side execution is not attributed to a test case; `query symbol` returns it as `unattributed` (confidence `unknown`).
- **Never stored**: source text, URL query strings, IDs inside paths (`/items/123` is stored as `/items/[id]`), request and response bodies.
- **Not implemented yet**: assertion recording, `pwcov plan`, `pwcov report diff|delta`, `query duplicates|lines`, `db update|prune|verify|pull`. `covers` returns test cases that pass through the target; it does not tell whether they verify it.

**For coding agents**: before adding an E2E test, run `pwcov query covers --format json` for the target screen, function, or API. When existing test cases are returned, read the returned spec file and line before deciding whether a new test is needed. Exit code `2` means no existing test case passes through the target.

- **One page shared by several test cases** (worker-scoped fixture / `beforeAll`): register the page with `trackSharedPage(page)` so its records are split when each test case ends. Without it, almost no record is attributed to a test case. See [packages/playwright/README.md](./packages/playwright/README.md#5-one-page-shared-by-several-test-cases-worker-scoped-fixture--beforeall).
- **Few test cases with a browser coverage record**: below 50% of the executed test cases (`perTest.minMeasuredRatio`), `pwcov` prints a warning with likely causes and fixes.

See [packages/pwcov/README.md](./packages/pwcov/README.md#coverage-map-schema) for the tables and views.

---

For contributing guidelines, local builds, and test instructions, see [CONTRIBUTING.md](./CONTRIBUTING.md).
