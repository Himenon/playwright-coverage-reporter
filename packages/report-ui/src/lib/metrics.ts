import type { CoverageFilter, CoverageIR, FileCoverage, ProjectCounts, RuntimeEnv } from '../types';

export interface MetricSummary {
  lCov: number;
  lTot: number;
  fCov: number;
  fTot: number;
  bCov: number;
  bTot: number;
  files: number;
  untouched: number;
}

export function countFor(pc: ProjectCounts | undefined, pw: string, env: RuntimeEnv): number {
  if (!pc) return 0;
  const pick = (c?: { csr?: number; ssr?: number }) => {
    if (!c) return 0;
    if (env === 'csr') return c.csr ?? 0;
    if (env === 'ssr') return c.ssr ?? 0;
    return (c.csr ?? 0) + (c.ssr ?? 0);
  };
  if (pw) return pick(pc[pw]);
  let sum = 0;
  for (const key of Object.keys(pc)) {
    sum += pick(pc[key]);
  }
  return sum;
}

export function envLabel(pc: ProjectCounts | undefined, pw: string): '' | 'CSR' | 'SSR' | 'C+S' {
  if (!pc) return '';
  let csr = 0;
  let ssr = 0;
  const keys = pw ? [pw] : Object.keys(pc);
  for (const key of keys) {
    const entry = pc[key];
    if (entry) {
      csr += entry.csr ?? 0;
      ssr += entry.ssr ?? 0;
    }
  }
  if (csr > 0 && ssr > 0) return 'C+S';
  if (csr > 0) return 'CSR';
  if (ssr > 0) return 'SSR';
  return '';
}

export function projectBreakdown(pc: ProjectCounts | undefined, env: RuntimeEnv): string {
  if (!pc) return '';
  const parts: string[] = [];
  for (const key of Object.keys(pc).toSorted()) {
    const count = countFor(pc, key, env);
    if (count > 0) {
      parts.push(`${key}: ${count}x`);
    }
  }
  return parts.join(', ');
}

export function fileMetrics(fc: FileCoverage, pw: string, env: RuntimeEnv): MetricSummary {
  const lines = fc.lines ?? {};
  const lineKeys = Object.keys(lines);
  let lCov = 0;
  for (const k of lineKeys) {
    if (countFor(lines[k], pw, env) > 0) lCov++;
  }
  const funcs = fc.functions ?? [];
  let fCov = 0;
  for (const fn of funcs) {
    if (countFor(fn.counts, pw, env) > 0) fCov++;
  }
  const branches = fc.branches ?? [];
  let bCov = 0;
  for (const br of branches) {
    if (countFor(br.counts, pw, env) > 0) bCov++;
  }
  const hasItems = lineKeys.length + funcs.length + branches.length > 0;
  const untouched = lCov === 0 && fCov === 0 && bCov === 0 && hasItems ? 1 : 0;

  return {
    lCov,
    lTot: lineKeys.length,
    fCov,
    fTot: funcs.length,
    bCov,
    bTot: branches.length,
    files: 1,
    untouched,
  };
}

export function pct(covered: number, total: number): number {
  return total === 0 ? 100 : (covered / total) * 100;
}

export function tier(percent: number): 'high' | 'med' | 'low' {
  if (percent >= 80) return 'high';
  if (percent >= 50) return 'med';
  return 'low';
}

export function matchesCoverageFilter(m: MetricSummary, filter: CoverageFilter): boolean {
  if (filter === 'all') return true;
  if (filter === 'untouched') return m.untouched > 0;
  const linePct = pct(m.lCov, m.lTot);
  if (filter === 'low') return linePct < 50;
  if (filter === 'below80') return linePct < 80;
  return true;
}

export function isPathInDir(filePath: string, dirPrefix: string): boolean {
  if (!dirPrefix) return true;
  return filePath === dirPrefix || filePath.startsWith(`${dirPrefix}/`);
}

export function summarizeDir(
  ir: CoverageIR,
  dirPrefix: string,
  pw: string,
  env: RuntimeEnv,
): MetricSummary {
  const acc: MetricSummary = {
    lCov: 0,
    lTot: 0,
    fCov: 0,
    fTot: 0,
    bCov: 0,
    bTot: 0,
    files: 0,
    untouched: 0,
  };
  const files = ir.files ?? {};
  for (const p of Object.keys(files)) {
    if (!isPathInDir(p, dirPrefix)) continue;
    const fc = files[p];
    if (!fc) continue;
    const m = fileMetrics(fc, pw, env);
    acc.lCov += m.lCov;
    acc.lTot += m.lTot;
    acc.fCov += m.fCov;
    acc.fTot += m.fTot;
    acc.bCov += m.bCov;
    acc.bTot += m.bTot;
    acc.files += 1;
    acc.untouched += m.untouched;
  }
  return acc;
}
