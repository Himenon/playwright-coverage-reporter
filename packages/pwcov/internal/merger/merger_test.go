package merger

import (
	"sync"
	"testing"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/testutil"
)

func TestFlattenScriptRangesNestedOverridesOuter(t *testing.T) {
	// Outer block [0, 100) executed 5 times.
	// Inner if-branch [20, 60) executed 0 times (uncovered hole!).
	// Inner-inner callback [30, 40) executed 2 times.
	funcs := []V8Function{
		{
			FunctionName:    "outer",
			IsBlockCoverage: true,
			Ranges: []V8Range{
				{StartOffset: 0, EndOffset: 100, Count: 5},
				{StartOffset: 20, EndOffset: 60, Count: 0},
				{StartOffset: 30, EndOffset: 40, Count: 2},
			},
		},
	}

	got := FlattenScriptRanges(funcs)
	want := []V8Range{
		{StartOffset: 0, EndOffset: 20, Count: 5},
		{StartOffset: 20, EndOffset: 30, Count: 0},
		{StartOffset: 30, EndOffset: 40, Count: 2},
		{StartOffset: 40, EndOffset: 60, Count: 0},
		{StartOffset: 60, EndOffset: 100, Count: 5},
	}

	if len(got) != len(want) {
		t.Fatalf("expected %d ranges, got %d: %+v", len(want), len(got), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("range[%d]: want %+v, got %+v", i, want[i], got[i])
		}
	}
}

func TestChunkMergerMergesAcrossProjectsAndEnvsConcurrently(t *testing.T) {
	cm := NewChunkMerger()
	var wg sync.WaitGroup

	// 10 concurrent Desktop CSR observations and 5 Mobile SSR observations for the SAME chunk.
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cm.AddScript("Desktop Chrome", model.EnvCSR, V8ScriptCoverage{
				URL:        "http://localhost:3000/_next/static/chunks/app/page.js",
				SourceHash: "hash1",
				Functions: []V8Function{{
					FunctionName: "Page",
					Ranges: []V8Range{
						{StartOffset: 0, EndOffset: 100, Count: 1},
						{StartOffset: 50, EndOffset: 80, Count: 0},
					},
				}},
			})
		}()
	}

	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cm.AddScript("Mobile Chrome", model.EnvSSR, V8ScriptCoverage{
				URL:        "http://localhost:3000/_next/static/chunks/app/page.js",
				SourceHash: "hash1",
				Functions: []V8Function{{
					FunctionName: "Page",
					Ranges: []V8Range{
						{StartOffset: 0, EndOffset: 100, Count: 2},
						{StartOffset: 50, EndOffset: 80, Count: 1},
					},
				}},
			})
		}()
	}
	wg.Wait()

	chunks := cm.Finalize()
	if len(chunks) != 1 {
		t.Fatalf("expected exactly 1 deduplicated chunk, got %d", len(chunks))
	}

	segs := chunks[0].Segments
	if len(segs) != 3 {
		t.Fatalf("expected 3 segments ([0,50), [50,80), [80,100)), got %d: %+v", len(segs), segs)
	}

	// [0, 50): Desktop CSR=10, Mobile SSR=10
	if segs[0].Counts["Desktop Chrome"].CSR != 10 || segs[0].Counts["Mobile Chrome"].SSR != 10 {
		t.Fatalf("unexpected counts on [0,50): %+v", segs[0].Counts)
	}
	// [50, 80): Desktop CSR=0, Mobile SSR=5
	if segs[1].Counts["Desktop Chrome"].CSR != 0 || segs[1].Counts["Mobile Chrome"].SSR != 5 {
		t.Fatalf("unexpected counts on [50,80): %+v", segs[1].Counts)
	}
	// [80, 100): Desktop CSR=10, Mobile SSR=10
	if segs[2].Counts["Desktop Chrome"].CSR != 10 || segs[2].Counts["Mobile Chrome"].SSR != 10 {
		t.Fatalf("unexpected counts on [80,100): %+v", segs[2].Counts)
	}
}

func TestAddScriptForTestRecordsPerTestFunctionHits(t *testing.T) {
	t.Run("テストケースを指定して取り込んだ関数の実行回数は、テストケースごとに分かれて残る", func(t *testing.T) {
		var cm *ChunkMerger = NewChunkMerger()
		var script V8ScriptCoverage = V8ScriptCoverage{
			URL:        "http://localhost/app.js",
			SourceHash: "h1",
			Functions: []V8Function{
				{FunctionName: "", Ranges: []V8Range{{StartOffset: 0, EndOffset: 100, Count: 1}}},
				{FunctionName: "save", Ranges: []V8Range{{StartOffset: 10, EndOffset: 40, Count: 2}}},
				{FunctionName: "remove", Ranges: []V8Range{{StartOffset: 50, EndOffset: 90, Count: 0}}},
			},
		}
		cm.AddScriptForTest("Desktop Chrome", model.EnvCSR, 0, script)
		cm.AddScriptForTest("Desktop Chrome", model.EnvCSR, 1, script)
		// テストケースを指定しない取り込み（worker 単位のフィクスチャなど）は、合計だけに加わる。
		cm.AddScript("Desktop Chrome", model.EnvCSR, script)

		var chunks []*MergedChunk = cm.Finalize()
		var save MergedFunction = chunks[0].Functions[0]
		var remove MergedFunction = chunks[0].Functions[1]

		testutil.Equal(t, save.FunctionName, "save", "1 件目の関数の名前")
		testutil.Equal(t, save.Counts["Desktop Chrome"].CSR, uint64(6), "save の実行回数の合計")
		testutil.DeepEqual(t, save.TestHits, []model.TestHit{{Test: 0, CSR: 2}, {Test: 1, CSR: 2}}, "save のテストケースごとの実行回数")
		testutil.Equal(t, remove.FunctionName, "remove", "2 件目の関数の名前")
		testutil.Equal(t, len(remove.TestHits), 0, "一度も実行されなかった remove のテストケースごとの記録の件数")
	})
}
