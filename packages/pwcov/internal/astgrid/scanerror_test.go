package astgrid

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/testutil"
)

// writeSourceFiles writes each source text to rootDir/path.
func writeSourceFiles(t *testing.T, rootDir string, sources map[string]string) {
	t.Helper()
	for path, src := range sources {
		full := filepath.Join(rootDir, filepath.FromSlash(path))
		testutil.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755), "ソースのディレクトリの作成")
		testutil.NoError(t, os.WriteFile(full, []byte(src), 0o644), "ソースファイルの書き出し")
	}
}

func TestScanWorkspaceNamesFilesTheScannerStoppedOn(t *testing.T) {
	// The scanner panics on no known input any more, so the per-file scan is replaced for this test
	// only: it reads past the end of a one-line slice, as 0.7.1 did, on the files listed in
	// indexByPath (index 48); every other file reads index 0 and is scanned as usual.
	indexByPath := map[string]int{"src/b-broken.ts": 48, "src/a-broken.ts": 48}
	scanSourceForWorkspace = func(relPath, workspaceProject string, src []byte) *model.FileCoverage {
		lines := []string{"} => {"}
		_ = lines[indexByPath[relPath]]
		return ScanSource(relPath, workspaceProject, src)
	}
	t.Cleanup(func() { scanSourceForWorkspace = ScanSource })

	t.Run("走査器が panic したファイルがあると、ほかのファイルを走査し終えてから、panic したすべてのファイルのパスと panic の内容と場所を返す", func(t *testing.T) {
		rootDir := t.TempDir()
		writeSourceFiles(t, rootDir, map[string]string{
			"src/ok.ts":       "export const ok = (): number => 1;\n",
			"src/b-broken.ts": "export const b = (): number => 2;\n",
			"src/a-broken.ts": "export const a = (): number => 3;\n",
		})

		scanned, err := ScanWorkspace(rootDir, nil, ScanOptions{Include: []string{"src/**/*.ts"}})

		var scanErr *SourceScanError
		testutil.Equal(t, errors.As(err, &scanErr), true, "走査の失敗が SourceScanError であること")
		testutil.Equal(t, len(scanned), 0, "走査の結果のファイルの件数")
		testutil.Equal(t, len(scanErr.Failures), 2, "panic したファイルの件数")
		testutil.DeepEqual(t, []string{scanErr.Failures[0].Path, scanErr.Failures[1].Path}, []string{"src/a-broken.ts", "src/b-broken.ts"}, "panic したファイルのパス（パスの順）")
		testutil.Contains(t, err.Error(), "src/a-broken.ts: runtime error: index out of range [48] with length 1", "失敗の説明に入る 1 件目のファイル")
		testutil.Contains(t, err.Error(), "src/b-broken.ts: runtime error: index out of range [48] with length 1", "失敗の説明に入る 2 件目のファイル")
		testutil.Contains(t, err.Error(), "scanerror_test.go:", "失敗の説明に入る panic の場所")
		testutil.Contains(t, err.Error(), "add the file(s) to `exclude`", "失敗の説明に入る回避の方法")
	})

	t.Run("走査器が panic しなかったときは、すべてのファイルの走査の結果を返す", func(t *testing.T) {
		rootDir := t.TempDir()
		writeSourceFiles(t, rootDir, map[string]string{
			"src/ok.ts":    "export const ok = (): number => 1;\n",
			"src/other.ts": "export const other = (): number => 2;\n",
		})

		scanned, err := ScanWorkspace(rootDir, nil, ScanOptions{Include: []string{"src/**/*.ts"}})

		testutil.NoError(t, err, "ワークスペースの走査")
		testutil.Equal(t, len(scanned), 2, "走査の結果のファイルの件数")
	})
}
