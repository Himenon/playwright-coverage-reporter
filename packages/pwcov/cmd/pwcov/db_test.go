package main

import (
	"bytes"
	"compress/gzip"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/testutil"
)

type coversOutput struct {
	SchemaVersion int    `json:"schemaVersion"`
	Command       string `json:"command"`
	Snapshot      struct {
		CreatedAt     string `json:"createdAt"`
		Complete      bool   `json:"complete"`
		ShardTotal    int    `json:"shardTotal"`
		MissingShards []int  `json:"missingShards"`
	} `json:"snapshot"`
	Freshness struct {
		Checked  bool     `json:"checked"`
		Stale    bool     `json:"stale"`
		Warnings []string `json:"warnings"`
	} `json:"freshness"`
	Total   int `json:"total"`
	Results []struct {
		Test struct {
			TitlePath []string `json:"titlePath"`
			SpecFile  string   `json:"specFile"`
			Line      int      `json:"line"`
			Project   string   `json:"project"`
			Status    string   `json:"status"`
			Tags      []string `json:"tags"`
		} `json:"test"`
		Confidence  string `json:"confidence"`
		RouteVisits int    `json:"routeVisits"`
		Functions   struct {
			Count int `json:"count"`
		} `json:"functions"`
	} `json:"results"`
}

type schemaOutput struct {
	Command string `json:"command"`
	Views   []struct {
		Name    string `json:"name"`
		Columns []struct {
			Name string `json:"name"`
		} `json:"columns"`
	} `json:"views"`
}

type perTestRepo struct {
	root       string
	shard1Path string
	shard2Path string
	dbPath     string
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	var p string = filepath.Join(root, filepath.FromSlash(rel))
	testutil.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755), "ディレクトリの作成")
	testutil.NoError(t, os.WriteFile(p, []byte(content), 0o644), "ファイルの書き込み")
}

func jsonLine(t *testing.T, v any) string {
	t.Helper()
	var raw []byte
	var err error
	raw, err = json.Marshal(v)
	testutil.NoError(t, err, "JSON への変換")
	return string(raw) + "\n"
}

func readGzip(t *testing.T, path string) string {
	t.Helper()
	var f *os.File
	var err error
	f, err = os.Open(path)
	testutil.NoError(t, err, "shard の中間ファイルを開く")
	defer f.Close()
	var gz *gzip.Reader
	gz, err = gzip.NewReader(f)
	testutil.NoError(t, err, "shard の中間ファイルの展開")
	var raw []byte
	raw, err = io.ReadAll(gz)
	testutil.NoError(t, err, "shard の中間ファイルの読み込み")
	return string(raw)
}

// captureStdout はコマンドの標準出力を受け取り、終了コードを決める戻り値と一緒に返す。
func captureStdout(t *testing.T, args []string) (string, error) {
	t.Helper()
	var buf bytes.Buffer
	var original io.Writer = stdout
	stdout = &buf
	defer func() { stdout = original }()
	var err error = run(args)
	return buf.String(), err
}

func exitCodeOf(t *testing.T, err error) int {
	t.Helper()
	var exitErr *exitCodeError
	testutil.Equal(t, errors.As(err, &exitErr), true, "終了コードを指定した戻り値であること")
	return exitErr.code
}

// setupPerTestRepo は、2 つの shard に分けて計測した結果からカバレッジマップを作る。
//   - shard 1:「商品 › 詳細を表示する」が画面 /items/123 を開き、ItemPage を実行し、GET /api/items/123 を 2 回呼ぶ
//   - shard 2:「部品 › ボタンを押す」が画面 / を開き、Button を実行する。「注文 › 履歴を表示する」は skipped
func setupPerTestRepo(t *testing.T) perTestRepo {
	t.Helper()
	t.Setenv("SOURCE_DATE_EPOCH", "1700000000")
	var tmp string = t.TempDir()

	writeFile(t, tmp, "pnpm-workspace.yaml", "packages:\n  - apps/*\n  - packages/*\n")
	writeFile(t, tmp, "apps/web/package.json", `{"name":"@acme/web"}`)
	writeFile(t, tmp, "packages/ui/package.json", `{"name":"@acme/ui"}`)
	writeFile(t, tmp, "apps/web/src/app/items/[id]/page.tsx", "export function ItemPage() {\n  return 'item';\n}\n")
	writeFile(t, tmp, "apps/web/src/app/api/items/[id]/route.ts", "export function GET() {\n  return 'json';\n}\n")
	writeFile(t, tmp, "packages/ui/src/Button.tsx", "export function Button() {\n  return 'click';\n}\n")

	var mapPage string = base64.StdEncoding.EncodeToString([]byte(`{"version":3,"sources":["webpack://_N_E/./src/app/items/[id]/page.tsx"],"mappings":"AAAA;AACA"}`))
	var jsPage string = "function ItemPage(){\n  return 'item';\n}\n//# sourceMappingURL=data:application/json;base64," + mapPage
	var mapBtn string = base64.StdEncoding.EncodeToString([]byte(`{"version":3,"sources":["webpack://_N_E/../../packages/ui/src/Button.tsx"],"mappings":"AAAA;AACA"}`))
	var jsBtn string = "function Button(){\n  return 'click';\n}\n//# sourceMappingURL=data:application/json;base64," + mapBtn

	writeFile(t, tmp, ".pwcov/shard1.jsonl", jsonLine(t, map[string]any{
		"playwrightProject": "Desktop Chrome",
		"env":               "csr",
		"test": map[string]any{
			"file": "e2e/items.spec.ts", "line": 8, "column": 3,
			"titlePath": []string{"商品", "詳細を表示する"},
			"tags":      []string{"@smoke"},
		},
		"navigations": []map[string]any{{"path": "/items/123", "count": 1}},
		"requests":    []map[string]any{{"method": "get", "path": "/api/items/123", "count": 2}},
		"scripts": []map[string]any{{
			"scriptId": "1",
			"url":      "http://localhost:3000/_next/static/chunks/page.js",
			"source":   jsPage,
			"functions": []map[string]any{{
				"functionName": "ItemPage",
				"ranges":       []map[string]any{{"startOffset": 0, "endOffset": 40, "count": 2}},
			}},
		}},
	}))
	writeFile(t, tmp, ".pwcov/tests1.jsonl", jsonLine(t, map[string]any{
		"file": "e2e/items.spec.ts", "line": 8, "column": 3, "titlePath": []string{"商品", "詳細を表示する"},
		"project": "Desktop Chrome", "tags": []string{"@smoke"}, "status": "passed", "durationMs": 1500, "retries": 0,
	}))

	writeFile(t, tmp, ".pwcov/shard2.jsonl", jsonLine(t, map[string]any{
		"playwrightProject": "Desktop Chrome",
		"env":               "csr",
		"test": map[string]any{
			"file": "e2e/ui.spec.ts", "line": 4, "column": 1,
			"titlePath": []string{"部品", "ボタンを押す"},
		},
		"navigations": []map[string]any{{"path": "/", "count": 1}},
		"scripts": []map[string]any{{
			"scriptId": "2",
			"url":      "http://localhost:3000/_next/static/chunks/ui.js",
			"source":   jsBtn,
			"functions": []map[string]any{{
				"functionName": "Button",
				"ranges":       []map[string]any{{"startOffset": 0, "endOffset": 38, "count": 1}},
			}},
		}},
	}))
	writeFile(t, tmp, ".pwcov/tests2.jsonl",
		jsonLine(t, map[string]any{
			"file": "e2e/ui.spec.ts", "line": 4, "column": 1, "titlePath": []string{"部品", "ボタンを押す"},
			"project": "Desktop Chrome", "status": "flaky", "durationMs": 700, "retries": 1,
		})+jsonLine(t, map[string]any{
			"file": "e2e/orders.spec.ts", "line": 2, "column": 1, "titlePath": []string{"注文", "履歴を表示する"},
			"project": "Desktop Chrome", "status": "skipped", "durationMs": 0, "retries": 0,
		}))

	var repo perTestRepo = perTestRepo{
		root:       tmp,
		shard1Path: filepath.Join(tmp, "shards", "shard-1-of-2.cov.gz"),
		shard2Path: filepath.Join(tmp, "shards", "shard-2-of-2.cov.gz"),
		dbPath:     filepath.Join(tmp, "map", "coverage-map.db"),
	}
	testutil.NoError(t, run([]string{
		"finalize", "--root", tmp, "--app-root", "apps/web",
		"--csr-stream", filepath.Join(tmp, ".pwcov", "shard1.jsonl"),
		"--shard-index", "1", "--shard-total", "2", "--shard-out", repo.shard1Path,
		"--per-test", "--test-results", filepath.Join(tmp, ".pwcov", "tests1.jsonl"),
		"--meta", "browser.sourceMode=debugger",
	}), "shard 1 の finalize")
	testutil.NoError(t, run([]string{
		"finalize", "--root", tmp, "--app-root", "apps/web",
		"--csr-stream", filepath.Join(tmp, ".pwcov", "shard2.jsonl"),
		"--shard-index", "2", "--shard-total", "2", "--shard-out", repo.shard2Path,
		"--per-test", "--test-results", filepath.Join(tmp, ".pwcov", "tests2.jsonl"),
	}), "shard 2 の finalize")
	return repo
}

func buildMap(t *testing.T, repo perTestRepo, inputs string) {
	t.Helper()
	testutil.NoError(t, run([]string{"db", "build", "--inputs", inputs, "--out", repo.dbPath}), "カバレッジマップの作成")
}

func TestCoverageMapEndToEnd(t *testing.T) {
	var repo perTestRepo = setupPerTestRepo(t)
	buildMap(t, repo, filepath.Join(repo.root, "shards", "*.cov.gz"))

	t.Run("画面のパターンで検索すると、ID を含む URL を開いたテストケースが返る", func(t *testing.T) {
		out, err := captureStdout(t, []string{"query", "covers", "--db", repo.dbPath, "--route", "/items/[id]", "--format", "json"})
		testutil.NoError(t, err, "画面からの検索")

		var doc coversOutput
		testutil.NoError(t, json.Unmarshal([]byte(out), &doc), "検索結果の JSON の解釈")
		testutil.Equal(t, doc.Command, "query covers", "結果に含まれるコマンド名")
		testutil.Equal(t, doc.Total, 1, "該当したテストケースの件数")
		testutil.DeepEqual(t, doc.Results[0].Test.TitlePath, []string{"商品", "詳細を表示する"}, "テストケースのタイトルの階層")
		testutil.Equal(t, doc.Results[0].Test.SpecFile, "e2e/items.spec.ts", "spec ファイル")
		testutil.Equal(t, doc.Results[0].Test.Line, 8, "spec ファイルの行番号")
		testutil.Equal(t, doc.Results[0].Test.Status, "passed", "実行の結果")
		testutil.DeepEqual(t, doc.Results[0].Test.Tags, []string{"@smoke"}, "タグ")
		testutil.Equal(t, doc.Results[0].RouteVisits, 1, "画面を開いた回数")
		testutil.Equal(t, doc.Results[0].Confidence, "exact", "対応付けの確度")
		testutil.Equal(t, doc.Snapshot.CreatedAt, "2023-11-14T22:13:20Z", "入力から取った計測日時")
		testutil.Equal(t, doc.Snapshot.Complete, true, "全 shard がそろっているかどうか")
		testutil.Equal(t, doc.Freshness.Checked, false, "アプリのリポジトリと比べたかどうか")
	})

	t.Run("関数名で検索すると、別の shard で計測したテストケースが返る", func(t *testing.T) {
		out, err := captureStdout(t, []string{"query", "covers", "--db", repo.dbPath, "--file", "packages/ui/src/Button.tsx", "--symbol", "Button", "--format", "json"})
		testutil.NoError(t, err, "関数からの検索")

		var doc coversOutput
		testutil.NoError(t, json.Unmarshal([]byte(out), &doc), "検索結果の JSON の解釈")
		testutil.DeepEqual(t, doc.Results[0].Test.TitlePath, []string{"部品", "ボタンを押す"}, "テストケースのタイトルの階層")
		testutil.Equal(t, doc.Results[0].Test.Status, "flaky", "実行の結果")
		testutil.Equal(t, doc.Results[0].Functions.Count, 1, "対象のうち実行した関数の件数")
	})

	t.Run("テストケースからの正引きの文章に、開いた画面と呼んだ API のパターンが出る", func(t *testing.T) {
		out, err := captureStdout(t, []string{"query", "test", "--db", repo.dbPath, "--test", "詳細を表示する"})
		testutil.NoError(t, err, "テストケースからの正引き")
		testutil.Contains(t, out, "screen: /items/[id] visits=1 (apps/web/src/app/items/[id]/page.tsx)", "開いた画面の行")
		testutil.Contains(t, out, "api: GET /api/items/[id] calls=2", "呼んだ API の行")
		testutil.Contains(t, out, "function: apps/web/src/app/items/[id]/page.tsx#ItemPage", "実行した関数の行")
		testutil.NotContains(t, out, "/items/123", "URL に含まれていた ID")
	})

	t.Run("関数からの逆引きの Markdown に、実行したテストケースが出る", func(t *testing.T) {
		out, err := captureStdout(t, []string{"query", "symbol", "--db", repo.dbPath, "--symbol", "ItemPage", "--format", "markdown"})
		testutil.NoError(t, err, "関数からの逆引き")
		testutil.Contains(t, out, "## Function → test cases", "Markdown の見出し")
		testutil.Contains(t, out, "test: 商品 › 詳細を表示する", "実行したテストケースの行")
	})

	t.Run("どのテストケースも開いていない画面を検索すると、該当なしの終了コード 2 になる", func(t *testing.T) {
		_, err := captureStdout(t, []string{"query", "covers", "--db", repo.dbPath, "--route", "/unknown", "--format", "json"})
		testutil.Equal(t, exitCodeOf(t, err), exitNoMatch, "終了コード")
	})

	t.Run("計測からのコミット数の上限を指定したのにアプリのリポジトリを指定しないと、結果を信頼できない終了コード 3 になる", func(t *testing.T) {
		out, err := captureStdout(t, []string{"query", "covers", "--db", repo.dbPath, "--route", "/items/[id]", "--format", "json", "--max-commits-behind", "0"})
		testutil.Equal(t, exitCodeOf(t, err), exitStale, "終了コード")

		var doc coversOutput
		testutil.NoError(t, json.Unmarshal([]byte(out), &doc), "検索結果の JSON の解釈")
		testutil.Equal(t, doc.Freshness.Stale, true, "結果を信頼できないことを示す項目")
	})

	t.Run("読み取り専用の SQL で、skipped のテストケースを含む全件の結果を引ける", func(t *testing.T) {
		out, err := captureStdout(t, []string{"db", "query", "--db", repo.dbPath, "--format", "csv", "--sql", "SELECT test_title, status, measured FROM v_test_summary ORDER BY test_title"})
		testutil.NoError(t, err, "読み取り専用の SQL")
		testutil.Equal(t, out, "test_title,status,measured\n商品 › 詳細を表示する,passed,1\n注文 › 履歴を表示する,skipped,0\n部品 › ボタンを押す,flaky,1\n", "CSV の出力")
	})

	t.Run("読み取り専用の SQL に DELETE 文を渡すと、実行せずに失敗する", func(t *testing.T) {
		_, err := captureStdout(t, []string{"db", "query", "--db", repo.dbPath, "--sql", "DELETE FROM tests"})
		testutil.IsError(t, err, "DELETE 文の実行")
		testutil.Contains(t, err.Error(), "only a single SELECT statement", "失敗の理由")
	})

	t.Run("カバレッジマップの情報に、テストケースの件数と計測済みの件数が出る", func(t *testing.T) {
		out, err := captureStdout(t, []string{"db", "info", "--db", repo.dbPath})
		testutil.NoError(t, err, "カバレッジマップの情報の表示")
		testutil.Contains(t, out, "test cases: 3 (2 with browser coverage)", "テストケースの件数の行")
		testutil.Contains(t, out, "shards: total=2 missing=[] complete=true", "shard の行")
	})

	t.Run("表とビューの一覧に、ビューごとの列名が定義の順に出る", func(t *testing.T) {
		out, err := captureStdout(t, []string{"db", "schema", "--db", repo.dbPath})
		testutil.NoError(t, err, "表とビューの一覧の表示")
		testutil.Contains(t, out, "coverage map schema version: 1", "スキーマのバージョンの行")
		testutil.Contains(t, out, "  v_uncovered_functions\n    file, function_id, function_name, start_line, end_line\n", "v_uncovered_functions の列名")
		testutil.Contains(t, out, "  test_search\n    title, spec_file, tags\n", "全文検索の表の列名")
		testutil.NotContains(t, out, "test_search_data", "SQLite が全文検索用に作る内部の表")
	})

	t.Run("表とビューの一覧の JSON に、5 件のビューが名前の順に入る", func(t *testing.T) {
		out, err := captureStdout(t, []string{"db", "schema", "--db", repo.dbPath, "--format", "json"})
		testutil.NoError(t, err, "表とビューの一覧の JSON の表示")
		var doc schemaOutput
		testutil.NoError(t, json.Unmarshal([]byte(out), &doc), "JSON の解析")
		var viewNames []string
		for _, view := range doc.Views {
			viewNames = append(viewNames, view.Name)
		}
		testutil.Equal(t, doc.Command, "db schema", "コマンド名")
		testutil.DeepEqual(t, viewNames, []string{"v_api_tests", "v_function_tests", "v_route_tests", "v_test_summary", "v_uncovered_functions"}, "ビューの名前")
		testutil.Equal(t, doc.Views[4].Columns[0].Name, "file", "v_uncovered_functions の 1 列目")
	})

	t.Run("ビューにない列名を指定した SQL は、列名の一覧を表示するコマンドを案内して失敗する", func(t *testing.T) {
		_, err := captureStdout(t, []string{"db", "query", "--db", repo.dbPath, "--sql", "SELECT file_path FROM v_uncovered_functions"})
		testutil.IsError(t, err, "ビューにない列名を指定した SQL の実行")
		testutil.Contains(t, err.Error(), "no such column: file_path", "失敗の理由")
		testutil.Contains(t, err.Error(), "pwcov db schema --db "+repo.dbPath, "列名の一覧を表示するコマンドの案内")
	})

	t.Run("まだ提供していない db update は、提供していないことを示して失敗する", func(t *testing.T) {
		var err error = run([]string{"db", "update", "--db", repo.dbPath})
		testutil.IsError(t, err, "db update の実行")
		testutil.Contains(t, err.Error(), "is not implemented in this version", "失敗の理由")
	})
}

func TestCoverageMapReportsMissingShard(t *testing.T) {
	t.Run("2 つに分けた shard の片方だけから作ったカバレッジマップは、不足している shard を結果の先頭の警告で示す", func(t *testing.T) {
		var repo perTestRepo = setupPerTestRepo(t)
		buildMap(t, repo, repo.shard1Path)

		out, err := captureStdout(t, []string{"query", "covers", "--db", repo.dbPath, "--route", "/items/[id]", "--format", "json"})
		testutil.NoError(t, err, "画面からの検索")
		var doc coversOutput
		testutil.NoError(t, json.Unmarshal([]byte(out), &doc), "検索結果の JSON の解釈")
		testutil.Equal(t, doc.Snapshot.Complete, false, "全 shard がそろっているかどうか")
		testutil.DeepEqual(t, doc.Snapshot.MissingShards, []int{2}, "不足している shard の番号")
		testutil.Equal(t, len(doc.Freshness.Warnings), 1, "警告の件数")
	})
}

func TestFinalizeWithoutPerTestKeepsShardOutput(t *testing.T) {
	t.Run("テストケース単位の記録を有効にしない finalize は、中間ファイルにテストケースの項目を一切書かない", func(t *testing.T) {
		var repo perTestRepo = setupPerTestRepo(t)
		var plainPath string = filepath.Join(repo.root, "plain", "shard-1-of-2.cov.gz")
		testutil.NoError(t, run([]string{
			"finalize", "--root", repo.root, "--app-root", "apps/web",
			"--csr-stream", filepath.Join(repo.root, ".pwcov", "shard1.jsonl"),
			"--shard-index", "1", "--shard-total", "2", "--shard-out", plainPath,
		}), "テストケース単位の記録なしの finalize")

		var plain string = readGzip(t, plainPath)
		testutil.NotContains(t, plain, `"tests"`, "中間ファイルの内容")
		testutil.NotContains(t, plain, `"testHits"`, "中間ファイルの内容")
		testutil.NotContains(t, plain, `"routeDefs"`, "中間ファイルの内容")
		testutil.NotContains(t, plain, `"meta"`, "中間ファイルの内容")

		var perTest string = readGzip(t, repo.shard1Path)
		testutil.Contains(t, perTest, `"testHits":[[0,2,0]]`, "記録を有効にした中間ファイルの内容")
		testutil.NotContains(t, perTest, "/items/123", "記録を有効にした中間ファイルに残る URL の ID")
	})
}
