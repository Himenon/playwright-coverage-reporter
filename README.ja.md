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

**worker 単位のフィクスチャ**（`scope: 'worker'`）では `testInfo` の代わりに `workerInfo` が渡されます。`workerInfo.project` とあわせて `title` と `file` を渡すと、0 スクリプト回収などの `[pwcov]` 警告にフィクスチャ名・ファイル名を表示できます（`title` を省略した場合は、`title` を渡すとテスト名を表示できる旨を 1 度だけ案内します）。

```ts
import { fileURLToPath } from 'node:url';
import { test as base, type Page } from '@playwright/test';
import { startCoverage, stopCoverage } from '@himenon/playwright-coverage-reporter';

export const test = base.extend<Record<string, never>, { sharedPage: Page }>({
  sharedPage: [
    async ({ browser }, use, workerInfo) => {
      const context = await browser.newContext();
      const page = await context.newPage();
      const handle = await startCoverage(page);
      await use(page);
      await stopCoverage(handle, {
        project: workerInfo.project,
        title: 'sharedPage (worker fixture)',
        file: fileURLToPath(import.meta.url),
      });
      await context.close();
    },
    { scope: 'worker' },
  ],
});
```

> **移行の注意（v0.2.0 からの `startContextCoverage` 利用者向け）:** 従来 `const handle = await startContextCoverage(context); const page = await context.newPage();` のように `context.newPage()` を直接呼んでいた場合は、`const page = await handle.newPage();`（または `page.goto()` 前に `await handle.track(page)` / `await startCoverage(page)`）へ書き換えてください。`context.newPage()` の直接呼び出しでは `context.on('page')` による CDP アタッチが遷移に間に合わずスクリプトを取りこぼすことがあり、該当ケース（遷移後のアタッチ完了・0 スクリプト回収）では `[pwcov]` 警告を出力します。

- **既定の除外**: `*.test.*` / `*.spec.*` / `*.stories.*`（および `node_modules` / `.next` / `.git` / `.pwcov` / パッケージ直下の `dist`・`build`・`coverage`）は、`exclude` を指定しても自動で除外されます（無効化したい場合は `useDefaultExcludes: false`）。
- **外部ソースマップ（Next.js 以外 / Vite / 静的配信）**: `//# sourceMappingURL=...` の外部 `.map` は CSR 回収時に自動取得（チャンク単位で重複排除）され、HTTP 非公開の場合は `staticDirs: { '/assets/': 'dist/assets' }` でローカルディスクへマッピングできます。
- **診断ログ**: `pwcov finalize` および `pwcov merge` は取り込み件数・`files=X (hit=Y)`・全体スコア（`merge`）を標準エラーへ出力し、0 件時や `server.v8CoverageDir` からの一致 0 件時に警告を出します。`verbose: true` を指定すると `unmapped` の理由別内訳と上位 URL も出力します（`failOnEmpty: true` で非ゼロ終了も可能）。
- **走査が止まったファイル**: ソースの走査器が不具合で止まったファイルがあると、`pwcov` はそのファイルのパスと止まった場所を `pwcov error: pwcov could not scan N source file(s) ...` として出力し、失敗します。走査器の不具合なので報告してください。報告するまでの間は、そのファイルを `exclude` に加えると、そのファイルを除いて計測できます。
- **関数の数え方**: Functions の母集団は、ソースの走査で見つけた関数です。V8 が報告した関数は、始まりと終わりのソース上の位置で走査の関数に対応付けます。そのため、バンドラーが関数名を短縮しても（`bulkAddLabels` → `l`）同じ関数として数えます。バンドラーがモジュールを包む関数や、export を読み出す関数は数えません。どの関数にも対応しなかった V8 の関数の件数は、`[pwcov] finalize: functions not matched to the source=N (executed=M)` として出力します。引数が複数行にまたがる宣言では、2 行目以降の引数名・型注釈だけの行と `): 型 => {` の行を Lines に数えません。
- **実行テスト 0 件時（`playwright test --list` 等）**: `CoverageReporter` は `onTestBegin` で実際に実行されたテスト件数を数えており、`playwright test --list` やフィルタ結果 0 件など実行テストが 0 件のときは `pwcov finalize` を呼び出しません（`rootDir` やビルド成果物が存在しない環境でも `--list` が失敗しません）。

### ブラウザ側計測の実行時間への影響と軽量化設定

既定ではページごとに CDP の `Debugger.enable` とブロック単位の `Profiler.startPreciseCoverage({ callCount: true, detailed: true })` を有効化します。

- **見込まれる実行時間の増加とタイムアウトの目安**: 一般的なページでは約 10〜30%、数百件の要素が並ぶ重い DOM / JS 操作ページでは V8 デバッガ・ブロック計測の負荷により 1.5〜2 倍程度かかる場合があります。カバレッジ計測を有効にした CI ジョブでは、3 秒などの短いクリック・アサーション制限時間を 5〜10 秒程度（`use.actionTimeout` や `expect.timeout` で 1.5〜2 倍目安）へ延ばすことを推奨します。
- **`Debugger.enable` を使わない取得（`sourceMode: 'fetch'` または `'disk'`）**: `Debugger.enable` を省略して `Profiler` のみで計測し、`Profiler.takePreciseCoverage` の結果に含まれる URL からスクリプト本文と SourceMap を解決します（`'fetch'` はユニーク URL ごとに 1 回だけ HTTP 取得、`'disk'` は `server.buildDir` / `staticDirs` からローカルファイルを参照。HTML 内のインライン `<script>` は対象外になります）。
- **関数単位の計測（`detailed: false`）**: V8 の計測粒度をブロック単位から関数単位へ切り替え、実行時のオーバーヘッドを最小化します（呼び出された関数内の行・分岐は関数単位の粒度になります）。

```ts
withCoverageReporter({
  rootDir: '.',
  include: ['src/**/*.{ts,tsx}'],
  browser: {
    sourceMode: 'fetch', // 'debugger' (既定) | 'fetch' | 'disk'
    detailed: false, // true (既定: ブロック単位) | false (関数単位)
  },
});
```

`startCoverage(page, options)` や `startContextCoverage(context, options)` の第 2 引数に直接 `{ sourceMode: 'fetch', detailed: false }` を渡すこともできます。

### サーバープロセスの止め方（`NODE_V8_COVERAGE` の書き出し）

Node.js の `NODE_V8_COVERAGE` はプロセスが `process.exit()` または自然終了するときだけ書き出されます。以下のケースではカバレッジが欠落するため注意してください。

- **`SIGKILL` (`kill -9`)** では一切書き出されません。
- **`SIGTERM` リスナーを持たない Node.js プロセス**は、`SIGTERM` 受信時に書き出さず終了します。
- **`nodemon` の `SIGUSR2`** や **`tsx` / `pnpm`** を挟む構成では、数 MB のカバレッジ書き出し中に後続シグナルが割り込むと途中で止まることがあります。

サーバープロセスに組み込みの preload ヘルパーを指定すると、これらのシグナルで安全に `process.exit(0)` を呼んで書き出しを完了できます（実例: [`examples/tsx-api-app`](./examples/tsx-api-app)）。

```bash
NODE_V8_COVERAGE=.pwcov/v8-server \
  node --require @himenon/playwright-coverage-reporter/register server.js

# tsx / pnpm / nodemon 経由の場合:
NODE_V8_COVERAGE=.pwcov/v8-server \
  NODE_OPTIONS="--require @himenon/playwright-coverage-reporter/register" \
  tsx src/server.ts
```

この preload は `SIGTERM` / `SIGINT` / `SIGHUP` / `SIGUSR2` を捕捉し、既定では他のリスナーが登録されていなければ `process.exit(0)` を 1 回だけ呼び出し、書き出し中の重複シグナルを無視します。

- **`PWCOV_REGISTER_FORCE_EXIT=1`**: `tsx --inspect=<port>` やアプリ側のシグナルハンドラなど他のリスナーが登録されている場合でも、最初のシグナルで先頭リスナーとして即座に `process.exit(0)` を呼び出し、テスト環境での `NODE_V8_COVERAGE` 書き出しを最優先します。
- **`PWCOV_REGISTER_DEBUG=1`**: 読み込み時・シグナル受信時（シグナル名、リスナー件数、`process.exit(0)` を呼んだか他リスナーへ委譲したか）・終了時（終了コード）を標準エラーへ 1 行ずつ記録します。

Playwright の `webServer` 外でサーバーを起動している場合は、reporter の `onEnd` より前に実行される `globalTeardown` で `SIGTERM` を送り、終了を待ってください。

### 複数サーバープロセス（例: Next.js + `tsx` API サーバー）の同時計測

複数の Node.js サーバーを計測する方法は 2 通りあります。

1. **同一 `NODE_V8_COVERAGE` ディレクトリを共有する**: 全サーバーに同じ `NODE_V8_COVERAGE` を指定するだけで、`pwcov finalize` がすべての `coverage-<pid>-*.json` を自動取り込みします。
2. **`server` を配列で指定する（プロセス別の内訳表示）**: `projectLabel` / `v8CoverageDir` / `buildDir` を分けて渡すと、レポート上でプロセス別の内訳を確認できます。

```ts
withCoverageReporter({
  rootDir: '../..',
  include: ['apps/**/src/**/*.{ts,tsx}'],
  server: [
    { v8CoverageDir: '.pwcov/v8-web', buildDir: 'apps/web/.next', projectLabel: '[Server: Web]' },
    { v8CoverageDir: '.pwcov/v8-api', projectLabel: '[Server: API]' },
  ],
});
```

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

各 Shard の `.cov.gz` は、同じバージョンの `@himenon/playwright-coverage-reporter` で作ってください。`pwcov merge` と `pwcov db build` は、異なるバージョンの `.cov.gz` を読み込まず失敗します（関数と行の数え方がバージョンで変わることがあるためです）。

### 4. カバレッジマップ（テストケースと実装場所の対応を問い合わせる）

`perTest` を有効にすると、テストケースごとに「実行した関数」「開いた画面」「呼んだ API」「実行の結果」を `.cov.gz` に記録します。`pwcov db build` が `.cov.gz` から SQLite の 1 ファイル（カバレッジマップ）を作り、`pwcov query` と SQL で問い合わせます。

```ts
withCoverageReporter({
  include: ['src/**/*.{ts,tsx}'],
  perTest: true, // 省略時は記録しません。省略時の出力は perTest 導入前と同じです
});
```

```bash
# 1. perTest を有効にして Playwright を実行する（Shard に分けない実行でも .pwcov/shards/local.cov.gz が出力されます）
pnpm exec playwright test

# 2. カバレッジマップを作る
pnpm exec pwcov db build --inputs ".pwcov/shards/*.cov.gz" --out coverage-map.db

# 3. 問い合わせる
pnpm exec pwcov query covers --db coverage-map.db --route "/items/[id]"            # ある画面を通るテストケース
pnpm exec pwcov query covers --db coverage-map.db --file src/lib/items.ts --symbol formatPrice
pnpm exec pwcov query test   --db coverage-map.db --test "詳細を表示する"          # テストケースが実行した関数・画面・API
pnpm exec pwcov query symbol --db coverage-map.db --symbol formatPrice             # 関数を実行するテストケース
pnpm exec pwcov db query --db coverage-map.db --sql "SELECT file, function_name FROM v_uncovered_functions" --format csv
pnpm exec pwcov db schema --db coverage-map.db                                     # 表とビューの列名の一覧
```

- **出力形式**: `--format json|markdown|text`。JSON は `schemaVersion` を持ち、`snapshot`（どのコミットをいつ計測したか）と `freshness` を結果より前に返します。
- **終了コード**: `0` 結果あり / `1` 実行時の失敗 / `2` 該当なし / `3` `--max-commits-behind` を超えたため結果を信頼できない。
- **確度**: ブラウザ側の関数の実行は `exact`（テストケース単位で取得）。サーバー側の実行はテストケースに対応付けず、`query symbol` が `unattributed`（確度 `unknown`）として返します。
- **保存しない内容**: ソースの本文、URL のクエリ文字列、パスの中の ID（`/items/123` は `/items/[id]` として保存）、リクエストとレスポンスの本文。
- **未実装**: アサーションの記録、`pwcov plan`、`pwcov report diff|delta`、`query duplicates|lines`、`db update|prune|verify|pull`。`covers` の結果は「対象を通るテストケース」であり、対象を検証しているかどうかは区別しません。

**コーディングエージェント向けの使い方**: E2E テストを足す前に `pwcov query covers --format json` で対象の画面・関数・API を引き、既存のテストケースが返る場合は、返った spec ファイルと行を読んでから追加の要否を判断してください。終了コード `2` は、対象を通る既存のテストケースがないことを表します。

- **複数のテストケースが 1 つの Page を共有する構成**（worker 単位のフィクスチャ / `beforeAll`）: `trackSharedPage(page)` で Page を登録すると、テストケースの終了ごとに記録が区切られます。登録しない場合、テストケースに対応付く記録がほぼ残りません。手順は [packages/playwright/README.ja.md](./packages/playwright/README.ja.md#5-複数のテストケースが-1-つの-page-を共有する構成worker-単位のフィクスチャ--beforeall) を参照してください。
- **ブラウザ側の記録を持つテストケースが少ないとき**: 実行したテストケースの 50%（`perTest.minMeasuredRatio`）を下回ると、`pwcov` が原因の候補と対処を警告として出します。

スキーマとビューの列名の一覧は [packages/pwcov/README.ja.md](./packages/pwcov/README.ja.md#カバレッジマップのスキーマ) を参照してください。

---

開発への参加・ビルド・テスト手順については [CONTRIBUTING.md](./CONTRIBUTING.md) を参照してください。
