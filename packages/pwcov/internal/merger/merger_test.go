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

// appScript は、共有する Page の 1 件のスクリプトの実行記録を作る。関数の入れ子は次のとおり。
//
//	スクリプト全体 (0-200)
//	├─ renderList (10-100)   内側に分岐 (40-50) と onRowClick (60-90) を持つ
//	├─ formatPrice (110-150) 内側に pad (120-140) を持つ
//	└─ unusedHelper (160-190)
func appScript(functions []V8Function) V8ScriptCoverage {
	return V8ScriptCoverage{URL: "http://localhost/app.js", SourceHash: "h1", Functions: functions}
}

func TestFollowUpRecordOmittingUnexecutedFunctions(t *testing.T) {
	// 1 回目の記録: ページの読み込みで、スクリプト全体と renderList が実行された。全部の関数が入る。
	var firstRecord V8ScriptCoverage = appScript([]V8Function{
		{FunctionName: "", Ranges: []V8Range{{StartOffset: 0, EndOffset: 200, Count: 1}}},
		{FunctionName: "renderList", Ranges: []V8Range{{StartOffset: 10, EndOffset: 100, Count: 1}, {StartOffset: 40, EndOffset: 50, Count: 0}}},
		{FunctionName: "onRowClick", Ranges: []V8Range{{StartOffset: 60, EndOffset: 90, Count: 0}}},
		{FunctionName: "formatPrice", Ranges: []V8Range{{StartOffset: 110, EndOffset: 150, Count: 0}}},
		{FunctionName: "pad", Ranges: []V8Range{{StartOffset: 120, EndOffset: 140, Count: 0}}},
		{FunctionName: "unusedHelper", Ranges: []V8Range{{StartOffset: 160, EndOffset: 190, Count: 0}}},
	})
	// 2 回目の記録（V8 が返すそのままの形）: onRowClick が 2 回、formatPrice が 1 回実行された。
	var secondRecordComplete V8ScriptCoverage = appScript([]V8Function{
		{FunctionName: "", Ranges: []V8Range{{StartOffset: 0, EndOffset: 200, Count: 0}}},
		{FunctionName: "renderList", Ranges: []V8Range{{StartOffset: 10, EndOffset: 100, Count: 0}}},
		{FunctionName: "onRowClick", Ranges: []V8Range{{StartOffset: 60, EndOffset: 90, Count: 2}}},
		{FunctionName: "formatPrice", Ranges: []V8Range{{StartOffset: 110, EndOffset: 150, Count: 1}}},
		{FunctionName: "pad", Ranges: []V8Range{{StartOffset: 120, EndOffset: 140, Count: 0}}},
		{FunctionName: "unusedHelper", Ranges: []V8Range{{StartOffset: 160, EndOffset: 190, Count: 0}}},
	})

	t.Run("2 回目の記録から、自分も外側の関数も実行されていない関数を省いても、区間ごとの実行回数と関数ごとの実行回数は省かない場合と一致する", func(t *testing.T) {
		// Fixture が書く形: 実行された関数（onRowClick, formatPrice）と、実行された関数の内側の関数（pad）だけ。
		var secondRecordReduced V8ScriptCoverage = appScript([]V8Function{
			{FunctionName: "onRowClick", Ranges: []V8Range{{StartOffset: 60, EndOffset: 90, Count: 2}}},
			{FunctionName: "formatPrice", Ranges: []V8Range{{StartOffset: 110, EndOffset: 150, Count: 1}}},
			{FunctionName: "pad", Ranges: []V8Range{{StartOffset: 120, EndOffset: 140, Count: 0}}},
		})

		var complete *ChunkMerger = NewChunkMerger()
		complete.AddScriptForTest("Desktop Chrome", model.EnvCSR, 0, firstRecord)
		complete.AddScriptForTest("Desktop Chrome", model.EnvCSR, 1, secondRecordComplete)
		var reduced *ChunkMerger = NewChunkMerger()
		reduced.AddScriptForTest("Desktop Chrome", model.EnvCSR, 0, firstRecord)
		reduced.AddScriptForTest("Desktop Chrome", model.EnvCSR, 1, secondRecordReduced)

		testutil.DeepEqual(t, reduced.Finalize(), complete.Finalize(), "関数を省いた記録を取り込んだ結果")
	})

	t.Run("実行された関数の内側にある実行されていない関数まで省くと、内側の関数の区間に外側の関数の実行回数が加わる（Fixture が内側の関数を省かない理由）", func(t *testing.T) {
		var secondRecordWithoutPad V8ScriptCoverage = appScript([]V8Function{
			{FunctionName: "onRowClick", Ranges: []V8Range{{StartOffset: 60, EndOffset: 90, Count: 2}}},
			{FunctionName: "formatPrice", Ranges: []V8Range{{StartOffset: 110, EndOffset: 150, Count: 1}}},
		})
		var cm *ChunkMerger = NewChunkMerger()
		cm.AddScriptForTest("Desktop Chrome", model.EnvCSR, 0, firstRecord)
		cm.AddScriptForTest("Desktop Chrome", model.EnvCSR, 1, secondRecordWithoutPad)

		var segmentsOverPad []AtomicRange
		for _, seg := range cm.Finalize()[0].Segments {
			segmentsOverPad = append(segmentsOverPad, segmentCoveringPadOrNothing(seg)...)
		}
		testutil.Equal(t, len(segmentsOverPad), 1, "pad の範囲 (120-140) を含む区間の件数")
		testutil.Equal(t, segmentsOverPad[0].Counts["Desktop Chrome"].CSR, uint64(1), "一度も実行されていない pad の範囲に加わった実行回数")
	})

	t.Run("実行された関数の内側にある実行されていない関数を残した記録では、内側の関数の区間の実行回数は 0 のまま残る", func(t *testing.T) {
		var secondRecordWithPad V8ScriptCoverage = appScript([]V8Function{
			{FunctionName: "onRowClick", Ranges: []V8Range{{StartOffset: 60, EndOffset: 90, Count: 2}}},
			{FunctionName: "formatPrice", Ranges: []V8Range{{StartOffset: 110, EndOffset: 150, Count: 1}}},
			{FunctionName: "pad", Ranges: []V8Range{{StartOffset: 120, EndOffset: 140, Count: 0}}},
		})
		var cm *ChunkMerger = NewChunkMerger()
		cm.AddScriptForTest("Desktop Chrome", model.EnvCSR, 0, firstRecord)
		cm.AddScriptForTest("Desktop Chrome", model.EnvCSR, 1, secondRecordWithPad)

		var segmentsOverPad []AtomicRange
		for _, seg := range cm.Finalize()[0].Segments {
			segmentsOverPad = append(segmentsOverPad, segmentCoveringPadOrNothing(seg)...)
		}
		testutil.Equal(t, len(segmentsOverPad), 1, "pad の範囲 (120-140) を含む区間の件数")
		testutil.Equal(t, segmentsOverPad[0].Counts["Desktop Chrome"].CSR, uint64(0), "一度も実行されていない pad の範囲の実行回数")
	})
}

// segmentCoveringPadOrNothing は、区間が pad の範囲 (120-140) を含むときだけ、その区間を 1 件返す。
func segmentCoveringPadOrNothing(seg AtomicRange) []AtomicRange {
	var segmentsByMatch map[bool][]AtomicRange = map[bool][]AtomicRange{true: {seg}, false: nil}
	return segmentsByMatch[seg.StartOffset <= 120 && seg.EndOffset >= 140]
}
