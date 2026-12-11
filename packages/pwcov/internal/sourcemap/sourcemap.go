package sourcemap

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/merger"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/workspace"
)

// RawSourceMapSection represents a section in an Indexed Source Map (Source Map v3 §4.1.2),
// used extensively by Next.js 16 Turbopack.
type RawSourceMapSection struct {
	Offset struct {
		Line   int `json:"line"`
		Column int `json:"column"`
	} `json:"offset"`
	Map RawSourceMap `json:"map"`
}

// RawSourceMap represents standard Source Map Revision 3 JSON (both regular and indexed).
type RawSourceMap struct {
	Version        int                   `json:"version"`
	File           string                `json:"file,omitempty"`
	SourceRoot     string                `json:"sourceRoot,omitempty"`
	Sources        []string              `json:"sources"`
	SourcesContent []string              `json:"sourcesContent,omitempty"`
	Names          []string              `json:"names,omitempty"`
	Mappings       string                `json:"mappings"`
	Sections       []RawSourceMapSection `json:"sections,omitempty"`
}

// Mapping is a decoded SourceMap v3 mapping segment (0-based columns, 1-based lines).
type Mapping struct {
	GenCol   int
	SrcIdx   int
	OrigLine int // 1-based
	OrigCol  int // 0-based
}

// SourceMap holds decoded per-generated-line mappings for O(log N) lookup.
type SourceMap struct {
	Sources    []string
	SourceRoot string
	Lines      [][]Mapping // index = genLine - 1 (0-based)
}

var base64Lookup [256]int8

func init() {
	for i := range base64Lookup {
		base64Lookup[i] = -1
	}
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	for i := 0; i < len(alphabet); i++ {
		base64Lookup[alphabet[i]] = int8(i)
	}
}

// Parse decodes a SourceMap v3 JSON payload (both regular and Indexed Source Map sections).
func Parse(data []byte) (*SourceMap, error) {
	var raw RawSourceMap
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	return parseRaw(&raw)
}

func parseRaw(raw *RawSourceMap) (*SourceMap, error) {
	if raw.Version != 3 {
		return nil, errors.New("unsupported sourcemap version (expected 3)")
	}
	if len(raw.Sections) > 0 {
		sm := &SourceMap{}
		for i := range raw.Sections {
			sec := &raw.Sections[i]
			sub, err := parseRaw(&sec.Map)
			if err != nil {
				continue
			}
			srcOffset := len(sm.Sources)
			for _, s := range sub.Sources {
				if sub.SourceRoot != "" && !strings.HasPrefix(s, "webpack://") && !strings.HasPrefix(s, "turbopack://") && !strings.HasPrefix(s, "file://") {
					s = strings.TrimSuffix(sub.SourceRoot, "/") + "/" + strings.TrimPrefix(s, "/")
				}
				sm.Sources = append(sm.Sources, s)
			}
			for relLine, segs := range sub.Lines {
				if len(segs) == 0 {
					continue
				}
				absLine := sec.Offset.Line + relLine
				if absLine >= len(sm.Lines) {
					grown := make([][]Mapping, absLine+1)
					copy(grown, sm.Lines)
					sm.Lines = grown
				}
				for _, m := range segs {
					genCol := m.GenCol
					if relLine == 0 {
						genCol += sec.Offset.Column
					}
					sm.Lines[absLine] = append(sm.Lines[absLine], Mapping{
						GenCol:   genCol,
						SrcIdx:   m.SrcIdx + srcOffset,
						OrigLine: m.OrigLine,
						OrigCol:  m.OrigCol,
					})
				}
			}
		}
		for l := range sm.Lines {
			if len(sm.Lines[l]) > 1 {
				sort.SliceStable(sm.Lines[l], func(a, b int) bool {
					return sm.Lines[l][a].GenCol < sm.Lines[l][b].GenCol
				})
			}
		}
		return sm, nil
	}

	sm := &SourceMap{
		Sources:    raw.Sources,
		SourceRoot: raw.SourceRoot,
	}
	if err := sm.decodeMappings(raw.Mappings); err != nil {
		return nil, err
	}
	return sm, nil
}

func (sm *SourceMap) decodeMappings(mappings string) error {
	if mappings == "" {
		return nil
	}
	lineCount := strings.Count(mappings, ";") + 1
	sm.Lines = make([][]Mapping, lineCount)

	var (
		lineIdx  = 0
		srcIdx   = 0
		origLine = 0
		origCol  = 0
		i        = 0
		n        = len(mappings)
	)

	for i < n {
		ch := mappings[i]
		if ch == ';' {
			lineIdx++
			i++
			continue
		}
		if ch == ',' {
			i++
			continue
		}

		// Reset generated column at start of each line.
		genCol := 0
		for i < n && mappings[i] != ';' {
			if mappings[i] == ',' {
				i++
				continue
			}

			var vals [5]int
			valCount := 0
			for valCount < 5 && i < n && mappings[i] != ',' && mappings[i] != ';' {
				v, nextIdx, err := decodeVLQ(mappings, i)
				if err != nil {
					return err
				}
				vals[valCount] = v
				valCount++
				i = nextIdx
			}

			genCol += vals[0]
			if valCount >= 4 {
				srcIdx += vals[1]
				origLine += vals[2]
				origCol += vals[3]
				sm.Lines[lineIdx] = append(sm.Lines[lineIdx], Mapping{
					GenCol:   genCol,
					SrcIdx:   srcIdx,
					OrigLine: origLine + 1,
					OrigCol:  origCol,
				})
			}
		}
	}

	// Ensure each line's mappings are sorted by GenCol for binary search.
	for l := range sm.Lines {
		if len(sm.Lines[l]) > 1 {
			sort.SliceStable(sm.Lines[l], func(a, b int) bool {
				return sm.Lines[l][a].GenCol < sm.Lines[l][b].GenCol
			})
		}
	}
	return nil
}

func decodeVLQ(s string, pos int) (int, int, error) {
	var result int
	var shift uint
	n := len(s)
	for pos < n {
		digit := base64Lookup[s[pos]]
		if digit < 0 {
			return 0, pos, errors.New("invalid base64 VLQ character")
		}
		pos++
		continuation := (digit & 32) != 0
		result += int(digit&31) << shift
		shift += 5
		if !continuation {
			isNeg := (result & 1) == 1
			val := result >> 1
			if isNeg {
				val = -val
			}
			return val, pos, nil
		}
	}
	return 0, pos, errors.New("truncated VLQ value")
}

// OriginalPositionFor finds the nearest original source position for a 1-based genLine and 0-based genCol.
func (sm *SourceMap) OriginalPositionFor(genLine1Based, genCol0Based int) (string, int, int, bool) {
	idx := genLine1Based - 1
	if idx < 0 || idx >= len(sm.Lines) {
		return "", 0, 0, false
	}
	segs := sm.Lines[idx]
	if len(segs) == 0 {
		return "", 0, 0, false
	}

	// Binary search for greatest GenCol <= genCol0Based.
	pos := sort.Search(len(segs), func(i int) bool {
		return segs[i].GenCol > genCol0Based
	}) - 1
	if pos < 0 {
		pos = 0
	}
	m := segs[pos]
	if m.SrcIdx < 0 || m.SrcIdx >= len(sm.Sources) {
		return "", 0, 0, false
	}
	return sm.sourceAt(m.SrcIdx), m.OrigLine, m.OrigCol, true
}

func (sm *SourceMap) sourceAt(idx int) string {
	src := sm.Sources[idx]
	if sm.SourceRoot != "" && !strings.HasPrefix(src, "webpack://") && !strings.HasPrefix(src, "turbopack://") && !strings.HasPrefix(src, "file://") {
		src = strings.TrimSuffix(sm.SourceRoot, "/") + "/" + strings.TrimPrefix(src, "/")
	}
	return src
}

// OffsetIndex maps UTF-16 code unit offsets (matching V8 and SourceMap v3)
// in a generated script to 1-based line and 0-based UTF-16 column.
type OffsetIndex struct {
	lineStarts []int
}

// NewOffsetIndex builds a UTF-16 line-start offset index for a script source string.
func NewOffsetIndex(src string) *OffsetIndex {
	starts := []int{0}
	utf16Offset := 0
	for _, r := range src {
		if r == '\n' {
			utf16Offset++
			starts = append(starts, utf16Offset)
		} else if r > 0xFFFF {
			utf16Offset += 2
		} else {
			utf16Offset++
		}
	}
	return &OffsetIndex{lineStarts: starts}
}

// NewOffsetIndexFromLineLengths builds a UTF-16 OffsetIndex from Node.js NODE_V8_COVERAGE
// source-map-cache lineLengths (each line length excludes the trailing newline character).
func NewOffsetIndexFromLineLengths(lineLengths []int) *OffsetIndex {
	if len(lineLengths) == 0 {
		return nil
	}
	starts := make([]int, 0, len(lineLengths))
	offset := 0
	for _, l := range lineLengths {
		starts = append(starts, offset)
		offset += l + 1
	}
	return &OffsetIndex{lineStarts: starts}
}

// PositionFor converts a 0-based UTF-16 offset to (1-based line, 0-based UTF-16 column).
func (oi *OffsetIndex) PositionFor(offset int) (int, int) {
	if offset < 0 {
		return 1, 0
	}
	lineIdx := sort.Search(len(oi.lineStarts), func(i int) bool {
		return oi.lineStarts[i] > offset
	}) - 1
	if lineIdx < 0 {
		lineIdx = 0
	}
	return lineIdx + 1, offset - oi.lineStarts[lineIdx]
}

// OffsetFor converts a (1-based line, 0-based UTF-16 column) to a 0-based UTF-16 offset.
func (oi *OffsetIndex) OffsetFor(genLine, genCol int) int {
	if len(oi.lineStarts) == 0 {
		return genCol
	}
	lineIdx := genLine - 1
	if lineIdx < 0 {
		lineIdx = 0
	}
	if lineIdx >= len(oi.lineStarts) {
		lineIdx = len(oi.lineStarts) - 1
	}
	if genCol < 0 {
		genCol = 0
	}
	return oi.lineStarts[lineIdx] + genCol
}

func isIgnoredScriptURL(rawURL string) bool {
	s := strings.ToLower(strings.TrimSpace(rawURL))
	if s == "" {
		return true
	}
	if strings.HasPrefix(s, "node:") ||
		strings.HasPrefix(s, "internal/") ||
		strings.HasPrefix(s, "extensions::") ||
		strings.HasPrefix(s, "chrome-extension://") ||
		strings.HasPrefix(s, "devtools://") ||
		strings.Contains(s, "/node_modules/") ||
		strings.Contains(s, "\\node_modules\\") ||
		strings.HasPrefix(s, "node_modules/") {
		return true
	}
	return false
}

// NormalizeSourcePath converts Webpack, Turbopack, file://, or relative source paths
// into a canonical Monorepo root-relative POSIX path. Returns ("", false) for excluded/internal files.
func NormalizeSourcePath(rawSource, monorepoRoot, appRoot string) (string, bool) {
	return NormalizeSourcePathWithMapDir(rawSource, monorepoRoot, appRoot, "")
}

// NormalizeSourcePathWithMapDir resolves rawSource into a Monorepo root-relative POSIX path,
// using mapDir as the base directory for non-virtual relative paths (e.g. ../../src/... in disk .map files).
func NormalizeSourcePathWithMapDir(rawSource, monorepoRoot, appRoot, mapDir string) (string, bool) {
	s := strings.TrimSpace(rawSource)
	if s == "" {
		return "", false
	}

	// Strip Webpack/loader query strings (e.g. ?1234 or ?__next_edge_ssr_entry__)
	if qIdx := strings.IndexByte(s, '?'); qIdx >= 0 {
		s = s[:qIdx]
	}

	// Ignore internal virtual modules, webpack externals, and raw HTTP/HTTPS page URLs immediately.
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "external ") ||
		strings.Contains(lower, "webpack/runtime/") ||
		strings.Contains(lower, "webpack/bootstrap") ||
		strings.Contains(lower, "turbopack:///[turbopack]") ||
		strings.Contains(lower, "__nextjs_") ||
		strings.Contains(lower, "/node_modules/") ||
		strings.HasPrefix(lower, "node_modules/") ||
		strings.HasPrefix(lower, "node:") ||
		strings.HasPrefix(lower, "internal/") ||
		strings.Contains(lower, "/data:") ||
		strings.Contains(lower, "<text/") {
		return "", false
	}

	fromVirtualScheme := false
	// Unwrap Turbopack scheme: turbopack:///[project]/apps/web/src/page.tsx
	if strings.HasPrefix(s, "turbopack:///") {
		fromVirtualScheme = true
		s = strings.TrimPrefix(s, "turbopack:///")
		s = strings.TrimPrefix(s, "[project]/")
	} else if strings.HasPrefix(s, "webpack://") {
		// Unwrap Webpack scheme: webpack://_N_E/./src/page.tsx or webpack://<pkg>/../../packages/ui/src/Button.tsx
		fromVirtualScheme = true
		rest := strings.TrimPrefix(s, "webpack://")
		if slash := strings.IndexByte(rest, '/'); slash >= 0 {
			ns := strings.ToLower(rest[:slash])
			switch ns {
			case "next", "next-server", "webpack", "react", "react-dom":
				return "", false
			}
			rest = rest[slash+1:]
		}
		if strings.HasPrefix(strings.ToLower(rest), "external ") {
			return "", false
		}
		s = rest
	} else if strings.HasPrefix(s, "file://") {
		if u, err := url.Parse(s); err == nil {
			s = u.Path
		} else {
			s = strings.TrimPrefix(s, "file://")
		}
	}

	s = filepath.ToSlash(s)
	if s == "" || strings.Contains(s, "node_modules/") || strings.HasPrefix(s, ".next/") || strings.Contains(s, "/.next/") {
		return "", false
	}

	// For non-virtual relative paths inside a disk .map file, resolve relative to the .map directory first.
	if !fromVirtualScheme && mapDir != "" && !strings.HasPrefix(s, "/") {
		absResolved := filepath.Clean(filepath.Join(mapDir, filepath.FromSlash(s)))
		s = filepath.ToSlash(absResolved)
		if strings.Contains(s, "/node_modules/") || strings.HasPrefix(s, "node_modules/") {
			return "", false
		}
	}

	// If absolute filesystem path, make relative to monorepoRoot.
	if strings.HasPrefix(s, "/") && monorepoRoot != "" {
		absRoot := filepath.ToSlash(monorepoRoot)
		if rel, err := filepath.Rel(absRoot, s); err == nil && !strings.HasPrefix(rel, "..") {
			s = filepath.ToSlash(rel)
		} else {
			return "", false
		}
	} else if appRoot != "" && appRoot != "." {
		// Resolve relative paths (like ./src/app/page.tsx or ../../packages/ui/src/Button.tsx) against appRoot.
		normApp := strings.Trim(filepath.ToSlash(appRoot), "/")
		// If path already starts with appRoot or another known monorepo path without leading ./ or .., keep it;
		// otherwise join with appRoot and clean.
		if strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") || (!strings.HasPrefix(s, normApp+"/") && !strings.HasPrefix(s, "apps/") && !strings.HasPrefix(s, "packages/")) {
			s = path.Clean(normApp + "/" + s)
		} else {
			s = path.Clean(s)
		}
	} else {
		s = path.Clean(s)
	}

	s = strings.TrimPrefix(s, "./")
	if s == "" || s == "." || strings.HasPrefix(s, "../") || strings.Contains(s, "node_modules/") || strings.Contains(s, "/.next/") || strings.HasPrefix(s, ".next/") {
		return "", false
	}
	return s, true
}

// ProjectOptions configures parallel SourceMap resolution and Canonical Source Grid projection.
type ProjectOptions struct {
	MonorepoRoot string
	AppRoot      string // e.g. "apps/web" (used to resolve webpack://_N_E/./src/... paths)
	BuildDir     string // e.g. "/repo/apps/web/.next" for local .map resolution
	HasInclude   bool   // When true, hits for files not present in ir.Files (ScanWorkspace) are discarded
	Workers      int
}

func hasPositiveCount(pc model.ProjectCounts) bool {
	for _, c := range pc {
		if c.CSR > 0 || c.SSR > 0 {
			return true
		}
	}
	return false
}

func mergeMaxCounts(dst, src model.ProjectCounts) {
	for proj, sc := range src {
		dc := dst[proj]
		if sc.CSR > dc.CSR {
			dc.CSR = sc.CSR
		}
		if sc.SSR > dc.SSR {
			dc.SSR = sc.SSR
		}
		dst[proj] = dc
	}
}

func findContainingSegment(segments []merger.AtomicRange, offset int) (merger.AtomicRange, bool) {
	idx := sort.Search(len(segments), func(i int) bool {
		return segments[i].EndOffset > offset
	})
	if idx < len(segments) && segments[idx].StartOffset <= offset {
		return segments[idx], true
	}
	return merger.AtomicRange{}, false
}

// ProjectChunks resolves each unique MergedChunk ONCE in parallel and projects its
// per-PlaywrightProject CSR/SSR execution counts onto the Canonical Source Grid in ir.
func ProjectChunks(chunks []*merger.MergedChunk, ir *model.CoverageIR, res *workspace.Resolver, opts ProjectOptions) {
	if len(chunks) == 0 {
		return
	}

	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	if workers < 1 {
		workers = 1
	}

	rootExists := false
	if opts.MonorepoRoot != "" {
		if st, err := os.Stat(opts.MonorepoRoot); err == nil && st.IsDir() {
			rootExists = true
		}
	}

	type lineHit struct {
		path   string
		line   int
		counts model.ProjectCounts
	}
	type colHit struct {
		path   string
		line   int
		col    int
		counts model.ProjectCounts
	}

	jobs := make(chan *merger.MergedChunk, len(chunks))
	for _, c := range chunks {
		jobs <- c
	}
	close(jobs)

	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		allLines []lineHit
		allCols  []colHit
	)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var localLines []lineHit
			var localCols []colHit

			for chunk := range jobs {
				if isIgnoredScriptURL(chunk.URL) || len(chunk.Segments) == 0 {
					continue
				}
				sm, scriptSrc, mapDir := resolveChunkSourceMapAndSource(chunk, opts)
				var oi *OffsetIndex
				if scriptSrc != "" {
					oi = NewOffsetIndex(scriptSrc)
				} else if len(chunk.LineLengths) > 0 {
					oi = NewOffsetIndexFromLineLengths(chunk.LineLengths)
				}

				if sm == nil {
					// Fallback: if chunk URL directly maps to a workspace source file without sourcemap.
					if norm, ok := NormalizeSourcePathWithMapDir(chunk.URL, opts.MonorepoRoot, opts.AppRoot, ""); ok && oi != nil {
						lineMax := make(map[int]model.ProjectCounts)
						for _, seg := range chunk.Segments {
							if !hasPositiveCount(seg.Counts) {
								continue
							}
							startLine, startCol := oi.PositionFor(seg.StartOffset)
							endLine, _ := oi.PositionFor(max(seg.StartOffset, seg.EndOffset-1))
							for l := startLine; l <= endLine; l++ {
								if lineMax[l] == nil {
									lineMax[l] = model.ProjectCounts{}
								}
								mergeMaxCounts(lineMax[l], seg.Counts)
							}
							localCols = append(localCols, colHit{path: norm, line: startLine, col: startCol, counts: seg.Counts})
						}
						for l, cnt := range lineMax {
							localLines = append(localLines, lineHit{path: norm, line: l, counts: cnt})
						}
					}
					continue
				}

				if oi == nil {
					continue
				}

				// Mapping-centric lookup: each decoded mapping (genLine, genCol) belongs to AT MOST ONE
				// disjoint V8 AtomicRange. This prevents 0-count uncovered branches from being contaminated
				// by adjacent executed ranges.
				type fileLineKey struct {
					path string
					line int
				}
				type fileColKey struct {
					path string
					line int
					col  int
				}
				chunkLineMax := make(map[fileLineKey]model.ProjectCounts)
				chunkColMax := make(map[fileColKey]model.ProjectCounts)

				for lineIdx, segs := range sm.Lines {
					if len(segs) == 0 {
						continue
					}
					genLine := lineIdx + 1
					for _, m := range segs {
						if m.SrcIdx < 0 || m.SrcIdx >= len(sm.Sources) {
							continue
						}
						genOffset := oi.OffsetFor(genLine, m.GenCol)
						seg, ok := findContainingSegment(chunk.Segments, genOffset)
						if !ok || !hasPositiveCount(seg.Counts) {
							continue
						}
						origSrc := sm.sourceAt(m.SrcIdx)
						normPath, valid := NormalizeSourcePathWithMapDir(origSrc, opts.MonorepoRoot, opts.AppRoot, mapDir)
						if !valid {
							continue
						}
						lk := fileLineKey{path: normPath, line: m.OrigLine}
						if chunkLineMax[lk] == nil {
							chunkLineMax[lk] = model.ProjectCounts{}
						}
						mergeMaxCounts(chunkLineMax[lk], seg.Counts)

						ck := fileColKey{path: normPath, line: m.OrigLine, col: m.OrigCol}
						if chunkColMax[ck] == nil {
							chunkColMax[ck] = model.ProjectCounts{}
						}
						mergeMaxCounts(chunkColMax[ck], seg.Counts)
					}
				}

				for lk, cnt := range chunkLineMax {
					localLines = append(localLines, lineHit{path: lk.path, line: lk.line, counts: cnt})
				}
				for ck, cnt := range chunkColMax {
					localCols = append(localCols, colHit{path: ck.path, line: ck.line, col: ck.col, counts: cnt})
				}
			}

			if len(localLines) > 0 || len(localCols) > 0 {
				mu.Lock()
				allLines = append(allLines, localLines...)
				allCols = append(allCols, localCols...)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	// Cache filesystem existence checks when MonorepoRoot exists on disk.
	existsCache := make(map[string]bool)
	fileExistsOnDisk := func(relPath string) bool {
		if !rootExists {
			return true
		}
		if v, ok := existsCache[relPath]; ok {
			return v
		}
		_, err := os.Stat(filepath.Join(opts.MonorepoRoot, filepath.FromSlash(relPath)))
		existsCache[relPath] = (err == nil)
		return err == nil
	}

	resolveFileCoverage := func(relPath string) *model.FileCoverage {
		if fc, exists := ir.Files[relPath]; exists {
			return fc
		}
		if opts.HasInclude {
			return nil
		}
		if !fileExistsOnDisk(relPath) {
			return nil
		}
		projID := "root"
		if res != nil {
			projID = res.ResolveProject(relPath)
		}
		fc := model.NewFileCoverage(relPath, projID, "")
		ir.Files[relPath] = fc
		return fc
	}

	// Project collected line hits onto the Canonical Source Grid in ir.
	for _, h := range allLines {
		fc := resolveFileCoverage(h.path)
		if fc == nil {
			continue
		}
		for proj := range h.counts {
			ir.RegisterPlaywrightProject(proj)
		}

		// For files scanned by ScanWorkspace (SourceHash != ""), do not inflate the denominator
		// by adding non-executable lines (imports, type annotations, comments) to fc.Lines.
		if fc.SourceHash != "" && len(fc.Lines) > 0 {
			if _, tracked := fc.Lines[h.line]; !tracked {
				continue
			}
		}
		if fc.Lines[h.line] == nil {
			fc.Lines[h.line] = model.ProjectCounts{}
		}
		fc.Lines[h.line].Merge(h.counts)

		// Project hits onto enclosing Functions.
		for i := range fc.Functions {
			fn := &fc.Functions[i]
			if h.line >= fn.StartLine && h.line <= fn.EndLine {
				if fn.Counts == nil {
					fn.Counts = model.ProjectCounts{}
				}
				fn.Counts.Merge(h.counts)
			}
		}
	}

	// Project column-accurate hits onto matching Branches.
	for _, h := range allCols {
		fc := resolveFileCoverage(h.path)
		if fc == nil {
			continue
		}
		for i := range fc.Branches {
			br := &fc.Branches[i]
			if h.line < br.StartLine || h.line > br.EndLine {
				continue
			}
			if h.line == br.StartLine && h.col < br.StartCol {
				continue
			}
			if h.line == br.EndLine && br.EndCol > 0 && h.col > br.EndCol {
				continue
			}
			if br.Counts == nil {
				br.Counts = model.ProjectCounts{}
			}
			br.Counts.Merge(h.counts)
		}
	}
}

func resolveChunkSourceMapAndSource(chunk *merger.MergedChunk, opts ProjectOptions) (*SourceMap, string, string) {
	scriptSrc := chunk.Source
	if scriptSrc == "" {
		scriptSrc = tryReadLocalScript(chunk.URL, opts.BuildDir)
	}

	if chunk.SourceMapRaw != "" {
		if sm, err := Parse([]byte(chunk.SourceMapRaw)); err == nil {
			mapDir := ""
			if strings.HasPrefix(chunk.URL, "file://") {
				if u, uErr := url.Parse(chunk.URL); uErr == nil {
					mapDir = filepath.Dir(u.Path)
				}
			} else if filepath.IsAbs(chunk.URL) {
				mapDir = filepath.Dir(chunk.URL)
			}
			return sm, scriptSrc, mapDir
		}
	}

	mapURL := chunk.SourceMapURL
	if mapURL == "" && scriptSrc != "" {
		mapURL = extractSourceMappingURL(scriptSrc)
	}

	// 1. Inline base64 data URI sourcemap
	if strings.HasPrefix(mapURL, "data:") {
		if idx := strings.Index(mapURL, "base64,"); idx >= 0 {
			if decoded, err := base64.StdEncoding.DecodeString(mapURL[idx+7:]); err == nil {
				if sm, err := Parse(decoded); err == nil {
					return sm, scriptSrc, ""
				}
			}
		}
	}

	// 2. Local disk .map lookup (Next.js .next/static & .next/server)
	if data, mapPath := tryReadLocalSourceMap(chunk.URL, mapURL, opts.BuildDir); len(data) > 0 {
		if sm, err := Parse(data); err == nil {
			return sm, scriptSrc, filepath.Dir(mapPath)
		}
	}

	return nil, scriptSrc, ""
}

func extractSourceMappingURL(src string) string {
	// Search from the tail of the script where //# sourceMappingURL=... lives.
	tail := src
	if len(tail) > 4096 {
		tail = tail[len(tail)-4096:]
	}
	idx := strings.LastIndex(tail, "sourceMappingURL=")
	if idx < 0 {
		return ""
	}
	rest := tail[idx+len("sourceMappingURL="):]
	if nl := strings.IndexAny(rest, "\r\n"); nl >= 0 {
		rest = rest[:nl]
	}
	return strings.TrimSpace(rest)
}

func tryReadLocalScript(scriptURL, buildDir string) string {
	candidates := localScriptCandidates(scriptURL, buildDir)
	for _, p := range candidates {
		if data, err := os.ReadFile(p); err == nil {
			return string(data)
		}
	}
	return ""
}

func tryReadLocalSourceMap(scriptURL, mapURL, buildDir string) ([]byte, string) {
	var candidates []string
	for _, scriptPath := range localScriptCandidates(scriptURL, buildDir) {
		if mapURL != "" && !strings.HasPrefix(mapURL, "http://") && !strings.HasPrefix(mapURL, "https://") && !strings.HasPrefix(mapURL, "data:") {
			candidates = append(candidates, filepath.Join(filepath.Dir(scriptPath), filepath.FromSlash(mapURL)))
		}
		candidates = append(candidates, scriptPath+".map")
	}
	for _, p := range candidates {
		if data, err := os.ReadFile(p); err == nil {
			return data, p
		}
	}
	return nil, ""
}

func localScriptCandidates(scriptURL, buildDir string) []string {
	var out []string
	if strings.HasPrefix(scriptURL, "file://") {
		if u, err := url.Parse(scriptURL); err == nil {
			out = append(out, u.Path)
		}
	} else if filepath.IsAbs(scriptURL) {
		out = append(out, scriptURL)
	}

	if buildDir != "" {
		if u, err := url.Parse(scriptURL); err == nil && u.Path != "" {
			if idx := strings.Index(u.Path, "/_next/"); idx >= 0 {
				rel := strings.TrimPrefix(u.Path[idx:], "/_next/")
				out = append(out, filepath.Join(buildDir, filepath.FromSlash(rel)))
			}
		}
	}
	return out
}
