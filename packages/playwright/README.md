# @himenon/browser-e2e-coverage-reporter

Playwright の E2E テスト実行時に、ブラウザ（CSR）およびサーバー（Next.js SSR / ISR / Server Actions / Route Handlers）のカバレッジを収集・可視化する **TypeScript Playwright アダプタ** です。

重い V8 区間マージ・SourceMap デコード・ソース走査・Shard マージ・レポート生成は `optionalDependencies` 経由で自動インストールされる Go 製ネイティブバイナリ（`pwcov`）に委譲するため、大規模プロジェクトでも高速に動作します。

## インストール

```bash
pnpm add -D @himenon/browser-e2e-coverage-reporter
# または
npm install -D @himenon/browser-e2e-coverage-reporter
```

実行環境の OS / CPU に一致する以下のバイナリパッケージが自動的にインストールされます（`postinstall` でのネットワークダウンロードは不要です）。

- `@himenon/browser-e2e-coverage-reporter-darwin-arm64`
- `@himenon/browser-e2e-coverage-reporter-darwin-x64`
- `@himenon/browser-e2e-coverage-reporter-linux-arm64`
- `@himenon/browser-e2e-coverage-reporter-linux-x64`
- `@himenon/browser-e2e-coverage-reporter-win32-arm64`
- `@himenon/browser-e2e-coverage-reporter-win32-x64`

※ ローカルビルド済みバイナリを使いたい場合は環境変数 `PWCOV_BIN=/path/to/pwcov` または Reporter オプション `binaryPath` で上書きできます。

## 使い方

### 1. `playwright.config.ts` に Reporter を追加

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
import { expect, test } from '@himenon/browser-e2e-coverage-reporter/test';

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

## パッケージ単体の開発コマンド

```bash
# 型チェック (tsrs)
pnpm --filter @himenon/browser-e2e-coverage-reporter run typecheck

# ビルド (tsc)
pnpm --filter @himenon/browser-e2e-coverage-reporter run build

# ユニットテスト
pnpm --filter @himenon/browser-e2e-coverage-reporter run test
```
