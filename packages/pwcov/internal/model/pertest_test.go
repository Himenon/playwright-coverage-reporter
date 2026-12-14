package model

import (
	"encoding/json"
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/testutil"
)

func TestTestID(t *testing.T) {
	t.Run("spec ファイル・タイトルの階層・project 名が同じテストケースは、同じ ID になる", func(t *testing.T) {
		var first string = TestID("e2e/items.spec.ts", []string{"商品", "一覧を表示する"}, "Desktop Chrome")
		var second string = TestID("e2e/items.spec.ts", []string{"商品", "一覧を表示する"}, "Desktop Chrome")
		testutil.Equal(t, first, second, "テストケースの ID")
		testutil.Equal(t, len(first), 16, "テストケースの ID の文字数")
	})

	t.Run("project 名だけが違うテストケースは、別の ID になる", func(t *testing.T) {
		var desktop string = TestID("e2e/items.spec.ts", []string{"一覧を表示する"}, "Desktop Chrome")
		var mobile string = TestID("e2e/items.spec.ts", []string{"一覧を表示する"}, "Mobile Chrome")
		testutil.Equal(t, desktop == mobile, false, "project 名が違う 2 件の ID の一致")
	})
}

func TestTestHitJSON(t *testing.T) {
	t.Run("関数の実行記録は [テストケースの番号, ブラウザ側の回数, サーバー側の回数] の配列として保存され、読み戻せる", func(t *testing.T) {
		var encoded []byte
		var err error
		encoded, err = json.Marshal([]TestHit{{Test: 2, CSR: 5, SSR: 1}})
		testutil.NoError(t, err, "実行記録の JSON への変換")
		testutil.Equal(t, string(encoded), "[[2,5,1]]", "実行記録の JSON")

		var decoded []TestHit
		testutil.NoError(t, json.Unmarshal(encoded, &decoded), "実行記録の JSON からの復元")
		testutil.DeepEqual(t, decoded, []TestHit{{Test: 2, CSR: 5, SSR: 1}}, "復元した実行記録")
	})
}

func TestSetTests(t *testing.T) {
	t.Run("テストケースを ID の順に並べ替えたとき、関数の実行記録が指すテストケースは変わらない", func(t *testing.T) {
		var ir *CoverageIR = NewCoverageIR("/repo")
		var fc *FileCoverage = NewFileCoverage("src/a.ts", "root", "")
		fc.Functions = []FunctionCoverage{{
			Name:     "load",
			Counts:   ProjectCounts{},
			TestHits: []TestHit{{Test: 0, CSR: 3}, {Test: 1, CSR: 7}},
		}}
		ir.Files[fc.Path] = fc

		// 取り込みの順は zzz → aaa。ID の順に並べ替えると aaa が 0 番になる。
		ir.SetTests([]TestCase{
			{ID: "zzz", File: "e2e/z.spec.ts", TitlePath: []string{"z"}},
			{ID: "aaa", File: "e2e/a.spec.ts", TitlePath: []string{"a"}},
		})

		testutil.Equal(t, ir.Tests[0].ID, "aaa", "並べ替えた後の 0 番のテストケース")
		testutil.DeepEqual(t, fc.Functions[0].TestHits, []TestHit{{Test: 0, CSR: 7}, {Test: 1, CSR: 3}}, "並べ替えた後の関数の実行記録")
	})
}

func TestMergeTestResult(t *testing.T) {
	t.Run("同じテストケースの結果を 2 件まとめるとき、まとめる順を入れ替えても同じ結果になる", func(t *testing.T) {
		var passed *TestResult = &TestResult{Status: TestStatusPassed, DurationMs: 100, Retries: 0}
		var flaky *TestResult = &TestResult{Status: TestStatusFlaky, DurationMs: 80, Retries: 1}
		var forward *TestResult = MergeTestResult(passed, flaky)
		var backward *TestResult = MergeTestResult(flaky, passed)
		testutil.DeepEqual(t, forward, backward, "順を入れ替えた 2 つのまとめ結果")
		testutil.DeepEqual(t, forward, &TestResult{Status: TestStatusFlaky, DurationMs: 100, Retries: 1}, "まとめた結果")
	})
}
