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

export interface StreamRecord {
  playwrightProject: string;
  env: 'csr' | 'ssr';
  scripts: V8ScriptCoverage[];
}
