package model

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// TitleSeparator joins the describe hierarchy and the test title into one string.
const TitleSeparator = " › "

// Test status values stored in TestResult.Status.
const (
	TestStatusPassed  = "passed"
	TestStatusFailed  = "failed"
	TestStatusFlaky   = "flaky"
	TestStatusSkipped = "skipped"
)

// Route definition kinds.
const (
	RouteKindPage = "page"
	RouteKindAPI  = "api"
)

// TestAnnotation mirrors a Playwright test annotation (`{ type, description }`).
type TestAnnotation struct {
	Type        string `json:"type"`
	Description string `json:"description,omitempty"`
}

// TestResult is the outcome of one test case after all retries finished.
type TestResult struct {
	Status     string `json:"status"`
	DurationMs int64  `json:"durationMs"`
	Retries    int    `json:"retries"`
}

// TestRouteVisit counts main-frame navigations of one test case to one route pattern.
type TestRouteVisit struct {
	Pattern string `json:"pattern"`
	Visits  int    `json:"visits"`
}

// TestAPICall counts fetch/XHR requests of one test case to one method + path pattern.
type TestAPICall struct {
	Method  string `json:"method"`
	Pattern string `json:"pattern"`
	Count   int    `json:"count"`
}

// TestCase is one Playwright test case (spec file × title hierarchy × Playwright project).
type TestCase struct {
	// ID is stable across shard layouts and test additions: see TestID.
	ID          string           `json:"id"`
	File        string           `json:"file"` // POSIX path relative to the Playwright config rootDir
	Line        int              `json:"line,omitempty"`
	Column      int              `json:"column,omitempty"`
	TitlePath   []string         `json:"titlePath"` // describe titles followed by the test title
	Project     string           `json:"project"`
	Tags        []string         `json:"tags,omitempty"`
	Annotations []TestAnnotation `json:"annotations,omitempty"`
	Result      *TestResult      `json:"result,omitempty"`
	Routes      []TestRouteVisit `json:"routes,omitempty"`
	APICalls    []TestAPICall    `json:"apiCalls,omitempty"`
	// Measured is true when at least one browser coverage record was attributed to this test case.
	Measured bool `json:"measured,omitempty"`
}

// RouteDef maps a route pattern (e.g. "/items/[id]") to the source file that defines it.
type RouteDef struct {
	Kind       string `json:"kind"` // RouteKindPage or RouteKindAPI
	Pattern    string `json:"pattern"`
	SourceFile string `json:"sourceFile,omitempty"`
}

// SnapshotMeta records when and how one shard IR was measured.
type SnapshotMeta struct {
	CreatedAt      string            `json:"createdAt,omitempty"` // RFC 3339 UTC
	ToolVersion    string            `json:"toolVersion,omitempty"`
	TestsGitCommit string            `json:"testsGitCommit,omitempty"`
	Include        []string          `json:"include,omitempty"`
	Exclude        []string          `json:"exclude,omitempty"`
	Collection     map[string]string `json:"collection,omitempty"`
}

// TestHit is the execution count of one function by one test case.
// Test is an index into CoverageIR.Tests. It is serialized as `[test, csr, ssr]`.
type TestHit struct {
	Test int
	CSR  uint64
	SSR  uint64
}

// MarshalJSON encodes a TestHit as a compact `[test, csr, ssr]` array.
func (h TestHit) MarshalJSON() ([]byte, error) {
	return fmt.Appendf(nil, "[%d,%d,%d]", h.Test, h.CSR, h.SSR), nil
}

// UnmarshalJSON decodes a `[test, csr, ssr]` array.
func (h *TestHit) UnmarshalJSON(data []byte) error {
	var raw [3]uint64
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("testHit must be [test, csr, ssr]: %w", err)
	}
	h.Test = int(raw[0])
	h.CSR = raw[1]
	h.SSR = raw[2]
	return nil
}

// TestID derives the stable test case ID from
// `<spec file relative path>::<title hierarchy>::<project name>`.
func TestID(file string, titlePath []string, project string) string {
	sum := sha256.Sum256([]byte(file + "::" + strings.Join(titlePath, TitleSeparator) + "::" + project))
	return hex.EncodeToString(sum[:8])
}

// MergeTestHits returns a new slice holding the per-test sum of a and b, sorted by Test.
func MergeTestHits(a, b []TestHit) []TestHit {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	all := make([]TestHit, 0, len(a)+len(b))
	all = append(all, a...)
	all = append(all, b...)
	return CompactTestHits(all)
}

// CompactTestHits sorts hits by Test in place, sums duplicates, and drops zero-count entries.
func CompactTestHits(hits []TestHit) []TestHit {
	if len(hits) == 0 {
		return nil
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Test < hits[j].Test })
	out := hits[:0]
	for _, h := range hits {
		if n := len(out); n > 0 && out[n-1].Test == h.Test {
			out[n-1].CSR += h.CSR
			out[n-1].SSR += h.SSR
			continue
		}
		out = append(out, h)
	}
	kept := out[:0]
	for _, h := range out {
		if h.CSR > 0 || h.SSR > 0 {
			kept = append(kept, h)
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

var testStatusRank = map[string]int{
	TestStatusSkipped: 1,
	TestStatusPassed:  2,
	TestStatusFlaky:   3,
	TestStatusFailed:  4,
}

// MergeTestResult combines two results of the same test case. The rule is commutative and
// associative: the status with the higher severity wins, duration and retries take the maximum.
func MergeTestResult(a, b *TestResult) *TestResult {
	if a == nil && b == nil {
		return nil
	}
	if a == nil {
		c := *b
		return &c
	}
	if b == nil {
		c := *a
		return &c
	}
	out := *a
	if testStatusRank[b.Status] > testStatusRank[out.Status] ||
		(testStatusRank[b.Status] == testStatusRank[out.Status] && b.Status > out.Status) {
		out.Status = b.Status
	}
	out.DurationMs = max(out.DurationMs, b.DurationMs)
	out.Retries = max(out.Retries, b.Retries)
	return &out
}

// MergeTestCase combines two records of the same test case ID commutatively.
func MergeTestCase(a, b TestCase) TestCase {
	out := a
	if out.File == "" || (b.File != "" && b.File < out.File) {
		out.File = b.File
	}
	if len(out.TitlePath) == 0 {
		out.TitlePath = b.TitlePath
	}
	if out.Project == "" {
		out.Project = b.Project
	}
	out.Line = max(a.Line, b.Line)
	out.Column = max(a.Column, b.Column)
	out.Tags = unionStrings(a.Tags, b.Tags)
	out.Annotations = unionAnnotations(a.Annotations, b.Annotations)
	out.Result = MergeTestResult(a.Result, b.Result)
	out.Routes = mergeRouteVisits(a.Routes, b.Routes)
	out.APICalls = mergeAPICalls(a.APICalls, b.APICalls)
	out.Measured = a.Measured || b.Measured
	return out
}

func unionStrings(a, b []string) []string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, s := range list {
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	sort.Strings(out)
	return out
}

func unionAnnotations(a, b []TestAnnotation) []TestAnnotation {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	seen := make(map[TestAnnotation]bool, len(a)+len(b))
	out := make([]TestAnnotation, 0, len(a)+len(b))
	for _, list := range [][]TestAnnotation{a, b} {
		for _, an := range list {
			if !seen[an] {
				seen[an] = true
				out = append(out, an)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Type != out[j].Type {
			return out[i].Type < out[j].Type
		}
		return out[i].Description < out[j].Description
	})
	return out
}

func mergeRouteVisits(a, b []TestRouteVisit) []TestRouteVisit {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	sum := make(map[string]int, len(a)+len(b))
	for _, list := range [][]TestRouteVisit{a, b} {
		for _, r := range list {
			sum[r.Pattern] += r.Visits
		}
	}
	out := make([]TestRouteVisit, 0, len(sum))
	for p, v := range sum {
		out = append(out, TestRouteVisit{Pattern: p, Visits: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pattern < out[j].Pattern })
	return out
}

func mergeAPICalls(a, b []TestAPICall) []TestAPICall {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	type key struct{ method, pattern string }
	sum := make(map[key]int, len(a)+len(b))
	for _, list := range [][]TestAPICall{a, b} {
		for _, c := range list {
			sum[key{c.Method, c.Pattern}] += c.Count
		}
	}
	out := make([]TestAPICall, 0, len(sum))
	for k, v := range sum {
		out = append(out, TestAPICall{Method: k.method, Pattern: k.pattern, Count: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Pattern != out[j].Pattern {
			return out[i].Pattern < out[j].Pattern
		}
		return out[i].Method < out[j].Method
	})
	return out
}

// MergeRouteDefs returns the sorted union of route definitions keyed by (kind, pattern).
// When two definitions disagree on the source file, the lexicographically smaller non-empty path wins.
func MergeRouteDefs(a, b []RouteDef) []RouteDef {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	type key struct{ kind, pattern string }
	byKey := make(map[key]string, len(a)+len(b))
	for _, list := range [][]RouteDef{a, b} {
		for _, d := range list {
			k := key{d.Kind, d.Pattern}
			cur, ok := byKey[k]
			if !ok || cur == "" || (d.SourceFile != "" && d.SourceFile < cur) {
				byKey[k] = d.SourceFile
			}
		}
	}
	out := make([]RouteDef, 0, len(byKey))
	for k, src := range byKey {
		out = append(out, RouteDef{Kind: k.kind, Pattern: k.pattern, SourceFile: src})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Pattern < out[j].Pattern
	})
	return out
}

// SetTests replaces ir.Tests with tests sorted by ID (duplicates merged) and rewrites every
// FunctionCoverage.TestHits index from the given order to the sorted order.
func (ir *CoverageIR) SetTests(tests []TestCase) {
	byID := make(map[string]TestCase, len(tests))
	for _, tc := range tests {
		if cur, ok := byID[tc.ID]; ok {
			byID[tc.ID] = MergeTestCase(cur, tc)
		} else {
			byID[tc.ID] = tc
		}
	}
	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	newIndex := make(map[string]int, len(ids))
	sorted := make([]TestCase, 0, len(ids))
	for i, id := range ids {
		newIndex[id] = i
		sorted = append(sorted, byID[id])
	}
	remap := make([]int, len(tests))
	for i, tc := range tests {
		remap[i] = newIndex[tc.ID]
	}
	for _, fc := range ir.Files {
		for i := range fc.Functions {
			hits := fc.Functions[i].TestHits
			if len(hits) == 0 {
				continue
			}
			mapped := make([]TestHit, 0, len(hits))
			for _, h := range hits {
				if h.Test < 0 || h.Test >= len(remap) {
					continue
				}
				mapped = append(mapped, TestHit{Test: remap[h.Test], CSR: h.CSR, SSR: h.SSR})
			}
			fc.Functions[i].TestHits = CompactTestHits(mapped)
		}
	}
	ir.Tests = sorted
}

// WithoutPerTestRecords returns a shallow copy of ir without test cases, route definitions,
// snapshot metadata and per-function test hits. Reports that only show aggregate coverage use it
// so their output does not grow with the number of test cases.
func (ir *CoverageIR) WithoutPerTestRecords() *CoverageIR {
	if len(ir.Tests) == 0 && len(ir.RouteDefs) == 0 && ir.Meta == nil {
		return ir
	}
	out := *ir
	out.Tests = nil
	out.RouteDefs = nil
	out.Meta = nil
	out.Files = make(map[string]*FileCoverage, len(ir.Files))
	for path, fc := range ir.Files {
		cp := *fc
		cp.Functions = make([]FunctionCoverage, len(fc.Functions))
		copy(cp.Functions, fc.Functions)
		for i := range cp.Functions {
			cp.Functions[i].TestHits = nil
		}
		out.Files[path] = &cp
	}
	return &out
}
