package model

import (
	"slices"
	"sort"
)

// SchemaVersion is the current Normalized Coverage IR schema version.
//
// Version 2: V8 functions are matched to the functions found by the source scanner by position,
// and the lines between a function's first line and its `=>` / body `{` are not executable lines.
// Function and line coordinates differ from version 1, so the two versions are never merged.
const SchemaVersion = 2

// RuntimeEnv identifies where JavaScript execution occurred.
type RuntimeEnv string

const (
	EnvCSR RuntimeEnv = "csr"
	EnvSSR RuntimeEnv = "ssr"
	EnvAll RuntimeEnv = "all"
)

// EnvCount stores execution counts split by CSR (browser) and SSR (Node.js server).
// All operations are commutative and associative for shard merging.
type EnvCount struct {
	CSR uint64 `json:"csr"`
	SSR uint64 `json:"ssr"`
}

// Add merges another EnvCount into c.
func (c *EnvCount) Add(other EnvCount) {
	c.CSR += other.CSR
	c.SSR += other.SSR
}

// Total returns the execution count filtered by RuntimeEnv.
func (c EnvCount) Total(env RuntimeEnv) uint64 {
	switch env {
	case EnvCSR:
		return c.CSR
	case EnvSSR:
		return c.SSR
	default:
		return c.CSR + c.SSR
	}
}

// ProjectCounts maps a Playwright Project name (e.g. "Desktop Chrome") to its EnvCount.
type ProjectCounts map[string]EnvCount

// Add merges execution counts for a specific Playwright project.
func (pc ProjectCounts) Add(project string, delta EnvCount) {
	if delta.CSR == 0 && delta.SSR == 0 {
		return
	}
	cur := pc[project]
	cur.Add(delta)
	pc[project] = cur
}

// Merge combines another ProjectCounts map into pc.
func (pc ProjectCounts) Merge(other ProjectCounts) {
	for proj, cnt := range other {
		pc.Add(proj, cnt)
	}
}

// Clone returns a deep copy of ProjectCounts.
func (pc ProjectCounts) Clone() ProjectCounts {
	if len(pc) == 0 {
		return ProjectCounts{}
	}
	out := make(ProjectCounts, len(pc))
	for k, v := range pc {
		out[k] = v
	}
	return out
}

// CountFor sums counts for a given Playwright project filter ("" means all projects) and RuntimeEnv.
func (pc ProjectCounts) CountFor(playwrightProject string, env RuntimeEnv) uint64 {
	if playwrightProject != "" {
		return pc[playwrightProject].Total(env)
	}
	var sum uint64
	for _, c := range pc {
		sum += c.Total(env)
	}
	return sum
}

// ShardInfo describes Playwright sharding metadata (--shard=index/total).
type ShardInfo struct {
	Index int `json:"index"`
	Total int `json:"total"`
}

// WorkspaceProject represents a Monorepo package or app unit (e.g. apps/web, packages/ui).
type WorkspaceProject struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Root    string   `json:"root"` // POSIX relative path from monorepo root, e.g. "apps/web" or "."
	Include []string `json:"include,omitempty"`
}

// FunctionCoverage represents a single function's canonical source coordinates and counts.
type FunctionCoverage struct {
	Name      string        `json:"name"`
	StartLine int           `json:"startLine"`
	StartCol  int           `json:"startCol"`
	EndLine   int           `json:"endLine"`
	EndCol    int           `json:"endCol"`
	DeclLine  bool          `json:"declLine,omitempty"`
	Counts    ProjectCounts `json:"counts"`
	// TestHits lists the test cases that executed this function (indexes into CoverageIR.Tests,
	// sorted by index). It is only recorded when per-test recording is enabled.
	TestHits []TestHit `json:"testHits,omitempty"`

	// The fields below are set by the source scanner and used only while V8 functions are
	// matched to source functions by position (they are not written to the IR).

	// HeadEndLine is the last line of the declaration head: the line holding `=>` or the body `{`.
	// Lines after StartLine up to HeadEndLine hold only parameters and type annotations.
	HeadEndLine int `json:"-"`
	// EndKnown reports whether EndLine was derived from the function's own body (the closing `}` of
	// a block body or the end of an expression body), so a V8 function ending later is not this one.
	EndKnown bool `json:"-"`
}

// BranchCoverage represents a single branch arm's canonical source coordinates and counts.
type BranchCoverage struct {
	ID        int           `json:"id"`
	Arm       int           `json:"arm"`
	StartLine int           `json:"startLine"`
	StartCol  int           `json:"startCol"`
	EndLine   int           `json:"endLine"`
	EndCol    int           `json:"endCol"`
	Counts    ProjectCounts `json:"counts"`
}

// FileCoverage stores canonical source grid items and execution counts for one source file.
type FileCoverage struct {
	Path             string                   `json:"path"` // Monorepo root-relative POSIX path
	WorkspaceProject string                   `json:"workspaceProject"`
	SourceHash       string                   `json:"sourceHash,omitempty"`
	Lines            map[int]ProjectCounts    `json:"lines"`
	Functions        []FunctionCoverage       `json:"functions"`
	Branches         []BranchCoverage         `json:"branches"`
}

// NewFileCoverage initializes an empty FileCoverage record.
func NewFileCoverage(path, workspaceProject, sourceHash string) *FileCoverage {
	return &FileCoverage{
		Path:             path,
		WorkspaceProject: workspaceProject,
		SourceHash:       sourceHash,
		Lines:            make(map[int]ProjectCounts),
		Functions:        []FunctionCoverage{},
		Branches:         []BranchCoverage{},
	}
}

// CoverageIR is the Normalized Coverage Intermediate Representation shared across shards and reporters.
type CoverageIR struct {
	SchemaVersion      int                      `json:"schemaVersion"`
	MonorepoRoot       string                   `json:"monorepoRoot,omitempty"`
	GitCommit          string                   `json:"gitCommit,omitempty"`
	Shard              *ShardInfo               `json:"shard,omitempty"`
	WorkspaceProjects  []WorkspaceProject       `json:"workspaceProjects"`
	PlaywrightProjects []string                 `json:"playwrightProjects"`
	Files              map[string]*FileCoverage `json:"files"`
	// Per-test records (only present when per-test recording is enabled).
	Tests     []TestCase    `json:"tests,omitempty"`     // sorted by ID
	RouteDefs []RouteDef    `json:"routeDefs,omitempty"` // sorted by (kind, pattern)
	Meta      *SnapshotMeta `json:"meta,omitempty"`
}

// NewCoverageIR initializes a new CoverageIR.
func NewCoverageIR(monorepoRoot string) *CoverageIR {
	return &CoverageIR{
		SchemaVersion:      SchemaVersion,
		MonorepoRoot:       monorepoRoot,
		WorkspaceProjects:  []WorkspaceProject{},
		PlaywrightProjects: []string{},
		Files:              make(map[string]*FileCoverage),
	}
}

// RegisterPlaywrightProject ensures a Playwright project name is recorded in sorted order.
func (ir *CoverageIR) RegisterPlaywrightProject(name string) {
	if name == "" {
		return
	}
	if !slices.Contains(ir.PlaywrightProjects, name) {
		ir.PlaywrightProjects = append(ir.PlaywrightProjects, name)
		sort.Strings(ir.PlaywrightProjects)
	}
}

// MetricScore holds covered/total counts and percentage for a single metric.
type MetricScore struct {
	Covered int     `json:"covered"`
	Total   int     `json:"total"`
	Pct     float64 `json:"pct"`
}

// ComputeMetricScore calculates percentage. If total == 0, Pct is 100.0 (N/A convention).
func ComputeMetricScore(covered, total int) MetricScore {
	pct := 100.0
	if total > 0 {
		pct = float64(covered) / float64(total) * 100.0
	}
	return MetricScore{
		Covered: covered,
		Total:   total,
		Pct:     pct,
	}
}

// SummaryMetrics holds Lines, Functions, and Branches coverage scores.
type SummaryMetrics struct {
	Lines          MetricScore `json:"lines"`
	Functions      MetricScore `json:"functions"`
	Branches       MetricScore `json:"branches"`
	Files          int         `json:"files"`
	UntouchedFiles int         `json:"untouchedFiles"`
}

// FileSummary computes SummaryMetrics for a single FileCoverage given Playwright project and RuntimeEnv filters.
func FileSummary(f *FileCoverage, playwrightProject string, env RuntimeEnv) SummaryMetrics {
	var lineCov, funcCov, branchCov int
	for _, pc := range f.Lines {
		if pc.CountFor(playwrightProject, env) > 0 {
			lineCov++
		}
	}
	for _, fn := range f.Functions {
		if fn.Counts.CountFor(playwrightProject, env) > 0 {
			funcCov++
		}
	}
	for _, br := range f.Branches {
		if br.Counts.CountFor(playwrightProject, env) > 0 {
			branchCov++
		}
	}
	untouched := 0
	if lineCov == 0 && funcCov == 0 && branchCov == 0 && (len(f.Lines) > 0 || len(f.Functions) > 0 || len(f.Branches) > 0) {
		untouched = 1
	}
	return SummaryMetrics{
		Lines:          ComputeMetricScore(lineCov, len(f.Lines)),
		Functions:      ComputeMetricScore(funcCov, len(f.Functions)),
		Branches:       ComputeMetricScore(branchCov, len(f.Branches)),
		Files:          1,
		UntouchedFiles: untouched,
	}
}

// Summarize computes aggregate SummaryMetrics across the CoverageIR with optional
// WorkspaceProject filter ("" = all), PlaywrightProject filter ("" = all), and RuntimeEnv.
func (ir *CoverageIR) Summarize(workspaceProject, playwrightProject string, env RuntimeEnv) SummaryMetrics {
	var (
		lineCov, lineTotal     int
		funcCov, funcTotal     int
		branchCov, branchTotal int
		fileCount              int
		untouchedCount         int
	)
	for _, f := range ir.Files {
		if workspaceProject != "" && f.WorkspaceProject != workspaceProject {
			continue
		}
		fs := FileSummary(f, playwrightProject, env)
		lineCov += fs.Lines.Covered
		lineTotal += fs.Lines.Total
		funcCov += fs.Functions.Covered
		funcTotal += fs.Functions.Total
		branchCov += fs.Branches.Covered
		branchTotal += fs.Branches.Total
		fileCount++
		untouchedCount += fs.UntouchedFiles
	}
	return SummaryMetrics{
		Lines:          ComputeMetricScore(lineCov, lineTotal),
		Functions:      ComputeMetricScore(funcCov, funcTotal),
		Branches:       ComputeMetricScore(branchCov, branchTotal),
		Files:          fileCount,
		UntouchedFiles: untouchedCount,
	}
}

// SortedFilePaths returns all file paths in deterministic lexicographical order.
func (ir *CoverageIR) SortedFilePaths() []string {
	paths := make([]string, 0, len(ir.Files))
	for p := range ir.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	return paths
}
