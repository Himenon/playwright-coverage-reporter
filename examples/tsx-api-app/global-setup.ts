import { spawn } from 'node:child_process';
import { mkdirSync, rmSync } from 'node:fs';
import { createRequire } from 'node:module';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const currentDir = dirname(fileURLToPath(import.meta.url));
const require = createRequire(import.meta.url);
const PORT = 43220;

async function waitForHealth(url: string, timeoutMs = 15_000): Promise<void> {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const res = await fetch(url);
      if (res.ok) return;
    } catch {
      // Server still starting.
    }
    await new Promise((r) => setTimeout(r, 150));
  }
  throw new Error(`Timed out waiting for ${url}`);
}

export default async function globalSetup(): Promise<() => Promise<void>> {
  const v8Dir = resolve(currentDir, '.pwcov/v8-server');
  rmSync(v8Dir, { recursive: true, force: true });
  mkdirSync(v8Dir, { recursive: true });

  const registerPath = require.resolve('@himenon/playwright-coverage-reporter/register');
  const tsxBin = resolve(currentDir, 'node_modules/.bin/tsx');
  const existingNodeOptions = process.env.NODE_OPTIONS ? `${process.env.NODE_OPTIONS} ` : '';

  const proc = spawn(tsxBin, ['src/server.ts'], {
    cwd: currentDir,
    env: {
      ...process.env,
      PORT: String(PORT),
      NODE_V8_COVERAGE: v8Dir,
      NODE_OPTIONS: `${existingNodeOptions}--require ${registerPath}`,
    },
    stdio: 'inherit',
  });

  await waitForHealth(`http://127.0.0.1:${PORT}/health`);

  return async () => {
    if (proc.exitCode !== null || proc.killed) {
      return;
    }
    await new Promise<void>((resolveExit) => {
      const timer = setTimeout(() => {
        proc.kill('SIGKILL');
        resolveExit();
      }, 10_000);
      proc.once('exit', () => {
        clearTimeout(timer);
        resolveExit();
      });
      // SIGTERM triggers `@himenon/playwright-coverage-reporter/register` -> process.exit(0),
      // flushing NODE_V8_COVERAGE JSON files cleanly before reporter.onEnd() runs pwcov finalize.
      proc.kill('SIGTERM');
    });
  };
}
