import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import {
  buildFinalizeArgs,
  markCoverage,
  sharedPageCoverageFixture,
  startCoverage,
  stopCoverage,
  trackSharedPage,
} from '../dist/index.js';

/**
 * @typedef {{ startOffset: number, endOffset: number, count: number }} Range
 * @typedef {{ functionName: string, ranges: Range[] }} FunctionCoverage
 * @typedef {{ scriptId: string, url: string, functions: FunctionCoverage[] }} ScriptCoverage
 */

/**
 * 1 件のスクリプト（app.js）の実行記録を作る。関数の入れ子は次のとおり。
 *
 *   スクリプト全体 (0-200)
 *   ├─ renderList (10-100)
 *   │   └─ onRowClick (30-60)
 *   ├─ formatPrice (110-150)
 *   │   └─ pad (120-140)
 *   └─ unusedHelper (160-190)
 *
 * @param {{ script: number, renderList: number, onRowClick: number, formatPrice: number, pad: number, unusedHelper: number }} counts 関数ごとの実行回数
 * @returns {ScriptCoverage[]}
 */
function appScriptCoverage(counts) {
  return [
    {
      scriptId: '1',
      url: 'http://localhost:3000/assets/app.js',
      functions: [
        { functionName: '', ranges: [{ startOffset: 0, endOffset: 200, count: counts.script }] },
        {
          functionName: 'renderList',
          ranges: [{ startOffset: 10, endOffset: 100, count: counts.renderList }],
        },
        {
          functionName: 'onRowClick',
          ranges: [{ startOffset: 30, endOffset: 60, count: counts.onRowClick }],
        },
        {
          functionName: 'formatPrice',
          ranges: [{ startOffset: 110, endOffset: 150, count: counts.formatPrice }],
        },
        { functionName: 'pad', ranges: [{ startOffset: 120, endOffset: 140, count: counts.pad }] },
        {
          functionName: 'unusedHelper',
          ranges: [{ startOffset: 160, endOffset: 190, count: counts.unusedHelper }],
        },
      ],
    },
  ];
}

/** ページの読み込みで、スクリプト全体と renderList だけが 1 回ずつ実行された記録。 */
const loadedCounts = {
  script: 1,
  renderList: 1,
  onRowClick: 0,
  formatPrice: 0,
  pad: 0,
  unusedHelper: 0,
};
/** 一覧の行を 2 回押し、価格の表示が 1 回行われた記録（スクリプト全体と renderList は実行されていない）。 */
const clickedCounts = {
  script: 0,
  renderList: 0,
  onRowClick: 2,
  formatPrice: 1,
  pad: 0,
  unusedHelper: 0,
};
/** 前回の取得からどの関数も実行されていない記録。 */
const idleCounts = {
  script: 0,
  renderList: 0,
  onRowClick: 0,
  formatPrice: 0,
  pad: 0,
  unusedHelper: 0,
};

/**
 * 複数のテストケースが共有する Playwright の Page の代わりに使う模擬オブジェクトを作る。
 * 模擬にする理由: 実際のブラウザを起動せずに、カバレッジの取得のたびに違う実行記録を Fixture へ返すため。
 * 模擬の範囲: CDP の応答（取得の順に並べた実行記録とスクリプトの本文）、CDP の接続回数、
 * Page のイベント（画面の遷移・リクエスト・Page を閉じた通知）の登録と発火。
 *
 * @param {string} pageUrl
 * @param {ScriptCoverage[][]} coverageByTake カバレッジを取得するたびに、先頭から順に 1 件ずつ返す実行記録
 */
function createSharedPage(pageUrl, coverageByTake) {
  /** @type {Map<string, Set<(payload: unknown) => void>>} */
  const listeners = new Map([
    ['framenavigated', new Set()],
    ['request', new Set()],
    ['close', new Set()],
  ]);
  /** @type {{ takes: number, sessions: number, sourceReads: number }} */
  const calls = { takes: 0, sessions: 0, sourceReads: 0 };
  /** @type {Record<string, () => unknown>} */
  const responders = {
    'Profiler.takePreciseCoverage': () => {
      /** @type {ScriptCoverage[] | undefined} */
      const result = coverageByTake[calls.takes];
      assert.ok(
        result,
        `模擬の Page に ${calls.takes + 1} 回目の取得の実行記録が用意されていません`,
      );
      calls.takes++;
      return { result };
    },
    'Debugger.getScriptSource': () => {
      calls.sourceReads++;
      return { scriptSource: 'function renderList() {}' };
    },
  };
  const createSession = () => ({
    on() {},
    async send(/** @type {string} */ method) {
      return Object.hasOwn(responders, method) ? responders[method]() : {};
    },
    async detach() {},
  });
  /** @type {string} */
  let currentUrl = pageUrl;
  const mainFrame = { url: () => currentUrl };
  const page = {
    url: () => currentUrl,
    context: () => ({
      newCDPSession: async () => {
        calls.sessions++;
        return createSession();
      },
    }),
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
    calls,
    /** メインフレームが url へ遷移したことを Fixture へ伝える。 */
    navigateMainFrame(/** @type {string} */ url) {
      const set = listeners.get('framenavigated');
      assert.ok(set);
      currentUrl = url;
      for (const cb of set) cb(mainFrame);
    },
    /** Page が閉じられたことを Fixture へ伝える。 */
    close() {
      const set = listeners.get('close');
      assert.ok(set);
      for (const cb of set) cb(page);
    },
  };
}

/**
 * 一時ディレクトリにストリームの出力先を用意し、テストの終了時に環境変数と一時ディレクトリを元へ戻す。
 *
 * @param {import('node:test').TestContext} t
 * @param {Record<string, string>} extraEnv ストリームの出力先に加えて設定する環境変数
 * @returns {{ readRecords: () => Array<Record<string, any>> }}
 */
function useStream(t, extraEnv) {
  /** @type {string} */
  const tmpDir = fs.mkdtempSync(path.join(os.tmpdir(), 'pwcov-shared-page-'));
  /** @type {string} */
  const streamPath = path.join(tmpDir, 'csr.jsonl');
  /** @type {Record<string, string>} */
  const values = { PWCOV_CSR_STREAM: streamPath, ...extraEnv };
  /** @type {Array<[string, string | undefined]>} */
  const originals = Object.keys(values).map((key) => [key, process.env[key]]);
  Object.assign(process.env, values);
  t.after(() => {
    for (const [key] of originals) delete process.env[key];
    for (const [key, value] of originals.filter(([, v]) => v !== undefined)) {
      process.env[key] = value;
    }
    fs.rmSync(tmpDir, { recursive: true, force: true });
  });
  return {
    readRecords: () =>
      fs
        .readFileSync(streamPath, 'utf8')
        .split('\n')
        .filter((line) => line.length > 0)
        .map((line) => JSON.parse(line)),
  };
}

/**
 * ストリームの 1 行から、スクリプトごとの関数名の一覧を取り出す。
 *
 * @param {Record<string, any>} record
 * @returns {string[][]}
 */
function functionNamesOf(record) {
  return record.scripts.map((/** @type {ScriptCoverage} */ script) =>
    script.functions.map((fn) => fn.functionName),
  );
}

const baseTestInfo = {
  project: { name: 'Desktop Chrome', use: { baseURL: 'http://localhost:3000' } },
  file: '/repo/tests/e2e/items.spec.ts',
  column: 3,
  config: { rootDir: '/repo/tests' },
};
/** 1 件目のテストケース（一覧を表示する）の TestInfo。 */
const listTestInfo = {
  ...baseTestInfo,
  title: '一覧を表示する',
  line: 5,
  titlePath: ['e2e/items.spec.ts', '商品', '一覧を表示する'],
};
/** 2 件目のテストケース（行を押して価格を確認する）の TestInfo。 */
const priceTestInfo = {
  ...baseTestInfo,
  title: '行を押して価格を確認する',
  line: 12,
  titlePath: ['e2e/items.spec.ts', '商品', '行を押して価格を確認する'],
};
/** 3 件目のテストケース（画面を操作しない）の TestInfo。 */
const idleTestInfo = {
  ...baseTestInfo,
  title: '設定値だけを確認する',
  line: 20,
  titlePath: ['e2e/items.spec.ts', '商品', '設定値だけを確認する'],
};
/** worker 単位のフィクスチャが受け取る WorkerInfo。テストケースの位置とタイトルを持たない。 */
const workerInfo = {
  project: { name: 'Desktop Chrome', use: { baseURL: 'http://localhost:3000' } },
};

await test('複数のテストケースが共有する Page を mark で区切ると、テストケースごとに 1 行ずつ記録が書かれ、2 件目以降の行にはそのテストケースが実行した関数と、その関数の内側の関数だけが入る', async (t) => {
  const stream = useStream(t, { PWCOV_PER_TEST: '1', PWCOV_PER_TEST_ORIGINS: '' });
  const shared = createSharedPage('about:blank', [
    appScriptCoverage(loadedCounts),
    appScriptCoverage(clickedCounts),
    appScriptCoverage(idleCounts),
  ]);
  const handle = await startCoverage(shared.page);
  assert.ok(handle, 'カバレッジのハンドルが返ること');

  shared.navigateMainFrame('http://localhost:3000/items');
  await handle.mark(listTestInfo);
  await handle.mark(priceTestInfo);
  await markCoverage(handle, idleTestInfo);

  /** @type {Array<Record<string, any>>} */
  const records = stream.readRecords();
  assert.deepEqual(
    records.map((record) => record.test.titlePath),
    [
      ['商品', '一覧を表示する'],
      ['商品', '行を押して価格を確認する'],
      ['商品', '設定値だけを確認する'],
    ],
  );
  assert.deepEqual(
    functionNamesOf(records[0]),
    [['', 'renderList', 'onRowClick', 'formatPrice', 'pad', 'unusedHelper']],
    'スクリプトの 1 回目の記録には、実行されていない関数も含めて全部の関数が入ること',
  );
  assert.deepEqual(
    functionNamesOf(records[1]),
    [['onRowClick', 'formatPrice', 'pad']],
    '2 回目の記録には、実行された関数（onRowClick, formatPrice）と、実行された関数の内側の関数（pad）だけが入ること',
  );
  assert.deepEqual(
    functionNamesOf(records[2]),
    [],
    'どの関数も実行しなかったテストケースの行には、スクリプトが 1 件も入らないこと',
  );
  assert.equal(
    shared.calls.sessions,
    1,
    'mark では CDP の接続を切らず、同じ接続で計測を続けること',
  );
  assert.equal(
    shared.calls.sourceReads,
    1,
    'スクリプトの本文は 1 回目の記録のときだけ読み、mark のたびに読み直さないこと',
  );
});

await test('mark に、テストケースの位置とタイトルを持たない WorkerInfo を渡すと、ログインなどの準備中の実行はどのテストケースにも対応付けられない', async (t) => {
  const stream = useStream(t, { PWCOV_PER_TEST: '1', PWCOV_PER_TEST_ORIGINS: '' });
  const shared = createSharedPage('about:blank', [
    appScriptCoverage(loadedCounts),
    appScriptCoverage(clickedCounts),
  ]);
  const handle = await startCoverage(shared.page);
  assert.ok(handle);

  shared.navigateMainFrame('http://localhost:3000/login');
  await handle.mark(workerInfo);
  shared.navigateMainFrame('http://localhost:3000/items');
  await handle.mark(priceTestInfo);

  /** @type {Array<Record<string, any>>} */
  const records = stream.readRecords();
  assert.equal(records.length, 2);
  assert.equal(
    Object.hasOwn(records[0], 'test'),
    false,
    '準備の行にテストケースの項目が入らないこと',
  );
  assert.equal(
    Object.hasOwn(records[0], 'navigations'),
    false,
    '準備の行に開いた画面が入らないこと',
  );
  assert.deepEqual(records[1].test.titlePath, ['商品', '行を押して価格を確認する']);
  assert.deepEqual(
    records[1].navigations,
    [{ path: '/items', count: 1 }],
    '準備中に開いたログイン画面が、後続のテストケースの開いた画面に入らないこと',
  );
});

await test('共有する Page で、画面を遷移せずに操作だけを行ったテストケースには、テストケースの開始時に表示されていた画面が 1 回記録され、何も実行しなかったテストケースには画面が記録されない', async (t) => {
  const stream = useStream(t, { PWCOV_PER_TEST: '1', PWCOV_PER_TEST_ORIGINS: '' });
  const shared = createSharedPage('about:blank', [
    appScriptCoverage(loadedCounts),
    appScriptCoverage(clickedCounts),
    appScriptCoverage(idleCounts),
  ]);
  const handle = await startCoverage(shared.page);
  assert.ok(handle);

  shared.navigateMainFrame('http://localhost:3000/items?sort=price');
  await handle.mark(listTestInfo);
  await handle.mark(priceTestInfo);
  await handle.mark(idleTestInfo);

  /** @type {Array<Record<string, any>>} */
  const records = stream.readRecords();
  assert.deepEqual(records[0].navigations, [{ path: '/items', count: 1 }]);
  assert.deepEqual(
    records[1].navigations,
    [{ path: '/items', count: 1 }],
    '遷移していなくても、関数を実行したテストケースには開始時の画面が記録されること',
  );
  assert.equal(
    Object.hasOwn(records[2], 'navigations'),
    false,
    '何も実行しなかったテストケースには、表示されていただけの画面が記録されないこと',
  );
});

await test('stopCoverage で計測を終えた Page に対して startCoverage をもう一度呼ぶと、新しい CDP の接続で計測を始め直せる', async (t) => {
  const stream = useStream(t, { PWCOV_PER_TEST: '1', PWCOV_PER_TEST_ORIGINS: '' });
  const shared = createSharedPage('http://localhost:3000/items', [
    appScriptCoverage(loadedCounts),
    appScriptCoverage(clickedCounts),
  ]);

  const firstHandle = await startCoverage(shared.page);
  assert.ok(firstHandle);
  await stopCoverage(firstHandle, listTestInfo);
  const secondHandle = await startCoverage(shared.page);
  assert.ok(secondHandle);
  await stopCoverage(secondHandle, priceTestInfo);

  assert.notEqual(secondHandle, firstHandle, '2 回目の startCoverage は新しいハンドルを返すこと');
  assert.equal(shared.calls.sessions, 2, '2 回目の startCoverage は CDP へ接続し直すこと');
  /** @type {Array<Record<string, any>>} */
  const records = stream.readRecords();
  assert.deepEqual(
    records.map((record) => record.test.titlePath),
    [
      ['商品', '一覧を表示する'],
      ['商品', '行を押して価格を確認する'],
    ],
  );
  assert.deepEqual(
    functionNamesOf(records[1]),
    [['', 'renderList', 'onRowClick', 'formatPrice', 'pad', 'unusedHelper']],
    '新しい接続の 1 回目の記録には、全部の関数が入ること',
  );
});

await test('trackSharedPage で登録した Page は、自動フィクスチャによってテストケースの終了時に区切られ、最初のテストケースより前の実行はどのテストケースにも対応付けられない', async (t) => {
  const stream = useStream(t, { PWCOV_PER_TEST: '1', PWCOV_PER_TEST_ORIGINS: '' });
  const shared = createSharedPage('about:blank', [
    appScriptCoverage(loadedCounts),
    appScriptCoverage(clickedCounts),
    appScriptCoverage(clickedCounts),
  ]);
  t.after(() => shared.close());
  const [runFixture] = sharedPageCoverageFixture.pwcovSharedPageCoverage;

  // beforeAll でログインしてから、2 件のテストケースが同じ Page を使う流れ。
  const handle = await trackSharedPage(shared.page);
  assert.ok(handle);
  shared.navigateMainFrame('http://localhost:3000/login');
  await runFixture(
    {},
    async () => {
      shared.navigateMainFrame('http://localhost:3000/items');
    },
    listTestInfo,
  );
  await runFixture({}, async () => {}, priceTestInfo);

  /** @type {Array<Record<string, any>>} */
  const records = stream.readRecords();
  assert.equal(records.length, 3);
  assert.equal(
    Object.hasOwn(records[0], 'test'),
    false,
    '最初のテストケースより前の実行（ログイン）の行に、テストケースの項目が入らないこと',
  );
  assert.deepEqual(records[1].test.titlePath, ['商品', '一覧を表示する']);
  assert.deepEqual(records[1].navigations, [{ path: '/items', count: 1 }]);
  assert.deepEqual(records[2].test.titlePath, ['商品', '行を押して価格を確認する']);
  assert.equal(
    shared.calls.takes,
    3,
    '2 件目のテストケースの開始時には、準備の行を書くための取得を行わないこと',
  );
});

await test('trackSharedPage で登録した Page が閉じられた後は、自動フィクスチャがその Page のカバレッジを取得しない', async (t) => {
  const stream = useStream(t, { PWCOV_PER_TEST: '1', PWCOV_PER_TEST_ORIGINS: '' });
  const shared = createSharedPage('http://localhost:3000/items', [
    appScriptCoverage(loadedCounts),
    appScriptCoverage(clickedCounts),
  ]);
  const [runFixture] = sharedPageCoverageFixture.pwcovSharedPageCoverage;

  await trackSharedPage(shared.page);
  await runFixture({}, async () => {}, listTestInfo);
  shared.close();
  await runFixture({}, async () => {}, priceTestInfo);

  assert.equal(
    shared.calls.takes,
    2,
    '閉じる前の 2 回（準備の行と 1 件目のテストケース）だけ取得すること',
  );
  assert.equal(stream.readRecords().length, 2);
});

await test('perTest が有効でないとき、trackSharedPage で登録した Page の記録はテストケースの項目なしで書かれ、準備の行を書くための取得は行われない', async (t) => {
  const stream = useStream(t, {});
  const shared = createSharedPage('http://localhost:3000/items', [
    appScriptCoverage(loadedCounts),
    appScriptCoverage(clickedCounts),
  ]);
  t.after(() => shared.close());
  const [runFixture] = sharedPageCoverageFixture.pwcovSharedPageCoverage;

  await trackSharedPage(shared.page);
  await runFixture({}, async () => {}, listTestInfo);
  await runFixture({}, async () => {}, priceTestInfo);

  /** @type {Array<Record<string, any>>} */
  const records = stream.readRecords();
  assert.equal(shared.calls.takes, 2, 'テストケースの終了時の 2 回だけ取得すること');
  assert.deepEqual(
    records.map((record) => Object.keys(record).toSorted()),
    [
      ['env', 'playwrightProject', 'scripts'],
      ['env', 'playwrightProject', 'scripts'],
    ],
  );
});

await test('perTest の minMeasuredRatio は、finalize の引数に警告のしきい値として渡され、指定しない場合は引数に入らない', () => {
  /** @type {string[]} */
  const withRatio = buildFinalizeArgs({
    options: { rootDir: '/repo', perTest: { minMeasuredRatio: 0 } },
    csrStreamPath: '/repo/.pwcov/csr-local.jsonl.gz',
    shard: null,
  });
  /** @type {string[]} */
  const withoutRatio = buildFinalizeArgs({
    options: { rootDir: '/repo', perTest: true },
    csrStreamPath: '/repo/.pwcov/csr-local.jsonl.gz',
    shard: null,
  });

  assert.deepEqual(
    withRatio.slice(
      withRatio.indexOf('--per-test-min-measured-ratio'),
      withRatio.indexOf('--per-test-min-measured-ratio') + 2,
    ),
    ['--per-test-min-measured-ratio', '0'],
  );
  assert.equal(withoutRatio.includes('--per-test-min-measured-ratio'), false);
});
