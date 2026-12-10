import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const currentDir = path.dirname(fileURLToPath(import.meta.url));
const goAssetsDir = path.resolve(currentDir, '../../pwcov/internal/report/assets');

test('report-ui build emits static index.html and relative assets into Go embed directory', () => {
  const indexHtml = fs.readFileSync(path.join(goAssetsDir, 'index.html'), 'utf8');
  assert.match(indexHtml, /coverage-data\.js/);
  assert.match(indexHtml, /\.\/assets\/app\.js/);
  assert.ok(fs.existsSync(path.join(goAssetsDir, 'assets', 'app.js')));
});
