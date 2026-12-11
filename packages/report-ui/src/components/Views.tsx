import {
  fileMetrics,
  isPathInDir,
  matchesCoverageFilter,
  pct,
  tier,
  type MetricSummary,
} from '../lib/metrics';
import { serializeHash } from '../router';
import type { CoverageIR, RouteState } from '../types';

export function Breadcrumb({ route }: { route: RouteState }) {
  const rootHref = serializeHash({
    ...route,
    selectedFile: null,
    selectedDir: '',
    line: null,
  });

  const activePath = route.selectedFile ?? route.selectedDir;
  const segments = activePath ? activePath.split('/').filter(Boolean) : [];

  return (
    <nav className="breadcrumb" aria-label="Breadcrumb">
      <a className={`crumb${segments.length === 0 ? ' current' : ''}`} href={rootHref}>
        All Files
      </a>
      {segments.map((seg, idx) => {
        const isLast = idx === segments.length - 1;
        const partialPath = segments.slice(0, idx + 1).join('/');
        const href =
          isLast && route.selectedFile
            ? serializeHash({ ...route, selectedFile: partialPath, line: route.line })
            : serializeHash({ ...route, selectedFile: null, selectedDir: partialPath, line: null });
        return (
          <span key={partialPath} className="crumb-item">
            <span className="crumb-sep" aria-hidden="true">
              /
            </span>
            {isLast ? (
              <span className="crumb current">{seg}</span>
            ) : (
              <a className="crumb" href={href}>
                {seg}
              </a>
            )}
          </span>
        );
      })}
    </nav>
  );
}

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

export function FilesView({ ir, route }: { ir: CoverageIR; route: RouteState }) {
  const terms = route.search.trim().toLowerCase().split(/\s+/).filter(Boolean);

  const rows = Object.keys(ir.files ?? {})
    .toSorted()
    .flatMap((p) => {
      if (!isPathInDir(p, route.selectedDir)) return [];
      const fc = ir.files?.[p];
      if (!fc) return [];
      if (terms.length > 0) {
        const lower = p.toLowerCase();
        if (!terms.every((t) => lower.includes(t))) return [];
      }
      const metrics = fileMetrics(fc, route.pw, route.env);
      if (!matchesCoverageFilter(metrics, route.covFilter)) return [];
      return [{ path: p, metrics }];
    })
    .toSorted((a, b) => {
      if (route.sort === 'coverage-asc') {
        const diff = pct(a.metrics.lCov, a.metrics.lTot) - pct(b.metrics.lCov, b.metrics.lTot);
        if (Math.abs(diff) > 0.001) return diff;
      }
      return a.path.localeCompare(b.path);
    });

  const prefix = route.selectedDir ? `${route.selectedDir}/` : '';

  return (
    <table>
      <thead>
        <tr>
          <th>File ({rows.length})</th>
          <th className="num">Lines</th>
          <th className="num">Branches</th>
          <th className="num">Functions</th>
        </tr>
      </thead>
      <tbody>
        {rows.length === 0 ? (
          <tr>
            <td colSpan={4} style={{ textAlign: 'center', color: 'var(--muted)' }}>
              No matching files.
            </td>
          </tr>
        ) : (
          rows.map(({ path, metrics }) => {
            const lp = pct(metrics.lCov, metrics.lTot);
            const bp = pct(metrics.bCov, metrics.bTot);
            const fp = pct(metrics.fCov, metrics.fTot);
            const href = serializeHash({
              ...route,
              selectedFile: path,
              line: null,
            });
            const displayPath =
              prefix && path.startsWith(prefix) ? path.slice(prefix.length) : path;
            return (
              <tr key={path}>
                <td>
                  <a className="file-link" href={href}>
                    {displayPath}
                  </a>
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
  );
}
