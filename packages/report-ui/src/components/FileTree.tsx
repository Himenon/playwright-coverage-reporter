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

interface VisibleTreeItem {
  kind: 'root' | 'dir' | 'file';
  path: string;
  parentPath: string;
  hasChildren: boolean;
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
  const shouldFocusActiveRef = useRef(false);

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
    if (activeNodeRef.current) {
      activeNodeRef.current.scrollIntoView({ block: 'nearest' });
      if (shouldFocusActiveRef.current) {
        shouldFocusActiveRef.current = false;
        activeNodeRef.current.focus();
      }
    }
  }, [route.selectedFile, route.selectedDir, expanded]);

  const forceExpandAll = route.search.trim().length > 0 || route.covFilter !== 'all';

  // Flat list of currently visible tree rows in visual order for ArrowUp/ArrowDown/ArrowLeft/ArrowRight navigation.
  const visibleItems = useMemo<VisibleTreeItem[]>(() => {
    const items: VisibleTreeItem[] = [
      { kind: 'root', path: '', parentPath: '', hasChildren: tree.length > 0 },
    ];
    const walk = (nodes: FileTreeNode[], parentPath: string) => {
      for (const node of nodes) {
        if (node.kind === 'dir') {
          items.push({
            kind: 'dir',
            path: node.path,
            parentPath,
            hasChildren: node.children.length > 0,
          });
          if (forceExpandAll || expanded.has(node.path)) {
            walk(node.children, node.path);
          }
        } else {
          items.push({
            kind: 'file',
            path: node.path,
            parentPath,
            hasChildren: false,
          });
        }
      }
    };
    walk(tree, '');
    return items;
  }, [tree, expanded, forceExpandAll]);

  const setDirExpanded = (dirPath: string, open: boolean) => {
    setExpanded((prev) => {
      const has = prev.has(dirPath);
      if (open === has) return prev;
      const next = new Set(prev);
      if (open) {
        next.add(dirPath);
      } else {
        next.delete(dirPath);
      }
      return next;
    });
  };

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

  const selectItem = (item: VisibleTreeItem, focusAfter = false) => {
    if (focusAfter) {
      shouldFocusActiveRef.current = true;
    }
    if (item.kind === 'root') {
      onUpdateRoute({ selectedFile: null, selectedDir: '', line: null });
    } else if (item.kind === 'dir') {
      onUpdateRoute({ selectedFile: null, selectedDir: item.path, line: null });
    } else {
      const lastSlash = item.path.lastIndexOf('/');
      onUpdateRoute({
        selectedFile: item.path,
        selectedDir: lastSlash >= 0 ? item.path.slice(0, lastSlash) : '',
        line: null,
      });
    }
  };

  const handleTreeKeyDown = (e: React.KeyboardEvent<HTMLDivElement>) => {
    if (visibleItems.length === 0) return;

    const currentIdx = visibleItems.findIndex((item) => {
      if (route.selectedFile) {
        return item.kind === 'file' && item.path === route.selectedFile;
      }
      if (route.selectedDir) {
        return item.kind === 'dir' && item.path === route.selectedDir;
      }
      return item.kind === 'root';
    });
    const idx = currentIdx >= 0 ? currentIdx : 0;
    const current = visibleItems[idx];

    if (e.key === 'ArrowDown') {
      e.preventDefault();
      const next = visibleItems[Math.min(idx + 1, visibleItems.length - 1)];
      if (next) selectItem(next, true);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      const prev = visibleItems[Math.max(idx - 1, 0)];
      if (prev) selectItem(prev, true);
    } else if (e.key === 'Home') {
      e.preventDefault();
      const first = visibleItems[0];
      if (first) selectItem(first, true);
    } else if (e.key === 'End') {
      e.preventDefault();
      const last = visibleItems[visibleItems.length - 1];
      if (last) selectItem(last, true);
    } else if (e.key === 'ArrowRight' && current?.kind === 'dir') {
      e.preventDefault();
      const isOpen = forceExpandAll || expanded.has(current.path);
      if (!isOpen) {
        setDirExpanded(current.path, true);
      } else if (current.hasChildren && idx + 1 < visibleItems.length) {
        const firstChild = visibleItems[idx + 1];
        if (firstChild) selectItem(firstChild, true);
      }
    } else if (e.key === 'ArrowLeft' && current) {
      e.preventDefault();
      if (current.kind === 'dir' && !forceExpandAll && expanded.has(current.path)) {
        setDirExpanded(current.path, false);
      } else if (current.kind !== 'root') {
        const parent = visibleItems.find(
          (item) =>
            (current.parentPath === '' && item.kind === 'root') ||
            (item.kind === 'dir' && item.path === current.parentPath),
        );
        if (parent) selectItem(parent, true);
      }
    }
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
              role="treeitem"
              aria-expanded={isOpen}
              aria-selected={isActiveDir}
            >
              <button
                type="button"
                className="tree-chevron-btn"
                tabIndex={-1}
                aria-label={isOpen ? `Collapse ${node.name}` : `Expand ${node.name}`}
                onClick={() => toggleDir(node.path)}
              >
                {isOpen ? '▾' : '▸'}
              </button>
              <a
                ref={isActiveDir ? activeNodeRef : undefined}
                className="tree-node-link"
                href={dirHref}
                tabIndex={isActiveDir ? 0 : -1}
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
          tabIndex={isActive ? 0 : -1}
          role="treeitem"
          aria-selected={isActive}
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

      <div
        className="tree-scroll"
        role="tree"
        aria-label="Coverage file tree"
        onKeyDown={handleTreeKeyDown}
      >
        <a
          ref={rootActive ? activeNodeRef : undefined}
          className={`tree-row tree-root${rootActive ? ' active' : ''}`}
          href={rootHref}
          tabIndex={rootActive ? 0 : -1}
          role="treeitem"
          aria-selected={rootActive}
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
