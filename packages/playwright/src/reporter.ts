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
    process.env.PWCOV_CSR_STREAM = this.csrStreamPath;
  }

  onEnd(_result: FullResult): void {
    const tempDir = resolve(process.cwd(), this.options.tempDir ?? '.pwcov');
    const shardOutPath =
      this.shard && this.shard.total > 1
        ? join(tempDir, 'shards', `shard-${this.shard.current}-of-${this.shard.total}.cov.gz`)
        : undefined;

    const binary = resolveBinaryPath(this.options.binaryPath);
    const args = buildFinalizeArgs({
      options: this.options,
      csrStreamPath: this.csrStreamPath,
      shard: this.shard,
      shardOutPath,
    });

    invokePwcov(binary, args);
  }
}

/**
 * Helper for playwright.config.ts `reporter` array.
 */
export function withCoverageReporter(
  options: CoverageReporterOptions = {},
): [string, CoverageReporterOptions] {
  return ['@himenon/browser-e2e-coverage-reporter', options];
}

export default CoverageReporter;
