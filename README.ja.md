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

独自 fixture で `browser.newContext()` から作成した任意の `Page` / `BrowserContext`（例: 認証済みユーザー用ページ）を計測する場合は、`newPage()` の直後かつ `page.goto()` の **前** に `await startCoverage(page)`（または `startContextCoverage(context)` の `await handle.newPage()`）を呼び、`context.close()` の **前** に `stopCoverage` / `handle.stop(testInfo)` を呼び出します。

```ts
import { test as base, type Page } from '@playwright/test';
import { startCoverage, stopCoverage } from '@himenon/playwright-coverage-reporter';

export const test = base.extend<{ authedPage: Page }>({
  authedPage: async ({ browser }, use, testInfo) => {
    const context = await browser.newContext({ storageState: 'auth.json' });
    const page = await context.newPage();
    const handle = await startCoverage(page); // page.goto() より前に await
    await use(page);
    await stopCoverage(handle, testInfo); // context.close() より前に呼ぶ
    await context.close();
  },
});
```

> **移行の注意（v0.2.0 からの `startContextCoverage` 利用者向け）:** 従来 `const handle = await startContextCoverage(context); const page = await context.newPage();` のように `context.newPage()` を直接呼んでいた場合は、`const page = await handle.newPage();`（または `page.goto()` 前に `await handle.track(page)` / `await startCoverage(page)`）へ書き換えてください。`context.newPage()` の直接呼び出しでは `context.on('page')` による CDP アタッチが遷移に間に合わずスクリプトを取りこぼすことがあり、該当ケース（遷移後のアタッチ完了・0 スクリプト回収）では `[pwcov]` 警告を出力します。

- **既定の除外**: `*.test.*` / `*.spec.*` / `*.stories.*`（および `node_modules` / `.next` / `.git` / `.pwcov` / パッケージ直下の `dist`・`build`・`coverage`）は、`exclude` を指定しても自動で除外されます（無効化したい場合は `useDefaultExcludes: false`）。
- **外部ソースマップ（Next.js 以外 / Vite / 静的配信）**: `//# sourceMappingURL=...` の外部 `.map` は CSR 回収時に自動取得（チャンク単位で重複排除）され、HTTP 非公開の場合は `staticDirs: { '/assets/': 'dist/assets' }` でローカルディスクへマッピングできます。
- **0 件時の診断ログ**: `pwcov finalize` は取り込みスクリプト数・SourceMap 解決件数・ヒット数を標準エラーへ出力し、0 件時に警告を出します（`failOnEmpty: true` で非ゼロ終了も可能）。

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
