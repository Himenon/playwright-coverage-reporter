package report

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
)

func TestGenerateAllReportFormats(t *testing.T) {
	ir := model.NewCoverageIR("/repo")
	ir.WorkspaceProjects = []model.WorkspaceProject{
		{ID: "@acme/web", Name: "@acme/web", Root: "apps/web"},
		{ID: "@acme/ui", Name: "@acme/ui", Root: "packages/ui"},
	}
	ir.RegisterPlaywrightProject("Desktop Chrome")
	ir.RegisterPlaywrightProject("Mobile Chrome")

	f1 := model.NewFileCoverage("apps/web/src/page.tsx", "@acme/web", "sha256:1")
	f1.Lines[1] = model.ProjectCounts{"Desktop Chrome": {CSR: 2, SSR: 1}, "Mobile Chrome": {CSR: 1, SSR: 1}}
	f1.Lines[2] = model.ProjectCounts{}
	f1.Functions = []model.FunctionCoverage{{Name: "Page", StartLine: 1, EndLine: 2, Counts: model.ProjectCounts{"Desktop Chrome": {SSR: 1}}}}
	f1.Branches = []model.BranchCoverage{{ID: 0, Arm: 0, StartLine: 1, EndLine: 2, Counts: model.ProjectCounts{"Desktop Chrome": {CSR: 2}}}}
	ir.Files[f1.Path] = f1

	f2 := model.NewFileCoverage("packages/ui/src/Unused.tsx", "@acme/ui", "sha256:2")
	f2.Lines[1] = model.ProjectCounts{}
	ir.Files[f2.Path] = f2

	outDir := t.TempDir()
	summaryFile := filepath.Join(outDir, "gh-summary.md")
	err := Generate(ir, Options{
		OutputDir:         outDir,
		Formats:           []string{"html", "markdown", "json", "lcov", "cobertura"},
		GitHubStepSummary: summaryFile,
	})
	if err != nil {
		t.Fatalf("Generate failed: %v", err)
	}

	expectedFiles := []string{
		"index.html",
		"coverage-data.json",
		"coverage-data.js",
		"coverage-summary.md",
		"coverage-summary.json",
		"coverage-final.json",
		"lcov.info",
		"cobertura-coverage.xml",
		"gh-summary.md",
	}
	for _, name := range expectedFiles {
		data, err := os.ReadFile(filepath.Join(outDir, name))
		if err != nil || len(data) == 0 {
			t.Fatalf("expected non-empty output file %s, err=%v", name, err)
		}
	}

	lcovBytes, _ := os.ReadFile(filepath.Join(outDir, "lcov.info"))
	if !strings.Contains(string(lcovBytes), "SF:packages/ui/src/Unused.tsx") {
		t.Fatalf("expected untouched 0%% file in lcov.info")
	}

	mdBytes, _ := os.ReadFile(filepath.Join(outDir, "coverage-summary.md"))
	if !strings.Contains(string(mdBytes), "By Workspace Project") || !strings.Contains(string(mdBytes), "By Playwright Project") {
		t.Fatalf("expected both Workspace and Playwright project tables in markdown summary")
	}

	htmlBytes, _ := os.ReadFile(filepath.Join(outDir, "index.html"))
	if !strings.Contains(string(htmlBytes), "coverage-data.js") {
		t.Fatalf("expected coverage-data.js script reference in index.html")
	}

	dataJSONBytes, _ := os.ReadFile(filepath.Join(outDir, "coverage-data.json"))
	if !strings.Contains(string(dataJSONBytes), "Desktop Chrome") || !strings.Contains(string(dataJSONBytes), "@acme/ui") {
		t.Fatalf("expected IR data in coverage-data.json")
	}

	dataJSBytes, _ := os.ReadFile(filepath.Join(outDir, "coverage-data.js"))
	if !strings.HasPrefix(string(dataJSBytes), "window.PWCOV_DATA = ") {
		t.Fatalf("expected window.PWCOV_DATA assignment in coverage-data.js")
	}
}
