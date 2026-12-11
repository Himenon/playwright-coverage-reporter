package sourcemap

import (
	"encoding/base64"
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/astgrid"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/merger"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
)

func TestNormalizeSourcePathNextJSAndMonorepo(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		repoRoot string
		appRoot  string
		wantPath string
		wantOK   bool
	}{
		{
			name:     "Next.js webpack app file",
			raw:      "webpack://_N_E/./src/app/page.tsx",
			repoRoot: "/repo",
			appRoot:  "apps/web",
			wantPath: "apps/web/src/app/page.tsx",
			wantOK:   true,
		},
		{
			name:     "Next.js webpack monorepo shared package with query",
			raw:      "webpack://_N_E/../../packages/ui/src/Button.tsx?8f2a",
			repoRoot: "/repo",
			appRoot:  "apps/web",
			wantPath: "packages/ui/src/Button.tsx",
			wantOK:   true,
		},
		{
			name:     "Turbopack project path",
			raw:      "turbopack:///[project]/packages/ui/src/Card.tsx",
			repoRoot: "/repo",
			appRoot:  "apps/web",
			wantPath: "packages/ui/src/Card.tsx",
			wantOK:   true,
		},
		{
			name:     "file URI inside monorepo",
			raw:      "file:///repo/apps/web/src/lib/api.ts",
			repoRoot: "/repo",
			appRoot:  "apps/web",
			wantPath: "apps/web/src/lib/api.ts",
			wantOK:   true,
		},
		{
			name:     "exclude webpack runtime",
			raw:      "webpack://_N_E/webpack/runtime/chunk loaded",
			repoRoot: "/repo",
			appRoot:  "apps/web",
			wantOK:   false,
		},
		{
			name:     "exclude node_modules",
			raw:      "webpack://_N_E/./node_modules/react/index.js",
			repoRoot: "/repo",
			appRoot:  "apps/web",
			wantOK:   false,
		},
		{
			name:     "exclude turbopack internal",
			raw:      "turbopack:///[turbopack]/browser/dev/hmr.ts",
			repoRoot: "/repo",
			appRoot:  "apps/web",
			wantOK:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := NormalizeSourcePath(tc.raw, tc.repoRoot, tc.appRoot)
			if ok != tc.wantOK {
				t.Fatalf("ok: want %v, got %v (path=%q)", tc.wantOK, ok, got)
			}
			if ok && got != tc.wantPath {
				t.Fatalf("path: want %q, got %q", tc.wantPath, got)
			}
		})
	}
}

func TestParseVLQAndProjectChunks(t *testing.T) {
	// SourceMap v3 mapping:
	// gen line 1, col 0 -> src 0, orig line 1, col 0 ("AAAA")
	// gen line 2, col 0 -> src 0, orig line 2, col 2 ("AACE" -> genCol=0, srcIdx=+0, origLine=+1, origCol=+2)
	rawMap := `{"version":3,"sources":["webpack://_N_E/../../packages/ui/src/Button.tsx"],"mappings":"AAAA;AACE"}`
	sm, err := Parse([]byte(rawMap))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}

	src1, l1, c1, ok1 := sm.OriginalPositionFor(1, 0)
	if !ok1 || src1 != "webpack://_N_E/../../packages/ui/src/Button.tsx" || l1 != 1 || c1 != 0 {
		t.Fatalf("line 1 lookup mismatch: (%q, %d, %d, %v)", src1, l1, c1, ok1)
	}
	src2, l2, c2, ok2 := sm.OriginalPositionFor(2, 0)
	if !ok2 || src2 != "webpack://_N_E/../../packages/ui/src/Button.tsx" || l2 != 2 || c2 != 2 {
		t.Fatalf("line 2 lookup mismatch: (%q, %d, %d, %v)", src2, l2, c2, ok2)
	}

	// Build a Canonical Source Grid for packages/ui/src/Button.tsx
	origTSX := "export function Button() {\n  return 'ok';\n}\n"
	ir := model.NewCoverageIR("/repo")
	ir.Files["packages/ui/src/Button.tsx"] = astgrid.ScanSource("packages/ui/src/Button.tsx", "@acme/ui", []byte(origTSX))

	// Simulated compiled JS with inline data URI sourcemap
	encodedMap := base64.StdEncoding.EncodeToString([]byte(rawMap))
	compiledJS := "function Button(){\n  return 'ok';\n}\n//# sourceMappingURL=data:application/json;base64," + encodedMap

	cm := merger.NewChunkMerger()
	cm.AddScript("Desktop Chrome", model.EnvCSR, merger.V8ScriptCoverage{
		URL:    "http://localhost:3000/_next/static/chunks/ui.js",
		Source: compiledJS,
		Functions: []merger.V8Function{{
			FunctionName: "Button",
			Ranges:       []merger.V8Range{{StartOffset: 0, EndOffset: 34, Count: 3}},
		}},
	})
	cm.AddScript("Mobile Chrome", model.EnvSSR, merger.V8ScriptCoverage{
		URL:    "http://localhost:3000/_next/static/chunks/ui.js",
		Source: compiledJS,
		Functions: []merger.V8Function{{
			FunctionName: "Button",
			Ranges:       []merger.V8Range{{StartOffset: 0, EndOffset: 34, Count: 2}},
		}},
	})

	ProjectChunks(cm.Finalize(), ir, nil, ProjectOptions{
		MonorepoRoot: "/repo",
		AppRoot:      "apps/web",
	})

	fc := ir.Files["packages/ui/src/Button.tsx"]
	if fc.Lines[1]["Desktop Chrome"].CSR != 3 || fc.Lines[1]["Mobile Chrome"].SSR != 2 {
		t.Fatalf("unexpected projected counts on line 1: %+v", fc.Lines[1])
	}
	if fc.Lines[2]["Desktop Chrome"].CSR != 3 || fc.Lines[2]["Mobile Chrome"].SSR != 2 {
		t.Fatalf("unexpected projected counts on line 2: %+v", fc.Lines[2])
	}
}

func TestParseIndexedSourceMapSectionsTurbopack(t *testing.T) {
	// Next.js 16 Turbopack emits Indexed Source Maps (Source Map v3 §4.1.2) on minified single-line chunks.
	indexed := `{
		"version": 3,
		"sections": [
			{
				"offset": { "line": 0, "column": 10 },
				"map": {
					"version": 3,
					"sources": ["turbopack:///[project]/examples/nextjs-app/src/components/CounterAndAction.tsx"],
					"mappings": "AAAA,KACA"
				}
			}
		]
	}`
	sm, err := Parse([]byte(indexed))
	if err != nil {
		t.Fatalf("Parse indexed sourcemap failed: %v", err)
	}
	src1, l1, _, ok1 := sm.OriginalPositionFor(1, 10)
	if !ok1 || src1 != "turbopack:///[project]/examples/nextjs-app/src/components/CounterAndAction.tsx" || l1 != 1 {
		t.Fatalf("section offset col 10 mismatch: (%q, %d, %v)", src1, l1, ok1)
	}
	src2, l2, _, ok2 := sm.OriginalPositionFor(1, 15)
	if !ok2 || src2 != "turbopack:///[project]/examples/nextjs-app/src/components/CounterAndAction.tsx" || l2 != 2 {
		t.Fatalf("section offset col 15 mismatch: (%q, %d, %v)", src2, l2, ok2)
	}

	if _, ok := NormalizeSourcePath("http://127.0.0.1:43211/", "/repo", "examples/nextjs-app"); ok {
		t.Fatal("expected http:// URL to be excluded")
	}
	if _, ok := NormalizeSourcePath("turbopack:///[project]/examples/nextjs-app/src/app/data:ed221e <text/javascript>", "/repo", "examples/nextjs-app"); ok {
		t.Fatal("expected Turbopack virtual data URI to be excluded")
	}
}

func TestNormalizeSourcePathExcludesNextInternalsAndExternals(t *testing.T) {
	if _, ok := NormalizeSourcePath("webpack://next/./dist/esm/server/app-render/app-render.js", "/repo", "apps/web"); ok {
		t.Fatal("expected webpack://next/ namespace to be excluded")
	}
	if _, ok := NormalizeSourcePath(`external commonjs "next/dist/compiled/react"`, "/repo", "apps/web"); ok {
		t.Fatal("expected webpack external module to be excluded")
	}
	if _, ok := NormalizeSourcePathWithMapDir("../../src/server/base-server.ts", "/repo", "apps/web", "/repo/node_modules/next/dist/server"); ok {
		t.Fatal("expected relative path inside node_modules mapDir to be excluded")
	}
}

func TestOffsetIndexUTF16WithJapaneseAndEmoji(t *testing.T) {
	// "あいう" is 3 UTF-16 code units (9 UTF-8 bytes), "🚀" is 2 UTF-16 code units (4 UTF-8 bytes).
	src := "const s = 'あいう🚀';\nconst x = 1;\n"
	oi := NewOffsetIndex(src)
	// Line 1 has: "const s = '" (11) + "あいう" (3) + "🚀" (2) + "';" (2) + "\n" (1) = 19 UTF-16 units
	line, col := oi.PositionFor(19)
	if line != 2 || col != 0 {
		t.Fatalf("expected UTF-16 offset 19 to be line 2 col 0, got line %d col %d", line, col)
	}
	if got := oi.OffsetFor(2, 0); got != 19 {
		t.Fatalf("expected OffsetFor(2, 0) = 19, got %d", got)
	}

	// Verify NewOffsetIndexFromLineLengths matches Node.js source-map-cache format.
	oiLL := NewOffsetIndexFromLineLengths([]int{18, 12})
	if got := oiLL.OffsetFor(2, 0); got != 19 {
		t.Fatalf("expected lineLengths OffsetFor(2, 0) = 19, got %d", got)
	}
}

func TestProjectChunksDoesNotContaminateUncoveredAdjacentRangeAndEnforcesInclude(t *testing.T) {
	// Line 1 (col 0): executed (count=1)
	// Line 2 (col 0): uncovered branch (count=0, e.g. redirect())
	// Line 3 (col 0): executed (count=1)
	// Mappings: gen(1,0)->orig(1,0), gen(2,0)->orig(2,0), gen(3,0)->orig(3,0)
	rawMap := `{"version":3,"sources":["webpack://_N_E/./src/page.tsx","webpack://_N_E/./src/outside.js"],"mappings":"AAAA;AACA;AACA"}`
	compiledJS := "if (ok) {\nredirect();\n}\nreturn 1;\n"

	ir := model.NewCoverageIR("/repo")
	ir.Files["apps/web/src/page.tsx"] = astgrid.ScanSource("apps/web/src/page.tsx", "@acme/web", []byte("if (ok) {\n  redirect();\n}\nreturn 1;\n"))

	cm := merger.NewChunkMerger()
	cm.AddScript("Desktop Chrome", model.EnvSSR, merger.V8ScriptCoverage{
		URL:          "file:///repo/apps/web/.next/server/app/page.js",
		Source:       compiledJS,
		SourceMapRaw: rawMap,
		Functions: []merger.V8Function{{
			FunctionName: "Page",
			Ranges: []merger.V8Range{
				{StartOffset: 0, EndOffset: len(compiledJS), Count: 1},
				// Uncovered inner range covering `redirect();\n` (offsets 10..22)
				{StartOffset: 10, EndOffset: 22, Count: 0},
			},
		}},
	})

	ProjectChunks(cm.Finalize(), ir, nil, ProjectOptions{
		MonorepoRoot: "/repo",
		AppRoot:      "apps/web",
		HasInclude:   true,
	})

	fc := ir.Files["apps/web/src/page.tsx"]
	if fc.Lines[1]["Desktop Chrome"].SSR != 1 {
		t.Fatalf("expected line 1 to have SSR=1, got %+v", fc.Lines[1])
	}
	if fc.Lines[2]["Desktop Chrome"].SSR != 0 {
		t.Fatalf("expected uncovered line 2 (redirect) to stay SSR=0, got %+v", fc.Lines[2])
	}
	if _, exists := ir.Files["apps/web/src/outside.js"]; exists {
		t.Fatalf("expected out-of-include file to be discarded when HasInclude=true")
	}
}
