#!/usr/bin/env node
import { spawnSync } from 'node:child_process';
import { resolveBinaryPath } from '../dist/binary.js';

if (process.env.PWCOV_WRAPPER_ACTIVE === '1') {
  console.error(
    `pwcov: native Go binary not found (recursive CLI wrapper invocation detected).\n` +
      `Ensure the platform binary package @himenon/playwright-coverage-reporter-${process.platform}-${process.arch} is installed, or set PWCOV_BIN=/path/to/pwcov.`,
  );
  process.exit(1);
}

const binary = resolveBinaryPath();
const result = spawnSync(binary, process.argv.slice(2), {
  stdio: 'inherit',
  env: { ...process.env, PWCOV_WRAPPER_ACTIVE: '1' },
});

if (result.error) {
  console.error(
    `pwcov: failed to launch binary (${binary}): ${result.error.message}\n` +
      `Ensure the platform binary package @himenon/playwright-coverage-reporter-${process.platform}-${process.arch} is installed, or set PWCOV_BIN.`,
  );
  process.exit(1);
}

process.exit(result.status ?? 1);
