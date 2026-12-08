#!/usr/bin/env node
import { spawnSync } from 'node:child_process';
import { resolveBinaryPath } from '../dist/binary.js';

const binary = resolveBinaryPath();
const result = spawnSync(binary, process.argv.slice(2), {
  stdio: 'inherit',
});

if (result.error) {
  console.error(
    `pwcov: failed to launch binary (${binary}): ${result.error.message}\n` +
      `Ensure the platform binary package @himenon/browser-e2e-coverage-reporter-${process.platform}-${process.arch} is installed, or set PWCOV_BIN.`,
  );
  process.exit(1);
}

process.exit(result.status ?? 1);
