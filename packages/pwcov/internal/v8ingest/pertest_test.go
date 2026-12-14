package v8ingest

import (
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/merger"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/testutil"
)

func TestTestCollectorCountsRecordsWithoutTest(t *testing.T) {
	var scripts []merger.V8ScriptCoverage = []merger.V8ScriptCoverage{{URL: "http://localhost/app.js"}}

	t.Run("テストケースの項目のないブラウザ側の記録だけが、テストケースに対応付けられなかった記録として数えられる", func(t *testing.T) {
		var collector *TestCollector = NewTestCollector()

		// テストケースの項目を持つ記録
		var identified int = collector.Observe(StreamRecord{
			PlaywrightProject: "Desktop Chrome",
			Scripts:           scripts,
			Test:              &StreamTest{File: "e2e/items.spec.ts", TitlePath: []string{"商品", "一覧を表示する"}},
		})
		// 共有する Page の記録（テストケースの項目なし）
		var shared int = collector.Observe(StreamRecord{PlaywrightProject: "Desktop Chrome", Scripts: scripts})
		// サーバー側の記録と、スクリプトが 1 件もない記録は数えない
		collector.Observe(StreamRecord{PlaywrightProject: "[Server]", Env: model.EnvSSR, Scripts: scripts})
		collector.Observe(StreamRecord{PlaywrightProject: "Desktop Chrome"})

		testutil.Equal(t, identified, 0, "テストケースの項目を持つ記録に振られた番号")
		testutil.Equal(t, shared, -1, "テストケースの項目のない記録に振られた番号")
		testutil.Equal(t, collector.RecordsWithoutTest(), 1, "テストケースに対応付けられなかった記録の件数")
	})
}
