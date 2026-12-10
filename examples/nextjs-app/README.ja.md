# examples/nextjs-app

[English](./README.md) | 日本語

**Next.js 16（App Router + Turbopack + Cache Components + Partial Prefetching）** 環境で `@himenon/playwright-coverage-reporter` を動かすサンプルプロジェクトです。

## 検証している Next.js 16 機能とファイル

| ファイル                                                                             | 検証対象                                                                                                                        |
| :----------------------------------------------------------------------------------- | :------------------------------------------------------------------------------------------------------------------------------ |
| [next.config.ts](./next.config.ts)                                                   | `cacheComponents: true`, `partialPrefetching: true`, `productionBrowserSourceMaps: true`, `experimental.serverSourceMaps: true` |
| [src/lib/cached-data.ts](./src/lib/cached-data.ts)                                   | `'use cache'` プラグマ + `cacheLife('minutes')`（Cache Components / ISR 相当）                                                  |
| [src/components/DynamicRequestBanner.tsx](./src/components/DynamicRequestBanner.tsx) | `<Suspense>` + `headers()` によるリクエストごとの動的 SSR（Partial Prerender）                                                  |
| [src/components/CounterAndAction.tsx](./src/components/CounterAndAction.tsx)         | `'use client'` コンポーネント（CSR カウンタ + `useActionState`）— Turbopack Indexed Source Map (`sections`) 経由で計測          |
| [src/app/actions.ts](./src/app/actions.ts)                                           | `'use server'` Server Action                                                                                                    |
| [src/app/api/ping/route.ts](./src/app/api/ping/route.ts)                             | Route Handler (`GET /api/ping`)                                                                                                 |
| [src/lib/unused.ts](./src/lib/unused.ts)                                             | 未インポートの 0%（Untouched File）検出確認用                                                                                   |

## 動作確認手順

リポジトリルートで以下を順番に実行してください。

### 1. 事前準備（Go バイナリ・TS アダプタ・Next.js 16 ビルド）

```bash
# 依存インストール & TS アダプタビルド
pnpm install
pnpm --filter @himenon/playwright-coverage-reporter run build

# ローカル Go バイナリのビルド
(cd packages/pwcov && go build -o ../../bin/pwcov ./cmd/pwcov)

# Next.js 16 本番ビルド (Turbopack)
pnpm --filter @himenon/nextjs-app run build

# Playwright Chromium のインストール（初回のみ）
pnpm --filter @himenon/nextjs-app exec playwright install chromium
```

### 2. 単一実行でのカバレッジ計測

```bash
PWCOV_BIN="$PWD/bin/pwcov" pnpm --filter @himenon/nextjs-app run test:e2e
```

実行後、`examples/nextjs-app/coverage/` に HTML / Markdown / JSON / LCOV / Cobertura レポートが生成されます。

```bash
# Markdown サマリーの確認
cat examples/nextjs-app/coverage/coverage-summary.md

# HTML レポートをブラウザで開く (macOS)
open examples/nextjs-app/coverage/index.html
```

### 3. Playwright Sharding (2-Shard) と `pwcov merge` の動作確認

```bash
# Shard 1/2 と 2/2 を実行 (.pwcov/shards/shard-*-of-2.cov.gz を出力)
PWCOV_BIN="$PWD/bin/pwcov" pnpm --filter @himenon/nextjs-app run test:e2e:shard1
PWCOV_BIN="$PWD/bin/pwcov" pnpm --filter @himenon/nextjs-app run test:e2e:shard2

# Shard を統合してレポート生成
PWCOV_BIN="$PWD/bin/pwcov" pnpm --filter @himenon/nextjs-app run coverage:merge

# 統合結果の確認
cat examples/nextjs-app/coverage-merged/coverage-summary.md
```
