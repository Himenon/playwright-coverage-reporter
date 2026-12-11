export type ReportFormat = 'html' | 'markdown' | 'json' | 'lcov' | 'cobertura';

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
  /** Next.js / Node.js server-side (SSR/ISR) coverage options */
  server?: ServerCoverageOptions;
  /** Output directory for final reports (default: "./coverage") */
  outputDir?: string;
  /** Temporary directory for shard JSONL streams and .cov.gz artifacts (default: "./.pwcov") */
  tempDir?: string;
  /** Enabled output formats */
  reports?: ReportFormat[];
  /** Append Markdown summary to $GITHUB_STEP_SUMMARY when running in GitHub Actions */
  githubSummary?: boolean;
  /** Minimum line coverage percentage threshold (0 = disabled) */
  thresholdLines?: number;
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
}

export interface StreamRecord {
  playwrightProject: string;
  env: 'csr' | 'ssr';
  scripts: V8ScriptCoverage[];
}
