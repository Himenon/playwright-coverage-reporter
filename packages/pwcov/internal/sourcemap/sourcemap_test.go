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

func TestV8FunctionCoverageDoesNotMarkUncalledFunctionsCovered(t *testing.T) {
	// Reproduces Finding #2: uncalledArrow & unusedMethod must remain 0 hits even though
	// their declaration lines execute in outer module scope.
	origTS := "export const calledArrow = (n: number) => n + 1;\nexport const uncalledArrow = (n: number) => n - 1;\nexport class Greeter {\n  greet() { return 'hi'; }\n  unusedMethod() { return 'no'; }\n}\n"
	ir := model.NewCoverageIR("/repo")
	ir.Files["src/fns.ts"] = astgrid.ScanSource("src/fns.ts", "root", []byte(origTS))

	// Generated JS:
	// Line 1: const calledArrow = (n) => n + 1;
	// Line 2: const uncalledArrow = (n) => n - 1;
	// Line 3: class Greeter {
	// Line 4:   greet() { return 'hi'; }
	// Line 5:   unusedMethod() { return 'no'; }
	// Line 6: }
	compiledJS := "const calledArrow = (n) => n + 1;\nconst uncalledArrow = (n) => n - 1;\nclass Greeter {\n  greet() { return 'hi'; }\n  unusedMethod() { return 'no'; }\n}\n"
	rawMap := `{"version":3,"sources":["src/fns.ts"],"mappings":"AAAA;AACA;AACA;AAEA;AACA;AACA"}`

	oi := NewOffsetIndex(compiledJS)
	cm := merger.NewChunkMerger()
	cm.AddScript("Desktop Chrome", model.EnvCSR, merger.V8ScriptCoverage{
		URL:          "http://localhost:3000/plainjs/fns.js",
		Source:       compiledJS,
		SourceMapRaw: rawMap,
		Functions: []merger.V8Function{
			// Outer module executed once
			{FunctionName: "", Ranges: []merger.V8Range{{StartOffset: 0, EndOffset: len(compiledJS), Count: 1}}},
			{FunctionName: "calledArrow", Ranges: []merger.V8Range{{StartOffset: oi.OffsetFor(1, 20), EndOffset: oi.OffsetFor(1, 32), Count: 5}}},
			{FunctionName: "uncalledArrow", Ranges: []merger.V8Range{{StartOffset: oi.OffsetFor(2, 22), EndOffset: oi.OffsetFor(2, 34), Count: 0}}},
			{FunctionName: "greet", Ranges: []merger.V8Range{{StartOffset: oi.OffsetFor(4, 2), EndOffset: oi.OffsetFor(4, 26), Count: 3}}},
			{FunctionName: "unusedMethod", Ranges: []merger.V8Range{{StartOffset: oi.OffsetFor(5, 2), EndOffset: oi.OffsetFor(5, 33), Count: 0}}},
		},
	})

	ProjectChunks(cm.Finalize(), ir, nil, ProjectOptions{MonorepoRoot: "/repo"})

	fc := ir.Files["src/fns.ts"]
	countsByName := make(map[string]uint64)
	for _, fn := range fc.Functions {
		countsByName[fn.Name] = fn.Counts["Desktop Chrome"].CSR
	}
	if countsByName["calledArrow"] != 5 {
		t.Fatalf("expected calledArrow=5, got %d (%+v)", countsByName["calledArrow"], fc.Functions)
	}
	if countsByName["uncalledArrow"] != 0 {
		t.Fatalf("expected uncalledArrow=0, got %d (%+v)", countsByName["uncalledArrow"], fc.Functions)
	}
	if countsByName["greet"] != 3 {
		t.Fatalf("expected greet=3, got %d (%+v)", countsByName["greet"], fc.Functions)
	}
	if countsByName["unusedMethod"] != 0 {
		t.Fatalf("expected unusedMethod=0, got %d (%+v)", countsByName["unusedMethod"], fc.Functions)
	}
}

func TestTrailingMappingAfterUncoveredRangeDoesNotContaminate(t *testing.T) {
	// Reproduces Finding #3: compiler emits an end-of-token mapping right at the end of an
	// uncovered 0-count range (`'yes'`), followed by `;` or ` : ` in the outer executed range.
	compiledJS := "const x = ok ? 'yes' : 'no';\n"
	// Mappings on line 1:
	// col 0 -> orig line 1 col 0 (`const x`)
	// col 15 -> orig line 2 col 2 (`'yes'`, uncovered)
	// col 20 -> orig line 2 col 7 (trailing end-of-token mapping right at ` : `, which is punctuation/whitespace!)
	// col 23 -> orig line 3 col 2 (`'no'`, executed)
	// VLQ: AAAA (0,0,0,0), eACE (+15,0,+1,+2), KAAK (+5,0,0,+5), GACK (+3,0,+1,-5 -> wait use explicit)
	// Let's construct SourceMap directly via Parse on exact VLQ:
	// 0->(1,0): AAAA
	// 15->(2,2): eACE (genCol=+15->15, src=0, origLine=+1->2, origCol=+2->2)
	// 20->(2,7): KAAK (genCol=+5->20, src=0, origLine=0->2, origCol=+5->7)
	// 23->(3,2): GACL (genCol=+3->23, src=0, origLine=+1->3, origCol=-5->2)
	rawMap := `{"version":3,"sources":["src/ternary.ts"],"mappings":"AAAA,eACE,KAAK,GACL"}`

	ir := model.NewCoverageIR("/repo")
	ir.Files["src/ternary.ts"] = astgrid.ScanSource("src/ternary.ts", "root", []byte("const x = ok\n  ? 'yes'\n  : 'no';\n"))

	cm := merger.NewChunkMerger()
	cm.AddScript("Desktop Chrome", model.EnvCSR, merger.V8ScriptCoverage{
		URL:          "http://localhost:3000/plainjs/ternary.js",
		Source:       compiledJS,
		SourceMapRaw: rawMap,
		Functions: []merger.V8Function{{
			FunctionName: "",
			Ranges: []merger.V8Range{
				{StartOffset: 0, EndOffset: len(compiledJS), Count: 1},
				// Uncovered range covering `'yes'` (offsets 15..20)
				{StartOffset: 15, EndOffset: 20, Count: 0},
			},
		}},
	})

	ProjectChunks(cm.Finalize(), ir, nil, ProjectOptions{MonorepoRoot: "/repo"})

	fc := ir.Files["src/ternary.ts"]
	if fc.Lines[2]["Desktop Chrome"].CSR != 0 {
		t.Fatalf("expected uncovered ternary line 2 ('yes') to remain 0, got %+v", fc.Lines[2])
	}
	if fc.Lines[3]["Desktop Chrome"].CSR != 1 {
		t.Fatalf("expected executed ternary line 3 ('no') to be 1, got %+v", fc.Lines[3])
	}
}

func TestNormalizeSourcePathWindowsAndCustomWorkspaceRoots(t *testing.T) {
	got, ok := NormalizeSourcePathWithOptions(`file:///C:/repo/libs/core/src/util.ts`, `C:\repo`, "apps/web", "", []string{"libs/core"})
	if !ok || got != "libs/core/src/util.ts" {
		t.Fatalf("expected Windows file URI to normalize to libs/core/src/util.ts, got (%q, %v)", got, ok)
	}

	got2, ok2 := NormalizeSourcePathWithOptions("libs/core/src/util.ts", "/repo", "apps/web", "", []string{"libs/core"})
	if !ok2 || got2 != "libs/core/src/util.ts" {
		t.Fatalf("expected custom workspace root libs/core not to be prefixed with appRoot, got (%q, %v)", got2, ok2)
	}
}
