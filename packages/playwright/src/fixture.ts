import { appendFileSync, mkdirSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { test as base, expect } from '@playwright/test';
import type { CDPSession, Page } from '@playwright/test';
import type { StreamRecord, V8ScriptCoverage } from './types.js';

interface TrackedSession {
  cdp: CDPSession;
  scriptMeta: Map<string, { url: string; sourceMapUrl?: string }>;
}

function getStreamPath(): string {
  return process.env.PWCOV_CSR_STREAM || resolve(process.cwd(), '.pwcov', 'csr-stream.jsonl');
}

async function attachCoverageSession(page: Page): Promise<TrackedSession | null> {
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

async function collectFromSession(tracked: TrackedSession): Promise<V8ScriptCoverage[]> {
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
      try {
        const res = (await tracked.cdp.send('Debugger.getScriptSource', {
          scriptId: sc.scriptId,
        })) as { scriptSource?: string };
        source = res.scriptSource;
      } catch {
        // Script source may be resolved from local .next disk by the Go engine.
      }
      enriched.push({
        scriptId: sc.scriptId,
        url: sc.url,
        functions: sc.functions,
        source,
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
 * Thin Playwright test fixture that captures CSR V8 precise coverage via CDP
 * and streams raw payloads tagged with `testInfo.project.name` to the Go core engine.
 */
export const test = base.extend({
  page: async ({ page, context }, use, testInfo) => {
    const sessions: TrackedSession[] = [];
    const mainSession = await attachCoverageSession(page);
    if (mainSession) {
      sessions.push(mainSession);
    }

    const onNewPage = async (popup: Page) => {
      const s = await attachCoverageSession(popup);
      if (s) sessions.push(s);
    };
    context.on('page', onNewPage);

    await use(page);

    context.off('page', onNewPage);
    if (sessions.length === 0) {
      return;
    }

    const scripts: V8ScriptCoverage[] = [];
    for (const s of sessions) {
      const collected = await collectFromSession(s);
      scripts.push(...collected);
    }

    if (scripts.length > 0) {
      const record: StreamRecord = {
        playwrightProject: testInfo.project.name,
        env: 'csr',
        scripts,
      };
      const streamPath = getStreamPath();
      mkdirSync(dirname(streamPath), { recursive: true });
      appendFileSync(streamPath, JSON.stringify(record) + '\n', 'utf8');
    }
  },
});

export { expect };
