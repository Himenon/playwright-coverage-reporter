import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';
import zlib from 'node:zlib';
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

const currentDir = path.dirname(fileURLToPath(import.meta.url));
const pkgRoot = path.resolve(currentDir, '..');
const repoRoot = path.resolve(pkgRoot, '../..');
const registerPath = path.join(pkgRoot, 'bin', 'register.cjs');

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

function runRegisterChild(scriptBody, extraEnv = {}) {
  return new Promise((resolveDone, rejectDone) => {
    const child = spawn(process.execPath, ['--require', registerPath, '-e', scriptBody], {
      env: { ...process.env, ...extraEnv },
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    let stdout = '';
    let stderr = '';
    child.stdout.setEncoding('utf8');
    child.stderr.setEncoding('utf8');
    child.stdout.on('data', (chunk) => {
      stdout += chunk;
      if (stdout.includes('READY')) {
        child.kill('SIGTERM');
      }
    });
    child.stderr.on('data', (chunk) => {
      stderr += chunk;
    });
    child.once('error', rejectDone);
    child.once('close', (code, signal) => {
      resolveDone({ code, signal, stdout, stderr });
    });
  });
}

await test('v0.3.0 #2: register.cjs logs load, signal listener count, deferred action, and exit code when PWCOV_REGISTER_DEBUG=1', async () => {
  // 1. Silent by default when PWCOV_REGISTER_DEBUG is unset
  const silentEnv = { ...process.env };
  delete silentEnv.PWCOV_REGISTER_DEBUG;
  const silentRes = await runRegisterChild(
    'process.stdout.write("READY\\n"); setInterval(() => {}, 1000);',
    { PWCOV_REGISTER_DEBUG: '' },
  );
  assert.equal(silentRes.code, 0);
  assert.equal(silentRes.stderr, '');

  // 2. Logs load, SIGTERM with listeners=1 -> exit(0), and exit code=0 when PWCOV_REGISTER_DEBUG=1
  const debugDirect = await runRegisterChild(
    'process.stdout.write("READY\\n"); setInterval(() => {}, 1000);',
    { PWCOV_REGISTER_DEBUG: '1' },
  );
  assert.equal(debugDirect.code, 0);
  assert.match(debugDirect.stderr, /\[pwcov:register\].*loaded.*pid=\d+/);
  assert.match(debugDirect.stderr, /\[pwcov:register\].*SIGTERM.*listeners=1/);
  assert.match(debugDirect.stderr, /\[pwcov:register\].*exit.*code=0/);

  // 3. Logs deferred notice when another SIGTERM listener is registered (listeners=2) and does not call process.exit(0) itself
  const debugDeferred = await runRegisterChild(
    'process.on("SIGTERM", () => { setTimeout(() => process.exit(7), 20); }); process.stdout.write("READY\\n"); setInterval(() => {}, 1000);',
    { PWCOV_REGISTER_DEBUG: '1' },
  );
  assert.equal(debugDeferred.code, 7);
  assert.match(debugDeferred.stderr, /\[pwcov:register\].*SIGTERM.*listeners=2/);
  assert.match(debugDeferred.stderr, /defer|not called/i);
  assert.match(debugDeferred.stderr, /\[pwcov:register\].*exit.*code=7/);
});

await test('register.cjs calls process.exit(0) immediately even when other signal listeners exist if PWCOV_REGISTER_FORCE_EXIT=1', async () => {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'pwcov-force-exit-'));
  const v8Dir = path.join(tmpDir, 'v8');
  const preHookPath = path.join(tmpDir, 'pre-hook.cjs');
  fs.mkdirSync(v8Dir, { recursive: true });
  // Simulate an earlier preload (such as tsx --inspect) registering a SIGTERM listener BEFORE register.cjs
  fs.writeFileSync(preHookPath, 'process.on("SIGTERM", () => { process.exit(9); });\n', 'utf8');

  try {
    // A: Post-registered listener that would otherwise exit(7) or hang; force-exit must exit(0) and flush NODE_V8_COVERAGE
    const forced = await runRegisterChild(
      'process.on("SIGTERM", () => { process.exit(7); }); process.stdout.write("READY\\n"); setInterval(() => {}, 1000);',
      {
        NODE_V8_COVERAGE: v8Dir,
        PWCOV_REGISTER_FORCE_EXIT: '1',
        PWCOV_REGISTER_DEBUG: '1',
      },
    );
    assert.equal(
      forced.code,
      0,
      `expected exit code 0 with PWCOV_REGISTER_FORCE_EXIT=1, got ${forced.code}`,
    );
    assert.match(forced.stderr, /\[pwcov:register\].*SIGTERM.*listeners=2.*action=exit\(0\)/);
    assert.doesNotMatch(forced.stderr, /action=deferred/);
    assert.match(forced.stderr, /\[pwcov:register\].*exit.*code=0/);
    const covFiles = fs
      .readdirSync(v8Dir)
      .filter((f) => f.startsWith('coverage-') && f.endsWith('.json'));
    assert.ok(
      covFiles.length > 0,
      'expected NODE_V8_COVERAGE JSON file to be flushed on forced exit(0)',
    );

    // B: Pre-registered listener loaded BEFORE register.cjs via --require; prependListener must still win and exit(0)
    const preForced = await new Promise((resolveDone, rejectDone) => {
      const child = spawn(
        process.execPath,
        [
          '--require',
          preHookPath,
          '--require',
          registerPath,
          '-e',
          'process.stdout.write("READY\\n"); setInterval(() => {}, 1000);',
        ],
        {
          env: {
            ...process.env,
            PWCOV_REGISTER_FORCE_EXIT: '1',
            PWCOV_REGISTER_DEBUG: '1',
          },
          stdio: ['ignore', 'pipe', 'pipe'],
        },
      );
      let stdout = '';
      let stderr = '';
      child.stdout.setEncoding('utf8');
      child.stderr.setEncoding('utf8');
      child.stdout.on('data', (chunk) => {
        stdout += chunk;
        if (stdout.includes('READY')) {
          child.kill('SIGTERM');
        }
      });
      child.stderr.on('data', (chunk) => {
        stderr += chunk;
      });
      child.once('error', rejectDone);
      child.once('close', (code) => {
        resolveDone({ code, stderr });
      });
    });
    assert.equal(
      preForced.code,
      0,
      `expected exit code 0 even when another preload attached SIGTERM first, got ${preForced.code}`,
    );
    assert.match(preForced.stderr, /\[pwcov:register\].*SIGTERM.*listeners=2.*action=exit\(0\)/);
  } finally {
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }

  const readmeEn = fs.readFileSync(path.join(repoRoot, 'README.md'), 'utf8');
  const readmeJa = fs.readFileSync(path.join(repoRoot, 'README.ja.md'), 'utf8');
  const spec = fs.readFileSync(path.join(repoRoot, 'SPEC.md'), 'utf8');
  assert.match(
    readmeEn,
    /PWCOV_REGISTER_FORCE_EXIT/,
    'README.md should document PWCOV_REGISTER_FORCE_EXIT',
  );
  assert.match(
    readmeJa,
    /PWCOV_REGISTER_FORCE_EXIT/,
    'README.ja.md should document PWCOV_REGISTER_FORCE_EXIT',
  );
  assert.match(
    spec,
    /PWCOV_REGISTER_FORCE_EXIT/,
    'SPEC.md should document PWCOV_REGISTER_FORCE_EXIT',
  );
});

function createMockPage({ pageUrl, scripts, onSend }) {
  const listeners = new Map();
  const cdp = {
    on(event, cb) {
      listeners.set(event, cb);
    },
    async send(method, params) {
      if (onSend) {
        onSend(method, params);
      }
      if (method === 'Profiler.takePreciseCoverage') {
        return { result: scripts };
      }
      if (method === 'Debugger.getScriptSource') {
        return { scriptSource: '' };
      }
      return {};
    },
    async detach() {},
  };
  const context = {
    async newCDPSession() {
      return cdp;
    },
  };
  return {
    url() {
      return pageUrl;
    },
    context() {
      return context;
    },
  };
}

await test('v0.3.0 #4: startCoverage supports Profiler-only sourceMode="fetch" without Debugger.enable and detailed=false', async () => {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'pwcov-fetch-mode-'));
  const origStream = process.env.PWCOV_CSR_STREAM;
  const server = http.createServer((req, res) => {
    if (req.url === '/assets/chunk.js') {
      res.writeHead(200, { 'content-type': 'application/javascript' });
      res.end('export function greet() { return "hi"; }\n//# sourceMappingURL=chunk.js.map\n');
      return;
    }
    if (req.url === '/assets/chunk.js.map') {
      res.writeHead(200, { 'content-type': 'application/json' });
      res.end(JSON.stringify({ version: 3, sources: ['../src/chunk.ts'], mappings: 'AAAA' }));
      return;
    }
    res.writeHead(404);
    res.end();
  });
  await new Promise((r) => server.listen(0, '127.0.0.1', r));
  const addr = server.address();
  assert.ok(addr && typeof addr === 'object');
  const baseUrl = `http://127.0.0.1:${addr.port}`;

  try {
    const streamPath = path.join(tmpDir, 'csr-fetch.jsonl');
    process.env.PWCOV_CSR_STREAM = streamPath;

    const sentMethods = [];
    let startPreciseParams = null;
    const mockPage = createMockPage({
      pageUrl: `${baseUrl}/`,
      scripts: [
        {
          scriptId: '10',
          url: `${baseUrl}/assets/chunk.js`,
          functions: [
            {
              functionName: 'greet',
              ranges: [{ startOffset: 0, endOffset: 40, count: 1 }],
              isBlockCoverage: false,
            },
          ],
        },
      ],
      onSend(method, params) {
        sentMethods.push(method);
        if (method === 'Profiler.startPreciseCoverage') {
          startPreciseParams = params;
        }
      },
    });

    const handle = await startCoverage(mockPage, { sourceMode: 'fetch', detailed: false });
    assert.ok(handle, 'expected CoverageHandle');
    assert.ok(
      !sentMethods.includes('Debugger.enable'),
      `expected Debugger.enable NOT to be called in sourceMode="fetch", got: ${sentMethods.join(', ')}`,
    );
    assert.deepEqual(startPreciseParams, { callCount: true, detailed: false });

    await stopCoverage(handle, { project: { name: 'chromium' } });
    assert.ok(
      !sentMethods.includes('Debugger.getScriptSource'),
      'expected Debugger.getScriptSource NOT to be called in sourceMode="fetch"',
    );

    const written = JSON.parse(fs.readFileSync(streamPath, 'utf8').trim());
    assert.equal(written.scripts.length, 1);
    assert.ok(written.scripts[0].source?.includes('export function greet'));
    assert.equal(written.scripts[0].sourceMapUrl, 'chunk.js.map');
    assert.ok(written.scripts[0].sourceMapRaw?.includes('"version":3'));
  } finally {
    if (origStream === undefined) {
      delete process.env.PWCOV_CSR_STREAM;
    } else {
      process.env.PWCOV_CSR_STREAM = origStream;
    }
    server.close();
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
});

await test('v0.3.0 #5: 0-script warning emits one-time hint when testInfo.title is omitted', async () => {
  const warnings = [];
  const origWarn = console.warn;
  console.warn = (...args) => warnings.push(args.join(' '));
  try {
    const page1 = createMockPage({ pageUrl: 'http://127.0.0.1:3000/items', scripts: [] });
    const page2 = createMockPage({ pageUrl: 'http://127.0.0.1:3000/orders', scripts: [] });
    const h1 = await startCoverage(page1);
    const h2 = await startCoverage(page2);

    await stopCoverage(h1, { project: { name: 'chromium' } });
    await stopCoverage(h2, { project: { name: 'chromium' } });
  } finally {
    console.warn = origWarn;
  }

  assert.equal(warnings.length, 2, `expected 2 zero-script warnings, got ${warnings.length}`);
  assert.match(
    warnings[0],
    /title/,
    `expected first warning without title to hint passing \`title\`, got: ${warnings[0]}`,
  );
  assert.doesNotMatch(
    warnings[1],
    /title/,
    `expected second warning NOT to repeat the \`title\` hint, got: ${warnings[1]}`,
  );
});

function countGzipMembers(buf) {
  // Parse actual RFC 1952 member boundaries by decompressing member-by-member or counting headers:
  // A single-member gzip file starts with 1f 8b 08 at offset 0 and decompresses completely in one member.
  // To verify single-member vs concatenated multi-member gzip deterministically, use zlib.Unzip with
  // Z_BLOCK or check if gunzip of a slice fails while scanning 1f 8b 08 00 headers.
  let members = 0;
  for (let i = 0; i + 10 <= buf.length; i++) {
    if (buf[i] === 0x1f && buf[i + 1] === 0x8b && buf[i + 2] === 0x08 && buf[i + 3] === 0x00) {
      members++;
    }
  }
  return members;
}

await test('v0.3.0 #6: stopCoverage writes .jsonl.gz using one continuous gzip stream per worker', async () => {
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'pwcov-gzip-stream-'));
  const origStream = process.env.PWCOV_CSR_STREAM;
  try {
    const gzPath = path.join(tmpDir, 'csr-local.jsonl.gz');
    process.env.PWCOV_CSR_STREAM = gzPath;

    const repeatedFunctions = Array.from({ length: 25 }, (_, idx) => ({
      functionName: `renderItemComponent_${idx}`,
      ranges: [{ startOffset: idx * 100, endOffset: idx * 100 + 80, count: 1 }],
      isBlockCoverage: true,
    }));

    const rawLines = [];
    for (let i = 0; i < 6; i++) {
      const mockPage = createMockPage({
        pageUrl: 'http://127.0.0.1:3000/list',
        scripts: [
          {
            scriptId: String(i + 1),
            url: 'http://127.0.0.1:3000/_next/static/chunks/app/list/page-abcdef123456.js',
            functions: repeatedFunctions,
          },
        ],
      });
      const h = await startCoverage(mockPage);
      await stopCoverage(h, {
        project: { name: 'Desktop Chrome' },
        title: `test-${i}`,
      });
    }

    const compressed = fs.readFileSync(gzPath);
    const decompressed = zlib.gunzipSync(compressed).toString('utf8');
    const lines = decompressed.trim().split('\n');
    assert.equal(lines.length, 6, 'expected all 6 JSONL records to decompress cleanly');
    for (const l of lines) {
      rawLines.push(l + '\n');
    }

    // Per-line gzipSync produces 6 concatenated gzip members; a continuous worker stream produces 1.
    const perLineSize = Buffer.concat(rawLines.map((l) => zlib.gzipSync(l))).length;
    assert.equal(
      countGzipMembers(compressed),
      1,
      `expected 1 continuous gzip stream member (not per-record gzipSync), got ${countGzipMembers(compressed)}`,
    );
    assert.ok(
      compressed.length < perLineSize * 0.6,
      `expected cross-record gzip size (${compressed.length}B) to be < 60% of per-record gzipSync (${perLineSize}B)`,
    );
  } finally {
    if (origStream === undefined) {
      delete process.env.PWCOV_CSR_STREAM;
    } else {
      process.env.PWCOV_CSR_STREAM = origStream;
    }
    fs.rmSync(tmpDir, { recursive: true, force: true });
  }
});

await test('v0.3.0 #4/#5/#7: README and CHANGELOG document --list behavior, worker fixture title, and browser overhead tuning', () => {
  const readmeEn = fs.readFileSync(path.join(repoRoot, 'README.md'), 'utf8');
  const readmeJa = fs.readFileSync(path.join(repoRoot, 'README.ja.md'), 'utf8');
  const changelog = fs.readFileSync(path.join(repoRoot, 'CHANGELOG.md'), 'utf8');

  assert.match(readmeEn, /--list/, 'README.md should document playwright test --list behavior');
  assert.match(readmeJa, /--list/, 'README.ja.md should document playwright test --list behavior');
  assert.match(changelog, /--list/, 'CHANGELOG.md should document skipping finalize on --list');

  assert.match(readmeEn, /detailed:\s*false/, 'README.md should document detailed: false tuning');
  assert.match(
    readmeJa,
    /detailed:\s*false/,
    'README.ja.md should document detailed: false tuning',
  );

  assert.match(
    readmeEn,
    /workerInfo/,
    'README.md should include worker-scoped fixture title/file example',
  );
  assert.match(
    readmeJa,
    /workerInfo/,
    'README.ja.md should include worker-scoped fixture title/file example',
  );
});

await test('pwcov.mjs CLI wrapper aborts immediately instead of fork-looping when native binary is missing', async () => {
  const pwcovCli = path.join(pkgRoot, 'bin', 'pwcov.mjs');
  const res = await new Promise((resolveDone, rejectDone) => {
    const child = spawn(process.execPath, [pwcovCli, 'version'], {
      env: { ...process.env, PWCOV_WRAPPER_ACTIVE: '1' },
      stdio: ['ignore', 'pipe', 'pipe'],
    });
    let stderr = '';
    child.stderr.setEncoding('utf8');
    child.stderr.on('data', (chunk) => {
      stderr += chunk;
    });
    child.once('error', rejectDone);
    child.once('close', (code) => {
      resolveDone({ code, stderr });
    });
  });
  assert.equal(res.code, 1);
  assert.match(res.stderr, /native Go binary not found/);
});
