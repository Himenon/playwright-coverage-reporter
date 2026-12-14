package shard

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/testutil"
)

func TestReadIRRejectsOtherSchemaVersions(t *testing.T) {
	tmp := t.TempDir()

	t.Run("このバージョンの pwcov が書いた中間ファイルは読み込める", func(t *testing.T) {
		path := filepath.Join(tmp, "current.cov.gz")
		testutil.NoError(t, WriteIR(path, model.NewCoverageIR("/repo")), "中間ファイルの書き出し")

		ir, err := ReadIR(path)

		testutil.NoError(t, err, "中間ファイルの読み込み")
		testutil.Equal(t, ir.SchemaVersion, model.SchemaVersion, "読み込んだ中間ファイルのスキーマのバージョン")
	})

	t.Run("関数の照合の規則が変わる前のバージョン 1 の中間ファイルは、混ぜて結合しないよう読み込みを失敗させ、書き直す方法を伝える", func(t *testing.T) {
		path := filepath.Join(tmp, "version1.json")
		testutil.NoError(t, os.WriteFile(path, []byte(`{"schemaVersion":1,"workspaceProjects":[],"playwrightProjects":[],"files":{}}`), 0o644), "バージョン 1 の中間ファイルの書き出し")

		_, err := ReadIR(path)

		testutil.IsError(t, err, "バージョン 1 の中間ファイルの読み込み")
		testutil.Contains(t, err.Error(), "IR schema version 1 is not supported by this pwcov (version 2)", "読み込みの失敗の理由")
		testutil.Contains(t, err.Error(), "re-run the tests that wrote it", "読み込みの失敗の対処")
	})
}
