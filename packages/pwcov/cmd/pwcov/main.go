package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/astgrid"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/cdp"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/merger"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/report"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/shard"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/sourcemap"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/v8ingest"
	"github.com/Himenon/playwright-coverage-reporter/packages/pwcov/internal/workspace"
)

// version is overridden at release build time via -ldflags "-X main.version=...".
var version = "0.1.0"

func main() {
	if err := run(os.Args[1:]); err != nil {
		var exitErr *exitCodeError
		if errors.As(err, &exitErr) {
			if exitErr.msg != "" {
				fmt.Fprintf(os.Stderr, "pwcov: %s\n", exitErr.msg)
			}
			os.Exit(exitErr.code)
		}
		fmt.Fprintf(os.Stderr, "pwcov error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		printUsage()
		return nil
	}
	switch args[0] {
	case "version", "--version", "-v":
		fmt.Printf("pwcov %s\n", version)
		return nil
	case "finalize":
		return runFinalize(args[1:])
	case "collect-cdp":
		return runCollectCDP(args[1:])
	case "merge":
		return runMerge(args[1:])
	case "db":
		return runDB(args[1:])
	case "query":
		return runQuery(args[1:])
	case "plan", "report":
		return notImplementedError(args[0])
	case "help", "--help", "-h":
		printUsage()
		return nil
	default:
		return fmt.Errorf("unknown subcommand %q (expected: finalize, collect-cdp, merge, db, query, version)", args[0])
	}
}

func printUsage() {
	fmt.Println(`pwcov - High-speed Playwright E2E Coverage Reporter (Go Core Engine)

Usage:
  pwcov finalize    [flags]   Ingest CSR/SSR V8 coverage, resolve SourceMaps, and emit shard IR or reports
  pwcov collect-cdp [flags]   Attach to Node.js --inspect CDP, start coverage, and flush on EOF/SIGTERM
  pwcov merge       [flags]   Merge multiple .cov.gz shard IRs and generate reports (no .next required)
  pwcov db build    [flags]   Build the coverage map (SQLite) from .cov.gz files recorded with perTest enabled
  pwcov db info     [flags]   Print snapshot, row counts and size of a coverage map
  pwcov db schema   [flags]   List the tables and views of a coverage map with their columns
  pwcov db query    [flags]   Run one read-only SELECT statement against a coverage map
  pwcov query covers [flags]  List test cases passing through a screen, file, function, API or keyword
  pwcov query test   [flags]  Test case -> executed files and functions, opened screens, called APIs
  pwcov query symbol [flags]  Function -> test cases that executed it
  pwcov version               Print CLI version

Exit codes of db info / db query / query: 0 = results, 1 = failure, 2 = no match, 3 = coverage map too old to trust`)
}

func runCollectCDP(args []string) error {
	fs := flag.NewFlagSet("collect-cdp", flag.ContinueOnError)
	cdpHost := fs.String("cdp-host", "127.0.0.1", "Node.js --inspect CDP host")
	cdpPort := fs.Int("cdp-port", 9230, "Node.js --inspect CDP port")
	ssrProject := fs.String("ssr-project", "[Server (SSR/ISR)]", "Playwright project label for server-side coverage")
	outPath := fs.String("out", "", "Output JSONL stream path for collected SSR coverage")
	pidFile := fs.String("pid-file", "", "Optional output file for deduplicated server PID (written only when scripts > 0)")
	connectTimeout := fs.Duration("connect-timeout", 15*time.Second, "Maximum time to wait for --inspect endpoint")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *cdpPort <= 0 || *outPath == "" {
		return fmt.Errorf("--cdp-port and --out are required")
	}

	deadline := time.Now().Add(*connectTimeout)
	var client *cdp.Client
	var lastErr error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		c, err := cdp.Connect(ctx, *cdpHost, *cdpPort)
		cancel()
		if err == nil {
			client = c
			break
		}
		lastErr = err
		time.Sleep(250 * time.Millisecond)
	}
	if client == nil {
		return fmt.Errorf("connect cdp %s:%d: %w", *cdpHost, *cdpPort, lastErr)
	}
	defer client.Close()

	startCtx, startCancel := context.WithTimeout(context.Background(), 10*time.Second)
	if err := client.StartPreciseCoverage(startCtx); err != nil {
		startCancel()
		return fmt.Errorf("start precise coverage: %w", err)
	}
	pid, _ := client.GetProcessPID(startCtx)
	startCancel()

	// Wait until parent closes stdin (EOF) or sends SIGINT/SIGTERM.
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	eofCh := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		close(eofCh)
	}()

	select {
	case <-eofCh:
	case <-sigCh:
	}

	takeCtx, takeCancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer takeCancel()
	scripts, err := client.TakePreciseCoverage(takeCtx)
	if err != nil {
		return fmt.Errorf("take precise coverage: %w", err)
	}
	if len(scripts) == 0 {
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(*outPath), 0o755); err != nil {
		return err
	}
	rec := v8ingest.StreamRecord{
		PlaywrightProject: *ssrProject,
		Env:               model.EnvSSR,
		Scripts:           scripts,
	}
	payload, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if err := os.WriteFile(*outPath, append(payload, '\n'), 0o644); err != nil {
		return err
	}
	if *pidFile != "" && pid > 0 {
		_ = os.WriteFile(*pidFile, []byte(strconv.Itoa(pid)+"\n"), 0o644)
	}
	return nil
}

type multiFlag []string

func (m *multiFlag) String() string {
	return strings.Join(*m, ",")
}

func (m *multiFlag) Set(v string) error {
	*m = append(*m, v)
	return nil
}

func parseStaticDirs(entries []string) map[string]string {
	if len(entries) == 0 {
		return nil
	}
	out := make(map[string]string, len(entries))
	for _, entry := range entries {
		if eq := strings.IndexByte(entry, '='); eq > 0 {
			prefix := strings.TrimSpace(entry[:eq])
			dir := strings.TrimSpace(entry[eq+1:])
			if prefix != "" && dir != "" {
				out[prefix] = dir
			}
		}
	}
	return out
}

// expandCSRStreamPaths expands each --csr-stream path to include both the exact path
// and any per-worker continuous gzip stream files (`<stem>.worker-*.jsonl.gz` / `.jsonl`).
func expandCSRStreamPaths(rawPaths []string) []string {
	seen := make(map[string]bool)
	var out []string
	add := func(p string) {
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for _, p := range rawPaths {
		if p == "" {
			continue
		}
		add(p)
		for _, suffix := range []string{".jsonl.gz", ".jsonl"} {
			if strings.HasSuffix(p, suffix) {
				stem := strings.TrimSuffix(p, suffix)
				matches, err := filepath.Glob(stem + ".worker-*" + suffix)
				if err == nil {
					sort.Strings(matches)
					for _, m := range matches {
						add(m)
					}
				}
				break
			}
		}
	}
	return out
}

func runFinalize(args []string) error {
	fs := flag.NewFlagSet("finalize", flag.ContinueOnError)
	rootDir := fs.String("root", ".", "Monorepo or workspace root directory")
	appRoot := fs.String("app-root", "", "Relative path to the Next.js/web app root (e.g. apps/web)")
	var buildDirFlags multiFlag
	fs.Var(&buildDirFlags, "build-dir", "Path to build output directory (e.g. apps/web/.next, repeatable)")
	var staticDirFlags multiFlag
	fs.Var(&staticDirFlags, "static-dir", "Map URL path prefix to local disk directory (prefix=dir, repeatable)")
	include := fs.String("include", "", "Comma-separated include globs (POSIX)")
	exclude := fs.String("exclude", "", "Comma-separated exclude globs (POSIX)")
	noDefaultExcludes := fs.Bool("no-default-excludes", false, "Disable default *.test.* / *.spec.* / *.stories.* exclusions")
	var csrStreamFlags multiFlag
	fs.Var(&csrStreamFlags, "csr-stream", "Path to JSONL / .jsonl.gz CSR coverage stream file (repeatable)")
	var ssrStreamFlags multiFlag
	fs.Var(&ssrStreamFlags, "ssr-stream", "Path to JSONL SSR coverage stream file (from pwcov collect-cdp, repeatable)")
	var skipPIDFileFlags multiFlag
	fs.Var(&skipPIDFileFlags, "skip-pid-file", "Optional file containing PIDs already collected via CDP (repeatable)")
	var v8DirFlags multiFlag
	fs.Var(&v8DirFlags, "v8-dir", "Path to NODE_V8_COVERAGE directory (dir or label=dir, repeatable)")
	cdpHost := fs.String("cdp-host", "127.0.0.1", "Node.js --inspect CDP host")
	cdpPort := fs.Int("cdp-port", 0, "Node.js --inspect CDP port (0 to disable)")
	ssrProject := fs.String("ssr-project", "[Server (SSR/ISR)]", "Playwright project label for server-side coverage")
	shardIndex := fs.Int("shard-index", 0, "Playwright shard index (1-based)")
	shardTotal := fs.Int("shard-total", 0, "Playwright total shards")
	shardOut := fs.String("shard-out", "", "Output path for compressed shard IR (.cov.gz)")
	outputDir := fs.String("output-dir", "", "Output directory for reports (optional if --shard-out is used)")
	reportsFlag := fs.String("reports", "html,markdown,json,lcov,cobertura", "Comma-separated report formats")
	githubSummary := fs.Bool("github-summary", false, "Append Markdown summary to $GITHUB_STEP_SUMMARY")
	failOnEmpty := fs.Bool("fail-on-empty", false, "Exit non-zero if zero coverage scripts/hits were recorded")
	verbose := fs.Bool("verbose", false, "Print verbose diagnostic details")
	thresholdLines := fs.Float64("threshold-lines", 0, "Minimum required overall line coverage percentage")
	thresholdFuncs := fs.Float64("threshold-functions", 0, "Minimum required overall function coverage percentage")
	thresholdBranches := fs.Float64("threshold-branches", 0, "Minimum required overall branch coverage percentage")
	perTest := fs.Bool("per-test", false, "Record which test case executed which function, opened which screen and called which API")
	var testResultFlags multiFlag
	fs.Var(&testResultFlags, "test-results", "Path to the reporter's test result JSONL file (repeatable, requires --per-test)")
	testsRoot := fs.String("tests-root", "", "Root directory of the test repository (its Git commit is recorded in the snapshot)")
	var routePatternFlags multiFlag
	fs.Var(&routePatternFlags, "route-pattern", "Screen route pattern such as /items/[id] (repeatable, requires --per-test)")
	var apiPatternFlags multiFlag
	fs.Var(&apiPatternFlags, "api-pattern", "API path pattern such as /api/items/[id] (repeatable, requires --per-test)")
	var metaFlags multiFlag
	minMeasuredRatio := fs.Float64("per-test-min-measured-ratio", defaultMinMeasuredRatio, "Warn when the share of executed test cases that have a browser coverage record is below this ratio (0 disables the warning, requires --per-test)")
	fs.Var(&metaFlags, "meta", "Collection setting recorded in the snapshot as key=value (repeatable, requires --per-test)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	absRoot, err := filepath.Abs(*rootDir)
	if err != nil {
		return err
	}
	if resolvedRoot, evalErr := filepath.EvalSymlinks(absRoot); evalErr == nil {
		absRoot = resolvedRoot
	}
	res, err := workspace.Discover(absRoot, nil)
	if err != nil {
		return err
	}

	ir := model.NewCoverageIR(absRoot)
	ir.WorkspaceProjects = res.Projects
	if *shardIndex > 0 && *shardTotal > 0 {
		ir.Shard = &model.ShardInfo{Index: *shardIndex, Total: *shardTotal}
	}

	includeGlobs := splitGlobList(*include)
	excludeGlobs := splitGlobList(*exclude)

	// Build Canonical Source Grid including all untouched 0% files.
	scanned, err := astgrid.ScanWorkspace(absRoot, res, astgrid.ScanOptions{
		Include:                includeGlobs,
		Exclude:                excludeGlobs,
		DisableDefaultExcludes: *noDefaultExcludes,
	})
	if err != nil {
		return err
	}
	for k, v := range scanned {
		ir.Files[k] = v
	}

	cm := merger.NewChunkMerger()
	csrScripts := 0
	ssrScripts := 0
	// collector stays nil unless --per-test is set, so the default run ignores per-test fields.
	var collector *v8ingest.TestCollector
	if *perTest {
		collector = v8ingest.NewTestCollector()
	}

	// 1. Ingest CSR V8 coverage JSONL / .jsonl.gz stream(s) from Playwright fixtures,
	// including any per-worker continuous gzip stream files (`<base>.worker-*.jsonl.gz`).
	for _, streamPath := range expandCSRStreamPaths(csrStreamFlags) {
		n, err := v8ingest.IngestStreamFileWithTests(streamPath, cm, collector)
		if err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("ingest csr stream (%s): %w", streamPath, err)
		}
		csrScripts += n
	}

	// 2. Collect SSR/ISR coverage via CDP (--inspect) stream(s) or direct connection.
	skipPIDs := make(map[int]bool)
	if len(ssrStreamFlags) > 0 {
		for _, streamPath := range ssrStreamFlags {
			if n, err := v8ingest.IngestStreamFile(streamPath, cm); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("ingest ssr stream %s: %w", streamPath, err)
			} else if n > 0 {
				ssrScripts += n
			}
		}
		for _, pidFile := range skipPIDFileFlags {
			if rawPID, readErr := os.ReadFile(pidFile); readErr == nil {
				if pid, convErr := strconv.Atoi(strings.TrimSpace(string(rawPID))); convErr == nil && pid > 0 {
					skipPIDs[pid] = true
				}
			}
		}
	} else if *cdpPort > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		client, err := cdp.Connect(ctx, *cdpHost, *cdpPort)
		if err == nil {
			pid, _ := client.GetProcessPID(ctx)
			if scripts, covErr := client.TakePreciseCoverage(ctx); covErr == nil && len(scripts) > 0 {
				if pid > 0 {
					skipPIDs[pid] = true
				}
				for _, sc := range scripts {
					cm.AddScript(*ssrProject, model.EnvSSR, sc)
					ssrScripts++
				}
			}
			_ = client.Close()
		}
		cancel()
	}

	// 3. Complement with NODE_V8_COVERAGE directory/directories (with PID deduplication).
	v8DirScripts := 0
	for _, entry := range v8DirFlags {
		label := *ssrProject
		dir := entry
		if eq := strings.IndexByte(entry, '='); eq > 0 && !filepath.IsAbs(entry[:eq]) {
			if candidateLabel := strings.TrimSpace(entry[:eq]); candidateLabel != "" {
				label = candidateLabel
				dir = strings.TrimSpace(entry[eq+1:])
			}
		}
		ingested, _, err := v8ingest.IngestNodeV8Dir(dir, label, skipPIDs, cm)
		if err != nil {
			return fmt.Errorf("ingest NODE_V8_COVERAGE (%s): %w", dir, err)
		}
		v8DirScripts += ingested
		ssrScripts += ingested
	}

	// 4. Resolve SourceMaps ONCE per unique chunk (O(N_chunks)) in parallel.
	resolvedBuildDirs := make([]string, 0, len(buildDirFlags))
	for _, d := range buildDirFlags {
		if absD, absErr := filepath.Abs(d); absErr == nil {
			if evalD, evalErr := filepath.EvalSymlinks(absD); evalErr == nil {
				resolvedBuildDirs = append(resolvedBuildDirs, evalD)
				continue
			}
			resolvedBuildDirs = append(resolvedBuildDirs, absD)
			continue
		}
		resolvedBuildDirs = append(resolvedBuildDirs, d)
	}
	resolvedStaticDirs := parseStaticDirs(staticDirFlags)
	for k, d := range resolvedStaticDirs {
		if absD, absErr := filepath.Abs(d); absErr == nil {
			if evalD, evalErr := filepath.EvalSymlinks(absD); evalErr == nil {
				resolvedStaticDirs[k] = evalD
			} else {
				resolvedStaticDirs[k] = absD
			}
		}
	}
	stats := sourcemap.ProjectChunks(cm.Finalize(), ir, res, sourcemap.ProjectOptions{
		MonorepoRoot: absRoot,
		AppRoot:      *appRoot,
		BuildDirs:    resolvedBuildDirs,
		StaticDirs:   resolvedStaticDirs,
		HasInclude:   len(includeGlobs) > 0,
	})

	if *perTest {
		if err := applyPerTestRecords(ir, collector, res, absRoot, perTestInput{
			testResultPaths: testResultFlags,
			testsRoot:       *testsRoot,
			routePatterns:   routePatternFlags,
			apiPatterns:     apiPatternFlags,
			metaEntries:     metaFlags,
			include:         includeGlobs,
			exclude:         excludeGlobs,
		}); err != nil {
			return err
		}
		measured := 0
		for _, tc := range ir.Tests {
			if tc.Measured {
				measured++
			}
		}
		fmt.Fprintf(os.Stderr, "[pwcov] per-test: tests=%d (measured=%d) routeDefs=%d recordsWithoutTest=%d\n", len(ir.Tests), measured, len(ir.RouteDefs), collector.RecordsWithoutTest())
		if warning := lowMeasuredWarning(ir.Tests, collector.RecordsWithoutTest(), *minMeasuredRatio); warning != "" {
			fmt.Fprint(os.Stderr, warning)
		}
	}

	hitFiles := countHitFiles(ir)
	fmt.Fprintf(
		os.Stderr,
		"[pwcov] finalize: scripts=%d (csr=%d, ssr=%d) chunks=%d (mapped=%d, unmapped=%d) hits=%d files=%d (hit=%d)\n",
		csrScripts+ssrScripts,
		csrScripts,
		ssrScripts,
		stats.ChunksTotal,
		stats.ChunksWithMap,
		stats.ChunksWithoutMap,
		stats.LineHitsProjected,
		len(ir.Files),
		hitFiles,
	)
	if stats.FunctionsUnmatched > 0 {
		// V8 functions in scanned source files that match no function found in the source: bundler
		// module wrappers and export getters (expected), or functions the source scanner missed.
		fmt.Fprintf(
			os.Stderr,
			"[pwcov] finalize: functions not matched to the source=%d (executed=%d)\n",
			stats.FunctionsUnmatched,
			stats.FunctionsUnmatchedExecuted,
		)
	}
	if len(v8DirFlags) > 0 && (v8DirScripts == 0 || stats.SSRLineHitsProjected == 0) {
		fmt.Fprintf(
			os.Stderr,
			"[pwcov] warning: server.v8CoverageDir (%s) produced 0 matching server hits (v8Scripts=%d, ssrHits=%d). Ensure the server exits gracefully via process.exit(0) (not SIGKILL or unhandled SIGTERM/SIGUSR2) — consider `node --require @himenon/playwright-coverage-reporter/register`.\n",
			strings.Join(v8DirFlags, ", "),
			v8DirScripts,
			stats.SSRLineHitsProjected,
		)
	}
	if stats.ChunksWithoutMap > 0 && (*verbose || stats.LineHitsProjected == 0) {
		if len(stats.UnmappedByReason) > 0 {
			reasons := make([]string, 0, len(stats.UnmappedByReason))
			for k, v := range stats.UnmappedByReason {
				reasons = append(reasons, fmt.Sprintf("%s=%d", k, v))
			}
			sort.Strings(reasons)
			fmt.Fprintf(os.Stderr, "[pwcov] unmapped breakdown (%d): %s\n", stats.ChunksWithoutMap, strings.Join(reasons, ", "))
		}
		limit := min(5, len(stats.TopUnmappedURLs))
		topParts := make([]string, 0, limit)
		for _, uc := range stats.TopUnmappedURLs[:limit] {
			topParts = append(topParts, fmt.Sprintf("%s (%d)", uc.URL, uc.Count))
		}
		fmt.Fprintf(os.Stderr, "[pwcov] warning: %d chunk(s) had no resolvable SourceMap (top: %s)\n", stats.ChunksWithoutMap, strings.Join(topParts, ", "))
	}
	if *verbose && stats.DroppedOutOfInclude > 0 {
		limit := min(5, len(stats.DroppedOutOfIncludeSamples))
		fmt.Fprintf(os.Stderr, "[pwcov] verbose: skipped %d file(s) outside include patterns (e.g. %s)\n", stats.DroppedOutOfInclude, strings.Join(stats.DroppedOutOfIncludeSamples[:limit], ", "))
	}
	if csrScripts+ssrScripts == 0 || stats.LineHitsProjected == 0 {
		fmt.Fprintf(os.Stderr, "[pwcov] warning: no executable coverage hits were recorded (scripts=%d, mappedChunks=%d)\n", csrScripts+ssrScripts, stats.ChunksWithMap)
		if *failOnEmpty {
			return fmt.Errorf("no coverage hits were recorded (--fail-on-empty)")
		}
	}

	if *shardOut != "" {
		if err := shard.WriteIR(*shardOut, ir); err != nil {
			return fmt.Errorf("write shard IR: %w", err)
		}
	}

	if *outputDir != "" {
		ghPath := ""
		if *githubSummary {
			ghPath = os.Getenv("GITHUB_STEP_SUMMARY")
		}
		if err := report.Generate(ir, report.Options{
			OutputDir:         *outputDir,
			SourceRoot:        absRoot,
			Formats:           splitCSV(*reportsFlag),
			GitHubStepSummary: ghPath,
		}); err != nil {
			return err
		}
	}

	// Do not enforce global coverage thresholds on partial shard outputs (check in `pwcov merge` instead).
	if *shardOut != "" && *shardTotal > 1 {
		return nil
	}
	return checkThresholds(ir, *thresholdLines, *thresholdFuncs, *thresholdBranches)
}

func runMerge(args []string) error {
	fs := flag.NewFlagSet("merge", flag.ContinueOnError)
	inputs := fs.String("inputs", "", "Comma-separated glob patterns for shard .cov.gz files")
	rootDir := fs.String("root", "", "Optional workspace root for untouched 0% scan & HTML source viewer")
	include := fs.String("include", "", "Optional comma-separated include globs")
	exclude := fs.String("exclude", "", "Optional comma-separated exclude globs")
	outputDir := fs.String("output-dir", "./coverage-report", "Output directory for merged reports")
	reportsFlag := fs.String("reports", "html,markdown,json,lcov,cobertura", "Comma-separated report formats")
	githubSummary := fs.Bool("github-summary", false, "Append Markdown summary to $GITHUB_STEP_SUMMARY")
	thresholdLines := fs.Float64("threshold-lines", 0, "Minimum required overall line coverage percentage")
	thresholdFuncs := fs.Float64("threshold-functions", 0, "Minimum required overall function coverage percentage")
	thresholdBranches := fs.Float64("threshold-branches", 0, "Minimum required overall branch coverage percentage")
	if err := fs.Parse(args); err != nil {
		return err
	}

	patterns := splitCSV(*inputs)
	if len(patterns) == 0 {
		return fmt.Errorf("--inputs is required")
	}

	shardCount := countMatchedGlobFiles(patterns)
	merged, err := shard.MergeGlob(patterns)
	if err != nil {
		return err
	}

	absRoot := ""
	if *rootDir != "" {
		absRoot, err = filepath.Abs(*rootDir)
		if err != nil {
			return err
		}
		if resolvedRoot, evalErr := filepath.EvalSymlinks(absRoot); evalErr == nil {
			absRoot = resolvedRoot
		}
		res, err := workspace.Discover(absRoot, nil)
		if err == nil {
			if len(merged.WorkspaceProjects) == 0 {
				merged.WorkspaceProjects = res.Projects
			}
			scanned, scanErr := astgrid.ScanWorkspace(absRoot, res, astgrid.ScanOptions{
				Include: splitGlobList(*include),
				Exclude: splitGlobList(*exclude),
			})
			// A missing or unreadable --root only skips adding 0% files, but a file the scanner
			// stopped on is a pwcov bug that must not silently leave the file out of the report.
			var sourceScanErr *astgrid.SourceScanError
			if errors.As(scanErr, &sourceScanErr) {
				return scanErr
			}
			if scanErr == nil {
				for p, fc := range scanned {
					if _, exists := merged.Files[p]; !exists {
						merged.Files[p] = fc
					}
				}
			}
		}
	}

	ghPath := ""
	if *githubSummary {
		ghPath = os.Getenv("GITHUB_STEP_SUMMARY")
	}
	if err := report.Generate(merged, report.Options{
		OutputDir:         *outputDir,
		SourceRoot:        absRoot,
		Formats:           splitCSV(*reportsFlag),
		GitHubStepSummary: ghPath,
	}); err != nil {
		return err
	}

	sum := merged.Summarize("", "", model.EnvAll)
	hitFiles := countHitFiles(merged)
	fmt.Fprintf(
		os.Stderr,
		"[pwcov] merge: shards=%d files=%d (hit=%d) lines=%.2f%% (%d/%d) functions=%.2f%% (%d/%d) branches=%.2f%% (%d/%d)\n",
		shardCount,
		len(merged.Files),
		hitFiles,
		sum.Lines.Pct, sum.Lines.Covered, sum.Lines.Total,
		sum.Functions.Pct, sum.Functions.Covered, sum.Functions.Total,
		sum.Branches.Pct, sum.Branches.Covered, sum.Branches.Total,
	)

	return checkThresholds(merged, *thresholdLines, *thresholdFuncs, *thresholdBranches)
}

func countHitFiles(ir *model.CoverageIR) int {
	hits := 0
	for _, fc := range ir.Files {
		fileHit := false
		for _, pc := range fc.Lines {
			for _, ec := range pc {
				if ec.CSR > 0 || ec.SSR > 0 {
					fileHit = true
					break
				}
			}
			if fileHit {
				break
			}
		}
		if fileHit {
			hits++
		}
	}
	return hits
}

func countMatchedGlobFiles(patterns []string) int {
	seen := make(map[string]bool)
	for _, p := range patterns {
		matches, err := filepath.Glob(p)
		if err != nil {
			continue
		}
		for _, m := range matches {
			seen[m] = true
		}
	}
	return len(seen)
}

func checkThresholds(ir *model.CoverageIR, minLines, minFuncs, minBranches float64) error {
	if minLines <= 0 && minFuncs <= 0 && minBranches <= 0 {
		return nil
	}
	sum := ir.Summarize("", "", model.EnvAll)
	if minLines > 0 && sum.Lines.Pct < minLines {
		return fmt.Errorf("line coverage %.2f%% is below threshold %.2f%%", sum.Lines.Pct, minLines)
	}
	if minFuncs > 0 && sum.Functions.Pct < minFuncs {
		return fmt.Errorf("function coverage %.2f%% is below threshold %.2f%%", sum.Functions.Pct, minFuncs)
	}
	if minBranches > 0 && sum.Branches.Pct < minBranches {
		return fmt.Errorf("branch coverage %.2f%% is below threshold %.2f%%", sum.Branches.Pct, minBranches)
	}
	return nil
}

// splitGlobList splits a comma-separated list of globs while ignoring commas inside {...} brace groups.
func splitGlobList(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var out []string
	depth := 0
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				if part := strings.TrimSpace(s[start:i]); part != "" {
					out = append(out, part)
				}
				start = i + 1
			}
		}
	}
	if part := strings.TrimSpace(s[start:]); part != "" {
		out = append(out, part)
	}
	return out
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
