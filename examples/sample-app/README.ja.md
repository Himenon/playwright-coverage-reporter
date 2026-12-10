# examples/sample-app

[English](./README.md) | 日本語

`pnpm` のワークスペースエイリアス（`"@himenon/playwright-coverage-reporter": "workspace:*"`）経由で `@himenon/playwright-coverage-reporter` が正しく動作することを最小構成で検証するためのサンプルプロジェクトです。

## 検証している機能

- `pnpm workspace:*` エイリアスからの Reporter（`withCoverageReporter`）・Fixture（`./test`）・CLI（`pwcov`）解決
- Chromium CDP による CSR V8 カバレッジ収集と SourceMap v3 逆引き（[src/client.ts](./src/client.ts)）
- 2 つの Playwright Projects（`Desktop Chrome` / `Mobile Chrome`）別の集計
- 一度も実行・インポートされないファイルの **0%（Untouched Files）** 検出（[src/unused.ts](./src/unused.ts), [src/ssr-logic.ts](./src/ssr-logic.ts)）
- Playwright Sharding（`--shard=1/2`, `--shard=2/2`）と `pwcov merge` による統合

## 動作確認手順

リポジトリルートで以下を順番に実行してください。

### 1. 事前準備（Go バイナリ・TS アダプタ・Playwright ブラウザ）

```bash
# 依存インストール & TS アダプタビルド
pnpm install
pnpm --filter @himenon/playwright-coverage-reporter run build

# ローカル Go バイナリのビルド
(cd packages/pwcov && go build -o ../../bin/pwcov ./cmd/pwcov)

# Playwright Chromium のインストール（初回のみ）
pnpm --filter @himenon/sample-app exec playwright install chromium
```

### 2. 単一実行でのカバレッジ計測

```bash
PWCOV_BIN="$PWD/bin/pwcov" pnpm --filter @himenon/sample-app run test:e2e
```

実行後、`examples/sample-app/coverage/` に以下が生成されます。

- `index.html`: インタラクティブ HTML レポート（ブラウザで開いて Workspace / Playwright Project / Runtime フィルタを確認できます）
- `coverage-summary.md`: Markdown サマリー
- `coverage-summary.json` / `coverage-final.json`
- `lcov.info` / `cobertura-coverage.xml`

```bash
# Markdown サマリーの確認
cat examples/sample-app/coverage/coverage-summary.md

# HTML レポートをブラウザで開く (macOS)
open examples/sample-app/coverage/index.html
```

### 3. Playwright Sharding (2-Shard) と `pwcov merge` の動作確認

```bash
# Shard 1/2 と 2/2 を別々に実行 (.pwcov/shards/shard-*-of-2.cov.gz が生成されます)
PWCOV_BIN="$PWD/bin/pwcov" pnpm --filter @himenon/sample-app run test:e2e:shard1
PWCOV_BIN="$PWD/bin/pwcov" pnpm --filter @himenon/sample-app run test:e2e:shard2

# 2 つの Shard を統合してレポート生成
PWCOV_BIN="$PWD/bin/pwcov" pnpm --filter @himenon/sample-app run coverage:merge

# 統合結果の確認
cat examples/sample-app/coverage-merged/coverage-summary.md
```
