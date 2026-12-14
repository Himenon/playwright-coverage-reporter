# @himenon/playwright-coverage-reporter

[English](./README.md) | 日本語

Playwright の E2E テスト実行時に、ブラウザ（CSR）およびサーバー（Next.js SSR / ISR / Server Actions / Route Handlers）のカバレッジを収集・可視化する **TypeScript Playwright アダプタ** です。

重い V8 区間マージ・SourceMap デコード・ソース走査・Shard マージ・レポート生成は `optionalDependencies` 経由で自動インストールされる Go 製ネイティブバイナリ（`pwcov`）に委譲するため、大規模プロジェクトでも高速に動作します。

## インストール

```bash
pnpm add -D @himenon/playwright-coverage-reporter
# または
npm install -D @himenon/playwright-coverage-reporter
```

実行環境の OS / CPU に一致する以下のバイナリパッケージが自動的にインストールされます（`postinstall` でのネットワークダウンロードは不要です）。

- `@himenon/playwright-coverage-reporter-darwin-arm64`
- `@himenon/playwright-coverage-reporter-darwin-x64`
- `@himenon/playwright-coverage-reporter-linux-arm64`
- `@himenon/playwright-coverage-reporter-linux-x64`
- `@himenon/playwright-coverage-reporter-win32-arm64`
- `@himenon/playwright-coverage-reporter-win32-x64`

※ ローカルビルド済みバイナリを使いたい場合は環境変数 `PWCOV_BIN=/path/to/pwcov` または Reporter オプション `binaryPath` で上書きできます。

## 使い方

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
      rootDir: '../..',
      appRoot: 'apps/web',
      include: ['apps/**/src/**/*.{ts,tsx}', 'packages/**/src/**/*.{ts,tsx}'],
      server: {
        cdp: { host: '127.0.0.1', port: 9230 },
        v8CoverageDir: '.pwcov/v8-server',
        buildDir: 'apps/web/.next',
      },
      outputDir: './coverage',
      reports: ['html', 'markdown', 'json', 'lcov', 'cobertura'],
    }),
  ],
});
```

### 2. テストコードで専用 Fixture を import

```ts
import { expect, test } from '@himenon/playwright-coverage-reporter/test';

test('トップページの表示と操作', async ({ page }) => {
  await page.goto('/');
  await expect(page.getByRole('heading')).toBeVisible();
});
```

### 3. Playwright Sharding のマージ（CI 連携）

`playwright test --shard=1/4` 〜 `4/4` を実行すると各 Shard が `.pwcov/shards/shard-x-of-4.cov.gz` を出力します。後続ジョブで `pwcov merge` を実行すると全 Shard を統合できます。

```bash
pnpm exec pwcov merge \
  --inputs "./all-shards/*.cov.gz" \
  --root "." \
  --include "apps/**/src/**/*.{ts,tsx}" \
  --output-dir "./coverage-report" \
  --reports "html,markdown,json,lcov,cobertura" \
  --github-summary
```

### 4. テストケース単位の記録（`perTest`）

`perTest` を指定すると、Fixture がテストケースごとに識別情報（spec の位置・タイトルの階層・タグ・注釈）、メインフレームの遷移先のパス、fetch / XHR のメソッドとパスを記録し、Reporter がテストケースの最終の結果を記録します。`pwcov db build` がこの記録からカバレッジマップ（SQLite）を作ります。`perTest` を省略した場合、Fixture と Reporter はこれらを記録しません。

```ts
withCoverageReporter({
  include: ['src/**/*.{ts,tsx}'],
  perTest: true,
  // または詳細を指定する:
  // perTest: {
  //   routes: ['/items/[id]'],            // 画面のパターン（Next.js の app/ と pages/ は自動で読み取ります）
  //   apiRoutes: ['/api/items/[id]'],     // API のパターン
  //   origins: ['http://localhost:4000'], // use.baseURL と違うオリジンも記録する場合
  // },
});
```

- URL のクエリ文字列とフラグメントは記録しません。パスは `pwcov` がパターン（`/items/[id]`）へ置き換えます。
- 記録するオリジンは `use.baseURL` のオリジンと `perTest.origins` です。どちらも未設定の場合は http(s) の全オリジンを記録します。
- テストケースの ID は「spec ファイルの相対パス・タイトルの階層・Playwright project 名」から作るため、Shard の分け方では変わりません。
- `startCoverage` / `stopCoverage` を直接呼ぶ場合は、`testInfo`（`titlePath` と `file` を持つ Playwright の `TestInfo`）を渡してください。`titlePath` と `file` のない呼び出しのカバレッジは、どのテストケースにも対応付けません。

## パッケージ単体の開発コマンド

```bash
# ビルド (tsc)
pnpm --filter @himenon/playwright-coverage-reporter run build

# ユニットテスト
pnpm --filter @himenon/playwright-coverage-reporter run test
```
