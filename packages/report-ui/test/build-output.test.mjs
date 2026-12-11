import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const currentDir = path.dirname(fileURLToPath(import.meta.url));
const goAssetsDir = path.resolve(currentDir, '../../pwcov/internal/report/assets');

await test('report-ui build emits file:// compatible static index.html and IIFE assets', () => {
  const indexHtml = fs.readFileSync(path.join(goAssetsDir, 'index.html'), 'utf8');
  assert.match(indexHtml, /coverage-data\.js/);
  assert.match(indexHtml, /<script defer src="\.\/assets\/app\.js"><\/script>/);
  assert.doesNotMatch(indexHtml, /type="module"/);
  assert.doesNotMatch(indexHtml, /crossorigin/);
  assert.ok(fs.existsSync(path.join(goAssetsDir, 'assets', 'app.js')));
});
