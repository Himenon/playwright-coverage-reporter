# pwcov (Go Core Engine)

English | [日本語](./README.ja.md)

The **native Go core engine** that powers the heavy aggregation and analysis workloads of `@himenon/playwright-coverage-reporter`. It has zero external Go module dependencies (Go standard library only) and cross-compiles cleanly with `CGO_ENABLED=0` into static single binaries for all 6 target platforms.

## Package Structure

```text
packages/pwcov/
├── go.mod
├── cmd/pwcov/            # CLI entrypoint (finalize / merge / version)
└── internal/
    ├── model/            # CoverageIR, FileCoverage, ProjectCounts, EnvCount, score calculation
    ├── workspace/        # Monorepo package auto-detection (pnpm-workspace.yaml / package.json)
    ├── astgrid/          # Parallel TS/TSX/JS scanner (Lines / Functions / Branches & 0% untouched files)
    ├── merger/           # Nested V8 range flattening & per-chunk pre-merging (O(N_chunks))
    ├── sourcemap/        # Parallel SourceMap v3 (including Indexed Source Maps) VLQ decoder & path normalizer
    ├── cdp/              # Pure-Go RFC 6455 WebSocket CDP client (for Node --inspect)
    ├── v8ingest/         # CSR JSONL stream ingestion & NODE_V8_COVERAGE ingestion (with PID deduplication)
    ├── shard/            # Gzip-compressed Shard IR (.cov.gz) I/O & order-independent shard merging
    └── report/           # Interactive static HTML / Markdown / JSON / LCOV / Cobertura generators
```

## Build & Test

```bash
cd packages/pwcov

# Static analysis
go vet ./...

# Unit and integration tests with race detector
go test -race -count=1 -v ./...

# Build local binary
go build -o ../../bin/pwcov ./cmd/pwcov
../../bin/pwcov version
```

To cross-compile all 6 platforms (`darwin/linux/windows` × `arm64/amd64`) into npm packages, run from the repository root:

```bash
./scripts/build-npm-packages.sh 0.1.0 dist/npm
```

## CLI Subcommands

### `pwcov finalize`

Ingests the CSR JSONL stream, Node.js `--inspect` CDP coverage, and `NODE_V8_COVERAGE` files, resolves SourceMaps, scans for 0% untouched files, and outputs either a Shard IR (`.cov.gz`) or final reports.

```bash
pwcov finalize \
  --root "." \
  --app-root "apps/web" \
  --build-dir "apps/web/.next" \
  --include "apps/**/src/**/*.{ts,tsx},packages/**/src/**/*.{ts,tsx}" \
  --csr-stream ".pwcov/csr-shard-1-of-4.jsonl" \
  --cdp-host "127.0.0.1" \
  --cdp-port 9230 \
  --v8-dir ".pwcov/v8-server" \
  --shard-index 1 \
  --shard-total 4 \
  --shard-out ".pwcov/shards/shard-1-of-4.cov.gz"
```

### `pwcov merge`

Merges `.cov.gz` files produced by shards in an order-independent manner and generates reports (no build directories like `.next/` required).

```bash
pwcov merge \
  --inputs "./all-shards/*.cov.gz" \
  --root "." \
  --include "apps/**/src/**/*.{ts,tsx},packages/**/src/**/*.{ts,tsx}" \
  --output-dir "./coverage-report" \
  --reports "html,markdown,json,lcov,cobertura" \
  --github-summary \
  --threshold-lines 70
```

### `pwcov version`

Prints the binary version.
