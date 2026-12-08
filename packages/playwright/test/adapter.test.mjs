import assert from 'node:assert/strict';
import test from 'node:test';
import {
  buildFinalizeArgs,
  getPlatformPackageName,
  withCoverageReporter,
} from '../dist/index.js';

test('withCoverageReporter returns @himenon Playwright reporter tuple', () => {
  const opts = {
    rootDir: '../..',
    appRoot: 'apps/web',
    outputDir: './coverage',
  };
  const tuple = withCoverageReporter(opts);
  assert.deepEqual(tuple, ['@himenon/browser-e2e-coverage-reporter', opts]);
});

test('getPlatformPackageName maps supported os/arch pairs to @himenon packages', () => {
  assert.equal(
    getPlatformPackageName('darwin', 'arm64'),
    '@himenon/browser-e2e-coverage-reporter-darwin-arm64',
  );
  assert.equal(
    getPlatformPackageName('darwin', 'x64'),
    '@himenon/browser-e2e-coverage-reporter-darwin-x64',
  );
  assert.equal(
    getPlatformPackageName('linux', 'x64'),
    '@himenon/browser-e2e-coverage-reporter-linux-x64',
  );
  assert.equal(
    getPlatformPackageName('linux', 'arm64'),
    '@himenon/browser-e2e-coverage-reporter-linux-arm64',
  );
  assert.equal(
    getPlatformPackageName('win32', 'x64'),
    '@himenon/browser-e2e-coverage-reporter-win32-x64',
  );
  assert.equal(
    getPlatformPackageName('win32', 'arm64'),
    '@himenon/browser-e2e-coverage-reporter-win32-arm64',
  );
  assert.equal(getPlatformPackageName('freebsd', 'x64'), null);
});

test('buildFinalizeArgs produces shard artifact flags when sharded', () => {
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

test('buildFinalizeArgs produces direct report flags when non-sharded', () => {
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
