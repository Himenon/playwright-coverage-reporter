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
7. **カバレッジマップ（テストケースと実装場所の対応の保存と問い合わせ）**
   - `perTest` を有効にした計測では、テストケースごとに「実行した関数」「開いた画面（ルートのパターン）」「呼んだ API（メソッドとパスのパターン）」「実行の結果」を `.cov.gz` に記録する。
   - `pwcov db build` が `.cov.gz` から SQLite の 1 ファイル（カバレッジマップ）を作り、`pwcov query covers / test / symbol` と読み取り専用の SQL（`pwcov db query`）で問い合わせる。詳細は [11. カバレッジマップ](#11-カバレッジマップ) を参照。
   - `perTest` を有効にしない計測では、`.cov.gz` と各レポートの内容は `perTest` 導入前と同じである。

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

| コンポーネント                              | 実装言語                                                                                 | 役割                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                       |
| :------------------------------------------ | :--------------------------------------------------------------------------------------- | :------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| **`@himenon/playwright-coverage-reporter`** | TypeScript                                                                               | ① Playwright カスタム Fixture（ブラウザ `CDPSession` による CSR V8 カバレッジ取得）<br/>② Playwright カスタム Reporter（Playwright `project` 名・Shard 情報管理、Go バイナリ実行）<br/>③ `optionalDependencies`（`@himenon/playwright-coverage-reporter-<os>-<arch>` 6 プラットフォーム）経由で Go バイナリを透過解決する `pwcov` CLI ラッパー<br/>④ `perTest` 有効時のみ: テストケースの識別情報（spec の位置・タイトルの階層・タグ・注釈）、メインフレームの遷移先のパス、fetch / XHR のメソッドとパス、テストケースの最終の結果を Go へ渡す<br/>⑤ 複数のテストケースが共有する Page の記録を、テストケースごとに区切って Go へ渡す（`handle.mark` / `trackSharedPage`） |
| **`pwcov` (Core Engine)**                   | Go（外部依存は SQLite ドライバ `modernc.org/sqlite` とその間接依存のみ。cgo は使わない） | ① Node.js `--inspect` ポートへの RFC 6455 CDP Client 接続と `NODE_V8_COVERAGE` ファイル取り込み<br/>② ユニークチャンク単位の V8 バイト区間オンメモリマージ<br/>③ 並列 SourceMap v3 VLQ デコードおよび Monorepo / Next.js パス正規化<br/>④ Monorepo パッケージ自動検出と全ソース走査（0% 未実行ファイル検出・Canonical AST 構築）<br/>⑤ Gzip 圧縮 Shard IR（`.cov.gz`）出力と高速 Shard マージ<br/>⑥ HTML / Markdown / JSON / LCOV / Cobertura レポート生成<br/>⑦ カバレッジマップ（SQLite）の作成と問い合わせ（`pwcov db ...` / `pwcov query ...`）                                                                                                                        |
| **Report Viewer UI**                        | TypeScript (軽量 SPA / Go `embed`)                                                       | インタラクティブな静的 HTML レポート UI（全体・パッケージ別・Playwright Project 別切替、コードハイライト）                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                                 |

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
   - 関数は、引数の括弧・戻り値の型・`=>` / 本体の `{` を行をまたいで追い、次の 3 点を記録する。宣言の頭の範囲（1 行目から `=>` / 本体の `{` がある行まで）、本体の終わりの行（ブロックの閉じの `}`、または式の本体の終わり）、宣言行かどうか（`DeclLine`）。対象は `const 名前 = (` / `const 名前 =` の次の行から始まる関数、`function`、メソッド、呼び出しの引数やプロパティに書いた矢印関数で、引数が複数行にまたがる宣言を含む。
   - 走査器が panic したファイルがあっても、走査はほかのファイルを走査し終えてから失敗する。失敗の説明には、panic したすべてのファイルのパス（パスの順）、panic の内容、panic した走査器の関数と行を載せる。`finalize`・`merge`・`db build` はこの失敗で止まる。ファイルを黙って母集団から外すと、スコアが気づかれずに変わるためである。`merge` では、`--root` をたどれないことによる走査の失敗は従来どおり 0% のファイルを補わずに続け、走査器の panic だけを失敗にする。
   - 宣言の頭の 2 行目以降（引数名と型注釈だけの行、`): 型 => {` の行）は実行可能行に数えない。バンドラーの出力ではこれらの行に対応する生成コードの位置がなく、実行回数が入らないためである。ただし、既定値を持つ引数の行（`limit = 10,`）と、頭の最後の行に本体のコードがある行（`}) => value + 1`）は実行可能行に残す。
3. **SourceMap 解決座標の投影（UTF-16・スパン重なり・V8 関数直接投影）**:
   - CSR チャンクおよび SSR チャンクから逆引きされたマッピングスパン `[mStart, mEnd)` と V8 区間の重なり（長さ 1 以上・終端記号マッピングガード付き）を Canonical Source Grid に投影してカウントを加算する。これにより SSR 専用分岐と CSR 専用分岐が 1 ファイル上で正確に統合され、未実行分岐の隣接汚染を防ぐ。
   - 関数カバレッジは V8 の `FunctionCoverage`（`ranges[0]`）の始まりと終わりを SourceMap で元の位置へ逆引きし、走査で見つけた関数へ**位置で**対応付けて投影する。バンドラーは関数名を短縮する（`bulkAddLabels` → `l`）ため、名前は照合に使わない。特定のバンドラーの出力形式（webpack のモジュール番号など）にも依存しない。対応付ける条件は次のとおり。
     - V8 の関数の始まりが、関数の宣言の頭の範囲にある。
     - V8 の関数の終わりが同じソースファイルに対応し、関数の本体の終わりより後ろにない。
     - 本体が頭より後ろに続く関数では、V8 の関数の終わりが頭より後ろに届いている。
     - 条件を満たす関数が複数あるときは、最も内側（始まりが最も後ろ）の関数に対応付ける。
     - 終わりの位置に対応するマッピングがない V8 の関数は、始まりの位置だけで照合する。
   - 走査したファイルでは、走査で見つけた関数だけを Functions の母集団とする。どの関数にも対応しない V8 の関数は数えない。バンドラーがモジュールを包む関数（始まりが直前のモジュールの末尾に戻され、終わりが別のファイルに対応する）や、export を読み出す関数（宣言行の中で終わる）がこれに当たる。`finalize` はその件数を `[pwcov] finalize: functions not matched to the source=N (executed=M)` として出力し、走査の見落としの調査に使えるようにする。走査の対象外のファイル（`include` の外）では、従来どおり V8 の関数を開始行と名前で照合し、対応しないものを関数として加える。
   - 1 つのチャンクで同じ関数に複数の V8 の関数が対応する場合（コンパイラーが作る包む関数と元の関数など）は、実行回数の最大値を使う。同じ関数を含む別のチャンク（ページごとのコードに入った写し、SSR と CSR）の実行回数は合計する。
   - 単独の関数・メソッド宣言行（`DeclLine`）には当該関数の実行回数ベクタを適用するため、モジュール初期化スコープ（`export` や `esbuild` / `tsx` の `__name(fn, "fn")` ヘルパー等）の実行によって未呼び出し関数の宣言行が誤って実行済み（`DA:line,1`）になることはない。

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
- **バージョンの一致**: `.cov.gz` は `schemaVersion` を持つ。`pwcov merge` / `pwcov db build` は、読み込む `pwcov` と異なるバージョンの `.cov.gz` を読み込まず失敗する。関数と行の座標の規則がバージョンで異なるため、異なるバージョンの Shard を加算すると関数が二重に数えられるからである。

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
  "schemaVersion": 2,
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

### 7.1.1 テストケース単位の記録（`perTest` 有効時のみ出力する項目）

`pwcov finalize --per-test` は、7.1 の IR に次の項目を足す。`--per-test` を指定しない `finalize` はどの項目も出力しない。

```json
{
  "gitCommit": "<アプリのリポジトリのコミット>",
  "meta": {
    "createdAt": "2026-12-01T00:00:00Z",
    "toolVersion": "0.6.0",
    "testsGitCommit": "<テストのリポジトリのコミット>",
    "include": ["src/**/*.{ts,tsx}"],
    "exclude": [],
    "collection": {
      "browser.sourceMode": "debugger",
      "browser.detailed": "true",
      "server.cdp": "false",
      "server.v8CoverageDir": "false"
    }
  },
  "tests": [
    {
      "id": "9f2c1a7b3d4e5f60",
      "file": "e2e/items.spec.ts",
      "line": 8,
      "column": 3,
      "titlePath": ["商品", "詳細を表示する"],
      "project": "Desktop Chrome",
      "tags": ["@smoke"],
      "annotations": [{ "type": "requirement", "description": "REQ-101" }],
      "result": { "status": "passed", "durationMs": 1500, "retries": 0 },
      "routes": [{ "pattern": "/items/[id]", "visits": 1 }],
      "apiCalls": [{ "method": "GET", "pattern": "/api/items/[id]", "count": 2 }],
      "measured": true
    }
  ],
  "routeDefs": [
    {
      "kind": "page",
      "pattern": "/items/[id]",
      "sourceFile": "apps/web/src/app/items/[id]/page.tsx"
    }
  ],
  "files": {
    "apps/web/src/app/items/[id]/page.tsx": {
      "functions": [{ "name": "ItemPage", "startLine": 1, "counts": {}, "testHits": [[0, 2, 0]] }]
    }
  }
}
```

- **テストケースの ID**: `sha256("<spec ファイルの相対パス>::<タイトルの階層を " › " で連結>::<Playwright project 名>")` の先頭 8 バイトを 16 進で表した 16 文字。spec ファイルの相対パスの基準は Playwright の設定の `rootDir`。shard の分け方とテストケースの追加では変わらない。
- **`tests`**: ID の昇順に並べる。`measured` は、ブラウザ側のカバレッジの記録がそのテストケースに 1 件以上あるとき `true`。Reporter が書くテスト結果のファイル（`--test-results`）に載るテストケース（skipped を含む）は、カバレッジの記録がなくても `tests` に入る。`result.status` は `passed` / `failed` / `flaky` / `skipped`。
- **`testHits`**: 関数ごとの `[tests の添字, ブラウザ側の実行回数, サーバー側の実行回数]` の配列で、添字の昇順に並べる。実行回数が 0 の組は出力しない。
- **`routes` / `apiCalls`**: URL のクエリ文字列とフラグメントは TypeScript 側で捨てる。パスは `finalize` がパターンへ置き換え、ID を含むパスは IR に残さない。置き換えの規則は 11.3 を参照。
- **`routeDefs`**: `(kind, pattern)` の昇順に並べる。`kind` は `page`（画面）または `api`。
- **O(N_chunks) 原則の維持**: `merger.ChunkMerger.AddScriptForTest` が V8 の関数（`ranges[0]`）ごとにテストケースの添字と実行回数を蓄積し、`sourcemap.ProjectChunks` がチャンクあたり 1 回の SourceMap 解決で関数を元ソースへ投影するときに、蓄積した組を関数と一緒に運ぶ。テストケースごとの SourceMap 解決は行わない。
- **Shard マージ**: マージ後の `tests` は全 Shard の ID の和集合を昇順に並べたもので、各 Shard の `testHits` の添字をマージ後の添字へ振り直してから加算する。同じ ID のテストケースが複数の入力にある場合、`result.status` は `failed` > `flaky` > `passed` > `skipped` の順で強い側を採り、`durationMs` と `retries` は大きい側を採る。`meta.createdAt` は遅い側を採る。どの規則も入力の順序に依存しない。
- **レポートへの影響**: HTML レポートの `coverage-data.json` / `coverage-data.js` には `tests` / `routeDefs` / `meta` / `testHits` を含めない。`coverage-final.json` は IR をそのまま出力するため、`perTest` 有効時はこれらの項目を含む。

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

      // カバレッジマップ用のテストケース単位の記録（省略時は記録しない）
      // true、または { routes, apiRoutes, origins } を指定する
      perTest: {
        routes: ['/items/[id]'], // Next.js の app/ と pages/ は自動で読み取るため、ほかのフレームワーク向け
        apiRoutes: ['/api/items/[id]'],
        origins: ['http://localhost:4000'], // use.baseURL と違うオリジンの API サーバーも記録する場合
        minMeasuredRatio: 0.5, // ブラウザ側の記録を持つテストケースの割合がこの値を下回ると警告する（既定 0.5、0 で警告しない）
      },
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

# カバレッジマップの作成と問い合わせ（perTest を有効にして計測した .cov.gz が入力）
pwcov db build --inputs "./all-shard-artifacts/*.cov.gz" --out "./coverage-map.db"
pwcov db info  --db "./coverage-map.db"
pwcov db schema --db "./coverage-map.db"   # 表とビューの列名の一覧
pwcov query covers --db "./coverage-map.db" --route "/items/[id]" --format json
pwcov query test   --db "./coverage-map.db" --test "詳細を表示する"
pwcov query symbol --db "./coverage-map.db" --file "src/lib/items.ts" --symbol "formatPrice"
pwcov db query --db "./coverage-map.db" --sql "SELECT * FROM v_uncovered_functions" --format csv
```

`pwcov finalize` は `perTest` 用に `--per-test`、`--test-results <JSONL>`（繰り返し可）、`--tests-root <dir>`、`--route-pattern <pattern>`（繰り返し可）、`--api-pattern <pattern>`（繰り返し可）、`--meta key=value`（繰り返し可）、`--per-test-min-measured-ratio <0〜1>`（既定 0.5）を受け取る。Reporter は `perTest` 有効時にこれらを自動で渡し、Shard に分けない実行でも `.pwcov/shards/local.cov.gz` を出力する。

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
    ├── pwcov/                 # Go コアエンジン (go.mod, 外部依存は SQLite ドライバ modernc.org/sqlite のみ)
    │   ├── go.mod
    │   ├── cmd/
    │   │   └── pwcov/         # Go CLI 本体 (finalize / collect-cdp / merge / db / query / version)
    │   └── internal/
    │       ├── model/         # CoverageIR, FileCoverage, ProjectCounts, EnvCount, スコア算出, テストケース単位の記録 (TestCase / TestHit / RouteDef)
    │       ├── cdp/           # Node --inspect 用 Pure-Go RFC 6455 CDP WebSocket クライアント
    │       ├── v8ingest/      # CSR JSONL ストリーム受信・NODE_V8_COVERAGE 読込 & PID 重複排除・テストケースの識別情報とテスト結果の取り込み
    │       ├── routes/        # URL のパス → 画面 / API のパターンへの置き換え (Next.js のファイル規約の読み取り)
    │       ├── covdb/         # カバレッジマップ (SQLite) のスキーマ・作成・問い合わせ・読み取り専用 SQL
    │       ├── gitutil/       # git コマンドによるコミットの取得とコミット数の比較
    │       ├── testutil/      # Go のテストで使う検証ヘルパー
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
5. **Phase 5: カバレッジマップ**（各段階の内容は 11.8 を参照）
   - 段階 1（実装済み）: テストケース単位の記録（ブラウザ側、関数単位）、画面と API の記録、`pwcov db build` / `db info` / `db query`、`pwcov query covers` / `test` / `symbol`。
   - 段階 2 以降（未実装）: 関数の安定したキーと本体のハッシュ、`pwcov plan`、`pwcov report diff` / `delta`、アサーションの記録、`query duplicates`、`db update` / `prune` / `verify` / `pull`、行単位のビットマップ、サーバー側のテストケースへの対応付け、MCP サーバー。

---

## 11. カバレッジマップ

テストケースと実装場所の対応を SQLite の 1 ファイルに保存し、CLI と SQL で問い合わせる。`.cov.gz` は Shard の結合用の中間ファイル、カバレッジマップは保存と問い合わせ用、と役割を分ける。`pwcov merge` の出力（HTML・LCOV など）は変えない。

```
Playwright の実行（shard ごと、perTest 有効）
   └─ .cov.gz（テストケース単位の記録を含む中間ファイル）
          │  pwcov db build
          ▼
   カバレッジマップ（SQLite の 1 ファイル）
          ├─ pwcov query covers / test / symbol（JSON / Markdown / テキスト）
          └─ pwcov db query（読み取り専用の SQL）
```

### 11.1 対応付けの確度

| 確度 | 値          | 条件                                                                                                 |
| :--- | :---------- | :--------------------------------------------------------------------------------------------------- |
| 確定 | `exact`     | ブラウザ側で、テストケースの開始と終了で区切って取得した関数の実行                                   |
| 推定 | `estimated` | サーバー側で、同じ時間帯に複数のテストケースが動いていた実行（段階 5 で実装。段階 1 では出現しない） |
| 不明 | `unknown`   | 実行されたが、どのテストケースが実行したかを区別できない実行                                         |

段階 1 では、サーバー側（`collect-cdp` と `NODE_V8_COVERAGE`）の実行と、テストケースの識別情報なしで書かれたブラウザ側の記録（`titlePath` と `file` を渡さない `stopCoverage` / `mark`。フィクスチャの準備中のログインなど）は、どのテストケースにも対応付けない。複数のテストケースが共有する Page の記録をテストケースごとに区切る方法は 11.9 を参照。該当する関数は `functions.csr_hits` / `ssr_hits` に実行回数が入り、`query symbol` が `unattributed`（確度 `unknown`）として返す。

### 11.2 スキーマ（スキーマのバージョン 1）

`PRAGMA application_id` は `0x70776376`（ASCII で `pwcv`）、`PRAGMA user_version` はスキーマのバージョンを表す。バージョンが `pwcov` バイナリの読めるバージョンと違うカバレッジマップを開くと、原因と作り直しのコマンド（`pwcov db build`）を示して失敗する。

| 表                               | 主な列                                                                                                                                                                             | 用途                                                                         |
| :------------------------------- | :--------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | :--------------------------------------------------------------------------- |
| `meta`                           | `key`, `value`（`granularity` = `function`, `schema_version`）                                                                                                                     | カバレッジマップ全体の設定                                                   |
| `snapshots`                      | `id`, `app_commit`, `tests_commit`, `created_at`, `tool_version`, `include_globs`, `exclude_globs`, `collection`, `shards`, `shard_total`, `missing_shards`, `is_complete`         | 何をいつ計測したか。JSON の列は文字列で持つ                                  |
| `source_files`                   | `id`, `path`, `workspace_project`, `source_hash`, `lines_total`                                                                                                                    | 計測対象のファイルの一覧（0% のファイルを含む）                              |
| `functions`                      | `id`, `file_id`, `name`, `start_line`, `start_col`, `end_line`, `end_col`, `csr_hits`, `ssr_hits`, `test_count`, `snapshot_id`                                                     | 関数の一覧と実行回数の合計                                                   |
| `tests`                          | `id`, `stable_id`, `spec_file`, `line`, `column_no`, `title`, `title_path`（JSON）, `title_text`, `project`, `tags`（JSON）, `annotations`（JSON）, `measured`, `last_snapshot_id` | テストケースの一覧                                                           |
| `test_results`                   | `test_id`, `snapshot_id`, `status`, `duration_ms`, `retries`                                                                                                                       | 実行の結果                                                                   |
| `test_function_hits`             | `test_id`, `function_id`, `origin`（`browser` / `server`）, `hits`, `confidence`                                                                                                   | 正引き・逆引き（SQL だけで引ける粒度）                                       |
| `routes`                         | `id`, `pattern`, `source_file`                                                                                                                                                     | 画面の一覧（どのテストケースも開いていない定義済みの画面を含む）             |
| `test_routes`                    | `test_id`, `route_id`, `visits`                                                                                                                                                    | 画面からの検索                                                               |
| `api_endpoints`                  | `id`, `method`, `pattern`, `source_file`                                                                                                                                           | API の一覧。どのテストケースも呼んでいない定義済みの API は `method` = `ANY` |
| `test_api_calls`                 | `test_id`, `endpoint_id`, `calls`                                                                                                                                                  | API からの検索                                                               |
| `coverage_totals`                | `snapshot_id`, `file_id`, `lines_total`, `lines_covered`, `functions_total`, `functions_covered`, `branches_total`, `branches_covered`                                             | ファイルごとの母数と実行済みの数                                             |
| `test_search`（FTS5、`trigram`） | `title`（タイトルの階層）, `spec_file`, `tags`。`rowid` は `tests.id`                                                                                                              | キーワードでの検索                                                           |

| ビュー                  | 内容                         | 列                                                                                                                                                                                              |
| :---------------------- | :--------------------------- | :---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `v_function_tests`      | 関数 × テストケース          | `file`, `function_id`, `function_name`, `start_line`, `end_line`, `test_id`, `test_title`, `spec_file`, `spec_line`, `project`, `origin`, `hits`, `confidence`                                  |
| `v_route_tests`         | 画面 × テストケース          | `route`, `route_source_file`, `test_id`, `test_title`, `spec_file`, `spec_line`, `project`, `visits`                                                                                            |
| `v_api_tests`           | API × テストケース           | `method`, `api`, `api_source_file`, `test_id`, `test_title`, `spec_file`, `spec_line`, `project`, `calls`                                                                                       |
| `v_test_summary`        | テストケースごとの結果と件数 | `test_id`, `test_title`, `spec_file`, `spec_line`, `project`, `tags`, `measured`, `last_snapshot_id`, `status`, `duration_ms`, `retries`, `function_count`, `route_count`, `api_endpoint_count` |
| `v_uncovered_functions` | 一度も実行されていない関数   | `file`, `function_id`, `function_name`, `start_line`, `end_line`                                                                                                                                |

ビューの `test_id` は、テストケースの安定した ID（`tests.stable_id`）である。ビューの `file` は、Monorepo ルート相対のソースファイルのパス（`source_files.path`）である。

結合の例:

```sql
-- ある関数を実行するテストケース
SELECT test_title, spec_file, spec_line, hits, confidence
FROM v_function_tests
WHERE file = 'src/lib/items.ts' AND function_name = 'formatPrice'
ORDER BY hits DESC;

-- どのテストケースも開いていない画面
SELECT r.pattern, r.source_file
FROM routes r LEFT JOIN test_routes tr ON tr.route_id = r.id
WHERE tr.route_id IS NULL;
```

段階 1 のスキーマに `line_hits`（行単位のビットマップ）、`assertions`、`functions` の安定したキーと本体のハッシュ、`source_files` の種別はない。追加する段階でスキーマのバージョンを上げる。

### 11.3 画面と API のパターン

1. TypeScript 側は、メインフレームの遷移先と fetch / XHR の URL から、オリジンとパスだけを取り出す。クエリ文字列とフラグメントは捨てる。記録するオリジンは、Playwright project の `use.baseURL` のオリジンと `perTest.origins`。どちらも未設定の場合は http(s) の全オリジンを記録する。
2. `finalize` は、次の順でパスをパターンへ置き換える。
   - 定義に一致するパスは、定義のパターンにする。定義は、`perTest.routes` / `perTest.apiRoutes` と、Next.js のファイル規約（Workspace Project のルート直下または `src/` 直下の `app/**/page.*`・`app/**/route.*`・`pages/**`）から読み取る。ルートグループ `(group)`、並行ルート `@slot`、インターセプトの印 `(.)` などは URL に現れない部分として取り除く。
   - 複数の定義に一致する場合は、固定の文字列のセグメントの数が多い定義、次に `[...slug]` の数が少ない定義を優先する。
   - どの定義にも一致しないパスは、数字だけのセグメント、UUID、数字を含む 8 文字以上の 16 進文字列、数字と英字の両方を含む 20 文字以上のセグメント（英数字・`_`・`-` で構成）を `[id]` に置き換える。
3. `basePath` と i18n のロケール接頭辞は取り除かない。必要な場合は `perTest.routes` で接頭辞を含むパターンを渡す。

### 11.4 コマンド

| コマンド                                                                                                                                                                     | 内容                                                                                                                                                                                 |
| :--------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | :----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `pwcov db build --inputs "<glob>" --out <db> [--root <アプリのルート>] [--include] [--exclude] [--granularity function]`                                                     | `.cov.gz` を結合し、カバレッジマップを新しく作る。`--root` を渡すと、どの入力にもないソースファイルを 0% のファイルとして足す。出力先には一時ファイル `<db>.building` を経由して書く |
| `pwcov db info --db <db> [--format json\|text]`                                                                                                                              | スナップショット、各表の行数、ファイルの容量、スナップショットごとのテストケースの件数を表示する                                                                                     |
| `pwcov db schema --db <db> [--format json\|markdown\|text]`                                                                                                                  | 表とビューの名前と列名を、カバレッジマップ自身から読み取って表示する（全文検索用に SQLite が作る内部の表 `test_search_*` は表示しない）                                              |
| `pwcov db query --db <db> --sql "<SELECT 文>" [--format json\|csv\|table]`                                                                                                   | 読み取り専用の SQL。`SELECT` または `WITH` で始まる 1 文だけを受け付け、接続は `mode=ro` と `query_only` で開く                                                                      |
| `pwcov query covers --db <db> [--route] [--file] [--symbol] [--api] [--text] [--limit 20]`                                                                                   | 指定した画面・ファイル・関数・API・キーワードを通るテストケースの一覧。複数の条件は AND                                                                                              |
| `pwcov query test --db <db> --test "<ID・ID の先頭 4 文字以上・タイトルまたは spec パスの一部>" [--limit 5] [--function-limit 100] [--common-threshold 0.8] [--show-common]` | テストケース → 実行したファイルと関数、開いた画面、呼んだ API                                                                                                                        |
| `pwcov query symbol --db <db> [--file] [--symbol] [--limit 20] [--test-limit 50]`                                                                                            | 関数 → 実行したテストケース                                                                                                                                                          |

`query` と `db info` に共通のフラグ: `--format json|markdown|text`（`db info` は `json|text`）、`--repo <アプリのリポジトリ>`、`--max-commits-behind <N>`。

- **`--file`**: `*` または `?` を含む値は glob、`/` で終わる値はディレクトリ、ほかはパスの完全一致またはパスの末尾の一致。
- **`--symbol`**: 関数名の完全一致で 1 件以上あれば完全一致、なければ部分一致。結果の `query.symbolMatch` に `exact` / `substring` が入る。
- **`--route`**: パターンの完全一致、なければ値を実際のパスとして 11.3 の規則でパターンへ置き換える。
- **`--api`**: `"POST /api/items"` または `"/api/items"`。
- **`--text`**: 空白区切りの各語を AND で検索する。3 文字以上の語は FTS5 の `trigram` 索引、2 文字以下の語は `LIKE`。
- **`covers` の並び順**: `specificity` の降順。`specificity` は「対象の関数ごとの `1 / その関数を実行するテストケースの件数` の合計」に、「そのテストケースの画面の訪問のうち対象の画面が占める割合」と「API の呼び出しのうち対象の API が占める割合」を足した値。
- **`query test` の共通の関数の折りたたみ**: 計測済みのテストケースが 5 件以上あるとき、計測済みのテストケースの `--common-threshold` 以上の割合が実行する関数は一覧から外し、件数（`commonFolded`）だけを返す。
- **`db query` の列名の誤り**: SQL が `no such column` または `no such table` で失敗したとき、`pwcov db schema --db <db>` を案内する文を失敗の理由に足す。
- **`db build` の `--per-test-min-measured-ratio`**: `finalize` と同じ警告（11.10）を、結合後のテストケースに対して出す。

### 11.5 出力と終了コード

JSON の文書はバージョン（`schemaVersion` = 1）を持つ。`query` の文書は次の順で項目を持つ。

```json
{
  "schemaVersion": 1,
  "command": "query covers",
  "snapshot": {
    "id": 1,
    "appCommit": "...",
    "testsCommit": "...",
    "createdAt": "...",
    "toolVersion": "...",
    "granularity": "function",
    "complete": true,
    "shardTotal": 4,
    "missingShards": [],
    "include": [],
    "exclude": []
  },
  "freshness": {
    "checked": true,
    "headCommit": "...",
    "commitsBehind": 3,
    "stale": false,
    "warnings": ["..."]
  },
  "query": { "route": "/items/[id]" },
  "summary": { "tests": 1, "routes": ["/items/[id]"], "assertions": "not-recorded" },
  "total": 1,
  "limit": 20,
  "truncated": false,
  "results": []
}
```

- `snapshot` と `freshness` は `results` より前に置く。`--repo` を渡すと `freshness.checked` が `true` になり、スナップショットのコミットから `--repo` の HEAD までのコミット数（`commitsBehind`）が入る。取り込んでいない shard がある場合は `freshness.warnings` に入る。
- `total` は上限で切る前の該当件数、`truncated` は `total` が `limit` を超えたことを表す。
- `covers` の `summary.assertions` は常に `not-recorded`。段階 1 のカバレッジマップはアサーションを保存しないため、一覧のテストケースが対象を通るだけで検証していない場合を区別できない。

| 終了コード | 意味                                                                                                           |
| :--------- | :------------------------------------------------------------------------------------------------------------- |
| 0          | 結果あり                                                                                                       |
| 1          | 実行時の失敗（引数の誤り、カバレッジマップを開けない、スキーマのバージョンの不一致、`SELECT` 以外の SQL など） |
| 2          | 該当なし（出力は行う）                                                                                         |
| 3          | `--max-commits-behind` を超えた、またはコミットを比較できないため、結果を信頼できない（出力は行う）            |

### 11.6 決定論性

同じ入力から作ったカバレッジマップは、バイト単位で一致する。`db build` は、全行を固定の順序（テストケースは ID 順、ファイルはパス順、関数は開始位置順、画面と API はパターン順）で明示した ID と一緒に挿入し、最後に `VACUUM` を実行する。日時は入力の `meta.createdAt` から取り、`db build` を実行した時刻とマシンの絶対パスは保存しない。`finalize` は環境変数 `SOURCE_DATE_EPOCH` があればその時刻を `meta.createdAt` に使う。

### 11.7 保存する内容の安全性

- 保存する: アプリのファイルパス、関数名、ルートのパターン、API のメソッドとパスのパターン、テストケースの spec パス・タイトルの階層・タグ・注釈・実行の結果。
- 保存しない: ソースの本文、URL のクエリ文字列とフラグメント、パスの中の ID、リクエストとレスポンスの本文。

### 11.8 段階ごとの実装範囲

| 段階 | 内容                                                                                                                                       | 状態     |
| :--- | :----------------------------------------------------------------------------------------------------------------------------------------- | :------- |
| 1    | テストケース単位の記録（ブラウザ側、関数単位）、画面と API の記録、`db build` / `db info` / `db query`、`query covers` / `test` / `symbol` | 実装済み |
| 2    | 関数の安定したキーと本体のハッシュ、`pwcov plan`（分類 1・4・5）、`report diff` / `report delta`                                           | 未実装   |
| 3    | アサーションの記録、`query duplicates`、`db update`、`plan` の分類 2・3                                                                    | 未実装   |
| 4    | 手動検証の一覧（模擬の応答の検出、flaky、鮮度）、参照方式の `db pull` とマニフェスト                                                       | 未実装   |
| 5    | 行単位のビットマップ（`query lines`）、サーバー側の時間窓による対応付け、HTML レポートでの表示                                             | 未実装   |
| 6    | サーバー側のリクエスト単位の対応付け、MCP サーバー                                                                                         | 未実装   |

未実装のサブコマンド（`db update` / `db prune` / `db verify` / `db pull` / `query duplicates` / `query lines` / `plan` / `report`）は、未実装であることを示して終了コード 1 で終了する。

段階 1 で `freshness` が返すのはコミット数だけで、変更された関数の件数は返さない（本体のハッシュを保存する段階 2 で追加する）。

### 11.9 複数のテストケースが共有する Page

worker 単位のフィクスチャや `beforeAll` で作った 1 つの Page を複数のテストケースが使う構成では、テストケースの終了ごとに記録を区切る。

| API                                                                    | 内容                                                                                                                                                                                                 |
| :--------------------------------------------------------------------- | :--------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `handle.mark(testInfo)` / `markCoverage(handles, testInfo)`            | `Profiler.takePreciseCoverage` を呼び、前回の記録からのカバレッジ・開いた画面・呼んだ API を `testInfo` のテストケースの 1 行として書く。CDP の接続は切らず、画面と API の集計を空にして計測を続ける |
| `trackSharedPage(page)`                                                | Page の計測を始め、共有する Page として worker のプロセス内に登録する。Page が閉じられると登録を外す                                                                                                 |
| `sharedPageCoverageFixture`（`test` に組み込み済みの自動フィクスチャ） | テストケースの終了時に、登録済みの全 Page を `mark(testInfo)` する。登録済みの Page がない場合は何もしない                                                                                           |
| `markSharedPages(testInfo)`                                            | 自動フィクスチャを使わない構成で、`test.afterEach` から呼ぶ                                                                                                                                          |
| `stopCoverage` の後の `startCoverage(page)`                            | `stopCoverage` が Page と接続の対応を消すため、新しい CDP の接続で計測を始め直す                                                                                                                     |

- **カウンタの扱い**: `Profiler.takePreciseCoverage` は V8 の実行回数のカウンタを 0 に戻す。したがって `mark` が書く 1 行は、前回の記録からの差分である。
- **準備の記録**: `titlePath` と `file` を持たない値（`workerInfo` など）を `mark` に渡した行は、どのテストケースにも対応付けない。フィクスチャの準備中のログインは `await handle.mark(workerInfo)` で区切る。自動フィクスチャは、テストケースの開始時に、まだ 1 行も書いていない登録済みの Page（`beforeAll` で登録した Page）の実行を、どのテストケースにも対応付けない行として書く。worker 単位のフィクスチャの準備は自動フィクスチャの開始より後に実行されるため、`mark(workerInfo)` を呼ばない場合、準備中の実行は最初のテストケースの行に入る。
- **テストケースの間の実行**: 2 件目以降のテストケースの開始時には取得を行わない。テストケースの終了から次のテストケースの終了までの実行（`afterAll` / `beforeAll` を含む）は、次のテストケースの行に入る。
- **開始時の画面**: 前回の `mark` の後にメインフレームが遷移せず、かつ関数が 1 件以上実行された Page については、`mark` の時点で表示していた画面を「1 回開いた」として次の行に入れる。関数が 1 件も実行されなかった Page の画面は入れない。
- **2 回目以降の行の内容**: 同じ接続で 2 回目以降に書くスクリプトの行には、「実行回数が 1 以上の関数」と「実行回数が 1 以上の関数の内側にある関数」だけを入れ、該当する関数が 1 件もないスクリプトは行に入れない。スクリプトの 1 回目の行には全部の関数を入れる。スクリプトの本文とハッシュは 1 回目の行のときだけ読む。ページの遷移や再読み込みで読み込み直されたスクリプトは、V8 が新しいスクリプトとして扱い、スクリプト全体を包む関数が実行されるため、その行には全部の関数が入る。
  - 省く条件は「自分の実行回数が 0 で、外側の全部の関数の実行回数も 0」である。この条件の関数の区間は、行に残るどの区間にも含まれないため、`merger` が区間ごとに加算する値は、省かない場合（0 を加算）と一致する。
  - 実行された関数の内側にある実行回数 0 の関数は省かない。省くと `merger.FlattenScriptRanges` が内側の関数の区間に外側の関数の実行回数を割り当てるためである。
- **`perTest` を有効にしない場合**: `mark` はテストケースの項目のない行を書く。自動フィクスチャは、テストケースの開始時の取得を行わない。
- **制約**: 最後のテストケースの終了から `page.close()` までの実行は記録しない。記録する場合は、`page.close()` の前に `mark(workerInfo)` または `stopCoverage` を呼ぶ。

### 11.10 ブラウザ側の記録を持つテストケースが少ないときの警告

`finalize --per-test` と `db build` は、実行したテストケース（`skipped` を除く）のうちブラウザ側の記録を持つテストケースの割合が `--per-test-min-measured-ratio`（既定 0.5、`perTest.minMeasuredRatio` で設定、0 で警告しない）を下回ると、標準エラーへ警告を出す。警告は、件数と割合、テストケースの項目なしで書かれたブラウザ側の行の件数（`finalize` のみ。診断行の `recordsWithoutTest`）、原因の候補ごとの対処（Page を共有する構成は `trackSharedPage` または `handle.mark(testInfo)`、`titlePath` と `file` のない `stopCoverage` は `TestInfo` を渡す、Page を開かないテストケースが大半の構成はしきい値を下げる）を含む。
