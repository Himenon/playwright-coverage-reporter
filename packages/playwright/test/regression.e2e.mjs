import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { after, before, describe, it } from 'node:test';
import { fileURLToPath } from 'node:url';
import { chromium } from '@playwright/test';
import { startContextCoverage } from '../dist/index.js';

const currentDir = path.dirname(fileURLToPath(import.meta.url));
const pkgRoot = path.resolve(currentDir, '..');
const repoRoot = path.resolve(pkgRoot, '../..');
const pwcovBin = process.env.PWCOV_BIN || path.join(repoRoot, 'bin', 'pwcov');
const tscBin = path.join(pkgRoot, 'node_modules', '.bin', 'tsc');

const fixtureSource = `export const calledArrow = (n: number): number => {
  return n + 1;
};

export const uncalledArrow = (n: number): number => {
  return n - 1;
};

export function withOptional(a?: number): number {
  return a ?? 0;
}

export class Greeter {
  greet(name: string): string {
    return \`hello \${name}\`;
  }
  unusedMethod(): string {
    return 'unused';
  }
}

export const picked2 = calledArrow(1) > 5 ? 'yes' : 'no';
export const picked3 = calledArrow(1) > 5
  ? 'yes'
  : 'no';
export const fallback = picked2 || 'never';
const greeter = new Greeter();
(globalThis as unknown as Record<string, unknown>).__repro = {
  picked2,
  picked3,
  fallback,
  opt: withOptional(1),
  greeting: greeter.greet('world'),
};
`;

function assertExpectedCoverage(label, { summary, lcov }) {
  assert.ok(summary.overall.lines.covered > 0, `${label}: expected hits > 0`);
  // Uncalled arrow & unused class method must stay 0; called arrow & class method must be >= 1
  assert.match(lcov, /^FNDA:2,calledArrow$/m, `${label}: calledArrow should be called twice`);
  assert.match(lcov, /^FNDA:0,uncalledArrow$/m, `${label}: uncalledArrow must remain 0`);
  assert.match(lcov, /^FNDA:1,withOptional$/m, `${label}: withOptional should be called once`);
  assert.match(lcov, /^FNDA:1,greet$/m, `${label}: class method greet should be called once`);
  assert.match(lcov, /^FNDA:0,unusedMethod$/m, `${label}: class method unusedMethod must remain 0`);
  // Optional parameter `a?: number` on line 9 must NOT register any branch
  assert.doesNotMatch(
    lcov,
    /^BRDA:9,/m,
    `${label}: optional parameter on line 9 must not create branches`,
  );
  // Single-line ternary on line 22: Arm 0 ('yes') = 0, Arm 1 ('no') >= 1
  assert.match(
    lcov,
    /^BRDA:22,\d+,0,0$/m,
    `${label}: single-line ternary uncovered arm ('yes') must be 0`,
  );
  assert.match(
    lcov,
    /^BRDA:22,\d+,1,[1-9]\d*$/m,
    `${label}: single-line ternary covered arm ('no') must be >= 1`,
  );
  // Multiline ternary uncovered `? 'yes'` on line 24 must be 0
  assert.match(lcov, /^DA:24,0$/m, `${label}: multiline ternary uncovered line 24 must be 0`);
  // Logical || on line 26: left arm >= 1, right arm ('never') = 0
  assert.match(lcov, /^BRDA:26,\d+,0,[1-9]\d*$/m, `${label}: logical || left arm must be >= 1`);
  assert.match(lcov, /^BRDA:26,\d+,1,0$/m, `${label}: logical || right arm ('never') must be 0`);
}

await describe('E2E coverage regression suite (tsc --sourceMap + HTTP .map + Chromium + pwcov)', async () => {
  let tmpDir;
  let server;
  let baseUrl;
  let browser;
  const origStreamEnv = process.env.PWCOV_CSR_STREAM;

  before(async () => {
    assert.ok(
      fs.existsSync(pwcovBin),
      `pwcov binary not found at ${pwcovBin}; run pnpm run build:go`,
    );

    tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'pwcov-e2e-regression-'));
    fs.mkdirSync(path.join(tmpDir, 'src'), { recursive: true });
    fs.writeFileSync(
      path.join(tmpDir, 'package.json'),
      JSON.stringify({ name: 'repro', type: 'module' }),
    );
    fs.writeFileSync(path.join(tmpDir, 'src', 'main.ts'), fixtureSource);

    execFileSync(
      tscBin,
      [
        '--sourceMap',
        '--target',
        'es2022',
        '--module',
        'es2022',
        '--outDir',
        path.join(tmpDir, 'out', 'static'),
        path.join(tmpDir, 'src', 'main.ts'),
      ],
      { cwd: tmpDir, stdio: 'pipe' },
    );

    const generatedMap = JSON.parse(
      fs.readFileSync(path.join(tmpDir, 'out', 'static', 'main.js.map'), 'utf8'),
    );
    assert.deepEqual(generatedMap.sources, ['../../src/main.ts']);

    server = http.createServer((req, res) => {
      if (req.url === '/next' || req.url === '/plain') {
        const srcPath = req.url === '/next' ? '/_next/static/main.js' : '/plainjs/main.js';
        res.writeHead(200, { 'content-type': 'text/html' });
        res.end(
          `<!doctype html><html><body><script type="module" src="${srcPath}"></script></body></html>`,
        );
        return;
      }
      const match = req.url?.match(/^\/(?:_next\/static|plainjs)\/(main\.js(?:\.map)?)$/);
      if (match) {
        const filePath = path.join(tmpDir, 'out', 'static', match[1]);
        const contentType = match[1].endsWith('.map')
          ? 'application/json'
          : 'application/javascript';
        res.writeHead(200, { 'content-type': contentType });
        res.end(fs.readFileSync(filePath));
        return;
      }
      res.writeHead(404);
      res.end('not found');
    });

    await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
    baseUrl = `http://127.0.0.1:${server.address().port}`;
    browser = await chromium.launch();
  });

  after(async () => {
    if (origStreamEnv === undefined) {
      delete process.env.PWCOV_CSR_STREAM;
    } else {
      process.env.PWCOV_CSR_STREAM = origStreamEnv;
    }
    if (browser) {
      await browser.close();
    }
    if (server) {
      server.close();
    }
    if (tmpDir) {
      fs.rmSync(tmpDir, { recursive: true, force: true });
    }
  });

  async function collectAndFinalize(
    caseName,
    routePath,
    extraArgs = [],
    coverageOptions = {},
    ext = '.jsonl',
  ) {
    const caseDir = path.join(tmpDir, `.pwcov-${caseName}`);
    const streamPath = path.join(caseDir, `csr${ext}`);
    const reportDir = path.join(caseDir, 'report');
    fs.mkdirSync(caseDir, { recursive: true });
    process.env.PWCOV_CSR_STREAM = streamPath;

    const context = await browser.newContext();
    try {
      const handle = await startContextCoverage(context, coverageOptions);
      const page = await handle.newPage();
      await page.goto(`${baseUrl}${routePath}`, { waitUntil: 'networkidle' });
      await handle.stop({ project: { name: 'chromium' }, title: caseName });
    } finally {
      await context.close();
    }

    execFileSync(
      pwcovBin,
      [
        'finalize',
        '--root',
        tmpDir,
        '--csr-stream',
        streamPath,
        '--include',
        'src/**/*.ts',
        '--output-dir',
        reportDir,
        '--reports',
        'json,lcov',
        ...extraArgs,
      ],
      { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] },
    );

    return {
      summary: JSON.parse(fs.readFileSync(path.join(reportDir, 'coverage-summary.json'), 'utf8')),
      lcov: fs.readFileSync(path.join(reportDir, 'lcov.info'), 'utf8'),
    };
  }

  await it('resolves HTTP-served relative tsc sourcemaps with --build-dir (v0.2.1 regression #1 & #2)', async () => {
    const result = await collectAndFinalize('next-http-map', '/next', [
      '--build-dir',
      path.join(tmpDir, 'out'),
    ]);
    assertExpectedCoverage('next-http-map', result);
  });

  await it('resolves HTTP-served relative tsc sourcemaps without --build-dir (arbitrary URL fallback)', async () => {
    const result = await collectAndFinalize('plainjs-http-map', '/plain');
    assertExpectedCoverage('plainjs-http-map', result);
  });

  await it('collects accurate coverage with Profiler-only sourceMode="fetch" and continuous .jsonl.gz stream (v0.3.0 #4 & #6)', async () => {
    const result = await collectAndFinalize(
      'fetch-mode-gzip',
      '/plain',
      [],
      { sourceMode: 'fetch', detailed: true },
      '.jsonl.gz',
    );
    assertExpectedCoverage('fetch-mode-gzip', result);
  });

  await it('warns when startContextCoverage attaches after navigation or collects 0 scripts (v0.2.1 #3)', async () => {
    const warnings = [];
    const origWarn = console.warn;
    console.warn = (...args) => warnings.push(args.join(' '));
    process.env.PWCOV_CSR_STREAM = path.join(tmpDir, 'direct-newpage.jsonl');

    try {
      for (let i = 0; i < 6; i++) {
        const context = await browser.newContext();
        try {
          const handle = await startContextCoverage(context);
          const page = await context.newPage();
          await page.goto(`${baseUrl}/next`, { waitUntil: 'networkidle' });
          await handle.stop({ project: { name: 'chromium' } });
        } finally {
          await context.close();
        }
      }
    } finally {
      console.warn = origWarn;
    }

    assert.ok(
      warnings.some((w) => w.includes('[pwcov]') && w.includes('handle.newPage()')),
      `expected [pwcov] late-attach warning when using context.newPage() directly, got: ${JSON.stringify(warnings)}`,
    );
  });
});
