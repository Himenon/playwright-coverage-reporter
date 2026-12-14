package main

import (
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/testutil"
)

// testCase は、実行の結果とブラウザ側のカバレッジの記録の有無だけを指定したテストケースを作る。
func testCase(status string, measured bool) model.TestCase {
	return model.TestCase{Result: &model.TestResult{Status: status}, Measured: measured}
}

func TestLowMeasuredWarning(t *testing.T) {
	t.Run("実行した 3 件のうち 1 件にしかブラウザ側の記録がないとき、警告に件数と、原因の候補ごとの対処が出る", func(t *testing.T) {
		var tests []model.TestCase = []model.TestCase{
			testCase(model.TestStatusPassed, true),
			testCase(model.TestStatusPassed, false),
			testCase(model.TestStatusFailed, false),
		}
		var warning string = lowMeasuredWarning(tests, 2, 0.5)

		testutil.Contains(t, warning, "only 1 of 3 executed test case(s) have a browser coverage record (33%, below the 50% set by --per-test-min-measured-ratio)", "件数と割合")
		testutil.Contains(t, warning, "2 browser coverage record(s) were written without a test case", "テストケースに対応付けられなかった記録の件数")
		testutil.Contains(t, warning, "trackSharedPage(page)", "Page を共有する構成への対処")
		testutil.Contains(t, warning, "handle.mark(testInfo)", "テストケースごとに区切る対処")
		testutil.Contains(t, warning, "pass Playwright's `TestInfo`", "titlePath と file のない呼び出しへの対処")
		testutil.Contains(t, warning, "perTest.minMeasuredRatio", "警告のしきい値の設定名")
	})

	t.Run("skipped のテストケースは割合の計算に入らず、実行した 2 件のうち 1 件に記録があれば警告は出ない", func(t *testing.T) {
		var tests []model.TestCase = []model.TestCase{
			testCase(model.TestStatusPassed, true),
			testCase(model.TestStatusPassed, false),
			testCase(model.TestStatusSkipped, false),
			testCase(model.TestStatusSkipped, false),
		}
		testutil.Equal(t, lowMeasuredWarning(tests, 0, 0.5), "", "警告の文")
	})

	t.Run("しきい値に 0 を指定すると、ブラウザ側の記録が 1 件もなくても警告は出ない", func(t *testing.T) {
		var tests []model.TestCase = []model.TestCase{testCase(model.TestStatusPassed, false)}
		testutil.Equal(t, lowMeasuredWarning(tests, 0, 0), "", "警告の文")
	})

	t.Run("テストケースに対応付けられなかった記録の件数がわからない場合、件数の行は出ない", func(t *testing.T) {
		var tests []model.TestCase = []model.TestCase{testCase(model.TestStatusPassed, false)}
		var warning string = lowMeasuredWarning(tests, unknownRecordCount, 0.5)

		testutil.Contains(t, warning, "only 0 of 1 executed test case(s)", "件数")
		testutil.NotContains(t, warning, "were written without a test case", "テストケースに対応付けられなかった記録の件数の行")
	})
}
