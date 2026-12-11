# playwright-coverage-reporter

[English](./README.md) | 日本語

Playwright を用いた E2E テスト実行時に、対象アプリケーションの実装カバレッジスコアを高速・正確に計測・可視化するツールです。

Playwright 連携のみを薄い TypeScript アダプタ（`@himenon/playwright-coverage-reporter`）で行い、V8 カバレッジ区間マージ・SourceMap v3（Indexed Source Map 含む）並列デコード・TS/TSX ソース走査・Shard 統合・レポート生成を Go 製ネイティブバイナリ（`pwcov`）で高速実行します。

## 主な機能

- **全体・ファイル単位のカバレッジ可視化**: `Lines` / `Functions` / `Branches` を算出し、一度もロードされなかった未実行ファイルも **0%（Untouched Files）** として母集団に含めます。
- **2 軸のプロジェクト単位集計**:
  - **Workspace Project**: Monorepo のパッケージ・アプリ単位（`pnpm-workspace.yaml` / `package.json` `workspaces` から自動検出）
  - **Playwright Project**: `playwright.config.ts` の `projects` 単位（`Desktop Chrome`, `Mobile Chrome` など）
- **Next.js (SSR / ISR / Cache Components / CSR) 対応**:
  - ブラウザ側 CSR は Playwright `CDPSession` で収集し、サーバー側（Node.js）は CDP（`--inspect`）および `NODE_V8_COVERAGE`（PID 重複排除付き）に対応。
  - Webpack / Turbopack（Indexed Source Map `sections` 含む）の仮想パスを正規化し、`"use client"` / `"use server"` / `"use cache"` ディレクティブも適切に処理します。
- **高速処理**: ユニークチャンク単位で V8 ネスト区間を事前統合してからチャンクあたり 1 回のみ SourceMap 解決を行います。
- **Playwright Sharding 対応**: 各 Shard から軽量の圧縮 IR（`.cov.gz`）を出力し、`pwcov merge` で `.next/` 等のビルド成果物なしに高速統合できます。
- **多彩なレポート出力**: インタラクティブ静的 HTML / GitHub Actions 用 Markdown サマリー / JSON / LCOV / Cobertura。

## インストール手順

```bash
pnpm add -D @himenon/playwright-coverage-reporter
# または
npm install -D @himenon/playwright-coverage-reporter
```

実行環境の OS / CPU（`darwin` / `linux` / `win32` × `arm64` / `x64`）に対応する Go バイナリパッケージが `optionalDependencies` 経由で自動インストールされます。

### 1. `playwright.config.ts` に Reporter を追加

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

### 2. テストコードで専用 Fixture を import

```ts
import { expect, test } from '@himenon/playwright-coverage-reporter/test';

test('トップページの表示', async ({ page }) => {
  await page.goto('/');
  await expect(page.getByRole('heading')).toBeVisible();
});
```

独自 fixture で `browser.newContext()` から作成した任意の `Page` / `BrowserContext`（例: 認証済みユーザー用ページ）を計測する場合は、`context.close()` の **前** に `startCoverage` / `stopCoverage`（または `startContextCoverage`）を呼び出します。

```ts
import { test as base } from '@playwright/test';
import { startCoverage, stopCoverage } from '@himenon/playwright-coverage-reporter';

export const test = base.extend<{ authedPage: Page }>({
  authedPage: async ({ browser }, use, testInfo) => {
    const context = await browser.newContext({ storageState: 'auth.json' });
    const page = await context.newPage();
    const handle = await startCoverage(page);
    await use(page);
    await stopCoverage(handle, testInfo); // context.close() より前に呼ぶ
    await context.close();
  },
});
```

> **`NODE_V8_COVERAGE` 利用時の注意:** Node.js はプロセスの正常終了時（`SIGTERM`）にカバレッジファイルを書き出します（`SIGKILL` では書き出されません）。Playwright の `webServer` 外でサーバーを起動している場合は、reporter の `onEnd` より前に実行される `globalTeardown` で `SIGTERM` を送り、サーバープロセスの終了を待ってください。

### 3. Playwright Sharding の統合（CI 連携）

`playwright test --shard=x/y` 実行後、各 Shard が出力した `.cov.gz` を `pwcov merge` で統合します。

```bash
pnpm exec pwcov merge \
  --inputs "./all-shards/*.cov.gz" \
  --root "." \
  --include "src/**/*.{ts,tsx}" \
  --output-dir "./coverage-report" \
  --reports "html,markdown,json,lcov,cobertura" \
  --github-summary
```

---

開発への参加・ビルド・テスト手順については [CONTRIBUTING.md](./CONTRIBUTING.md) を参照してください。
