package astgrid

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"

	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/workspace"
)

// ScanOptions configures workspace source scanning for Canonical Source Grid construction.
type ScanOptions struct {
	Include []string
	Exclude []string
	Workers int
}

// DefaultExcludes are always skipped when scanning workspace source files.
var DefaultExcludes = []string{
	"node_modules",
	".next",
	".git",
	"dist",
	"build",
	"coverage",
	".pwcov",
	"playwright-report",
	"test-results",
}

var (
	reFuncDecl   = regexp.MustCompile(`\bfunction\s*\*?\s*([A-Za-z_$][A-Za-z0-9_$]*)?\s*\(`)
	reArrowAssign = regexp.MustCompile(`\b(?:const|let|var)\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*(?::[^=]+)?=\s*(?:async\s+)?(?:\([^)]*\)|[A-Za-z_$][A-Za-z0-9_$]*)\s*(?::[^=]+)?=>`)
	reArrowBare  = regexp.MustCompile(`=>`)
	reIfStmt     = regexp.MustCompile(`\bif\s*\(`)
	reElseStmt   = regexp.MustCompile(`\belse\b`)
	reCaseStmt   = regexp.MustCompile(`\b(?:case\s+[^:]+|default)\s*:`)
	reLogicalOp  = regexp.MustCompile(`(&&|\|\||\?\?)`)
	reTernary    = regexp.MustCompile(`\?[^.?]`)
)

// ScanSource parses a single TS/TSX/JS/JSX source buffer into a Canonical FileCoverage grid
// with all execution counts initialized to zero (ready for V8 projection or 0% untouched reporting).
func ScanSource(relPath, workspaceProject string, src []byte) *model.FileCoverage {
	sum := sha256.Sum256(src)
	fc := model.NewFileCoverage(relPath, workspaceProject, "sha256:"+hex.EncodeToString(sum[:8]))

	rawLines := strings.Split(string(src), "\n")
	cleanedLines := stripCommentsAndStringsByLine(string(src))
	branchID := 0
	inTypeBlock := false
	typeBraceDepth := 0

	for idx, rawLine := range cleanedLines {
		lineNum := idx + 1
		trimmed := strings.TrimSpace(rawLine)
		if trimmed == "" {
			continue
		}
		origTrimmed := ""
		if idx < len(rawLines) {
			origTrimmed = strings.TrimSpace(rawLines[idx])
		}

		// Track multi-line TypeScript interface / type object blocks so type-only lines are excluded.
		if inTypeBlock {
			typeBraceDepth += strings.Count(trimmed, "{") - strings.Count(trimmed, "}")
			if typeBraceDepth <= 0 {
				inTypeBlock = false
				typeBraceDepth = 0
			}
			continue
		}

		if isTypeOnlyLine(trimmed) {
			if strings.Contains(trimmed, "{") {
				depth := strings.Count(trimmed, "{") - strings.Count(trimmed, "}")
				if depth > 0 {
					inTypeBlock = true
					typeBraceDepth = depth
				}
			}
			continue
		}

		if isImportOrDirectiveOnly(origTrimmed) || isImportOrDirectiveOnly(trimmed) || isPunctuationOnly(trimmed) {
			continue
		}

		// Mark line as executable (0 hits initially).
		fc.Lines[lineNum] = model.ProjectCounts{}

		// Detect functions.
		if m := reFuncDecl.FindStringSubmatchIndex(rawLine); m != nil {
			name := "<anonymous>"
			if m[2] >= 0 && m[3] > m[2] {
				name = rawLine[m[2]:m[3]]
			}
			endLine := findBlockEndLine(cleanedLines, idx)
			fc.Functions = append(fc.Functions, model.FunctionCoverage{
				Name:      name,
				StartLine: lineNum,
				StartCol:  m[0],
				EndLine:   endLine,
				EndCol:    len(cleanedLines[endLine-1]),
				Counts:    model.ProjectCounts{},
			})
		} else if m := reArrowAssign.FindStringSubmatchIndex(rawLine); m != nil {
			name := rawLine[m[2]:m[3]]
			endLine := findBlockEndLine(cleanedLines, idx)
			fc.Functions = append(fc.Functions, model.FunctionCoverage{
				Name:      name,
				StartLine: lineNum,
				StartCol:  m[0],
				EndLine:   endLine,
				EndCol:    len(cleanedLines[endLine-1]),
				Counts:    model.ProjectCounts{},
			})
		} else if loc := reArrowBare.FindStringIndex(rawLine); loc != nil && !strings.HasPrefix(trimmed, "type ") {
			endLine := findBlockEndLine(cleanedLines, idx)
			fc.Functions = append(fc.Functions, model.FunctionCoverage{
				Name:      "<arrow>",
				StartLine: lineNum,
				StartCol:  loc[0],
				EndLine:   endLine,
				EndCol:    len(cleanedLines[endLine-1]),
				Counts:    model.ProjectCounts{},
			})
		}

		// Detect branches.
		if loc := reIfStmt.FindStringIndex(rawLine); loc != nil {
			endLine := findBlockEndLine(cleanedLines, idx)
			fc.Branches = append(fc.Branches,
				model.BranchCoverage{
					ID: branchID, Arm: 0,
					StartLine: lineNum, StartCol: loc[0], EndLine: endLine, EndCol: len(cleanedLines[endLine-1]),
					Counts: model.ProjectCounts{},
				},
				model.BranchCoverage{
					ID: branchID, Arm: 1,
					StartLine: lineNum, StartCol: loc[0], EndLine: endLine, EndCol: len(cleanedLines[endLine-1]),
					Counts: model.ProjectCounts{},
				},
			)
			branchID++
		} else if loc := reElseStmt.FindStringIndex(rawLine); loc != nil {
			// Else arm already paired with preceding if; if standalone else-if it was caught above.
			_ = loc
		}

		if loc := reCaseStmt.FindStringIndex(rawLine); loc != nil {
			fc.Branches = append(fc.Branches, model.BranchCoverage{
				ID: branchID, Arm: 0,
				StartLine: lineNum, StartCol: loc[0], EndLine: lineNum, EndCol: loc[1],
				Counts: model.ProjectCounts{},
			})
			branchID++
		}

		if locs := reLogicalOp.FindAllStringIndex(rawLine, -1); len(locs) > 0 {
			for _, loc := range locs {
				fc.Branches = append(fc.Branches,
					model.BranchCoverage{
						ID: branchID, Arm: 0,
						StartLine: lineNum, StartCol: loc[0], EndLine: lineNum, EndCol: loc[1],
						Counts: model.ProjectCounts{},
					},
					model.BranchCoverage{
						ID: branchID, Arm: 1,
						StartLine: lineNum, StartCol: loc[1], EndLine: lineNum, EndCol: len(rawLine),
						Counts: model.ProjectCounts{},
					},
				)
				branchID++
			}
		}

		if loc := reTernary.FindStringIndex(rawLine); loc != nil && strings.Contains(rawLine[loc[0]:], ":") {
			fc.Branches = append(fc.Branches,
				model.BranchCoverage{
					ID: branchID, Arm: 0,
					StartLine: lineNum, StartCol: loc[0], EndLine: lineNum, EndCol: len(rawLine),
					Counts: model.ProjectCounts{},
				},
				model.BranchCoverage{
					ID: branchID, Arm: 1,
					StartLine: lineNum, StartCol: loc[0], EndLine: lineNum, EndCol: len(rawLine),
					Counts: model.ProjectCounts{},
				},
			)
			branchID++
		}
	}

	return fc
}

// ScanWorkspace scans all matching source files under rootDir in parallel and returns
// a map of Monorepo-relative POSIX paths to initialized 0% FileCoverage entries.
func ScanWorkspace(rootDir string, res *workspace.Resolver, opts ScanOptions) (map[string]*model.FileCoverage, error) {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return nil, err
	}

	var candidatePaths []string
	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			for _, skip := range DefaultExcludes {
				if name == skip {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if !isSourceExt(d.Name()) {
			return nil
		}
		if strings.HasSuffix(d.Name(), ".d.ts") {
			return nil
		}
		rel, err := filepath.Rel(absRoot, path)
		if err != nil {
			return nil
		}
		relPOSIX := filepath.ToSlash(rel)
		if matchesExclude(relPOSIX, opts.Exclude) {
			return nil
		}
		if len(opts.Include) > 0 && !matchesAnyGlob(relPOSIX, opts.Include) {
			return nil
		}
		candidatePaths = append(candidatePaths, relPOSIX)
		return nil
	})
	if err != nil {
		return nil, err
	}

	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.GOMAXPROCS(0)
	}
	if workers < 1 {
		workers = 1
	}

	type job struct{ relPath string }
	jobs := make(chan job, len(candidatePaths))
	for _, p := range candidatePaths {
		jobs <- job{relPath: p}
	}
	close(jobs)

	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		result = make(map[string]*model.FileCoverage, len(candidatePaths))
	)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range jobs {
				fullPath := filepath.Join(absRoot, filepath.FromSlash(j.relPath))
				src, readErr := os.ReadFile(fullPath)
				if readErr != nil {
					continue
				}
				projID := "root"
				if res != nil {
					projID = res.ResolveProject(j.relPath)
				}
				fc := ScanSource(j.relPath, projID, src)
				mu.Lock()
				result[j.relPath] = fc
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return result, nil
}

func isSourceExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs":
		return true
	default:
		return false
	}
}

func isTypeOnlyLine(trimmed string) bool {
	prefixes := []string{
		"interface ", "export interface ",
		"type ", "export type ",
		"import type ", "declare ", "export declare ",
	}
	for _, p := range prefixes {
		if strings.HasPrefix(trimmed, p) {
			return true
		}
	}
	return false
}

func isImportOrDirectiveOnly(trimmed string) bool {
	if strings.HasPrefix(trimmed, "import ") || strings.HasPrefix(trimmed, "export {") || strings.HasPrefix(trimmed, "export *") {
		return true
	}
	unquoted := strings.TrimSuffix(trimmed, ";")
	unquoted = strings.TrimSpace(unquoted)
	if len(unquoted) >= 2 && ((unquoted[0] == '"' && unquoted[len(unquoted)-1] == '"') || (unquoted[0] == '\'' && unquoted[len(unquoted)-1] == '\'')) {
		directive := unquoted[1 : len(unquoted)-1]
		switch directive {
		case "use client", "use server", "use strict", "use cache", "use cache: private", "use cache: remote", "use no memo":
			return true
		}
	}
	return false
}

func isPunctuationOnly(trimmed string) bool {
	for _, r := range trimmed {
		switch r {
		case '{', '}', '(', ')', '[', ']', ';', ',', ' ', '\t':
			continue
		default:
			return false
		}
	}
	return true
}

func findBlockEndLine(lines []string, startIdx int) int {
	depth := 0
	foundOpen := false
	for i := startIdx; i < len(lines); i++ {
		for _, ch := range lines[i] {
			if ch == '{' {
				depth++
				foundOpen = true
			} else if ch == '}' {
				depth--
				if foundOpen && depth <= 0 {
					return i + 1
				}
			}
		}
		if !foundOpen && i > startIdx {
			return startIdx + 1
		}
	}
	return startIdx + 1
}

// stripCommentsAndStringsByLine replaces comments and string/template literal contents
// with spaces while preserving line count and column offsets.
func stripCommentsAndStringsByLine(src string) []string {
	var out strings.Builder
	out.Grow(len(src))

	const (
		stateNormal = iota
		stateLineComment
		stateBlockComment
		stateSingleQuote
		stateDoubleQuote
		stateTemplate
	)

	state := stateNormal
	n := len(src)
	for i := 0; i < n; i++ {
		ch := src[i]
		var next byte
		if i+1 < n {
			next = src[i+1]
		}

		switch state {
		case stateNormal:
			if ch == '/' && next == '/' {
				state = stateLineComment
				out.WriteByte(' ')
				out.WriteByte(' ')
				i++
			} else if ch == '/' && next == '*' {
				state = stateBlockComment
				out.WriteByte(' ')
				out.WriteByte(' ')
				i++
			} else if ch == '\'' {
				state = stateSingleQuote
				out.WriteByte('\'')
			} else if ch == '"' {
				state = stateDoubleQuote
				out.WriteByte('"')
			} else if ch == '`' {
				state = stateTemplate
				out.WriteByte('`')
			} else {
				out.WriteByte(ch)
			}

		case stateLineComment:
			if ch == '\n' {
				state = stateNormal
				out.WriteByte('\n')
			} else {
				out.WriteByte(' ')
			}

		case stateBlockComment:
			if ch == '*' && next == '/' {
				state = stateNormal
				out.WriteByte(' ')
				out.WriteByte(' ')
				i++
			} else if ch == '\n' {
				out.WriteByte('\n')
			} else {
				out.WriteByte(' ')
			}

		case stateSingleQuote:
			if ch == '\\' && i+1 < n {
				out.WriteByte(' ')
				out.WriteByte(' ')
				i++
			} else if ch == '\'' {
				state = stateNormal
				out.WriteByte('\'')
			} else if ch == '\n' {
				state = stateNormal
				out.WriteByte('\n')
			} else {
				out.WriteByte(' ')
			}

		case stateDoubleQuote:
			if ch == '\\' && i+1 < n {
				out.WriteByte(' ')
				out.WriteByte(' ')
				i++
			} else if ch == '"' {
				state = stateNormal
				out.WriteByte('"')
			} else if ch == '\n' {
				state = stateNormal
				out.WriteByte('\n')
			} else {
				out.WriteByte(' ')
			}

		case stateTemplate:
			if ch == '\\' && i+1 < n {
				out.WriteByte(' ')
				out.WriteByte(' ')
				i++
			} else if ch == '`' {
				state = stateNormal
				out.WriteByte('`')
			} else if ch == '\n' {
				out.WriteByte('\n')
			} else {
				out.WriteByte(' ')
			}
		}
	}

	return strings.Split(out.String(), "\n")
}

func matchesExclude(relPOSIX string, excludes []string) bool {
	if strings.Contains(relPOSIX, ".test.") || strings.Contains(relPOSIX, ".spec.") || strings.Contains(relPOSIX, ".stories.") {
		if len(excludes) == 0 {
			return true
		}
	}
	return matchesAnyGlob(relPOSIX, excludes)
}

func matchesAnyGlob(relPOSIX string, patterns []string) bool {
	for _, pat := range patterns {
		if globMatch(filepath.ToSlash(pat), relPOSIX) {
			return true
		}
	}
	return false
}

// globMatch supports *, **, and {a,b} brace expansion on POSIX paths.
func globMatch(pattern, target string) bool {
	for _, expanded := range expandBraces(pattern) {
		if matchDoubleStar(expanded, target) {
			return true
		}
	}
	return false
}

func expandBraces(pat string) []string {
	open := strings.IndexByte(pat, '{')
	if open < 0 {
		return []string{pat}
	}
	close := strings.IndexByte(pat[open:], '}')
	if close < 0 {
		return []string{pat}
	}
	close += open
	prefix := pat[:open]
	suffix := pat[close+1:]
	parts := strings.Split(pat[open+1:close], ",")
	var out []string
	for _, p := range parts {
		out = append(out, expandBraces(prefix+p+suffix)...)
	}
	return out
}

func matchDoubleStar(pattern, target string) bool {
	patSegs := strings.Split(strings.TrimPrefix(pattern, "./"), "/")
	tgtSegs := strings.Split(strings.TrimPrefix(target, "./"), "/")
	return matchSegs(patSegs, tgtSegs)
}

func matchSegs(pat, tgt []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			pat = pat[1:]
			if len(pat) == 0 {
				return true
			}
			for i := 0; i <= len(tgt); i++ {
				if matchSegs(pat, tgt[i:]) {
					return true
				}
			}
			return false
		}
		if len(tgt) == 0 {
			return false
		}
		ok, err := filepath.Match(pat[0], tgt[0])
		if err != nil || !ok {
			return false
		}
		pat = pat[1:]
		tgt = tgt[1:]
	}
	return len(tgt) == 0
}
