package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/astgrid"
	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/cdp"
	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/merger"
	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/model"
	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/report"
	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/shard"
	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/sourcemap"
	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/v8ingest"
	"github.com/Himenon/browser-e2e-coverage-reporter/packages/pwcov/internal/workspace"
)

// version is overridden at release build time via -ldflags "-X main.version=...".
var version = "0.1.0"

func main() {
	if err := run(os.Args[1:]); err != nil {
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
	case "merge":
		return runMerge(args[1:])
	case "help", "--help", "-h":
		printUsage()
		return nil
	default:
		return fmt.Errorf("unknown subcommand %q (expected: finalize, merge, version)", args[0])
	}
}

func printUsage() {
	fmt.Println(`pwcov - High-speed Playwright E2E Coverage Reporter (Go Core Engine)

Usage:
  pwcov finalize [flags]   Ingest CSR/SSR V8 coverage, resolve SourceMaps, and emit shard IR or reports
  pwcov merge    [flags]   Merge multiple .cov.gz shard IRs and generate reports (no .next required)
  pwcov version            Print CLI version`)
}

func runFinalize(args []string) error {
	fs := flag.NewFlagSet("finalize", flag.ContinueOnError)
	rootDir := fs.String("root", ".", "Monorepo or workspace root directory")
	appRoot := fs.String("app-root", "", "Relative path to the Next.js/web app root (e.g. apps/web)")
	buildDir := fs.String("build-dir", "", "Path to build output directory (e.g. apps/web/.next)")
	include := fs.String("include", "", "Comma-separated include globs (POSIX)")
	exclude := fs.String("exclude", "", "Comma-separated exclude globs (POSIX)")
	csrStream := fs.String("csr-stream", "", "Path to JSONL CSR coverage stream file")
	v8Dir := fs.String("v8-dir", "", "Path to NODE_V8_COVERAGE directory for server workers")
	cdpHost := fs.String("cdp-host", "127.0.0.1", "Node.js --inspect CDP host")
	cdpPort := fs.Int("cdp-port", 0, "Node.js --inspect CDP port (0 to disable)")
	ssrProject := fs.String("ssr-project", "[Server (SSR/ISR)]", "Playwright project label for server-side coverage")
	shardIndex := fs.Int("shard-index", 0, "Playwright shard index (1-based)")
	shardTotal := fs.Int("shard-total", 0, "Playwright total shards")
	shardOut := fs.String("shard-out", "", "Output path for compressed shard IR (.cov.gz)")
	outputDir := fs.String("output-dir", "", "Output directory for reports (optional if --shard-out is used)")
	reportsFlag := fs.String("reports", "html,markdown,json,lcov,cobertura", "Comma-separated report formats")
	githubSummary := fs.Bool("github-summary", false, "Append Markdown summary to $GITHUB_STEP_SUMMARY")
	thresholdLines := fs.Float64("threshold-lines", 0, "Minimum required overall line coverage percentage")
	if err := fs.Parse(args); err != nil {
		return err
	}

	absRoot, err := filepath.Abs(*rootDir)
	if err != nil {
		return err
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

	// Build Canonical Source Grid including all untouched 0% files.
	scanned, err := astgrid.ScanWorkspace(absRoot, res, astgrid.ScanOptions{
		Include: splitGlobList(*include),
		Exclude: splitGlobList(*exclude),
	})
	if err != nil {
		return err
	}
	for k, v := range scanned {
		ir.Files[k] = v
	}

	cm := merger.NewChunkMerger()

	// 1. Ingest CSR V8 coverage JSONL stream from Playwright fixtures.
	if *csrStream != "" {
		if _, err := v8ingest.IngestStreamFile(*csrStream, cm); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("ingest csr stream: %w", err)
		}
	}

	// 2. Collect SSR/ISR coverage via CDP (--inspect) if configured.
	skipPIDs := make(map[int]bool)
	if *cdpPort > 0 {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		client, err := cdp.Connect(ctx, *cdpHost, *cdpPort)
		if err == nil {
			if pid, pidErr := client.GetProcessPID(ctx); pidErr == nil && pid > 0 {
				skipPIDs[pid] = true
			}
			if scripts, covErr := client.TakePreciseCoverage(ctx); covErr == nil {
				for _, sc := range scripts {
					cm.AddScript(*ssrProject, model.EnvSSR, sc)
				}
			}
			_ = client.Close()
		}
		cancel()
	}

	// 3. Complement with NODE_V8_COVERAGE directory (with PID deduplication).
	if *v8Dir != "" {
		if _, _, err := v8ingest.IngestNodeV8Dir(*v8Dir, *ssrProject, skipPIDs, cm); err != nil {
			return fmt.Errorf("ingest NODE_V8_COVERAGE: %w", err)
		}
	}

	// 4. Resolve SourceMaps ONCE per unique chunk (O(N_chunks)) in parallel.
	sourcemap.ProjectChunks(cm.Finalize(), ir, res, sourcemap.ProjectOptions{
		MonorepoRoot: absRoot,
		AppRoot:      *appRoot,
		BuildDir:     *buildDir,
	})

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

	return checkThresholds(ir, *thresholdLines, 0, 0)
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
		res, err := workspace.Discover(absRoot, nil)
		if err == nil {
			if len(merged.WorkspaceProjects) == 0 {
				merged.WorkspaceProjects = res.Projects
			}
			scanned, scanErr := astgrid.ScanWorkspace(absRoot, res, astgrid.ScanOptions{
				Include: splitGlobList(*include),
				Exclude: splitGlobList(*exclude),
			})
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

	return checkThresholds(merged, *thresholdLines, *thresholdFuncs, *thresholdBranches)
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
