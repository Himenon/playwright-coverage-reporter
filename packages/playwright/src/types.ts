export type ReportFormat = 'html' | 'markdown' | 'json' | 'lcov' | 'cobertura';

/**
 * Strategy for resolving browser script source text and SourceMap URLs:
 * - `'debugger'` (default): enables CDP `Debugger.enable` and calls `Debugger.getScriptSource`
 *   (supports inline scripts and dynamic code, higher V8 runtime overhead).
 * - `'fetch'`: skips `Debugger.enable` (`Profiler`-only) and fetches `http(s)://` script URLs
 *   from `Profiler.takePreciseCoverage` once per unique URL in Node.js.
 * - `'disk'`: skips both `Debugger.enable` and HTTP script fetching (`Profiler`-only),
 *   relying on `server.buildDir` / `staticDirs` local disk `.js` + `.map` resolution in `pwcov`.
 */
export type ScriptSourceMode = 'debugger' | 'fetch' | 'disk';

export interface BrowserCoverageOptions {
  /**
   * Block-level (`true`, default: statement/branch granularity) vs function-level
   * (`false`: lower V8 execution overhead, function-granularity counts).
   * Forwarded to CDP `Profiler.startPreciseCoverage({ callCount: true, detailed })`.
   */
  detailed?: boolean;
  /**
   * How browser script sources and `sourceMappingURL` are obtained (default: `'debugger'`).
   * Set to `'fetch'` or `'disk'` to avoid `Debugger.enable` overhead on large DOM/JS pages.
   */
  sourceMode?: ScriptSourceMode;
}

export interface ServerCoverageOptions {
  /** Node.js --inspect CDP endpoint (default: 127.0.0.1) */
  cdp?: {
    host?: string;
    port: number;
  };
  /** NODE_V8_COVERAGE output directory for child worker processes (PID-deduped) */
  v8CoverageDir?: string;
  /** Next.js build output directory (e.g. apps/web/.next) for local .map lookup */
  buildDir?: string;
  /** Label used when attributing server coverage */
  projectLabel?: string;
}

/**
 * Per-test recording options (`perTest`). Recording which test case executed which function,
 * opened which screen and called which API is the input of `pwcov db build` (the coverage map).
 */
export interface PerTestOptions {
  /**
   * Screen route patterns such as `"/items/[id]"`. Visited URLs are replaced by the matching
   * pattern so IDs in paths are never stored. Next.js `app/` and `pages/` routes are detected
   * automatically; URLs without a matching pattern fall back to replacing ID-like segments by `[id]`.
   */
  routes?: string[];
  /** API path patterns such as `"/api/items/[id]"` (same matching rules as `routes`). */
  apiRoutes?: string[];
  /**
   * Origins whose navigations and fetch/XHR requests are recorded, in addition to the project's
   * `use.baseURL` origin (e.g. `["http://localhost:4000"]` for an API server on another port).
   * When neither `use.baseURL` nor `origins` is set, every http(s) origin is recorded.
   */
  origins?: string[];
  /**
   * `pwcov` prints a warning with likely causes when the share of executed test cases that
   * have a browser coverage record is below this ratio (default: `0.5`). Set `0` to turn the
   * warning off, e.g. for a suite made mostly of test cases that open no `Page`.
   */
  minMeasuredRatio?: number;
}

export interface CoverageReporterOptions {
  /** Monorepo or workspace root directory (default: process.cwd()) */
  rootDir?: string;
  /** Relative path to the web app root inside a monorepo (e.g. "apps/web") */
  appRoot?: string;
  /** Glob patterns of source files to include in Canonical Source Grid (0% untouched files) */
  include?: string[];
  /** Glob patterns of source files to exclude */
  exclude?: string[];
  /** Whether to apply default test/story file excludes (*.test.*, *.spec.*, *.stories.*) even when `exclude` is provided (default: true) */
  useDefaultExcludes?: boolean;
  /** Map URL path prefixes to local disk directories for external .map lookup (e.g. { "/assets/": "dist/assets" }) */
  staticDirs?: Record<string, string>;
  /** Browser-side (CSR) CDP V8 coverage tuning options (`sourceMode`, `detailed`) */
  browser?: BrowserCoverageOptions;
  /** Next.js / Node.js server-side (SSR/ISR/API) coverage options (single server or multiple servers) */
  server?: ServerCoverageOptions | ServerCoverageOptions[];
  /** Output directory for final reports (default: "./coverage") */
  outputDir?: string;
  /** Temporary directory for shard JSONL streams and .cov.gz artifacts (default: "./.pwcov") */
  tempDir?: string;
  /** Enabled output formats */
  reports?: ReportFormat[];
  /** Append Markdown summary to $GITHUB_STEP_SUMMARY when running in GitHub Actions */
  githubSummary?: boolean;
  /** Fail with non-zero exit code if zero coverage scripts/hits were recorded */
  failOnEmpty?: boolean;
  /** Print verbose diagnostic details during finalize */
  verbose?: boolean;
  /** Minimum line coverage percentage threshold (0 = disabled, ignored during sharded runs) */
  thresholdLines?: number;
  /** Minimum function coverage percentage threshold (0 = disabled, ignored during sharded runs) */
  thresholdFunctions?: number;
  /** Minimum branch coverage percentage threshold (0 = disabled, ignored during sharded runs) */
  thresholdBranches?: number;
  /** Explicit path to the pwcov Go binary */
  binaryPath?: string;
  /**
   * Record per-test data (test case × executed function, opened screens, called APIs, test results)
   * into the `.cov.gz` artifact for `pwcov db build`. Disabled by default: when disabled, the
   * artifact and the reports are identical to a run without this option.
   */
  perTest?: boolean | PerTestOptions;
}

export interface V8Range {
  startOffset: number;
  endOffset: number;
  count: number;
}

export interface V8Function {
  functionName: string;
  ranges: V8Range[];
  isBlockCoverage?: boolean;
}

export interface V8ScriptCoverage {
  scriptId: string;
  url: string;
  functions: V8Function[];
  source?: string;
  sourceHash?: string;
  sourceMapUrl?: string;
  sourceMapRaw?: string;
}

/** Identity of the test case that produced a stream record (only written when `perTest` is enabled). */
export interface StreamTest {
  /** Spec file path relative to the Playwright config `rootDir` (POSIX separators). */
  file: string;
  line?: number;
  column?: number;
  /** `describe` titles followed by the test title. */
  titlePath: string[];
  tags?: string[];
  annotations?: Array<{ type: string; description?: string }>;
}

/** Number of main-frame navigations to one URL path (query string and fragment removed). */
export interface StreamNavigation {
  path: string;
  count: number;
}

/** Number of fetch/XHR requests to one method + URL path (query string and fragment removed). */
export interface StreamRequest {
  method: string;
  path: string;
  count: number;
}

export interface StreamRecord {
  playwrightProject: string;
  env: 'csr' | 'ssr';
  scripts: V8ScriptCoverage[];
  test?: StreamTest;
  navigations?: StreamNavigation[];
  requests?: StreamRequest[];
}

/** One line of the test result JSONL file written by the reporter when `perTest` is enabled. */
export interface TestResultRecord extends StreamTest {
  project: string;
  status: 'passed' | 'failed' | 'flaky' | 'skipped';
  durationMs: number;
  retries: number;
}
