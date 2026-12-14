package main

import (
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/astgrid"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/covdb"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/gitutil"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/routes"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/shard"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/v8ingest"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/workspace"
)

// Exit codes of `pwcov query ...` and `pwcov db query` / `pwcov db info`.
const (
	exitNoMatch = 2 // the query ran, but nothing matched
	exitStale   = 3 // the coverage map is too old (or cannot be compared) to trust the result
)

// exitCodeError makes main exit with a specific status code after the output was already printed.
type exitCodeError struct {
	code int
	msg  string
}

func (e *exitCodeError) Error() string {
	if e.msg != "" {
		return e.msg
	}
	return "exit status " + strconv.Itoa(e.code)
}

// defaultMinMeasuredRatio is the share of executed test cases that must have a browser
// coverage record before `finalize --per-test` and `db build` stay silent.
const defaultMinMeasuredRatio = 0.5

// unknownRecordCount tells lowMeasuredWarning that the number of coverage records written
// without a test case is not available (it is not stored in .cov.gz).
const unknownRecordCount = -1

// lowMeasuredWarning returns a multi-line warning when fewer than minRatio of the executed
// test cases (skipped ones are left out) have a browser coverage record, and "" otherwise.
// recordsWithoutTest is the number of browser coverage records that carried no test case.
func lowMeasuredWarning(tests []model.TestCase, recordsWithoutTest int, minRatio float64) string {
	if minRatio <= 0 {
		return ""
	}
	executed, measured := 0, 0
	for _, tc := range tests {
		if tc.Result != nil && tc.Result.Status == model.TestStatusSkipped && !tc.Measured {
			continue
		}
		executed++
		if tc.Measured {
			measured++
		}
	}
	if executed == 0 || float64(measured) >= minRatio*float64(executed) {
		return ""
	}

	var b strings.Builder
	fmt.Fprintf(&b, "[pwcov] warning: only %d of %d executed test case(s) have a browser coverage record (%.0f%%, below the %.0f%% set by --per-test-min-measured-ratio).\n",
		measured, executed, 100*float64(measured)/float64(executed), 100*minRatio)
	if recordsWithoutTest > 0 {
		fmt.Fprintf(&b, "[pwcov]   %d browser coverage record(s) were written without a test case.\n", recordsWithoutTest)
	}
	b.WriteString("[pwcov]   Likely causes and fixes:\n")
	b.WriteString("[pwcov]   - Several test cases share one Page (worker-scoped fixture, beforeAll): register the Page with `trackSharedPage(page)` and use the `test` exported by this package, or call `handle.mark(testInfo)` when each test case ends.\n")
	b.WriteString("[pwcov]   - `stopCoverage(handle, info)` receives an object without `titlePath` and `file`: pass Playwright's `TestInfo` of the test case.\n")
	b.WriteString("[pwcov]   - Test cases that open no Page (API-only) produce no browser coverage record: lower `perTest.minMeasuredRatio`, or set it to 0 to turn this warning off.\n")
	return b.String()
}

// stdout is replaced in tests to capture command output.
var stdout io.Writer = os.Stdout

// notImplemented lists the subcommands of the coverage map roadmap that this version does not provide yet.
var notImplemented = map[string]string{
	"db update":        "partial update of the coverage map",
	"db prune":         "removal of deleted test cases and files",
	"db verify":        "comparison of the coverage map with the current repositories",
	"db pull":          "download of a coverage map referenced by a manifest",
	"query duplicates": "duplicate detection between test cases",
	"query lines":      "line-level reverse lookup",
	"plan":             "test planning from an application diff",
	"report":           "diff / delta reports from the coverage map",
}

func notImplementedError(name string) error {
	return fmt.Errorf("`pwcov %s` (%s) is not implemented in this version. Available: db build, db info, db schema, db query, query covers, query test, query symbol", name, notImplemented[name])
}

func runDB(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: pwcov db <build|info|schema|query> [flags]")
	}
	switch args[0] {
	case "build":
		return runDBBuild(args[1:])
	case "info":
		return runDBInfo(args[1:])
	case "schema":
		return runDBSchema(args[1:])
	case "query":
		return runDBQuery(args[1:])
	default:
		if _, ok := notImplemented["db "+args[0]]; ok {
			return notImplementedError("db " + args[0])
		}
		return fmt.Errorf("unknown db subcommand %q (expected: build, info, schema, query)", args[0])
	}
}

func runQuery(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: pwcov query <covers|test|symbol> [flags]")
	}
	switch args[0] {
	case "covers":
		return runQueryCovers(args[1:])
	case "test":
		return runQueryTest(args[1:])
	case "symbol":
		return runQuerySymbol(args[1:])
	default:
		if _, ok := notImplemented["query "+args[0]]; ok {
			return notImplementedError("query " + args[0])
		}
		return fmt.Errorf("unknown query subcommand %q (expected: covers, test, symbol)", args[0])
	}
}

// snapshotTimestamp returns the measurement time recorded in a shard IR. SOURCE_DATE_EPOCH
// (seconds since the Unix epoch) overrides the wall clock for reproducible runs.
func snapshotTimestamp() string {
	if raw := strings.TrimSpace(os.Getenv("SOURCE_DATE_EPOCH")); raw != "" {
		if sec, err := strconv.ParseInt(raw, 10, 64); err == nil {
			return time.Unix(sec, 0).UTC().Format(time.RFC3339)
		}
	}
	return time.Now().UTC().Format(time.RFC3339)
}

// perTestInput carries the finalize flags of per-test recording.
type perTestInput struct {
	testResultPaths []string
	testsRoot       string
	routePatterns   []string
	apiPatterns     []string
	metaEntries     []string
	include         []string
	exclude         []string
}

// applyPerTestRecords writes test cases, route definitions and snapshot metadata into ir.
// It runs after SourceMap projection, so per-function test hits already sit on ir.Files.
func applyPerTestRecords(ir *model.CoverageIR, collector *v8ingest.TestCollector, res *workspace.Resolver, absRoot string, in perTestInput) error {
	for _, p := range in.testResultPaths {
		if _, err := collector.IngestTestResults(p); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("ingest test results (%s): %w", p, err)
		}
	}

	var workspaceRoots []string
	if res != nil {
		for _, wp := range res.Projects {
			workspaceRoots = append(workspaceRoots, wp.Root)
		}
	}
	defs := routes.DiscoverNextRoutes(ir.SortedFilePaths(), workspaceRoots)
	defs = model.MergeRouteDefs(defs, routes.ExplicitDefs(in.routePatterns, model.RouteKindPage))
	defs = model.MergeRouteDefs(defs, routes.ExplicitDefs(in.apiPatterns, model.RouteKindAPI))

	tests, routeDefs := collector.Tests(defs)
	ir.SetTests(tests)
	ir.RouteDefs = routeDefs
	ir.GitCommit = gitutil.Head(absRoot)

	meta := &model.SnapshotMeta{
		CreatedAt:      snapshotTimestamp(),
		ToolVersion:    version,
		TestsGitCommit: gitutil.Head(in.testsRoot),
		Include:        in.include,
		Exclude:        in.exclude,
	}
	for _, entry := range in.metaEntries {
		if eq := strings.IndexByte(entry, '='); eq > 0 {
			if meta.Collection == nil {
				meta.Collection = make(map[string]string)
			}
			meta.Collection[strings.TrimSpace(entry[:eq])] = strings.TrimSpace(entry[eq+1:])
		}
	}
	ir.Meta = meta
	return nil
}

func runDBBuild(args []string) error {
	fs := flag.NewFlagSet("db build", flag.ContinueOnError)
	inputs := fs.String("inputs", "", "Comma-separated glob patterns for shard .cov.gz files recorded with perTest enabled")
	rootDir := fs.String("root", "", "Optional application root: source files never loaded by any test case are added as 0% files")
	include := fs.String("include", "", "Optional comma-separated include globs for the --root scan")
	exclude := fs.String("exclude", "", "Optional comma-separated exclude globs for the --root scan")
	outPath := fs.String("out", "", "Output path of the coverage map (SQLite file)")
	granularity := fs.String("granularity", covdb.GranularityFunction, "Recording granularity (only \"function\" is available in this version)")
	minMeasuredRatio := fs.Float64("per-test-min-measured-ratio", defaultMinMeasuredRatio, "Warn when the share of executed test cases that have a browser coverage record is below this ratio (0 disables the warning)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	patterns := splitCSV(*inputs)
	if len(patterns) == 0 || *outPath == "" {
		return fmt.Errorf("--inputs and --out are required")
	}
	if *granularity != covdb.GranularityFunction {
		return fmt.Errorf("--granularity %q is not available in this version: only %q (test case x function) is recorded", *granularity, covdb.GranularityFunction)
	}

	shards, paths, err := shard.ReadGlob(patterns)
	if err != nil {
		return err
	}
	merged, err := shard.MergeIRs(shards)
	if err != nil {
		return err
	}

	if *rootDir != "" {
		absRoot, err := filepath.Abs(*rootDir)
		if err != nil {
			return err
		}
		if resolvedRoot, evalErr := filepath.EvalSymlinks(absRoot); evalErr == nil {
			absRoot = resolvedRoot
		}
		res, err := workspace.Discover(absRoot, nil)
		if err != nil {
			return fmt.Errorf("discover workspace at --root: %w", err)
		}
		scanned, err := astgrid.ScanWorkspace(absRoot, res, astgrid.ScanOptions{
			Include: splitGlobList(*include),
			Exclude: splitGlobList(*exclude),
		})
		if err != nil {
			return fmt.Errorf("scan --root: %w", err)
		}
		for p, fc := range scanned {
			if _, exists := merged.Files[p]; !exists {
				merged.Files[p] = fc
			}
		}
	}

	snap := covdb.SnapshotFromShards(merged, shards)
	if err := covdb.Build(merged, snap, *outPath); err != nil {
		return fmt.Errorf("build coverage map: %w", err)
	}

	measured := 0
	for _, tc := range merged.Tests {
		if tc.Measured {
			measured++
		}
	}
	size := int64(0)
	if st, statErr := os.Stat(*outPath); statErr == nil {
		size = st.Size()
	}
	fmt.Fprintf(os.Stderr, "[pwcov] db build: inputs=%d tests=%d (measured=%d) files=%d complete=%t size=%d bytes -> %s\n",
		len(paths), len(merged.Tests), measured, len(merged.Files), snap.Complete, size, *outPath)
	if len(merged.Tests) == 0 {
		fmt.Fprintln(os.Stderr, "[pwcov] warning: the inputs contain no per-test records. Enable `perTest: true` in withCoverageReporter(...) and run the tests again.")
	}
	if warning := lowMeasuredWarning(merged.Tests, unknownRecordCount, *minMeasuredRatio); warning != "" {
		fmt.Fprint(os.Stderr, warning)
	}
	if !snap.Complete {
		fmt.Fprintf(os.Stderr, "[pwcov] warning: the coverage map does not include every shard (shardTotal=%d, missing=%v).\n", snap.ShardTotal, snap.MissingShards)
	}
	return nil
}

// queryCommon holds the flags shared by every command that reads a coverage map.
type queryCommon struct {
	dbPath           *string
	format           *string
	repo             *string
	maxCommitsBehind *int
}

func addQueryCommon(fs *flag.FlagSet, defaultFormat, formats string) queryCommon {
	return queryCommon{
		dbPath:           fs.String("db", "", "Path to the coverage map (SQLite file created by `pwcov db build`)"),
		format:           fs.String("format", defaultFormat, "Output format: "+formats),
		repo:             fs.String("repo", "", "Application repository: compares the snapshot commit with its HEAD"),
		maxCommitsBehind: fs.Int("max-commits-behind", -1, "Exit with status 3 when the snapshot is more than N commits behind --repo HEAD (-1 disables the check)"),
	}
}

func (qc queryCommon) open() (*sql.DB, covdb.SnapshotView, covdb.Freshness, error) {
	if *qc.dbPath == "" {
		return nil, covdb.SnapshotView{}, covdb.Freshness{}, fmt.Errorf("--db is required")
	}
	if _, err := os.Stat(*qc.dbPath); err != nil {
		return nil, covdb.SnapshotView{}, covdb.Freshness{}, fmt.Errorf("coverage map %s cannot be read: %w", *qc.dbPath, err)
	}
	db, err := covdb.OpenReadOnly(*qc.dbPath)
	if err != nil {
		return nil, covdb.SnapshotView{}, covdb.Freshness{}, err
	}
	snap, err := covdb.LoadSnapshot(db)
	if err != nil {
		_ = db.Close()
		return nil, covdb.SnapshotView{}, covdb.Freshness{}, err
	}
	return db, snap, computeFreshness(snap, *qc.repo, *qc.maxCommitsBehind), nil
}

// computeFreshness compares the snapshot with the application repository so a reader
// (human or coding agent) can detect that a result is based on an old measurement.
func computeFreshness(snap covdb.SnapshotView, repo string, maxCommitsBehind int) covdb.Freshness {
	f := covdb.Freshness{Warnings: []string{}}
	if !snap.Complete {
		f.Warnings = append(f.Warnings, fmt.Sprintf("the snapshot does not include every shard (shardTotal=%d, missing=%v): test cases of the missing shards are absent", snap.ShardTotal, snap.MissingShards))
	}
	if repo == "" {
		if maxCommitsBehind >= 0 {
			f.Stale = true
			f.Warnings = append(f.Warnings, "--max-commits-behind needs --repo <application repository> to compare commits")
		}
		return f
	}
	f.Checked = true
	f.HeadCommit = gitutil.Head(repo)
	behind, err := gitutil.CommitsBehind(repo, snap.AppCommit)
	if err != nil {
		f.Warnings = append(f.Warnings, "the snapshot commit could not be compared with --repo: "+err.Error())
		if maxCommitsBehind >= 0 {
			f.Stale = true
		}
		return f
	}
	f.CommitsBehind = &behind
	if behind > 0 {
		f.Warnings = append(f.Warnings, fmt.Sprintf("the snapshot is %d commit(s) behind the application repository HEAD: functions changed since then are not reflected", behind))
	}
	if maxCommitsBehind >= 0 && behind > maxCommitsBehind {
		f.Stale = true
	}
	return f
}

// finishQuery maps the result state to the documented exit codes:
// 0 = results, 2 = no match, 3 = the coverage map is too old to trust the result.
func finishQuery(f covdb.Freshness, total int) error {
	if f.Stale {
		return &exitCodeError{code: exitStale, msg: "the coverage map is too old (or could not be compared) to trust this result: " + strings.Join(f.Warnings, "; ")}
	}
	if total == 0 {
		return &exitCodeError{code: exitNoMatch}
	}
	return nil
}

func checkQueryFormat(format string) error {
	if !covdb.ValidFormat(format) {
		return fmt.Errorf("--format %q is not supported (expected: json, markdown, text)", format)
	}
	return nil
}

func runQueryCovers(args []string) error {
	fs := flag.NewFlagSet("query covers", flag.ContinueOnError)
	qc := addQueryCommon(fs, covdb.FormatText, "json | markdown | text")
	route := fs.String("route", "", "Screen: route pattern (\"/items/[id]\") or concrete path (\"/items/123\")")
	file := fs.String("file", "", "Source file: path, path suffix, directory ending with \"/\", or glob")
	symbol := fs.String("symbol", "", "Function name (exact match first, then substring)")
	api := fs.String("api", "", "API: \"POST /api/items\" or \"/api/items\"")
	text := fs.String("text", "", "Keywords searched in title hierarchy, spec path and tags")
	limit := fs.Int("limit", 20, "Maximum number of test cases to return (0 = no limit)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := checkQueryFormat(*qc.format); err != nil {
		return err
	}
	db, snap, fresh, err := qc.open()
	if err != nil {
		return err
	}
	defer db.Close()

	items, summary, echo, total, err := covdb.Covers(db, covdb.CoversQuery{Route: *route, File: *file, Symbol: *symbol, API: *api, Text: *text, Limit: *limit})
	if err != nil {
		return err
	}
	env := covdb.Envelope{
		SchemaVersion: covdb.QuerySchemaVersion,
		Command:       "query covers",
		Snapshot:      snap,
		Freshness:     fresh,
		Query:         echo,
		Summary:       summary,
		Total:         total,
		Limit:         *limit,
		Truncated:     *limit > 0 && total > *limit,
		Results:       items,
	}
	if *qc.format == covdb.FormatJSON {
		if err := covdb.WriteJSONDoc(stdout, env); err != nil {
			return err
		}
	} else {
		covdb.RenderCovers(stdout, env, items, summary, *qc.format)
	}
	return finishQuery(fresh, total)
}

func runQueryTest(args []string) error {
	fs := flag.NewFlagSet("query test", flag.ContinueOnError)
	qc := addQueryCommon(fs, covdb.FormatText, "json | markdown | text")
	test := fs.String("test", "", "Test case: stable ID, ID prefix, or part of the title hierarchy / spec path")
	limit := fs.Int("limit", 5, "Maximum number of matching test cases to return (0 = no limit)")
	functionLimit := fs.Int("function-limit", 100, "Maximum number of functions listed per test case (0 = no limit)")
	commonThreshold := fs.Float64("common-threshold", 0.8, "Fold functions executed by at least this ratio of the measured test cases")
	showCommon := fs.Bool("show-common", false, "List the functions executed by most test cases instead of folding them")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := checkQueryFormat(*qc.format); err != nil {
		return err
	}
	if strings.TrimSpace(*test) == "" {
		return fmt.Errorf("--test is required")
	}
	db, snap, fresh, err := qc.open()
	if err != nil {
		return err
	}
	defer db.Close()

	details, total, err := covdb.Test(db, covdb.TestQuery{Test: *test, Limit: *limit, FunctionLimit: *functionLimit, CommonThreshold: *commonThreshold, ShowCommon: *showCommon})
	if err != nil {
		return err
	}
	env := covdb.Envelope{
		SchemaVersion: covdb.QuerySchemaVersion,
		Command:       "query test",
		Snapshot:      snap,
		Freshness:     fresh,
		Query:         map[string]any{"test": *test, "commonThreshold": *commonThreshold, "showCommon": *showCommon},
		Total:         total,
		Limit:         *limit,
		Truncated:     *limit > 0 && total > *limit,
		Results:       details,
	}
	if *qc.format == covdb.FormatJSON {
		if err := covdb.WriteJSONDoc(stdout, env); err != nil {
			return err
		}
	} else {
		covdb.RenderTest(stdout, env, details, *qc.format)
	}
	return finishQuery(fresh, total)
}

func runQuerySymbol(args []string) error {
	fs := flag.NewFlagSet("query symbol", flag.ContinueOnError)
	qc := addQueryCommon(fs, covdb.FormatText, "json | markdown | text")
	file := fs.String("file", "", "Source file: path, path suffix, directory ending with \"/\", or glob")
	symbol := fs.String("symbol", "", "Function name (exact match first, then substring)")
	limit := fs.Int("limit", 20, "Maximum number of functions to return (0 = no limit)")
	testLimit := fs.Int("test-limit", 50, "Maximum number of test cases listed per function (0 = no limit)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := checkQueryFormat(*qc.format); err != nil {
		return err
	}
	if *file == "" && *symbol == "" {
		return fmt.Errorf("--symbol or --file is required")
	}
	db, snap, fresh, err := qc.open()
	if err != nil {
		return err
	}
	defer db.Close()

	results, echo, total, err := covdb.Symbol(db, covdb.SymbolQuery{File: *file, Symbol: *symbol, Limit: *limit, TestLimit: *testLimit})
	if err != nil {
		return err
	}
	env := covdb.Envelope{
		SchemaVersion: covdb.QuerySchemaVersion,
		Command:       "query symbol",
		Snapshot:      snap,
		Freshness:     fresh,
		Query:         echo,
		Total:         total,
		Limit:         *limit,
		Truncated:     *limit > 0 && total > *limit,
		Results:       results,
	}
	if *qc.format == covdb.FormatJSON {
		if err := covdb.WriteJSONDoc(stdout, env); err != nil {
			return err
		}
	} else {
		covdb.RenderSymbol(stdout, env, results, *qc.format)
	}
	return finishQuery(fresh, total)
}

func runDBInfo(args []string) error {
	fs := flag.NewFlagSet("db info", flag.ContinueOnError)
	qc := addQueryCommon(fs, covdb.FormatText, "json | text")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *qc.format != covdb.FormatJSON && *qc.format != covdb.FormatText {
		return fmt.Errorf("--format %q is not supported (expected: json, text)", *qc.format)
	}
	db, snap, fresh, err := qc.open()
	if err != nil {
		return err
	}
	defer db.Close()

	counts, dist, err := covdb.LoadInfoCounts(db)
	if err != nil {
		return err
	}
	info := covdb.Info{
		SchemaVersion:   covdb.QuerySchemaVersion,
		Command:         "db info",
		Snapshot:        snap,
		Freshness:       fresh,
		Counts:          counts,
		TestsBySnapshot: dist,
	}
	if st, statErr := os.Stat(*qc.dbPath); statErr == nil {
		info.SizeBytes = st.Size()
	}
	if *qc.format == covdb.FormatJSON {
		if err := covdb.WriteJSONDoc(stdout, info); err != nil {
			return err
		}
	} else {
		covdb.RenderInfo(stdout, info)
	}
	if fresh.Stale {
		return finishQuery(fresh, 1)
	}
	return nil
}

func runDBSchema(args []string) error {
	fs := flag.NewFlagSet("db schema", flag.ContinueOnError)
	dbPath := fs.String("db", "", "Path to the coverage map (SQLite file created by `pwcov db build`)")
	format := fs.String("format", "text", "Output format: json | markdown | text")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dbPath == "" {
		return fmt.Errorf("--db is required")
	}
	if *format != "json" && *format != "markdown" && *format != "text" {
		return fmt.Errorf("--format %q is not supported (expected: json, markdown, text)", *format)
	}
	if _, err := os.Stat(*dbPath); err != nil {
		return fmt.Errorf("coverage map %s cannot be read: %w", *dbPath, err)
	}
	db, err := covdb.OpenReadOnly(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	info, err := covdb.LoadSchema(db)
	if err != nil {
		return err
	}
	switch *format {
	case "json":
		return info.WriteJSON(stdout)
	case "markdown":
		return info.WriteMarkdown(stdout)
	default:
		return info.WriteText(stdout)
	}
}

func runDBQuery(args []string) error {
	fs := flag.NewFlagSet("db query", flag.ContinueOnError)
	dbPath := fs.String("db", "", "Path to the coverage map (SQLite file created by `pwcov db build`)")
	query := fs.String("sql", "", "One SELECT statement (the connection is read-only)")
	format := fs.String("format", "table", "Output format: json | csv | table")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dbPath == "" || strings.TrimSpace(*query) == "" {
		return fmt.Errorf("--db and --sql are required")
	}
	if *format != "json" && *format != "csv" && *format != "table" {
		return fmt.Errorf("--format %q is not supported (expected: json, csv, table)", *format)
	}
	if err := covdb.ValidateSelect(*query); err != nil {
		return err
	}
	if _, err := os.Stat(*dbPath); err != nil {
		return fmt.Errorf("coverage map %s cannot be read: %w", *dbPath, err)
	}
	db, err := covdb.OpenReadOnly(*dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	res, err := covdb.RunSelect(db, *query)
	if err != nil {
		if errors.Is(err, covdb.ErrNotSelect) {
			return err
		}
		if msg := err.Error(); strings.Contains(msg, "no such column") || strings.Contains(msg, "no such table") {
			return fmt.Errorf("run --sql: %w\nList the tables, views and their columns with: pwcov db schema --db %s", err, *dbPath)
		}
		return fmt.Errorf("run --sql: %w", err)
	}
	switch *format {
	case "json":
		err = res.WriteJSON(stdout)
	case "csv":
		err = res.WriteCSV(stdout)
	default:
		err = res.WriteTable(stdout)
	}
	if err != nil {
		return err
	}
	if len(res.Rows) == 0 {
		return &exitCodeError{code: exitNoMatch}
	}
	return nil
}
