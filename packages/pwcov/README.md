# pwcov (Go Core Engine)

English | [日本語](./README.ja.md)

The **native Go core engine** that powers the heavy aggregation and analysis workloads of `@himenon/playwright-coverage-reporter`. Its only external Go module dependency is the SQLite driver `modernc.org/sqlite` (pure Go) and its indirect dependencies; it uses no cgo and cross-compiles cleanly with `CGO_ENABLED=0` into static single binaries for all 6 target platforms.

## Package Structure

```text
packages/pwcov/
├── go.mod
├── cmd/pwcov/            # CLI entrypoint (finalize / collect-cdp / merge / db / query / version)
└── internal/
    ├── model/            # CoverageIR, FileCoverage, ProjectCounts, EnvCount, score calculation, per-test records
    ├── workspace/        # Monorepo package auto-detection (pnpm-workspace.yaml / package.json)
    ├── astgrid/          # Parallel TS/TSX/JS scanner (Lines / Functions / Branches & 0% untouched files)
    ├── merger/           # Nested V8 range flattening & per-chunk pre-merging (O(N_chunks))
    ├── sourcemap/        # Parallel SourceMap v3 (including Indexed Source Maps) VLQ decoder & path normalizer
    ├── cdp/              # Pure-Go RFC 6455 WebSocket CDP client (for Node --inspect)
    ├── v8ingest/         # CSR JSONL stream ingestion & NODE_V8_COVERAGE ingestion (with PID deduplication)
    ├── shard/            # Gzip-compressed Shard IR (.cov.gz) I/O & order-independent shard merging
    ├── report/           # Interactive static HTML / Markdown / JSON / LCOV / Cobertura generators
    ├── routes/           # URL path → screen / API pattern resolution (reads Next.js file conventions)
    ├── covdb/            # Coverage map (SQLite): schema, build, queries, read-only SQL
    ├── gitutil/          # Commit lookup and commit-count comparison through the git command
    └── testutil/         # Assertion helpers for Go tests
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

Create every shard's `.cov.gz` with the same `@himenon/playwright-coverage-reporter` version. `pwcov merge` and `pwcov db build` refuse a `.cov.gz` written by another version, because the way functions and lines are counted can change between versions.

### `pwcov version`

Prints the binary version.

### `pwcov db build` / `pwcov db info` / `pwcov db schema` / `pwcov db query`

Builds and inspects the coverage map (a single SQLite file) from `.cov.gz` files recorded with `perTest` enabled. Coverage maps built from the same inputs are byte-identical.

```bash
# Build (with --root, source files absent from every input are added as 0% files)
pwcov db build --inputs "./all-shards/*.cov.gz" --out coverage-map.db

# Show the snapshot, row counts and file size
pwcov db info --db coverage-map.db

# List the columns of every table and view (--format json|markdown|text)
pwcov db schema --db coverage-map.db

# Read-only SQL (a single statement starting with SELECT or WITH)
pwcov db query --db coverage-map.db --format csv \
  --sql "SELECT test_title, spec_file, hits FROM v_function_tests WHERE function_name = 'formatPrice'"
```

### `pwcov query covers` / `pwcov query test` / `pwcov query symbol`

```bash
# Test cases that pass through a screen / file / function / API / keyword (conditions are ANDed)
pwcov query covers --db coverage-map.db --route "/items/[id]" --format json
pwcov query covers --db coverage-map.db --api "POST /api/items" --text "order"

# Files and functions a test case executed, screens it opened, APIs it called
pwcov query test --db coverage-map.db --test "shows item details"

# Test cases that execute a function
pwcov query symbol --db coverage-map.db --file src/lib/items.ts --symbol formatPrice
```

Shared flags: `--format json|markdown|text`, `--repo <application repository>` (puts the number of commits between the snapshot commit and HEAD into `freshness`), `--max-commits-behind <N>`.

| Exit code | Meaning                                                                       |
| :-------- | :---------------------------------------------------------------------------- |
| 0         | Results found                                                                 |
| 1         | Runtime failure                                                               |
| 2         | No match                                                                      |
| 3         | Further behind than `--max-commits-behind`, or the commits cannot be compared |

When the SQL of `db query` fails with `no such column`, the failure message points to `pwcov db schema`.

`finalize --per-test` and `db build` print a warning with likely causes and fixes to stderr when the share of executed test cases (skipped ones excluded) that have a browser coverage record is below `--per-test-min-measured-ratio` (default 0.5; 0 turns the warning off).

`db update` / `db prune` / `db verify` / `db pull` / `query duplicates` / `query lines` / `plan` / `report` are not implemented yet; they say so and exit with code 1.

## Coverage Map Schema

The schema version is 1 (`PRAGMA user_version`). Column lists and the JSON output shape are in [SPEC.md, section 11](../../SPEC.md#11-カバレッジマップ).

| Table                              | Purpose                                                                                    |
| :--------------------------------- | :----------------------------------------------------------------------------------------- |
| `snapshots`                        | What was measured and when (commits, collection settings, ingested shards, missing shards) |
| `source_files` / `functions`       | Measured files and functions (including 0% files)                                          |
| `tests` / `test_results`           | Test cases and their results                                                               |
| `test_function_hits`               | Execution counts per test case × function (with `origin` and `confidence`)                 |
| `routes` / `test_routes`           | Screen patterns and visits per test case                                                   |
| `api_endpoints` / `test_api_calls` | API method + path patterns and calls per test case                                         |
| `coverage_totals`                  | Per-file totals and covered counts for lines, functions and branches                       |
| `test_search`                      | Full-text search over title hierarchy, spec path and tags (FTS5, `trigram`)                |

| View                    | Content                                                 | Columns                                                                                                                                                                                         |
| :---------------------- | :------------------------------------------------------ | :---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `v_function_tests`      | function × test case                                    | `file`, `function_id`, `function_name`, `start_line`, `end_line`, `test_id`, `test_title`, `spec_file`, `spec_line`, `project`, `origin`, `hits`, `confidence`                                  |
| `v_route_tests`         | screen × test case                                      | `route`, `route_source_file`, `test_id`, `test_title`, `spec_file`, `spec_line`, `project`, `visits`                                                                                            |
| `v_api_tests`           | API × test case                                         | `method`, `api`, `api_source_file`, `test_id`, `test_title`, `spec_file`, `spec_line`, `project`, `calls`                                                                                       |
| `v_test_summary`        | Result and function / screen / API counts per test case | `test_id`, `test_title`, `spec_file`, `spec_line`, `project`, `tags`, `measured`, `last_snapshot_id`, `status`, `duration_ms`, `retries`, `function_count`, `route_count`, `api_endpoint_count` |
| `v_uncovered_functions` | Functions never executed                                | `file`, `function_id`, `function_name`, `start_line`, `end_line`                                                                                                                                |

The source file path column is named `file` in every view (not `file_path`). `pwcov db schema --db coverage-map.db` prints the tables, views and columns of the coverage map at hand.
