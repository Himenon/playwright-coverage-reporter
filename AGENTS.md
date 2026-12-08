# AGENTS.md

このリポジトリで作業する AI エージェント向けの行動指針・開発ルールです。

## 1. 最重要ルール: `SPEC.md` の必読と同期

- **作業開始前に必ず `SPEC.md` を読むこと**:
  実装・修正・調査を始める前に、必ずルートにある `SPEC.md` を通読し、要件・ハイブリッド構成・データモデル・処理パイプラインを理解してから着手してください。
- **仕様・設計変更時は `SPEC.md` も同時に更新すること**:
  アーキテクチャ、ディレクトリ構成、CLI オプション、設定インターフェース、中間表現（`.cov.zst` IR スキーマ）、収集・マージアルゴリズムなどに変更や追加が生じる場合は、**必ず実装と合わせて `SPEC.md` も最新の状態に更新**してください。実装と `SPEC.md` が乖離したままコミットしてはいけません。

## 2. Git 運用・コミット方針

- **`main` ブランチでの直接作業・Push 許可**:
  ユーザーから別ブランチ指定がない限り、コミットから `git push origin main` まで `main` ブランチ上で直接完結させて構いません。
- **コミットメッセージ**:
  Conventional Commits 形式（`feat:`, `fix:`, `docs:`, `perf:`, `refactor:`, `test:`, `chore:`）を使用してください。

## 3. アーキテクチャ・実装上の固有ガードレール

1. **TypeScript と Go の責務境界を崩さない**
   - TypeScript 側（`packages/playwright`）は Playwright の Fixture / Reporter 連携と Go プロセスへの軽量 IPC 送信のみに限定し、薄く保ってください。
   - V8 カバレッジ区間マージ、SourceMap VLQ デコード、TS/TSX ソース走査、Shard 統合、各種レポート出力などの CPU / メモリ負荷が高い処理は、すべて **Go コアエンジン（`cmd/pwcov`, `internal/`）** 側に実装してください。

2. **高速性の維持（`O(N_chunks)` 原則）**
   - テストケースごと（`O(N_tests)`）に SourceMap を解決してはいけません。
   - 必ずユニークスクリプト `(NormalizedURL, ContentHash)` 単位で V8 バイトオフセット区間を事前マージし、`PlaywrightProject × Env(csr|ssr)` のカウントベクタを保持した状態で **チャンクあたり 1 回だけ** SourceMap 解決を行う設計を守ってください。

3. **2 軸の「プロジェクト単位」集計と 0% ファイル計上**
   - カバレッジ集計は常に以下の 2 軸を直交して扱えるように維持してください:
     - **Workspace Project**: Monorepo のパッケージ / アプリ単位（`apps/web`, `packages/ui` 等）
     - **Playwright Project**: `playwright.config.ts` の `projects` 設定単位（`Desktop Chrome`, `Mobile Chrome` 等）
   - メトリクスは `Lines` / `Functions` / `Branches` を対象とし、一度も V8 にロードされなかったソースファイルも Canonical Source Grid スキャンによって **0%（Untouched Files）** として母集団に含めてください。

4. **Next.js (SSR / ISR / CSR) 対応ルール**
   - サーバーサイド収集は **Go CDP Client (`--inspect`)** を基本とし、子ワーカープロセス補完用の **`NODE_V8_COVERAGE` 取り込み** を併用できるようにしてください。両方有効な場合は CDP 接続先 PID との重複加算を防ぐ（PID Deduplication）こと。
   - Webpack (`webpack://_N_E/...`, 相対パス `../../packages/...`) および Turbopack (`turbopack:///[project]/...`) の仮想パスを Monorepo ルート相対 POSIX パスへ正規化し、SSR と CSR のヒットを同一ソースファイル上で統合してください。

5. **Playwright Sharding 互換性**
   - 各 Shard が出力する中間アーティファクト（`.cov.zst`）は SourceMap 解決済みの正規化座標データとし、全カウントが **順序非依存の単純加算（可換・結合的）** でマージできる構造を維持してください。
   - `pwcov merge` が `.next/` 等のビルド成果物ディレクトリ無しで実行できる性質を維持してください。

## 4. 品質・テスト基準

- **Go 並列処理の安全性**: Goroutine を用いた並列処理を実装・変更した際は、`go test -race ./...` を実行してデータ競合がないことを確認してください。
- **境界ケースのユニットテスト**:
  - V8 ネスト区間（内側ブロックのカウント増減）のマージ処理
  - SourceMap パス正規化（Webpack / Turbopack / Monorepo パッケージ横断）
  - 未ロード（0%）ファイルを含むスコア算出および Shard マージの決定論性
  については必ずユニットテストで担保してください。
