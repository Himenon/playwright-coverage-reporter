import { createHash } from 'node:crypto';
import { appendFileSync, mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { gzipSync } from 'node:zlib';
import { test as base, expect } from '@playwright/test';
import type { BrowserContext, CDPSession, Page, TestInfo } from '@playwright/test';
import type { StreamRecord, V8ScriptCoverage } from './types.js';

export type CoverageTestInfo = Pick<TestInfo, 'project'> &
  Partial<Pick<TestInfo, 'title' | 'file'>>;

/**
 * Opaque handle returned by `startCoverage(page)` and passed to `stopCoverage(handles, testInfo)`.
 */
export interface CoverageHandle {
  cdp: CDPSession;
  page: Page;
  scriptMeta: Map<string, { url: string; sourceMapUrl?: string }>;
}

/**
 * Handle returned by `startContextCoverage(context)` that tracks pages inside a custom BrowserContext.
 * Prefer `await handle.newPage()` or `await handle.track(page)` so coverage is guaranteed to start
 * BEFORE `page.goto(...)` executes scripts.
 */
export interface ContextCoverageHandle {
  /** Creates a new page in the context and awaits CDP coverage attachment before returning it. */
  newPage: () => Promise<Page>;
  /** Explicitly attaches CDP coverage to an existing page and awaits readiness. */
  track: (page: Page) => Promise<CoverageHandle | null>;
  /** Waits for any pending attachments, collects coverage from all tracked pages, and writes JSONL. */
  stop: (testInfo: CoverageTestInfo) => Promise<void>;
}

const emittedScriptKeys = new Set<string>();
const emittedMapKeys = new Set<string>();
const pageCoveragePromises = new WeakMap<Page, Promise<CoverageHandle | null>>();

function getStreamPath(): string {
  return process.env.PWCOV_CSR_STREAM || resolve(process.cwd(), '.pwcov', 'csr-stream.jsonl');
}

function claimOnce(inMem: Set<string>, streamPath: string, subDir: string, key: string): boolean {
  if (inMem.has(key)) {
    return false;
  }
  inMem.add(key);

  const markerDir = join(dirname(streamPath), subDir);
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
 * Safe to call multiple times for the same page: concurrent callers await the same attachment.
 * Returns `null` on non-Chromium browsers (Firefox / WebKit).
 */
export function startCoverage(page: Page): Promise<CoverageHandle | null> {
  const existing = pageCoveragePromises.get(page);
  if (existing) {
    return existing;
  }
  const promise = (async (): Promise<CoverageHandle | null> => {
    try {
      const cdp = await page.context().newCDPSession(page);
      const scriptMeta = new Map<string, { url: string; sourceMapUrl?: string }>();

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
      await cdp.send('Profiler.enable');
      await cdp.send('Profiler.startPreciseCoverage', {
        callCount: true,
        detailed: true,
      });

      return { cdp, page, scriptMeta };
    } catch {
      pageCoveragePromises.delete(page);
      // Non-Chromium browsers (Firefox / WebKit) do not support CDP V8 coverage.
      return null;
    }
  })();
  pageCoveragePromises.set(page, promise);
  return promise;
}

async function collectFromSession(
  tracked: CoverageHandle,
  streamPath: string,
): Promise<{ scripts: V8ScriptCoverage[]; ok: boolean }> {
  try {
    const { result } = (await tracked.cdp.send('Profiler.takePreciseCoverage')) as {
      result: V8ScriptCoverage[];
    };
    const enriched: V8ScriptCoverage[] = [];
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
      const meta = tracked.scriptMeta.get(sc.scriptId);
      let source: string | undefined;
      let sourceHash: string | undefined;
      try {
        const res = (await tracked.cdp.send('Debugger.getScriptSource', {
          scriptId: sc.scriptId,
        })) as { scriptSource?: string };
        if (res.scriptSource) {
          sourceHash = createHash('sha256').update(res.scriptSource).digest('hex').slice(0, 16);
          if (
            claimOnce(emittedScriptKeys, streamPath, '.source-markers', `${sc.url}|${sourceHash}`)
          ) {
            source = res.scriptSource;
          }
        }
      } catch {
        // Script source may be resolved from local disk by the Go engine.
      }

      let sourceMapRaw: string | undefined;
      const mapUrl = meta?.sourceMapUrl;
      if (mapUrl && !mapUrl.startsWith('data:')) {
        const mapKey = `${sc.url}|${sourceHash ?? ''}|${mapUrl}`;
        if (claimOnce(emittedMapKeys, streamPath, '.map-markers', mapKey)) {
          sourceMapRaw = await fetchExternalSourceMap(sc.url, mapUrl);
        }
      }

      enriched.push({
        scriptId: sc.scriptId,
        url: sc.url,
        functions: sc.functions,
        source,
        sourceHash,
        sourceMapUrl: mapUrl,
        sourceMapRaw,
      });
    }
    await tracked.cdp.detach().catch(() => {});
    return { scripts: enriched, ok: true };
  } catch (err) {
    const msg = err instanceof Error ? err.message : String(err);
    console.warn(
      `[pwcov] Failed to collect CDP coverage from page (${tracked.page.url()}): ${msg}`,
    );
    return { scripts: [], ok: false };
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

/**
 * Stops CDP V8 coverage on one or more `CoverageHandle`s and appends the collected
 * records to the CSR JSONL (or `.jsonl.gz`) stream for `pwcov finalize`.
 * Must be called BEFORE `context.close()` / `page.close()`.
 */
export async function stopCoverage(
  handles: CoverageHandle | Array<CoverageHandle | null | undefined> | null | undefined,
  testInfo: CoverageTestInfo,
): Promise<void> {
  const list = Array.isArray(handles) ? handles : handles ? [handles] : [];
  const valid = list.filter((h): h is CoverageHandle => Boolean(h));
  if (valid.length === 0) {
    return;
  }

  const streamPath = getStreamPath();
  const scripts: V8ScriptCoverage[] = [];
  let succeededPages = 0;
  for (const h of valid) {
    const pageUrl = h.page.url();
    const { scripts: collected, ok } = await collectFromSession(h, streamPath);
    if (ok) {
      succeededPages++;
      if (collected.length === 0 && shouldWarnZeroScripts(pageUrl, testInfo)) {
        console.warn(
          `[pwcov] Collected 0 scripts from page (${pageUrl})${formatTestContext(testInfo)}. Coverage may have attached after navigation started; use \`await handle.newPage()\` or \`await startCoverage(page)\` before \`page.goto()\`.`,
        );
      }
    }
    scripts.push(...collected);
  }

  if (succeededPages < valid.length) {
    console.warn(
      `[pwcov] Collected coverage from ${succeededPages}/${valid.length} tracked page(s)${formatTestContext(testInfo)}. Ensure stopCoverage() is called BEFORE context.close()/page.close().`,
    );
  }

  if (scripts.length > 0) {
    const record: StreamRecord = {
      playwrightProject: testInfo.project.name,
      env: 'csr',
      scripts,
    };
    mkdirSync(dirname(streamPath), { recursive: true });
    const line = JSON.stringify(record) + '\n';
    if (streamPath.endsWith('.gz')) {
      appendFileSync(streamPath, gzipSync(line));
    } else {
      appendFileSync(streamPath, line, 'utf8');
    }
  }
}

/**
 * Starts V8 precise coverage on all current and future pages within a custom `BrowserContext`.
 * Use `await handle.newPage()` or `await handle.track(page)` before `page.goto()` to avoid races
 * with async `context.on('page')` attachment, and call `await handle.stop(testInfo)` BEFORE `context.close()`.
 */
export async function startContextCoverage(
  context: BrowserContext,
): Promise<ContextCoverageHandle> {
  const handles = new Set<CoverageHandle>();
  const pendingAttaches: Array<Promise<void>> = [];

  const track = async (page: Page): Promise<CoverageHandle | null> => {
    const h = await startCoverage(page);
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
 * Thin Playwright test fixture that captures CSR V8 precise coverage via CDP
 * and streams raw payloads tagged with `testInfo.project.name` to the Go core engine.
 */
export const test = base.extend(coverageFixture);

export { expect };
