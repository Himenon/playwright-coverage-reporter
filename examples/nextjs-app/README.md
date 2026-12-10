# examples/nextjs-app

English | [日本語](./README.ja.md)

A sample project verifying `@himenon/playwright-coverage-reporter` with **Next.js 16 (App Router + Turbopack + Cache Components + Partial Prefetching)**.

## Next.js 16 Features & Files Covered

| File                                                                                 | What It Verifies                                                                                                                |
| :----------------------------------------------------------------------------------- | :------------------------------------------------------------------------------------------------------------------------------ |
| [next.config.ts](./next.config.ts)                                                   | `cacheComponents: true`, `partialPrefetching: true`, `productionBrowserSourceMaps: true`, `experimental.serverSourceMaps: true` |
| [src/lib/cached-data.ts](./src/lib/cached-data.ts)                                   | `'use cache'` directive + `cacheLife('minutes')` (Cache Components / ISR equivalent)                                            |
| [src/components/DynamicRequestBanner.tsx](./src/components/DynamicRequestBanner.tsx) | Per-request dynamic SSR via `<Suspense>` + `headers()` (Partial Prerender)                                                      |
| [src/components/CounterAndAction.tsx](./src/components/CounterAndAction.tsx)         | `'use client'` component (CSR counter + `useActionState`) mapped via Turbopack Indexed Source Map (`sections`)                  |
| [src/app/actions.ts](./src/app/actions.ts)                                           | `'use server'` Server Action                                                                                                    |
| [src/app/api/ping/route.ts](./src/app/api/ping/route.ts)                             | Route Handler (`GET /api/ping`)                                                                                                 |
| [src/lib/unused.ts](./src/lib/unused.ts)                                             | Unimported 0% (Untouched File) detection                                                                                        |

## How to Run

Run the following commands in order from the repository root:

### 1. Prerequisites (Go binary, TS adapter, Next.js 16 build)

```bash
# Install dependencies & build the TS adapter
pnpm install
pnpm --filter @himenon/playwright-coverage-reporter run build

# Build the local Go binary
(cd packages/pwcov && go build -o ../../bin/pwcov ./cmd/pwcov)

# Production build of Next.js 16 (Turbopack)
pnpm --filter @himenon/nextjs-app run build

# Install Playwright Chromium (first time only)
pnpm --filter @himenon/nextjs-app exec playwright install chromium
```

### 2. Single-Run Coverage Collection

```bash
PWCOV_BIN="$PWD/bin/pwcov" pnpm --filter @himenon/nextjs-app run test:e2e
```

After execution, HTML / Markdown / JSON / LCOV / Cobertura reports are generated under `examples/nextjs-app/coverage/`.

```bash
# Inspect Markdown summary
cat examples/nextjs-app/coverage/coverage-summary.md

# Open HTML report in browser (macOS)
open examples/nextjs-app/coverage/index.html
```

### 3. Playwright Sharding (2-Shard) & `pwcov merge`

```bash
# Run Shard 1/2 and 2/2 (outputs .pwcov/shards/shard-*-of-2.cov.gz)
PWCOV_BIN="$PWD/bin/pwcov" pnpm --filter @himenon/nextjs-app run test:e2e:shard1
PWCOV_BIN="$PWD/bin/pwcov" pnpm --filter @himenon/nextjs-app run test:e2e:shard2

# Merge shards and generate reports
PWCOV_BIN="$PWD/bin/pwcov" pnpm --filter @himenon/nextjs-app run coverage:merge

# Inspect merged summary
cat examples/nextjs-app/coverage-merged/coverage-summary.md
```
