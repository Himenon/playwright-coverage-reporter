import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');

const rootTargets = [
  'bin',
  'dist',
  'coverage',
  'coverage-report',
  '.pwcov',
  'test-results',
  'playwright-report',
];

const packageSubTargets = ['dist', 'coverage', 'storybook-static'];
const exampleSubTargets = [
  'coverage',
  'coverage-merged',
  '.pwcov',
  'test-results',
  'playwright-report',
  '.next',
  'next-env.d.ts',
];

function removePath(targetPath) {
  if (!fs.existsSync(targetPath)) return;
  fs.rmSync(targetPath, { recursive: true, force: true });
  console.log(`removed ${path.relative(rootDir, targetPath)}`);
}

function removeTsBuildInfo(dir) {
  if (!fs.existsSync(dir)) return;
  for (const entry of fs.readdirSync(dir)) {
    if (entry.endsWith('.tsbuildinfo')) {
      removePath(path.join(dir, entry));
    }
  }
}

for (const rel of rootTargets) {
  removePath(path.join(rootDir, rel));
}
removeTsBuildInfo(rootDir);

const packagesDir = path.join(rootDir, 'packages');
if (fs.existsSync(packagesDir)) {
  for (const pkg of fs.readdirSync(packagesDir)) {
    const pkgDir = path.join(packagesDir, pkg);
    if (!fs.statSync(pkgDir).isDirectory()) continue;
    for (const sub of packageSubTargets) {
      removePath(path.join(pkgDir, sub));
    }
    removeTsBuildInfo(pkgDir);
  }
}

const goReportAssetsDir = path.join(rootDir, 'packages/pwcov/internal/report/assets');
if (fs.existsSync(goReportAssetsDir)) {
  for (const entry of fs.readdirSync(goReportAssetsDir)) {
    if (entry === '.gitkeep') continue;
    removePath(path.join(goReportAssetsDir, entry));
  }
}

const examplesDir = path.join(rootDir, 'examples');
if (fs.existsSync(examplesDir)) {
  for (const ex of fs.readdirSync(examplesDir)) {
    const exDir = path.join(examplesDir, ex);
    if (!fs.statSync(exDir).isDirectory()) continue;
    for (const sub of exampleSubTargets) {
      removePath(path.join(exDir, sub));
    }
    removeTsBuildInfo(exDir);
  }
}
