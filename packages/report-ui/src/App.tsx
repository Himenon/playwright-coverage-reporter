import { useCallback, useEffect, useState } from 'react';
import { CodeViewer } from './components/CodeViewer';
import { FileTree } from './components/FileTree';
import { QuickOpenModal } from './components/QuickOpenModal';
import { FilesView, MatrixView, SummaryCards, WorkspaceView } from './components/Views';
import { loadCoverageData } from './data/loader';
import { collectWorkspaceIds, summarize } from './lib/metrics';
import { navigateHash, parseEnv, parseHash, serializeHash } from './router';
import type { CoverageReportData, ReportTab, RouteState } from './types';

export function App() {
  const [data, setData] = useState<CoverageReportData | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [route, setRoute] = useState<RouteState>(() => parseHash(window.location.hash));
  const [quickOpen, setQuickOpen] = useState(false);

  useEffect(() => {
    if (!window.location.hash) {
      navigateHash(route, { replace: true });
    }
    const onHashChange = () => {
      setRoute(parseHash(window.location.hash));
    };
    window.addEventListener('hashchange', onHashChange);
    return () => window.removeEventListener('hashchange', onHashChange);
  }, []);

  // Global Cmd+P / Ctrl+P shortcut for VS Code-style Quick Open file search.
  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'p') {
        e.preventDefault();
        setQuickOpen((prev) => !prev);
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, []);

  useEffect(() => {
    let active = true;
    loadCoverageData()
      .then((loaded) => {
        if (active) setData(loaded);
      })
      .catch((err: unknown) => {
        if (active) {
          setError(err instanceof Error ? err.message : String(err));
        }
      });
    return () => {
      active = false;
    };
  }, []);

  const updateRoute = useCallback((patch: Partial<RouteState>, options?: { replace?: boolean }) => {
    setRoute((prev) => {
      const next: RouteState = { ...prev, ...patch };
      navigateHash(next, options);
      return next;
    });
  }, []);

  if (error) {
    return (
      <main>
        <div className="status-box error">
          <strong>Failed to load coverage data</strong>
          <p>{error}</p>
        </div>
      </main>
    );
  }

  if (!data) {
    return (
      <main>
        <div className="status-box">Loading coverage report...</div>
      </main>
    );
  }

  const { ir } = data;
  const sources = data.sources ?? {};
  const wsIds = collectWorkspaceIds(ir);
  const pwProjects = ir.playwrightProjects ?? [];
  const overallSummary = summarize(ir, route.ws, route.pw, route.env);
  const selectedCoverage = route.selectedFile ? ir.files?.[route.selectedFile] : undefined;

  const tabs: { id: ReportTab; label: string }[] = [
    { id: 'files', label: 'Files' },
    { id: 'workspace', label: 'Workspace Projects' },
    { id: 'matrix', label: 'Playwright Projects Matrix' },
  ];

  const homeHref = serializeHash({
    ...route,
    tab: 'files',
    selectedFile: null,
    line: null,
  });

  return (
    <div className="app-shell">
      <header>
        <div className="header-left">
          <h1>
            <a href={homeHref}>pwcov — E2E Coverage Report</a>
          </h1>
          <button
            type="button"
            className="quick-open-trigger"
            onClick={() => setQuickOpen(true)}
            title="Quick Open file (⌘P / Ctrl+P)"
          >
            <span>Go to file...</span>
            <kbd>⌘P</kbd>
          </button>
        </div>

        <div className="filters">
          <select
            aria-label="Workspace filter"
            value={route.ws}
            onChange={(e) => updateRoute({ ws: e.target.value })}
          >
            <option value="">All Workspace Projects</option>
            {wsIds.map((ws) => (
              <option key={ws} value={ws}>
                Workspace: {ws}
              </option>
            ))}
          </select>

          <select
            aria-label="Playwright project filter"
            value={route.pw}
            onChange={(e) => updateRoute({ pw: e.target.value })}
          >
            <option value="">All Playwright Projects</option>
            {pwProjects.map((pp) => (
              <option key={pp} value={pp}>
                Playwright: {pp}
              </option>
            ))}
          </select>

          <select
            aria-label="Runtime filter"
            value={route.env}
            onChange={(e) => updateRoute({ env: parseEnv(e.target.value) })}
          >
            <option value="all">Runtime: All (CSR + SSR)</option>
            <option value="csr">Runtime: CSR Only</option>
            <option value="ssr">Runtime: SSR Only</option>
          </select>
        </div>
      </header>

      <div className="workspace-shell">
        <FileTree
          ir={ir}
          route={route}
          onUpdateRoute={updateRoute}
          onOpenQuickSearch={() => setQuickOpen(true)}
        />

        <main className="main-pane">
          <SummaryCards summary={overallSummary} />

          <nav className="tabs" aria-label="Report views">
            {tabs.map((t) => {
              const active = !route.selectedFile && route.tab === t.id;
              const href = serializeHash({
                ...route,
                tab: t.id,
                selectedFile: null,
                line: null,
              });
              return (
                <a key={t.id} className={`tab${active ? ' active' : ''}`} href={href}>
                  {t.label}
                </a>
              );
            })}
          </nav>

          <section>
            {route.selectedFile ? (
              selectedCoverage ? (
                <CodeViewer
                  filePath={route.selectedFile}
                  fileCoverage={selectedCoverage}
                  sourceCode={sources[route.selectedFile] ?? ''}
                  route={route}
                />
              ) : (
                <div className="status-box error">
                  <p>File not found in report: {route.selectedFile}</p>
                  <a className="btn" href={homeHref}>
                    ← Back to list
                  </a>
                </div>
              )
            ) : route.tab === 'files' ? (
              <FilesView ir={ir} route={route} onUpdateRoute={updateRoute} />
            ) : route.tab === 'workspace' ? (
              <WorkspaceView ir={ir} route={route} />
            ) : (
              <MatrixView ir={ir} route={route} />
            )}
          </section>
        </main>
      </div>

      <QuickOpenModal
        open={quickOpen}
        ir={ir}
        route={route}
        onSelectFile={(filePath) => updateRoute({ selectedFile: filePath, line: null })}
        onClose={() => setQuickOpen(false)}
      />
    </div>
  );
}
