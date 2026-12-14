package covdb

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/testutil"
)

// sampleIR は 3 件のテストケースを持つ。
//   - aaa「商品 › 詳細を表示する」: 画面 /items/[id] を開き、loadItem と formatPrice を実行する
//   - bbb「商品 › 一覧を表示する」: 画面 /items を開き、formatPrice を実行し、GET /api/items を呼ぶ
//   - ccc「注文 › 履歴を表示する」: skipped のため、ブラウザ側の計測の記録がない
//
// renderOnServer はサーバー側だけで実行され、どのテストケースが実行したかを区別できない。
// neverCalled は一度も実行されていない。
func sampleIR() *model.CoverageIR {
	ir := model.NewCoverageIR("/repo")
	ir.GitCommit = "1111111111111111111111111111111111111111"
	ir.Meta = &model.SnapshotMeta{CreatedAt: "2026-12-01T00:00:00Z", ToolVersion: "0.6.0", TestsGitCommit: "2222222222222222222222222222222222222222", Include: []string{"src/**"}}
	ir.RouteDefs = []model.RouteDef{
		{Kind: model.RouteKindAPI, Pattern: "/api/items", SourceFile: "src/app/api/items/route.ts"},
		{Kind: model.RouteKindAPI, Pattern: "/api/orders", SourceFile: "src/app/api/orders/route.ts"},
		{Kind: model.RouteKindPage, Pattern: "/items", SourceFile: "src/app/items/page.tsx"},
		{Kind: model.RouteKindPage, Pattern: "/items/[id]", SourceFile: "src/app/items/[id]/page.tsx"},
	}
	ir.Tests = []model.TestCase{
		{
			ID: "aaa", File: "e2e/items.spec.ts", Line: 10, TitlePath: []string{"商品", "詳細を表示する"}, Project: "Desktop Chrome",
			Tags: []string{"@smoke"}, Measured: true,
			Result: &model.TestResult{Status: model.TestStatusPassed, DurationMs: 1200},
			Routes: []model.TestRouteVisit{{Pattern: "/items/[id]", Visits: 2}},
		},
		{
			ID: "bbb", File: "e2e/items.spec.ts", Line: 30, TitlePath: []string{"商品", "一覧を表示する"}, Project: "Desktop Chrome",
			Measured: true,
			Result:   &model.TestResult{Status: model.TestStatusFlaky, DurationMs: 900, Retries: 1},
			Routes:   []model.TestRouteVisit{{Pattern: "/items", Visits: 1}},
			APICalls: []model.TestAPICall{{Method: "GET", Pattern: "/api/items", Count: 3}},
		},
		{
			ID: "ccc", File: "e2e/orders.spec.ts", Line: 5, TitlePath: []string{"注文", "履歴を表示する"}, Project: "Desktop Chrome",
			Result: &model.TestResult{Status: model.TestStatusSkipped},
		},
	}
	items := model.NewFileCoverage("src/lib/items.ts", "root", "sha256:aaa")
	items.Lines[1] = model.ProjectCounts{"Desktop Chrome": {CSR: 4}}
	items.Lines[2] = model.ProjectCounts{}
	items.Functions = []model.FunctionCoverage{
		{Name: "loadItem", StartLine: 1, EndLine: 5, Counts: model.ProjectCounts{"Desktop Chrome": {CSR: 4}}, TestHits: []model.TestHit{{Test: 0, CSR: 4}}},
		{Name: "formatPrice", StartLine: 7, EndLine: 9, Counts: model.ProjectCounts{"Desktop Chrome": {CSR: 6}}, TestHits: []model.TestHit{{Test: 0, CSR: 1}, {Test: 1, CSR: 5}}},
		{Name: "neverCalled", StartLine: 11, EndLine: 13, Counts: model.ProjectCounts{}},
	}
	ir.Files[items.Path] = items
	server := model.NewFileCoverage("src/lib/server.ts", "root", "sha256:bbb")
	server.Functions = []model.FunctionCoverage{
		{Name: "renderOnServer", StartLine: 1, EndLine: 4, Counts: model.ProjectCounts{"[Server (SSR/ISR)]": {SSR: 9}}},
	}
	ir.Files[server.Path] = server
	return ir
}

func buildSample(t *testing.T) (*sql.DB, string) {
	t.Helper()
	var path string = filepath.Join(t.TempDir(), "map.db")
	var ir *model.CoverageIR = sampleIR()
	testutil.NoError(t, Build(ir, SnapshotFromShards(ir, []*model.CoverageIR{ir}), path), "カバレッジマップの作成")
	var db *sql.DB
	var err error
	db, err = OpenReadOnly(path)
	testutil.NoError(t, err, "カバレッジマップを読み取り専用で開く")
	t.Cleanup(func() { _ = db.Close() })
	return db, path
}

func coversTestIDs(items []CoversItem) []string {
	ids := make([]string, 0, len(items))
	for _, it := range items {
		ids = append(ids, it.Test.ID)
	}
	return ids
}

func TestBuildIsDeterministic(t *testing.T) {
	t.Run("同じ計測結果から 2 回作ったカバレッジマップは、ファイルの内容が 1 バイトも違わない", func(t *testing.T) {
		var dir string = t.TempDir()
		var first string = filepath.Join(dir, "first.db")
		var second string = filepath.Join(dir, "second.db")
		var irFirst *model.CoverageIR = sampleIR()
		var irSecond *model.CoverageIR = sampleIR()
		testutil.NoError(t, Build(irFirst, SnapshotFromShards(irFirst, []*model.CoverageIR{irFirst}), first), "1 回目の作成")
		testutil.NoError(t, Build(irSecond, SnapshotFromShards(irSecond, []*model.CoverageIR{irSecond}), second), "2 回目の作成")

		var firstBytes, secondBytes []byte
		var err error
		firstBytes, err = os.ReadFile(first)
		testutil.NoError(t, err, "1 回目のファイルの読み込み")
		secondBytes, err = os.ReadFile(second)
		testutil.NoError(t, err, "2 回目のファイルの読み込み")
		testutil.Equal(t, bytes.Equal(firstBytes, secondBytes), true, "2 つのファイルの内容の一致")
	})
}

func TestSnapshotFromShards(t *testing.T) {
	t.Run("3 つに分けた shard のうち 1 つが入力にないとき、不足している shard の番号が記録される", func(t *testing.T) {
		var shard1 *model.CoverageIR = sampleIR()
		shard1.Shard = &model.ShardInfo{Index: 1, Total: 3}
		var shard3 *model.CoverageIR = sampleIR()
		shard3.Shard = &model.ShardInfo{Index: 3, Total: 3}

		var snap SnapshotInfo = SnapshotFromShards(shard1, []*model.CoverageIR{shard1, shard3})
		testutil.Equal(t, snap.Complete, false, "全 shard がそろっているかどうか")
		testutil.DeepEqual(t, snap.MissingShards, []int{2}, "不足している shard の番号")
		testutil.Equal(t, snap.CreatedAt, "2026-12-01T00:00:00Z", "入力から取った計測日時")
	})
}

func TestCovers(t *testing.T) {
	db, _ := buildSample(t)

	t.Run("画面のパターンを指定すると、その画面を開いたテストケースだけが返る", func(t *testing.T) {
		items, summary, _, total, err := Covers(db, CoversQuery{Route: "/items/[id]", Limit: 20})
		testutil.NoError(t, err, "画面からの検索")
		testutil.DeepEqual(t, coversTestIDs(items), []string{"aaa"}, "返ったテストケース")
		testutil.Equal(t, total, 1, "該当したテストケースの件数")
		testutil.Equal(t, *items[0].RouteVisits, 2, "その画面を開いた回数")
		testutil.DeepEqual(t, summary.Routes, []string{"/items/[id]"}, "検索の対象になった画面")
	})

	t.Run("ID を含む実際の URL を指定しても、画面のパターンへ置き換えて検索する", func(t *testing.T) {
		items, _, _, _, err := Covers(db, CoversQuery{Route: "/items/987", Limit: 20})
		testutil.NoError(t, err, "実際の URL からの検索")
		testutil.DeepEqual(t, coversTestIDs(items), []string{"aaa"}, "返ったテストケース")
	})

	t.Run("関数を指定すると、その関数を実行するテストケースが少ない順ではなく、その関数に固有なテストケースが先に並ぶ", func(t *testing.T) {
		items, summary, echo, _, err := Covers(db, CoversQuery{File: "src/lib/items.ts", Limit: 20})
		testutil.NoError(t, err, "ファイルからの検索")
		// aaa は loadItem（aaa だけが実行）と formatPrice（2 件が実行）を通るため 1 + 0.5 = 1.5。bbb は formatPrice だけで 0.5。
		testutil.DeepEqual(t, coversTestIDs(items), []string{"aaa", "bbb"}, "返ったテストケースの並び")
		testutil.Equal(t, items[0].Specificity, 1.5, "aaa の固有の度合い")
		testutil.Equal(t, items[0].Functions.Count, 2, "aaa がこのファイルで実行した関数の件数")
		testutil.Equal(t, items[0].Functions.Examples[0].Name, "loadItem", "aaa の実行した関数のうち、最も固有な関数")
		testutil.Equal(t, summary.Functions.Matched, 3, "検索の対象になった関数の件数")
		testutil.Equal(t, summary.Functions.NotExecuted, 1, "一度も実行されていない関数の件数")
		testutil.Equal(t, echo["file"], any("src/lib/items.ts"), "結果に含まれる検索条件")
	})

	t.Run("関数と画面を同時に指定すると、両方を満たすテストケースだけが返る", func(t *testing.T) {
		items, _, echo, _, err := Covers(db, CoversQuery{Symbol: "formatPrice", Route: "/items", Limit: 20})
		testutil.NoError(t, err, "関数と画面の両方での検索")
		testutil.DeepEqual(t, coversTestIDs(items), []string{"bbb"}, "返ったテストケース")
		testutil.Equal(t, echo["symbolMatch"], any("exact"), "関数名の一致の方法")
	})

	t.Run("API をメソッド付きで指定すると、その API を呼んだテストケースが返る", func(t *testing.T) {
		items, summary, _, _, err := Covers(db, CoversQuery{API: "GET /api/items", Limit: 20})
		testutil.NoError(t, err, "API からの検索")
		testutil.DeepEqual(t, coversTestIDs(items), []string{"bbb"}, "返ったテストケース")
		testutil.Equal(t, *items[0].APICalls, 3, "その API を呼んだ回数")
		testutil.DeepEqual(t, summary.APIs, []string{"GET /api/items"}, "検索の対象になった API")
	})

	t.Run("3 文字以上の日本語のキーワードで、タイトルの階層を検索できる", func(t *testing.T) {
		items, _, _, _, err := Covers(db, CoversQuery{Text: "詳細を表示", Limit: 20})
		testutil.NoError(t, err, "キーワードでの検索")
		testutil.DeepEqual(t, coversTestIDs(items), []string{"aaa"}, "返ったテストケース")
	})

	t.Run("2 文字のキーワードでも、タイトルの階層を検索できる", func(t *testing.T) {
		items, _, _, _, err := Covers(db, CoversQuery{Text: "注文", Limit: 20})
		testutil.NoError(t, err, "2 文字のキーワードでの検索")
		testutil.DeepEqual(t, coversTestIDs(items), []string{"ccc"}, "返ったテストケース")
	})

	t.Run("返す件数の上限より該当が多いとき、該当の総数は上限で切る前の件数になる", func(t *testing.T) {
		items, _, _, total, err := Covers(db, CoversQuery{File: "src/lib/items.ts", Limit: 1})
		testutil.NoError(t, err, "上限 1 件での検索")
		testutil.Equal(t, len(items), 1, "返ったテストケースの件数")
		testutil.Equal(t, total, 2, "該当したテストケースの総数")
	})

	t.Run("検索条件を 1 つも指定しないと、条件の指定を求めて失敗する", func(t *testing.T) {
		_, _, _, _, err := Covers(db, CoversQuery{Limit: 20})
		testutil.Equal(t, err, ErrNoCondition, "検索条件がないときの失敗の内容")
	})
}

func TestSymbol(t *testing.T) {
	db, _ := buildSample(t)

	t.Run("関数を指定すると、その関数を実行したテストケースが実行回数の多い順に返る", func(t *testing.T) {
		results, _, total, err := Symbol(db, SymbolQuery{File: "items.ts", Symbol: "formatPrice", Limit: 20, TestLimit: 50})
		testutil.NoError(t, err, "関数からの逆引き")
		testutil.Equal(t, total, 1, "該当した関数の件数")
		testutil.Equal(t, results[0].Tests[0].Test.ID, "bbb", "実行回数が最も多いテストケース")
		testutil.Equal(t, results[0].Tests[0].Hits, int64(5), "bbb の実行回数")
		testutil.Equal(t, results[0].Tests[0].Confidence, ConfidenceExact, "ブラウザ側の対応付けの確度")
		testutil.Equal(t, results[0].Unattributed == nil, true, "テストケースを区別できない実行がないこと")
	})

	t.Run("サーバー側だけで実行された関数は、テストケースを区別できない実行として確度「不明」で返る", func(t *testing.T) {
		results, _, _, err := Symbol(db, SymbolQuery{Symbol: "renderOnServer", Limit: 20, TestLimit: 50})
		testutil.NoError(t, err, "サーバー側の関数の逆引き")
		testutil.Equal(t, len(results[0].Tests), 0, "区別できたテストケースの件数")
		testutil.Equal(t, results[0].Unattributed.ServerHits, int64(9), "テストケースを区別できないサーバー側の実行回数")
		testutil.Equal(t, results[0].Unattributed.Confidence, ConfidenceUnknown, "対応付けの確度")
	})
}

func TestTestDetail(t *testing.T) {
	db, _ := buildSample(t)

	t.Run("タイトルの一部を指定すると、実行した関数・開いた画面・そのテストケースだけが実行する関数の件数が返る", func(t *testing.T) {
		details, total, err := Test(db, TestQuery{Test: "詳細を表示", Limit: 5, FunctionLimit: 100, CommonThreshold: 0.8})
		testutil.NoError(t, err, "テストケースからの正引き")
		testutil.Equal(t, total, 1, "該当したテストケースの件数")
		testutil.Equal(t, details[0].Test.ID, "aaa", "該当したテストケース")
		testutil.Equal(t, details[0].Functions.Total, 2, "実行した関数の件数")
		testutil.Equal(t, details[0].Functions.Unique, 1, "このテストケースだけが実行する関数の件数")
		testutil.Equal(t, details[0].Functions.Listed[0].Name, "loadItem", "一覧の先頭の関数")
		testutil.DeepEqual(t, details[0].Routes, []TestRouteView{{Pattern: "/items/[id]", SourceFile: "src/app/items/[id]/page.tsx", Visits: 2}}, "開いた画面")
		testutil.Equal(t, details[0].Result.Status, model.TestStatusPassed, "実行の結果")
	})

	t.Run("skipped のテストケースは、計測の記録がないことが分かる", func(t *testing.T) {
		details, _, err := Test(db, TestQuery{Test: "ccc", Limit: 5, FunctionLimit: 100, CommonThreshold: 0.8})
		testutil.NoError(t, err, "ID でのテストケースの正引き")
		testutil.Equal(t, details[0].Test.Measured, false, "ブラウザ側の計測の記録の有無")
		testutil.Equal(t, details[0].Functions.Total, 0, "実行した関数の件数")
	})
}

func TestReadOnlySQL(t *testing.T) {
	db, _ := buildSample(t)

	t.Run("用意されたビューを SELECT 文だけで引ける", func(t *testing.T) {
		res, err := RunSelect(db, `SELECT function_name, test_id, hits FROM v_function_tests WHERE function_name = 'formatPrice' ORDER BY hits DESC`)
		testutil.NoError(t, err, "ビューへの SELECT 文")
		testutil.DeepEqual(t, res.Columns, []string{"function_name", "test_id", "hits"}, "返った列")
		testutil.DeepEqual(t, res.Rows, [][]any{{"formatPrice", "bbb", int64(5)}, {"formatPrice", "aaa", int64(1)}}, "返った行")
	})

	t.Run("一度も実行されていない関数をビューで引ける", func(t *testing.T) {
		res, err := RunSelect(db, `SELECT function_name FROM v_uncovered_functions`)
		testutil.NoError(t, err, "未実行の関数のビューへの SELECT 文")
		testutil.DeepEqual(t, res.Rows, [][]any{{"neverCalled"}}, "未実行の関数")
	})

	t.Run("どのテストケースも呼んでいない API の定義は、メソッド ANY として残る", func(t *testing.T) {
		res, err := RunSelect(db, `SELECT method, pattern FROM api_endpoints ORDER BY pattern`)
		testutil.NoError(t, err, "API の一覧への SELECT 文")
		testutil.DeepEqual(t, res.Rows, [][]any{{"GET", "/api/items"}, {"ANY", "/api/orders"}}, "API の一覧")
	})

	var rejected map[string]string = map[string]string{
		"DELETE 文":                 `DELETE FROM tests`,
		"SELECT 文の後ろに続けた DROP 文":   `SELECT 1; DROP TABLE tests`,
		"コメントの後ろに書いた UPDATE 文":    "-- note\nUPDATE tests SET title = 'x'",
		"別のファイルを接続する ATTACH 文":    `ATTACH DATABASE 'other.db' AS other`,
		"設定を変える PRAGMA 文":         `PRAGMA query_only = 0`,
	}
	for name, query := range rejected {
		t.Run(name+"は、実行する前に拒否される", func(t *testing.T) {
			_, err := RunSelect(db, query)
			testutil.Equal(t, err, ErrNotSelect, "拒否の理由")
		})
	}

	t.Run("文字列の中にセミコロンを含む SELECT 文は、1 つの文として受け付ける", func(t *testing.T) {
		res, err := RunSelect(db, `SELECT 'a;b' AS v;`)
		testutil.NoError(t, err, "セミコロンを含む文字列の SELECT 文")
		testutil.DeepEqual(t, res.Rows, [][]any{{"a;b"}}, "返った行")
	})

	t.Run("WITH で始めて書き込みを行う文は、読み取り専用の接続によって失敗する", func(t *testing.T) {
		_, err := RunSelect(db, `WITH x AS (SELECT 1) DELETE FROM tests`)
		testutil.IsError(t, err, "WITH で始まる DELETE 文")
		var remaining int
		testutil.NoError(t, db.QueryRow(`SELECT COUNT(*) FROM tests`).Scan(&remaining), "テストケースの件数の取得")
		testutil.Equal(t, remaining, 3, "失敗した後に残っているテストケースの件数")
	})
}

func TestOpenReadOnlyRejectsOtherFiles(t *testing.T) {
	t.Run("スキーマのバージョンが違うカバレッジマップは、原因と作り直しのコマンドを示して開けない", func(t *testing.T) {
		_, path := buildSample(t)
		var raw *sql.DB
		var err error
		raw, err = sql.Open("sqlite", path)
		testutil.NoError(t, err, "書き込み用にカバレッジマップを開く")
		_, err = raw.Exec(`PRAGMA user_version = 999`)
		testutil.NoError(t, err, "スキーマのバージョンの書き換え")
		testutil.NoError(t, raw.Close(), "書き込み用の接続を閉じる")

		_, err = OpenReadOnly(path)
		testutil.IsError(t, err, "バージョンが違うカバレッジマップを開く")
		testutil.Contains(t, err.Error(), "schema version 999", "失敗の原因")
		testutil.Contains(t, err.Error(), "pwcov db build", "作り直しのコマンドの案内")
	})

	t.Run("pwcov が作っていない SQLite のファイルは、カバレッジマップではないと示して開けない", func(t *testing.T) {
		var path string = filepath.Join(t.TempDir(), "other.db")
		var raw *sql.DB
		var err error
		raw, err = sql.Open("sqlite", path)
		testutil.NoError(t, err, "別の SQLite のファイルの作成")
		_, err = raw.Exec(`CREATE TABLE unrelated (id INTEGER)`)
		testutil.NoError(t, err, "別の表の作成")
		testutil.NoError(t, raw.Close(), "接続を閉じる")

		_, err = OpenReadOnly(path)
		testutil.IsError(t, err, "別の SQLite のファイルを開く")
		testutil.Contains(t, err.Error(), "is not a pwcov coverage map", "失敗の原因")
	})
}
