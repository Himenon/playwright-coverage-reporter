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

各 Shard の `.cov.gz` は、同じバージョンの `@himenon/playwright-coverage-reporter` で作ってください。`pwcov merge` と `pwcov db build` は、異なるバージョンの `.cov.gz` を読み込まず失敗します（関数と行の数え方がバージョンで変わることがあるためです）。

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
- `perTest.minMeasuredRatio`（既定 `0.5`）: 実行したテストケースのうちブラウザ側の記録を持つテストケースの割合がこの値を下回ると、`pwcov` が原因の候補と対処を警告として出します。`0` で警告しません。

### 5. 複数のテストケースが 1 つの Page を共有する構成（worker 単位のフィクスチャ / `beforeAll`）

`trackSharedPage(page)` で Page を登録すると、このパッケージの `test` に入っている自動フィクスチャが、テストケースの終了時にその Page の記録をテストケースごとに区切ります。

```ts
import { test as base, trackSharedPage } from '@himenon/playwright-coverage-reporter/test';
import type { Page } from '@playwright/test';

export const test = base.extend<{}, { sharedPage: Page }>({
  sharedPage: [
    async ({ browser }, use, workerInfo) => {
      const page = await browser.newPage();
      const tracked = await trackSharedPage(page); // page.goto() より前に呼ぶ
      await login(page);
      await tracked?.mark(workerInfo); // ここまで（ログイン）を、どのテストケースにも対応付けない記録にする
      await use(page);
      await page.close();
    },
    { scope: 'worker' },
  ],
});
```

- `tracked.mark(workerInfo)` を呼ばない場合、フィクスチャの準備中の実行は、その worker で最初に実行されたテストケースの記録に入ります。
- `beforeAll` の中で `trackSharedPage(page)` を呼んだ場合、最初のテストケースより前の実行は、自動フィクスチャがどのテストケースにも対応付けない記録として書きます。
- 2 件目以降のテストケースでは、テストケースの終了から次のテストケースの終了までの実行（`afterAll` / `beforeAll` を含む）が、次のテストケースの記録に入ります。
- 画面を遷移せずに操作だけを行ったテストケースには、テストケースの開始時に表示していた画面が「1 回開いた画面」として記録されます。
- 最後のテストケースの終了から `page.close()` までの実行は記録しません。記録する場合は、`page.close()` の前に `await tracked?.mark(workerInfo)` を呼んでください。
- 自動フィクスチャは、テストケースごとに `Profiler.takePreciseCoverage` を 1 回呼びます。2 回目以降の記録には、そのテストケースが実行した関数と、その関数の内側の関数だけを書きます。ページの遷移や再読み込みで読み込み直されたスクリプトについては、全部の関数を書きます。

自動フィクスチャを使わずに、自分で区切ることもできます。

| API                                                         | 用途                                                                                                                       |
| :---------------------------------------------------------- | :------------------------------------------------------------------------------------------------------------------------- |
| `handle.mark(testInfo)` / `markCoverage(handles, testInfo)` | 前回の記録からのカバレッジ・開いた画面・呼んだ API を `testInfo` のテストケースの記録として書き、同じ接続で計測を続ける    |
| `markSharedPages(testInfo)`                                 | `trackSharedPage` で登録した全 Page を区切る。`@playwright/test` の `test` をそのまま使う構成で、`test.afterEach` から呼ぶ |
| `sharedPageCoverageFixture`                                 | 自動フィクスチャの定義。独自の `base.extend(...)` へ足す                                                                   |
| `stopCoverage` の後の `startCoverage(page)`                 | 同じ Page に対して、新しい接続で計測を始め直す                                                                             |

## パッケージ単体の開発コマンド

```bash
# ビルド (tsc)
pnpm --filter @himenon/playwright-coverage-reporter run build

# ユニットテスト
pnpm --filter @himenon/playwright-coverage-reporter run test
```
