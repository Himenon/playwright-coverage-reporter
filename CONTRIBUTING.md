# Contributing

このリポジトリの開発環境セットアップ、テスト、サンプル動作確認、およびリリース手順をまとめています。設計仕様の詳細は [SPEC.md](./SPEC.md) を参照してください。

## リポジトリ構成

| パス                                                             | 概要                                                                                                     |
| :--------------------------------------------------------------- | :------------------------------------------------------------------------------------------------------- |
| [packages/playwright/README.md](./packages/playwright/README.md) | `@himenon/playwright-coverage-reporter` — Playwright Fixture / Reporter および `pwcov` CLI ラッパー      |
| [packages/pwcov/README.md](./packages/pwcov/README.md)           | Go コアエンジン（`pwcov` バイナリ、CDP クライアント、SourceMap デコーダ、レポーター）                    |
| `packages/report-ui/`                                            | `@himenon/report-ui` — Vite + React + TypeScript 静的 HTML カバレッジレポート SPA（Go `embed` 同梱）     |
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

# 3. 静的レポート UI ビルド + ローカル用 Go バイナリ (bin/pwcov) のビルド
pnpm run build:go
```

## 開発コマンド

```bash
# Lint & 型チェック (oxlint --type-aware --type-check) / Format チェック (oxfmt) / ビルド / TS テストを一括実行
pnpm run check

# フォーマット自動適用 (oxfmt)
pnpm run fmt

# Go コアエンジンのレース検知付きテスト
pnpm run test:go

# 全テスト (Go + TypeScript)
pnpm run test

# 静的レポート UI を Storybook v11 でプレビュー起動 (http://localhost:6006)
pnpm run storybook

# ビルド成果物・カバレッジ出力を一括削除
pnpm run clean

# 6 プラットフォーム向け Go バイナリ npm パッケージのクロスビルド検証
./scripts/build-npm-packages.sh 0.1.0 dist/npm
```

## サンプルプロジェクトでの動作確認

- 軽量サンプル: [examples/sample-app/README.md](./examples/sample-app/README.md)
- Next.js 16 サンプル: [examples/nextjs-app/README.md](./examples/nextjs-app/README.md)

`main` への push（または CI ワークフローの `workflow_dispatch`）ごとに、[.github/workflows/ci.yml](./.github/workflows/ci.yml) の `nextjs-app-e2e` で生成されたマージ済みカバレッジレポート（`examples/nextjs-app/coverage-merged/`）が GitHub Pages へ自動デプロイされます（初回のみ GitHub リポジトリの `Settings > Pages > Build and deployment > Source` で **GitHub Actions** を選択してください）。

## リリース手順（Trunk-Based + `release-please`）

本リポジトリは **Trunk-Based Development（`main` 直接コミット）** と **Conventional Commits ベースの `release-please`** を組み合わせてリリースを自動化しています。

### 事前設定（初回のみ）

1. GitHub リポジトリの `Settings > Secrets and variables > Actions` に **`NPM_TOKEN`** を設定する（npm Trusted Publishing 設定済みの場合は省略可）。
2. GitHub リポジトリの `Settings > Actions > General > Workflow permissions` で **「Allow GitHub Actions to create and approve pull requests」** を有効化する。

### 通常リリースフロー

1. 普段の開発では `main` に Conventional Commits（`feat:`, `fix:`, `perf:`, `refactor:`, `docs:` 等）でコミット・push する。
2. `main` への push ごとに [.github/workflows/release.yml](./.github/workflows/release.yml) の `release-please` ジョブが自動実行され、**Release PR**（`CHANGELOG.md`、`version.txt`、`packages/playwright/package.json` の `version` / `optionalDependencies` を同期更新）を作成・更新する。
3. リリースしたいタイミングで **Release PR を Merge** すると、以下が自動実行される。
   - `vX.Y.Z` タグと GitHub Release の作成
   - Go / TypeScript の検証および 6 プラットフォーム Go バイナリのクロスビルド
   - 以下の 7 パッケージを `--access public --provenance` 付きで npm へ公開
     - `@himenon/playwright-coverage-reporter`
     - `@himenon/playwright-coverage-reporter-{darwin,linux,win32}-{arm64,x64}`
   - GitHub Release への 6 プラットフォーム Go バイナリおよび `SHA256SUMS.txt` の添付

### プレリリース / 手動タグ・ドライラン

- **プレリリース（`next` dist-tag）**: `-` を含むタグ（例: `v0.2.0-beta.1`）を手動で push すると、npm の `--tag next` かつ GitHub Pre-release として公開されます。
- **ドライラン検証**: GitHub Actions UI の `Release npm & Go Binaries` から `workflow_dispatch`（`dry_run: true`）を実行して publish 前の事前検証が可能です。

```bash
# 例: 手動でプレリリースタグを切る場合
git tag v0.2.0-beta.1
git push origin v0.2.0-beta.1
```
