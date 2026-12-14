package sourcemap

import (
	"strings"
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/astgrid"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/merger"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/testutil"
)

// itemsSource is the application source: one function called by the tests, one never called.
// Both declarations spread their parameters over lines.
const itemsSource = `export const fetchItems = async (
  id: string,
): Promise<string> => {
  const value = await load(id);
  return value;
};

export const unusedItems = async (
  id: string,
): Promise<string> => {
  return id;
};
`

// otherSource is a module the bundler places right before itemsSource in the same chunk.
const otherSource = "export const other = () => 1;\n"

// bundledItemsJS imitates a minified bundle: the bundler renamed fetchItems to `f` and unusedItems
// to `u`, wrapped the module in a module factory (line 1 to line 7), and added an export getter `()=>f`.
var bundledItemsJS = strings.Join([]string{
	`15787:(m)=>{`,
	`let f=async e=>{`,
	`let t=await load(e);`,
	`return t};`,
	`let u=async e=>{`,
	`return e};`,
	`m.s("fetchItems",()=>f)}`,
}, "\n") + "\n"

// bundledItemsMap maps bundledItemsJS back to the two sources. The module factory starts at the end
// of otherSource (where a bundler's SourceMap commonly sends the wrapper's first character) and
// ends in itemsSource; the export getter maps onto the declaration line of fetchItems.
var bundledItemsMap = &SourceMap{
	Sources: []string{"webpack://_N_E/./src/items.ts", "webpack://_N_E/./src/other.ts"},
	Lines: [][]Mapping{
		{{GenCol: 0, SrcIdx: 1, OrigLine: 1, OrigCol: 0}},
		{{GenCol: 0, SrcIdx: 0, OrigLine: 1, OrigCol: 7}, {GenCol: 6, SrcIdx: 0, OrigLine: 1, OrigCol: 26}, {GenCol: 12, SrcIdx: 0, OrigLine: 2, OrigCol: 2}},
		{{GenCol: 0, SrcIdx: 0, OrigLine: 4, OrigCol: 2}},
		{{GenCol: 0, SrcIdx: 0, OrigLine: 5, OrigCol: 2}, {GenCol: 9, SrcIdx: 0, OrigLine: 6, OrigCol: 0}},
		{{GenCol: 0, SrcIdx: 0, OrigLine: 8, OrigCol: 7}, {GenCol: 6, SrcIdx: 0, OrigLine: 8, OrigCol: 27}},
		{{GenCol: 0, SrcIdx: 0, OrigLine: 11, OrigCol: 2}, {GenCol: 9, SrcIdx: 0, OrigLine: 12, OrigCol: 0}},
		{{GenCol: 0, SrcIdx: 0, OrigLine: 1, OrigCol: 7}, {GenCol: 17, SrcIdx: 0, OrigLine: 1, OrigCol: 13}},
	},
}

// bundledItemsFunctions returns the V8 functions of bundledItemsJS. fetchCalls is how many times
// `f` (fetchItems) ran; the module factory and the export getter ran once.
func bundledItemsFunctions(fetchCalls uint64) []merger.V8Function {
	oi := NewOffsetIndex(bundledItemsJS)
	return []merger.V8Function{
		{FunctionName: "15787", Ranges: []merger.V8Range{{StartOffset: 0, EndOffset: oi.LineEndOffset(7), Count: 1}}},
		{FunctionName: "f", Ranges: []merger.V8Range{{StartOffset: oi.OffsetFor(2, 6), EndOffset: oi.OffsetFor(4, 10), Count: fetchCalls}}},
		{FunctionName: "u", Ranges: []merger.V8Range{{StartOffset: oi.OffsetFor(5, 6), EndOffset: oi.OffsetFor(6, 10), Count: 0}}},
		{FunctionName: "", Ranges: []merger.V8Range{{StartOffset: oi.OffsetFor(7, 17), EndOffset: oi.OffsetFor(7, 22), Count: 1}}},
	}
}

// newItemsIR returns an IR holding the scanned itemsSource and otherSource.
func newItemsIR() *model.CoverageIR {
	ir := model.NewCoverageIR("/repo")
	ir.Files["apps/web/src/items.ts"] = astgrid.ScanSource("apps/web/src/items.ts", "@acme/web", []byte(itemsSource))
	ir.Files["apps/web/src/other.ts"] = astgrid.ScanSource("apps/web/src/other.ts", "@acme/web", []byte(otherSource))
	return ir
}

// functionCounts returns each function's SSR count for the Playwright project "[Server]", by name.
func functionCounts(fc *model.FileCoverage) map[string]uint64 {
	counts := make(map[string]uint64, len(fc.Functions))
	for _, fn := range fc.Functions {
		counts[fn.Name] = fn.Counts["[Server]"].SSR
	}
	return counts
}

func TestProjectChunksMatchesFunctionsByPosition(t *testing.T) {
	rawMap := encodeTestSourceMap(bundledItemsMap)
	options := ProjectOptions{MonorepoRoot: "/repo", AppRoot: "apps/web", HasInclude: true}

	t.Run("バンドラーが短縮した名前の関数の実行回数は、位置が一致する元の関数に入り、関数の一覧には元の関数だけが残る", func(t *testing.T) {
		ir := newItemsIR()
		cm := merger.NewChunkMerger()
		cm.AddScript("[Server]", model.EnvSSR, merger.V8ScriptCoverage{
			URL: "file:///repo/apps/web/.next/server/chunks/items.js", Source: bundledItemsJS, SourceMapRaw: rawMap,
			Functions: bundledItemsFunctions(3),
		})

		ProjectChunks(cm.Finalize(), ir, nil, options)

		testutil.DeepEqual(t, functionCounts(ir.Files["apps/web/src/items.ts"]), map[string]uint64{"fetchItems": 3, "unusedItems": 0}, "items.ts の関数ごとの実行回数")
		testutil.DeepEqual(t, functionCounts(ir.Files["apps/web/src/other.ts"]), map[string]uint64{"other": 0}, "other.ts の関数ごとの実行回数")
	})

	t.Run("宣言行には関数の実行回数が入り、呼ばれていない関数の宣言行はモジュールの読み込みで実行済みにならない", func(t *testing.T) {
		ir := newItemsIR()
		cm := merger.NewChunkMerger()
		cm.AddScript("[Server]", model.EnvSSR, merger.V8ScriptCoverage{
			URL: "file:///repo/apps/web/.next/server/chunks/items.js", Source: bundledItemsJS, SourceMapRaw: rawMap,
			Functions: bundledItemsFunctions(3),
		})

		ProjectChunks(cm.Finalize(), ir, nil, options)

		fc := ir.Files["apps/web/src/items.ts"]
		testutil.Equal(t, fc.Lines[1]["[Server]"].SSR, uint64(3), "fetchItems の宣言行（1 行目）の実行回数")
		testutil.Equal(t, fc.Lines[8]["[Server]"].SSR, uint64(0), "unusedItems の宣言行（8 行目）の実行回数")
	})

	t.Run("モジュールを包む関数と export を読み出す関数はどの関数にも対応付けず、対応付けなかった件数として数える", func(t *testing.T) {
		ir := newItemsIR()
		cm := merger.NewChunkMerger()
		cm.AddScript("[Server]", model.EnvSSR, merger.V8ScriptCoverage{
			URL: "file:///repo/apps/web/.next/server/chunks/items.js", Source: bundledItemsJS, SourceMapRaw: rawMap,
			Functions: bundledItemsFunctions(3),
		})

		stats := ProjectChunks(cm.Finalize(), ir, nil, options)

		testutil.Equal(t, stats.FunctionsUnmatched, 2, "対応付けなかった V8 の関数の件数")
		testutil.Equal(t, stats.FunctionsUnmatchedExecuted, 2, "対応付けなかった V8 の関数のうち実行された件数")
	})

	t.Run("同じ関数を含む 2 つのチャンクの実行回数は合計する", func(t *testing.T) {
		ir := newItemsIR()
		cm := merger.NewChunkMerger()
		cm.AddScript("[Server]", model.EnvSSR, merger.V8ScriptCoverage{
			URL: "file:///repo/apps/web/.next/server/app/news/page.js", Source: bundledItemsJS, SourceMapRaw: rawMap,
			Functions: bundledItemsFunctions(3),
		})
		cm.AddScript("[Server]", model.EnvSSR, merger.V8ScriptCoverage{
			URL: "file:///repo/apps/web/.next/server/app/custom/page.js", Source: bundledItemsJS + "\n", SourceMapRaw: rawMap,
			Functions: bundledItemsFunctions(2),
		})

		ProjectChunks(cm.Finalize(), ir, nil, options)

		testutil.Equal(t, functionCounts(ir.Files["apps/web/src/items.ts"])["fetchItems"], uint64(5), "fetchItems の実行回数")
	})

	t.Run("1 つのチャンクで同じ関数に 2 つの V8 の関数が対応するとき（コンパイラーが作る包む関数と元の関数）、大きいほうの実行回数を使う", func(t *testing.T) {
		ir := newItemsIR()
		oi := NewOffsetIndex(bundledItemsJS)
		functions := append(bundledItemsFunctions(3), merger.V8Function{
			FunctionName: "fetchItemsWrapper",
			Ranges:       []merger.V8Range{{StartOffset: oi.OffsetFor(2, 0), EndOffset: oi.OffsetFor(4, 10), Count: 0}},
		})
		cm := merger.NewChunkMerger()
		cm.AddScript("[Server]", model.EnvSSR, merger.V8ScriptCoverage{
			URL: "file:///repo/apps/web/.next/server/chunks/items.js", Source: bundledItemsJS, SourceMapRaw: rawMap,
			Functions: functions,
		})

		ProjectChunks(cm.Finalize(), ir, nil, options)

		testutil.Equal(t, functionCounts(ir.Files["apps/web/src/items.ts"])["fetchItems"], uint64(3), "fetchItems の実行回数")
	})
}

func TestMatchScannedFunction(t *testing.T) {
	// The scanned functions of itemsSource: fetchItems (head lines 1-3, body to line 6) and
	// unusedItems (head lines 8-10, body to line 12).
	functions := astgrid.ScanSource("src/items.ts", "root", []byte(itemsSource)).Functions

	type matchResult struct {
		Index int
		OK    bool
	}
	match := func(v8 v8FunctionPosition) matchResult {
		index, ok := matchScannedFunction(functions, v8)
		return matchResult{Index: index, OK: ok}
	}

	t.Run("始まりが宣言の頭（1 行目から 3 行目）にあり、終わりが本体の中にある V8 の関数は fetchItems に対応する", func(t *testing.T) {
		testutil.DeepEqual(t, match(v8FunctionPosition{startLine: 2, endLine: 6}), matchResult{Index: 0, OK: true}, "照合の結果")
	})

	t.Run("始まりが本体の中（4 行目）にある V8 の関数はどの関数にも対応しない", func(t *testing.T) {
		testutil.DeepEqual(t, match(v8FunctionPosition{startLine: 4, endLine: 5}), matchResult{Index: -1, OK: false}, "照合の結果")
	})

	t.Run("終わりが関数の終わり（6 行目）より後にある V8 の関数は対応しない", func(t *testing.T) {
		testutil.DeepEqual(t, match(v8FunctionPosition{startLine: 1, endLine: 12}), matchResult{Index: -1, OK: false}, "照合の結果")
	})

	t.Run("始まりも終わりも宣言の頭の中にある V8 の関数（export を読み出す関数）は対応しない", func(t *testing.T) {
		testutil.DeepEqual(t, match(v8FunctionPosition{startLine: 1, endLine: 1}), matchResult{Index: -1, OK: false}, "照合の結果")
	})

	t.Run("終わりが別のファイルに対応する V8 の関数（モジュールを包む関数）は対応しない", func(t *testing.T) {
		testutil.DeepEqual(t, match(v8FunctionPosition{startLine: 1, endLine: 6, endOtherSource: true}), matchResult{Index: -1, OK: false}, "照合の結果")
	})

	t.Run("終わりの位置に対応がない V8 の関数は、始まりの位置だけで照合する", func(t *testing.T) {
		testutil.DeepEqual(t, match(v8FunctionPosition{startLine: 8, endLine: 8, endUnknown: true}), matchResult{Index: 1, OK: true}, "照合の結果")
	})
}
