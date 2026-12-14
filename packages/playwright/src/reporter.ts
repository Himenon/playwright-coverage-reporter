import { spawn, type ChildProcess } from 'node:child_process';
import { mkdirSync, readdirSync, rmSync, writeFileSync } from 'node:fs';
import { join, relative, resolve } from 'node:path';
import type {
  FullConfig,
  FullResult,
  Reporter,
  TestCase,
  TestResult,
} from '@playwright/test/reporter';
import {
  buildFinalizeArgs,
  invokePwcov,
  normalizeServerOptions,
  resolveBinaryPath,
  resolvePerTestOptions,
} from './binary.js';
import type { CoverageReporterOptions, TestResultRecord } from './types.js';

/**
 * Converts a finished Playwright test case into one line of the test result JSONL file.
 * `outcome` is the result after all retries (`test.outcome()`), `lastResult` the final attempt.
 */
export function toTestResultRecord(
  test: TestCase,
  lastResult: TestResult,
  rootDir: string,
): TestResultRecord {
  const statusByOutcome: Record<ReturnType<TestCase['outcome']>, TestResultRecord['status']> = {
    expected: lastResult.status === 'skipped' ? 'skipped' : 'passed',
    unexpected: 'failed',
    flaky: 'flaky',
    skipped: 'skipped',
  };
  // `test.titlePath()` is ['', <project name>, <file>, ...describe titles, <test title>].
  const titlePath = test.titlePath().slice(3);
  const record: TestResultRecord = {
    file: relative(rootDir, test.location.file).replaceAll('\\', '/'),
    line: test.location.line,
    column: test.location.column,
    titlePath,
    project: test.parent.project()?.name ?? '',
    status: statusByOutcome[test.outcome()],
    durationMs: Math.round(lastResult.duration),
    retries: lastResult.retry,
  };
  if (test.tags.length > 0) {
    record.tags = [...test.tags];
  }
  if (test.annotations.length > 0) {
    record.annotations = test.annotations.map(
      (a: { type: string; description?: string }): { type: string; description?: string } => ({
        type: a.type,
        description: a.description,
      }),
    );
  }
  return record;
}

/**
 * Thin Playwright Reporter that coordinates shard-aware CSR/SSR finalization
 * by delegating all heavy V8 merging, SourceMap decoding, and reporting to the Go `pwcov` engine.
 */
export class CoverageReporter implements Reporter {
  private readonly options: CoverageReporterOptions;
  private shard: { current: number; total: number } | null = null;
  private csrStreamPath = '';
  private ssrStreamPaths: string[] = [];
  private skipPidFilePaths: string[] = [];
  private cdpCollectors: ChildProcess[] = [];
  private executedTests = 0;
  private testsRootDir = '';
  private testResultsPath = '';
  private readonly finishedTests = new Map<string, { test: TestCase; result: TestResult }>();

  constructor(options: CoverageReporterOptions = {}) {
    this.options = options;
  }

  onBegin(config: FullConfig): void {
    this.shard = config.shard ?? null;
    this.executedTests = 0;
    this.ssrStreamPaths = [];
    this.skipPidFilePaths = [];
    this.cdpCollectors = [];

    const tempDir = resolve(process.cwd(), this.options.tempDir ?? '.pwcov');
    mkdirSync(tempDir, { recursive: true });

    const shardTag = this.shard ? `shard-${this.shard.current}-of-${this.shard.total}` : 'local';
    // Use per-worker continuous gzip streams (`csr-<tag>.worker-<pid>.jsonl.gz`) so repeated
    // script URLs and function offsets compress across records without cross-worker contention.
    this.csrStreamPath = join(tempDir, `csr-${shardTag}.jsonl.gz`);
    rmSync(this.csrStreamPath, { force: true });
    const workerPrefix = `csr-${shardTag}.worker-`;
    for (const entry of readdirSync(tempDir)) {
      if (entry.startsWith(workerPrefix)) {
        rmSync(join(tempDir, entry), { force: true });
      }
    }
    rmSync(join(tempDir, '.source-markers'), { recursive: true, force: true });
    rmSync(join(tempDir, '.map-markers'), { recursive: true, force: true });
    process.env.PWCOV_CSR_STREAM = this.csrStreamPath;
    process.env.PWCOV_CSR_PER_WORKER_BASE = this.csrStreamPath;

    // Per-test recording is opt-in: the fixture only attaches test identity, navigations and
    // requests to stream records when PWCOV_PER_TEST=1.
    this.testsRootDir = config.rootDir;
    this.finishedTests.clear();
    this.testResultsPath = join(tempDir, `tests-${shardTag}.jsonl`);
    rmSync(this.testResultsPath, { force: true });
    const perTest = resolvePerTestOptions(this.options.perTest);
    if (perTest) {
      process.env.PWCOV_PER_TEST = '1';
      process.env.PWCOV_PER_TEST_ORIGINS = (perTest.origins ?? []).join(',');
    } else {
      delete process.env.PWCOV_PER_TEST;
      delete process.env.PWCOV_PER_TEST_ORIGINS;
    }

    if (this.options.browser?.detailed !== undefined) {
      process.env.PWCOV_BROWSER_DETAILED = String(this.options.browser.detailed);
    } else {
      delete process.env.PWCOV_BROWSER_DETAILED;
    }
    if (this.options.browser?.sourceMode) {
      process.env.PWCOV_BROWSER_SOURCE_MODE = this.options.browser.sourceMode;
    } else {
      delete process.env.PWCOV_BROWSER_SOURCE_MODE;
    }

    // If server.cdp is configured on one or more servers, spawn `pwcov collect-cdp` in the
    // background so it calls Profiler.startPreciseCoverage at test start and holds until onEnd.
    const servers = normalizeServerOptions(this.options.server);
    const binary = resolveBinaryPath(this.options.binaryPath);
    servers.forEach((srv, idx) => {
      if (!srv.cdp?.port) {
        return;
      }
      const suffix = servers.length > 1 ? `-${idx}` : '';
      const ssrStreamPath = join(tempDir, `ssr-cdp-${shardTag}${suffix}.jsonl`);
      const skipPidFilePath = join(tempDir, `ssr-cdp-${shardTag}${suffix}.pid`);
      rmSync(ssrStreamPath, { force: true });
      rmSync(skipPidFilePath, { force: true });
      this.ssrStreamPaths.push(ssrStreamPath);
      this.skipPidFilePaths.push(skipPidFilePath);

      const collectArgs = [
        'collect-cdp',
        '--cdp-host',
        srv.cdp.host ?? '127.0.0.1',
        '--cdp-port',
        String(srv.cdp.port),
        '--out',
        ssrStreamPath,
        '--pid-file',
        skipPidFilePath,
      ];
      if (srv.projectLabel) {
        collectArgs.push('--ssr-project', srv.projectLabel);
      }

      this.cdpCollectors.push(
        spawn(binary, collectArgs, {
          stdio: ['pipe', 'ignore', 'inherit'],
        }),
      );
    });
  }

  onTestBegin(): void {
    this.executedTests++;
  }

  onTestEnd(test: TestCase, result: TestResult): void {
    if (!resolvePerTestOptions(this.options.perTest)) {
      return;
    }
    // Called once per attempt: the last attempt of each test case wins.
    this.finishedTests.set(test.id, { test, result });
  }

  async onEnd(_result: FullResult): Promise<void> {
    if (this.cdpCollectors.length > 0) {
      await Promise.all(this.cdpCollectors.map((proc) => stopCdpCollector(proc)));
      this.cdpCollectors = [];
    }

    // Skip finalization when zero tests were actually executed (e.g. `playwright test --list`).
    if (this.executedTests === 0) {
      return;
    }

    const tempDir = resolve(process.cwd(), this.options.tempDir ?? '.pwcov');
    const perTest = resolvePerTestOptions(this.options.perTest);
    const shardedOutPath =
      this.shard && this.shard.total > 1
        ? join(tempDir, 'shards', `shard-${this.shard.current}-of-${this.shard.total}.cov.gz`)
        : undefined;
    // A non-sharded run with per-test recording also writes a .cov.gz for `pwcov db build`.
    const shardOutPath =
      shardedOutPath ?? (perTest ? join(tempDir, 'shards', 'local.cov.gz') : undefined);

    if (perTest) {
      const lines = [...this.finishedTests.values()].map(
        ({ test, result }: { test: TestCase; result: TestResult }): string =>
          JSON.stringify(toTestResultRecord(test, result, this.testsRootDir)),
      );
      mkdirSync(tempDir, { recursive: true });
      writeFileSync(this.testResultsPath, lines.length > 0 ? `${lines.join('\n')}\n` : '', 'utf8');
    }

    const binary = resolveBinaryPath(this.options.binaryPath);
    const args = buildFinalizeArgs({
      options: this.options,
      csrStreamPath: this.csrStreamPath,
      ssrStreamPaths: this.ssrStreamPaths.length > 0 ? this.ssrStreamPaths : undefined,
      skipPidFilePaths: this.skipPidFilePaths.length > 0 ? this.skipPidFilePaths : undefined,
      shard: this.shard,
      shardOutPath,
      testResultsPath: perTest ? this.testResultsPath : undefined,
      testsRootDir: perTest ? this.testsRootDir : undefined,
    });

    invokePwcov(binary, args);
  }
}

function stopCdpCollector(proc: ChildProcess): Promise<void> {
  return new Promise((resolveDone) => {
    if (proc.exitCode !== null || proc.killed) {
      resolveDone();
      return;
    }
    const timer = setTimeout(() => {
      proc.kill('SIGKILL');
      resolveDone();
    }, 10_000);

    proc.once('exit', () => {
      clearTimeout(timer);
      resolveDone();
    });

    // Closing stdin triggers clean TakePreciseCoverage flush in `pwcov collect-cdp`.
    if (proc.stdin && !proc.stdin.destroyed) {
      proc.stdin.end();
    } else {
      proc.kill('SIGTERM');
    }
  });
}

/**
 * Helper for playwright.config.ts `reporter` array.
 */
export function withCoverageReporter(
  options: CoverageReporterOptions = {},
): [string, CoverageReporterOptions] {
  return ['@himenon/playwright-coverage-reporter', options];
}

export default CoverageReporter;
