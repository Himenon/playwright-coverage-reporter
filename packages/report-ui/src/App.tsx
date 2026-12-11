import { useCallback, useEffect, useState } from 'react';
import { CodeViewer } from './components/CodeViewer';
import { FileTree } from './components/FileTree';
import { QuickOpenModal } from './components/QuickOpenModal';
import { Breadcrumb, FilesView, SummaryCards } from './components/Views';
import { loadCoverageData } from './data/loader';
import { summarizeDir } from './lib/metrics';
import { navigateHash, parseEnv, parseHash, serializeHash } from './router';
import type { CoverageReportData, RouteState } from './types';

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
      <main className="main-pane">
        <div className="status-box error">
          <strong>Failed to load coverage data</strong>
          <p>{error}</p>
        </div>
      </main>
    );
  }

  if (!data) {
    return (
      <main className="main-pane">
        <div className="status-box">Loading coverage report...</div>
      </main>
    );
  }

  const { ir } = data;
  const sources = data.sources ?? {};
  const pwProjects = ir.playwrightProjects ?? [];
  const scopeDir = route.selectedFile ? '' : route.selectedDir;
  const scopeSummary = summarizeDir(ir, scopeDir, route.pw, route.env);
  const selectedCoverage = route.selectedFile ? ir.files?.[route.selectedFile] : undefined;

  const homeHref = serializeHash({
    ...route,
    selectedFile: null,
    selectedDir: '',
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
          {pwProjects.length > 1 && (
            <label className="filter-field">
              <span className="filter-label">Projects</span>
              <select value={route.pw} onChange={(e) => updateRoute({ pw: e.target.value })}>
                <option value="">All</option>
                {pwProjects.map((pp) => (
                  <option key={pp} value={pp}>
                    {pp}
                  </option>
                ))}
              </select>
            </label>
          )}

          <label className="filter-field">
            <span className="filter-label">Runtime</span>
            <select
              value={route.env}
              onChange={(e) => updateRoute({ env: parseEnv(e.target.value) })}
            >
              <option value="all">All (CSR + SSR)</option>
              <option value="csr">CSR Only</option>
              <option value="ssr">SSR Only</option>
            </select>
          </label>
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
          <Breadcrumb route={route} />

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
                  ← Back to All Files
                </a>
              </div>
            )
          ) : (
            <>
              <SummaryCards summary={scopeSummary} />
              <FilesView ir={ir} route={route} />
            </>
          )}
        </main>
      </div>

      <QuickOpenModal
        open={quickOpen}
        ir={ir}
        route={route}
        onSelectFile={(filePath) => {
          const lastSlash = filePath.lastIndexOf('/');
          updateRoute({
            selectedFile: filePath,
            selectedDir: lastSlash >= 0 ? filePath.slice(0, lastSlash) : '',
            line: null,
          });
        }}
        onClose={() => setQuickOpen(false)}
      />
    </div>
  );
}
