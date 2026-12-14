package covdb

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
)

// Output formats of the query commands.
const (
	FormatJSON     = "json"
	FormatMarkdown = "markdown"
	FormatText     = "text"
)

// ValidFormat reports whether f is a supported query output format.
func ValidFormat(f string) bool {
	return f == FormatJSON || f == FormatMarkdown || f == FormatText
}

// WriteJSONDoc prints v as indented JSON.
func WriteJSONDoc(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func shortCommit(c string) string {
	if len(c) > 12 {
		return c[:12]
	}
	if c == "" {
		return "(unknown)"
	}
	return c
}

func testTitle(t TestRef) string {
	return strings.Join(t.TitlePath, model.TitleSeparator)
}

func testLocation(t TestRef) string {
	if t.Line > 0 {
		return fmt.Sprintf("%s:%d", t.SpecFile, t.Line)
	}
	return t.SpecFile
}

func statusOrDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// headerLines renders the snapshot and freshness block shown at the top of every result.
func headerLines(env Envelope) []string {
	s := env.Snapshot
	lines := []string{
		fmt.Sprintf("snapshot: #%d app=%s tests=%s measured=%s granularity=%s", s.ID, shortCommit(s.AppCommit), shortCommit(s.TestsCommit), statusOrDash(s.CreatedAt), s.Granularity),
	}
	f := env.Freshness
	switch {
	case !f.Checked:
		lines = append(lines, "freshness: not checked (pass --repo <app repository> to compare the snapshot with the current commit)")
	case f.CommitsBehind != nil:
		lines = append(lines, fmt.Sprintf("freshness: snapshot is %d commit(s) behind %s", *f.CommitsBehind, shortCommit(f.HeadCommit)))
	default:
		lines = append(lines, "freshness: could not be determined")
	}
	for _, w := range f.Warnings {
		lines = append(lines, "warning: "+w)
	}
	return lines
}

func writeHeader(w io.Writer, env Envelope, markdown bool) {
	for _, line := range headerLines(env) {
		if markdown {
			fmt.Fprintf(w, "> %s\n", line)
		} else {
			fmt.Fprintln(w, line)
		}
	}
	fmt.Fprintln(w)
}

func mdEscape(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "|", `\|`), "\n", " ")
}

func functionLabel(fn FunctionRef) string {
	return fmt.Sprintf("%s#%s (L%d-%d)", fn.File, fn.Name, fn.StartLine, fn.EndLine)
}

func truncationNote(env Envelope, unit string) string {
	if !env.Truncated {
		return ""
	}
	return fmt.Sprintf("showing %d of %d %s (raise --limit to see more)", env.Limit, env.Total, unit)
}

// RenderCovers prints the `query covers` result as text or Markdown.
func RenderCovers(w io.Writer, env Envelope, items []CoversItem, summary CoversSummary, format string) {
	md := format == FormatMarkdown
	if md {
		fmt.Fprintln(w, "## Test cases covering the target")
		fmt.Fprintln(w)
	}
	writeHeader(w, env, md)

	if md && len(items) > 0 {
		fmt.Fprintln(w, "| Test case | Spec | Project | Status | Functions | Screen visits | API calls | Specificity | Confidence |")
		fmt.Fprintln(w, "| --- | --- | --- | --- | ---: | ---: | ---: | ---: | --- |")
	}
	for i, it := range items {
		fnCount, visits, calls := "-", "-", "-"
		if it.Functions != nil {
			fnCount = fmt.Sprint(it.Functions.Count)
		}
		if it.RouteVisits != nil {
			visits = fmt.Sprint(*it.RouteVisits)
		}
		if it.APICalls != nil {
			calls = fmt.Sprint(*it.APICalls)
		}
		if md {
			fmt.Fprintf(w, "| %s | `%s` | %s | %s | %s | %s | %s | %.3f | %s |\n",
				mdEscape(testTitle(it.Test)), testLocation(it.Test), mdEscape(it.Test.Project), statusOrDash(it.Test.Status), fnCount, visits, calls, it.Specificity, it.Confidence)
			continue
		}
		fmt.Fprintf(w, "%d. %s\n", i+1, testTitle(it.Test))
		fmt.Fprintf(w, "   id=%s spec=%s project=%s status=%s\n", it.Test.ID, testLocation(it.Test), it.Test.Project, statusOrDash(it.Test.Status))
		fmt.Fprintf(w, "   functions=%s screenVisits=%s apiCalls=%s specificity=%.3f confidence=%s\n", fnCount, visits, calls, it.Specificity, it.Confidence)
		if it.Functions != nil {
			for _, fn := range it.Functions.Examples {
				fmt.Fprintf(w, "   - %s hits=%d sharedByTests=%d\n", functionLabel(fn), fn.Hits, fn.TestCount)
			}
		}
	}
	if len(items) > 0 {
		fmt.Fprintln(w)
	}

	fmt.Fprintf(w, "%d test case(s) pass through the target.\n", summary.Tests)
	if summary.Functions != nil {
		t := summary.Functions
		fmt.Fprintf(w, "target functions: %d matched, %d executed by an identified test case, %d executed without an identified test case, %d not executed.\n",
			t.Matched, t.ExecutedByTests, t.ExecutedWithoutTest, t.NotExecuted)
	}
	if len(summary.Routes) > 0 {
		fmt.Fprintf(w, "target screens: %s\n", strings.Join(summary.Routes, ", "))
	}
	if len(summary.APIs) > 0 {
		fmt.Fprintf(w, "target APIs: %s\n", strings.Join(summary.APIs, ", "))
	}
	fmt.Fprintln(w, "assertions are not recorded in this coverage map: a listed test case may pass through the target without verifying it.")
	if note := truncationNote(env, "test cases"); note != "" {
		fmt.Fprintln(w, note)
	}
}

// RenderTest prints the `query test` result as text or Markdown.
func RenderTest(w io.Writer, env Envelope, details []TestDetail, format string) {
	md := format == FormatMarkdown
	if md {
		fmt.Fprintln(w, "## Test case → executed code")
		fmt.Fprintln(w)
	}
	writeHeader(w, env, md)
	for _, d := range details {
		heading := testTitle(d.Test)
		if md {
			fmt.Fprintf(w, "### %s\n\n", heading)
		} else {
			fmt.Fprintf(w, "%s\n", heading)
		}
		bullet := "  "
		if md {
			bullet = "- "
		}
		fmt.Fprintf(w, "%sid: %s\n", bullet, d.Test.ID)
		fmt.Fprintf(w, "%sspec: %s\n", bullet, testLocation(d.Test))
		fmt.Fprintf(w, "%sproject: %s\n", bullet, d.Test.Project)
		if len(d.Test.Tags) > 0 {
			fmt.Fprintf(w, "%stags: %s\n", bullet, strings.Join(d.Test.Tags, " "))
		}
		if d.Result != nil {
			fmt.Fprintf(w, "%sresult: %s (%d ms, retries=%d)\n", bullet, d.Result.Status, d.Result.DurationMs, d.Result.Retries)
		} else {
			fmt.Fprintf(w, "%sresult: not recorded\n", bullet)
		}
		if !d.Test.Measured {
			fmt.Fprintf(w, "%scoverage: not measured (no browser coverage record was attributed to this test case)\n", bullet)
		}
		fmt.Fprintf(w, "%sconfidence: %s\n", bullet, d.Confidence)
		for _, r := range d.Routes {
			src := ""
			if r.SourceFile != "" {
				src = " (" + r.SourceFile + ")"
			}
			fmt.Fprintf(w, "%sscreen: %s visits=%d%s\n", bullet, r.Pattern, r.Visits, src)
		}
		for _, a := range d.APICalls {
			fmt.Fprintf(w, "%sapi: %s %s calls=%d\n", bullet, a.Method, a.Pattern, a.Calls)
		}
		fmt.Fprintf(w, "%sfunctions: %d executed, %d executed by this test case only, %d folded as common\n", bullet, d.Functions.Total, d.Functions.Unique, d.Functions.CommonFolded)
		for _, f := range d.Files {
			fmt.Fprintf(w, "%sfile: %s functions=%d\n", bullet, f.Path, f.Functions)
		}
		for _, fn := range d.Functions.Listed {
			fmt.Fprintf(w, "%sfunction: %s hits=%d sharedByTests=%d\n", bullet, functionLabel(fn), fn.Hits, fn.TestCount)
		}
		if d.Functions.Truncated {
			fmt.Fprintf(w, "%s(function list truncated; raise --function-limit to see more)\n", bullet)
		}
		fmt.Fprintln(w)
	}
	if note := truncationNote(env, "test cases"); note != "" {
		fmt.Fprintln(w, note)
	}
}

// RenderSymbol prints the `query symbol` result as text or Markdown.
func RenderSymbol(w io.Writer, env Envelope, results []SymbolResult, format string) {
	md := format == FormatMarkdown
	if md {
		fmt.Fprintln(w, "## Function → test cases")
		fmt.Fprintln(w)
	}
	writeHeader(w, env, md)
	for _, r := range results {
		heading := functionLabel(r.Function)
		if md {
			fmt.Fprintf(w, "### `%s`\n\n", heading)
		} else {
			fmt.Fprintln(w, heading)
		}
		bullet := "  "
		if md {
			bullet = "- "
		}
		fmt.Fprintf(w, "%sexecutions: browser=%d server=%d testCases=%d\n", bullet, r.BrowserHits, r.ServerHits, r.Function.TestCount)
		if r.Unattributed != nil {
			fmt.Fprintf(w, "%sexecutions without an identified test case (confidence=unknown): browser=%d server=%d\n", bullet, r.Unattributed.BrowserHits, r.Unattributed.ServerHits)
		}
		if len(r.Tests) == 0 {
			fmt.Fprintf(w, "%sno identified test case executes this function\n", bullet)
		}
		for _, t := range r.Tests {
			fmt.Fprintf(w, "%stest: %s [%s] spec=%s project=%s hits=%d origin=%s confidence=%s status=%s\n",
				bullet, testTitle(t.Test), t.Test.ID, testLocation(t.Test), t.Test.Project, t.Hits, t.Origin, t.Confidence, statusOrDash(t.Test.Status))
		}
		if r.TestsTruncated {
			fmt.Fprintf(w, "%s(test case list truncated; raise --test-limit to see more)\n", bullet)
		}
		fmt.Fprintln(w)
	}
	if note := truncationNote(env, "functions"); note != "" {
		fmt.Fprintln(w, note)
	}
}

// RenderInfo prints the `db info` result as text.
func RenderInfo(w io.Writer, info Info) {
	for _, line := range headerLines(Envelope{Snapshot: info.Snapshot, Freshness: info.Freshness}) {
		fmt.Fprintln(w, line)
	}
	s := info.Snapshot
	fmt.Fprintf(w, "tool version: %s\n", statusOrDash(s.ToolVersion))
	if s.ShardTotal > 0 {
		fmt.Fprintf(w, "shards: total=%d missing=%v complete=%t\n", s.ShardTotal, s.MissingShards, s.Complete)
	} else {
		fmt.Fprintf(w, "shards: not sharded, complete=%t\n", s.Complete)
	}
	c := info.Counts
	fmt.Fprintf(w, "test cases: %d (%d with browser coverage)\n", c.Tests, c.MeasuredTests)
	fmt.Fprintf(w, "source files: %d\n", c.SourceFiles)
	fmt.Fprintf(w, "functions: %d (%d executed by an identified test case)\n", c.Functions, c.FunctionsWithTests)
	fmt.Fprintf(w, "test case x function records: %d\n", c.TestFunctionHits)
	fmt.Fprintf(w, "screens: %d\n", c.Routes)
	fmt.Fprintf(w, "API endpoints: %d\n", c.APIEndpoints)
	fmt.Fprintf(w, "size: %d bytes\n", info.SizeBytes)
	for _, d := range info.TestsBySnapshot {
		fmt.Fprintf(w, "freshness: %d test case(s) last measured in snapshot #%d (app=%s, %s)\n", d.Tests, d.SnapshotID, shortCommit(d.AppCommit), statusOrDash(d.CreatedAt))
	}
}
