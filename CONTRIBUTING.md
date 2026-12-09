# Contributing

このリポジトリの開発環境セットアップ、テスト、サンプル動作確認、およびリリース手順をまとめています。設計仕様の詳細は [SPEC.md](./SPEC.md) を参照してください。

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

## 開発コマンド

```bash
# Lint (oxlint) / Format チェック (oxfmt) / 型チェック (tsrs) / ビルド / TS テストを一括実行
pnpm run check

# フォーマット自動適用 (oxfmt)
pnpm run fmt

# Go コアエンジンのレース検知付きテスト
pnpm run test:go

# 全テスト (Go + TypeScript)
pnpm run test

# 6 プラットフォーム向け Go バイナリ npm パッケージのクロスビルド検証
./scripts/build-npm-packages.sh 0.1.0 dist/npm
```

## サンプルプロジェクトでの動作確認

- 軽量サンプル: [examples/sample-app/README.md](./examples/sample-app/README.md)
- Next.js 16 サンプル: [examples/nextjs-app/README.md](./examples/nextjs-app/README.md)

## npm リリース手順

GitHub リポジトリの Secrets に **`NPM_TOKEN`** を設定した上で、`v*` タグを push すると [.github/workflows/release.yml](./.github/workflows/release.yml) により以下の 7 パッケージが `--access public --provenance` 付きで自動公開されます（GitHub Actions UI からの手動 `workflow_dispatch` + `dry_run` 実行にも対応）。

- `@himenon/browser-e2e-coverage-reporter`
- `@himenon/browser-e2e-coverage-reporter-{darwin,linux,win32}-{arm64,x64}`（6 プラットフォーム分の Go バイナリ）

```bash
git tag v0.1.0
git push origin v0.1.0
```
