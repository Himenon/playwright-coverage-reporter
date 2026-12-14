import { createHash } from 'node:crypto';
import {
  appendFileSync,
  closeSync,
  existsSync,
  mkdirSync,
  openSync,
  writeFileSync,
  writeSync,
} from 'node:fs';
import { dirname, extname, join, relative, resolve } from 'node:path';
import { constants as zlibConstants, crc32, createDeflateRaw, type DeflateRaw } from 'node:zlib';
import { test as base, expect } from '@playwright/test';
import type {
  BrowserContext,
  CDPSession,
  Fixtures,
  Frame,
  Page,
  Request,
  TestInfo,
} from '@playwright/test';
import type {
  BrowserCoverageOptions,
  ScriptSourceMode,
  StreamNavigation,
  StreamRecord,
  StreamRequest,
  StreamTest,
  V8Function,
  V8ScriptCoverage,
} from './types.js';

/**
 * Test context metadata passed to `stopCoverage(handle, testInfo)` or `contextHandle.stop(testInfo)`.
 *
 * You can pass Playwright's `TestInfo` directly. In worker-scoped fixtures where `TestInfo` is not
 * available, pass `{ project: workerInfo.project, title: '...', file: import.meta.url }` so
 * diagnostic warnings (such as 0 collected scripts) can display the test or fixture name.
 */
export type CoverageTestInfo = Pick<TestInfo, 'project'> & {
  /** Optional test or worker-fixture name shown in `[pwcov]` diagnostic warnings. */
  title?: string;
  /** Optional test file path shown alongside `title` in `[pwcov]` diagnostic warnings. */
  file?: string;
  /**
   * Fields below are read only when `perTest` is enabled, to identify the test case of a
   * coverage record. Passing Playwright's `TestInfo` provides all of them. Without `titlePath`
   * and `file` (e.g. a worker-scoped fixture) the record is stored without a test case.
   */
  titlePath?: string[];
  line?: number;
  column?: number;
  tags?: string[];
  annotations?: Array<{ type: string; description?: string }>;
  config?: { rootDir: string };
};

/**
 * Per-page / per-context browser coverage options (`detailed`, `sourceMode`).
 * Overrides reporter-level `browser` settings when explicitly provided.
 */
export type StartCoverageOptions = BrowserCoverageOptions;

/**
 * Opaque handle returned by `startCoverage(page, options?)` and passed to `stopCoverage(handles, testInfo)`.
 */
export interface CoverageHandle {
  cdp: CDPSession;
  page: Page;
  scriptMeta: Map<string, { url: string; sourceMapUrl?: string }>;
  detailed: boolean;
  sourceMode: ScriptSourceMode;
  /** Main-frame navigations keyed by `<origin>|<pathname>` (filled only when `perTest` is enabled). */
  navigations: Map<string, number>;
  /** fetch/XHR requests keyed by `<METHOD> <origin>|<pathname>` (filled only when `perTest` is enabled). */
  requests: Map<string, number>;
  /** Removes the page listeners registered for per-test recording. */
  detachPerTestListeners: () => void;
  /**
   * Writes the coverage, opened screens and called APIs collected since the previous `mark`
   * (or since `startCoverage`) as one record, then keeps collecting on the same CDP session.
   * Pass Playwright's `TestInfo` to store the record for that test case. Pass `workerInfo`
   * (no `titlePath` / `file`) to store it without a test case, e.g. for the login steps of a
   * worker-scoped fixture.
   */
  mark: (testInfo: CoverageTestInfo) => Promise<void>;
  /** Script IDs whose complete function list this handle has already written. */
  emittedScriptIds: Set<string>;
  /** Source hash and source map URL per script ID, so `mark` does not read script sources again. */
  scriptSources: Map<string, { sourceHash?: string; sourceMapUrl?: string }>;
  /** State of the span between two records of this handle. */
  segment: {
    /** True once the main frame navigated in the current span. */
    navigated: boolean;
    /** `<origin>|<pathname>` of the main frame when the current span began (set by `mark`). */
    startKey?: string;
  };
  /** True once `mark` or `stopCoverage` wrote (or tried to write) a record of this handle. */
  flushed: boolean;
  /** True after `stopCoverage` detached the CDP session. */
  stopped: boolean;
}

/**
 * Handle returned by `startContextCoverage(context, options?)` that tracks pages inside a custom BrowserContext.
 * Prefer `await handle.newPage()` or `await handle.track(page)` so coverage is guaranteed to start
 * BEFORE `page.goto(...)` executes scripts.
 */
export interface ContextCoverageHandle {
  /** Creates a new page in the context and awaits CDP coverage attachment before returning it. */
  newPage: () => Promise<Page>;
  /** Explicitly attaches CDP coverage to an existing page and awaits readiness. */
  track: (page: Page) => Promise<CoverageHandle | null>;
  /**
   * Writes one record for everything the tracked pages collected since the previous `mark`,
   * and keeps collecting. See `CoverageHandle.mark`.
   */
  mark: (testInfo: CoverageTestInfo) => Promise<void>;
  /** Waits for any pending attachments, collects coverage from all tracked pages, and writes JSONL. */
  stop: (testInfo: CoverageTestInfo) => Promise<void>;
}

interface WorkerGzipWriter {
  fd: number;
  deflate: DeflateRaw;
  writePos: number;
  crc: number;
  uncompressedSize: number;
  chain: Promise<void>;
}

const GZIP_HEADER = Buffer.from([0x1f, 0x8b, 0x08, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xff]);
const SCRIPT_EXTENSIONS = new Set(['.js', '.mjs', '.cjs', '.ts', '.tsx', '.jsx']);

const emittedScriptKeys = new Set<string>();
const emittedMapKeys = new Set<string>();
const fetchedScriptCache = new Map<
  string,
  { source: string; sourceHash: string; sourceMapUrl?: string }
>();
const workerGzipWriters = new Map<string, WorkerGzipWriter>();
const pageCoveragePromises = new WeakMap<Page, Promise<CoverageHandle | null>>();
/** Handles registered by `trackSharedPage`: pages shared by several test cases of this worker. */
const sharedPageHandles = new Set<CoverageHandle>();
let exitHookRegistered = false;
let missingTitleHintShown = false;

function isPerTestEnabled(): boolean {
  return process.env.PWCOV_PER_TEST === '1';
}

/** Returns `<origin>|<pathname>` for http(s) URLs. Query string and fragment are never kept. */
function toOriginPathKey(rawUrl: string): string | undefined {
  try {
    const u = new URL(rawUrl);
    if (u.protocol !== 'http:' && u.protocol !== 'https:') {
      return undefined;
    }
    return `${u.origin}|${u.pathname}`;
  } catch {
    return undefined;
  }
}

/** Splits a key built by `toOriginPathKey` back into its origin and pathname. */
function splitOriginPathKey(key: string): { origin: string; path: string } {
  const sep = key.indexOf('|');
  return { origin: key.slice(0, sep), path: key.slice(sep + 1) };
}

function compareEntryKeys(a: [string, number], b: [string, number]): number {
  return a[0].localeCompare(b[0]);
}

function incrementCount(counts: Map<string, number>, key: string): void {
  counts.set(key, (counts.get(key) ?? 0) + 1);
}

/**
 * Registers page listeners that count main-frame navigations and fetch/XHR requests.
 * Returns the function that removes the listeners.
 */
function attachPerTestListeners(
  page: Page,
  navigations: Map<string, number>,
  requests: Map<string, number>,
  segment: { navigated: boolean },
): () => void {
  const onNavigated = (frame: Frame): void => {
    if (frame !== page.mainFrame()) {
      return;
    }
    segment.navigated = true;
    const key = toOriginPathKey(frame.url());
    if (key) {
      incrementCount(navigations, key);
    }
  };
  const onRequest = (request: Request): void => {
    const type = request.resourceType();
    if (type !== 'fetch' && type !== 'xhr') {
      return;
    }
    const key = toOriginPathKey(request.url());
    if (key) {
      incrementCount(requests, `${request.method().toUpperCase()} ${key}`);
    }
  };
  page.on('framenavigated', onNavigated);
  page.on('request', onRequest);
  return (): void => {
    page.off('framenavigated', onNavigated);
    page.off('request', onRequest);
  };
}

/**
 * Origins whose navigations and requests are recorded: the project's `use.baseURL` origin plus
 * `perTest.origins`. `undefined` means "record every http(s) origin".
 */
function resolveRecordedOrigins(testInfo: CoverageTestInfo): Set<string> | undefined {
  const origins = new Set<string>();
  const baseURL = testInfo.project?.use?.baseURL;
  if (typeof baseURL === 'string' && baseURL.length > 0) {
    try {
      origins.add(new URL(baseURL).origin);
    } catch {
      // Ignore malformed baseURL.
    }
  }
  for (const raw of (process.env.PWCOV_PER_TEST_ORIGINS ?? '').split(',')) {
    const trimmed = raw.trim();
    if (!trimmed) {
      continue;
    }
    try {
      origins.add(new URL(trimmed).origin);
    } catch {
      // Ignore malformed origin entries.
    }
  }
  return origins.size > 0 ? origins : undefined;
}

/** Builds the test case identity of a stream record, or `undefined` when it cannot be identified. */
function buildStreamTest(testInfo: CoverageTestInfo): StreamTest | undefined {
  if (!testInfo.file || !testInfo.titlePath || testInfo.titlePath.length < 2) {
    return undefined;
  }
  const rootDir = testInfo.config?.rootDir;
  const file = (rootDir ? relative(rootDir, testInfo.file) : testInfo.file).replaceAll('\\', '/');
  const test: StreamTest = {
    file,
    line: testInfo.line,
    column: testInfo.column,
    // `testInfo.titlePath` starts with the test file name: keep the describe titles and the test title.
    titlePath: testInfo.titlePath.slice(1),
  };
  if (testInfo.tags && testInfo.tags.length > 0) {
    test.tags = [...testInfo.tags];
  }
  if (testInfo.annotations && testInfo.annotations.length > 0) {
    test.annotations = testInfo.annotations.map(
      (a: { type: string; description?: string }): { type: string; description?: string } => ({
        type: a.type,
        description: a.description,
      }),
    );
  }
  return test;
}

/** Sums the per-page counters of all handles, keeping only the recorded origins. */
function collectPerTestCounts(
  handles: CoverageHandle[],
  origins: Set<string> | undefined,
  executedHandles: Set<CoverageHandle>,
): { navigations: StreamNavigation[]; requests: StreamRequest[] } {
  const navigationCounts = new Map<string, number>();
  const requestCounts = new Map<string, number>();
  for (const h of handles) {
    const visits = new Map<string, number>(h.navigations);
    // A page shared by several test cases may already show a screen when the test case begins.
    // When the test case executed code there without navigating, that screen counts as opened once.
    if (h.segment.startKey && !h.segment.navigated && executedHandles.has(h)) {
      visits.set(h.segment.startKey, 1);
    }
    for (const [key, count] of visits) {
      const { origin, path } = splitOriginPathKey(key);
      if (!origins || origins.has(origin)) {
        navigationCounts.set(path, (navigationCounts.get(path) ?? 0) + count);
      }
    }
    for (const [key, count] of h.requests) {
      const space = key.indexOf(' ');
      const method = key.slice(0, space);
      const { origin, path } = splitOriginPathKey(key.slice(space + 1));
      if (!origins || origins.has(origin)) {
        const methodPath = `${method} ${path}`;
        requestCounts.set(methodPath, (requestCounts.get(methodPath) ?? 0) + count);
      }
    }
  }
  const navigationEntries: [string, number][] = [...navigationCounts.entries()];
  navigationEntries.sort(compareEntryKeys);
  const navigations: StreamNavigation[] = navigationEntries.map(
    ([path, count]: [string, number]): StreamNavigation => ({ path, count }),
  );
  const requestEntries: [string, number][] = [...requestCounts.entries()];
  requestEntries.sort(compareEntryKeys);
  const requests: StreamRequest[] = requestEntries.map(
    ([methodPath, count]: [string, number]): StreamRequest => {
      const space = methodPath.indexOf(' ');
      return { method: methodPath.slice(0, space), path: methodPath.slice(space + 1), count };
    },
  );
  return { navigations, requests };
}

function getBaseStreamPath(): string {
  return process.env.PWCOV_CSR_STREAM || resolve(process.cwd(), '.pwcov', 'csr-stream.jsonl');
}

function resolveTargetStreamPath(basePath: string): string {
  if (
    !process.env.PWCOV_CSR_PER_WORKER_BASE ||
    basePath !== process.env.PWCOV_CSR_PER_WORKER_BASE
  ) {
    return basePath;
  }
  if (basePath.endsWith('.jsonl.gz')) {
    return `${basePath.slice(0, -'.jsonl.gz'.length)}.worker-${process.pid}.jsonl.gz`;
  }
  if (basePath.endsWith('.jsonl')) {
    return `${basePath.slice(0, -'.jsonl'.length)}.worker-${process.pid}.jsonl`;
  }
  return `${basePath}.worker-${process.pid}`;
}

function ensureExitCleanup(): void {
  if (exitHookRegistered) {
    return;
  }
  exitHookRegistered = true;
  process.once('exit', () => {
    for (const writer of workerGzipWriters.values()) {
      try {
        closeSync(writer.fd);
      } catch {
        // Ignore already-closed descriptors on process exit.
      }
    }
    workerGzipWriters.clear();
  });
}

function getOrCreateWorkerGzipWriter(targetPath: string): WorkerGzipWriter {
  const existing = workerGzipWriters.get(targetPath);
  if (existing) {
    if (existsSync(targetPath)) {
      return existing;
    }
    try {
      closeSync(existing.fd);
    } catch {
      // Ignore already-closed descriptor.
    }
    workerGzipWriters.delete(targetPath);
  }

  ensureExitCleanup();
  mkdirSync(dirname(targetPath), { recursive: true });
  const fd = openSync(targetPath, 'w');
  writeSync(fd, GZIP_HEADER, 0, GZIP_HEADER.length, 0);

  const deflate = createDeflateRaw();
  const writer: WorkerGzipWriter = {
    fd,
    deflate,
    writePos: GZIP_HEADER.length,
    crc: 0,
    uncompressedSize: 0,
    chain: Promise.resolve(),
  };

  deflate.on('data', (chunk: Buffer) => {
    writeSync(writer.fd, chunk, 0, chunk.length, writer.writePos);
    writer.writePos += chunk.length;
  });

  workerGzipWriters.set(targetPath, writer);
  return writer;
}

function appendContinuousGzipLine(targetPath: string, line: string): Promise<void> {
  const writer = getOrCreateWorkerGzipWriter(targetPath);
  const next = writer.chain.then(async () => {
    const buf = Buffer.from(line, 'utf8');
    writer.crc = crc32(buf, writer.crc);
    writer.uncompressedSize = (writer.uncompressedSize + buf.length) >>> 0;
    writer.deflate.write(buf);
    await new Promise<void>((resolveFlush) => {
      writer.deflate.flush(zlibConstants.Z_SYNC_FLUSH, () => {
        resolveFlush();
      });
    });

    // Write RFC 1951 empty final block (0x03 0x00) + RFC 1952 trailer (CRC32 + ISIZE) at writePos
    // without advancing writePos, so the file on disk is always a valid single-member .gz file
    // and subsequent records continue the same LZ77 compression window seamlessly.
    const footer = Buffer.allocUnsafe(10);
    footer[0] = 0x03;
    footer[1] = 0x00;
    footer.writeUInt32LE(writer.crc >>> 0, 2);
    footer.writeUInt32LE(writer.uncompressedSize >>> 0, 6);
    writeSync(writer.fd, footer, 0, footer.length, writer.writePos);
  });
  writer.chain = next.catch(() => {});
  return next;
}

function resolveCoverageOptions(options?: StartCoverageOptions): {
  detailed: boolean;
  sourceMode: ScriptSourceMode;
} {
  let detailed = true;
  if (options?.detailed !== undefined) {
    detailed = options.detailed;
  } else if (process.env.PWCOV_BROWSER_DETAILED !== undefined) {
    detailed = process.env.PWCOV_BROWSER_DETAILED !== 'false';
  }

  let sourceMode: ScriptSourceMode = 'debugger';
  const envMode = process.env.PWCOV_BROWSER_SOURCE_MODE;
  if (options?.sourceMode) {
    sourceMode = options.sourceMode;
  } else if (envMode === 'debugger' || envMode === 'fetch' || envMode === 'disk') {
    sourceMode = envMode;
  }

  return { detailed, sourceMode };
}

function claimOnce(
  inMem: Set<string>,
  baseStreamPath: string,
  subDir: string,
  key: string,
): boolean {
  const streamDir = dirname(baseStreamPath);
  const memKey = `${streamDir}|${key}`;
  if (inMem.has(memKey)) {
    return false;
  }
  inMem.add(memKey);

  const markerDir = join(streamDir, subDir);
  const markerKey = createHash('sha256').update(key).digest('hex').slice(0, 24);
  const markerPath = join(markerDir, markerKey);
  try {
    mkdirSync(markerDir, { recursive: true });
    writeFileSync(markerPath, '', { flag: 'wx' });
    return true;
  } catch {
    return false;
  }
}

function extractSourceMappingURL(src: string): string | undefined {
  const tail = src.length > 4096 ? src.slice(-4096) : src;
  const idx = tail.lastIndexOf('sourceMappingURL=');
  if (idx < 0) {
    return undefined;
  }
  let rest = tail.slice(idx + 'sourceMappingURL='.length);
  const nl = rest.search(/[\r\n]/);
  if (nl >= 0) {
    rest = rest.slice(0, nl);
  }
  rest = rest.replace(/\*\/\s*$/, '').trim();
  return rest || undefined;
}

function shouldFetchScriptUrl(scriptUrl: string, pageUrl: string): boolean {
  if (!scriptUrl.startsWith('http://') && !scriptUrl.startsWith('https://')) {
    return false;
  }
  try {
    const u = new URL(scriptUrl);
    if (pageUrl.startsWith('http://') || pageUrl.startsWith('https://')) {
      const p = new URL(pageUrl);
      if (u.origin === p.origin && u.pathname === p.pathname) {
        return false;
      }
    }
    const ext = extname(u.pathname).toLowerCase();
    if (ext === '.html' || ext === '.htm') {
      return false;
    }
    if (SCRIPT_EXTENSIONS.has(ext) || u.pathname.startsWith('/@')) {
      return true;
    }
  } catch {
    return false;
  }
  return false;
}

async function fetchExternalScript(
  scriptUrl: string,
): Promise<{ source: string; sourceMapUrl?: string } | undefined> {
  try {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 3000);
    try {
      const res = await fetch(scriptUrl, { signal: controller.signal });
      if (!res.ok) {
        return undefined;
      }
      const contentType = (res.headers.get('content-type') || '').toLowerCase();
      if (contentType.includes('text/html')) {
        return undefined;
      }
      const source = await res.text();
      const headerMap = res.headers.get('sourcemap') || res.headers.get('x-sourcemap') || undefined;
      const sourceMapUrl = headerMap?.trim() || extractSourceMappingURL(source);
      return { source, sourceMapUrl };
    } finally {
      clearTimeout(timer);
    }
  } catch {
    return undefined;
  }
}

async function fetchExternalSourceMap(
  scriptUrl: string,
  sourceMapUrl: string | undefined,
): Promise<string | undefined> {
  if (!sourceMapUrl || sourceMapUrl.startsWith('data:')) {
    return undefined;
  }
  if (!scriptUrl.startsWith('http://') && !scriptUrl.startsWith('https://')) {
    return undefined;
  }
  try {
    const resolved = new URL(sourceMapUrl, scriptUrl).toString();
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 3000);
    try {
      const res = await fetch(resolved, { signal: controller.signal });
      if (!res.ok) return undefined;
      const text = await res.text();
      if (text.trimStart().startsWith('{')) {
        return text;
      }
    } finally {
      clearTimeout(timer);
    }
  } catch {
    // External .map may not be served over HTTP (e.g. private disk .map); Go engine falls back to buildDir/staticDirs.
  }
  return undefined;
}

/**
 * Starts V8 precise coverage collection via CDP on an arbitrary Playwright `Page`.
 * Call `stopCoverage([handle], testInfo)` BEFORE closing the page/context.
 * Pass `{ sourceMode: 'fetch' | 'disk', detailed: false }` (or configure `browser` in `withCoverageReporter`)
 * to skip `Debugger.enable` and/or use lightweight function-level V8 coverage.
 * Safe to call multiple times for the same page: concurrent callers await the same attachment.
 * After `stopCoverage`, calling it again for the same page attaches a new CDP session and starts over.
 * Returns `null` on non-Chromium browsers (Firefox / WebKit).
 */
export function startCoverage(
  page: Page,
  options?: StartCoverageOptions,
): Promise<CoverageHandle | null> {
  const existing = pageCoveragePromises.get(page);
  if (existing) {
    return existing;
  }
  const { detailed, sourceMode } = resolveCoverageOptions(options);
  const promise = (async (): Promise<CoverageHandle | null> => {
    try {
      const cdp = await page.context().newCDPSession(page);
      const scriptMeta = new Map<string, { url: string; sourceMapUrl?: string }>();
      const navigations = new Map<string, number>();
      const requests = new Map<string, number>();
      const segment: CoverageHandle['segment'] = { navigated: false };
      const detachPerTestListeners = isPerTestEnabled()
        ? attachPerTestListeners(page, navigations, requests, segment)
        : (): void => {};

      if (sourceMode === 'debugger') {
        cdp.on(
          'Debugger.scriptParsed',
          (event: { scriptId: string; url?: string; sourceMapURL?: string }) => {
            if (event.url) {
              scriptMeta.set(event.scriptId, {
                url: event.url,
                sourceMapUrl: event.sourceMapURL || undefined,
              });
            }
          },
        );
        await cdp.send('Debugger.enable');
      }

      await cdp.send('Profiler.enable');
      await cdp.send('Profiler.startPreciseCoverage', {
        callCount: true,
        detailed,
      });

      const handle: CoverageHandle = {
        cdp,
        page,
        scriptMeta,
        detailed,
        sourceMode,
        navigations,
        requests,
        detachPerTestListeners,
        mark: (testInfo: CoverageTestInfo): Promise<void> => markCoverage(handle, testInfo),
        emittedScriptIds: new Set<string>(),
        scriptSources: new Map<string, { sourceHash?: string; sourceMapUrl?: string }>(),
        segment,
        flushed: false,
        stopped: false,
      };
      return handle;
    } catch {
      pageCoveragePromises.delete(page);
      // Non-Chromium browsers (Firefox / WebKit) do not support CDP V8 coverage.
      return null;
    }
  })();
  pageCoveragePromises.set(page, promise);
  return promise;
}

/**
 * Returns the functions a follow-up record of an already written script has to carry: every
 * function that ran since the previous record, plus every function nested inside one of them.
 *
 * `Profiler.takePreciseCoverage` resets the counters, so a later record of the same script
 * lists mostly functions with count 0. A function is dropped only when its own count and the
 * count of every enclosing function are 0: no kept range then spans its bytes, so the Go merger
 * adds nothing for those bytes, exactly as it would for the explicit zeros.
 */
function selectExecutedFunctions(functions: V8Function[]): V8Function[] {
  const order: number[] = [];
  for (let i = 0; i < functions.length; i++) {
    if (functions[i].ranges.length > 0) {
      order.push(i);
    }
  }
  // Outer functions first: by start offset, then widest first.
  order.sort((a: number, b: number): number => {
    const ra = functions[a].ranges[0];
    const rb = functions[b].ranges[0];
    return ra.startOffset - rb.startOffset || rb.endOffset - ra.endOffset;
  });
  const keep = new Set<number>();
  const enclosing: Array<{ end: number; executed: boolean }> = [];
  for (const i of order) {
    const r0 = functions[i].ranges[0];
    while (enclosing.length > 0 && enclosing[enclosing.length - 1].end <= r0.startOffset) {
      enclosing.pop();
    }
    const insideExecuted = enclosing.length > 0 && enclosing[enclosing.length - 1].executed;
    const executed = insideExecuted || r0.count > 0;
    if (executed) {
      keep.add(i);
    }
    enclosing.push({ end: r0.endOffset, executed });
  }
  return functions.filter((_fn: V8Function, i: number): boolean => keep.has(i));
}

async function collectFromSession(
  tracked: CoverageHandle,
  baseStreamPath: string,
  detach: boolean,
): Promise<{ scripts: V8ScriptCoverage[]; ok: boolean; executed: boolean }> {
  try {
    const pageUrl = tracked.page.url();
    const { result } = (await tracked.cdp.send('Profiler.takePreciseCoverage')) as {
      result: V8ScriptCoverage[];
    };
    const enriched: V8ScriptCoverage[] = [];
    let executed = false;
    for (const sc of result) {
      if (
        !sc.url ||
        sc.url.startsWith('node:') ||
        sc.url.startsWith('extensions::') ||
        sc.url.startsWith('chrome-extension://') ||
        sc.url.startsWith('devtools://') ||
        sc.url.startsWith('chrome://') ||
        sc.url.startsWith('chrome-error://') ||
        sc.url.startsWith('wasm://')
      ) {
        continue;
      }

      // The first record of a script carries its complete function list. Later records of the
      // same handle (after `mark`) carry only what ran since, and skip scripts where nothing ran.
      let functions: V8Function[] = sc.functions;
      if (tracked.emittedScriptIds.has(sc.scriptId)) {
        functions = selectExecutedFunctions(sc.functions);
        if (functions.length === 0) {
          continue;
        }
        executed = true;
      } else if (tracked.flushed && !executed) {
        executed = sc.functions.some(
          (fn: V8Function): boolean => fn.ranges.length > 0 && fn.ranges[0].count > 0,
        );
      }
      tracked.emittedScriptIds.add(sc.scriptId);

      let source: string | undefined;
      let sourceHash: string | undefined;
      let mapUrl: string | undefined;

      const known = tracked.scriptSources.get(sc.scriptId);
      if (known) {
        sourceHash = known.sourceHash;
        mapUrl = known.sourceMapUrl;
      } else if (tracked.sourceMode === 'debugger') {
        const meta = tracked.scriptMeta.get(sc.scriptId);
        mapUrl = meta?.sourceMapUrl;
        try {
          const res = (await tracked.cdp.send('Debugger.getScriptSource', {
            scriptId: sc.scriptId,
          })) as { scriptSource?: string };
          if (res.scriptSource) {
            sourceHash = createHash('sha256').update(res.scriptSource).digest('hex').slice(0, 16);
            if (!mapUrl) {
              mapUrl = extractSourceMappingURL(res.scriptSource);
            }
            if (
              claimOnce(
                emittedScriptKeys,
                baseStreamPath,
                '.source-markers',
                `${sc.url}|${sourceHash}`,
              )
            ) {
              source = res.scriptSource;
            }
          }
        } catch {
          // Script source may be resolved from local disk by the Go engine.
        }
      } else if (tracked.sourceMode === 'fetch' && shouldFetchScriptUrl(sc.url, pageUrl)) {
        let entry = fetchedScriptCache.get(sc.url);
        if (!entry) {
          const fetched = await fetchExternalScript(sc.url);
          if (fetched) {
            const hash = createHash('sha256').update(fetched.source).digest('hex').slice(0, 16);
            entry = {
              source: fetched.source,
              sourceHash: hash,
              sourceMapUrl: fetched.sourceMapUrl,
            };
            fetchedScriptCache.set(sc.url, entry);
          }
        }
        if (entry) {
          sourceHash = entry.sourceHash;
          mapUrl = entry.sourceMapUrl;
          if (
            claimOnce(
              emittedScriptKeys,
              baseStreamPath,
              '.source-markers',
              `${sc.url}|${sourceHash}`,
            )
          ) {
            source = entry.source;
          }
        }
      }

      tracked.scriptSources.set(sc.scriptId, { sourceHash, sourceMapUrl: mapUrl });

      let sourceMapRaw: string | undefined;
      if (!known && mapUrl && !mapUrl.startsWith('data:')) {
        const mapKey = `${sc.url}|${sourceHash ?? ''}|${mapUrl}`;
        if (claimOnce(emittedMapKeys, baseStreamPath, '.map-markers', mapKey)) {
          sourceMapRaw = await fetchExternalSourceMap(sc.url, mapUrl);
        }
      }

      enriched.push({
        scriptId: sc.scriptId,
        url: sc.url,
        functions,
        source,
        sourceHash,
        sourceMapUrl: mapUrl,
        sourceMapRaw,
      });
    }
    if (detach) {
      await tracked.cdp.detach().catch(() => {});
    }
    return { scripts: enriched, ok: true, executed };
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);
    console.warn(
      `[pwcov] Failed to collect CDP coverage from page (${tracked.page.url()}): ${msg}`,
    );
    return { scripts: [], ok: false, executed: false };
  }
}

function shouldWarnZeroScripts(pageUrl: string, testInfo: CoverageTestInfo): boolean {
  if (!pageUrl || pageUrl === 'about:blank') {
    return false;
  }
  let parsed: URL;
  try {
    parsed = new URL(pageUrl);
  } catch {
    return false;
  }
  if (parsed.protocol !== 'http:' && parsed.protocol !== 'https:') {
    return false;
  }
  const baseURL = testInfo.project?.use?.baseURL;
  if (typeof baseURL === 'string' && baseURL.length > 0) {
    try {
      if (new URL(baseURL).origin !== parsed.origin) {
        return false;
      }
    } catch {
      // Ignore malformed baseURL.
    }
  }
  return true;
}

function formatTestContext(testInfo: CoverageTestInfo): string {
  const parts: string[] = [];
  if (testInfo.title) {
    parts.push(`"${testInfo.title}"`);
  }
  if (testInfo.file) {
    parts.push(`(${testInfo.file})`);
  }
  return parts.length > 0 ? ` in test ${parts.join(' ')}` : '';
}

function formatMissingTitleHint(testInfo: CoverageTestInfo): string {
  if (testInfo.title || missingTitleHintShown) {
    return '';
  }
  missingTitleHintShown = true;
  return ' Pass `title` (and optionally `file`) in `testInfo` to display the test name.';
}

type CoverageHandleInput =
  | CoverageHandle
  | Array<CoverageHandle | null | undefined>
  | null
  | undefined;

function toHandleList(handles: CoverageHandleInput): CoverageHandle[] {
  const list = Array.isArray(handles) ? handles : handles ? [handles] : [];
  return list.filter((h): h is CoverageHandle => Boolean(h) && !h?.stopped);
}

/**
 * Takes the coverage collected by the handles since their previous record and writes it as one
 * stream record. With `detach`, the CDP sessions are closed afterwards (`stopCoverage`);
 * without it, the handles keep collecting and their per-test counters start over (`markCoverage`).
 */
async function writeCoverageRecord(
  valid: CoverageHandle[],
  testInfo: CoverageTestInfo,
  detach: boolean,
): Promise<void> {
  const baseStreamPath = getBaseStreamPath();
  const scripts: V8ScriptCoverage[] = [];
  const executedHandles = new Set<CoverageHandle>();
  let succeededPages = 0;
  for (const h of valid) {
    const pageUrl = h.page.url();
    const {
      scripts: collected,
      ok,
      executed,
    } = await collectFromSession(h, baseStreamPath, detach);
    if (ok) {
      succeededPages++;
      if (executed) {
        executedHandles.add(h);
      }
      // A later record of the same handle lists only what ran since the previous one, so an
      // empty result is expected there. Only the first record of a handle is checked.
      if (!h.flushed && collected.length === 0 && shouldWarnZeroScripts(pageUrl, testInfo)) {
        console.warn(
          `[pwcov] Collected 0 scripts from page (${pageUrl})${formatTestContext(testInfo)}. Coverage may have attached after navigation started; use \`await handle.newPage()\` or \`await startCoverage(page)\` before \`page.goto()\`.${formatMissingTitleHint(testInfo)}`,
        );
      }
    } else {
      // The page was closed or crashed: stop marking it at the end of every following test case.
      sharedPageHandles.delete(h);
    }
    scripts.push(...collected);
  }

  if (succeededPages < valid.length) {
    console.warn(
      `[pwcov] Collected coverage from ${succeededPages}/${valid.length} tracked page(s)${formatTestContext(testInfo)}. Ensure stopCoverage() is called BEFORE context.close()/page.close().${formatMissingTitleHint(testInfo)}`,
    );
  }

  // Per-test recording: attach the test case identity, opened screens and called APIs.
  // A record is written even with 0 scripts so the opened screens of the test case are kept.
  let streamTest: StreamTest | undefined;
  let perTestCounts: { navigations: StreamNavigation[]; requests: StreamRequest[] } | undefined;
  if (isPerTestEnabled()) {
    streamTest = buildStreamTest(testInfo);
    if (streamTest) {
      perTestCounts = collectPerTestCounts(
        valid,
        resolveRecordedOrigins(testInfo),
        executedHandles,
      );
    }
  }

  for (const h of valid) {
    h.flushed = true;
    if (detach) {
      h.stopped = true;
      h.detachPerTestListeners();
      sharedPageHandles.delete(h);
      // Let a later `startCoverage(page)` attach a new CDP session instead of returning this handle.
      pageCoveragePromises.delete(h.page);
    } else {
      // The next record of this handle starts from empty counters, on the screen shown now.
      h.navigations.clear();
      h.requests.clear();
      h.segment.navigated = false;
      h.segment.startKey = toOriginPathKey(h.page.url());
    }
  }

  if (scripts.length > 0 || streamTest) {
    const record: StreamRecord = {
      playwrightProject: testInfo.project.name,
      env: 'csr',
      scripts,
    };
    if (streamTest && perTestCounts) {
      record.test = streamTest;
      if (perTestCounts.navigations.length > 0) {
        record.navigations = perTestCounts.navigations;
      }
      if (perTestCounts.requests.length > 0) {
        record.requests = perTestCounts.requests;
      }
    }
    const targetPath = resolveTargetStreamPath(baseStreamPath);
    const line = JSON.stringify(record) + '\n';
    if (targetPath.endsWith('.gz')) {
      await appendContinuousGzipLine(targetPath, line);
    } else {
      mkdirSync(dirname(targetPath), { recursive: true });
      appendFileSync(targetPath, line, 'utf8');
    }
  }
}

/**
 * Stops CDP V8 coverage on one or more `CoverageHandle`s and writes the collected
 * records to the per-worker CSR JSONL (or continuous `.jsonl.gz`) stream for `pwcov finalize`.
 * Must be called BEFORE `context.close()` / `page.close()`.
 * Afterwards `startCoverage(page)` can be called again for the same page to start over.
 */
export async function stopCoverage(
  handles: CoverageHandleInput,
  testInfo: CoverageTestInfo,
): Promise<void> {
  const valid = toHandleList(handles);
  if (valid.length === 0) {
    return;
  }
  await writeCoverageRecord(valid, testInfo, true);
}

/**
 * Writes what one or more `CoverageHandle`s collected since their previous record (coverage,
 * opened screens, called APIs) as one record of `testInfo`, and keeps collecting on the same
 * CDP sessions. Use it for a `Page` shared by several test cases (worker-scoped fixture,
 * `beforeAll`): call it when a test case ends so each test case gets its own record.
 *
 * Passing an object without `titlePath` / `file` (such as `workerInfo`) stores the record
 * without a test case; use that for steps that belong to no test case, e.g. a login performed
 * while the fixture is being set up.
 */
export async function markCoverage(
  handles: CoverageHandleInput,
  testInfo: CoverageTestInfo,
): Promise<void> {
  const valid = toHandleList(handles);
  if (valid.length === 0) {
    return;
  }
  await writeCoverageRecord(valid, testInfo, false);
}

/**
 * Starts coverage on a `Page` that several test cases share and registers it, so the `test`
 * exported by this package (or `sharedPageCoverageFixture`) writes one record per test case:
 * when a test case ends, everything the page collected since the previous record is stored
 * for that test case.
 *
 * Call it right after the page is created. Steps that run before the first test case (login in
 * a worker-scoped fixture) can be separated with `await handle.mark(workerInfo)`.
 * Returns `null` on non-Chromium browsers (Firefox / WebKit).
 */
export async function trackSharedPage(
  page: Page,
  options?: StartCoverageOptions,
): Promise<CoverageHandle | null> {
  const handle = await startCoverage(page, options);
  if (handle && !sharedPageHandles.has(handle)) {
    sharedPageHandles.add(handle);
    page.on('close', (): void => {
      sharedPageHandles.delete(handle);
    });
  }
  return handle;
}

/**
 * Writes one record of `testInfo` for every page registered with `trackSharedPage`.
 * `sharedPageCoverageFixture` calls it when a test case ends; call it from `test.afterEach`
 * when that fixture is not used.
 */
export async function markSharedPages(testInfo: CoverageTestInfo): Promise<void> {
  if (sharedPageHandles.size === 0) {
    return;
  }
  await markCoverage([...sharedPageHandles], testInfo);
}

/**
 * Writes, without a test case, what registered pages collected before any record was written
 * for them (e.g. steps of a `beforeAll` hook), so it is not stored for the test case that
 * is about to run.
 */
async function writeSharedPageSetupRecord(testInfo: CoverageTestInfo): Promise<void> {
  if (!isPerTestEnabled()) {
    return;
  }
  const unwritten = [...sharedPageHandles].filter((h: CoverageHandle): boolean => !h.flushed);
  if (unwritten.length > 0) {
    await markCoverage(unwritten, { project: testInfo.project });
  }
}

/**
 * Starts V8 precise coverage on all current and future pages within a custom `BrowserContext`.
 * Use `await handle.newPage()` or `await handle.track(page)` before `page.goto()` to avoid races
 * with async `context.on('page')` attachment, and call `await handle.stop(testInfo)` BEFORE `context.close()`.
 */
export async function startContextCoverage(
  context: BrowserContext,
  options?: StartCoverageOptions,
): Promise<ContextCoverageHandle> {
  const handles = new Set<CoverageHandle>();
  const pendingAttaches: Array<Promise<void>> = [];

  const track = async (page: Page): Promise<CoverageHandle | null> => {
    const h = await startCoverage(page, options);
    if (h) handles.add(h);
    return h;
  };

  for (const page of context.pages()) {
    await track(page);
  }

  const onNewPage = (popup: Page) => {
    const p = track(popup).then((h) => {
      if (h) {
        const url = popup.url();
        if (url && url !== 'about:blank') {
          console.warn(
            `[pwcov] Coverage attached to page (${url}) after navigation had already started; initial scripts may be missed. Use \`await handle.newPage()\` or \`await startCoverage(page)\` before \`page.goto()\`.`,
          );
        }
      }
    });
    pendingAttaches.push(p);
  };
  context.on('page', onNewPage);

  return {
    async newPage(): Promise<Page> {
      const page = await context.newPage();
      await track(page);
      return page;
    },
    track,
    async mark(testInfo: CoverageTestInfo): Promise<void> {
      if (pendingAttaches.length > 0) {
        await Promise.allSettled(pendingAttaches);
      }
      await markCoverage(Array.from(handles), testInfo);
    },
    async stop(testInfo: CoverageTestInfo): Promise<void> {
      context.off('page', onNewPage);
      if (pendingAttaches.length > 0) {
        await Promise.allSettled(pendingAttaches);
      }
      await stopCoverage(Array.from(handles), testInfo);
    },
  };
}

/**
 * Reusable Playwright fixture definition that can be merged into custom `base.extend(...)` setups.
 */
export const coverageFixture = {
  page: async (
    { page, context }: { page: Page; context: BrowserContext },
    use: (page: Page) => Promise<void>,
    testInfo: TestInfo,
  ) => {
    const handles: CoverageHandle[] = [];
    const pendingAttaches: Array<Promise<void>> = [];

    const mainHandle = await startCoverage(page);
    if (mainHandle) {
      handles.push(mainHandle);
    }

    const onNewPage = (popup: Page) => {
      const p = startCoverage(popup).then((h) => {
        if (h) handles.push(h);
      });
      pendingAttaches.push(p);
    };
    context.on('page', onNewPage);

    await use(page);

    context.off('page', onNewPage);
    if (pendingAttaches.length > 0) {
      await Promise.allSettled(pendingAttaches);
    }
    await stopCoverage(handles, testInfo);
  },
};

/**
 * Automatic test-scoped fixture for pages registered with `trackSharedPage`: when a test case
 * ends, it writes one record of that test case for every registered page. It does nothing while
 * no page is registered. Merge it into a custom `base.extend(...)` setup, or use the `test`
 * exported by this package, which already includes it.
 */
export const sharedPageCoverageFixture: Fixtures<{ pwcovSharedPageCoverage: void }> = {
  pwcovSharedPageCoverage: [
    // Playwright requires the first fixture argument to be an object destructuring pattern.
    // oxlint-disable-next-line no-empty-pattern
    async ({}, use: () => Promise<void>, testInfo: TestInfo): Promise<void> => {
      await writeSharedPageSetupRecord(testInfo);
      await use();
      await markSharedPages(testInfo);
    },
    { auto: true },
  ],
};

/**
 * Thin Playwright test fixture that captures CSR V8 precise coverage via CDP
 * and streams raw payloads tagged with `testInfo.project.name` to the Go core engine.
 */
export const test = base
  .extend(coverageFixture)
  .extend<{ pwcovSharedPageCoverage: void }>(sharedPageCoverageFixture);

export { expect };
