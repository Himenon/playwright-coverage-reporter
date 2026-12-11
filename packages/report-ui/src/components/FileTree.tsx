import { useEffect, useMemo, useRef, useState } from 'react';
import { pct, summarizeDir, tier } from '../lib/metrics';
import {
  buildFileTree,
  collectAllDirPaths,
  findAncestorDirPaths,
  type FileTreeNode,
} from '../lib/tree';
import { serializeHash } from '../router';
import type { CoverageFilter, CoverageIR, RouteState } from '../types';

interface FileTreeProps {
  ir: CoverageIR;
  route: RouteState;
  onUpdateRoute: (patch: Partial<RouteState>, options?: { replace?: boolean }) => void;
  onOpenQuickSearch: () => void;
}

const COV_FILTER_PILLS: Array<{ id: CoverageFilter; label: string }> = [
  { id: 'all', label: 'All' },
  { id: 'untouched', label: '0%' },
  { id: 'low', label: '<50%' },
  { id: 'below80', label: '<80%' },
];

export function FileTree({ ir, route, onUpdateRoute, onOpenQuickSearch }: FileTreeProps) {
  const tree = useMemo(
    () =>
      buildFileTree(ir, {
        pw: route.pw,
        env: route.env,
        search: route.search,
        covFilter: route.covFilter,
        sort: route.sort,
      }),
    [ir, route.pw, route.env, route.search, route.covFilter, route.sort],
  );

  const rootSummary = useMemo(
    () => summarizeDir(ir, '', route.pw, route.env),
    [ir, route.pw, route.env],
  );

  const [expanded, setExpanded] = useState<Set<string>>(() => {
    const initial = new Set<string>();
    for (const node of tree) {
      if (node.kind === 'dir') {
        initial.add(node.path);
      }
    }
    const target = route.selectedFile ?? route.selectedDir;
    if (target) {
      for (const ancestor of findAncestorDirPaths(tree, target)) {
        initial.add(ancestor);
      }
    }
    return initial;
  });

  const activeNodeRef = useRef<HTMLAnchorElement | null>(null);

  useEffect(() => {
    const target = route.selectedFile ?? route.selectedDir;
    if (!target) return;
    const ancestors = findAncestorDirPaths(tree, target);
    if (ancestors.length > 0) {
      setExpanded((prev) => {
        let changed = false;
        const next = new Set(prev);
        for (const a of ancestors) {
          if (!next.has(a)) {
            next.add(a);
            changed = true;
          }
        }
        return changed ? next : prev;
      });
    }
  }, [tree, route.selectedFile, route.selectedDir]);

  useEffect(() => {
    if ((route.selectedFile || route.selectedDir) && activeNodeRef.current) {
      activeNodeRef.current.scrollIntoView({ block: 'nearest' });
    }
  }, [route.selectedFile, route.selectedDir, expanded]);

  const forceExpandAll = route.search.trim().length > 0 || route.covFilter !== 'all';

  const toggleDir = (dirPath: string) => {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(dirPath)) {
        next.delete(dirPath);
      } else {
        next.add(dirPath);
      }
      return next;
    });
  };

  const expandAll = () => {
    setExpanded(new Set(collectAllDirPaths(tree)));
  };

  const collapseAll = () => {
    setExpanded(new Set());
  };

  const rootLinePct = pct(rootSummary.lCov, rootSummary.lTot);
  const rootActive = !route.selectedFile && route.selectedDir === '';
  const rootHref = serializeHash({
    ...route,
    selectedFile: null,
    selectedDir: '',
    line: null,
  });

  const renderNodes = (nodes: FileTreeNode[], depth: number) =>
    nodes.map((node) => {
      const linePct = pct(node.metrics.lCov, node.metrics.lTot);
      const t = tier(linePct);
      const paddingLeft = 10 + depth * 14;

      if (node.kind === 'dir') {
        const isOpen = forceExpandAll || expanded.has(node.path);
        const isActiveDir = !route.selectedFile && route.selectedDir === node.path;
        const dirHref = serializeHash({
          ...route,
          selectedFile: null,
          selectedDir: node.path,
          line: null,
        });

        return (
          <div key={`dir:${node.path}`} className="tree-branch">
            <div
              className={`tree-row tree-dir${isOpen ? ' open' : ''}${isActiveDir ? ' active' : ''}`}
              style={{ paddingLeft }}
            >
              <button
                type="button"
                className="tree-chevron-btn"
                aria-label={isOpen ? `Collapse ${node.name}` : `Expand ${node.name}`}
                onClick={() => toggleDir(node.path)}
              >
                {isOpen ? '▾' : '▸'}
              </button>
              <a
                ref={isActiveDir ? activeNodeRef : undefined}
                className="tree-node-link"
                href={dirHref}
                aria-current={isActiveDir ? 'location' : undefined}
                onClick={() => {
                  if (!isOpen) toggleDir(node.path);
                }}
                title={`${node.path} — Lines: ${linePct.toFixed(1)}% (${node.metrics.lCov}/${node.metrics.lTot}), Files: ${node.metrics.files}`}
              >
                <span className="tree-name">{node.name}</span>
                <span className={`tree-score ${t}`}>{linePct.toFixed(0)}%</span>
              </a>
            </div>
            {isOpen && <div className="tree-children">{renderNodes(node.children, depth + 1)}</div>}
          </div>
        );
      }

      const isActive = route.selectedFile === node.path;
      const href = serializeHash({
        ...route,
        selectedFile: node.path,
        line: null,
      });

      return (
        <a
          key={`file:${node.path}`}
          ref={isActive ? activeNodeRef : undefined}
          className={`tree-row tree-file${isActive ? ' active' : ''}`}
          style={{ paddingLeft: paddingLeft + 18 }}
          href={href}
          aria-current={isActive ? 'page' : undefined}
          title={`${node.path} — Lines: ${linePct.toFixed(1)}% (${node.metrics.lCov}/${node.metrics.lTot})`}
        >
          <span className="tree-name">{node.name}</span>
          <span className={`tree-score ${t}`}>{linePct.toFixed(0)}%</span>
        </a>
      );
    });

  return (
    <aside className="sidebar" aria-label="File explorer">
      <div className="sidebar-header">
        <span className="sidebar-title">EXPLORER</span>
        <div className="sidebar-actions">
          <button
            type="button"
            className="icon-btn"
            onClick={onOpenQuickSearch}
            title="Quick Open (⌘P / Ctrl+P)"
          >
            ⌘P
          </button>
          <button
            type="button"
            className={`icon-btn${route.sort === 'coverage-asc' ? ' active' : ''}`}
            onClick={() =>
              onUpdateRoute({
                sort: route.sort === 'name' ? 'coverage-asc' : 'name',
              })
            }
            title={
              route.sort === 'name'
                ? 'Sort by lowest coverage first'
                : 'Sort alphabetically by name'
            }
          >
            {route.sort === 'name' ? 'A-Z' : '%↑'}
          </button>
          <button type="button" className="icon-btn" onClick={expandAll} title="Expand all folders">
            +
          </button>
          <button
            type="button"
            className="icon-btn"
            onClick={collapseAll}
            title="Collapse all folders"
          >
            −
          </button>
        </div>
      </div>

      <div className="sidebar-controls">
        <input
          type="search"
          className="sidebar-search"
          placeholder="Filter files (space-separated)..."
          value={route.search}
          onChange={(e) => onUpdateRoute({ search: e.target.value }, { replace: true })}
        />
        <div className="filter-pills" role="group" aria-label="Coverage filter">
          {COV_FILTER_PILLS.map((pill) => (
            <button
              key={pill.id}
              type="button"
              className={`filter-pill${route.covFilter === pill.id ? ' active' : ''}`}
              onClick={() => onUpdateRoute({ covFilter: pill.id })}
            >
              {pill.label}
            </button>
          ))}
        </div>
      </div>

      <div className="tree-scroll" role="tree">
        <a
          className={`tree-row tree-root${rootActive ? ' active' : ''}`}
          href={rootHref}
          aria-current={rootActive ? 'location' : undefined}
        >
          <span className="tree-name">All Files ({rootSummary.files})</span>
          <span className={`tree-score ${tier(rootLinePct)}`}>{rootLinePct.toFixed(0)}%</span>
        </a>

        {tree.length === 0 ? (
          <div className="tree-empty">No matching files.</div>
        ) : (
          renderNodes(tree, 0)
        )}
      </div>
    </aside>
  );
}
