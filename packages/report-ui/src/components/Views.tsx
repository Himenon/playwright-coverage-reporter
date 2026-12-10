import {
  collectWorkspaceIds,
  fileMetrics,
  pct,
  summarize,
  tier,
  type MetricSummary,
} from '../lib/metrics';
import { serializeHash } from '../router';
import type { CoverageIR, RouteState } from '../types';

export function SummaryCards({ summary }: { summary: MetricSummary }) {
  const cards = [
    {
      label: 'Lines',
      p: pct(summary.lCov, summary.lTot),
      sub: `${summary.lCov} / ${summary.lTot}`,
    },
    {
      label: 'Branches',
      p: pct(summary.bCov, summary.bTot),
      sub: `${summary.bCov} / ${summary.bTot}`,
    },
    {
      label: 'Functions',
      p: pct(summary.fCov, summary.fTot),
      sub: `${summary.fCov} / ${summary.fTot}`,
    },
    {
      label: 'Files',
      p: pct(summary.files - summary.untouched, summary.files),
      sub: `${summary.files} total (${summary.untouched} untouched 0%)`,
    },
  ];

  return (
    <section className="cards">
      {cards.map((c) => {
        const t = tier(c.p);
        return (
          <div key={c.label} className="card">
            <div className="label">{c.label}</div>
            <div className={`value ${t}`}>{c.p.toFixed(2)}%</div>
            <div className="sub">{c.sub}</div>
            <div className="bar">
              <span className={`bar-${t}`} style={{ width: `${c.p.toFixed(1)}%` }} />
            </div>
          </div>
        );
      })}
    </section>
  );
}

interface FilesViewProps {
  ir: CoverageIR;
  route: RouteState;
  onUpdateRoute: (patch: Partial<RouteState>, options?: { replace?: boolean }) => void;
}

export function FilesView({ ir, route, onUpdateRoute }: FilesViewProps) {
  const allPaths = Object.keys(ir.files ?? {}).toSorted();
  const rows = allPaths
    .filter((p) => {
      const fc = ir.files?.[p];
      if (!fc) return false;
      if (route.ws && fc.workspaceProject !== route.ws) return false;
      if (route.search && !p.toLowerCase().includes(route.search.toLowerCase())) return false;
      if (route.untouchedOnly && fileMetrics(fc, route.pw, route.env).untouched === 0) return false;
      return true;
    })
    .map((p) => {
      const fc = ir.files![p]!;
      return { path: p, fc, metrics: fileMetrics(fc, route.pw, route.env) };
    });

  return (
    <>
      <div className="toolbar">
        <input
          type="search"
          placeholder="Filter files..."
          value={route.search}
          onChange={(e) => onUpdateRoute({ search: e.target.value }, { replace: true })}
        />
        <label>
          <input
            type="checkbox"
            checked={route.untouchedOnly}
            onChange={(e) => onUpdateRoute({ untouchedOnly: e.target.checked })}
          />
          Untouched (0%) only
        </label>
        <span className="pill">{rows.length} files</span>
      </div>

      <table>
        <thead>
          <tr>
            <th>File</th>
            <th>Workspace</th>
            <th className="num">Lines</th>
            <th className="num">Branches</th>
            <th className="num">Functions</th>
          </tr>
        </thead>
        <tbody>
          {rows.length === 0 ? (
            <tr>
              <td colSpan={5} style={{ textAlign: 'center', color: 'var(--muted)' }}>
                No matching files.
              </td>
            </tr>
          ) : (
            rows.map(({ path, fc, metrics }) => {
              const lp = pct(metrics.lCov, metrics.lTot);
              const bp = pct(metrics.bCov, metrics.bTot);
              const fp = pct(metrics.fCov, metrics.fTot);
              const href = serializeHash({
                ...route,
                selectedFile: path,
                line: null,
              });
              return (
                <tr key={path}>
                  <td>
                    <a className="file-link" href={href}>
                      {path}
                    </a>
                  </td>
                  <td>
                    <span className="pill">{fc.workspaceProject || 'root'}</span>
                  </td>
                  <td className={`num ${tier(lp)}`}>
                    {lp.toFixed(1)}% ({metrics.lCov}/{metrics.lTot})
                  </td>
                  <td className={`num ${tier(bp)}`}>
                    {bp.toFixed(1)}% ({metrics.bCov}/{metrics.bTot})
                  </td>
                  <td className={`num ${tier(fp)}`}>
                    {fp.toFixed(1)}% ({metrics.fCov}/{metrics.fTot})
                  </td>
                </tr>
              );
            })
          )}
        </tbody>
      </table>
    </>
  );
}

export function WorkspaceView({ ir, route }: { ir: CoverageIR; route: RouteState }) {
  const wsIds = collectWorkspaceIds(ir);

  return (
    <table>
      <thead>
        <tr>
          <th>Workspace Project</th>
          <th className="num">Files</th>
          <th className="num">Untouched</th>
          <th className="num">Lines</th>
          <th className="num">Branches</th>
          <th className="num">Functions</th>
        </tr>
      </thead>
      <tbody>
        {wsIds.map((ws) => {
          const s = summarize(ir, ws, route.pw, route.env);
          const lp = pct(s.lCov, s.lTot);
          const bp = pct(s.bCov, s.bTot);
          const fp = pct(s.fCov, s.fTot);
          const href = serializeHash({
            ...route,
            tab: 'files',
            selectedFile: null,
            ws,
            line: null,
          });
          return (
            <tr key={ws}>
              <td>
                <a className="file-link" href={href}>
                  {ws}
                </a>
              </td>
              <td className="num">{s.files}</td>
              <td className="num">{s.untouched}</td>
              <td className={`num ${tier(lp)}`}>{lp.toFixed(1)}%</td>
              <td className={`num ${tier(bp)}`}>{bp.toFixed(1)}%</td>
              <td className={`num ${tier(fp)}`}>{fp.toFixed(1)}%</td>
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}

export function MatrixView({ ir, route }: { ir: CoverageIR; route: RouteState }) {
  const wsIds = collectWorkspaceIds(ir);
  const pwProjects = ir.playwrightProjects ?? [];

  return (
    <table>
      <thead>
        <tr>
          <th>Workspace \ Playwright Project</th>
          <th className="num">All Projects</th>
          {pwProjects.map((pp) => (
            <th key={pp} className="num">
              {pp}
            </th>
          ))}
        </tr>
      </thead>
      <tbody>
        {wsIds.map((ws) => {
          const allSummary = summarize(ir, ws, '', route.env);
          const allPct = pct(allSummary.lCov, allSummary.lTot);
          const allHref = serializeHash({
            ...route,
            tab: 'files',
            selectedFile: null,
            ws,
            pw: '',
            line: null,
          });
          return (
            <tr key={ws}>
              <td>
                <a className="file-link" href={allHref}>
                  {ws}
                </a>
              </td>
              <td className={`num ${tier(allPct)}`}>{allPct.toFixed(1)}%</td>
              {pwProjects.map((pp) => {
                const s = summarize(ir, ws, pp, route.env);
                const p = pct(s.lCov, s.lTot);
                const cellHref = serializeHash({
                  ...route,
                  tab: 'files',
                  selectedFile: null,
                  ws,
                  pw: pp,
                  line: null,
                });
                return (
                  <td key={pp} className={`num ${tier(p)}`}>
                    <a className="file-link" style={{ color: 'inherit' }} href={cellHref}>
                      {p.toFixed(1)}%
                    </a>
                  </td>
                );
              })}
            </tr>
          );
        })}
      </tbody>
    </table>
  );
}
