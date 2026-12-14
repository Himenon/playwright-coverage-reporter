package merger

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"sync"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
)

// IsOwnPluginScriptURL returns true when rawURL points to @himenon/playwright-coverage-reporter's
// own runtime files (such as `bin/register.cjs`, `bin/pwcov.mjs`, or `dist/*`), even when loaded
// from a local workspace, tarball, or symlink outside `node_modules/`.
func IsOwnPluginScriptURL(rawURL string) bool {
	s := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(rawURL), "\\", "/"))
	if s == "" {
		return false
	}
	if q := strings.IndexAny(s, "?#"); q >= 0 {
		s = s[:q]
	}
	if strings.Contains(s, "/@himenon/playwright-coverage-reporter/") ||
		strings.Contains(s, "@himenon+playwright-coverage-reporter") ||
		strings.Contains(s, "/playwright-coverage-reporter/bin/") ||
		strings.Contains(s, "/playwright-coverage-reporter/dist/") ||
		strings.HasSuffix(s, "/packages/playwright/bin/register.cjs") ||
		strings.HasSuffix(s, "/packages/playwright/bin/pwcov.mjs") ||
		strings.Contains(s, "/packages/playwright/dist/") {
		return true
	}
	return false
}

// V8Range mirrors CDP Profiler.CoverageRange.
type V8Range struct {
	StartOffset int    `json:"startOffset"`
	EndOffset   int    `json:"endOffset"`
	Count       uint64 `json:"count"`
}

// V8Function mirrors CDP Profiler.FunctionCoverage.
type V8Function struct {
	FunctionName    string    `json:"functionName"`
	Ranges          []V8Range `json:"ranges"`
	IsBlockCoverage bool      `json:"isBlockCoverage"`
}

// V8ScriptCoverage mirrors CDP Profiler.ScriptCoverage plus optional source/map metadata.
type V8ScriptCoverage struct {
	ScriptID     string       `json:"scriptId"`
	URL          string       `json:"url"`
	Functions    []V8Function `json:"functions"`
	Source       string       `json:"source,omitempty"`
	SourceHash   string       `json:"sourceHash,omitempty"`
	SourceMapURL string       `json:"sourceMapUrl,omitempty"`
	SourceMapRaw string       `json:"sourceMapRaw,omitempty"`
	LineLengths  []int        `json:"lineLengths,omitempty"`
}

// AtomicRange is a non-overlapping byte interval [StartOffset, EndOffset) carrying
// per-PlaywrightProject and per-Env (CSR/SSR) execution counts.
type AtomicRange struct {
	StartOffset int
	EndOffset   int
	Counts      model.ProjectCounts
}

// MergedFunction holds pre-merged V8 function-level execution counts (from V8 FunctionCoverage ranges[0]).
type MergedFunction struct {
	FunctionName string
	StartOffset  int
	EndOffset    int
	Counts       model.ProjectCounts
	// TestHits holds per-test execution counts (sorted by test index) when the observation
	// was tagged with a test case. It travels with the function through the single
	// per-chunk SourceMap resolution, so per-test attribution stays O(N_chunks).
	TestHits []model.TestHit
}

// MergedChunk holds all pre-merged V8 execution intervals for one unique compiled script chunk.
// SourceMap resolution runs ONCE per MergedChunk (O(N_chunks)), never per test (O(N_tests)).
type MergedChunk struct {
	Key          string
	URL          string
	SourceHash   string
	Source       string
	SourceMapURL string
	SourceMapRaw string
	LineLengths  []int
	Segments     []AtomicRange
	Functions    []MergedFunction
}

// ChunkMerger safely accumulates V8 ScriptCoverage payloads from concurrent tests/workers
// and merges them per unique (URL, ContentHash) before SourceMap resolution.
type ChunkMerger struct {
	mu     sync.Mutex
	chunks map[string]*chunkAccumulator
}

type funcKey struct {
	start int
	end   int
}

type chunkAccumulator struct {
	url          string
	sourceHash   string
	source       string
	sourceMapURL string
	sourceMapRaw string
	lineLengths  []int
	entries      []scriptObservation
	functions    map[funcKey]*MergedFunction
}

type scriptObservation struct {
	playwrightProject string
	env               model.RuntimeEnv
	disjoint          []V8Range
}

// NewChunkMerger creates a new thread-safe ChunkMerger.
func NewChunkMerger() *ChunkMerger {
	return &ChunkMerger{
		chunks: make(map[string]*chunkAccumulator),
	}
}

// AddScript ingests one V8ScriptCoverage observation tagged with its Playwright project and RuntimeEnv.
func (m *ChunkMerger) AddScript(playwrightProject string, env model.RuntimeEnv, sc V8ScriptCoverage) {
	m.AddScriptForTest(playwrightProject, env, -1, sc)
}

// AddScriptForTest ingests one V8ScriptCoverage observation and, when testIndex >= 0,
// also records which test case executed each function (function-level per-test attribution).
func (m *ChunkMerger) AddScriptForTest(playwrightProject string, env model.RuntimeEnv, testIndex int, sc V8ScriptCoverage) {
	if sc.URL == "" || len(sc.Functions) == 0 {
		return
	}
	hash := sc.SourceHash
	if hash == "" && sc.Source != "" {
		sum := sha256.Sum256([]byte(sc.Source))
		hash = hex.EncodeToString(sum[:8])
	}
	key := sc.URL + "|" + hash

	flat := FlattenScriptRanges(sc.Functions)
	if len(flat) == 0 {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	acc, ok := m.chunks[key]
	if !ok {
		acc = &chunkAccumulator{
			url:          sc.URL,
			sourceHash:   hash,
			source:       sc.Source,
			sourceMapURL: sc.SourceMapURL,
			sourceMapRaw: sc.SourceMapRaw,
			lineLengths:  sc.LineLengths,
			functions:    make(map[funcKey]*MergedFunction),
		}
		m.chunks[key] = acc
	} else {
		if acc.source == "" && sc.Source != "" {
			acc.source = sc.Source
		}
		if acc.sourceMapURL == "" && sc.SourceMapURL != "" {
			acc.sourceMapURL = sc.SourceMapURL
		}
		if acc.sourceMapRaw == "" && sc.SourceMapRaw != "" {
			acc.sourceMapRaw = sc.SourceMapRaw
		}
		if len(acc.lineLengths) == 0 && len(sc.LineLengths) > 0 {
			acc.lineLengths = sc.LineLengths
		}
	}
	acc.entries = append(acc.entries, scriptObservation{
		playwrightProject: playwrightProject,
		env:               env,
		disjoint:          flat,
	})

	// Preserve V8's exact function-level execution counts (ranges[0]) so uncalled functions
	// are never falsely marked covered by outer-scope declaration lines.
	for _, fn := range sc.Functions {
		if len(fn.Ranges) == 0 {
			continue
		}
		r0 := fn.Ranges[0]
		if r0.EndOffset <= r0.StartOffset {
			continue
		}
		// Skip the synthetic top-level script wrapper (anonymous range starting at offset 0).
		if fn.FunctionName == "" && r0.StartOffset == 0 {
			continue
		}
		fk := funcKey{start: r0.StartOffset, end: r0.EndOffset}
		mf, exists := acc.functions[fk]
		if !exists {
			name := fn.FunctionName
			if name == "" {
				name = "<anonymous>"
			}
			mf = &MergedFunction{
				FunctionName: name,
				StartOffset:  r0.StartOffset,
				EndOffset:    r0.EndOffset,
				Counts:       model.ProjectCounts{},
			}
			acc.functions[fk] = mf
		} else if mf.FunctionName == "<anonymous>" && fn.FunctionName != "" {
			mf.FunctionName = fn.FunctionName
		}
		var delta model.EnvCount
		if env == model.EnvSSR {
			delta.SSR = r0.Count
		} else {
			delta.CSR = r0.Count
		}
		mf.Counts.Add(playwrightProject, delta)
		if testIndex >= 0 && r0.Count > 0 {
			mf.TestHits = append(mf.TestHits, model.TestHit{Test: testIndex, CSR: delta.CSR, SSR: delta.SSR})
		}
	}
}

// Finalize produces the deduplicated list of MergedChunks with disjoint AtomicRanges.
func (m *ChunkMerger) Finalize() []*MergedChunk {
	m.mu.Lock()
	defer m.mu.Unlock()

	keys := make([]string, 0, len(m.chunks))
	for k := range m.chunks {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]*MergedChunk, 0, len(keys))
	for _, k := range keys {
		acc := m.chunks[k]
		segments := mergeObservations(acc.entries)
		funcs := make([]MergedFunction, 0, len(acc.functions))
		for _, mf := range acc.functions {
			mf.TestHits = model.CompactTestHits(mf.TestHits)
			funcs = append(funcs, *mf)
		}
		sort.Slice(funcs, func(i, j int) bool {
			if funcs[i].StartOffset != funcs[j].StartOffset {
				return funcs[i].StartOffset < funcs[j].StartOffset
			}
			return funcs[i].EndOffset < funcs[j].EndOffset
		})
		out = append(out, &MergedChunk{
			Key:          k,
			URL:          acc.url,
			SourceHash:   acc.sourceHash,
			Source:       acc.source,
			SourceMapURL: acc.sourceMapURL,
			SourceMapRaw: acc.sourceMapRaw,
			LineLengths:  acc.lineLengths,
			Segments:     segments,
			Functions:    funcs,
		})
	}
	return out
}

// FlattenScriptRanges converts nested V8 function ranges (where inner ranges override outer
// ranges for their byte sub-span) into sorted, disjoint V8Ranges.
func FlattenScriptRanges(funcs []V8Function) []V8Range {
	var all []V8Range
	for _, fn := range funcs {
		for _, r := range fn.Ranges {
			if r.EndOffset > r.StartOffset {
				all = append(all, r)
			}
		}
	}
	if len(all) == 0 {
		return nil
	}

	// Collect unique sorted boundary points.
	pts := make([]int, 0, len(all)*2)
	for _, r := range all {
		pts = append(pts, r.StartOffset, r.EndOffset)
	}
	sort.Ints(pts)
	uniq := pts[:0]
	for _, p := range pts {
		if len(uniq) == 0 || uniq[len(uniq)-1] != p {
			uniq = append(uniq, p)
		}
	}

	// Sort ranges from widest to narrowest so narrower (inner) ranges win on overlap.
	// If two ranges have identical span, the higher count wins.
	sort.SliceStable(all, func(i, j int) bool {
		spanI := all[i].EndOffset - all[i].StartOffset
		spanJ := all[j].EndOffset - all[j].StartOffset
		if spanI != spanJ {
			return spanI > spanJ
		}
		if all[i].StartOffset != all[j].StartOffset {
			return all[i].StartOffset < all[j].StartOffset
		}
		return all[i].Count < all[j].Count
	})

	// For each elementary interval [uniq[i], uniq[i+1]), find the innermost enclosing range.
	// Since ranges are sorted widest -> narrowest, the last enclosing range is the innermost one.
	nSegs := len(uniq) - 1
	covered := make([]bool, nSegs)
	counts := make([]uint64, nSegs)

	for _, r := range all {
		startIdx := sort.SearchInts(uniq, r.StartOffset)
		endIdx := sort.SearchInts(uniq, r.EndOffset)
		for i := startIdx; i < endIdx; i++ {
			covered[i] = true
			counts[i] = r.Count
		}
	}

	// Coalesce adjacent intervals with identical counts.
	var out []V8Range
	for i := 0; i < nSegs; i++ {
		if !covered[i] {
			continue
		}
		s, e, c := uniq[i], uniq[i+1], counts[i]
		if len(out) > 0 && out[len(out)-1].EndOffset == s && out[len(out)-1].Count == c {
			out[len(out)-1].EndOffset = e
		} else {
			out = append(out, V8Range{StartOffset: s, EndOffset: e, Count: c})
		}
	}
	return out
}

func mergeObservations(obs []scriptObservation) []AtomicRange {
	if len(obs) == 0 {
		return nil
	}

	var pts []int
	for _, o := range obs {
		for _, r := range o.disjoint {
			pts = append(pts, r.StartOffset, r.EndOffset)
		}
	}
	if len(pts) == 0 {
		return nil
	}
	sort.Ints(pts)
	uniq := pts[:0]
	for _, p := range pts {
		if len(uniq) == 0 || uniq[len(uniq)-1] != p {
			uniq = append(uniq, p)
		}
	}

	nSegs := len(uniq) - 1
	segCounts := make([]model.ProjectCounts, nSegs)
	segHasData := make([]bool, nSegs)

	for _, o := range obs {
		for _, r := range o.disjoint {
			startIdx := sort.SearchInts(uniq, r.StartOffset)
			endIdx := sort.SearchInts(uniq, r.EndOffset)
			var delta model.EnvCount
			if o.env == model.EnvSSR {
				delta.SSR = r.Count
			} else {
				delta.CSR = r.Count
			}
			for i := startIdx; i < endIdx; i++ {
				segHasData[i] = true
				if segCounts[i] == nil {
					segCounts[i] = model.ProjectCounts{}
				}
				segCounts[i].Add(o.playwrightProject, delta)
			}
		}
	}

	out := make([]AtomicRange, 0, nSegs)
	for i := 0; i < nSegs; i++ {
		if !segHasData[i] {
			continue
		}
		out = append(out, AtomicRange{
			StartOffset: uniq[i],
			EndOffset:   uniq[i+1],
			Counts:      segCounts[i],
		})
	}
	return out
}
