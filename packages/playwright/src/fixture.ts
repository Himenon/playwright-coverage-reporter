import { createHash } from 'node:crypto';
import { appendFileSync, mkdirSync, writeFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { test as base, expect } from '@playwright/test';
import type { BrowserContext, CDPSession, Page, TestInfo } from '@playwright/test';
import type { StreamRecord, V8ScriptCoverage } from './types.js';

/**
 * Opaque handle returned by `startCoverage(page)` and passed to `stopCoverage(handles, testInfo)`.
 */
export interface CoverageHandle {
  cdp: CDPSession;
  scriptMeta: Map<string, { url: string; sourceMapUrl?: string }>;
}

/**
 * Handle returned by `startContextCoverage(context)` that automatically tracks
 * existing pages and newly opened popups/tabs inside a custom BrowserContext.
 */
export interface ContextCoverageHandle {
  stop: (testInfo: TestInfo) => Promise<void>;
}

const emittedScriptKeys = new Set<string>();

function getStreamPath(): string {
  return process.env.PWCOV_CSR_STREAM || resolve(process.cwd(), '.pwcov', 'csr-stream.jsonl');
}

function claimSourceEmission(streamPath: string, url: string, sourceHash: string): boolean {
  const key = `${url}|${sourceHash}`;
  if (emittedScriptKeys.has(key)) {
    return false;
  }
  emittedScriptKeys.add(key);

  // Atomically claim across parallel Playwright worker processes so each unique
  // (url, sourceHash) script body is written to the JSONL stream at most once per run.
  const markerDir = join(dirname(streamPath), '.source-markers');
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

/**
 * Starts V8 precise coverage collection via CDP on an arbitrary Playwright `Page`.
 * Call `stopCoverage([handle], testInfo)` BEFORE closing the page/context.
 * Returns `null` on non-Chromium browsers (Firefox / WebKit).
 */
export async function startCoverage(page: Page): Promise<CoverageHandle | null> {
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

    return { cdp, scriptMeta };
  } catch {
    // Non-Chromium browsers (Firefox / WebKit) do not support CDP V8 coverage.
    return null;
  }
}

async function collectFromSession(
  tracked: CoverageHandle,
  streamPath: string,
): Promise<V8ScriptCoverage[]> {
  try {
    const { result } = (await tracked.cdp.send('Profiler.takePreciseCoverage')) as {
      result: V8ScriptCoverage[];
    };
    const enriched: V8ScriptCoverage[] = [];
    for (const sc of result) {
      if (!sc.url || sc.url.startsWith('node:') || sc.url.startsWith('extensions::')) {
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
          if (claimSourceEmission(streamPath, sc.url, sourceHash)) {
            source = res.scriptSource;
          }
        }
      } catch {
        // Script source may be resolved from local .next disk by the Go engine.
      }
      enriched.push({
        scriptId: sc.scriptId,
        url: sc.url,
        functions: sc.functions,
        source,
        sourceHash,
        sourceMapUrl: meta?.sourceMapUrl,
      });
    }
    await tracked.cdp.detach().catch(() => {});
    return enriched;
  } catch {
    return [];
  }
}

/**
 * Stops CDP V8 coverage on one or more `CoverageHandle`s and appends the collected
 * records to the CSR JSONL stream for `pwcov finalize`.
 * Must be called BEFORE `context.close()` / `page.close()`.
 */
export async function stopCoverage(
  handles: CoverageHandle | Array<CoverageHandle | null | undefined> | null | undefined,
  testInfo: Pick<TestInfo, 'project'>,
): Promise<void> {
  const list = Array.isArray(handles) ? handles : handles ? [handles] : [];
  const valid = list.filter((h): h is CoverageHandle => Boolean(h));
  if (valid.length === 0) {
    return;
  }

  const streamPath = getStreamPath();
  const scripts: V8ScriptCoverage[] = [];
  for (const h of valid) {
    const collected = await collectFromSession(h, streamPath);
    scripts.push(...collected);
  }

  if (scripts.length > 0) {
    const record: StreamRecord = {
      playwrightProject: testInfo.project.name,
      env: 'csr',
      scripts,
    };
    mkdirSync(dirname(streamPath), { recursive: true });
    appendFileSync(streamPath, JSON.stringify(record) + '\n', 'utf8');
  }
}

/**
 * Starts V8 precise coverage on all current and future pages within a custom `BrowserContext`.
 * Call `await handle.stop(testInfo)` BEFORE `await context.close()`.
 */
export async function startContextCoverage(
  context: BrowserContext,
): Promise<ContextCoverageHandle> {
  const handles: CoverageHandle[] = [];
  for (const page of context.pages()) {
    const h = await startCoverage(page);
    if (h) handles.push(h);
  }

  const onNewPage = async (popup: Page) => {
    const h = await startCoverage(popup);
    if (h) handles.push(h);
  };
  context.on('page', onNewPage);

  return {
    async stop(testInfo: TestInfo): Promise<void> {
      context.off('page', onNewPage);
      await stopCoverage(handles, testInfo);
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
    const mainHandle = await startCoverage(page);
    if (mainHandle) {
      handles.push(mainHandle);
    }

    const onNewPage = async (popup: Page) => {
      const h = await startCoverage(popup);
      if (h) handles.push(h);
    };
    context.on('page', onNewPage);

    await use(page);

    context.off('page', onNewPage);
    await stopCoverage(handles, testInfo);
  },
};

/**
 * Thin Playwright test fixture that captures CSR V8 precise coverage via CDP
 * and streams raw payloads tagged with `testInfo.project.name` to the Go core engine.
 */
export const test = base.extend(coverageFixture);

export { expect };
