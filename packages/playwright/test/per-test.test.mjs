import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import {
  buildFinalizeArgs,
  CoverageReporter,
  startCoverage,
  stopCoverage,
  toTestResultRecord,
} from '../dist/index.js';

/**
 * Playwright の Page の代わりに使う模擬オブジェクトを作る。
 * 模擬にする理由: 実際のブラウザを起動せずに、画面の遷移とリクエストのイベントだけを Fixture へ渡すため。
 * 模擬の範囲: CDP の応答（1 件のスクリプトの実行記録）と、Page のイベントの登録・解除・発火。
 *
 * @param {string} pageUrl
 */
function createEventPage(pageUrl) {
  /** @type {Map<string, Set<(payload: unknown) => void>>} */
  const listeners = new Map([
    ['framenavigated', new Set()],
    ['request', new Set()],
  ]);
  const cdp = {
    on() {},
    async send(/** @type {string} */ method) {
      /** @type {Record<string, unknown>} */
      const responses = {
        'Profiler.takePreciseCoverage': {
          result: [
            {
              scriptId: '1',
              url: 'http://localhost:3000/assets/app.js',
              functions: [
                { functionName: 'render', ranges: [{ startOffset: 0, endOffset: 20, count: 1 }] },
              ],
            },
          ],
        },
        'Debugger.getScriptSource': { scriptSource: '' },
      };
      return Object.hasOwn(responses, method) ? responses[method] : {};
    },
    async detach() {},
  };
  /** @type {string} */
  let currentUrl = pageUrl;
  const mainFrame = { url: () => currentUrl };
  const page = {
    url: () => currentUrl,
    context: () => ({ newCDPSession: async () => cdp }),
    mainFrame: () => mainFrame,
    on(/** @type {string} */ event, /** @type {(payload: unknown) => void} */ cb) {
      const set = listeners.get(event);
      assert.ok(set, `模擬の Page が扱わないイベントです: ${event}`);
      set.add(cb);
    },
    off(/** @type {string} */ event, /** @type {(payload: unknown) => void} */ cb) {
      const set = listeners.get(event);
      assert.ok(set, `模擬の Page が扱わないイベントです: ${event}`);
      set.delete(cb);
    },
  };
  return {
    page,
    /** メインフレームが url へ遷移したことを Fixture へ伝える。 */
    navigateMainFrame(/** @type {string} */ url) {
      const set = listeners.get('framenavigated');
      assert.ok(set);
      currentUrl = url;
      for (const cb of set) cb(mainFrame);
    },
    /** fetch / XHR などのリクエストが送られたことを Fixture へ伝える。 */
    sendRequest(
      /** @type {string} */ method,
      /** @type {string} */ url,
      /** @type {string} */ resourceType,
    ) {
      const set = listeners.get('request');
      assert.ok(set);
      for (const cb of set)
        cb({ method: () => method, url: () => url, resourceType: () => resourceType });
    },
    listenerCount: () => [...listeners.values()].reduce((sum, set) => sum + set.size, 0),
  };
}

/**
 * 環境変数を一時的に設定し、テストの終了時に元の値へ戻す。
 *
 * @param {import('node:test').TestContext} t
 * @param {Record<string, string>} values
 */
function useEnv(t, values) {
  /** @type {Array<[string, string | undefined]>} */
  const originals = Object.keys(values).map((key) => [key, process.env[key]]);
  Object.assign(process.env, values);
  t.after(() => {
    for (const [key] of originals) delete process.env[key];
    for (const [key, value] of originals.filter(([, v]) => v !== undefined)) {
      process.env[key] = value;
    }
  });
}

/**
 * Playwright が Fixture へ渡す TestInfo のうち、テストケースの識別に使う項目だけを持つ値。
 */
const itemDetailTestInfo = {
  project: { name: 'Desktop Chrome', use: { baseURL: 'http://localhost:3000' } },
  title: '詳細を表示する',
  file: '/repo/tests/e2e/items.spec.ts',
  line: 12,
  column: 3,
  titlePath: ['e2e/items.spec.ts', '商品', '詳細を表示する'],
  tags: ['@smoke'],
  annotations: [{ type: 'requirement', description: 'REQ-101' }],
  config: { rootDir: '/repo/tests' },
};

await test('perTest を有効にした設定からは、finalize の引数にテストケース単位の記録のフラグと画面・API のパターンが入る', () => {
  /** @type {string[]} */
  const args = buildFinalizeArgs({
    options: {
      rootDir: '/repo',
      perTest: { routes: ['/items/[id]'], apiRoutes: ['/api/items/[id]'] },
      browser: { sourceMode: 'fetch' },
      server: { cdp: { port: 9230 } },
    },
    csrStreamPath: '/repo/.pwcov/csr-local.jsonl.gz',
    shard: null,
    shardOutPath: '/repo/.pwcov/shards/local.cov.gz',
    testResultsPath: '/repo/.pwcov/tests-local.jsonl',
    testsRootDir: '/repo/tests',
  });

  assert.ok(args.includes('--per-test'));
  assert.deepEqual(args.slice(args.indexOf('--test-results'), args.indexOf('--test-results') + 2), [
    '--test-results',
    '/repo/.pwcov/tests-local.jsonl',
  ]);
  assert.deepEqual(args.slice(args.indexOf('--tests-root'), args.indexOf('--tests-root') + 2), [
    '--tests-root',
    '/repo/tests',
  ]);
  assert.deepEqual(
    args.slice(args.indexOf('--route-pattern'), args.indexOf('--route-pattern') + 2),
    ['--route-pattern', '/items/[id]'],
  );
  assert.deepEqual(args.slice(args.indexOf('--api-pattern'), args.indexOf('--api-pattern') + 2), [
    '--api-pattern',
    '/api/items/[id]',
  ]);
  assert.ok(args.includes('browser.sourceMode=fetch'));
  assert.ok(args.includes('browser.detailed=true'));
  assert.ok(args.includes('server.cdp=true'));
  assert.ok(args.includes('server.v8CoverageDir=false'));
  // shard に分けない実行でも、カバレッジマップの入力になる中間ファイルを書き出す。
  assert.deepEqual(args.slice(args.indexOf('--shard-out'), args.indexOf('--shard-out') + 2), [
    '--shard-out',
    '/repo/.pwcov/shards/local.cov.gz',
  ]);
  assert.ok(args.includes('--output-dir'));
});

await test('perTest を指定しない設定からは、finalize の引数にテストケース単位の記録のフラグが 1 つも入らない', () => {
  /** @type {string[]} */
  const args = buildFinalizeArgs({
    options: { rootDir: '/repo' },
    csrStreamPath: '/repo/.pwcov/csr-local.jsonl.gz',
    shard: null,
    testResultsPath: '/repo/.pwcov/tests-local.jsonl',
    testsRootDir: '/repo/tests',
  });

  /** @type {string[]} */
  const perTestFlags = args.filter((arg) =>
    [
      '--per-test',
      '--test-results',
      '--tests-root',
      '--route-pattern',
      '--api-pattern',
      '--meta',
      '--shard-out',
    ].includes(arg),
  );
  assert.deepEqual(perTestFlags, []);
});

await test('perTest が有効なとき、テストケースの位置とタイトルの階層、開いた画面、呼んだ API がストリームに書かれ、クエリ文字列と別のオリジンは書かれない', async (t) => {
  /** @type {string} */
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'pwcov-per-test-'));
  t.after(() => fs.rmSync(tmpDir, { recursive: true, force: true }));
  /** @type {string} */
  const streamPath = path.join(tmpDir, 'csr.jsonl');
  useEnv(t, { PWCOV_CSR_STREAM: streamPath, PWCOV_PER_TEST: '1', PWCOV_PER_TEST_ORIGINS: '' });

  const mock = createEventPage('http://localhost:3000/items/123?tab=reviews');
  const handle = await startCoverage(mock.page);
  assert.ok(handle, 'カバレッジのハンドルが返ること');

  mock.navigateMainFrame('http://localhost:3000/items/123?tab=reviews');
  mock.navigateMainFrame('http://localhost:3000/items/123#section');
  mock.sendRequest('post', 'http://localhost:3000/api/items/123/favorite?token=secret', 'fetch');
  mock.sendRequest('GET', 'http://localhost:3000/assets/logo.png', 'image');
  mock.sendRequest('GET', 'https://analytics.example.com/collect?uid=42', 'xhr');

  await stopCoverage(handle, itemDetailTestInfo);

  /** @type {string} */
  const raw = fs.readFileSync(streamPath, 'utf8');
  const record = JSON.parse(raw.trim());
  assert.deepEqual(record.test, {
    file: 'e2e/items.spec.ts',
    line: 12,
    column: 3,
    titlePath: ['商品', '詳細を表示する'],
    tags: ['@smoke'],
    annotations: [{ type: 'requirement', description: 'REQ-101' }],
  });
  assert.deepEqual(record.navigations, [{ path: '/items/123', count: 2 }]);
  assert.deepEqual(record.requests, [
    { method: 'POST', path: '/api/items/123/favorite', count: 1 },
  ]);
  assert.equal(record.playwrightProject, 'Desktop Chrome');
  assert.equal(raw.includes('secret'), false, 'クエリ文字列の値がストリームに残らないこと');
  assert.equal(
    raw.includes('analytics.example.com'),
    false,
    'baseURL と違うオリジンがストリームに残らないこと',
  );
  assert.equal(
    mock.listenerCount(),
    0,
    '計測の終了時に、Page へ登録したイベントの受け取りが解除されること',
  );
});

await test('perTest の追加のオリジンに指定した API サーバーへのリクエストは、baseURL と違うオリジンでも記録される', async (t) => {
  /** @type {string} */
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'pwcov-per-test-origins-'));
  t.after(() => fs.rmSync(tmpDir, { recursive: true, force: true }));
  /** @type {string} */
  const streamPath = path.join(tmpDir, 'csr.jsonl');
  useEnv(t, {
    PWCOV_CSR_STREAM: streamPath,
    PWCOV_PER_TEST: '1',
    PWCOV_PER_TEST_ORIGINS: 'http://localhost:4000',
  });

  const mock = createEventPage('http://localhost:3000/items');
  const handle = await startCoverage(mock.page);
  mock.sendRequest('GET', 'http://localhost:4000/v1/items', 'xhr');
  await stopCoverage(handle, itemDetailTestInfo);

  const record = JSON.parse(fs.readFileSync(streamPath, 'utf8').trim());
  assert.deepEqual(record.requests, [{ method: 'GET', path: '/v1/items', count: 1 }]);
});

await test('perTest が有効でないとき、同じ TestInfo を渡してもストリームにテストケースの項目は書かれず、Page のイベントも受け取らない', async (t) => {
  /** @type {string} */
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'pwcov-per-test-off-'));
  t.after(() => fs.rmSync(tmpDir, { recursive: true, force: true }));
  /** @type {string} */
  const streamPath = path.join(tmpDir, 'csr.jsonl');
  useEnv(t, { PWCOV_CSR_STREAM: streamPath, PWCOV_PER_TEST: '0' });

  const mock = createEventPage('http://localhost:3000/items/123');
  const handle = await startCoverage(mock.page);
  assert.equal(mock.listenerCount(), 0, 'Page のイベントの受け取りを登録しないこと');
  await stopCoverage(handle, itemDetailTestInfo);

  const record = JSON.parse(fs.readFileSync(streamPath, 'utf8').trim());
  assert.deepEqual(Object.keys(record).toSorted(), ['env', 'playwrightProject', 'scripts']);
});

/**
 * Playwright が Reporter へ渡す TestCase の代わりの値を作る。
 * 模擬にする理由: テストの実行なしで、再実行を含む結果の組み合わせを Reporter へ渡すため。
 *
 * @param {{ outcome: 'expected' | 'unexpected' | 'flaky' | 'skipped', id?: string }} input
 */
function createTestCase({ outcome, id = 'case-1' }) {
  return {
    id,
    title: '詳細を表示する',
    location: { file: '/repo/tests/e2e/items.spec.ts', line: 12, column: 3 },
    titlePath: () => ['', 'Desktop Chrome', 'e2e/items.spec.ts', '商品', '詳細を表示する'],
    parent: { project: () => ({ name: 'Desktop Chrome' }) },
    tags: ['@smoke'],
    annotations: [{ type: 'requirement', description: 'REQ-101' }],
    outcome: () => outcome,
  };
}

await test('1 回目に失敗して再実行で成功したテストケースの結果は、flaky と再実行 1 回として記録される', () => {
  const record = toTestResultRecord(
    createTestCase({ outcome: 'flaky' }),
    { status: 'passed', duration: 812.4, retry: 1 },
    '/repo/tests',
  );
  assert.deepEqual(record, {
    file: 'e2e/items.spec.ts',
    line: 12,
    column: 3,
    titlePath: ['商品', '詳細を表示する'],
    project: 'Desktop Chrome',
    status: 'flaky',
    durationMs: 812,
    retries: 1,
    tags: ['@smoke'],
    annotations: [{ type: 'requirement', description: 'REQ-101' }],
  });
});

await test('テストケースの最終の結果は、成功は passed、失敗は failed、実行しなかった場合は skipped として記録される', () => {
  /** @type {string[]} */
  const statuses = [
    toTestResultRecord(
      createTestCase({ outcome: 'expected' }),
      { status: 'passed', duration: 10, retry: 0 },
      '/repo/tests',
    ).status,
    toTestResultRecord(
      createTestCase({ outcome: 'unexpected' }),
      { status: 'failed', duration: 10, retry: 2 },
      '/repo/tests',
    ).status,
    toTestResultRecord(
      createTestCase({ outcome: 'skipped' }),
      { status: 'skipped', duration: 0, retry: 0 },
      '/repo/tests',
    ).status,
    // test.fixme() などで「実行しないこと」が期待どおりのテストケース
    toTestResultRecord(
      createTestCase({ outcome: 'expected' }),
      { status: 'skipped', duration: 0, retry: 0 },
      '/repo/tests',
    ).status,
  ];
  assert.deepEqual(statuses, ['passed', 'failed', 'skipped', 'skipped']);
});

await test('perTest を有効にした Reporter は、再実行を含むテストケースの最終の結果を 1 行ずつ書き出し、finalize へ渡す', async (t) => {
  /** @type {string} */
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'pwcov-per-test-reporter-'));
  t.after(() => fs.rmSync(tmpDir, { recursive: true, force: true }));
  /** @type {string} */
  const argsPath = path.join(tmpDir, 'received-args.json');
  // pwcov バイナリの代わりに、受け取った引数をファイルへ書くだけのスクリプトを使う。
  // 模擬にする理由: Go バイナリのビルドなしで、Reporter が finalize へ渡す引数を確かめるため。
  /** @type {string} */
  const fakeBinary = path.join(tmpDir, 'fake-pwcov.mjs');
  fs.writeFileSync(
    fakeBinary,
    `#!/usr/bin/env node\nimport fs from 'node:fs';\nfs.writeFileSync(${JSON.stringify(argsPath)}, JSON.stringify(process.argv.slice(2)));\n`,
    { mode: 0o755 },
  );
  useEnv(t, {
    PWCOV_PER_TEST: '0',
    PWCOV_PER_TEST_ORIGINS: '',
    PWCOV_CSR_STREAM: '',
    PWCOV_CSR_PER_WORKER_BASE: '',
  });

  const reporter = new CoverageReporter({
    rootDir: tmpDir,
    tempDir: path.join(tmpDir, '.pwcov'),
    binaryPath: fakeBinary,
    perTest: { origins: ['http://localhost:4000'] },
  });
  reporter.onBegin({ shard: null, rootDir: '/repo/tests' });
  assert.equal(process.env.PWCOV_PER_TEST, '1');
  assert.equal(process.env.PWCOV_PER_TEST_ORIGINS, 'http://localhost:4000');

  const flakyCase = createTestCase({ outcome: 'flaky', id: 'case-1' });
  reporter.onTestBegin();
  reporter.onTestEnd(flakyCase, { status: 'failed', duration: 500, retry: 0 });
  reporter.onTestBegin();
  reporter.onTestEnd(flakyCase, { status: 'passed', duration: 300, retry: 1 });
  await reporter.onEnd({ status: 'passed' });

  /** @type {string} */
  const resultsPath = path.join(tmpDir, '.pwcov', 'tests-local.jsonl');
  /** @type {string[]} */
  const lines = fs.readFileSync(resultsPath, 'utf8').trim().split('\n');
  assert.equal(lines.length, 1, '2 回実行したテストケースの結果は 1 行にまとまること');
  const result = JSON.parse(lines[0]);
  assert.equal(result.status, 'flaky');
  assert.equal(result.retries, 1);
  assert.equal(result.durationMs, 300);

  /** @type {string[]} */
  const receivedArgs = JSON.parse(fs.readFileSync(argsPath, 'utf8'));
  assert.equal(receivedArgs[0], 'finalize');
  assert.ok(receivedArgs.includes('--per-test'));
  assert.equal(receivedArgs[receivedArgs.indexOf('--test-results') + 1], resultsPath);
  assert.equal(receivedArgs[receivedArgs.indexOf('--tests-root') + 1], '/repo/tests');
  assert.equal(
    receivedArgs[receivedArgs.indexOf('--shard-out') + 1],
    path.join(tmpDir, '.pwcov', 'shards', 'local.cov.gz'),
  );
});
