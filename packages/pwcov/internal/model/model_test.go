package model

import (
	"math"
	"testing"
)

func TestCoverageIRSummarizeTwoAxesAndUntouched(t *testing.T) {
	ir := NewCoverageIR("/repo")
	ir.WorkspaceProjects = []WorkspaceProject{
		{ID: "@acme/web", Name: "@acme/web", Root: "apps/web"},
		{ID: "@acme/ui", Name: "@acme/ui", Root: "packages/ui"},
	}
	ir.RegisterPlaywrightProject("Desktop Chrome")
	ir.RegisterPlaywrightProject("Mobile Chrome")

	// File 1: apps/web/src/page.tsx (partially covered by Desktop & Mobile, CSR & SSR)
	f1 := NewFileCoverage("apps/web/src/page.tsx", "@acme/web", "sha256:1")
	f1.Lines[1] = ProjectCounts{"Desktop Chrome": {CSR: 2, SSR: 1}, "Mobile Chrome": {CSR: 1, SSR: 1}}
	f1.Lines[2] = ProjectCounts{"Desktop Chrome": {CSR: 1, SSR: 0}}
	f1.Lines[3] = ProjectCounts{"Mobile Chrome": {CSR: 0, SSR: 1}}
	f1.Lines[4] = ProjectCounts{} // uncovered
	f1.Functions = []FunctionCoverage{
		{Name: "Page", StartLine: 1, EndLine: 4, Counts: ProjectCounts{"Desktop Chrome": {SSR: 1}, "Mobile Chrome": {SSR: 1}}},
	}
	f1.Branches = []BranchCoverage{
		{ID: 0, Arm: 0, StartLine: 2, EndLine: 2, Counts: ProjectCounts{"Desktop Chrome": {CSR: 1}}},
		{ID: 0, Arm: 1, StartLine: 3, EndLine: 3, Counts: ProjectCounts{"Mobile Chrome": {SSR: 1}}},
	}
	ir.Files[f1.Path] = f1

	// File 2: packages/ui/src/Unused.tsx (0% untouched file)
	f2 := NewFileCoverage("packages/ui/src/Unused.tsx", "@acme/ui", "sha256:2")
	f2.Lines[1] = ProjectCounts{}
	f2.Lines[2] = ProjectCounts{}
	f2.Functions = []FunctionCoverage{
		{Name: "Unused", StartLine: 1, EndLine: 2, Counts: ProjectCounts{}},
	}
	ir.Files[f2.Path] = f2

	// Overall (All Workspace × All Playwright × All Env):
	// Lines: 3 covered / 6 total = 50%
	// Functions: 1 covered / 2 total = 50%
	// Branches: 2 covered / 2 total = 100%
	overall := ir.Summarize("", "", EnvAll)
	if overall.Lines.Covered != 3 || overall.Lines.Total != 6 || math.Abs(overall.Lines.Pct-50.0) > 0.001 {
		t.Fatalf("unexpected overall lines: %+v", overall.Lines)
	}
	if overall.Functions.Covered != 1 || overall.Functions.Total != 2 {
		t.Fatalf("unexpected overall functions: %+v", overall.Functions)
	}
	if overall.Branches.Covered != 2 || overall.Branches.Total != 2 {
		t.Fatalf("unexpected overall branches: %+v", overall.Branches)
	}
	if overall.UntouchedFiles != 1 || overall.Files != 2 {
		t.Fatalf("expected 1 untouched file out of 2, got %+v", overall)
	}

	// Workspace Project = @acme/web, Playwright Project = Desktop Chrome, Env = CSR
	webDesktopCSR := ir.Summarize("@acme/web", "Desktop Chrome", EnvCSR)
	if webDesktopCSR.Lines.Covered != 2 || webDesktopCSR.Lines.Total != 4 {
		t.Fatalf("unexpected @acme/web Desktop CSR lines: %+v", webDesktopCSR.Lines)
	}
	if webDesktopCSR.Branches.Covered != 1 || webDesktopCSR.Branches.Total != 2 {
		t.Fatalf("unexpected @acme/web Desktop CSR branches: %+v", webDesktopCSR.Branches)
	}

	// Workspace Project = @acme/ui (untouched 0%)
	uiAll := ir.Summarize("@acme/ui", "", EnvAll)
	if uiAll.Lines.Covered != 0 || uiAll.Lines.Total != 2 || uiAll.Lines.Pct != 0 {
		t.Fatalf("expected 0%% for untouched @acme/ui, got %+v", uiAll.Lines)
	}
	if uiAll.UntouchedFiles != 1 {
		t.Fatalf("expected 1 untouched file in @acme/ui, got %d", uiAll.UntouchedFiles)
	}
}
