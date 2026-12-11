import { useEffect, useMemo, useRef, useState } from 'react';
import { pct, tier } from '../lib/metrics';
import {
  buildFileTree,
  collectAllDirPaths,
  findAncestorDirPaths,
  type FileTreeNode,
} from '../lib/tree';
import { serializeHash } from '../router';
import type { CoverageIR, RouteState } from '../types';

interface FileTreeProps {
  ir: CoverageIR;
  route: RouteState;
  onUpdateRoute: (patch: Partial<RouteState>, options?: { replace?: boolean }) => void;
  onOpenQuickSearch: () => void;
}

export function FileTree({ ir, route, onUpdateRoute, onOpenQuickSearch }: FileTreeProps) {
  const tree = useMemo(
    () =>
      buildFileTree(ir, {
        ws: route.ws,
        pw: route.pw,
        env: route.env,
        search: route.search,
        untouchedOnly: route.untouchedOnly,
      }),
    [ir, route.ws, route.pw, route.env, route.search, route.untouchedOnly],
  );

  // Default: expand top-level directories plus any ancestors of the currently selected file.
  const [expanded, setExpanded] = useState<Set<string>>(() => {
    const initial = new Set<string>();
    for (const node of tree) {
      if (node.kind === 'dir') {
        initial.add(node.path);
      }
    }
    if (route.selectedFile) {
      for (const ancestor of findAncestorDirPaths(tree, route.selectedFile)) {
        initial.add(ancestor);
      }
    }
    return initial;
  });

  const activeNodeRef = useRef<HTMLAnchorElement | null>(null);

  // Whenever selectedFile changes (e.g. via Cmd+P, URL reload, or clicking a row),
  // automatically expand all ancestor directories and scroll the active tree node into view.
  useEffect(() => {
    if (!route.selectedFile) return;
    const ancestors = findAncestorDirPaths(tree, route.selectedFile);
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
  }, [tree, route.selectedFile]);

  useEffect(() => {
    if (route.selectedFile && activeNodeRef.current) {
      activeNodeRef.current.scrollIntoView({ block: 'nearest' });
    }
  }, [route.selectedFile, expanded]);

  // When search query is active, auto-expand matching directories so results are immediately visible.
  const forceExpandAll = route.search.trim().length > 0;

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

  const renderNodes = (nodes: FileTreeNode[], depth: number) =>
    nodes.map((node) => {
      const linePct = pct(node.metrics.lCov, node.metrics.lTot);
      const t = tier(linePct);
      const paddingLeft = 10 + depth * 14;

      if (node.kind === 'dir') {
        const isOpen = forceExpandAll || expanded.has(node.path);
        return (
          <div key={`dir:${node.path}`} className="tree-branch">
            <button
              type="button"
              className={`tree-row tree-dir${isOpen ? ' open' : ''}`}
              style={{ paddingLeft }}
              onClick={() => toggleDir(node.path)}
              title={`${node.path} — Lines: ${linePct.toFixed(1)}% (${node.metrics.lCov}/${node.metrics.lTot}), Files: ${node.metrics.files}`}
            >
              <span className="tree-chevron" aria-hidden="true">
                {isOpen ? '▾' : '▸'}
              </span>
              <span className="tree-name">{node.name}</span>
              <span className={`tree-score ${t}`}>{linePct.toFixed(0)}%</span>
            </button>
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
          style={{ paddingLeft: paddingLeft + 14 }}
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
          placeholder="Filter tree..."
          value={route.search}
          onChange={(e) => onUpdateRoute({ search: e.target.value }, { replace: true })}
        />
        <label className="sidebar-checkbox">
          <input
            type="checkbox"
            checked={route.untouchedOnly}
            onChange={(e) => onUpdateRoute({ untouchedOnly: e.target.checked })}
          />
          <span>Untouched (0%) only</span>
        </label>
      </div>

      <div className="tree-scroll" role="tree">
        {tree.length === 0 ? (
          <div className="tree-empty">No matching files.</div>
        ) : (
          renderNodes(tree, 0)
        )}
      </div>
    </aside>
  );
}
