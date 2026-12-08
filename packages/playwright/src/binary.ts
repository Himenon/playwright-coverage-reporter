import { spawnSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import { resolve } from 'node:path';
import type { CoverageReporterOptions } from './types.js';

export function resolveBinaryPath(explicit?: string): string {
  if (explicit && existsSync(explicit)) {
    return explicit;
  }
  if (process.env.PWCOV_BIN && existsSync(process.env.PWCOV_BIN)) {
    return process.env.PWCOV_BIN;
  }
  const localBin = resolve(process.cwd(), 'bin', process.platform === 'win32' ? 'pwcov.exe' : 'pwcov');
  if (existsSync(localBin)) {
    return localBin;
  }
  return process.platform === 'win32' ? 'pwcov.exe' : 'pwcov';
}

export interface FinalizeArgsInput {
  options: CoverageReporterOptions;
  csrStreamPath: string;
  shard?: { current: number; total: number } | null;
  shardOutPath?: string;
}

export function buildFinalizeArgs(input: FinalizeArgsInput): string[] {
  const { options, csrStreamPath, shard, shardOutPath } = input;
  const args: string[] = ['finalize'];

  args.push('--root', options.rootDir ?? process.cwd());
  if (options.appRoot) {
    args.push('--app-root', options.appRoot);
  }
  if (options.server?.buildDir) {
    args.push('--build-dir', options.server.buildDir);
  }
  if (options.include && options.include.length > 0) {
    args.push('--include', options.include.join(','));
  }
  if (options.exclude && options.exclude.length > 0) {
    args.push('--exclude', options.exclude.join(','));
  }
  if (csrStreamPath) {
    args.push('--csr-stream', csrStreamPath);
  }
  if (options.server?.v8CoverageDir) {
    args.push('--v8-dir', options.server.v8CoverageDir);
  }
  if (options.server?.cdp?.port) {
    args.push('--cdp-host', options.server.cdp.host ?? '127.0.0.1');
    args.push('--cdp-port', String(options.server.cdp.port));
  }
  if (options.server?.projectLabel) {
    args.push('--ssr-project', options.server.projectLabel);
  }
  if (shard && shard.total > 1) {
    args.push('--shard-index', String(shard.current));
    args.push('--shard-total', String(shard.total));
    if (shardOutPath) {
      args.push('--shard-out', shardOutPath);
    }
  } else {
    args.push('--output-dir', options.outputDir ?? './coverage');
    if (options.reports && options.reports.length > 0) {
      args.push('--reports', options.reports.join(','));
    }
    if (options.githubSummary) {
      args.push('--github-summary');
    }
  }
  if (options.thresholdLines && options.thresholdLines > 0) {
    args.push('--threshold-lines', String(options.thresholdLines));
  }
  return args;
}

export function invokePwcov(binaryPath: string, args: string[]): void {
  const result = spawnSync(binaryPath, args, {
    stdio: 'inherit',
  });
  if (result.error) {
    throw new Error(`Failed to execute pwcov binary (${binaryPath}): ${result.error.message}`);
  }
  if (result.status !== 0) {
    throw new Error(`pwcov exited with status ${result.status}`);
  }
}
