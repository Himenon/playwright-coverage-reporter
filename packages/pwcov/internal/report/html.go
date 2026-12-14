package report

import (
	"embed"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
)

//go:embed all:assets
var embeddedReportAssets embed.FS

type htmlReportData struct {
	IR      *model.CoverageIR `json:"ir"`
	Sources map[string]string `json:"sources"`
}

const fallbackIndexHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="UTF-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1.0" />
  <title>pwcov — E2E Coverage Report</title>
</head>
<body>
  <div id="root">Report UI assets were not bundled. Run "pnpm --filter @himenon/report-ui run build" before building pwcov.</div>
  <script src="./coverage-data.js"></script>
</body>
</html>
`

// WriteHTMLReport writes the prebuilt static report SPA (embedded via go:embed)
// alongside coverage-data.json (for HTTP fetch) and coverage-data.js (for file:// fallback).
func WriteHTMLReport(ir *model.CoverageIR, sourceRoot, outDir string) error {
	sources := make(map[string]string)
	if sourceRoot != "" {
		for _, relPath := range ir.SortedFilePaths() {
			full := filepath.Join(sourceRoot, filepath.FromSlash(relPath))
			if data, err := os.ReadFile(full); err == nil {
				sources[relPath] = string(data)
			}
		}
	}

	payload, err := json.Marshal(htmlReportData{
		IR:      ir.WithoutPerTestRecords(),
		Sources: sources,
	})
	if err != nil {
		return err
	}

	if err := os.WriteFile(filepath.Join(outDir, "coverage-data.json"), payload, 0o644); err != nil {
		return err
	}

	// Prevent accidental </script> termination inside script tag.
	safeJSON := strings.ReplaceAll(string(payload), "</", `<\/`)
	jsPayload := "window.PWCOV_DATA = " + safeJSON + ";\n"
	if err := os.WriteFile(filepath.Join(outDir, "coverage-data.js"), []byte(jsPayload), 0o644); err != nil {
		return err
	}

	sub, err := fs.Sub(embeddedReportAssets, "assets")
	if err != nil {
		return err
	}

	wroteIndex := false
	err = fs.WalkDir(sub, ".", func(rel string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if rel == "." || filepath.Base(rel) == ".gitkeep" {
			return nil
		}
		target := filepath.Join(outDir, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := fs.ReadFile(sub, rel)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if rel == "index.html" {
			wroteIndex = true
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		return err
	}

	if !wroteIndex {
		if err := os.WriteFile(filepath.Join(outDir, "index.html"), []byte(fallbackIndexHTML), 0o644); err != nil {
			return err
		}
	}
	return nil
}
