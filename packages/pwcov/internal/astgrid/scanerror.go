package astgrid

import (
	"fmt"
	"runtime"
	"sort"
	"strings"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
)

// SourceScanFailure is one source file the scanner stopped on because of a bug in the scanner.
type SourceScanFailure struct {
	Path     string // Monorepo-relative POSIX path of the source file
	Panic    string // the panic value, such as "runtime error: index out of range [48] with length 6"
	Location string // the scanner function and file:line where the panic happened
}

// SourceScanError reports the source files the scanner stopped on. ScanWorkspace returns it after
// scanning every other file, so one CI log names all the files to report and, as a workaround,
// to add to `exclude`.
type SourceScanError struct {
	Failures []SourceScanFailure // sorted by Path
}

func (e *SourceScanError) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "pwcov could not scan %d source file(s) because of a bug in its source scanner; please report the file shape, or add the file(s) to `exclude` to measure without them:", len(e.Failures))
	for _, f := range e.Failures {
		fmt.Fprintf(&b, "\n  %s: %s (at %s)", f.Path, f.Panic, f.Location)
	}
	return b.String()
}

// scanSourceForWorkspace is the per-file scan ScanWorkspace runs. Tests replace it to make the
// scanner panic on a chosen file, since every known input that panicked is fixed.
var scanSourceForWorkspace = ScanSource

// scanSourceRecover runs ScanSource and turns a panic into a SourceScanFailure naming the file,
// instead of letting the panic stop the whole process without saying which file it was.
func scanSourceRecover(relPath, workspaceProject string, src []byte) (fc *model.FileCoverage, failure *SourceScanFailure) {
	defer func() {
		if r := recover(); r != nil {
			failure = &SourceScanFailure{Path: relPath, Panic: fmt.Sprint(r), Location: panicLocation()}
		}
	}()
	return scanSourceForWorkspace(relPath, workspaceProject, src), nil
}

// panicLocation returns the first frame outside the Go runtime of the panic being recovered.
// It must be called from the deferred function that recovers.
func panicLocation() string {
	pcs := make([]uintptr, 32)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(3, pcs)])
	for {
		frame, more := frames.Next()
		if !strings.HasPrefix(frame.Function, "runtime.") && !strings.Contains(frame.Function, "scanSourceRecover") {
			return fmt.Sprintf("%s %s:%d", frame.Function[strings.LastIndex(frame.Function, "/")+1:], frame.File[strings.LastIndex(frame.File, "/")+1:], frame.Line)
		}
		if !more {
			return "unknown"
		}
	}
}

// newSourceScanError returns nil when there are no failures, otherwise the failures sorted by path
// so the message does not depend on the order the workers finished in.
func newSourceScanError(failures []SourceScanFailure) error {
	if len(failures) == 0 {
		return nil
	}
	sort.Slice(failures, func(i, j int) bool { return failures[i].Path < failures[j].Path })
	return &SourceScanError{Failures: failures}
}
