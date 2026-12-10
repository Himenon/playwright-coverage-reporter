# examples/sample-app

English | [日本語](./README.ja.md)

A minimal sample project to verify `@himenon/playwright-coverage-reporter` via the `pnpm` workspace alias (`"@himenon/playwright-coverage-reporter": "workspace:*"`).

## Covered Scenarios

- Resolving the Reporter (`withCoverageReporter`), Fixture (`./test`), and CLI (`pwcov`) via `pnpm workspace:*`
- Chromium CDP CSR V8 coverage collection and SourceMap v3 reverse mapping ([src/client.ts](./src/client.ts))
- Separate aggregation across two Playwright Projects (`Desktop Chrome` / `Mobile Chrome`)
- Detection of **0% (Untouched Files)** that are never executed or imported ([src/unused.ts](./src/unused.ts), [src/ssr-logic.ts](./src/ssr-logic.ts))
- Playwright Sharding (`--shard=1/2`, `--shard=2/2`) and merging with `pwcov merge`

## How to Run

Run the following commands in order from the repository root:

### 1. Prerequisites (Go binary, TS adapter, Playwright browser)

```bash
# Install dependencies & build the TS adapter
pnpm install
pnpm --filter @himenon/playwright-coverage-reporter run build

# Build the local Go binary
(cd packages/pwcov && go build -o ../../bin/pwcov ./cmd/pwcov)

# Install Playwright Chromium (first time only)
pnpm --filter @himenon/sample-app exec playwright install chromium
```

### 2. Single-Run Coverage Collection

```bash
PWCOV_BIN="$PWD/bin/pwcov" pnpm --filter @himenon/sample-app run test:e2e
```

After execution, the following reports are generated under `examples/sample-app/coverage/`:

- `index.html`: Interactive HTML report (open in a browser to inspect Workspace / Playwright Project / Runtime filters)
- `coverage-summary.md`: Markdown summary
- `coverage-summary.json` / `coverage-final.json`
- `lcov.info` / `cobertura-coverage.xml`

```bash
# Inspect Markdown summary
cat examples/sample-app/coverage/coverage-summary.md

# Open HTML report in browser (macOS)
open examples/sample-app/coverage/index.html
```

### 3. Playwright Sharding (2-Shard) & `pwcov merge`

```bash
# Run Shard 1/2 and 2/2 separately (outputs .pwcov/shards/shard-*-of-2.cov.gz)
PWCOV_BIN="$PWD/bin/pwcov" pnpm --filter @himenon/sample-app run test:e2e:shard1
PWCOV_BIN="$PWD/bin/pwcov" pnpm --filter @himenon/sample-app run test:e2e:shard2

# Merge both shards and generate reports
PWCOV_BIN="$PWD/bin/pwcov" pnpm --filter @himenon/sample-app run coverage:merge

# Inspect merged summary
cat examples/sample-app/coverage-merged/coverage-summary.md
```
