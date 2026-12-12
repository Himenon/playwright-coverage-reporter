import { spawnSync } from 'node:child_process';
import { existsSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import type { CoverageReporterOptions } from './types.js';

export const PACKAGE_SCOPE = '@himenon';
export const PACKAGE_BASE_NAME = 'playwright-coverage-reporter';

const require = createRequire(import.meta.url);
const currentDir = dirname(fileURLToPath(import.meta.url));

/**
 * Returns the platform-specific npm optionalDependency package name for the given os/arch.
 */
export function getPlatformPackageName(
  platform: NodeJS.Platform = process.platform,
  arch: string = process.arch,
): string | null {
  const supportedPlatforms: Record<string, string[]> = {
    darwin: ['arm64', 'x64'],
    linux: ['arm64', 'x64'],
    win32: ['arm64', 'x64'],
  };
  const archs = supportedPlatforms[platform];
  if (!archs || !archs.includes(arch)) {
    return null;
  }
  return `${PACKAGE_SCOPE}/${PACKAGE_BASE_NAME}-${platform}-${arch}`;
}

export function resolveBinaryPath(explicit?: string): string {
  if (explicit && existsSync(explicit)) {
    return explicit;
  }
  if (process.env.PWCOV_BIN && existsSync(process.env.PWCOV_BIN)) {
    return process.env.PWCOV_BIN;
  }

  const binName = process.platform === 'win32' ? 'pwcov.exe' : 'pwcov';

  // Resolve prebuilt Go binary from installed platform optionalDependency package.
  const platformPkg = getPlatformPackageName();
  if (platformPkg) {
    try {
      const pkgJsonPath = require.resolve(`${platformPkg}/package.json`);
      const pkgBinPath = join(dirname(pkgJsonPath), 'bin', binName);
      if (existsSync(pkgBinPath)) {
        return pkgBinPath;
      }
    } catch {
      // Fall through to local / PATH lookup when optionalDependency is not installed.
    }
  }

  const localBin = resolve(process.cwd(), 'bin', binName);
  if (existsSync(localBin)) {
    return localBin;
  }
  // Fallback for monorepo development when invoked from an example/workspace subdirectory.
  const monorepoBin = resolve(currentDir, '..', '..', '..', 'bin', binName);
  if (existsSync(monorepoBin)) {
    return monorepoBin;
  }
  return binName;
}

export interface FinalizeArgsInput {
  options: CoverageReporterOptions;
  csrStreamPath: string;
  ssrStreamPath?: string;
  ssrStreamPaths?: string[];
  skipPidFilePath?: string;
  skipPidFilePaths?: string[];
  shard?: { current: number; total: number } | null;
  shardOutPath?: string;
}

export function normalizeServerOptions(
  server: CoverageReporterOptions['server'],
): Array<NonNullable<Exclude<CoverageReporterOptions['server'], unknown[]>>> {
  if (!server) {
    return [];
  }
  return Array.isArray(server) ? server : [server];
}

export function buildFinalizeArgs(input: FinalizeArgsInput): string[] {
  const {
    options,
    csrStreamPath,
    ssrStreamPath,
    ssrStreamPaths,
    skipPidFilePath,
    skipPidFilePaths,
    shard,
    shardOutPath,
  } = input;
  const args: string[] = ['finalize'];
  const servers = normalizeServerOptions(options.server);

  args.push('--root', options.rootDir ?? process.cwd());
  if (options.appRoot) {
    args.push('--app-root', options.appRoot);
  }
  for (const srv of servers) {
    if (srv.buildDir) {
      args.push('--build-dir', srv.buildDir);
    }
  }
  if (options.include && options.include.length > 0) {
    args.push('--include', options.include.join(','));
  }
  if (options.exclude && options.exclude.length > 0) {
    args.push('--exclude', options.exclude.join(','));
  }
  if (options.useDefaultExcludes === false) {
    args.push('--no-default-excludes');
  }
  if (options.staticDirs) {
    for (const [urlPrefix, diskDir] of Object.entries(options.staticDirs)) {
      args.push('--static-dir', `${urlPrefix}=${diskDir}`);
    }
  }
  if (csrStreamPath) {
    args.push('--csr-stream', csrStreamPath);
  }
  const allSsrStreams = [...(ssrStreamPath ? [ssrStreamPath] : []), ...(ssrStreamPaths ?? [])];
  for (const p of allSsrStreams) {
    if (p) {
      args.push('--ssr-stream', p);
    }
  }
  const allSkipPidFiles = [
    ...(skipPidFilePath ? [skipPidFilePath] : []),
    ...(skipPidFilePaths ?? []),
  ];
  for (const p of allSkipPidFiles) {
    if (p) {
      args.push('--skip-pid-file', p);
    }
  }
  for (const srv of servers) {
    if (srv.v8CoverageDir) {
      const value =
        servers.length > 1 && srv.projectLabel
          ? `${srv.projectLabel}=${srv.v8CoverageDir}`
          : srv.v8CoverageDir;
      args.push('--v8-dir', value);
    }
  }
  if (allSsrStreams.length === 0 && servers.length === 1 && servers[0]?.cdp?.port) {
    args.push('--cdp-host', servers[0].cdp.host ?? '127.0.0.1');
    args.push('--cdp-port', String(servers[0].cdp.port));
  }
  if (servers.length === 1 && servers[0]?.projectLabel) {
    args.push('--ssr-project', servers[0].projectLabel);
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
    if (options.thresholdLines && options.thresholdLines > 0) {
      args.push('--threshold-lines', String(options.thresholdLines));
    }
    if (options.thresholdFunctions && options.thresholdFunctions > 0) {
      args.push('--threshold-functions', String(options.thresholdFunctions));
    }
    if (options.thresholdBranches && options.thresholdBranches > 0) {
      args.push('--threshold-branches', String(options.thresholdBranches));
    }
  }
  if (options.failOnEmpty) {
    args.push('--fail-on-empty');
  }
  if (options.verbose) {
    args.push('--verbose');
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
