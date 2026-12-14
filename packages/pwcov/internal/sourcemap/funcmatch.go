package sourcemap

import "github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"

// v8FunctionPosition is where a V8 function starts and ends in the original source (lines only:
// a SourceMap may map columns coarsely).
type v8FunctionPosition struct {
	startLine int
	endLine   int
	// endUnknown: the generated position of the function's end has no mapping, so endLine is not known.
	endUnknown bool
	// endOtherSource: the function's end maps to another source file (a bundler's module wrapper).
	endOtherSource bool
}

// matchScannedFunction finds the source function (found by the source scanner) that a V8 function
// belongs to, by position only:
//
//   - the V8 start lies in the function's declaration head (StartLine..HeadEndLine),
//   - the V8 end maps to the same source file, and not after the function's end when the end is known,
//   - for a function whose body continues after its head, the V8 end reaches past the head (an export
//     getter or a wrapper mapped onto the declaration line ends there).
//
// The end conditions are skipped when the V8 end has no mapping. When several source functions
// qualify, the one starting last (the innermost) is chosen.
func matchScannedFunction(functions []model.FunctionCoverage, v8 v8FunctionPosition) (int, bool) {
	if v8.endOtherSource {
		return -1, false
	}
	best := -1
	for i := range functions {
		fn := &functions[i]
		headEnd := max(fn.HeadEndLine, fn.StartLine)
		if v8.startLine < fn.StartLine || v8.startLine > headEnd {
			continue
		}
		if !v8.endUnknown {
			if fn.EndKnown && v8.endLine > fn.EndLine {
				continue
			}
			if fn.EndLine > headEnd && v8.endLine <= headEnd {
				continue
			}
		}
		if best < 0 || fn.StartLine > functions[best].StartLine || fn.StartLine == functions[best].StartLine && fn.StartCol > functions[best].StartCol {
			best = i
		}
	}
	return best, best >= 0
}

// projectUnscannedFunction records a V8 function in a file the source scanner did not read (outside
// `include`): its functions come from V8 only, matched by start line and name.
func projectUnscannedFunction(fc *model.FileCoverage, name string, startLine, startCol, endLine int, counts model.ProjectCounts, testHits []model.TestHit) {
	hasInlineOnSameLine := false
	for i := range fc.Functions {
		fn := &fc.Functions[i]
		if fn.StartLine == startLine && !fn.DeclLine {
			hasInlineOnSameLine = true
		}
		if fn.StartLine == startLine && (fn.Name == name || fn.Name == "<anonymous>" || fn.Name == "<arrow>" || name == "<anonymous>") {
			if fn.Name == "<anonymous>" || fn.Name == "<arrow>" {
				if name != "" && name != "<anonymous>" {
					fn.Name = name
				}
			}
			if fn.Counts == nil {
				fn.Counts = model.ProjectCounts{}
			}
			fn.Counts.Merge(counts)
			if len(testHits) > 0 {
				fn.TestHits = model.MergeTestHits(fn.TestHits, testHits)
			}
			return
		}
	}
	merged := model.ProjectCounts{}
	merged.Merge(counts)
	fc.Functions = append(fc.Functions, model.FunctionCoverage{
		Name:      name,
		StartLine: startLine,
		StartCol:  startCol,
		EndLine:   endLine,
		DeclLine:  name != "" && name != "<anonymous>" && name != "<arrow>" && !hasInlineOnSameLine && startCol <= 24,
		Counts:    merged,
		TestHits:  model.MergeTestHits(nil, testHits),
	})
}
