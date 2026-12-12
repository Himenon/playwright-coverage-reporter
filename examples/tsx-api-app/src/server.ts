import { createServer } from 'node:http';
import { handleMode, type Mode } from './handler.js';

const port = Number(process.env.PORT ?? 43220);

const server = createServer((req, res) => {
  const url = new URL(req.url ?? '/', `http://127.0.0.1:${port}`);
  if (url.pathname === '/health') {
    res.writeHead(200, { 'content-type': 'application/json' });
    res.end(JSON.stringify({ ok: true }));
    return;
  }
  if (url.pathname === '/api/mode') {
    const raw = url.searchParams.get('mode');
    const mode: Mode = raw === 'b' ? 'b' : 'a';
    res.writeHead(200, { 'content-type': 'application/json' });
    res.end(JSON.stringify(handleMode(mode)));
    return;
  }
  res.writeHead(404, { 'content-type': 'application/json' });
  res.end(JSON.stringify({ error: 'not found' }));
});

server.listen(port, '127.0.0.1', () => {
  console.log(`tsx-api-app listening on http://127.0.0.1:${port}`);
});
