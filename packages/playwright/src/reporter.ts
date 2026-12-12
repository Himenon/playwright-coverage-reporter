import { spawn, type ChildProcess } from 'node:child_process';
import { mkdirSync, rmSync } from 'node:fs';
import { join, resolve } from 'node:path';
import type { FullConfig, FullResult, Reporter } from '@playwright/test/reporter';
import { buildFinalizeArgs, invokePwcov, resolveBinaryPath } from './binary.js';
import type { CoverageReporterOptions } from './types.js';

/**
 * Thin Playwright Reporter that coordinates shard-aware CSR/SSR finalization
 * by delegating all heavy V8 merging, SourceMap decoding, and reporting to the Go `pwcov` engine.
 */
export class CoverageReporter implements Reporter {
  private readonly options: CoverageReporterOptions;
  private shard: { current: number; total: number } | null = null;
  private csrStreamPath = '';
  private ssrStreamPath = '';
  private skipPidFilePath = '';
  private cdpCollector: ChildProcess | null = null;

  constructor(options: CoverageReporterOptions = {}) {
    this.options = options;
  }

  onBegin(config: FullConfig): void {
    this.shard = config.shard ?? null;
    const tempDir = resolve(process.cwd(), this.options.tempDir ?? '.pwcov');
    mkdirSync(tempDir, { recursive: true });

    const shardTag = this.shard ? `shard-${this.shard.current}-of-${this.shard.total}` : 'local';
    this.csrStreamPath = join(tempDir, `csr-${shardTag}.jsonl`);
    rmSync(this.csrStreamPath, { force: true });
    rmSync(join(tempDir, '.source-markers'), { recursive: true, force: true });
    rmSync(join(tempDir, '.map-markers'), { recursive: true, force: true });
    process.env.PWCOV_CSR_STREAM = this.csrStreamPath;

    // If server.cdp is configured, spawn `pwcov collect-cdp` in the background so it
    // calls Profiler.startPreciseCoverage at test start and holds the session until onEnd.
    if (this.options.server?.cdp?.port) {
      this.ssrStreamPath = join(tempDir, `ssr-cdp-${shardTag}.jsonl`);
      this.skipPidFilePath = join(tempDir, `ssr-cdp-${shardTag}.pid`);
      rmSync(this.ssrStreamPath, { force: true });
      rmSync(this.skipPidFilePath, { force: true });

      const binary = resolveBinaryPath(this.options.binaryPath);
      const collectArgs = [
        'collect-cdp',
        '--cdp-host',
        this.options.server.cdp.host ?? '127.0.0.1',
        '--cdp-port',
        String(this.options.server.cdp.port),
        '--out',
        this.ssrStreamPath,
        '--pid-file',
        this.skipPidFilePath,
      ];
      if (this.options.server.projectLabel) {
        collectArgs.push('--ssr-project', this.options.server.projectLabel);
      }

      this.cdpCollector = spawn(binary, collectArgs, {
        stdio: ['pipe', 'ignore', 'inherit'],
      });
    }
  }

  async onEnd(_result: FullResult): Promise<void> {
    if (this.cdpCollector) {
      await stopCdpCollector(this.cdpCollector);
      this.cdpCollector = null;
    }

    const tempDir = resolve(process.cwd(), this.options.tempDir ?? '.pwcov');
    const shardOutPath =
      this.shard && this.shard.total > 1
        ? join(tempDir, 'shards', `shard-${this.shard.current}-of-${this.shard.total}.cov.gz`)
        : undefined;

    const binary = resolveBinaryPath(this.options.binaryPath);
    const args = buildFinalizeArgs({
      options: this.options,
      csrStreamPath: this.csrStreamPath,
      ssrStreamPath: this.ssrStreamPath || undefined,
      skipPidFilePath: this.skipPidFilePath || undefined,
      shard: this.shard,
      shardOutPath,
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
