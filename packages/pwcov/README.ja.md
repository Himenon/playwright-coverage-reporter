# pwcov (Go コアエンジン)

[English](./README.md) | 日本語

`@himenon/playwright-coverage-reporter` の重い集計・解析処理を担う **Go 製ネイティブコアエンジン** です。外部 Go モジュールへの依存を持たず（Go 標準ライブラリのみ）、`CGO_ENABLED=0` で全 6 プラットフォーム向けの単一静的バイナリを高速に生成できます。

## パッケージ構成

```text
packages/pwcov/
├── go.mod
├── cmd/pwcov/            # CLI エントリポイント (finalize / merge / version)
└── internal/
    ├── model/            # CoverageIR, FileCoverage, ProjectCounts, EnvCount, スコア算出
    ├── workspace/        # Monorepo パッケージ自動検出 (pnpm-workspace.yaml / package.json)
    ├── astgrid/          # TS/TSX/JS 並列スキャナ (Lines / Functions / Branches & 0% 未実行ファイル検出)
    ├── merger/           # V8 ネスト区間分解 & ユニークチャンク事前マージ (O(N_chunks))
    ├── sourcemap/        # 並列 SourceMap v3 (Indexed Source Map 含む) VLQ デコーダ & パス正規化
    ├── cdp/              # Pure-Go RFC 6455 WebSocket CDP クライアント (Node --inspect 用)
    ├── v8ingest/         # CSR JSONL ストリーム取り込み & NODE_V8_COVERAGE (PID 重複排除)
    ├── shard/            # Gzip 圧縮 Shard IR (.cov.gz) 読み書き & 順序非依存 Shard マージ
    └── report/           # 静的インタラクティブ HTML / Markdown / JSON / LCOV / Cobertura 生成
```

## ビルド・テスト方法

```bash
cd packages/pwcov

# 静的解析
go vet ./...

# レース検知付きユニット・結合テスト
go test -race -count=1 -v ./...

# ローカルバイナリのビルド
go build -o ../../bin/pwcov ./cmd/pwcov
../../bin/pwcov version
```

6 プラットフォーム（`darwin/linux/windows` × `arm64/amd64`）一括クロスコンパイルはリポジトリルートから以下を実行します。

```bash
./scripts/build-npm-packages.sh 0.1.0 dist/npm
```

## CLI サブコマンド

### `pwcov finalize`

CSR ストリーム（JSONL）、Node.js `--inspect` CDP、および `NODE_V8_COVERAGE` を取り込み、SourceMap 解決と 0% ファイル走査を行った上で Shard IR（`.cov.gz`）またはレポートを出力します。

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

各 Shard が出力した `.cov.gz` を順序非依存で高速統合し、各種レポートを生成します（`.next/` 等のビルド成果物ディレクトリは不要）。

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

バイナリのバージョンを表示します。
