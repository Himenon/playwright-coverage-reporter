package v8ingest

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/routes"
)

// StreamTest identifies the test case that produced a StreamRecord.
type StreamTest struct {
	File        string                 `json:"file"`
	Line        int                    `json:"line,omitempty"`
	Column      int                    `json:"column,omitempty"`
	TitlePath   []string               `json:"titlePath"`
	Tags        []string               `json:"tags,omitempty"`
	Annotations []model.TestAnnotation `json:"annotations,omitempty"`
}

// StreamNavigation counts main-frame navigations to one URL path during a test case.
type StreamNavigation struct {
	Path  string `json:"path"`
	Count int    `json:"count"`
}

// StreamRequest counts fetch/XHR requests to one method + URL path during a test case.
type StreamRequest struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Count  int    `json:"count"`
}

// TestResultRecord is one JSONL line written by the Playwright reporter after a test case finished.
type TestResultRecord struct {
	StreamTest
	Project    string `json:"project"`
	Status     string `json:"status"`
	DurationMs int64  `json:"durationMs"`
	Retries    int    `json:"retries"`
}

type apiKey struct {
	method string
	path   string
}

type testEntry struct {
	tc          model.TestCase
	navigations map[string]int
	requests    map[apiKey]int
}

// TestCollector accumulates per-test metadata, navigations and API requests while streams
// are ingested. Index order is the first-observation order; model.CoverageIR.SetTests
// rewrites it to the ID-sorted order.
type TestCollector struct {
	byID    map[string]int
	entries []*testEntry
	// recordsWithoutTest counts browser coverage records that carried scripts but no test case.
	recordsWithoutTest int
}

// NewTestCollector creates an empty TestCollector.
func NewTestCollector() *TestCollector {
	return &TestCollector{byID: make(map[string]int)}
}

// Len returns the number of distinct test cases observed so far.
func (c *TestCollector) Len() int {
	if c == nil {
		return 0
	}
	return len(c.entries)
}

func (c *TestCollector) indexFor(project string, st StreamTest) int {
	file := strings.ReplaceAll(st.File, "\\", "/")
	id := model.TestID(file, st.TitlePath, project)
	idx, ok := c.byID[id]
	if !ok {
		idx = len(c.entries)
		c.byID[id] = idx
		c.entries = append(c.entries, &testEntry{
			tc: model.TestCase{
				ID:        id,
				File:      file,
				TitlePath: st.TitlePath,
				Project:   project,
			},
			navigations: make(map[string]int),
			requests:    make(map[apiKey]int),
		})
	}
	e := c.entries[idx]
	e.tc = model.MergeTestCase(e.tc, model.TestCase{
		ID:          id,
		File:        file,
		Line:        st.Line,
		Column:      st.Column,
		TitlePath:   st.TitlePath,
		Project:     project,
		Tags:        st.Tags,
		Annotations: st.Annotations,
	})
	return idx
}

// Observe registers the test case of a coverage stream record and returns its index,
// or -1 when the record carries no test identity (e.g. a worker-scoped fixture or server coverage).
func (c *TestCollector) Observe(rec StreamRecord) int {
	if c == nil {
		return -1
	}
	if rec.Test == nil || len(rec.Test.TitlePath) == 0 || rec.Test.File == "" {
		if rec.Env != model.EnvSSR && len(rec.Scripts) > 0 {
			c.recordsWithoutTest++
		}
		return -1
	}
	project := rec.PlaywrightProject
	if project == "" {
		project = "default"
	}
	idx := c.indexFor(project, *rec.Test)
	e := c.entries[idx]
	e.tc.Measured = true
	for _, nav := range rec.Navigations {
		if nav.Path != "" && nav.Count > 0 {
			e.navigations[routes.CleanPath(nav.Path)] += nav.Count
		}
	}
	for _, req := range rec.Requests {
		if req.Path != "" && req.Count > 0 {
			e.requests[apiKey{method: strings.ToUpper(req.Method), path: routes.CleanPath(req.Path)}] += req.Count
		}
	}
	return idx
}

// RecordsWithoutTest returns how many browser coverage records carried scripts but no test
// case (e.g. a Page shared by several test cases, or `stopCoverage` without `titlePath`).
func (c *TestCollector) RecordsWithoutTest() int {
	if c == nil {
		return 0
	}
	return c.recordsWithoutTest
}

// IngestTestResults reads the reporter's test result JSONL file. Test cases that produced no
// coverage record (skipped tests, API-only tests) are registered too, so the test list is complete.
func (c *TestCollector) IngestTestResults(path string) (int, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, 64*1024)
	count := 0
	for {
		rawLine, readErr := reader.ReadBytes('\n')
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return count, readErr
		}
		if line := strings.TrimSpace(string(rawLine)); line != "" {
			var rec TestResultRecord
			if err := json.Unmarshal([]byte(line), &rec); err != nil {
				return count, err
			}
			if rec.File != "" && len(rec.TitlePath) > 0 {
				project := rec.Project
				if project == "" {
					project = "default"
				}
				idx := c.indexFor(project, rec.StreamTest)
				e := c.entries[idx]
				e.tc.Result = model.MergeTestResult(e.tc.Result, &model.TestResult{
					Status:     rec.Status,
					DurationMs: rec.DurationMs,
					Retries:    rec.Retries,
				})
				count++
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
	}
	return count, nil
}

// Tests resolves raw navigation / request paths into route patterns and returns the test cases
// in index order together with the route definitions that were actually referenced or defined.
// Raw paths (which may embed IDs) are dropped here and never reach the IR.
func (c *TestCollector) Tests(defs []model.RouteDef) ([]model.TestCase, []model.RouteDef) {
	if c == nil {
		return nil, nil
	}
	pageMatcher := routes.NewMatcher(defs, model.RouteKindPage)
	apiMatcher := routes.NewMatcher(defs, model.RouteKindAPI)
	var inferred []model.RouteDef

	out := make([]model.TestCase, 0, len(c.entries))
	for _, e := range c.entries {
		tc := e.tc

		visits := make(map[string]int)
		for path, n := range e.navigations {
			pattern, src := pageMatcher.Resolve(path)
			visits[pattern] += n
			inferred = append(inferred, model.RouteDef{Kind: model.RouteKindPage, Pattern: pattern, SourceFile: src})
		}
		tc.Routes = tc.Routes[:0:0]
		for pattern, n := range visits {
			tc.Routes = append(tc.Routes, model.TestRouteVisit{Pattern: pattern, Visits: n})
		}
		sort.Slice(tc.Routes, func(i, j int) bool { return tc.Routes[i].Pattern < tc.Routes[j].Pattern })

		type callKey struct{ method, pattern string }
		calls := make(map[callKey]int)
		for k, n := range e.requests {
			pattern, src := apiMatcher.Resolve(k.path)
			calls[callKey{k.method, pattern}] += n
			inferred = append(inferred, model.RouteDef{Kind: model.RouteKindAPI, Pattern: pattern, SourceFile: src})
		}
		tc.APICalls = tc.APICalls[:0:0]
		for k, n := range calls {
			tc.APICalls = append(tc.APICalls, model.TestAPICall{Method: k.method, Pattern: k.pattern, Count: n})
		}
		sort.Slice(tc.APICalls, func(i, j int) bool {
			if tc.APICalls[i].Pattern != tc.APICalls[j].Pattern {
				return tc.APICalls[i].Pattern < tc.APICalls[j].Pattern
			}
			return tc.APICalls[i].Method < tc.APICalls[j].Method
		})
		out = append(out, tc)
	}
	return out, model.MergeRouteDefs(defs, inferred)
}
