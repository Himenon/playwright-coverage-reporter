package astgrid

import (
	"regexp"
	"strings"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
)

// Limits for scanning a function head or body across lines, so a malformed source cannot make
// the scanner walk the whole file for every line.
const (
	maxHeadLines = 60
	maxBodyLines = 2000
)

var (
	// reArrowAssignOpen matches `const name = (` / `const name = async (` / `const name = <T,>(` whose
	// parameter list continues on the following lines. Group 1 is the name, group 2 the value start.
	reArrowAssignOpen = regexp.MustCompile(`\b(?:const|let|var)\s+([A-Za-z_$][A-Za-z0-9_$]*)\s*(?::[^=]+)?=\s*((?:async\s*)?(?:<[^>]*>\s*)?\()`)
	// reMethodOpen matches a class / object method head `name(` (with modifiers) whose parameter
	// list continues on the following lines. Group 1 is the name.
	reMethodOpen = regexp.MustCompile(`^\s*(?:(?:public|private|protected|static|async|override|readonly)\s+)*(?:(?:get|set)\s+)?\*?\s*([A-Za-z_$][A-Za-z0-9_$]*)\s*(?:<[^>]*>)?\s*\(`)
	// rePropertyPrefix matches the `name:` (or `name =` class field) part before a function value.
	rePropertyPrefix = regexp.MustCompile(`([A-Za-z_$][A-Za-z0-9_$]*)\s*[:=]\s*$`)
	// reAsyncSuffix matches an `async` keyword right before a function value.
	reAsyncSuffix = regexp.MustCompile(`\basync\s*$`)
	// reDefaultValue matches `=` that is an assignment (parameter default value), not `=>`, `==`, `!=`, `<=`, `>=`.
	reDefaultValue = regexp.MustCompile(`(?:^|[^=!<>])=(?:[^=>]|$)`)
)

// funcShape describes where a function's declaration head and body are, in 0-based line indexes.
type funcShape struct {
	headEndIdx int  // line of `=>` (arrow function) or of the body `{` (function / method)
	endIdx     int  // line where the body ends
	endKnown   bool // endIdx was derived from the body (closing `}` or end of the expression)
	bodyOnHead bool // the head end line also holds body code after `=>` / `{`
}

type textPos struct {
	idx, col int
}

// nextNonSpace returns the first position at or after p that is not whitespace, crossing lines.
func nextNonSpace(lines []string, p textPos, limitIdx int) (textPos, bool) {
	for p.idx < len(lines) && p.idx <= limitIdx {
		line := lines[p.idx]
		for p.col < len(line) {
			if line[p.col] != ' ' && line[p.col] != '\t' && line[p.col] != '\r' {
				return p, true
			}
			p.col++
		}
		p = textPos{idx: p.idx + 1}
	}
	return p, false
}

// matchCloser finds the bracket closing the opener at p (lines[p.idx][p.col] is `(`, `[` or `{`).
// Only brackets of the same kind are counted; comments and strings are already blanked out.
func matchCloser(lines []string, p textPos, limitIdx int) (textPos, bool) {
	open := lines[p.idx][p.col]
	var closer byte
	switch open {
	case '(':
		closer = ')'
	case '[':
		closer = ']'
	case '{':
		closer = '}'
	default:
		return p, false
	}
	depth := 0
	for idx := p.idx; idx < len(lines) && idx <= limitIdx; idx++ {
		start := 0
		if idx == p.idx {
			start = p.col
		}
		line := lines[idx]
		for col := start; col < len(line); col++ {
			switch line[col] {
			case open:
				depth++
			case closer:
				depth--
				if depth == 0 {
					return textPos{idx: idx, col: col}, true
				}
			}
		}
	}
	return p, false
}

// isArrowAt reports whether `=>` starts at p.
func isArrowAt(lines []string, p textPos) bool {
	line := lines[p.idx]
	return p.col+1 < len(line) && line[p.col] == '=' && line[p.col+1] == '>'
}

// shapeAfterParams classifies what follows the parameter list closed at `)` (closePos):
// `=> body` (arrow function), `{ body }` (function / method), or anything else (not a function,
// e.g. a call). An optional return type annotation `: Type` may sit between them.
func shapeAfterParams(lines []string, closePos textPos) (funcShape, bool, bool) {
	limit := closePos.idx + maxHeadLines
	p, ok := nextNonSpace(lines, textPos{idx: closePos.idx, col: closePos.col + 1}, limit)
	if !ok {
		return funcShape{}, false, false
	}
	if isArrowAt(lines, p) {
		return shapeFromArrow(lines, p), true, true
	}
	if lines[p.idx][p.col] == '{' {
		shape, ok := shapeFromBlock(lines, p)
		return shape, false, ok
	}
	if lines[p.idx][p.col] != ':' {
		return funcShape{}, false, false
	}

	// Return type annotation: skip the type until `=>` or the body `{` at bracket depth 0.
	// p walks the text one byte at a time; the line is read again at every step because an object
	// type (`): {` ... `} {`) moves p to the line where the type closes.
	depth := 0
	p.col++
	for p.idx < len(lines) && p.idx <= limit {
		line := lines[p.idx]
		if p.col >= len(line) {
			p = textPos{idx: p.idx + 1}
			continue
		}
		ch := line[p.col]
		switch {
		case ch == '=' && p.col+1 < len(line) && line[p.col+1] == '>':
			if depth == 0 {
				return shapeFromArrow(lines, p), true, true
			}
			p.col += 2 // `=>` inside a function type: skip the `>` so it is not read as a closer
			continue
		case ch == '(' || ch == '[' || ch == '<':
			depth++
		case ch == ')' || ch == ']' || ch == '>':
			depth--
		case ch == '{' && depth == 0:
			// `{` is either an object type (`): { a: string } =>`) or the body.
			typeEnd, ok := matchCloser(lines, p, limit)
			if !ok {
				return funcShape{}, false, false
			}
			after, ok := nextNonSpace(lines, textPos{idx: typeEnd.idx, col: typeEnd.col + 1}, limit)
			if ok && (isArrowAt(lines, after) || lines[after.idx][after.col] == '{' || lines[after.idx][after.col] == '|' || lines[after.idx][after.col] == '&') {
				p = after
				continue
			}
			shape, ok := shapeFromBlock(lines, p)
			return shape, false, ok
		case ch == ';' || ch == ',' || ch == '=':
			if depth == 0 {
				return funcShape{}, false, false
			}
		}
		p.col++
	}
	return funcShape{}, false, false
}

// shapeFromBlock describes a function whose body is the block opening at p.
func shapeFromBlock(lines []string, p textPos) (funcShape, bool) {
	end, ok := matchCloser(lines, p, p.idx+maxBodyLines)
	if !ok {
		return funcShape{}, false
	}
	rest := strings.TrimSpace(lines[p.idx][p.col+1:])
	return funcShape{
		headEndIdx: p.idx,
		endIdx:     end.idx,
		endKnown:   true,
		bodyOnHead: rest != "" && !isPunctuationOnly(rest),
	}, true
}

// shapeFromArrow describes an arrow function whose `=>` is at p.
func shapeFromArrow(lines []string, p textPos) funcShape {
	bodyStart, ok := nextNonSpace(lines, textPos{idx: p.idx, col: p.col + 2}, p.idx+maxHeadLines)
	if !ok {
		return funcShape{headEndIdx: p.idx, endIdx: p.idx}
	}
	if lines[bodyStart.idx][bodyStart.col] == '{' {
		if shape, ok := shapeFromBlock(lines, bodyStart); ok {
			shape.headEndIdx = p.idx
			if bodyStart.idx != p.idx {
				shape.bodyOnHead = false
			}
			return shape
		}
		return funcShape{headEndIdx: p.idx, endIdx: p.idx}
	}
	return funcShape{
		headEndIdx: p.idx,
		endIdx:     expressionEndIdx(lines, bodyStart),
		endKnown:   true,
		bodyOnHead: bodyStart.idx == p.idx,
	}
}

// expressionEndIdx estimates the last line of an arrow function's expression body starting at p.
// The expression ends at `;` or `,` outside brackets, at a bracket closing the enclosing call, or
// at a line end when the next line does not continue the expression with an operator.
func expressionEndIdx(lines []string, p textPos) int {
	depth := 0
	for idx := p.idx; idx < len(lines) && idx <= p.idx+maxBodyLines; idx++ {
		start := 0
		if idx == p.idx {
			start = p.col
		}
		line := lines[idx]
		for col := start; col < len(line); col++ {
			switch line[col] {
			case '(', '[', '{':
				depth++
			case ')', ']', '}':
				depth--
				if depth < 0 {
					return idx
				}
			case ';', ',':
				if depth == 0 {
					return idx
				}
			}
		}
		if depth > 0 {
			continue
		}
		trimmed := strings.TrimSpace(line[start:])
		if trimmed != "" && strings.ContainsRune("([{,?:+-*/%&|=<>.!", rune(trimmed[len(trimmed)-1])) {
			continue
		}
		next, ok := nextNonSpace(lines, textPos{idx: idx + 1}, idx+maxHeadLines)
		if !ok {
			return idx
		}
		if trimmed == "" || strings.ContainsRune(".?:+-*/%&|=<>", rune(lines[next.idx][next.col])) {
			continue
		}
		return idx
	}
	return p.idx
}

// shapeFromParamOpen describes the function whose parameter list opens at p (`(`).
// isArrow tells an arrow function from a function / method; ok is false when the parentheses are
// not a parameter list (for example a call `foo(` whose `)` is followed by `;`).
func shapeFromParamOpen(lines []string, p textPos) (shape funcShape, isArrow bool, ok bool) {
	closePos, ok := matchCloser(lines, p, p.idx+maxHeadLines)
	if !ok {
		return funcShape{}, false, false
	}
	return shapeAfterParams(lines, closePos)
}

// unclosedParens returns the byte columns of `(` on the line that are not closed on the same line,
// from the last one to the first one.
func unclosedParens(line string) []int {
	var stack []int
	for col := 0; col < len(line); col++ {
		switch line[col] {
		case '(':
			stack = append(stack, col)
		case ')':
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	for i, j := 0, len(stack)-1; i < j; i, j = i+1, j-1 {
		stack[i], stack[j] = stack[j], stack[i]
	}
	return stack
}

// valueStartByte moves a function value position back over a directly preceding `async` keyword.
func valueStartByte(line string, b int) int {
	if loc := reAsyncSuffix.FindStringIndex(line[:b]); loc != nil {
		return loc[0]
	}
	return b
}

// arrowParamStartByte finds where the parameters of the arrow function whose `=>` is at arrowByte
// start on the same line: the `(` of a parameter list ending at that `=>`, or a single parameter name.
func arrowParamStartByte(lines []string, idx, arrowByte int) int {
	line := lines[idx]
	for col := 0; col < arrowByte; col++ {
		if line[col] != '(' {
			continue
		}
		closePos, ok := matchCloser(lines, textPos{idx: idx, col: col}, idx)
		if !ok || closePos.col >= arrowByte {
			continue
		}
		after, ok := nextNonSpace(lines, textPos{idx: idx, col: closePos.col + 1}, idx)
		if ok && after.col == arrowByte {
			return valueStartByte(line, col)
		}
		if ok && line[after.col] == ':' {
			// `(a): Type =>`: accept when the `=>` found after the type is this one.
			if _, isArrow, ok := shapeAfterParams(lines, closePos); ok && isArrow && arrowAfterType(line, closePos.col, arrowByte) {
				return valueStartByte(line, col)
			}
		}
	}
	end := strings.TrimRight(line[:arrowByte], " \t")
	start := len(end)
	for start > 0 && isIdentByte(end[start-1]) {
		start--
	}
	if start == len(end) {
		return arrowByte
	}
	return valueStartByte(line, start)
}

// arrowAfterType reports whether the first `=>` after the `)` at closeCol (outside a function type)
// is the one at arrowByte.
func arrowAfterType(line string, closeCol, arrowByte int) bool {
	depth := 0
	for col := closeCol + 1; col < len(line); col++ {
		switch {
		case line[col] == '=' && col+1 < len(line) && line[col+1] == '>':
			if depth == 0 {
				return col == arrowByte
			}
			col++
		case line[col] == '(' || line[col] == '[' || line[col] == '<' || line[col] == '{':
			depth++
		case line[col] == ')' || line[col] == ']' || line[col] == '>' || line[col] == '}':
			depth--
		}
	}
	return false
}

func isIdentByte(b byte) bool {
	return b == '_' || b == '$' || (b >= '0' && b <= '9') || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// hasDefaultValue reports whether a parameter line assigns a default value (`limit = 10,`), which
// is code that runs when the function is called.
func hasDefaultValue(line string) bool {
	return reDefaultValue.MatchString(line)
}

var reAssignName = regexp.MustCompile(`\b(?:const|let|var)\s+([A-Za-z_$][A-Za-z0-9_$]*)`)

// detectFunction finds the function that starts on line idx (cleaned of comments and strings),
// following its parameter list and return type across lines to find where the head and body end.
// It returns the function, its shape, and whether a function starts on the line.
func detectFunction(cleaned, raw []string, idx int) (model.FunctionCoverage, funcShape, bool) {
	line := cleaned[idx]
	origLine := line
	if idx < len(raw) {
		origLine = raw[idx]
	}
	rawAt := func(i int) string {
		if i < len(raw) {
			return raw[i]
		}
		return cleaned[i]
	}
	build := func(name string, startByte int, shape funcShape, decl bool) (model.FunctionCoverage, funcShape, bool) {
		endIdx := min(max(shape.endIdx, idx), len(cleaned)-1)
		headEndIdx := min(max(shape.headEndIdx, idx), endIdx)
		shape.headEndIdx = headEndIdx
		return model.FunctionCoverage{
			Name:        name,
			StartLine:   idx + 1,
			StartCol:    byteToUTF16Col(origLine, startByte),
			EndLine:     endIdx + 1,
			EndCol:      byteToUTF16Col(rawAt(endIdx), len(cleaned[endIdx])),
			DeclLine:    decl,
			Counts:      model.ProjectCounts{},
			HeadEndLine: headEndIdx + 1,
			EndKnown:    shape.endKnown,
		}, shape, true
	}
	// fallbackShape keeps the earlier single-line estimate when the head cannot be followed.
	fallbackShape := funcShape{headEndIdx: idx, endIdx: findBlockEndLine(cleaned, idx) - 1}
	firstNonSpace := len(line) - len(strings.TrimLeft(line, " \t"))
	isDeclPrefix := func(prefix string) bool {
		p := strings.TrimSpace(prefix)
		return p == "" || p == "export"
	}

	// `function name(...) {` (declarations and expressions).
	if m := reFuncDecl.FindStringSubmatchIndex(line); m != nil {
		name := "<anonymous>"
		if m[2] >= 0 && m[3] > m[2] {
			name = line[m[2]:m[3]]
		}
		shape, isArrow, ok := shapeFromParamOpen(cleaned, textPos{idx: idx, col: m[1] - 1})
		if !ok || isArrow {
			shape = fallbackShape
		}
		return build(name, m[0], shape, isStandaloneFuncDeclPrefix(line[:m[0]]))
	}

	// `const name = (...) =>` / `const name = async (...): Type =>`, parameters possibly spanning lines.
	if m := reArrowAssignOpen.FindStringSubmatchIndex(line); m != nil {
		if shape, isArrow, ok := shapeFromParamOpen(cleaned, textPos{idx: idx, col: m[5] - 1}); ok && isArrow {
			return build(line[m[2]:m[3]], m[0], shape, isDeclPrefix(line[:m[0]]))
		}
	}

	// `const name = param =>` (a single parameter without parentheses).
	if m := reArrowAssign.FindStringSubmatchIndex(line); m != nil {
		arrowByte := m[1] - 2
		return build(line[m[2]:m[3]], m[0], shapeFromArrow(cleaned, textPos{idx: idx, col: arrowByte}), isDeclPrefix(line[:m[0]]))
	}

	// `const name =` with the function value on the next line.
	if reFuncExprAssign.MatchString(strings.TrimSpace(line)) {
		if nm := reAssignName.FindStringSubmatch(line); nm != nil {
			if next, ok := nextNonSpace(cleaned, textPos{idx: idx + 1}, idx+3); ok {
				if shape, ok := shapeOfValueAt(cleaned, next); ok {
					return build(nm[1], firstNonSpace, shape, true)
				}
			}
		}
	}

	// `name(...) {` methods on one line.
	if m := reClassMethod.FindStringSubmatchIndex(line); m != nil && !nonMethodKeywords[line[m[2]:m[3]]] {
		shape, ok := shapeFromBlock(cleaned, textPos{idx: idx, col: m[1] - 1})
		if !ok {
			shape = fallbackShape
		}
		return build(line[m[2]:m[3]], m[2], shape, true)
	}

	// `name(` methods whose parameters span lines.
	if m := reMethodOpen.FindStringSubmatchIndex(line); m != nil && !nonMethodKeywords[line[m[2]:m[3]]] {
		if shape, isArrow, ok := shapeFromParamOpen(cleaned, textPos{idx: idx, col: m[1] - 1}); ok && !isArrow {
			return build(line[m[2]:m[3]], m[2], shape, true)
		}
	}

	// Inline arrow functions (`onClick={() => ...}`, `items.map((x) => ...)`, `name: () => ...`).
	if loc := reArrowBare.FindStringIndex(line); loc != nil && !strings.HasPrefix(strings.TrimSpace(line), "type ") {
		start := arrowParamStartByte(cleaned, idx, loc[0])
		return build(propertyNameOr(line[:start], "<arrow>"), start, shapeFromArrow(cleaned, textPos{idx: idx, col: loc[0]}), false)
	}

	// Arrow functions whose parameter list opens on this line and continues on the next lines
	// (`useCallback(async (`, `name: (`).
	for _, col := range unclosedParens(line) {
		if shape, isArrow, ok := shapeFromParamOpen(cleaned, textPos{idx: idx, col: col}); ok && isArrow {
			start := valueStartByte(line, col)
			return build(propertyNameOr(line[:start], "<arrow>"), start, shape, false)
		}
	}

	return model.FunctionCoverage{}, funcShape{}, false
}

// shapeOfValueAt describes the function value (`async (`, `(`, `function (`, `param =>`) at p.
func shapeOfValueAt(lines []string, p textPos) (funcShape, bool) {
	rest := lines[p.idx][p.col:]
	if loc := reFuncDecl.FindStringIndex(rest); loc != nil {
		if before := strings.TrimSpace(rest[:loc[0]]); before == "" || before == "async" {
			shape, isArrow, ok := shapeFromParamOpen(lines, textPos{idx: p.idx, col: p.col + loc[1] - 1})
			return shape, ok && !isArrow
		}
	}
	trimmed := strings.TrimPrefix(rest, "async")
	offset := len(rest) - len(strings.TrimLeft(trimmed, " \t"))
	trimmed = strings.TrimLeft(trimmed, " \t")
	if strings.HasPrefix(trimmed, "(") || strings.HasPrefix(trimmed, "<") {
		paren := strings.IndexByte(trimmed, '(')
		if paren < 0 {
			return funcShape{}, false
		}
		shape, isArrow, ok := shapeFromParamOpen(lines, textPos{idx: p.idx, col: p.col + offset + paren})
		return shape, ok && isArrow
	}
	if arrow := strings.Index(rest, "=>"); arrow > 0 && isIdentOnly(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rest[:arrow]), "async"))) {
		return shapeFromArrow(lines, textPos{idx: p.idx, col: p.col + arrow}), true
	}
	return funcShape{}, false
}

func isIdentOnly(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isIdentByte(s[i]) {
			return false
		}
	}
	return true
}

// propertyNameOr returns the property or variable name written right before a function value
// (`onClick: `, `handler = `), or fallback when there is none.
func propertyNameOr(prefix, fallback string) string {
	if m := rePropertyPrefix.FindStringSubmatch(prefix); m != nil {
		return m[1]
	}
	return fallback
}
