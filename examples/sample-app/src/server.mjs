import { createServer } from 'node:http';
import { readFileSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

const currentDir = dirname(fileURLToPath(import.meta.url));
const port = Number(process.env.PORT || 43210);

// Build a minimal 1:1 SourceMap v3 mapping generated JS lines back to src/client.ts
function buildClientBundle() {
  const tsSrc = readFileSync(join(currentDir, 'client.ts'), 'utf8');
  const jsLines = tsSrc.split('\n').map((line) =>
    line
      .replace(/^export /, '')
      .replace(/\(current: number\): number/, '(current)')
      .replace(/\(\): void/, '()'),
  );
  jsLines.push('attachCounterButton();');

  // 1:1 line mappings: line 1 = AAAA, each subsequent line = ;AACA
  const mappings = jsLines.map((_, idx) => (idx === 0 ? 'AAAA' : 'AACA')).join(';');
  const sourceMap = {
    version: 3,
    sources: ['webpack://_N_E/./src/client.ts'],
    mappings,
  };
  const b64 = Buffer.from(JSON.stringify(sourceMap)).toString('base64');
  return `${jsLines.join('\n')}\n//# sourceMappingURL=data:application/json;base64,${b64}\n`;
}

// Minimal SSR renderer invoking logic mapped to src/ssr-logic.ts
function renderSSR(userAgent) {
  const isMobile = /Mobile|Android|Pixel/i.test(userAgent || '');
  const greeting = isMobile ? 'Hi Playwright (Mobile)' : 'Hello Playwright (Desktop)';
  return `<!doctype html>
<html lang="en">
<head><meta charset="utf-8" /><title>pwcov sample app</title></head>
<body>
  <h1 id="greeting">${greeting}</h1>
  <button id="counter-btn" type="button">Increment</button>
  <span id="counter-val">0</span>
  <script src="/_next/static/chunks/client.js"></script>
</body>
</html>`;
}

const clientBundle = buildClientBundle();

const server = createServer((req, res) => {
  if (req.url === '/_next/static/chunks/client.js') {
    res.writeHead(200, { 'content-type': 'application/javascript; charset=utf-8' });
    res.end(clientBundle);
    return;
  }
  res.writeHead(200, { 'content-type': 'text/html; charset=utf-8' });
  res.end(renderSSR(req.headers['user-agent']));
});

server.listen(port, '127.0.0.1', () => {
  console.log(`sample-app listening on http://127.0.0.1:${port}`);
});
