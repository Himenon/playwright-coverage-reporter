import assert from 'node:assert/strict';
import test from 'node:test';
import {
  buildFinalizeArgs,
  CoverageReporter,
  coverageFixture,
  getPlatformPackageName,
  startContextCoverage,
  startCoverage,
  stopCoverage,
  withCoverageReporter,
} from '../dist/index.js';

await test('withCoverageReporter returns @himenon Playwright reporter tuple', () => {
  const opts = {
    rootDir: '../..',
    appRoot: 'apps/web',
    outputDir: './coverage',
  };
  const tuple = withCoverageReporter(opts);
  assert.deepEqual(tuple, ['@himenon/playwright-coverage-reporter', opts]);
});

await test('getPlatformPackageName maps supported os/arch pairs to @himenon packages', () => {
  assert.equal(
    getPlatformPackageName('darwin', 'arm64'),
    '@himenon/playwright-coverage-reporter-darwin-arm64',
  );
  assert.equal(
    getPlatformPackageName('darwin', 'x64'),
    '@himenon/playwright-coverage-reporter-darwin-x64',
  );
  assert.equal(
    getPlatformPackageName('linux', 'x64'),
    '@himenon/playwright-coverage-reporter-linux-x64',
  );
  assert.equal(
    getPlatformPackageName('linux', 'arm64'),
    '@himenon/playwright-coverage-reporter-linux-arm64',
  );
  assert.equal(
    getPlatformPackageName('win32', 'x64'),
    '@himenon/playwright-coverage-reporter-win32-x64',
  );
  assert.equal(
    getPlatformPackageName('win32', 'arm64'),
    '@himenon/playwright-coverage-reporter-win32-arm64',
  );
  assert.equal(getPlatformPackageName('freebsd', 'x64'), null);
});

await test('buildFinalizeArgs produces shard artifact flags when sharded', () => {
  const args = buildFinalizeArgs({
    options: {
      rootDir: '/repo',
      appRoot: 'apps/web',
      include: ['apps/**/src/**/*.tsx', 'packages/**/src/**/*.tsx'],
      server: {
        cdp: { host: '127.0.0.1', port: 9230 },
        v8CoverageDir: '.pwcov/v8-server',
        buildDir: 'apps/web/.next',
      },
    },
    csrStreamPath: '/repo/.pwcov/csr-shard-1-of-4.jsonl',
    shard: { current: 1, total: 4 },
    shardOutPath: '/repo/.pwcov/shards/shard-1-of-4.cov.gz',
  });

  assert.equal(args[0], 'finalize');
  assert.ok(args.includes('--shard-index'));
  assert.ok(args.includes('1'));
  assert.ok(args.includes('--shard-total'));
  assert.ok(args.includes('4'));
  assert.ok(args.includes('--shard-out'));
  assert.ok(args.includes('/repo/.pwcov/shards/shard-1-of-4.cov.gz'));
  assert.ok(args.includes('--cdp-port'));
  assert.ok(args.includes('9230'));
  assert.ok(args.includes('--v8-dir'));
  assert.ok(args.includes('.pwcov/v8-server'));
  assert.ok(!args.includes('--output-dir'));
});

await test('buildFinalizeArgs produces direct report flags when non-sharded', () => {
  const args = buildFinalizeArgs({
    options: {
      rootDir: '/repo',
      outputDir: './coverage',
      reports: ['html', 'markdown', 'json'],
      githubSummary: true,
      thresholdLines: 75,
    },
    csrStreamPath: '/repo/.pwcov/csr-local.jsonl',
    shard: null,
  });

  assert.ok(args.includes('--output-dir'));
  assert.ok(args.includes('./coverage'));
  assert.ok(args.includes('--reports'));
  assert.ok(args.includes('html,markdown,json'));
  assert.ok(args.includes('--github-summary'));
  assert.ok(args.includes('--threshold-lines'));
  assert.ok(args.includes('75'));
});

await test('exports custom page/context coverage APIs for custom fixtures', () => {
  assert.equal(typeof startCoverage, 'function');
  assert.equal(typeof stopCoverage, 'function');
  assert.equal(typeof startContextCoverage, 'function');
  assert.equal(typeof coverageFixture.page, 'function');
});

await test('buildFinalizeArgs passes ssr-stream and skip-pid-file when collect-cdp is used', () => {
  const args = buildFinalizeArgs({
    options: {
      rootDir: '/repo',
      server: {
        cdp: { host: '127.0.0.1', port: 9230 },
        v8CoverageDir: '.pwcov/v8-server',
      },
    },
    csrStreamPath: '/repo/.pwcov/csr-local.jsonl',
    ssrStreamPath: '/repo/.pwcov/ssr-cdp-local.jsonl',
    skipPidFilePath: '/repo/.pwcov/ssr-cdp-local.pid',
  });
  assert.ok(args.includes('--ssr-stream'));
  assert.ok(args.includes('/repo/.pwcov/ssr-cdp-local.jsonl'));
  assert.ok(args.includes('--skip-pid-file'));
  assert.ok(args.includes('/repo/.pwcov/ssr-cdp-local.pid'));
  assert.ok(!args.includes('--cdp-port'));
});

await test('buildFinalizeArgs omits threshold flags on sharded runs and forwards staticDirs/failOnEmpty', () => {
  const shardedArgs = buildFinalizeArgs({
    options: {
      rootDir: '/repo',
      thresholdLines: 80,
      thresholdFunctions: 70,
      thresholdBranches: 60,
      useDefaultExcludes: false,
      failOnEmpty: true,
      staticDirs: { '/plainjs/': 'dist/plainjs' },
    },
    csrStreamPath: '/repo/.pwcov/csr-shard-1-of-2.jsonl',
    shard: { current: 1, total: 2 },
    shardOutPath: '/repo/.pwcov/shards/shard-1-of-2.cov.gz',
  });
  assert.ok(!shardedArgs.includes('--threshold-lines'));
  assert.ok(!shardedArgs.includes('--threshold-functions'));
  assert.ok(!shardedArgs.includes('--threshold-branches'));
  assert.ok(shardedArgs.includes('--no-default-excludes'));
  assert.ok(shardedArgs.includes('--fail-on-empty'));
  assert.ok(shardedArgs.includes('--static-dir'));
  assert.ok(shardedArgs.includes('/plainjs/=dist/plainjs'));
});

await test('buildFinalizeArgs supports multiple server entries with distinct labels and buildDirs', () => {
  const args = buildFinalizeArgs({
    options: {
      rootDir: '/repo',
      server: [
        {
          v8CoverageDir: '.pwcov/v8-web',
          buildDir: 'apps/web/.next',
          projectLabel: '[Server: Web]',
        },
        {
          v8CoverageDir: '.pwcov/v8-api',
          projectLabel: '[Server: API]',
        },
      ],
    },
    csrStreamPath: '/repo/.pwcov/csr-local.jsonl.gz',
  });
  assert.ok(args.includes('--build-dir'));
  assert.ok(args.includes('apps/web/.next'));
  assert.ok(args.includes('[Server: Web]=.pwcov/v8-web'));
  assert.ok(args.includes('[Server: API]=.pwcov/v8-api'));
});

await test('CoverageReporter skips finalize when zero tests were executed (e.g. playwright test --list)', async () => {
  const reporter = new CoverageReporter({
    rootDir: '/nonexistent-dir-that-would-fail-finalize',
    binaryPath: '/nonexistent-pwcov-binary',
  });
  reporter.onBegin({ shard: null });
  // No onTestBegin calls -> onEnd must return without invoking pwcov
  await reporter.onEnd({ status: 'passed' });
});
