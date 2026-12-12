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

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/workspace"
)

// ScanOptions configures workspace source scanning for Canonical Source Grid construction.
type ScanOptions struct {
	Include                []string
	Exclude                []string
	DisableDefaultExcludes bool
	Workers                int
}

// AlwaysExcludedDirs are skipped at any directory depth.
var AlwaysExcludedDirs = map[string]bool{
	"node_modules":      true,
	".next":             true,
	".git":              true,
	".pwcov":            true,
	"playwright-report": true,
	"test-results":      true,
}

// PackageRootExcludedDirs are only skipped directly under the repository root or a workspace package root,
// so feature directories like `src/build/thing.ts` are still scanned.
var PackageRootExcludedDirs = map[string]bool{
	"dist":     true,
	"build":    true,
	"coverage": true,
}

var (
	reFuncDecl       = regexp.MustCompile(`\bfunction\s*\*?\s*([A-Za-z_$][A-Za-z0-9_$]*)?\s*(?:<[^(;]*>)?\s*\(`)
	reFuncExprAssign = regexp.MustCompile(`^(?:export\s+)?(?:const|let|var)\s+[A-Za-z_$][A-Za-z0-9_$]*(?:\s*:[^=]+)?=\s*(?:async)?$`)
	reArrowAssign    = regexp.MustCompile(`\b(?:const|let|var)\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*(?::[^=]+)?=\s*(?:async\s+)?(?:\([^)]*\)|[A-Za-z_$][A-Za-z0-9_$]*)\s*(?::[^=]+)?=>`)
	reClassMethod    = regexp.MustCompile(`^\s*(?:(?:public|private|protected|static|async|override)\s+)*(?:(?:get|set)\s+)?([A-Za-z_$][A-Za-z0-9_$]*)\s*(?:<[^>]*>)?\s*\([^)]*\)\s*(?::\s*[^{=]+)?\{`)
	reArrowBare   = regexp.MustCompile(`=>`)
	reIfStmt      = regexp.MustCompile(`\bif\s*\(`)
	reElseStmt    = regexp.MustCompile(`\belse\b`)
	reCaseStmt    = regexp.MustCompile(`\b(?:case\s+[^:]+|default)\s*:`)
	reLogicalOp   = regexp.MustCompile(`(&&|\|\||\?\?)`)
	// Match ternary `?` only when not preceded by `?` and not followed by `.` (optional chaining),
	// `?` (nullish coalescing), or optional-whitespace + `:` (TS optional param/property `a?: T`).
	reTernaryQ    = regexp.MustCompile(`\?`)
	reClosingJSX  = regexp.MustCompile(`^</[A-Za-z0-9_.$]*>\s*;?$`)
)

var nonMethodKeywords = map[string]bool{
	"if": true, "for": true, "while": true, "switch": true, "catch": true,
	"function": true, "return": true, "else": true, "try": true, "do": true, "with": true,
}

// byteToUTF16Col converts a UTF-8 byte offset within a single line to a 0-based UTF-16 code unit column
// matching SourceMap v3 and V8 column coordinates.
func byteToUTF16Col(line string, byteIdx int) int {
	if byteIdx <= 0 {
		return 0
	}
	if byteIdx > len(line) {
		byteIdx = len(line)
	}
	col := 0
	for i, r := range line {
		if i >= byteIdx {
			break
		}
		if r > 0xFFFF {
			col += 2
		} else {
			col++
		}
	}
	return col
}

// trimExprByteRange shrinks [start, end) to exclude surrounding whitespace and trailing `;`.
func trimExprByteRange(line string, start, end int) (int, int) {
	if start < 0 {
		start = 0
	}
	if end > len(line) {
		end = len(line)
	}
	for start < end && (line[start] == ' ' || line[start] == '\t') {
		start++
	}
	for end > start && (line[end-1] == ' ' || line[end-1] == '\t' || line[end-1] == ';') {
		end--
	}
	return start, end
}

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
	inTypeAliasExpr := false
	inImportBlock := false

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

		// Track multi-line import / re-export statements:
		//   import {
		//     Backdrop,
		//   } from '@mui/material';
		if inImportBlock {
			if strings.Contains(trimmed, "from ") || strings.HasSuffix(trimmed, ";") || strings.Contains(trimmed, "}") && strings.Contains(trimmed, "from") {
				inImportBlock = false
			}
			continue
		}

		// Track multi-line TypeScript interface / type object / inline parameter type blocks
		// so type-only lines (e.g. `}: {`, `searchParams: { ... };`) are excluded.
		if inTypeBlock {
			for _, ch := range trimmed {
				if ch == '{' {
					typeBraceDepth++
				} else if ch == '}' {
					typeBraceDepth--
					if typeBraceDepth <= 0 {
						inTypeBlock = false
						typeBraceDepth = 0
						break
					}
				}
			}
			continue
		}

		// Track multi-line non-brace type aliases (e.g. `type Role =\n  | 'admin'\n  | 'user';`).
		if inTypeAliasExpr {
			if strings.HasPrefix(trimmed, "|") || strings.HasPrefix(trimmed, "&") {
				if strings.HasSuffix(trimmed, ";") {
					inTypeAliasExpr = false
				}
				continue
			}
			if strings.HasSuffix(trimmed, ";") && !startsRuntimeStatement(trimmed) {
				inTypeAliasExpr = false
				continue
			}
			inTypeAliasExpr = false
		}

		if isTypeOnlyLine(trimmed) || isInlineParamTypeBlockStart(trimmed) {
			bracePart := trimmed
			if isInlineParamTypeBlockStart(trimmed) {
				if colonIdx := strings.IndexByte(trimmed, ':'); colonIdx >= 0 {
					bracePart = trimmed[colonIdx+1:]
				}
			}
			if strings.Contains(bracePart, "{") {
				depth := strings.Count(bracePart, "{") - strings.Count(bracePart, "}")
				if depth > 0 {
					inTypeBlock = true
					typeBraceDepth = depth
				}
			} else if (strings.HasPrefix(trimmed, "type ") || strings.HasPrefix(trimmed, "export type ")) && !strings.HasSuffix(trimmed, ";") {
				inTypeAliasExpr = true
			}
			continue
		}

		if isMultiLineImportStart(trimmed) {
			inImportBlock = true
			continue
		}

		if isImportOrDirectiveOnly(origTrimmed) || isImportOrDirectiveOnly(trimmed) || isPunctuationOnly(trimmed) || reClosingJSX.MatchString(trimmed) {
			continue
		}

		// Mark line as executable (0 hits initially).
		fc.Lines[lineNum] = model.ProjectCounts{}

		origLine := rawLine
		if idx < len(rawLines) {
			origLine = rawLines[idx]
		}

		// Detect functions & class methods.
		if m := reFuncDecl.FindStringSubmatchIndex(rawLine); m != nil {
			name := "<anonymous>"
			if m[2] >= 0 && m[3] > m[2] {
				name = rawLine[m[2]:m[3]]
			}
			endLine := findBlockEndLine(cleanedLines, idx)
			fc.Functions = append(fc.Functions, model.FunctionCoverage{
				Name:      name,
				StartLine: lineNum,
				StartCol:  byteToUTF16Col(origLine, m[0]),
				EndLine:   endLine,
				EndCol:    byteToUTF16Col(rawLines[min(endLine-1, len(rawLines)-1)], len(cleanedLines[endLine-1])),
				DeclLine:  isStandaloneFuncDeclPrefix(rawLine[:m[0]]),
				Counts:    model.ProjectCounts{},
			})
		} else if m := reArrowAssign.FindStringSubmatchIndex(rawLine); m != nil {
			name := rawLine[m[2]:m[3]]
			endLine := findBlockEndLine(cleanedLines, idx)
			prefix := strings.TrimSpace(rawLine[:m[0]])
			fc.Functions = append(fc.Functions, model.FunctionCoverage{
				Name:      name,
				StartLine: lineNum,
				StartCol:  byteToUTF16Col(origLine, m[0]),
				EndLine:   endLine,
				EndCol:    byteToUTF16Col(rawLines[min(endLine-1, len(rawLines)-1)], len(cleanedLines[endLine-1])),
				DeclLine:  prefix == "" || prefix == "export",
				Counts:    model.ProjectCounts{},
			})
		} else if m := reClassMethod.FindStringSubmatchIndex(rawLine); m != nil {
			name := rawLine[m[2]:m[3]]
			if !nonMethodKeywords[name] {
				endLine := findBlockEndLine(cleanedLines, idx)
				fc.Functions = append(fc.Functions, model.FunctionCoverage{
					Name:      name,
					StartLine: lineNum,
					StartCol:  byteToUTF16Col(origLine, m[2]),
					EndLine:   endLine,
					EndCol:    byteToUTF16Col(rawLines[min(endLine-1, len(rawLines)-1)], len(cleanedLines[endLine-1])),
					DeclLine:  true,
					Counts:    model.ProjectCounts{},
				})
			}
		} else if loc := reArrowBare.FindStringIndex(rawLine); loc != nil && !strings.HasPrefix(trimmed, "type ") {
			endLine := findBlockEndLine(cleanedLines, idx)
			fc.Functions = append(fc.Functions, model.FunctionCoverage{
				Name:      "<arrow>",
				StartLine: lineNum,
				StartCol:  byteToUTF16Col(origLine, loc[0]),
				EndLine:   endLine,
				EndCol:    byteToUTF16Col(rawLines[min(endLine-1, len(rawLines)-1)], len(cleanedLines[endLine-1])),
				Counts:    model.ProjectCounts{},
			})
		}

		// Detect branches with distinct arm spans and UTF-16 column coordinates.
		if loc := reIfStmt.FindStringIndex(rawLine); loc != nil {
			consequentEnd := findBlockEndLine(cleanedLines, idx)
			bodyStartLine := lineNum
			bodyStartByteCol := findConditionEndCol(rawLine, loc[0])
			bodyStartCol := byteToUTF16Col(origLine, bodyStartByteCol)
			if bodyStartByteCol >= len(rawLine) && consequentEnd > lineNum {
				bodyStartLine = lineNum + 1
				bodyStartCol = 0
			}
			consequentEndCol := byteToUTF16Col(rawLines[min(consequentEnd-1, len(rawLines)-1)], len(cleanedLines[consequentEnd-1]))

			elseLineIdx := findElseClauseLine(cleanedLines, consequentEnd-1)
			if elseLineIdx >= 0 {
				elseEnd := findBlockEndLine(cleanedLines, elseLineIdx)
				elseStartLine := elseLineIdx + 1
				elseStartCol := 0
				if eLoc := reElseStmt.FindStringIndex(cleanedLines[elseLineIdx]); eLoc != nil {
					elseStartCol = byteToUTF16Col(rawLines[min(elseLineIdx, len(rawLines)-1)], eLoc[1])
					if elseEnd > elseStartLine {
						elseStartLine++
						elseStartCol = 0
					}
				}
				elseEndCol := byteToUTF16Col(rawLines[min(elseEnd-1, len(rawLines)-1)], len(cleanedLines[elseEnd-1]))
				fc.Branches = append(fc.Branches,
					model.BranchCoverage{
						ID: branchID, Arm: 0,
						StartLine: bodyStartLine, StartCol: bodyStartCol, EndLine: consequentEnd, EndCol: consequentEndCol,
						Counts: model.ProjectCounts{},
					},
					model.BranchCoverage{
						ID: branchID, Arm: 1,
						StartLine: elseStartLine, StartCol: elseStartCol, EndLine: elseEnd, EndCol: elseEndCol,
						Counts: model.ProjectCounts{},
					},
				)
			} else {
				// Single-arm if (cond) { body }: Arm 0 = condition evaluation, Arm 1 = body execution.
				fc.Branches = append(fc.Branches,
					model.BranchCoverage{
						ID: branchID, Arm: 0,
						StartLine: lineNum, StartCol: byteToUTF16Col(origLine, loc[0]), EndLine: lineNum, EndCol: bodyStartCol,
						Counts: model.ProjectCounts{},
					},
					model.BranchCoverage{
						ID: branchID, Arm: 1,
						StartLine: bodyStartLine, StartCol: bodyStartCol, EndLine: consequentEnd, EndCol: consequentEndCol,
						Counts: model.ProjectCounts{},
					},
				)
			}
			branchID++
		} else if loc := reElseStmt.FindStringIndex(rawLine); loc != nil {
			_ = loc
		}

		if loc := reCaseStmt.FindStringIndex(rawLine); loc != nil {
			fc.Branches = append(fc.Branches, model.BranchCoverage{
				ID: branchID, Arm: 0,
				StartLine: lineNum, StartCol: byteToUTF16Col(origLine, loc[0]), EndLine: lineNum, EndCol: byteToUTF16Col(origLine, loc[1]),
				Counts: model.ProjectCounts{},
			})
			branchID++
		}

		if locs := reLogicalOp.FindAllStringIndex(rawLine, -1); len(locs) > 0 {
			stmtStartByte := len(rawLine) - len(strings.TrimLeft(rawLine, " \t"))
			for i, loc := range locs {
				leftStart := stmtStartByte
				if i > 0 {
					leftStart = locs[i-1][1]
				}
				rightEnd := len(rawLine)
				if i+1 < len(locs) {
					rightEnd = locs[i+1][0]
				}
				ls, le := trimExprByteRange(rawLine, leftStart, loc[0])
				rs, re := trimExprByteRange(rawLine, loc[1], rightEnd)
				fc.Branches = append(fc.Branches,
					model.BranchCoverage{
						ID: branchID, Arm: 0,
						StartLine: lineNum, StartCol: byteToUTF16Col(origLine, ls), EndLine: lineNum, EndCol: byteToUTF16Col(origLine, le),
						Counts: model.ProjectCounts{},
					},
					model.BranchCoverage{
						ID: branchID, Arm: 1,
						StartLine: lineNum, StartCol: byteToUTF16Col(origLine, rs), EndLine: lineNum, EndCol: byteToUTF16Col(origLine, re),
						Counts: model.ProjectCounts{},
					},
				)
				branchID++
			}
		}

		for _, loc := range reTernaryQ.FindAllStringIndex(rawLine, -1) {
			qIdx := loc[0]
			// Skip `??` (nullish coalescing) and `?.` (optional chaining) and `?:` (TS optional param/property).
			if qIdx > 0 && rawLine[qIdx-1] == '?' {
				continue
			}
			if qIdx+1 < len(rawLine) && (rawLine[qIdx+1] == '?' || rawLine[qIdx+1] == '.') {
				continue
			}
			afterQ := strings.TrimLeft(rawLine[qIdx+1:], " \t")
			if strings.HasPrefix(afterQ, ":") {
				// Optional TypeScript parameter or property annotation like `a?: number`
				continue
			}
			colonRel := strings.IndexByte(rawLine[qIdx+1:], ':')
			if colonRel <= 0 {
				continue
			}
			colonByte := qIdx + 1 + colonRel
			arm0Start, arm0End := trimExprByteRange(rawLine, qIdx+1, colonByte)
			arm1Start, arm1End := trimExprByteRange(rawLine, colonByte+1, len(rawLine))
			fc.Branches = append(fc.Branches,
				model.BranchCoverage{
					ID: branchID, Arm: 0,
					StartLine: lineNum, StartCol: byteToUTF16Col(origLine, arm0Start), EndLine: lineNum, EndCol: byteToUTF16Col(origLine, arm0End),
					Counts: model.ProjectCounts{},
				},
				model.BranchCoverage{
					ID: branchID, Arm: 1,
					StartLine: lineNum, StartCol: byteToUTF16Col(origLine, arm1Start), EndLine: lineNum, EndCol: byteToUTF16Col(origLine, arm1End),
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

	// Collect repository root and workspace package roots so dist/build/coverage
	// are only skipped directly under package roots (not inside src/build/).
	packageRoots := map[string]bool{".": true}
	if res != nil {
		for _, wp := range res.Projects {
			norm := strings.Trim(filepath.ToSlash(wp.Root), "/")
			if norm == "" {
				norm = "."
			}
			packageRoots[norm] = true
		}
	}

	var candidatePaths []string
	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if AlwaysExcludedDirs[name] {
				return filepath.SkipDir
			}
			if PackageRootExcludedDirs[name] {
				if parentRel, relErr := filepath.Rel(absRoot, filepath.Dir(path)); relErr == nil {
					parentPOSIX := filepath.ToSlash(parentRel)
					if packageRoots[parentPOSIX] {
						return filepath.SkipDir
					}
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
		if matchesExclude(relPOSIX, opts.Exclude, opts.DisableDefaultExcludes) {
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

// isStandaloneFuncDeclPrefix reports whether the source text before `function` on a line
// consists solely of declaration modifiers (`export`, `default`, `async`, `declare`) or a
// standalone variable declaration (`[export] const/let/var name = [async]`), rather than an
// outer call or return expression (such as `app.use(function() {})` or `return function() {}`).
func isStandaloneFuncDeclPrefix(rawPrefix string) bool {
	trimmed := strings.TrimSpace(rawPrefix)
	if trimmed == "" {
		return true
	}
	if reFuncExprAssign.MatchString(trimmed) {
		return true
	}
	for _, tok := range strings.Fields(trimmed) {
		switch tok {
		case "export", "default", "async", "declare":
			continue
		default:
			return false
		}
	}
	return true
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

// isInlineParamTypeBlockStart matches destructured parameter type annotation lines like `}: {` or `}: Props) {`.
func isInlineParamTypeBlockStart(trimmed string) bool {
	if !strings.HasPrefix(trimmed, "}") && !strings.HasPrefix(trimmed, ")") {
		return false
	}
	rest := strings.TrimSpace(trimmed[1:])
	if !strings.HasPrefix(rest, ":") {
		return false
	}
	afterColon := strings.TrimSpace(rest[1:])
	// `}: {` starts an inline object type annotation block.
	return strings.HasPrefix(afterColon, "{")
}

// isMultiLineImportStart detects `import {` or `export {` statements that span multiple lines.
func isMultiLineImportStart(trimmed string) bool {
	if strings.HasPrefix(trimmed, "import ") || strings.HasPrefix(trimmed, "export {") || strings.HasPrefix(trimmed, "export type {") {
		if strings.Contains(trimmed, "{") && !strings.Contains(trimmed, "}") {
			return true
		}
	}
	return false
}

func findConditionEndCol(line string, ifStart int) int {
	open := strings.IndexByte(line[ifStart:], '(')
	if open < 0 {
		return len(line)
	}
	depth := 0
	for i := ifStart + open; i < len(line); i++ {
		if line[i] == '(' {
			depth++
		} else if line[i] == ')' {
			depth--
			if depth == 0 {
				return i + 1
			}
		}
	}
	return len(line)
}

func findElseClauseLine(lines []string, consequentEndIdx int) int {
	if consequentEndIdx < 0 || consequentEndIdx >= len(lines) {
		return -1
	}
	// Check `} else {` on the same line as closing brace.
	if reElseStmt.MatchString(lines[consequentEndIdx]) {
		return consequentEndIdx
	}
	// Check next non-empty line for `else {` or `else if`.
	for i := consequentEndIdx + 1; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "else") && reElseStmt.MatchString(t) {
			return i
		}
		break
	}
	return -1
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

func matchesExclude(relPOSIX string, excludes []string, disableDefaults bool) bool {
	if !disableDefaults {
		if strings.Contains(relPOSIX, ".test.") || strings.Contains(relPOSIX, ".spec.") || strings.Contains(relPOSIX, ".stories.") {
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

func startsRuntimeStatement(trimmed string) bool {
	for _, kw := range []string{
		"export ", "import ", "const ", "let ", "var ", "function ", "async ",
		"class ", "return ", "if ", "if(", "for ", "for(", "while ", "while(",
		"switch ", "switch(", "throw ", "try ", "try{", "await ", "yield ",
	} {
		if strings.HasPrefix(trimmed, kw) {
			return true
		}
	}
	return false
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
