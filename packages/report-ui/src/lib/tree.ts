import { fileMetrics, matchesCoverageFilter, pct, type MetricSummary } from './metrics';
import type { CoverageFilter, CoverageIR, RuntimeEnv, TreeSort } from '../types';

export interface FileTreeNode {
  /** Full relative path (for directories, joined POSIX path without trailing slash) */
  path: string;
  /** Display label (may be compacted like "apps/web/src" for single-child folder chains) */
  name: string;
  kind: 'dir' | 'file';
  metrics: MetricSummary;
  children: FileTreeNode[];
}

function emptySummary(): MetricSummary {
  return {
    lCov: 0,
    lTot: 0,
    fCov: 0,
    fTot: 0,
    bCov: 0,
    bTot: 0,
    files: 0,
    untouched: 0,
  };
}

function addSummary(dst: MetricSummary, src: MetricSummary): void {
  dst.lCov += src.lCov;
  dst.lTot += src.lTot;
  dst.fCov += src.fCov;
  dst.fTot += src.fTot;
  dst.bCov += src.bCov;
  dst.bTot += src.bTot;
  dst.files += src.files;
  dst.untouched += src.untouched;
}

interface RawDir {
  name: string;
  path: string;
  dirs: Map<string, RawDir>;
  files: FileTreeNode[];
}

function compareNodes(a: FileTreeNode, b: FileTreeNode, sort: TreeSort): number {
  if (sort === 'coverage-asc') {
    const diff = pct(a.metrics.lCov, a.metrics.lTot) - pct(b.metrics.lCov, b.metrics.lTot);
    if (Math.abs(diff) > 0.001) return diff;
  }
  return a.name.localeCompare(b.name);
}

function toSortedTree(dir: RawDir, sort: TreeSort): FileTreeNode {
  const childDirs = Array.from(dir.dirs.values())
    .map((child) => toSortedTree(child, sort))
    .toSorted((a, b) => compareNodes(a, b, sort));

  const childFiles = dir.files.toSorted((a, b) => compareNodes(a, b, sort));
  const children = [...childDirs, ...childFiles];

  const metrics = emptySummary();
  for (const child of children) {
    addSummary(metrics, child.metrics);
  }

  // Compact single-child directory chains (VS Code "Compact Folders" style)
  if (dir.path !== '' && children.length === 1 && children[0]?.kind === 'dir') {
    const onlyChild = children[0];
    return {
      path: onlyChild.path,
      name: `${dir.name}/${onlyChild.name}`,
      kind: 'dir',
      metrics: onlyChild.metrics,
      children: onlyChild.children,
    };
  }

  return {
    path: dir.path,
    name: dir.name,
    kind: 'dir',
    metrics,
    children,
  };
}

export interface BuildTreeOptions {
  pw: string;
  env: RuntimeEnv;
  search?: string;
  covFilter?: CoverageFilter;
  sort?: TreeSort;
}

/**
 * Builds a VS Code-style directory tree with aggregated coverage metrics at every folder
 * and file node, respecting the active Playwright / Runtime / Coverage / Search / Sort filters.
 */
export function buildFileTree(ir: CoverageIR, opts: BuildTreeOptions): FileTreeNode[] {
  const root: RawDir = { name: '', path: '', dirs: new Map(), files: [] };
  const files = ir.files ?? {};
  const query = (opts.search ?? '').trim().toLowerCase();
  const terms = query ? query.split(/\s+/).filter(Boolean) : [];
  const covFilter = opts.covFilter ?? 'all';
  const sort = opts.sort ?? 'name';

  for (const filePath of Object.keys(files).toSorted()) {
    const fc = files[filePath];
    if (!fc) continue;

    if (terms.length > 0) {
      const lowerPath = filePath.toLowerCase();
      if (!terms.every((t) => lowerPath.includes(t))) continue;
    }

    const metrics = fileMetrics(fc, opts.pw, opts.env);
    if (!matchesCoverageFilter(metrics, covFilter)) continue;

    const segments = filePath.split('/');
    let cursor = root;
    let accPath = '';
    for (let i = 0; i < segments.length - 1; i++) {
      const seg = segments[i];
      accPath = accPath ? `${accPath}/${seg}` : seg;
      let nextDir = cursor.dirs.get(seg);
      if (!nextDir) {
        nextDir = { name: seg, path: accPath, dirs: new Map(), files: [] };
        cursor.dirs.set(seg, nextDir);
      }
      cursor = nextDir;
    }

    const fileName = segments[segments.length - 1] ?? filePath;
    cursor.files.push({
      path: filePath,
      name: fileName,
      kind: 'file',
      metrics,
      children: [],
    });
  }

  return toSortedTree(root, sort).children;
}

/**
 * Collects all directory paths in the tree (used for Expand All / Collapse All).
 */
export function collectAllDirPaths(nodes: FileTreeNode[]): string[] {
  const out: string[] = [];
  const walk = (list: FileTreeNode[]) => {
    for (const n of list) {
      if (n.kind === 'dir') {
        out.push(n.path);
        walk(n.children);
      }
    }
  };
  walk(nodes);
  return out;
}

/**
 * Returns the list of ancestor directory node paths containing `targetPath` (file or dir).
 */
export function findAncestorDirPaths(nodes: FileTreeNode[], targetPath: string): string[] {
  if (!targetPath) return [];
  const out: string[] = [];
  const dfs = (list: FileTreeNode[]): boolean => {
    for (const n of list) {
      if (n.path === targetPath) {
        return true;
      }
      if (n.kind === 'dir') {
        if (dfs(n.children)) {
          out.push(n.path);
          return true;
        }
      }
    }
    return false;
  };
  dfs(nodes);
  return out;
}
