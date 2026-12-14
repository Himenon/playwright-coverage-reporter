# pwcov (Go コアエンジン)

[English](./README.md) | 日本語

`@himenon/playwright-coverage-reporter` の重い集計・解析処理を担う **Go 製ネイティブコアエンジン** です。外部 Go モジュールへの依存は SQLite ドライバ `modernc.org/sqlite`（純 Go 実装）とその間接依存だけで、cgo を使わず `CGO_ENABLED=0` で全 6 プラットフォーム向けの単一静的バイナリを高速に生成できます。

## パッケージ構成

```text
packages/pwcov/
├── go.mod
├── cmd/pwcov/            # CLI エントリポイント (finalize / collect-cdp / merge / db / query / version)
└── internal/
    ├── model/            # CoverageIR, FileCoverage, ProjectCounts, EnvCount, スコア算出, テストケース単位の記録
    ├── workspace/        # Monorepo パッケージ自動検出 (pnpm-workspace.yaml / package.json)
    ├── astgrid/          # TS/TSX/JS 並列スキャナ (Lines / Functions / Branches & 0% 未実行ファイル検出)
    ├── merger/           # V8 ネスト区間分解 & ユニークチャンク事前マージ (O(N_chunks))
    ├── sourcemap/        # 並列 SourceMap v3 (Indexed Source Map 含む) VLQ デコーダ & パス正規化
    ├── cdp/              # Pure-Go RFC 6455 WebSocket CDP クライアント (Node --inspect 用)
    ├── v8ingest/         # CSR JSONL ストリーム取り込み & NODE_V8_COVERAGE (PID 重複排除)
    ├── shard/            # Gzip 圧縮 Shard IR (.cov.gz) 読み書き & 順序非依存 Shard マージ
    ├── report/           # 静的インタラクティブ HTML / Markdown / JSON / LCOV / Cobertura 生成
    ├── routes/           # URL のパス → 画面 / API のパターンへの置き換え (Next.js のファイル規約の読み取り)
    ├── covdb/            # カバレッジマップ (SQLite) のスキーマ・作成・問い合わせ・読み取り専用 SQL
    ├── gitutil/          # git コマンドによるコミットの取得とコミット数の比較
    └── testutil/         # Go のテストで使う検証ヘルパー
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

各 Shard の `.cov.gz` は、同じバージョンの `@himenon/playwright-coverage-reporter` で作ってください。`pwcov merge` と `pwcov db build` は、異なるバージョンの `.cov.gz` を読み込まず失敗します（関数と行の数え方がバージョンで変わることがあるためです）。

### `pwcov version`

バイナリのバージョンを表示します。

### `pwcov db build` / `pwcov db info` / `pwcov db schema` / `pwcov db query`

`perTest` を有効にして計測した `.cov.gz` から、カバレッジマップ（SQLite の 1 ファイル）を作成・確認します。同じ入力から作ったカバレッジマップはバイト単位で一致します。

```bash
# 作成（--root を渡すと、どの入力にもないソースファイルを 0% のファイルとして足します）
pwcov db build --inputs "./all-shards/*.cov.gz" --out coverage-map.db

# スナップショット・行数・容量の表示
pwcov db info --db coverage-map.db

# 表とビューの列名の一覧（--format json|markdown|text）
pwcov db schema --db coverage-map.db

# 読み取り専用の SQL（SELECT または WITH で始まる 1 文のみ）
pwcov db query --db coverage-map.db --format csv \
  --sql "SELECT test_title, spec_file, hits FROM v_function_tests WHERE function_name = 'formatPrice'"
```

### `pwcov query covers` / `pwcov query test` / `pwcov query symbol`

```bash
# 画面・ファイル・関数・API・キーワードを通るテストケース（複数の条件は AND）
pwcov query covers --db coverage-map.db --route "/items/[id]" --format json
pwcov query covers --db coverage-map.db --api "POST /api/items" --text "注文"

# テストケースが実行したファイルと関数、開いた画面、呼んだ API
pwcov query test --db coverage-map.db --test "詳細を表示する"

# 関数を実行するテストケース
pwcov query symbol --db coverage-map.db --file src/lib/items.ts --symbol formatPrice
```

共通のフラグ: `--format json|markdown|text`、`--repo <アプリのリポジトリ>`（スナップショットのコミットと HEAD のコミット数の差を `freshness` に入れる）、`--max-commits-behind <N>`。

| 終了コード | 意味                                                          |
| :--------- | :------------------------------------------------------------ |
| 0          | 結果あり                                                      |
| 1          | 実行時の失敗                                                  |
| 2          | 該当なし                                                      |
| 3          | `--max-commits-behind` を超えた、またはコミットを比較できない |

`db query` の SQL が `no such column` で失敗した場合は、`pwcov db schema` を案内する文が失敗の理由に付きます。

`finalize --per-test` と `db build` は、実行したテストケース（`skipped` を除く）のうちブラウザ側の記録を持つテストケースの割合が `--per-test-min-measured-ratio`（既定 0.5、0 で警告しない）を下回ると、原因の候補と対処を警告として標準エラーへ出します。

`db update` / `db prune` / `db verify` / `db pull` / `query duplicates` / `query lines` / `plan` / `report` は未実装で、未実装であることを示して終了コード 1 で終了します。

## カバレッジマップのスキーマ

スキーマのバージョンは 1 です（`PRAGMA user_version`）。列の一覧と出力の JSON の形は [SPEC.md の 11 章](../../SPEC.md#11-カバレッジマップ) にあります。

| 表                                 | 用途                                                                             |
| :--------------------------------- | :------------------------------------------------------------------------------- |
| `snapshots`                        | 何をいつ計測したか（コミット、計測の設定、取り込んだ shard、不足している shard） |
| `source_files` / `functions`       | 計測対象のファイルと関数（0% のファイルを含む）                                  |
| `tests` / `test_results`           | テストケースの一覧と実行の結果                                                   |
| `test_function_hits`               | テストケース × 関数の実行回数（`origin` と `confidence` を持つ）                 |
| `routes` / `test_routes`           | 画面のパターンと、テストケースごとの訪問回数                                     |
| `api_endpoints` / `test_api_calls` | API のメソッドとパスのパターンと、テストケースごとの呼び出し回数                 |
| `coverage_totals`                  | ファイルごとの行・関数・分岐の母数と実行済みの数                                 |
| `test_search`                      | タイトルの階層・spec パス・タグの全文検索（FTS5、`trigram`）                     |

| ビュー                  | 内容                                             | 列                                                                                                                                                                                              |
| :---------------------- | :----------------------------------------------- | :---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `v_function_tests`      | 関数 × テストケース                              | `file`, `function_id`, `function_name`, `start_line`, `end_line`, `test_id`, `test_title`, `spec_file`, `spec_line`, `project`, `origin`, `hits`, `confidence`                                  |
| `v_route_tests`         | 画面 × テストケース                              | `route`, `route_source_file`, `test_id`, `test_title`, `spec_file`, `spec_line`, `project`, `visits`                                                                                            |
| `v_api_tests`           | API × テストケース                               | `method`, `api`, `api_source_file`, `test_id`, `test_title`, `spec_file`, `spec_line`, `project`, `calls`                                                                                       |
| `v_test_summary`        | テストケースごとの結果と、関数・画面・API の件数 | `test_id`, `test_title`, `spec_file`, `spec_line`, `project`, `tags`, `measured`, `last_snapshot_id`, `status`, `duration_ms`, `retries`, `function_count`, `route_count`, `api_endpoint_count` |
| `v_uncovered_functions` | 一度も実行されていない関数                       | `file`, `function_id`, `function_name`, `start_line`, `end_line`                                                                                                                                |

ソースファイルのパスの列名は、どのビューでも `file` です（`file_path` ではありません）。手元のカバレッジマップの表とビューの列名は `pwcov db schema --db coverage-map.db` で表示できます。
