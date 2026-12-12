# SPEC.md — Browser E2E Coverage Reporter 設計仕様書

## 1. 概要・目的

本プロジェクトは、**Playwright を用いた E2E テスト実行時に対象アプリケーションの実装カバレッジスコアを高速・正確に計測・可視化するツール**を設計・実装するものである。

`monocart-coverage-reports` の `CDPClient` アプローチを参考にし、**Chrome DevTools Protocol (CDP) の V8 Precise Coverage** を主軸にブラウザ（CSR）とサーバー（SSR / ISR / Route Handlers / Server Actions）の双方からカバレッジを収集する。さらに、Next.js のマルチプロセス構造で漏れやすい子プロセス分を `NODE_V8_COVERAGE` 取り込みで補完可能にしつつ、ボトルネックとなる「V8 カバレッジマージ」「SourceMap 解決」「AST マッピング」「Shard 統合」「レポート生成」を **Go 製ネイティブバイナリ** にオフロードするハイブリッド構成によって圧倒的な高速性を実現する。

---

## 2. 要件定義

### 2.1 機能要件

1. **全体カバレッジスコアの収集・可視化**
   - 対象ソース全体の **`Lines` / `Functions` / `Branches`** カバレッジスコア（`%` および `covered / total`）を算出・表示する。
   - E2E テスト中に一度もバンドル・ロードされなかったソースファイルも **0% カバレッジ（Untouched Files）** として母集団に含め、実態に即した全体スコアを算出する。
2. **ファイル単位のカバレッジ可視化**
   - ディレクトリツリーおよびフラット一覧でファイル別スコアを表示し、検索・ソート・低カバレッジ抽出フィルタを提供する。
   - ファイル詳細ビューでソースコード行ごとの実行回数、未実行行、未通過分岐（Partial / Uncovered Branch）、未実行関数をハイライト表示する。
3. **2 軸の「プロジェクト単位」可視化（Monorepo パッケージ単位 × Playwright `projects` 単位）**
   - **Workspace Project（Monorepo パッケージ/アプリ単位）**: `apps/web`, `apps/admin`, `packages/ui`, `packages/shared` などのパッケージ・アプリ単位でカバレッジスコアを集計・可視化する。
   - **Playwright Project（テストプロファイル単位）**: `playwright.config.ts` の `projects`（例: `Desktop Chrome`, `Mobile Chrome`, `Authenticated` 等）ごとにカバレッジを分離記録・集計する。
   - 上記 2 軸のクロス集計に対応し、「全体」「パッケージ別」「Playwright Project 別」「特定 Playwright Project 実行時の各パッケージスコア」を自在に切り替え・比較できる。
4. **Next.js 等の SSR / ISR / CSR 混在環境への対応**
   - クライアントサイド（ブラウザ上の CSR バンドル）とサーバーサイド（Node.js 上の SSR / RSC / ISR / Route Handlers / Server Actions）のカバレッジを元の同一ソースファイル（`.ts` / `.tsx` 等）へマッピングして合算する。
   - Next.js の `transpilePackages` 等でバンドルされた Monorepo 内の外部共有パッケージ（`../../packages/ui/src/...`）も正規化して該当パッケージへ帰属させる。
   - サーバー側は **CDP (`--inspect`) 接続** を基本とし、Next.js のワーカー/子プロセス対策として **`NODE_V8_COVERAGE` ディレクトリの取り込み併用** をサポートする。
5. **Playwright Sharding 対応**
   - `playwright test --shard=x/y` による複数マシン・複数コンテナ並列実行に対応する。
   - 各 Shard から軽量な圧縮中間アーティファクト（`.cov.gz`）を出力し、後続ジョブの `merge` コマンドで全 Shard の結果を欠損なく高速統合する。
6. **出力レポート形式**
   - **静的 HTML レポート**: 全体・Workspace パッケージ別・Playwright Project 別・ファイルツリー・ソースコード行ハイライトを備えたインタラクティブ SPA。
   - **Markdown サマリー**: GitHub Actions Job Summary (`$GITHUB_STEP_SUMMARY`) や PR コメントにそのまま貼れるサマリー表。
   - **標準カバレッジフォーマット**: 外部ツール（Codecov, SonarQube, CI 閾値ゲート, IDE 拡張等）連携用の **JSON / LCOV / Cobertura**。

### 2.2 非機能要件

1. **高速性（High Performance）**
   - テスト実行中のオーバーヘッドを最小限に抑える。
   - 数百テスト規模の SourceMap 解決・レポート生成を数秒以内、Shard マージ処理を **1 秒未満〜数秒以内** で完了させる。
2. **導入容易性（Developer Experience）**
   - Playwright 側は薄い TypeScript アダプタ（Fixture + Reporter）を設定するだけで動作する。
   - Go コアバイナリは OS / CPU アーキテクチャ別のプリビルドバイナリとして npm パッケージ経由で透過的に配布・実行する。

---

## 3. システムアーキテクチャ

### 3.1 TypeScript + Go ハイブリッド構成

Playwright ランタイム上で動作する必要がある「テストフック・メタデータ付与レイヤー」のみを **TypeScript** で薄く保ち、計算量と I/O が集中する「CDP サーバー収集・V8 マージ・SourceMap デコード・ソース解析・Shard マージ・レポート生成」をすべて **Go 製シングルバイナリ (`pwcov`)** で実装する。

```mermaid
flowchart TB
    subgraph PW["Playwright Runner (Shard k/N)"]
        Fix["TS Coverage Fixture<br/>(Browser CDPSession)"]
        Rep["TS Coverage Reporter<br/>(Lifecycle & Playwright Project Info)"]
    end

    subgraph NEXT["Next.js Server (SSR / ISR / Route Handlers)"]
        NodeCDP["Main / Server Process<br/>(--inspect CDP Endpoint)"]
        NodeV8["Child / Render Workers<br/>(NODE_V8_COVERAGE JSONs)"]
    end

    subgraph GO["Go Core Engine (pwcov binary)"]
        Daemon["Collector Daemon & CDP Client<br/>(In-memory Chunk Interval Merger)"]
        SM["Parallel SourceMap & VLQ Decoder<br/>(Monorepo Path Normalizer)"]
        AST["Canonical TS/TSX Scanner<br/>(Workspace Packages & 0% Files)"]
        IR["Shard IR Writer (.cov.gz)"]
    end

    Fix -- "CSR Raw V8 Coverage<br/>+ playwrightProject" --> Daemon
    Rep -- "Test Window & Shard Config" --> Daemon
    Daemon <-- "CDP WebSocket<br/>Profiler.takePreciseCoverage" --> NodeCDP
    NodeV8 -- "Worker V8 Coverage Files<br/>(PID-deduplicated)" --> Daemon

    Daemon --> SM
    SM --> AST
    AST --> IR

    subgraph MERGE["Post-Shard Merge Step (pwcov merge)"]
        In1["shard-1.cov.gz"]
        In2["shard-2.cov.gz"]
        InN["shard-N.cov.gz"]
        Merger["Go Parallel Vector Merger"]
        OutHTML["Static HTML Report"]
        OutMD["GitHub Actions Markdown"]
        OutStd["JSON / LCOV / Cobertura"]
    end

    IR --> In1
    In1 & In2 & InN --> Merger
    Merger --> OutHTML & OutMD & OutStd
```

### 3.2 コンポーネント役割分担

| コンポーネント                              | 実装言語                               | 役割                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| :------------------------------------------ | :------------------------------------- | :--------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **`@himenon/playwright-coverage-reporter`** | TypeScript                             | ① Playwright カスタム Fixture（ブラウザ `CDPSession` による CSR V8 カバレッジ取得）<br/>② Playwright カスタム Reporter（Playwright `project` 名・Shard 情報管理、Go バイナリ実行）<br/>③ `optionalDependencies`（`@himenon/playwright-coverage-reporter-<os>-<arch>` 6 プラットフォーム）経由で Go バイナリを透過解決する `pwcov` CLI ラッパー                                                                                                             |
| **`pwcov` (Core Engine)**                   | Go（標準ライブラリのみ・ゼロ外部依存） | ① Node.js `--inspect` ポートへの RFC 6455 CDP Client 接続と `NODE_V8_COVERAGE` ファイル取り込み<br/>② ユニークチャンク単位の V8 バイト区間オンメモリマージ<br/>③ 並列 SourceMap v3 VLQ デコードおよび Monorepo / Next.js パス正規化<br/>④ Monorepo パッケージ自動検出と全ソース走査（0% 未実行ファイル検出・Canonical AST 構築）<br/>⑤ Gzip 圧縮 Shard IR（`.cov.gz`）出力と高速 Shard マージ<br/>⑥ HTML / Markdown / JSON / LCOV / Cobertura レポート生成 |
| **Report Viewer UI**                        | TypeScript (軽量 SPA / Go `embed`)     | インタラクティブな静的 HTML レポート UI（全体・パッケージ別・Playwright Project 別切替、コードハイライト）                                                                                                                                                                                                                                                                                                                                                 |

---

## 4. カバレッジ収集メカニズム（CDP Client + `NODE_V8_COVERAGE`）

### 4.1 CSR（ブラウザ側）の収集フロー

Chromium 系ブラウザに対しては Playwright の `BrowserContext.newCDPSession(page)` を利用し、テスト単位で V8 Precise Coverage を取得する。

1. **テスト開始時（自動 Fixture）**:
   - `browser.sourceMode`（既定 `'debugger'`）に応じて `Debugger.enable`（`'debugger'` 時のみ）および `Profiler.enable` を有効化する。`'fetch'` または `'disk'` 指定時は `Debugger.enable` を省略し、V8 のデバッガ有効化による実行速度低下を回避できる。
   - `Profiler.startPreciseCoverage({ callCount: true, detailed: browser.detailed ?? true })`（`detailed: false` で軽量な関数単位カバレッジも選択可能）。
   - `context.on('page', ...)` を監視し、テスト中に開かれた新規タブ・ポップアップにも自動で CDP セッションをアタッチする。
2. **テスト終了時**:
   - `Profiler.takePreciseCoverage()` で `ScriptCoverage[]` を回収。
   - 初出の `scriptId` / `url` については、`sourceMode: 'debugger'` では `Debugger.getScriptSource`、`'fetch'` では `Profiler.takePreciseCoverage` の `url` に対する Node.js 側 HTTP `fetch`（ワーカー内キャッシュ＋クロスワーカー重複排除）、`'disk'` では Go 側の `buildDir` / `staticDirs` ローカル解決を用いてスクリプト本文と `sourceMapURL` を解決し、Playwright ワーカーごとに 1 本の連続 gzip ストリーム（`csr-<tag>.worker-<pid>.jsonl.gz`）へ書き出す。
   - メタデータとして **`playwrightProject: testInfo.project.name`** と `env: "csr"` を付与する。0 スクリプト回収警告等で `testInfo.title` が省略されている場合は、`title` を渡すとテスト名を表示できる旨をプロセスあたり 1 度だけ案内する。

> [!NOTE]
> V8 Precise Coverage は Chromium の CDP 機能であるため、Firefox / WebKit の Playwright Project が設定に含まれる場合は自動スキップし、レポート上で `Non-Chromium (V8 Coverage N/A)` として明示する。モバイル表示のカバレッジ計測は Chromium のデバイスエミュレーション（例: `devices['Pixel 7']` 等）で計測可能である。

### 4.2 SSR / ISR / Server Actions（Next.js サーバー側）の収集フロー

サーバーサイド Node.js プロセスに対しては、**CDP (`--inspect`) を主軸**とし、**`NODE_V8_COVERAGE` を補完として併用**できるハイブリッド方式を採用する。

#### 1. 主軸: Go CDP Client による `--inspect` リアルタイム収集

- Next.js サーバーを `NODE_OPTIONS="--inspect=127.0.0.1:9230"` 等で起動する（複数ポート指定にも対応）。
- Go Engine 内蔵の **CDP Client** が `http://127.0.0.1:9230/json` からターゲットの `webSocketDebuggerUrl` とプロセス情報を取得し、WebSocket 常駐接続を確立する。
- 接続時に `Debugger.enable`, `Profiler.enable`, `Profiler.startPreciseCoverage({ callCount: true, detailed: true })` を開始する。
- V8 の `Profiler.takePreciseCoverage` は **前回呼び出し時からの差分（デルタ実行回数）** を返す仕様であるため、サーバーを再起動することなくテスト実行中および Teardown 時にリアルタイムで SSR / ISR カバレッジを回収できる。

#### 2. 補完: `NODE_V8_COVERAGE` ディレクトリ取り込み（マルチプロセス・ワーカー対策）

Next.js（`next start` / `next dev`）は内部で親 CLI プロセスから Render Worker 等の子プロセスを fork する構成をとることがあり、単一の `--inspect` ポートだけでは別プロセスで処理された SSR / ISR や短命ワーカーのカバレッジを取りこぼすケースがある。

- `NODE_V8_COVERAGE=.pwcov/v8-server` を併用設定可能にする。
- Shard 終了時（サーバー停止または `v8.takeCoverage()` フラッシュ後）に、Go Engine が当該ディレクトリ内の `coverage-<pid>-<timestamp>-<seq>.json` を並列パースして取り込む。`tsx` 等のランタイム変換コード向けに出力される `source-map-cache`（`data` / `lineLengths`）も読み込む。
- **重複加算防止（PID Deduplication）**: CDP `--inspect`（`pwcov collect-cdp` が `onBegin`〜`onEnd` で常駐接続し `StartPreciseCoverage` / `TakePreciseCoverage` を実行）で 1 件以上のスクリプトを回収できた対象プロセスの PID のみを `NODE_V8_COVERAGE` 取り込みから自動除外する。

### 4.3 2 軸の「プロジェクト」帰属ルール

#### (A) Workspace Project（Monorepo パッケージ単位）への帰属

ソースファイルの正規化パス（Monorepo ルート相対パス）から一意・決定論的に帰属させる。

- **自動検出**: `pnpm-workspace.yaml`、ルート `package.json` の `workspaces`、またはサブディレクトリ内の `package.json` を走査し、`{ id: "@acme/web", pathPrefix: "apps/web/" }` のような最長一致プレフィックスマップを構築する（設定ファイルでの手動定義・上書きも可）。
- CSR / SSR のどちらで実行されたコードであっても、SourceMap 逆引き後の元ファイルが `packages/ui/src/Button.tsx` であれば自動的に `@acme/ui` パッケージのスコアに計上される。

#### (B) Playwright Project（`Desktop Chrome`, `Mobile Chrome` 等）への帰属

- **CSR カバレッジ**: 各テストが固有の `testInfo.project.name` を持つため 100% 厳密に該当 Playwright Project に帰属する。
- **SSR / ISR カバレッジ**: サーバープロセス共有形態に応じて以下の帰属モードを選択可能にする。
  1. **`active-window`（デフォルト）**: Go Daemon が実行中テストの `playwrightProject` を追跡。単一 Project 実行区間の CDP デルタはその Project に帰属し、複数 Project が同時並行で同一サーバーを叩いた区間および `NODE_V8_COVERAGE` ワーカー出力はアクティブ Project（または共有サーバーバケット）へ帰属させ、`All Playwright Projects` 統合ビューで完全合算する。
  2. **`isolated`（厳密分離）**: CI で Project ごと（または Shard × Project ごと）にサーバーを分離起動している場合、CDP・`NODE_V8_COVERAGE` ともに 100% 該当 Playwright Project へ厳密帰属させる。
  3. **`server-bucket`**: CSR は各 Playwright Project に分離し、SSR/ISR は `[Server (SSR/ISR)]` 枠として独立表示した上で全体スコアで合算する。

---

## 5. 高速化・データ処理パイプライン設計（Go Core Engine）

### 5.1 ユニークチャンク単位の事前バイト区間マージ（`O(N_tests)` → `O(N_chunks)`）

大規模 E2E スイートで最も重い処理は「数 MB のバンドル JS に対する SourceMap VLQ デコードとオフセット探索」である。500 テストが同じ `_next/static/chunks/main.js` をロードした際、500 回 SourceMap を解決するのは無駄が大きい。

Go Engine では **SourceMap 解決の前段** で、スクリプト識別子 `(NormalizedURL, ContentHash)` ごとに V8 の `functions[].ranges[]`（`[startOffset, endOffset)`）をオンメモリの区間配列へ統合する。

- 各バイト区間には単一カウンタではなく **`Counts map[PlaywrightProjectID]EnvCount`（`EnvCount = { CSR uint64, SSR uint64 }`）** のベクタを持たせる。
- これにより、テスト数や Playwright Project 数がいくつあっても、**各ユニークバンドルチャンクに対する SourceMap デコードは Shard あたりたった 1 回** で完了する。

### 5.2 Canonical Source AST マッピング（SSR/CSR 分岐非対称性の吸収と 0% ファイル検出）

Next.js では同一の `.tsx` ファイルが SSR 用と CSR 用で別々にバンドルされ、SWC/Webpack によって片方のバンドルから特定の分岐（`typeof window === 'undefined'` 等）が除去（Dead Code Elimination）されることがある。また、一度も import されなかったファイルは V8 カバレッジデータ自体に現れない。

これを正確に計測するため、Go Engine は元のソースファイルを基準とした **Canonical Source Grid** を構築する。

1. **Monorepo 対象ソースの並列スキャン**:
   - 各 Workspace Project（例: `apps/web/src/**`, `packages/ui/src/**`）配下の `.ts`, `.tsx`, `.js`, `.jsx` を Go の Goroutine ワーカープールで高速走査する。
2. **実行可能要素（Lines / Functions / Branches）の抽出**:
   - Go ネイティブの軽量 TS/JS レキサー・AST スキャナにより、型定義（`interface`, `type`）・コメント・空行を除いた **実行可能行（Lines）**、**関数境界（Functions）**、**分岐構造（Branches: `if/else`, `?:`, `switch`, `&&`, `||`, `??`）** の座標を抽出する。
   - 一度も実行されなかったファイルも、この時点で `0 / N`（0% カバレッジ）として該当 Workspace Project の母集団へ登録される。
3. **SourceMap 解決座標の投影（UTF-16・スパン重なり・V8 関数直接投影）**:
   - CSR チャンクおよび SSR チャンクから逆引きされたマッピングスパン `[mStart, mEnd)` と V8 区間の重なり（長さ 1 以上・終端記号マッピングガード付き）を Canonical Source Grid に投影してカウントを加算する。これにより SSR 専用分岐と CSR 専用分岐が 1 ファイル上で正確に統合され、未実行分岐の隣接汚染を防ぐ。
   - 関数カバレッジは V8 の `FunctionCoverage`（`ranges[0]`）を直接 SourceMap 逆引きして投影する。さらに単独の関数・メソッド宣言行（`DeclLine`）には当該関数の実行回数ベクタを適用するため、モジュール初期化スコープ（`export` や `esbuild` / `tsx` の `__name(fn, "fn")` ヘルパー等）の実行によって未呼び出し関数の宣言行が誤って実行済み（`DA:line,1`）になることはない。

### 5.3 Next.js & Monorepo 対応 SourceMap パス正規化

Next.js（Webpack / Turbopack）が出力する SourceMap 内の `sources` パスを、**Monorepo ルートからの相対 POSIX パス**（例: `apps/web/src/app/page.tsx`, `packages/ui/src/Button.tsx`）へ正規化する。

- `webpack://_N_E/./src/...` / `webpack://<pkg>/../../packages/ui/...` → ワークスペース基準でパス解決して正規化
- `turbopack:///[project]/packages/ui/...` → `packages/ui/...`
- `?xxxx`（Webpack ローダークエリ）の除去、`node_modules/`・`webpack/runtime/`・`.next/` 内部生成コード・およびプラグイン自身のランタイムファイル（`@himenon/playwright-coverage-reporter` の `bin/register.cjs` / `bin/pwcov.mjs` / `dist/*`、`node_modules/` 外のワークスペース解決時を含む）の取り込み・`unmapped` 集計からの自動除外
- ブラウザへ `.map` ファイルを公開配信しない設定でも、URL `/_next/static/...` や `staticDirs` マッピングをローカルディスクの `.map` へ直接マッピングして高速読込する。
- SourceMap の解決優先順位は **ローカルディスク `.map` → HTTP 経由で取得した `SourceMapRaw`（`buildDir` / `staticDirs` から `mapDir` を復元し、解決不能な相対パスは走査済み `ir.Files` に対してサフィックス照合）→ インライン `data:` URI** とする。
- `NODE_V8_COVERAGE` の `source-map-cache` が `lineLengths` を提供する場合（`tsx` / `esbuild-register` 等のランタイムトランスパイル）は、ディスク上の元 `.ts` ファイルではなく `lineLengths` から `OffsetIndex` を構築し、バンドラ合成ヘルパー関数（`__name` 等）は関数母数から除外する。
- 分岐（三項演算子 `? :`・論理演算子 `||` / `&&` / `??`）の列範囲は式前後の空白・区切り記号を除いた半開区間 `[StartCol, EndCol)` として扱い、未実行分岐直後の空白トークンによる誤加算を防ぐ。
- ブラウザ側 CSR ストリームは Playwright ワーカープロセスごとに 1 本の連続 gzip ストリーム（`csr-<tag>.worker-<pid>.jsonl.gz`、レコード間で LZ77 辞書を共有しつつ各レコード flush 時点で有効な RFC 1952 フッタを維持）として書き出して大規模 Shard のディスク消費を抑える。`pwcov finalize` の `--csr-stream` は繰り返し指定と `.worker-*` ファイルの自動展開に対応し、`IngestStreamFile` は単一・連結両方の gzip / 非圧縮 `.jsonl` を自動判別して読み込む。
- 複数サーバープロセス（例: Next.js + `tsx` API サーバー）に対応するため、`server` オプションは単体または配列（`ServerCoverageOptions | ServerCoverageOptions[]`）を受け取り、CLI では `--v8-dir`（`label=dir` 形式対応）・`--build-dir`・`--ssr-stream`・`--skip-pid-file` を繰り返し指定できる。
- `NODE_V8_COVERAGE` の安全な書き出し補助として `@himenon/playwright-coverage-reporter/register`（`SIGTERM`/`SIGINT`/`SIGHUP`/`SIGUSR2` 時に他リスナーが無ければ `process.exit(0)` を1回だけ呼ぶ preload）を提供する。`PWCOV_REGISTER_FORCE_EXIT=1` 設定時は他リスナー（`tsx --inspect` やアプリ側ハンドラ等）の有無にかかわらず最初のシグナルで先頭リスナー（`prependListener`）として `process.exit(0)` を呼びカバレッジ書き出しを優先する。また `PWCOV_REGISTER_DEBUG=1` 設定時は読み込み時・シグナル受信時（シグナル名、リスナー件数、`process.exit(0)` 呼び出しまたは他リスナーへの委譲）・終了時（終了コード）を標準エラーへ 1 行ずつ出力する。
- `pwcov finalize` / `pwcov merge` は `files=X (hit=Y)` や全体カバレッジ率を標準エラーへ出力し、`--verbose` 時は `unmapped` の理由別内訳と上位 URL を出力する。また `playwright test --list` など実行テスト数が 0 件の場合は `finalize` をスキップする。

---

## 6. Playwright Sharding 対応設計

### 6.1 事前正規化済み軽量アーティファクト（`.cov.gz`）

Playwright の `--shard=x/y` では各 Shard が別々の CI コンテナで実行される。Raw V8 JSON と `.next` ビルド一式（数百 MB）をアーティファクト転送するのを避けるため、**各 Shard 終了時に Go Engine が SourceMap 解決まで済ませた正規化中間ファイル `shard-x-of-y.cov.gz`（Gzip 圧縮 JSON、外部依存ゼロ）を出力する**。

- **アーティファクト容量**: 数百 KB 〜 数 MB 程度（従来の Raw V8 + SourceMap 転送比で 1/50 以下）。
- **超高速 Merge**: 後続の `pwcov merge` ジョブでは `.next/` ビルド成果物が不要。リポジトリのソースコードと各 Shard の `.cov.gz` を読み込み、ファイル・行・関数・分岐ごとのカウントベクタを加算するだけで **1 秒以内** に全レポートを生成する。

### 6.2 CI Sharding パイプラインフロー

```mermaid
sequenceDiagram
    participant Matrix as CI Shard Job (1..N)
    participant PW as Playwright (--shard=k/N)
    participant Next as Next.js (--inspect + NODE_V8_COVERAGE)
    participant Go as pwcov (Shard Finalizer)
    participant MergeJob as CI Merge Job (pwcov merge)

    par Shard 1..N Parallel Execution
        Matrix->>Next: Launch Next.js Server
        Matrix->>PW: Run Playwright Tests (Projects: Desktop, Mobile...)
        PW->>Go: Stream CSR V8 Coverage per Test
        Go->>Next: Collect SSR Deltas via CDP (--inspect)
        Matrix->>Next: Stop Server (Flush NODE_V8_COVERAGE workers)
        Go->>Next: Ingest child worker V8 files (PID-deduped)
        Go->>Matrix: Resolve SourceMaps & Write shard-k-of-N.cov.gz
    end

    Matrix->>MergeJob: Upload shard-*.cov.gz artifacts
    MergeJob->>MergeJob: Vector-sum all shards + Scan Monorepo 0% files
    MergeJob->>MergeJob: Generate HTML, Markdown Summary, JSON, LCOV, Cobertura
```

---

## 7. データモデル仕様

### 7.1 Normalized Coverage IR（論理スキーマ）

Shard 間マージおよびレポート生成の共通基盤となる中間データ構造。すべてのカウントは `PlaywrightProject` × `Env(csr|ssr)` のマップとして保持され、単純加算に対して可換・結合的である。

```json
{
  "schemaVersion": 1,
  "monorepoRoot": "/workspace",
  "gitCommit": "a1b2c3d",
  "shard": { "index": 1, "total": 4 },
  "workspaceProjects": [
    { "id": "@acme/web", "name": "@acme/web", "root": "apps/web" },
    { "id": "@acme/ui", "name": "@acme/ui", "root": "packages/ui" }
  ],
  "playwrightProjects": ["Desktop Chrome", "Mobile Chrome"],
  "files": {
    "packages/ui/src/Button.tsx": {
      "workspaceProject": "@acme/ui",
      "sourceHash": "sha256:8f14e45f...",
      "lines": {
        "10": {
          "Desktop Chrome": { "csr": 12, "ssr": 4 },
          "Mobile Chrome": { "csr": 8, "ssr": 4 }
        },
        "24": {
          "Desktop Chrome": { "csr": 0, "ssr": 0 },
          "Mobile Chrome": { "csr": 3, "ssr": 0 }
        }
      },
      "functions": [
        {
          "name": "Button",
          "startLine": 8,
          "startCol": 0,
          "endLine": 30,
          "endCol": 1,
          "counts": {
            "Desktop Chrome": { "csr": 12, "ssr": 4 },
            "Mobile Chrome": { "csr": 8, "ssr": 4 }
          }
        }
      ],
      "branches": [
        {
          "id": 0,
          "arm": 0,
          "startLine": 23,
          "startCol": 6,
          "endLine": 25,
          "endCol": 7,
          "counts": {
            "Desktop Chrome": { "csr": 0, "ssr": 0 },
            "Mobile Chrome": { "csr": 3, "ssr": 0 }
          }
        }
      ]
    }
  }
}
```

### 7.2 スコア集計式

任意の **Workspace Project フィルタ** $W$（全体、または `@acme/web`, `@acme/ui` 等）、**Playwright Project フィルタ** $P$（全 Project 合算、または `Desktop Chrome` 単体等）、**実行環境フィルタ** $E \subseteq \{\text{csr}, \text{ssr}\}$ に対するメトリクス $M \in \{\text{Lines}, \text{Functions}, \text{Branches}\}$ のスコアは次式で算出される。

$$
\text{Coverage}_{M}(W, P, E) = \frac{\left|\left\{ i \in \text{Items}_{M}(W) \;\middle|\; \sum_{p \in P} \sum_{e \in E} \text{count}(i, p, e) > 0 \right\}\right|}{\left|\text{Items}_{M}(W)\right|} \times 100
$$

- $\text{Items}_{M}(W)$ には、対象 Workspace Project 内の未ロード（0%）ファイルの全要素が含まれる。

---

## 8. 可視化・レポート出力仕様

### 8.1 静的 HTML レポート（インタラクティブ SPA / `packages/report-ui`）

ローカル（`file://`）でも GitHub Pages 等の静的ホスティングでもそのまま開ける高速静的 SPA（Vite + React + TypeScript で IIFE バンドル＋`crossorigin` 除去済みの `index.html` として事前ビルドし、Go バイナリへ `//go:embed` で同梱。UI 事前確認用の Storybook v11 も `packages/report-ui` に同梱）を出力する。レポートデータは `coverage-data.json`（HTTP `fetch` 用）および `coverage-data.js`（`file://` フォールバック用）として分離出力する。

0. **URL 同期（Hash ルーティング）**:
   - ルート（`#/`）、ディレクトリフォーカス（`#/dir/<path>`）、ファイル詳細（`#/file/<path>`）、フィルタ（`pw`, `env`, `q`, `cov`, `sort`）、および選択行（`line=<N>`）をすべて URL ハッシュ＆クエリパラメータに双方向同期し、ページリロード・ブラウザ戻る/進む・URL 共有で完全に状態を復元できる。

1. **トップバー & パンくず & サマリーカード**
   - **Overall / Scoped Score カード**: 選択中ディレクトリ（または全体）の `Lines` / `Branches` / `Functions` / `Files` スコア（%・`covered / total`・ステータスカラー）。
   - **Playwright Project フィルタ**: 複数 Project がある場合のみ表示（`All Playwright Projects` / `Desktop Chrome` / `Mobile Chrome` ...）。
   - **Runtime フィルタ**: `All (CSR + SSR)` / `CSR Only` / `SSR Only`。
   - **パンくずナビゲーション**: `All Files / apps / web / src / ...` で上位フォルダへ即移動可能。
2. **VS Code 風ファイルツリーサイドバー & クイックファイル検索 (`⌘P` / `Ctrl+P`)**
   - 左サイドバーに折りたたみ可能なディレクトリツリー（単一子フォルダのコンパクト表示対応）を表示し、各ディレクトリノードおよびファイルノードに集計済み Lines カバレッジスコアを色分け表示する。
   - ディレクトリノードまたはファイルノードをクリックすると選択中ノードがハイライトされ、右ペインがそのディレクトリ配下のサマリー＋ファイル一覧、またはファイル詳細（コードビュー）へ切り替わる。
   - サイドバー上で **部分一致検索（スペース区切り）**、**カバレッジ帯フィルタ（`All` / `0%` / `<50%` / `<80%`）**、**ソート切替（`A-Z` / `%↑` 低カバレッジ順）**、**全展開 / 全折りたたみ** を提供。
   - 任意の画面から `Cmd+P` / `Ctrl+P`（またはヘッダーの `Go to file... ⌘P` ボタン）でクイックファイル検索モーダルを開き、部分一致・キーボード操作（`↑↓` / `Enter` / `Esc`）で目的ファイルへ即座に遷移できる。
3. **ファイル詳細・ソースコード行ハイライトビュー**
   - 行ガターに実行回数（`16x`）、実行環境バッジ（`CSR` / `SSR` / `CSR+SSR`）、ホバー時の Playwright Project 別内訳（`Desktop Chrome: 12x, Mobile Chrome: 4x`）を表示。
   - 未実行行（赤）、部分通過分岐（黄：未通過側の条件式範囲に下線マーカー）、未実行関数を明示。

### 8.2 GitHub Actions Job Summary / PR コメント用 Markdown (`coverage-summary.md`)

PR レビューや CI サマリー画面で一目で状況を把握できる Markdown を自動出力する。

- **Overall Summary 表**（`Lines`, `Branches`, `Functions` の % と `covered / total`）
- **By Workspace Package 表**（`@acme/web`, `@acme/ui` 等ごとのスコア）
- **By Playwright Project 表**（`Desktop Chrome`, `Mobile Chrome` 等ごとのスコア）
- **Low Coverage / Untouched Files 折りたたみリスト**（オプションで `git diff` 対象の Changed Files のみ抽出表示する `--diff-base` オプションも提供）

### 8.3 外部連携用標準フォーマット

- **JSON (`coverage-summary.json`, `coverage-final.json`)**: 全体・パッケージ別・Playwright Project 別・ファイル別の機械可読スコアデータ。
- **LCOV (`lcov.info`)**: IDE カバレッジガター表示（Coverage Gutters 等）、Codecov、Coveralls 連携用（オプションでパッケージ別・Playwright Project 別 LCOV 分割出力にも対応）。
- **Cobertura (`cobertura-coverage.xml`)**: SonarQube、GitLab MR カバレッジ表示、Azure DevOps 等との連携用。

---

## 9. 設定・CLI インターフェース設計

### 9.1 `playwright.config.ts` 設定イメージ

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
      // Monorepo ルートおよびパッケージ検出（省略時は pnpm-workspace.yaml / workspaces から自動検出）
      rootDir: '../..',
      workspaceProjects: [
        { name: '@acme/web', root: 'apps/web', include: ['src/**/*.{ts,tsx}'] },
        { name: '@acme/ui', root: 'packages/ui', include: ['src/**/*.{ts,tsx}'] },
      ],
      exclude: ['**/*.test.{ts,tsx}', '**/*.stories.tsx', '**/*.d.ts'],

      // Next.js SSR / ISR カバレッジ設定（CDP + NODE_V8_COVERAGE 併用）
      server: {
        cdp: { host: '127.0.0.1', port: 9230 },
        v8CoverageDir: '.pwcov/v8-server', // 子ワーカープロセス補完用
        buildDir: 'apps/web/.next',
      },

      outputDir: './coverage',
      reports: ['html', 'markdown', 'json', 'lcov', 'cobertura'],
    }),
  ],
  webServer: {
    command:
      'NODE_V8_COVERAGE=.pwcov/v8-server NODE_OPTIONS="--inspect=127.0.0.1:9230" pnpm --filter @acme/web start',
    url: 'http://localhost:3000',
    reuseExistingServer: !process.env.CI,
  },
});
```

### 9.2 テストファイル側の利用方法

Playwright 標準の `test` を `@himenon/playwright-coverage-reporter/test` に置き換える（または既存カスタム Fixture に `coverageFixture` を合成する）だけで動作する。

```ts
import { test, expect } from '@himenon/playwright-coverage-reporter/test';

test('商品一覧のSSR表示とフィルタ操作(CSR)', async ({ page }) => {
  await page.goto('/products');
  await page.getByRole('button', { name: '在庫ありのみ' }).click();
  await expect(page.getByTestId('product-card').first()).toBeVisible();
});
```

### 9.3 CLI コマンド体系（Sharding マージ等）

```bash
# Shard ごとのテスト実行（Reporter が自動で .pwcov/shards/shard-1-of-4.cov.gz を出力）
npx playwright test --shard=1/4

# 全 Shard 完了後のマージ・全形式レポート一括生成（Go バイナリが高速実行）
pwcov merge \
  --inputs "./all-shard-artifacts/*.cov.gz" \
  --root "../.." \
  --output-dir "./coverage-report" \
  --reports "html,markdown,json,lcov,cobertura" \
  --github-summary
```

---

## 10. リポジトリ構成案と実装ロードマップ

### 10.1 ディレクトリ構成案

```text
playwright-coverage-reporter/
├── SPEC.md
├── AGENTS.md
├── mise.toml                  # Go / Node.js / pnpm バージョン管理
├── package.json               # pnpm ワークスペースルート (oxlint --type-aware --type-check / oxfmt / lefthook)
├── pnpm-workspace.yaml        # packages/* 管理 + 3 日間クールダウン (minimumReleaseAge: 4320)
├── lefthook.yml               # pre-commit で oxlint --fix / oxfmt を並列適用
├── .oxlintrc.json             # Oxlint 設定
├── .oxfmtrc.json              # Oxfmt 設定
├── release-please-config.json # release-please 設定 (Conventional Commits -> SemVer / CHANGELOG / package.json 同期)
├── .release-please-manifest.json # release-please 現在のリリースバージョン管理
├── version.txt                # release-please (simple) 連動バージョンファイル
├── .github/workflows/
│   ├── ci.yml                 # mise + pnpm (oxlint --type-check / oxfmt / build / test)、Go vet/test -race、6 プラットフォームビルド、Next.js E2E カバレッジレポートの GitHub Pages デプロイ
│   └── release.yml            # main push で release-please PR 自動更新、Merge 時の自動タグ / 手動 v* タグ / workflow_dispatch で @himenon 7 パッケージを pnpm publish + GitHub Release 添付
├── scripts/
│   ├── build-npm-packages.sh  # 6 プラットフォーム (darwin/linux/win32 × arm64/x64) Go バイナリ npm パッケージ生成
│   └── clean.mjs              # ビルド成果物・カバレッジ出力・Go embed 一時アセット一括削除 (`pnpm run clean`)
└── packages/
    ├── pwcov/                 # Go コアエンジン (go.mod, ゼロ外部依存・Go 標準ライブラリのみ)
    │   ├── go.mod
    │   ├── cmd/
    │   │   └── pwcov/         # Go CLI 本体 (finalize / merge / version)
    │   └── internal/
    │       ├── model/         # CoverageIR, FileCoverage, ProjectCounts, EnvCount, スコア算出
    │       ├── cdp/           # Node --inspect 用 Pure-Go RFC 6455 CDP WebSocket クライアント
    │       ├── v8ingest/      # CSR JSONL ストリーム受信・NODE_V8_COVERAGE 読込 & PID 重複排除
    │       ├── merger/        # ユニークチャンク単位のネストバイト区間マージ (Project × Env ベクタ)
    │       ├── sourcemap/     # 並列 VLQ SourceMap v3 デコーダ & Next.js / Monorepo パス正規化
    │       ├── workspace/     # Monorepo パッケージ自動検出 (pnpm-workspace.yaml / package.json)
    │       ├── astgrid/       # TS/TSX/JS 高速スキャナ (Lines / Functions / Branches & 0% ファイル抽出)
    │       ├── shard/         # Gzip 圧縮 IR (.cov.gz) 読み書き & 可換・結合的 Shard マージ
    │       └── report/        # 静的インタラクティブ HTML (go:embed) / Markdown / JSON / LCOV / Cobertura 生成
    ├── report-ui/             # @himenon/report-ui (Vite + React + TypeScript 静的レポート SPA、Hash URL 同期)
    └── playwright/            # @himenon/playwright-coverage-reporter (薄い TS Fixture, Reporter, bin/pwcov.mjs)
└── examples/
    ├── sample-app/            # pnpm workspace:* エイリアス経由の軽量 Playwright + Sharding 動作確認用サンプル
    └── nextjs-app/            # Next.js 16 (Turbopack, Cache Components, "use cache"/"use client"/"use server", PPR, Route Handler) 検証用サンプル
```

### 10.2 実装ロードマップ

1. **Phase 1: Go コアエンジン & CSR カバレッジ + 2 軸 Project 集計基盤**
   - Monorepo パッケージ検出、TS/TSX スキャナ（`Lines` / `Functions` / `Branches` 抽出・0% ファイル登録）、並列 SourceMap デコーダ、ユニークチャンクマージャーの Go 実装。
   - `@pwcov/playwright` の Fixture / Reporter 実装と JSON / Markdown / LCOV / Cobertura 出力。
2. **Phase 2: Next.js SSR / ISR 対応（CDP Client + `NODE_V8_COVERAGE` 併用）**
   - Go CDP Client（`--inspect` 接続・`takePreciseCoverage` デルタ収集）と `NODE_V8_COVERAGE` 補完取り込み（PID 重複排除付き）の実装。
   - Next.js Monorepo サンプル（`apps/web` + `packages/ui`）での SSR / ISR / CSR 混在 E2E 検証。
3. **Phase 3: Playwright Sharding 対応（`.cov.zst` IR & `pwcov merge`）**
   - Zstd 圧縮 Shard IR のシリアライズと `pwcov merge` コマンドの実装・並列 Shard 統合テスト。
4. **Phase 4: インタラクティブ静的 HTML レポート UI の実装**
   - 全体・Monorepo パッケージ別・Playwright Project 別マトリクス・CSR/SSR 切替・コード行/分岐ハイライトを備えた Viewer UI の構築と Go バイナリへの `embed`。
