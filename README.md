# browser-e2e-coverage-reporter

Playwright を用いた E2E テスト実行時に、対象アプリケーションの実装カバレッジスコアを高速・正確に計測および可視化するツールです。

Playwright 連携部分のみを薄い TypeScript アダプタ（`@himenon/browser-e2e-coverage-reporter`）として実装し、V8 カバレッジ区間マージ・SourceMap v3（Indexed Source Map 含む）並列デコード・TS/TSX ソース走査・Shard 統合・レポート生成を **Go 製ネイティブバイナリ（`pwcov`、外部依存ゼロ）** で実行します。

## 主な特徴

- **全体・ファイル単位のカバレッジ可視化**: `Lines` / `Functions` / `Branches` を算出し、一度もロードされなかった未実行ファイルも **0%（Untouched Files）** として母集団に含めます。
- **2 軸のプロジェクト単位集計**:
  - **Workspace Project**: Monorepo のパッケージ・アプリ単位（`pnpm-workspace.yaml` / `package.json` `workspaces` から自動検出）
  - **Playwright Project**: `playwright.config.ts` の `projects` 単位（`Desktop Chrome`, `Mobile Chrome` など）
- **Next.js 16 (SSR / ISR / Cache Components / CSR) 対応**:
  - ブラウザ側 CSR は Playwright `CDPSession` で収集し、サーバー側 SSR / ISR は Go CDP クライアント（`--inspect`）および `NODE_V8_COVERAGE`（PID 重複排除付き）に対応。
  - Webpack / Turbopack（Next.js 16 の Indexed Source Map `sections` 形式含む）の仮想パスを正規化し、`"use client"` / `"use server"` / `"use cache"` ディレクティブも適切に処理します。
- **高速処理（`O(N_chunks)` 原則）**: ユニークチャンク単位で V8 ネスト区間を事前統合してからチャンクあたり 1 回のみ SourceMap 解決を行います。
- **Playwright Sharding 対応**: 各 Shard から軽量の Gzip 圧縮 IR（`.cov.gz`）を出力し、`pwcov merge` で `.next/` 等のビルド成果物なしに高速統合できます。
- **多彩なレポート出力**: インタラクティブ静的 HTML / GitHub Actions 用 Markdown サマリー / JSON / LCOV / Cobertura。

## インストール

```bash
pnpm add -D @himenon/browser-e2e-coverage-reporter
# または
npm install -D @himenon/browser-e2e-coverage-reporter
```

実行環境の OS / CPU（`darwin` / `linux` / `win32` × `arm64` / `x64`）に対応する Go バイナリパッケージが `optionalDependencies` 経由で自動インストールされます。

### クイックスタート

1. `playwright.config.ts` に Reporter を追加します。

```ts
import { defineConfig, devices } from '@playwright/test';
import { withCoverageReporter } from '@himenon/browser-e2e-coverage-reporter';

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

2. テストコードで `@himenon/browser-e2e-coverage-reporter/test` の `test` を利用します。

```ts
import { expect, test } from '@himenon/browser-e2e-coverage-reporter/test';

test('トップページの表示', async ({ page }) => {
  await page.goto('/');
  await expect(page.getByRole('heading')).toBeVisible();
});
```

3. Sharding 実行後の統合は付属の `pwcov` CLI を実行します。

```bash
pnpm exec pwcov merge \
  --inputs "./all-shards/*.cov.gz" \
  --root "." \
  --include "src/**/*.{ts,tsx}" \
  --output-dir "./coverage-report" \
  --reports "html,markdown,json,lcov,cobertura" \
  --github-summary
```

## リポジトリ構成

| パス                                                             | 概要                                                                                                     |
| :--------------------------------------------------------------- | :------------------------------------------------------------------------------------------------------- |
| [packages/playwright/README.md](./packages/playwright/README.md) | `@himenon/browser-e2e-coverage-reporter` — Playwright Fixture / Reporter および `pwcov` CLI ラッパー     |
| [packages/pwcov/README.md](./packages/pwcov/README.md)           | Go コアエンジン（`pwcov` バイナリ、CDP クライアント、SourceMap デコーダ、レポーター）                    |
| [examples/sample-app/README.md](./examples/sample-app/README.md) | `pnpm workspace:*` エイリアス経由の軽量 Playwright + Sharding 動作確認サンプル                           |
| [examples/nextjs-app/README.md](./examples/nextjs-app/README.md) | Next.js 16（Turbopack, `'use cache'` / `'use client'` / `'use server'`, PPR, Route Handler）検証サンプル |
| [SPEC.md](./SPEC.md)                                             | 全体アーキテクチャ・データモデル・処理パイプライン仕様書                                                 |

## 開発環境セットアップ

Go / Node.js / pnpm のバージョンは [mise.toml](./mise.toml) で管理しています。

```bash
# 1. ツールチェーンのインストール (Go 1.26 / Node 26 / pnpm 12)
mise install

# 2. 依存パッケージのインストール & lefthook (pre-commit: oxlint / oxfmt) セットアップ
pnpm install

# 3. ローカル用 Go バイナリ (bin/pwcov) のビルド
(cd packages/pwcov && go build -o ../../bin/pwcov ./cmd/pwcov)
```

## よく使うコマンド

```bash
# Lint (oxlint) / Format チェック (oxfmt) / 型チェック (tsrs) / ビルド / TS テストを一括実行
pnpm run check

# フォーマット自動適用
pnpm run fmt

# Go コアエンジンのレース検知付きテスト
pnpm run test:go

# 全テスト (Go + TypeScript)
pnpm run test

# 6 プラットフォーム向け Go バイナリ npm パッケージのクロスビルド検証
./scripts/build-npm-packages.sh 0.1.0 dist/npm
```

## npm リリース方法

GitHub リポジトリの Secrets に **`NPM_TOKEN`** を設定した上で、`v*` タグを push すると [.github/workflows/release.yml](./.github/workflows/release.yml) により以下の 7 パッケージが `--access public --provenance` 付きで自動公開されます（GitHub Actions UI からの手動 `workflow_dispatch` + `dry_run` 実行にも対応）。

- `@himenon/browser-e2e-coverage-reporter`
- `@himenon/browser-e2e-coverage-reporter-{darwin,linux,win32}-{arm64,x64}`（6 プラットフォーム分の Go バイナリ）

```bash
git tag v0.1.0
git push origin v0.1.0
```
