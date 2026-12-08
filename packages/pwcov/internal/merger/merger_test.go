package merger

import (
	"sync"
	"testing"

	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/model"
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
