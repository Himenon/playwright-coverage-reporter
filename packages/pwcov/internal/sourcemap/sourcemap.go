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
	lineStarts  []int
	totalLength int
	utf16ToByte []int // optional: maps UTF-16 offset -> UTF-8 byte offset in src when built from src
}

// NewOffsetIndex builds a UTF-16 line-start offset index for a script source string.
func NewOffsetIndex(src string) *OffsetIndex {
	starts := []int{0}
	utf16ToByte := make([]int, 0, len(src)+1)
	utf16Offset := 0
	for byteIdx, r := range src {
		if r == '\n' {
			utf16ToByte = append(utf16ToByte, byteIdx)
			utf16Offset++
			starts = append(starts, utf16Offset)
		} else if r > 0xFFFF {
			utf16ToByte = append(utf16ToByte, byteIdx, byteIdx)
			utf16Offset += 2
		} else {
			utf16ToByte = append(utf16ToByte, byteIdx)
			utf16Offset++
		}
	}
	utf16ToByte = append(utf16ToByte, len(src))
	return &OffsetIndex{
		lineStarts:  starts,
		totalLength: utf16Offset,
		utf16ToByte: utf16ToByte,
	}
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
	return &OffsetIndex{lineStarts: starts, totalLength: offset}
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

// LineEndOffset returns the exclusive UTF-16 end offset of genLine (excluding trailing newline).
func (oi *OffsetIndex) LineEndOffset(genLine int) int {
	if len(oi.lineStarts) == 0 {
		return oi.totalLength
	}
	nextIdx := genLine // 1-based genLine equals 0-based index of next line
	if nextIdx < len(oi.lineStarts) {
		end := oi.lineStarts[nextIdx] - 1
		if end < oi.lineStarts[genLine-1] {
			return oi.lineStarts[genLine-1]
		}
		return end
	}
	return oi.totalLength
}

func (oi *OffsetIndex) sliceSource(src string, startUTF16, endUTF16 int) string {
	if src == "" || len(oi.utf16ToByte) == 0 {
		return ""
	}
	if startUTF16 < 0 {
		startUTF16 = 0
	}
	if endUTF16 > len(oi.utf16ToByte)-1 {
		endUTF16 = len(oi.utf16ToByte) - 1
	}
	if startUTF16 >= endUTF16 {
		return ""
	}
	bStart := oi.utf16ToByte[startUTF16]
	bEnd := oi.utf16ToByte[endUTF16]
	if bStart < 0 || bEnd > len(src) || bStart >= bEnd {
		return ""
	}
	return src[bStart:bEnd]
}

func isTrailingPunctuationOnly(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		switch r {
		case ' ', '\t', '\r', '\n', ';', ',', ')', '}', ']', ':':
			continue
		default:
			return false
		}
	}
	return true
}

func isIgnoredScriptURL(rawURL string) bool {
	s := strings.ToLower(strings.TrimSpace(rawURL))
	if s == "" {
		return true
	}
	if merger.IsOwnPluginScriptURL(rawURL) {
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

func isWindowsDrivePath(s string) bool {
	if len(s) < 3 {
		return false
	}
	c := s[0]
	isAlpha := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
	return isAlpha && s[1] == ':' && (s[2] == '/' || s[2] == '\\')
}

func isAbsFilePath(s string) bool {
	return strings.HasPrefix(s, "/") || isWindowsDrivePath(s)
}

func relPathCrossPlatform(root, target string) (string, bool) {
	normRoot := strings.TrimSuffix(strings.ReplaceAll(root, "\\", "/"), "/")
	normTarget := strings.ReplaceAll(target, "\\", "/")
	if normRoot == "" {
		return "", false
	}
	// Handle Windows drive letter case-insensitivity (e.g. C:/repo vs c:/repo/src/a.ts).
	if isWindowsDrivePath(normRoot) && isWindowsDrivePath(normTarget) {
		if strings.EqualFold(normRoot[:2], normTarget[:2]) {
			normRoot = strings.ToLower(normRoot[:2]) + normRoot[2:]
			normTarget = strings.ToLower(normTarget[:2]) + normTarget[2:]
		} else {
			return "", false
		}
	}
	if normTarget == normRoot {
		return "", false
	}
	if strings.HasPrefix(normTarget, normRoot+"/") {
		rel := strings.TrimPrefix(normTarget, normRoot+"/")
		rel = path.Clean(rel)
		if rel == "" || rel == "." || strings.HasPrefix(rel, "..") {
			return "", false
		}
		return rel, true
	}
	return "", false
}

// NormalizeSourcePath converts Webpack, Turbopack, file://, or relative source paths
// into a canonical Monorepo root-relative POSIX path. Returns ("", false) for excluded/internal files.
func NormalizeSourcePath(rawSource, monorepoRoot, appRoot string) (string, bool) {
	return NormalizeSourcePathWithOptions(rawSource, monorepoRoot, appRoot, "", nil)
}

// NormalizeSourcePathWithMapDir resolves rawSource into a Monorepo root-relative POSIX path,
// using mapDir as the base directory for non-virtual relative paths (e.g. ../../src/... in disk .map files).
func NormalizeSourcePathWithMapDir(rawSource, monorepoRoot, appRoot, mapDir string) (string, bool) {
	return NormalizeSourcePathWithOptions(rawSource, monorepoRoot, appRoot, mapDir, nil)
}

// NormalizeSourcePathWithOptions resolves rawSource using mapDir and discovered workspace root prefixes.
func NormalizeSourcePathWithOptions(rawSource, monorepoRoot, appRoot, mapDir string, workspaceRoots []string) (string, bool) {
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
		strings.Contains(lower, "\\node_modules\\") ||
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
		// Unwrap Windows file:///C:/... -> C:/...
		if len(s) >= 4 && s[0] == '/' && isWindowsDrivePath(s[1:]) {
			s = s[1:]
		}
	}

	s = strings.ReplaceAll(s, "\\", "/")
	if s == "" || strings.Contains(s, "node_modules/") || strings.HasPrefix(s, ".next/") || strings.Contains(s, "/.next/") {
		return "", false
	}

	// For non-virtual relative paths inside a disk .map file, resolve relative to the .map directory first.
	if !fromVirtualScheme && mapDir != "" && !isAbsFilePath(s) {
		normMapDir := strings.ReplaceAll(mapDir, "\\", "/")
		if isWindowsDrivePath(normMapDir) {
			s = normMapDir[:2] + path.Clean(normMapDir[2:]+"/"+s)
		} else {
			s = path.Clean(normMapDir + "/" + s)
		}
		if strings.Contains(s, "/node_modules/") || strings.HasPrefix(s, "node_modules/") {
			return "", false
		}
	}

	// If absolute filesystem path (POSIX or Windows drive letter), make relative to monorepoRoot.
	if isAbsFilePath(s) && monorepoRoot != "" {
		rel, ok := relPathCrossPlatform(monorepoRoot, s)
		if !ok {
			return "", false
		}
		s = rel
	} else if appRoot != "" && appRoot != "." {
		normApp := strings.Trim(strings.ReplaceAll(appRoot, "\\", "/"), "/")
		alreadyRootRelative := strings.HasPrefix(s, normApp+"/") ||
			strings.HasPrefix(s, "apps/") ||
			strings.HasPrefix(s, "packages/")
		if !alreadyRootRelative {
			for _, wr := range workspaceRoots {
				normWR := strings.Trim(strings.ReplaceAll(wr, "\\", "/"), "/")
				if normWR != "" && normWR != "." && strings.HasPrefix(s, normWR+"/") {
					alreadyRootRelative = true
					break
				}
			}
		}
		if strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") || !alreadyRootRelative {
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
	AppRoot      string            // e.g. "apps/web" (used to resolve webpack://_N_E/./src/... paths)
	BuildDir     string            // e.g. "/repo/apps/web/.next" for local .map resolution
	BuildDirs    []string          // Optional multiple build directories (for multi-server setups)
	StaticDirs   map[string]string // Optional URL prefix -> disk dir map (e.g. "/assets/" -> "dist/assets")
	HasInclude   bool              // When true, hits for files not present in ir.Files (ScanWorkspace) are discarded
	Workers      int
}

// URLCount holds a URL and how many chunks/occurrences it had.
type URLCount struct {
	URL   string
	Count int
}

// ProjectStats reports diagnostic counts from SourceMap resolution and projection.
type ProjectStats struct {
	ChunksTotal                int
	ChunksWithMap              int
	ChunksWithoutMap           int
	UnmappedByReason           map[string]int
	TopUnmappedURLs            []URLCount
	UnresolvedURLs             []string
	DroppedOutOfInclude        int
	DroppedOutOfIncludeSamples []string
	DroppedUnnormalized        int
	LineHitsProjected          int
	FunctionHitsProjected      int
	SSRLineHitsProjected       int
	// FunctionsUnmatched counts V8 functions in scanned source files that matched no function found
	// by the source scanner (bundler module wrappers, export getters, or functions the scanner missed).
	FunctionsUnmatched int
	// FunctionsUnmatchedExecuted counts the FunctionsUnmatched entries that ran at least once.
	FunctionsUnmatchedExecuted int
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
func ProjectChunks(chunks []*merger.MergedChunk, ir *model.CoverageIR, res *workspace.Resolver, opts ProjectOptions) ProjectStats {
	var stats ProjectStats
	if len(chunks) == 0 {
		return stats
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

	var workspaceRoots []string
	if res != nil {
		for _, wp := range res.Projects {
			if wp.Root != "" && wp.Root != "." {
				workspaceRoots = append(workspaceRoots, wp.Root)
			}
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
	type funcHit struct {
		path      string
		name      string
		startLine int
		startCol  int
		endLine   int
		// endOtherSource is true when the function's end maps to a different source file than its
		// start: a bundler wrapper (a module factory) rather than one function of the source.
		endOtherSource bool
		// endUnknown is true when the function's end has no mapping, so only its start is known.
		endUnknown bool
		chunkKey   string
		counts     model.ProjectCounts
		testHits   []model.TestHit
	}

	jobs := make(chan *merger.MergedChunk, len(chunks))
	for _, c := range chunks {
		jobs <- c
	}
	close(jobs)

	var (
		mu             sync.Mutex
		wg             sync.WaitGroup
		allLines       []lineHit
		allCols        []colHit
		allFuncs       []funcHit
		unresolvedCnt  = make(map[string]int)
		unmappedReason = make(map[string]int)
		chunksTotal    int
		chunksWithMap  int
		chunksNoMap    int
		droppedUnnorm  int
	)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var localLines []lineHit
			var localCols []colHit
			var localFuncs []funcHit
			localTotal := 0
			localWithMap := 0
			localNoMap := 0
			localUnnorm := 0
			var localUnresolved []string
			localReasons := make(map[string]int)

			for chunk := range jobs {
				if isIgnoredScriptURL(chunk.URL) || len(chunk.Segments) == 0 {
					continue
				}
				localTotal++
				sm, scriptSrc, mapDir := resolveChunkSourceMapAndSource(chunk, opts)
				var oi *OffsetIndex
				// When Node.js `source-map-cache` provides `LineLengths` for runtime-transpiled code
				// (e.g. tsx, ts-node, esbuild-register), `chunk.URL` points to the original `.ts` file
				// on disk, NOT the transpiled JS executed by V8. Always prefer `chunk.Source` (exact V8
				// script text) or `chunk.LineLengths` (exact V8 generated line layout) over disk reads.
				if chunk.Source != "" {
					oi = NewOffsetIndex(chunk.Source)
				} else if len(chunk.LineLengths) > 0 {
					oi = NewOffsetIndexFromLineLengths(chunk.LineLengths)
					scriptSrc = ""
				} else if scriptSrc != "" {
					oi = NewOffsetIndex(scriptSrc)
				}

				if sm == nil {
					localNoMap++
					localUnresolved = append(localUnresolved, chunk.URL)
					localReasons[classifyUnmappedURL(chunk.URL)]++
					// Fallback: if chunk URL directly maps to a workspace source file without sourcemap.
					if norm, ok := NormalizeSourcePathWithOptions(chunk.URL, opts.MonorepoRoot, opts.AppRoot, "", workspaceRoots); ok && oi != nil {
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
						for _, fn := range chunk.Functions {
							sl, sc := oi.PositionFor(fn.StartOffset)
							el, _ := oi.PositionFor(max(fn.StartOffset, fn.EndOffset-1))
							localFuncs = append(localFuncs, funcHit{
								path:      norm,
								name:      fn.FunctionName,
								startLine: sl,
								startCol:  sc,
								endLine:   el,
								chunkKey:  chunk.Key,
								counts:    fn.Counts,
								testHits:  fn.TestHits,
							})
						}
					}
					continue
				}

				localWithMap++
				if oi == nil {
					continue
				}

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

				// Span-based mapping lookup: treat each decoded mapping as [mStart, mEnd) up to the next
				// mapping (or end of line). Only attribute counts from V8 segments with overlap >= 1, and
				// skip trailing punctuation/whitespace mappings right after a 0-count uncovered segment.
				for lineIdx, segs := range sm.Lines {
					if len(segs) == 0 {
						continue
					}
					genLine := lineIdx + 1
					lineEnd := oi.LineEndOffset(genLine)
					for k, m := range segs {
						if m.SrcIdx < 0 || m.SrcIdx >= len(sm.Sources) {
							continue
						}
						mStart := oi.OffsetFor(genLine, m.GenCol)
						mEnd := lineEnd
						if k+1 < len(segs) {
							mEnd = oi.OffsetFor(genLine, segs[k+1].GenCol)
						}
						if mEnd <= mStart {
							continue
						}

						// Trailing-mapping guard: if this span is only whitespace/punctuation right after
						// an uncovered (count=0) V8 range, it is a compiler end-of-token marker, not an
						// executed expression.
						if mStart > 0 && scriptSrc != "" {
							if prevSeg, prevOK := findContainingSegment(chunk.Segments, mStart-1); prevOK && !hasPositiveCount(prevSeg.Counts) {
								if isTrailingPunctuationOnly(oi.sliceSource(scriptSrc, mStart, mEnd)) {
									continue
								}
							}
						}

						// Find all V8 segments overlapping [mStart, mEnd) with length >= 1.
						segIdx := sort.Search(len(chunk.Segments), func(i int) bool {
							return chunk.Segments[i].EndOffset > mStart
						})
						var spanCounts model.ProjectCounts
						for ; segIdx < len(chunk.Segments); segIdx++ {
							seg := chunk.Segments[segIdx]
							if seg.StartOffset >= mEnd {
								break
							}
							overlap := min(mEnd, seg.EndOffset) - max(mStart, seg.StartOffset)
							if overlap < 1 || !hasPositiveCount(seg.Counts) {
								continue
							}
							if spanCounts == nil {
								spanCounts = model.ProjectCounts{}
							}
							mergeMaxCounts(spanCounts, seg.Counts)
						}
						if spanCounts == nil {
							continue
						}

						origSrc := sm.sourceAt(m.SrcIdx)
						normPath, valid := normalizeWithFallback(origSrc, opts.MonorepoRoot, opts.AppRoot, mapDir, workspaceRoots, ir.Files)
						if !valid {
							localUnnorm++
							continue
						}
						lk := fileLineKey{path: normPath, line: m.OrigLine}
						if chunkLineMax[lk] == nil {
							chunkLineMax[lk] = model.ProjectCounts{}
						}
						mergeMaxCounts(chunkLineMax[lk], spanCounts)

						ck := fileColKey{path: normPath, line: m.OrigLine, col: m.OrigCol}
						if chunkColMax[ck] == nil {
							chunkColMax[ck] = model.ProjectCounts{}
						}
						mergeMaxCounts(chunkColMax[ck], spanCounts)
					}
				}

				for lk, cnt := range chunkLineMax {
					localLines = append(localLines, lineHit{path: lk.path, line: lk.line, counts: cnt})
				}
				for ck, cnt := range chunkColMax {
					localCols = append(localCols, colHit{path: ck.path, line: ck.line, col: ck.col, counts: cnt})
				}

				// Project V8 FunctionCoverage directly using ranges[0] counts (never from outer line hits).
				for _, fn := range chunk.Functions {
					if isBundlerHelperFunction(fn.FunctionName) {
						continue
					}
					genLine, genCol := oi.PositionFor(fn.StartOffset)
					origSrc, origLine, origCol, ok := sm.OriginalPositionFor(genLine, genCol)
					if !ok {
						continue
					}
					normPath, valid := normalizeWithFallback(origSrc, opts.MonorepoRoot, opts.AppRoot, mapDir, workspaceRoots, ir.Files)
					if !valid {
						continue
					}
					endLine := origLine
					endOtherSource := false
					endUnknown := true
					endGenLine, endGenCol := oi.PositionFor(max(fn.StartOffset, fn.EndOffset-1))
					if endSrc, eLine, _, eOK := sm.OriginalPositionFor(endGenLine, endGenCol); eOK {
						endUnknown = false
						if endSrc != origSrc {
							endOtherSource = true
						} else if eLine >= origLine {
							endLine = eLine
						}
					}
					localFuncs = append(localFuncs, funcHit{
						path:           normPath,
						name:           fn.FunctionName,
						startLine:      origLine,
						startCol:       origCol,
						endLine:        endLine,
						endOtherSource: endOtherSource,
						endUnknown:     endUnknown,
						chunkKey:       chunk.Key,
						counts:         fn.Counts,
						testHits:       fn.TestHits,
					})
				}
			}

			mu.Lock()
			chunksTotal += localTotal
			chunksWithMap += localWithMap
			chunksNoMap += localNoMap
			droppedUnnorm += localUnnorm
			for _, u := range localUnresolved {
				unresolvedCnt[u]++
			}
			for reason, c := range localReasons {
				unmappedReason[reason] += c
			}
			allLines = append(allLines, localLines...)
			allCols = append(allCols, localCols...)
			allFuncs = append(allFuncs, localFuncs...)
			mu.Unlock()
		}()
	}
	wg.Wait()

	stats.ChunksTotal = chunksTotal
	stats.ChunksWithMap = chunksWithMap
	stats.ChunksWithoutMap = chunksNoMap
	stats.DroppedUnnormalized = droppedUnnorm
	stats.UnmappedByReason = unmappedReason
	for u, c := range unresolvedCnt {
		stats.TopUnmappedURLs = append(stats.TopUnmappedURLs, URLCount{URL: u, Count: c})
	}
	sort.Slice(stats.TopUnmappedURLs, func(i, j int) bool {
		if stats.TopUnmappedURLs[i].Count != stats.TopUnmappedURLs[j].Count {
			return stats.TopUnmappedURLs[i].Count > stats.TopUnmappedURLs[j].Count
		}
		return stats.TopUnmappedURLs[i].URL < stats.TopUnmappedURLs[j].URL
	})
	if len(stats.TopUnmappedURLs) > 10 {
		stats.TopUnmappedURLs = stats.TopUnmappedURLs[:10]
	}
	for _, uc := range stats.TopUnmappedURLs {
		stats.UnresolvedURLs = append(stats.UnresolvedURLs, uc.URL)
	}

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

	droppedIncludeSet := make(map[string]bool)
	resolveFileCoverage := func(relPath string) *model.FileCoverage {
		if fc, exists := ir.Files[relPath]; exists {
			return fc
		}
		if opts.HasInclude {
			droppedIncludeSet[relPath] = true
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

	// 1. Project V8 FunctionCoverage onto fc.Functions FIRST so declaration lines of standalone
	// functions/methods use the function's own execution count (preventing module-level
	// `export` / esbuild `__name(fn, "fn")` boilerplate from marking uncalled function declaration
	// lines as covered).
	//
	// For a scanned source file, the functions found by the scanner are the denominator: each V8
	// function is matched to one of them by position (bundlers rename functions, so names are not
	// compared), and a V8 function matching none of them (a bundler's module wrapper, an export
	// getter) is not counted. A compiler may emit several V8 functions for one source function in a
	// chunk (a wrapper and the original body): within a chunk the largest count is used, and copies of
	// the function in other chunks add up.
	type functionMatchKey struct {
		path     string
		fnIdx    int
		chunkKey string
	}
	type functionMatch struct {
		counts   model.ProjectCounts
		testHits []model.TestHit
	}
	matches := make(map[functionMatchKey]*functionMatch)
	for _, fh := range allFuncs {
		fc := resolveFileCoverage(fh.path)
		if fc == nil {
			continue
		}
		for proj := range fh.counts {
			ir.RegisterPlaywrightProject(proj)
		}

		if fc.SourceHash == "" {
			projectUnscannedFunction(fc, fh.name, fh.startLine, fh.startCol, fh.endLine, fh.counts, fh.testHits)
			if hasPositiveCount(fh.counts) {
				stats.FunctionHitsProjected++
			}
			continue
		}

		fnIdx, ok := matchScannedFunction(fc.Functions, v8FunctionPosition{
			startLine:      fh.startLine,
			endLine:        fh.endLine,
			endUnknown:     fh.endUnknown,
			endOtherSource: fh.endOtherSource,
		})
		if !ok {
			stats.FunctionsUnmatched++
			if hasPositiveCount(fh.counts) {
				stats.FunctionsUnmatchedExecuted++
			}
			continue
		}
		key := functionMatchKey{path: fh.path, fnIdx: fnIdx, chunkKey: fh.chunkKey}
		m := matches[key]
		if m == nil {
			m = &functionMatch{counts: model.ProjectCounts{}}
			matches[key] = m
		}
		mergeMaxCounts(m.counts, fh.counts)
		m.testHits = model.MergeTestHits(m.testHits, fh.testHits)
	}
	for key, m := range matches {
		fn := &ir.Files[key.path].Functions[key.fnIdx]
		if fn.Counts == nil {
			fn.Counts = model.ProjectCounts{}
		}
		fn.Counts.Merge(m.counts)
		if len(m.testHits) > 0 {
			fn.TestHits = model.MergeTestHits(fn.TestHits, m.testHits)
		}
		if hasPositiveCount(m.counts) {
			stats.FunctionHitsProjected++
		}
	}

	// Build per-file declaration-line count overrides for standalone function/method declarations.
	type fileDeclLine struct {
		path string
		line int
	}
	declLines := make(map[fileDeclLine]model.ProjectCounts)
	for path, fc := range ir.Files {
		for _, fn := range fc.Functions {
			if !fn.DeclLine || fn.StartLine <= 0 {
				continue
			}
			k := fileDeclLine{path: path, line: fn.StartLine}
			if declLines[k] == nil {
				declLines[k] = model.ProjectCounts{}
			}
			mergeMaxCounts(declLines[k], fn.Counts)
		}
	}

	// 2. Project collected line hits onto the Canonical Source Grid in ir, deferring
	// standalone function declaration lines to their V8 function execution counts.
	for _, h := range allLines {
		fc := resolveFileCoverage(h.path)
		if fc == nil {
			continue
		}
		for proj := range h.counts {
			ir.RegisterPlaywrightProject(proj)
		}
		if _, isDeclLine := declLines[fileDeclLine{path: h.path, line: h.line}]; isDeclLine {
			continue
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
		stats.LineHitsProjected++
		for _, ec := range h.counts {
			if ec.SSR > 0 {
				stats.SSRLineHitsProjected++
				break
			}
		}
	}

	// Apply function execution counts onto standalone function declaration lines.
	for k, cnt := range declLines {
		fc := ir.Files[k.path]
		if fc == nil {
			continue
		}
		if fc.SourceHash != "" && len(fc.Lines) > 0 {
			if _, tracked := fc.Lines[k.line]; !tracked {
				continue
			}
		}
		if fc.Lines[k.line] == nil {
			fc.Lines[k.line] = model.ProjectCounts{}
		}
		if !hasPositiveCount(cnt) {
			continue
		}
		fc.Lines[k.line].Merge(cnt)
		stats.LineHitsProjected++
		for _, ec := range cnt {
			if ec.SSR > 0 {
				stats.SSRLineHitsProjected++
				break
			}
		}
	}

	// Project column-accurate hits onto matching Branches (half-open [StartCol, EndCol) on end line
	// so trailing whitespace / delimiters right after an uncovered branch arm do not contaminate it).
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
			if h.line == br.EndLine && br.EndCol > 0 {
				if br.EndCol > br.StartCol && h.col >= br.EndCol {
					continue
				}
				if br.EndCol == br.StartCol && h.col > br.EndCol {
					continue
				}
			}
			if br.Counts == nil {
				br.Counts = model.ProjectCounts{}
			}
			br.Counts.Merge(h.counts)
		}
	}

	stats.DroppedOutOfInclude = len(droppedIncludeSet)
	for p := range droppedIncludeSet {
		stats.DroppedOutOfIncludeSamples = append(stats.DroppedOutOfIncludeSamples, p)
	}
	sort.Strings(stats.DroppedOutOfIncludeSamples)
	if len(stats.DroppedOutOfIncludeSamples) > 10 {
		stats.DroppedOutOfIncludeSamples = stats.DroppedOutOfIncludeSamples[:10]
	}

	return stats
}

func collectBuildDirs(opts ProjectOptions) []string {
	var dirs []string
	if opts.BuildDir != "" {
		dirs = append(dirs, opts.BuildDir)
	}
	for _, d := range opts.BuildDirs {
		if d != "" && d != opts.BuildDir {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

func isBundlerHelperFunction(name string) bool {
	switch name {
	case "__name", "__defProp", "__export", "__toESM", "__toCommonJS",
		"__commonJS", "__esm", "__copyProps", "__reExport", "__require",
		"__webpack_require__", "__turbopack_require__":
		return true
	default:
		return false
	}
}

func classifyUnmappedURL(rawURL string) string {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return "empty-url"
	}
	if strings.HasPrefix(s, "file://") || isAbsFilePath(s) {
		return "local-no-sourcemap"
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme == "" {
		return "other-no-sourcemap"
	}
	ext := strings.ToLower(path.Ext(u.Path))
	if ext == "" || ext == ".html" || ext == ".htm" {
		return "inline-page-script"
	}
	host := strings.ToLower(u.Hostname())
	if host != "localhost" && host != "127.0.0.1" && host != "::1" && !strings.HasSuffix(host, ".local") {
		return "external-origin"
	}
	return "no-sourcemap"
}

func resolveChunkSourceMapAndSource(chunk *merger.MergedChunk, opts ProjectOptions) (*SourceMap, string, string) {
	buildDirs := collectBuildDirs(opts)
	scriptSrc := chunk.Source
	if scriptSrc == "" && len(chunk.LineLengths) == 0 {
		scriptSrc = tryReadLocalScript(chunk.URL, buildDirs, opts.StaticDirs)
	}

	mapURL := chunk.SourceMapURL
	if mapURL == "" && scriptSrc != "" {
		mapURL = extractSourceMappingURL(scriptSrc)
	}

	// 1. Prefer local disk .map when present (gives exact filesystem mapDir for relative `sources`).
	if data, mapPath := tryReadLocalSourceMap(chunk.URL, mapURL, buildDirs, opts.StaticDirs); len(data) > 0 {
		if sm, err := Parse(data); err == nil {
			return sm, scriptSrc, filepath.Dir(mapPath)
		}
	}

	// 2. Pre-fetched SourceMapRaw (e.g. NODE_V8_COVERAGE source-map-cache or HTTP-fetched .map).
	if chunk.SourceMapRaw != "" {
		if sm, err := Parse([]byte(chunk.SourceMapRaw)); err == nil {
			return sm, scriptSrc, inferMapDir(chunk.URL, mapURL, buildDirs, opts.StaticDirs)
		}
	}

	// 3. Inline base64 data URI sourcemap.
	if strings.HasPrefix(mapURL, "data:") {
		if idx := strings.Index(mapURL, "base64,"); idx >= 0 {
			if decoded, err := base64.StdEncoding.DecodeString(mapURL[idx+7:]); err == nil {
				if sm, err := Parse(decoded); err == nil {
					return sm, scriptSrc, ""
				}
			}
		}
	}

	return nil, scriptSrc, ""
}

// normalizeWithFallback runs NormalizeSourcePathWithOptions and, when an HTTP-fetched
// SourceMap has no local mapDir (no buildDir/staticDirs configured) and uses relative `../`
// sources (e.g. "../../src/main.ts"), safely matches against scanned workspace files.
func normalizeWithFallback(rawSource, monorepoRoot, appRoot, mapDir string, workspaceRoots []string, scannedFiles map[string]*model.FileCoverage) (string, bool) {
	if p, ok := NormalizeSourcePathWithOptions(rawSource, monorepoRoot, appRoot, mapDir, workspaceRoots); ok {
		return p, true
	}
	if mapDir != "" {
		return "", false
	}
	s := strings.ReplaceAll(strings.TrimSpace(rawSource), "\\", "/")
	if !strings.HasPrefix(s, "../") {
		return "", false
	}
	for strings.HasPrefix(s, "../") {
		s = strings.TrimPrefix(s, "../")
		clean := path.Clean(s)
		if clean == "" || clean == "." || strings.Contains(clean, "node_modules/") {
			continue
		}
		if _, exists := scannedFiles[clean]; exists {
			return clean, true
		}
		if appRoot != "" && appRoot != "." {
			joined := path.Clean(strings.Trim(strings.ReplaceAll(appRoot, "\\", "/"), "/") + "/" + clean)
			if _, exists := scannedFiles[joined]; exists {
				return joined, true
			}
		}
	}
	return "", false
}

// inferMapDir derives the best-effort local filesystem directory of a chunk's SourceMap
// so relative `sources` (like "../../src/main.ts") can still be resolved when SourceMapRaw
// was fetched over HTTP or read from NODE_V8_COVERAGE source-map-cache.
func inferMapDir(scriptURL, mapURL string, buildDirs []string, staticDirs map[string]string) string {
	candidates := localScriptCandidates(scriptURL, buildDirs, staticDirs)
	for _, scriptPath := range candidates {
		if mapURL != "" && !strings.HasPrefix(mapURL, "http://") && !strings.HasPrefix(mapURL, "https://") && !strings.HasPrefix(mapURL, "data:") {
			mapPath := filepath.Join(filepath.Dir(scriptPath), filepath.FromSlash(mapURL))
			if _, err := os.Stat(mapPath); err == nil {
				return filepath.Dir(mapPath)
			}
		}
		if _, err := os.Stat(scriptPath); err == nil {
			return filepath.Dir(scriptPath)
		}
	}
	if len(candidates) > 0 {
		base := candidates[0]
		if mapURL != "" && !strings.HasPrefix(mapURL, "http://") && !strings.HasPrefix(mapURL, "https://") && !strings.HasPrefix(mapURL, "data:") {
			return filepath.Dir(filepath.Join(filepath.Dir(base), filepath.FromSlash(mapURL)))
		}
		return filepath.Dir(base)
	}
	return ""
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

func tryReadLocalScript(scriptURL string, buildDirs []string, staticDirs map[string]string) string {
	candidates := localScriptCandidates(scriptURL, buildDirs, staticDirs)
	for _, p := range candidates {
		if data, err := os.ReadFile(p); err == nil {
			return string(data)
		}
	}
	return ""
}

func tryReadLocalSourceMap(scriptURL, mapURL string, buildDirs []string, staticDirs map[string]string) ([]byte, string) {
	var candidates []string
	for _, scriptPath := range localScriptCandidates(scriptURL, buildDirs, staticDirs) {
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

func localScriptCandidates(scriptURL string, buildDirs []string, staticDirs map[string]string) []string {
	var out []string
	if strings.HasPrefix(scriptURL, "file://") {
		if u, err := url.Parse(scriptURL); err == nil {
			p := u.Path
			if len(p) >= 4 && p[0] == '/' && isWindowsDrivePath(p[1:]) {
				p = p[1:]
			}
			out = append(out, p)
		}
	} else if isAbsFilePath(scriptURL) {
		out = append(out, scriptURL)
	}

	if u, err := url.Parse(scriptURL); err == nil && u.Path != "" {
		for _, buildDir := range buildDirs {
			if buildDir != "" {
				if idx := strings.Index(u.Path, "/_next/"); idx >= 0 {
					rel := strings.TrimPrefix(u.Path[idx:], "/_next/")
					out = append(out, filepath.Join(buildDir, filepath.FromSlash(rel)))
				}
			}
		}
		for urlPrefix, diskDir := range staticDirs {
			normPrefix := urlPrefix
			if !strings.HasPrefix(normPrefix, "/") {
				normPrefix = "/" + normPrefix
			}
			if !strings.HasSuffix(normPrefix, "/") {
				normPrefix += "/"
			}
			if strings.HasPrefix(u.Path, normPrefix) {
				rel := strings.TrimPrefix(u.Path, normPrefix)
				out = append(out, filepath.Join(diskDir, filepath.FromSlash(rel)))
			}
		}
	}
	return out
}
