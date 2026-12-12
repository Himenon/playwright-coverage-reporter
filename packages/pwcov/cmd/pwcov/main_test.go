package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/report"
)

func TestCLIFinalizeAndMergeEndToEnd(t *testing.T) {
	tmp := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Setup a mock Monorepo with apps/web and packages/ui (including an untouched 0% file).
	write("pnpm-workspace.yaml", "packages:\n  - apps/*\n  - packages/*\n")
	write("apps/web/package.json", `{"name":"@acme/web"}`)
	write("packages/ui/package.json", `{"name":"@acme/ui"}`)
	write("apps/web/src/page.tsx", "export function Page() {\n  return 'hello';\n}\n")
	write("packages/ui/src/Button.tsx", "export function Button() {\n  return 'click';\n}\n")
	write("packages/ui/src/Unused.tsx", "export function Unused() {\n  return 'never';\n}\n")

	// Inline sourcemaps for compiled CSR/SSR chunks.
	mapPage := base64.StdEncoding.EncodeToString([]byte(`{"version":3,"sources":["webpack://_N_E/./src/page.tsx"],"mappings":"AAAA;AACA"}`))
	jsPage := "function Page(){\n  return 'hello';\n}\n//# sourceMappingURL=data:application/json;base64," + mapPage

	mapBtn := base64.StdEncoding.EncodeToString([]byte(`{"version":3,"sources":["webpack://_N_E/../../packages/ui/src/Button.tsx"],"mappings":"AAAA;AACA"}`))
	jsBtn := "function Button(){\n  return 'click';\n}\n//# sourceMappingURL=data:application/json;base64," + mapBtn

	// Shard 1: Desktop Chrome CSR hits apps/web/src/page.tsx
	stream1, _ := json.Marshal(map[string]any{
		"playwrightProject": "Desktop Chrome",
		"env":               "csr",
		"scripts": []map[string]any{{
			"scriptId": "1",
			"url":      "http://localhost:3000/_next/static/chunks/page.js",
			"source":   jsPage,
			"functions": []map[string]any{{
				"functionName": "Page",
				"ranges":       []map[string]any{{"startOffset": 0, "endOffset": 36, "count": 2}},
			}},
		}},
	})
	write(".pwcov/shard1.jsonl", string(stream1)+"\n")

	// Shard 2: Mobile Chrome CSR hits packages/ui/src/Button.tsx
	stream2, _ := json.Marshal(map[string]any{
		"playwrightProject": "Mobile Chrome",
		"env":               "csr",
		"scripts": []map[string]any{{
			"scriptId": "2",
			"url":      "http://localhost:3000/_next/static/chunks/ui.js",
			"source":   jsBtn,
			"functions": []map[string]any{{
				"functionName": "Button",
				"ranges":       []map[string]any{{"startOffset": 0, "endOffset": 38, "count": 1}},
			}},
		}},
	})
	write(".pwcov/shard2.jsonl", string(stream2)+"\n")

	// Run finalize for Shard 1 & Shard 2
	shard1Path := filepath.Join(tmp, "shards", "shard-1-of-2.cov.gz")
	shard2Path := filepath.Join(tmp, "shards", "shard-2-of-2.cov.gz")

	if err := run([]string{
		"finalize",
		"--root", tmp,
		"--app-root", "apps/web",
		"--include", "apps/**/src/**/*.{ts,tsx},packages/**/src/**/*.{ts,tsx}",
		"--csr-stream", filepath.Join(tmp, ".pwcov/shard1.jsonl"),
		"--shard-index", "1", "--shard-total", "2",
		"--shard-out", shard1Path,
	}); err != nil {
		t.Fatalf("finalize shard 1 failed: %v", err)
	}

	if err := run([]string{
		"finalize",
		"--root", tmp,
		"--app-root", "apps/web",
		"--include", "apps/**/src/**/*.{ts,tsx},packages/**/src/**/*.{ts,tsx}",
		"--csr-stream", filepath.Join(tmp, ".pwcov/shard2.jsonl"),
		"--shard-index", "2", "--shard-total", "2",
		"--shard-out", shard2Path,
	}); err != nil {
		t.Fatalf("finalize shard 2 failed: %v", err)
	}

	// Run merge across both shards (without any .next directory!)
	outDir := filepath.Join(tmp, "final-report")
	if err := run([]string{
		"merge",
		"--inputs", filepath.Join(tmp, "shards", "*.cov.gz"),
		"--root", tmp,
		"--output-dir", outDir,
		"--reports", "html,markdown,json,lcov,cobertura",
	}); err != nil {
		t.Fatalf("merge failed: %v", err)
	}

	// Verify merged JSON summary
	sumBytes, err := os.ReadFile(filepath.Join(outDir, "coverage-summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sum report.SummaryPayload
	if err := json.Unmarshal(sumBytes, &sum); err != nil {
		t.Fatal(err)
	}

	// 3 total files: page.tsx (2/2), Button.tsx (2/2), Unused.tsx (0/2) => 4/6 lines covered, 1 untouched file.
	if sum.Overall.Files != 3 || sum.Overall.UntouchedFiles != 1 {
		t.Fatalf("expected 3 files with 1 untouched, got %+v", sum.Overall)
	}
	if sum.Overall.Lines.Covered != 4 || sum.Overall.Lines.Total != 6 {
		t.Fatalf("expected 4/6 lines covered, got %+v", sum.Overall.Lines)
	}
	if sum.ByWorkspaceProject["@acme/web"].Lines.Covered != 2 {
		t.Fatalf("expected @acme/web to have 2 covered lines, got %+v", sum.ByWorkspaceProject["@acme/web"])
	}
	if sum.ByWorkspaceProject["@acme/ui"].UntouchedFiles != 1 {
		t.Fatalf("expected @acme/ui to have 1 untouched file, got %+v", sum.ByWorkspaceProject["@acme/ui"])
	}
	if sum.ByPlaywrightProject["Desktop Chrome"].Lines.Covered != 2 || sum.ByPlaywrightProject["Mobile Chrome"].Lines.Covered != 2 {
		t.Fatalf("unexpected Playwright project metrics: %+v", sum.ByPlaywrightProject)
	}
}

func TestSplitGlobListPreservesBraces(t *testing.T) {
	got := splitGlobList("apps/**/src/**/*.{ts,tsx}, packages/**/src/**/*.{js,jsx}")
	if len(got) != 2 || got[0] != "apps/**/src/**/*.{ts,tsx}" || got[1] != "packages/**/src/**/*.{js,jsx}" {
		t.Fatalf("unexpected splitGlobList result: %#v", got)
	}
}

func TestExpandCSRStreamPathsDiscoversWorkerStreams(t *testing.T) {
	tmp := t.TempDir()
	base := filepath.Join(tmp, "csr-local.jsonl.gz")
	w1 := filepath.Join(tmp, "csr-local.worker-1001.jsonl.gz")
	w2 := filepath.Join(tmp, "csr-local.worker-1002.jsonl.gz")
	for _, p := range []string{w2, w1} {
		if err := os.WriteFile(p, []byte{}, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	got := expandCSRStreamPaths([]string{base})
	if len(got) != 3 || got[0] != base || got[1] != w1 || got[2] != w2 {
		t.Fatalf("expected sorted base + 2 worker stream files, got %#v", got)
	}
}
